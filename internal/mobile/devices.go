// Package mobile Kokpit Mobil'in kayıtlı cihazlarını tutar. Cihaz, şifre ve 2FA ile bir
// kez kaydedilir; sonra uzun ömürlü ama tek tek iptal edilebilir bir anahtarla bağlanır.
package mobile

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/yanki"
)

const (
	// Idle bu kadar süre hiç bağlanmayan cihazın kaydı düşer.
	Idle = 180 * 24 * time.Hour
	// MaxPerUser kullanıcı başına en fazla cihaz.
	MaxPerUser = 10
	saveEvery  = time.Minute
)

// ErrTooMany kullanıcının cihaz sayısı dolu.
var ErrTooMany = errors.New("en fazla 10 cihaz kaydedilebilir; kullanmadığın bir cihazı kaldır")

// Device kayıtlı bir telefon. Zamanlar Unix saniyesi.
type Device struct {
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	Name      string `json:"name"`
	TokenHash string `json:"tokenHash"`
	Identity  string `json:"identity"` // Yankı açık kimliği, onaltılık
	CreatedAt int64  `json:"createdAt"`
	LastSeen  int64  `json:"lastSeen"`
	LastSync  int64  `json:"lastSync"` // en son sohbetleri alma zamanı
	IP        string `json:"ip"`
}

// Registry kayıtlı cihazlar; dosya: cihazlar.json (0600).
type Registry struct {
	// Server sunucunun Yankı kimliği: internetten yazılan mesajları telefonlara imzalar.
	Server *yanki.Identity
	Now    func() time.Time

	path string
	mu   sync.Mutex
	list map[string]*Device // TokenHash → cihaz
	last time.Time
}

// Open kayıtları ve sunucu kimliğini okur, yoksa oluşturur.
func Open(dir string) (*Registry, error) {
	r := &Registry{Now: time.Now, path: filepath.Join(dir, "cihazlar.json"), list: map[string]*Device{}}
	var err error
	if r.Server, err = loadIdentity(filepath.Join(dir, "yanki-kimlik")); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	var l []*Device
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	for _, d := range l {
		r.list[d.TokenHash] = d
	}
	return r, nil
}

func loadIdentity(path string) (*yanki.Identity, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		id, err := yanki.NewIdentity()
		if err != nil {
			return nil, err
		}
		return id, writeFile(path, []byte(base64.StdEncoding.EncodeToString(id.Export())))
	}
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(string(b))
	if err != nil {
		return nil, err
	}
	return yanki.ImportIdentity(raw)
}

func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (r *Registry) save() error {
	l := make([]*Device, 0, len(r.list))
	for _, d := range r.list {
		l = append(l, d)
	}
	sort.Slice(l, func(i, j int) bool { return l[i].ID < l[j].ID })
	b, err := json.MarshalIndent(l, "", " ")
	if err != nil {
		return err
	}
	r.last = r.Now()
	return writeFile(r.path, b)
}

func hash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Enroll cihazı kaydeder ve anahtarını döner (bir daha gösterilmez). Aynı telefon yeniden
// kaydedilirse eski kaydı silinir; bir telefon aynı anda tek hesaba bağlıdır.
func (r *Registry) Enroll(userID, name, ip string, identity yanki.Public) (token string, d Device, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	var old []string
	for k, x := range r.list {
		if x.Identity == identity.String() {
			old = append(old, k)
		} else if x.UserID == userID {
			n++
		}
	}
	if n >= MaxPerUser {
		return "", d, ErrTooMany
	}
	for _, k := range old {
		delete(r.list, k)
	}
	now := r.Now().Unix()
	token = random(32)
	d = Device{ID: random(8), UserID: userID, Name: name, TokenHash: hash(token), Identity: identity.String(), CreatedAt: now, LastSeen: now, IP: ip}
	r.list[d.TokenHash] = &d
	return token, d, r.save()
}

// Find anahtarın sahibi cihaz. Uzun süre kullanılmamış kayıt geçersizdir.
func (r *Registry) Find(token string) (Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.list[hash(token)]
	if d == nil || r.Now().Unix()-d.LastSeen > int64(Idle.Seconds()) {
		return Device{}, false
	}
	return *d, true
}

// Touch son görülme (ve synced ise son eşitleme) zamanını ilerletir. Dosya en sık dakikada
// bir yazılır; en kötü ihtimalle bir dakikalık bilgi kaybolur.
func (r *Registry) Touch(id, ip string, synced bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.list {
		if d.ID != id {
			continue
		}
		now := r.Now()
		d.LastSeen, d.IP = now.Unix(), ip
		if synced {
			d.LastSync = now.Unix()
		}
		if now.Sub(r.last) >= saveEvery {
			r.save()
		}
	}
}

// List kullanıcının cihazları (yeniden eskiye).
func (r *Registry) List(userID string) []Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Device{}
	for _, d := range r.list {
		if d.UserID == userID {
			out = append(out, *d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// ByUser bütün cihazlar, kullanıcı kimliğine göre.
func (r *Registry) ByUser() map[string][]Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string][]Device{}
	for _, d := range r.list {
		out[d.UserID] = append(out[d.UserID], *d)
	}
	return out
}

// Has kullanıcının bu cihazı hâlâ kayıtlı mı?
func (r *Registry) Has(userID, id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.list {
		if d.ID == id && d.UserID == userID {
			return true
		}
	}
	return false
}

// Any kayıtlı cihaz var mı?
func (r *Registry) Any() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.list) > 0
}

// Remove kullanıcının bir cihazını iptal eder.
func (r *Registry) Remove(userID, id string) (bool, error) {
	return r.remove(func(d *Device) bool { return d.UserID == userID && d.ID == id })
}

// ForgetUser kullanıcının bütün cihazlarını iptal eder.
func (r *Registry) ForgetUser(userID string) (bool, error) {
	return r.remove(func(d *Device) bool { return d.UserID == userID })
}

func (r *Registry) remove(match func(*Device) bool) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := false
	for k, d := range r.list {
		if match(d) {
			delete(r.list, k)
			found = true
		}
	}
	if !found {
		return false, nil
	}
	return true, r.save()
}
