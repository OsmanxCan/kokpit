package sitewizard

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/cloudflare"
)

// selfSigned test için sertifika ve anahtar (PEM) üretir.
func selfSigned(t *testing.T, names []string, from, to time.Time) (string, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]},
		DNSNames: names, NotBefore: from, NotAfter: to, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalPKCS8PrivateKey(k)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd}))
}

// fakeCF sitewizard'ın Cloudflare bağımlılıklarını taklit eder.
type fakeCF struct {
	recs     []cloudflare.Record
	ensured  []string // "A 203.0.113.10 proxied=false replace=true"
	proxied  map[string]bool
	deleted  []string
	ensureOK bool
}

func (f *fakeCF) deps(d *Deps) {
	d.CFEnabled = func() bool { return true }
	d.FindRecords = func(host string) (string, []cloudflare.Record, error) { return "z1", f.recs, nil }
	d.EnsureA = func(host, typ, ip string, proxied bool, comment string, replace bool) (string, string, bool, error) {
		f.ensured = append(f.ensured, typ+" "+ip+map[bool]string{true: " proxied", false: " dnsonly"}[proxied]+map[bool]string{true: " replace", false: ""}[replace])
		if len(cloudflare.ConflictsA(f.recs, typ, ip)) > 0 && !replace {
			return "", "", false, os.ErrExist
		}
		id := "r-" + typ
		f.proxied[id] = proxied
		return "z1", id, true, nil
	}
	d.SetProxied = func(zone, id string, p bool) error { f.proxied[id] = p; return nil }
	d.DeleteRecord = func(zone, id string) error { f.deleted = append(f.deleted, id); return nil }
}

func newFakeCF() *fakeCF { return &fakeCF{proxied: map[string]bool{}} }

func TestPHPConfig(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	root := t.TempDir()
	// PHP-FPM yokken: önizleme kurulumu anlatır, oluşturma reddedilir
	p, err := w.Preview(Request{Host: "php.example.com", Kind: "php", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Blocking) == 0 || !strings.Contains(strings.Join(p.Blocking, " "), PHPInstall) {
		t.Fatalf("engel yok: %+v", p.Blocking)
	}
	if _, err := w.Create(Request{Host: "php.example.com", Kind: "php", Root: root}); err == nil {
		t.Fatal("PHP-FPM yokken site oluşturuldu")
	}
	if len(w.Sites()) != 0 {
		t.Fatal("reddedilen istek için kayıt yazıldı")
	}
	for _, n := range []string{"php8.1-fpm.sock", "php8.3-fpm.sock", "php-fpm.sock", "php8.10-fpm.sock.bak"} {
		os.WriteFile(filepath.Join(w.PHPRunDir, n), nil, 0o644)
	}
	if v := w.PHPVersions(); strings.Join(v, ",") != "8.1,8.3" {
		t.Fatalf("sürümler: %v", v)
	}
	p, err = w.Preview(Request{Host: "php.example.com", Kind: "php", Root: root, Laravel: true})
	if err != nil || len(p.Blocking) != 0 {
		t.Fatal(err, p.Blocking)
	}
	n := p.Nginx
	for _, want := range []string{
		"root " + root + ";", "index index.php index.html index.htm;",
		"try_files $uri $uri/ /index.php?$query_string;",
		"location ~* /(?:uploads|files)/.*\\.php$ {\n        deny all;",
		"location ~ \\.php$ {\n        include snippets/fastcgi-php.conf;\n        fastcgi_pass unix:" + filepath.Join(w.PHPRunDir, "php8.3-fpm.sock") + ";",
		"location ~ /\\.(?!well-known/)",
	} {
		if !strings.Contains(n, want) {
			t.Errorf("eksik: %q\n%s", want, n)
		}
	}
	// regex konumları sırayla eşleşir: gizli dosya ve yükleme engeli PHP'den önce gelmeli
	if !(strings.Index(n, "/\\.(?!well-known/)") < strings.Index(n, "uploads|files") && strings.Index(n, "uploads|files") < strings.Index(n, "fastcgi_pass")) {
		t.Errorf("konum sırası yanlış:\n%s", n)
	}
	if strings.Contains(n, "fastcgi_param HTTPS on") {
		t.Error("tünelsiz sitede HTTPS parametresi sabitlenmemeli")
	}
	if !strings.Contains(strings.Join(p.Warnings, " "), "public") {
		t.Errorf("Laravel uyarısı yok: %q", p.Warnings)
	}
	p, _ = w.Preview(Request{Host: "php.example.com", Kind: "php", Root: root, PHPVersion: "8.1"})
	if !strings.Contains(p.Nginx, "php8.1-fpm.sock;") {
		t.Error("seçilen sürüm kullanılmadı")
	}
	if p, _ := w.Preview(Request{Host: "php.example.com", Kind: "php", Root: root, PHPVersion: "7.4"}); len(p.Blocking) == 0 {
		t.Error("kurulu olmayan sürüm kabul edildi")
	}
	if _, err := w.Preview(Request{Host: "php.example.com", Kind: "php", Root: root, PHPVersion: "8.3;"}); err == nil {
		t.Error("geçersiz sürüm kabul edildi")
	}
	if _, err := w.Preview(Request{Host: "php.example.com", Kind: "php", Root: "/etc"}); err == nil {
		t.Error("sistem klasörü kabul edildi")
	}
	pub := filepath.Join(root, "public")
	os.Mkdir(pub, 0o755)
	if p, _ := w.Preview(Request{Host: "php.example.com", Kind: "php", Root: pub, Laravel: true}); strings.Contains(strings.Join(p.Warnings, " "), "public klasörü olmalı") {
		t.Error("public ile biten klasörde Laravel uyarısı çıktı")
	}
	if _, err := w.Create(Request{Host: "php.example.com", Kind: "php", Root: root}); err != nil {
		t.Fatal(err)
	}
	if s := w.Sites(); len(s) != 1 || s[0].PHPVersion != "8.3" || s[0].Pending {
		t.Fatalf("kayıt: %+v", s)
	}
}

func TestValidateOrigin(t *testing.T) {
	now := time.Now()
	cert, key := selfSigned(t, []string{"*.example.com", "example.com"}, now.Add(-time.Hour), now.Add(365*24*time.Hour))
	for _, h := range []string{"app.example.com", "example.com"} {
		if err := validateOrigin(h, cert, key, now); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}
	if err := validateOrigin("a.b.example.com", cert, key, now); err == nil || !strings.Contains(err.Error(), "kapsamıyor") {
		t.Errorf("joker alt alt alan adı: %v", err)
	}
	if err := validateOrigin("app.baska.com", cert, key, now); err == nil {
		t.Error("başka alan adı kabul edildi")
	}
	_, otherKey := selfSigned(t, []string{"example.com"}, now.Add(-time.Hour), now.Add(time.Hour))
	if err := validateOrigin("example.com", cert, otherKey, now); err == nil || !strings.Contains(err.Error(), "birbirine ait değil") {
		t.Errorf("eşleşmeyen anahtar: %v", err)
	}
	oldCert, oldKey := selfSigned(t, []string{"example.com"}, now.Add(-48*time.Hour), now.Add(-24*time.Hour))
	if err := validateOrigin("example.com", oldCert, oldKey, now); err == nil || !strings.Contains(err.Error(), "süresi") {
		t.Errorf("süresi dolmuş: %v", err)
	}
	if err := validateOrigin("example.com", "çöp", key, now); err == nil {
		t.Error("PEM olmayan sertifika kabul edildi")
	}
	if err := validateOrigin("example.com", cert, "", now); err == nil {
		t.Error("anahtarsız kabul edildi")
	}
	// hata mesajında anahtar yer almaz
	if err := validateOrigin("x.baska.com", cert, key, now); err != nil && strings.Contains(err.Error(), "PRIVATE") {
		t.Error("hata mesajında anahtar var")
	}
}

func TestOriginCreateRemove(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	now := time.Now()
	cert, key := selfSigned(t, []string{"*.example.com"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	var url string
	w.deps.AddMonitor = func(n, u string) (string, error) { url = u; return "m9", nil }
	r := Request{Host: "guvenli.example.com", Kind: "proxy", Port: 3010, HTTPS: "origin", CertPEM: cert, KeyPEM: key, Uptime: true}
	p, err := w.Preview(r)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "PRIVATE KEY") || strings.Contains(string(b), "BEGIN CERTIFICATE") {
		t.Fatal("önizlemede sertifika/anahtar içeriği var")
	}
	if !strings.Contains(p.HTTPS, "Full (strict)") || p.Scheme != "https" {
		t.Errorf("önizleme: %+v", p)
	}
	crt, kf := w.certPaths("guvenli.example.com")
	for _, want := range []string{
		"listen 443 ssl http2;", "listen [::]:443 ssl http2;", "return 301 https://$host$request_uri;",
		"ssl_certificate " + crt + ";", "ssl_certificate_key " + kf + ";", "proxy_pass http://127.0.0.1:3010;", "X-Forwarded-Proto $scheme;",
	} {
		if !strings.Contains(p.Nginx, want) {
			t.Errorf("eksik: %q\n%s", want, p.Nginx)
		}
	}
	if strings.Contains(p.Nginx, "http2 on") {
		t.Error("nginx 1.24 http2 on; yönergesini desteklemez")
	}
	// 80 bloğu sadece yönlendirir, uygulamaya gitmez
	if i := strings.Index(p.Nginx, "listen 443"); strings.Contains(p.Nginx[:i], "proxy_pass") {
		t.Error("80 bloğunda proxy_pass var")
	}
	steps, err := w.Create(r)
	if err != nil {
		t.Fatal(err, steps)
	}
	fi, err := os.Stat(kf)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("anahtar izni: %v %v", err, fi)
	}
	if di, _ := os.Stat(w.CertDir); di.Mode().Perm() != 0o700 {
		t.Errorf("klasör izni: %v", di.Mode())
	}
	if got, _ := os.ReadFile(crt); !strings.Contains(string(got), "BEGIN CERTIFICATE") {
		t.Error("sertifika yazılmadı")
	}
	if url != "https://guvenli.example.com" {
		t.Errorf("uptime adresi: %s", url)
	}
	s := w.Sites()
	if len(s) != 1 || s[0].HTTPS != "origin" || s[0].CertFile != crt {
		t.Fatalf("kayıt: %+v", s)
	}
	if j, _ := os.ReadFile(w.path); strings.Contains(string(j), "PRIVATE") {
		t.Fatal("kayıt dosyasında anahtar var")
	}
	if _, err := w.Remove("guvenli.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kf); err == nil {
		t.Error("anahtar silinmedi")
	}
	if _, err := os.Stat(crt); err == nil {
		t.Error("sertifika silinmedi")
	}
}

func TestHTTPSValidation(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	for _, r := range []Request{
		{Host: "a.example.com", Kind: "proxy", Port: 3000, HTTPS: "self"},
		{Host: "a.example.com", Kind: "proxy", Port: 3000, HTTPS: "certbot", Email: "kötü adres"},
		{Host: "a.example.com", Kind: "proxy", Port: 3000, HTTPS: "certbot", Email: "a@b.com --staging"},
		{Host: "a.example.com", Kind: "proxy", Port: 3000, HTTPS: "origin"},
		{Host: "a.example.com", Kind: "proxy", Port: 3000, HTTPS: "certbot", Tunnel: true},
	} {
		if _, err := w.Preview(r); err == nil {
			t.Errorf("kabul edildi: %+v", r)
		}
	}
	// certbot kurulu değil → önizleme kurulum komutunu gösterir, oluşturma reddedilir
	w.CertbotBin = "certbot-bulunamaz-xyz"
	p, err := w.Preview(Request{Host: "a.example.com", Kind: "proxy", Port: 3000, HTTPS: "certbot", Email: "ben@example.com"})
	if err != nil || !strings.Contains(strings.Join(p.Blocking, " "), CertbotInstall) {
		t.Fatalf("%v %+v", err, p.Blocking)
	}
	if _, err := w.Create(Request{Host: "a.example.com", Kind: "proxy", Port: 3000, HTTPS: "certbot"}); err == nil {
		t.Fatal("certbot yokken oluşturuldu")
	}
}

func TestConflictReplace(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	cf := newFakeCF()
	cf.deps(&w.deps)
	cf.recs = []cloudflare.Record{{ID: "c1", Type: "CNAME", Name: "eski.example.com", Content: "x.cfargotunnel.com", Proxied: true}}
	r := Request{Host: "eski.example.com", Kind: "proxy", Port: 3011, DNS: true}
	p, err := w.Preview(r)
	if err != nil {
		t.Fatal(err)
	}
	if p.DNSMode != "cloudflare" || len(p.Conflict) != 1 || len(p.Blocking) == 0 || !strings.Contains(p.Conflict[0], "CNAME") {
		t.Fatalf("çakışma: %+v", p)
	}
	if !strings.Contains(p.DNS, "A eski.example.com → 203.0.113.10") || !strings.Contains(p.DNS, "AAAA") {
		t.Errorf("DNS metni: %s", p.DNS)
	}
	if _, err := w.Create(r); err == nil {
		t.Fatal("çakışan kayıt varken oluşturuldu")
	}
	if _, err := os.Stat(w.nginxFile(r.Host)); err == nil || len(w.Sites()) != 0 || len(cf.ensured) != 0 {
		t.Fatal("reddedilen istekte değişiklik yapıldı")
	}
	r.ReplaceRecord = true
	p, _ = w.Preview(r)
	if len(p.Blocking) != 0 || !strings.Contains(strings.Join(p.Warnings, " "), "silinip") {
		t.Fatalf("değiştir: %+v", p)
	}
	steps, err := w.Create(r)
	if err != nil {
		t.Fatal(err, steps)
	}
	if strings.Join(cf.ensured, ",") != "A 203.0.113.10 proxied replace,AAAA 2001:db8::10 proxied replace" {
		t.Fatalf("kayıtlar: %v", cf.ensured)
	}
	s := w.Sites()[0]
	if len(s.Records) != 2 || s.DNSMethod != "cloudflare" {
		t.Fatalf("kayıt: %+v", s)
	}
	w.Remove(r.Host)
	if strings.Join(cf.deleted, ",") != "r-A,r-AAAA" {
		t.Fatalf("silinen: %v", cf.deleted)
	}
	// NAT arkasında (genel IP yok): elle ekleme talimatı
	w.PublicIPs = func() ([]string, []string) { return nil, nil }
	p, _ = w.Preview(Request{Host: "nat.example.com", Kind: "proxy", Port: 3011, DNS: true})
	if p.DNSMode != "manual" || !strings.Contains(p.DNS, "NAT") {
		t.Errorf("NAT: %s %s", p.DNSMode, p.DNS)
	}
}

// fakeCertbot PATH'e sahte certbot koyar; argümanları dosyaya yazar, CERTBOT_FAIL varsa başarısız olur.
func fakeCertbot(t *testing.T, bin string) string {
	log := filepath.Join(bin, "certbot.log")
	os.WriteFile(filepath.Join(bin, "certbot"), []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"+
		"if [ -n \"$CERTBOT_FAIL\" ]; then echo 'Saving debug log to /var/log/letsencrypt/letsencrypt.log'; echo 'Certbot failed to authenticate some domains (authenticator: nginx).'; "+
		"echo '  Domain: le.example.com'; echo '  Detail: Timeout during connect (likely firewall problem)'; echo ''; echo 'Ask for help or search for solutions at https://community.letsencrypt.org.'; exit 1; fi\n"+
		"echo 'Successfully deployed certificate'\n"), 0o755)
	return log
}

func TestCertbotStep(t *testing.T) {
	bin := fakeBin(t)
	log := fakeCertbot(t, bin)
	w := newWiz(t)
	cf := newFakeCF()
	cf.deps(&w.deps)
	var url string
	w.deps.AddMonitor = func(n, u string) (string, error) { url = u; return "m1", nil }
	r := Request{Host: "le.example.com", Kind: "proxy", Port: 3012, DNS: true, Uptime: true, HTTPS: "certbot", Email: "ben@example.com"}
	p, err := w.Preview(r)
	if err != nil || len(p.Blocking) != 0 || !strings.Contains(p.DNS, "proxy kapalı") {
		t.Fatalf("%v %+v", err, p)
	}
	steps, err := w.Create(r)
	if err != nil {
		t.Fatal(err, steps)
	}
	args, _ := os.ReadFile(log)
	if !strings.Contains(string(args), "--nginx -d le.example.com --non-interactive --agree-tos --email ben@example.com --redirect") {
		t.Fatalf("certbot argümanları: %s", args)
	}
	// kayıt önce proxy kapalı açıldı, sertifikadan sonra proxy açıldı
	if !strings.Contains(cf.ensured[0], "dnsonly") || !cf.proxied["r-A"] || !cf.proxied["r-AAAA"] {
		t.Fatalf("proxy: %v %v", cf.ensured, cf.proxied)
	}
	s := w.Sites()[0]
	if s.HTTPS != "certbot" || !s.Certbot || url != "https://le.example.com" || s.Records[0].Proxied != true {
		t.Fatalf("kayıt: %+v %s", s, url)
	}
	// kaldırırken sertifika da silinir
	os.Remove(log)
	w.Remove(r.Host)
	if args, _ := os.ReadFile(log); !strings.Contains(string(args), "delete --cert-name le.example.com --non-interactive") {
		t.Fatalf("certbot delete: %s", args)
	}

	// başarısız certbot: site http'de kalır, geri alma yok, anlamlı satırlar gösterilir
	t.Setenv("CERTBOT_FAIL", "1")
	cf2 := newFakeCF()
	cf2.deps(&w.deps)
	r.Email = ""
	os.Remove(log)
	steps, err = w.Create(r)
	if err != nil {
		t.Fatal(err, steps)
	}
	var https Step
	for _, st := range steps {
		if st.Status == "rolledback" {
			t.Fatalf("geri alındı: %+v", steps)
		}
		if st.Name == "HTTPS" {
			https = st
		}
	}
	if https.Status != "failed" || !strings.Contains(https.Detail, "Timeout during connect") || strings.Contains(https.Detail, "Saving debug log") ||
		strings.Contains(https.Detail, "community.letsencrypt") || !strings.Contains(https.Detail, "sudo certbot --nginx -d le.example.com") {
		t.Fatalf("HTTPS adımı: %+v", https)
	}
	if args, _ := os.ReadFile(log); !strings.Contains(string(args), "--register-unsafely-without-email") {
		t.Errorf("e-postasız argüman: %s", args)
	}
	if _, err := os.Stat(w.nginxFile(r.Host)); err != nil {
		t.Fatal("certbot başarısız olunca Nginx dosyası silinmemeli")
	}
	s = w.Sites()[0]
	if s.HTTPS != "none" || s.Pending || url != "http://le.example.com" || !cf2.proxied["r-A"] {
		t.Fatalf("başarısız sonrası: %+v %s %v", s, url, cf2.proxied)
	}
}

func TestJournalRecovery(t *testing.T) {
	fakeBin(t)
	data := t.TempDir()
	w := newWiz(t)
	w.path = filepath.Join(data, "sihirbaz-siteleri.json")
	// oluşturma sırasında kayıt "yarım" ve "çalışıyor" olarak görünür
	var mid []Site
	w.deps.AddMonitor = func(n, u string) (string, error) { mid = w.Sites(); return "m1", nil }
	if _, err := w.Create(Request{Host: "ara.example.com", Kind: "proxy", Port: 3013, Uptime: true}); err != nil {
		t.Fatal(err)
	}
	if len(mid) != 1 || !mid[0].Pending || !mid[0].Running {
		t.Fatalf("ara durum: %+v", mid)
	}
	if s := w.Sites(); s[0].Pending || s[0].Running {
		t.Fatalf("son durum: %+v", s)
	}

	// panel ortada kapanmış: Nginx dosyası yazılmış ama kayıt bitmemiş; bir de hiçbir şey yapılmamış kayıt
	file := w.nginxFile("yarim.example.com")
	os.MkdirAll(w.SitesAvailable, 0o755)
	os.WriteFile(file, []byte("server {}\n"), 0o644)
	os.Symlink(file, filepath.Join(w.SitesEnabled, "yarim.example.com.conf"))
	crt, key := w.certPaths("bos.example.com")
	l := w.load()
	l = append(l, Site{Host: "yarim.example.com", Kind: "proxy", Port: 3014, Nginx: file, Pending: true, DNSPlanned: true},
		Site{Host: "bos.example.com", Kind: "static", Nginx: w.nginxFile("bos.example.com"), CertFile: crt, KeyFile: key, Pending: true})
	if err := w.save(l); err != nil {
		t.Fatal(err)
	}
	// yeniden açılış
	w2 := New(data, w.deps)
	w2.SitesAvailable, w2.SitesEnabled, w2.CertDir = w.SitesAvailable, w.SitesEnabled, w.CertDir
	pending := 0
	for _, s := range w2.Sites() {
		if s.Pending {
			pending++
			if s.Running {
				t.Error("yeniden açılışta çalışıyor görünmemeli")
			}
		}
	}
	if pending != 2 {
		t.Fatalf("yarım kayıtlar: %+v", w2.Sites())
	}
	// aynı adla yeniden oluşturma, temizlenmeden reddedilir
	if _, err := w2.Preview(Request{Host: "bos.example.com", Kind: "proxy", Port: 3015}); err == nil || !strings.Contains(err.Error(), "yarım") {
		t.Fatalf("yarım kayıt varken: %v", err)
	}
	steps, err := w2.Remove("yarim.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("yarım sitenin Nginx dosyası silinmedi")
	}
	if !strings.Contains(stepsDetail(steps), "eklenmiş olabilir") {
		t.Errorf("DNS uyarısı yok: %+v", steps)
	}
	if _, err := w2.Remove("bos.example.com"); err != nil {
		t.Fatal(err)
	}
	if len(w2.Sites()) != 1 {
		t.Fatalf("temizlenmedi: %+v", w2.Sites())
	}
}

func stepsDetail(steps []Step) string {
	var b strings.Builder
	for _, s := range steps {
		b.WriteString(s.Name + ": " + s.Detail + "\n")
	}
	return b.String()
}

func TestDefaultSiteHint(t *testing.T) {
	fakeBin(t)
	w := newWiz(t)
	r := Request{Host: "v.example.com", Kind: "proxy", Port: 3016}
	p, _ := w.Preview(r)
	if !strings.Contains(strings.Join(p.Warnings, " "), "Güvenlik sayfasından") {
		t.Errorf("varsayılan site uyarısı yok: %q", p.Warnings)
	}
	os.WriteFile(filepath.Join(w.SitesEnabled, "000-kokpit-default.conf"), []byte("server {\n listen 80 default_server;\n return 444;\n}\n"), 0o644)
	p, _ = w.Preview(r)
	if strings.Contains(strings.Join(p.Warnings, " "), "Güvenlik sayfasından") {
		t.Errorf("varsayılan site varken uyarı: %q", p.Warnings)
	}
}

func TestPublicIP(t *testing.T) {
	for ip, want := range map[string]bool{"203.0.113.5": false, "8.8.8.8": true, "10.0.0.1": false, "100.64.1.1": false, "172.17.0.1": false,
		"192.168.1.1": false, "2a01:4f8::1": true, "fd00::1": false, "fe80::1": false, "127.0.0.1": false} {
		if got := publicIP(net.ParseIP(ip)); got != want {
			t.Errorf("%s: %v", ip, got)
		}
	}
}

// Panel, DNS kaydı ve izleyici oluşturulduktan sonra ama kimlikleri yazılmadan çöktü:
// kaldırırken niyet günlüğüyle bulunup silinir; başkasının kaydına dokunulmaz.
func TestRemoveAdoptsOrphans(t *testing.T) {
	var deleted []string
	var delMon string
	deps := Deps{
		FindRecords: func(host string) (string, []cloudflare.Record, error) {
			return "z1", []cloudflare.Record{
				{ID: "r-bizim", Type: "A", Content: "203.0.113.7", Comment: wizardComment},
				{ID: "r-elle", Type: "A", Content: "203.0.113.7", Comment: "elle eklendi"},
				{ID: "r-baska", Type: "AAAA", Content: "2001:db8::1", Comment: wizardComment},
			}, nil
		},
		DeleteRecord: func(zone, id string) error { deleted = append(deleted, zone+"/"+id); return nil },
		FindMonitor: func(url string) (string, bool) {
			if url == "http://yetim.example.com" {
				return "m-yetim", true
			}
			return "", false
		},
		DelMonitor: func(id string) error { delMon = id; return nil },
	}
	w := New(t.TempDir(), deps)
	w.SitesAvailable, w.SitesEnabled, w.CertDir = t.TempDir(), t.TempDir(), t.TempDir()
	if err := w.save([]Site{{Host: "yetim.example.com", Kind: "static", Nginx: w.nginxFile("yetim.example.com"), Pending: true, DNSPlanned: true,
		DNSIntent: []DNSRec{{Type: "A", Content: "203.0.113.7"}}, MonitorURL: "http://yetim.example.com"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Remove("yetim.example.com"); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != "z1/r-bizim" {
		t.Fatalf("silinen kayıtlar: %v", deleted)
	}
	if delMon != "m-yetim" {
		t.Fatalf("yetim izleyici silinmedi: %q", delMon)
	}
}
