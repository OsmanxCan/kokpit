package notes

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

func TestExcerpt(t *testing.T) {
	cases := map[string]string{
		"# Başlık\n\nBir **kalın** ve _eğik_ `kod`.": "Başlık Bir kalın ve _eğik_ kod.",
		"- madde 1\n- [x] bitti\n1. sıralı":          "madde 1 bitti sıralı",
		"> alıntı\n\n![resim](/api/attachments/3)":   "alıntı resim",
		"[bağlantı](https://x.y) metin":              "bağlantı metin",
		"```go\nfmt.Println(1)\n```\nsonra":          "fmt.Println(1) sonra",
		"<script>alert(1)</script>yazı":              "alert(1)yazı",
		"---\nçizgi":                                 "çizgi",
		"":                                           "",
	}
	for in, want := range cases {
		if got := Excerpt(in); got != want {
			t.Errorf("Excerpt(%q) = %q, beklenen %q", in, got, want)
		}
	}
	long := strings.Repeat("ğ", 500)
	if got := Excerpt(long); len([]rune(got)) != 200 {
		t.Fatalf("uzunluk %d", len([]rune(got)))
	}
}

func TestNormalizeTags(t *testing.T) {
	got, err := NormalizeTags([]string{" Go ", "go", "#Acil", "", "  çok   boşluk ", "a\x00b"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "ab|acil|go|çok boşluk" {
		t.Fatalf("%q", got)
	}
	if _, err := NormalizeTags([]string{strings.Repeat("a", 41)}); err == nil {
		t.Fatal("uzun etiket kabul edildi")
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = string(rune('a' + i))
	}
	if _, err := NormalizeTags(many); err == nil {
		t.Fatal("21 etiket kabul edildi")
	}
	if got, _ := NormalizeTags(nil); got == nil || len(got) != 0 {
		t.Fatal("nil → boş liste olmalı")
	}
}

func TestLikePattern(t *testing.T) {
	cases := map[string]string{
		"abc":     "%abc%",
		"100%":    "%100!%%",
		"a_b":     "%a!_b%",
		"x!y":     "%x!!y%",
		"ABC":     "%abc%",
		`a\b'c`:   `%a\b'c%`,
		"%_!":     "%!%!_!!%",
		"Çalışma": "%çalışma%",
	}
	for in, want := range cases {
		if got := LikePattern(in); got != want {
			t.Errorf("LikePattern(%q) = %q, beklenen %q", in, got, want)
		}
	}
}

func TestWouldCycle(t *testing.T) {
	// 1 → kök, 2 → 1, 3 → 2, 4 → kök
	parents := map[int64]int64{1: 0, 2: 1, 3: 2, 4: 0}
	cases := []struct {
		id, parent int64
		want       bool
	}{
		{1, 1, true},  // kendisi
		{1, 3, true},  // torunu
		{1, 2, true},  // çocuğu
		{2, 3, true},  // çocuğu
		{3, 1, false}, // dedesine
		{1, 4, false}, // kardeş ağaç
		{4, 3, false},
		{2, 0, false}, // köke
		{3, 99, false},
	}
	for _, c := range cases {
		if got := WouldCycle(parents, c.id, c.parent); got != c.want {
			t.Errorf("WouldCycle(%d → %d) = %v", c.id, c.parent, got)
		}
	}
	// kayıtlarda zaten döngü varsa sonsuz döngüye girmez
	bad := map[int64]int64{5: 6, 6: 5}
	if !WouldCycle(bad, 1, 5) {
		t.Fatal("bozuk döngü algılanmadı")
	}
}

func TestCleanBody(t *testing.T) {
	b, err := cleanBody("satır\r\nikinci\x00\x1b\tson\n")
	if err != nil || b != "satır\nikinci\tson" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := cleanBody(strings.Repeat("a", MaxBodyBytes+1)); workspace.StatusOf(err) != 413 {
		t.Fatal(err)
	}
}

// Veritabanı olmadan: izin kontrolleri ve ErrNotReady.
func TestNotReadyAndValidation(t *testing.T) {
	s := New(nil, nil)
	ctx := context.Background()
	edit := Actor{User: "ali", Level: roles.Edit}
	view := Actor{User: "ali", Level: roles.View}
	if _, err := s.List(ctx, edit, Filter{}); !errors.Is(err, workspace.ErrNotReady) {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, view, Input{Title: "x"}); workspace.StatusOf(err) != 403 {
		t.Fatal("view create", err)
	}
	if _, err := s.CreateFolder(ctx, view, FolderInput{Name: "x"}); workspace.StatusOf(err) != 403 {
		t.Fatal("view folder", err)
	}
	if _, err := s.CreateFolder(ctx, edit, FolderInput{Name: "  "}); workspace.StatusOf(err) != 400 {
		t.Fatal("boş klasör adı", err)
	}
	if _, err := s.Update(ctx, edit, 1, Patch{}); workspace.StatusOf(err) != 400 {
		t.Fatal("sürümsüz güncelleme", err)
	}
	if _, err := s.List(ctx, edit, Filter{Folder: "abc"}); workspace.StatusOf(err) != 400 {
		t.Fatal("geçersiz klasör", err)
	}
	if _, err := s.SetShares(ctx, edit, 1, []ShareInput{{Username: "ali"}}); workspace.StatusOf(err) != 400 {
		t.Fatal("kendiyle paylaşım", err)
	}
	if _, err := s.SetShares(ctx, edit, 1, []ShareInput{{Username: "veli"}}); workspace.StatusOf(err) != 400 {
		t.Fatal("ShareTarget yokken paylaşım", err)
	}
}
