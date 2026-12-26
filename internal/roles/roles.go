// Package roles 0.7 rol ve izin modelini tutar: hazır roller (Yönetici, Üye) ve
// veri klasöründe (roles.json, 0600) saklanan özel roller.
//
// Bir rol her uygulama için bir seviye verir: none < view < edit < manage.
// Sunucu sayfaları ve sistem ayarları rol ile verilemez; sadece Yönetici'ye açıktır.
package roles

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Level uygulama izin seviyesi.
type Level string

const (
	None   Level = "none"
	View   Level = "view"
	Edit   Level = "edit"
	Manage Level = "manage"
)

// Rank seviyenin sırası; bilinmeyen seviye 0 (none) sayılır.
func (l Level) Rank() int {
	switch l {
	case View:
		return 1
	case Edit:
		return 2
	case Manage:
		return 3
	}
	return 0
}

// AtLeast l, min seviyesine ulaşıyor mu?
func (l Level) AtLeast(min Level) bool { return l.Rank() >= min.Rank() }

// ValidLevel bilinen bir seviye mi?
func ValidLevel(l Level) bool { return l == None || l == View || l == Edit || l == Manage }

// Uygulama kimlikleri. "server" ve "settings-system" rol ile verilemez.
const (
	AppDatabase = "database"
	AppContacts = "contacts"
	AppNotes    = "notes"
	AppTasks    = "tasks"
	AppFiles    = "files"
	AppGallery  = "gallery"
	AppMedia    = "media"
	AppChat     = "chat"

	AppServer         = "server"
	AppSettingsSystem = "settings-system"
)

// Apps rol ile yapılandırılabilen uygulamalar (arayüzdeki sırayla).
var Apps = []string{AppDatabase, AppContacts, AppNotes, AppTasks, AppFiles, AppGallery, AppMedia, AppChat}

// KnownApp yapılandırılabilen bir uygulama mı?
func KnownApp(id string) bool {
	for _, a := range Apps {
		if a == id {
			return true
		}
	}
	return false
}

// Hazır rol kimlikleri.
const (
	Admin  = "admin"
	Member = "member"
)

// Role bir rol. Admin için DBConnections anlamsızdır (bütün bağlantılar).
type Role struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	Builtin       bool             `json:"builtin"`
	Apps          map[string]Level `json:"apps"`
	DBConnections []string         `json:"dbConnections"`
}

// IsAdmin Yönetici rolü mü?
func (r Role) IsAdmin() bool { return r.ID == Admin }

// Level uygulama seviyesi (Yönetici için her zaman manage).
func (r Role) Level(app string) Level {
	if r.IsAdmin() {
		if KnownApp(app) || app == AppServer || app == AppSettingsSystem {
			return Manage
		}
		return None
	}
	if !KnownApp(app) {
		return None // server, settings-system ve bilinmeyenler
	}
	l := r.Apps[app]
	if !ValidLevel(l) {
		return None
	}
	return l
}

// Can rol, uygulamada en az min seviyesine sahip mi?
func (r Role) Can(app string, min Level) bool { return r.Level(app).AtLeast(min) }

// ConnAllowed rol bu Database bağlantısını görebilir mi?
func (r Role) ConnAllowed(id string) bool {
	if r.IsAdmin() {
		return true
	}
	if id == "" || !r.Can(AppDatabase, View) {
		return false
	}
	for _, c := range r.DBConnections {
		if c == id {
			return true
		}
	}
	return false
}

// Permissions bütün uygulamaların seviyeleri.
func (r Role) Permissions() map[string]Level {
	m := make(map[string]Level, len(Apps))
	for _, a := range Apps {
		m[a] = r.Level(a)
	}
	return m
}

func adminRole() Role {
	apps := map[string]Level{}
	for _, a := range Apps {
		apps[a] = Manage
	}
	return Role{ID: Admin, Name: "Yönetici", Description: "Sunucu paneli dahil her şey", Builtin: true, Apps: apps, DBConnections: []string{}}
}

func memberRole() Role {
	return Role{ID: Member, Name: "Üye", Description: "Sadece çalışma alanı uygulamaları", Builtin: true, DBConnections: []string{},
		Apps: map[string]Level{
			AppDatabase: None, AppContacts: View,
			AppNotes: Edit, AppTasks: Edit, AppFiles: Edit, AppGallery: Edit, AppMedia: Edit, AppChat: Edit,
		}}
}

// Builtins hazır roller.
func Builtins() []Role { return []Role{adminRole(), memberRole()} }

// Input rol oluşturma / düzenleme isteği.
type Input struct {
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	Apps          map[string]Level `json:"apps"`
	DBConnections []string         `json:"dbConnections"`
}

// Hata türleri (sunucu katmanı HTTP koduna çevirir).
var (
	ErrNotFound = errors.New("Rol bulunamadı")
	ErrBuiltin  = errors.New("Hazır roller değiştirilemez")
	ErrInUse    = errors.New("Bu rol kullanıcılara atanmış; önce kullanıcıların rolünü değiştir")
)

// ValidationError kullanıcıya gösterilecek doğrulama hatası (400).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func verr(msg string) error { return &ValidationError{msg} }

type fileData struct {
	Roles []Role `json:"roles"`
}

// Store özel rolleri saklar.
type Store struct {
	mu    sync.Mutex
	path  string
	roles []Role
}

// Open veri klasöründeki roles.json'u okur (yoksa boş başlar).
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dataDir, "roles.json")}
	b, err := os.ReadFile(s.path)
	if err == nil {
		var d fileData
		if err := json.Unmarshal(b, &d); err != nil {
			return nil, err
		}
		for _, r := range d.Roles {
			if r.ID == "" || r.ID == Admin || r.ID == Member {
				continue
			}
			r.Builtin = false
			r.Apps = cleanApps(r.Apps)
			if r.DBConnections == nil {
				r.DBConnections = []string{}
			}
			s.roles = append(s.roles, r)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return s, nil
}

func cleanApps(in map[string]Level) map[string]Level {
	out := make(map[string]Level, len(Apps))
	for _, a := range Apps {
		l := in[a]
		if !ValidLevel(l) {
			l = None
		}
		out[a] = l
	}
	return out
}

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(fileData{Roles: s.roles}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func copyRole(r Role) Role {
	apps := make(map[string]Level, len(r.Apps))
	for k, v := range r.Apps {
		apps[k] = v
	}
	r.Apps = apps
	r.DBConnections = append([]string{}, r.DBConnections...)
	return r
}

// List hazır roller + özel roller (özeller ada göre sıralı).
func (s *Store) List() []Role {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Builtins()
	custom := make([]Role, 0, len(s.roles))
	for _, r := range s.roles {
		custom = append(custom, copyRole(r))
	}
	sort.Slice(custom, func(i, j int) bool { return strings.ToLower(custom[i].Name) < strings.ToLower(custom[j].Name) })
	return append(out, custom...)
}

// Get rolü kimliğiyle bulur.
func (s *Store) Get(id string) (Role, bool) {
	switch id {
	case Admin:
		return adminRole(), true
	case Member:
		return memberRole(), true
	}
	if s == nil {
		return Role{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.roles {
		if r.ID == id {
			return copyRole(r), true
		}
	}
	return Role{}, false
}

// Resolve kullanıcının rolünü döner; rol bulunamazsa (silinmiş/bozuk) hiçbir izni
// olmayan boş bir rol döner (varsayılan ret).
func (s *Store) Resolve(id string) Role {
	if r, ok := s.Get(id); ok {
		return r
	}
	return Role{ID: id, Name: id, Apps: cleanApps(nil), DBConnections: []string{}}
}

// validate girdiyi doğrular ve temizlenmiş rolü döner. connExists Database bağlantısının
// var olup olmadığını söyler; prev düzenlenen rolün eski bağlantıları (silinmiş bağlantılar
// hata vermeden düşürülür).
func (s *Store) validateLocked(in Input, selfID string, connExists func(string) bool, prev []string) (Role, error) {
	name := strings.TrimSpace(in.Name)
	desc := strings.TrimSpace(in.Description)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return Role{}, verr("Rol adı 1–40 karakter olmalı")
	}
	if utf8.RuneCountInString(desc) > 200 {
		return Role{}, verr("Açıklama en fazla 200 karakter olabilir")
	}
	if strings.ContainsFunc(name, unicode.IsControl) || strings.ContainsFunc(desc, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) {
		return Role{}, verr("Rol adı ve açıklamada kontrol karakteri olamaz")
	}
	for _, b := range Builtins() {
		if strings.EqualFold(b.Name, name) {
			return Role{}, verr("Bu ad hazır bir role ait")
		}
	}
	for _, r := range s.roles {
		if r.ID != selfID && strings.EqualFold(r.Name, name) {
			return Role{}, verr("Bu adda bir rol zaten var")
		}
	}
	for app, l := range in.Apps {
		if !KnownApp(app) {
			return Role{}, verr("Bilinmeyen uygulama: " + app)
		}
		if !ValidLevel(l) {
			return Role{}, verr("Bilinmeyen izin seviyesi: " + string(l))
		}
	}
	apps := cleanApps(in.Apps)
	conns := []string{}
	seen := map[string]bool{}
	if len(in.DBConnections) > 200 {
		return Role{}, verr("En fazla 200 bağlantı seçilebilir")
	}
	for _, id := range in.DBConnections {
		if seen[id] {
			continue
		}
		seen[id] = true
		if connExists != nil && connExists(id) {
			conns = append(conns, id)
			continue
		}
		wasThere := false
		for _, p := range prev {
			if p == id {
				wasThere = true
			}
		}
		if !wasThere {
			return Role{}, verr("Database bağlantısı bulunamadı: " + id)
		}
		// rolde vardı ama bağlantı silinmiş: sessizce düşür
	}
	if apps[AppDatabase] == None {
		conns = []string{} // Database izni yoksa bağlantı listesinin anlamı yok
	}
	return Role{Name: name, Description: desc, Apps: apps, DBConnections: conns}, nil
}

// slug addan okunur bir kimlik üretir.
func slug(name string) string {
	repl := strings.NewReplacer("ç", "c", "Ç", "c", "ğ", "g", "Ğ", "g", "ı", "i", "I", "i", "İ", "i",
		"ö", "o", "Ö", "o", "ş", "s", "Ş", "s", "ü", "u", "Ü", "u")
	n := strings.ToLower(repl.Replace(name))
	var b strings.Builder
	dash := false
	for _, r := range n {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 32 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func (s *Store) idTakenLocked(id string) bool {
	if id == Admin || id == Member || id == "server" || id == "none" {
		return true
	}
	for _, r := range s.roles {
		if r.ID == id {
			return true
		}
	}
	return false
}

// Create özel rol ekler.
func (s *Store) Create(in Input, connExists func(string) bool) (Role, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.roles) >= 100 {
		return Role{}, verr("En fazla 100 özel rol tanımlanabilir")
	}
	r, err := s.validateLocked(in, "", connExists, nil)
	if err != nil {
		return Role{}, err
	}
	base := slug(r.Name)
	if base == "" {
		b := make([]byte, 4)
		rand.Read(b)
		base = "rol-" + hex.EncodeToString(b)
	}
	id := base
	for i := 2; s.idTakenLocked(id); i++ {
		id = base + "-" + itoa(i)
	}
	r.ID = id
	s.roles = append(s.roles, r)
	if err := s.saveLocked(); err != nil {
		s.roles = s.roles[:len(s.roles)-1]
		return Role{}, err
	}
	return copyRole(r), nil
}

// Update özel rolü değiştirir.
func (s *Store) Update(id string, in Input, connExists func(string) bool) (Role, error) {
	if id == Admin || id == Member {
		return Role{}, ErrBuiltin
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, old := range s.roles {
		if old.ID != id {
			continue
		}
		r, err := s.validateLocked(in, id, connExists, old.DBConnections)
		if err != nil {
			return Role{}, err
		}
		r.ID = id
		s.roles[i] = r
		if err := s.saveLocked(); err != nil {
			s.roles[i] = old
			return Role{}, err
		}
		return copyRole(r), nil
	}
	return Role{}, ErrNotFound
}

// Delete özel rolü siler. inUse rolün atandığı kullanıcı sayısını verir.
func (s *Store) Delete(id string, inUse func(id string) int) error {
	if id == Admin || id == Member {
		return ErrBuiltin
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.roles {
		if r.ID != id {
			continue
		}
		if inUse != nil && inUse(id) > 0 {
			return ErrInUse
		}
		prev := s.roles
		s.roles = append(append([]Role{}, s.roles[:i]...), s.roles[i+1:]...)
		if err := s.saveLocked(); err != nil {
			s.roles = prev
			return err
		}
		return nil
	}
	return ErrNotFound
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
