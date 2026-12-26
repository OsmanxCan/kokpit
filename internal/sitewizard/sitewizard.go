// Package sitewizard yeni bir siteyi tek seferde yayına alır: Nginx site dosyası,
// Cloudflare Tünel yönlendirmesi veya tünelsiz yayın (A/AAAA kaydı, certbot ya da Cloudflare
// Origin sertifikası), DNS kaydı ve uptime izleyicisi. Adımlardan biri
// başarısız olursa o ana kadar yapılanlar geri alınır.
package sitewizard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/cloudflare"
	"github.com/OsmanxCan/kokpit/internal/firewall"
	"github.com/OsmanxCan/kokpit/internal/nginx"
	"github.com/OsmanxCan/kokpit/internal/ports"
	"github.com/OsmanxCan/kokpit/internal/tunnel"
)

type Request struct {
	Host   string `json:"host"`
	Kind   string `json:"kind"` // proxy | static | php
	Port   int    `json:"port"`
	Root   string `json:"root"`
	SPA    bool   `json:"spa"`    // statik: bulunamayan yollar index.html'e gitsin
	BodyMB int    `json:"bodyMb"` // en büyük istek gövdesi (yükleme)
	Tunnel bool   `json:"tunnel"` // tünel kuralı ekle
	DNS    bool   `json:"dns"`    // DNS kaydı oluştur
	Uptime bool   `json:"uptime"` // uptime izleyicisi ekle

	PHPVersion string `json:"phpVersion"` // php: kullanılacak PHP-FPM sürümü (boş = en yenisi)
	Laravel    bool   `json:"laravel"`    // php: Laravel projesi (klasör public ile bitmeli)

	HTTPS   string `json:"https"`   // tünelsiz: none | certbot | origin
	Email   string `json:"email"`   // certbot: isteğe bağlı e-posta
	CertPEM string `json:"certPem"` // origin: sertifika (tarayıcıya geri gönderilmez)
	KeyPEM  string `json:"keyPem"`  // origin: özel anahtar (tarayıcıya geri gönderilmez, loglanmaz)

	ReplaceRecord bool `json:"replaceRecord"` // aynı adda çakışan DNS kaydı varsa silip A kaydı aç
}

// DNSRec Kokpit'in oluşturduğu bir DNS kaydı.
// wizardComment sihirbazın oluşturduğu DNS kayıtlarına yazdığı açıklama.
const wizardComment = "Kokpit sihirbazı"

type DNSRec struct {
	Zone    string `json:"zone"`
	ID      string `json:"id"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

// Site sihirbazla oluşturulmuş bir sitenin kaydı (kaldırırken geri almak için). Oluşturma
// sırasında Pending=true ile adım adım yazılır; panel ortada kapanırsa kayıt yarım kalır ve
// Remove ile temizlenebilir.
type Site struct {
	Host       string   `json:"host"`
	Kind       string   `json:"kind"`
	Port       int      `json:"port,omitempty"`
	Root       string   `json:"root,omitempty"`
	PHPVersion string   `json:"phpVersion,omitempty"`
	Nginx      string   `json:"nginx"` // sites-available dosyası
	Tunnel     bool     `json:"tunnel"`
	DNSZone    string   `json:"dnsZone,omitempty"`   // tünel CNAME kaydı
	DNSRecord  string   `json:"dnsRecord,omitempty"` // tünel CNAME kaydı
	Records    []DNSRec `json:"records,omitempty"`   // tünelsiz sitede açılan A/AAAA kayıtları
	DNSMethod  string   `json:"dnsMethod,omitempty"` // cloudflare | cloudflared | manual | ""
	DNSPlanned bool     `json:"dnsPlanned,omitempty"`
	HTTPS      string   `json:"https,omitempty"` // sonuçtaki durum: none | certbot | origin
	Certbot    bool     `json:"certbot,omitempty"`
	CertFile   string   `json:"certFile,omitempty"`
	KeyFile    string   `json:"keyFile,omitempty"`
	Monitor    string   `json:"monitor,omitempty"`
	// Niyet günlüğü: oluşturma çağrısından ÖNCE yazılır. Panel, kayıt oluşturulduktan
	// sonra ama kimliği kaydedilmeden çökerse, kaldırırken bunlarla bulunup silinir.
	DNSIntent  []DNSRec `json:"dnsIntent,omitempty"`  // Type + Content
	MonitorURL string   `json:"monitorUrl,omitempty"` // eklenecek izleyicinin adresi
	CreatedAt  int64    `json:"createdAt"`
	Pending    bool     `json:"pending,omitempty"` // oluşturma bitmedi
	Running    bool     `json:"running,omitempty"` // şu an oluşturuluyor (kaydedilmez, Sites doldurur)
}

type Step struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | skipped | failed | rolledback | info
	Detail string `json:"detail"`
}

// Deps sihirbazın dış bağımlılıkları (test ve paket bağımlılığı için arayüz).
type Deps struct {
	CFEnabled    func() bool
	EnsureCNAME  func(host, target, comment string) (zone, record string, created bool, err error)
	DeleteRecord func(zone, record string) error
	// FindRecords host'un bölgesini ve aynı isimdeki kayıtları döner (tünelsiz DNS için).
	FindRecords func(host string) (zone string, recs []cloudflare.Record, err error)
	EnsureA     func(host, typ, ip string, proxied bool, comment string, replace bool) (zone, record string, created bool, err error)
	SetProxied  func(zone, record string, proxied bool) error
	AddMonitor  func(name, url string) (string, error)
	DelMonitor  func(id string) error
	// FindMonitor adresi verilen izleyicinin kimliği (yarım kalan kurulumların temizliği için)
	FindMonitor func(url string) (string, bool)
	// Firewall UFW durumunu döner (önizlemede 80/443 herkese açık mı kontrolü için; nil = kontrol yok).
	Firewall func() firewall.Status
}

type Wizard struct {
	mu      sync.Mutex // oluşturma ve kaldırma sırayla
	fmu     sync.Mutex // kayıt dosyası
	running map[string]bool
	path    string
	deps    Deps

	SitesAvailable string
	SitesEnabled   string
	LogDir         string
	PHPRunDir      string // PHP-FPM soketlerinin klasörü
	CertDir        string // Origin sertifikalarının yazılacağı klasör
	CertbotBin     string
	PublicIPs      func() (v4, v6 []string)
}

func New(dataDir string, d Deps) *Wizard {
	return &Wizard{path: filepath.Join(dataDir, "sihirbaz-siteleri.json"), deps: d, running: map[string]bool{},
		SitesAvailable: "/etc/nginx/sites-available", SitesEnabled: nginx.SitesDir, LogDir: "/var/log/nginx",
		PHPRunDir: "/run/php", CertDir: "/etc/ssl/kokpit", CertbotBin: "certbot", PublicIPs: interfaceIPs}
}

func (w *Wizard) load() []Site {
	var l []Site
	if b, err := os.ReadFile(w.path); err == nil {
		json.Unmarshal(b, &l)
	}
	return l
}

func (w *Wizard) save(l []Site) error {
	for i := range l {
		l[i].Running = false
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	tmp := w.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, w.path)
}

// put kaydı ekler veya aynı adlı kaydın yerine yazar.
func (w *Wizard) put(s Site) error {
	w.fmu.Lock()
	defer w.fmu.Unlock()
	l := w.load()
	for i := range l {
		if l[i].Host == s.Host {
			l[i] = s
			return w.save(l)
		}
	}
	return w.save(append(l, s))
}

// drop kaydı siler.
func (w *Wizard) drop(host string) error {
	w.fmu.Lock()
	defer w.fmu.Unlock()
	l := w.load()
	out := l[:0]
	for _, s := range l {
		if s.Host != host {
			out = append(out, s)
		}
	}
	return w.save(out)
}

func (w *Wizard) find(host string) (Site, bool) {
	for _, s := range w.Sites() {
		if s.Host == host {
			return s, true
		}
	}
	return Site{}, false
}

func (w *Wizard) setRunning(host string, on bool) {
	w.fmu.Lock()
	defer w.fmu.Unlock()
	if on {
		w.running[host] = true
	} else {
		delete(w.running, host)
	}
}

func (w *Wizard) Sites() []Site {
	w.fmu.Lock()
	defer w.fmu.Unlock()
	l := w.load()
	if l == nil {
		l = []Site{}
	}
	for i := range l {
		l[i].Running = l[i].Pending && w.running[l[i].Host]
	}
	return l
}

// ---------- doğrulama ve önizleme ----------

// safePath Nginx ayarına yazılacak klasör yolu: boşluk, ; { } " gibi karakterler ayar enjeksiyonuna yol açar.
var safePath = regexp.MustCompile(`^/[A-Za-z0-9._/@+-]*$`)

// forbiddenRoots site klasörü olamayacak sistem konumları (kendileri ve altları).
var forbiddenRoots = []string{"/etc", "/root", "/proc", "/sys", "/dev", "/run", "/boot", "/bin", "/sbin", "/lib", "/lib64",
	"/usr", "/var/lib", "/var/log", "/var/spool", "/var/backups"}

// within p, dir'in kendisi veya altında mı (yol sınırına göre: /etcx, /etc'nin altında sayılmaz).
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// badRoot klasör dışarıya açılırsa sistem veya Kokpit dosyaları okunabilir mi.
func (w *Wizard) badRoot(root string) bool {
	if root == "/" {
		return true
	}
	for _, d := range forbiddenRoots {
		if within(root, d) {
			return true
		}
	}
	// Kokpit'in veri klasörü (oturumlar, token'lar) ne kendisi/altı ne de üst klasörü olabilir
	data := filepath.Clean(filepath.Dir(w.path))
	return within(root, data) || within(data, root)
}

// checkRoot statik ve PHP sitelerinin klasörünü doğrular.
func (w *Wizard) checkRoot(r *Request) error {
	r.Root = filepath.Clean(strings.TrimSpace(r.Root))
	if !safePath.MatchString(r.Root) {
		return errors.New("klasör yolunda boşluk veya özel karakter olmamalı")
	}
	if !filepath.IsAbs(r.Root) || w.badRoot(r.Root) {
		return errors.New("geçerli bir site klasörü gir (örn. /var/www/site/dist); sistem klasörleri yayınlanamaz")
	}
	if fi, err := os.Stat(r.Root); err != nil || !fi.IsDir() {
		return errors.New(r.Root + " bulunamadı veya bir klasör değil")
	}
	// sembolik bağlantıyla sistem klasörüne yönlendirilmiş olmasın
	if real, err := filepath.EvalSymlinks(r.Root); err != nil || w.badRoot(real) {
		return errors.New(r.Root + " bir sistem klasörüne bağlanıyor; yayınlanamaz")
	}
	return nil
}

func (w *Wizard) validate(r *Request) error {
	r.Host = strings.ToLower(strings.TrimSpace(r.Host))
	r.Host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(r.Host, "https://"), "http://"), "/")
	if !tunnel.ValidHost(r.Host) {
		return errors.New("geçerli bir alan adı gir (örn. uygulama.example.com)")
	}
	switch r.Kind {
	case "proxy":
		if r.Port < 1 || r.Port > 65535 {
			return errors.New("port 1 ile 65535 arasında olmalı")
		}
		if r.Port == 80 || r.Port == 443 {
			return errors.New("80 ve 443 Nginx'in kendi portları; uygulamanın dinlediği portu gir")
		}
	case "static":
		if err := w.checkRoot(r); err != nil {
			return err
		}
	case "php":
		if err := w.checkRoot(r); err != nil {
			return err
		}
		r.PHPVersion = strings.TrimSpace(r.PHPVersion)
		if r.PHPVersion != "" && !phpVersionRe.MatchString(r.PHPVersion) {
			return errors.New("geçersiz PHP sürümü")
		}
	default:
		return errors.New("site türü proxy, static veya php olmalı")
	}
	if r.Kind != "php" {
		r.PHPVersion, r.Laravel = "", false
	}
	if r.BodyMB == 0 {
		r.BodyMB = 50
	}
	if r.BodyMB < 1 || r.BodyMB > 10240 {
		return errors.New("en büyük istek boyutu 1 MB ile 10 GB arasında olmalı")
	}
	// HTTPS
	if r.HTTPS == "" {
		r.HTTPS = HTTPSNone
	}
	switch r.HTTPS {
	case HTTPSNone, HTTPSCertbot, HTTPSOrigin:
	default:
		return errors.New("HTTPS seçeneği none, certbot veya origin olmalı")
	}
	if r.Tunnel && r.HTTPS != HTTPSNone {
		return errors.New("tünel kullanılırken HTTPS'i Cloudflare sağlar; HTTPS seçeneğini \"Yok\" bırak")
	}
	r.Email = strings.TrimSpace(r.Email)
	if r.HTTPS != HTTPSCertbot {
		r.Email = ""
	} else if r.Email != "" && !validEmail(r.Email) {
		return errors.New("geçerli bir e-posta adresi gir veya boş bırak")
	}
	if r.HTTPS == HTTPSOrigin {
		if err := validateOrigin(r.Host, r.CertPEM, r.KeyPEM, time.Now()); err != nil {
			return err
		}
	} else {
		r.CertPEM, r.KeyPEM = "", ""
	}
	// çakışmalar
	if _, ok := w.find(r.Host); ok {
		return fmt.Errorf("%s için sihirbazda zaten bir kayıt var (yarım kalmış olabilir); önce Siteler sayfasından kaldır veya temizle", r.Host)
	}
	if sites, err := nginx.SitesIn(w.SitesEnabled); err == nil {
		for _, s := range sites {
			for _, n := range s.Names {
				if strings.EqualFold(n, r.Host) {
					return fmt.Errorf("%s zaten Nginx'te tanımlı (%s)", r.Host, s.File)
				}
			}
		}
	}
	if _, err := os.Stat(w.nginxFile(r.Host)); err == nil {
		return fmt.Errorf("%s zaten var", w.nginxFile(r.Host))
	}
	if r.Tunnel {
		if tunnel.RemoteManaged() {
			return errors.New("cloudflared token ile (Cloudflare panelinden) yönetiliyor; yönlendirmeleri Zero Trust panelinden ekle veya tünel seçeneğini kapat")
		}
		p, ok := tunnel.Available()
		if !ok {
			return errors.New("sunucuda yerel olarak yönetilen bir Cloudflare Tünel bulunamadı (" + p + "); tünel seçeneğini kapat")
		}
		c, err := tunnel.Load(p)
		if err != nil {
			return err
		}
		if c.Has(r.Host) {
			return fmt.Errorf("%s için tünelde zaten bir kural var", r.Host)
		}
	}
	return nil
}

func (w *Wizard) nginxFile(host string) string { return filepath.Join(w.SitesAvailable, host+".conf") }

// nginxBody server bloğunun ortak içeriği (loglar, gizli dosya engeli, türe göre yönlendirme).
func (w *Wizard) nginxBody(b *strings.Builder, r Request) {
	fmt.Fprintf(b, "    access_log %s/%s.access.log;\n", w.LogDir, r.Host)
	fmt.Fprintf(b, "    error_log %s/%s.error.log;\n", w.LogDir, r.Host)
	fmt.Fprintf(b, "    client_max_body_size %dm;\n\n", r.BodyMB)
	b.WriteString("    # .env, .git gibi gizli dosyalar dışarıdan okunamasın (.well-known hariç)\n")
	b.WriteString("    location ~ /\\.(?!well-known/) {\n        deny all;\n        return 404;\n    }\n\n")
	switch r.Kind {
	case "proxy":
		b.WriteString("    location / {\n")
		fmt.Fprintf(b, "        proxy_pass http://127.0.0.1:%d;\n", r.Port)
		b.WriteString("        proxy_http_version 1.1;\n")
		b.WriteString("        proxy_set_header Host $host;\n")
		b.WriteString("        proxy_set_header X-Real-IP $remote_addr;\n")
		b.WriteString("        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n")
		if r.Tunnel {
			// tünel Nginx'e http ile bağlanır ama ziyaretçi Cloudflare'e https ile gelir
			b.WriteString("        proxy_set_header X-Forwarded-Proto https;\n")
		} else {
			b.WriteString("        proxy_set_header X-Forwarded-Proto $scheme;\n")
		}
		b.WriteString("        proxy_set_header Upgrade $http_upgrade;\n")
		b.WriteString("        proxy_set_header Connection \"upgrade\";\n")
		b.WriteString("        proxy_read_timeout 120s;\n")
		b.WriteString("    }\n")
	case "php":
		fmt.Fprintf(b, "    root %s;\n    index index.php index.html index.htm;\n\n", r.Root)
		b.WriteString("    location / {\n        try_files $uri $uri/ /index.php?$query_string;\n    }\n\n")
		b.WriteString("    # yükleme klasörlerinde PHP dosyaları çalıştırılmasın (WordPress sertleştirmesi)\n")
		b.WriteString("    location ~* /(?:uploads|files)/.*\\.php$ {\n        deny all;\n    }\n\n")
		b.WriteString("    location ~ \\.php$ {\n        include snippets/fastcgi-php.conf;\n")
		fmt.Fprintf(b, "        fastcgi_pass unix:%s;\n", w.phpSock(r.PHPVersion))
		if r.Tunnel {
			// tünel Nginx'e http ile bağlanır; PHP uygulaması ziyaretçinin https ile geldiğini bilsin
			b.WriteString("        fastcgi_param HTTPS on;\n")
		}
		b.WriteString("    }\n")
	default:
		fmt.Fprintf(b, "    root %s;\n    index index.html index.htm;\n\n", r.Root)
		b.WriteString("    location / {\n")
		if r.SPA {
			b.WriteString("        try_files $uri $uri/ /index.html;\n")
		} else {
			b.WriteString("        try_files $uri $uri/ =404;\n")
		}
		b.WriteString("    }\n")
	}
}

// NginxConfig site dosyasının içeriği. PHP sitesinde r.PHPVersion dolu olmalı (analyze doldurur).
func (w *Wizard) NginxConfig(r Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Kokpit yeni site sihirbazı ile oluşturuldu (%s).\n", time.Now().Format("2006-01-02"))
	if r.HTTPS == HTTPSOrigin {
		cert, key := w.certPaths(r.Host)
		b.WriteString("server {\n    listen 80;\n    listen [::]:80;\n")
		fmt.Fprintf(&b, "    server_name %s;\n", r.Host)
		b.WriteString("    return 301 https://$host$request_uri;\n}\n\n")
		// nginx 1.24 (Ubuntu 24.04) "http2 on;" yönergesini tanımaz; listen içindeki http2 kullanılır
		b.WriteString("server {\n    listen 443 ssl http2;\n    listen [::]:443 ssl http2;\n")
		fmt.Fprintf(&b, "    server_name %s;\n\n", r.Host)
		b.WriteString("    # Cloudflare Origin sertifikası (Cloudflare SSL/TLS modu: Full (strict))\n")
		fmt.Fprintf(&b, "    ssl_certificate %s;\n    ssl_certificate_key %s;\n", cert, key)
		b.WriteString("    ssl_protocols TLSv1.2 TLSv1.3;\n\n")
	} else {
		b.WriteString("server {\n    listen 80;\n    listen [::]:80;\n")
		fmt.Fprintf(&b, "    server_name %s;\n\n", r.Host)
	}
	w.nginxBody(&b, r)
	b.WriteString("}\n")
	return b.String()
}

type Preview struct {
	Host     string   `json:"host"`
	Nginx    string   `json:"nginx"`
	NginxAt  string   `json:"nginxAt"`
	Tunnel   string   `json:"tunnel"` // eklenecek kural (boş = yok)
	TunnelID string   `json:"tunnelId"`
	DNS      string   `json:"dns"`      // yapılacak DNS işlemi açıklaması
	DNSMode  string   `json:"dnsMode"`  // cloudflare | cloudflared | manual | none
	HTTPS    string   `json:"https"`    // HTTPS adımının açıklaması (boş = yok)
	Scheme   string   `json:"scheme"`   // her şey yolunda giderse sitenin adresi: http | https
	Conflict []string `json:"conflict"` // değiştirilecek/çakışan DNS kayıtları
	Blocking []string `json:"blocking"` // bunlar giderilmeden site oluşturulamaz
	Warnings []string `json:"warnings"`
}

// CloudflaredCert tünel oluştururken alınan hesap sertifikası (DNS yönlendirmesi için gerekir).
func CloudflaredCert() bool {
	for _, p := range []string{"/root/.cloudflared/cert.pem", "/etc/cloudflared/cert.pem"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// dnsMode DNS kaydının nasıl ekleneceği. tunnelUUID boşsa (config.yml'de tünel adı yazıyor ve
// kimlik bulunamadıysa) CNAME hedefi bilinemez; API ile kayıt açılmaz. Tünelsiz sitede A/AAAA
// kaydı ancak Cloudflare token'ı varsa ve sunucunun genel bir IP'si bulunursa API ile açılır.
func (w *Wizard) dnsMode(r Request, tunnelUUID string) string {
	cf := w.deps.CFEnabled != nil && w.deps.CFEnabled()
	switch {
	case !r.DNS:
		return "none"
	case !r.Tunnel:
		if cf && w.deps.EnsureA != nil {
			if v4, v6 := w.ips(); v4 != "" || v6 != "" {
				return "cloudflare"
			}
		}
		return "manual"
	case tunnelUUID != "" && cf:
		return "cloudflare"
	case CloudflaredCert():
		return "cloudflared"
	}
	return "manual"
}

// ips A ve AAAA kayıtları için sunucunun ilk genel IPv4 ve IPv6 adresi.
func (w *Wizard) ips() (v4, v6 string) {
	if w.PublicIPs == nil {
		return "", ""
	}
	a, b := w.PublicIPs()
	if len(a) > 0 {
		v4 = a[0]
	}
	if len(b) > 0 {
		v6 = b[0]
	}
	return
}

func listening(port int) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// tunnelInfo tünel ayarının yolu, adı/kimliği ve CNAME hedefi için UUID'si.
func tunnelInfo() (path, id, uuid string) {
	path, _ = tunnel.Available()
	if c, err := tunnel.Load(path); err == nil {
		id, uuid = c.TunnelID, c.UUID()
	}
	return
}

// cnameTarget tünelin DNS hedefi; kimlik bilinmiyorsa açıklayıcı bir yer tutucu.
func cnameTarget(uuid string) string {
	if uuid == "" {
		return "<tünel-kimliği>.cfargotunnel.com"
	}
	return uuid + ".cfargotunnel.com"
}

// webPortsWarning 80 ve 443 portlarının firewall'da açık olup olmadığına bakar. Sadece belirli
// kaynaklara (örn. Cloudflare aralıkları) açıksa Let's Encrypt'in HTTP doğrulaması zaman aşımına
// uğrar. Origin sertifikasında trafik Cloudflare üzerinden geldiği için sadece tamamen kapalı
// portlar uyarılır.
func (w *Wizard) webPortsWarning(https string) string {
	if w.deps.Firewall == nil {
		return ""
	}
	items := ports.Classify([]ports.Item{
		{Proto: "tcp", Port: 80, Addrs: []string{"0.0.0.0"}},
		{Proto: "tcp", Port: 443, Addrs: []string{"0.0.0.0"}},
	}, w.deps.Firewall())
	var closed []string
	for _, it := range items {
		if https == HTTPSOrigin {
			if it.Exposure == "protected" {
				closed = append(closed, fmt.Sprintf("%d (%s)", it.Port, it.Reason))
			}
		} else if it.Exposure != "open" {
			closed = append(closed, fmt.Sprintf("%d (%s)", it.Port, it.Reason))
		}
	}
	if len(closed) == 0 {
		return ""
	}
	if https == HTTPSOrigin {
		return "Firewall " + strings.Join(closed, ", ") + " portunu kapatıyor; Cloudflare sunucuya bağlanamaz. " +
			"En azından Cloudflare IP aralıklarından 80/tcp ve 443/tcp'ye izin ver."
	}
	return "Firewall'da " + strings.Join(closed, ", ") + " portu herkese açık değil. Ziyaretçiler doğrudan bağlanamaz ve " +
		"certbot'un (Let's Encrypt) HTTP doğrulaması zaman aşımına uğrar. Sertifika almadan önce 80/tcp ve 443/tcp'ye " +
		"herkesten izin ver (örn. sudo ufw allow 'Nginx Full') ya da Cloudflare Origin sertifikası kullan."
}

// plan önizleme ve oluşturmanın ortak hesabı: DNS yöntemi, çakışan kayıtlar, engeller ve uyarılar.
type plan struct {
	dnsMode  string
	v4, v6   string
	existing []cloudflare.Record // aynı isimdeki kayıtlar (Cloudflare'den okunduysa)
	conflict []cloudflare.Record
	blocking []string
	warnings []string
}

func recText(r cloudflare.Record) string {
	p := "proxy kapalı"
	if r.Proxied {
		p = "proxy açık"
	}
	return fmt.Sprintf("%s %s → %s (%s)", r.Type, r.Name, r.Content, p)
}

// analyze doğrulanmış istek için planı çıkarır. PHP sürümü boşsa en yenisini seçer.
// lookup=true ise Cloudflare'deki mevcut kayıtlar okunur.
func (w *Wizard) analyze(r *Request, tunnelUUID string, lookup bool) plan {
	pl := plan{dnsMode: w.dnsMode(*r, tunnelUUID)}
	if r.Kind == "php" {
		vs := w.PHPVersions()
		switch {
		case len(vs) == 0:
			pl.blocking = append(pl.blocking, "Sunucuda çalışan bir PHP-FPM bulunamadı ("+filepath.Join(w.PHPRunDir, "php*-fpm.sock")+
				" yok). Önce kur: "+PHPInstall+" (WordPress için ek olarak: sudo apt install php-mysql php-curl php-gd php-mbstring php-xml php-zip php-intl). Kokpit paket kurmaz.")
			if r.PHPVersion == "" {
				r.PHPVersion = "8.3" // önizlemedeki ayar örneği için
			}
		case r.PHPVersion == "":
			r.PHPVersion = vs[len(vs)-1]
		default:
			found := false
			for _, v := range vs {
				found = found || v == r.PHPVersion
			}
			if !found {
				pl.blocking = append(pl.blocking, fmt.Sprintf("PHP %s-FPM bulunamadı; kurulu sürümler: %s", r.PHPVersion, strings.Join(vs, ", ")))
			}
		}
		if r.Laravel && !strings.HasSuffix(r.Root, "/public") {
			pl.warnings = append(pl.warnings, "Laravel projesinde site klasörü projenin public klasörü olmalı (örn. /var/www/proje/public). "+
				"Aksi halde .env ve kaynak kodu dışarıdan okunabilir hale gelebilir.")
		}
	}
	if r.HTTPS == HTTPSCertbot && !w.certbotInstalled() {
		pl.blocking = append(pl.blocking, "certbot kurulu değil. Önce kur: "+CertbotInstall+". Kokpit paket kurmaz.")
	}
	if pl.dnsMode == "cloudflare" && !r.Tunnel {
		pl.v4, pl.v6 = w.ips()
		if lookup && w.deps.FindRecords != nil {
			_, recs, err := w.deps.FindRecords(r.Host)
			if err != nil {
				pl.warnings = append(pl.warnings, "Cloudflare'deki DNS kayıtları kontrol edilemedi: "+err.Error())
			} else {
				pl.existing = recs
				seen := map[string]bool{}
				for _, want := range [][2]string{{"A", pl.v4}, {"AAAA", pl.v6}} {
					if want[1] == "" {
						continue
					}
					for _, c := range cloudflare.ConflictsA(recs, want[0], want[1]) {
						if !seen[c.ID] {
							seen[c.ID] = true
							pl.conflict = append(pl.conflict, c)
						}
					}
				}
			}
		}
		if len(pl.conflict) > 0 {
			var l []string
			for _, c := range pl.conflict {
				l = append(l, recText(c))
			}
			if r.ReplaceRecord {
				pl.warnings = append(pl.warnings, "Mevcut kayıt silinip yerine bu sunucuya giden kayıt açılacak: "+strings.Join(l, "; ")+
					". Silinen kayıt site kaldırılınca geri getirilmez.")
			} else {
				pl.blocking = append(pl.blocking, "Cloudflare'de aynı adda başka bir kayıt var: "+strings.Join(l, "; ")+
					". Değiştirmek için \"mevcut kaydı değiştir\" seçeneğini işaretle veya kaydı Cloudflare panelinden kendin düzenle.")
			}
		}
		for _, e := range pl.existing {
			if (e.Type == "A" && sameIP(e.Content, pl.v4)) || (e.Type == "AAAA" && sameIP(e.Content, pl.v6)) {
				switch {
				case r.HTTPS == HTTPSCertbot && e.Proxied:
					pl.warnings = append(pl.warnings, recText(e)+" zaten var ve Cloudflare proxy'si açık. Kokpit bu kayda dokunmaz; Cloudflare'de "+
						"\"Always Use HTTPS\" açıksa veya SSL modu Full (strict) ise Let's Encrypt doğrulaması başarısız olabilir. Gerekirse sertifika alınana kadar proxy'yi kapat.")
				case r.HTTPS == HTTPSOrigin && !e.Proxied:
					pl.warnings = append(pl.warnings, recText(e)+" zaten var ama proxy kapalı. Origin sertifikası tarayıcılarda geçerli değildir; Cloudflare'de bu kaydın proxy'sini aç.")
				}
			}
		}
	}
	return pl
}

func sameIP(a, b string) bool {
	x, y := net.ParseIP(a), net.ParseIP(b)
	return x != nil && y != nil && x.Equal(y)
}

// Preview yapılacakları gösterir; hiçbir şey değiştirmez.
func (w *Wizard) Preview(r Request) (Preview, error) {
	if err := w.validate(&r); err != nil {
		return Preview{}, err
	}
	var path, id, uuid string
	if r.Tunnel {
		path, id, uuid = tunnelInfo()
	}
	pl := w.analyze(&r, uuid, true)
	p := Preview{Host: r.Host, Nginx: w.NginxConfig(r), NginxAt: w.nginxFile(r.Host), TunnelID: id, DNSMode: pl.dnsMode,
		Scheme: "http", Conflict: []string{}, Blocking: pl.blocking, Warnings: []string{}}
	if p.Blocking == nil {
		p.Blocking = []string{}
	}
	for _, c := range pl.conflict {
		p.Conflict = append(p.Conflict, recText(c))
	}
	if r.Tunnel || r.HTTPS != HTTPSNone {
		p.Scheme = "https"
	}
	if r.Kind == "proxy" && !listening(r.Port) {
		p.Warnings = append(p.Warnings, fmt.Sprintf("Şu an 127.0.0.1:%d portunda çalışan bir uygulama yok. Site, uygulama başlatılınca açılır.", r.Port))
	}
	if r.Tunnel {
		p.Tunnel = fmt.Sprintf("%s içine:\n  - hostname: %s\n    service: http://localhost:80", path, r.Host)
		p.Warnings = append(p.Warnings, "Tünel yeniden başlatılacak; tüneldeki tüm sitelerde birkaç saniyelik kesinti olur.")
		if uuid == "" && r.DNS {
			p.Warnings = append(p.Warnings, "Tünel kimliği (UUID) config.yml'den okunamadı; DNS kaydı Cloudflare API ile eklenemez.")
		}
	} else {
		switch r.HTTPS {
		case HTTPSNone:
			p.Warnings = append(p.Warnings, fmt.Sprintf("HTTPS yok: sihirbaz sadece 80 portunu (http) ayarlar. Sertifikayı sonra certbot ile "+
				"(sudo certbot --nginx -d %s) veya Cloudflare Origin sertifikasıyla eklemen gerekir; bunu sihirbazdaki HTTPS seçeneğiyle de yapabilirsin. "+
				"Sertifika olmadan https://%s ile gelen istekler sunucudaki başka bir HTTPS sitesine düşebilir.", r.Host, r.Host))
		case HTTPSCertbot:
			p.HTTPS = "certbot --nginx -d " + r.Host + " ile Let's Encrypt sertifikası alınır; http istekleri https'e yönlendirilir. " +
				"certbot başarısız olursa site http ile çalışmaya devam eder ve hata gösterilir."
			if pl.dnsMode == "cloudflare" {
				p.HTTPS += " Kokpit'in açtığı DNS kaydı sertifika alınana kadar proxy kapalı kalır (bu sürede sunucunun IP'si görünür), sonra proxy açılır."
			} else if r.DNS || pl.dnsMode == "none" {
				p.Warnings = append(p.Warnings, "certbot çalışmadan önce "+r.Host+" adının bu sunucuya yönlenmiş olması gerekir. DNS kaydını elle ekleyeceksen "+
					"certbot büyük ihtimalle başarısız olur; kaydı ekledikten sonra sudo certbot --nginx -d "+r.Host+" ile tekrar dene.")
			}
		case HTTPSOrigin:
			cert, key := w.certPaths(r.Host)
			p.HTTPS = fmt.Sprintf("Origin sertifikası %s, anahtar %s dosyasına yazılır (sadece root okuyabilir). Nginx 443'te bu sertifikayla açılır, "+
				"80'den gelenler https'e yönlendirilir. Cloudflare'de SSL/TLS modunu Full (strict) yap; DNS kaydının proxy'si açık olmalı "+
				"(Origin sertifikası sadece Cloudflare tarafından tanınır).", cert, key)
		}
		if fw := w.webPortsWarning(r.HTTPS); fw != "" {
			p.Warnings = append(p.Warnings, fw)
		}
	}
	if !w.defaultSiteInstalled() {
		p.Warnings = append(p.Warnings, "Nginx'te tanımsız alan adlarını reddeden bir varsayılan site yok. Sunucuya başka bir adla gelen istekler "+
			"bu siteye veya başka bir siteye düşebilir. Güvenlik sayfasından tek tıkla ekleyebilirsin.")
	}
	p.Warnings = append(p.Warnings, pl.warnings...)
	target := cnameTarget(uuid)
	switch p.DNSMode {
	case "cloudflare":
		if r.Tunnel {
			p.DNS = fmt.Sprintf("Cloudflare API ile %s → %s CNAME kaydı (proxy açık)", r.Host, target)
		} else {
			var l []string
			if pl.v4 != "" {
				l = append(l, "A "+r.Host+" → "+pl.v4)
			}
			if pl.v6 != "" {
				l = append(l, "AAAA "+r.Host+" → "+pl.v6)
			}
			p.DNS = "Cloudflare API ile " + strings.Join(l, " ve ") + " kaydı (proxy açık)"
			if r.HTTPS == HTTPSCertbot {
				p.DNS = "Cloudflare API ile " + strings.Join(l, " ve ") + " kaydı (sertifika alınana kadar proxy kapalı, sonra açık)"
			}
		}
	case "cloudflared":
		p.DNS = fmt.Sprintf("cloudflared tunnel route dns ile %s kaydı", r.Host)
	case "manual":
		if r.Tunnel {
			p.DNS = fmt.Sprintf("DNS otomatik eklenemiyor (Cloudflare token, tünel kimliği veya cloudflared sertifikası yok). Cloudflare panelinde şu kaydı ekle: CNAME %s → %s (proxy açık)", r.Host, target)
		} else {
			p.DNS = w.manualADetail(r.Host)
		}
	}
	return p, nil
}

// manualADetail tünelsiz sitede elle eklenecek DNS kaydının açıklaması.
func (w *Wizard) manualADetail(host string) string {
	v4, v6 := w.ips()
	ip := "sunucunun IP adresi"
	switch {
	case v4 != "" && v6 != "":
		ip = v4 + " (AAAA kaydı için " + v6 + ")"
	case v4 != "":
		ip = v4
	case v6 != "":
		ip = v6 + " (AAAA kaydı)"
	}
	why := "Cloudflare token'ı yok"
	if w.deps.CFEnabled != nil && w.deps.CFEnabled() && v4 == "" && v6 == "" {
		why = "sunucunun ağ arayüzlerinde genel bir IP bulunamadı (sunucu NAT arkasında olabilir; dışarıdan görünen IP'yi barındırma sağlayıcının panelinden öğren)"
	}
	return fmt.Sprintf("DNS otomatik eklenmez (%s). DNS sağlayıcında A kaydı ekle: %s → %s (IPv6 varsa ayrıca AAAA kaydı). "+
		"Aynı adda bir CNAME kaydı varsa (örn. eski bir tünel kaydı) önce onu sil; aynı adda CNAME ile A kaydı birlikte olamaz.", why, host, ip)
}

// ---------- oluşturma ----------

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return l[len(l)-1]
}

// Create siteyi oluşturur. Her adımın sonucunu döner; zorunlu bir adım (sertifika dosyaları,
// Nginx, tünel) başarısız olursa önceki adımlar geri alınır. DNS, certbot ve uptime adımları
// başarısız olursa site kurulu kalır ve ne yapılacağı adımda yazar.
func (w *Wizard) Create(r Request) ([]Step, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.validate(&r); err != nil {
		return nil, err
	}
	tunnelPath, tunnelID, tunnelUUID := "", "", ""
	if r.Tunnel {
		var c *tunnel.Config
		var err error
		tunnelPath, _ = tunnel.Available()
		if c, err = tunnel.Load(tunnelPath); err != nil {
			return nil, err
		}
		tunnelID, tunnelUUID = c.TunnelID, c.UUID()
	}
	pl := w.analyze(&r, tunnelUUID, true)
	if len(pl.blocking) > 0 {
		return nil, errors.New(strings.Join(pl.blocking, " "))
	}
	w.setRunning(r.Host, true)
	defer w.setRunning(r.Host, false)

	file := w.nginxFile(r.Host)
	link := filepath.Join(w.SitesEnabled, r.Host+".conf")
	// Yarım kayıt: ilk değişiklikten önce yazılır; panel ortada kapanırsa temizlenebilsin.
	site := Site{Host: r.Host, Kind: r.Kind, Port: r.Port, Root: r.Root, PHPVersion: r.PHPVersion, Nginx: file, Tunnel: r.Tunnel,
		DNSPlanned: pl.dnsMode == "cloudflare" && !r.Tunnel, CreatedAt: time.Now().Unix(), Pending: true}
	if !r.Tunnel {
		site.HTTPS = HTTPSNone // tünelde HTTPS'i Cloudflare sağlar
	}
	if r.HTTPS == HTTPSOrigin {
		site.CertFile, site.KeyFile = w.certPaths(r.Host)
	}
	if err := w.put(site); err != nil {
		return nil, fmt.Errorf("sihirbaz kaydı yazılamadı: %v", err)
	}
	journal := func() { w.put(site) }

	var steps []Step
	var undo []func() (string, bool)
	fail := func(name string, err error) ([]Step, error) {
		steps = append(steps, Step{Name: name, Status: "failed", Detail: err.Error()})
		clean := true
		for i := len(undo) - 1; i >= 0; i-- {
			msg, ok := undo[i]()
			clean = clean && ok
			if msg != "" {
				steps = append(steps, Step{Name: "geri alındı", Status: "rolledback", Detail: msg})
			}
		}
		if clean {
			w.drop(r.Host)
		} else {
			steps = append(steps, Step{Name: "Kayıt", Status: "info", Detail: "Her şey geri alınamadı; site Siteler sayfasında yarım kalmış olarak görünür, oradan temizleyebilirsin."})
		}
		return steps, fmt.Errorf("%s: %v", name, err)
	}

	// 1) Origin sertifikası
	if r.HTTPS == HTTPSOrigin {
		if err := w.writeCert(r.Host, r.CertPEM, r.KeyPEM); err != nil {
			return fail("Sertifika", fmt.Errorf("dosyalar yazılamadı: %v", err))
		}
		undo = append(undo, func() (string, bool) {
			e1, e2 := w.removeCertFile(site.CertFile), w.removeCertFile(site.KeyFile)
			if e1 != nil || e2 != nil {
				return "sertifika dosyaları silinemedi; " + w.CertDir + " klasörünü kontrol et", false
			}
			return "sertifika dosyaları silindi", true
		})
		steps = append(steps, Step{Name: "Sertifika", Status: "ok", Detail: site.CertFile + " ve " + site.KeyFile + " yazıldı (anahtarı sadece root okuyabilir)"})
	}

	// 2) Nginx
	os.MkdirAll(w.SitesAvailable, 0o755)
	if err := os.WriteFile(file, []byte(w.NginxConfig(r)), 0o644); err != nil {
		return fail("Nginx", err)
	}
	if err := os.Symlink(file, link); err != nil {
		os.Remove(file)
		return fail("Nginx", err)
	}
	undo = append(undo, func() (string, bool) {
		os.Remove(link)
		os.Remove(file)
		run("systemctl", "reload", "nginx")
		return "Nginx site dosyası silindi", true
	})
	if out, err := run("nginx", "-t"); err != nil {
		return fail("Nginx", fmt.Errorf("ayar doğrulanamadı: %s", lastLine(out)))
	}
	if out, err := run("systemctl", "reload", "nginx"); err != nil {
		return fail("Nginx", fmt.Errorf("yeniden yüklenemedi: %s", lastLine(out)))
	}
	steps = append(steps, Step{Name: "Nginx", Status: "ok", Detail: file + " oluşturuldu, Nginx yeniden yüklendi"})

	// 3) Tünel
	if r.Tunnel {
		c, err := tunnel.Load(tunnelPath)
		if err != nil {
			return fail("Tünel", err)
		}
		content, err := c.WithRule(r.Host, "http://localhost:80")
		if err != nil {
			return fail("Tünel", err)
		}
		if err := tunnel.Apply(tunnelPath, content); err != nil {
			return fail("Tünel", err)
		}
		undo = append(undo, func() (string, bool) {
			if c2, err := tunnel.Load(tunnelPath); err == nil {
				if back, err := c2.WithoutRule(r.Host); err == nil && tunnel.Apply(tunnelPath, back) == nil {
					return "tünel kuralı kaldırıldı", true
				}
			}
			return "tünel kuralı kaldırılamadı; " + tunnelPath + " dosyasını kontrol et", false
		})
		steps = append(steps, Step{Name: "Tünel", Status: "ok", Detail: "kural eklendi, cloudflared yeniden başlatıldı"})
	} else {
		steps = append(steps, Step{Name: "Tünel", Status: "skipped", Detail: "tünel kullanılmıyor"})
	}

	// 4) DNS (başarısız olursa site yine kurulu kalır; elle eklenebilir)
	target := cnameTarget(tunnelUUID)
	dnsFailed := false
	switch {
	case pl.dnsMode == "cloudflare" && r.Tunnel:
		site.DNSIntent = []DNSRec{{Type: "CNAME", Content: target}}
		journal()
		zone, rec, created, err := w.deps.EnsureCNAME(r.Host, target, wizardComment)
		if err != nil {
			dnsFailed = true
			steps = append(steps, Step{Name: "DNS", Status: "failed", Detail: err.Error() + ". Elle ekle: CNAME " + r.Host + " → " + target})
		} else {
			if created {
				site.DNSZone, site.DNSRecord = zone, rec
			}
			site.DNSMethod = "cloudflare"
			journal()
			steps = append(steps, Step{Name: "DNS", Status: "ok", Detail: "CNAME " + r.Host + " → " + target + map[bool]string{true: " oluşturuldu", false: " zaten vardı"}[created]})
		}
	case pl.dnsMode == "cloudflare":
		// certbot seçildiyse kayıt önce proxy kapalı açılır; Cloudflare'in yönlendirmesi doğrulamayı bozmasın
		proxied := r.HTTPS != HTTPSCertbot
		var done, errs []string
		site.DNSIntent = nil
		for _, want := range [][2]string{{"A", pl.v4}, {"AAAA", pl.v6}} {
			if want[1] != "" {
				site.DNSIntent = append(site.DNSIntent, DNSRec{Type: want[0], Content: want[1]})
			}
		}
		journal()
		for _, want := range [][2]string{{"A", pl.v4}, {"AAAA", pl.v6}} {
			if want[1] == "" {
				continue
			}
			zone, id, created, err := w.deps.EnsureA(r.Host, want[0], want[1], proxied, wizardComment, r.ReplaceRecord)
			if err != nil {
				errs = append(errs, want[0]+": "+err.Error())
				continue
			}
			if created {
				site.Records = append(site.Records, DNSRec{Zone: zone, ID: id, Type: want[0], Content: want[1], Proxied: proxied})
				journal()
				done = append(done, want[0]+" "+r.Host+" → "+want[1]+" oluşturuldu")
			} else {
				done = append(done, want[0]+" "+r.Host+" → "+want[1]+" zaten vardı")
			}
		}
		site.DNSMethod = "cloudflare"
		journal()
		if len(errs) > 0 {
			dnsFailed = len(done) == 0
			d := strings.Join(append(done, errs...), "; ")
			steps = append(steps, Step{Name: "DNS", Status: "failed", Detail: d + ". " + w.manualADetail(r.Host)})
		} else {
			d := strings.Join(done, "; ")
			if !proxied && len(site.Records) > 0 {
				d += " (sertifika alınana kadar proxy kapalı)"
			}
			steps = append(steps, Step{Name: "DNS", Status: "ok", Detail: d})
		}
	case pl.dnsMode == "cloudflared":
		if out, err := run("cloudflared", "tunnel", "route", "dns", tunnelID, r.Host); err != nil {
			dnsFailed = true
			steps = append(steps, Step{Name: "DNS", Status: "failed", Detail: lastLine(out) + ". Elle ekle: CNAME " + r.Host + " → " + target})
		} else {
			site.DNSMethod = "cloudflared"
			journal()
			steps = append(steps, Step{Name: "DNS", Status: "ok", Detail: "cloudflared ile DNS kaydı eklendi"})
		}
	case pl.dnsMode == "manual":
		site.DNSMethod = "manual"
		d := "Cloudflare panelinde ekle: CNAME " + r.Host + " → " + target + " (proxy açık)"
		if !r.Tunnel {
			d = w.manualADetail(r.Host)
		}
		steps = append(steps, Step{Name: "DNS", Status: "info", Detail: d})
	default:
		steps = append(steps, Step{Name: "DNS", Status: "skipped", Detail: "seçilmedi"})
	}

	// 5) HTTPS
	switch r.HTTPS {
	case HTTPSCertbot:
		manual := "sudo certbot --nginx -d " + r.Host
		if dnsFailed {
			steps = append(steps, Step{Name: "HTTPS", Status: "skipped", Detail: "DNS kaydı eklenemediği için certbot çalıştırılmadı. Kayıt eklenince: " + manual})
			break
		}
		site.Certbot = true
		journal()
		out, err := w.runCertbot(certbotArgs(r.Host, r.Email)...)
		if err != nil {
			steps = append(steps, Step{Name: "HTTPS", Status: "failed", Detail: "certbot başarısız oldu: " + meaningfulLines(out, 4) +
				". Site http ile çalışmaya devam ediyor; sorunu giderip tekrar dene: " + manual})
		} else {
			site.HTTPS = HTTPSCertbot
			journal()
			steps = append(steps, Step{Name: "HTTPS", Status: "ok", Detail: "Let's Encrypt sertifikası alındı; http istekleri https'e yönlendiriliyor. certbot sertifikayı kendisi yeniler."})
		}
		// proxy'yi aç (sertifika alınamadıysa da: sunucunun IP'si açıkta kalmasın)
		var perr []string
		changed := 0
		for i := range site.Records {
			if site.Records[i].Proxied {
				continue
			}
			if err := w.deps.SetProxied(site.Records[i].Zone, site.Records[i].ID, true); err != nil {
				perr = append(perr, site.Records[i].Type+": "+err.Error())
				continue
			}
			site.Records[i].Proxied = true
			changed++
		}
		journal()
		if len(perr) > 0 {
			steps = append(steps, Step{Name: "Cloudflare proxy", Status: "failed", Detail: strings.Join(perr, "; ") + ". Cloudflare panelinden kaydın proxy'sini aç."})
		} else if changed > 0 {
			steps = append(steps, Step{Name: "Cloudflare proxy", Status: "ok", Detail: "DNS kaydının proxy'si açıldı"})
		}
	case HTTPSOrigin:
		site.HTTPS = HTTPSOrigin
		journal()
		steps = append(steps, Step{Name: "HTTPS", Status: "info", Detail: "Origin sertifikasıyla 443 açıldı. Cloudflare'de SSL/TLS modunu Full (strict) yap ve DNS kaydının proxy'sinin açık olduğundan emin ol."})
	default:
		if !r.Tunnel {
			steps = append(steps, Step{Name: "HTTPS", Status: "skipped", Detail: "seçilmedi; site http ile açılır"})
		}
	}

	// 6) Uptime: sonuçtaki duruma göre http veya https
	if r.Uptime && w.deps.AddMonitor != nil {
		scheme := "http://"
		if r.Tunnel || site.HTTPS == HTTPSCertbot || site.HTTPS == HTTPSOrigin {
			scheme = "https://"
		}
		site.MonitorURL = scheme + r.Host
		journal()
		id, err := w.deps.AddMonitor(r.Host, scheme+r.Host)
		if err != nil {
			steps = append(steps, Step{Name: "Uptime", Status: "failed", Detail: err.Error()})
		} else {
			site.Monitor = id
			journal()
			steps = append(steps, Step{Name: "Uptime", Status: "ok", Detail: scheme + r.Host + " izleniyor"})
		}
	}

	site.Pending = false
	if err := w.put(site); err != nil {
		steps = append(steps, Step{Name: "Kayıt", Status: "failed",
			Detail: "site kuruldu ama sihirbaz kaydı tamamlanamadı (" + err.Error() + "); Siteler sayfasında yarım kalmış görünebilir"})
	}
	return steps, nil
}

// Remove sihirbazla oluşturulmuş (veya yarım kalmış) siteyi kaldırır: DNS kayıtları (Kokpit
// oluşturduysa), tünel kuralı, Nginx dosyası, sertifikalar ve uptime izleyicisi. Olmayan
// parçalar atlanır. Uygulamanın dosyalarına dokunmaz.
func (w *Wizard) Remove(host string) ([]Step, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.find(host)
	if !ok {
		return nil, errors.New("bu site sihirbazla oluşturulmamış; sadece sihirbazın oluşturduğu siteler buradan kaldırılabilir")
	}
	var steps []Step
	// DNS
	type del struct{ zone, id, what string }
	var dels []del
	if s.DNSRecord != "" {
		dels = append(dels, del{s.DNSZone, s.DNSRecord, "CNAME kaydı"})
	}
	for _, r := range s.Records {
		dels = append(dels, del{r.Zone, r.ID, r.Type + " kaydı"})
	}
	// Yarım kalmış kurulum: kimliği kaydedilememiş kayıtları niyet günlüğüyle bul. Sadece
	// sihirbazın açıklamasını taşıyan ve içeriği planlananla aynı olan kayıtlar silinir.
	if s.Pending && s.DNSRecord == "" && len(s.Records) == 0 && len(s.DNSIntent) > 0 && w.deps.FindRecords != nil {
		if zone, recs, err := w.deps.FindRecords(host); err == nil {
			for _, rec := range recs {
				for _, in := range s.DNSIntent {
					if rec.Comment == wizardComment && strings.EqualFold(rec.Type, in.Type) && strings.EqualFold(strings.TrimSuffix(rec.Content, "."), strings.TrimSuffix(in.Content, ".")) {
						dels = append(dels, del{zone, rec.ID, rec.Type + " kaydı (yarım kalmış kurulumdan)"})
					}
				}
			}
		}
	}
	if len(dels) > 0 && w.deps.DeleteRecord != nil {
		var okl, errl []string
		for _, d := range dels {
			if err := w.deps.DeleteRecord(d.zone, d.id); err != nil {
				errl = append(errl, d.what+": "+err.Error())
			} else {
				okl = append(okl, d.what)
			}
		}
		if len(errl) > 0 {
			steps = append(steps, Step{Name: "DNS", Status: "failed", Detail: strings.Join(errl, "; ")})
		} else {
			steps = append(steps, Step{Name: "DNS", Status: "ok", Detail: strings.Join(okl, ", ") + " silindi"})
		}
	} else if s.Pending && s.DNSPlanned {
		steps = append(steps, Step{Name: "DNS", Status: "info", Detail: "Oluşturma yarıda kaldığı için DNS kaydı eklenmiş olabilir; Cloudflare panelinden " + host + " kaydını kontrol et"})
	} else if s.DNSMethod != "" {
		steps = append(steps, Step{Name: "DNS", Status: "info", Detail: "DNS kaydı Kokpit tarafından oluşturulmadı; gerekiyorsa DNS sağlayıcının panelinden sil"})
	}
	// Tünel
	if s.Tunnel {
		path, _ := tunnel.Available()
		c, err := tunnel.Load(path)
		had := false
		if err == nil && c.Has(host) {
			had = true
			var back string
			back, err = c.WithoutRule(host)
			if err == nil {
				err = tunnel.Apply(path, back)
			}
		}
		switch {
		case err != nil:
			steps = append(steps, Step{Name: "Tünel", Status: "failed", Detail: err.Error()})
		case had:
			steps = append(steps, Step{Name: "Tünel", Status: "ok", Detail: "kural kaldırıldı"})
		default:
			steps = append(steps, Step{Name: "Tünel", Status: "ok", Detail: "tünelde bu siteye ait kural yoktu"})
		}
	}
	// Nginx (sadece sihirbazın klasöründeki dosya silinir)
	link := filepath.Join(w.SitesEnabled, host+".conf")
	os.Remove(link)
	if s.Nginx != "" && filepath.Dir(filepath.Clean(s.Nginx)) == filepath.Clean(w.SitesAvailable) {
		os.Remove(s.Nginx)
	}
	if out, err := run("nginx", "-t"); err != nil {
		steps = append(steps, Step{Name: "Nginx", Status: "failed", Detail: lastLine(out)})
	} else {
		run("systemctl", "reload", "nginx")
		steps = append(steps, Step{Name: "Nginx", Status: "ok", Detail: "site dosyası silindi"})
	}
	// Sertifikalar (Nginx dosyası silindikten sonra; yoksa nginx -t sertifikayı arar)
	if s.Certbot {
		if !w.certbotInstalled() {
			steps = append(steps, Step{Name: "Sertifika", Status: "info", Detail: "certbot bulunamadı; Let's Encrypt sertifikası silinmedi"})
		} else if out, err := w.runCertbot("delete", "--cert-name", host, "--non-interactive"); err != nil && !strings.Contains(strings.ToLower(out), "no certificate found") {
			steps = append(steps, Step{Name: "Sertifika", Status: "failed", Detail: "certbot delete: " + meaningfulLines(out, 3)})
		} else {
			steps = append(steps, Step{Name: "Sertifika", Status: "ok", Detail: "Let's Encrypt sertifikası silindi"})
		}
	}
	if s.CertFile != "" || s.KeyFile != "" {
		e1, e2 := w.removeCertFile(s.CertFile), w.removeCertFile(s.KeyFile)
		if e1 != nil || e2 != nil {
			steps = append(steps, Step{Name: "Sertifika", Status: "failed", Detail: "Origin sertifika dosyaları silinemedi"})
		} else {
			steps = append(steps, Step{Name: "Sertifika", Status: "ok", Detail: "Origin sertifika dosyaları silindi"})
		}
	}
	if s.Monitor == "" && s.Pending && s.MonitorURL != "" && w.deps.FindMonitor != nil {
		if id, ok := w.deps.FindMonitor(s.MonitorURL); ok {
			s.Monitor = id
		}
	}
	if s.Monitor != "" && w.deps.DelMonitor != nil {
		if err := w.deps.DelMonitor(s.Monitor); err != nil {
			steps = append(steps, Step{Name: "Uptime", Status: "failed", Detail: err.Error()})
		} else {
			steps = append(steps, Step{Name: "Uptime", Status: "ok", Detail: "izleyici silindi"})
		}
	}
	if err := w.drop(host); err != nil {
		steps = append(steps, Step{Name: "Kayıt", Status: "failed", Detail: "sihirbaz kaydı güncellenemedi: " + err.Error()})
	}
	return steps, nil
}

// ---------- arka plan işleri ----------
// Tünel yeniden başlatılırken panelin kendi bağlantısı da (panel aynı tünelin arkasındaysa)
// birkaç saniye kopar. Bu yüzden oluşturma/kaldırma arka planda çalışır; arayüz sonucu sorar.

type Job struct {
	ID     string `json:"id"`
	Op     string `json:"op"` // create | remove
	Host   string `json:"host"`
	Done   bool   `json:"done"`
	Error  string `json:"error,omitempty"`
	Steps  []Step `json:"steps"`
	Start  int64  `json:"start"`
	finish int64
}

var (
	jobsMu sync.Mutex
	jobs   = map[string]*Job{}
)

func newJobID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (w *Wizard) startJob(op, host string, fn func() ([]Step, error), onDone func(*Job)) string {
	j := &Job{ID: newJobID(), Op: op, Host: host, Steps: []Step{}, Start: time.Now().Unix()}
	jobsMu.Lock()
	for id, o := range jobs { // bir saatten eski bitmiş işleri temizle
		if o.Done && time.Since(time.Unix(o.finish, 0)) > time.Hour {
			delete(jobs, id)
		}
	}
	jobs[j.ID] = j
	jobsMu.Unlock()
	go func() {
		steps, err := fn()
		jobsMu.Lock()
		j.Steps = steps
		if j.Steps == nil {
			j.Steps = []Step{}
		}
		if err != nil {
			j.Error = err.Error()
		}
		j.Done, j.finish = true, time.Now().Unix()
		cp := *j
		jobsMu.Unlock()
		if onDone != nil {
			onDone(&cp)
		}
	}()
	return j.ID
}

// StartCreate isteği doğrular ve siteyi arka planda oluşturur.
func (w *Wizard) StartCreate(r Request, onDone func(*Job)) (string, error) {
	if err := w.validate(&r); err != nil {
		return "", err
	}
	var uuid string
	if r.Tunnel {
		_, _, uuid = tunnelInfo()
	}
	if pl := w.analyze(&r, uuid, true); len(pl.blocking) > 0 {
		return "", errors.New(strings.Join(pl.blocking, " "))
	}
	return w.startJob("create", r.Host, func() ([]Step, error) { return w.Create(r) }, onDone), nil
}

// StartRemove siteyi arka planda kaldırır.
func (w *Wizard) StartRemove(host string, onDone func(*Job)) (string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	s, found := w.find(host)
	if !found {
		return "", errors.New("bu site sihirbazla oluşturulmamış; sadece sihirbazın oluşturduğu siteler buradan kaldırılabilir")
	}
	if s.Running {
		return "", errors.New("bu site şu an oluşturuluyor; bitmesini bekle")
	}
	return w.startJob("remove", host, func() ([]Step, error) { return w.Remove(host) }, onDone), nil
}

// GetJob işin anlık durumunu döner.
func GetJob(id string) (Job, bool) {
	jobsMu.Lock()
	defer jobsMu.Unlock()
	j, ok := jobs[id]
	if !ok {
		return Job{}, false
	}
	return *j, true
}
