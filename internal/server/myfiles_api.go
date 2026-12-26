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

	"github.com/OsmanxCan/kokpit/internal/myfiles"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/settings"
)

// filesSvc kişisel dosyalar servisi (rotalar kaydedilirken oluşturulur ve paket
// düzeyindeki kancalar için kurulur). Blob'lar <depo>/calisma-alani/dosyalar altında.
func (s *Server) filesSvc() *myfiles.Service {
	if s.Files == nil || s.Files.Manager() != s.WS {
		s.Files = myfiles.New(s.WS, filepath.Join(settings.DefaultStorage, "calisma-alani", "dosyalar"))
	}
	f := s.Files
	f.Names = s.users()
	f.ShareTarget = func(id string) bool { return s.eligibleFor(id, roles.AppFiles) }
	f.Quota = s.userQuota
	f.Install()
	return f
}

// userQuota kimliği verilen kullanıcının kotası (bayt; 0 = sınırsız): kendi kotası,
// yoksa varsayılan. Dosyalar ve ekler (not, görev, sohbet) bu kotayı paylaşır.
func (s *Server) userQuota(id string) int64 {
	if x, ok := s.st.UserByID(id); ok && x.QuotaBytes > 0 {
		return x.QuotaBytes
	}
	if s.set != nil {
		if g := s.set.Get().Workspace.DefaultQuotaGB; g > 0 {
			return int64(g) << 30
		}
	}
	return 0
}

// filesRoutes Dosyalarım + Kod uçları. Rotalar requireApp("files", "view") ile sarılır;
// daha ince izinler (sahiplik, paylaşım, edit seviyesi) myfiles paketinde SQL ile.
func (s *Server) filesRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	h := &filesHandlers{s: s, svc: s.filesSvc()}
	v := func(f http.HandlerFunc) http.HandlerFunc { return s.requireApp(roles.AppFiles, roles.View, f) }

	mux.HandleFunc("GET /api/myfiles", v(h.list))
	mux.HandleFunc("POST /api/myfiles/folders", v(h.folderCreate))
	mux.HandleFunc("POST /api/myfiles/text", v(h.textCreate))
	mux.HandleFunc("POST /api/myfiles/upload", v(h.upload))
	mux.HandleFunc("POST /api/myfiles/uploads", v(h.uploadStart))
	mux.HandleFunc("GET /api/myfiles/uploads/{id}", v(h.uploadStatus))
	mux.HandleFunc("PUT /api/myfiles/uploads/{id}", v(h.uploadChunk))
	mux.HandleFunc("DELETE /api/myfiles/uploads/{id}", v(h.uploadCancel))
	mux.HandleFunc("POST /api/myfiles/uploads/{id}/complete", v(h.uploadComplete))
	mux.HandleFunc("POST /api/myfiles/trash/empty", v(h.trashEmpty))
	mux.HandleFunc("GET /api/myfiles/{id}", v(h.get))
	mux.HandleFunc("PATCH /api/myfiles/{id}", v(h.patch))
	mux.HandleFunc("DELETE /api/myfiles/{id}", v(h.delete))
	mux.HandleFunc("POST /api/myfiles/{id}/copy", v(h.copy))
	mux.HandleFunc("POST /api/myfiles/{id}/restore", v(h.restore))
	// {id}/content, thumb, zip, text (GET) ve {id}/shares, text (PUT): "uploads/{id}"
	// deseniyle çakışmaması için (ServeMux) genel desenle kaydedilir.
	mux.HandleFunc("GET /api/myfiles/{id}/{sub}", v(h.getSub))
	mux.HandleFunc("PUT /api/myfiles/{id}/{sub}", v(h.putSub))
}

type filesHandlers struct {
	s   *Server
	svc *myfiles.Service
}

func filesActor(r *http.Request) myfiles.Actor {
	si := sess(r)
	return myfiles.Actor{User: si.UserID, Level: si.Role.Level(roles.AppFiles)}
}

func fctx(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

const filesTimeout = 30 * time.Second

func filesErr(w http.ResponseWriter, err error) {
	var ce *myfiles.ConflictError
	var oe *myfiles.OffsetError
	switch {
	case errors.As(err, &ce):
		writeJSONCode(w, http.StatusConflict, map[string]any{"error": ce.Error(), "current": ce.Current})
	case errors.As(err, &oe):
		writeJSONCode(w, http.StatusConflict, map[string]any{"error": oe.Error(), "received": oe.Received})
	default:
		appErr(w, err)
	}
}

func writeJSONCode(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// parentParam "parentId" alanı: yok veya null = kök.
func parentParam(raw json.RawMessage) (*int64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	var id int64
	if err := json.Unmarshal(raw, &id); err != nil || id <= 0 {
		return nil, false
	}
	return &id, true
}

// parentQuery ?parent=<id|root>
func parentQuery(v string) (*int64, bool) {
	if v == "" || v == "root" {
		return nil, true
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id <= 0 {
		return nil, false
	}
	return &id, true
}

func fileTarget(id int64) string { return "#" + strconv.FormatInt(id, 10) }

func (h *filesHandlers) audit(r *http.Request, action, target, detail string) {
	h.s.st.Audit(sess(r).Username, clientIP(r), action, target, true, detail)
}

func (h *filesHandlers) list(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	out, err := h.svc.List(ctx, filesActor(r), myfiles.ListQuery{Parent: qv.Get("parent"), View: qv.Get("view"), Q: qv.Get("q"), Kind: qv.Get("kind")})
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *filesHandlers) get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	f, err := h.svc.Get(ctx, filesActor(r), id)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) folderCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ParentID   json.RawMessage `json:"parentId"`
		Name       string          `json:"name"`
		AutoRename bool            `json:"autoRename"`
	}
	if !readJSONLimit(w, r, &req, 16<<10) {
		return
	}
	parent, ok := parentParam(req.ParentID)
	if !ok {
		writeErr(w, 400, "Geçersiz klasör")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	f, err := h.svc.CreateFolder(ctx, filesActor(r), parent, req.Name, req.AutoRename)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) patch(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	var req struct {
		Name       *string         `json:"name"`
		ParentID   json.RawMessage `json:"parentId"`
		Version    int             `json:"version"`
		AutoRename bool            `json:"autoRename"`
	}
	if !readJSONLimit(w, r, &req, 16<<10) {
		return
	}
	p := myfiles.Patch{Name: req.Name, Version: req.Version, AutoRename: req.AutoRename}
	if len(req.ParentID) > 0 {
		parent, ok := parentParam(req.ParentID)
		if !ok {
			writeErr(w, 400, "Geçersiz klasör")
			return
		}
		p.ParentID = &parent
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	f, err := h.svc.Update(ctx, filesActor(r), id, p)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) copy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	var req struct {
		ParentID json.RawMessage `json:"parentId"`
	}
	if !readJSONLimit(w, r, &req, 16<<10) {
		return
	}
	parent, ok := parentParam(req.ParentID)
	if !ok {
		writeErr(w, 400, "Geçersiz klasör")
		return
	}
	ctx, cancel := fctx(r, 30*time.Minute) // büyük klasörlerde blob kopyalama sürebilir
	defer cancel()
	f, err := h.svc.Copy(ctx, filesActor(r), id, parent)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	ctx, cancel := fctx(r, 5*time.Minute)
	defer cancel()
	act := filesActor(r)
	if r.URL.Query().Get("permanent") == "1" {
		freed, err := h.svc.DeletePermanent(ctx, act, id)
		if err != nil {
			filesErr(w, err)
			return
		}
		h.audit(r, "dosya kalıcı sil", fileTarget(id), strconv.FormatInt(freed, 10)+" bayt")
		writeJSON(w, map[string]any{"ok": true, "freed": freed})
		return
	}
	if err := h.svc.Delete(ctx, act, id); err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (h *filesHandlers) restore(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	ctx, cancel := fctx(r, 5*time.Minute)
	defer cancel()
	f, err := h.svc.Restore(ctx, filesActor(r), id)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) trashEmpty(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := fctx(r, 10*time.Minute)
	defer cancel()
	freed, err := h.svc.EmptyTrash(ctx, filesActor(r))
	if err != nil {
		filesErr(w, err)
		return
	}
	h.audit(r, "çöp kutusunu boşalt", "dosyalar", strconv.FormatInt(freed, 10)+" bayt")
	writeJSON(w, map[string]any{"ok": true, "freed": freed})
}

func (h *filesHandlers) getSub(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("sub") {
	case "content":
		h.content(w, r)
	case "thumb":
		h.thumb(w, r)
	case "zip":
		h.zip(w, r)
	case "text":
		h.textGet(w, r)
	default:
		writeErr(w, 404, "Bulunamadı")
	}
}

func (h *filesHandlers) putSub(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("sub") {
	case "shares":
		h.shares(w, r)
	case "text":
		h.textPut(w, r)
	default:
		writeErr(w, 404, "Bulunamadı")
	}
}

func (h *filesHandlers) content(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	f, fh, err := h.svc.Open(ctx, filesActor(r), id)
	cancel()
	if err != nil {
		filesErr(w, err)
		return
	}
	defer fh.Close()
	myfiles.SetContentHeaders(w.Header(), f, r.URL.Query().Get("download") == "1")
	http.ServeContent(w, r, "", myfiles.ModTime(f), fh)
}

func (h *filesHandlers) thumb(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	f, fh, err := h.svc.OpenThumb(ctx, filesActor(r), id)
	cancel()
	if err != nil {
		filesErr(w, err)
		return
	}
	defer fh.Close()
	hd := w.Header()
	hd.Set("Content-Type", "image/jpeg")
	hd.Set("Content-Disposition", "inline")
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "sandbox")
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("ETag", myfiles.ThumbETag(f))
	http.ServeContent(w, r, "", time.Time{}, fh)
}

func (h *filesHandlers) zip(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	job, err := h.svc.PrepareZip(ctx, filesActor(r), id)
	cancel()
	if err != nil {
		filesErr(w, err)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "application/zip")
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": job.Name}); cd != "" {
		hd.Set("Content-Disposition", cd)
	} else {
		hd.Set("Content-Disposition", "attachment")
	}
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Content-Security-Policy", "sandbox")
	hd.Set("Cache-Control", "no-store")
	if err := job.Write(r.Context(), w); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("dosyalar: zip #%d: %v", id, err)
	}
}

func (h *filesHandlers) textGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	t, err := h.svc.GetText(ctx, filesActor(r), id)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, t)
}

const textJSONLimit = 32 << 20 // 5 MB metin + JSON kaçışları

func (h *filesHandlers) textPut(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	var req struct {
		Text    string `json:"text"`
		Version int    `json:"version"`
	}
	if !readJSONLimit(w, r, &req, textJSONLimit) {
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	f, err := h.svc.PutText(ctx, filesActor(r), id, req.Text, req.Version)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) textCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ParentID   json.RawMessage `json:"parentId"`
		Name       string          `json:"name"`
		Text       string          `json:"text"`
		AutoRename bool            `json:"autoRename"`
	}
	if !readJSONLimit(w, r, &req, textJSONLimit) {
		return
	}
	parent, ok := parentParam(req.ParentID)
	if !ok {
		writeErr(w, 400, "Geçersiz klasör")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	f, err := h.svc.CreateText(ctx, filesActor(r), parent, req.Name, req.Text, req.AutoRename)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) shares(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	var req struct {
		Shares []myfiles.ShareInput `json:"shares"`
	}
	if !readJSONLimit(w, r, &req, 64<<10) {
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	added, err := h.svc.SetShares(ctx, filesActor(r), id, req.Shares)
	if err != nil {
		filesErr(w, err)
		return
	}
	names := make([]string, 0, len(req.Shares))
	for _, sh := range req.Shares {
		n := sh.Username
		if sh.CanEdit {
			n += " (düzenleyebilir)"
		}
		names = append(names, n)
	}
	detail := "paylaşılanlar: " + strings.Join(names, ", ")
	if len(names) == 0 {
		detail = "paylaşım kaldırıldı"
	}
	if len(added) > 0 {
		detail += " · yeni: " + strings.Join(added, ", ")
	}
	h.audit(r, "dosya paylaş", fileTarget(id), detail)
	writeJSON(w, map[string]any{"ok": true})
}

// ---- yükleme ----

func (h *filesHandlers) upload(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	parent, ok := parentQuery(qv.Get("parent"))
	if !ok {
		writeErr(w, 400, "Geçersiz klasör")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, myfiles.MaxSmallUpload+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, "multipart/form-data bekleniyor")
		return
	}
	ctx, cancel := fctx(r, 30*time.Minute)
	defer cancel()
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			writeErr(w, 400, "Dosya (file) gönderilmedi")
			return
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeErr(w, http.StatusRequestEntityTooLarge, "Dosya çok büyük (en fazla 100 MB)")
				return
			}
			writeErr(w, 400, "Geçersiz yükleme: "+err.Error())
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		f, err := h.svc.Upload(ctx, filesActor(r), parent, part.FileName(), qv.Get("autoRename") == "1", part)
		part.Close()
		if err != nil {
			filesErr(w, err)
			return
		}
		writeJSON(w, f)
		return
	}
}

func (h *filesHandlers) uploadStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ParentID   json.RawMessage `json:"parentId"`
		Name       string          `json:"name"`
		Size       int64           `json:"size"`
		AutoRename bool            `json:"autoRename"`
	}
	if !readJSONLimit(w, r, &req, 16<<10) {
		return
	}
	parent, ok := parentParam(req.ParentID)
	if !ok {
		writeErr(w, 400, "Geçersiz klasör")
		return
	}
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	info, err := h.svc.StartUpload(ctx, filesActor(r), parent, req.Name, req.Size, req.AutoRename)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": info.ID, "received": info.Received, "chunkSize": info.ChunkSize})
}

func (h *filesHandlers) uploadStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	info, err := h.svc.UploadStatus(ctx, filesActor(r), r.PathValue("id"))
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": info.ID, "size": info.Size, "received": info.Received})
}

func (h *filesHandlers) uploadChunk(w http.ResponseWriter, r *http.Request) {
	off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || off < 0 {
		writeErr(w, 400, "Geçersiz konum (offset)")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, myfiles.ChunkSize+1)
	ctx, cancel := fctx(r, 10*time.Minute)
	defer cancel()
	recv, err := h.svc.WriteChunk(ctx, filesActor(r), r.PathValue("id"), off, r.Body)
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"received": recv})
}

func (h *filesHandlers) uploadComplete(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := fctx(r, 30*time.Minute) // 20 GB'a kadar dosyanın özeti hesaplanır
	defer cancel()
	f, err := h.svc.CompleteUpload(ctx, filesActor(r), r.PathValue("id"))
	if err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, f)
}

func (h *filesHandlers) uploadCancel(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := fctx(r, filesTimeout)
	defer cancel()
	if err := h.svc.CancelUpload(ctx, filesActor(r), r.PathValue("id")); err != nil {
		filesErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
