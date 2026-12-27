package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/crypt"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
)

const (
	cookieName  = "kokpit_session"
	sessionIdle = 2 * time.Hour  // 2 saat işlem yapılmazsa oturum düşer
	sessionMax  = 12 * time.Hour // en fazla 12 saat
	maxFails    = 5              // 15 dakikada 5 hatalı deneme → kilit
	failWindow  = 15 * 60
)

type ctxKey string

type sessionInfo struct {
	Username string
	// UserID değişmez kullanıcı kimliği: çalışma alanı uygulamalarına her zaman bu
	// verilir (kullanıcı adı değil; bkz. internal/userref).
	UserID string
	TokenH string
	User   store.User // sırları temizlenmiş kopya
	Role   roles.Role
	Device string // Kokpit Mobil'den geldiyse kayıtlı cihazın kimliği
	// DeviceAdmin telefonda yönetici ekranları açık mı (bkz. store.Session)
	DeviceAdmin bool
}

// Admin oturumdaki kullanıcı Yönetici mi?
func (si *sessionInfo) Admin() bool { return si != nil && si.Role.IsAdmin() }

const (
	msgAdminOnly       = "Bu işlem için yönetici yetkisi gerekir"
	msgNoAppAccess     = "Bu uygulama için yetkin yok"
	msgWorkspaceClosed = "Çalışma alanı kapalı; sadece yöneticiler giriş yapabilir"
	msgSuspended       = "Hesabın askıya alınmış; yöneticine başvur"
)

// Kullanıcı yokken de hash hesaplayıp zamanlama farkını gizlemek için sahte hash.
var dummyHash, _ = crypt.HashPassword("kokpit-dummy")

// Aynı TOTP kodunun (zaman adımının) tekrar kullanılmasını engelle.
var usedSteps = struct {
	sync.Mutex
	m map[string]int64
}{m: map[string]int64{}}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// clientIP: panel sadece 127.0.0.1'de dinlediği için istekler cloudflared'den gelir;
// gerçek IP Cloudflare'in CF-Connecting-IP başlığındadır.
func clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" && net.ParseIP(cf) != nil {
			return cf
		}
	}
	return host
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !readLogin(w, r, &req) {
		return
	}
	username, ok := s.checkLogin(w, r, req)
	if !ok {
		return
	}
	ip := clientIP(r)
	s.issueSession(w, r, username)
	s.st.Audit(username, ip, "giris", "panel", true, r.UserAgent())
	s.alerts.Fire("panel_login", ip+username, map[string]string{"kullanici": username, "ip": ip})
	writeJSON(w, map[string]any{"ok": true, "username": username})
}

type loginRequest struct{ Username, Password, Code string }

func readLogin(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(v); err != nil {
		writeErr(w, 400, "Geçersiz istek")
		return false
	}
	return true
}

// checkLogin şifre, 2FA, deneme sınırı ve hesap durumunu denetler. Uygun değilse yanıtı yazar.
func (s *Server) checkLogin(w http.ResponseWriter, r *http.Request, req loginRequest) (username string, passed bool) {
	ip := clientIP(r)
	n := s.st.FailCount(ip, store.Now()-failWindow)
	if n >= maxFails {
		writeErr(w, 429, "Çok fazla hatalı deneme. 15 dakika sonra tekrar dene.")
		return
	}
	username = strings.TrimSpace(req.Username)
	u, found := s.st.User(username)
	ok := false
	if !found || u.PassHash == "" || u.TOTPSecret == "" { // davetli (henüz şifresi yok) kullanıcı da buraya düşer
		crypt.CheckPassword(dummyHash, req.Password)
	} else if crypt.CheckPassword(u.PassHash, req.Password) {
		ok = useTOTP(username, u.TOTPSecret, req.Code)
	}
	if !ok {
		s.st.AddFail(ip)
		s.st.Audit(username, ip, "giris", "panel", false, "hatalı şifre veya 2FA")
		if n+1 >= 3 {
			s.alerts.Fire("panel_login_fail", ip, map[string]string{"ip": ip, "sayi": itoa(n + 1), "kullanici": username})
		}
		time.Sleep(700 * time.Millisecond)
		writeErr(w, 401, "Kullanıcı adı, şifre veya 2FA kodu hatalı")
		return
	}
	s.st.ClearFails(ip)
	// Şifre ve 2FA doğru: durum ve rol kuralları (bilgi sadece kimliğini kanıtlayana gösterilir)
	if u.Status != store.StatusActive {
		s.st.Audit(username, ip, "giris", "panel", false, "hesap aktif değil ("+u.Status+")")
		writeErr(w, 403, msgSuspended)
		return
	}
	if !s.Roles.Resolve(u.Role).IsAdmin() && !s.workspaceEnabled() {
		s.st.Audit(username, ip, "giris", "panel", false, "çalışma alanı kapalı")
		writeErr(w, 403, msgWorkspaceClosed)
		return
	}
	return username, true
}

func (s *Server) session(r *http.Request) (*sessionInfo, bool) {
	if token, ok := bearer(r); ok {
		return s.deviceSession(r, token)
	}
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) != 64 {
		return nil, false
	}
	th := hashToken(c.Value)
	x, ok := s.st.Session(th)
	if !ok {
		return nil, false
	}
	now := store.Now()
	if now > x.ExpiresAt || now-x.LastSeen > int64(sessionIdle.Seconds()) || (s.set.Get().SessionIPBind && x.Device == "" && x.IP != clientIP(r)) {
		s.st.DeleteSession(th)
		return nil, false
	}
	u, still := s.st.User(x.Username)
	// UserID: aynı adla yeniden açılmış bir hesap, eski hesabın oturumunu kullanamaz
	if !still || x.CreatedAt < u.UpdatedAt || u.Status != store.StatusActive || (x.UserID != "" && x.UserID != u.ID) {
		s.st.DeleteSession(th)
		return nil, false
	}
	// Telefonun kaydı kaldırılınca uygulamanın içindeki ekranlar da kapanır
	if x.Device != "" && (s.Mobile == nil || !s.Mobile.Has(u.ID, x.Device)) {
		s.st.DeleteSession(th)
		return nil, false
	}
	role := s.Roles.Resolve(u.Role)
	if !role.IsAdmin() && !s.workspaceEnabled() { // çalışma alanı kapatılınca yönetici olmayanların oturumları düşer
		s.st.DeleteSession(th)
		return nil, false
	}
	if now-x.LastSeen > 30 {
		s.st.TouchSession(th, now)
	}
	return &sessionInfo{Username: x.Username, UserID: u.ID, TokenH: th, User: u.Public(), Role: role, Device: x.Device, DeviceAdmin: x.DeviceAdmin}, true
}

// useTOTP kodu doğrular; aynı zaman adımının tekrar kullanılmasını engeller.
func useTOTP(username, secret, code string) bool {
	if secret == "" {
		return false
	}
	step, err := crypt.ValidateTOTP(secret, code)
	if err != nil {
		return false
	}
	usedSteps.Lock()
	defer usedSteps.Unlock()
	if usedSteps.m[username] >= step {
		return false
	}
	usedSteps.m[username] = step
	return true
}

// newTOTPError yeni kurulan 2FA'da kodun neden tutmadığını söyler. Anahtarı kullanıcı zaten
// gördüğü için saat farkını bildirmek bir şey sızdırmaz.
func newTOTPError(secret, code string) string {
	if d := crypt.TOTPDrift(secret, code); d != 0 {
		way := "ileri"
		if d < 0 {
			way, d = "geri", -d
		}
		return fmt.Sprintf("Telefonunun saati yaklaşık %d dakika %s. Telefonun ayarlarından otomatik saati açıp yeni kodu gir.", int(d.Round(time.Minute)/time.Minute), way)
	}
	return "Kod hatalı veya az önce kullanıldı. Doğrulama uygulamasında birden çok Kokpit kaydı varsa en son eklediğinin kodunu gir."
}

// useNewTOTP yeni kurulan (henüz kaydedilmemiş) sırrın kodunu doğrular. Tekrar kullanım
// engeli ayrı tutulur (aynı zaman adımında az önce eski sırla kod girilmiş olabilir) ve
// başarıda kullanıcının ana sayacı da ilerletilir.
func useNewTOTP(username, secret, code string) bool {
	if !useTOTP("new:"+username, secret, code) {
		return false
	}
	usedSteps.Lock()
	if st := usedSteps.m["new:"+username]; usedSteps.m[username] < st {
		usedSteps.m[username] = st
	}
	usedSteps.Unlock()
	return true
}

// workspaceEnabled çalışma alanı açık mı (kapalıyken sadece yöneticiler giriş yapar).
func (s *Server) workspaceEnabled() bool {
	return s.set != nil && s.set.Get().Workspace.Enabled
}

// requireAuth oturum kontrolü + CSRF koruması (değiştiren isteklerde özel başlık zorunlu).
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		si, ok := s.session(r)
		if !ok {
			writeErr(w, 401, "Oturum yok veya süresi doldu")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Panel") != "1" {
			writeErr(w, 403, "CSRF koruması: geçersiz istek")
			return
		}
		if si.Device != "" {
			if msg := deviceDenied(si, r.URL.Path); msg != "" {
				writeErr(w, 403, msg)
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey("s"), si)))
	}
}

// requireAdmin oturum + CSRF + Yönetici rolü. Sunucu sayfalarının bütün API'leri bununla korunur.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if !sess(r).Admin() {
			writeErr(w, 403, msgAdminOnly)
			return
		}
		next(w, r)
	})
}

// requireApp oturum + CSRF + uygulamada en az min seviyesi.
func (s *Server) requireApp(app string, min roles.Level, next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if !sess(r).Role.Can(app, min) {
			writeErr(w, 403, msgNoAppAccess)
			return
		}
		next(w, r)
	})
}

// isAdmin istekteki oturum Yönetici mi? (requireAuth'tan sonra çağrılır)
func (s *Server) isAdmin(r *http.Request) bool { return sess(r).Admin() }

// sessionUser istekteki oturumun kullanıcı adı ("" = oturum yok).
func sessionUser(r *http.Request) string {
	si, _ := r.Context().Value(ctxKey("s")).(*sessionInfo)
	if si == nil {
		return ""
	}
	return si.Username
}

// sessionUserID istekteki oturumun değişmez kullanıcı kimliği ("" = oturum yok).
// Çalışma alanı veritabanına giden her kullanıcı bununla belirlenir.
func sessionUserID(r *http.Request) string {
	si, _ := r.Context().Value(ctxKey("s")).(*sessionInfo)
	if si == nil {
		return ""
	}
	return si.UserID
}

// sessionRole istekteki oturumun rolü (oturum yoksa izinsiz boş rol).
func sessionRole(r *http.Request) roles.Role {
	si, _ := r.Context().Value(ctxKey("s")).(*sessionInfo)
	if si == nil {
		return roles.Role{}
	}
	return si.Role
}

func sess(r *http.Request) *sessionInfo {
	si, _ := r.Context().Value(ctxKey("s")).(*sessionInfo)
	if si == nil {
		return &sessionInfo{Username: "?"}
	}
	return si
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	s.st.DeleteSession(si.TokenH)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: !s.cfg.Dev, SameSite: http.SameSiteStrictMode})
	s.st.Audit(si.Username, clientIP(r), "cikis", "panel", true, "")
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.meView(r))
}

// meView sözleşmedeki /api/auth/me biçimi. Sunucu bilgileri (sürüm, hostname…) sadece yöneticiye.
func (s *Server) meView(r *http.Request) map[string]any {
	si := sess(r)
	u, _ := s.st.User(si.Username)
	perms := si.Role.Permissions()
	out := map[string]any{
		"username": si.Username, "displayName": u.DisplayName, "title": u.Title, "email": u.Email, "phone": u.Phone,
		"avatar":      u.Avatar,
		"role":        map[string]any{"id": si.Role.ID, "name": si.Role.Name, "admin": si.Role.IsAdmin()},
		"permissions": perms,
		"workspace":   map[string]any{"enabled": s.workspaceEnabled(), "ready": s.workspaceReady()},
		"desktop":     u.Desktop,
	}
	if si.Device != "" { // arayüz uygulamanın içinde: ana ekran, dock ve bazı bölümler gizlenir
		out["app"] = map[string]any{"admin": si.Admin() && si.DeviceAdmin}
	}
	if si.Admin() && s.upd != nil && s.alerts != nil && s.sys != nil {
		us := s.upd.Status()
		out["ip"] = clientIP(r)
		out["telegram"] = s.alerts.TelegramReady()
		out["hostname"] = s.sys.Latest().Hostname
		out["version"] = us.Current
		out["repo"] = us.Repo
		out["updateAvailable"] = us.Available
		out["latestVersion"] = ""
		if us.Latest != nil {
			out["latestVersion"] = us.Latest.Version
		}
	}
	return out
}

// workspaceReady çalışma alanı veritabanı hazır mı? (WorkspaceReady'yi çalışma alanı modülü bağlar)
func (s *Server) workspaceReady() bool {
	if s.WorkspaceReady == nil {
		return false
	}
	return s.WorkspaceReady()
}

type sessionRow struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	IP        string `json:"ip"`
	UA        string `json:"ua"`
	CreatedAt int64  `json:"createdAt"`
	Created   int64  `json:"created"` // 0.6 arayüzü uyumluluğu
	LastSeen  int64  `json:"lastSeen"`
	Current   bool   `json:"current"`
}

func (s *Server) userSessions(username, currentTH string) []sessionRow {
	out := []sessionRow{}
	for _, x := range s.st.Sessions() {
		if x.Username != username || x.Device != "" { // telefonlar ayrı listede
			continue
		}
		out = append(out, sessionRow{x.TokenHash[:16], x.Username, x.IP, x.UA, x.CreatedAt, x.CreatedAt, x.LastSeen, x.TokenHash == currentTH})
	}
	return out
}

// handleSessions oturumdaki kullanıcının kendi oturumları.
func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	writeJSON(w, s.userSessions(si.Username, si.TokenH))
}

// handleSessionDelete kendi oturumlarından birini kapatır.
func (s *Server) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	id := r.PathValue("id")
	if len(id) != 16 {
		writeErr(w, 404, "Oturum bulunamadı")
		return
	}
	for _, x := range s.st.Sessions() {
		if x.Username == si.Username && x.TokenHash[:16] == id {
			s.st.DeleteSession(x.TokenHash)
			s.st.Audit(si.Username, clientIP(r), "oturum-kapat", x.IP, true, "")
			writeJSON(w, map[string]any{"ok": true})
			return
		}
	}
	writeErr(w, 404, "Oturum bulunamadı")
}

// handleKillSessions kullanıcının bu tarayıcı dışındaki bütün oturumlarını kapatır.
func (s *Server) handleKillSessions(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	n := s.st.DeleteUserSessions(si.Username, si.TokenH)
	s.st.Audit(si.Username, clientIP(r), "oturumlari-kapat", "panel", true, itoa(n)+" oturum")
	writeJSON(w, map[string]any{"ok": true, "closed": n})
}

// issueSession yeni bir oturum açar ve çerezini yazar.
func (s *Server) issueSession(w http.ResponseWriter, r *http.Request, username string) {
	s.openSession(w, r, username, "", false)
}

func (s *Server) openSession(w http.ResponseWriter, r *http.Request, username, device string, admin bool) {
	raw := make([]byte, 32)
	rand.Read(raw)
	token := hex.EncodeToString(raw)
	now := store.Now()
	ua := r.UserAgent()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	var uid string
	if u, ok := s.st.User(username); ok {
		uid = u.ID
	}
	s.st.AddSession(store.Session{TokenHash: hashToken(token), Username: username, UserID: uid, IP: clientIP(r), UA: ua,
		CreatedAt: now, LastSeen: now, ExpiresAt: now + int64(sessionMax.Seconds()), Device: device, DeviceAdmin: admin})
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, Secure: !s.cfg.Dev,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionMax.Seconds())})
}
