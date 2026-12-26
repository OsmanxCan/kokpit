package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/attachments"
	"github.com/OsmanxCan/kokpit/internal/notes"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// attStore notların ve görevlerin ortak ek deposu (ilk çağrıda oluşturulur;
// rotalar kaydedilirken çağrılır, eşzamanlı değildir).
func (s *Server) attStore() *attachments.Attachments {
	if s.Att == nil {
		dir := "" // yapılandırma yoksa (bazı testler) yükleme başarısız olur
		if s.cfg != nil && s.cfg.DataDir != "" {
			dir = filepath.Join(s.cfg.DataDir, "calisma-alani", "ekler")
		}
		s.Att = attachments.New(s.WS, dir)
		// ekler yükleyenin Dosyalarım kotasına sayılır (ortak kota)
		s.Att.Quota = func(ctx context.Context, user string, size int64, insert func() error) error {
			f := s.Files
			if f == nil {
				f = s.filesSvc()
			}
			return f.ReserveAttachment(ctx, user, size, insert)
		}
	}
	return s.Att
}

// notesRoutes Notlar ve ek uçları. Rotalar requireApp("notes", "view") ile
// sarılır; daha ince izinler (sahiplik, paylaşım, edit seviyesi) notes paketinde SQL ile.
// Ek uçları her oturuma açıktır; erişim, ekin bağlı olduğu not/görev üzerinden denetlenir.
func (s *Server) notesRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	att := s.attStore()
	svc := notes.New(s.WS, att)
	svc.Names = s.users()
	svc.ShareTarget = func(id string) bool { return s.eligibleFor(id, roles.AppNotes) }
	h := &notesHandlers{s: s, svc: svc, att: att}
	v := func(f http.HandlerFunc) http.HandlerFunc { return s.requireApp(roles.AppNotes, roles.View, f) }

	mux.HandleFunc("GET /api/notes", v(h.list))
	mux.HandleFunc("POST /api/notes", v(h.create))
	mux.HandleFunc("GET /api/notes/tags", v(h.tags))
	mux.HandleFunc("GET /api/notes/folders", v(h.folders))
	mux.HandleFunc("POST /api/notes/folders", v(h.folderCreate))
	mux.HandleFunc("PUT /api/notes/folders/{id}", v(h.folderUpdate))
	mux.HandleFunc("DELETE /api/notes/folders/{id}", v(h.folderDelete))
	mux.HandleFunc("GET /api/notes/{id}", v(h.get))
	mux.HandleFunc("PUT /api/notes/{id}", v(h.update))
	mux.HandleFunc("DELETE /api/notes/{id}", v(h.delete))
	// "PUT /api/notes/{id}/shares": {id}/shares deseni "folders/{id}" ile çakıştığı için
	// (ServeMux) genel desenle kaydedilir; sadece "shares" kabul edilir.
	mux.HandleFunc("PUT /api/notes/{id}/{sub}", v(h.noteSub))

	mux.HandleFunc("POST /api/attachments", a(h.attUpload))
	mux.HandleFunc("GET /api/attachments/{id}", a(h.attGet))
	mux.HandleFunc("DELETE /api/attachments/{id}", a(h.attDelete))
}

type notesHandlers struct {
	s   *Server
	svc *notes.Service
	att *attachments.Attachments
}

const notesTimeout = 15 * time.Second

func actor(r *http.Request) notes.Actor {
	si := sess(r)
	return notes.Actor{User: si.UserID, Level: si.Role.Level(roles.AppNotes)}
}

func nctx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), notesTimeout)
}

// appErr çalışma alanı uygulamalarının hata yanıtı: kullanıcı hataları olduğu gibi;
// veritabanı ayrıntıları üyelere gösterilmez.
func appErr(w http.ResponseWriter, err error) {
	var we *workspace.Error
	switch {
	case errors.As(err, &we):
		writeErr(w, we.Code, we.Msg)
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, http.StatusGatewayTimeout, "Veritabanı zaman aşımına uğradı")
	default:
		log.Printf("çalışma alanı: %v", err)
		writeErr(w, workspace.ErrNotReady.Code, workspace.ErrNotReady.Msg)
	}
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (h *notesHandlers) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := notes.Filter{Folder: q.Get("folder"), Tag: q.Get("tag"), Q: q.Get("q"), Archived: q.Get("archived") == "1", Shared: q.Get("shared")}
	ctx, cancel := nctx(r)
	defer cancel()
	out, err := h.svc.List(ctx, actor(r), f)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *notesHandlers) get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Not bulunamadı")
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	n, err := h.svc.Get(ctx, actor(r), id)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, n)
}

const noteJSONLimit = 4 << 20 // 1 MB gövde + JSON kaçışları

func (h *notesHandlers) create(w http.ResponseWriter, r *http.Request) {
	var in notes.Input
	if !readJSONLimit(w, r, &in, noteJSONLimit) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	n, err := h.svc.Create(ctx, actor(r), in)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, n)
}

func (h *notesHandlers) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Not bulunamadı")
		return
	}
	var req struct {
		Title    *string         `json:"title"`
		Body     *string         `json:"body"`
		FolderID json.RawMessage `json:"folderId"`
		Tags     *[]string       `json:"tags"`
		Pinned   *bool           `json:"pinned"`
		Archived *bool           `json:"archived"`
		Version  int             `json:"version"`
	}
	if !readJSONLimit(w, r, &req, noteJSONLimit) {
		return
	}
	p := notes.Patch{Title: req.Title, Body: req.Body, Tags: req.Tags, Pinned: req.Pinned, Archived: req.Archived, Version: req.Version}
	if len(req.FolderID) > 0 {
		var fid *int64
		if err := json.Unmarshal(req.FolderID, &fid); err != nil {
			writeErr(w, 400, "Geçersiz klasör")
			return
		}
		p.FolderID = &fid
	}
	ctx, cancel := nctx(r)
	defer cancel()
	n, err := h.svc.Update(ctx, actor(r), id, p)
	var ce *notes.ConflictError
	if errors.As(err, &ce) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]any{"error": ce.Error(), "current": ce.Current})
		return
	}
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, n)
}

func (h *notesHandlers) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Not bulunamadı")
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	a := actor(r)
	if err := h.svc.Delete(ctx, a, id); err != nil {
		appErr(w, err)
		return
	}
	h.s.st.Audit(sess(r).Username, clientIP(r), "not sil", "#"+strconv.FormatInt(id, 10), true, "")
	writeJSON(w, map[string]any{"ok": true})
}

func (h *notesHandlers) noteSub(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("sub") != "shares" {
		writeErr(w, 404, "Bulunamadı")
		return
	}
	h.shares(w, r)
}

func (h *notesHandlers) shares(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Not bulunamadı")
		return
	}
	var req struct {
		Shares []notes.ShareInput `json:"shares"`
	}
	if !readJSONLimit(w, r, &req, 64<<10) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	a := actor(r)
	added, err := h.svc.SetShares(ctx, a, id, req.Shares)
	if err != nil {
		appErr(w, err)
		return
	}
	names := make([]string, 0, len(req.Shares))
	for _, sh := range req.Shares {
		names = append(names, sh.Username)
	}
	detail := "paylaşılanlar: " + strings.Join(names, ", ")
	if len(names) == 0 {
		detail = "paylaşım kaldırıldı"
	}
	if len(added) > 0 {
		detail += " · yeni: " + strings.Join(added, ", ")
	}
	h.s.st.Audit(sess(r).Username, clientIP(r), "not paylaş", "#"+strconv.FormatInt(id, 10), true, detail)
	writeJSON(w, map[string]any{"ok": true})
}

func (h *notesHandlers) tags(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := nctx(r)
	defer cancel()
	out, err := h.svc.Tags(ctx, actor(r))
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *notesHandlers) folders(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := nctx(r)
	defer cancel()
	out, err := h.svc.Folders(ctx, actor(r))
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *notesHandlers) folderCreate(w http.ResponseWriter, r *http.Request) {
	var in notes.FolderInput
	if !readJSONLimit(w, r, &in, 16<<10) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	f, err := h.svc.CreateFolder(ctx, actor(r), in)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *notesHandlers) folderUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Klasör bulunamadı")
		return
	}
	var in notes.FolderInput
	if !readJSONLimit(w, r, &in, 16<<10) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	f, err := h.svc.UpdateFolder(ctx, actor(r), id, in)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *notesHandlers) folderDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Klasör bulunamadı")
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	if err := h.svc.DeleteFolder(ctx, actor(r), id); err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---- ekler ----

func (h *notesHandlers) attUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind != "note" && kind != "task" && kind != "chat" {
		writeErr(w, 400, "Geçersiz ek türü (note, task veya chat)")
		return
	}
	ref, err := strconv.ParseInt(q.Get("ref"), 10, 64)
	if err != nil || ref <= 0 {
		writeErr(w, 400, "Geçersiz kayıt (ref)")
		return
	}
	si := sess(r)
	// yükleme öncesi erişim kontrolü: izinsiz kullanıcı dosyayı göndermeden reddedilir
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := h.att.Authorize(ctx, kind, si.UserID, si.Role, ref, true); err != nil {
		appErr(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, attachments.MaxSize+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, "multipart/form-data bekleniyor")
		return
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			writeErr(w, 400, "Dosya (file) gönderilmedi")
			return
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeErr(w, http.StatusRequestEntityTooLarge, "Dosya çok büyük (en fazla 20 MB)")
				return
			}
			writeErr(w, 400, "Geçersiz yükleme: "+err.Error())
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		info, err := h.att.Upload(ctx, si.UserID, si.Role, kind, ref, part.FileName(), part)
		part.Close()
		if err != nil {
			appErr(w, err)
			return
		}
		h.s.st.Audit(si.Username, clientIP(r), "ek yükle", kind+" #"+strconv.FormatInt(ref, 10), true, info.Filename+" · "+strconv.FormatInt(info.Size, 10)+" bayt")
		h.s.chatAttached(kind, ref) // sohbet mesajı: message.updated
		writeJSON(w, info)
		return
	}
}

func (h *notesHandlers) attGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Ek bulunamadı")
		return
	}
	si := sess(r)
	ctx, cancel := nctx(r)
	defer cancel()
	info, f, err := h.att.Open(ctx, si.UserID, si.Role, id)
	if err != nil {
		appErr(w, err)
		return
	}
	defer f.Close()
	hd := w.Header()
	disp := "attachment"
	ctype := "application/octet-stream"
	if attachments.Inline(info.Mime) {
		disp, ctype = "inline", info.Mime
	}
	if cd := mime.FormatMediaType(disp, map[string]string{"filename": info.Filename}); cd != "" {
		hd.Set("Content-Disposition", cd)
	} else {
		hd.Set("Content-Disposition", disp)
	}
	hd.Set("Content-Type", ctype)
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	hd.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", time.Unix(info.CreatedAt, 0), f)
}

func (h *notesHandlers) attDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Ek bulunamadı")
		return
	}
	si := sess(r)
	ctx, cancel := nctx(r)
	defer cancel()
	if err := h.att.Delete(ctx, si.UserID, si.Role, id); err != nil {
		appErr(w, err)
		return
	}
	h.s.st.Audit(si.Username, clientIP(r), "ek sil", "#"+strconv.FormatInt(id, 10), true, "")
	writeJSON(w, map[string]any{"ok": true})
}
