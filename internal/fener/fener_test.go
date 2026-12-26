package fener

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, p string, n int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "buyuk", "video.mp4"), 3<<20)
	write(t, filepath.Join(root, "buyuk", "alt", "yedek.tar.gz"), 2<<20)
	write(t, filepath.Join(root, "kucuk", "not.txt"), 10)
	write(t, filepath.Join(root, "app", "node_modules", "x", "index.js"), 64<<10)
	for i := 0; i < 60; i++ { // klasör başına tutulandan fazla dosya
		write(t, filepath.Join(root, "cok", "f"+itoa(i)+".log"), 4096)
	}
	// sabit bağlantı bir kez sayılır, sembolik bağlantı izlenmez
	os.Link(filepath.Join(root, "buyuk", "video.mp4"), filepath.Join(root, "buyuk", "ayni-video.mp4"))
	outside := t.TempDir()
	write(t, filepath.Join(outside, "dis.bin"), 5<<20)
	os.Symlink(outside, filepath.Join(root, "baglanti"))

	var prog Progress
	r, err := Scan(context.Background(), root, &prog)
	if err != nil {
		t.Fatal(err)
	}
	if r.Root.Files != 65 { // 64 dosya + bağlantının kendisi (hedefi sayılmaz)
		t.Fatalf("dosya sayısı %d (sabit bağlantı tek, bağlantı izlenmemeli)", r.Root.Files)
	}
	if r.Root.Size < 5<<20 || r.Root.Size > 7<<20 {
		t.Fatalf("toplam boyut beklenmedik: %d", r.Root.Size)
	}
	if r.Root.Dirs[0].Name != "buyuk" {
		t.Fatalf("en büyük klasör önce gelmeli: %s", r.Root.Dirs[0].Name)
	}
	if r.Top[0].Name != "video.mp4" && r.Top[0].Name != "ayni-video.mp4" {
		t.Fatalf("en büyük dosya: %+v", r.Top[0])
	}
	cok, ok := r.Lookup(filepath.Join(root, "cok"))
	if !ok || len(cok.Big) != filesPerDir || cok.OwnFiles != 60 {
		t.Fatalf("klasör başına sınır: %d/%d", len(cok.Big), cok.OwnFiles)
	}
	if r.Types["bagimlilik"] == nil || r.Types["video"] == nil || r.Types["arsiv"] == nil || r.Types["log"] == nil {
		t.Fatalf("türler: %v", r.Types)
	}
	if p := prog.Snapshot(); p.Files != 65 {
		t.Fatalf("ilerleme: %+v", p)
	}
	// silinen klasör toplamdan düşer
	before := r.Root.Size
	b, _ := r.Lookup(filepath.Join(root, "buyuk"))
	r.Forget(filepath.Join(root, "buyuk"))
	if r.Root.Size != before-b.Size {
		t.Fatalf("silme sonrası boyut: %d", r.Root.Size)
	}
	if _, ok := r.Lookup(filepath.Join(root, "buyuk", "alt")); ok {
		t.Fatal("alt klasör dizinde kaldı")
	}
	for _, f := range r.Top {
		if strings.HasPrefix(f.Path, filepath.Join(root, "buyuk")) {
			t.Fatal("silinen dosya en büyükler listesinde kaldı")
		}
	}
}

func TestScanCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, t.TempDir(), nil); err == nil {
		t.Fatal("iptal edilen tarama hata dönmeli")
	}
}

func TestInsightsAndClean(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "var/log/syslog"), 1<<20)
	write(t, filepath.Join(root, "var/log/syslog.1"), 1<<20)
	write(t, filepath.Join(root, "var/log/nginx/access.log.2.gz"), 1<<20)
	write(t, filepath.Join(root, "var/log/nginx/access.log-20250101"), 1<<20)
	write(t, filepath.Join(root, "root/.pm2/logs/app-out.log"), 2<<20)
	write(t, filepath.Join(root, "var/crash/x.crash"), 1<<20)
	var ran []string
	e := Env{Root: root, MinShown: 1,
		Run: func(ctx context.Context, n string, a ...string) (string, error) {
			ran = append(ran, n+" "+strings.Join(a, " "))
			return "ok", nil
		},
		HasCmd: func(string) bool { return false },
		Homes:  func() []string { return []string{"/root"} },
	}
	ins := e.Insights(context.Background(), nil)
	byID := map[string]Insight{}
	for _, i := range ins {
		byID[i.ID] = i
	}
	if byID["rotated-logs"].Size < 3<<20 || byID["pm2-logs"].Size < 2<<20 || byID["crash"].Size == 0 {
		t.Fatalf("öneriler: %+v", ins)
	}
	if _, ok := byID["docker"]; ok {
		t.Fatal("docker yokken öneri çıkmamalı")
	}
	if out, err := e.Clean(context.Background(), "rotated-logs"); err != nil || !strings.HasPrefix(out, "3 ") {
		t.Fatalf("eski loglar: %q %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(root, "var/log/syslog")); err != nil {
		t.Fatal("güncel log silinmemeliydi")
	}
	e.Clean(context.Background(), "pm2-logs")
	if fi, _ := os.Stat(filepath.Join(root, "root/.pm2/logs/app-out.log")); fi == nil || fi.Size() != 0 {
		t.Fatal("pm2 logu boşaltılmadı (silinmemeli)")
	}
	e.Clean(context.Background(), "journal")
	if len(ran) != 1 || ran[0] != "journalctl --vacuum-size=200M" {
		t.Fatalf("journal komutu: %v", ran)
	}
	if _, err := e.Clean(context.Background(), "rm -rf /"); err != ErrUnknownAction {
		t.Fatal("bilinmeyen işlem reddedilmeli")
	}
}
