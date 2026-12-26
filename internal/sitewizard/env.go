package sitewizard

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---------- PHP-FPM ----------

var phpSockRe = regexp.MustCompile(`^php(\d+\.\d+)-fpm\.sock$`)
var phpVersionRe = regexp.MustCompile(`^\d{1,2}\.\d{1,2}$`)

// PHPInstall PHP-FPM yoksa gösterilen kurulum komutu. Kokpit kendisi paket kurmaz.
const PHPInstall = "sudo apt install php-fpm"

// PHPVersions kurulu PHP-FPM sürümleri (soketlerinden), küçükten büyüğe.
func (w *Wizard) PHPVersions() []string {
	m, _ := filepath.Glob(filepath.Join(w.PHPRunDir, "php*-fpm.sock"))
	out := []string{}
	for _, p := range m {
		if s := phpSockRe.FindStringSubmatch(filepath.Base(p)); s != nil {
			out = append(out, s[1])
		}
	}
	sort.Slice(out, func(i, j int) bool { return versionLess(out[i], out[j]) })
	return out
}

func versionLess(a, b string) bool {
	pa, pb := strings.SplitN(a, ".", 2), strings.SplitN(b, ".", 2)
	for i := 0; i < 2 && i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x < y
		}
	}
	return a < b
}

func (w *Wizard) phpSock(v string) string {
	return filepath.Join(w.PHPRunDir, "php"+v+"-fpm.sock")
}

// ---------- sunucunun genel IP adresleri ----------

var skipIfaces = []string{"docker", "br-", "veth", "virbr", "lxc", "lxd", "cni", "flannel", "kube", "tun", "tap", "wg", "tailscale", "zt"}

var nonPublic = func() []*net.IPNet {
	var l []*net.IPNet
	for _, c := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32", "64:ff9b::/96"} {
		_, n, _ := net.ParseCIDR(c)
		l = append(l, n)
	}
	return l
}()

// publicIP adres internetten doğrudan erişilebilir türde mi (özel, CGNAT, belgeleme aralıkları hariç).
func publicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range nonPublic {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

func skipIface(name string) bool {
	for _, p := range skipIfaces {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// interfaceIPs ağ arayüzlerindeki genel IPv4 ve IPv6 adresleri. Sunucu NAT arkasındaysa boş döner.
func interfaceIPs() (v4, v6 []string) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, nil
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || skipIface(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || !publicIP(n.IP) {
				continue
			}
			if n.IP.To4() != nil {
				v4 = append(v4, n.IP.String())
			} else {
				v6 = append(v6, n.IP.String())
			}
		}
	}
	return
}

// ---------- Nginx varsayılan sitesi (salt okunur kontrol) ----------

// defaultSiteInstalled tanımsız alan adlarını reddeden bir varsayılan site (default_server ile
// return 444 veya ssl_reject_handshake) var mı. Kurulumu Güvenlik sayfası yapar.
func (w *Wizard) defaultSiteInstalled() bool {
	dirs := []string{w.SitesEnabled, filepath.Join(filepath.Dir(w.SitesEnabled), "conf.d")}
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range ents {
			b, err := os.ReadFile(filepath.Join(d, e.Name()))
			if err != nil || len(b) > 1<<20 {
				continue
			}
			var lines []string
			for _, l := range strings.Split(string(b), "\n") {
				if i := strings.Index(l, "#"); i >= 0 {
					l = l[:i]
				}
				lines = append(lines, l)
			}
			s := strings.Join(lines, "\n")
			if strings.Contains(s, "default_server") && (strings.Contains(s, "return 444") || strings.Contains(s, "ssl_reject_handshake on")) {
				return true
			}
		}
	}
	return false
}

// Env sihirbaz formunun ihtiyaç duyduğu sunucu bilgileri.
type Env struct {
	PHP     []string `json:"php"`
	Certbot bool     `json:"certbot"`
	IPv4    []string `json:"ipv4"`
	IPv6    []string `json:"ipv6"`
}

func (w *Wizard) Env() Env {
	v4, v6 := w.PublicIPs()
	if v4 == nil {
		v4 = []string{}
	}
	if v6 == nil {
		v6 = []string{}
	}
	return Env{PHP: w.PHPVersions(), Certbot: w.certbotInstalled(), IPv4: v4, IPv6: v6}
}
