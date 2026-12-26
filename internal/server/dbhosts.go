package server

import (
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"strings"

	"github.com/OsmanxCan/kokpit/internal/roles"
)

// Yönetici olmayan "yönet" yetkili kullanıcılar sadece yöneticinin izin verdiği
// adreslere veritabanı bağlantısı açabilir (Ayarlar > Roller). Böylece panel, iç ağdaki
// servisleri yoklamak için kullanılamaz. Ad sunucuya çözümletilmeden birebir
// karşılaştırılır (DNS ile yönlendirme hilesi işe yaramaz); IP adresi verilmişse
// CIDR aralıkları da eşleşir.

const msgDBHostDenied = "Bu adrese bağlantı açma iznin yok. Yönetici, Ayarlar > Roller bölümündeki \"Veritabanı bağlantı adresleri\" listesine ekleyebilir."

var dbHostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

func cleanDBHosts(in []string) ([]string, error) {
	if len(in) > 100 {
		return nil, errors.New("En fazla 100 adres eklenebilir")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, h := range in {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || seen[h] {
			continue
		}
		_, perr := netip.ParsePrefix(h)
		_, aerr := netip.ParseAddr(h)
		if perr != nil && aerr != nil && (len(h) > 253 || !dbHostRe.MatchString(h)) {
			return nil, errors.New("Geçersiz adres: " + h + " (alan adı, IP veya 10.0.0.0/24 gibi bir aralık olmalı)")
		}
		seen[h] = true
		out = append(out, h)
	}
	return out, nil
}

func hostAllowed(list []string, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" {
		return false
	}
	addr, aerr := netip.ParseAddr(host)
	for _, e := range list {
		if e == host {
			return true
		}
		if aerr != nil {
			continue
		}
		if p, err := netip.ParsePrefix(e); err == nil && p.Contains(addr.Unmap()) {
			return true
		}
		if a, err := netip.ParseAddr(e); err == nil && a.Unmap() == addr.Unmap() {
			return true
		}
	}
	return false
}

func (s *Server) dbHostAllowed(host string) bool {
	if s.set == nil {
		return false
	}
	return hostAllowed(s.set.Get().DBAllowedHosts, host)
}

// roleHasWorkspaceConn rol girdisinde çalışma alanı bağlantısı varsa reddeder: o
// bağlantıyla bütün ekibin verisi okunabilir, sadece yöneticiler kullanabilir.
func (s *Server) roleHasWorkspaceConn(w http.ResponseWriter, in roles.Input) bool {
	for _, id := range in.DBConnections {
		if s.isWorkspaceConn(id) {
			writeErr(w, 400, "Çalışma alanı veritabanı bağlantısı bir role verilemez (bütün ekibin verisine erişim sağlar); sadece yöneticiler kullanabilir")
			return true
		}
	}
	return false
}
