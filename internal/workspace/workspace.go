// Package workspace çalışma alanı veritabanını yönetir: Database uygulamasındaki
// bağlantılardan biri seçilir, Kokpit tablolarını (kokpit_ önekli) kurar ve
// sürüm sürüm günceller (migration). Veritabanına ulaşılamadığında hiçbir şeyi
// bloklamaz: giriş ve sunucu paneli Kokpit'in kendi veri klasöründen çalışır.
package workspace

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbapp"
	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/settings"
)

// Error HTTP durum kodlu kullanıcı hatası.
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func userErr(code int, msg string) error { return &Error{Code: code, Msg: msg} }

// ErrNotReady çalışma alanı kapalı veya veritabanı hazır değil.
var ErrNotReady = &Error{Code: http.StatusServiceUnavailable, Msg: "Çalışma alanı veritabanı hazır değil veya ulaşılamıyor"}

// ErrConnInUse çalışma alanı bağlantısı silinmek istendiğinde.
var ErrConnInUse = &Error{Code: http.StatusConflict, Msg: "Bu bağlantı çalışma alanı veritabanı olarak kullanılıyor; önce Ayarlar'dan çalışma alanı veritabanını değiştirin"}

// StatusOf hatanın HTTP kodu.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if errors.Is(err, dbconn.ErrNotFound) {
		return http.StatusNotFound
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadRequest
}

// Status çalışma alanı veritabanının durumu (API: status alanı).
type Status struct {
	Ready     bool   `json:"ready"`
	Engine    string `json:"engine,omitempty"`
	Version   string `json:"version,omitempty"`
	Migration int    `json:"migration"`
	Latest    int    `json:"latest"`
	Error     string `json:"error,omitempty"`
}

const (
	cacheTTL     = 10 * time.Second
	checkTimeout = 5 * time.Second
)

type cacheEntry struct {
	conn string
	st   Status
	at   time.Time
}

// Manager çalışma alanı veritabanı yöneticisi.
type Manager struct {
	// OnNotify, nil değilse, panel içi bildirim eklenince çağrılır (telefon bildirimi için;
	// kullanıcı kimliği, tür, başlık, metin, bağlantı).
	OnNotify func(user, kind, title, body, link string)

	st    *dbconn.Store
	pools *dbconn.Pools
	set   *settings.Store
	now   func() time.Time

	mu       sync.Mutex
	c        *cacheEntry
	inflight chan struct{}
	gen      uint64                   // Invalidate'te artar: o sırada süren kontrolün sonucu eski sayılır
	users    func() map[string]string // kullanıcı adı → kimlik (SetUserDirectory)

	setupMu sync.Mutex
}

// New Database uygulamasının bağlantı kayıtları ve havuzlarıyla yönetici oluşturur.
// Havuzlar Database uygulamasıyla ortaktır (bağlantı başına en fazla 3 bağlantı).
func New(st *dbconn.Store, pools *dbconn.Pools, set *settings.Store) *Manager {
	m := &Manager{st: st, pools: pools, set: set, now: time.Now}
	prev := st.OnChange
	st.OnChange = func(id string) {
		if prev != nil {
			prev(id)
		}
		if id == m.connID() {
			m.Invalidate()
		}
	}
	m.mu.Lock()
	m.kick(m.connID()) // açılışta durumu arka planda öğren
	m.mu.Unlock()
	return m
}

func (m *Manager) cfg() settings.Workspace { return m.set.Get().Workspace }
func (m *Manager) connID() string          { return m.cfg().ConnID }

// Config ayarlardaki çalışma alanı seçimi.
func (m *Manager) Config() (enabled bool, connID string) {
	w := m.cfg()
	return w.Enabled, w.ConnID
}

// Conn bağlantı kaydı (denetim kayıtları için ad).
func (m *Manager) Conn(id string) (dbconn.Conn, error) { return m.st.Get(id) }

// ConnInUse bağlantı çalışma alanı veritabanı olarak seçili mi? (silmeyi engellemek için)
func (m *Manager) ConnInUse(id string) bool {
	return id != "" && id == m.connID()
}

// Invalidate önbelleği eskitir; sonraki Status yeniden kontrol eder.
func (m *Manager) Invalidate() {
	m.mu.Lock()
	m.gen++
	if m.c != nil {
		m.c.at = time.Time{}
	}
	m.mu.Unlock()
}

// kick arka planda durum kontrolü başlatır (mu tutulurken çağrılır).
func (m *Manager) kick(conn string) chan struct{} {
	if m.inflight != nil {
		return m.inflight
	}
	ch := make(chan struct{})
	m.inflight = ch
	gen := m.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		st := m.check(ctx, conn)
		cancel()
		m.mu.Lock()
		at := m.now()
		if gen != m.gen { // kontrol sürerken bağlantı değişti: sonuç eski
			at = time.Time{}
		}
		m.c = &cacheEntry{conn: conn, st: st, at: at}
		m.inflight = nil
		m.mu.Unlock()
		close(ch)
	}()
	return ch
}

func (m *Manager) freshLocked(conn string) bool {
	return m.c != nil && m.c.conn == conn && m.now().Sub(m.c.at) < cacheTTL
}

// Status güncel durumu döner (~10 sn önbellekli). Gerekirse kontrolü bekler.
func (m *Manager) Status(ctx context.Context) Status {
	conn := m.connID()
	for i := 0; i < 3; i++ {
		m.mu.Lock()
		if m.freshLocked(conn) {
			st := m.c.st
			m.mu.Unlock()
			return st
		}
		ch := m.kick(conn)
		m.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return Status{Latest: Latest(), Error: "Durum alınamadı: zaman aşımı"}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.c != nil && m.c.conn == conn {
		return m.c.st
	}
	return Status{Latest: Latest(), Error: "Durum alınamadı"}
}

// cachedReady önbellekteki hazır bilgisi; eskiyse arka planda yeniler, beklemez.
func (m *Manager) cachedReady(conn string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.freshLocked(conn) {
		m.kick(conn)
	}
	return m.c != nil && m.c.conn == conn && m.c.st.Ready
}

// Info /api/auth/me için ucuz özet: hiçbir zaman veritabanını beklemez.
func (m *Manager) Info() (enabled bool, ready bool) {
	w := m.cfg()
	if w.ConnID == "" {
		return w.Enabled, false
	}
	return w.Enabled, m.cachedReady(w.ConnID)
}

// markDown sorgu hatasında önbelleği "hazır değil" yapar; 10 sn boyunca
// istekler veritabanını beklemeden boş döner.
func (m *Manager) markDown(conn string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{Latest: Latest(), Error: "Veritabanına ulaşılamadı: " + err.Error()}
	if m.c != nil && m.c.conn == conn {
		st.Engine, st.Version, st.Migration = m.c.st.Engine, m.c.st.Version, m.c.st.Migration
	}
	m.c = &cacheEntry{conn: conn, st: st, at: m.now()}
}

func connErr(prefix string, err error, p dbconn.Params) string {
	msg := prefix + err.Error()
	if h := dbapp.Hint(err, p); h != "" {
		msg += " · " + h
	}
	return msg
}

// check veritabanına bağlanıp sürümü ve migration durumunu okur.
func (m *Manager) check(ctx context.Context, conn string) Status {
	st := Status{Latest: Latest()}
	if conn == "" {
		st.Error = "Çalışma alanı veritabanı seçilmedi"
		return st
	}
	var p dbconn.Params
	err := m.withDB(ctx, conn, func(db *sql.DB, pp dbconn.Params) error {
		p = pp
		st.Engine = p.Engine
		pg := p.Engine == dbconn.Postgres
		q := "SELECT VERSION()"
		if pg {
			q = "SHOW server_version"
		}
		if err := db.QueryRowContext(ctx, q).Scan(&st.Version); err != nil {
			return err
		}
		v, err := currentVersion(ctx, db, pg)
		st.Migration = v
		return err
	})
	switch {
	case errors.Is(err, dbconn.ErrNotFound):
		st.Error = "Çalışma alanı bağlantısı bulunamadı (silinmiş olabilir)"
	case err != nil:
		st.Error = connErr("Veritabanına ulaşılamadı: ", err, p)
	case st.Migration > st.Latest:
		st.Error = errNewer(st.Migration, st.Latest).Error()
	case st.Migration < st.Latest:
		st.Error = "Kokpit tabloları kurulmamış veya güncel değil; kurulumu çalıştırın"
	default:
		st.Ready = true
	}
	return st
}

// withDB bağlantının havuzunu alır; havuz bu sırada kapatıldıysa bir kez yeniden dener.
func (m *Manager) withDB(ctx context.Context, conn string, fn func(*sql.DB, dbconn.Params) error) error {
	var err error
	for i := 0; i < 2; i++ {
		var db *sql.DB
		var p dbconn.Params
		if db, p, err = m.pools.Get(conn, ""); err != nil {
			return err
		}
		if err = fn(db, p); !isClosed(err) {
			return err
		}
	}
	return err
}

// Configure ayarları değiştirir (PUT /api/workspace). Veri asla silinmez.
// Açmak için bir bağlantı seçili olmalı; sadece okuma bağlantıları kabul edilmez.
func (m *Manager) Configure(enabled bool, connID string) (prev settings.Workspace, err error) {
	connID = strings.TrimSpace(connID)
	if enabled && connID == "" {
		return prev, userErr(400, "Çalışma alanını açmak için önce bir veritabanı bağlantısı seçin")
	}
	if connID != "" {
		c, err := m.st.Get(connID)
		if err != nil {
			return prev, userErr(404, "Bağlantı bulunamadı")
		}
		if c.ReadOnly {
			return prev, errReadOnly
		}
	}
	err = m.set.Update(func(s *settings.Settings) {
		prev = s.Workspace
		s.Workspace.Enabled = enabled
		s.Workspace.ConnID = connID
	})
	if prev.ConnID != connID {
		m.Invalidate()
	}
	return prev, err
}

var errReadOnly = userErr(400, "Sadece okuma modundaki bir bağlantı çalışma alanı veritabanı olamaz")

// SetupResult kurulum sonucu.
type SetupResult struct {
	PrevConnID string
	From, To   int // migration sürümü önce / sonra
}

const setupTimeout = 2 * time.Minute

// Setup bağlantıyı doğrular (tablo oluşturma yetkisi), migration'ları uygular ve
// bağlantıyı çalışma alanı veritabanı olarak kaydeder. Enabled değişmez.
// Tekrar çalıştırmak güvenlidir.
func (m *Manager) Setup(ctx context.Context, connID string) (SetupResult, error) {
	var res SetupResult
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	connID = strings.TrimSpace(connID)
	if connID == "" {
		return res, userErr(400, "Bağlantı seçin")
	}
	p, err := m.st.Params(connID)
	if err != nil {
		return res, userErr(404, "Bağlantı bulunamadı")
	}
	if p.ReadOnly {
		return res, errReadOnly
	}
	switch p.Engine {
	case dbconn.MySQL, dbconn.MariaDB, dbconn.Postgres:
	default:
		return res, userErr(400, "Desteklenmeyen veritabanı motoru")
	}
	if p.IsMySQL() && p.Database == "" {
		return res, userErr(400, "Bağlantıda bir veritabanı adı seçili olmalı: Kokpit tabloları o veritabanına kurulur")
	}
	pg := p.Engine == dbconn.Postgres
	err = m.withDB(ctx, connID, func(db *sql.DB, p dbconn.Params) error {
		var err error
		if err := db.PingContext(ctx); err != nil {
			return userErr(400, connErr("Veritabanına bağlanılamadı: ", err, p))
		}
		if res.From, err = currentVersion(ctx, db, pg); err != nil {
			return err
		}
		if res.From > Latest() {
			return errNewer(res.From, Latest())
		}
		if err := checkPrivileges(ctx, db, pg); err != nil {
			return err
		}
		res.To, err = migrate(ctx, db, pg, migrations, m.now, m.userDirectory())
		return err
	})
	if err != nil {
		var ue *Error
		if !errors.As(err, &ue) && !errors.Is(err, context.DeadlineExceeded) {
			err = userErr(400, err.Error())
		}
		m.Invalidate()
		return res, err
	}
	if err := m.set.Update(func(s *settings.Settings) {
		res.PrevConnID = s.Workspace.ConnID
		s.Workspace.ConnID = connID
	}); err != nil {
		return res, err
	}
	m.Invalidate()
	return res, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// checkPrivileges kullanıcının bu veritabanında tablo oluşturup kullanabildiğini
// geçici bir tabloyla (kokpit_yetki_testi_<rastgele>) dener; sonunda siler.
func checkPrivileges(ctx context.Context, db *sql.DB, pg bool) error {
	t := "kokpit_yetki_testi_" + randHex(6) // sadece onaltılık karakterler: güvenle yazılabilir
	create := "CREATE TABLE " + t + " (id INT NOT NULL PRIMARY KEY, v VARCHAR(20) NULL)"
	if !pg {
		create += mysqlTableOpts
	}
	steps := []struct{ what, sql string }{
		{"tablo oluşturma (CREATE)", create},
		{"satır ekleme (INSERT)", "INSERT INTO " + t + " (id, v) VALUES (1, 'a')"},
		{"güncelleme (UPDATE)", "UPDATE " + t + " SET v = 'b' WHERE id = 1"},
		{"okuma (SELECT)", ""},
		{"satır silme (DELETE)", "DELETE FROM " + t + " WHERE id = 1"},
		{"tablo değiştirme (ALTER)", "ALTER TABLE " + t + " ADD COLUMN w INT NULL"},
		{"indeks oluşturma (INDEX)", "CREATE INDEX " + t + "_w ON " + t + " (w)"},
		{"tablo silme (DROP)", "DROP TABLE " + t},
	}
	for i, s := range steps {
		var err error
		if s.sql == "" {
			var n int
			err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t).Scan(&n)
		} else {
			_, err = db.ExecContext(ctx, s.sql)
		}
		if err == nil {
			continue
		}
		msg := "Bağlantının kullanıcısı bu veritabanında gerekli yetkilere sahip değil: " + s.what + " başarısız (" + err.Error() + ")"
		if i > 0 && i < len(steps)-1 {
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, derr := db.ExecContext(cctx, "DROP TABLE IF EXISTS "+t)
			cancel()
			if derr != nil {
				msg += ". Deneme tablosu " + t + " silinemedi; elle silin"
			}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return userErr(400, msg)
	}
	return nil
}
