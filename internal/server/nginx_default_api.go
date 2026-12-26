package server

import (
	"net/http"
	"strings"
	"sync"

	"github.com/OsmanxCan/kokpit/internal/nginx"
)

// nginxDefaultMu aynı anda iki varsayılan site değişikliği yapılmasını engeller.
var nginxDefaultMu sync.Mutex

// handleNginxDefaultPlan varsayılan site düzeltmesinin önizlemesini döner (hiçbir şey değiştirmez).
func (s *Server) handleNginxDefaultPlan(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, nginx.PlanDefault())
}

// handleNginxDefaultApply Kokpit'in varsayılan sitesini kurar.
// İstek: {"confirm": true} — Ubuntu'nun default sitesinin bağlantısının kaldırılmasını onaylar.
func (s *Server) handleNginxDefaultApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	nginxDefaultMu.Lock()
	res, err := nginx.ApplyDefault(req.Confirm)
	nginxDefaultMu.Unlock()
	si := sess(r)
	s.st.Audit(si.Username, clientIP(r), "nginx varsayılan site kur", strings.Join(res.Changed, ", "), err == nil,
		strings.TrimSpace(errStr(err)+" "+res.Output))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "changed": res.Changed, "status": nginx.DefaultCheck()})
}

// handleNginxDefaultRemove Kokpit'in varsayılan sitesini kaldırır.
func (s *Server) handleNginxDefaultRemove(w http.ResponseWriter, r *http.Request) {
	nginxDefaultMu.Lock()
	res, err := nginx.RemoveDefault()
	nginxDefaultMu.Unlock()
	si := sess(r)
	s.st.Audit(si.Username, clientIP(r), "nginx varsayılan siteyi kaldır", strings.Join(res.Changed, ", "), err == nil,
		strings.TrimSpace(errStr(err)+" "+res.Output))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "changed": res.Changed, "status": nginx.DefaultCheck()})
}
