package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/OsmanxCan/kokpit/internal/dbapp"
	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

// connExists rol doğrulaması için: Database bağlantısı var mı?
func (s *Server) connExists(id string) bool {
	if s.DB == nil {
		return false
	}
	_, err := s.DB.St.Get(id)
	return err == nil
}

// ---------- Database uygulaması (0.6) ----------

func dbCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), dbapp.QueryTimeout)
}

// dbErr hatayı sözleşmedeki biçimde yazar (ipucu ve sorgu hatası alanlarıyla).
func dbErr(w http.ResponseWriter, err error) {
	var qe *dbapp.QueryError
	if errors.As(err, &qe) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(qe)
		return
	}
	code := dbapp.StatusOf(err)
	msg := err.Error()
	if errors.Is(err, context.DeadlineExceeded) {
		msg = "Veritabanı zaman aşımına uğradı"
	}
	var de *dbapp.Error
	if errors.As(err, &de) && de.Hint != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"error": msg, "hint": de.Hint})
		return
	}
	writeErr(w, code, msg)
}

func readJSONLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v); err != nil {
		writeErr(w, 400, "Geçersiz istek: "+err.Error())
		return false
	}
	return true
}

func connDesc(c dbconn.Conn) string {
	d := fmt.Sprintf("%s %s@%s:%d", c.Engine, c.User, c.Host, c.Port)
	if c.Database != "" {
		d += "/" + c.Database
	}
	d += " tls=" + c.TLS
	if c.ReadOnly {
		d += " sadece-okuma"
	}
	return d
}

// dbTarget denetim kaydı için "bağlantı adı / veritabanı[.tablo]".
func (s *Server) dbTarget(id, db, table string) string {
	c, _ := s.DB.St.Get(id)
	t := c.Name
	if db != "" {
		t += " / " + db
	}
	if table != "" {
		t += "." + table
	}
	return t
}

// dbAccess bir Database isteğinin yetki bilgisi (dbRoute bağlama koyar).
type dbAccess struct {
	role  roles.Role
	level roles.Level
}

// dbRoute Database uygulaması rotası: oturum + CSRF + en az min seviyesi ve yolda {id}
// varsa bağlantının rolün listesinde olması. Listede olmayan bağlantı için 404 döner
// (varlığı sızdırılmaz). Yönetici bütün bağlantıları görür.
func (s *Server) dbRoute(min roles.Level, next http.HandlerFunc) http.HandlerFunc {
	return s.requireApp(roles.AppDatabase, min, func(w http.ResponseWriter, r *http.Request) {
		role := sessionRole(r)
		if id := r.PathValue("id"); id != "" && (!role.ConnAllowed(id) || (!role.IsAdmin() && s.isWorkspaceConn(id))) {
			writeErr(w, 404, dbconn.ErrNotFound.Error())
			return
		}
		acc := &dbAccess{role: role, level: role.Level(roles.AppDatabase)}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey("db"), acc)))
	})
}

// dbAcc isteğin Database yetkisi. dbRoute'tan geçmemiş istekte hiçbir izin yoktur (varsayılan ret).
func dbAcc(r *http.Request) *dbAccess {
	if a, ok := r.Context().Value(ctxKey("db")).(*dbAccess); ok {
		return a
	}
	return &dbAccess{level: roles.None}
}

func (a *dbAccess) allowed(id string) bool { return a.role.ConnAllowed(id) }

// isWorkspaceConn bağlantı çalışma alanı veritabanı mı? (yönetici dışındakiler düzenleyemez/silemez)
func (s *Server) isWorkspaceConn(id string) bool {
	return s.set != nil && id != "" && s.set.Get().Workspace.ConnID == id
}

func (s *Server) handleDBConns(w http.ResponseWriter, r *http.Request) {
	acc := dbAcc(r)
	out := []dbconn.Conn{}
	for _, c := range s.DB.St.List() {
		// çalışma alanı bağlantısı yönetici dışındakilere gösterilmez (eski rollerde kalmış olsa bile)
		if acc.allowed(c.ID) && (acc.role.IsAdmin() || !s.isWorkspaceConn(c.ID)) {
			out = append(out, c)
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleDBConnCreate(w http.ResponseWriter, r *http.Request) {
	var in dbconn.Input
	if !readJSON(w, r, &in) {
		return
	}
	acc := dbAcc(r)
	if !acc.level.AtLeast(roles.Manage) {
		writeErr(w, 403, msgNoAppAccess)
		return
	}
	if !acc.role.IsAdmin() && !s.dbHostAllowed(in.Host) {
		writeErr(w, 403, msgDBHostDenied)
		return
	}
	c, err := s.DB.St.Create(in)
	s.st.Audit(sess(r).Username, clientIP(r), "veritabanı bağlantısı ekle", c.Name, err == nil, dbDetail(connDesc(c), err))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// Yönetici olmayan "yönet" yetkili kullanıcı eklediği bağlantıyı görebilsin: rolünün listesine eklenir
	// (aynı roldeki diğer kullanıcılar da görür).
	if !acc.role.IsAdmin() && s.Roles != nil {
		if cur, ok := s.Roles.Get(acc.role.ID); ok && !cur.Builtin {
			in := roles.Input{Name: cur.Name, Description: cur.Description, Apps: cur.Apps, DBConnections: append(cur.DBConnections, c.ID)}
			if _, err := s.Roles.Update(cur.ID, in, s.connExists); err != nil {
				s.st.Audit(sess(r).Username, clientIP(r), "rol bağlantı ekle", cur.Name, false, err.Error())
			}
		}
	}
	writeJSON(w, c)
}

func dbDetail(d string, err error) string {
	if err != nil {
		if d != "" {
			return d + " · hata: " + err.Error()
		}
		return err.Error()
	}
	return d
}

func (s *Server) handleDBConnUpdate(w http.ResponseWriter, r *http.Request) {
	var in dbconn.Input
	if !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !dbAcc(r).role.IsAdmin() && s.isWorkspaceConn(id) {
		writeErr(w, 403, "Çalışma alanı veritabanı bağlantısını sadece yönetici değiştirebilir")
		return
	}
	old, _ := s.DB.St.Get(id)
	if !dbAcc(r).role.IsAdmin() && in.Host != "" && !strings.EqualFold(strings.TrimSpace(in.Host), old.Host) && !s.dbHostAllowed(in.Host) {
		writeErr(w, 403, msgDBHostDenied)
		return
	}
	c, err := s.DB.St.Update(id, in)
	detail := connDesc(c)
	if err == nil && in.Password != "" {
		detail += " · şifre değişti"
	}
	name := c.Name
	if name == "" {
		name = old.Name
	}
	s.st.Audit(sess(r).Username, clientIP(r), "veritabanı bağlantısı düzenle", name, err == nil, dbDetail(detail, err))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleDBConnDelete(w http.ResponseWriter, r *http.Request) {
	if s.wsConnGuard(w, r.PathValue("id")) { // çalışma alanı bağlantısı silinemez (workspace_api.go)
		return
	}
	if !dbAcc(r).role.IsAdmin() && s.isWorkspaceConn(r.PathValue("id")) {
		writeErr(w, 403, "Çalışma alanı veritabanı bağlantısını sadece yönetici silebilir")
		return
	}
	c, err := s.DB.St.Delete(r.PathValue("id"))
	s.st.Audit(sess(r).Username, clientIP(r), "veritabanı bağlantısı sil", c.Name, err == nil, dbDetail(connDesc(c), err))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

type dbTestReq struct {
	ID       string  `json:"id"`
	Name     *string `json:"name"`
	Engine   *string `json:"engine"`
	Host     *string `json:"host"`
	Port     *int    `json:"port"`
	User     *string `json:"user"`
	Password *string `json:"password"`
	Database *string `json:"database"`
	TLS      *string `json:"tls"`
	ReadOnly *bool   `json:"readOnly"`
}

func (s *Server) handleDBTest(w http.ResponseWriter, r *http.Request) {
	var req dbTestReq
	if !readJSON(w, r, &req) {
		return
	}
	var in dbconn.Input
	var old dbconn.Params
	if req.ID != "" {
		if !dbAcc(r).allowed(req.ID) || (!dbAcc(r).role.IsAdmin() && s.isWorkspaceConn(req.ID)) {
			writeErr(w, 404, dbconn.ErrNotFound.Error())
			return
		}
		var err error
		if old, err = s.DB.St.Params(req.ID); err != nil {
			dbErr(w, err)
			return
		}
		in = dbconn.Input{Name: old.Name, Engine: old.Engine, Host: old.Host, Port: old.Port, User: old.User,
			Database: old.Database, TLS: old.TLS, ReadOnly: old.ReadOnly}
	}
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&in.Name, req.Name)
	set(&in.Engine, req.Engine)
	set(&in.Host, req.Host)
	set(&in.User, req.User)
	set(&in.Password, req.Password)
	set(&in.Database, req.Database)
	set(&in.TLS, req.TLS)
	if req.Port != nil {
		in.Port = *req.Port
	}
	if req.ReadOnly != nil {
		in.ReadOnly = *req.ReadOnly
	}
	var p dbconn.Params
	var err error
	if req.ID != "" {
		p, err = dbconn.Merge(old, in)
	} else {
		p, err = dbconn.Normalize(in)
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !dbAcc(r).role.IsAdmin() && !(req.ID != "" && strings.EqualFold(p.Host, old.Host)) && !s.dbHostAllowed(p.Host) {
		writeErr(w, 403, msgDBHostDenied)
		return
	}
	writeJSON(w, dbapp.Test(r.Context(), p))
}

func (s *Server) handleDBDatabases(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := dbCtx(r)
	defer cancel()
	out, err := s.DB.Databases(ctx, r.PathValue("id"))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleDBSchemas(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := dbCtx(r)
	defer cancel()
	out, err := s.DB.Schemas(ctx, r.PathValue("id"), r.URL.Query().Get("db"))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleDBTables(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := dbCtx(r)
	defer cancel()
	q := r.URL.Query()
	out, err := s.DB.Tables(ctx, r.PathValue("id"), q.Get("db"), q.Get("schema"))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleDBStructure(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := dbCtx(r)
	defer cancel()
	q := r.URL.Query()
	out, err := s.DB.Structure(ctx, r.PathValue("id"), q.Get("db"), q.Get("schema"), q.Get("table"))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleDBRows(w http.ResponseWriter, r *http.Request) {
	var req dbapp.RowsReq
	if !readJSON(w, r, &req) {
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	out, err := s.DB.Rows(ctx, r.PathValue("id"), req)
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleDBRow(w http.ResponseWriter, r *http.Request) {
	var req dbapp.RowWriteReq
	if !readJSONLimit(w, r, &req, 8<<20) {
		return
	}
	ctx, cancel := dbCtx(r)
	defer cancel()
	id := r.PathValue("id")
	n, err := s.DB.WriteRow(ctx, id, req)
	act := map[string]string{"insert": "veritabanı satır ekle", "update": "veritabanı satır düzenle", "delete": "veritabanı satır sil"}[req.Action]
	if act == "" {
		act = "veritabanı satır yazma"
	}
	detail := ""
	if len(req.Key) > 0 {
		b, _ := json.Marshal(req.Key)
		detail = "anahtar: " + string(b)
	}
	if req.Action != "delete" && len(req.Values) > 0 {
		cols := make([]string, 0, len(req.Values))
		for k := range req.Values {
			cols = append(cols, k)
		}
		detail = strings.TrimPrefix(detail+" · sütunlar: "+strings.Join(cols, ", "), " · ")
	}
	s.st.Audit(sess(r).Username, clientIP(r), act, s.dbTarget(id, req.DB, req.Table), err == nil, dbDetail(dbapp.Truncate(detail, 500), err))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "affected": n})
}

func (s *Server) handleDBQuery(w http.ResponseWriter, r *http.Request) {
	var req dbapp.QueryReq
	if !readJSONLimit(w, r, &req, 4<<20) {
		return
	}
	id := r.PathValue("id")
	c, err := s.DB.St.Get(id)
	if err != nil {
		dbErr(w, err)
		return
	}
	stmts, _, audit := dbapp.Analyze(req.SQL, c.Engine == dbconn.Postgres)
	if !dbAcc(r).level.AtLeast(roles.Edit) {
		// "görüntüle" yetkisi: sadece saf okuma ifadeleri ve ek olarak salt okunur işlem
		// (EXPLAIN ANALYZE gibi okuma görünümlü yazmalar veritabanında da engellensin).
		for _, st := range stmts {
			if !dbapp.IsPureRead(st) {
				writeErr(w, 403, "Bu sorgu veri veya yapı değiştirebilir; bunun için Database'de düzenleme izni gerekir")
				return
			}
		}
		req.ForceReadOnly = true
	}
	req.By = sess(r).Username
	resp, confirm, err := s.DB.Query(r.Context(), id, req)
	if confirm != nil {
		writeJSON(w, map[string]any{"needsConfirm": confirm})
		return
	}
	if audit {
		s.st.Audit(sess(r).Username, clientIP(r), "veritabanı sorgu", s.dbTarget(id, req.DB, ""), err == nil,
			dbDetail(dbapp.Truncate(dbapp.Redact(strings.TrimSpace(req.SQL)), 500), err))
	}
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, resp)
}

func (s *Server) handleDBHistory(w http.ResponseWriter, r *http.Request) {
	out, err := s.DB.History(r.PathValue("id"))
	if err != nil {
		dbErr(w, err)
		return
	}
	// Yönetici olmayan kullanıcı sadece kendi sorgularını görür (geçmişte başkalarının SQL'i olabilir).
	if !dbAcc(r).role.IsAdmin() {
		me := sess(r).Username
		mine := []dbapp.HistEntry{}
		for _, h := range out {
			if h.By == me {
				mine = append(mine, h)
			}
		}
		out = mine
	}
	writeJSON(w, out)
}

func (s *Server) handleDBSaved(w http.ResponseWriter, r *http.Request) {
	out, err := s.DB.SavedList(r.PathValue("id"))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleDBSavedAdd(w http.ResponseWriter, r *http.Request) {
	var req dbapp.Saved
	if !readJSON(w, r, &req) {
		return
	}
	out, err := s.DB.AddSaved(r.PathValue("id"), req)
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleDBSavedDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.DB.DeleteSaved(r.PathValue("id"), r.PathValue("sid")); err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func attachment(w http.ResponseWriter, filename, ctype string) {
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	h.Set("Cache-Control", "no-store")
}

func (s *Server) handleDBExport(w http.ResponseWriter, r *http.Request) {
	var req dbapp.ExportReq
	if !readJSONLimit(w, r, &req, 4<<20) {
		return
	}
	id := r.PathValue("id")
	started, err := s.DB.Export(r.Context(), id, req, func(filename, ctype string) io.Writer {
		attachment(w, filename, ctype)
		return w
	})
	what := "tablo: " + req.Table
	if req.Table == "" {
		what = "sorgu: " + dbapp.Truncate(dbapp.Redact(strings.TrimSpace(req.SQL)), 500)
	}
	s.st.Audit(sess(r).Username, clientIP(r), "veritabanı dışa aktar ("+req.Format+")", s.dbTarget(id, req.DB, ""), err == nil, dbDetail(what, err))
	if err != nil {
		if started {
			panic(http.ErrAbortHandler) // yarım dosya tamam gibi görünmesin
		}
		dbErr(w, err)
	}
}

func (s *Server) handleDBTools(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, dbapp.Tools())
}

func (s *Server) handleDBDump(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := r.PathValue("id")
	started, err := s.DB.Dump(r.Context(), id, q.Get("db"), q.Get("schema"), q.Get("table"), func(filename string) io.Writer {
		attachment(w, filename, "application/sql; charset=utf-8")
		return w
	})
	s.st.Audit(sess(r).Username, clientIP(r), "veritabanı döküm al", s.dbTarget(id, q.Get("db"), q.Get("table")), err == nil, dbDetail("", err))
	if err != nil {
		if started {
			panic(http.ErrAbortHandler)
		}
		dbErr(w, err)
	}
}

func (s *Server) handleDBImport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	db := r.URL.Query().Get("db")
	c, err := s.DB.St.Get(id)
	if err != nil {
		dbErr(w, err)
		return
	}
	if c.ReadOnly {
		dbErr(w, dbapp.ErrReadOnly)
		return
	}
	if r.URL.Query().Get("confirm") != "1" {
		writeErr(w, 400, "İçe aktarma için onay gerekli (confirm=1)")
		return
	}
	const slack = 1 << 20 // multipart başlıkları için pay
	if r.ContentLength > dbapp.MaxImportBytes+slack {
		writeErr(w, http.StatusRequestEntityTooLarge, "Dosya en fazla 100 MB olabilir")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, dbapp.MaxImportBytes+slack)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, "Geçersiz yükleme: "+err.Error())
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			writeErr(w, 400, "Yüklemede 'file' alanı yok")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		name := part.FileName()
		low := strings.ToLower(name)
		gz := strings.HasSuffix(low, ".sql.gz")
		if !gz && !strings.HasSuffix(low, ".sql") {
			writeErr(w, 400, "Sadece .sql veya .sql.gz dosyaları içe aktarılabilir")
			return
		}
		// Önce tamamı geçici dosyaya alınır: yarım/sınırı aşan yükleme veritabanına yarım uygulanmasın.
		tmpDir := filepath.Join(s.DB.St.Dir(), "tmp")
		os.MkdirAll(tmpDir, 0o700)
		f, err := os.CreateTemp(tmpDir, "import-*")
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		defer os.Remove(f.Name())
		defer f.Close()
		size, err := io.Copy(f, io.LimitReader(part, dbapp.MaxImportBytes+1))
		if err != nil {
			writeErr(w, 400, "Yükleme yarıda kaldı: "+err.Error())
			return
		}
		if size > dbapp.MaxImportBytes {
			writeErr(w, http.StatusRequestEntityTooLarge, "Dosya en fazla 100 MB olabilir")
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		res, err := s.DB.Import(r.Context(), id, db, f, gz)
		detail := fmt.Sprintf("%s (%d bayt)", dbapp.SafeFilename(name), size)
		ok := err == nil && res.OK
		if err == nil && !res.OK {
			detail += " · hata: " + res.Error
		}
		s.st.Audit(sess(r).Username, clientIP(r), "veritabanı içe aktar", s.dbTarget(id, db, ""), ok, dbDetail(detail, err))
		if err != nil {
			dbErr(w, err)
			return
		}
		writeJSON(w, res)
		return
	}
}
