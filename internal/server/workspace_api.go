package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/OsmanxCan/kokpit/internal/settings"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// workspaceRoutes çalışma alanı ve bildirim uçları. a = oturum, adm = yönetici.
func (s *Server) workspaceRoutes(mux *http.ServeMux, a, adm func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/workspace", adm(s.handleWorkspaceGet))
	mux.HandleFunc("PUT /api/workspace", adm(s.handleWorkspacePut))
	mux.HandleFunc("POST /api/workspace/setup", adm(s.handleWorkspaceSetup))
	mux.HandleFunc("GET /api/notifications", a(s.handleNotifications))
	mux.HandleFunc("POST /api/notifications/read", a(s.handleNotificationsRead))
}

// wsConnGuard Database bağlantısı silinmeden önce: çalışma alanı bağlantısıysa
// 409 yazar ve true döner.
func (s *Server) wsConnGuard(w http.ResponseWriter, id string) bool {
	if s.WS != nil && s.WS.ConnInUse(id) {
		writeErr(w, workspace.ErrConnInUse.Code, workspace.ErrConnInUse.Msg)
		return true
	}
	return false
}

type workspaceView struct {
	Enabled        bool             `json:"enabled"`
	ConnID         string           `json:"connId"`
	DefaultQuotaGB int              `json:"defaultQuotaGB"`
	Status         workspace.Status `json:"status"`
}

func (s *Server) workspaceView(ctx context.Context) workspaceView {
	if s.WS == nil {
		return workspaceView{Status: workspace.Status{Latest: workspace.Latest(), Error: "Database uygulaması kullanılamıyor"}}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	en, conn := s.WS.Config()
	return workspaceView{Enabled: en, ConnID: conn, DefaultQuotaGB: s.set.Get().Workspace.DefaultQuotaGB, Status: s.WS.Status(ctx)}
}

func (s *Server) wsConnName(id string) string {
	if id == "" {
		return "-"
	}
	if c, err := s.WS.Conn(id); err == nil {
		return c.Name
	}
	return id
}

func wsErr(w http.ResponseWriter, err error) {
	code := workspace.StatusOf(err)
	msg := err.Error()
	if code == http.StatusGatewayTimeout {
		msg = "Veritabanı zaman aşımına uğradı"
	}
	writeErr(w, code, msg)
}

func (s *Server) handleWorkspaceGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.workspaceView(r.Context()))
}

func (s *Server) handleWorkspacePut(w http.ResponseWriter, r *http.Request) {
	if s.WS == nil {
		writeErr(w, 503, "Database uygulaması kullanılamıyor")
		return
	}
	var req struct {
		Enabled        *bool   `json:"enabled"`
		ConnID         *string `json:"connId"`
		DefaultQuotaGB *int    `json:"defaultQuotaGB"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.DefaultQuotaGB != nil {
		if *req.DefaultQuotaGB < 0 || *req.DefaultQuotaGB > 1<<20 {
			writeErr(w, 400, "Varsayılan kota 0 ile 1048576 GB arasında olmalı (0 = sınırsız)")
			return
		}
		var prevQ int
		if err := s.set.Update(func(c *settings.Settings) {
			prevQ = c.Workspace.DefaultQuotaGB
			c.Workspace.DefaultQuotaGB = *req.DefaultQuotaGB
		}); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if prevQ != *req.DefaultQuotaGB {
			s.st.Audit(sess(r).Username, clientIP(r), "varsayılan dosya kotası", "çalışma alanı", true,
				strconv.Itoa(prevQ)+" GB → "+strconv.Itoa(*req.DefaultQuotaGB)+" GB (0 = sınırsız)")
		}
	}
	en, conn := s.WS.Config()
	if req.Enabled != nil {
		en = *req.Enabled
	}
	if req.ConnID != nil {
		conn = *req.ConnID
	}
	user, ip := sess(r).Username, clientIP(r)
	prev, err := s.WS.Configure(en, conn)
	if err != nil {
		s.st.Audit(user, ip, "çalışma alanı ayarı", s.wsConnName(conn), false, err.Error())
		wsErr(w, err)
		return
	}
	if prev.ConnID != conn {
		s.st.Audit(user, ip, "çalışma alanı bağlantısı değiştir", s.wsConnName(conn), true, "önceki: "+s.wsConnName(prev.ConnID))
	}
	if prev.Enabled != en {
		act := "çalışma alanını kapat"
		if en {
			act = "çalışma alanını aç"
		}
		s.st.Audit(user, ip, act, s.wsConnName(conn), true, "")
	}
	writeJSON(w, s.workspaceView(r.Context()))
}

func (s *Server) handleWorkspaceSetup(w http.ResponseWriter, r *http.Request) {
	if s.WS == nil {
		writeErr(w, 503, "Database uygulaması kullanılamıyor")
		return
	}
	var req struct {
		ConnID string `json:"connId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.ConnID == "" {
		_, req.ConnID = s.WS.Config()
	}
	user, ip := sess(r).Username, clientIP(r)
	name := s.wsConnName(req.ConnID)
	detail := ""
	if c, err := s.WS.Conn(req.ConnID); err == nil {
		detail = connDesc(c)
	}
	res, err := s.WS.Setup(r.Context(), req.ConnID)
	if err != nil {
		s.st.Audit(user, ip, "çalışma alanı kurulumu", name, false, dbDetail(detail, err))
		wsErr(w, err)
		return
	}
	s.st.Audit(user, ip, "çalışma alanı kurulumu", name, true, fmt.Sprintf("%s · şema %d → %d", detail, res.From, res.To))
	if res.PrevConnID != req.ConnID {
		s.st.Audit(user, ip, "çalışma alanı bağlantısı değiştir", name, true, "önceki: "+s.wsConnName(res.PrevConnID))
	}
	writeJSON(w, s.workspaceView(r.Context()))
}

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	if s.WS == nil {
		writeJSON(w, workspace.NotificationList{Items: []workspace.Notification{}})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	writeJSON(w, s.WS.List(ctx, sess(r).UserID, limit))
}

func (s *Server) handleNotificationsRead(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
		All bool    `json:"all"`
	}
	if !readJSONLimit(w, r, &req, 64<<10) {
		return
	}
	if s.WS == nil {
		wsErr(w, workspace.ErrNotReady)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	if _, err := s.WS.MarkRead(ctx, sess(r).UserID, req.IDs, req.All); err != nil {
		var we *workspace.Error
		if !errors.As(err, &we) { // veritabanı ayrıntısı üyelere gösterilmez
			err = workspace.ErrNotReady
		}
		wsErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
