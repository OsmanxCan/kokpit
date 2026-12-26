package ports

import (
	"strings"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/firewall"
)

const ssOut = `udp   UNCONN 0      0          127.0.0.53%lo:53        0.0.0.0:*    users:(("systemd-resolve",pid=600,fd=13))
udp   UNCONN 0      0                0.0.0.0:60218     0.0.0.0:*    users:(("docker-proxy",pid=1200,fd=4))
udp   UNCONN 0      0                   [::]:60218        [::]:*    users:(("docker-proxy",pid=1201,fd=4))
tcp   LISTEN 0      4096             0.0.0.0:22        0.0.0.0:*    users:(("sshd",pid=900,fd=3))
tcp   LISTEN 0      4096                [::]:22           [::]:*    users:(("sshd",pid=900,fd=4))
tcp   LISTEN 0      511              0.0.0.0:80        0.0.0.0:*    users:(("nginx",pid=1000,fd=6),("nginx",pid=1001,fd=6))
tcp   LISTEN 0      511            127.0.0.1:3000      0.0.0.0:*    users:(("next-server",pid=1300,fd=20))
tcp   LISTEN 0      244              0.0.0.0:5432      0.0.0.0:*    users:(("postgres",pid=1400,fd=7))
tcp   LISTEN 0      4096           127.0.0.1:3100      0.0.0.0:*    users:(("kokpit",pid=1500,fd=8))
tcp   ESTAB  0      0          203.0.113.10:22   198.51.100.23:5555 users:(("sshd",pid=2000,fd=4))
tcp   LISTEN 0      511              0.0.0.0:8443      0.0.0.0:*    users:(("node",pid=1600,fd=9))
`

func TestClassify(t *testing.T) {
	items := ParseSS(ssOut)
	if len(items) != 8 {
		t.Fatalf("%d port: %+v", len(items), items)
	}
	fw := firewall.Status{Installed: true, Active: true, Incoming: "deny", Rules: []firewall.Rule{
		{To: "22/tcp", Action: "ALLOW IN", From: "Anywhere"},
		{To: "OpenSSH (v6)", Action: "ALLOW IN", From: "Anywhere (v6)"},
		{To: "80,443/tcp", Action: "ALLOW IN", From: "Anywhere"},
		{To: "8000:9000/tcp", Action: "ALLOW IN", From: "198.51.100.23"},
		{To: "Anywhere", Action: "DENY IN", From: "45.148.10.5"},
	}}
	got := map[string]Item{}
	for _, it := range Classify(items, fw) {
		got[it.Key()] = it
	}
	want := map[string]string{"udp/53": "local", "udp/60218": "open", "tcp/22": "open", "tcp/80": "open",
		"tcp/3000": "local", "tcp/5432": "protected", "tcp/3100": "local", "tcp/8443": "limited"}
	for k, w := range want {
		if got[k].Exposure != w {
			t.Errorf("%s: %q (%s), beklenen %q", k, got[k].Exposure, got[k].Reason, w)
		}
	}
	if !got["udp/60218"].Docker || got["tcp/22"].Program != "sshd" || len(got["tcp/22"].Addrs) != 2 {
		t.Errorf("ayrıntılar: %+v %+v", got["udp/60218"], got["tcp/22"])
	}
	// firewall kapalıysa postgres açık ve riskli
	fw.Active = false
	for _, it := range Classify(ParseSS(ssOut), fw) {
		if it.Port == 5432 && (it.Exposure != "open" || it.Risk != "PostgreSQL") {
			t.Errorf("postgres: %+v", it)
		}
	}
}

func TestNewPortAlert(t *testing.T) {
	w := NewWatcher()
	fw := firewall.Status{Installed: true, Active: true, Incoming: "deny", Rules: []firewall.Rule{{To: "22/tcp", Action: "ALLOW IN", From: "Anywhere"}}}
	w.Firewall = func() firewall.Status { return fw }
	var alerts []string
	w.OnNew = func(it Item) { alerts = append(alerts, it.Key()) }
	// Refresh ss çalıştırdığı için iç mantığı doğrudan sına
	w.apply(Classify(ParseSS(ssOut), fw))
	if len(alerts) != 0 {
		t.Fatalf("ilk okumada bildirim: %v", alerts)
	}
	fw.Rules = append(fw.Rules, firewall.Rule{To: "5432", Action: "ALLOW IN", From: "Anywhere"})
	w.apply(Classify(ParseSS(ssOut), fw))
	if len(alerts) != 1 || alerts[0] != "tcp/5432" {
		t.Fatalf("yeni açılan port: %v", alerts)
	}
	w.apply(Classify(ParseSS(ssOut), fw))
	if len(alerts) != 1 {
		t.Fatalf("tekrar bildirildi: %v", alerts)
	}
}

// ufwRules `ufw status numbered` çıktısı biçiminde kurallar (IPv4 önce, sonra (v6)).
func ufwRules(t *testing.T, out string) []firewall.Rule {
	t.Helper()
	r, _ := firewall.ParseNumbered(out, 22)
	if len(r) == 0 {
		t.Fatalf("kural okunamadı:\n%s", out)
	}
	return r
}

const ssOrder = `tcp   LISTEN 0      4096             0.0.0.0:22        0.0.0.0:*    users:(("sshd",pid=900,fd=3))
tcp   LISTEN 0      4096                [::]:22           [::]:*    users:(("sshd",pid=900,fd=4))
tcp   LISTEN 0      511              0.0.0.0:80        0.0.0.0:*    users:(("nginx",pid=1000,fd=6))
tcp   LISTEN 0      511                 [::]:80           [::]:*    users:(("nginx",pid=1000,fd=7))
tcp   LISTEN 0      511              0.0.0.0:443       0.0.0.0:*    users:(("nginx",pid=1000,fd=8))
tcp   LISTEN 0      244              0.0.0.0:5432      0.0.0.0:*    users:(("postgres",pid=1400,fd=7))
tcp   LISTEN 0      511                    *:8080            *:*    users:(("java",pid=1700,fd=9))
tcp   LISTEN 0      511              0.0.0.0:8443      0.0.0.0:*    users:(("node",pid=1600,fd=9))
udp   UNCONN 0      0                0.0.0.0:51820     0.0.0.0:*
tcp   LISTEN 0      511                 [::]:9000         [::]:*    users:(("php-fpm",pid=1800,fd=5))
tcp   LISTEN 0      511              0.0.0.0:6379      0.0.0.0:*    users:(("redis-server",pid=1900,fd=6))
tcp   LISTEN 0      511              0.0.0.0:3001      0.0.0.0:*    users:(("node",pid=2100,fd=6))
`

func TestRuleOrder(t *testing.T) {
	cases := []struct {
		name     string
		incoming string
		rules    string
		want     map[string]string // anahtar → exposure
	}{
		{"DENY ALLOW'dan önce", "deny", `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 5432/tcp                   DENY IN     Anywhere
[ 2] 5432/tcp                   ALLOW IN    Anywhere
[ 3] 22/tcp                     ALLOW IN    Anywhere
[ 4] 5432/tcp (v6)              DENY IN     Anywhere (v6)
[ 5] 5432/tcp (v6)              ALLOW IN    Anywhere (v6)
[ 6] 22/tcp (v6)                ALLOW IN    Anywhere (v6)
`, map[string]string{"tcp/5432": "protected", "tcp/22": "open", "tcp/80": "protected"}},

		{"geniş aralık DENY, içindeki dar aralığı gölgeler", "deny", `[ 1] 5432/tcp                   DENY IN     10.0.0.0/8
[ 2] 5432/tcp                   ALLOW IN    10.1.0.0/16
`, map[string]string{"tcp/5432": "protected"}},

		{"tek IP, daha önce engellenen aralığın içinde", "allow", `[ 1] 6379/tcp                   DENY IN     192.168.0.0/16
[ 2] 6379/tcp                   ALLOW IN    192.168.1.5
[ 3] 6379/tcp                   DENY IN     Anywhere
`, map[string]string{"tcp/6379": "protected"}},

		{"ALLOW DENY'den önce", "deny", `[ 1] 5432/tcp                   ALLOW IN    Anywhere
[ 2] 5432/tcp                   DENY IN     Anywhere
`, map[string]string{"tcp/5432": "open"}},

		{"belirli kaynağa izin, sonra herkese DENY", "deny", `[ 1] 5432/tcp                   ALLOW IN    198.51.100.23
[ 2] 5432/tcp                   DENY IN     Anywhere
[ 3] 5432/tcp                   ALLOW IN    Anywhere
`, map[string]string{"tcp/5432": "limited"}},

		{"belirli kaynağa DENY herkesi etkilemez", "deny", `[ 1] Anywhere                   DENY IN     45.148.10.5                # kokpit: tarama
[ 2] 80,443/tcp                 ALLOW IN    Anywhere
[ 3] 22/tcp                     LIMIT IN    Anywhere
`, map[string]string{"tcp/80": "open", "tcp/443": "open", "tcp/22": "open", "tcp/5432": "protected"}},

		{"port aralığı ve çoklu port", "deny", `[ 1] 8000:8100/tcp              DENY IN     Anywhere
[ 2] 8000:9000/tcp              ALLOW IN    Anywhere
[ 3] 6000,6379,7000/tcp         DENY IN     Anywhere
[ 4] 6379                       ALLOW IN    Anywhere
[ 5] 51000:52000/udp            ALLOW IN    Anywhere
[ 6] 3001/udp                   ALLOW IN    Anywhere
`, map[string]string{"tcp/8080": "protected", "tcp/8443": "open", "tcp/6379": "protected", "udp/51820": "open", "tcp/3001": "protected"}},

		{"protokolsüz kural iki protokolü de kapsar", "deny", `[ 1] 51820                      DENY IN     Anywhere
[ 2] 51820/udp                  ALLOW IN    Anywhere
`, map[string]string{"udp/51820": "protected"}},

		{"OUT ve FWD kuralları gelen trafiği etkilemez", "deny", `[ 1] 5432/tcp                   DENY OUT    Anywhere
[ 2] 5432/tcp                   ALLOW FWD   Anywhere
[ 3] 5432/tcp                   ALLOW IN    Anywhere
[ 4] 6379/tcp                   ALLOW OUT   Anywhere
`, map[string]string{"tcp/5432": "open", "tcp/6379": "protected"}},

		{"IPv4 ve IPv6 ayrı sıralanır", "deny", `[ 1] 80/tcp                     DENY IN     Anywhere
[ 2] 80/tcp                     ALLOW IN    Anywhere
[ 3] 80/tcp (v6)                ALLOW IN    Anywhere (v6)
[ 4] 9000/tcp                   ALLOW IN    Anywhere
[ 5] 9000/tcp (v6)              DENY IN     Anywhere (v6)
[ 6] 8080/tcp                   DENY IN     Anywhere
[ 7] 8080/tcp (v6)              DENY IN     Anywhere (v6)
[ 8] 8080/tcp (v6)              ALLOW IN    Anywhere (v6)
`, // 9000 sadece [::]'da dinliyor ama çift yığınlı soket IPv4'ü de kabul eder: IPv4 kuralı açık
			map[string]string{"tcp/80": "open", "tcp/443": "protected", "tcp/9000": "open", "tcp/8080": "protected"}},

		{"varsayılan izin, DENY ile kapatılan port", "allow", `[ 1] 5432/tcp                   DENY IN     Anywhere
[ 2] 6379/tcp                   ALLOW IN    10.0.0.0/8
`, map[string]string{"tcp/5432": "protected", "tcp/6379": "open", "tcp/80": "open"}},

		{"arayüze özel DENY sonucu belirlemez", "deny", `[ 1] 5432/tcp on eth1           DENY IN     Anywhere
[ 2] 5432/tcp                   ALLOW IN    Anywhere
[ 3] 203.0.113.10 6379/tcp      DENY IN     Anywhere
[ 4] 6379/tcp                   ALLOW IN    Anywhere
[ 5] 3001/tcp on eth0           ALLOW IN    Anywhere
`, map[string]string{"tcp/5432": "open", "tcp/6379": "open", "tcp/3001": "open"}},

		{"REJECT ve uygulama profili", "deny", `[ 1] 22/tcp                     REJECT IN   Anywhere
[ 2] OpenSSH                    ALLOW IN    Anywhere
[ 3] Nginx Full                 ALLOW IN    Anywhere
`, map[string]string{"tcp/22": "protected", "tcp/80": "open", "tcp/443": "open"}},
	}
	for _, c := range cases {
		fw := firewall.Status{Installed: true, Active: true, Incoming: c.incoming, Rules: ufwRules(t, c.rules)}
		got := map[string]Item{}
		for _, it := range Classify(ParseSS(ssOrder), fw) {
			got[it.Key()] = it
		}
		for k, w := range c.want {
			if got[k].Exposure != w {
				t.Errorf("%s: %s → %q (%s), beklenen %q", c.name, k, got[k].Exposure, got[k].Reason, w)
			}
		}
	}
}

func TestRuleOrderReason(t *testing.T) {
	fw := firewall.Status{Installed: true, Active: true, Incoming: "deny", Rules: ufwRules(t, `[ 1] 9000/tcp                   ALLOW IN    Anywhere
[ 2] 9000/tcp (v6)              ALLOW IN    Anywhere (v6)
[ 3] 5432/tcp                   ALLOW IN    198.51.100.23
[ 4] 5432/tcp                   DENY IN     Anywhere
[ 5] 80/tcp                     DENY IN     Anywhere
[ 6] 80/tcp (v6)                ALLOW IN    Anywhere (v6)
`)}
	got := map[string]Item{}
	for _, it := range Classify(ParseSS(ssOrder), fw) {
		got[it.Key()] = it
	}
	if r := got["tcp/5432"].Reason; !strings.Contains(r, "198.51.100.23") || !strings.Contains(r, "kural 4") {
		t.Errorf("5432 gerekçesi: %q", r)
	}
	// 80 IPv4'te engelli ama IPv6'da açık: açık sayılır ve ayrım belirtilir
	if it := got["tcp/80"]; it.Exposure != "open" || !strings.Contains(it.Reason, "IPv6") {
		t.Errorf("80: %+v", it)
	}
	// sadece [::] üzerinde dinleyen php-fpm: v6 kuralıyla açık, risk işaretli
	if it := got["tcp/9000"]; it.Exposure != "open" || it.Risk == "" {
		t.Errorf("9000: %+v", it)
	}
}
