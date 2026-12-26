package dbapp

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ExportReq dışa aktarma isteği.
type ExportReq struct {
	DB     string `json:"db"`
	Schema string `json:"schema"`
	Table  string `json:"table"`
	SQL    string `json:"sql"`
	Format string `json:"format"`
}

const (
	maxExportRows = 1_000_000
	ExportTimeout = 15 * time.Minute
)

// SafeFilename dosya adında sadece güvenli karakterleri bırakır.
func SafeFilename(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		out = "veri"
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

// StartFunc yanıt başlıklarını yazar ve gövde yazıcısını döner (ilk veriden hemen önce çağrılır).
type StartFunc func(filename, contentType string) io.Writer

// Export tablo veya sorgu sonucunu CSV/JSON olarak akıtır. started=true ise yanıt
// başlamıştır ve hata artık HTTP hatası olarak gönderilemez.
func (a *App) Export(ctx context.Context, id string, req ExportReq, start StartFunc) (started bool, err error) {
	if req.Format != "csv" && req.Format != "json" {
		return false, userErr(400, "biçim csv veya json olmalı")
	}
	if (req.Table == "") == (strings.TrimSpace(req.SQL) == "") {
		return false, userErr(400, "tablo veya SQL'den biri gerekli")
	}
	ctx, cancel := context.WithTimeout(ctx, ExportTimeout)
	defer cancel()

	var rows *sql.Rows
	var name string
	if req.Table != "" {
		t, ti, st, err := a.tableCtx(ctx, id, req.DB, req.Schema, req.Table)
		if err != nil {
			return false, err
		}
		q := "SELECT * FROM " + t.fqn(ti)
		if len(st.PrimaryKey) > 0 {
			var ob []string
			for _, k := range st.PrimaryKey {
				ob = append(ob, t.q(k))
			}
			q += " ORDER BY " + strings.Join(ob, ", ")
		}
		qr, done, err := t.reader(ctx)
		if err != nil {
			return false, err
		}
		defer done()
		if rows, err = qr.QueryContext(ctx, q); err != nil {
			return false, err
		}
		name = ti.Name
	} else {
		c, err := a.St.Get(id)
		if err != nil {
			return false, err
		}
		pg := c.Engine == "postgres"
		stmts := Split(req.SQL, pg)
		if len(stmts) != 1 {
			return false, userErr(400, "dışa aktarma için tek bir SELECT ifadesi gerekli")
		}
		if !ReadOnlyAllowed(stmts[0], pg) || Verb(stmts[0]) == "USE" {
			return false, userErr(400, "dışa aktarmada sadece okuma ifadeleri (SELECT, WITH, SHOW…) çalıştırılabilir")
		}
		t, err := a.open(ctx, id, req.DB)
		if err != nil {
			return false, err
		}
		conn, err := t.db.Conn(ctx)
		if err != nil {
			return false, err
		}
		defer discard(conn)
		if t.pg && req.Schema != "" {
			if !validIdent(req.Schema) {
				return false, userErr(400, "geçersiz şema adı")
			}
			if _, err := conn.ExecContext(ctx, "SELECT set_config('search_path', $1, false)", t.q(req.Schema)+", public"); err != nil {
				return false, err
			}
		}
		if !t.pg && t.name != "" {
			if _, err := conn.ExecContext(ctx, "USE "+t.q(t.name)); err != nil {
				return false, err
			}
		}
		tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return false, err
		}
		defer tx.Rollback()
		var args []any
		if t.pg {
			args = []any{pgx.QueryExecModeSimpleProtocol}
		}
		if rows, err = tx.QueryContext(ctx, stmts[0].Text, args...); err != nil {
			return false, errors.New(friendlyErr(err))
		}
		name = "sorgu"
	}
	defer rows.Close()

	cts, err := rows.ColumnTypes()
	if err != nil {
		return false, err
	}
	cols := make([]string, len(cts))
	types := make([]string, len(cts))
	for i, ct := range cts {
		cols[i], types[i] = ct.Name(), strings.ToLower(ct.DatabaseTypeName())
	}
	ctype := "text/csv; charset=utf-8"
	if req.Format == "json" {
		ctype = "application/json; charset=utf-8"
	}
	w := bufio.NewWriterSize(start(SafeFilename(name)+"-"+time.Now().Format("20060102-150405")+"."+req.Format, ctype), 64<<10)
	started = true
	defer w.Flush()

	vals := make([]any, len(cts))
	ptrs := make([]any, len(cts))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var cw *csv.Writer
	var keys [][]byte
	if req.Format == "csv" {
		w.WriteString("\ufeff") // Excel UTF-8 algılasın
		cw = csv.NewWriter(w)
		cw.Write(cols)
	} else {
		for _, c := range cols {
			k, _ := json.Marshal(c)
			keys = append(keys, k)
		}
		w.WriteString("[")
	}
	rec := make([]string, len(cts))
	n := 0
	for rows.Next() {
		if n >= maxExportRows {
			break
		}
		if err := rows.Scan(ptrs...); err != nil {
			return true, err
		}
		if cw != nil {
			for i, v := range vals {
				switch e := Encode(v, types[i], true).(type) {
				case nil:
					rec[i] = ""
				case string:
					rec[i] = e
				case Bin:
					rec[i] = e.B64
				}
			}
			if err := cw.Write(rec); err != nil {
				return true, err
			}
		} else {
			if n > 0 {
				w.WriteString(",")
			}
			w.WriteString("\n{")
			for i, v := range vals {
				if i > 0 {
					w.WriteByte(',')
				}
				w.Write(keys[i])
				w.WriteByte(':')
				b, _ := json.Marshal(Encode(v, types[i], true))
				w.Write(b)
			}
			w.WriteString("}")
		}
		n++
	}
	if n < maxExportRows {
		if err := rows.Err(); err != nil {
			return true, err
		}
	}
	if cw != nil {
		cw.Flush()
		if err := cw.Error(); err != nil {
			return true, err
		}
	} else {
		w.WriteString("\n]\n")
	}
	return true, w.Flush()
}
