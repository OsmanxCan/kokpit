package dbapp

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/http"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
)

// Error HTTP durum kodlu kullanıcı hatası.
type Error struct {
	Code int
	Msg  string
	Hint string
}

func (e *Error) Error() string { return e.Msg }

func userErr(code int, msg string) error { return &Error{Code: code, Msg: msg} }

// ErrReadOnly sadece okuma bağlantısında yazma denemesi.
var ErrReadOnly = &Error{Code: http.StatusBadRequest, Msg: "Bu bağlantı sadece okuma modunda; değişiklik yapılamaz"}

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

// App Database uygulaması.
type App struct {
	St    *dbconn.Store
	Pools *dbconn.Pools
	hist  *histStore
}

// New veri klasöründen uygulamayı açar.
func New(dataDir string) (*App, error) {
	st, err := dbconn.Open(dataDir)
	if err != nil {
		return nil, err
	}
	a := &App{St: st, hist: newHistStore(st.Dir())}
	a.Pools = dbconn.NewPools(st)
	prev := st.OnChange
	st.OnChange = func(id string) {
		if prev != nil {
			prev(id)
		}
		if _, err := st.Get(id); errors.Is(err, dbconn.ErrNotFound) {
			a.hist.remove(id)
		}
	}
	return a, nil
}

// Close havuzları kapatır.
func (a *App) Close() { a.Pools.Close() }

// target bir isteğin hedefi: bağlantı, havuz ve doğrulanmış veritabanı adı.
type target struct {
	p  dbconn.Params
	db *sql.DB
	// name doğrulanmış veritabanı adı (MySQL'de "" olabilir: seçili veritabanı yok)
	name string
	pg   bool
}

func (t *target) q(id string) string { return QuoteIdent(id, t.pg) }

// open bağlantıyı ve veritabanını çözer; varsayılan dışındaki veritabanı adının
// sunucuda gerçekten var olduğunu kontrol eder.
func (a *App) open(ctx context.Context, id, db string) (*target, error) {
	p, err := a.St.Params(id)
	if err != nil {
		return nil, err
	}
	t := &target{p: p, pg: p.Engine == dbconn.Postgres}
	def := dbconn.DefaultDB(p)
	if db == "" {
		db = def
	}
	if db != "" && !validIdent(db) {
		return nil, userErr(400, "geçersiz veritabanı adı")
	}
	base, _, err := a.Pools.Get(id, "")
	if err != nil {
		return nil, err
	}
	if db != def {
		var one int
		q := "SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?"
		if t.pg {
			q = "SELECT 1 FROM pg_database WHERE datname = $1 AND datallowconn AND NOT datistemplate"
		}
		if err := base.QueryRowContext(ctx, q, db).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, userErr(404, "Veritabanı bulunamadı: "+db)
			}
			return nil, err
		}
	}
	t.name = db
	t.db = base
	if t.pg && db != def {
		if t.db, _, err = a.Pools.Get(id, db); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// discard bağlantıyı havuza geri vermeden kapatır (oturum durumu sızmasın).
func discard(c *sql.Conn) {
	c.Raw(func(any) error { return driver.ErrBadConn })
	c.Close()
}

// querier *sql.DB, *sql.Tx ve *sql.Conn ortak arayüzü.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// reader satır okumak için sorgulayıcı: sadece okuma bağlantılarında salt okunur işlem.
func (t *target) reader(ctx context.Context) (querier, func(), error) {
	if !t.p.ReadOnly {
		return t.db, func() {}, nil
	}
	tx, err := t.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	return tx, func() { tx.Rollback() }, nil
}
