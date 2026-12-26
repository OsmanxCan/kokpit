package server

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Güvenlik incelemesindeki açık: kullanıcı silinip aynı adla yeniden açılınca yeni
// kişi eski kişinin özel notlarını, dosyalarını, sohbetlerini, paylaşımlarını ve
// üyeliklerini devralıyordu. Çalışma alanı artık değişmez kullanıcı kimliğiyle tutulur:
// yeni "ali" eski "ali"nin hiçbir verisini görmez.
func TestRecreatedUserInheritsNothingMySQL(t *testing.T) {
	runRecreatedUser(t, filesEnv(t, "KOKPIT_TEST_MYSQL", "mariadb"))
}
func TestRecreatedUserInheritsNothingPostgres(t *testing.T) {
	runRecreatedUser(t, filesEnv(t, "KOKPIT_TEST_PG", "postgres"))
}

func id64(t *testing.T, r resp, what string) int64 {
	t.Helper()
	var v struct {
		ID int64 `json:"id"`
	}
	if r.Code != 200 || r.json(&v) != nil || v.ID <= 0 {
		t.Fatalf("%s: %d %s", what, r.Code, r.Body)
	}
	return v.ID
}

func runRecreatedUser(t *testing.T, e *testEnv) {
	e.addUser("yonetici", roles.Admin)
	e.addUser("ali", roles.Member)
	e.addUser("veli", roles.Member)
	adm, ali, veli := e.login("yonetici"), e.login("ali"), e.login("veli")
	oldID := e.uid("ali")

	// --- eski ali'nin verisi
	note := id64(t, e.do("POST", "/api/notes", ali, map[string]any{"title": "gizli not", "body": "eski alinin sırrı"}), "not")
	file := id64(t, e.do("POST", "/api/myfiles/upload?parent=root", ali, multipartFile(t, "file", "gizli.txt", []byte("eski alinin dosyası"))), "dosya")
	chat := id64(t, e.do("POST", "/api/chats/direct", ali, map[string]any{"username": "veli"}), "sohbet")
	if r := e.do("POST", "/api/chats/"+strconv.FormatInt(chat, 10)+"/messages", ali, map[string]any{"body": "eski alinin mesajı"}); r.Code != 200 {
		t.Fatalf("mesaj: %d %s", r.Code, r.Body)
	}
	folder := id64(t, e.do("POST", "/api/myfiles/folders", veli, map[string]any{"parentId": nil, "name": "ortak"}), "klasör")
	if r := e.do("PUT", "/api/myfiles/"+strconv.FormatInt(folder, 10)+"/shares", veli, map[string]any{"shares": []map[string]any{{"username": "ali", "canEdit": true}}}); r.Code != 200 {
		t.Fatalf("klasör paylaş: %d %s", r.Code, r.Body)
	}
	proj := id64(t, e.do("POST", "/api/projects", veli, map[string]any{"name": "proje"}), "proje")
	if r := e.do("PUT", "/api/projects/"+strconv.FormatInt(proj, 10)+"/members", veli, map[string]any{"members": []map[string]any{
		{"username": "veli", "role": "owner"}, {"username": "ali", "role": "editor"}}}); r.Code != 200 {
		t.Fatalf("proje üyesi: %d %s", r.Code, r.Body)
	}
	// eski ali paylaşılanı ve bildirimi görüyor (kontrol)
	if r := e.do("GET", "/api/myfiles?view=shared", ali, nil); !strings.Contains(string(r.Body), `"ortak"`) {
		t.Fatalf("eski ali paylaşılanı görmüyor: %s", r.Body)
	}
	if r := e.do("GET", "/api/notifications", ali, nil); !strings.Contains(string(r.Body), "paylaştı") {
		t.Fatalf("eski ali bildirimi yok: %s", r.Body)
	}
	// veritabanında kullanıcı adı değil kimlik var
	var owner string
	e.s.WS.Run(t.Context(), func(db *sql.DB, pg bool) error {
		return db.QueryRowContext(t.Context(), workspace.Rebind("SELECT owner FROM kokpit_notes WHERE id = ?", pg), note).Scan(&owner)
	})
	if owner != oldID || !userref.IsIDFormat(owner) {
		t.Fatalf("notun sahibi kimlik değil: %q", owner)
	}

	// --- yönetici ali'yi siler ve aynı adla yeniden davet eder
	if r := e.do("DELETE", "/api/users/ali", adm, nil); r.Code != 200 {
		t.Fatalf("sil: %d %s", r.Code, r.Body)
	}
	if r := e.do("GET", "/api/notes", ali, nil); r.Code != 401 {
		t.Fatalf("silinen kullanıcının oturumu: %d", r.Code)
	}
	tok := inviteToken(t, e.do("POST", "/api/users/invite", adm, map[string]any{"username": "ali", "role": roles.Member}))
	var st struct{ Secret string }
	if r := e.do("POST", "/api/invite/"+tok+"/start", "", map[string]any{"password": "cok-guclu-sifre-1"}); r.Code != 200 || r.json(&st) != nil {
		t.Fatalf("davet başlat: %d %s", r.Code, r.Body)
	}
	r := e.do("POST", "/api/invite/"+tok+"/complete", "", map[string]any{"password": "cok-guclu-sifre-1", "code": totpNow(st.Secret, 0)})
	if r.Code != 200 || r.Cookie == "" {
		t.Fatalf("davet tamamla: %d %s", r.Code, r.Body)
	}
	newAli := r.Cookie
	if id := e.uid("ali"); id == oldID || !userref.IsIDFormat(id) {
		t.Fatalf("yeni ali eski kimliği aldı: %s", id)
	}

	// --- yeni ali eski verinin hiçbirini görmez
	empty := func(path, want string) {
		t.Helper()
		r := e.do("GET", path, newAli, nil)
		if r.Code != 200 || !strings.Contains(string(r.Body), want) {
			t.Fatalf("%s: %d %s", path, r.Code, r.Body)
		}
		for _, leak := range []string{"gizli", "eski alinin", "ortak", `"proje"`} {
			if strings.Contains(string(r.Body), leak) {
				t.Fatalf("%s eski veriyi sızdırdı (%s): %s", path, leak, r.Body)
			}
		}
	}
	empty("/api/notes", "[]")
	empty("/api/notes?shared=1", "[]")
	empty("/api/myfiles", `"items":[]`)
	empty("/api/myfiles?view=shared", `"items":[]`)
	empty("/api/myfiles?view=recent", `"items":[]`)
	empty("/api/chats", "[]")
	empty("/api/projects", "[]")
	empty("/api/notifications", `"items":[]`)
	for _, p := range []string{
		"/api/notes/" + strconv.FormatInt(note, 10),
		"/api/myfiles/" + strconv.FormatInt(file, 10),
		"/api/myfiles/" + strconv.FormatInt(file, 10) + "/content",
		"/api/myfiles/" + strconv.FormatInt(folder, 10),
		"/api/chats/" + strconv.FormatInt(chat, 10),
		"/api/chats/" + strconv.FormatInt(chat, 10) + "/messages",
		"/api/projects/" + strconv.FormatInt(proj, 10),
	} {
		if r := e.do("GET", p, newAli, nil); r.Code != 404 {
			t.Fatalf("%s yeni aliye açık: %d %s", p, r.Code, r.Body)
		}
	}
	if r := e.do("GET", "/api/myfiles", newAli, nil); !strings.Contains(string(r.Body), `"used":0`) {
		t.Fatalf("eski alinin kullanımı yeni aliye sayıldı: %s", r.Body)
	}

	// --- silinen kullanıcının paylaşımları temizlenir (1.1.1); veli listede görmez
	r = e.do("GET", "/api/myfiles/"+strconv.FormatInt(folder, 10), veli, nil)
	var f struct {
		Shares []struct {
			Username, DisplayName string
			CanEdit               bool
		} `json:"shares"`
	}
	if r.Code != 200 || r.json(&f) != nil || len(f.Shares) != 0 {
		t.Fatalf("silinen kullanıcının paylaşımı temizlenmedi: %s", r.Body)
	}
	r = e.do("GET", "/api/chats/"+strconv.FormatInt(chat, 10), veli, nil)
	var c struct {
		Name    string
		Members []struct{ Username, DisplayName string }
	}
	if r.Code != 200 || r.json(&c) != nil || c.Name != userref.DeletedName || len(c.Members) != 2 {
		t.Fatalf("veli sohbeti: %s", r.Body)
	}
	r = e.do("GET", "/api/chats/"+strconv.FormatInt(chat, 10)+"/messages", veli, nil)
	var page struct {
		Messages []struct{ Author, AuthorName, Body string }
	}
	if r.Code != 200 || r.json(&page) != nil || len(page.Messages) != 1 || page.Messages[0].Author != "" || page.Messages[0].AuthorName != userref.DeletedName {
		t.Fatalf("silinmiş yazar: %s", r.Body)
	}
	r = e.do("GET", "/api/projects/"+strconv.FormatInt(proj, 10), veli, nil)
	if r.Code != 200 || strings.Contains(string(r.Body), `"displayName":"Silinmiş kullanıcı"`) {
		t.Fatalf("silinen proje üyeliği temizlenmedi: %s", r.Body)
	}

	// --- yeni ali ile veli arasında yeni (ayrı) bir birebir sohbet açılır
	chat2 := id64(t, e.do("POST", "/api/chats/direct", veli, map[string]any{"username": "ali"}), "yeni sohbet")
	if chat2 == chat {
		t.Fatal("yeni ali eski birebir sohbete bağlandı")
	}
	if r := e.do("GET", "/api/chats", newAli, nil); !strings.Contains(string(r.Body), `"id":`+strconv.FormatInt(chat2, 10)) || strings.Contains(string(r.Body), "eski alinin") {
		t.Fatalf("yeni sohbet: %s", r.Body)
	}
	// API kullanıcı adı konuşur: yeni sohbette üyeler adlarıyla görünür, kimlik sızmaz
	r = e.do("GET", "/api/chats/"+strconv.FormatInt(chat2, 10), newAli, nil)
	if !strings.Contains(string(r.Body), `"username":"veli"`) || !strings.Contains(string(r.Body), `"username":"ali"`) || strings.Contains(string(r.Body), e.uid("ali")) {
		t.Fatalf("sohbet üyeleri: %s", r.Body)
	}

	// --- "u_" ile başlayan yeni kullanıcı adı reddedilir
	if r := e.do("POST", "/api/users/invite", adm, map[string]any{"username": "u_" + strings.TrimPrefix(e.uid("veli"), "u_"), "role": roles.Member}); r.Code != 400 {
		t.Fatalf("ayrılmış ad: %d %s", r.Code, r.Body)
	}
}

// Not, görev ve sohbet ekleri yükleyenin depolama kotasına sayılır (Dosyalarım ile
// ortak kota): kota doluysa ek yüklemesi 413 alır; kullanım her yerde birlikte görünür.
func TestAttachmentQuotaMySQL(t *testing.T) {
	runAttachmentQuota(t, filesEnv(t, "KOKPIT_TEST_MYSQL", "mariadb"))
}
func TestAttachmentQuotaPostgres(t *testing.T) {
	runAttachmentQuota(t, filesEnv(t, "KOKPIT_TEST_PG", "postgres"))
}

func runAttachmentQuota(t *testing.T, e *testEnv) {
	e.addUser("yonetici", roles.Admin)
	e.addUser("ali", roles.Member)
	if _, err := e.s.st.ModifyUser("ali", func(u *store.User, _ []store.User) error { u.QuotaBytes = 1000; return nil }); err != nil {
		t.Fatal(err)
	}
	adm, ali := e.login("yonetici"), e.login("ali")
	note := id64(t, e.do("POST", "/api/notes", ali, map[string]any{"title": "n", "body": "b"}), "not")
	att := func(n int) resp {
		return e.do("POST", "/api/attachments?kind=note&ref="+strconv.FormatInt(note, 10), ali, multipartFile(t, "file", "ek.bin", []byte(strings.Repeat("x", n))))
	}
	if r := e.do("POST", "/api/myfiles/upload?parent=root", ali, multipartFile(t, "file", "a.bin", []byte(strings.Repeat("a", 600)))); r.Code != 200 {
		t.Fatalf("dosya: %d %s", r.Code, r.Body)
	}
	if r := att(600); r.Code != 413 || r.errMsg() != "Depolama kotası doldu" {
		t.Fatalf("kotayı aşan ek: %d %s", r.Code, r.Body)
	}
	attID := id64(t, att(300), "ek")
	usage := func() (used, quota int64) {
		var l struct {
			Usage struct{ Used, Quota int64 } `json:"usage"`
		}
		if r := e.do("GET", "/api/myfiles", ali, nil); r.Code != 200 || r.json(&l) != nil {
			t.Fatalf("liste: %d %s", r.Code, r.Body)
		}
		return l.Usage.Used, l.Usage.Quota
	}
	if u, q := usage(); u != 900 || q != 1000 {
		t.Fatalf("kullanım (dosya + ek): %d / %d", u, q)
	}
	var users struct {
		Users []struct {
			Username  string `json:"username"`
			UsedBytes *int64 `json:"usedBytes"`
		} `json:"users"`
	}
	r := e.do("GET", "/api/users", adm, nil)
	if r.Code != 200 || json.Unmarshal(r.Body, &users) != nil {
		t.Fatalf("kullanıcılar: %d %s", r.Code, r.Body)
	}
	found := false
	for _, u := range users.Users {
		if u.Username == "ali" {
			found = u.UsedBytes != nil && *u.UsedBytes == 900
		}
	}
	if !found {
		t.Fatalf("yönetici listesinde birleşik kullanım yok: %s", r.Body)
	}
	// ekler kotayı doldurduğu için dosya yüklemesi de reddedilir
	if r := e.do("POST", "/api/myfiles/upload?parent=root", ali, multipartFile(t, "file", "b.bin", []byte(strings.Repeat("b", 200)))); r.Code != 413 {
		t.Fatalf("ekler sayılmadan dosya yüklendi: %d %s", r.Code, r.Body)
	}
	// ek silinince yer açılır
	if r := e.do("DELETE", "/api/attachments/"+strconv.FormatInt(attID, 10), ali, nil); r.Code != 200 {
		t.Fatalf("ek sil: %d %s", r.Code, r.Body)
	}
	if u, _ := usage(); u != 600 {
		t.Fatalf("ek silindikten sonra kullanım: %d", u)
	}
	id64(t, att(400), "ek (yer açıldı)")
}
