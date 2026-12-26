package crypt

import (
	"encoding/base32"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// RFC 6238 test vektörü (SHA1, anahtar "12345678901234567890")
func TestTOTPRFC(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 2000000000: "279037"}
	for ts, want := range cases {
		got, _ := TOTPCode(secret, time.Unix(ts, 0))
		if got != want {
			t.Fatalf("t=%d: %s != %s", ts, got, want)
		}
	}
}

func TestPassword(t *testing.T) {
	h, err := HashPassword("cok-gizli-sifre-123")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "cok-gizli-sifre-123") || CheckPassword(h, "yanlis") {
		t.Fatal("şifre doğrulama hatalı")
	}
}

func TestBox(t *testing.T) {
	d := t.TempDir()
	b, err := OpenBox(d)
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.Seal("github_pat_gizli")
	if err != nil || strings.Contains(s, "github_pat_gizli") {
		t.Fatalf("%q %v", s, err)
	}
	b2, err := OpenBox(d) // aynı anahtar diskten okunur
	if err != nil {
		t.Fatal(err)
	}
	if p, err := b2.Open(s); err != nil || p != "github_pat_gizli" {
		t.Fatalf("%q %v", p, err)
	}
	if fi, _ := os.Stat(filepath.Join(d, "secret.key")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("anahtar izni %v", fi.Mode())
	}
	other, _ := OpenBox(t.TempDir())
	if _, err := other.Open(s); err == nil {
		t.Fatal("başka anahtarla çözüldü")
	}
}
