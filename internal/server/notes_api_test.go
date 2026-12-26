package server

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Çalışma alanı yokken Notlar ve ek uçları 503 döner (yetki kontrolünden sonra).
func TestNotesNotReady(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("uye", roles.Member)
	tok := e.login("uye")
	for _, c := range []struct{ m, p string }{
		{"GET", "/api/notes"}, {"GET", "/api/notes/1"}, {"GET", "/api/notes/folders"}, {"GET", "/api/notes/tags"},
		{"GET", "/api/attachments/1"}, {"DELETE", "/api/attachments/1"},
	} {
		r := e.do(c.m, c.p, tok, nil)
		if r.Code != 503 || !strings.Contains(r.errMsg(), "hazır değil") {
			t.Errorf("%s %s → %d %s", c.m, c.p, r.Code, r.Body)
		}
	}
	if r := e.do("POST", "/api/notes", tok, map[string]any{"title": "x"}); r.Code != 503 {
		t.Errorf("create → %d", r.Code)
	}
	// /api/notes/{id}/{sub}: sadece shares
	if r := e.do("PUT", "/api/notes/1/baska", tok, map[string]any{}); r.Code != 404 {
		t.Errorf("bilinmeyen alt yol → %d", r.Code)
	}
}

func multipartFile(t *testing.T, field, name string, data []byte) multipartBody {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if field != "" {
		fw, err := mw.CreateFormFile(field, name)
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(data)
	} else {
		mw.WriteField("baska", "x")
	}
	mw.Close()
	return multipartBody{b.Bytes(), mw.FormDataContentType()}
}

// notesEnv gerçek veritabanına kurulmuş çalışma alanıyla test sunucusu.
func notesEnv(t *testing.T, envVar, engine string) *testEnv {
	t.Helper()
	dsn := os.Getenv(envVar)
	if dsn == "" {
		t.Skipf("%s ayarlı değil", envVar)
	}
	u, _ := url.Parse(dsn)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	in := dbconn.Input{Name: "notes http", Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw,
		Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
	p, _ := dbconn.Normalize(in)
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	const name = "kp_notes_http"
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
	e.h = e.s.Handler()
	return e
}

func TestNotesHTTPMySQL(t *testing.T)    { runNotesHTTP(t, notesEnv(t, "KOKPIT_TEST_MYSQL", "mariadb")) }
func TestNotesHTTPPostgres(t *testing.T) { runNotesHTTP(t, notesEnv(t, "KOKPIT_TEST_PG", "postgres")) }

func runNotesHTTP(t *testing.T, e *testEnv) {
	okurRole, err := e.s.Roles.Create(roles.Input{Name: "Not okuyucu", Apps: map[string]roles.Level{"notes": roles.View}}, e.s.connExists)
	if err != nil {
		t.Fatal(err)
	}
	yokRole, err := e.s.Roles.Create(roles.Input{Name: "Notsuz", Apps: map[string]roles.Level{"contacts": roles.View}}, e.s.connExists)
	if err != nil {
		t.Fatal(err)
	}
	e.addUser("ali", roles.Member)
	e.addUser("veli", roles.Member)
	e.addUser("okur", okurRole.ID)
	e.addUser("yok", yokRole.ID)
	e.addUser("yonetici", roles.Admin)
	ali, veli, okur, yok, adm := e.login("ali"), e.login("veli"), e.login("okur"), e.login("yok"), e.login("yonetici")

	// notes izni olmayan: bütün Notlar uçları 403
	for _, c := range []struct{ m, p string }{{"GET", "/api/notes"}, {"GET", "/api/notes/folders"}, {"GET", "/api/notes/tags"}, {"POST", "/api/notes"}, {"GET", "/api/notes/1"}} {
		if r := e.do(c.m, c.p, yok, map[string]any{}); r.Code != 403 {
			t.Errorf("notsuz %s %s → %d", c.m, c.p, r.Code)
		}
	}
	// görüntüle: oluşturamaz
	if r := e.do("POST", "/api/notes", okur, map[string]any{"title": "x"}); r.Code != 403 {
		t.Fatalf("view create → %d", r.Code)
	}
	if r := e.do("POST", "/api/notes/folders", okur, map[string]any{"name": "x"}); r.Code != 403 {
		t.Fatalf("view folder → %d", r.Code)
	}
	if r := e.do("GET", "/api/notes", okur, nil); r.Code != 200 || string(bytes.TrimSpace(r.Body)) != "[]" {
		t.Fatalf("view list → %d %s", r.Code, r.Body)
	}

	var note struct {
		ID      int64  `json:"id"`
		Title   string `json:"title"`
		Version int    `json:"version"`
		CanEdit bool   `json:"canEdit"`
		IsOwner bool   `json:"isOwner"`
		Shares  []struct {
			Username string `json:"username"`
			CanEdit  bool   `json:"canEdit"`
		} `json:"shares"`
		Attachments []struct {
			ID  int64  `json:"id"`
			URL string `json:"url"`
		} `json:"attachments"`
	}
	r := e.do("POST", "/api/notes", ali, map[string]any{"title": "Gizli", "body": "**gövde**", "tags": []string{"a"}})
	if r.Code != 200 || r.json(&note) != nil || note.ID == 0 || !note.IsOwner || note.Version != 1 {
		t.Fatalf("create → %d %s", r.Code, r.Body)
	}
	np := "/api/notes/" + strconv.FormatInt(note.ID, 10)

	// başkasının özel notu: yönetici dahil herkese 404
	for name, tok := range map[string]string{"veli": veli, "okur": okur, "yonetici": adm} {
		if r := e.do("GET", np, tok, nil); r.Code != 404 {
			t.Errorf("%s GET özel → %d", name, r.Code)
		}
		if r := e.do("PUT", np, tok, map[string]any{"title": "x", "version": 1}); r.Code != 404 {
			t.Errorf("%s PUT özel → %d", name, r.Code)
		}
		if r := e.do("DELETE", np, tok, nil); r.Code != 404 {
			t.Errorf("%s DELETE özel → %d", name, r.Code)
		}
		if r := e.do("PUT", np+"/shares", tok, map[string]any{"shares": []any{}}); r.Code != 404 {
			t.Errorf("%s shares özel → %d", name, r.Code)
		}
		if r := e.do("GET", "/api/notes", tok, nil); string(bytes.TrimSpace(r.Body)) != "[]" {
			t.Errorf("%s listesi: %s", name, r.Body)
		}
	}

	// paylaşım: sadece notes ≥ view olan aktif kullanıcılar
	for _, bad := range []string{"yok", "olmayan"} {
		if r := e.do("PUT", np+"/shares", ali, map[string]any{"shares": []map[string]any{{"username": bad}}}); r.Code != 400 {
			t.Errorf("paylaş %s → %d %s", bad, r.Code, r.Body)
		}
	}
	if r := e.do("PUT", np+"/shares", ali, map[string]any{"shares": []map[string]any{{"username": "veli"}, {"username": "okur", "canEdit": true}}}); r.Code != 200 {
		t.Fatalf("paylaş → %d %s", r.Code, r.Body)
	}
	var nl workspace.NotificationList
	e.do("GET", "/api/notifications", veli, nil).json(&nl)
	if nl.Unread != 1 || nl.Items[0].Kind != "note_shared" || nl.Items[0].Link != "/notlar?not="+strconv.FormatInt(note.ID, 10) {
		t.Fatalf("bildirim: %+v", nl)
	}
	e.do("GET", np, ali, nil).json(&note)
	if len(note.Shares) != 2 {
		t.Fatalf("shares: %+v", note.Shares)
	}
	// veli: okur ama düzenleyemez; okur: paylaşımda düzenleme var ama seviye view
	note.Shares = nil
	if r := e.do("GET", np, veli, nil); r.Code != 200 || r.json(&note) != nil || note.CanEdit || note.IsOwner || note.Shares != nil {
		t.Fatalf("veli GET → %d %s", r.Code, r.Body)
	}
	if r := e.do("PUT", np, veli, map[string]any{"title": "x", "version": 1}); r.Code != 403 {
		t.Fatalf("veli PUT → %d", r.Code)
	}
	if r := e.do("PUT", np, okur, map[string]any{"title": "x", "version": 1}); r.Code != 403 {
		t.Fatalf("okur PUT → %d", r.Code)
	}
	if r := e.do("DELETE", np, veli, nil); r.Code != 403 {
		t.Fatalf("veli DELETE → %d", r.Code)
	}
	// veli'ye düzenleme izni
	e.do("PUT", np+"/shares", ali, map[string]any{"shares": []map[string]any{{"username": "veli", "canEdit": true}, {"username": "okur"}}})
	if r := e.do("PUT", np, veli, map[string]any{"title": "Veli'nin", "version": 1}); r.Code != 200 || r.json(&note) != nil || note.Version != 2 {
		t.Fatalf("veli düzenle → %d %s", r.Code, r.Body)
	}
	// sürüm çakışması: 409 + güncel hal
	r = e.do("PUT", np, ali, map[string]any{"body": "eski", "version": 1})
	var conflict struct {
		Error   string `json:"error"`
		Current struct {
			Version int    `json:"version"`
			Title   string `json:"title"`
		} `json:"current"`
	}
	if r.Code != 409 || r.json(&conflict) != nil || conflict.Error == "" || conflict.Current.Version != 2 || conflict.Current.Title != "Veli'nin" {
		t.Fatalf("çakışma → %d %s", r.Code, r.Body)
	}
	if r := e.do("PUT", np, ali, map[string]any{"title": "x"}); r.Code != 400 {
		t.Fatalf("sürümsüz → %d", r.Code)
	}
	// klasör: başkasının klasörü kullanılamaz; null ile kaldırılır
	var f struct {
		ID int64 `json:"id"`
	}
	if r := e.do("POST", "/api/notes/folders", veli, map[string]any{"name": "Veli klasörü"}); r.Code != 200 || r.json(&f) != nil {
		t.Fatalf("klasör → %d %s", r.Code, r.Body)
	}
	if r := e.do("PUT", np, ali, map[string]any{"folderId": f.ID, "version": 2}); r.Code != 404 {
		t.Fatalf("başkasının klasörü → %d %s", r.Code, r.Body)
	}
	if r := e.do("PUT", np, ali, map[string]any{"folderId": nil, "pinned": true, "version": 2}); r.Code != 200 {
		t.Fatalf("folderId null → %d %s", r.Code, r.Body)
	}
	if r := e.do("PUT", "/api/notes/folders/"+strconv.FormatInt(f.ID, 10), ali, map[string]any{"name": "x"}); r.Code != 404 {
		t.Fatalf("başkasının klasörünü düzenle → %d", r.Code)
	}
	if r := e.do("DELETE", "/api/notes/folders/"+strconv.FormatInt(f.ID, 10), ali, nil); r.Code != 404 {
		t.Fatalf("başkasının klasörünü sil → %d", r.Code)
	}

	// ---- ekler ----
	ap := "/api/attachments?kind=note&ref=" + strconv.FormatInt(note.ID, 10)
	png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), bytes.Repeat([]byte{7}, 64)...)
	var img, doc struct {
		ID       int64  `json:"id"`
		Filename string `json:"filename"`
		Mime     string `json:"mime"`
		Size     int64  `json:"size"`
		URL      string `json:"url"`
	}
	if r := e.do("POST", ap, ali, multipartFile(t, "file", "ğüş resim.png", png)); r.Code != 200 || r.json(&img) != nil || img.Mime != "image/png" || img.URL != "/api/attachments/"+strconv.FormatInt(img.ID, 10) {
		t.Fatalf("yükle → %d %s", r.Code, r.Body)
	}
	if r := e.do("POST", ap, veli, multipartFile(t, "file", "sayfa.html", []byte("<html><script>alert(1)</script></html>"))); r.Code != 200 || r.json(&doc) != nil || doc.Mime != "text/html" {
		t.Fatalf("editör yükle → %d %s", r.Code, r.Body)
	}
	for name, c := range map[string]struct {
		tok  string
		want int
	}{"okur": {okur, 403}, "yonetici": {adm, 404}, "yok": {yok, 404}} {
		if r := e.do("POST", ap, c.tok, multipartFile(t, "file", "x.txt", []byte("x"))); r.Code != c.want {
			t.Errorf("%s yükle → %d (beklenen %d) %s", name, r.Code, c.want, r.Body)
		}
	}
	if r := e.do("POST", ap, ali, multipartFile(t, "", "", nil)); r.Code != 400 {
		t.Fatalf("dosyasız → %d", r.Code)
	}
	if r := e.do("POST", "/api/attachments?kind=dosya&ref=1", ali, multipartFile(t, "file", "x", []byte("x"))); r.Code != 400 {
		t.Fatalf("geçersiz tür → %d", r.Code)
	}
	if r := e.do("POST", "/api/attachments?kind=task&ref=1", ali, multipartFile(t, "file", "x", []byte("x"))); r.Code != 400 && r.Code != 404 {
		t.Fatalf("görev denetleyicisi yokken → %d", r.Code)
	}
	if r := e.do("POST", ap, ali, map[string]any{"x": 1}); r.Code != 400 {
		t.Fatalf("multipart olmayan → %d", r.Code)
	}
	// indirme: resim satır içi, diğerleri indirme olarak; güvenli başlıklar
	r = e.do("GET", img.URL, okur, nil)
	if r.Code != 200 || !bytes.Equal(r.Body, png) || r.Header.Get("Content-Type") != "image/png" ||
		!strings.HasPrefix(r.Header.Get("Content-Disposition"), "inline") || !strings.Contains(r.Header.Get("Content-Disposition"), "filename*=utf-8''") ||
		r.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(r.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("resim indir → %d %v", r.Code, r.Header)
	}
	r = e.do("GET", doc.URL, ali, nil)
	if r.Code != 200 || r.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") ||
		!strings.HasPrefix(r.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("html indir → %d %v", r.Code, r.Header)
	}
	for name, tok := range map[string]string{"yonetici": adm, "yok": yok} {
		if r := e.do("GET", img.URL, tok, nil); r.Code != 404 {
			t.Errorf("%s indir → %d", name, r.Code)
		}
	}
	if r := e.do("GET", "/api/attachments/999999", ali, nil); r.Code != 404 {
		t.Fatalf("olmayan ek → %d", r.Code)
	}
	if r := e.do("GET", "/api/attachments/abc", ali, nil); r.Code != 404 {
		t.Fatalf("geçersiz kimlik → %d", r.Code)
	}
	e.do("GET", np, okur, nil).json(&note)
	if len(note.Attachments) != 2 {
		t.Fatalf("not ekleri: %+v", note.Attachments)
	}
	if r := e.do("DELETE", doc.URL, okur, nil); r.Code != 403 {
		t.Fatalf("okur ek sil → %d", r.Code)
	}
	if r := e.do("DELETE", doc.URL, adm, nil); r.Code != 404 {
		t.Fatalf("yönetici ek sil → %d", r.Code)
	}
	if r := e.do("DELETE", doc.URL, veli, nil); r.Code != 200 {
		t.Fatalf("editör ek sil → %d", r.Code)
	}
	if r := e.do("GET", doc.URL, ali, nil); r.Code != 404 {
		t.Fatalf("silinen ek → %d", r.Code)
	}

	// not silinince ek de gider
	if r := e.do("DELETE", np, ali, nil); r.Code != 200 {
		t.Fatalf("sil → %d %s", r.Code, r.Body)
	}
	if r := e.do("GET", img.URL, ali, nil); r.Code != 404 {
		t.Fatalf("silinen notun eki → %d", r.Code)
	}
	if ents, _ := os.ReadDir(e.s.Att.Dir()); len(ents) != 0 {
		t.Fatalf("diskte %d dosya kaldı", len(ents))
	}
	if r := e.do("GET", np, veli, nil); r.Code != 404 {
		t.Fatalf("silinen not → %d", r.Code)
	}
}
