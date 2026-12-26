package attachments

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

func TestCleanFilename(t *testing.T) {
	cases := map[string]string{
		"rapor.pdf":                "rapor.pdf",
		"../../etc/passwd":         "passwd",
		`C:\Users\x\belge.docx`:    "belge.docx",
		"a\x00b\nc.txt":            "abc.txt",
		"evil\u202egpj.exe":        "evilgpj.exe", // sağdan sola işareti
		`"tırnak".png`:             "tırnak.png",
		"  ...  ":                  "dosya",
		"":                         "dosya",
		".gizli":                   "gizli",
		"Çalışma Planı (son).xlsx": "Çalışma Planı (son).xlsx",
		"dizin/alt/":               "dosya",
		strings.Repeat("ğ", 300):   strings.Repeat("ğ", 127),
	}
	for in, want := range cases {
		got := CleanFilename(in)
		if got != want {
			t.Errorf("CleanFilename(%q) = %q, beklenen %q", in, got, want)
		}
		if len(got) > 255 {
			t.Errorf("%q: %d bayt", in, len(got))
		}
	}
	long := strings.Repeat("a", 300) + ".jpeg"
	if got := CleanFilename(long); len(got) != 255 || !strings.HasSuffix(got, ".jpeg") {
		t.Fatalf("uzun ad: %d %q", len(got), got[len(got)-10:])
	}
}

func TestSniffAndInline(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	cases := []struct {
		data   []byte
		mime   string
		inline bool
	}{
		{png, "image/png", true},
		{[]byte("\xff\xd8\xff\xe0\x00\x10JFIF"), "image/jpeg", true},
		{[]byte("GIF89a"), "image/gif", true},
		{[]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "image/webp", true},
		{[]byte("<html><script>alert(1)</script>"), "text/html", false},
		{[]byte("<?xml version=\"1.0\"?><svg xmlns=\"http://www.w3.org/2000/svg\"></svg>"), "text/xml", false},
		{[]byte("%PDF-1.4"), "application/pdf", false},
		{[]byte("düz metin"), "text/plain", false},
	}
	for _, c := range cases {
		m := sniff(c.data)
		if m != c.mime || Inline(m) != c.inline {
			t.Errorf("%q → %q inline=%v", c.data[:4], m, Inline(m))
		}
	}
}

func TestStoredPathSafe(t *testing.T) {
	a := New(nil, t.TempDir())
	for _, bad := range []string{"../x", "", "ABCDEF0123456789abcdef0123456789", strings.Repeat("a", 31), "/etc/passwd"} {
		if _, err := a.path(bad); err == nil {
			t.Errorf("%q kabul edildi", bad)
		}
	}
	if _, err := a.path(randName()); err != nil {
		t.Fatal(err)
	}
}

func TestAuthorizeKinds(t *testing.T) {
	a := New(nil, t.TempDir())
	ctx := context.Background()
	if err := a.Authorize(ctx, "task", "ali", roles.Role{}, 1, false); workspace.StatusOf(err) != 400 {
		t.Fatalf("kayıtsız tür: %v", err)
	}
	called := false
	a.Register("task", func(ctx context.Context, user string, role roles.Role, refID int64, write bool) error {
		called = true
		if write {
			return &workspace.Error{Code: 403, Msg: "hayır"}
		}
		return nil
	})
	if err := a.Authorize(ctx, "task", "ali", roles.Role{}, 1, false); err != nil || !called {
		t.Fatal(err)
	}
	if err := a.Authorize(ctx, "task", "ali", roles.Role{}, 0, false); workspace.StatusOf(err) != 404 {
		t.Fatal("geçersiz ref", err)
	}
	// veritabanı yokken: yükleme izin reddiyle, sonra ErrNotReady ile biter
	if _, err := a.Upload(ctx, "ali", roles.Role{}, "task", 1, "x", strings.NewReader("x")); workspace.StatusOf(err) != 403 {
		t.Fatal(err)
	}
	if _, _, err := a.Open(ctx, "ali", roles.Role{}, 1); !errors.Is(err, workspace.ErrNotReady) {
		t.Fatal(err)
	}
	if err := a.DeleteFor(ctx, "task", 1); !errors.Is(err, workspace.ErrNotReady) {
		t.Fatal(err)
	}
}
