package dbapp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// HistEntry sorgu geçmişi öğesi.
type HistEntry struct {
	SQL        string `json:"sql"`
	DB         string `json:"db"`
	At         int64  `json:"at"`
	DurationMs int64  `json:"durationMs"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	By         string `json:"by,omitempty"` // 0.7: sorguyu çalıştıran kullanıcı
}

// Saved kayıtlı sorgu.
type Saved struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	SQL       string `json:"sql"`
	DB        string `json:"db,omitempty"`
	CreatedAt int64  `json:"createdAt"`
}

type histFile struct {
	History []HistEntry `json:"history"` // eskiden yeniye
	Saved   []Saved     `json:"saved"`
}

const (
	maxHistory  = 100
	maxSaved    = 500
	maxHistSQL  = 20000
	maxSavedSQL = 200000
)

// histStore bağlantı başına geçmiş ve kayıtlı sorgular (db/hist-<id>.json, 0600).
// Bağlantı şifresi hiçbir zaman yazılmaz; SQL'deki şifre değişmezleri gizlenir.
type histStore struct {
	mu    sync.Mutex
	dir   string
	cache map[string]*histFile
}

func newHistStore(dir string) *histStore {
	return &histStore{dir: dir, cache: map[string]*histFile{}}
}

func (h *histStore) path(id string) string { return filepath.Join(h.dir, "hist-"+id+".json") }

func safeID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (h *histStore) loadLocked(id string) *histFile {
	if f, ok := h.cache[id]; ok {
		return f
	}
	f := &histFile{}
	if b, err := os.ReadFile(h.path(id)); err == nil {
		json.Unmarshal(b, f)
	}
	h.cache[id] = f
	return f
}

func (h *histStore) saveLocked(id string, f *histFile) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	tmp := h.path(id) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, h.path(id))
}

func (h *histStore) add(id string, e HistEntry) {
	if !safeID(id) {
		return
	}
	e.SQL = Truncate(Redact(e.SQL), maxHistSQL)
	e.Error = Truncate(e.Error, 1000)
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.loadLocked(id)
	f.History = append(f.History, e)
	if len(f.History) > maxHistory {
		f.History = append([]HistEntry(nil), f.History[len(f.History)-maxHistory:]...)
	}
	h.saveLocked(id, f)
}

func (h *histStore) list(id string) []HistEntry {
	out := []HistEntry{}
	if !safeID(id) {
		return out
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.loadLocked(id)
	for i := len(f.History) - 1; i >= 0; i-- {
		out = append(out, f.History[i])
	}
	return out
}

func (h *histStore) saved(id string) []Saved {
	out := []Saved{}
	if !safeID(id) {
		return out
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return append(out, h.loadLocked(id).Saved...)
}

func (h *histStore) addSaved(id string, s Saved) (Saved, error) {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" || len([]rune(s.Name)) > 200 {
		return Saved{}, userErr(400, "ad gerekli (en fazla 200 karakter)")
	}
	if strings.TrimSpace(s.SQL) == "" || len(s.SQL) > maxSavedSQL {
		return Saved{}, userErr(400, "SQL gerekli (en fazla 200 KB)")
	}
	if !safeID(id) {
		return Saved{}, errors.New("geçersiz bağlantı")
	}
	b := make([]byte, 6)
	rand.Read(b)
	s.ID, s.CreatedAt = hex.EncodeToString(b), time.Now().Unix()
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.loadLocked(id)
	if len(f.Saved) >= maxSaved {
		return Saved{}, userErr(400, "en fazla 500 kayıtlı sorgu")
	}
	f.Saved = append(f.Saved, s)
	if err := h.saveLocked(id, f); err != nil {
		f.Saved = f.Saved[:len(f.Saved)-1]
		return Saved{}, err
	}
	return s, nil
}

func (h *histStore) deleteSaved(id, sid string) error {
	if !safeID(id) {
		return userErr(404, "bulunamadı")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.loadLocked(id)
	for i, s := range f.Saved {
		if s.ID == sid {
			f.Saved = append(f.Saved[:i:i], f.Saved[i+1:]...)
			return h.saveLocked(id, f)
		}
	}
	return userErr(404, "Kayıtlı sorgu bulunamadı")
}

func (h *histStore) remove(id string) {
	if !safeID(id) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.cache, id)
	os.Remove(h.path(id))
}

// History bağlantının sorgu geçmişi (yeniden eskiye).
func (a *App) History(id string) ([]HistEntry, error) {
	if _, err := a.St.Get(id); err != nil {
		return nil, err
	}
	return a.hist.list(id), nil
}

// SavedList kayıtlı sorgular.
func (a *App) SavedList(id string) ([]Saved, error) {
	if _, err := a.St.Get(id); err != nil {
		return nil, err
	}
	return a.hist.saved(id), nil
}

// AddSaved sorgu kaydeder.
func (a *App) AddSaved(id string, s Saved) (Saved, error) {
	if _, err := a.St.Get(id); err != nil {
		return Saved{}, err
	}
	return a.hist.addSaved(id, s)
}

// DeleteSaved kayıtlı sorguyu siler.
func (a *App) DeleteSaved(id, sid string) error {
	if _, err := a.St.Get(id); err != nil {
		return err
	}
	return a.hist.deleteSaved(id, sid)
}
