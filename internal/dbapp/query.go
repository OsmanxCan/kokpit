package dbapp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// QueryTimeout SQL editörü isteği başına zaman aşımı.
const QueryTimeout = 30 * time.Second

const (
	defaultMaxRows = 1000
	capMaxRows     = 10000
	maxStatements  = 500
)

// QueryReq SQL editörü isteği.
type QueryReq struct {
	DB      string `json:"db"`
	Schema  string `json:"schema"`
	SQL     string `json:"sql"`
	Confirm bool   `json:"confirm"`
	MaxRows int    `json:"maxRows"`
	// ForceReadOnly bağlantı sadece okuma olmasa da ifadeleri salt okunur işlemde çalıştırır
	// (sunucu katmanı "görüntüle" yetkili kullanıcılar için ayarlar; istemciden gelmez).
	ForceReadOnly bool `json:"-"`
	// By geçmiş kaydında sorguyu çalıştıran kullanıcı.
	By string `json:"-"`
}

// StmtResult tek ifadenin sonucu.
type StmtResult struct {
	Statement  string   `json:"statement"`
	Columns    []Column `json:"columns,omitempty"`
	Rows       *[][]any `json:"rows,omitempty"`
	Affected   *int64   `json:"affected,omitempty"`
	DurationMs int64    `json:"durationMs"`
	Truncated  bool     `json:"truncated"`
}

// QueryResp SQL editörü yanıtı.
type QueryResp struct {
	Results []StmtResult `json:"results"`
}

// NeedsConfirm tehlikeli ifadeler için onay isteği.
type NeedsConfirm struct {
	Reasons []string `json:"reasons"`
}

// QueryError sorgu hatası (konum ve kısmi sonuçlarla).
type QueryError struct {
	Msg       string       `json:"error"`
	Position  *int         `json:"position,omitempty"`
	Statement string       `json:"statement,omitempty"`
	Results   []StmtResult `json:"results,omitempty"`
}

func (e *QueryError) Error() string { return e.Msg }

// Analyze SQL metnini böler; onay nedenlerini ve denetim gereğini döner.
func Analyze(sqlText string, pg bool) (stmts []Stmt, dangers []string, audit bool) {
	stmts = Split(sqlText, pg)
	seen := map[string]bool{}
	for _, st := range stmts {
		for _, d := range Dangers(st) {
			if !seen[d] {
				seen[d] = true
				dangers = append(dangers, d)
			}
		}
		if !IsPureRead(st) {
			audit = true
		}
	}
	return
}

var myLineRe = regexp.MustCompile(`at line (\d+)\s*$`)

// errPosition hatanın gönderilen SQL içindeki konumu (0 tabanlı karakter).
func errPosition(full string, st Stmt, err error) *int {
	base := utf8.RuneCountInString(full[:st.Start])
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Position > 0 {
		p := base + int(pe.Position) - 1
		return &p
	}
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		if m := myLineRe.FindStringSubmatch(me.Message); m != nil {
			line, _ := strconv.Atoi(m[1])
			off := 0
			for i := 1; i < line; i++ {
				j := strings.IndexByte(st.Text[off:], '\n')
				if j < 0 {
					break
				}
				off += j + 1
			}
			p := base + utf8.RuneCountInString(st.Text[:off])
			return &p
		}
	}
	return nil
}

// friendlyErr sürücü hatasını kullanıcıya uygun metne çevirir.
func friendlyErr(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "Sorgu zaman aşımına uğradı (30 sn)"
	}
	if errors.Is(err, context.Canceled) {
		return "Sorgu iptal edildi"
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	if strings.Contains(low, "read-only transaction") || strings.Contains(low, "read only transaction") {
		return "Sadece okuma bağlantısı: değişiklik yapılamaz (" + msg + ")"
	}
	return msg
}

// Query SQL editörü: ifadeleri tek bir özel bağlantıda sırayla çalıştırır.
// Tehlikeli ifade varsa ve onay yoksa *NeedsConfirm döner (hata değil).
func (a *App) Query(ctx context.Context, id string, req QueryReq) (*QueryResp, *NeedsConfirm, error) {
	c, err := a.St.Get(id)
	if err != nil {
		return nil, nil, err
	}
	pg := c.Engine == "postgres"
	stmts, dangers, _ := Analyze(req.SQL, pg)
	if len(stmts) == 0 {
		return nil, nil, userErr(400, "Çalıştırılacak ifade yok")
	}
	if len(stmts) > maxStatements {
		return nil, nil, userErr(400, "Tek seferde en fazla 500 ifade çalıştırılabilir")
	}
	if c.ReadOnly || req.ForceReadOnly {
		for _, st := range stmts {
			if !ReadOnlyAllowed(st, pg) {
				return nil, nil, &QueryError{Msg: "Bu bağlantı sadece okuma modunda; sadece SELECT, SHOW, EXPLAIN gibi okuma ifadeleri çalıştırılabilir", Statement: snippet(st.Text, 200)}
			}
		}
	}
	if len(dangers) > 0 && !req.Confirm {
		return nil, &NeedsConfirm{Reasons: dangers}, nil
	}
	maxRows := req.MaxRows
	if maxRows <= 0 {
		maxRows = defaultMaxRows
	}
	if maxRows > capMaxRows {
		maxRows = capMaxRows
	}

	ctx, cancel := context.WithTimeout(ctx, QueryTimeout)
	defer cancel()
	started := time.Now()
	resp, err := a.runStatements(ctx, id, req, stmts, maxRows)
	ent := HistEntry{SQL: req.SQL, DB: req.DB, At: started.Unix(), DurationMs: time.Since(started).Milliseconds(), OK: err == nil, By: req.By}
	if err != nil {
		ent.Error = err.Error()
	}
	a.hist.add(id, ent)
	return resp, nil, err
}

func (a *App) runStatements(ctx context.Context, id string, req QueryReq, stmts []Stmt, maxRows int) (*QueryResp, error) {
	t, err := a.open(ctx, id, req.DB)
	if err != nil {
		return nil, err
	}
	if req.ForceReadOnly {
		t.p.ReadOnly = true // aşağıda salt okunur işlem açılır
	}
	conn, err := t.db.Conn(ctx)
	if err != nil {
		return nil, &QueryError{Msg: friendlyErr(err)}
	}
	// Oturum durumu (USE, SET, açık işlem) sonraki isteklere sızmasın: bağlantı havuza dönmez.
	defer discard(conn)

	setup := []string{}
	var setupArgs [][]any
	if t.pg {
		if req.Schema != "" {
			if !validIdent(req.Schema) {
				return nil, userErr(400, "geçersiz şema adı")
			}
			var one int
			if err := conn.QueryRowContext(ctx, "SELECT 1 FROM pg_namespace WHERE nspname = $1", req.Schema).Scan(&one); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, userErr(404, "Şema bulunamadı: "+req.Schema)
				}
				return nil, &QueryError{Msg: friendlyErr(err)}
			}
			sp := t.q(req.Schema)
			if req.Schema != "public" {
				sp += ", public"
			}
			setup = append(setup, "SELECT set_config('search_path', $1, false)")
			setupArgs = append(setupArgs, []any{sp})
		}
		if t.p.ReadOnly {
			setup = append(setup, "SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY", "BEGIN READ ONLY")
			setupArgs = append(setupArgs, nil, nil)
		}
	} else {
		if t.name != "" {
			setup = append(setup, "USE "+t.q(t.name))
			setupArgs = append(setupArgs, nil)
		}
		if t.p.ReadOnly {
			setup = append(setup, "SET SESSION TRANSACTION READ ONLY", "START TRANSACTION READ ONLY")
			setupArgs = append(setupArgs, nil, nil)
		}
	}
	for i, q := range setup {
		if _, err := conn.ExecContext(ctx, q, setupArgs[i]...); err != nil {
			return nil, &QueryError{Msg: friendlyErr(err)}
		}
	}
	if t.p.ReadOnly {
		defer conn.ExecContext(context.Background(), "ROLLBACK")
	}

	resp := &QueryResp{Results: []StmtResult{}}
	for i, st := range stmts {
		last := i == len(stmts)-1
		res, err := runOne(ctx, conn, t.pg, st, maxRows, last)
		if err != nil {
			return nil, &QueryError{Msg: friendlyErr(err), Position: errPosition(req.SQL, st, err), Statement: st.Text, Results: resp.Results}
		}
		resp.Results = append(resp.Results, res...)
	}
	return resp, nil
}

// runOne tek ifadeyi çalıştırır. Birden fazla sonuç kümesi döndüren ifadelerin
// (MySQL'de prosedürler) her kümesi ayrı sonuç olarak döner.
func runOne(ctx context.Context, conn *sql.Conn, pg bool, st Stmt, maxRows int, last bool) ([]StmtResult, error) {
	res := StmtResult{Statement: st.Text}
	start := time.Now()
	var args []any
	if pg {
		args = []any{pgx.QueryExecModeSimpleProtocol} // psql gibi: hazırlanmış ifade yok
	}
	if ReturnsRows(st) {
		sctx, scancel := context.WithCancel(ctx)
		defer scancel()
		rows, err := conn.QueryContext(sctx, st.Text, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []StmtResult
		for set := 1; ; set++ {
			cols, data, truncated, err := scanRows(rows, maxRows, false)
			if err != nil {
				return out, err
			}
			r := StmtResult{Statement: st.Text, DurationMs: time.Since(start).Milliseconds(), Truncated: truncated}
			if set > 1 {
				r.Statement = fmt.Sprintf("%s  -- sonuç %d", st.Text, set)
			}
			if len(cols) > 0 {
				r.Columns = cols
				r.Rows = &data
			} else {
				var zero int64
				r.Affected = &zero
			}
			out = append(out, r)
			if truncated && last {
				// kalan satırları okumadan bırak (bağlantı zaten atılacak)
				scancel()
				break
			}
			if set >= 50 || !rows.NextResultSet() {
				break
			}
		}
		if err := rows.Err(); err != nil && len(out) == 0 {
			return nil, err
		}
		return out, nil
	}
	r, err := conn.ExecContext(ctx, st.Text, args...)
	if err != nil {
		return nil, err
	}
	res.DurationMs = time.Since(start).Milliseconds()
	if n, err := r.RowsAffected(); err == nil {
		res.Affected = &n
	}
	return []StmtResult{res}, nil
}
