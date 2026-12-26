package myfiles

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"
)

func TestCleanName(t *testing.T) {
	ok := map[string]string{
		"rapor.pdf":              "rapor.pdf",
		"  boşluklu ad.txt  ":    "boşluklu ad.txt",
		"Çalışma Ağacı":          "Çalışma Ağacı",
		"...gizli":               "...gizli",
		".env":                   ".env",
		strings.Repeat("a", 255): strings.Repeat("a", 255),
	}
	for in, want := range ok {
		got, err := CleanName(in)
		if err != nil || got != want {
			t.Errorf("CleanName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{"", "   ", ".", "..", "a/b", `a\b`, "a\x00b", "a\nb", "a\tb", "x\u202Egnp.exe", "\xff\xfe",
		strings.Repeat("a", 256), strings.Repeat("ç", 128), "a\u0085b"}
	for _, in := range bad {
		if got, err := CleanName(in); err == nil {
			t.Errorf("CleanName(%q) = %q, want error", in, got)
		}
	}
}

func TestNumbered(t *testing.T) {
	cases := []struct {
		name string
		n    int
		dir  bool
		want string
	}{
		{"a.txt", 2, false, "a (2).txt"},
		{"a.tar.gz", 3, false, "a.tar (3).gz"},
		{"Klasör.v2", 2, true, "Klasör.v2 (2)"},
		{".env", 2, false, ".env (2)"},
		{"noext", 10, false, "noext (10)"},
	}
	for _, c := range cases {
		if got := numbered(c.name, c.n, c.dir); got != c.want {
			t.Errorf("numbered(%q,%d,%v) = %q want %q", c.name, c.n, c.dir, got, c.want)
		}
	}
	long := strings.Repeat("ğ", 127) + ".txt" // 258 bayt
	got := numbered(long, 2, false)
	if len(got) > MaxNameBytes || !strings.HasSuffix(got, " (2).txt") {
		t.Fatalf("long numbered: %d %q", len(got), got[len(got)-12:])
	}
	if _, err := CleanName(got); err != nil {
		t.Fatal(err)
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDetectKind(t *testing.T) {
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10, 'J', 'F', 'I', 'F', 0}
	mp4 := append([]byte{0, 0, 0, 0x18}, []byte("ftypmp42\x00\x00\x00\x00mp42isom")...)
	webm := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x01, 0, 0, 0}
	mp3 := []byte("ID3\x03\x00\x00\x00\x00\x00\x00")
	pdf := []byte("%PDF-1.4\n")
	cases := []struct {
		name       string
		head       []byte
		kind, mime string
	}{
		{"a.png", pngBytes(t), KindImage, "image/png"},
		{"foto.bin", jpeg, KindImage, "image/jpeg"},
		{"x.txt", pngBytes(t), KindImage, "image/png"}, // içerik uzantıdan önce gelir
		{"v.mp4", mp4, KindVideo, "video/mp4"},
		{"v.webm", webm, KindVideo, "video/webm"},
		{"film.mov", []byte{0, 0, 0, 0x14, 'f', 't', 'y', 'p', 'q', 't', ' ', ' '}, KindVideo, ""},
		{"s.mp3", mp3, KindAudio, "audio/mpeg"},
		{"belge.pdf", pdf, KindOther, "application/pdf"},
		{"main.go", []byte("package main\n\nfunc main() {}\n"), KindText, "text/x-go"},
		{"notlar", []byte("merhaba dünya\n"), KindText, "text/plain"},
		{"README.md", []byte("# Başlık\n"), KindText, "text/markdown"},
		{"index.html", []byte("<!DOCTYPE html><html><script>alert(1)</script>"), KindText, "text/html"},
		{"logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), KindText, "image/svg+xml"},
		{"bozuk.txt", []byte{'a', 0xff, 0xfe, 'b'}, KindOther, ""},
		{"nul.txt", []byte("a\x00b"), KindOther, ""},
		{"veri.bin", []byte{1, 2, 3, 4, 0, 0, 9}, KindOther, "application/octet-stream"},
		{"bos.txt", nil, KindText, "text/plain"},
		{"bos.dat", nil, KindOther, "application/octet-stream"},
		{"foto.heic", append([]byte{0, 0, 0, 0x18}, []byte("ftypheic\x00\x00\x00\x00")...), KindImage, "image/heic"},
	}
	for _, c := range cases {
		k, m := DetectKind(c.name, c.head, false)
		if k != c.kind || (c.mime != "" && m != c.mime) {
			t.Errorf("DetectKind(%q) = %s %s; want %s %s", c.name, k, m, c.kind, c.mime)
		}
	}
	// baş kesildiyse sondaki yarım UTF-8 karakter metni bozmaz
	head := []byte(strings.Repeat("ş", 10))
	if k, _ := DetectKind("a.txt", head[:len(head)-1], true); k != KindText {
		t.Errorf("truncated utf-8 → %s", k)
	}
	if k, _ := DetectKind("a.txt", head[:len(head)-1], false); k != KindOther {
		t.Errorf("complete invalid utf-8 → %s", k)
	}
}

func TestServeMode(t *testing.T) {
	cases := []struct {
		kind, mime string
		download   bool
		ctype      string
		inline     bool
	}{
		{KindImage, "image/png", false, "image/png", true},
		{KindImage, "image/jpeg", false, "image/jpeg", true},
		{KindImage, "image/jpeg", true, "application/octet-stream", false},
		{KindImage, "image/svg+xml", false, "application/octet-stream", false},
		{KindText, "image/svg+xml", false, "text/plain; charset=utf-8", true},
		{KindText, "text/html", false, "text/plain; charset=utf-8", true},
		{KindOther, "text/html", false, "application/octet-stream", false},
		{KindOther, "application/xhtml+xml", false, "application/octet-stream", false},
		{KindVideo, "video/mp4", false, "video/mp4", true},
		{KindAudio, "audio/mpeg", false, "audio/mpeg", true},
		{KindOther, "application/pdf", false, "application/pdf", true},
		{KindOther, "application/pdf", true, "application/octet-stream", false},
		{KindOther, "application/zip", false, "application/octet-stream", false},
		{KindOther, "application/octet-stream", false, "application/octet-stream", false},
		{KindText, "text/plain", true, "application/octet-stream", false},
	}
	for _, c := range cases {
		ct, in := ServeMode(c.kind, c.mime, c.download)
		if ct != c.ctype || in != c.inline {
			t.Errorf("ServeMode(%s,%s,%v) = %s %v; want %s %v", c.kind, c.mime, c.download, ct, in, c.ctype, c.inline)
		}
	}
	h := http.Header{}
	SetContentHeaders(h, File{Name: "kötü\".svg", Kind: KindOther, Mime: "image/svg+xml", Version: 3, sha: strings.Repeat("ab", 32)}, false)
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "sandbox" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "attachment") || h.Get("ETag") != `"3-abababababababab"` {
		t.Fatalf("headers: %v", h)
	}
}

func TestBlobPathSafe(t *testing.T) {
	s := New(nil, "/depo")
	for _, bad := range []string{"", "../etc/passwd", "ABCDEF0123456789abcdef0123456789", "0123456789abcdef0123456789abcde", "0123456789abcdef0123456789abcdef0"} {
		if _, err := s.blobPath(bad); err == nil {
			t.Errorf("blobPath(%q) accepted", bad)
		}
	}
	p, err := s.blobPath("0123456789abcdef0123456789abcdef")
	if err != nil || p != "/depo/01/0123456789abcdef0123456789abcdef" {
		t.Fatalf("%s %v", p, err)
	}
}

func TestLikePattern(t *testing.T) {
	if got := likePattern("50%_A!"); got != "%50!%!_a!!%" {
		t.Fatal(got)
	}
}
