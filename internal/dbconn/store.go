// Package dbconn Database uygulamasının bağlantı kayıtlarını (şifreler şifreli),
// sürücü ayarlarını ve küçük bağlantı havuzlarını yönetir.
package dbconn

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/OsmanxCan/kokpit/internal/crypt"
)

// Motorlar ve TLS modları (API sözleşmesiyle aynı değerler).
const (
	MySQL    = "mysql"
	MariaDB  = "mariadb"
	Postgres = "postgres"

	TLSOff     = "off"
	TLSPrefer  = "prefer"
	TLSRequire = "require"
	TLSVerify  = "verify"
)

// ErrNotFound bağlantı bulunamadığında döner.
var ErrNotFound = errors.New("bağlantı bulunamadı")

// Conn tarayıcıya gönderilen bağlantı bilgisi (şifre asla yok).
type Conn struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Engine      string `json:"engine"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Database    string `json:"database"`
	TLS         string `json:"tls"`
	ReadOnly    bool   `json:"readOnly"`
	PasswordSet bool   `json:"passwordSet"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

// IsMySQL MySQL veya MariaDB mi?
func (c Conn) IsMySQL() bool { return c.Engine != Postgres }

// Params bağlanmak için gereken her şey (şifre düz metin, sadece bellekte).
type Params struct {
	Conn
	Password string `json:"-"`
}

// Input oluşturma/düzenleme isteği.
type Input struct {
	Name     string `json:"name"`
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
	TLS      string `json:"tls"`
	ReadOnly bool   `json:"readOnly"`
}

type record struct {
	Conn
	PasswordEnc string `json:"passwordEnc,omitempty"`
}

type fileData struct {
	Connections []record `json:"connections"`
}

// Store bağlantıları veri klasöründe (db/connections.json, 0600) tutar.
type Store struct {
	mu   sync.Mutex
	dir  string
	path string
	box  *crypt.Box
	d    fileData
	// OnChange bir bağlantı düzenlenince/silinince çağrılır (havuzları kapatmak için).
	OnChange func(id string)
}

// Dir Database uygulamasının veri klasörü (geçmiş, geçici dosyalar).
func (s *Store) Dir() string { return s.dir }

// Open mağazayı açar; dosya yoksa boş başlar.
func Open(dataDir string) (*Store, error) {
	dir := filepath.Join(dataDir, "db")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	os.Chmod(dir, 0o700)
	box, err := crypt.OpenBox(dataDir)
	if err != nil {
		return nil, fmt.Errorf("gizli anahtar açılamadı: %v", err)
	}
	s := &Store{dir: dir, path: filepath.Join(dir, "connections.json"), box: box}
	b, err := os.ReadFile(s.path)
	if err == nil {
		if err := json.Unmarshal(b, &s.d); err != nil {
			return nil, fmt.Errorf("%s okunamadı: %v", s.path, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(s.d, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// List bağlantıları ada göre sıralı döner.
func (s *Store) List() []Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Conn, 0, len(s.d.Connections))
	for _, r := range s.d.Connections {
		out = append(out, r.Conn)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// Get tek bağlantı (şifresiz).
func (s *Store) Get(id string) (Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.d.Connections {
		if r.ID == id {
			return r.Conn, nil
		}
	}
	return Conn{}, ErrNotFound
}

// Params bağlantı + çözülmüş şifre.
func (s *Store) Params(id string) (Params, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.d.Connections {
		if r.ID == id {
			p := Params{Conn: r.Conn}
			if r.PasswordEnc != "" {
				pw, err := s.box.Open(r.PasswordEnc)
				if err != nil {
					return Params{}, err
				}
				p.Password = pw
			}
			return p, nil
		}
	}
	return Params{}, ErrNotFound
}

// Normalize girdiyi doğrular ve varsayılanları uygular.
func Normalize(in Input) (Params, error) {
	var p Params
	p.Name = strings.TrimSpace(in.Name)
	p.Engine = strings.ToLower(strings.TrimSpace(in.Engine))
	p.Host = strings.TrimSpace(in.Host)
	p.Port = in.Port
	p.User = strings.TrimSpace(in.User)
	p.Database = strings.TrimSpace(in.Database)
	p.TLS = strings.ToLower(strings.TrimSpace(in.TLS))
	p.ReadOnly = in.ReadOnly
	p.Password = in.Password
	switch p.Engine {
	case MySQL, MariaDB, Postgres:
	default:
		return p, errors.New("motor mysql, mariadb veya postgres olmalı")
	}
	if p.Name == "" {
		p.Name = p.Host
	}
	if len(p.Name) > 100 || hasControl(p.Name) {
		return p, errors.New("ad en fazla 100 karakter olmalı")
	}
	if p.Host == "" || len(p.Host) > 255 || strings.ContainsFunc(p.Host, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '?' || r == '#' || r == '@'
	}) {
		return p, errors.New("geçersiz sunucu adresi")
	}
	if strings.HasPrefix(p.Host, "-") {
		return p, errors.New("geçersiz sunucu adresi")
	}
	if p.Port == 0 {
		if p.Engine == Postgres {
			p.Port = 5432
		} else {
			p.Port = 3306
		}
	}
	if p.Port < 1 || p.Port > 65535 {
		return p, errors.New("port 1-65535 arasında olmalı")
	}
	if p.User == "" || len(p.User) > 128 || hasControl(p.User) {
		return p, errors.New("kullanıcı adı gerekli (en fazla 128 karakter)")
	}
	if len(p.Database) > 128 || hasControl(p.Database) {
		return p, errors.New("veritabanı adı en fazla 128 karakter olmalı")
	}
	if len(p.Password) > 1024 || strings.ContainsAny(p.Password, "\x00") {
		return p, errors.New("geçersiz şifre")
	}
	if p.TLS == "" {
		p.TLS = TLSPrefer
	}
	switch p.TLS {
	case TLSOff, TLSPrefer, TLSRequire, TLSVerify:
	default:
		return p, errors.New("TLS modu off, prefer, require veya verify olmalı")
	}
	return p, nil
}

func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }

// Create yeni bağlantı kaydeder.
func (s *Store) Create(in Input) (Conn, error) {
	p, err := Normalize(in)
	if err != nil {
		return Conn{}, err
	}
	enc := ""
	if p.Password != "" {
		if enc, err = s.box.Seal(p.Password); err != nil {
			return Conn{}, err
		}
	}
	now := time.Now().Unix()
	p.ID, p.CreatedAt, p.UpdatedAt, p.PasswordSet = newID(), now, now, enc != ""
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.d.Connections) >= 200 {
		return Conn{}, errors.New("en fazla 200 bağlantı kaydedilebilir")
	}
	s.d.Connections = append(s.d.Connections, record{Conn: p.Conn, PasswordEnc: enc})
	if err := s.saveLocked(); err != nil {
		s.d.Connections = s.d.Connections[:len(s.d.Connections)-1]
		return Conn{}, err
	}
	return p.Conn, nil
}

// ErrPasswordNeeded sunucu değiştiğinde kayıtlı şifre yeni adrese gönderilmez.
var ErrPasswordNeeded = errors.New("sunucu, port veya motor değiştiği için şifreyi yeniden girin (kayıtlı şifre yeni adrese gönderilmez)")

// ErrPasswordNeededTLS TLS zayıflatıldığında kayıtlı şifre daha az korunan bağlantıyla gönderilmez.
var ErrPasswordNeededTLS = errors.New("TLS modu zayıflatıldığı için şifreyi yeniden girin (kayıtlı şifre daha az güvenli bağlantıyla gönderilmez)")

// tlsStrength TLS modlarının güvenlik sırası (off < prefer < require < verify).
func tlsStrength(mode string) int {
	switch mode {
	case TLSOff:
		return 0
	case TLSPrefer:
		return 1
	case TLSRequire:
		return 2
	case TLSVerify:
		return 3
	}
	return 0
}

// Merge kayıtlı bağlantıyla girdiyi birleştirir: boş şifre = mevcut şifre.
// Sunucu/port/motor değiştiyse ErrPasswordNeeded, TLS modu zayıfladıysa
// ErrPasswordNeededTLS döner (yeni şifre verilmemişse; TLS güçlendirmek serbest).
func Merge(old Params, in Input) (Params, error) {
	p, err := Normalize(in)
	if err != nil {
		return p, err
	}
	if p.Password == "" && old.Password != "" {
		if !strings.EqualFold(p.Host, old.Host) || p.Port != old.Port || p.Engine != old.Engine {
			return p, ErrPasswordNeeded
		}
		if tlsStrength(p.TLS) < tlsStrength(old.TLS) {
			return p, ErrPasswordNeededTLS
		}
		p.Password = old.Password
	}
	p.ID, p.CreatedAt = old.ID, old.CreatedAt
	return p, nil
}

// Update bağlantıyı düzenler; boş şifre mevcut şifreyi korur.
func (s *Store) Update(id string, in Input) (Conn, error) {
	old, err := s.Params(id)
	if err != nil {
		return Conn{}, err
	}
	p, err := Merge(old, in)
	if err != nil {
		return Conn{}, err
	}
	enc := ""
	if p.Password != "" {
		if enc, err = s.box.Seal(p.Password); err != nil {
			return Conn{}, err
		}
	}
	p.UpdatedAt, p.PasswordSet = time.Now().Unix(), enc != ""
	s.mu.Lock()
	found := false
	var prev record
	idx := 0
	for i := range s.d.Connections {
		if s.d.Connections[i].ID == id {
			prev, idx, found = s.d.Connections[i], i, true
			s.d.Connections[i] = record{Conn: p.Conn, PasswordEnc: enc}
		}
	}
	if !found {
		s.mu.Unlock()
		return Conn{}, ErrNotFound
	}
	if err := s.saveLocked(); err != nil {
		s.d.Connections[idx] = prev
		s.mu.Unlock()
		return Conn{}, err
	}
	s.mu.Unlock()
	if s.OnChange != nil {
		s.OnChange(id)
	}
	return p.Conn, nil
}

// Delete bağlantıyı siler.
func (s *Store) Delete(id string) (Conn, error) {
	s.mu.Lock()
	var del Conn
	keep := s.d.Connections[:0:0]
	for _, r := range s.d.Connections {
		if r.ID == id {
			del = r.Conn
			continue
		}
		keep = append(keep, r)
	}
	if del.ID == "" {
		s.mu.Unlock()
		return Conn{}, ErrNotFound
	}
	prev := s.d.Connections
	s.d.Connections = keep
	if err := s.saveLocked(); err != nil {
		s.d.Connections = prev
		s.mu.Unlock()
		return Conn{}, err
	}
	s.mu.Unlock()
	if s.OnChange != nil {
		s.OnChange(id)
	}
	return del, nil
}
