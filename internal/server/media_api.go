package server

import (
	"net/http"

	"github.com/OsmanxCan/kokpit/internal/media"
	"github.com/OsmanxCan/kokpit/internal/myfiles"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

// mediaRoutes Medya uçları (sözleşme: "Media"). Bütün rotalar media ≥ view;
// çalma listesi değişiklikleri için edit kontrolü media paketinde. Dosya erişimi
// Dosyalarım'ın CanRead denetimiyle (albüm paylaşımı kancası dahil).
func (s *Server) mediaRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	_ = a // oturum sarmalayıcısı requireApp içinde
	svc := media.New(s.WS)
	svc.Names = s.users()
	svc.CanRead = myfiles.CanRead
	h := &mediaHandlers{s: s, svc: svc}
	v := func(f http.HandlerFunc) http.HandlerFunc { return s.requireApp("media", roles.View, f) }
	mux.HandleFunc("GET /api/media/library", v(h.library))
	mux.HandleFunc("GET /api/media/continue", v(h.cont))
	mux.HandleFunc("PUT /api/media/progress/{id}", v(h.progress))
	mux.HandleFunc("GET /api/media/playlists", v(h.playlists))
	mux.HandleFunc("POST /api/media/playlists", v(h.playlistCreate))
	mux.HandleFunc("GET /api/media/playlists/{id}", v(h.playlistGet))
	mux.HandleFunc("PUT /api/media/playlists/{id}", v(h.playlistRename))
	mux.HandleFunc("DELETE /api/media/playlists/{id}", v(h.playlistDelete))
	mux.HandleFunc("PUT /api/media/playlists/{id}/items", v(h.playlistItems))
}

type mediaHandlers struct {
	s   *Server
	svc *media.Service
}

func mActor(r *http.Request) media.Actor {
	si := sess(r)
	return media.Actor{User: si.UserID, Level: si.Role.Level(roles.AppMedia)}
}

const mediaJSONLimit = 256 << 10

func (h *mediaHandlers) library(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ctx, cancel := nctx(r)
	defer cancel()
	out, err := h.svc.Library(ctx, mActor(r), q.Get("kind"), q.Get("q"), q.Get("source"))
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *mediaHandlers) cont(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := nctx(r)
	defer cancel()
	out, err := h.svc.Continue(ctx, mActor(r))
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *mediaHandlers) progress(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Dosya bulunamadı")
		return
	}
	var in struct {
		Position float64 `json:"position"`
		Duration float64 `json:"duration"`
	}
	if !readJSONLimit(w, r, &in, 4<<10) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	if err := h.svc.SetProgress(ctx, mActor(r), id, in.Position, in.Duration); err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (h *mediaHandlers) playlists(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := nctx(r)
	defer cancel()
	out, err := h.svc.Playlists(ctx, mActor(r))
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *mediaHandlers) playlistCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSONLimit(w, r, &in, mediaJSONLimit) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	p, err := h.svc.CreatePlaylist(ctx, mActor(r), in.Name)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, p)
}

func playlistID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Çalma listesi bulunamadı")
	}
	return id, ok
}

func (h *mediaHandlers) playlistGet(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	d, err := h.svc.PlaylistDetail(ctx, mActor(r), id)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, d)
}

func (h *mediaHandlers) playlistRename(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !readJSONLimit(w, r, &in, mediaJSONLimit) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	p, err := h.svc.RenamePlaylist(ctx, mActor(r), id, in.Name)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, p)
}

func (h *mediaHandlers) playlistDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	if err := h.svc.DeletePlaylist(ctx, mActor(r), id); err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (h *mediaHandlers) playlistItems(w http.ResponseWriter, r *http.Request) {
	id, ok := playlistID(w, r)
	if !ok {
		return
	}
	var in struct {
		FileIDs []int64 `json:"fileIds"`
	}
	if !readJSONLimit(w, r, &in, mediaJSONLimit) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	d, err := h.svc.SetPlaylistItems(ctx, mActor(r), id, in.FileIDs)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, d)
}
