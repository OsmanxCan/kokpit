package nginx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testEnv sahte bir /etc/nginx ağacı ve sahte nginx/systemctl komutları kurar.
type testEnv struct {
	dir string
	ps  Paths
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	d := t.TempDir()
	e := &testEnv{dir: d}
	e.ps = Paths{
		Prefix:    d,
		Conf:      filepath.Join(d, "nginx.conf"),
		Available: filepath.Join(d, "sites-available"),
		Enabled:   filepath.Join(d, "sites-enabled"),
		IfInet6:   filepath.Join(d, "if_inet6"),
		Nginx:     filepath.Join(d, "bin", "nginx"),
		Systemctl: filepath.Join(d, "bin", "systemctl"),
	}
	for _, sub := range []string{"sites-available", "sites-enabled", "conf.d", "bin"} {
		os.MkdirAll(filepath.Join(d, sub), 0o755)
	}
	e.write("nginx.conf", "events {}\nhttp {\n  include "+d+"/conf.d/*.conf;\n  include "+d+"/sites-enabled/*;\n}\n")
	// nginx -T: "dump" dosyası varsa onu basar; yoksa hata verir (diskten okumaya düşülür).
	// nginx -t: "fail" dosyası varsa hata verir; ayrıca sites-enabled'ı "tested" dosyasına kaydeder.
	e.script("nginx", `#!/bin/sh
D=`+d+`
case "$1" in
  -T) [ -f "$D/dump" ] && cat "$D/dump" && exit 0; echo "nginx: permission denied" >&2; exit 1;;
  -t) ls "$D/sites-enabled" > "$D/tested"; if [ -f "$D/fail" ]; then echo "nginx: [emerg] bozuk ayar"; echo "nginx: configuration file test failed"; exit 1; fi
      echo "nginx: configuration file test is successful"; exit 0;;
esac
exit 2
`)
	e.script("systemctl", "#!/bin/sh\necho \"$@\" >> "+d+"/systemctl.log\n")
	return e
}

func (e *testEnv) write(rel, content string) {
	p := filepath.Join(e.dir, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(content), 0o644)
}

func (e *testEnv) script(name, content string) {
	os.WriteFile(filepath.Join(e.dir, "bin", name), []byte(content), 0o755)
}

func (e *testEnv) site(name, content string) {
	e.write("sites-available/"+name, content)
	os.Symlink(filepath.Join(e.dir, "sites-available", name), filepath.Join(e.dir, "sites-enabled", name))
}

const stockDefault = `server {
	listen 80 default_server;
	listen [::]:80 default_server;
	root /var/www/html;
	server_name _;
	location / { try_files $uri $uri/ =404; }
}
`

func TestTokenizeQuotesAndComments(t *testing.T) {
	tree := parseTree(`http { server { server_name "a.com" b.com; # yorum ; {
	return 444; } }`, "x")
	if len(tree) != 1 || tree[0].name != "http" || len(tree[0].children) != 1 {
		t.Fatalf("%+v", tree)
	}
	s := toServer(tree[0].children[0])
	if len(s.names) != 2 || s.names[0] != "a.com" || !s.reject {
		t.Fatalf("%+v", s)
	}
}

func TestParseListen(t *testing.T) {
	for in, want := range map[string]listenSpec{
		"80":                            {addr: "*", port: 80},
		"443 ssl http2":                 {addr: "*", port: 443, ssl: true},
		"[::]:443 ssl default_server":   {addr: "[::]", port: 443, ssl: true, def: true},
		"0.0.0.0:80 default":            {addr: "*", port: 80, def: true},
		"127.0.0.1:8080":                {addr: "127.0.0.1", port: 8080},
		"203.0.113.5:443 ssl reuseport": {addr: "203.0.113.5", port: 443, ssl: true},
	} {
		got, ok := parseListen(strings.Fields(in))
		if !ok || got != want {
			t.Errorf("%q: %+v", in, got)
		}
	}
	if _, ok := parseListen([]string{"unix:/run/x.sock"}); ok {
		t.Error("unix soket kabul edildi")
	}
}

// Örnek: 443'te sadece bir site var ve default_server yok → o site tanımsız alan adlarına gösterilir.
func TestDefaultCheckFirstInOrder(t *testing.T) {
	e := newEnv(t)
	e.site("default", stockDefault)
	e.site("canos.conf", "server { listen 443 ssl; listen 80; server_name canos.example.com; root /srv/canos; }")
	e.site("blog.conf", "server { listen 443 ssl; server_name blog.example.com; }")
	st := e.ps.DefaultCheck()
	if !st.Nginx || st.Source != "dosyalar" {
		t.Fatalf("%+v", st)
	}
	var got []string
	for _, d := range st.Sites {
		got = append(got, d.Describe())
	}
	want := []string{"80: default (_)", "80 IPv6: default (_)", "443: blog.conf (blog.example.com)"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
	if len(st.Exposed) != 3 || !st.Sites[0].Explicit || st.Sites[2].Explicit {
		t.Fatalf("%+v", st)
	}
}

func TestDefaultCheckFromDump(t *testing.T) {
	e := newEnv(t)
	d := e.dir
	// dump'ta dosyalar farklı sırada olsa da include sırası belirleyicidir
	dump := "nginx: the configuration file " + d + "/nginx.conf syntax is ok\n" +
		"# configuration file " + d + "/nginx.conf:\nhttp {\n include " + d + "/sites-enabled/*;\n}\n\n" +
		"# configuration file " + d + "/sites-enabled/zeta.conf:\nserver { listen 443 ssl; server_name zeta.example.com; }\n\n" +
		"# configuration file " + d + "/sites-enabled/alfa.conf:\nserver { listen 443 ssl; server_name alfa.example.com; }\n" +
		"server { listen 443 ssl; server_name ikinci.example.com; }\n"
	e.write("dump", dump)
	st := e.ps.DefaultCheck()
	if st.Source != "nginx -T" || len(st.Sites) != 1 || filepath.Base(st.Sites[0].File) != "alfa.conf" {
		t.Fatalf("%+v", st)
	}
	// açık default_server sıradan önce gelir
	e.write("dump", strings.Replace(dump, "listen 443 ssl; server_name zeta", "listen 443 ssl default_server; server_name zeta", 1))
	st = e.ps.DefaultCheck()
	if filepath.Base(st.Sites[0].File) != "zeta.conf" || !st.Sites[0].Explicit {
		t.Fatalf("%+v", st.Sites)
	}
}

func TestApplyWithStockDefault(t *testing.T) {
	e := newEnv(t)
	e.site("default", stockDefault)
	e.site("app.conf", "server { listen 80; listen [::]:80; server_name app.example.com; }\nserver { listen 443 ssl; server_name app.example.com; }")
	os.WriteFile(e.ps.IfInet6, []byte("00000000000000000000000000000001 01 80 10 80       lo\n"), 0o644)

	p := e.ps.PlanDefault()
	if !p.CanApply || !p.NeedsConfirm || len(p.Conflicts) != 1 || !p.Conflicts[0].Removable || !p.IPv6 || !p.HTTPS {
		t.Fatalf("plan: %+v", p)
	}
	if !strings.Contains(p.Config, "listen [::]:443 ssl default_server;") || !strings.Contains(p.Config, "ssl_reject_handshake on;") {
		t.Fatalf("config:\n%s", p.Config)
	}
	// stock default server_name _ → hem varsayılan hem catch-all olarak listelenir
	if len(p.Relying) == 0 || filepath.Base(p.Relying[0].File) != "default" {
		t.Fatalf("relying: %+v", p.Relying)
	}
	// onaysız → hiçbir şey değişmez
	if _, err := e.ps.ApplyDefault(false); err == nil {
		t.Fatal("onaysız uygulandı")
	}
	if _, err := os.Lstat(filepath.Join(e.ps.Enabled, DefaultSiteName)); err == nil {
		t.Fatal("onaysız dosya eklendi")
	}
	res, err := e.ps.ApplyDefault(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 3 {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Lstat(filepath.Join(e.ps.Enabled, "default")); err == nil {
		t.Fatal("default bağlantısı kaldırılmadı")
	}
	if _, err := os.Stat(filepath.Join(e.ps.Available, "default")); err != nil {
		t.Fatal("sites-available/default silinmemeliydi")
	}
	if b, _ := os.ReadFile(filepath.Join(e.dir, "systemctl.log")); strings.TrimSpace(string(b)) != "reload nginx" {
		t.Fatalf("systemctl: %q", b)
	}
	st := e.ps.DefaultCheck()
	if !st.Installed || len(st.Exposed) != 0 {
		t.Fatalf("kurulumdan sonra: %+v", st)
	}
	for _, d := range st.Sites {
		if !d.IsKokpit || !d.Explicit {
			t.Fatalf("%+v", d)
		}
	}

	// kaldırma
	if _, err := e.ps.RemoveDefault(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.ps.Available, DefaultSiteName)); err == nil {
		t.Fatal("dosya kaldırılmadı")
	}
}

func TestApplyRollbackOnTestFailure(t *testing.T) {
	e := newEnv(t)
	e.site("default", stockDefault)
	e.write("fail", "1")
	before := listDir(e.ps.Enabled) + "|" + listDir(e.ps.Available)
	if _, err := e.ps.ApplyDefault(true); err == nil || !strings.Contains(err.Error(), "geri alındı") {
		t.Fatalf("hata bekleniyordu: %v", err)
	}
	// nginx -t çalışırken yeni bağlantı vardı, default yoktu
	if b, _ := os.ReadFile(filepath.Join(e.dir, "tested")); !strings.Contains(string(b), DefaultSiteName) || strings.Contains(string(b), "default\n") {
		t.Fatalf("test edilen: %q", b)
	}
	after := listDir(e.ps.Enabled) + "|" + listDir(e.ps.Available)
	if before != after {
		t.Fatalf("geri alınmadı:\n%s\n%s", before, after)
	}
	if target, err := os.Readlink(filepath.Join(e.ps.Enabled, "default")); err != nil || target != filepath.Join(e.ps.Available, "default") {
		t.Fatalf("default bağlantısı geri gelmedi: %v %q", err, target)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "systemctl.log")); err == nil {
		t.Fatal("başarısız doğrulamadan sonra reload yapıldı")
	}
}

func TestApplyRefusesUserDefaultServer(t *testing.T) {
	e := newEnv(t)
	e.site("magaza.conf", "server { listen 80 default_server; server_name magaza.example.com; }")
	p := e.ps.PlanDefault()
	if p.CanApply || len(p.Blocking) != 1 || p.IPv6 || p.HTTPS {
		t.Fatalf("%+v", p)
	}
	if strings.Contains(p.Config, "[::]") || strings.Contains(p.Config, "443") {
		t.Fatalf("IPv6/443 satırları eklenmemeliydi:\n%s", p.Config)
	}
	if _, err := e.ps.ApplyDefault(true); err == nil {
		t.Fatal("kullanıcı sitesi varken uygulandı")
	}
	if listDir(e.ps.Enabled) != "magaza.conf" {
		t.Fatal("dosyalar değişti")
	}
}

func TestRelyingSites(t *testing.T) {
	e := newEnv(t)
	e.site("eski.conf", "server { listen 80; root /srv/eski; }")
	e.site("yeni.conf", "server { listen 80; server_name yeni.example.com; }")
	p := e.ps.PlanDefault()
	if !p.CanApply || p.NeedsConfirm {
		t.Fatalf("%+v", p)
	}
	files := map[string]bool{}
	for _, r := range p.Relying {
		files[filepath.Base(r.File)] = true
	}
	if !files["eski.conf"] || files["yeni.conf"] {
		t.Fatalf("relying: %+v", p.Relying)
	}
}

func TestRemoveRefusesForeignFile(t *testing.T) {
	e := newEnv(t)
	e.site(DefaultSiteName, "server { listen 80; }")
	if _, err := e.ps.RemoveDefault(); err == nil {
		t.Fatal("Kokpit'e ait olmayan dosya silindi")
	}
}

func listDir(d string) string {
	es, _ := os.ReadDir(d)
	var n []string
	for _, e := range es {
		n = append(n, e.Name())
	}
	return strings.Join(n, ",")
}
