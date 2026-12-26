package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/fener"
	"github.com/OsmanxCan/kokpit/internal/files"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

func TestFenerAPI(t *testing.T) {
	e := newTestEnv(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "izinli", "eski"), 0o755)
	os.MkdirAll(filepath.Join(root, "sistem"), 0o755)
	os.WriteFile(filepath.Join(root, "izinli", "eski", "yedek.zip"), make([]byte, 1<<20), 0o644)
	os.WriteFile(filepath.Join(root, "sistem", "onemli.db"), make([]byte, 1<<20), 0o644)
	e.s.set.Update(func(s *settingsT) {
		s.FileRoots = []files.Root{{Name: "izinli", Path: filepath.Join(root, "izinli"), Write: true, Delete: true}}
	})
	e.s.FenerEnv = fener.Env{Root: root, Run: func(context.Context, string, ...string) (string, error) { return "", nil },
		HasCmd: func(string) bool { return false }, Homes: func() []string { return nil }, MinShown: 1}
	e.addUser("admin", roles.Admin)
	e.addUser("uye", roles.Member)
	tok := e.login("admin")

	if r := e.do("POST", "/api/fener/scan", tok, map[string]string{"root": root}); r.Code != 200 {
		t.Fatalf("tarama: %d %s", r.Code, r.Body)
	}
	for i := 0; i < 100 && e.s.Fener.Status().State == "running"; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	var d struct {
		Size int64
		Dirs []struct {
			Name   string
			Size   int64
			Target *struct{ Deletable bool }
		}
	}
	if r := e.do("GET", "/api/fener/dir", tok, nil); r.Code != 200 || r.json(&d) != nil || len(d.Dirs) != 2 {
		t.Fatalf("klasör: %d %s", r.Code, r.Body)
	}
	for _, x := range d.Dirs {
		if x.Name == "sistem" && x.Target != nil {
			t.Fatal("izinsiz klasör silinebilir görünmemeli")
		}
	}
	before := d.Size
	// izinli kökün içinde silme
	if r := e.do("POST", "/api/fener/delete", tok, map[string]string{"path": filepath.Join(root, "izinli", "eski")}); r.Code != 200 {
		t.Fatalf("izinli silme: %d %s", r.Code, r.Body)
	}
	if _, err := os.Stat(filepath.Join(root, "izinli", "eski")); !os.IsNotExist(err) {
		t.Fatal("silinmedi")
	}
	e.do("GET", "/api/fener/dir", tok, nil).json(&d)
	if d.Size >= before {
		t.Fatal("silinen klasör toplamdan düşmedi")
	}
	// izinsiz yer, izinli kökün kendisi ve dışarı çıkma denemeleri reddedilir
	for _, p := range []string{filepath.Join(root, "sistem", "onemli.db"), filepath.Join(root, "izinli"), filepath.Join(root, "izinli", "..", "sistem")} {
		if r := e.do("POST", "/api/fener/delete", tok, map[string]string{"path": p}); r.Code != 403 {
			t.Fatalf("%s silinmemeliydi: %d", p, r.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "sistem", "onemli.db")); err != nil {
		t.Fatal("izinsiz dosya silinmiş")
	}
	if r := e.do("POST", "/api/fener/clean", tok, map[string]string{"id": "rm -rf"}); r.Code != 400 {
		t.Fatalf("bilinmeyen temizlik: %d", r.Code)
	}
	// yönetici olmayan erişemez
	e.setWorkspace(true)
	if r := e.do("GET", "/api/fener", e.login("uye"), nil); r.Code != 403 {
		t.Fatalf("üye erişimi: %d", r.Code)
	}
}
