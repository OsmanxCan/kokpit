package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// RFC 8291 Ek A test vektörü
func TestEncryptRFC8291Vector(t *testing.T) {
	asPriv, _ := b64.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	as, err := ecdh.P256().NewPrivateKey(asPriv)
	if err != nil {
		t.Fatal(err)
	}
	salt, _ := b64.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	got, err := encrypt([]byte("When I grow up, I want to be a watermelon"),
		"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg", salt, as)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Fatalf("RFC 8291 vektörü tutmadı:\n%s", b64.EncodeToString(got))
	}
}

// Alıcı tarafı (tarayıcının yaptığı): şifreyi çöz
func decrypt(t *testing.T, body []byte, ua *ecdh.PrivateKey, auth []byte) []byte {
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != 4096 || idlen != 65 {
		t.Fatalf("başlık: rs=%d idlen=%d", rs, idlen)
	}
	asPub, _ := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	shared, _ := ua.ECDH(asPub)
	ikm := hmacSHA256(hmacSHA256(auth, shared), append(append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub.Bytes()...), 1))
	prk := hmacSHA256(salt, ikm)
	block, _ := aes.NewCipher(hmacSHA256(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16])
	gcm, _ := cipher.NewGCM(block)
	pt, err := gcm.Open(nil, hmacSHA256(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12], body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if pt[len(pt)-1] != 2 {
		t.Fatal("kayıt ayracı yok")
	}
	return pt[:len(pt)-1]
}

func TestSendEndToEnd(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := []byte("0123456789abcdef")
	var got Message
	var gone bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gone {
			w.WriteHeader(http.StatusGone)
			return
		}
		a := r.Header.Get("Authorization")
		if !strings.HasPrefix(a, "vapid t=") || !strings.Contains(a, ", k="+s.PublicKey()) || r.Header.Get("Content-Encoding") != "aes128gcm" {
			t.Errorf("başlıklar: %v", r.Header)
		}
		jwt := strings.TrimSuffix(strings.TrimPrefix(a, "vapid t="), ", k="+s.PublicKey())
		if !s.verifyJWT(jwt) {
			t.Error("VAPID imzası doğrulanamadı")
		}
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(decrypt(t, body, ua, auth), &got)
		w.WriteHeader(201)
	}))
	defer srv.Close()
	s.Client = srv.Client()
	// test sunucusu izinli listede olmadığı için doğrudan ekle
	s.subs = append(s.subs, Sub{User: "u_1", Endpoint: srv.URL + "/push/abc", P256dh: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)})
	if n := s.Send(context.Background(), "u_1", Message{Title: "Merhaba", Body: "Ayşe: selam", URL: "/sohbet"}, true); n != 1 || got.Title != "Merhaba" || got.URL != "/sohbet" {
		t.Fatalf("gönderim: %d %+v", n, got)
	}
	gone = true
	s.Send(context.Background(), "u_1", Message{Title: "x"}, false)
	if s.Count("u_1") != 0 {
		t.Fatal("410 dönen abonelik silinmedi")
	}
}

func TestSubscribeValidation(t *testing.T) {
	s, _ := Open(t.TempDir())
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	good := Sub{User: "u_1", Endpoint: "https://fcm.googleapis.com/fcm/send/abc", P256dh: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(make([]byte, 16))}
	if err := s.Subscribe(good); err != nil {
		t.Fatal(err)
	}
	for _, ep := range []string{"http://fcm.googleapis.com/x", "https://169.254.169.254/latest", "https://evil.com/push", "https://fcm.googleapis.com.evil.com/x", "https://localhost:8080/x", "https://user@fcm.googleapis.com/x"} {
		b := good
		b.Endpoint = ep
		if s.Subscribe(b) == nil {
			t.Errorf("kabul edilmemeliydi: %s", ep)
		}
	}
	for _, ep := range []string{"https://web.push.apple.com/abc", "https://updates.push.services.mozilla.com/wpush/v2/x", "https://db5p.notify.windows.com/w/?token=x"} {
		if !ValidEndpoint(ep) {
			t.Errorf("geçerli sayılmalıydı: %s", ep)
		}
	}
	bad := good
	bad.Endpoint, bad.Auth = "https://fcm.googleapis.com/fcm/send/x", "kisa"
	if s.Subscribe(bad) == nil {
		t.Fatal("geçersiz anahtar kabul edildi")
	}
	// yeniden açınca abonelik ve anahtar aynı
	s2, err := Open(s.dir)
	if err != nil || s2.PublicKey() != s.PublicKey() || !s2.Has("u_1", good.Endpoint) {
		t.Fatalf("kalıcılık: %v", err)
	}
}
