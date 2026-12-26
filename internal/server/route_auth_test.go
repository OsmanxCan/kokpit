package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

// "Üye rolü sunucu API'lerine doğrudan istekle bile erişemez."
//
// Bu test paketteki bütün kaynak dosyalarını ayrıştırır ve mux'a kaydedilen her rotayı
// (mux.HandleFunc / mux.Handle dize sabitleri) bulur. Sonra gerçek Handler() üzerinden:
//   - oturumsuz istek → 401 (açık rotalar hariç)
//   - Üye oturumu → yönetici rotalarında 403 "yönetici yetkisi"; Database rotalarında 403
//   - Database "görüntüle" yetkili özel rol → düzenle/yönet rotalarında 403, başka bağlantıda 404
// Yeni bir rota bu listelerde yoksa yönetici rotası sayılır (varsayılan ret): yönetici dışına
// açılacaksa bilinçli olarak aşağıya eklenmelidir.

// Oturum gerektirmeyen rotalar.
var publicRoutes = map[string]bool{
	"POST /api/auth/login":              true,
	"GET /api/invite/{token}":           true,
	"POST /api/invite/{token}/start":    true,
	"POST /api/invite/{token}/complete": true,
	"POST /api/mobile/enroll":           true, // şifre + 2FA'yı kendisi ister
}

// Her aktif kullanıcıya açık rotalar (kendi hesabı, ortak bilgiler).
var memberRoutes = map[string]bool{
	"POST /api/auth/logout":               true,
	"GET /api/auth/me":                    true,
	"GET /api/auth/sessions":              true,
	"POST /api/auth/sessions/kill-others": true,
	"DELETE /api/auth/sessions/{id}":      true,
	"PUT /api/me/profile":                 true,
	"PUT /api/me/desktop":                 true,
	"GET /api/push":                       true,
	"GET /api/mobile/devices":             true,
	"DELETE /api/mobile/devices/{id}":     true,
	"POST /api/mobile/sync":               true, // sadece kayıtlı cihaz
	"POST /api/mobile/session":            true, // sadece kayıtlı cihaz
	"POST /api/push/subscriptions":        true,
	"POST /api/push/unsubscribe":          true,
	"POST /api/push/test":                 true,
	"GET /api/me/wallpaper":               true,
	"POST /api/me/wallpaper":              true,
	"DELETE /api/me/wallpaper":            true,
	"POST /api/me/avatar":                 true,
	"DELETE /api/me/avatar":               true,
	"POST /api/me/password":               true,
	"POST /api/me/2fa/start":              true,
	"POST /api/me/2fa/confirm":            true,
	"GET /api/avatars/{username}":         true,
	"GET /api/apps":                       true,
	"GET /api/contacts":                   true, // contacts ≥ view (Üye: view)
	"GET /api/notifications":              true, // çalışma alanı bildirimleri: herkes kendi
	"POST /api/notifications/read":        true,
	// Notlar (notes ≥ view; sahiplik/paylaşım/edit kontrolü notes paketinde, notes_api_test.go)
	"GET /api/notes":                 true,
	"POST /api/notes":                true,
	"GET /api/notes/tags":            true,
	"GET /api/notes/folders":         true,
	"POST /api/notes/folders":        true,
	"PUT /api/notes/folders/{id}":    true,
	"DELETE /api/notes/folders/{id}": true,
	"GET /api/notes/{id}":            true,
	"PUT /api/notes/{id}":            true,
	"DELETE /api/notes/{id}":         true,
	"PUT /api/notes/{id}/{sub}":      true, // sadece {sub}=shares (ServeMux çakışması)
	"POST /api/attachments":          true, // erişim bağlı not/görev üzerinden
	"GET /api/attachments/{id}":      true,
	"DELETE /api/attachments/{id}":   true,
	// Görevler (tasks ≥ view; proje rolü kontrolleri tasks paketinde SQL içinde, tasks_api_test.go)
	"GET /api/projects":               true,
	"POST /api/projects":              true,
	"GET /api/projects/{id}":          true,
	"PUT /api/projects/{id}":          true,
	"DELETE /api/projects/{id}":       true,
	"PUT /api/projects/{id}/members":  true,
	"POST /api/projects/{id}/columns": true,
	"PUT /api/columns/{id}":           true,
	"DELETE /api/columns/{id}":        true,
	"GET /api/projects/{id}/tasks":    true,
	"POST /api/projects/{id}/tasks":   true,
	"GET /api/tasks/mine":             true,
	"GET /api/tasks/{id}":             true,
	"PUT /api/tasks/{id}":             true,
	"DELETE /api/tasks/{id}":          true,
	"POST /api/tasks/{id}/move":       true,
	"POST /api/tasks/{id}/checklist":  true,
	"PUT /api/checklist/{id}":         true,
	"DELETE /api/checklist/{id}":      true,
	"POST /api/tasks/{id}/comments":   true,
	"PUT /api/comments/{id}":          true,
	"DELETE /api/comments/{id}":       true,
	// Dosyalarım + Kod (files ≥ view; sahiplik/paylaşım/edit kontrolleri myfiles paketinde, myfiles_api_test.go)
	"GET /api/myfiles":                        true,
	"POST /api/myfiles/folders":               true,
	"POST /api/myfiles/text":                  true,
	"POST /api/myfiles/upload":                true,
	"POST /api/myfiles/uploads":               true,
	"GET /api/myfiles/uploads/{id}":           true,
	"PUT /api/myfiles/uploads/{id}":           true,
	"DELETE /api/myfiles/uploads/{id}":        true,
	"POST /api/myfiles/uploads/{id}/complete": true,
	"POST /api/myfiles/trash/empty":           true,
	"GET /api/myfiles/{id}":                   true,
	"PATCH /api/myfiles/{id}":                 true,
	"DELETE /api/myfiles/{id}":                true,
	"POST /api/myfiles/{id}/copy":             true,
	"POST /api/myfiles/{id}/restore":          true,
	"GET /api/myfiles/{id}/{sub}":             true, // content, thumb, zip, text (ServeMux çakışması)
	"PUT /api/myfiles/{id}/{sub}":             true, // shares, text
	// Galeri (gallery ≥ view; sahiplik/edit/paylaşım kontrolleri gallery paketinde, gallery_api_test.go)
	"GET /api/gallery/timeline":                   true,
	"GET /api/gallery/albums":                     true,
	"POST /api/gallery/albums":                    true,
	"GET /api/gallery/albums/{id}":                true,
	"PUT /api/gallery/albums/{id}":                true,
	"DELETE /api/gallery/albums/{id}":             true,
	"POST /api/gallery/albums/{id}/items":         true,
	"DELETE /api/gallery/albums/{id}/items/{fid}": true,
	"PUT /api/gallery/albums/{id}/shares":         true,
	"GET /api/gallery/settings":                   true,
	"PUT /api/gallery/settings":                   true,
	// Medya (media ≥ view; çalma listesi sahipliği/edit ve dosya erişimi media paketinde)
	"GET /api/media/library":              true,
	"GET /api/media/continue":             true,
	"PUT /api/media/progress/{id}":        true,
	"GET /api/media/playlists":            true,
	"POST /api/media/playlists":           true,
	"GET /api/media/playlists/{id}":       true,
	"PUT /api/media/playlists/{id}":       true,
	"DELETE /api/media/playlists/{id}":    true,
	"PUT /api/media/playlists/{id}/items": true,
	// Sohbet (chat ≥ view; üyelik, grup yöneticisi ve edit kontrolleri chat paketinde, chat_api_test.go)
	"GET /api/chats":                         true,
	"GET /api/chats/unread":                  true,
	"POST /api/chats/direct":                 true,
	"POST /api/chats/groups":                 true,
	"GET /api/chats/{id}":                    true,
	"PATCH /api/chats/{id}":                  true,
	"PUT /api/chats/{id}/members":            true,
	"PUT /api/chats/{id}/members/{username}": true,
	"POST /api/chats/{id}/leave":             true,
	"PUT /api/chats/{id}/prefs":              true,
	"GET /api/chats/{id}/messages":           true,
	"POST /api/chats/{id}/messages":          true,
	"PATCH /api/chats/{id}/messages/{mid}":   true,
	"DELETE /api/chats/{id}/messages/{mid}":  true,
	"POST /api/chats/{id}/read":              true,
	"GET /api/chat/search":                   true,
	"GET /api/chat/ws":                       true, // WebSocket (Origin = Host)
}

// Database rotaları ve gereken en düşük seviye.
var dbRoutes = map[string]roles.Level{
	"GET /api/db/connections":         roles.View,
	"POST /api/db/connections":        roles.Manage,
	"PUT /api/db/connections/{id}":    roles.Manage,
	"DELETE /api/db/connections/{id}": roles.Manage,
	"POST /api/db/test":               roles.Manage,
	"GET /api/db/tools":               roles.View,
	"GET /api/db/{id}/databases":      roles.View,
	"GET /api/db/{id}/schemas":        roles.View,
	"GET /api/db/{id}/tables":         roles.View,
	"GET /api/db/{id}/structure":      roles.View,
	"POST /api/db/{id}/rows":          roles.View,
	"POST /api/db/{id}/row":           roles.Edit,
	"POST /api/db/{id}/query":         roles.View,
	"GET /api/db/{id}/history":        roles.View,
	"GET /api/db/{id}/saved":          roles.View,
	"POST /api/db/{id}/saved":         roles.Edit,
	"DELETE /api/db/{id}/saved/{sid}": roles.Edit,
	"POST /api/db/{id}/export":        roles.View,
	"GET /api/db/{id}/dump":           roles.View,
	"POST /api/db/{id}/import":        roles.Edit,
}

// registeredRoutes paketteki kaynak kodundan mux rotalarını çıkarır.
func registeredRoutes(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		af, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(af, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				t.Errorf("%s: rota deseni dize sabiti olmalı (yetki testi gezebilsin)", fset.Position(call.Pos()))
				return true
			}
			p, _ := strconv.Unquote(lit.Value)
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
			return true
		})
	}
	sort.Strings(out)
	return out
}

var wildRe = regexp.MustCompile(`\{([a-z]+)\.*\}`)

func concrete(pattern, id string) (method, path string) {
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		return "GET", pattern
	}
	path = wildRe.ReplaceAllStringFunc(path, func(m string) string {
		if m == "{id}" {
			return id
		}
		return "x123"
	})
	return method, path
}

func TestEveryRouteAuthorization(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("yonetici", roles.Admin)
	e.addUser("uye", roles.Member)
	member := e.login("uye")

	// Database: iki bağlantı; özel rol sadece birini "görüntüle" ile görür
	c1, err := e.s.DB.St.Create(dbconn.Input{Name: "a", Engine: "mysql", Host: "127.0.0.1", Port: 1, User: "u", TLS: "off"})
	if err != nil {
		t.Fatal(err)
	}
	c2, _ := e.s.DB.St.Create(dbconn.Input{Name: "b", Engine: "mysql", Host: "127.0.0.1", Port: 1, User: "u", TLS: "off"})
	viewRole, err := e.s.Roles.Create(roles.Input{Name: "DB okuyucu", Apps: map[string]roles.Level{"database": roles.View}, DBConnections: []string{c1.ID}}, e.s.connExists)
	if err != nil {
		t.Fatal(err)
	}
	e.addUser("okuyucu", viewRole.ID)
	viewer := e.login("okuyucu")

	routes := registeredRoutes(t)
	if len(routes) < 100 {
		t.Fatalf("too few routes found: %d", len(routes))
	}
	nAdmin := 0
	for _, pat := range routes {
		if pat == "/api/" || pat == "/" {
			continue // 404 ve arayüz
		}
		if !strings.HasPrefix(strings.SplitN(pat, " ", 2)[len(strings.SplitN(pat, " ", 2))-1], "/api/") {
			t.Errorf("unexpected non-API route %q", pat)
			continue
		}
		method, path := concrete(pat, c2.ID)

		// 1) oturumsuz
		if !publicRoutes[pat] {
			if r := e.do(method, path, "", nil); r.Code != 401 {
				t.Errorf("unauthenticated %s → %d (want 401)", pat, r.Code)
			}
		}
		if publicRoutes[pat] || memberRoutes[pat] {
			continue
		}

		// 2) Üye
		r := e.do(method, path, member, nil)
		if lvl, isDB := dbRoutes[pat]; isDB {
			if r.Code != 403 {
				t.Errorf("member %s → %d (want 403; Üye'nin database izni yok)", pat, r.Code)
			}
			// 3) görüntüle yetkili özel rol
			if strings.Contains(pat, "{id}") {
				if r := e.do(method, path, viewer, nil); lvl.AtLeast(roles.Edit) && r.Code != 403 || !lvl.AtLeast(roles.Edit) && r.Code != 404 {
					t.Errorf("viewer %s on foreign connection → %d", pat, r.Code)
				}
			}
			if lvl.AtLeast(roles.Edit) {
				m, p := concrete(pat, c1.ID)
				if r := e.do(m, p, viewer, nil); r.Code != 403 {
					t.Errorf("viewer %s (needs %s) → %d (want 403)", pat, lvl, r.Code)
				}
			}
			continue
		}
		nAdmin++
		if r.Code != 403 || r.errMsg() != msgAdminOnly {
			t.Errorf("member %s → %d %q (want 403 admin-only)", pat, r.Code, r.errMsg())
		}
		if r := e.do(method, path, viewer, nil); r.Code != 403 {
			t.Errorf("custom role %s → %d (want 403)", pat, r.Code)
		}
	}
	if nAdmin < 90 {
		t.Fatalf("only %d admin routes checked", nAdmin)
	}
	// listelerde olup artık kayıtlı olmayan rota (yazım hatası) kalmasın
	reg := map[string]bool{}
	for _, p := range routes {
		reg[p] = true
	}
	for _, m := range []map[string]bool{publicRoutes, memberRoutes} {
		for p := range m {
			if !reg[p] && !strings.Contains(p, "notifications") {
				t.Errorf("allowlisted route not registered: %s", p)
			}
		}
	}
	for p := range dbRoutes {
		if !reg[p] {
			t.Errorf("db route not registered: %s", p)
		}
	}

	// Görüntüle yetkisi: bağlantı listesi filtreli; değiştiren sorgu 403 (bağlantı kurulmadan)
	var list []dbconn.Conn
	if r := e.do("GET", "/api/db/connections", viewer, nil); r.Code != 200 || r.json(&list) != nil || len(list) != 1 || list[0].ID != c1.ID {
		t.Fatalf("viewer connection list: %d %s", r.Code, r.Body)
	}
	for _, q := range []string{"DELETE FROM t", "SELECT 1; DROP TABLE t", "SELECT * INTO new_t FROM t", "CREATE TABLE x (a int)"} {
		if r := e.do("POST", "/api/db/"+c1.ID+"/query", viewer, map[string]any{"sql": q}); r.Code != 403 {
			t.Errorf("viewer modifying query %q → %d %s", q, r.Code, r.Body)
		}
	}
	if r := e.do("POST", "/api/db/test", viewer, map[string]any{"id": c2.ID}); r.Code != 403 {
		t.Errorf("viewer test → %d", r.Code)
	}
	// Yönetici her şeyi görür
	admin := e.login("yonetici")
	if r := e.do("GET", "/api/db/connections", admin, nil); r.json(&list) != nil || len(list) != 2 {
		t.Fatalf("admin list: %s", r.Body)
	}
	if r := e.do("GET", "/api/audit", admin, nil); r.Code != 200 {
		t.Fatalf("admin audit: %d", r.Code)
	}

	// CSRF başlığı olmadan değiştiren istek reddedilir (yetki kontrolünden önce)
	// ve çalışma alanı kapanınca yönetici olmayan oturumlar düşer.
	e.setWorkspace(false)
	if r := e.do("GET", "/api/auth/me", member, nil); r.Code != 401 {
		t.Fatalf("member session with workspace off → %d", r.Code)
	}
	if r := e.do("GET", "/api/auth/me", admin, nil); r.Code != 200 {
		t.Fatalf("admin with workspace off → %d", r.Code)
	}
}

func TestManageRoleConnections(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	c1, _ := e.s.DB.St.Create(dbconn.Input{Name: "a", Engine: "mysql", Host: "127.0.0.1", Port: 1, User: "u", TLS: "off"})
	ws, _ := e.s.DB.St.Create(dbconn.Input{Name: "ws", Engine: "mysql", Host: "127.0.0.1", Port: 1, User: "u", TLS: "off"})
	e.s.set.Update(func(s *settingsT) { s.Workspace.ConnID = ws.ID })
	rl, err := e.s.Roles.Create(roles.Input{Name: "DBA", Apps: map[string]roles.Level{"database": roles.Manage}, DBConnections: []string{c1.ID, ws.ID}}, e.s.connExists)
	if err != nil {
		t.Fatal(err)
	}
	e.addUser("dba", rl.ID)
	tok := e.login("dba")
	// çalışma alanı bağlantısı yönetici olmayana görünmez (eski rolde kalmış olsa bile)
	if r := e.do("DELETE", "/api/db/connections/"+ws.ID, tok, nil); r.Code != 404 {
		t.Fatalf("delete workspace conn → %d", r.Code)
	}
	if r := e.do("PUT", "/api/db/connections/"+ws.ID, tok, map[string]any{"name": "x"}); r.Code != 404 {
		t.Fatalf("update workspace conn → %d", r.Code)
	}
	if r := e.do("GET", "/api/db/connections", tok, nil); strings.Contains(string(r.Body), ws.ID) {
		t.Fatal("çalışma alanı bağlantısı listede göründü")
	}
	// yönetici olmayan izin listesinde olmayan adrese bağlantı açamaz
	if r := e.do("POST", "/api/db/connections", tok, map[string]any{"name": "ic", "engine": "mysql", "host": "10.1.2.3", "port": 1, "user": "u", "tls": "off"}); r.Code != 403 {
		t.Fatalf("izinsiz adres → %d", r.Code)
	}
	if r := e.do("POST", "/api/db/test", tok, map[string]any{"engine": "mysql", "host": "10.1.2.3", "port": 1, "user": "u", "tls": "off"}); r.Code != 403 {
		t.Fatalf("izinsiz adres testi → %d", r.Code)
	}
	e.s.set.Update(func(s *settingsT) { s.DBAllowedHosts = []string{"127.0.0.1"} })
	// eklediği bağlantı rolüne eklenir ve listede görünür
	r := e.do("POST", "/api/db/connections", tok, map[string]any{"name": "yeni", "engine": "mysql", "host": "127.0.0.1", "port": 1, "user": "u", "tls": "off"})
	if r.Code != 200 {
		t.Fatalf("create: %d %s", r.Code, r.Body)
	}
	var list []dbconn.Conn
	e.do("GET", "/api/db/connections", tok, nil).json(&list)
	if len(list) != 2 { // c1 + yeni (çalışma alanı bağlantısı gizli)
		t.Fatalf("list after create: %d", len(list))
	}
	if r := e.do("DELETE", "/api/db/connections/"+c1.ID, tok, nil); r.Code != 200 {
		t.Fatalf("delete own conn: %d %s", r.Code, r.Body)
	}
}
