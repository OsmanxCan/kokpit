// Package ports sunucuda dinleyen portları listeler ve hangilerinin dışarıdan
// erişilebilir olduğunu firewall (UFW) kurallarıyla karşılaştırarak bulur.
package ports

import (
	"errors"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/firewall"
)

type Item struct {
	Proto    string   `json:"proto"` // tcp | udp
	Port     int      `json:"port"`
	Addrs    []string `json:"addrs"` // dinlenen adresler
	Program  string   `json:"program"`
	PID      int      `json:"pid"`
	Exposure string   `json:"exposure"` // open | limited | protected | local
	Reason   string   `json:"reason"`
	Docker   bool     `json:"docker"`
	Risk     string   `json:"risk,omitempty"` // dışarı açık olmaması gereken bilinen servis
	Since    int64    `json:"since"`          // ilk görülme
}

func (i Item) Key() string { return i.Proto + "/" + strconv.Itoa(i.Port) }

// Dışarıya açık olması genelde risk olan servisler.
var risky = map[int]string{
	3306: "MySQL", 5432: "PostgreSQL", 6379: "Redis", 27017: "MongoDB", 9200: "Elasticsearch", 11211: "Memcached",
	2375: "Docker API (şifresiz)", 2376: "Docker API", 5984: "CouchDB", 8086: "InfluxDB", 9000: "MinIO / Portainer",
	5900: "VNC", 3389: "RDP", 6443: "Kubernetes API", 2379: "etcd", 15672: "RabbitMQ yönetim", 5672: "RabbitMQ",
	9090: "Prometheus", 3000: "geliştirme sunucusu", 8080: "geliştirme / yönetim paneli",
}

var userRe = regexp.MustCompile(`\(\("([^"]+)",pid=(\d+)`)

// ParseSS `ss -H -tulpn` çıktısını okur.
func ParseSS(out string) []Item {
	byKey := map[string]*Item{}
	var order []string
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) < 5 {
			continue
		}
		proto := f[0]
		if proto != "tcp" && proto != "udp" {
			continue
		}
		if proto == "tcp" && f[1] != "LISTEN" {
			continue
		}
		local := f[4]
		i := strings.LastIndexByte(local, ':')
		if i < 0 {
			continue
		}
		host, portS := local[:i], local[i+1:]
		port, err := strconv.Atoi(portS)
		if err != nil || port == 0 {
			continue
		}
		host = strings.Trim(host, "[]")
		if j := strings.IndexByte(host, '%'); j >= 0 {
			host = host[:j]
		}
		it := byKey[proto+"/"+portS]
		if it == nil {
			it = &Item{Proto: proto, Port: port}
			byKey[proto+"/"+portS] = it
			order = append(order, proto+"/"+portS)
		}
		if !contains(it.Addrs, host) {
			it.Addrs = append(it.Addrs, host)
		}
		if m := userRe.FindStringSubmatch(ln); m != nil && it.Program == "" {
			it.Program = m[1]
			it.PID, _ = strconv.Atoi(m[2])
		}
		if it.Program == "docker-proxy" {
			it.Docker = true
		}
	}
	out2 := make([]Item, 0, len(order))
	for _, k := range order {
		out2 = append(out2, *byKey[k])
	}
	sort.Slice(out2, func(a, b int) bool {
		if out2[a].Port != out2[b].Port {
			return out2[a].Port < out2[b].Port
		}
		return out2[a].Proto < out2[b].Proto
	})
	return out2
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func loopback(h string) bool {
	return h == "localhost" || strings.HasPrefix(h, "127.") || h == "::1" || strings.HasPrefix(h, "::ffff:127.")
}

// ---------- UFW eşleştirme ----------

// portSpec UFW kuralının hedef kısmı: "22/tcp", "80,443/tcp", "8000:8100", "OpenSSH"...
type portSpec struct {
	ranges [][2]int
	proto  string // "" = ikisi de
	any    bool   // tüm portlar ("Anywhere")
}

func (p portSpec) match(proto string, port int) bool {
	if p.proto != "" && p.proto != proto {
		return false
	}
	if p.any {
		return true
	}
	for _, r := range p.ranges {
		if port >= r[0] && port <= r[1] {
			return true
		}
	}
	return false
}

var appPorts = map[string]string{
	"OpenSSH": "22/tcp", "Nginx Full": "80,443/tcp", "Nginx HTTP": "80/tcp", "Nginx HTTPS": "443/tcp",
	"Apache": "80/tcp", "Apache Full": "80,443/tcp", "Apache Secure": "443/tcp", "WWW": "80/tcp", "WWW Full": "80,443/tcp",
	"WWW Secure": "443/tcp", "Postfix": "25/tcp", "Dovecot IMAP": "143/tcp", "Dovecot Secure IMAP": "993/tcp",
}

var (
	appMu    sync.Mutex
	appCache = map[string]string{}
)

// appInfo bilinmeyen UFW uygulama profilinin portlarını `ufw app info` ile bulur.
func appInfo(name string) string {
	if p, ok := appPorts[name]; ok {
		return p
	}
	appMu.Lock()
	defer appMu.Unlock()
	if p, ok := appCache[name]; ok {
		return p
	}
	out, _ := exec.Command("ufw", "app", "info", name).CombinedOutput()
	var specs []string
	lines := strings.Split(string(out), "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "Port") {
			for _, x := range lines[i+1:] {
				if x = strings.TrimSpace(x); x != "" {
					specs = append(specs, x)
				}
			}
		}
	}
	p := strings.Join(specs, ";")
	appCache[name] = p
	return p
}

// parseSpec kuralın "To" sütununu port tanımlarına çevirir. Hedef adres ("203.0.113.10 22/tcp")
// ve arayüz ("22/tcp on eth0") ayrıca döner; ikisi de yoksa boştur.
func parseSpec(to string) []portSpec {
	specs, _, _ := parseTo(to)
	return specs
}

func parseTo(to string) (specs []portSpec, dest, iface string) {
	to = strings.TrimSpace(strings.ReplaceAll(to, "(v6)", ""))
	if i := strings.Index(to, " on "); i >= 0 {
		iface = strings.TrimSpace(to[i+4:])
		to = strings.TrimSpace(to[:i])
	}
	if f := strings.Fields(to); len(f) > 0 && isAddr(f[0]) {
		dest = f[0]
		to = strings.TrimSpace(strings.TrimPrefix(to, f[0]))
	}
	if to == "Anywhere" || to == "" {
		return []portSpec{{any: true}}, dest, iface
	}
	if !strings.ContainsAny(to[:1], "0123456789") {
		to = appInfo(to)
		if to == "" {
			return nil, dest, iface
		}
	}
	for _, part := range strings.Split(to, ";") {
		ports, proto, _ := strings.Cut(strings.TrimSpace(part), "/")
		ps := portSpec{proto: proto}
		for _, r := range strings.Split(ports, ",") {
			a, b, isRange := strings.Cut(r, ":")
			x, err1 := strconv.Atoi(a)
			y := x
			var err2 error
			if isRange {
				y, err2 = strconv.Atoi(b)
			}
			if err1 == nil && err2 == nil {
				ps.ranges = append(ps.ranges, [2]int{x, y})
			}
		}
		if len(ps.ranges) > 0 {
			specs = append(specs, ps)
		}
	}
	return specs, dest, iface
}

// covered: from (IP veya CIDR) listedeki bir girdinin tamamen içinde mi? UFW ilk eşleşen
// kuralı uyguladığı için, daha önce gelen geniş bir aralık sonraki dar aralığı gölgeler
// (örn. "10.0.0.0/8 DENY" varken sonraki "10.1.0.0/16 ALLOW" hiç etkili olmaz).
func covered(list []string, from string) bool {
	q, ok := prefixOf(from)
	if !ok {
		return contains(list, from)
	}
	for _, e := range list {
		p, ok := prefixOf(e)
		if ok && p.Addr().Is4() == q.Addr().Is4() && p.Bits() <= q.Bits() && p.Contains(q.Addr()) {
			return true
		}
	}
	return false
}

func prefixOf(s string) (netip.Prefix, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()), true
	}
	return netip.Prefix{}, false
}

// isAddr IP adresi veya CIDR mı ("Anywhere" değil).
func isAddr(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	_, _, err := net.ParseCIDR(s)
	return err == nil
}

// family dinlenen adreslerin hangi IP ailelerinden erişilebildiği.
// "::" ve "*" Linux'ta varsayılan olarak (bindv6only=0) IPv4 bağlantılarını da kabul eder.
func families(addrs []string) (v4, v6 bool) {
	for _, a := range addrs {
		switch {
		case loopback(a):
		case a == "*" || a == "::":
			v4, v6 = true, true
		case strings.HasPrefix(a, "::ffff:"):
			v4 = true
		case strings.Contains(a, ":"):
			v6 = true
		default:
			v4 = true
		}
	}
	return
}

type verdict struct {
	exposure string // open | limited | protected
	reason   string
}

var rank = map[string]int{"protected": 0, "limited": 1, "open": 2}

// evaluate UFW'nin ilk eşleşen kural mantığıyla, "herhangi bir kaynaktan" gelen bir bağlantının
// akıbetini bulur. Kurallar numara sırasıyla değerlendirilir; kaynağı herkes olan ilk eşleşen
// kural sonucu belirler. Ondan önce gelen, belirli bir kaynağa izin veren kurallar erişimi
// "sınırlı" yapar. Kaynağı belirli olan DENY kuralları sadece o kaynağı etkiler.
// Arayüze veya hedef adrese özel DENY kuralları her bağlantıyı kapsamayabileceği için
// (temkinli olarak) sonucu belirlemez.
func evaluate(rules []firewall.Rule, proto string, port int, incoming string) verdict {
	var allowed, denied []string
	for _, r := range rules {
		act, dir, _ := strings.Cut(r.Action, " ")
		if dir != "" && dir != "IN" {
			continue // OUT, FWD
		}
		specs, dest, iface := parseTo(r.To)
		match := false
		for _, sp := range specs {
			if sp.match(proto, port) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		from := strings.TrimSpace(strings.ReplaceAll(r.From, "(v6)", ""))
		anySrc := from == "Anywhere"
		num := ""
		if r.Num > 0 {
			num = " (kural " + strconv.Itoa(r.Num) + ")"
		}
		switch act {
		case "ALLOW", "LIMIT":
			if !anySrc {
				if !covered(denied, from) && !covered(allowed, from) {
					allowed = append(allowed, from)
				}
				continue
			}
			v := verdict{"open", "firewall'da herkese izin verilmiş" + num}
			if act == "LIMIT" {
				v.reason = "firewall'da herkese izin verilmiş (hız sınırlı)" + num
			}
			if iface != "" {
				v.reason += ", " + iface + " arayüzünde"
			}
			return v
		case "DENY", "REJECT":
			if !anySrc {
				if !covered(allowed, from) && !covered(denied, from) {
					denied = append(denied, from)
				}
				continue
			}
			if iface != "" || dest != "" {
				continue
			}
			if len(allowed) > 0 {
				return verdict{"limited", "sadece " + strings.Join(allowed, ", ") + " adresinden; diğerlerini firewall engelliyor" + num}
			}
			return verdict{"protected", "firewall'da engellenmiş" + num}
		}
	}
	if incoming == "allow" {
		return verdict{"open", "firewall gelen bağlantılara varsayılan olarak izin veriyor"}
	}
	if len(allowed) > 0 {
		return verdict{"limited", "sadece " + strings.Join(allowed, ", ") + " adresinden"}
	}
	return verdict{"protected", "firewall engelliyor"}
}

// Classify her port için dışarıdan erişilebilirliği belirler.
func Classify(items []Item, fw firewall.Status) []Item {
	// UFW IPv4 ve IPv6 kurallarını ayrı zincirlerde, kendi sıralarıyla değerlendirir.
	// Hiç IPv6 kuralı yoksa (IPv6 kapalı veya eski çıktı) tek liste iki aile için de kullanılır.
	rules := append([]firewall.Rule{}, fw.Rules...)
	sort.SliceStable(rules, func(a, b int) bool { return rules[a].Num < rules[b].Num })
	var r4, r6 []firewall.Rule
	for _, r := range rules {
		if r.V6 {
			r6 = append(r6, r)
		} else {
			r4 = append(r4, r)
		}
	}
	if len(r6) == 0 {
		r6 = r4
	}
	for i := range items {
		it := &items[i]
		v4, v6 := families(it.Addrs)
		switch {
		case !v4 && !v6:
			it.Exposure, it.Reason = "local", "sadece sunucunun içinden erişilebilir"
		case it.Docker:
			it.Exposure, it.Reason = "open", "Docker portu: Docker kendi kurallarını yazdığı için UFW bunu engelleyemez"
		case !fw.Installed || !fw.Active:
			it.Exposure, it.Reason = "open", "firewall kapalı"
		case fw.Incoming == "allow" && len(rules) == 0:
			it.Exposure, it.Reason = "open", "firewall gelen bağlantılara varsayılan olarak izin veriyor"
		default:
			var a, b verdict
			if v4 {
				a = evaluate(r4, it.Proto, it.Port, fw.Incoming)
			}
			if v6 {
				b = evaluate(r6, it.Proto, it.Port, fw.Incoming)
			}
			switch {
			case !v6:
				it.Exposure, it.Reason = a.exposure, a.reason
			case !v4:
				it.Exposure, it.Reason = b.exposure, b.reason
			case a == b:
				it.Exposure, it.Reason = a.exposure, a.reason
			case rank[b.exposure] > rank[a.exposure]:
				it.Exposure, it.Reason = b.exposure, "IPv6: "+b.reason+"; IPv4: "+a.reason
			default:
				it.Exposure, it.Reason = a.exposure, "IPv4: "+a.reason+"; IPv6: "+b.reason
			}
		}
		if name, ok := risky[it.Port]; ok {
			switch it.Exposure {
			case "open":
				it.Risk = name
			case "protected", "limited":
				it.Reason += "; ama tüm adreslerde dinliyor, sadece 127.0.0.1'de dinlemesi daha güvenli"
			}
		}
	}
	return items
}

// ---------- izleme ----------

type Watcher struct {
	mu       sync.Mutex
	items    []Item
	first    map[string]int64 // dışarı açık portun ilk görülme zamanı
	seen     map[string]int64 // son 24 saatte dışarı açık görülenler
	base     bool
	err      string
	at       int64
	OnNew    func(Item)
	Firewall func() firewall.Status
}

func NewWatcher() *Watcher {
	return &Watcher{first: map[string]int64{}, seen: map[string]int64{}, Firewall: firewall.Get}
}

func run() (string, error) {
	if _, err := exec.LookPath("ss"); err != nil {
		return "", errors.New("ss komutu bulunamadı (iproute2 paketi)")
	}
	out, err := exec.Command("ss", "-H", "-tulpn").Output()
	return string(out), err
}

// Refresh portları yeniden okur; dışarıya yeni açılan port varsa OnNew çağrılır.
func (w *Watcher) Refresh() {
	out, err := run()
	now := time.Now().Unix()
	if err != nil {
		w.mu.Lock()
		w.err, w.at = err.Error(), now
		w.mu.Unlock()
		return
	}
	w.apply(Classify(ParseSS(out), w.Firewall()))
}

func (w *Watcher) apply(items []Item) {
	now := time.Now().Unix()
	var fresh []Item
	w.mu.Lock()
	for i := range items {
		it := &items[i]
		if it.Exposure != "open" {
			continue
		}
		k := it.Key()
		if _, ok := w.first[k]; !ok {
			w.first[k] = now
		}
		it.Since = w.first[k]
		if w.base && now-w.seen[k] > 24*3600 {
			fresh = append(fresh, *it)
		}
		w.seen[k] = now
	}
	w.items, w.err, w.at, w.base = items, "", now, true
	cb := w.OnNew
	w.mu.Unlock()
	if cb != nil {
		for _, it := range fresh {
			cb(it)
		}
	}
}

// Start dakikada bir kontrol eder.
func (w *Watcher) Start() {
	go func() {
		for {
			w.Refresh()
			time.Sleep(time.Minute)
		}
	}()
}

type Snapshot struct {
	Items []Item `json:"items"`
	Error string `json:"error,omitempty"`
	At    int64  `json:"at"`
}

func (w *Watcher) Snapshot() Snapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Snapshot{Items: append([]Item{}, w.items...), Error: w.err, At: w.at}
}
