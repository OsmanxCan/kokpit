package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/config"
	"github.com/OsmanxCan/kokpit/internal/dbapp"
	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/settings"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/workspace"

	"github.com/OsmanxCan/kokpit/internal/testdb"
)

// Rotaların doğru sarmalayıcıyla (a = oturum, adm = yönetici) kaydedildiğini doğrular.
func TestWorkspaceRoutesWrappers(t *testing.T) {
	s := &Server{}
	mux := http.NewServeMux()
	tag := func(name string) func(http.HandlerFunc) http.HandlerFunc {
		return func(http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(name)) }
		}
	}
	s.workspaceRoutes(mux, tag("a"), tag("adm"))
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/workspace", "adm"},
		{"PUT", "/api/workspace", "adm"},
		{"POST", "/api/workspace/setup", "adm"},
		{"GET", "/api/notifications", "a"},
		{"POST", "/api/notifications/read", "a"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Body.String() != c.want {
			t.Errorf("%s %s: %q, beklenen %q", c.method, c.path, rec.Body.String(), c.want)
		}
	}
}

// Çalışma alanı yoksa (WS nil) bildirim uçları boş döner, bağlantı silme engellenmez.
func TestWorkspaceNil(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleNotifications(rec, httptest.NewRequest("GET", "/api/notifications", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"items":[]`) || !strings.Contains(rec.Body.String(), `"ready":false`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if s.wsConnGuard(httptest.NewRecorder(), "x") {
		t.Fatal("guard")
	}
}

// HTTP işleyicileri üzerinden uçtan uca (KOKPIT_TEST_MYSQL yoksa atlanır). Diğer
// paketlerin testleriyle çakışmamak için ayrı bir veritabanı (kp_ws_http) kullanır.
func TestWorkspaceHandlersMySQL(t *testing.T) {
	dsn := testdb.DSN(t, "KOKPIT_TEST_MYSQL")
	if dsn == "" {
		t.Skip("KOKPIT_TEST_MYSQL ayarlı değil")
	}
	u, _ := url.Parse(dsn)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	in := dbconn.Input{Name: "ws http", Engine: "mariadb", Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw, TLS: "prefer"}
	p, _ := dbconn.Normalize(in)
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	const wsDB = "kp_ws_http"
	if _, err := admin.Exec("DROP DATABASE IF EXISTS " + wsDB); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("CREATE DATABASE " + wsDB + " CHARACTER SET utf8mb4"); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP DATABASE IF EXISTS " + wsDB)
	in.Database = wsDB

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	set, err := settings.Open(dir, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := dbapp.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	s := &Server{st: st, set: set, DB: app, WS: workspace.New(app.St, app.Pools, set)}
	s.WS.SetUserDirectory(st.UserIDs)
	c, err := app.St.Create(in)
	if err != nil {
		t.Fatal(err)
	}

	call := func(h http.HandlerFunc, user, method, target string, body any, pathVals ...string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, target, bytes.NewReader(b))
		for i := 0; i+1 < len(pathVals); i += 2 {
			r.SetPathValue(pathVals[i], pathVals[i+1])
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey("s"), &sessionInfo{Username: user, UserID: user})) // bildirimler kimlikle (testte ad = kimlik)
		rec := httptest.NewRecorder()
		h(rec, r)
		return rec
	}
	type view struct {
		Enabled bool             `json:"enabled"`
		ConnID  string           `json:"connId"`
		Status  workspace.Status `json:"status"`
	}
	decode := func(rec *httptest.ResponseRecorder, v any) {
		t.Helper()
		if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
			t.Fatalf("%v: %s", err, rec.Body)
		}
	}

	// kurulmadan açma: bağlantı yok → 400
	if rec := call(s.handleWorkspacePut, "admin", "PUT", "/api/workspace", map[string]any{"enabled": true}); rec.Code != 400 {
		t.Fatalf("bağlantısız açma: %d %s", rec.Code, rec.Body)
	}
	rec := call(s.handleWorkspaceSetup, "admin", "POST", "/api/workspace/setup", map[string]any{"connId": c.ID})
	var v view
	decode(rec, &v)
	if rec.Code != 200 || v.ConnID != c.ID || v.Enabled || !v.Status.Ready || v.Status.Migration != workspace.Latest() || v.Status.Engine != "mariadb" {
		t.Fatalf("kurulum: %d %s", rec.Code, rec.Body)
	}
	rec = call(s.handleWorkspacePut, "admin", "PUT", "/api/workspace", map[string]any{"enabled": true})
	decode(rec, &v)
	if rec.Code != 200 || !v.Enabled || v.ConnID != c.ID || !v.Status.Ready {
		t.Fatalf("aç: %d %s", rec.Code, rec.Body)
	}
	rec = call(s.handleWorkspaceGet, "admin", "GET", "/api/workspace", nil)
	if !strings.Contains(rec.Body.String(), `"enabled":true`) || !strings.Contains(rec.Body.String(), `"latest":`) {
		t.Fatalf("get: %s", rec.Body)
	}

	ctx := context.Background()
	for _, x := range [][2]string{{"ali", "a1"}, {"ali", "a2"}, {"veli", "v1"}} {
		if err := s.WS.Notify(ctx, x[0], "test", x[1], "", "/apps"); err != nil {
			t.Fatal(err)
		}
	}
	list := func(user string) workspace.NotificationList {
		var l workspace.NotificationList
		decode(call(s.handleNotifications, user, "GET", "/api/notifications?limit=10", nil), &l)
		return l
	}
	ali := list("ali")
	if !ali.Ready || ali.Unread != 2 || len(ali.Items) != 2 || ali.Items[0].Title != "a2" {
		t.Fatalf("ali: %+v", ali)
	}
	if l := list("veli"); l.Unread != 1 || len(l.Items) != 1 || l.Items[0].Title != "v1" {
		t.Fatalf("veli: %+v", l)
	}
	ids := []int64{ali.Items[0].ID, ali.Items[1].ID}
	if rec := call(s.handleNotificationsRead, "veli", "POST", "/api/notifications/read", map[string]any{"ids": ids}); rec.Code != 200 {
		t.Fatalf("veli read: %d %s", rec.Code, rec.Body)
	}
	if list("ali").Unread != 2 {
		t.Fatal("veli, ali'nin bildirimini okundu yaptı")
	}
	if rec := call(s.handleNotificationsRead, "ali", "POST", "/api/notifications/read", map[string]any{}); rec.Code != 400 {
		t.Fatalf("boş istek: %d", rec.Code)
	}
	if rec := call(s.handleNotificationsRead, "ali", "POST", "/api/notifications/read", map[string]any{"all": true}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("ali all: %d %s", rec.Code, rec.Body)
	}
	if list("ali").Unread != 0 || list("veli").Unread != 1 {
		t.Fatal("okundu kapsamı")
	}

	// çalışma alanı bağlantısı silinemez
	rec = call(s.handleDBConnDelete, "admin", "DELETE", "/api/db/connections/"+c.ID, nil, "id", c.ID)
	if rec.Code != 409 {
		t.Fatalf("silme engellenmedi: %d %s", rec.Code, rec.Body)
	}
	if _, err := app.St.Get(c.ID); err != nil {
		t.Fatal("bağlantı silindi")
	}

	// kapat: liste boş, veri durur
	rec = call(s.handleWorkspacePut, "admin", "PUT", "/api/workspace", map[string]any{"enabled": false})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("kapat: %d %s", rec.Code, rec.Body)
	}
	if l := list("veli"); l.Ready || len(l.Items) != 0 {
		t.Fatalf("kapalıyken: %+v", l)
	}
	if rec := call(s.handleNotificationsRead, "veli", "POST", "/api/notifications/read", map[string]any{"all": true}); rec.Code != 503 {
		t.Fatalf("kapalıyken okundu: %d", rec.Code)
	}
	var n int
	admin.QueryRow("SELECT COUNT(*) FROM " + wsDB + ".kokpit_notifications").Scan(&n)
	if n != 3 {
		t.Fatalf("veri silindi: %d", n)
	}

	// başka bir bağlantı seçilince eski bağlantı silinebilir
	ro := in
	ro.Name, ro.ReadOnly = "ro", true
	c2, _ := app.St.Create(ro)
	if rec := call(s.handleWorkspaceSetup, "admin", "POST", "/api/workspace/setup", map[string]any{"connId": c2.ID}); rec.Code != 400 || !strings.Contains(rec.Body.String(), "okuma") {
		t.Fatalf("sadece okuma kurulumu: %d %s", rec.Code, rec.Body)
	}
	if rec := call(s.handleWorkspacePut, "admin", "PUT", "/api/workspace", map[string]any{"connId": ""}); rec.Code != 200 {
		t.Fatalf("bağlantıyı kaldır: %d %s", rec.Code, rec.Body)
	}
	if rec := call(s.handleDBConnDelete, "admin", "DELETE", "/api/db/connections/"+c.ID, nil, "id", c.ID); rec.Code != 200 {
		t.Fatalf("silme: %d %s", rec.Code, rec.Body)
	}

	// denetim kayıtları
	time.Sleep(10 * time.Millisecond)
	var audit []string
	for _, e := range st.AuditList(100) {
		b, _ := json.Marshal(e)
		audit = append(audit, string(b))
	}
	all := strings.Join(audit, "\n")
	for _, want := range []string{"çalışma alanı kurulumu", "çalışma alanını aç", "çalışma alanını kapat", "çalışma alanı bağlantısı değiştir"} {
		if !strings.Contains(all, want) {
			t.Errorf("denetim kaydı yok: %s", want)
		}
	}
}
