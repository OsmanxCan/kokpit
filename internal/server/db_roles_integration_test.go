package server

import (
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

// Özel rolün Database bağlantı filtresi ve izin seviyeleri, gerçek veritabanıyla
// (KOKPIT_TEST_MYSQL / KOKPIT_TEST_PG yoksa atlanır).
func TestDBRolePermissionsIntegration(t *testing.T) {
	for _, c := range []struct{ env, engine string }{{"KOKPIT_TEST_MYSQL", "mariadb"}, {"KOKPIT_TEST_PG", "postgres"}} {
		t.Run(c.engine, func(t *testing.T) {
			dsn := os.Getenv(c.env)
			if dsn == "" {
				t.Skip(c.env + " ayarlı değil")
			}
			u, _ := url.Parse(dsn)
			pw, _ := u.User.Password()
			port, _ := strconv.Atoi(u.Port())
			db := strings.TrimPrefix(u.Path, "/")
			e := newTestEnv(t)
			e.setWorkspace(true)
			in := dbconn.Input{Name: "izinli", Engine: c.engine, Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw, Database: db, TLS: "off"}
			if c.engine == "postgres" {
				in.TLS = "prefer"
			}
			allowed, err := e.s.DB.St.Create(in)
			if err != nil {
				t.Fatal(err)
			}
			in.Name = "gizli"
			hidden, _ := e.s.DB.St.Create(in)

			viewRole, err := e.s.Roles.Create(roles.Input{Name: "Okuyucu", Apps: map[string]roles.Level{"database": roles.View}, DBConnections: []string{allowed.ID}}, e.s.connExists)
			if err != nil {
				t.Fatal(err)
			}
			e.addUser("okur", viewRole.ID)
			e.addUser("root", roles.Admin)
			v := e.login("okur")
			admin := e.login("root")

			// admin bir tablo hazırlar
			tbl := "kokpit_role_test"
			e.do("POST", "/api/db/"+allowed.ID+"/query", admin, map[string]any{"sql": "DROP TABLE IF EXISTS " + tbl, "confirm": true})
			if r := e.do("POST", "/api/db/"+allowed.ID+"/query", admin, map[string]any{"sql": "CREATE TABLE " + tbl + " (id int primary key, ad varchar(20))", "confirm": true}); r.Code != 200 {
				t.Fatalf("admin create: %d %s", r.Code, r.Body)
			}
			defer e.do("POST", "/api/db/"+allowed.ID+"/query", admin, map[string]any{"sql": "DROP TABLE IF EXISTS " + tbl, "confirm": true})
			e.do("POST", "/api/db/"+allowed.ID+"/query", admin, map[string]any{"sql": "INSERT INTO " + tbl + " VALUES (1, 'gizli-admin-sorgusu')"})

			// liste filtreli; başka bağlantı her uçta 404
			var list []dbconn.Conn
			if r := e.do("GET", "/api/db/connections", v, nil); r.json(&list) != nil || len(list) != 1 || list[0].ID != allowed.ID {
				t.Fatalf("list: %s", r.Body)
			}
			for _, rt := range [][3]string{
				{"GET", "/api/db/" + hidden.ID + "/databases", ""}, {"GET", "/api/db/" + hidden.ID + "/tables", ""},
				{"POST", "/api/db/" + hidden.ID + "/rows", `{"table":"` + tbl + `"}`},
				{"POST", "/api/db/" + hidden.ID + "/query", `{"sql":"SELECT 1"}`},
				{"POST", "/api/db/" + hidden.ID + "/export", `{"format":"csv","sql":"SELECT 1"}`},
				{"GET", "/api/db/" + hidden.ID + "/dump", ""}, {"GET", "/api/db/" + hidden.ID + "/history", ""},
			} {
				var body any
				if rt[2] != "" {
					body = []byte(rt[2])
				}
				if r := e.do(rt[0], rt[1], v, body); r.Code != 404 {
					t.Errorf("%s %s → %d", rt[0], rt[1], r.Code)
				}
			}

			// görüntüle: okuma çalışır, yazma reddedilir
			if r := e.do("GET", "/api/db/"+allowed.ID+"/databases", v, nil); r.Code != 200 {
				t.Fatalf("databases: %d %s", r.Code, r.Body)
			}
			if r := e.do("POST", "/api/db/"+allowed.ID+"/query", v, map[string]any{"sql": "SELECT ad FROM " + tbl}); r.Code != 200 || !strings.Contains(string(r.Body), "gizli-admin-sorgusu") {
				t.Fatalf("select: %d %s", r.Code, r.Body)
			}
			if r := e.do("POST", "/api/db/"+allowed.ID+"/export", v, map[string]any{"format": "csv", "sql": "SELECT ad FROM " + tbl}); r.Code != 200 {
				t.Fatalf("export: %d %s", r.Code, r.Body)
			}
			for _, q := range []string{"UPDATE " + tbl + " SET ad='x'", "DELETE FROM " + tbl, "DROP TABLE " + tbl} {
				if r := e.do("POST", "/api/db/"+allowed.ID+"/query", v, map[string]any{"sql": q, "confirm": true}); r.Code != 403 {
					t.Errorf("viewer %q → %d %s", q, r.Code, r.Body)
				}
			}
			if r := e.do("POST", "/api/db/"+allowed.ID+"/row", v, map[string]any{"table": tbl, "action": "delete", "key": map[string]any{"id": 1}}); r.Code != 403 {
				t.Errorf("viewer row delete → %d", r.Code)
			}
			if c.engine == "postgres" {
				// okuma görünümlü yazma (EXPLAIN ANALYZE çalıştırır): salt okunur işlem engeller
				r := e.do("POST", "/api/db/"+allowed.ID+"/query", v, map[string]any{"sql": "EXPLAIN ANALYZE DELETE FROM " + tbl, "confirm": true})
				if r.Code == 200 {
					t.Errorf("EXPLAIN ANALYZE DELETE allowed for viewer: %s", r.Body)
				}
			}
			var cnt struct {
				Results []struct{ Rows [][]any }
			}
			e.do("POST", "/api/db/"+allowed.ID+"/query", admin, map[string]any{"sql": "SELECT count(*) FROM " + tbl}).json(&cnt)
			if len(cnt.Results) != 1 || len(cnt.Results[0].Rows) != 1 || toInt(cnt.Results[0].Rows[0][0]) != 1 {
				t.Fatalf("row was modified by viewer: %+v", cnt)
			}

			// geçmiş: görüntüleyen sadece kendi sorgularını görür
			if r := e.do("GET", "/api/db/"+allowed.ID+"/history", v, nil); strings.Contains(string(r.Body), "INSERT INTO") || !strings.Contains(string(r.Body), "SELECT ad") {
				t.Fatalf("history leak: %s", r.Body)
			}
			if r := e.do("GET", "/api/db/"+allowed.ID+"/history", admin, nil); !strings.Contains(string(r.Body), "INSERT INTO") {
				t.Fatalf("admin history: %s", r.Body)
			}

			// rol düzenle'ye yükseltilince yazma çalışır (oturum açıkken, yeni girişe gerek yok)
			if _, err := e.s.Roles.Update(viewRole.ID, roles.Input{Name: "Okuyucu", Apps: map[string]roles.Level{"database": roles.Edit}, DBConnections: []string{allowed.ID}}, e.s.connExists); err != nil {
				t.Fatal(err)
			}
			if r := e.do("POST", "/api/db/"+allowed.ID+"/query", v, map[string]any{"sql": "UPDATE " + tbl + " SET ad='degisti'"}); r.Code != 200 {
				t.Fatalf("editor update: %d %s", r.Code, r.Body)
			}
			// bağlantı yönetimi hâlâ yok
			if r := e.do("DELETE", "/api/db/connections/"+allowed.ID, v, nil); r.Code != 403 {
				t.Fatalf("editor delete conn: %d", r.Code)
			}
		})
	}
}

func toInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return -1
}
