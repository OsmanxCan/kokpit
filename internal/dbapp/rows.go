package dbapp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Filter satır filtresi.
type Filter struct {
	Column string          `json:"column"`
	Op     string          `json:"op"`
	Value  json.RawMessage `json:"value,omitempty"`
}

// SortSpec sıralama.
type SortSpec struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc"`
}

// RowsReq satır isteği.
type RowsReq struct {
	DB       string    `json:"db"`
	Schema   string    `json:"schema"`
	Table    string    `json:"table"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
	Sort     *SortSpec `json:"sort"`
	Filters  []Filter  `json:"filters"`
}

// RowsResp satır yanıtı.
type RowsResp struct {
	Columns        []Column `json:"columns"`
	Rows           [][]any  `json:"rows"`
	Total          int64    `json:"total"`
	TotalEstimated bool     `json:"totalEstimated"`
	PrimaryKey     []string `json:"primaryKey"`
}

const (
	maxPageSize     = 500
	defaultPageSize = 50
	maxFilters      = 20
	exactCountLimit = 200000 // tahmin bunun üstündeyse COUNT(*) yapılmaz
)

// placeholders motor için parametre yer tutucuları üretir.
type params struct {
	pg   bool
	args []any
}

// add değeri parametre olarak ekler; PG'de sütun türüne metinden dönüştürülür
// (tür adı katalogdan gelir, değer her zaman bağlı parametredir).
func (p *params) add(v any, pgType string) string {
	p.args = append(p.args, v)
	if !p.pg {
		return "?"
	}
	ph := "$" + strconv.Itoa(len(p.args)) + "::text"
	if pgType == "" {
		return ph
	}
	return "CAST(" + ph + " AS " + pgType + ")"
}

func (p *params) addText(v any) string {
	p.args = append(p.args, v)
	if !p.pg {
		return "?"
	}
	return "$" + strconv.Itoa(len(p.args)) + "::text"
}

// buildWhere filtreleri güvenli WHERE ifadesine çevirir.
func buildWhere(t *target, cols map[string]string, filters []Filter, p *params) (string, error) {
	if len(filters) > maxFilters {
		return "", userErr(400, "en fazla 20 filtre")
	}
	var parts []string
	for _, f := range filters {
		ty, ok := cols[f.Column]
		if !ok {
			return "", userErr(400, "bilinmeyen sütun: "+f.Column)
		}
		c := t.q(f.Column)
		switch f.Op {
		case "null":
			parts = append(parts, c+" IS NULL")
			continue
		case "notnull":
			parts = append(parts, c+" IS NOT NULL")
			continue
		}
		v, err := argString(f.Value, t.pg)
		if err != nil {
			return "", userErr(400, "geçersiz filtre değeri: "+f.Column)
		}
		if v == nil {
			return "", userErr(400, "filtre değeri gerekli: "+f.Column)
		}
		switch f.Op {
		case "=", "!=", "<", ">", "<=", ">=":
			op := f.Op
			if op == "!=" {
				op = "<>"
			}
			parts = append(parts, c+" "+op+" "+p.add(v, ty))
		case "like":
			pat := "%" + EscapeLike(v.(string)) + "%"
			if t.pg {
				parts = append(parts, c+"::text ILIKE "+p.addText(pat)+" ESCAPE '!'")
			} else {
				parts = append(parts, c+" LIKE "+p.addText(pat)+" ESCAPE '!'")
			}
		default:
			return "", userErr(400, "geçersiz filtre işlemi: "+f.Op)
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(parts, " AND "), nil
}

// colTypes sütun adı → tür (PG'de format_type çıktısı).
func colTypes(s *Structure) map[string]string {
	m := make(map[string]string, len(s.Columns))
	for _, c := range s.Columns {
		m[c.Name] = c.Type
	}
	return m
}

func (a *App) tableCtx(ctx context.Context, id, db, schema, table string) (*target, TableInfo, *Structure, error) {
	t, err := a.open(ctx, id, db)
	if err != nil {
		return nil, TableInfo{}, nil, err
	}
	ti, err := t.lookupTable(ctx, schema, table)
	if err != nil {
		return nil, TableInfo{}, nil, err
	}
	var s *Structure
	if t.pg {
		s, err = t.pgStructure(ctx, ti)
	} else {
		s, err = t.myStructure(ctx, ti)
	}
	if err != nil {
		return nil, TableInfo{}, nil, err
	}
	return t, ti, s, nil
}

// Rows sayfalı satır görüntüleme.
func (a *App) Rows(ctx context.Context, id string, req RowsReq) (*RowsResp, error) {
	t, ti, s, err := a.tableCtx(ctx, id, req.DB, req.Schema, req.Table)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = defaultPageSize
	}
	if req.PageSize > maxPageSize {
		req.PageSize = maxPageSize
	}
	if req.Page < 1 {
		req.Page = 1
	}
	if req.Page > 1_000_000 {
		return nil, userErr(400, "sayfa numarası çok büyük")
	}
	cols := colTypes(s)
	p := &params{pg: t.pg}
	where, err := buildWhere(t, cols, req.Filters, p)
	if err != nil {
		return nil, err
	}
	var order []string
	if req.Sort != nil && req.Sort.Column != "" {
		if _, ok := cols[req.Sort.Column]; !ok {
			return nil, userErr(400, "bilinmeyen sütun: "+req.Sort.Column)
		}
		dir := " ASC"
		if req.Sort.Desc {
			dir = " DESC"
		}
		order = append(order, t.q(req.Sort.Column)+dir)
	}
	for _, k := range s.PrimaryKey { // kararlı sayfalama için birincil anahtar
		if req.Sort == nil || k != req.Sort.Column {
			order = append(order, t.q(k)+" ASC")
		}
	}
	q := "SELECT * FROM " + t.fqn(ti) + where
	if len(order) > 0 {
		q += " ORDER BY " + strings.Join(order, ", ")
	}
	offset := (req.Page - 1) * req.PageSize
	q += fmt.Sprintf(" LIMIT %d OFFSET %d", req.PageSize, offset)

	qr, done, err := t.reader(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := qr.QueryContext(ctx, q, p.args...)
	if err != nil {
		return nil, err
	}
	_, data, _, err := scanRows(rows, req.PageSize, false)
	rows.Close()
	if err != nil {
		return nil, err
	}
	resp := &RowsResp{Rows: data, PrimaryKey: s.PrimaryKey, Columns: make([]Column, 0, len(s.Columns))}
	for _, c := range s.Columns {
		resp.Columns = append(resp.Columns, Column{Name: c.Name, Type: c.Type})
	}

	// toplam: filtre yoksa ve tablo büyükse tahmin; değilse COUNT(*) (kısa zaman aşımıyla)
	seen := int64(offset + len(data))
	if where == "" && ti.Rows != nil && *ti.Rows > exactCountLimit {
		resp.Total, resp.TotalEstimated = max(*ti.Rows, seen), true
		return resp, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var total int64
	if err := qr.QueryRowContext(cctx, "SELECT COUNT(*) FROM "+t.fqn(ti)+where, p.args...).Scan(&total); err != nil {
		resp.TotalEstimated = true
		resp.Total = seen
		if ti.Rows != nil && *ti.Rows > seen && where == "" {
			resp.Total = *ti.Rows
		}
		return resp, nil
	}
	resp.Total = total
	return resp, nil
}

// RowWriteReq satır ekleme/düzenleme/silme.
type RowWriteReq struct {
	DB     string                     `json:"db"`
	Schema string                     `json:"schema"`
	Table  string                     `json:"table"`
	Action string                     `json:"action"`
	Key    map[string]json.RawMessage `json:"key"`
	Values map[string]json.RawMessage `json:"values"`
}

func sortedKeys(m map[string]json.RawMessage) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// WriteRow tek satır ekler, günceller veya siler. Etkilenen satır sayısı döner.
func (a *App) WriteRow(ctx context.Context, id string, req RowWriteReq) (int64, error) {
	c, err := a.St.Get(id)
	if err != nil {
		return 0, err
	}
	if c.ReadOnly {
		return 0, ErrReadOnly
	}
	switch req.Action {
	case "insert", "update", "delete":
	default:
		return 0, userErr(400, "işlem insert, update veya delete olmalı")
	}
	t, ti, s, err := a.tableCtx(ctx, id, req.DB, req.Schema, req.Table)
	if err != nil {
		return 0, err
	}
	if t.p.ReadOnly {
		return 0, ErrReadOnly
	}
	if ti.Type != "table" {
		return 0, userErr(400, "Görünümlerde satır düzenlenemez")
	}
	cols := colTypes(s)
	p := &params{pg: t.pg}

	var where string
	if req.Action != "insert" {
		if len(s.PrimaryKey) == 0 {
			return 0, userErr(400, "Birincil anahtarı olmayan tabloda satır düzenlenemez veya silinemez")
		}
		if len(req.Key) != len(s.PrimaryKey) {
			return 0, userErr(400, "anahtar birincil anahtarın tüm sütunlarını (ve sadece onları) içermeli")
		}
		var parts []string
		for _, k := range s.PrimaryKey {
			raw, ok := req.Key[k]
			if !ok {
				return 0, userErr(400, "anahtarda eksik sütun: "+k)
			}
			v, err := argString(raw, t.pg)
			if err != nil || v == nil {
				return 0, userErr(400, "geçersiz anahtar değeri: "+k)
			}
			parts = append(parts, t.q(k)+" = "+p.add(v, cols[k]))
		}
		where = " WHERE " + strings.Join(parts, " AND ")
	}
	type kv struct {
		col string
		val any
	}
	var vals []kv
	for _, k := range sortedKeys(req.Values) {
		if _, ok := cols[k]; !ok {
			return 0, userErr(400, "bilinmeyen sütun: "+k)
		}
		v, err := argString(req.Values[k], t.pg)
		if err != nil {
			return 0, userErr(400, "geçersiz değer ("+k+"): "+err.Error())
		}
		vals = append(vals, kv{k, v})
	}

	var q string
	switch req.Action {
	case "insert":
		if len(vals) == 0 {
			if t.pg {
				q = "INSERT INTO " + t.fqn(ti) + " DEFAULT VALUES"
			} else {
				q = "INSERT INTO " + t.fqn(ti) + " () VALUES ()"
			}
			break
		}
		// insert'te parametreler sırayla eklenmeli: where boş olduğu için p boş
		var names, phs []string
		for _, x := range vals {
			names = append(names, t.q(x.col))
			if x.val == nil {
				phs = append(phs, "NULL")
			} else {
				phs = append(phs, p.add(x.val, cols[x.col]))
			}
		}
		q = "INSERT INTO " + t.fqn(ti) + " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(phs, ", ") + ")"
	case "update":
		if len(vals) == 0 {
			return 0, userErr(400, "değiştirilecek değer yok")
		}
		// SET parametreleri WHERE'den önce gelmeli: yeniden kur
		p2 := &params{pg: t.pg}
		var sets []string
		for _, x := range vals {
			if x.val == nil {
				sets = append(sets, t.q(x.col)+" = NULL")
			} else {
				sets = append(sets, t.q(x.col)+" = "+p2.add(x.val, cols[x.col]))
			}
		}
		var wparts []string
		for _, k := range s.PrimaryKey {
			v, _ := argString(req.Key[k], t.pg)
			wparts = append(wparts, t.q(k)+" = "+p2.add(v, cols[k]))
		}
		q = "UPDATE " + t.fqn(ti) + " SET " + strings.Join(sets, ", ") + " WHERE " + strings.Join(wparts, " AND ")
		p = p2
	case "delete":
		q = "DELETE FROM " + t.fqn(ti) + where
	}

	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, q, p.args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n > 1 {
		return 0, userErr(400, fmt.Sprintf("işlem %d satırı etkileyecekti; geri alındı", n))
	}
	if req.Action != "insert" && n == 0 {
		return 0, userErr(404, "Satır bulunamadı (başka biri değiştirmiş veya silmiş olabilir)")
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
