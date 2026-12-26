package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/alerts"
	"github.com/OsmanxCan/kokpit/internal/config"
	"github.com/OsmanxCan/kokpit/internal/crypt"
	"github.com/OsmanxCan/kokpit/internal/dbapp"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/settings"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/system"
)

type settingsT = settings.Settings

// testEnv gerçek mux ile çalışan küçük bir sunucu (sistem bileşenleri olmadan).
type testEnv struct {
	t   *testing.T
	s   *Server
	h   http.Handler
	dir string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, Dev: true}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	set, err := settings.Open(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	rl, err := roles.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	app, err := dbapp.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	// 2FA tekrar kullanım sayacı süreç genelindedir ve kullanıcı adıyla tutulur: testler
	// birbirinin aynı zaman adımındaki kodlarını "kullanılmış" saymasın
	usedSteps.Lock()
	usedSteps.m = map[string]int64{}
	usedSteps.Unlock()
	s := &Server{cfg: cfg, st: st, set: set, Roles: rl, DB: app, alerts: alerts.New(set, st, system.New(st), nil)}
	return &testEnv{t: t, s: s, h: s.Handler(), dir: dir}
}

func (e *testEnv) setWorkspace(on bool) {
	e.s.set.Update(func(s *settings.Settings) { s.Workspace.Enabled = on })
}

// addUser aktif kullanıcı ekler (şifre "dogru-sifre-123", TOTP sırrı döner).
func (e *testEnv) addUser(name, role string) string {
	e.t.Helper()
	h, _ := crypt.HashPassword("dogru-sifre-123")
	secret := crypt.NewTOTPSecret()
	if err := e.s.st.CreateUser(store.User{Username: name, PassHash: h, TOTPSecret: secret, Role: role, Status: store.StatusActive}); err != nil {
		e.t.Fatal(err)
	}
	return secret
}

// login doğrudan oturum açar ve çerez değerini döner.
func (e *testEnv) login(name string) string {
	b := make([]byte, 32)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	now := store.Now()
	u, _ := e.s.st.User(name)
	e.s.st.AddSession(store.Session{TokenHash: hashToken(tok), Username: name, UserID: u.ID, IP: "192.0.2.1", CreatedAt: now, LastSeen: now, ExpiresAt: now + 3600})
	return tok
}

// uid kullanıcının değişmez kimliği (çalışma alanı servislerini doğrudan çağıran testler için).
func (e *testEnv) uid(name string) string {
	e.t.Helper()
	u, ok := e.s.st.User(name)
	if !ok {
		e.t.Fatalf("kullanıcı yok: %s", name)
	}
	return u.ID
}

type resp struct {
	Code   int
	Body   []byte
	Header http.Header
	Cookie string
}

func (r resp) json(v any) error { return json.Unmarshal(r.Body, v) }

func (r resp) errMsg() string {
	var m map[string]any
	json.Unmarshal(r.Body, &m)
	s, _ := m["error"].(string)
	return s
}

func (e *testEnv) do(method, path, cookie string, body any) resp {
	var rd io.Reader
	ctype := "application/json"
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	case multipartBody:
		rd = bytes.NewReader(b.data)
		ctype = b.ctype
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "192.0.2.1:5555"
	req.Header.Set("X-Panel", "1")
	if rd != nil {
		req.Header.Set("Content-Type", ctype)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	out := resp{Code: rec.Code, Body: rec.Body.Bytes(), Header: rec.Header()}
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName {
			out.Cookie = c.Value
		}
	}
	return out
}

type multipartBody struct {
	data  []byte
	ctype string
}

// totpNow test için geçerli TOTP kodu (crypt.ValidateTOTP ile aynı algoritma).
func totpNow(secret string, offset int64) string {
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(time.Now().Unix()/30+offset))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	o := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[o:o+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1000000)
}

func TestTOTPHelper(t *testing.T) {
	sec := crypt.NewTOTPSecret()
	if _, err := crypt.ValidateTOTP(sec, totpNow(sec, 0)); err != nil {
		t.Fatal("totp helper does not match crypt:", err)
	}
}
