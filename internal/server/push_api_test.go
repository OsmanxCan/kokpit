package server

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/webpush"
)

func TestPushAPI(t *testing.T) {
	e := newTestEnv(t)
	ps, err := webpush.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.s.Push = ps
	e.addUser("ayse", roles.Admin)
	tok := e.login("ayse")
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	b := base64.RawURLEncoding
	sub := map[string]any{"endpoint": "https://fcm.googleapis.com/fcm/send/cihaz1",
		"keys": map[string]string{"p256dh": b.EncodeToString(ua.PublicKey().Bytes()), "auth": b.EncodeToString(make([]byte, 16))}}
	if r := e.do("POST", "/api/push/subscriptions", tok, sub); r.Code != 200 {
		t.Fatalf("abone ol: %d %s", r.Code, r.Body)
	}
	r := e.do("GET", "/api/push?endpoint=https://fcm.googleapis.com/fcm/send/cihaz1", tok, nil)
	if !strings.Contains(string(r.Body), `"subscribed":true`) || !strings.Contains(string(r.Body), ps.PublicKey()) {
		t.Fatalf("durum: %s", r.Body)
	}
	// başka adrese istek attırma (SSRF) denemesi
	bad := map[string]any{"endpoint": "https://169.254.169.254/latest/meta-data", "keys": sub["keys"]}
	if r := e.do("POST", "/api/push/subscriptions", tok, bad); r.Code != 400 {
		t.Fatalf("izinsiz adres: %d", r.Code)
	}
	// oturumsuz erişim yok
	if r := e.do("POST", "/api/push/subscriptions", "", sub); r.Code != 401 {
		t.Fatalf("oturumsuz: %d", r.Code)
	}
	if r := e.do("POST", "/api/push/unsubscribe", tok, map[string]string{"endpoint": "https://fcm.googleapis.com/fcm/send/cihaz1"}); r.Code != 200 {
		t.Fatalf("aboneliği kaldır: %d", r.Code)
	}
	if u, _ := e.s.st.User("ayse"); ps.Count(u.ID) != 0 {
		t.Fatal("abonelik silinmedi")
	}
}
