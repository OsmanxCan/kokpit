// Package userref çalışma alanı uygulamalarının kullanıcı kimliği çevirisi.
//
// Çalışma alanı veritabanı kullanıcıları kullanıcı adıyla değil, yerel kullanıcı
// kaydındaki değişmez kimlikle (store.User.ID, "u_" + 20 onaltılık karakter) tutar.
// Böylece silinen bir kullanıcının adıyla yeniden açılan hesap eski kişinin notlarını,
// dosyalarını, sohbetlerini ve paylaşımlarını devralamaz. API ise kullanıcı adı
// konuşmaya devam eder: istekteki adlar kimliğe, yanıttaki kimlikler kullanıcı adı ve
// görünen ada bu paketteki Dir ile çevrilir.
//
// Silinmiş kullanıcılar yanıtlarda kullanıcı adı "" ve görünen ad DeletedName olarak
// gösterilir.
package userref

import (
	"sort"
	"strings"
)

// DeletedName silinmiş (artık bulunmayan) kullanıcının görünen adı.
const DeletedName = "Silinmiş kullanıcı"

// DeletedPrefix migration 6'da kullanıcı adı artık bulunmayan (önceden silinmiş)
// kullanıcıların değerlerinin önüne eklenir. ":" kullanıcı adlarında geçemediği ve
// kimlikler "u_" ile başladığı için bu değerler hiçbir kullanıcıyla eşleşmez.
const DeletedPrefix = "silinmis:"

// Dir kullanıcı dizini: kimlik ↔ kullanıcı adı. Sunucu yerel kullanıcı kaydıyla sağlar.
type Dir interface {
	// ByID kimliğin kullanıcısı (ok=false: kullanıcı silinmiş / yok).
	ByID(id string) (username, displayName string, ok bool)
	// ByName kullanıcı adının kimliği (ok=false: böyle bir kullanıcı yok). Durum ve
	// yetki kontrolü yapmaz; onu uygulamaların kendi kancaları yapar.
	ByName(username string) (id string, ok bool)
}

// Ref kimliğin API'de gösterilecek kullanıcı adı ve görünen adı. Dizin nil ise
// (paket testleri) kimlik kullanıcı adı sayılır. Silinmiş kullanıcı: ("", DeletedName).
// Görünen ad boşsa kullanıcı adı döner.
func Ref(d Dir, id string) (username, displayName string) {
	if d == nil {
		return id, id
	}
	if id == "" {
		return "", DeletedName
	}
	u, dn, ok := d.ByID(id)
	if !ok || u == "" {
		return "", DeletedName
	}
	if dn == "" {
		dn = u
	}
	return u, dn
}

// Username kimliğin kullanıcı adı (silinmişse "").
func Username(d Dir, id string) string {
	u, _ := Ref(d, id)
	return u
}

// DisplayName kimliğin görünen adı (silinmişse DeletedName).
func DisplayName(d Dir, id string) string {
	_, n := Ref(d, id)
	return n
}

// Usernames kimlik listesini kullanıcı adlarına çevirir; silinmiş kullanıcılar atlanır.
func Usernames(d Dir, ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if u := Username(d, id); u != "" {
			out = append(out, u)
		}
	}
	return out
}

// ID kullanıcı adının kimliği. Dizin nil ise kullanıcı adı kimlik sayılır.
func ID(d Dir, username string) (string, bool) {
	if username == "" {
		return "", false
	}
	if d == nil {
		return username, true
	}
	id, ok := d.ByName(username)
	return id, ok && id != ""
}

// Static bellekte sabit bir dizin (testler ve araçlar için).
type Static struct {
	byID   map[string][2]string // id → {username, displayName}
	byName map[string]string    // username → id
}

// NewStatic boş dizin.
func NewStatic() *Static {
	return &Static{byID: map[string][2]string{}, byName: map[string]string{}}
}

// Add kullanıcı ekler (aynı kullanıcı adı varsa eskisinin yerini alır).
func (s *Static) Add(id, username, displayName string) *Static {
	if old, ok := s.byName[username]; ok {
		delete(s.byID, old)
	}
	s.byID[id] = [2]string{username, displayName}
	s.byName[username] = id
	return s
}

// Remove kullanıcıyı siler (kimliği bir daha eşleşmez).
func (s *Static) Remove(username string) {
	if id, ok := s.byName[username]; ok {
		delete(s.byID, id)
		delete(s.byName, username)
	}
}

func (s *Static) ByID(id string) (string, string, bool) {
	v, ok := s.byID[id]
	return v[0], v[1], ok
}

func (s *Static) ByName(username string) (string, bool) {
	id, ok := s.byName[username]
	return id, ok
}

// Map kullanıcı adı → kimlik eşlemesinin kopyası.
func (s *Static) Map() map[string]string {
	out := make(map[string]string, len(s.byName))
	for k, v := range s.byName {
		out[k] = v
	}
	return out
}

// Translate migration 6'nın tek değer çevirisi. ids mevcut kimlikler kümesi,
// byName kullanıcı adı → kimlik:
//   - mevcut bir kimlik veya DeletedPrefix'li değer → değişmez (tekrar çalıştırma güvenli);
//   - mevcut bir kullanıcı adı → kimliği;
//   - kimlik biçiminde ama bilinmeyen değer → değişmez (taşındıktan sonra silinmiş kullanıcı);
//   - başka her şey (artık bulunmayan kullanıcı adı) → DeletedPrefix + değer (sığmazsa
//     özet). Bu değerler hiçbir kullanıcıyla eşleşmez; kimse devralamaz.
//
// İkinci dönüş değeri değerin değişip değişmediği.
func Translate(v string, ids map[string]bool, byName map[string]string) (string, bool) {
	if v == "" || ids[v] || strings.HasPrefix(v, DeletedPrefix) {
		return v, false
	}
	if id, ok := byName[v]; ok && id != "" {
		return id, id != v
	}
	if IsIDFormat(v) {
		return v, false
	}
	return DeletedValue(v), true
}

// maxColumn kullanıcı sütunlarının genişliği (VARCHAR(64)).
const maxColumn = 64

// DeletedValue artık bulunmayan kullanıcı adının yerine yazılan değer.
func DeletedValue(name string) string {
	v := DeletedPrefix + name
	if len(v) <= maxColumn {
		return v
	}
	return DeletedPrefix + hashHex(name, 40)
}

// TranslateDirectKey birebir sohbet anahtarını ("a|b") parça parça çevirir ve sıralar.
func TranslateDirectKey(key string, ids map[string]bool, byName map[string]string) string {
	parts := strings.Split(key, "|")
	for i, p := range parts {
		parts[i], _ = Translate(p, ids, byName)
	}
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

// Identity kimliğin kullanıcı adıyla aynı olduğu dizin (paket testleri için); her
// boş olmayan değer geçerli bir kullanıcıdır. Fonksiyon görünen adı verir (nil olabilir).
type Identity func(username string) (displayName string)

func (f Identity) ByID(id string) (string, string, bool) {
	if id == "" {
		return "", "", false
	}
	dn := ""
	if f != nil {
		dn = f(id)
	}
	return id, dn, true
}

func (f Identity) ByName(username string) (string, bool) { return username, username != "" }
