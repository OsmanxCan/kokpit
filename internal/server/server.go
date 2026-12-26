// Package server HTTP API'si ve gömülü arayüzü sunar.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/alerts"
	"github.com/OsmanxCan/kokpit/internal/attachments"
	"github.com/OsmanxCan/kokpit/internal/chat"
	"github.com/OsmanxCan/kokpit/internal/cloudflare"
	"github.com/OsmanxCan/kokpit/internal/config"
	"github.com/OsmanxCan/kokpit/internal/dbapp"
	"github.com/OsmanxCan/kokpit/internal/deploy"
	"github.com/OsmanxCan/kokpit/internal/fener"
	"github.com/OsmanxCan/kokpit/internal/geoip"
	"github.com/OsmanxCan/kokpit/internal/logrules"
	"github.com/OsmanxCan/kokpit/internal/mobile"
	"github.com/OsmanxCan/kokpit/internal/myfiles"
	"github.com/OsmanxCan/kokpit/internal/nginx"
	"github.com/OsmanxCan/kokpit/internal/ports"
	"github.com/OsmanxCan/kokpit/internal/portscan"
	"github.com/OsmanxCan/kokpit/internal/quake"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/security"
	"github.com/OsmanxCan/kokpit/internal/services"
	"github.com/OsmanxCan/kokpit/internal/settings"
	"github.com/OsmanxCan/kokpit/internal/sitewizard"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/system"
	"github.com/OsmanxCan/kokpit/internal/telegram"
	"github.com/OsmanxCan/kokpit/internal/update"
	"github.com/OsmanxCan/kokpit/internal/uptime"
	"github.com/OsmanxCan/kokpit/internal/weblog"
	"github.com/OsmanxCan/kokpit/internal/webpush"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

type Server struct {
	cfg    *config.Config
	st     *store.Store
	set    *settings.Store
	sys    *system.Collector
	svc    *services.Manager
	sec    *security.Analyzer
	alerts *alerts.Engine
	upd    *update.Checker
	webFS  fs.FS
	up     *uptime.Engine
	geo    *geoip.DB
	dep    *deploy.Engine
	bot    *telegram.Bot
	ps     *portscan.Engine
	pw     *ports.Watcher

	Web    *weblog.Analyzer
	CF     *cloudflare.Client
	Rules  *logrules.Engine
	BanAny func(ip, reason string, hours int, action, by string) (string, error)
	Wizard *sitewizard.Wizard
	DB     *dbapp.App
	// Roles 0.7 rolleri (nil olsa da hazır roller çalışır).
	Roles *roles.Store
	// WorkspaceReady çalışma alanı veritabanı hazır mı (çalışma alanı modülü bağlar).
	WorkspaceReady func() bool
	// WS çalışma alanı veritabanı ve bildirimler (nil olabilir).
	WS *workspace.Manager
	// Att not ve görev ekleri (attStore() ile oluşturulur; notes_api.go).
	Att *attachments.Attachments
	// Files kişisel dosyalar (filesSvc() ile oluşturulur; myfiles_api.go).
	Files *myfiles.Service
	// Chat Sohbet servisi ve gerçek zamanlı Hub'ı (chatService() ile oluşturulur; chat_api.go).
	Chat *chat.Service
	// Push telefon bildirimleri (nil olabilir; push_api.go).
	Push *webpush.Service
	// Mobile Kokpit Mobil'in kayıtlı cihazları (nil: kapalı).
	Mobile *mobile.Registry
	// Quakes son depremler, telefon uygulaması için (nil: kapalı).
	Quakes *quake.Watcher
	// notices telefon uygulamasına gidecek bildirimler.
	notices noticeBox
	// Fener Dosya Feneri taraması (fener_api.go); FenerEnv dış komutlar (testte değiştirilir).
	Fener    *fener.Manager
	FenerEnv fener.Env
}

func New(cfg *config.Config, st *store.Store, set *settings.Store, sys *system.Collector, svc *services.Manager,
	sec *security.Analyzer, al *alerts.Engine, upd *update.Checker, web fs.FS, up *uptime.Engine, geo *geoip.DB, dep *deploy.Engine, bot *telegram.Bot,
	ps *portscan.Engine, pw *ports.Watcher) *Server {
	return &Server{cfg: cfg, st: st, set: set, sys: sys, svc: svc, sec: sec, alerts: al, upd: upd, webFS: web, up: up, geo: geo,
		dep: dep, bot: bot, ps: ps, pw: pw}
}

func itoa(n int) string { return strconv.Itoa(n) }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || r.Header.Get("CF-Visitor") != "" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Yetki sarmalayıcıları. Varsayılan: yeni bir sunucu rotası adm ile eklenir.
	// a: herhangi bir aktif kullanıcı (sadece kendi hesabı / ortak bilgiler); adm: Yönetici.
	// Rota yetkilendirmesi route_auth_test.go'da bütün rotalar gezilerek doğrulanır.
	a := s.requireAuth
	adm := s.requireAdmin
	if s.WS != nil && s.st != nil { // kullanıcı kimliği taşıması (migration 6) için dizin
		s.WS.SetUserDirectory(s.st.UserIDs)
	}

	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", a(s.handleLogout))
	mux.HandleFunc("GET /api/auth/me", a(s.handleMe))
	mux.HandleFunc("GET /api/auth/sessions", a(s.handleSessions))
	mux.HandleFunc("POST /api/auth/sessions/kill-others", a(s.handleKillSessions))
	mux.HandleFunc("DELETE /api/auth/sessions/{id}", a(s.handleSessionDelete))

	// Kendi hesabı (her aktif kullanıcı)
	mux.HandleFunc("PUT /api/me/profile", a(s.handleMeProfile))
	mux.HandleFunc("PUT /api/me/desktop", a(s.handleMeDesktop))
	s.pushRoutes(mux, a)
	s.mobileRoutes(mux, a)
	mux.HandleFunc("GET /api/me/wallpaper", a(s.handleMeWallpaper))
	mux.HandleFunc("POST /api/me/wallpaper", a(s.handleMeWallpaperUpload))
	mux.HandleFunc("DELETE /api/me/wallpaper", a(s.handleMeWallpaperDelete))
	mux.HandleFunc("POST /api/me/avatar", a(s.handleMeAvatar))
	mux.HandleFunc("DELETE /api/me/avatar", a(s.handleMeAvatarDelete))
	mux.HandleFunc("POST /api/me/password", a(s.handleMePassword))
	mux.HandleFunc("POST /api/me/2fa/start", a(s.handleMe2FAStart))
	mux.HandleFunc("POST /api/me/2fa/confirm", a(s.handleMe2FAConfirm))
	mux.HandleFunc("GET /api/avatars/{username}", a(s.handleAvatar))
	mux.HandleFunc("GET /api/apps", a(s.handleApps))
	mux.HandleFunc("GET /api/contacts", s.requireApp(roles.AppContacts, roles.View, s.handleContacts))

	// Davet (oturumsuz; hatalı denemeler giriş sayacıyla sınırlanır)
	mux.HandleFunc("GET /api/invite/{token}", s.handleInviteGet)
	mux.HandleFunc("POST /api/invite/{token}/start", s.handleInviteStart)
	mux.HandleFunc("POST /api/invite/{token}/complete", s.handleInviteComplete)

	mux.HandleFunc("GET /api/overview", adm(s.handleOverview))
	mux.HandleFunc("GET /api/system", adm(s.handleSystem))
	mux.HandleFunc("GET /api/system/history", adm(s.handleHistory))
	mux.HandleFunc("GET /api/system/stream", adm(s.handleStream))

	mux.HandleFunc("GET /api/services", adm(s.handleServices))
	mux.HandleFunc("POST /api/services/{kind}/{name}/{action}", adm(s.handleServiceAction))
	mux.HandleFunc("GET /api/services/{kind}/{name}/logs", adm(s.handleLogs))

	mux.HandleFunc("GET /api/nginx", adm(s.handleNginx))
	mux.HandleFunc("GET /api/nginx/remote-cert", adm(s.handleRemoteCert))
	mux.HandleFunc("POST /api/nginx/{action}", adm(s.handleNginxAction))
	mux.HandleFunc("GET /api/nginx/default-site", adm(s.handleNginxDefaultPlan))
	mux.HandleFunc("POST /api/nginx/default-site", adm(s.handleNginxDefaultApply))
	mux.HandleFunc("DELETE /api/nginx/default-site", adm(s.handleNginxDefaultRemove))

	mux.HandleFunc("GET /api/security", adm(s.handleSecurity))
	mux.HandleFunc("POST /api/security/ban", adm(s.handleBan))

	mux.HandleFunc("GET /api/uptime", adm(s.handleUptimeList))
	mux.HandleFunc("GET /api/uptime/suggest", adm(s.handleUptimeSuggest))
	mux.HandleFunc("POST /api/uptime", adm(s.handleUptimeAdd))
	mux.HandleFunc("GET /api/uptime/{id}", adm(s.handleUptimeDetail))
	mux.HandleFunc("PUT /api/uptime/{id}", adm(s.handleUptimeUpdate))
	mux.HandleFunc("DELETE /api/uptime/{id}", adm(s.handleUptimeDelete))
	mux.HandleFunc("POST /api/uptime/{id}/check", adm(s.handleUptimeCheck))

	mux.HandleFunc("GET /api/security/attacks", adm(s.handleAttacks))
	mux.HandleFunc("GET /api/security/scans", adm(s.handleScans))
	mux.HandleFunc("POST /api/security/bans", adm(s.handleScanBan))
	mux.HandleFunc("DELETE /api/security/bans/{ip}", adm(s.handleScanUnban))
	mux.HandleFunc("GET /api/security/ports", adm(s.handlePorts))

	mux.HandleFunc("GET /api/web/report", adm(s.handleWebReport))
	mux.HandleFunc("POST /api/web/realip", adm(s.handleRealIPApply))
	mux.HandleFunc("DELETE /api/web/realip", adm(s.handleRealIPRemove))
	mux.HandleFunc("POST /api/web/ban", adm(s.handleWebBan))

	mux.HandleFunc("GET /api/cloudflare", adm(s.handleCF))
	mux.HandleFunc("POST /api/cloudflare/token", adm(s.handleCFToken))
	mux.HandleFunc("DELETE /api/cloudflare/token", adm(s.handleCFTokenDelete))
	mux.HandleFunc("POST /api/cloudflare/zones/{id}/attack", adm(s.handleCFAttack))
	mux.HandleFunc("GET /api/cloudflare/zones/{id}/events", adm(s.handleCFEvents))
	mux.HandleFunc("DELETE /api/cloudflare/bans/{ip}", adm(s.handleCFUnban))

	mux.HandleFunc("GET /api/sitewizard", adm(s.handleWizard))
	mux.HandleFunc("POST /api/sitewizard/preview", adm(s.handleWizardPreview))
	mux.HandleFunc("POST /api/sitewizard", adm(s.handleWizardCreate))
	mux.HandleFunc("DELETE /api/sitewizard/{host}", adm(s.handleWizardRemove))
	mux.HandleFunc("GET /api/sitewizard/jobs/{id}", adm(s.handleWizardJob))

	mux.HandleFunc("GET /api/logrules", adm(s.handleLogRules))
	mux.HandleFunc("POST /api/logrules", adm(s.handleLogRuleSave))
	mux.HandleFunc("PUT /api/logrules/{id}", adm(s.handleLogRuleSave))
	mux.HandleFunc("DELETE /api/logrules/{id}", adm(s.handleLogRuleDelete))
	mux.HandleFunc("POST /api/logrules/test", adm(s.handleLogRuleTest))

	mux.HandleFunc("GET /api/firewall", adm(s.handleFirewall))
	mux.HandleFunc("POST /api/firewall/rules", adm(s.handleFirewallAdd))
	mux.HandleFunc("DELETE /api/firewall/rules/{num}", adm(s.handleFirewallDelete))
	mux.HandleFunc("POST /api/firewall/state", adm(s.handleFirewallState))

	mux.HandleFunc("GET /api/files/roots", adm(s.handleFileRoots))
	mux.HandleFunc("GET /api/files/browse", adm(s.handleFileBrowse))
	mux.HandleFunc("POST /api/files/roots", adm(s.handleFileGrant))
	mux.HandleFunc("PUT /api/files/roots/{name}", adm(s.handleFileRootUpdate))
	mux.HandleFunc("DELETE /api/files/roots/{name}", adm(s.handleFileRevoke))
	mux.HandleFunc("GET /api/files/list", adm(s.handleFileList))
	mux.HandleFunc("GET /api/files/read", adm(s.handleFileRead))
	mux.HandleFunc("GET /api/files/download", adm(s.handleFileDownload))
	mux.HandleFunc("GET /api/files/zip", adm(s.handleFileZip))
	mux.HandleFunc("POST /api/files/write", adm(s.handleFileWrite))
	mux.HandleFunc("POST /api/files/mkdir", adm(s.handleFileMkdir))
	mux.HandleFunc("POST /api/files/move", adm(s.handleFileMove))
	mux.HandleFunc("POST /api/files/delete", adm(s.handleFileDelete))
	mux.HandleFunc("POST /api/files/upload", adm(s.handleFileUpload))
	mux.HandleFunc("POST /api/files/upload/cancel", adm(s.handleFileUploadCancel))

	mux.HandleFunc("GET /api/terminal", adm(s.handleTerminal))

	mux.HandleFunc("GET /api/telegram/status", adm(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.bot.Status()) }))

	mux.HandleFunc("GET /api/deploy", adm(s.handleDeployList))
	mux.HandleFunc("POST /api/deploy", adm(s.handleDeploySave))
	mux.HandleFunc("PUT /api/deploy/{id}", adm(s.handleDeploySave))
	mux.HandleFunc("DELETE /api/deploy/{id}", adm(s.handleDeployDelete))
	mux.HandleFunc("POST /api/deploy/{id}/run", adm(s.handleDeployRun))
	mux.HandleFunc("GET /api/deploy/{id}/runs", adm(s.handleDeployRuns))
	mux.HandleFunc("GET /api/deploy/{id}/commits", adm(s.handleDeployCommits))
	mux.HandleFunc("GET /api/deploy/runs/{rid}/log", adm(s.handleDeployLog))
	mux.HandleFunc("POST /api/deploy/runs/{rid}/cancel", adm(s.handleDeployCancel))

	mux.HandleFunc("GET /api/alerts", adm(s.handleAlerts))
	s.fenerRoutes(mux, adm)
	mux.HandleFunc("POST /api/alerts/test", adm(s.handleAlertTest))
	mux.HandleFunc("GET /api/audit", adm(s.handleAudit))

	mux.HandleFunc("GET /api/settings", adm(s.handleSettingsGet))
	mux.HandleFunc("PUT /api/settings", adm(s.handleSettingsPut))
	mux.HandleFunc("GET /api/settings/events", adm(s.handleEvents))
	mux.HandleFunc("POST /api/settings/preview", adm(s.handlePreview))
	mux.HandleFunc("POST /api/settings/telegram/test", adm(s.handleTelegramTest))
	mux.HandleFunc("POST /api/settings/events/{id}/test", adm(s.handleEventTest))
	mux.HandleFunc("GET /api/settings/services", adm(s.handleAllServices))

	// Kullanıcılar ve roller (0.7, yönetici)
	mux.HandleFunc("GET /api/users", adm(s.handleUsers))
	mux.HandleFunc("POST /api/users/2fa", adm(s.handleNew2FA))
	mux.HandleFunc("POST /api/users", adm(s.handleUserSave))
	mux.HandleFunc("POST /api/users/invite", adm(s.handleUserInvite))
	mux.HandleFunc("POST /api/users/{name}/invite", adm(s.handleUserReinvite))
	mux.HandleFunc("PUT /api/users/{name}", adm(s.handleUserUpdate))
	mux.HandleFunc("DELETE /api/users/{name}", adm(s.handleUserDelete))
	mux.HandleFunc("GET /api/users/{name}/sessions", adm(s.handleUserSessions))
	mux.HandleFunc("DELETE /api/users/{name}/sessions", adm(s.handleUserSessionsDelete))
	mux.HandleFunc("POST /api/account/password", adm(s.handlePassword))
	mux.HandleFunc("GET /api/roles", adm(s.handleRoles))
	mux.HandleFunc("POST /api/roles", adm(s.handleRoleCreate))
	mux.HandleFunc("PUT /api/roles/{id}", adm(s.handleRoleUpdate))
	mux.HandleFunc("DELETE /api/roles/{id}", adm(s.handleRoleDelete))

	mux.HandleFunc("GET /api/update", adm(s.handleUpdateStatus))
	mux.HandleFunc("POST /api/update/check", adm(s.handleUpdateCheck))
	mux.HandleFunc("POST /api/update/apply", adm(s.handleUpdateApply))

	if s.DB != nil {
		// Database uygulaması: izin seviyesi + rolün bağlantı listesi (bkz. db_api.go dbRoute)
		v, e, m := roles.View, roles.Edit, roles.Manage
		mux.HandleFunc("GET /api/db/connections", s.dbRoute(v, s.handleDBConns))
		mux.HandleFunc("POST /api/db/connections", s.dbRoute(m, s.handleDBConnCreate))
		mux.HandleFunc("PUT /api/db/connections/{id}", s.dbRoute(m, s.handleDBConnUpdate))
		mux.HandleFunc("DELETE /api/db/connections/{id}", s.dbRoute(m, s.handleDBConnDelete))
		mux.HandleFunc("POST /api/db/test", s.dbRoute(m, s.handleDBTest))
		mux.HandleFunc("GET /api/db/tools", s.dbRoute(v, s.handleDBTools))
		mux.HandleFunc("GET /api/db/{id}/databases", s.dbRoute(v, s.handleDBDatabases))
		mux.HandleFunc("GET /api/db/{id}/schemas", s.dbRoute(v, s.handleDBSchemas))
		mux.HandleFunc("GET /api/db/{id}/tables", s.dbRoute(v, s.handleDBTables))
		mux.HandleFunc("GET /api/db/{id}/structure", s.dbRoute(v, s.handleDBStructure))
		mux.HandleFunc("POST /api/db/{id}/rows", s.dbRoute(v, s.handleDBRows))
		mux.HandleFunc("POST /api/db/{id}/row", s.dbRoute(e, s.handleDBRow))
		mux.HandleFunc("POST /api/db/{id}/query", s.dbRoute(v, s.handleDBQuery)) // değiştiren sorgu için edit: işleyicide
		mux.HandleFunc("GET /api/db/{id}/history", s.dbRoute(v, s.handleDBHistory))
		mux.HandleFunc("GET /api/db/{id}/saved", s.dbRoute(v, s.handleDBSaved))
		mux.HandleFunc("POST /api/db/{id}/saved", s.dbRoute(e, s.handleDBSavedAdd))
		mux.HandleFunc("DELETE /api/db/{id}/saved/{sid}", s.dbRoute(e, s.handleDBSavedDelete))
		mux.HandleFunc("POST /api/db/{id}/export", s.dbRoute(v, s.handleDBExport))
		mux.HandleFunc("GET /api/db/{id}/dump", s.dbRoute(v, s.handleDBDump))
		mux.HandleFunc("POST /api/db/{id}/import", s.dbRoute(e, s.handleDBImport))
	}

	s.workspaceRoutes(mux, a, adm) // çalışma alanı + bildirimler (workspace_api.go)
	s.notesRoutes(mux, a)          // Notlar + ekler (notes_api.go)
	s.tasksRoutes(mux, a)          // Görevler (tasks_api.go)
	s.filesRoutes(mux, a)          // Dosyalarım + Kod (myfiles_api.go)
	s.galleryRoutes(mux, a)        // Galeri + fotoğraf/video işleyici (gallery_api.go)
	s.mediaRoutes(mux, a)          // Medya (media_api.go)
	s.chatRoutes(mux, a)           // Sohbet + WebSocket (chat_api.go)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeErr(w, 404, "Bulunamadı") })
	mux.Handle("/", s.spa())
	return securityHeaders(mux)
}

// spa gömülü React uygulamasını sunar; bilinmeyen yollar index.html'e düşer.
func (s *Server) spa() http.Handler {
	fileServer := http.FileServer(http.FS(s.webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := s.webFS.Open(p); err == nil {
				f.Close()
				switch {
				case strings.HasPrefix(p, "assets/"):
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				case p == "sw.js":
					// service worker güncellemesi hemen fark edilsin
					w.Header().Set("Cache-Control", "no-cache")
					w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				case p == "manifest.webmanifest":
					w.Header().Set("Cache-Control", "no-cache")
					w.Header().Set("Content-Type", "application/manifest+json")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		b, err := fs.ReadFile(s.webFS, "index.html")
		if err != nil {
			http.Error(w, "Arayüz derlenmemiş (web/dist yok)", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	})
}

// ---------- genel bakış ----------

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	snap := s.sys.Latest()
	snap.Procs = nil
	type count struct {
		Total   int `json:"total"`
		Healthy int `json:"healthy"`
	}
	counts := map[string]*count{"pm2": {}, "docker": {}, "systemd": {}}
	var problems []services.Item
	var wg sync.WaitGroup
	var mu sync.Mutex
	for kind, fn := range map[string]func() ([]services.Item, error){
		"pm2": s.svc.PM2, "docker": s.svc.Docker, "systemd": func() ([]services.Item, error) { return s.svc.Systemd(false) },
	} {
		wg.Add(1)
		go func(kind string, fn func() ([]services.Item, error)) {
			defer wg.Done()
			items, err := fn()
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, it := range items {
				counts[kind].Total++
				if it.Healthy {
					counts[kind].Healthy++
				} else if kind != "systemd" || it.User == "izleniyor" || strings.HasPrefix(it.Status, "failed") {
					problems = append(problems, it)
				}
			}
		}(kind, fn)
	}
	wg.Wait()
	rep := s.sec.Get(5 * time.Minute)
	var failed []security.Check
	for _, c := range rep.Checks {
		if !c.OK {
			failed = append(failed, c)
		}
	}
	al := s.st.Alerts(8)
	sites, _ := nginx.Sites()
	ut, uu, ud := s.up.Counts()
	writeJSON(w, map[string]any{
		"uptime": map[string]int{"total": ut, "up": uu, "down": ud},
		"system": snap, "counts": counts, "problems": problems,
		"security": map[string]any{"score": rep.Score, "failed": failed, "sshFail24h": rep.SSHFail24h, "banned": len(rep.Banned), "ufw": rep.UFW},
		"alerts":   al, "sites": sites,
	})
}

// ---------- sistem ----------

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"latest": s.sys.Latest()}
	if r.URL.Query().Get("ring") != "0" { // telefon grafiği özet geçmişten çizer
		out["ring"] = s.sys.Ring()
	}
	writeJSON(w, out)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	rng := map[string]int64{"1h": 3600, "6h": 6 * 3600, "24h": 86400, "7d": 7 * 86400}[r.URL.Query().Get("range")]
	if rng == 0 {
		rng = 86400
	}
	writeJSON(w, s.st.Metrics(store.Now()-rng, 300))
}

func sseStart(w http.ResponseWriter) (http.Flusher, bool) {
	f, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "akış desteklenmiyor")
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	f.Flush()
	return f, true
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	f, ok := sseStart(w)
	if !ok {
		return
	}
	ch, cancel := s.sys.Subscribe()
	defer cancel()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		f.Flush()
	}
	send(s.sys.Latest())
	for {
		select {
		case <-r.Context().Done():
			return
		case snap := <-ch:
			send(snap)
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			f.Flush()
		}
	}
}

// ---------- projeler / servisler ----------

func (s *Server) handleServices(w http.ResponseWriter, r *http.Request) {
	all := r.URL.Query().Get("all") == "1"
	res := map[string]any{}
	errs := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for kind, fn := range map[string]func() ([]services.Item, error){
		"pm2": s.svc.PM2, "docker": s.svc.Docker, "systemd": func() ([]services.Item, error) { return s.svc.Systemd(all) },
	} {
		wg.Add(1)
		go func(kind string, fn func() ([]services.Item, error)) {
			defer wg.Done()
			items, err := fn()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs[kind] = err.Error()
				items = []services.Item{}
			}
			res[kind] = items
		}(kind, fn)
	}
	wg.Wait()
	res["errors"] = errs
	writeJSON(w, res)
}

func (s *Server) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	kind, name, action := r.PathValue("kind"), r.PathValue("name"), r.PathValue("action")
	si := sess(r)
	out, err := s.svc.Action(kind, name, action)
	s.st.Audit(si.Username, clientIP(r), kind+" "+action, name, err == nil, out)
	if err != nil {
		writeErr(w, 500, strings.TrimSpace(err.Error()+"\n"+out))
		return
	}
	writeJSON(w, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	kind, name := r.PathValue("kind"), r.PathValue("name")
	lines, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if lines <= 0 || lines > 2000 {
		lines = 200
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	cmd, err := s.svc.LogCommand(ctx, kind, name, lines)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	go func() { cmd.Wait(); pw.Close() }()
	go func() { <-ctx.Done(); pr.Close() }()
	f, ok := sseStart(w)
	if !ok {
		return
	}
	lineCh := make(chan string, 256)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			select {
			case lineCh <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
		close(lineCh)
	}()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	var batch []string
	flush := func() {
		if len(batch) == 0 {
			return
		}
		b, _ := json.Marshal(batch)
		fmt.Fprintf(w, "data: %s\n\n", b)
		f.Flush()
		batch = batch[:0]
	}
	for {
		select {
		case <-ctx.Done():
			return
		case l, ok := <-lineCh:
			if !ok {
				flush()
				fmt.Fprint(w, "event: end\ndata: {}\n\n")
				f.Flush()
				return
			}
			batch = append(batch, l)
			if len(batch) >= 200 {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

// ---------- nginx ----------

func (s *Server) handleNginx(w http.ResponseWriter, r *http.Request) {
	sites, err := nginx.Sites()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, sites)
}

func (s *Server) handleRemoteCert(w http.ResponseWriter, r *http.Request) {
	host := r.URL.Query().Get("host")
	if host == "" || strings.ContainsAny(host, "/: ") {
		writeErr(w, 400, "geçersiz host")
		return
	}
	start := time.Now()
	exp, issuer, err := nginx.RemoteCert(host)
	res := map[string]any{"host": host, "expiry": exp, "issuer": issuer, "ms": time.Since(start).Milliseconds()}
	if err != nil {
		res["error"] = err.Error()
	}
	writeJSON(w, res)
}

func (s *Server) handleNginxAction(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	var out string
	var err error
	switch r.PathValue("action") {
	case "test":
		out, err = nginx.Test()
	case "reload":
		out, err = nginx.Reload()
		s.st.Audit(si.Username, clientIP(r), "nginx reload", "nginx", err == nil, out)
	default:
		writeErr(w, 404, "bilinmeyen işlem")
		return
	}
	writeJSON(w, map[string]any{"ok": err == nil, "output": out})
}

// ---------- güvenlik ----------

func (s *Server) handleSecurity(w http.ResponseWriter, r *http.Request) {
	age := 2 * time.Minute
	if r.URL.Query().Get("fresh") == "1" {
		age = 0
	}
	writeJSON(w, s.sec.Get(age))
}

func (s *Server) handleBan(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	var req struct {
		IP  string `json:"ip"`
		Ban bool   `json:"ban"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil {
		writeErr(w, 400, "geçersiz istek")
		return
	}
	if req.Ban && req.IP == clientIP(r) {
		writeErr(w, 400, "Kendi IP adresini banlayamazsın")
		return
	}
	out, err := security.Ban(req.IP, req.Ban)
	act := map[bool]string{true: "ip ban", false: "ip unban"}[req.Ban]
	s.st.Audit(si.Username, clientIP(r), act, req.IP, err == nil, out)
	if err != nil {
		writeErr(w, 500, strings.TrimSpace(err.Error()+" "+out))
		return
	}
	s.sec.Get(0)
	writeJSON(w, map[string]any{"ok": true})
}

// ---------- bildirim / kayıt ----------

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"alerts": s.st.Alerts(200), "telegram": s.alerts.TelegramReady()})
}

func (s *Server) handleAlertTest(w http.ResponseWriter, r *http.Request) {
	if err := s.alerts.SendTest("test", ""); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.st.AuditList(300))
}

// ---------- güncelleme ----------

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.upd.Status())
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	s.upd.Check()
	writeJSON(w, s.upd.Status())
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	from := s.upd.Current
	ver, err := s.upd.Apply()
	s.st.Audit(si.Username, clientIP(r), "guncelle", from+" → "+ver, err == nil, errStr(err))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.alerts.Fire("update_done", ver, map[string]string{"eski": from, "yeni": ver})
	s.st.Flush()
	writeJSON(w, map[string]any{"ok": true, "version": ver})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	// Yanıt gittikten sonra çık; systemd (Restart=always) yeni binary ile başlatır.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		os.Exit(0)
	}()
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
