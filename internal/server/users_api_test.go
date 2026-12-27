package server

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
)

func inviteToken(t *testing.T, r resp) string {
	t.Helper()
	var out struct {
		InvitePath string `json:"invitePath"`
		ExpiresAt  int64  `json:"expiresAt"`
	}
	if r.Code != 200 || r.json(&out) != nil || !strings.HasPrefix(out.InvitePath, "/davet/") {
		t.Fatalf("invite: %d %s", r.Code, r.Body)
	}
	if out.ExpiresAt <= store.Now() {
		t.Fatalf("already expired: %d", out.ExpiresAt)
	}
	return strings.TrimPrefix(out.InvitePath, "/davet/")
}

func TestInviteFlow(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("root", roles.Admin)
	admin := e.login("root")

	tok := inviteToken(t, e.do("POST", "/api/users/invite", admin, map[string]any{"username": "ayse", "displayName": "Ayşe", "role": "member"}))
	if len(tok) != 43 {
		t.Fatalf("token length %d", len(tok))
	}
	// sadece özet saklanır
	b, _ := os.ReadFile(filepath.Join(e.dir, "users.json"))
	if strings.Contains(string(b), tok) || !strings.Contains(string(b), hashToken(tok)) {
		t.Fatal("token must be stored only hashed")
	}
	// davetli giriş yapamaz
	if r := e.do("POST", "/api/auth/login", "", map[string]any{"username": "ayse", "password": "", "code": "000000"}); r.Code != 401 {
		t.Fatalf("invited login: %d", r.Code)
	}
	e.s.st.ClearFails("192.0.2.1")
	if r := e.do("POST", "/api/users/invite", admin, map[string]any{"username": "ayse", "role": "member"}); r.Code != 409 {
		t.Fatalf("duplicate invite: %d", r.Code)
	}
	if r := e.do("POST", "/api/users/invite", admin, map[string]any{"username": "x/../y", "role": "member"}); r.Code != 400 {
		t.Fatalf("bad username: %d", r.Code)
	}
	if r := e.do("POST", "/api/users/invite", admin, map[string]any{"username": "zeynep", "role": "nope"}); r.Code != 400 {
		t.Fatalf("bad role: %d", r.Code)
	}

	var info struct{ Username, DisplayName string }
	if r := e.do("GET", "/api/invite/"+tok, "", nil); r.Code != 200 || r.json(&info) != nil || info.Username != "ayse" || info.DisplayName != "Ayşe" {
		t.Fatalf("get invite: %d %s", r.Code, r.Body)
	}
	// yeniden oluşturma eski token'ı geçersiz kılar
	tok2 := inviteToken(t, e.do("POST", "/api/users/ayse/invite", admin, nil))
	if r := e.do("GET", "/api/invite/"+tok, "", nil); r.Code != 404 {
		t.Fatalf("old token after regenerate: %d", r.Code)
	}
	if r := e.do("POST", "/api/invite/"+tok2+"/start", "", map[string]any{"password": "kisa"}); r.Code != 400 {
		t.Fatalf("short password: %d", r.Code)
	}
	var st struct{ Secret, URL string }
	if r := e.do("POST", "/api/invite/"+tok2+"/start", "", map[string]any{"password": "cok-guclu-sifre-1"}); r.Code != 200 || r.json(&st) != nil || st.Secret == "" {
		t.Fatalf("start: %d %s", r.Code, r.Body)
	}
	if u, _ := e.s.st.User("ayse"); u.InviteTOTP != st.Secret || u.PassHash != "" || u.TOTPSecret != "" {
		t.Fatal("start must only store a pending secret")
	}
	if r := e.do("POST", "/api/invite/"+tok2+"/complete", "", map[string]any{"password": "cok-guclu-sifre-1", "code": "000000"}); r.Code != 400 {
		t.Fatalf("wrong code: %d", r.Code)
	}
	r := e.do("POST", "/api/invite/"+tok2+"/complete", "", map[string]any{"password": "cok-guclu-sifre-1", "code": totpNow(st.Secret, 0)})
	if r.Code != 200 || r.Cookie == "" || !strings.Contains(string(r.Body), `"session":true`) {
		t.Fatalf("complete: %d %s", r.Code, r.Body)
	}
	u, _ := e.s.st.User("ayse")
	if u.Status != store.StatusActive || u.InviteHash != "" || u.TOTPSecret != st.Secret || u.PassHash == "" {
		t.Fatalf("after complete: %+v", u.Public())
	}
	var me struct {
		Username string
		Role     struct {
			ID    string
			Admin bool
		}
		Permissions map[string]string
	}
	if r := e.do("GET", "/api/auth/me", r.Cookie, nil); r.Code != 200 || r.json(&me) != nil || me.Role.ID != "member" || me.Role.Admin || me.Permissions["contacts"] != "view" {
		t.Fatalf("me after invite: %d %s", r.Code, r.Body)
	}
	if strings.Contains(string(e.do("GET", "/api/auth/me", r.Cookie, nil).Body), "hostname") {
		t.Fatal("member me must not expose server info")
	}
	// tek kullanım
	if r := e.do("POST", "/api/invite/"+tok2+"/complete", "", map[string]any{"password": "cok-guclu-sifre-1", "code": totpNow(st.Secret, 1)}); r.Code != 404 {
		t.Fatalf("reuse: %d", r.Code)
	}
	// davetli olmayana yeni davet yok
	if r := e.do("POST", "/api/users/ayse/invite", admin, nil); r.Code != 400 {
		t.Fatalf("reinvite active: %d", r.Code)
	}
}

// Sayfa yenilenince aynı anahtar sürer; anahtarı bilmeyen onu öğrenemez.
func TestInviteResumeAndDuration(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("root", roles.Admin)
	admin := e.login("root")
	left := func() int64 { u, _ := e.s.st.User("elif"); return u.InviteExpires - store.Now() }

	if r := e.do("POST", "/api/users/invite", admin, map[string]any{"username": "elif", "minutes": 5}); r.Code != 400 {
		t.Fatalf("odd duration: %d", r.Code)
	}
	inviteToken(t, e.do("POST", "/api/users/invite", admin, map[string]any{"username": "elif"}))
	if l := left(); l < 9*60 || l > 10*60 {
		t.Fatalf("default duration: %d s", l)
	}
	inviteToken(t, e.do("POST", "/api/users/elif/invite", admin, map[string]any{"minutes": 1440}))
	if l := left(); l < 23*3600 || l > 24*3600 {
		t.Fatalf("one day: %d s", l)
	}
	tok := inviteToken(t, e.do("POST", "/api/users/elif/invite", admin, nil))

	type started struct {
		Secret string
		Reused bool
	}
	start := func(secret string) (st started) {
		r := e.do("POST", "/api/invite/"+tok+"/start", "", map[string]any{"password": "cok-guclu-sifre-1", "secret": secret})
		if r.Code != 200 || r.json(&st) != nil {
			t.Fatalf("start: %d %s", r.Code, r.Body)
		}
		return st
	}
	first := start("")
	if l := left(); l < 29*60 || l > 30*60 {
		t.Fatalf("starting must leave time to finish: %d s", l)
	}
	if again := start(first.Secret); again.Secret != first.Secret || !again.Reused {
		t.Fatal("a reloaded page must keep its secret")
	}
	if other := start("BASKA"); other.Secret == first.Secret || other.Reused {
		t.Fatal("the pending secret must not be given to someone who doesn't know it")
	}
	e.s.st.ModifyUser("elif", func(u *store.User, _ []store.User) error { u.InviteExpires = store.Now() + 60; return nil })
	last := start("")
	if l := left(); l > 60 {
		t.Fatalf("the link is extended only once: %d s", l)
	}
	r := e.do("POST", "/api/invite/"+tok+"/complete", "", map[string]any{"password": "cok-guclu-sifre-1", "code": totpNow(last.Secret, -10)})
	if r.Code != 400 || !strings.Contains(r.errMsg(), "dakika geri") {
		t.Fatalf("slow clock: %d %s", r.Code, r.Body)
	}
	if r := e.do("POST", "/api/invite/"+tok+"/complete", "", map[string]any{"password": "cok-guclu-sifre-1", "code": totpNow(last.Secret, 0)}); r.Code != 200 || r.Cookie == "" {
		t.Fatalf("complete: %d %s", r.Code, r.Body)
	}
}

func TestInviteExpiryAndRateLimit(t *testing.T) {
	e := newTestEnv(t)
	e.addUser("root", roles.Admin)
	admin := e.login("root")
	tok := inviteToken(t, e.do("POST", "/api/users/invite", admin, map[string]any{"username": "mehmet", "role": "member"}))
	e.s.st.ModifyUser("mehmet", func(u *store.User, _ []store.User) error { u.InviteExpires = store.Now() - 1; return nil })
	if r := e.do("GET", "/api/invite/"+tok, "", nil); r.Code != 404 {
		t.Fatalf("expired: %d", r.Code)
	}
	if r := e.do("POST", "/api/invite/"+tok+"/start", "", map[string]any{"password": "cok-guclu-sifre-1"}); r.Code != 404 {
		t.Fatalf("expired start: %d", r.Code)
	}
	for i := 0; i < 3; i++ {
		e.do("GET", "/api/invite/"+strings.Repeat("A", 43), "", nil)
	}
	if r := e.do("GET", "/api/invite/"+tok, "", nil); r.Code != 429 {
		t.Fatalf("rate limit: %d", r.Code)
	}

	// çalışma alanı kapalıyken davet tamamlanır ama yönetici olmayana oturum açılmaz
	e.s.st.ClearFails("192.0.2.1")
	tok = inviteToken(t, e.do("POST", "/api/users/mehmet/invite", admin, nil))
	var st struct{ Secret string }
	e.do("POST", "/api/invite/"+tok+"/start", "", map[string]any{"password": "cok-guclu-sifre-1"}).json(&st)
	r := e.do("POST", "/api/invite/"+tok+"/complete", "", map[string]any{"password": "cok-guclu-sifre-1", "code": totpNow(st.Secret, 0)})
	if r.Code != 200 || r.Cookie != "" || !strings.Contains(string(r.Body), `"session":false`) {
		t.Fatalf("complete with workspace off: %d %s", r.Code, r.Body)
	}
	// giriş: doğru bilgilerle bile 403 çalışma alanı kapalı
	r = e.do("POST", "/api/auth/login", "", map[string]any{"username": "mehmet", "password": "cok-guclu-sifre-1", "code": totpNow(st.Secret, 1)})
	if r.Code != 403 || r.errMsg() != msgWorkspaceClosed {
		t.Fatalf("login workspace off: %d %s", r.Code, r.Body)
	}
}

func TestLoginStatusRules(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	sec := e.addUser("ali", roles.Member)
	e.s.st.ModifyUser("ali", func(u *store.User, _ []store.User) error { u.Status = store.StatusSuspended; return nil })
	r := e.do("POST", "/api/auth/login", "", map[string]any{"username": "ali", "password": "dogru-sifre-123", "code": totpNow(sec, 0)})
	if r.Code != 403 || r.Cookie != "" {
		t.Fatalf("suspended login: %d", r.Code)
	}
	e.s.st.ModifyUser("ali", func(u *store.User, _ []store.User) error { u.Status = store.StatusActive; return nil })
	r = e.do("POST", "/api/auth/login", "", map[string]any{"username": "ali", "password": "dogru-sifre-123", "code": totpNow(sec, 1)})
	if r.Code != 200 || r.Cookie == "" {
		t.Fatalf("active login: %d %s", r.Code, r.Body)
	}
}

func TestLastAdminGuard(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("root", roles.Admin)
	e.addUser("uye", roles.Member)
	admin := e.login("root")
	memberTok := e.login("uye")

	if r := e.do("PUT", "/api/users/root", admin, map[string]any{"role": "member"}); r.Code != 400 || r.errMsg() != msgLastAdmin {
		t.Fatalf("demote last admin: %d %s", r.Code, r.Body)
	}
	if r := e.do("PUT", "/api/users/root", admin, map[string]any{"status": "suspended"}); r.Code != 400 {
		t.Fatalf("suspend self: %d", r.Code)
	}
	if r := e.do("DELETE", "/api/users/root", admin, nil); r.Code != 400 {
		t.Fatalf("delete self: %d", r.Code)
	}
	// ikinci yönetici yap; askıya alınmış yönetici sayılmaz
	if r := e.do("PUT", "/api/users/uye", admin, map[string]any{"role": "admin", "status": "suspended"}); r.Code != 200 {
		t.Fatalf("promote+suspend: %d %s", r.Code, r.Body)
	}
	if _, ok := e.s.st.Session(hashToken(memberTok)); ok {
		t.Fatal("suspending must delete sessions")
	}
	if r := e.do("PUT", "/api/users/root", admin, map[string]any{"role": "member"}); r.Code != 400 {
		t.Fatalf("suspended admin counted: %d", r.Code)
	}
	if r := e.do("PUT", "/api/users/uye", admin, map[string]any{"status": "active", "title": "Ops"}); r.Code != 200 {
		t.Fatalf("activate: %d %s", r.Code, r.Body)
	}
	// artık iki aktif yönetici: kendini düşürebilir; sonra diğeri son yönetici
	other := e.login("uye")
	if r := e.do("PUT", "/api/users/root", admin, map[string]any{"role": "member"}); r.Code != 200 {
		t.Fatalf("demote with 2 admins: %d %s", r.Code, r.Body)
	}
	if r := e.do("GET", "/api/users", admin, nil); r.Code != 403 {
		t.Fatalf("demoted user still admin: %d", r.Code)
	}
	if r := e.do("PUT", "/api/users/uye", other, map[string]any{"role": "member"}); r.Code != 400 {
		t.Fatalf("demote new last admin: %d", r.Code)
	}
	// silme: oturumlar ve profil fotoğrafı da gider
	os.MkdirAll(e.s.avatarDir(), 0o700)
	p, _ := e.s.avatarPath("root")
	os.WriteFile(p, []byte("x"), 0o600)
	if r := e.do("DELETE", "/api/users/root", other, nil); r.Code != 200 {
		t.Fatalf("delete: %d %s", r.Code, r.Body)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("avatar not deleted")
	}
	if _, ok := e.s.st.Session(hashToken(admin)); ok {
		t.Fatal("sessions not deleted")
	}
	if r := e.do("DELETE", "/api/users/root", other, nil); r.Code != 404 {
		t.Fatalf("delete missing: %d", r.Code)
	}
}

func TestGuardLastAdminUnit(t *testing.T) {
	a := store.User{Username: "a", Role: "admin", Status: "active"}
	b := store.User{Username: "b", Role: "admin", Status: "suspended"}
	all := []store.User{a, b}
	demoted := a
	demoted.Role = "member"
	if guardLastAdmin(a, demoted, all) == nil {
		t.Fatal("must refuse")
	}
	b.Status = "active"
	if guardLastAdmin(a, demoted, []store.User{a, b}) != nil {
		t.Fatal("must allow with another active admin")
	}
	if guardLastAdmin(b, b, []store.User{b}) != nil {
		t.Fatal("no change must be allowed")
	}
}

func TestStoreMigratesLegacyUsers(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "users.json"), []byte(`{"eski":{"username":"eski","passHash":"h","totpSecret":"s","createdAt":1,"updatedAt":2}}`), 0o600)
	st, _ := store.Open(dir)
	u, ok := st.User("eski")
	if !ok || u.Role != store.RoleAdmin || u.Status != store.StatusActive || u.UpdatedAt != 2 {
		t.Fatalf("migrate: %+v", u)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "users.json"))
	if !strings.Contains(string(b), `"role": "admin"`) {
		t.Fatal("migration not persisted")
	}
}

func TestProfileContactsApps(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("root", roles.Admin)
	e.addUser("uye", roles.Member)
	m := e.login("uye")
	if r := e.do("PUT", "/api/me/profile", m, map[string]any{"displayName": "Ü Ye", "email": "bad@", "phone": ""}); r.Code != 400 {
		t.Fatalf("bad email: %d", r.Code)
	}
	if r := e.do("PUT", "/api/me/profile", m, map[string]any{"displayName": "Ü Ye", "title": "Tasarımcı", "email": "uye@example.com", "phone": "+90 555 000 00 00"}); r.Code != 200 {
		t.Fatalf("profile: %d %s", r.Code, r.Body)
	}
	// profil değişikliği oturumu düşürmez
	if r := e.do("GET", "/api/auth/me", m, nil); r.Code != 200 || !strings.Contains(string(r.Body), "Tasarımcı") {
		t.Fatalf("me: %d %s", r.Code, r.Body)
	}
	var cs []struct {
		Username string
		Online   bool
	}
	if r := e.do("GET", "/api/contacts", m, nil); r.Code != 200 || r.json(&cs) != nil || len(cs) != 2 || cs[0].Username != "root" || !cs[1].Online {
		t.Fatalf("contacts: %d %s", r.Code, r.Body)
	}
	var apps []struct{ ID, Level string }
	e.do("GET", "/api/apps", m, nil).json(&apps)
	for _, a := range apps {
		if a.ID == "server" || a.ID == "database" || a.ID == "settings-system" {
			t.Fatalf("member apps: %+v", apps)
		}
	}
	if len(apps) != 7 {
		t.Fatalf("member apps count: %+v", apps)
	}
	e.do("GET", "/api/apps", e.login("root"), nil).json(&apps)
	if len(apps) != 10 || apps[0].ID != "server" {
		t.Fatalf("admin apps: %+v", apps)
	}
	// kendi oturumları: sadece kendi
	m2 := e.login("uye")
	var ss []struct {
		ID       string
		Username string
		Current  bool
	}
	e.do("GET", "/api/auth/sessions", m, nil).json(&ss)
	if len(ss) != 2 {
		t.Fatalf("sessions: %+v", ss)
	}
	var other string
	for _, x := range ss {
		if x.Username != "uye" {
			t.Fatal("foreign session listed")
		}
		if !x.Current {
			other = x.ID
		}
	}
	if r := e.do("DELETE", "/api/auth/sessions/"+other, m, nil); r.Code != 200 {
		t.Fatalf("delete session: %d", r.Code)
	}
	if r := e.do("GET", "/api/auth/me", m2, nil); r.Code != 401 {
		t.Fatal("deleted session still valid")
	}
	// başkasının oturumunu kapatamaz
	rootSess := e.s.userSessions("root", "")[0].ID
	if r := e.do("DELETE", "/api/auth/sessions/"+rootSess, m, nil); r.Code != 404 {
		t.Fatalf("foreign session delete: %d", r.Code)
	}
	if r := e.do("POST", "/api/auth/sessions/kill-others", m, nil); r.Code != 200 || len(e.s.userSessions("root", "")) == 0 {
		t.Fatal("kill-others must only affect own sessions")
	}
}

func TestMePasswordAnd2FA(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	sec := e.addUser("uye", roles.Member)
	m := e.login("uye")
	m2 := e.login("uye")
	if r := e.do("POST", "/api/me/password", m, map[string]any{"currentPassword": "dogru-sifre-123", "newPassword": "yeni-guclu-sifre", "code": "000000"}); r.Code != 400 {
		t.Fatalf("no code: %d", r.Code)
	}
	r := e.do("POST", "/api/me/password", m, map[string]any{"currentPassword": "dogru-sifre-123", "newPassword": "yeni-guclu-sifre", "code": totpNow(sec, 0)})
	if r.Code != 200 || r.Cookie == "" {
		t.Fatalf("password: %d %s", r.Code, r.Body)
	}
	if x := e.do("GET", "/api/auth/me", m2, nil); x.Code != 401 {
		t.Fatal("other session must be invalidated")
	}
	cur := r.Cookie
	var st struct{ Secret string }
	if x := e.do("POST", "/api/me/2fa/start", cur, map[string]any{"currentPassword": "yeni-guclu-sifre"}); x.Code != 200 || x.json(&st) != nil {
		t.Fatalf("2fa start: %d %s", x.Code, x.Body)
	}
	r = e.do("POST", "/api/me/2fa/confirm", cur, map[string]any{"code": totpNow(st.Secret, 0)})
	if r.Code != 200 || r.Cookie == "" {
		t.Fatalf("2fa confirm: %d %s", r.Code, r.Body)
	}
	if u, _ := e.s.st.User("uye"); u.TOTPSecret != st.Secret {
		t.Fatal("secret not replaced")
	}
}

// ---------- profil fotoğrafı ----------

func testImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	return img
}

// pngHeader sadece imza + IHDR içeren PNG (DecodeConfig için yeterli, çözülemez).
func pngHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6
	binary.Write(&b, binary.BigEndian, uint32(13))
	chunk := append([]byte("IHDR"), ihdr...)
	b.Write(chunk)
	binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

func TestProcessAvatar(t *testing.T) {
	var pb, jb, gb bytes.Buffer
	png.Encode(&pb, testImage(1000, 500))
	jpeg.Encode(&jb, testImage(300, 600), nil)
	gif.Encode(&gb, testImage(10, 10), nil)

	out, err := processAvatar(pb.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 128 {
		t.Fatalf("png resize: %v %v", err, img.Bounds())
	}
	out, err = processAvatar(jb.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(out)); err != nil || cfg.Width != 128 || cfg.Height != 256 {
		t.Fatalf("jpeg → png: %v %+v", err, cfg)
	}
	// küçük resim büyütülmez
	var small bytes.Buffer
	png.Encode(&small, testImage(40, 30))
	if out, _ := processAvatar(small.Bytes()); out == nil {
		t.Fatal("small")
	} else if c, _ := png.DecodeConfig(bytes.NewReader(out)); c.Width != 40 {
		t.Fatalf("small resized to %d", c.Width)
	}
	for name, b := range map[string][]byte{
		"gif":      gb.Bytes(),
		"svg":      []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html":     []byte("<html>"),
		"empty":    nil,
		"huge":     pngHeader(9000, 10),
		"pixels":   pngHeader(5000, 5000),
		"trunc":    pb.Bytes()[:100],
		"toolarge": make([]byte, avatarMaxBytes+1),
	} {
		if _, err := processAvatar(b); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestAvatarEndpoints(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("uye", roles.Member)
	m := e.login("uye")
	var pb bytes.Buffer
	png.Encode(&pb, testImage(600, 600))
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "a.png")
	fw.Write(pb.Bytes())
	mw.Close()
	if r := e.do("POST", "/api/me/avatar", m, multipartBody{body.Bytes(), mw.FormDataContentType()}); r.Code != 200 {
		t.Fatalf("upload: %d %s", r.Code, r.Body)
	}
	p, _ := e.s.avatarPath("uye")
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("stored: %v", err)
	}
	r := e.do("GET", "/api/avatars/uye", m, nil)
	if r.Code != 200 || r.Header.Get("Content-Type") != "image/png" || r.Header.Get("X-Content-Type-Options") != "nosniff" ||
		r.Header.Get("Cache-Control") != "private, no-cache" || r.Header.Get("ETag") == "" {
		t.Fatalf("serve: %d %v", r.Code, r.Header)
	}
	// değişmediyse 304 (gövde yok); fotoğraf değişince yeni ETag
	req := httptest.NewRequest("GET", "/api/avatars/uye", nil)
	req.RemoteAddr = "192.0.2.1:5555"
	req.Header.Set("X-Panel", "1")
	req.Header.Set("If-None-Match", r.Header.Get("ETag"))
	req.AddCookie(&http.Cookie{Name: cookieName, Value: m})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if r2 := rec; r2.Code != http.StatusNotModified || r2.Body.Len() != 0 {
		t.Fatalf("ETag doğrulaması: %d", r2.Code)
	}
	if c, err := png.DecodeConfig(bytes.NewReader(r.Body)); err != nil || c.Width != 256 {
		t.Fatalf("served image: %v %+v", err, c)
	}
	if r := e.do("GET", "/api/avatars/uye", "", nil); r.Code != 401 {
		t.Fatalf("anon avatar: %d", r.Code)
	}
	for _, bad := range []string{"..%2Fusers", "nobody", "a..b"} {
		if r := e.do("GET", "/api/avatars/"+bad, m, nil); r.Code != 404 {
			t.Errorf("avatar %q: %d", bad, r.Code)
		}
	}
	if r := e.do("DELETE", "/api/me/avatar", m, nil); r.Code != 200 {
		t.Fatal("delete")
	}
	if r := e.do("GET", "/api/avatars/uye", m, nil); r.Code != 404 {
		t.Fatalf("after delete: %d", r.Code)
	}
}
