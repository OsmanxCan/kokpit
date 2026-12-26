package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/webpush"
)

// Telefon bildirimleri (Web Push, 1.2). Abonelikler cihaz başınadır ve kullanıcı
// kimliğine bağlıdır; içerik uçtan uca şifrelenir (internal/webpush).

func (s *Server) pushRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/push", a(s.handlePushStatus))
	mux.HandleFunc("POST /api/push/subscriptions", a(s.handlePushSubscribe))
	mux.HandleFunc("POST /api/push/unsubscribe", a(s.handlePushUnsubscribe))
	mux.HandleFunc("POST /api/push/test", a(s.handlePushTest))
}

func (s *Server) meID(r *http.Request) string {
	u, _ := s.st.User(sess(r).Username)
	return u.ID
}

func (s *Server) handlePushStatus(w http.ResponseWriter, r *http.Request) {
	if s.Push == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	id := s.meID(r)
	ep := r.URL.Query().Get("endpoint")
	writeJSON(w, map[string]any{
		"enabled": true, "publicKey": s.Push.PublicKey(), "devices": s.Push.Count(id),
		"subscribed": ep != "" && s.Push.Has(id, ep),
	})
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	if s.Push == nil {
		writeErr(w, 503, "Bildirimler kullanılamıyor")
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	err := s.Push.Subscribe(webpush.Sub{User: s.meID(r), Endpoint: strings.TrimSpace(req.Endpoint), P256dh: req.Keys.P256dh, Auth: req.Keys.Auth, Agent: r.UserAgent()})
	s.st.Audit(sess(r).Username, clientIP(r), "telefon bildirimleri açıldı", "", err == nil, errStr(err))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if s.Push == nil {
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.Push.Unsubscribe(s.meID(r), req.Endpoint); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handlePushTest(w http.ResponseWriter, r *http.Request) {
	if s.Push == nil {
		writeErr(w, 503, "Bildirimler kullanılamıyor")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	n := s.Push.Send(ctx, s.meID(r), webpush.Message{Title: "Kokpit", Body: "Bildirimler bu cihazda çalışıyor.", URL: "/", Tag: "test"}, true)
	if n == 0 {
		writeErr(w, 502, "Bildirim gönderilemedi. Sunucunun internete (tarayıcının bildirim servisine) erişebildiğinden emin ol.")
		return
	}
	writeJSON(w, map[string]any{"sent": n})
}

// PushUser kullanıcıya telefon bildirimi gönderir (arka planda; hata sessiz).
func (s *Server) PushUser(user, title, body, link, tag string, urgent bool) {
	if user == "" {
		return
	}
	if u, ok := s.st.UserByID(user); !ok || (u.Status != "" && u.Status != store.StatusActive) {
		return
	}
	if s.Mobile != nil {
		s.notices.add(user, notice{Title: title, Body: body, Link: link, Tag: tag, Urgent: urgent})
	}
	if s.Push == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.Push.Send(ctx, user, webpush.Message{Title: title, Body: body, URL: link, Tag: tag}, urgent)
}

// PushNotify panel içi bildirimin telefon karşılığı (workspace.Manager.OnNotify).
func (s *Server) PushNotify(user, kind, title, body, link string) {
	s.PushUser(user, title, body, link, kind, false)
}

// PushAlert sunucu uyarısını yöneticilere gönderir (alerts.Engine.Push).
func (s *Server) PushAlert(level, title, body string) {
	if s.Push == nil && s.Mobile == nil {
		return
	}
	for _, u := range s.st.Users() {
		if (u.Status != "" && u.Status != store.StatusActive) || s.Roles == nil || !s.Roles.Resolve(u.Role).IsAdmin() {
			continue
		}
		s.PushUser(u.ID, "Sunucu: "+title, body, "/sunucu", "sunucu-"+level, level == "critical")
	}
}
