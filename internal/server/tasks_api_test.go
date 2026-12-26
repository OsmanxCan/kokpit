package server

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"

	"github.com/OsmanxCan/kokpit/internal/testdb"
)

// Görevler uçları gerçek mux üzerinden: rol/üyelik izinleri, 409, 503.
// KOKPIT_TEST_MYSQL / KOKPIT_TEST_PG yoksa atlanır; ayrı veritabanı (kp_tasks_http) kullanır.

func TestTasksRoutesNoWorkspace(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("uye", roles.Member)
	m := e.login("uye")
	if r := e.do("GET", "/api/projects", m, nil); r.Code != 503 {
		t.Fatalf("no workspace: %d %s", r.Code, r.Body)
	}
	rl, _ := e.s.Roles.Create(roles.Input{Name: "Görevsiz", Apps: map[string]roles.Level{"notes": roles.Edit}}, e.s.connExists)
	e.addUser("gorevsiz", rl.ID)
	if r := e.do("GET", "/api/projects", e.login("gorevsiz"), nil); r.Code != 403 || r.errMsg() != msgNoAppAccess {
		t.Fatalf("no tasks permission: %d %s", r.Code, r.Body)
	}
}

func TestTasksHTTPMySQL(t *testing.T)    { runTasksHTTP(t, "KOKPIT_TEST_MYSQL") }
func TestTasksHTTPPostgres(t *testing.T) { runTasksHTTP(t, "KOKPIT_TEST_PG") }

// tasksTestEnv gerçek çalışma alanı veritabanıyla test sunucusu.
func tasksTestEnv(t *testing.T, env string) *testEnv {
	dsn := testdb.DSN(t, env)
	if dsn == "" {
		t.Skipf("%s ayarlı değil", env)
	}
	u, _ := url.Parse(dsn)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	engine := "mariadb"
	if strings.HasPrefix(u.Scheme, "postgres") {
		engine = "postgres"
	}
	pg := engine == "postgres"
	in := dbconn.Input{Name: "tasks http", Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw,
		Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
	p, _ := dbconn.Normalize(in)
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	const wsDB = "kp_tasks_http"
	drop, create := "DROP DATABASE IF EXISTS "+wsDB, "CREATE DATABASE "+wsDB+" CHARACTER SET utf8mb4"
	if pg {
		drop, create = drop+" WITH (FORCE)", "CREATE DATABASE "+wsDB
	}
	if _, err := admin.Exec(drop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(create); err != nil {
		t.Fatal(err)
	}
	in.Database = wsDB

	e := newTestEnv(t)
	t.Cleanup(func() { e.s.DB.Close(); admin.Exec(drop) })
	c, err := e.s.DB.St.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	e.s.WS = workspace.New(e.s.DB.St, e.s.DB.Pools, e.s.set)
	e.s.WS.SetUserDirectory(func() map[string]string { return nil }) // boş veritabanı: taşınacak veri yok
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := e.s.WS.Setup(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.WS.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	e.s.Att = nil
	e.h = e.s.Handler() // ek deposu ve rotalar WS ile yeniden kurulur
	return e
}

func runTasksHTTP(t *testing.T, env string) {
	e := tasksTestEnv(t, env)
	e.addUser("yonetici", roles.Admin)
	for _, u := range []string{"ali", "veli", "ayse", "mehmet"} {
		e.addUser(u, roles.Member)
	}
	okur, _ := e.s.Roles.Create(roles.Input{Name: "Görev okuru", Apps: map[string]roles.Level{"tasks": roles.View}}, e.s.connExists)
	e.addUser("zeynep", okur.ID)
	notlar, _ := e.s.Roles.Create(roles.Input{Name: "Sadece notlar", Apps: map[string]roles.Level{"notes": roles.Edit}}, e.s.connExists)
	e.addUser("hic", notlar.ID)
	tok := map[string]string{}
	for _, u := range []string{"yonetici", "ali", "veli", "ayse", "mehmet", "zeynep", "hic"} {
		tok[u] = e.login(u)
	}
	do := func(user, method, path string, body any) resp { return e.do(method, path, tok[user], body) }
	must := func(r resp, code int, what string) resp {
		t.Helper()
		if r.Code != code {
			t.Fatalf("%s → %d %s (want %d)", what, r.Code, r.Body, code)
		}
		return r
	}

	must(do("hic", "GET", "/api/projects", nil), 403, "no tasks app")
	must(do("zeynep", "POST", "/api/projects", map[string]any{"name": "x"}), 403, "view-level create")
	var proj struct {
		ID      int64  `json:"id"`
		MyRole  string `json:"myRole"`
		Columns []struct {
			ID     int64 `json:"id"`
			IsDone bool  `json:"isDone"`
		} `json:"columns"`
		Members []struct{ Username, Role string } `json:"members"`
	}
	must(do("ali", "POST", "/api/projects", map[string]any{"name": "Proje", "color": "#ff0000"}), 200, "create").json(&proj)
	if proj.ID == 0 || proj.MyRole != "owner" || len(proj.Columns) != 3 {
		t.Fatalf("project: %+v", proj)
	}
	pp := "/api/projects/" + strconv.FormatInt(proj.ID, 10)

	// üyeler: görev erişimi olmayan eklenemez; düzenleyici değiştiremez
	must(do("ali", "PUT", pp+"/members", map[string]any{"members": []map[string]string{{"username": "ali", "role": "owner"}, {"username": "hic", "role": "viewer"}}}), 400, "member without tasks access")
	r := must(do("ali", "PUT", pp+"/members", map[string]any{"members": []map[string]string{
		{"username": "ali", "role": "owner"}, {"username": "veli", "role": "editor"}, {"username": "ayse", "role": "viewer"}, {"username": "zeynep", "role": "editor"}}}), 200, "members")
	r.json(&proj)
	if len(proj.Members) != 4 {
		t.Fatalf("members: %s", r.Body)
	}
	must(do("veli", "PUT", pp+"/members", map[string]any{"members": []map[string]string{{"username": "veli", "role": "owner"}}}), 403, "editor members")
	must(do("veli", "DELETE", pp, nil), 403, "editor delete project")
	must(do("veli", "POST", pp+"/columns", map[string]any{"name": "x"}), 403, "editor column")

	// üye olmayan: 404
	must(do("mehmet", "GET", pp, nil), 404, "non-member project")
	must(do("mehmet", "GET", pp+"/tasks", nil), 404, "non-member tasks")
	var list []map[string]any
	must(do("mehmet", "GET", "/api/projects", nil), 200, "non-member list").json(&list)
	if len(list) != 0 {
		t.Fatalf("non-member sees: %v", list)
	}
	must(do("yonetici", "GET", pp, nil), 200, "admin sees").json(&proj)
	if proj.MyRole != "owner" {
		t.Fatal("admin role")
	}

	// görevler
	must(do("ayse", "POST", pp+"/tasks", map[string]any{"title": "x"}), 403, "viewer create task")
	must(do("zeynep", "POST", pp+"/tasks", map[string]any{"title": "x"}), 403, "view-level editor create task")
	var task struct {
		ID       int64 `json:"id"`
		Version  int   `json:"version"`
		DueAt    *int64
		CanEdit  bool   `json:"canEdit"`
		Title    string `json:"title"`
		ColumnID int64  `json:"columnId"`
	}
	must(do("veli", "POST", pp+"/tasks", map[string]any{"title": "Görev", "dueAt": time.Now().Unix() + 7200, "assignees": []string{"ayse"}}), 200, "create task").json(&task)
	tp := "/api/tasks/" + strconv.FormatInt(task.ID, 10)
	if task.Version != 1 || task.DueAt == nil || !task.CanEdit {
		t.Fatalf("task: %+v", task)
	}
	must(do("mehmet", "GET", tp, nil), 404, "non-member get task")
	must(do("mehmet", "PUT", tp, map[string]any{"title": "x", "version": 1}), 404, "non-member put task")
	must(do("mehmet", "DELETE", tp, nil), 404, "non-member delete task")
	must(do("mehmet", "POST", tp+"/comments", map[string]any{"body": "x"}), 404, "non-member comment")
	must(do("ayse", "PUT", tp, map[string]any{"title": "x", "version": 1}), 403, "viewer put task")
	must(do("ayse", "POST", tp+"/move", map[string]any{"columnId": proj.Columns[1].ID}), 403, "viewer move")
	must(do("ayse", "GET", tp, nil), 200, "viewer get task").json(&task)
	if task.CanEdit {
		t.Fatal("viewer canEdit")
	}
	var cm struct {
		ID int64 `json:"id"`
	}
	must(do("ayse", "POST", tp+"/comments", map[string]any{"body": "izleyici yorumu"}), 200, "viewer comment").json(&cm)
	must(do("zeynep", "POST", tp+"/comments", map[string]any{"body": "x"}), 403, "view-level comment")
	cp := "/api/comments/" + strconv.FormatInt(cm.ID, 10)
	must(do("veli", "PUT", cp, map[string]any{"body": "x"}), 403, "non-author edit comment")
	must(do("ali", "DELETE", cp, nil), 200, "owner delete comment")

	// atama bildirimi: ayse'ye gitti, veli'ye (yapan) gitmedi
	var nl workspace.NotificationList
	must(do("ayse", "GET", "/api/notifications", nil), 200, "notifications").json(&nl)
	if nl.Unread != 2 || nl.Items[0].Kind != "task_assigned" || nl.Items[1].Kind != "project_added" || nl.Items[0].Link != "/gorevler?gorev="+strconv.FormatInt(task.ID, 10) {
		t.Fatalf("ayse notifications: %+v", nl)
	}
	must(do("veli", "GET", "/api/notifications", nil), 200, "notifications").json(&nl)
	if nl.Unread != 2 || nl.Items[0].Kind != "task_comment" { // ayse'nin yorumu (oluşturan veli)
		t.Fatalf("veli notifications: %+v", nl)
	}

	// sürüm çakışması ve dueAt: null
	must(do("veli", "PUT", tp, map[string]any{"title": "Yeni", "dueAt": nil, "version": 1}), 200, "update").json(&task)
	if task.Version != 2 || task.DueAt != nil || task.Title != "Yeni" {
		t.Fatalf("update: %+v", task)
	}
	r = must(do("ali", "PUT", tp, map[string]any{"title": "Eski", "version": 1}), 409, "conflict")
	var conflict struct {
		Error   string `json:"error"`
		Current struct {
			Version int    `json:"version"`
			Title   string `json:"title"`
		} `json:"current"`
	}
	if r.json(&conflict) != nil || conflict.Error == "" || conflict.Current.Version != 2 || conflict.Current.Title != "Yeni" {
		t.Fatalf("conflict body: %s", r.Body)
	}

	// taşıma
	var mv struct {
		OK       bool    `json:"ok"`
		Position float64 `json:"position"`
	}
	must(do("veli", "POST", tp+"/move", map[string]any{"columnId": proj.Columns[2].ID}), 200, "move").json(&mv)
	if !mv.OK || mv.Position <= 0 {
		t.Fatalf("move: %+v", mv)
	}
	var mine []map[string]any
	must(do("ayse", "GET", "/api/tasks/mine?range=all", nil), 200, "mine").json(&mine)
	if len(mine) != 1 || mine[0]["completedAt"] == nil || mine[0]["projectName"] != "Proje" {
		t.Fatalf("mine: %v", mine)
	}
	must(do("ayse", "GET", "/api/tasks/mine?range=x", nil), 400, "mine bad range")

	// yapılacaklar
	var item struct {
		ID int64 `json:"id"`
	}
	must(do("ayse", "POST", tp+"/checklist", map[string]any{"text": "x"}), 403, "viewer checklist")
	must(do("veli", "POST", tp+"/checklist", map[string]any{"text": "madde"}), 200, "checklist").json(&item)
	ip := "/api/checklist/" + strconv.FormatInt(item.ID, 10)
	must(do("mehmet", "PUT", ip, map[string]any{"done": true}), 404, "non-member checklist")
	must(do("veli", "PUT", ip, map[string]any{"done": true}), 200, "checklist done")

	// ekler: okuma = üye, yazma = düzenleyebilen
	upload := func(user string) resp {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "not.txt")
		fw.Write([]byte("merhaba"))
		mw.Close()
		return e.do("POST", "/api/attachments?kind=task&ref="+strconv.FormatInt(task.ID, 10), tok[user], multipartBody{body.Bytes(), mw.FormDataContentType()})
	}
	must(upload("mehmet"), 404, "non-member upload")
	must(upload("ayse"), 403, "viewer upload")
	var att struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	must(upload("veli"), 200, "editor upload").json(&att)
	must(do("ayse", "GET", att.URL, nil), 200, "viewer download")
	must(do("mehmet", "GET", att.URL, nil), 404, "non-member download")
	var full struct {
		Attachments []struct {
			ID int64 `json:"id"`
		} `json:"attachments"`
	}
	must(do("ayse", "GET", tp, nil), 200, "task with attachment").json(&full)
	if len(full.Attachments) != 1 || full.Attachments[0].ID != att.ID {
		t.Fatalf("task attachments: %+v", full)
	}
	var items []struct {
		Attachments int `json:"attachments"`
		Checklist   struct{ Done, Total int }
	}
	must(do("ayse", "GET", pp+"/tasks", nil), 200, "list").json(&items)
	if len(items) != 1 || items[0].Attachments != 1 || items[0].Checklist.Total != 1 || items[0].Checklist.Done != 1 {
		t.Fatalf("list counts: %+v", items)
	}

	// sütun silme ve proje silme (görev + ekle)
	must(do("ali", "DELETE", "/api/columns/"+strconv.FormatInt(proj.Columns[2].ID, 10), nil), 400, "delete column with tasks")
	must(do("ali", "DELETE", "/api/columns/"+strconv.FormatInt(proj.Columns[2].ID, 10)+"?moveTo="+strconv.FormatInt(proj.Columns[0].ID, 10), nil), 200, "delete column moveTo")
	must(do("ali", "DELETE", pp, nil), 200, "delete project")
	must(do("ali", "GET", tp, nil), 404, "task gone")
	must(do("ali", "GET", att.URL, nil), 404, "attachment gone")
}
