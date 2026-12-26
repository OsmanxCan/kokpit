package dbapp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// DBInfo veritabanı listesi öğesi.
type DBInfo struct {
	Name      string `json:"name"`
	SizeBytes *int64 `json:"sizeBytes,omitempty"`
	System    bool   `json:"system,omitempty"`
}

var mysqlSystemDBs = map[string]bool{"information_schema": true, "mysql": true, "performance_schema": true, "sys": true}

// Databases sunucudaki veritabanları.
func (a *App) Databases(ctx context.Context, id string) ([]DBInfo, error) {
	t, err := a.open(ctx, id, "")
	if err != nil {
		return nil, err
	}
	q := `SELECT s.SCHEMA_NAME, SUM(t.DATA_LENGTH + t.INDEX_LENGTH)
		FROM information_schema.SCHEMATA s LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
		GROUP BY s.SCHEMA_NAME ORDER BY s.SCHEMA_NAME`
	if t.pg {
		q = `SELECT datname, CASE WHEN has_database_privilege(oid, 'CONNECT') THEN pg_database_size(oid) END
		FROM pg_database WHERE datallowconn AND NOT datistemplate ORDER BY datname`
	}
	rows, err := t.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DBInfo{}
	for rows.Next() {
		var d DBInfo
		var size sql.NullFloat64
		if err := rows.Scan(&d.Name, &size); err != nil {
			return nil, err
		}
		if size.Valid {
			n := int64(size.Float64)
			d.SizeBytes = &n
		}
		d.System = !t.pg && mysqlSystemDBs[strings.ToLower(d.Name)]
		out = append(out, d)
	}
	return out, rows.Err()
}

// Schemas PostgreSQL şemaları (MySQL'de boş).
func (a *App) Schemas(ctx context.Context, id, db string) ([]string, error) {
	t, err := a.open(ctx, id, db)
	if err != nil {
		return nil, err
	}
	out := []string{}
	if !t.pg {
		return out, nil
	}
	rows, err := t.db.QueryContext(ctx, `SELECT nspname FROM pg_namespace
		WHERE nspname NOT LIKE 'pg\_toast%' AND nspname NOT LIKE 'pg\_temp\_%'
		ORDER BY nspname IN ('pg_catalog', 'information_schema'), nspname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// TableInfo tablo listesi öğesi.
type TableInfo struct {
	Name      string `json:"name"`
	Schema    string `json:"schema,omitempty"`
	Type      string `json:"type"`
	Rows      *int64 `json:"rows,omitempty"`
	SizeBytes *int64 `json:"sizeBytes,omitempty"`
}

func pgSchema(s string) string {
	if s == "" {
		return "public"
	}
	return s
}

const (
	myTablesQ = `SELECT TABLE_NAME, TABLE_TYPE, TABLE_ROWS, DATA_LENGTH + INDEX_LENGTH
		FROM information_schema.TABLES WHERE TABLE_SCHEMA = ?`
	pgTablesQ = `SELECT c.relname, c.relkind::text, c.reltuples::float8,
		CASE WHEN c.relkind IN ('r','p','m') THEN pg_total_relation_size(c.oid) END
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind IN ('r','p','v','m','f')`
)

func scanTables(rows *sql.Rows, pg bool, schema string) ([]TableInfo, error) {
	defer rows.Close()
	out := []TableInfo{}
	for rows.Next() {
		var ti TableInfo
		var kind string
		var n, size sql.NullFloat64
		if err := rows.Scan(&ti.Name, &kind, &n, &size); err != nil {
			return nil, err
		}
		ti.Type = "table"
		if pg {
			ti.Schema = schema
			if kind == "v" || kind == "m" {
				ti.Type = "view"
			}
		} else if strings.Contains(strings.ToUpper(kind), "VIEW") {
			ti.Type = "view"
		}
		if n.Valid && n.Float64 >= 0 {
			v := int64(n.Float64)
			ti.Rows = &v
		}
		if size.Valid {
			v := int64(size.Float64)
			ti.SizeBytes = &v
		}
		out = append(out, ti)
	}
	return out, rows.Err()
}

// Tables veritabanındaki (PG'de şemadaki) tablo ve görünümler.
func (a *App) Tables(ctx context.Context, id, db, schema string) ([]TableInfo, error) {
	t, err := a.open(ctx, id, db)
	if err != nil {
		return nil, err
	}
	if t.pg {
		schema = pgSchema(schema)
		rows, err := t.db.QueryContext(ctx, pgTablesQ+" ORDER BY c.relname", schema)
		if err != nil {
			return nil, err
		}
		return scanTables(rows, true, schema)
	}
	if t.name == "" {
		return nil, userErr(400, "veritabanı seçilmedi")
	}
	rows, err := t.db.QueryContext(ctx, myTablesQ+" ORDER BY TABLE_NAME", t.name)
	if err != nil {
		return nil, err
	}
	return scanTables(rows, false, "")
}

// lookupTable tablonun var olduğunu doğrular.
func (t *target) lookupTable(ctx context.Context, schema, table string) (TableInfo, error) {
	if !validIdent(table) || (schema != "" && !validIdent(schema)) {
		return TableInfo{}, userErr(400, "geçersiz tablo adı")
	}
	var rows *sql.Rows
	var err error
	if t.pg {
		schema = pgSchema(schema)
		rows, err = t.db.QueryContext(ctx, pgTablesQ+" AND c.relname = $2", schema, table)
	} else {
		if t.name == "" {
			return TableInfo{}, userErr(400, "veritabanı seçilmedi")
		}
		rows, err = t.db.QueryContext(ctx, myTablesQ+" AND TABLE_NAME = ?", t.name, table)
	}
	if err != nil {
		return TableInfo{}, err
	}
	list, err := scanTables(rows, t.pg, schema)
	if err != nil {
		return TableInfo{}, err
	}
	for _, ti := range list {
		if ti.Name == table { // MySQL karşılaştırması büyük/küçük harf duyarsız olabilir
			return ti, nil
		}
	}
	return TableInfo{}, userErr(404, "Tablo bulunamadı: "+table)
}

// fqn tam nitelikli tablo adı (db/şema + tablo, tırnaklı).
func (t *target) fqn(ti TableInfo) string {
	if t.pg {
		return t.q(ti.Schema) + "." + t.q(ti.Name)
	}
	return t.q(t.name) + "." + t.q(ti.Name)
}

// ColumnInfo yapı sütunu.
type ColumnInfo struct {
	Name          string  `json:"name"`
	Type          string  `json:"type"`
	Nullable      bool    `json:"nullable"`
	Default       *string `json:"default"`
	Primary       bool    `json:"primary"`
	AutoIncrement bool    `json:"autoIncrement"`
	Comment       string  `json:"comment,omitempty"`
}

// IndexInfo indeks.
type IndexInfo struct {
	Name    string   `json:"name"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique"`
	Primary bool     `json:"primary"`
}

// FKInfo yabancı anahtar.
type FKInfo struct {
	Name       string   `json:"name"`
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"refSchema,omitempty"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
	OnDelete   string   `json:"onDelete,omitempty"`
	OnUpdate   string   `json:"onUpdate,omitempty"`
}

// Structure tablo yapısı.
type Structure struct {
	Columns     []ColumnInfo `json:"columns"`
	Indexes     []IndexInfo  `json:"indexes"`
	ForeignKeys []FKInfo     `json:"foreignKeys"`
	PrimaryKey  []string     `json:"primaryKey"`
	DDL         string       `json:"ddl,omitempty"`
}

// Structure sütunlar, indeksler, yabancı anahtarlar ve DDL.
func (a *App) Structure(ctx context.Context, id, db, schema, table string) (*Structure, error) {
	t, err := a.open(ctx, id, db)
	if err != nil {
		return nil, err
	}
	ti, err := t.lookupTable(ctx, schema, table)
	if err != nil {
		return nil, err
	}
	if t.pg {
		return t.pgStructure(ctx, ti)
	}
	return t.myStructure(ctx, ti)
}

func (t *target) myStructure(ctx context.Context, ti TableInfo) (*Structure, error) {
	s := &Structure{Columns: []ColumnInfo{}, Indexes: []IndexInfo{}, ForeignKeys: []FKInfo{}, PrimaryKey: []string{}}
	rows, err := t.db.QueryContext(ctx, `SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, COLUMN_KEY, EXTRA, COLUMN_COMMENT
		FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`, t.name, ti.Name)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c ColumnInfo
		var null, key, extra string
		var def sql.NullString
		if err := rows.Scan(&c.Name, &c.Type, &null, &def, &key, &extra, &c.Comment); err != nil {
			rows.Close()
			return nil, err
		}
		c.Nullable = null == "YES"
		if def.Valid && !(def.String == "NULL" && c.Nullable) { // MariaDB NULL varsayılanı 'NULL' metni olarak yazar
			d := def.String
			c.Default = &d
		}
		c.AutoIncrement = strings.Contains(strings.ToLower(extra), "auto_increment")
		s.Columns = append(s.Columns, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = t.db.QueryContext(ctx, `SELECT INDEX_NAME, NON_UNIQUE, COLUMN_NAME FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY INDEX_NAME = 'PRIMARY' DESC, INDEX_NAME, SEQ_IN_INDEX`, t.name, ti.Name)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for rows.Next() {
		var name string
		var nonUnique int
		var col sql.NullString
		if err := rows.Scan(&name, &nonUnique, &col); err != nil {
			rows.Close()
			return nil, err
		}
		i, ok := idx[name]
		if !ok {
			i = len(s.Indexes)
			idx[name] = i
			s.Indexes = append(s.Indexes, IndexInfo{Name: name, Columns: []string{}, Unique: nonUnique == 0, Primary: name == "PRIMARY"})
		}
		if col.Valid {
			s.Indexes[i].Columns = append(s.Indexes[i].Columns, col.String)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = t.db.QueryContext(ctx, `SELECT k.CONSTRAINT_NAME, k.COLUMN_NAME, k.REFERENCED_TABLE_SCHEMA, k.REFERENCED_TABLE_NAME,
		k.REFERENCED_COLUMN_NAME, r.UPDATE_RULE, r.DELETE_RULE
		FROM information_schema.KEY_COLUMN_USAGE k JOIN information_schema.REFERENTIAL_CONSTRAINTS r
		ON r.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND r.CONSTRAINT_NAME = k.CONSTRAINT_NAME AND r.TABLE_NAME = k.TABLE_NAME
		WHERE k.TABLE_SCHEMA = ? AND k.TABLE_NAME = ? AND k.REFERENCED_TABLE_NAME IS NOT NULL
		ORDER BY k.CONSTRAINT_NAME, k.ORDINAL_POSITION`, t.name, ti.Name)
	if err != nil {
		return nil, err
	}
	fk := map[string]int{}
	for rows.Next() {
		var name, col, rs, rt, rc, upd, del string
		if err := rows.Scan(&name, &col, &rs, &rt, &rc, &upd, &del); err != nil {
			rows.Close()
			return nil, err
		}
		i, ok := fk[name]
		if !ok {
			i = len(s.ForeignKeys)
			fk[name] = i
			s.ForeignKeys = append(s.ForeignKeys, FKInfo{Name: name, Columns: []string{}, RefSchema: rs, RefTable: rt, RefColumns: []string{}, OnDelete: del, OnUpdate: upd})
		}
		s.ForeignKeys[i].Columns = append(s.ForeignKeys[i].Columns, col)
		s.ForeignKeys[i].RefColumns = append(s.ForeignKeys[i].RefColumns, rc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, ix := range s.Indexes {
		if ix.Primary {
			s.PrimaryKey = append(s.PrimaryKey, ix.Columns...)
		}
	}
	markPrimary(s)

	// DDL (görünümler için de çalışır); hata olursa boş bırakılır
	if r, err := t.db.QueryContext(ctx, "SHOW CREATE TABLE "+t.fqn(ti)); err == nil {
		_, data, _, err := scanRows(r, 1, false)
		r.Close()
		if err == nil && len(data) == 1 && len(data[0]) >= 2 {
			if d, ok := data[0][1].(string); ok {
				s.DDL = d
			}
		}
	}
	return s, nil
}

func markPrimary(s *Structure) {
	pk := map[string]bool{}
	for _, c := range s.PrimaryKey {
		pk[c] = true
	}
	for i := range s.Columns {
		s.Columns[i].Primary = pk[s.Columns[i].Name]
	}
}

func jsonStrings(s sql.NullString) []string {
	out := []string{}
	if s.Valid {
		json.Unmarshal([]byte(s.String), &out)
	}
	if out == nil {
		out = []string{}
	}
	return out
}

var pgFKAction = map[string]string{"a": "NO ACTION", "r": "RESTRICT", "c": "CASCADE", "n": "SET NULL", "d": "SET DEFAULT"}

func (t *target) pgOID(ctx context.Context, ti TableInfo) (uint32, error) {
	var oid int64
	err := t.db.QueryRowContext(ctx, `SELECT c.oid::int8 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2`, ti.Schema, ti.Name).Scan(&oid)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, userErr(404, "Tablo bulunamadı: "+ti.Name)
	}
	return uint32(oid), err
}

func (t *target) pgStructure(ctx context.Context, ti TableInfo) (*Structure, error) {
	s := &Structure{Columns: []ColumnInfo{}, Indexes: []IndexInfo{}, ForeignKeys: []FKInfo{}, PrimaryKey: []string{}}
	oid, err := t.pgOID(ctx, ti)
	if err != nil {
		return nil, err
	}
	rows, err := t.db.QueryContext(ctx, `SELECT a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
		pg_get_expr(d.adbin, d.adrelid), (a.attidentity <> '' OR coalesce(pg_get_expr(d.adbin, d.adrelid), '') LIKE 'nextval(%'),
		coalesce(col_description(a.attrelid, a.attnum), '')
		FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE a.attrelid = $1::int8::oid AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`, int64(oid))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c ColumnInfo
		var def sql.NullString
		if err := rows.Scan(&c.Name, &c.Type, &c.Nullable, &def, &c.AutoIncrement, &c.Comment); err != nil {
			rows.Close()
			return nil, err
		}
		if def.Valid {
			d := def.String
			c.Default = &d
		}
		s.Columns = append(s.Columns, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = t.db.QueryContext(ctx, `SELECT i.relname, ix.indisunique, ix.indisprimary,
		array_to_json(ARRAY(SELECT CASE WHEN ix.indkey[k-1] <> 0
			THEN (SELECT a.attname::text FROM pg_attribute a WHERE a.attrelid = ix.indrelid AND a.attnum = ix.indkey[k-1])
			ELSE pg_get_indexdef(ix.indexrelid, k, true) END
			FROM generate_series(1, ix.indnkeyatts) k ORDER BY k))::text,
		pg_get_indexdef(ix.indexrelid), EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = ix.indexrelid AND c.conrelid = ix.indrelid)
		FROM pg_index ix JOIN pg_class i ON i.oid = ix.indexrelid
		WHERE ix.indrelid = $1::int8::oid ORDER BY ix.indisprimary DESC, i.relname`, int64(oid))
	if err != nil {
		return nil, err
	}
	var extraIdx []string
	for rows.Next() {
		var ix IndexInfo
		var cols sql.NullString
		var def string
		var constraint bool
		if err := rows.Scan(&ix.Name, &ix.Unique, &ix.Primary, &cols, &def, &constraint); err != nil {
			rows.Close()
			return nil, err
		}
		ix.Columns = jsonStrings(cols)
		if ix.Primary {
			s.PrimaryKey = append(s.PrimaryKey, ix.Columns...)
		}
		if !constraint {
			extraIdx = append(extraIdx, def+";")
		}
		s.Indexes = append(s.Indexes, ix)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = t.db.QueryContext(ctx, `SELECT con.conname,
		(SELECT json_agg(a.attname ORDER BY k.ord) FROM unnest(con.conkey) WITH ORDINALITY k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum)::text,
		rn.nspname, rc.relname,
		(SELECT json_agg(a.attname ORDER BY k.ord) FROM unnest(con.confkey) WITH ORDINALITY k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = con.confrelid AND a.attnum = k.attnum)::text,
		con.confdeltype::text, con.confupdtype::text
		FROM pg_constraint con JOIN pg_class rc ON rc.oid = con.confrelid JOIN pg_namespace rn ON rn.oid = rc.relnamespace
		WHERE con.conrelid = $1::int8::oid AND con.contype = 'f' ORDER BY con.conname`, int64(oid))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f FKInfo
		var cols, rcols sql.NullString
		var del, upd string
		if err := rows.Scan(&f.Name, &cols, &f.RefSchema, &f.RefTable, &rcols, &del, &upd); err != nil {
			rows.Close()
			return nil, err
		}
		f.Columns, f.RefColumns = jsonStrings(cols), jsonStrings(rcols)
		f.OnDelete, f.OnUpdate = pgFKAction[del], pgFKAction[upd]
		s.ForeignKeys = append(s.ForeignKeys, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	markPrimary(s)
	s.DDL = t.pgDDL(ctx, ti, oid, s, extraIdx)
	return s, nil
}

// pgDDL PostgreSQL'de SHOW CREATE TABLE olmadığı için yaklaşık bir CREATE ifadesi kurar.
func (t *target) pgDDL(ctx context.Context, ti TableInfo, oid uint32, s *Structure, extraIdx []string) string {
	name := t.fqn(ti)
	if ti.Type == "view" {
		var def sql.NullString
		var kind string
		if t.db.QueryRowContext(ctx, `SELECT pg_get_viewdef($1::int8::oid, true), relkind::text FROM pg_class WHERE oid = $1::int8::oid`, int64(oid)).Scan(&def, &kind) != nil || !def.Valid {
			return ""
		}
		kw := "VIEW"
		if kind == "m" {
			kw = "MATERIALIZED VIEW"
		}
		return fmt.Sprintf("CREATE %s %s AS\n%s", kw, name, strings.TrimSpace(def.String))
	}
	var lines []string
	for _, c := range s.Columns {
		l := "  " + t.q(c.Name) + " " + c.Type
		if c.Default != nil {
			l += " DEFAULT " + *c.Default
		}
		if !c.Nullable {
			l += " NOT NULL"
		}
		lines = append(lines, l)
	}
	if rows, err := t.db.QueryContext(ctx, `SELECT conname, pg_get_constraintdef(oid, true) FROM pg_constraint
		WHERE conrelid = $1::int8::oid AND contype IN ('p','u','f','c','x') ORDER BY contype = 'p' DESC, conname`, int64(oid)); err == nil {
		for rows.Next() {
			var n, d string
			if rows.Scan(&n, &d) == nil {
				lines = append(lines, "  CONSTRAINT "+t.q(n)+" "+d)
			}
		}
		rows.Close()
	}
	out := "CREATE TABLE " + name + " (\n" + strings.Join(lines, ",\n") + "\n);"
	if len(extraIdx) > 0 {
		out += "\n\n" + strings.Join(extraIdx, "\n")
	}
	return out
}
