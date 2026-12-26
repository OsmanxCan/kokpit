package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/chat"
	"github.com/OsmanxCan/kokpit/internal/crypt"
	"github.com/OsmanxCan/kokpit/internal/mobile"
	"github.com/OsmanxCan/kokpit/internal/quake"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/yanki"
)

// phone telefonu taklit eder.
type phone struct {
	e        *testEnv
	id       *yanki.Identity
	token    string
	deviceID string
	server   string
	req      syncRequest
	chats    []chat.MeshChat
}

func (e *testEnv) mobile() {
	reg, err := mobile.Open(e.t.TempDir())
	if err != nil {
		e.t.Fatal(err)
	}
	e.s.Mobile = reg
}

func (e *testEnv) enroll(user, secret string, id *yanki.Identity) (resp, *phone) {
	code, err := crypt.TOTPCode(secret, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	r := e.do("POST", "/api/mobile/enroll", "", map[string]string{"username": user, "password": "dogru-sifre-123", "code": code, "device": "Tecno", "identity": id.Public.String()})
	var v struct{ Token, DeviceID, Server string }
	r.json(&v)
	return r, &phone{e: e, id: id, token: v.Token, deviceID: v.DeviceID, server: v.Server}
}

func (e *testEnv) newPhone(user string) *phone {
	e.t.Helper()
	id, _ := yanki.NewIdentity()
	secret := e.addUser(user, roles.Member)
	r, p := e.enroll(user, secret, id)
	if r.Code != 200 || p.token == "" {
		e.t.Fatalf("kayıt: %d %s", r.Code, r.Body)
	}
	return p
}

func (p *phone) do(method, path string, body any) resp {
	b, _ := json.Marshal(body)
	return p.e.doHeaders(method, path, "", b, map[string]string{"Authorization": "Bearer " + p.token})
}

func (p *phone) sync(packets ...[]byte) syncResponse {
	p.e.t.Helper()
	p.req.Packets = packets
	r := p.do("POST", "/api/mobile/sync", p.req)
	var out syncResponse
	if err := r.json(&out); err != nil || r.Code != 200 {
		p.e.t.Fatalf("eşitleme: %d %s", r.Code, r.Body)
	}
	p.req.Cursor, p.req.Changed, p.req.Carry, p.req.ChatsHash = out.Cursor, out.Changed, out.Carry, out.ChatsHash
	if out.Chats != nil {
		p.chats = out.Chats
	}
	return out
}

func (p *phone) group(chatID int64) yanki.Group {
	p.e.t.Helper()
	for _, c := range p.chats {
		for _, k := range c.Keys {
			if c.ID == chatID && k.Current {
				var g yanki.Group
				a, _ := hex.DecodeString(k.ID)
				b, _ := hex.DecodeString(k.Key)
				copy(g.ID[:], a)
				copy(g.Key[:], b)
				return g
			}
		}
	}
	p.e.t.Fatalf("sohbetin anahtarı yok: %+v", p.chats)
	return yanki.Group{}
}

func (p *phone) write(g yanki.Group, n byte, at time.Time, body string) []byte {
	pk, err := p.id.SealGroup(g, [16]byte{n, 1}, at.UnixMilli(), yanki.EncodeText(yanki.Text{Name: "x", Body: body}))
	if err != nil {
		p.e.t.Fatal(err)
	}
	return pk.Encode()
}

func bodies(l []chat.MeshMessage) string {
	var out []string
	for _, m := range l {
		if !m.System {
			out = append(out, m.Body)
		}
	}
	return strings.Join(out, ",")
}

func TestMobileEnroll(t *testing.T) {
	e := newTestEnv(t)
	id, _ := yanki.NewIdentity()
	if r := e.do("POST", "/api/mobile/enroll", "", nil); r.Code != 503 {
		t.Fatalf("kapalı: %d", r.Code)
	}
	e.mobile()
	secret := e.addUser("patron", roles.Admin)
	if r := e.do("POST", "/api/mobile/enroll", "", map[string]string{"username": "patron", "password": "dogru-sifre-123", "code": "000000", "identity": id.Public.String()}); r.Code != 401 {
		t.Fatalf("2FA'sız: %d", r.Code)
	}
	if r := e.do("POST", "/api/mobile/enroll", "", map[string]string{"username": "patron", "identity": "00"}); r.Code != 400 {
		t.Fatalf("kimlik: %d", r.Code)
	}
	r, p := e.enroll("patron", secret, id)
	if r.Code != 200 || p.server != e.s.Mobile.Server.Public.String() {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if r := p.do("GET", "/api/auth/me", nil); r.Code != 200 {
		t.Fatalf("me: %d", r.Code)
	}
	// yönetici olsa bile telefonun anahtarı sunucu sayfalarını açmaz
	for _, x := range []string{"/api/overview", "/api/files/roots", "/api/terminal", "/api/firewall", "/api/deploy", "/api/cloudflare"} {
		if r := p.do("GET", x, nil); r.Code != 403 {
			t.Errorf("%s: %d", x, r.Code)
		}
	}
	web := e.login("patron")
	if r := e.do("POST", "/api/mobile/sync", web, map[string]any{}); r.Code != 403 {
		t.Fatalf("web oturumuyla eşitleme: %d", r.Code)
	}
	if out := p.sync(); out.Workspace {
		t.Fatal("çalışma alanı yokken açık göründü")
	}
	if r := e.do("GET", "/api/mobile/devices", web, nil); !strings.Contains(string(r.Body), "Tecno") || strings.Contains(string(r.Body), "tokenHash") {
		t.Fatalf("%s", r.Body)
	}
	e.addUser("baska", roles.Admin)
	if r := e.do("DELETE", "/api/mobile/devices/"+p.deviceID, e.login("baska"), nil); r.Code != 404 {
		t.Fatalf("başkasının cihazı: %d", r.Code)
	}
	if r := e.do("DELETE", "/api/mobile/devices/"+p.deviceID, web, nil); r.Code != 200 {
		t.Fatalf("iptal: %d", r.Code)
	}
	if r := p.do("GET", "/api/auth/me", nil); r.Code != 401 {
		t.Fatalf("iptal edilen cihaz: %d", r.Code)
	}
}

// panel uygulamanın içinde açılan ekranın çerezini alır.
func (p *phone) panel(admin bool) string {
	p.e.t.Helper()
	r := p.do("POST", "/api/mobile/session", map[string]bool{"admin": admin})
	if r.Code != 200 {
		p.e.t.Fatalf("oturum: %d %s", r.Code, r.Body)
	}
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		if c.Name == cookieName {
			return c.Value
		}
	}
	p.e.t.Fatal("çerez yok")
	return ""
}

func TestMobilePanel(t *testing.T) {
	e := newTestEnv(t)
	e.mobile()
	e.setWorkspace(true)
	id, _ := yanki.NewIdentity()
	_, p := e.enroll("patron", e.addUser("patron", roles.Admin), id)
	uye := e.newPhone("uye")

	want := func(cookie, method, path string, code int) {
		t.Helper()
		if r := e.do(method, path, cookie, map[string]any{}); r.Code != code {
			t.Errorf("%s %s → %d, beklenen %d (%s)", method, path, r.Code, code, r.Body)
		}
	}
	plain := p.panel(false)
	want(plain, "GET", "/api/auth/me", 200)
	want(plain, "GET", "/api/users", 403) // ekran kilidi açılmadı
	want(plain, "POST", "/api/mobile/session", 403)
	open := p.panel(true)
	want(plain, "GET", "/api/auth/me", 401) // önceki ekran kapandı
	want(open, "GET", "/api/users", 200)
	want(open, "GET", "/api/settings", 200)
	for _, path := range []string{"/api/files/roots", "/api/terminal", "/api/firewall", "/api/deploy", "/api/cloudflare", "/api/audit", "/api/filesx"} {
		if r := e.do("GET", path, open, nil); r.Code != 403 && r.Code != 404 {
			t.Errorf("%s açık: %d", path, r.Code)
		}
		if r := p.do("GET", path, nil); r.Code != 403 && r.Code != 404 {
			t.Errorf("%s anahtarla açık: %d", path, r.Code)
		}
	}
	if r := e.do("PUT", "/api/settings", open, map[string]any{"terminalOff": false}); r.Code != 403 {
		t.Errorf("terminal telefondan açıldı: %d", r.Code)
	}
	if r := e.do("PUT", "/api/settings", open, map[string]any{"sessionIpBind": true}); r.Code != 200 {
		t.Errorf("ayar: %d %s", r.Code, r.Body)
	}
	// yetkisiz kullanıcı "admin" istese de yönetici olamaz
	want(uye.panel(true), "GET", "/api/users", 403)
	var me struct{ App *struct{ Admin bool } }
	e.do("GET", "/api/auth/me", open, nil).json(&me)
	if me.App == nil || !me.App.Admin {
		t.Error("arayüz uygulamada olduğunu bilmiyor")
	}
	// IP bağlama telefonu düşürmez; kaydı silinince ekran da kapanır
	e.s.Mobile.Remove(e.uid("patron"), p.deviceID)
	want(open, "GET", "/api/auth/me", 401)
}

func TestMobileNotices(t *testing.T) {
	e := newTestEnv(t)
	e.mobile()
	e.setWorkspace(true)
	p := e.newPhone("ayse")
	e.s.PushNotify(e.uid("ayse"), "x", "Eski", "", "/gorevler")
	out := p.sync()
	if len(out.Notices) != 0 || out.LastNotice == 0 {
		t.Fatalf("%+v", out)
	}
	p.req.Notices, p.req.Wait = out.LastNotice, 20
	go func() {
		time.Sleep(200 * time.Millisecond)
		e.s.PushUser(e.uid("ayse"), "Mesaj", "", "/sohbet?id=1", "sohbet-1", true)
		e.s.PushNotify(e.uid("ayse"), "task", "Görev atandı", "Rapor", "/gorevler?gorev=3")
	}()
	start := time.Now()
	out = p.sync()
	if len(out.Notices) != 1 || out.Notices[0].Title != "Görev atandı" || time.Since(start) > 5*time.Second {
		t.Fatalf("%v %+v", time.Since(start), out.Notices)
	}
	p.req.Notices, p.req.Wait = out.LastNotice, 0
	if out := p.sync(); len(out.Notices) != 0 || out.LastNotice != p.req.Notices {
		t.Fatalf("%+v", out)
	}
}

func TestMobileQuakes(t *testing.T) {
	e := newTestEnv(t)
	e.mobile()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"eventID":"9","location":"Pazarcık","latitude":"37.2","longitude":"37","magnitude":"6.1","date":"` + time.Now().UTC().Add(-time.Minute).Format("2006-01-02T15:04:05") + `"}]`))
	}))
	defer src.Close()
	q := quake.New(func() bool { return true })
	q.AFAD, q.EMSC = src.URL, src.URL+"/yok"
	e.s.Quakes = q
	_, p := e.enroll("patron", e.addUser("patron", roles.Admin), func() *yanki.Identity { id, _ := yanki.NewIdentity(); return id }())
	if out := p.sync(); out.Quakes != nil {
		t.Fatalf("%+v", out.Quakes)
	}
	// çalışma alanı olmasa da beklerken gelen deprem hemen iletilir
	p.req.Wait = 20
	go func() { time.Sleep(200 * time.Millisecond); q.Poll(context.Background()) }()
	start := time.Now()
	out := p.sync()
	if len(out.Quakes) != 1 || out.Quakes[0].Magnitude != 6.1 || time.Since(start) > 5*time.Second {
		t.Fatalf("%v %+v", time.Since(start), out.Quakes)
	}
	p.req.Wait, p.req.QuakesHash = 0, out.QuakesHash
	if out := p.sync(); out.Quakes != nil {
		t.Fatal("aynı liste yeniden gönderildi")
	}
}

func TestMobileRevoked(t *testing.T) {
	e := newTestEnv(t)
	e.mobile()
	e.setWorkspace(true)
	check := func(name string, change func(p *phone)) {
		p := e.newPhone(name)
		if r := p.do("GET", "/api/auth/me", nil); r.Code != 200 {
			t.Fatalf("%s: %d", name, r.Code)
		}
		change(p)
		if r := p.do("GET", "/api/auth/me", nil); r.Code != 401 {
			t.Fatalf("%s: hâlâ geçerli (%d)", name, r.Code)
		}
	}
	mod := func(name string, fn func(u *store.User)) {
		if _, err := e.s.st.ModifyUser(name, func(u *store.User, _ []store.User) error { fn(u); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	check("aski", func(*phone) { mod("aski", func(u *store.User) { u.Status = store.StatusSuspended }) })
	check("sifre", func(*phone) { mod("sifre", func(u *store.User) { u.UpdatedAt = store.Now() + 1 }) })
	check("kapat", func(*phone) {
		e.addUser("yon", roles.Admin)
		if r := e.do("DELETE", "/api/users/kapat/sessions", e.login("yon"), nil); r.Code != 200 {
			t.Fatal(r.Code)
		}
	})
	check("silinen", func(*phone) { e.s.st.DeleteUser("silinen") })
}

func TestMobileSyncMySQL(t *testing.T)    { runMobileSync(t, "KOKPIT_TEST_MYSQL") }
func TestMobileSyncPostgres(t *testing.T) { runMobileSync(t, "KOKPIT_TEST_PG") }

func runMobileSync(t *testing.T, env string) {
	e := chatTestEnv(t, env)
	e.mobile()
	e.setWorkspace(true)
	ayse, can, kopru := e.newPhone("ayse"), e.newPhone("can"), e.newPhone("kopru")
	r := e.do("POST", "/api/chats/groups", e.login("ayse"), map[string]any{"name": "Aile", "members": []string{"can"}})
	var c struct{ ID int64 }
	if r.json(&c); r.Code != 200 || c.ID == 0 {
		t.Fatalf("grup: %d %s", r.Code, r.Body)
	}
	web := func(user, body string) {
		t.Helper()
		if r := e.do("POST", "/api/chats/"+itoa(int(c.ID))+"/messages", e.login(user), map[string]any{"body": body}); r.Code != 200 {
			t.Fatalf("mesaj: %d %s", r.Code, r.Body)
		}
	}
	first := ayse.sync()
	if !first.Workspace || len(first.Chats) != 1 || len(first.People) != 2 || len(first.People[0].Identities) != 1 {
		t.Fatalf("%+v", first)
	}
	can.sync()
	g := ayse.group(c.ID)
	if can.group(c.ID) != g {
		t.Fatal("iki telefonun anahtarı farklı")
	}
	if s := kopru.sync(); len(s.Chats) != 0 || len(s.Messages) != 0 {
		t.Fatalf("üye olmayan sohbeti gördü: %+v", s)
	}
	if s := ayse.sync(); s.Chats != nil {
		t.Fatal("değişmeyen sohbetler yeniden gönderildi")
	}

	// Ayşe enkazda, internetsiz yazar. Mesajı hiç tanımadığı köprü telefon getirir.
	written := time.Now().Add(-2 * time.Hour)
	packet := ayse.write(g, 1, written, "yardım edin")
	if s := kopru.sync(packet); len(s.Accepted) != 1 || len(s.Messages) != 0 {
		t.Fatalf("köprü: %+v", s)
	}
	s := can.sync()
	if bodies(s.Messages) != "yardım edin" || s.Messages[0].AuthorID != e.uid("ayse") || s.Messages[0].SentAt != written.UnixMilli() {
		t.Fatalf("%+v", s.Messages)
	}
	if s.Messages[0].ClientID != hex.EncodeToString(packet[2:18]) {
		t.Fatal("Bluetooth kopyasıyla kimliği farklı")
	}
	r = e.do("GET", "/api/chats/"+itoa(int(c.ID))+"/messages", e.login("can"), nil)
	if !strings.Contains(string(r.Body), `"sentAt":`+itoa(int(written.Unix()))) {
		t.Fatalf("web: %s", r.Body)
	}
	// aynı paketi başkaları da (aynı anda) getirir: bir kez kaydedilir
	var wg sync.WaitGroup
	twice := ayse.write(g, 2, written, "ikinci")
	for _, p := range []*phone{can, kopru, ayse} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, _ := json.Marshal(syncRequest{Packets: [][]byte{packet, twice}})
			if r := e.doHeaders("POST", "/api/mobile/sync", "", b, map[string]string{"Authorization": "Bearer " + p.token}); r.Code != 200 {
				t.Errorf("%d %s", r.Code, r.Body)
			}
		}()
	}
	wg.Wait()
	if s := can.sync(); bodies(s.Messages) != "ikinci" {
		t.Fatalf("%q", bodies(s.Messages))
	}

	// Can internetten cevap yazar; köprü bunu şifreli olarak Ayşe'ye götürür.
	kopru.sync() // önceki paketleri al
	for _, d := range e.s.Mobile.List(e.uid("ayse")) {
		if d.LastSync == 0 {
			t.Fatal("eşitleme zamanı yok")
		}
	}
	time.Sleep(1100 * time.Millisecond)
	can.sync()
	web("can", "geliyoruz")
	s = kopru.sync()
	if len(s.Packets) != 1 || len(s.Messages) != 0 || strings.Contains(string(s.Packets[0]), "geliyoruz") {
		t.Fatalf("götürülecek paket: %d", len(s.Packets))
	}
	p, err := yanki.Decode(s.Packets[0])
	if err != nil {
		t.Fatal(err)
	}
	o, err := yanki.OpenGroup(p, g)
	if err != nil || o.Sender != e.s.Mobile.Server.Public || o.Content[0] != 5 || !strings.HasSuffix(string(o.Content), "geliyoruz") || !strings.Contains(string(o.Content), e.uid("can")) {
		t.Fatalf("%v %q", err, o)
	}
	if s := kopru.sync(); len(s.Packets) != 0 {
		t.Fatal("aynı paket yeniden verildi")
	}
	// paket sunucuya geri gelirse yeni mesaj oluşmaz
	if s := kopru.sync(p.Encode()); len(s.Accepted) != 1 {
		t.Fatal("geri gelen paket")
	}
	if s := ayse.sync(); bodies(s.Messages) != "yardım edin,ikinci,geliyoruz" || s.Messages[2].ClientID != p.Hex() {
		t.Fatalf("%+v", s.Messages) // Bluetooth kopyasıyla aynı kimlik
	}
	time.Sleep(1100 * time.Millisecond)

	// sahte ve geçersiz paketler
	stranger := kopru.write(g, 3, time.Now(), "ben üyeyim") // anahtarı çalmış ama üye değil
	unknown, _ := yanki.NewIdentity()
	fake, _ := unknown.SealGroup(g, [16]byte{4}, time.Now().UnixMilli(), yanki.EncodeText(yanki.Text{Name: "Ayşe", Body: "sahte"}))
	kopru.sync(stranger, fake.Encode(), ayse.write(g, 5, time.Now().Add(-40*24*time.Hour), "çok eski"), ayse.write(g, 6, time.Now().Add(48*time.Hour), "gelecek"), ayse.write(yanki.NewGroup(), 7, time.Now(), "başka grup"), []byte("çöp"))
	if s := can.sync(); bodies(s.Messages) != "geliyoruz" {
		t.Fatalf("%q", bodies(s.Messages))
	}

	// düzenleme ve silme
	time.Sleep(1100 * time.Millisecond)
	ayse.sync()
	r = e.do("GET", "/api/chats/"+itoa(int(c.ID))+"/messages", e.login("can"), nil)
	var page chat.Page
	r.json(&page)
	last := page.Messages[len(page.Messages)-1].ID
	if r := e.do("DELETE", "/api/chats/"+itoa(int(c.ID))+"/messages/"+itoa(int(last)), e.login("can"), nil); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	if s := ayse.sync(); len(s.Messages) != 1 || !s.Messages[0].Deleted || s.Messages[0].Body != "" {
		t.Fatalf("%+v", s.Messages)
	}

	// uzun bekleme yeni mesajla hemen döner (silinen mesaj aynı saniyede ikinci kez gelebilir)
	time.Sleep(1100 * time.Millisecond)
	can.sync()
	can.req.Wait = 20
	go func() { time.Sleep(300 * time.Millisecond); web("ayse", "uyandın mı") }()
	start := time.Now()
	if s := can.sync(); bodies(s.Messages) != "uyandın mı" || time.Since(start) > 5*time.Second {
		t.Fatalf("%v %q", time.Since(start), bodies(s.Messages))
	}
	can.req.Wait = 0

	// üye çıkarılınca anahtar değişir; eski üyenin mesajı kabul edilmez
	if r := e.do("POST", "/api/chats/"+itoa(int(c.ID))+"/leave", e.login("can"), nil); r.Code != 200 {
		t.Fatalf("ayrılma: %d %s", r.Code, r.Body)
	}
	if s := can.sync(can.write(g, 8, time.Now(), "ayrıldım ama")); s.Chats == nil || len(s.Chats) != 0 {
		t.Fatalf("ayrıldığı sohbet duruyor: %+v", s.Chats)
	}
	ayse.sync()
	if ayse.group(c.ID) == g {
		t.Fatal("anahtar değişmedi")
	}
	// eski anahtarla yazılmış mesaj hâlâ kabul edilir
	ayse.sync(ayse.write(g, 9, time.Now(), "eski anahtar"))
	r = e.do("GET", "/api/chats/"+itoa(int(c.ID))+"/messages", e.login("ayse"), nil)
	if !strings.Contains(string(r.Body), "eski anahtar") || strings.Contains(string(r.Body), "ayrıldım ama") {
		t.Fatalf("%s", r.Body)
	}
}

func TestDevicePaths(t *testing.T) {
	admin := roles.Role{ID: roles.Admin}
	for path, want := range map[string]bool{
		"/api/auth/me": true, "/api/mobile/sync": true, "/api/notes": true, "/api/notes/3": true, "/api/notesx": false,
		"/api/users": false, "/api/system": false, "/api/files/list": false, "/api/terminal": false, "/api/update/apply": false,
	} {
		if got := deviceDenied(&sessionInfo{Role: admin}, path) == ""; got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
	for path, want := range map[string]bool{"/api/users": true, "/api/system/history": true, "/api/systemx": false, "/api/files/list": false, "/api/deploy": false} {
		if got := deviceDenied(&sessionInfo{Role: admin, DeviceAdmin: true}, path) == ""; got != want {
			t.Errorf("kilit açık %s: %v", path, got)
		}
	}
}
