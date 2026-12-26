package weblog

import (
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ln(ip string, t time.Time, req string, status int, bytes int, ua string) string {
	return fmt.Sprintf(`%s - - [%s] "%s" %d %d "-" "%s"`, ip, t.Format("02/Jan/2006:15:04:05 -0700"), req, status, bytes, ua)
}

func TestParseClassify(t *testing.T) {
	now := time.Now()
	cases := map[string][]string{
		ln("1.2.3.4", now, "GET /.env HTTP/1.1", 404, 10, "Mozilla"):                                {"sensitive"},
		ln("1.2.3.4", now, "GET /index.php?id=1%27%20UNION%20SELECT%201,2-- HTTP/1.1", 200, 1, "x"): {"sqli"},
		ln("1.2.3.4", now, "GET /static/..%2f..%2fetc%2fpasswd HTTP/1.1", 400, 1, "x"):              {"traversal"},
		ln("1.2.3.4", now, "POST /xmlrpc.php HTTP/1.1", 404, 1, "x"):                                {"wordpress"},
		ln("1.2.3.4", now, "GET / HTTP/1.1", 200, 1, "sqlmap/1.7"):                                  {"tool"},
		ln("1.2.3.4", now, "GET /?x=${jndi:ldap://e.com/a} HTTP/1.1", 400, 1, "x"):                  {"rce"},
		ln("1.2.3.4", now, "GET /phpmyadmin/ HTTP/1.1", 404, 1, "x"):                                {"admin"},
		ln("1.2.3.4", now, `\x16\x03\x01\x02\x00\x01\x00`, 400, 1, "-"):                             {"invalid"},
		ln("1.2.3.4", now, "GET /araclar/pdf-birlestir HTTP/2.0", 200, 5000, "Mozilla/5.0"):         nil,
	}
	for l, want := range cases {
		e, ok := ParseLine(l)
		if !ok {
			t.Errorf("çözülemedi: %s", l)
			continue
		}
		if got := Classify(e); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s → %v, beklenen %v", e.Path, got, want)
		}
	}
}

func TestReport(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	var a, b strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintln(&a, ln("45.148.10.5", now.Add(-time.Duration(i)*time.Minute), fmt.Sprintf("GET /yok-%d HTTP/1.1", i), 404, 10, "curl"))
	}
	fmt.Fprintln(&a, ln("45.148.10.5", now.Add(-2*time.Minute), "GET /.env HTTP/1.1", 200, 120, "curl"))
	fmt.Fprintln(&a, ln("185.224.128.9", now.Add(-3*time.Minute), "GET /.git/config HTTP/1.1", 200, 900, "Mozilla"))
	fmt.Fprintln(&a, ln("127.0.0.1", now.Add(-time.Minute), "GET / HTTP/1.1", 200, 10, "Mozilla"))
	fmt.Fprintln(&a, ln("8.8.8.8", now.Add(-48*time.Hour), "GET /.env HTTP/1.1", 404, 10, "eski"))
	os.WriteFile(filepath.Join(dir, "access.log"), []byte(a.String()), 0o644)
	// döndürülmüş gz dosya
	fmt.Fprintln(&b, ln("193.32.162.79", now.Add(-5*time.Hour), "GET /wp-login.php HTTP/1.1", 404, 10, "WPScan v3"))
	f, _ := os.Create(filepath.Join(dir, "access.log.2.gz"))
	gz := gzip.NewWriter(f)
	gz.Write([]byte(b.String()))
	gz.Close()
	f.Close()

	an := NewAnalyzer()
	an.files = func(time.Time) []logFile {
		return []logFile{{filepath.Join(dir, "access.log"), "app.example.com"}, {filepath.Join(dir, "access.log.2.gz"), ""}}
	}
	an.verify = func(f Finding, hosts []string) Finding {
		f.Confirmed = strings.Contains(f.Path, ".env")
		return f
	}
	var found []string
	an.OnFind = func(f Finding) { found = append(found, f.Path) }
	r := an.Report("24h", true)
	if r.Requests != 44 || r.Attacks != 3 || r.AttackIPs != 3 {
		t.Fatalf("sayılar: istek %d saldırı %d ip %d", r.Requests, r.Attacks, r.AttackIPs)
	}
	if r.TopIPs[0].IP != "45.148.10.5" || r.TopIPs[0].Cats["notfound"] != 40 {
		t.Errorf("ilk IP: %+v", r.TopIPs[0])
	}
	if len(r.Findings) != 2 || !r.Findings[0].Confirmed || fmt.Sprint(found) != "[/.env]" {
		t.Errorf("bulgular: %+v %v", r.Findings, found)
	}
	if r.LocalShare < 2 || r.LocalShare > 3 {
		t.Errorf("yerel oran: %v", r.LocalShare)
	}
	// ikinci rapor bildirimi tekrarlamaz
	an.Report("24h", true)
	if len(found) != 1 {
		t.Errorf("bildirim tekrarlandı: %v", found)
	}
}

func TestVerify(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.env" {
			w.Write([]byte("DB_PASSWORD=gizli\nAPP_KEY=x\n"))
			return
		}
		w.Write([]byte("<html>ana sayfa</html>")) // SPA: her yola 200
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	if f := verifyFinding(Finding{Path: "/.env"}, []string{host}); !f.Confirmed {
		t.Errorf(".env doğrulanmadı: %+v", f)
	}
	if f := verifyFinding(Finding{Path: "/.git/config"}, []string{host}); f.Confirmed {
		t.Errorf("SPA yanıtı sızıntı sayıldı: %+v", f)
	}
}

func TestRealIPConfig(t *testing.T) {
	c := RealIPConfig()
	if !strings.Contains(c, "set_real_ip_from 127.0.0.1;") || !strings.Contains(c, "real_ip_header CF-Connecting-IP;") || !strings.Contains(c, "173.245.48.0/20") {
		t.Fatal(c)
	}
}

func TestReportOrdering(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	// access.log (yeni) ve access.log.1 (eski): dosyalar yeniden eskiye okunur
	var cur, old strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintln(&cur, ln("45.148.10.5", now.Add(-time.Duration(300-i)*time.Second), fmt.Sprintf("GET /.env?yeni=%d HTTP/1.1", i), 404, 1, "x"))
		fmt.Fprintln(&old, ln("45.148.10.5", now.Add(-10*time.Hour+time.Duration(i)*time.Second), fmt.Sprintf("GET /.env?eski=%d HTTP/1.1", i), 404, 1, "x"))
	}
	os.WriteFile(filepath.Join(dir, "access.log"), []byte(cur.String()), 0o644)
	os.WriteFile(filepath.Join(dir, "access.log.1"), []byte(old.String()), 0o644)
	an := NewAnalyzer()
	an.files = func(time.Time) []logFile {
		return []logFile{{filepath.Join(dir, "access.log"), ""}, {filepath.Join(dir, "access.log.1"), ""}}
	}
	an.verify = func(f Finding, _ []string) Finding { return f }
	r := an.Report("24h", true)
	ip := r.TopIPs[0]
	if ip.First > ip.Last || now.Unix()-ip.First < 9*3600 || now.Unix()-ip.Last > 60 {
		t.Errorf("ilk/son görülme: first %d last %d (şimdi %d)", ip.First, ip.Last, now.Unix())
	}
	if len(r.Recent) == 0 || !strings.Contains(r.Recent[0].Path, "yeni=299") {
		t.Errorf("son saldırılar en yenileri göstermiyor: %+v", r.Recent[0])
	}
}

func TestVerifySkipsAbsolutePath(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.Write([]byte("DB_PASSWORD=x\n"))
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	f := verifyFinding(Finding{Path: "http://" + host + "/.env"}, []string{"app.example.invalid"})
	if f.Confirmed || hit {
		t.Errorf("mutlak adresli yol doğrulandı: %+v", f)
	}
}

func TestSensitivePaths(t *testing.T) {
	secret := []string{
		"/.env", "/.env.local", "/.env.production", "/.env.bak", "/.env~", "/api/.env", "/laravel/.env.example",
		"/.git", "/.git/", "/.git/config", "/.git/HEAD", "/.git/index", "/app/.git/config", "/.git-credentials",
		"/.svn/entries", "/.svn/wc.db", "/.hg/hgrc", "/.bzr/branch/branch.conf",
		"/.aws/credentials", "/.aws/config", "/.ssh/id_rsa", "/id_rsa", "/home/id_ed25519", "/.docker/config.json",
		"/.DS_Store", "/assets/.DS_Store", "/.htpasswd", "/.htaccess", "/.npmrc", "/.bash_history",
		"/wp-config.php.bak", "/wp-config.php~", "/wp-config.php.save", "/wp-config.bak", "/blog/wp-config.php.old",
		"/config.php.bak", "/includes/configuration.php~", "/index.php.swp",
		"/phpinfo.php", "/info.php", "/server-status", "/server-status?auto",
		"/backup.zip", "/backup.tar.gz", "/backup.sql", "/dump.sql", "/database.sql", "/db.sql.gz", "/site.tar.gz",
		"/www.zip", "/public_html.rar", "/example.com.zip", "/2024-01-15.tar.gz", "/backup-2024.zip", "/data/users.sql",
		"/db.sqlite", "/old.bak", "/server.key", "/config.json", "/config.yml", "/config.yaml", "/appsettings.json",
		"/docker-compose.yml", "/web.config", "/secrets.json", "/credentials.json", "/.vscode/sftp.json",
		"/terraform.tfstate", "/%2e%65nv", "/.well-known/../.env", "/.well-known/acme-challenge/x.bak",
		"http://203.0.113.10/.env",
	}
	benign := []string{
		"/", "/index.html", "/.github/", "/.github/workflows/ci.yml", "/.github/FUNDING.yml",
		"/.well-known/", "/.well-known/acme-challenge/abc123", "/.well-known/security.txt", "/.well-known/assetlinks.json",
		"/.well-known/apple-app-site-association", "/apple-app-site-association", "/robots.txt", "/favicon.ico",
		"/favicon-32x32.png", "/sitemap.xml", "/sitemap_index.xml", "/ads.txt", "/manifest.json",
		"/credentials", "/account/credentials", "/settings/credentials/new", "/docs/environment", "/.environment",
		"/blog/git-tutorial", "/github", "/static/js/config.json", "/assets/config.yml", "/downloads/app-installer.zip",
		"/files/brochure.zip", "/static/app.js.gz", "/wp-config.php", "/api/info", "/cvs", "/backup", "/env",
		"/images/backup-icon.png", "/info", "/api/v1/database/status",
	}
	for _, p := range secret {
		e := Entry{Method: "GET", Path: p}
		if !contains(Classify(e), "sensitive") {
			t.Errorf("hassas sayılmadı: %s", p)
		}
	}
	for _, p := range benign {
		e := Entry{Method: "GET", Path: p}
		if contains(Classify(e), "sensitive") {
			t.Errorf("zararsız yol hassas sayıldı: %s", p)
		}
	}
}

func TestLocalShares(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	write := func(name string, local, remote int, age time.Duration) string {
		var b strings.Builder
		for i := 0; i < local; i++ {
			fmt.Fprintln(&b, ln("127.0.0.1", now, "GET / HTTP/1.1", 200, 1, "x"))
		}
		for i := 0; i < remote; i++ {
			fmt.Fprintln(&b, ln("198.51.100.23", now, "GET / HTTP/1.1", 200, 1, "x"))
		}
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(b.String()), 0o644)
		os.Chtimes(p, now.Add(-age), now.Add(-age))
		return p
	}
	general := write("access.log", 0, 100, time.Minute)         // genel log temiz
	tunnel := write("tunnel.access.log", 90, 10, 2*time.Minute) // tünel arkasındaki site
	direct := write("direct.access.log", 1, 99, 3*time.Minute)  // doğrudan gelen site
	small := write("small.access.log", 5, 0, 4*time.Minute)     // az satır: oran güvenilmez
	old := write("old.access.log", 100, 0, 48*time.Hour)        // örneklemeye girmeyecek kadar eski
	bases := map[string]string{general: "", tunnel: "app.example.com", direct: "www.example.com", small: "s.example.com",
		old: "eski.example.com", filepath.Join(dir, "yok.log"): "yok.example.com"}
	share, sites := localShares(bases, 4, 1000)
	if len(sites) != 1 || sites[0].Site != "app.example.com" || sites[0].Share != 90 || sites[0].Lines != 100 {
		t.Fatalf("etkilenen siteler: %+v", sites)
	}
	// 4 log örneklendi: 0+90+1+5 yerel / 100+100+100+5 satır
	if want := float64(96) / 305 * 100; share < want-0.01 || share > want+0.01 {
		t.Errorf("genel oran %v, beklenen %v", share, want)
	}
	// sınır kaldırılınca eski log da sayılır
	if _, sites := localShares(bases, 10, 1000); len(sites) != 2 || sites[0].Site != "eski.example.com" {
		t.Errorf("tüm loglar: %+v", sites)
	}
}
