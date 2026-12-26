package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/myfiles"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Çalışma alanı yokken Dosyalarım uçları 503 döner (yetki kontrolünden sonra).
func TestMyFilesNotReady(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("uye", roles.Member)
	tok := e.login("uye")
	for _, c := range []struct{ m, p string }{
		{"GET", "/api/myfiles"}, {"GET", "/api/myfiles/1"}, {"GET", "/api/myfiles/1/content"}, {"GET", "/api/myfiles/1/text"},
		{"GET", "/api/myfiles/uploads/0123456789abcdef0123456789abcdef"},
	} {
		r := e.do(c.m, c.p, tok, nil)
		if r.Code != 503 || !strings.Contains(r.errMsg(), "hazır değil") {
			t.Errorf("%s %s → %d %s", c.m, c.p, r.Code, r.Body)
		}
	}
	if r := e.do("POST", "/api/myfiles/folders", tok, map[string]any{"name": "x"}); r.Code != 503 {
		t.Errorf("create → %d %s", r.Code, r.Body)
	}
	if r := e.do("GET", "/api/myfiles/1/baska", tok, nil); r.Code != 404 {
		t.Errorf("unknown sub → %d", r.Code)
	}
	if r := e.do("PUT", "/api/myfiles/1/baska", tok, map[string]any{}); r.Code != 404 {
		t.Errorf("unknown put sub → %d", r.Code)
	}
}

// filesEnv gerçek veritabanına kurulmuş çalışma alanıyla test sunucusu.
func filesEnv(t *testing.T, envVar, engine string) *testEnv {
	t.Helper()
	dsn := os.Getenv(envVar)
	if dsn == "" {
		t.Skipf("%s ayarlı değil", envVar)
	}
	u, _ := url.Parse(dsn)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	in := dbconn.Input{Name: "files http", Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw,
		Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
	p, _ := dbconn.Normalize(in)
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	const name = "kp_files_http"
	drop := "DROP DATABASE IF EXISTS " + name
	if engine == "postgres" {
		drop += " WITH (FORCE)"
	}
	if _, err := admin.Exec(drop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(drop); admin.Close() })
	in.Database = name

	e := newTestEnv(t)
	e.setWorkspace(true)
	m := workspace.New(e.s.DB.St, e.s.DB.Pools, e.s.set)
	m.SetUserDirectory(func() map[string]string { return nil }) // boş veritabanı: taşınacak veri yok
	c, err := e.s.DB.St.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup(context.Background(), c.ID); err != nil {
		t.Fatal(err)
	}
	e.s.WS, e.s.Att = m, nil
	e.s.WorkspaceReady = func() bool { _, ready := m.Info(); return ready }
	e.s.Files = myfiles.New(m, filepath.Join(e.dir, "dosyalar")) // test blob'ları geçici klasörde
	e.h = e.s.Handler()
	return e
}

func TestMyFilesHTTPMySQL(t *testing.T) {
	runMyFilesHTTP(t, filesEnv(t, "KOKPIT_TEST_MYSQL", "mariadb"))
}
func TestMyFilesHTTPPostgres(t *testing.T) {
	runMyFilesHTTP(t, filesEnv(t, "KOKPIT_TEST_PG", "postgres"))
}

func (e *testEnv) doHeaders(method, path, cookie string, body []byte, hdr map[string]string) resp {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.RemoteAddr = "192.0.2.1:5555"
	req.Header.Set("X-Panel", "1")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return resp{Code: rec.Code, Body: rec.Body.Bytes(), Header: rec.Header()}
}

func runMyFilesHTTP(t *testing.T, e *testEnv) {
	okurRole, err := e.s.Roles.Create(roles.Input{Name: "Dosya okuyucu", Apps: map[string]roles.Level{"files": roles.View}}, e.s.connExists)
	if err != nil {
		t.Fatal(err)
	}
	yokRole, err := e.s.Roles.Create(roles.Input{Name: "Dosyasız", Apps: map[string]roles.Level{"contacts": roles.View}}, e.s.connExists)
	if err != nil {
		t.Fatal(err)
	}
	e.addUser("ali", roles.Member)
	e.addUser("veli", roles.Member)
	e.addUser("yonetici", roles.Admin)
	e.addUser("okur", okurRole.ID)
	e.addUser("yok", yokRole.ID)
	ali, veli, adm, okur, yok := e.login("ali"), e.login("veli"), e.login("yonetici"), e.login("okur"), e.login("yok")

	var f myfiles.File
	check := func(r resp, code int, what string) resp {
		t.Helper()
		if r.Code != code {
			t.Fatalf("%s → %d %s (want %d)", what, r.Code, r.Body, code)
		}
		return r
	}
	uploadFile := func(tok, parent, name string, data []byte) myfiles.File {
		t.Helper()
		r := check(e.do("POST", "/api/myfiles/upload?parent="+parent, tok, multipartFile(t, "file", name, data)), 200, "upload "+name)
		var out myfiles.File
		if err := r.json(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	id := func(f myfiles.File) string { return strconv.FormatInt(f.ID, 10) }

	// uygulama izni olmayan rol
	check(e.do("GET", "/api/myfiles", yok, nil), 403, "no files app")
	// görüntüleme yetkisi: okur, oluşturamaz
	check(e.do("GET", "/api/myfiles", okur, nil), 200, "viewer list")
	check(e.do("POST", "/api/myfiles/folders", okur, map[string]any{"name": "x"}), 403, "viewer create")
	check(e.do("POST", "/api/myfiles/upload", okur, multipartFile(t, "file", "a.txt", []byte("x"))), 403, "viewer upload")

	// klasör ve dosyalar
	r := check(e.do("POST", "/api/myfiles/folders", ali, map[string]any{"parentId": nil, "name": "Paylaşım"}), 200, "create folder")
	var folder myfiles.File
	r.json(&folder)
	check(e.do("POST", "/api/myfiles/folders", ali, map[string]any{"name": "Paylaşım"}), 409, "duplicate folder")
	r = check(e.do("POST", "/api/myfiles/folders", ali, map[string]any{"name": "Paylaşım", "autoRename": true}), 200, "autoRename")
	r.json(&f)
	if f.Name != "Paylaşım (2)" {
		t.Fatal(f.Name)
	}
	pngData := func() []byte { // 1x1 PNG
		return []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")
	}()
	img := uploadFile(ali, id(folder), "resim.png", pngData)
	svg := uploadFile(ali, id(folder), "logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(1)</script></svg>`))
	html := uploadFile(ali, id(folder), "sayfa.html", []byte(`<!DOCTYPE html><html><body><script>alert(document.cookie)</script></body></html>`))
	mp4 := append(append([]byte{0, 0, 0, 0x18}, []byte("ftypmp42\x00\x00\x00\x00mp42isom")...), make([]byte, 100)...)
	vid := uploadFile(ali, id(folder), "film.mp4", mp4)
	bin := uploadFile(ali, "root", "veri.bin", []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0, 0, 0})
	if img.Kind != "image" || svg.Kind != "text" || html.Kind != "text" || vid.Kind != "video" || bin.Kind != "other" {
		t.Fatalf("kinds: %s %s %s %s %s", img.Kind, svg.Kind, html.Kind, vid.Kind, bin.Kind)
	}
	check(e.do("POST", "/api/myfiles/upload?parent="+id(folder), ali, multipartFile(t, "file", "resim.png", pngData)), 409, "upload conflict")
	r = check(e.do("POST", "/api/myfiles/upload?parent="+id(folder)+"&autoRename=1", ali, multipartFile(t, "file", "resim.png", pngData)), 200, "upload autoRename")
	r.json(&f)
	if f.Name != "resim (2).png" {
		t.Fatal(f.Name)
	}

	// liste
	var l myfiles.Listing
	check(e.do("GET", "/api/myfiles?parent="+id(folder), ali, nil), 200, "list").json(&l)
	if l.Folder == nil || len(l.Items) != 5 || len(l.Path) != 1 || l.Usage.Used == 0 {
		t.Fatalf("listing: %s", r.Body)
	}
	check(e.do("GET", "/api/myfiles?parent=abc", ali, nil), 404, "bad parent")

	// içerik başlıkları
	type hc struct {
		f       myfiles.File
		ctype   string
		disp    string
		dl      bool
		comment string
	}
	for _, c := range []hc{
		{img, "image/png", "inline", false, "png"},
		{img, "application/octet-stream", "attachment", true, "png download"},
		{svg, "text/plain; charset=utf-8", "inline", false, "svg as text"},
		{svg, "application/octet-stream", "attachment", true, "svg download"},
		{html, "text/plain; charset=utf-8", "inline", false, "html as text"},
		{vid, "video/mp4", "inline", false, "video"},
		{bin, "application/octet-stream", "attachment", false, "binary"},
	} {
		p := "/api/myfiles/" + id(c.f) + "/content"
		if c.dl {
			p += "?download=1"
		}
		r := check(e.do("GET", p, ali, nil), 200, c.comment)
		h := r.Header
		if h.Get("Content-Type") != c.ctype || !strings.HasPrefix(h.Get("Content-Disposition"), c.disp) ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "sandbox" || h.Get("ETag") == "" {
			t.Errorf("%s headers: %v", c.comment, h)
		}
	}
	// Range ve ETag
	r = check(e.doHeaders("GET", "/api/myfiles/"+id(vid)+"/content", ali, nil, map[string]string{"Range": "bytes=4-11"}), 206, "range")
	if string(r.Body) != "ftypmp42" || r.Header.Get("Content-Range") != "bytes 4-11/"+strconv.Itoa(len(mp4)) || r.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("range: %q %v", r.Body, r.Header)
	}
	etag := e.do("GET", "/api/myfiles/"+id(vid)+"/content", ali, nil).Header.Get("ETag")
	check(e.doHeaders("GET", "/api/myfiles/"+id(vid)+"/content", ali, nil, map[string]string{"If-None-Match": etag}), 304, "etag")
	check(e.do("GET", "/api/myfiles/"+id(folder)+"/content", ali, nil), 400, "folder content")
	check(e.do("GET", "/api/myfiles/"+id(img)+"/thumb", ali, nil), 404, "no thumb yet")

	// gizlilik: başka kullanıcı ve yönetici okuyamaz
	for _, tok := range []string{veli, adm, okur} {
		for _, p := range []string{"/api/myfiles/" + id(img), "/api/myfiles/" + id(img) + "/content", "/api/myfiles/" + id(img) + "/thumb",
			"/api/myfiles/" + id(svg) + "/text", "/api/myfiles/" + id(folder) + "/zip", "/api/myfiles?parent=" + id(folder)} {
			check(e.do("GET", p, tok, nil), 404, "private "+p)
		}
		check(e.do("PATCH", "/api/myfiles/"+id(img), tok, map[string]any{"name": "x.png"}), map[string]int{veli: 404, adm: 404, okur: 403}[tok], "foreign patch")
		check(e.do("DELETE", "/api/myfiles/"+id(img), tok, nil), map[string]int{veli: 404, adm: 404, okur: 403}[tok], "foreign delete")
	}
	if l := (myfiles.Listing{}); check(e.do("GET", "/api/myfiles?view=shared", veli, nil), 200, "shared empty").json(&l) == nil && len(l.Items) != 0 {
		t.Fatal("veli sees shares")
	}

	// paylaşım: yok (files izni yok) hedef olamaz
	check(e.do("PUT", "/api/myfiles/"+id(folder)+"/shares", ali, map[string]any{"shares": []map[string]any{{"username": "yok"}}}), 400, "share no-app user")
	check(e.do("PUT", "/api/myfiles/"+id(folder)+"/shares", veli, map[string]any{"shares": []map[string]any{}}), 404, "non-owner share")
	check(e.do("PUT", "/api/myfiles/"+id(folder)+"/shares", ali, map[string]any{"shares": []map[string]any{{"username": "veli"}, {"username": "okur"}}}), 200, "share")
	audit := e.s.st.AuditList(5)
	if len(audit) == 0 || audit[0].Action != "dosya paylaş" {
		t.Fatalf("audit: %+v", audit)
	}
	check(e.do("GET", "/api/myfiles?view=shared", veli, nil), 200, "shared").json(&l)
	if len(l.Items) != 1 || l.Items[0].ID != folder.ID || !l.Items[0].Shared || l.Items[0].CanEdit {
		t.Fatalf("shared roots: %+v", l.Items)
	}
	for _, tok := range []string{veli, okur} {
		check(e.do("GET", "/api/myfiles/"+id(img)+"/content", tok, nil), 200, "shared content")
		check(e.do("GET", "/api/myfiles/"+id(folder)+"/zip", tok, nil), 200, "shared zip")
	}
	check(e.do("GET", "/api/myfiles/"+id(img)+"/content", adm, nil), 404, "admin still no access")
	check(e.do("PATCH", "/api/myfiles/"+id(img), veli, map[string]any{"name": "x.png"}), 403, "view share patch")
	check(e.do("POST", "/api/myfiles/folders", veli, map[string]any{"parentId": folder.ID, "name": "v"}), 403, "view share create")
	var og myfiles.File
	check(e.do("GET", "/api/myfiles/"+id(folder), ali, nil), 200, "owner get").json(&og)
	if og.SharedWith != 2 || len(og.Shares) != 2 {
		t.Fatalf("owner shares: %+v", og)
	}
	// düzenleme paylaşımı
	check(e.do("PUT", "/api/myfiles/"+id(folder)+"/shares", ali, map[string]any{"shares": []map[string]any{{"username": "veli", "canEdit": true}, {"username": "okur", "canEdit": true}}}), 200, "share edit")
	check(e.do("POST", "/api/myfiles/folders", veli, map[string]any{"parentId": folder.ID, "name": "Veli"}), 200, "edit share create")
	check(e.do("POST", "/api/myfiles/folders", okur, map[string]any{"parentId": folder.ID, "name": "Okur"}), 403, "edit share but view role")

	// zip içeriği
	r = check(e.do("GET", "/api/myfiles/"+id(folder)+"/zip", ali, nil), 200, "zip")
	if r.Header.Get("Content-Type") != "application/zip" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("zip headers: %v", r.Header)
	}
	zr, err := zip.NewReader(bytes.NewReader(r.Body), int64(len(r.Body)))
	if err != nil || len(zr.File) != 7 {
		t.Fatalf("zip: %v %d", err, len(zr.File))
	}

	// metin (Kod)
	r = check(e.do("POST", "/api/myfiles/text", ali, map[string]any{"parentId": nil, "name": "main.go", "text": "package main\n"}), 200, "text create")
	var tf myfiles.File
	r.json(&tf)
	var tx myfiles.Text
	check(e.do("GET", "/api/myfiles/"+id(tf)+"/text", ali, nil), 200, "text get").json(&tx)
	if tx.Text != "package main\n" || tx.Version != 1 {
		t.Fatalf("text: %+v", tx)
	}
	check(e.do("PUT", "/api/myfiles/"+id(tf)+"/text", ali, map[string]any{"text": "package x\n", "version": 1}), 200, "text put")
	r = check(e.do("PUT", "/api/myfiles/"+id(tf)+"/text", ali, map[string]any{"text": "eski", "version": 1}), 409, "text conflict")
	var conflict struct {
		Error   string       `json:"error"`
		Current myfiles.File `json:"current"`
	}
	json.Unmarshal(r.Body, &conflict)
	if conflict.Current.Version != 2 || conflict.Error == "" {
		t.Fatalf("conflict body: %s", r.Body)
	}
	check(e.do("GET", "/api/myfiles/"+id(img)+"/text", ali, nil), 415, "binary text")

	// parça parça yükleme
	r = check(e.do("POST", "/api/myfiles/uploads", ali, map[string]any{"parentId": nil, "name": "büyük.bin", "size": 10}), 200, "upload start")
	var up struct {
		ID        string `json:"id"`
		Received  int64  `json:"received"`
		ChunkSize int64  `json:"chunkSize"`
	}
	r.json(&up)
	if up.ChunkSize != 8<<20 || up.Received != 0 || up.ID == "" {
		t.Fatalf("start: %s", r.Body)
	}
	check(e.do("PUT", "/api/myfiles/uploads/"+up.ID+"?offset=0", ali, []byte("01234")), 200, "chunk 1")
	r = check(e.do("PUT", "/api/myfiles/uploads/"+up.ID+"?offset=0", ali, []byte("01234")), 409, "wrong offset")
	var oe struct {
		Received int64 `json:"received"`
	}
	json.Unmarshal(r.Body, &oe)
	if oe.Received != 5 {
		t.Fatalf("409 body: %s", r.Body)
	}
	check(e.do("GET", "/api/myfiles/uploads/"+up.ID, veli, nil), 404, "other's upload")
	check(e.do("PUT", "/api/myfiles/uploads/"+up.ID+"?offset=abc", ali, []byte("x")), 400, "bad offset")
	r = check(e.do("GET", "/api/myfiles/uploads/"+up.ID, ali, nil), 200, "upload status")
	if !strings.Contains(string(r.Body), `"received":5`) {
		t.Fatal(string(r.Body))
	}
	check(e.do("PUT", "/api/myfiles/uploads/"+up.ID+"?offset=5", ali, []byte("56789")), 200, "chunk 2")
	r = check(e.do("POST", "/api/myfiles/uploads/"+up.ID+"/complete", ali, nil), 200, "complete")
	r.json(&f)
	if string(check(e.do("GET", "/api/myfiles/"+id(f)+"/content", ali, nil), 200, "uploaded content").Body) != "0123456789" {
		t.Fatal("uploaded content")
	}

	// kota: yönetici ayarlar (kullanıcı başına)
	check(e.do("PUT", "/api/users/ali", ali, map[string]any{"quotaGB": 100}), 403, "member sets quota")
	check(e.do("PUT", "/api/users/ali", adm, map[string]any{"quotaGB": -1}), 400, "negative quota")
	check(e.do("PUT", "/api/users/ali", adm, map[string]any{"quotaGB": 0.000001}), 200, "set quota") // ~1 KB
	if a := e.s.st.AuditList(1); len(a) == 0 || !strings.Contains(a[0].Detail, "kota") {
		t.Fatalf("quota audit: %+v", a)
	}
	var users struct {
		Users []struct {
			Username  string  `json:"username"`
			QuotaGB   float64 `json:"quotaGB"`
			UsedBytes *int64  `json:"usedBytes"`
		} `json:"users"`
	}
	check(e.do("GET", "/api/users", adm, nil), 200, "users").json(&users)
	for _, u := range users.Users {
		if u.Username == "ali" && (u.QuotaGB == 0 || u.UsedBytes == nil || *u.UsedBytes == 0) {
			t.Fatalf("users quota: %+v", u)
		}
	}
	check(e.do("POST", "/api/myfiles/uploads", ali, map[string]any{"name": "kota.bin", "size": 1 << 20}), 413, "quota chunked")
	check(e.do("POST", "/api/myfiles/upload", ali, multipartFile(t, "file", "kota2.bin", make([]byte, 4096))), 413, "quota small")
	check(e.do("PUT", "/api/users/ali", adm, map[string]any{"quotaGB": 0}), 200, "reset quota")
	// varsayılan kota (çalışma alanı ayarı)
	check(e.do("PUT", "/api/workspace", adm, map[string]any{"defaultQuotaGB": 1}), 200, "default quota")
	if e.s.set.Get().Workspace.DefaultQuotaGB != 1 || e.s.userQuota("veli") != 1<<30 {
		t.Fatal("default quota not applied")
	}

	// çöp kutusu
	check(e.do("DELETE", "/api/myfiles/"+id(bin)+"?permanent=1", ali, nil), 409, "permanent live")
	check(e.do("DELETE", "/api/myfiles/"+id(bin), ali, nil), 200, "trash")
	check(e.do("GET", "/api/myfiles?view=trash", ali, nil), 200, "trash list").json(&l)
	if len(l.Items) != 1 || l.Items[0].DeletedAt == nil {
		t.Fatalf("trash: %+v", l.Items)
	}
	check(e.do("POST", "/api/myfiles/"+id(bin)+"/restore", ali, nil), 200, "restore")
	check(e.do("DELETE", "/api/myfiles/"+id(bin), ali, nil), 200, "trash again")
	r = check(e.do("POST", "/api/myfiles/trash/empty", ali, nil), 200, "empty trash")
	if !strings.Contains(string(r.Body), `"freed":10`) {
		t.Fatalf("empty: %s", r.Body)
	}
	// kopyalama ve taşıma
	r = check(e.do("POST", "/api/myfiles/"+id(img)+"/copy", ali, map[string]any{"parentId": nil}), 200, "copy")
	r.json(&f)
	check(e.do("PATCH", "/api/myfiles/"+id(f), ali, map[string]any{"parentId": folder.ID}), 409, "move conflict")
	check(e.do("PATCH", "/api/myfiles/"+id(f), ali, map[string]any{"parentId": folder.ID, "autoRename": true}), 200, "move autoRename")
	check(e.do("PATCH", "/api/myfiles/"+id(folder), ali, map[string]any{"parentId": folder.ID}), 400, "move into self")
}
