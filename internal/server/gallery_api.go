package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/OsmanxCan/kokpit/internal/gallery"
	"github.com/OsmanxCan/kokpit/internal/media/process"
	"github.com/OsmanxCan/kokpit/internal/myfiles"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

// myfilesStore işleyicinin (process) Dosyalarım kancalarına bağlanması.
type myfilesStore struct{}

func (myfilesStore) Blob(ctx context.Context, id int64) (string, string, error) {
	return myfiles.Blob(ctx, id)
}
func (myfilesStore) SaveThumb(ctx context.Context, id int64, b []byte) error {
	return myfiles.SaveThumb(ctx, id, b)
}
func (myfilesStore) SetMeta(ctx context.Context, id int64, m process.Meta) error {
	return myfiles.SetMeta(ctx, id, myfiles.Meta{TakenAt: m.TakenAt, Width: m.Width, Height: m.Height, Duration: m.Duration, Lat: m.Lat, Lon: m.Lon})
}
func (myfilesStore) MarkProcessed(ctx context.Context, id int64) error {
	return myfiles.MarkProcessed(ctx, id)
}

// Albüm paylaşımlarının okuma kancası süreç başına bir kez kaydedilir ve en son
// kurulan Galeri servisine yönlendirilir (testlerde birden çok sunucu kurulur).
var (
	galleryHookOnce sync.Once
	galleryCurrent  atomic.Pointer[gallery.Service]
)

func galleryReadHook(ctx context.Context, user string, fileID int64) bool {
	g := galleryCurrent.Load()
	return g != nil && g.ReadHook(ctx, user, fileID)
}

// showLocationKey kullanıcının "konumu göster" ayarı (yerel veri klasöründe, KV).
// Anahtar kullanıcı kimliğiyledir (1.0 öncesi kullanıcı adıyla; migrateLocalUserState
// taşır), böylece aynı adla yeniden açılan hesap ayarı devralmaz.
func showLocationKey(id string) string { return "gallery.showLocation." + id }

// galleryRoutes Galeri uçları (sözleşme: "Gallery"). Bütün rotalar gallery ≥ view;
// değiştiren işlemler için edit ve sahiplik kontrolleri gallery paketinde. Ayrıca
// fotoğraf/video işleyicisini ve albüm paylaşımı okuma kancasını Dosyalarım'a bağlar.
func (s *Server) galleryRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	_ = a // oturum sarmalayıcısı requireApp içinde
	svc := gallery.New(s.WS)
	svc.Names = s.users()
	svc.ShareTarget = func(id string) bool { return s.eligibleFor(id, roles.AppGallery) }
	s.migrateLocalUserState()
	svc.ShowLocation = func(u string) bool { return s.st.Get(showLocationKey(u)) == "1" }

	galleryCurrent.Store(svc)
	galleryHookOnce.Do(func() { myfiles.RegisterReadHook(galleryReadHook) })
	myfiles.SetProcessor(process.New(myfilesStore{}).Process)

	h := &galleryHandlers{s: s, svc: svc}
	v := func(f http.HandlerFunc) http.HandlerFunc { return s.requireApp("gallery", roles.View, f) }
	mux.HandleFunc("GET /api/gallery/timeline", v(h.timeline))
	mux.HandleFunc("GET /api/gallery/albums", v(h.albums))
	mux.HandleFunc("POST /api/gallery/albums", v(h.albumCreate))
	mux.HandleFunc("GET /api/gallery/albums/{id}", v(h.albumGet))
	mux.HandleFunc("PUT /api/gallery/albums/{id}", v(h.albumUpdate))
	mux.HandleFunc("DELETE /api/gallery/albums/{id}", v(h.albumDelete))
	mux.HandleFunc("POST /api/gallery/albums/{id}/items", v(h.itemsAdd))
	mux.HandleFunc("DELETE /api/gallery/albums/{id}/items/{fid}", v(h.itemRemove))
	mux.HandleFunc("PUT /api/gallery/albums/{id}/shares", v(h.shares))
	mux.HandleFunc("GET /api/gallery/settings", v(h.settingsGet))
	mux.HandleFunc("PUT /api/gallery/settings", v(h.settingsPut))
}

type galleryHandlers struct {
	s   *Server
	svc *gallery.Service
}

func gActor(r *http.Request) gallery.Actor {
	si := sess(r)
	return gallery.Actor{User: si.UserID, Level: si.Role.Level(roles.AppGallery)}
}

const galleryJSONLimit = 256 << 10

func (h *galleryHandlers) timeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	ctx, cancel := nctx(r)
	defer cancel()
	p, err := h.svc.Timeline(ctx, gActor(r), before, limit, q.Get("source"))
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, p)
}

func (h *galleryHandlers) albums(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := nctx(r)
	defer cancel()
	out, err := h.svc.Albums(ctx, gActor(r))
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *galleryHandlers) albumCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSONLimit(w, r, &in, galleryJSONLimit) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	al, err := h.svc.CreateAlbum(ctx, gActor(r), in.Name)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, al)
}

func albumID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "Albüm bulunamadı")
	}
	return id, ok
}

func (h *galleryHandlers) albumGet(w http.ResponseWriter, r *http.Request) {
	id, ok := albumID(w, r)
	if !ok {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	d, err := h.svc.AlbumDetail(ctx, gActor(r), id)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, d)
}

func (h *galleryHandlers) albumUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := albumID(w, r)
	if !ok {
		return
	}
	var in struct {
		Name    *string         `json:"name"`
		CoverID json.RawMessage `json:"coverId"`
	}
	if !readJSONLimit(w, r, &in, galleryJSONLimit) {
		return
	}
	u := gallery.AlbumUpdate{Name: in.Name}
	if len(in.CoverID) > 0 {
		var c *int64
		if err := json.Unmarshal(in.CoverID, &c); err != nil {
			writeErr(w, 400, "Geçersiz kapak")
			return
		}
		u.SetCover, u.CoverID = true, c
	}
	ctx, cancel := nctx(r)
	defer cancel()
	al, err := h.svc.UpdateAlbum(ctx, gActor(r), id, u)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, al)
}

func (h *galleryHandlers) albumDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := albumID(w, r)
	if !ok {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	a := gActor(r)
	if err := h.svc.DeleteAlbum(ctx, a, id); err != nil {
		appErr(w, err)
		return
	}
	h.s.st.Audit(a.User, clientIP(r), "albüm sil", "#"+strconv.FormatInt(id, 10), true, "")
	writeJSON(w, map[string]bool{"ok": true})
}

func (h *galleryHandlers) itemsAdd(w http.ResponseWriter, r *http.Request) {
	id, ok := albumID(w, r)
	if !ok {
		return
	}
	var in struct {
		FileIDs []int64 `json:"fileIds"`
	}
	if !readJSONLimit(w, r, &in, galleryJSONLimit) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	n, err := h.svc.AddItems(ctx, gActor(r), id, in.FileIDs)
	if err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "added": n})
}

func (h *galleryHandlers) itemRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := albumID(w, r)
	if !ok {
		return
	}
	fid, err := strconv.ParseInt(r.PathValue("fid"), 10, 64)
	if err != nil || fid <= 0 {
		writeErr(w, 404, "Öğe bu albümde değil")
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	if err := h.svc.RemoveItem(ctx, gActor(r), id, fid); err != nil {
		appErr(w, err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (h *galleryHandlers) shares(w http.ResponseWriter, r *http.Request) {
	id, ok := albumID(w, r)
	if !ok {
		return
	}
	var in struct {
		Usernames []string `json:"usernames"`
	}
	if !readJSONLimit(w, r, &in, galleryJSONLimit) {
		return
	}
	ctx, cancel := nctx(r)
	defer cancel()
	a := gActor(r)
	sh, err := h.svc.SetShares(ctx, a, id, in.Usernames)
	if err != nil {
		appErr(w, err)
		return
	}
	h.s.st.Audit(a.User, clientIP(r), "albüm paylaş", "#"+strconv.FormatInt(id, 10), true, strconv.Itoa(len(sh))+" kişi")
	writeJSON(w, map[string]any{"shares": sh})
}

func (h *galleryHandlers) settingsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]bool{"showLocation": h.s.st.Get(showLocationKey(sess(r).UserID)) == "1"})
}

// settingsPut kişisel ayar: görüntüleme yetkisi yeterli (sadece kendi konumunu etkiler).
func (h *galleryHandlers) settingsPut(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ShowLocation *bool `json:"showLocation"`
	}
	if !readJSONLimit(w, r, &in, 4<<10) {
		return
	}
	if in.ShowLocation == nil {
		writeErr(w, 400, "showLocation gerekli")
		return
	}
	v := ""
	if *in.ShowLocation {
		v = "1"
	}
	h.s.st.Set(showLocationKey(sess(r).UserID), v)
	writeJSON(w, map[string]bool{"showLocation": *in.ShowLocation})
}
