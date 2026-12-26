package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/config"
)

func TestTokensEncryptedOnDisk(t *testing.T) {
	dir := t.TempDir()
	// Eski sürümden kalan düz metin token'lar
	legacy := `{"telegram":{"token":"123:telegram-gizli","chatId":"1"},"cfToken":"cf-gizli-token"}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if g := st.Get(); g.Telegram.Token != "123:telegram-gizli" || g.CFToken != "cf-gizli-token" {
		t.Fatalf("bellekte düz olmalı: %+v", g.Telegram)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if strings.Contains(string(b), "gizli") {
		t.Fatal("token diskte düz metin kaldı")
	}
	if err := st.Update(func(s *Settings) { s.CFToken = "yeni-cf" }); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "settings.json"))
	if strings.Contains(string(b), "yeni-cf") {
		t.Fatal("güncellenen token düz yazıldı")
	}
	st2, err := Open(dir, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if g := st2.Get(); g.CFToken != "yeni-cf" || g.Telegram.Token != "123:telegram-gizli" {
		t.Fatalf("yeniden açınca çözülmedi: %q %q", g.CFToken, g.Telegram.Token)
	}
}
