package dbconn

import (
	"crypto/tls"
	"database/sql"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// ConnectTimeout bağlantı kurma zaman aşımı.
const ConnectTimeout = 8 * time.Second

// DefaultDB motor için varsayılan veritabanı adı ("" = MySQL'de seçili veritabanı yok).
func DefaultDB(p Params) string {
	if p.Database != "" {
		return p.Database
	}
	if p.Engine == Postgres {
		return "postgres"
	}
	return ""
}

// MySQLConfig sürücü ayarı (şifre dahil; asla loglanmaz).
func MySQLConfig(p Params, db string) *mysql.Config {
	c := mysql.NewConfig()
	c.User = p.User
	c.Passwd = p.Password
	c.Net = "tcp"
	c.Addr = net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	c.DBName = db
	c.Timeout = ConnectTimeout
	c.ClientFoundRows = true // UPDATE'te değişmeyen ama eşleşen satır da sayılır
	c.MultiStatements = false
	c.InterpolateParams = false
	c.ParseTime = false // tarihler veritabanının döndürdüğü metin olarak kalır
	switch p.TLS {
	case TLSPrefer:
		c.TLSConfig = "preferred" // sunucu destekliyorsa TLS (doğrulamasız), yoksa düz
	case TLSRequire:
		c.TLS = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
	case TLSVerify:
		c.TLS = &tls.Config{ServerName: p.Host, MinVersion: tls.VersionTLS12}
	}
	return c
}

// pgQuote libpq anahtar=değer biçimi için değeri tırnaklar.
func pgQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s + "'"
}

// PGSSLMode TLS modunun libpq karşılığı.
func PGSSLMode(t string) string {
	switch t {
	case TLSOff:
		return "disable"
	case TLSRequire:
		return "require"
	case TLSVerify:
		return "verify-full"
	}
	return "prefer"
}

// PGConfig pgx bağlantı ayarı.
func PGConfig(p Params, db string) (*pgx.ConnConfig, error) {
	if db == "" {
		db = DefaultDB(p)
	}
	dsn := strings.Join([]string{
		"host=" + pgQuote(p.Host),
		"port=" + strconv.Itoa(p.Port),
		"user=" + pgQuote(p.User),
		"password=" + pgQuote(p.Password),
		"dbname=" + pgQuote(db),
		"sslmode=" + PGSSLMode(p.TLS),
		"connect_timeout=" + strconv.Itoa(int(ConnectTimeout/time.Second)),
		"application_name=kokpit",
	}, " ")
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	// Hazır ifade önbelleği yok: kullanıcı tabloyu değiştirince eski plan sorunu çıkmaz.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	return cfg, nil
}

// OpenDB yeni (havuzsuz ayarlı) *sql.DB açar; bağlantıyı ilk kullanımda kurar.
func OpenDB(p Params, db string) (*sql.DB, error) {
	if p.Engine == Postgres {
		cfg, err := PGConfig(p, db)
		if err != nil {
			return nil, err
		}
		return stdlib.OpenDB(*cfg), nil
	}
	if db == "" {
		db = p.Database
	}
	conn, err := mysql.NewConnector(MySQLConfig(p, db))
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(conn), nil
}

type poolEntry struct {
	db       *sql.DB
	p        Params
	lastUsed time.Time
}

// Pools bağlantı (ve veritabanı) başına küçük *sql.DB havuzları.
type Pools struct {
	st   *Store
	mu   sync.Mutex
	m    map[string]*poolEntry
	stop chan struct{}
	once sync.Once
}

const (
	maxPools    = 64
	poolIdleTTL = 10 * time.Minute
)

// NewPools havuz yöneticisi; Store değişince ilgili havuzları kapatır.
func NewPools(st *Store) *Pools {
	ps := &Pools{st: st, m: map[string]*poolEntry{}, stop: make(chan struct{})}
	prev := st.OnChange
	st.OnChange = func(id string) {
		if prev != nil {
			prev(id)
		}
		ps.Drop(id)
	}
	go ps.evictLoop()
	return ps
}

func poolKey(id, db string) string { return id + "\x00" + db }

// Get bağlantı id'si ve veritabanı için havuz döner ("" = bağlantının varsayılanı).
func (ps *Pools) Get(id, db string) (*sql.DB, Params, error) {
	p, err := ps.st.Params(id)
	if err != nil {
		return nil, Params{}, err
	}
	if db == "" {
		db = DefaultDB(p)
	}
	k := poolKey(id, db)
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if e, ok := ps.m[k]; ok {
		e.lastUsed = time.Now()
		return e.db, e.p, nil
	}
	d, err := OpenDB(p, db)
	if err != nil {
		return nil, Params{}, err
	}
	d.SetMaxOpenConns(3)
	d.SetMaxIdleConns(1)
	d.SetConnMaxIdleTime(3 * time.Minute)
	d.SetConnMaxLifetime(30 * time.Minute)
	if len(ps.m) >= maxPools {
		ps.evictOldestLocked()
	}
	ps.m[k] = &poolEntry{db: d, p: p, lastUsed: time.Now()}
	return d, p, nil
}

func (ps *Pools) evictOldestLocked() {
	var ok string
	var t time.Time
	for k, e := range ps.m {
		if ok == "" || e.lastUsed.Before(t) {
			ok, t = k, e.lastUsed
		}
	}
	if ok != "" {
		ps.m[ok].db.Close()
		delete(ps.m, ok)
	}
}

// Drop bağlantının tüm havuzlarını kapatır.
func (ps *Pools) Drop(id string) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for k, e := range ps.m {
		if strings.HasPrefix(k, id+"\x00") {
			e.db.Close()
			delete(ps.m, k)
		}
	}
}

// Len açık havuz sayısı (test için).
func (ps *Pools) Len() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.m)
}

func (ps *Pools) evictLoop() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ps.stop:
			return
		case <-t.C:
			ps.evictIdle(poolIdleTTL)
		}
	}
}

func (ps *Pools) evictIdle(ttl time.Duration) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for k, e := range ps.m {
		if time.Since(e.lastUsed) > ttl && e.db.Stats().InUse == 0 {
			e.db.Close()
			delete(ps.m, k)
		}
	}
}

// Close tüm havuzları kapatır.
func (ps *Pools) Close() {
	ps.once.Do(func() { close(ps.stop) })
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for k, e := range ps.m {
		e.db.Close()
		delete(ps.m, k)
	}
}
