package nginx

// Varsayılan site (default server) tespiti ve Kokpit'in "reddet" varsayılan sitesi.
//
// Nginx bir isteğin Host başlığı hiçbir server_name ile eşleşmezse isteği o
// adres:port için varsayılan olan server bloğuna verir. Varsayılan blok,
// listen satırında default_server olan bloktur; yoksa yükleme sırasında o
// adres:port'u dinleyen ilk bloktur. Yükleme sırası nginx.conf'taki include
// sırasıdır; joker karakterli include'lar (sites-enabled/*, conf.d/*.conf)
// alfabetik sırayla açılır.
//
// Tespit önce `nginx -T` çıktısından yapılır (etkin ayarın tamamını ve dosya
// adlarını verir); nginx -T çalışmazsa dosyalar diskten okunur. İki durumda da
// include'lar nginx.conf'tan başlayarak sırasıyla açılır.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Paths nginx dosyalarının ve komutlarının yerleri (testlerde değiştirilir).
type Paths struct {
	Prefix    string // göreli include'ların kökü (/etc/nginx)
	Conf      string // ana ayar dosyası
	Available string // sites-available
	Enabled   string // sites-enabled
	IfInet6   string // IPv6 adresleri (/proc/net/if_inet6)
	Nginx     string // nginx komutu
	Systemctl string // systemctl komutu
}

var DefaultPaths = Paths{
	Prefix:    "/etc/nginx",
	Conf:      "/etc/nginx/nginx.conf",
	Available: "/etc/nginx/sites-available",
	Enabled:   "/etc/nginx/sites-enabled",
	IfInet6:   "/proc/net/if_inet6",
	Nginx:     "nginx",
	Systemctl: "systemctl",
}

// DefaultSiteName Kokpit'in kurduğu varsayılan site dosyasının adı. "000-" ile başladığı
// için sites-enabled içinde alfabetik olarak da ilk sıradadır.
const DefaultSiteName = "000-kokpit-varsayilan.conf"

const kokpitMarker = "# kokpit:varsayilan-site"

// DefaultSite bir adres:port için varsayılan olarak çalışan server bloğu.
type DefaultSite struct {
	Port        int      `json:"port"`
	Addr        string   `json:"addr"` // "*" (tüm IPv4), "[::]" (tüm IPv6) veya belirli bir IP
	File        string   `json:"file"`
	ServerNames []string `json:"serverNames"`
	Explicit    bool     `json:"explicit"`       // listen satırında default_server var
	Reject      bool     `json:"reject"`         // tanımsız istekleri reddediyor (444 / ssl_reject_handshake)
	IsKokpit    bool     `json:"isKokpitReject"` // Kokpit'in varsayılan sitesi
	idx         int      // servers içindeki sırası
}

// block ayrıştırılmış bir nginx direktifi.
type block struct {
	name     string
	args     []string
	children []*block
	hasBlock bool
	file     string
}

type listenSpec struct {
	addr     string
	port     int
	def, ssl bool
}

type vserver struct {
	file   string
	names  []string
	listen []listenSpec
	reject bool
	kokpit bool
}

// ---------- ayrıştırma ----------

// tokenize yorumları ve tırnakları dikkate alarak nginx ayarını parçalara ayırır.
func tokenize(src string) []string {
	var toks []string
	var cur strings.Builder
	inTok := false
	flush := func() {
		if inTok {
			toks = append(toks, cur.String())
			cur.Reset()
			inTok = false
		}
	}
	rs := []rune(src)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '#' && !inTok:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
		case r == '"' || r == '\'':
			q := r
			inTok = true
			for i++; i < len(rs) && rs[i] != q; i++ {
				if rs[i] == '\\' && i+1 < len(rs) {
					i++
				}
				cur.WriteRune(rs[i])
			}
		case r == '{' || r == '}' || r == ';':
			flush()
			toks = append(toks, string(r))
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			flush()
		default:
			inTok = true
			cur.WriteRune(r)
		}
	}
	flush()
	return toks
}

func parseTree(src, file string) []*block {
	toks := tokenize(src)
	i := 0
	var rec func() []*block
	rec = func() []*block {
		var out []*block
		var stmt []string
		for i < len(toks) {
			t := toks[i]
			i++
			switch t {
			case ";":
				if len(stmt) > 0 {
					out = append(out, &block{name: stmt[0], args: stmt[1:], file: file})
				}
				stmt = nil
			case "{":
				b := &block{file: file, hasBlock: true}
				if len(stmt) > 0 {
					b.name, b.args = stmt[0], stmt[1:]
				}
				stmt = nil
				b.children = rec()
				out = append(out, b)
			case "}":
				return out
			default:
				stmt = append(stmt, t)
			}
		}
		return out
	}
	return rec()
}

// source ayar dosyalarını okuma yöntemi: nginx -T dökümü veya disk.
type source struct {
	read func(p string) (string, bool)
	glob func(pattern string) []string
}

// splitDump nginx -T çıktısını dosya adı → içerik olarak ayırır.
func splitDump(dump string) (map[string]string, string) {
	files := map[string]string{}
	first := ""
	cur := ""
	var b strings.Builder
	save := func() {
		if cur != "" {
			if _, ok := files[cur]; !ok {
				files[cur] = b.String()
			}
		}
		b.Reset()
	}
	for _, line := range strings.SplitAfter(dump, "\n") {
		t := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(t, "# configuration file ") && strings.HasSuffix(t, ":") {
			save()
			cur = strings.TrimSuffix(strings.TrimPrefix(t, "# configuration file "), ":")
			if first == "" {
				first = cur
			}
			continue
		}
		if cur != "" {
			b.WriteString(line)
		}
	}
	save()
	return files, first
}

func dumpSource(files map[string]string) source {
	names := make([]string, 0, len(files))
	for k := range files {
		names = append(names, k)
	}
	sort.Strings(names)
	return source{
		read: func(p string) (string, bool) { s, ok := files[p]; return s, ok },
		glob: func(pattern string) []string {
			if !strings.ContainsAny(pattern, "*?[") {
				if _, ok := files[pattern]; ok {
					return []string{pattern}
				}
				return nil
			}
			var out []string
			for _, n := range names {
				if ok, _ := path.Match(pattern, n); ok {
					out = append(out, n)
				}
			}
			return out
		},
	}
}

func diskSource() source {
	return source{
		read: func(p string) (string, bool) {
			b, err := os.ReadFile(p)
			return string(b), err == nil
		},
		glob: func(pattern string) []string {
			if !strings.ContainsAny(pattern, "*?[") {
				if fi, err := os.Stat(pattern); err == nil && !fi.IsDir() {
					return []string{pattern}
				}
				return nil
			}
			m, _ := filepath.Glob(pattern)
			sort.Strings(m)
			var out []string
			for _, f := range m {
				if fi, err := os.Stat(f); err == nil && !fi.IsDir() {
					out = append(out, f)
				}
			}
			return out
		},
	}
}

// expand include direktiflerini yerinde açar (en fazla 10 seviye).
func (ps Paths) expand(bs []*block, src source, depth int) []*block {
	var out []*block
	for _, b := range bs {
		if b.name == "include" && !b.hasBlock && len(b.args) == 1 {
			if depth > 10 {
				continue
			}
			pat := b.args[0]
			if !filepath.IsAbs(pat) {
				pat = filepath.Join(ps.Prefix, pat)
			}
			for _, f := range src.glob(pat) {
				content, ok := src.read(f)
				if !ok {
					continue
				}
				out = append(out, ps.expand(parseTree(content, f), src, depth+1)...)
			}
			continue
		}
		if b.hasBlock {
			b.children = ps.expand(b.children, src, depth)
		}
		out = append(out, b)
	}
	return out
}

func parseListen(args []string) (listenSpec, bool) {
	l := listenSpec{addr: "*", port: 80}
	if len(args) == 0 {
		return l, true
	}
	a := args[0]
	if strings.HasPrefix(a, "unix:") {
		return l, false
	}
	switch {
	case strings.HasPrefix(a, "["):
		end := strings.Index(a, "]")
		if end < 0 {
			return l, false
		}
		l.addr = a[:end+1]
		if rest := a[end+1:]; strings.HasPrefix(rest, ":") {
			p, err := strconv.Atoi(rest[1:])
			if err != nil {
				return l, false
			}
			l.port = p
		}
	case strings.Contains(a, ":"):
		host, p, _ := strings.Cut(a, ":")
		n, err := strconv.Atoi(p)
		if err != nil {
			return l, false
		}
		l.addr, l.port = host, n
	default:
		if n, err := strconv.Atoi(a); err == nil {
			l.port = n
		} else {
			l.addr = a // sadece adres → 80
		}
	}
	if l.addr == "0.0.0.0" || l.addr == "" {
		l.addr = "*"
	}
	if l.addr == "[::0]" || l.addr == "[0:0:0:0:0:0:0:0]" {
		l.addr = "[::]"
	}
	for _, o := range args[1:] {
		switch o {
		case "quic": // HTTP/3 (UDP) dinleyicisi; TCP varsayılan sitesini etkilemez
			return l, false
		case "default_server", "default":
			l.def = true
		case "ssl":
			l.ssl = true
		}
	}
	return l, true
}

func isRejectStatus(code string) bool {
	return code == "444" || code == "403" || code == "404" || code == "421"
}

func toServer(b *block) vserver {
	v := vserver{file: b.file}
	for _, d := range b.children {
		switch d.name {
		case "listen":
			if l, ok := parseListen(d.args); ok {
				v.listen = append(v.listen, l)
			}
		case "server_name":
			v.names = append(v.names, d.args...)
		case "return":
			if len(d.args) > 0 && isRejectStatus(d.args[0]) {
				v.reject = true
			}
		case "ssl_reject_handshake":
			if len(d.args) > 0 && d.args[0] == "on" {
				v.reject = true
			}
		case "deny":
			if len(d.args) > 0 && d.args[0] == "all" {
				v.reject = true
			}
		}
	}
	if len(v.listen) == 0 {
		v.listen = []listenSpec{{addr: "*", port: 80}}
	}
	v.kokpit = filepath.Base(b.file) == DefaultSiteName
	return v
}

// servers http bloğundaki server'ları yükleme sırasıyla döner.
func (ps Paths) servers() ([]vserver, string, error) {
	var tree []*block
	how := ""
	if out, err := ps.run(ps.Nginx, "-T"); err == nil {
		files, first := splitDump(out)
		if first != "" {
			src := dumpSource(files)
			tree = ps.expand(parseTree(files[first], first), src, 0)
			how = "nginx -T"
		}
	}
	if tree == nil {
		src := diskSource()
		content, ok := src.read(ps.Conf)
		if !ok {
			return nil, "", errors.New("nginx ayarı okunamadı (" + ps.Conf + ")")
		}
		tree = ps.expand(parseTree(content, ps.Conf), src, 0)
		how = "dosyalar"
	}
	var out []vserver
	for _, b := range tree {
		if b.name != "http" {
			continue
		}
		for _, s := range b.children {
			if s.name == "server" && s.hasBlock {
				out = append(out, toServer(s))
			}
		}
	}
	return out, how, nil
}

// defaults her adres:port için varsayılan server'ı bulur.
func defaults(servers []vserver, ports ...int) []DefaultSite {
	want := map[int]bool{}
	for _, p := range ports {
		want[p] = true
	}
	type key struct {
		addr string
		port int
	}
	first := map[key]int{}
	explicit := map[key]int{}
	var order []key
	for i, s := range servers {
		for _, l := range s.listen {
			if len(want) > 0 && !want[l.port] {
				continue
			}
			k := key{l.addr, l.port}
			if _, ok := first[k]; !ok {
				first[k] = i
				order = append(order, k)
			}
			if _, ok := explicit[k]; l.def && !ok {
				explicit[k] = i
			}
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].port != order[j].port {
			return order[i].port < order[j].port
		}
		return order[i].addr < order[j].addr
	})
	var out []DefaultSite
	for _, k := range order {
		i, ex := explicit[k]
		if !ex {
			i = first[k]
		}
		s := servers[i]
		out = append(out, DefaultSite{Port: k.port, Addr: k.addr, File: s.file, ServerNames: cleanNames(s.names),
			Explicit: ex, Reject: s.reject, IsKokpit: s.kokpit, idx: i})
	}
	return out
}

func cleanNames(n []string) []string {
	out := []string{}
	for _, x := range n {
		if x != "" && x != `""` {
			out = append(out, x)
		}
	}
	return out
}

// ---------- durum ----------

// DefaultStatus varsayılan site kontrolünün sonucu.
type DefaultStatus struct {
	Nginx     bool          `json:"nginx"`     // nginx kurulu ve ayar okunabildi
	Source    string        `json:"source"`    // "nginx -T" veya "dosyalar"
	Sites     []DefaultSite `json:"sites"`     // 80 ve 443 için varsayılan bloklar
	Exposed   []DefaultSite `json:"exposed"`   // tanımsız alan adlarına gerçek bir site gösterenler
	Installed bool          `json:"installed"` // Kokpit'in varsayılan sitesi etkin
	Error     string        `json:"error,omitempty"`
}

// DefaultCheck 80 ve 443 için tanımsız alan adlarıyla gelen isteklerin nereye gittiğine bakar.
func DefaultCheck() DefaultStatus { return DefaultPaths.DefaultCheck() }

func (ps Paths) DefaultCheck() DefaultStatus {
	st := DefaultStatus{Sites: []DefaultSite{}, Exposed: []DefaultSite{}}
	if _, err := exec.LookPath(ps.Nginx); err != nil {
		if _, e := os.Stat(ps.Conf); e != nil {
			return st
		}
	}
	servers, how, err := ps.servers()
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Nginx, st.Source = true, how
	st.Sites = defaults(servers, 80, 443)
	for _, d := range st.Sites {
		if !d.Reject {
			st.Exposed = append(st.Exposed, d)
		}
	}
	_, err = os.Lstat(filepath.Join(ps.Enabled, DefaultSiteName))
	st.Installed = err == nil
	return st
}

// Describe "443 (IPv4): canos.conf (canos.example.com)" gibi kısa bir açıklama.
func (d DefaultSite) Describe() string {
	fam := map[string]string{"*": "", "[::]": " IPv6"}[d.Addr]
	if d.Addr != "*" && d.Addr != "[::]" {
		fam = " " + d.Addr
	}
	names := "server_name yok"
	if len(d.ServerNames) > 0 {
		names = strings.Join(d.ServerNames, " ")
	}
	return fmt.Sprintf("%d%s: %s (%s)", d.Port, fam, filepath.Base(d.File), names)
}

// ---------- düzeltme önizlemesi ----------

// Conflict 80/443'te default_server işareti olan başka bir site.
type Conflict struct {
	File        string   `json:"file"`
	Ports       []int    `json:"ports"`
	ServerNames []string `json:"serverNames"`
	Removable   bool     `json:"removable"` // Ubuntu'nun default sitesi: sites-enabled bağlantısı kaldırılabilir
	Reason      string   `json:"reason"`
}

// Relying şimdiye kadar tanımsız alan adlarına (veya IP ile gelen isteklere) yanıt veren site.
type Relying struct {
	File        string   `json:"file"`
	ServerNames []string `json:"serverNames"`
	Ports       []int    `json:"ports"`
	Why         string   `json:"why"`
}

type FixPlan struct {
	Status       DefaultStatus `json:"status"`
	Config       string        `json:"config"`       // yazılacak dosyanın içeriği
	File         string        `json:"file"`         // sites-available içindeki yol
	Link         string        `json:"link"`         // sites-enabled içindeki bağlantı
	IPv6         bool          `json:"ipv6"`         // IPv6 satırları eklenecek mi
	HTTPS        bool          `json:"https"`        // 443 bloğu eklenecek mi
	Changes      []string      `json:"changes"`      // yapılacak değişiklikler
	Conflicts    []Conflict    `json:"conflicts"`    // onayla kaldırılabilecek default_server'lar
	Blocking     []Conflict    `json:"blocking"`     // Kokpit'in dokunmayacağı default_server'lar
	Relying      []Relying     `json:"relying"`      // düzeltmeden etkilenecek siteler
	NeedsConfirm bool          `json:"needsConfirm"` // conflicts varsa onay gerekir
	CanApply     bool          `json:"canApply"`
	Reason       string        `json:"reason,omitempty"` // uygulanamıyorsa neden
	Notes        []string      `json:"notes"`
}

func (ps Paths) hasIPv6(servers []vserver) bool {
	if b, err := os.ReadFile(ps.IfInet6); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		return true
	}
	for _, s := range servers {
		for _, l := range s.listen {
			if strings.HasPrefix(l.addr, "[") {
				return true
			}
		}
	}
	return false
}

// DefaultConfig Kokpit'in varsayılan site dosyasının içeriği.
func DefaultConfig(ipv6, https bool) string {
	var b strings.Builder
	b.WriteString(kokpitMarker + "\n")
	b.WriteString("# Kokpit tarafından oluşturuldu. Sunucuda tanımlı olmayan bir alan adıyla (veya\n")
	b.WriteString("# doğrudan IP adresiyle) gelen istekler başka bir siteye düşmesin diye reddedilir.\n")
	b.WriteString("# Kaldırmak için Kokpit > Güvenlik sayfasını kullan.\n\n")
	b.WriteString("server {\n    listen 80 default_server;\n")
	if ipv6 {
		b.WriteString("    listen [::]:80 default_server;\n")
	}
	b.WriteString("    server_name _;\n    access_log off;\n    return 444;\n}\n")
	if https {
		b.WriteString("\nserver {\n    listen 443 ssl default_server;\n")
		if ipv6 {
			b.WriteString("    listen [::]:443 ssl default_server;\n")
		}
		b.WriteString("    server_name _;\n    access_log off;\n    ssl_reject_handshake on;\n    return 444;\n}\n")
	}
	return b.String()
}

// isStockDefault Ubuntu'nun sites-enabled/default bağlantısı mı?
func (ps Paths) isStockDefault(file string) (link string, ok bool) {
	link = filepath.Join(ps.Enabled, "default")
	if filepath.Clean(file) != link {
		// nginx -T bağlantı hedefini değil include edilen yolu yazar; yine de hedef verilmişse kabul et
		if filepath.Clean(file) != filepath.Join(ps.Available, "default") {
			return "", false
		}
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return link, false
	}
	return link, true
}

// PlanDefault düzeltmenin önizlemesini hazırlar; hiçbir şeyi değiştirmez.
func PlanDefault() FixPlan { return DefaultPaths.PlanDefault() }

func (ps Paths) PlanDefault() FixPlan {
	p := FixPlan{Changes: []string{}, Conflicts: []Conflict{}, Blocking: []Conflict{}, Relying: []Relying{}, Notes: []string{},
		File: filepath.Join(ps.Available, DefaultSiteName), Link: filepath.Join(ps.Enabled, DefaultSiteName)}
	p.Status = ps.DefaultCheck()
	if !p.Status.Nginx {
		p.Reason = "nginx kurulu değil veya ayarı okunamadı"
		if p.Status.Error != "" {
			p.Reason = p.Status.Error
		}
		return p
	}
	if fi, err := os.Stat(ps.Enabled); err != nil || !fi.IsDir() {
		p.Reason = ps.Enabled + " klasörü yok; bu nginx kurulumu sites-enabled kullanmıyor"
		return p
	}
	servers, _, err := ps.servers()
	if err != nil {
		p.Reason = err.Error()
		return p
	}
	p.IPv6 = ps.hasIPv6(servers)
	for _, s := range servers {
		for _, l := range s.listen {
			if l.port == 443 && !s.kokpit {
				p.HTTPS = true
			}
		}
	}
	if p.Status.Installed {
		// zaten kuruluysa 443 bloğunu koru
		if b, err := os.ReadFile(p.File); err == nil && strings.Contains(string(b), "443") {
			p.HTTPS = true
		}
	}
	p.Config = DefaultConfig(p.IPv6, p.HTTPS)

	// başka default_server'lar
	byFile := map[string]*Conflict{}
	var files []string
	for _, s := range servers {
		if s.kokpit {
			continue
		}
		for _, l := range s.listen {
			if !l.def || (l.port != 80 && l.port != 443) {
				continue
			}
			c := byFile[s.file]
			if c == nil {
				c = &Conflict{File: s.file, ServerNames: cleanNames(s.names)}
				byFile[s.file] = c
				files = append(files, s.file)
			}
			if !containsInt(c.Ports, l.port) {
				c.Ports = append(c.Ports, l.port)
			}
		}
	}
	for _, f := range files {
		c := *byFile[f]
		if link, ok := ps.isStockDefault(f); ok {
			c.Removable = true
			c.Reason = "Ubuntu'nun hazır gelen default sitesi. Onaylarsan sadece " + link + " bağlantısı kaldırılır; " +
				filepath.Join(ps.Available, "default") + " dosyası yerinde kalır."
			p.Conflicts = append(p.Conflicts, c)
		} else {
			c.Reason = "Bu dosyada default_server işareti var. Kokpit kullanıcı sitelerini düzenlemez; " +
				"listen satırlarındaki default_server kelimesini kaldırıp nginx'i yeniden yükledikten sonra tekrar dene."
			p.Blocking = append(p.Blocking, c)
		}
	}

	// şimdiye kadar varsayılan olarak çalışan siteler
	rel := map[string]*Relying{}
	var relOrder []string
	addRel := func(s vserver, port int, why string) {
		r := rel[s.file+"|"+why]
		if r == nil {
			r = &Relying{File: s.file, ServerNames: cleanNames(s.names), Why: why}
			rel[s.file+"|"+why] = r
			relOrder = append(relOrder, s.file+"|"+why)
		}
		if !containsInt(r.Ports, port) {
			r.Ports = append(r.Ports, port)
		}
	}
	for _, d := range p.Status.Exposed {
		if d.idx >= 0 && d.idx < len(servers) {
			addRel(servers[d.idx], d.Port, "Şu an tanımsız alan adlarıyla ve doğrudan IP adresiyle gelen istekler bu siteye gidiyor; düzeltmeden sonra bu istekler reddedilecek.")
		}
	}
	for _, s := range servers {
		if s.kokpit || s.reject {
			continue
		}
		names := cleanNames(s.names)
		catchAll := len(names) == 0
		for _, n := range names {
			if n == "_" {
				catchAll = true
			}
		}
		if !catchAll {
			continue
		}
		for _, l := range s.listen {
			if l.port == 80 || l.port == 443 {
				addRel(s, l.port, "server_name tanımlı değil (veya _); bu site sadece varsayılan olduğu için çalışıyordu ve düzeltmeden sonra yanıt vermeyecek.")
			}
		}
	}
	for _, k := range relOrder {
		p.Relying = append(p.Relying, *rel[k])
	}

	// değişiklik listesi
	if p.Status.Installed {
		p.Changes = append(p.Changes, p.File+" güncellenecek")
	} else {
		p.Changes = append(p.Changes, p.File+" oluşturulacak", p.Link+" bağlantısı eklenecek")
	}
	p.Changes = append(p.Changes, "80: tanımsız alan adıyla gelen bağlantılar yanıtsız kapatılacak (return 444)")
	if p.HTTPS {
		p.Changes = append(p.Changes, "443: tanımsız alan adıyla gelen TLS bağlantıları sertifika gösterilmeden reddedilecek (ssl_reject_handshake on)")
	} else {
		p.Notes = append(p.Notes, "Şu an 443'te dinleyen bir site yok; 443 bloğu eklenmedi. HTTPS site ekledikten sonra düzeltmeyi tekrar çalıştır.")
	}
	if !p.IPv6 {
		p.Notes = append(p.Notes, "Sunucuda IPv6 bulunamadı; IPv6 listen satırları eklenmedi.")
	}
	if len(p.Conflicts) > 0 {
		p.Changes = append(p.Changes, filepath.Join(ps.Enabled, "default")+" bağlantısı kaldırılacak (onay gerekiyor)")
	}
	p.Changes = append(p.Changes, "nginx -t ile doğrulanacak; hata olursa her şey geri alınacak, sonra nginx yeniden yüklenecek")
	p.NeedsConfirm = len(p.Conflicts) > 0
	if len(p.Blocking) > 0 {
		p.Reason = "Başka bir sitede default_server işareti var; önce onu kaldırman gerekiyor."
		return p
	}
	p.CanApply = true
	return p
}

func containsInt(l []int, n int) bool {
	for _, x := range l {
		if x == n {
			return true
		}
	}
	return false
}

// ---------- uygulama ----------

// FixResult düzeltmenin sonucu.
type FixResult struct {
	Changed []string `json:"changed"`
	Output  string   `json:"output,omitempty"`
}

func (ps Paths) run(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	done := make(chan struct{})
	var out []byte
	var err error
	go func() { out, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		<-done
		return string(out), errors.New("komut zaman aşımına uğradı")
	}
	return string(out), err
}

// undo geri alma adımları (ters sırada çalışır).
type undo []func()

func (u undo) run() {
	for i := len(u) - 1; i >= 0; i-- {
		u[i]()
	}
}

// ApplyDefault varsayılan siteyi kurar. confirm, Ubuntu'nun default sitesinin bağlantısının
// kaldırılmasına izin verir; onay gerekiyorsa ve verilmemişse hiçbir şey değişmez.
func ApplyDefault(confirm bool) (FixResult, error) { return DefaultPaths.ApplyDefault(confirm) }

func (ps Paths) ApplyDefault(confirm bool) (FixResult, error) {
	res := FixResult{Changed: []string{}}
	p := ps.PlanDefault()
	if !p.CanApply {
		return res, errors.New(p.Reason)
	}
	if p.NeedsConfirm && !confirm {
		return res, errors.New("başka bir varsayılan site var; kaldırılması için onay gerekiyor")
	}
	var u undo

	// 1) sites-available dosyası
	old, oldErr := os.ReadFile(p.File)
	oldMode := os.FileMode(0o644)
	if fi, err := os.Stat(p.File); err == nil {
		oldMode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(ps.Available, 0o755); err != nil {
		return res, err
	}
	if err := writeAtomic(p.File, []byte(p.Config), 0o644); err != nil {
		return res, fmt.Errorf("%s yazılamadı: %v", p.File, err)
	}
	if oldErr == nil {
		u = append(u, func() { writeAtomic(p.File, old, oldMode) })
	} else {
		u = append(u, func() { os.Remove(p.File) })
	}
	res.Changed = append(res.Changed, p.File)

	// 2) sites-enabled bağlantısı
	if target, err := os.Readlink(p.Link); err == nil {
		if target != p.File {
			u.run()
			return FixResult{Changed: []string{}}, fmt.Errorf("%s başka bir yeri gösteriyor (%s); elle kontrol et", p.Link, target)
		}
	} else if _, err := os.Lstat(p.Link); err == nil {
		u.run()
		return FixResult{Changed: []string{}}, fmt.Errorf("%s bir bağlantı değil; elle kontrol et", p.Link)
	} else {
		if err := os.Symlink(p.File, p.Link); err != nil {
			u.run()
			return FixResult{Changed: []string{}}, fmt.Errorf("%s oluşturulamadı: %v", p.Link, err)
		}
		u = append(u, func() { os.Remove(p.Link) })
		res.Changed = append(res.Changed, p.Link)
	}

	// 3) onaylanan Ubuntu default bağlantısı
	if len(p.Conflicts) > 0 {
		link := filepath.Join(ps.Enabled, "default")
		if target, err := os.Readlink(link); err == nil {
			if err := os.Remove(link); err != nil {
				u.run()
				return FixResult{Changed: []string{}}, fmt.Errorf("%s kaldırılamadı: %v", link, err)
			}
			u = append(u, func() { os.Symlink(target, link) })
			res.Changed = append(res.Changed, link+" (kaldırıldı)")
		}
	}

	// 4) doğrula, gerekirse geri al
	if out, err := ps.run(ps.Nginx, "-t"); err != nil {
		u.run()
		return FixResult{Changed: []string{}, Output: out}, fmt.Errorf("nginx ayarı doğrulanamadı, değişiklikler geri alındı: %s", lastLine(out))
	}
	if out, err := ps.run(ps.Systemctl, "reload", "nginx"); err != nil {
		res.Output = out
		return res, fmt.Errorf("ayar geçerli ve yerinde, ancak nginx yeniden yüklenemedi: %s", lastLine(out))
	}
	return res, nil
}

// RemoveDefault Kokpit'in varsayılan sitesini kaldırır. Daha önce kaldırılan Ubuntu default
// bağlantısı geri eklenmez.
func RemoveDefault() (FixResult, error) { return DefaultPaths.RemoveDefault() }

func (ps Paths) RemoveDefault() (FixResult, error) {
	res := FixResult{Changed: []string{}}
	file := filepath.Join(ps.Available, DefaultSiteName)
	link := filepath.Join(ps.Enabled, DefaultSiteName)
	old, fileErr := os.ReadFile(file)
	target, linkErr := os.Readlink(link)
	if fileErr != nil && linkErr != nil {
		return res, errors.New("Kokpit'in varsayılan sitesi kurulu değil")
	}
	if fileErr == nil && !strings.Contains(string(old), kokpitMarker) {
		return res, errors.New(file + " Kokpit tarafından oluşturulmamış; dokunulmadı")
	}
	var u undo
	if linkErr == nil {
		if err := os.Remove(link); err != nil {
			return res, err
		}
		u = append(u, func() { os.Symlink(target, link) })
		res.Changed = append(res.Changed, link)
	}
	if fileErr == nil {
		if err := os.Remove(file); err != nil {
			u.run()
			return FixResult{Changed: []string{}}, err
		}
		u = append(u, func() { writeAtomic(file, old, 0o644) })
		res.Changed = append(res.Changed, file)
	}
	if out, err := ps.run(ps.Nginx, "-t"); err != nil {
		u.run()
		return FixResult{Changed: []string{}, Output: out}, fmt.Errorf("nginx ayarı doğrulanamadı, değişiklik geri alındı: %s", lastLine(out))
	}
	if out, err := ps.run(ps.Systemctl, "reload", "nginx"); err != nil {
		res.Output = out
		return res, fmt.Errorf("nginx yeniden yüklenemedi: %s", lastLine(out))
	}
	return res, nil
}

func writeAtomic(p string, b []byte, mode os.FileMode) error {
	tmp := p + ".kokpit-tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l[len(l)-1])
}
