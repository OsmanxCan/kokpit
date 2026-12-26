package sitewizard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/firewall"
)

// sahte nginx ve systemctl: nginx -t, NGINX_FAIL dosyası varsa başarısız olur
func fakeBin(t *testing.T) string {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "nginx"), []byte("#!/bin/sh\n[ -f \"$NGINX_FAIL\" ] && { echo 'nginx: [emerg] unknown directive'; exit 1; }\necho ok\n"), 0o755)
	os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\necho active\n"), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir
}

func newWiz(t *testing.T) *Wizard {
	root := t.TempDir()
	w := New(t.TempDir(), Deps{AddMonitor: func(n, u string) (string, error) { return "m1", nil }, DelMonitor: func(string) error { return nil }})
	w.SitesAvailable = filepath.Join(root, "available")
	w.SitesEnabled = filepath.Join(root, "enabled")
	w.PHPRunDir = filepath.Join(root, "php")
	w.CertDir = filepath.Join(root, "ssl", "kokpit")
	w.PublicIPs = func() ([]string, []string) { return []string{"203.0.113.10"}, []string{"2001:db8::10"} }
	os.MkdirAll(w.SitesEnabled, 0o755)
	os.MkdirAll(w.PHPRunDir, 0o755)
	return w
}

func TestCreateRemove(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	r := Request{Host: "https://Yeni.Example.com/", Kind: "proxy", Port: 3005, DNS: true, Uptime: true}
	p, err := w.Preview(r)
	if err != nil {
		t.Fatal(err)
	}
	if p.Host != "yeni.example.com" || !strings.Contains(p.Nginx, "proxy_pass http://127.0.0.1:3005;") || !strings.Contains(p.Nginx, `location ~ /\.(?!well-known/)`) ||
		!strings.Contains(p.Nginx, "access_log /var/log/nginx/yeni.example.com.access.log;") || p.DNSMode != "manual" {
		t.Fatalf("önizleme: %+v", p)
	}
	steps, err := w.Create(r)
	if err != nil {
		t.Fatal(err, steps)
	}
	if _, err := os.Lstat(filepath.Join(w.SitesEnabled, "yeni.example.com.conf")); err != nil {
		t.Fatal("bağlantı oluşturulmadı")
	}
	if len(w.Sites()) != 1 || w.Sites()[0].Monitor != "m1" {
		t.Fatalf("kayıt: %+v", w.Sites())
	}
	if _, err := w.Create(r); err == nil {
		t.Fatal("aynı site iki kez oluşturuldu")
	}
	if _, err := w.Remove("yeni.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.SitesAvailable, "yeni.example.com.conf")); err == nil || len(w.Sites()) != 0 {
		t.Fatal("kaldırılmadı")
	}
}

func TestRollback(t *testing.T) {
	bin := fakeBin(t)
	flag := filepath.Join(bin, "fail")
	os.WriteFile(flag, nil, 0o644)
	t.Setenv("NGINX_FAIL", flag)
	w := newWiz(t)
	steps, err := w.Create(Request{Host: "bozuk.example.com", Kind: "proxy", Port: 3006})
	if err == nil {
		t.Fatal("hata beklenirdi")
	}
	if _, err := os.Stat(filepath.Join(w.SitesAvailable, "bozuk.example.com.conf")); err == nil {
		t.Fatal("geri alınmadı")
	}
	if steps[len(steps)-1].Status != "rolledback" || len(w.Sites()) != 0 {
		t.Fatalf("%+v", steps)
	}
}

func TestValidate(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	for _, r := range []Request{
		{Host: "localhost", Kind: "proxy", Port: 3000},
		{Host: "a.example.com", Kind: "proxy", Port: 80},
		{Host: "a.example.com", Kind: "static", Root: "/etc"},
		{Host: "a.example.com", Kind: "static", Root: "/yok/boyle/klasor"},
		{Host: "a.example.com;rm", Kind: "proxy", Port: 3000},
		{Host: "a.example.com", Kind: "php", Port: 3000},
		{Host: "a.example.com", Kind: "static", Root: "/tmp; include /etc/passwd"},
	} {
		if _, err := w.Preview(r); err == nil {
			t.Errorf("kabul edildi: %+v", r)
		}
	}
	d := t.TempDir()
	p, err := w.Preview(Request{Host: "statik.example.com", Kind: "static", Root: d, SPA: true})
	if err != nil || !strings.Contains(p.Nginx, "root "+d+";") || !strings.Contains(p.Nginx, "/index.html;") {
		t.Fatalf("statik: %v\n%s", err, p.Nginx)
	}
}

func TestPreviewNoTunnelWarnings(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	// sadece Cloudflare aralıklarına açık 80/443 → Let's Encrypt doğrulaması zaman aşımına uğrar
	w.deps.Firewall = func() firewall.Status {
		return firewall.Status{Installed: true, Active: true, Incoming: "deny", Rules: []firewall.Rule{
			{To: "22/tcp", Action: "ALLOW IN", From: "Anywhere"},
			{To: "80,443/tcp", Action: "ALLOW IN", From: "173.245.48.0/20"},
		}}
	}
	p, err := w.Preview(Request{Host: "duz.example.com", Kind: "proxy", Port: 3007, DNS: true, Uptime: true})
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(p.Warnings, "\n")
	if !strings.Contains(all, "HTTPS yok") || !strings.Contains(all, "sudo certbot --nginx -d duz.example.com") ||
		!strings.Contains(all, "başka bir HTTPS sitesine") {
		t.Errorf("HTTPS uyarısı yok: %q", p.Warnings)
	}
	if !strings.Contains(all, "herkese açık değil") || !strings.Contains(all, "80") || !strings.Contains(all, "443") {
		t.Errorf("firewall uyarısı yok: %q", p.Warnings)
	}
	if p.DNSMode != "manual" || !strings.Contains(p.DNS, "A kaydı") || !strings.Contains(p.DNS, "CNAME") || strings.Contains(p.DNS, "cfargotunnel") {
		t.Errorf("DNS metni: %s", p.DNS)
	}
	if !strings.Contains(p.Nginx, "X-Forwarded-Proto $scheme;") {
		t.Errorf("tünelsiz sitede X-Forwarded-Proto sabit https olmamalı:\n%s", p.Nginx)
	}

	// 80/443 herkese açıksa sadece HTTPS uyarısı kalır
	w.deps.Firewall = func() firewall.Status {
		return firewall.Status{Installed: true, Active: true, Incoming: "deny", Rules: []firewall.Rule{
			{To: "Nginx Full", Action: "ALLOW IN", From: "Anywhere"},
		}}
	}
	p, _ = w.Preview(Request{Host: "duz.example.com", Kind: "proxy", Port: 3007})
	if all := strings.Join(p.Warnings, "\n"); strings.Contains(all, "herkese açık değil") || !strings.Contains(all, "HTTPS yok") {
		t.Errorf("uyarılar: %q", p.Warnings)
	}

	// tünelsiz sitede uptime http ile izlenir (henüz sertifika yok)
	var url string
	w.deps.AddMonitor = func(n, u string) (string, error) { url = u; return "m2", nil }
	if _, err := w.Create(Request{Host: "duz.example.com", Kind: "proxy", Port: 3007, Uptime: true}); err != nil {
		t.Fatal(err)
	}
	if url != "http://duz.example.com" {
		t.Errorf("uptime adresi: %s", url)
	}
}

func TestStaticRootGuard(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	data := filepath.Dir(w.path)
	link := filepath.Join(t.TempDir(), "etc-link")
	os.Symlink("/etc", link)
	for _, root := range []string{"/var/lib", "/usr/share", "/etc/nginx", data, filepath.Dir(data), link} {
		if _, err := w.Preview(Request{Host: "s.example.com", Kind: "static", Root: root}); err == nil {
			t.Errorf("yayınlanmaması gereken klasör kabul edildi: %s", root)
		}
	}
	if w.badRoot("/etcetera/site") || !w.badRoot("/etc") || w.badRoot("/var/www/site") {
		t.Error("yol sınırı yanlış")
	}
}

func TestDNSModeNeedsUUID(t *testing.T) {
	w := newWiz(t)
	w.deps.CFEnabled = func() bool { return true }
	r := Request{Tunnel: true, DNS: true}
	if m := w.dnsMode(r, ""); m == "cloudflare" {
		t.Error("tünel kimliği olmadan Cloudflare API ile CNAME açılmamalı")
	}
	if m := w.dnsMode(r, "6ff42ae2-765d-4adf-8112-31c55c1551ef"); m != "cloudflare" {
		t.Errorf("mod: %s", m)
	}
	if cnameTarget("") == ".cfargotunnel.com" {
		t.Error("boş hedef")
	}
}
