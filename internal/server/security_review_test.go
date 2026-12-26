package server

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

// sqlUpload .sql dosyası içeren multipart gövde.
func sqlUpload(t *testing.T, name, content string) multipartBody {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte(content))
	mw.Close()
	return multipartBody{data: buf.Bytes(), ctype: mw.FormDataContentType()}
}

// İçe aktarma mysql/psql istemcisini panelin (root) bilgisayarında çalıştırır. İstemcinin
// kabuk komutları (\!, system), dosya okuma (source, \i, LOAD DATA LOCAL) gibi yerel
// komutları, Database "düzenle" yetkili bir kullanıcıya sunucuda komut çalıştırma imkânı
// vermemeli (KOKPIT_TEST_MYSQL / KOKPIT_TEST_PG yoksa atlanır).
func TestDBImportNoClientCommands(t *testing.T) {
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
			in := dbconn.Input{Name: "hedef", Engine: c.engine, Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw, Database: db, TLS: "off"}
			if c.engine == "postgres" {
				in.TLS = "prefer"
			}
			conn, err := e.s.DB.St.Create(in)
			if err != nil {
				t.Fatal(err)
			}
			rl, err := e.s.Roles.Create(roles.Input{Name: "DB düzenleyici", Apps: map[string]roles.Level{"database": roles.Edit}, DBConnections: []string{conn.ID}}, e.s.connExists)
			if err != nil {
				t.Fatal(err)
			}
			e.addUser("editor", rl.ID)
			tok := e.login("editor")

			marker := filepath.Join(t.TempDir(), "pwned")
			secret := filepath.Join(t.TempDir(), "secret.txt")
			os.WriteFile(secret, []byte("kok-gizli-icerik"), 0o600)
			payloads := []string{
				"SELECT 1;\n\\! touch " + marker + "\nSELECT 2;\n",
				"SELECT 1; \\! touch " + marker + "\n",
			}
			if c.engine == "postgres" {
				payloads = append(payloads,
					"\\o | touch "+marker+"\nSELECT 1;\n",
					"\\unrestrict x\n\\! touch "+marker+"\n",
					"\\i "+secret+"\n")
			} else {
				payloads = append(payloads,
					"system touch "+marker+"\nSELECT 2;\n",
					"source "+secret+"\n",
					"DROP TABLE IF EXISTS kokpit_li; CREATE TABLE kokpit_li (l TEXT);\nLOAD DATA LOCAL INFILE '"+secret+"' INTO TABLE kokpit_li;\nSELECT * FROM kokpit_li;\n")
			}
			for _, p := range payloads {
				r := e.do("POST", "/api/db/"+conn.ID+"/import?confirm=1", tok, sqlUpload(t, "x.sql", p))
				if _, err := os.Stat(marker); err == nil {
					t.Fatalf("import ran a shell command on the panel host (payload %q): %d %s", p, r.Code, r.Body)
				}
				if strings.Contains(string(r.Body), "kok-gizli-icerik") {
					t.Fatalf("import read a local file of the panel host (payload %q): %s", p, r.Body)
				}
			}
			if c.engine != "postgres" {
				admin := "a"
				e.addUser(admin, roles.Admin)
				at := e.login(admin)
				r := e.do("POST", "/api/db/"+conn.ID+"/query", at, map[string]any{"sql": "SELECT COUNT(*) FROM kokpit_li"})
				e.do("POST", "/api/db/"+conn.ID+"/query", at, map[string]any{"sql": "DROP TABLE IF EXISTS kokpit_li", "confirm": true})
				if strings.Contains(string(r.Body), `[[1]]`) || strings.Contains(string(r.Body), `[["1"]]`) {
					t.Fatalf("LOAD DATA LOCAL read a panel host file: %s", r.Body)
				}
			}

			// normal bir döküm hâlâ içe aktarılabilmeli
			ok := "CREATE TABLE kokpit_imp_ok (a int);\nINSERT INTO kokpit_imp_ok VALUES (1);\nDROP TABLE kokpit_imp_ok;\n"
			if c.engine == "postgres" {
				ok = "\\restrict AbC123\n" + ok + "\\unrestrict AbC123\n"
			}
			if r := e.do("POST", "/api/db/"+conn.ID+"/import?confirm=1", tok, sqlUpload(t, "ok.sql", ok)); r.Code != 200 || !strings.Contains(string(r.Body), `"ok":true`) {
				t.Fatalf("normal import: %d %s", r.Code, r.Body)
			}
		})
	}
}

// Kullanıcı adları büyük/küçük harf duyarlıdır ("ali" ve "Ali" ayrı hesaplar).
// Bildirimler (bahsetme önizlemesi gibi özel içerik taşır) yalnızca sahibine görünmeli;
// MySQL'de büyük/küçük harf duyarsız karşılaştırma başkasının bildirimlerini gösterir.
func TestNotificationsCaseSensitiveMySQL(t *testing.T) {
	e := notesEnv(t, "KOKPIT_TEST_MYSQL", "mariadb")
	e.setWorkspace(true)
	e.addUser("ali", roles.Member)
	e.addUser("Ali", roles.Member)
	if err := e.s.WS.Notify(context.Background(), e.uid("ali"), "chat_mention", "Veli senden bahsetti", "gizli-sohbet-icerigi", "/sohbet?sohbet=1"); err != nil {
		t.Fatal(err)
	}
	r := e.do("GET", "/api/notifications", e.login("Ali"), nil)
	if r.Code != 200 {
		t.Fatalf("notifications: %d %s", r.Code, r.Body)
	}
	if strings.Contains(string(r.Body), "gizli-sohbet-icerigi") {
		t.Fatalf("another user's notification visible: %s", r.Body)
	}
	e.do("POST", "/api/notifications/read", e.login("Ali"), map[string]any{})
	if r := e.do("GET", "/api/notifications", e.login("ali"), nil); !strings.Contains(string(r.Body), "gizli-sohbet-icerigi") || strings.Contains(string(r.Body), `"unread":0`) {
		t.Fatalf("owner notifications: %s", r.Body)
	}
}
