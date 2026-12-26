// Package webpush telefona ve bilgisayara bildirim gönderir (Web Push, 1.2).
//
// Dış servis veya kütüphane yoktur: her Kokpit sunucusu kendi VAPID anahtarını üretir
// (RFC 8292), bildirim içeriği tarayıcının anahtarıyla uçtan uca şifrelenir (RFC 8291,
// aes128gcm) ve tarayıcı üreticisinin push servisine (Google, Mozilla, Apple, Microsoft)
// gönderilir. Push servisi içeriği okuyamaz.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	keyFile  = "vapid.pem"
	subsFile = "push-abonelikleri.json"
	// MaxPerUser bir kullanıcının en fazla kaç cihazı (abonelik) olabilir.
	MaxPerUser = 10
	maxPayload = 3000 // şifreleme öncesi; push servisleri ~4 KB kabul eder
	subject    = "https://github.com/OsmanxCan/kokpit"
)

var b64 = base64.RawURLEncoding

// Sub tarayıcının bildirim aboneliği.
type Sub struct {
	User      string `json:"user"` // kullanıcı kimliği
	Endpoint  string `json:"endpoint"`
	P256dh    string `json:"p256dh"` // base64url, 65 bayt
	Auth      string `json:"auth"`   // base64url, 16 bayt
	Agent     string `json:"agent,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

// Message bildirim içeriği (service worker bunu gösterir).
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	URL   string `json:"url,omitempty"` // panel içi yol
	Tag   string `json:"tag,omitempty"` // aynı etiketli bildirim öncekinin yerine geçer
}

// Service anahtar, abonelikler ve gönderim.
type Service struct {
	dir    string
	key    *ecdsa.PrivateKey
	pub    []byte // sıkıştırılmamış, 65 bayt
	mu     sync.Mutex
	subs   []Sub
	Client *http.Client
	now    func() time.Time
}

// Open veri klasöründeki VAPID anahtarını ve abonelikleri yükler; anahtar yoksa üretir.
func Open(dir string) (*Service, error) {
	s := &Service{dir: dir, Client: &http.Client{Timeout: 15 * time.Second}, now: time.Now}
	if err := s.loadKey(); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, subsFile))
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &s.subs); err != nil {
			return nil, fmt.Errorf("%s bozuk: %w", subsFile, err)
		}
	case !os.IsNotExist(err):
		return nil, err
	}
	return s, nil
}

func (s *Service) loadKey() error {
	p := filepath.Join(s.dir, keyFile)
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if os.IsExist(err) {
				return s.loadKey()
			}
			return err
		}
		if err := pem.Encode(f, &pem.Block{Type: "EC PRIVATE KEY", Bytes: der}); err != nil {
			f.Close()
			os.Remove(p)
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return s.loadKey()
	} else if err != nil {
		return err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return fmt.Errorf("%s bozuk", p)
	}
	k, err := x509.ParseECPrivateKey(blk.Bytes)
	if err != nil || k.Curve != elliptic.P256() {
		return fmt.Errorf("%s bozuk (P-256 anahtarı olmalı)", p)
	}
	pk, err := k.PublicKey.ECDH()
	if err != nil {
		return err
	}
	s.key, s.pub = k, pk.Bytes()
	return nil
}

// PublicKey tarayıcının abone olurken kullanacağı VAPID açık anahtarı (base64url).
func (s *Service) PublicKey() string { return b64.EncodeToString(s.pub) }

// Push servislerinin adresleri. Abonelik adresi istemciden geldiği için sunucunun
// keyfi adreslere istek atmasına (SSRF) izin verilmez; sadece bilinen servisler.
var allowedHosts = []string{
	"fcm.googleapis.com", "android.googleapis.com",
	"updates.push.services.mozilla.com", ".push.services.mozilla.com",
	"web.push.apple.com", ".push.apple.com",
	".notify.windows.com",
}

// ValidEndpoint abonelik adresi bilinen bir push servisine mi ait?
func ValidEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || len(endpoint) > 2000 || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	for _, a := range allowedHosts {
		if h == a || (strings.HasPrefix(a, ".") && strings.HasSuffix(h, a)) {
			return true
		}
	}
	return false
}

var (
	ErrEndpoint = errors.New("Bildirim adresi tanınmadı (sadece tarayıcıların push servisleri)")
	ErrKeys     = errors.New("Bildirim anahtarları geçersiz")
)

// Subscribe aboneliği ekler veya günceller (aynı adres tek kayıt; başka kullanıcıdaysa ona geçer).
func (s *Service) Subscribe(sub Sub) error {
	if !ValidEndpoint(sub.Endpoint) {
		return ErrEndpoint
	}
	p, err1 := b64.DecodeString(strings.TrimRight(sub.P256dh, "="))
	a, err2 := b64.DecodeString(strings.TrimRight(sub.Auth, "="))
	if err1 != nil || err2 != nil || len(p) != 65 || p[0] != 4 || len(a) != 16 {
		return ErrKeys
	}
	if _, err := ecdh.P256().NewPublicKey(p); err != nil {
		return ErrKeys
	}
	sub.P256dh, sub.Auth = b64.EncodeToString(p), b64.EncodeToString(a)
	if len(sub.Agent) > 200 {
		sub.Agent = sub.Agent[:200]
	}
	sub.CreatedAt = s.now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.subs[:0:0]
	n := 0
	for _, x := range s.subs {
		if x.Endpoint == sub.Endpoint {
			continue
		}
		if x.User == sub.User {
			n++
		}
		out = append(out, x)
	}
	if n >= MaxPerUser { // en eski cihazı bırak
		for i, x := range out {
			if x.User == sub.User {
				out = append(out[:i], out[i+1:]...)
				break
			}
		}
	}
	s.subs = append(out, sub)
	return s.saveLocked()
}

// Unsubscribe kullanıcının aboneliğini siler.
func (s *Service) Unsubscribe(user, endpoint string) error {
	return s.remove(func(x Sub) bool { return x.User == user && x.Endpoint == endpoint })
}

// ForgetUser kullanıcının bütün aboneliklerini siler (kullanıcı silinince).
func (s *Service) ForgetUser(user string) error {
	return s.remove(func(x Sub) bool { return x.User == user })
}

// Count kullanıcının abonelik sayısı.
func (s *Service) Count(user string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, x := range s.subs {
		if x.User == user {
			n++
		}
	}
	return n
}

// Has kullanıcının bu adresle aboneliği var mı?
func (s *Service) Has(user, endpoint string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.subs {
		if x.User == user && x.Endpoint == endpoint {
			return true
		}
	}
	return false
}

func (s *Service) remove(match func(Sub) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.subs[:0:0]
	for _, x := range s.subs {
		if !match(x) {
			out = append(out, x)
		}
	}
	if len(out) == len(s.subs) {
		return nil
	}
	s.subs = out
	return s.saveLocked()
}

func (s *Service) saveLocked() error {
	b, err := json.MarshalIndent(s.subs, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(s.dir, subsFile)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Send kullanıcının bütün cihazlarına bildirim gönderir; başarılı gönderim sayısını döner.
// Push servisi aboneliğin artık geçersiz olduğunu söylerse (404/410) abonelik silinir.
func (s *Service) Send(ctx context.Context, user string, m Message, urgent bool) int {
	s.mu.Lock()
	var targets []Sub
	for _, x := range s.subs {
		if x.User == user {
			targets = append(targets, x)
		}
	}
	s.mu.Unlock()
	if len(targets) == 0 {
		return 0
	}
	payload, err := json.Marshal(m)
	if err != nil || len(payload) > maxPayload {
		m.Body = truncateRunes(m.Body, 300)
		if payload, err = json.Marshal(m); err != nil {
			return 0
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for _, t := range targets {
		wg.Add(1)
		go func(t Sub) {
			defer wg.Done()
			code, err := s.deliver(ctx, t, payload, urgent)
			switch {
			case err == nil && code >= 200 && code < 300:
				mu.Lock()
				ok++
				mu.Unlock()
			case code == http.StatusNotFound || code == http.StatusGone:
				s.Unsubscribe(t.User, t.Endpoint)
			default:
				log.Printf("bildirim gönderilemedi (%s): %d %v", hostOf(t.Endpoint), code, err)
			}
		}(t)
	}
	wg.Wait()
	return ok
}

func hostOf(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		return u.Host
	}
	return "?"
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (s *Service) deliver(ctx context.Context, t Sub, payload []byte, urgent bool) (int, error) {
	body, err := Encrypt(payload, t.P256dh, t.Auth)
	if err != nil {
		return 0, err
	}
	jwt, err := s.vapidJWT(t.Endpoint)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", t.Endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", "86400")
	if urgent {
		req.Header.Set("Urgency", "high")
	} else {
		req.Header.Set("Urgency", "normal")
	}
	req.Header.Set("Authorization", "vapid t="+jwt+", k="+s.PublicKey())
	resp, err := s.Client.Do(req)
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode, nil
}

// vapidJWT push servisine kendimizi tanıtan imzalı belirteç (RFC 8292, ES256).
func (s *Service) vapidJWT(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	hdr := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": s.now().Add(12 * time.Hour).Unix(), "sub": subject})
	signing := hdr + "." + b64.EncodeToString(claims)
	h := sha256.Sum256([]byte(signing))
	r, sg, err := ecdsa.Sign(rand.Reader, s.key, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sg.FillBytes(sig[32:])
	return signing + "." + b64.EncodeToString(sig), nil
}

// verifyJWT test ve tanı için: belirtecin bu anahtarla imzalandığını doğrular.
func (s *Service) verifyJWT(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return false
	}
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return ecdsa.Verify(&s.key.PublicKey, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}

func hmacSHA256(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

// Encrypt içeriği RFC 8291'e göre tarayıcının anahtarıyla şifreler (aes128gcm, tek kayıt).
func Encrypt(plain []byte, p256dh, auth string) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return encrypt(plain, p256dh, auth, salt, as)
}

func encrypt(plain []byte, p256dh, auth string, salt []byte, as *ecdh.PrivateKey) ([]byte, error) {
	uaPubB, err1 := b64.DecodeString(strings.TrimRight(p256dh, "="))
	secret, err2 := b64.DecodeString(strings.TrimRight(auth, "="))
	if err1 != nil || err2 != nil || len(secret) != 16 {
		return nil, ErrKeys
	}
	uaPub, err := ecdh.P256().NewPublicKey(uaPubB)
	if err != nil {
		return nil, ErrKeys
	}
	shared, err := as.ECDH(uaPub)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	// IKM = HKDF(auth, ecdh, "WebPush: info" || 0 || ua_public || as_public, 32)
	prkKey := hmacSHA256(secret, shared)
	keyInfo := append(append(append([]byte("WebPush: info\x00"), uaPubB...), asPub...), 1)
	ikm := hmacSHA256(prkKey, keyInfo)
	prk := hmacSHA256(salt, ikm)
	cek := hmacSHA256(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	nonce := hmacSHA256(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, append(append([]byte{}, plain...), 2), nil) // 2 = son kayıt ayracı
	hdr := make([]byte, 16+4+1)
	copy(hdr, salt)
	binary.BigEndian.PutUint32(hdr[16:], 4096)
	hdr[20] = byte(len(asPub))
	return append(append(hdr, asPub...), ct...), nil
}
