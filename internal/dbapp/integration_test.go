package dbapp

// Gerçek MySQL/MariaDB ve PostgreSQL sunucularıyla entegrasyon testleri.
// Ortam değişkenleri yoksa atlanır (CI'da veritabanı yok):
//
//	KOKPIT_TEST_MYSQL=mysql://kokpit:kokpit-test@127.0.0.1:3306/testdb
//	KOKPIT_TEST_PG=postgres://postgres:kokpit-test@127.0.0.1:5432/testdb
//
// Testler hedef veritabanında kp_ önekli tablolar ve kp_import veritabanı oluşturur/siler.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"

	"github.com/OsmanxCan/kokpit/internal/testdb"
)

func inputFromDSN(t *testing.T, env string) dbconn.Input {
	dsn := testdb.DSN(t, env)
	if dsn == "" {
		t.Skipf("%s ayarlı değil; entegrasyon testi atlandı", env)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	engine := u.Scheme
	if engine == "postgresql" {
		engine = "postgres"
	}
	tls := u.Query().Get("tls")
	if tls == "" {
		tls = "prefer"
	}
	return dbconn.Input{Name: "test " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
		Password: pw, Database: strings.TrimPrefix(u.Path, "/"), TLS: tls}
}

func TestIntegrationMySQL(t *testing.T)    { runIntegration(t, inputFromDSN(t, "KOKPIT_TEST_MYSQL")) }
func TestIntegrationPostgres(t *testing.T) { runIntegration(t, inputFromDSN(t, "KOKPIT_TEST_PG")) }

type itest struct {
	t  *testing.T
	a  *App
	id string
	pg bool
	db string
}

func (it *itest) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	it.t.Cleanup(cancel)
	return ctx
}

func (it *itest) exec(sql string) *QueryResp {
	it.t.Helper()
	resp, nc, err := it.a.Query(it.ctx(), it.id, QueryReq{DB: it.db, SQL: sql, Confirm: true})
	if err != nil || nc != nil {
		it.t.Fatalf("sorgu %q: %v %+v", sql, err, nc)
	}
	return resp
}

func (it *itest) scalar(sql string) any {
	it.t.Helper()
	r := it.exec(sql)
	last := r.Results[len(r.Results)-1]
	if last.Rows == nil || len(*last.Rows) == 0 {
		it.t.Fatalf("%q satır döndürmedi", sql)
	}
	return (*last.Rows)[0][0]
}

func runIntegration(t *testing.T, in dbconn.Input) {
	dataDir := t.TempDir()
	a, err := New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c, err := a.St.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	pg := c.Engine == dbconn.Postgres
	it := &itest{t: t, a: a, id: c.ID, pg: pg, db: c.Database}

	// ---- bağlantı testi ----
	p, _ := a.St.Params(c.ID)
	tr := Test(it.ctx(), p)
	if !tr.OK || tr.Version == "" || tr.CurrentUser == "" || !tr.CanWrite || len(tr.Privileges) == 0 {
		t.Fatalf("Test: %+v", tr)
	}
	for _, pr := range tr.Privileges {
		if strings.Contains(pr, "*EBE") || strings.Contains(strings.ToUpper(pr), "PASSWORD '*") && !strings.Contains(pr, "'***'") {
			t.Fatalf("yetki listesinde şifre özeti: %s", pr)
		}
	}
	bad := p
	bad.User, bad.Password = "kp_boyle_biri_yok", "yanlis-sifre" // PG test sunucusu trust kullanıyor: kullanıcı da yanlış
	if tr := Test(it.ctx(), bad); tr.OK || tr.Error == "" || tr.Hint == "" {
		t.Fatalf("yanlış şifre: %+v", tr)
	}
	if strings.Contains(Test(it.ctx(), bad).Error, "yanlis-sifre") {
		t.Fatal("hata mesajında şifre var")
	}
	refused := p
	refused.Host, refused.Port = "127.0.0.1", 1
	if tr := Test(it.ctx(), refused); tr.OK || !strings.Contains(tr.Hint, "reddedildi") {
		t.Fatalf("bağlantı reddi ipucu: %+v", tr)
	}

	// ---- kurulum ----
	it.setup()

	// ---- onay ----
	_, nc, err := a.Query(it.ctx(), c.ID, QueryReq{DB: it.db, SQL: "SELECT 1; DELETE FROM kp_nopk; DROP TABLE kp_nopk"})
	if err != nil || nc == nil || len(nc.Reasons) != 2 {
		t.Fatalf("needsConfirm: %+v %v", nc, err)
	}
	if n := it.scalar("SELECT COUNT(*) FROM kp_nopk"); n != "2" {
		t.Fatalf("onaysız ifade çalıştı: %v", n)
	}

	// ---- gezgin ----
	dbs, err := a.Databases(it.ctx(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range dbs {
		if d.Name == it.db {
			found = true
		}
	}
	if !found {
		t.Fatalf("veritabanı listesi: %+v", dbs)
	}
	schemas, err := a.Schemas(it.ctx(), c.ID, it.db)
	if err != nil {
		t.Fatal(err)
	}
	if pg != (len(schemas) > 0) || (pg && !contains(schemas, "kp_s")) {
		t.Fatalf("şemalar: %v", schemas)
	}
	if _, err := a.Tables(it.ctx(), c.ID, "kp_yok_boyle_db", ""); StatusOf(err) != 404 {
		t.Fatalf("olmayan veritabanı: %v", err)
	}
	tables, err := a.Tables(it.ctx(), c.ID, it.db, "")
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, x := range tables {
		types[x.Name] = x.Type
	}
	if types["kp_items"] != "table" || types["kp_v"] != "view" {
		t.Fatalf("tablolar: %+v", tables)
	}
	st, err := a.Structure(it.ctx(), c.ID, it.db, "", "kp_items")
	if err != nil {
		t.Fatal(err)
	}
	if !equal(st.PrimaryKey, []string{"id"}) || !st.Columns[0].Primary || !st.Columns[0].AutoIncrement || st.DDL == "" {
		t.Fatalf("yapı: %+v", st)
	}
	var note *ColumnInfo
	for i := range st.Columns {
		if st.Columns[i].Name == "note" {
			note = &st.Columns[i]
		}
	}
	if note == nil || note.Comment != "açıklama" || !note.Nullable || note.Default != nil {
		t.Fatalf("note sütunu: %+v", note)
	}
	hasIdx := false
	for _, ix := range st.Indexes {
		if ix.Name == "idx_name" && equal(ix.Columns, []string{"name"}) && !ix.Unique {
			hasIdx = true
		}
	}
	if !hasIdx {
		t.Fatalf("indeksler: %+v", st.Indexes)
	}
	cst, err := a.Structure(it.ctx(), c.ID, it.db, "", "kp_child")
	if err != nil {
		t.Fatal(err)
	}
	if len(cst.ForeignKeys) != 1 || cst.ForeignKeys[0].RefTable != "kp_items" || !equal(cst.ForeignKeys[0].RefColumns, []string{"id"}) ||
		cst.ForeignKeys[0].OnDelete != "CASCADE" || !equal(cst.ForeignKeys[0].Columns, []string{"item_id"}) {
		t.Fatalf("yabancı anahtar: %+v", cst.ForeignKeys)
	}
	if _, err := a.Structure(it.ctx(), c.ID, it.db, "", "kp_yok"); StatusOf(err) != 404 {
		t.Fatalf("olmayan tablo: %v", err)
	}
	if pg {
		if _, err := a.Structure(it.ctx(), c.ID, it.db, "kp_s", "t"); err != nil {
			t.Fatalf("şemadaki tablo: %v", err)
		}
		vst, err := a.Structure(it.ctx(), c.ID, it.db, "", "kp_v")
		if err != nil || !strings.Contains(vst.DDL, "CREATE VIEW") {
			t.Fatalf("görünüm DDL: %v %+v", err, vst)
		}
	}

	it.rows()
	it.writes()
	it.mixedCase()
	it.queries()
	it.export()
	it.readOnly(in)
	it.dumpImport()

	// ---- geçmiş ve kayıtlı sorgular ----
	h, _ := a.History(c.ID)
	if len(h) == 0 || len(h) > maxHistory {
		t.Fatalf("geçmiş: %d", len(h))
	}
	sv, err := a.AddSaved(c.ID, Saved{Name: "say", SQL: "SELECT COUNT(*) FROM kp_items", DB: it.db})
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := a.SavedList(c.ID); len(l) != 1 || l[0].ID != sv.ID {
		t.Fatalf("kayıtlı: %+v", l)
	}
	if err := a.DeleteSaved(c.ID, sv.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteSaved(c.ID, sv.ID); StatusOf(err) != 404 {
		t.Fatal("iki kez silme")
	}

	// havuz sınırı korunuyor mu
	for _, pool := range []string{"", it.db} {
		if d, _, err := a.Pools.Get(c.ID, pool); err == nil && d.Stats().OpenConnections > 3 {
			t.Fatalf("havuzda %d bağlantı", d.Stats().OpenConnections)
		}
	}

	// ---- temizlik + silme ----
	it.exec("DROP VIEW IF EXISTS kp_v; DROP TABLE IF EXISTS kp_child; DROP TABLE IF EXISTS kp_items; DROP TABLE IF EXISTS kp_nopk")
	histFile := filepath.Join(dataDir, "db", "hist-"+c.ID+".json")
	if _, err := os.Stat(histFile); err != nil {
		t.Fatal("geçmiş dosyası yok")
	}
	raw, _ := os.ReadFile(histFile)
	if strings.Contains(string(raw), in.Password) {
		t.Fatal("geçmişte bağlantı şifresi")
	}
	if _, err := a.St.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(histFile); !os.IsNotExist(err) {
		t.Fatal("bağlantı silinince geçmiş silinmedi")
	}
	if _, err := a.Tables(it.ctx(), c.ID, "", ""); StatusOf(err) != 404 {
		t.Fatal("silinen bağlantı")
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (it *itest) setup() {
	var vals []string
	for i := 0; i < 30; i++ {
		vals = append(vals, fmt.Sprintf("('ürün %02d', %d.10)", i, i))
	}
	many := "INSERT INTO kp_items (name, price) VALUES " + strings.Join(vals, ", ")
	if it.pg {
		it.exec(`DROP VIEW IF EXISTS kp_v; DROP TABLE IF EXISTS kp_child; DROP TABLE IF EXISTS kp_items; DROP TABLE IF EXISTS kp_nopk;
			DROP SCHEMA IF EXISTS kp_s CASCADE;
			CREATE TABLE kp_items (id SERIAL PRIMARY KEY, name VARCHAR(100) NOT NULL, price NUMERIC(10,2) DEFAULT 0,
				data BYTEA, created TIMESTAMPTZ DEFAULT now(), note TEXT, flag BOOLEAN DEFAULT false, meta JSONB);
			COMMENT ON COLUMN kp_items.note IS 'açıklama';
			CREATE INDEX idx_name ON kp_items (name);
			CREATE TABLE kp_child (id INT PRIMARY KEY, item_id INT REFERENCES kp_items(id) ON DELETE CASCADE);
			CREATE TABLE kp_nopk (a INT);
			INSERT INTO kp_nopk VALUES (1), (2);
			CREATE VIEW kp_v AS SELECT id, name FROM kp_items;
			CREATE SCHEMA kp_s; CREATE TABLE kp_s.t (id INT PRIMARY KEY, v TEXT); INSERT INTO kp_s.t VALUES (1, 'şema');
			CREATE OR REPLACE FUNCTION kp_f() RETURNS int AS $$ BEGIN RETURN 1; END; $$ LANGUAGE plpgsql;
			INSERT INTO kp_items (name, price, data, note, meta) VALUES ('elma', 1.50, '\xff00ff'::bytea, NULL, '{"a": 1}'),
				('armut%', 2.25, NULL, 'not', NULL), ('çilek_', 3, 'metin'::bytea, NULL, NULL);` + many)
		if it.scalar("SELECT kp_f()") != "1" {
			it.t.Fatal("dolar tırnaklı fonksiyon")
		}
		return
	}
	it.exec(`DROP VIEW IF EXISTS kp_v; DROP TABLE IF EXISTS kp_child; DROP TABLE IF EXISTS kp_items; DROP TABLE IF EXISTS kp_nopk;
		CREATE TABLE kp_items (id INT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(100) NOT NULL, price DECIMAL(10,2) DEFAULT 0,
			data BLOB NULL, created DATETIME DEFAULT CURRENT_TIMESTAMP, note TEXT NULL COMMENT 'açıklama', flag TINYINT(1) DEFAULT 0,
			meta JSON NULL, KEY idx_name (name)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
		CREATE TABLE kp_child (id INT PRIMARY KEY, item_id INT, CONSTRAINT fk_item FOREIGN KEY (item_id) REFERENCES kp_items(id) ON DELETE CASCADE) ENGINE=InnoDB;
		CREATE TABLE kp_nopk (a INT);
		INSERT INTO kp_nopk VALUES (1), (2);
		CREATE VIEW kp_v AS SELECT id, name FROM kp_items;
		-- yorum; içinde noktalı virgül
		INSERT INTO kp_items (name, price, data, note, meta) VALUES ('elma', 1.50, X'FF00FF', NULL, '{"a": 1}'),
			('armut%', 2.25, NULL, 'not', NULL), ('çilek_', 3, 'metin', NULL, NULL); # diyez yorumu
		` + many)
}

func (it *itest) rows() {
	t, a, id := it.t, it.a, it.id
	r, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_items", Page: 1, PageSize: 2, Sort: &SortSpec{Column: "id"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 2 || r.Total != 33 || r.TotalEstimated || !equal(r.PrimaryKey, []string{"id"}) || r.Columns[1].Name != "name" {
		t.Fatalf("satırlar: %+v", r)
	}
	if r.Rows[0][0] != "1" || r.Rows[0][1] != "elma" || r.Rows[0][2] != "1.50" {
		t.Fatalf("ilk satır: %#v", r.Rows[0])
	}
	if b, ok := r.Rows[0][3].(Bin); !ok || b.Size != 3 || b.B64 != "/wD/" {
		t.Fatalf("ikili değer: %#v", r.Rows[0][3])
	}
	if r.Rows[0][5] != nil {
		t.Fatalf("NULL: %#v", r.Rows[0][5])
	}
	if s, ok := r.Rows[0][4].(string); !ok || !strings.HasPrefix(s, "20") {
		t.Fatalf("zaman: %#v", r.Rows[0][4])
	}
	if s, ok := r.Rows[0][7].(string); !ok || !strings.Contains(s, `"a"`) {
		t.Fatalf("json: %#v", r.Rows[0][7])
	}
	// son sayfa, ters sıralama
	r, err = a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_items", Page: 4, PageSize: 10, Sort: &SortSpec{Column: "id", Desc: true}})
	if err != nil || len(r.Rows) != 3 || r.Rows[2][0] != "1" {
		t.Fatalf("son sayfa: %v %+v", err, r)
	}
	f := func(fs ...Filter) *RowsResp {
		t.Helper()
		r, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_items", Filters: fs})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := f(Filter{Column: "name", Op: "like", Value: json.RawMessage(`"%"`)}); r.Total != 1 || r.Rows[0][1] != "armut%" {
		t.Fatalf("LIKE %% kaçışı: %+v", r)
	}
	if r := f(Filter{Column: "name", Op: "like", Value: json.RawMessage(`"_"`)}); r.Total != 1 || r.Rows[0][1] != "çilek_" {
		t.Fatalf("LIKE _ kaçışı: %+v", r)
	}
	if r := f(Filter{Column: "name", Op: "like", Value: json.RawMessage(`"ELMA"`)}); r.Total != 1 {
		t.Fatalf("LIKE büyük/küçük harf: %+v", r)
	}
	if r := f(Filter{Column: "price", Op: ">=", Value: json.RawMessage(`"28"`)}); r.Total != 2 {
		t.Fatalf("sayısal karşılaştırma: %d", r.Total)
	}
	if r := f(Filter{Column: "id", Op: "=", Value: json.RawMessage(`2`)}); r.Total != 1 || r.Rows[0][1] != "armut%" {
		t.Fatalf("eşitlik: %+v", r)
	}
	if r := f(Filter{Column: "note", Op: "notnull"}); r.Total != 1 {
		t.Fatalf("notnull: %d", r.Total)
	}
	if r := f(Filter{Column: "name", Op: "=", Value: json.RawMessage(`"x' OR '1'='1"`)}); r.Total != 0 {
		t.Fatal("enjeksiyon denemesi satır döndürdü")
	}
	if _, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_items", Filters: []Filter{{Column: "name; DROP TABLE kp_items", Op: "null"}}}); StatusOf(err) != 400 {
		t.Fatalf("bilinmeyen sütun: %v", err)
	}
	if _, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_items", Sort: &SortSpec{Column: "id DESC; --"}}); StatusOf(err) != 400 {
		t.Fatalf("bilinmeyen sıralama: %v", err)
	}
	if _, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_items`; DROP TABLE kp_items; --"}); StatusOf(err) != 404 {
		t.Fatalf("tablo adı enjeksiyonu: %v", err)
	}
	if r, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_items", PageSize: 100000}); err != nil || len(r.Rows) != 33 {
		t.Fatalf("sayfa sınırı: %v", err)
	}
	if r, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Table: "kp_v"}); err != nil || r.Total != 33 || len(r.PrimaryKey) != 0 {
		t.Fatalf("görünüm satırları: %v %+v", err, r)
	}
	if it.pg {
		if r, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Schema: "kp_s", Table: "t"}); err != nil || r.Rows[0][1] != "şema" {
			t.Fatalf("şema satırları: %v %+v", err, r)
		}
	}
}

func (it *itest) writes() {
	t, a, id := it.t, it.a, it.id
	w := func(req RowWriteReq) (int64, error) {
		req.DB = it.db
		if req.Table == "" {
			req.Table = "kp_items"
		}
		return a.WriteRow(it.ctx(), id, req)
	}
	n, err := w(RowWriteReq{Action: "insert", Values: map[string]json.RawMessage{"name": json.RawMessage(`"yeni 'satır'"`), "price": json.RawMessage(`9.99`), "note": json.RawMessage(`null`), "flag": json.RawMessage(`true`)}})
	if err != nil || n != 1 {
		t.Fatalf("ekleme: %v %d", err, n)
	}
	newID := fmt.Sprint(it.scalar("SELECT MAX(id) FROM kp_items"))
	key := map[string]json.RawMessage{"id": json.RawMessage(`"` + newID + `"`)}
	if n, err := w(RowWriteReq{Action: "update", Key: key, Values: map[string]json.RawMessage{"price": json.RawMessage(`"10.5"`), "note": json.RawMessage(`"düzenlendi"`)}}); err != nil || n != 1 {
		t.Fatalf("güncelleme: %v %d", err, n)
	}
	// aynı değerle güncelleme de 1 satır saymalı (MySQL clientFoundRows)
	if n, err := w(RowWriteReq{Action: "update", Key: key, Values: map[string]json.RawMessage{"price": json.RawMessage(`"10.5"`)}}); err != nil || n != 1 {
		t.Fatalf("değişmeyen güncelleme: %v %d", err, n)
	}
	if v := it.scalar("SELECT note FROM kp_items WHERE id = " + newID); v != "düzenlendi" {
		t.Fatalf("güncellenen değer: %v", v)
	}
	if _, err := w(RowWriteReq{Action: "update", Key: map[string]json.RawMessage{}, Values: map[string]json.RawMessage{"price": json.RawMessage(`1`)}}); StatusOf(err) != 400 {
		t.Fatalf("eksik anahtar: %v", err)
	}
	if _, err := w(RowWriteReq{Action: "update", Key: map[string]json.RawMessage{"id": json.RawMessage(`1`), "name": json.RawMessage(`"elma"`)}, Values: map[string]json.RawMessage{"price": json.RawMessage(`1`)}}); StatusOf(err) != 400 {
		t.Fatalf("fazla anahtar: %v", err)
	}
	if _, err := w(RowWriteReq{Action: "update", Key: key, Values: map[string]json.RawMessage{"yok": json.RawMessage(`1`)}}); StatusOf(err) != 400 {
		t.Fatalf("bilinmeyen sütun: %v", err)
	}
	if _, err := w(RowWriteReq{Action: "delete", Table: "kp_nopk", Key: map[string]json.RawMessage{"a": json.RawMessage(`1`)}}); StatusOf(err) != 400 {
		t.Fatalf("birincil anahtarsız tablo: %v", err)
	}
	if _, err := w(RowWriteReq{Action: "insert", Table: "kp_v", Values: map[string]json.RawMessage{"name": json.RawMessage(`"x"`)}}); StatusOf(err) != 400 {
		t.Fatalf("görünüme yazma: %v", err)
	}
	if _, err := w(RowWriteReq{Action: "truncate"}); StatusOf(err) != 400 {
		t.Fatal("geçersiz işlem")
	}
	if n, err := w(RowWriteReq{Action: "delete", Key: key}); err != nil || n != 1 {
		t.Fatalf("silme: %v %d", err, n)
	}
	if _, err := w(RowWriteReq{Action: "delete", Key: key}); StatusOf(err) != 404 {
		t.Fatalf("olmayan satır: %v", err)
	}
	if n := it.scalar("SELECT COUNT(*) FROM kp_items"); n != "33" {
		t.Fatalf("satır sayısı: %v", n)
	}
}

func (it *itest) queries() {
	t, a, id := it.t, it.a, it.id
	r := it.exec("SELECT 1 AS a; SELECT name FROM kp_items ORDER BY id LIMIT 2; UPDATE kp_items SET note = 'x;y' WHERE id = 1")
	if len(r.Results) != 3 || (*r.Results[1].Rows)[1][0] != "armut%" || r.Results[2].Affected == nil || *r.Results[2].Affected != 1 || r.Results[0].Columns[0].Name != "a" {
		t.Fatalf("çoklu sonuç: %+v", r)
	}
	resp, _, err := a.Query(it.ctx(), id, QueryReq{DB: it.db, SQL: "SELECT * FROM kp_items", MaxRows: 5})
	if err != nil || !resp.Results[0].Truncated || len(*resp.Results[0].Rows) != 5 {
		t.Fatalf("satır sınırı: %v", err)
	}
	if !it.pg {
		// birden fazla sonuç kümesi döndüren prosedür: her küme ayrı sonuç
		it.exec("DROP PROCEDURE IF EXISTS kp_two")
		it.exec("DELIMITER $$\nCREATE PROCEDURE kp_two()\nBEGIN\n  SELECT 1 AS a;\n  SELECT 2 AS b, 3 AS c;\nEND$$\nDELIMITER ;\nSELECT 1")
		r := it.exec("CALL kp_two()")
		if len(r.Results) < 2 || r.Results[1].Columns[0].Name != "b" || len(r.Results[1].Columns) != 2 {
			t.Fatalf("prosedürün ikinci sonucu gelmedi: %+v", r.Results)
		}
		it.exec("DROP PROCEDURE kp_two")
	}
	full := "SELECT 1;\nSELECT * FROM\n  kp_yok_tablo"
	_, _, err = a.Query(it.ctx(), id, QueryReq{DB: it.db, SQL: full})
	var qe *QueryError
	if !errors.As(err, &qe) || len(qe.Results) != 1 || !strings.Contains(qe.Statement, "kp_yok_tablo") {
		t.Fatalf("sorgu hatası: %#v", err)
	}
	if it.pg && (qe.Position == nil || *qe.Position != strings.Index(full, "kp_yok_tablo")) {
		t.Fatalf("hata konumu: %v", qe.Position)
	}
	_, _, err = a.Query(it.ctx(), id, QueryReq{DB: it.db, SQL: "SELECT 1;\nSELEC 2"})
	if !errors.As(err, &qe) || qe.Position == nil || *qe.Position < 10 {
		t.Fatalf("sözdizimi hatası konumu: %#v", err)
	}
	// oturum durumu sonraki isteğe sızmamalı
	if it.pg {
		it.exec("SET search_path TO kp_s")
		if v := it.scalar("SHOW search_path"); strings.Contains(fmt.Sprint(v), "kp_s") {
			t.Fatalf("search_path sızdı: %v", v)
		}
		resp, _, err := a.Query(it.ctx(), id, QueryReq{DB: it.db, Schema: "kp_s", SQL: "SELECT v FROM t"})
		if err != nil || (*resp.Results[0].Rows)[0][0] != "şema" {
			t.Fatalf("şema parametresi: %v", err)
		}
		it.exec("BEGIN; UPDATE kp_items SET note = 'yarım' WHERE id = 1")
		if v := it.scalar("SELECT note FROM kp_items WHERE id = 1"); v != "x;y" {
			t.Fatalf("açık işlem sızdı: %v", v)
		}
	} else {
		it.exec("SET @kp = 5; USE mysql")
		if v := it.scalar("SELECT @kp"); v != nil {
			t.Fatalf("oturum değişkeni sızdı: %v", v)
		}
		if v := it.scalar("SELECT DATABASE()"); v != it.db {
			t.Fatalf("USE sızdı: %v", v)
		}
		it.exec("START TRANSACTION; UPDATE kp_items SET note = 'yarım' WHERE id = 1")
		if v := it.scalar("SELECT note FROM kp_items WHERE id = 1"); v != "x;y" {
			t.Fatalf("açık işlem sızdı: %v", v)
		}
	}
	if _, _, err := a.Query(it.ctx(), id, QueryReq{DB: it.db, SQL: "  -- sadece yorum\n"}); StatusOf(err) != 400 {
		t.Fatal("boş sorgu")
	}
	// zaman aşımı/iptal
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	sleep := "SELECT SLEEP(10)"
	if it.pg {
		sleep = "SELECT pg_sleep(10)"
	}
	start := time.Now()
	if _, _, err := a.Query(ctx, id, QueryReq{DB: it.db, SQL: sleep}); err == nil || time.Since(start) > 6*time.Second {
		t.Fatalf("iptal çalışmadı: %v %v", err, time.Since(start))
	}
}

func (it *itest) export() {
	t, a, id := it.t, it.a, it.id
	run := func(req ExportReq) (string, string, bool, error) {
		var buf bytes.Buffer
		var name string
		req.DB = it.db
		started, err := a.Export(it.ctx(), id, req, func(fn, ct string) io.Writer { name = fn; return &buf })
		return buf.String(), name, started, err
	}
	out, name, _, err := run(ExportReq{Table: "kp_items", Format: "csv"})
	if err != nil || !strings.HasPrefix(name, "kp_items-") || !strings.HasSuffix(name, ".csv") {
		t.Fatalf("csv: %v %s", err, name)
	}
	recs, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(out, "\ufeff"))).ReadAll()
	if err != nil || len(recs) != 34 || recs[0][0] != "id" || recs[1][1] != "elma" || recs[1][3] != "/wD/" {
		t.Fatalf("csv içerik: %v %v", err, recs[:2])
	}
	out, _, _, err = run(ExportReq{SQL: "SELECT id, name, data FROM kp_items ORDER BY id LIMIT 3", Format: "json"})
	var js []map[string]any
	if err != nil || json.Unmarshal([]byte(out), &js) != nil || len(js) != 3 || js[0]["name"] != "elma" {
		t.Fatalf("json: %v %s", err, out)
	}
	if bin, ok := js[0]["data"].(map[string]any); !ok || bin["size"] != float64(3) {
		t.Fatalf("json ikili: %#v", js[0]["data"])
	}
	for _, bad := range []string{"DELETE FROM kp_items", "SELECT 1; SELECT 2", "UPDATE kp_items SET note = 'x' WHERE id = 1"} {
		if _, _, started, err := run(ExportReq{SQL: bad, Format: "csv"}); err == nil || started {
			t.Fatalf("dışa aktarmada %q kabul edildi", bad)
		}
	}
	if _, _, _, err := run(ExportReq{Table: "kp_items", Format: "xml"}); StatusOf(err) != 400 {
		t.Fatal("biçim")
	}
}

func (it *itest) readOnly(in dbconn.Input) {
	t, a := it.t, it.a
	in.Name, in.ReadOnly = "salt okunur", true
	ro, err := a.St.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	ctx := it.ctx()
	for _, q := range []string{"INSERT INTO kp_items (name) VALUES ('x')", "CREATE TABLE kp_ro (a int)", "SELECT 1; COMMIT; DELETE FROM kp_nopk WHERE a = 1",
		"SET SESSION TRANSACTION READ WRITE", "SET SESSION CHARACTERISTICS AS TRANSACTION READ WRITE",
		"SELECT pg_terminate_backend(1)", "SELECT SLEEP(1)"} {
		if _, _, err := a.Query(ctx, ro.ID, QueryReq{DB: it.db, SQL: q, Confirm: true}); err == nil {
			t.Fatalf("salt okunurda çalıştı: %s", q)
		}
	}
	// izin listesi atlansa bile veritabanı düzeyinde engellenmeli
	for _, q := range []string{"INSERT INTO kp_items (name) VALUES ('x')", "CREATE TABLE kp_ro (a int)"} {
		_, err := a.runStatements(ctx, ro.ID, QueryReq{DB: it.db}, Split(q, it.pg), 10)
		if err == nil || !strings.Contains(err.Error(), "Sadece okuma") {
			t.Fatalf("veritabanı düzeyinde salt okunur değil (%s): %v", q, err)
		}
	}
	if n := it.scalar("SELECT COUNT(*) FROM kp_items"); n != "33" {
		t.Fatalf("salt okunur bağlantı veri değiştirdi: %v", n)
	}
	roSQL := "SELECT COUNT(*) FROM kp_items; SHOW TABLES; USE " + it.db
	if it.pg {
		roSQL = "SELECT COUNT(*) FROM kp_items; SHOW search_path; EXPLAIN SELECT 1"
	}
	resp, _, err := a.Query(ctx, ro.ID, QueryReq{DB: it.db, SQL: roSQL})
	if err != nil || len(resp.Results) == 0 {
		t.Fatalf("salt okunur SELECT: %v", err)
	}
	if _, err := a.Rows(ctx, ro.ID, RowsReq{DB: it.db, Table: "kp_items"}); err != nil {
		t.Fatalf("salt okunur satırlar: %v", err)
	}
	if _, err := a.WriteRow(ctx, ro.ID, RowWriteReq{DB: it.db, Table: "kp_items", Action: "insert"}); err != ErrReadOnly {
		t.Fatalf("salt okunur satır yazma: %v", err)
	}
	if _, err := a.Import(ctx, ro.ID, it.db, strings.NewReader("SELECT 1;"), false); err != ErrReadOnly {
		t.Fatalf("salt okunur içe aktarma: %v", err)
	}
	var buf bytes.Buffer
	if _, err := a.Export(ctx, ro.ID, ExportReq{DB: it.db, SQL: "SELECT * FROM kp_items", Format: "csv"}, func(string, string) io.Writer { return &buf }); err != nil {
		t.Fatalf("salt okunur dışa aktarma: %v", err)
	}
	a.St.Delete(ro.ID)
}

func (it *itest) dumpImport() {
	t, a, id := it.t, it.a, it.id
	if !Tools()[map[bool]string{true: "pg_dump", false: "mysqldump"}[it.pg]] {
		t.Log("döküm aracı yok; döküm testi atlandı")
		return
	}
	dump := func(db, table string) string {
		var buf bytes.Buffer
		var name string
		_, err := a.Dump(it.ctx(), id, db, "", table, func(fn string) io.Writer { name = fn; return &buf })
		if err != nil {
			t.Fatalf("döküm: %v", err)
		}
		if !strings.HasSuffix(name, ".sql") {
			t.Fatalf("dosya adı: %s", name)
		}
		return buf.String()
	}
	whole := dump(it.db, "")
	if !strings.Contains(whole, "kp_items") || !strings.Contains(whole, "kp_child") {
		t.Fatal("tam döküm eksik")
	}
	one := dump(it.db, "kp_items")
	if !strings.Contains(one, "kp_items") || strings.Contains(one, "CREATE TABLE `kp_child`") || strings.Contains(one, "CREATE TABLE public.kp_child") {
		t.Fatal("tablo dökümü")
	}
	if _, err := a.Dump(it.ctx(), id, it.db, "", "kp_yok", func(string) io.Writer { return io.Discard }); StatusOf(err) != 404 {
		t.Fatalf("olmayan tablo dökümü: %v", err)
	}

	// kp_import veritabanına içe aktar
	if it.pg {
		it.exec("DROP DATABASE IF EXISTS kp_import WITH (FORCE); CREATE DATABASE kp_import")
	} else {
		it.exec("DROP DATABASE IF EXISTS kp_import; CREATE DATABASE kp_import")
	}
	res, err := a.Import(it.ctx(), id, "kp_import", strings.NewReader(whole), false)
	if err != nil || !res.OK {
		t.Fatalf("içe aktarma: %v %+v", err, res)
	}
	count := func() any {
		resp, _, err := a.Query(it.ctx(), id, QueryReq{DB: "kp_import", SQL: "SELECT COUNT(*) FROM kp_items"})
		if err != nil {
			t.Fatalf("içe aktarılan: %v", err)
		}
		return (*resp.Results[0].Rows)[0][0]
	}
	if n := count(); n != "33" {
		t.Fatalf("içe aktarılan satır: %v", n)
	}
	// gzip ile tekrar (DROP ... IF EXISTS sayesinde üzerine yazar)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte(whole)) // tam döküm: PG --clean, FK bağımlılıklarını da sırayla düşürür
	zw.Close()
	if res, err := a.Import(it.ctx(), id, "kp_import", &gz, true); err != nil || !res.OK {
		t.Fatalf("gzip içe aktarma: %v %+v", err, res)
	}
	if n := count(); n != "33" {
		t.Fatalf("gzip sonrası satır: %v", n)
	}
	// hatalı SQL: ok=false ve çıktı
	res, err = a.Import(it.ctx(), id, "kp_import", strings.NewReader("CREATE TABLE kp_ok (a int);\nTHIS IS NOT SQL;\nCREATE TABLE kp_after (a int);"), false)
	if err != nil || res.OK || res.Output == "" || res.Error == "" {
		t.Fatalf("hatalı içe aktarma: %v %+v", err, res)
	}
	if _, err := a.Import(it.ctx(), id, "kp_import", strings.NewReader("not gzip"), true); StatusOf(err) != 400 {
		t.Fatalf("bozuk gzip: %v", err)
	}
	if _, err := a.Import(it.ctx(), id, "kp_yok_db", strings.NewReader("SELECT 1;"), false); StatusOf(err) != 404 {
		t.Fatalf("olmayan veritabanı: %v", err)
	}
	// geçici seçenek dosyaları silinmiş olmalı
	if ents, _ := os.ReadDir(filepath.Join(a.St.Dir(), "tmp")); len(ents) != 0 {
		t.Fatalf("geçici dosya kaldı: %v", ents)
	}
	a.Pools.Drop(id)
	if it.pg {
		it.exec("DROP DATABASE IF EXISTS kp_import WITH (FORCE)")
	} else {
		it.exec("DROP DATABASE IF EXISTS kp_import")
	}
}

// mixedCase: büyük harfli tablo/sütun adları (EF Core gibi araçların ürettiği "Id", "Title")
// birincil anahtar, sıralama, filtre ve satır yazmada iki kez tırnaklanmamalı.
func (it *itest) mixedCase() {
	t, a, id := it.t, it.a, it.id
	q := func(s string) string {
		if it.pg {
			return `"` + s + `"`
		}
		return "`" + s + "`"
	}
	it.exec("DROP TABLE IF EXISTS " + q("KpNotes"))
	auto := "INT AUTO_INCREMENT PRIMARY KEY"
	if it.pg {
		auto = "SERIAL PRIMARY KEY"
	}
	it.exec("CREATE TABLE " + q("KpNotes") + " (" + q("Id") + " " + auto + ", " + q("Title") + " VARCHAR(50) NOT NULL)")
	it.exec("INSERT INTO " + q("KpNotes") + " (" + q("Title") + ") VALUES ('b'), ('a')")
	defer it.exec("DROP TABLE IF EXISTS " + q("KpNotes"))
	st, err := a.Structure(it.ctx(), id, it.db, it.schema(), "KpNotes")
	if err != nil || !equal(st.PrimaryKey, []string{"Id"}) || len(st.Indexes) == 0 || !equal(st.Indexes[0].Columns, []string{"Id"}) {
		t.Fatalf("büyük harfli yapı: %v %+v", err, st)
	}
	r, err := a.Rows(it.ctx(), id, RowsReq{DB: it.db, Schema: it.schema(), Table: "KpNotes", Page: 1, PageSize: 10,
		Sort: &SortSpec{Column: "Title"}, Filters: []Filter{{Column: "Id", Op: ">", Value: json.RawMessage(`"0"`)}}})
	if err != nil || len(r.Rows) != 2 || !equal(r.PrimaryKey, []string{"Id"}) {
		t.Fatalf("büyük harfli satırlar: %v %+v", err, r)
	}
	n, err := a.WriteRow(it.ctx(), id, RowWriteReq{DB: it.db, Schema: it.schema(), Table: "KpNotes", Action: "update",
		Key: map[string]json.RawMessage{"Id": json.RawMessage(`"1"`)}, Values: map[string]json.RawMessage{"Title": json.RawMessage(`"c"`)}})
	if err != nil || n != 1 {
		t.Fatalf("büyük harfli güncelleme: %v %d", err, n)
	}
}

func (it *itest) schema() string {
	if it.pg {
		return "public"
	}
	return ""
}
