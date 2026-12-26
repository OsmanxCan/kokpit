package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/dbapp"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"

	"github.com/OsmanxCan/kokpit/internal/testdb"
)

// HTTP işleyicileri üzerinden uçtan uca test (KOKPIT_TEST_MYSQL yoksa atlanır).
func TestDBHandlersMySQL(t *testing.T) {
	dsn := testdb.DSN(t, "KOKPIT_TEST_MYSQL")
	if dsn == "" {
		t.Skip("KOKPIT_TEST_MYSQL ayarlı değil")
	}
	u, _ := url.Parse(dsn)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	db := strings.TrimPrefix(u.Path, "/")

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	app, err := dbapp.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	s := &Server{st: st, DB: app}

	call := func(h http.HandlerFunc, method, target string, body any, pathVals ...string) *httptest.ResponseRecorder {
		var rd *bytes.Reader
		if b, ok := body.([]byte); ok {
			rd = bytes.NewReader(b)
		} else {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		r := httptest.NewRequest(method, target, rd)
		// işleyiciler doğrudan çağrılıyor: dbRoute'un koyacağı yönetici yetkisi (yoksa varsayılan ret)
		r = r.WithContext(context.WithValue(r.Context(), ctxKey("db"), &dbAccess{role: roles.Builtins()[0], level: roles.Manage}))
		for i := 0; i+1 < len(pathVals); i += 2 {
			r.SetPathValue(pathVals[i], pathVals[i+1])
		}
		rec := httptest.NewRecorder()
		h(rec, r)
		return rec
	}

	// bağlantı oluştur: yanıtta şifre olmamalı
	rec := call(s.handleDBConnCreate, "POST", "/api/db/connections", map[string]any{"name": "http", "engine": "mariadb",
		"host": u.Hostname(), "port": port, "user": u.User.Username(), "password": pw, "database": db, "tls": "prefer"})
	if rec.Code != 200 || strings.Contains(rec.Body.String(), pw) {
		t.Fatalf("oluştur: %d %s", rec.Code, rec.Body)
	}
	var c struct {
		ID          string `json:"id"`
		PasswordSet bool   `json:"passwordSet"`
	}
	json.Unmarshal(rec.Body.Bytes(), &c)
	if !c.PasswordSet {
		t.Fatal("passwordSet")
	}
	if rec := call(s.handleDBConns, "GET", "/api/db/connections", nil); strings.Contains(rec.Body.String(), pw) {
		t.Fatal("listede şifre")
	}

	// id ile test (şifre kayıtlı olandan); sunucu değişince şifre yeniden istenir
	rec = call(s.handleDBTest, "POST", "/api/db/test", map[string]any{"id": c.ID})
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test: %s", rec.Body)
	}
	if rec := call(s.handleDBTest, "POST", "/api/db/test", map[string]any{"id": c.ID, "host": "203.0.113.9"}); rec.Code != 400 {
		t.Fatalf("başka sunucuya kayıtlı şifre gönderildi: %d %s", rec.Code, rec.Body)
	}

	q := func(sql string, confirm bool) *httptest.ResponseRecorder {
		return call(s.handleDBQuery, "POST", "/q", map[string]any{"db": db, "sql": sql, "confirm": confirm}, "id", c.ID)
	}
	if rec := q("DROP TABLE IF EXISTS kp_http", false); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"needsConfirm":{"reasons":[`) || strings.Contains(rec.Body.String(), "results") {
		t.Fatalf("needsConfirm: %s", rec.Body)
	}
	if rec := q("DROP TABLE IF EXISTS kp_http; CREATE TABLE kp_http (id INT PRIMARY KEY, v VARCHAR(20)); CREATE USER IF NOT EXISTS 'kp_tmp'@'localhost' IDENTIFIED BY 'cokgizli'; DROP USER 'kp_tmp'@'localhost'", true); rec.Code != 200 {
		t.Fatalf("kurulum: %s", rec.Body)
	}
	if rec := q("SELECT * FROM kp_http", false); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"rows":[]`) || !strings.Contains(rec.Body.String(), `"columns":[`) {
		t.Fatalf("boş sonuç: %s", rec.Body)
	}
	if rec := q("SELECT 1;\nSELECT * FROM kp_yok", false); rec.Code != 400 || !strings.Contains(rec.Body.String(), `"statement":"SELECT * FROM kp_yok"`) || !strings.Contains(rec.Body.String(), `"results":[`) {
		t.Fatalf("sorgu hatası: %s", rec.Body)
	}

	// içe aktarma (multipart)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "veri.sql")
	fw.Write([]byte("INSERT INTO kp_http VALUES (1, 'bir'), (2, 'iki');"))
	mw.Close()
	imp := func(target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", target, bytes.NewReader(mp.Bytes()))
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.SetPathValue("id", c.ID)
		rec := httptest.NewRecorder()
		s.handleDBImport(rec, r)
		return rec
	}
	if rec := imp("/i?db=" + db); rec.Code != 400 {
		t.Fatalf("onaysız içe aktarma: %d", rec.Code)
	}
	if rec := imp("/i?confirm=1&db=" + db); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("içe aktarma: %d %s", rec.Code, rec.Body)
	}

	// satırlar ve satır yazma
	rec = call(s.handleDBRows, "POST", "/r", map[string]any{"db": db, "table": "kp_http"}, "id", c.ID)
	if !strings.Contains(rec.Body.String(), `"rows":[["1","bir"],["2","iki"]]`) || !strings.Contains(rec.Body.String(), `"total":2`) {
		t.Fatalf("satırlar: %s", rec.Body)
	}
	rec = call(s.handleDBRow, "POST", "/w", map[string]any{"db": db, "table": "kp_http", "action": "update", "key": map[string]any{"id": 2}, "values": map[string]any{"v": "İKİ"}}, "id", c.ID)
	if rec.Body.String() != "{\"affected\":1,\"ok\":true}\n" {
		t.Fatalf("satır yazma: %s", rec.Body)
	}

	// dışa aktarma ve döküm başlıkları
	rec = call(s.handleDBExport, "POST", "/e", map[string]any{"db": db, "table": "kp_http", "format": "json"}, "id", c.ID)
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment; filename=kp_http-") || !strings.Contains(rec.Body.String(), `"v":"İKİ"`) {
		t.Fatalf("dışa aktarma: %q %s", cd, rec.Body)
	}
	if rec := call(s.handleDBExport, "POST", "/e", map[string]any{"db": db, "sql": "DELETE FROM kp_http", "format": "csv"}, "id", c.ID); rec.Code != 400 || rec.Header().Get("Content-Disposition") != "" {
		t.Fatalf("dışa aktarmada silme: %d", rec.Code)
	}
	if dbapp.Tools()["mysqldump"] {
		r := httptest.NewRequest("GET", "/d?db="+db+"&table=kp_http", nil)
		r.SetPathValue("id", c.ID)
		rec = httptest.NewRecorder()
		s.handleDBDump(rec, r)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "CREATE TABLE `kp_http`") || !strings.Contains(rec.Header().Get("Content-Type"), "application/sql") {
			t.Fatalf("döküm: %d %s", rec.Code, rec.Body.String()[:min(300, rec.Body.Len())])
		}
	}
	if rec := call(s.handleDBHistory, "GET", "/h", nil, "id", c.ID); !strings.Contains(rec.Body.String(), "kp_http") || strings.Contains(rec.Body.String(), "cokgizli") {
		t.Fatalf("geçmiş: %s", rec.Body)
	}

	q("DROP TABLE IF EXISTS kp_http", true)
	if rec := call(s.handleDBConnDelete, "DELETE", "/c", nil, "id", c.ID); rec.Code != 200 {
		t.Fatal(rec.Body)
	}

	// denetim kaydı: bağlantı, değiştirici sorgular (şifre gizli), içe aktarma, satır yazma; saf SELECT yok
	acts := map[string]int{}
	for _, e := range st.AuditList(1000) {
		acts[e.Action]++
		if strings.Contains(e.Detail, pw) || strings.Contains(e.Detail, "cokgizli") {
			t.Fatalf("denetim kaydında şifre: %+v", e)
		}
		if e.Action == "veritabanı sorgu" && strings.HasPrefix(e.Detail, "SELECT") {
			t.Fatalf("saf SELECT denetime yazıldı: %+v", e)
		}
	}
	for _, a := range []string{"veritabanı bağlantısı ekle", "veritabanı bağlantısı sil", "veritabanı sorgu", "veritabanı içe aktar", "veritabanı satır düzenle"} {
		if acts[a] == 0 {
			t.Errorf("denetimde yok: %s (%v)", a, acts)
		}
	}
	if acts["veritabanı sorgu"] != 2 {
		t.Errorf("değiştirici sorgu sayısı: %d", acts["veritabanı sorgu"])
	}
}
