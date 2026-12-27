package server

// 0.7: kullanıcılar, davetler, roller, profil, kişiler ve uygulama listesi.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/OsmanxCan/kokpit/internal/crypt"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
)

const (
	inviteTTL      = 10 * time.Minute // süre seçilmezse
	inviteTOTPTTL  = 30 * time.Minute // 2FA kurulumuna başlayana tanınan süre
	onlineWindow   = 120              // saniye: bu süre içinde görülen oturum = çevrimiçi
	minPasswordLen = 12
	msgInviteBad   = "Davet bağlantısı geçersiz veya süresi dolmuş"
	msgTooMany     = "Çok fazla hatalı deneme. 15 dakika sonra tekrar dene."
	msgLastAdmin   = "Son aktif yönetici kaldırılamaz, askıya alınamaz veya rolü değiştirilemez"
	msgUserMissing = "Kullanıcı bulunamadı"
)

// ---------- ortak yardımcılar ----------

func validatePassword(pw string) string {
	if utf8.RuneCountInString(pw) < minPasswordLen {
		return "Şifre en az 12 karakter olmalı"
	}
	if len(pw) > 1024 {
		return "Şifre çok uzun"
	}
	return ""
}

func hasCtl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }

var phoneRe = regexp.MustCompile(`^[0-9+()\-. ]{0,30}$`)

type profileInput struct {
	DisplayName *string `json:"displayName"`
	Title       *string `json:"title"`
	Email       *string `json:"email"`
	Phone       *string `json:"phone"`
}

// apply profil alanlarını doğrulayıp kullanıcıya yazar (nil alanlar değişmez).
func (p profileInput) apply(u *store.User) string {
	trim := func(v *string) string { return strings.TrimSpace(*v) }
	if p.DisplayName != nil {
		v := trim(p.DisplayName)
		if utf8.RuneCountInString(v) > 60 || hasCtl(v) {
			return "Görünen ad en fazla 60 karakter olabilir"
		}
		u.DisplayName = v
	}
	if p.Title != nil {
		v := trim(p.Title)
		if utf8.RuneCountInString(v) > 80 || hasCtl(v) {
			return "Unvan en fazla 80 karakter olabilir"
		}
		u.Title = v
	}
	if p.Email != nil {
		v := trim(p.Email)
		if v != "" {
			a, err := mail.ParseAddress(v)
			if len(v) > 120 || err != nil || a.Address != v || a.Name != "" || hasCtl(v) {
				return "E-posta adresi geçersiz"
			}
		}
		u.Email = v
	}
	if p.Phone != nil {
		v := trim(p.Phone)
		if !phoneRe.MatchString(v) {
			return "Telefon en fazla 30 karakter olabilir; rakam, boşluk ve + ( ) - . kullanılabilir"
		}
		u.Phone = v
	}
	return ""
}

func activeAdmins(all []store.User, except string) int {
	n := 0
	for _, x := range all {
		if x.Username != except && x.Role == roles.Admin && x.Status == store.StatusActive {
			n++
		}
	}
	return n
}

var errLastAdmin = errors.New(msgLastAdmin)

// guardLastAdmin: değişiklikten önce aktif yönetici olan kullanıcı, sonra olmayacaksa
// başka aktif yönetici kalmalı.
func guardLastAdmin(before, after store.User, all []store.User) error {
	wasAdmin := before.Role == roles.Admin && before.Status == store.StatusActive
	stillAdmin := after.Role == roles.Admin && after.Status == store.StatusActive
	if wasAdmin && !stillAdmin && activeAdmins(all, before.Username) == 0 {
		return errLastAdmin
	}
	return nil
}

func (s *Server) presence() map[string]int64 { return s.st.LastSeen() }

func isOnline(last int64) bool { return last > 0 && store.Now()-last <= onlineWindow }

type userView struct {
	Username        string `json:"username"`
	DisplayName     string `json:"displayName"`
	Title           string `json:"title"`
	Email           string `json:"email"`
	Phone           string `json:"phone"`
	Avatar          bool   `json:"avatar"`
	Role            string `json:"role"`
	RoleName        string `json:"roleName"`
	Status          string `json:"status"`
	CreatedAt       int64  `json:"createdAt"`
	UpdatedAt       int64  `json:"updatedAt"`
	LastSeen        int64  `json:"lastSeen"`
	Online          bool   `json:"online"`
	InviteExpiresAt int64  `json:"inviteExpiresAt,omitempty"`
	// QuotaGB kişisel dosyalar kotası (0 = varsayılan kota); UsedBytes kullanım (çalışma alanı hazırsa).
	QuotaGB   float64 `json:"quotaGB"`
	UsedBytes *int64  `json:"usedBytes,omitempty"`
}

func (s *Server) userView(u store.User, seen map[string]int64) userView {
	v := userView{Username: u.Username, DisplayName: u.DisplayName, Title: u.Title, Email: u.Email, Phone: u.Phone,
		Avatar: u.Avatar, Role: u.Role, RoleName: s.Roles.Resolve(u.Role).Name, Status: u.Status,
		CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt, LastSeen: seen[u.Username], Online: isOnline(seen[u.Username]),
		QuotaGB: float64(u.QuotaBytes) / (1 << 30)}
	if u.Status == store.StatusInvited && u.InviteHash != "" {
		v.InviteExpiresAt = u.InviteExpires
	}
	return v
}

func (s *Server) avatarDir() string { return filepath.Join(s.cfg.DataDir, "avatars") }

// avatarPath kullanıcı adının yol olarak güvenli olduğundan emin olur.
func (s *Server) avatarPath(username string) (string, bool) {
	if !usernameRe.MatchString(username) || strings.Trim(username, ".") == "" {
		return "", false
	}
	return filepath.Join(s.avatarDir(), username+".png"), true
}

// newInviteToken 32 bayt rastgele token ve SHA-256 özeti.
func newInviteToken() (token, hash string) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token)
}

// ---------- kullanıcılar (yönetici) ----------

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	seen := s.presence()
	used := s.filesUsage(r.Context())
	out := []userView{}
	for _, u := range s.st.Users() {
		v := s.userView(u, seen)
		if n, ok := used[u.ID]; ok { // kullanım kimlikle: dosyalar + ekler
			v.UsedBytes = &n
		} else if used != nil {
			v.UsedBytes = new(int64)
		}
		out = append(out, v)
	}
	writeJSON(w, map[string]any{"users": out, "me": sess(r).Username})
}

// inviteTTLs yöneticinin seçebildiği geçerlilik süreleri (dakika).
var inviteTTLs = []int{10, 60, 24 * 60, 7 * 24 * 60}

// inviteFor istenen süreyi çözer; 0 varsayılandır.
func inviteFor(minutes int) (time.Duration, bool) {
	if minutes == 0 {
		return inviteTTL, true
	}
	return time.Duration(minutes) * time.Minute, slices.Contains(inviteTTLs, minutes)
}

func (s *Server) handleUserInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Role        string `json:"role"`
		Minutes     int    `json:"minutes"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ttl, ok := inviteFor(req.Minutes)
	if !ok {
		writeErr(w, 400, "Geçersiz davet süresi")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if msg := s.newUsernameError(req.Username); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if req.Role == "" {
		req.Role = roles.Member
	}
	if _, ok := s.Roles.Get(req.Role); !ok {
		writeErr(w, 400, "Rol bulunamadı")
		return
	}
	u := store.User{Username: req.Username, Role: req.Role, Status: store.StatusInvited}
	dn := req.DisplayName
	if msg := (profileInput{DisplayName: &dn}).apply(&u); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	token, hash := newInviteToken()
	u.InviteHash, u.InviteExpires = hash, time.Now().Add(ttl).Unix()
	err := s.st.CreateUser(u)
	s.st.Audit(sess(r).Username, clientIP(r), "kullanici davet", req.Username, err == nil, "rol: "+req.Role+" "+errStr(err))
	if err != nil {
		code := 500
		if errors.Is(err, store.ErrUserExists) {
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	nu, _ := s.st.User(req.Username)
	s.removeStaleAvatar(nu.Username)
	writeJSON(w, map[string]any{"user": s.userView(nu, nil), "invitePath": "/davet/" + token, "expiresAt": u.InviteExpires})
}

func (s *Server) handleUserReinvite(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Minutes int `json:"minutes"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &req) {
		return
	}
	ttl, ok := inviteFor(req.Minutes)
	if !ok {
		writeErr(w, 400, "Geçersiz davet süresi")
		return
	}
	token, hash := newInviteToken()
	exp := time.Now().Add(ttl).Unix()
	_, err := s.st.ModifyUser(name, func(u *store.User, _ []store.User) error {
		if u.Status != store.StatusInvited {
			return errors.New("Sadece daveti tamamlanmamış kullanıcılar için yeni davet oluşturulabilir")
		}
		u.InviteHash, u.InviteExpires = hash, exp // eski token geçersiz olur
		u.InviteTOTP, u.InviteTOTPExp = "", 0
		return nil
	})
	s.st.Audit(sess(r).Username, clientIP(r), "kullanici davet yenile", name, err == nil, errStr(err))
	if err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"invitePath": "/davet/" + token, "expiresAt": exp})
}

func userErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrUserNotFound):
		writeErr(w, 404, msgUserMissing)
	case errors.Is(err, store.ErrUserExists):
		writeErr(w, 409, err.Error())
	default:
		writeErr(w, 400, err.Error())
	}
}

func (s *Server) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Role    *string  `json:"role"`
		Status  *string  `json:"status"`
		QuotaGB *float64 `json:"quotaGB"`
		profileInput
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	si := sess(r)
	if req.Role != nil {
		if _, ok := s.Roles.Get(*req.Role); !ok {
			writeErr(w, 400, "Rol bulunamadı")
			return
		}
	}
	if req.Status != nil && *req.Status != store.StatusActive && *req.Status != store.StatusSuspended {
		writeErr(w, 400, "Durum active veya suspended olmalı")
		return
	}
	if req.QuotaGB != nil && (*req.QuotaGB < 0 || *req.QuotaGB > 1<<20 || *req.QuotaGB != *req.QuotaGB) {
		writeErr(w, 400, "Kota 0 ile 1048576 GB arasında olmalı (0 = varsayılan kota)")
		return
	}
	if req.Status != nil && *req.Status == store.StatusSuspended && name == si.Username {
		writeErr(w, 400, "Kendi hesabını askıya alamazsın")
		return
	}
	var before store.User
	u, err := s.st.ModifyUser(name, func(u *store.User, all []store.User) error {
		before = *u
		if msg := req.profileInput.apply(u); msg != "" {
			return errors.New(msg)
		}
		if req.Role != nil {
			u.Role = *req.Role
		}
		if req.QuotaGB != nil {
			u.QuotaBytes = int64(*req.QuotaGB * (1 << 30))
		}
		if req.Status != nil && *req.Status != u.Status {
			if u.Status == store.StatusInvited {
				return errors.New("Davetli kullanıcı daveti tamamlayınca aktif olur; daveti iptal etmek için kullanıcıyı sil")
			}
			u.Status = *req.Status
		}
		return guardLastAdmin(before, *u, all)
	})
	detail := ""
	if err == nil {
		if before.Role != u.Role {
			detail += "rol: " + before.Role + " → " + u.Role + " "
		}
		if before.Status != u.Status {
			detail += "durum: " + before.Status + " → " + u.Status + " "
		}
		if before.QuotaBytes != u.QuotaBytes {
			detail += "kota: " + quotaText(before.QuotaBytes) + " → " + quotaText(u.QuotaBytes)
		}
	}
	s.st.Audit(si.Username, clientIP(r), "kullanici duzenle", name, err == nil, strings.TrimSpace(detail+" "+errStr(err)))
	if err != nil {
		userErr(w, err)
		return
	}
	if u.Status == store.StatusSuspended {
		s.st.DeleteUserSessions(name)
	}
	s.chatRecheck(u.ID) // askıya alındı veya rolü Sohbet'i kapsamıyor: açık bağlantılar kapanır
	writeJSON(w, s.userView(u, s.presence()))
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	// 0.6 arayüzü gövdede currentPassword gönderir; gelirse doğrulanır.
	var req struct {
		CurrentPassword string `json:"currentPassword"`
	}
	if r.ContentLength != 0 {
		if !readJSON(w, r, &req) {
			return
		}
	}
	name := r.PathValue("name")
	si := sess(r)
	if name == si.Username {
		writeErr(w, 400, "Kendi hesabını silemezsin")
		return
	}
	if req.CurrentPassword != "" && !s.checkCurrent(w, r, req.CurrentPassword) {
		return
	}
	var deletedID string
	err := s.st.DeleteUserChecked(name, func(u store.User, all []store.User) error {
		deletedID = u.ID
		after := u
		after.Status = ""
		return guardLastAdmin(u, after, all)
	})
	s.st.Audit(si.Username, clientIP(r), "kullanici silindi", name, err == nil, errStr(err))
	if err != nil {
		userErr(w, err)
		return
	}
	if p, ok := s.avatarPath(name); ok {
		os.Remove(p)
	}
	if p, ok := s.wallpaperPath(deletedID); ok {
		os.Remove(p)
	}
	usedSteps.Lock()
	delete(usedSteps.m, name)
	delete(usedSteps.m, "new:"+name) // aynı adla açılacak yeni hesabın ilk 2FA kodu reddedilmesin
	usedSteps.Unlock()
	// Çalışma alanı verisi kullanıcı kimliğiyle tutulur: aynı adla açılacak yeni hesap
	// (yeni kimlik) eski hesabın verisini görmez. Yerel kullanıcıya özel ayarlar silinir.
	s.forgetLocalUserState(deletedID)
	if s.Push != nil && deletedID != "" {
		s.Push.ForgetUser(deletedID)
	}
	if s.Mobile != nil && deletedID != "" {
		s.Mobile.ForgetUser(deletedID)
	}
	if s.WS != nil && deletedID != "" {
		// paylaşım, üyelik ve atamaları temizle; çalışma alanına ulaşılamazsa başlangıç taraması temizler
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		if err := s.WS.PurgeUser(ctx, deletedID); err != nil {
			log.Printf("silinen kullanıcı kayıtları temizlenemedi: %v", err)
		}
		cancel()
	}
	s.chatRecheck(deletedID)
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleUserSessions(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.st.User(name); !ok {
		writeErr(w, 404, msgUserMissing)
		return
	}
	writeJSON(w, s.userSessions(name, sess(r).TokenH))
}

func (s *Server) handleUserSessionsDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.st.User(name); !ok {
		writeErr(w, 404, msgUserMissing)
		return
	}
	si := sess(r)
	var n int
	if name == si.Username {
		n = s.st.DeleteUserSessions(name, si.TokenH) // kendi oturumu açık kalsın
	} else {
		n = s.st.DeleteUserSessions(name)
	}
	if u, _ := s.st.User(name); s.Mobile != nil && u.ID != "" {
		n += len(s.Mobile.List(u.ID))
		if _, err := s.Mobile.ForgetUser(u.ID); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	s.st.Audit(si.Username, clientIP(r), "kullanici oturumlari kapat", name, true, itoa(n)+" oturum")
	writeJSON(w, map[string]any{"ok": true, "count": n})
}

// handleUserSave (0.2'den kalma, yönetici) şifre + 2FA ile kullanıcı ekler veya bir kullanıcının
// 2FA'sını (ve isteğe bağlı şifresini) yeniler. Yeni kullanıcı gövdedeki rolü alır (varsayılan üye).
func (s *Server) handleUserSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username        string `json:"username"`
		Password        string `json:"password"`
		Code            string `json:"code"`
		CurrentPassword string `json:"currentPassword"`
		Role            string `json:"role"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !s.checkCurrent(w, r, req.CurrentPassword) {
		return
	}
	si := sess(r)
	key := si.TokenH + ":" + req.Username
	pending2FA.Lock()
	p, ok := pending2FA.m[key]
	pending2FA.Unlock()
	if !ok || time.Now().After(p.exp) {
		writeErr(w, 400, "2FA kurulumu bulunamadı veya süresi doldu; QR kodu yeniden oluştur")
		return
	}
	if _, err := crypt.ValidateTOTP(p.secret, req.Code); err != nil {
		writeErr(w, 400, "Doğrulama kodu hatalı. Telefonundaki saatin doğru olduğundan emin ol.")
		return
	}
	if req.Role != "" {
		if _, ok := s.Roles.Get(req.Role); !ok {
			writeErr(w, 400, "Rol bulunamadı")
			return
		}
	}
	existing, exists := s.st.User(req.Username)
	hash := existing.PassHash
	if req.Password != "" || !exists || hash == "" {
		if msg := validatePassword(req.Password); msg != "" {
			writeErr(w, 400, msg)
			return
		}
		h, err := crypt.HashPassword(req.Password)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		hash = h
	}
	u := existing // profil, rol ve durum korunur
	if !exists {
		u = store.User{Username: req.Username, Role: roles.Member, Status: store.StatusActive}
		if req.Role != "" {
			u.Role = req.Role
		}
	}
	u.PassHash, u.TOTPSecret = hash, p.secret
	if u.Status == store.StatusInvited { // davetliyi yönetici doğrudan kurdu: davet geçersiz
		u.Status, u.InviteHash, u.InviteExpires, u.InviteTOTP, u.InviteTOTPExp = store.StatusActive, "", 0, "", 0
	}
	if err := s.st.UpsertUser(u); err != nil {
		code := 500
		if errors.Is(err, store.ErrReservedUsername) {
			code = 400
		}
		writeErr(w, code, err.Error())
		return
	}
	if !exists {
		s.removeStaleAvatar(req.Username)
	}
	pending2FA.Lock()
	delete(pending2FA.m, key)
	pending2FA.Unlock()
	action := map[bool]string{true: "kullanici 2fa yenilendi", false: "kullanici eklendi"}[exists]
	s.st.Audit(si.Username, clientIP(r), action, req.Username, true, "rol: "+u.Role)
	if req.Username == si.Username { // kendi hesabıysa eski oturumlar düştü; bu tarayıcıda devam etsin
		s.issueSession(w, r, si.Username)
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---------- davet (oturumsuz) ----------

// inviteUser token'a ait geçerli daveti bulur; yoksa hatalı deneme sayılır ve yanıt yazılır.
func (s *Server) inviteUser(w http.ResponseWriter, r *http.Request) (store.User, string, bool) {
	ip := clientIP(r)
	if s.st.FailCount(ip, store.Now()-failWindow) >= maxFails {
		writeErr(w, 429, msgTooMany)
		return store.User{}, "", false
	}
	token := r.PathValue("token")
	if len(token) < 40 || len(token) > 64 {
		s.st.AddFail(ip)
		writeErr(w, 404, msgInviteBad)
		return store.User{}, "", false
	}
	hash := hashToken(token)
	u, ok := s.st.FindInvite(hash)
	if !ok || u.Status != store.StatusInvited || store.Now() > u.InviteExpires {
		s.st.AddFail(ip)
		time.Sleep(300 * time.Millisecond)
		writeErr(w, 404, msgInviteBad)
		return store.User{}, "", false
	}
	return u, hash, true
}

func (s *Server) handleInviteGet(w http.ResponseWriter, r *http.Request) {
	u, _, ok := s.inviteUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, map[string]any{"username": u.Username, "displayName": u.DisplayName, "expiresAt": u.InviteExpires})
}

func (s *Server) handleInviteStart(w http.ResponseWriter, r *http.Request) {
	u, hash, ok := s.inviteUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
		Secret   string `json:"secret"`
	}
	if !readJSONLimit(w, r, &req, 4096) {
		return
	}
	if msg := validatePassword(req.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	// Telefonda doğrulama uygulamasına geçip dönünce tarayıcı sayfayı baştan yükleyebilir. Yeni
	// anahtar üretilseydi uygulamaya az önce eklenen kayıt işe yaramazdı. Bekleyen anahtar sadece
	// onu zaten bilen tarayıcıya geri verilir: bağlantıyı ele geçiren biri onu öğrenemez.
	if req.Secret != "" && u.InviteTOTP != "" && store.Now() <= u.InviteTOTPExp &&
		subtle.ConstantTimeCompare([]byte(req.Secret), []byte(u.InviteTOTP)) == 1 {
		writeJSON(w, map[string]any{"secret": u.InviteTOTP, "url": crypt.TOTPURL("Kokpit", u.Username, u.InviteTOTP), "reused": true})
		return
	}
	secret := crypt.NewTOTPSecret()
	_, err := s.st.ModifyUser(u.Username, func(x *store.User, _ []store.User) error {
		if x.InviteHash != hash || x.Status != store.StatusInvited {
			return errors.New(msgInviteBad)
		}
		exp := time.Now().Add(inviteTOTPTTL).Unix()
		if x.InviteTOTP == "" { // kuruluma başlayanın bağlantısı yarıda bitmesin; sadece bir kez uzar
			x.InviteExpires = max(x.InviteExpires, exp)
		}
		x.InviteTOTP, x.InviteTOTPExp = secret, exp
		return nil
	})
	if err != nil {
		writeErr(w, 404, msgInviteBad)
		return
	}
	writeJSON(w, map[string]any{"secret": secret, "url": crypt.TOTPURL("Kokpit", u.Username, secret)})
}

func (s *Server) handleInviteComplete(w http.ResponseWriter, r *http.Request) {
	u, hash, ok := s.inviteUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !readJSONLimit(w, r, &req, 4096) {
		return
	}
	ip := clientIP(r)
	if msg := validatePassword(req.Password); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if u.InviteTOTP == "" || store.Now() > u.InviteTOTPExp {
		writeErr(w, 400, "2FA kurulumunun süresi doldu. Geri'ye basıp yeniden başla.")
		return
	}
	if !useNewTOTP(u.Username, u.InviteTOTP, req.Code) {
		s.st.AddFail(ip)
		time.Sleep(500 * time.Millisecond)
		writeErr(w, 400, newTOTPError(u.InviteTOTP, req.Code))
		return
	}
	ph, err := crypt.HashPassword(req.Password)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	done, err := s.st.ModifyUser(u.Username, func(x *store.User, _ []store.User) error {
		// tek kullanım: aynı kilit altında davetin hâlâ bu token'a ait olduğu kontrol edilir
		if x.InviteHash != hash || x.Status != store.StatusInvited || x.InviteTOTP != u.InviteTOTP {
			return errors.New(msgInviteBad)
		}
		x.PassHash, x.TOTPSecret = ph, x.InviteTOTP
		x.Status = store.StatusActive
		x.InviteHash, x.InviteExpires, x.InviteTOTP, x.InviteTOTPExp = "", 0, "", 0
		x.UpdatedAt = store.Now()
		return nil
	})
	s.st.Audit(u.Username, ip, "davet tamamlandi", u.Username, err == nil, errStr(err))
	if err != nil {
		writeErr(w, 404, msgInviteBad)
		return
	}
	s.st.ClearFails(ip)
	if !s.Roles.Resolve(done.Role).IsAdmin() && !s.workspaceEnabled() {
		// hesap kuruldu ama çalışma alanı kapalı: oturum açılmaz
		writeJSON(w, map[string]any{"ok": true, "username": done.Username, "session": false, "error": msgWorkspaceClosed})
		return
	}
	s.issueSession(w, r, done.Username)
	s.st.Audit(done.Username, ip, "giris", "panel", true, "davet ile ilk giriş · "+r.UserAgent())
	writeJSON(w, map[string]any{"ok": true, "username": done.Username, "session": true})
}

// ---------- roller (yönetici) ----------

type roleView struct {
	roles.Role
	UserCount int `json:"userCount"`
}

func (s *Server) roleView(rl roles.Role, users []store.User) roleView {
	n := 0
	for _, u := range users {
		if u.Role == rl.ID {
			n++
		}
	}
	conns := []string{}
	for _, c := range rl.DBConnections { // silinmiş bağlantılar gösterilmez
		if s.connExists(c) {
			conns = append(conns, c)
		}
	}
	rl.DBConnections = conns
	rl.Apps = rl.Permissions()
	return roleView{rl, n}
}

func (s *Server) handleRoles(w http.ResponseWriter, r *http.Request) {
	users := s.st.Users()
	out := []roleView{}
	for _, rl := range s.Roles.List() {
		out = append(out, s.roleView(rl, users))
	}
	writeJSON(w, out)
}

func roleErr(w http.ResponseWriter, err error) {
	var ve *roles.ValidationError
	switch {
	case errors.As(err, &ve), errors.Is(err, roles.ErrBuiltin), errors.Is(err, roles.ErrInUse):
		writeErr(w, 400, err.Error())
	case errors.Is(err, roles.ErrNotFound):
		writeErr(w, 404, err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}

func (s *Server) handleRoleCreate(w http.ResponseWriter, r *http.Request) {
	var in roles.Input
	if !readJSON(w, r, &in) {
		return
	}
	if s.Roles == nil {
		writeErr(w, 500, "rol deposu yok")
		return
	}
	if s.roleHasWorkspaceConn(w, in) {
		return
	}
	rl, err := s.Roles.Create(in, s.connExists)
	s.st.Audit(sess(r).Username, clientIP(r), "rol ekle", strings.TrimSpace(in.Name), err == nil, errStr(err))
	if err != nil {
		roleErr(w, err)
		return
	}
	writeJSON(w, s.roleView(rl, s.st.Users()))
}

func (s *Server) handleRoleUpdate(w http.ResponseWriter, r *http.Request) {
	var in roles.Input
	if !readJSON(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if id == roles.Admin || id == roles.Member || s.Roles == nil {
		writeErr(w, 400, roles.ErrBuiltin.Error())
		return
	}
	if s.roleHasWorkspaceConn(w, in) {
		return
	}
	rl, err := s.Roles.Update(id, in, s.connExists)
	s.st.Audit(sess(r).Username, clientIP(r), "rol duzenle", id, err == nil, errStr(err))
	if err != nil {
		roleErr(w, err)
		return
	}
	s.chatRecheckAll()
	writeJSON(w, s.roleView(rl, s.st.Users()))
}

func (s *Server) handleRoleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == roles.Admin || id == roles.Member || s.Roles == nil {
		writeErr(w, 400, roles.ErrBuiltin.Error())
		return
	}
	err := s.Roles.Delete(id, func(id string) int {
		n := 0
		for _, u := range s.st.Users() {
			if u.Role == id {
				n++
			}
		}
		return n
	})
	s.st.Audit(sess(r).Username, clientIP(r), "rol sil", id, err == nil, errStr(err))
	if err != nil {
		roleErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ---------- kendi hesabı ----------

func (s *Server) handleMeProfile(w http.ResponseWriter, r *http.Request) {
	var req profileInput
	if !readJSON(w, r, &req) {
		return
	}
	si := sess(r)
	_, err := s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error {
		if msg := req.apply(u); msg != "" {
			return errors.New(msg)
		}
		return nil
	})
	if err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, s.meView(r))
}

func (s *Server) handleMeAvatar(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	path, ok := s.avatarPath(si.Username)
	if !ok {
		writeErr(w, 400, "Bu kullanıcı adı için profil fotoğrafı kaydedilemiyor")
		return
	}
	if r.ContentLength > avatarMaxBytes+64<<10 {
		writeErr(w, http.StatusRequestEntityTooLarge, "Resim en fazla 2 MB olabilir")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, avatarMaxBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, "Geçersiz yükleme")
		return
	}
	var data []byte
	for {
		part, err := mr.NextPart()
		if err != nil {
			writeErr(w, 400, "Yüklemede 'file' alanı yok veya dosya 2 MB'dan büyük")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		data, err = io.ReadAll(io.LimitReader(part, avatarMaxBytes+1))
		if err != nil {
			writeErr(w, 400, "Yükleme yarıda kaldı")
			return
		}
		break
	}
	out, err := processAvatar(data)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := os.MkdirAll(s.avatarDir(), 0o700); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		writeErr(w, 500, err.Error())
		return
	}
	if _, err := s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error { u.Avatar = true; return nil }); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMeAvatarDelete(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	if p, ok := s.avatarPath(si.Username); ok {
		os.Remove(p)
	}
	s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error { u.Avatar = false; return nil })
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("username")
	path, ok := s.avatarPath(name)
	u, found := s.st.User(name)
	if !ok || !found || !u.Avatar {
		writeErr(w, 404, "Profil fotoğrafı yok")
		return
	}
	fi, err := os.Stat(path)
	if err != nil {
		writeErr(w, 404, "Profil fotoğrafı yok")
		return
	}
	// Önbellek her seferinde doğrulanır: fotoğraf değişince başkaları da hemen yenisini görür,
	// değişmediyse sadece 304 döner.
	etag := fmt.Sprintf(`"%x-%x"`, fi.ModTime().UnixNano(), fi.Size())
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		writeErr(w, 404, "Profil fotoğrafı yok")
		return
	}
	h.Set("Content-Type", "image/png")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Write(b)
}

func (s *Server) handleMePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
		Code            string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !s.checkCurrent(w, r, req.CurrentPassword) {
		return
	}
	si := sess(r)
	u, _ := s.st.User(si.Username)
	if !useTOTP(si.Username, u.TOTPSecret, req.Code) {
		s.st.AddFail(clientIP(r))
		writeErr(w, 400, "2FA kodu hatalı")
		return
	}
	if msg := validatePassword(req.NewPassword); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if req.NewPassword == req.CurrentPassword {
		writeErr(w, 400, "Yeni şifre eskisiyle aynı olamaz")
		return
	}
	h, err := crypt.HashPassword(req.NewPassword)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if _, err := s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error {
		u.PassHash, u.UpdatedAt = h, store.Now()
		return nil
	}); err != nil {
		userErr(w, err)
		return
	}
	s.st.DeleteUserSessions(si.Username)
	s.st.Audit(si.Username, clientIP(r), "sifre degistirildi", si.Username, true, "")
	s.issueSession(w, r, si.Username)
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleMe2FAStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"currentPassword"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !s.checkCurrent(w, r, req.CurrentPassword) {
		return
	}
	si := sess(r)
	secret := crypt.NewTOTPSecret()
	pending2FA.Lock()
	for k, p := range pending2FA.m {
		if time.Now().After(p.exp) {
			delete(pending2FA.m, k)
		}
	}
	pending2FA.m["me:"+si.TokenH] = pendingSecret{secret, time.Now().Add(15 * time.Minute)}
	pending2FA.Unlock()
	writeJSON(w, map[string]any{"secret": secret, "url": crypt.TOTPURL("Kokpit", si.Username, secret)})
}

func (s *Server) handleMe2FAConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	if s.st.FailCount(ip, store.Now()-failWindow) >= maxFails {
		writeErr(w, 429, msgTooMany)
		return
	}
	si := sess(r)
	key := "me:" + si.TokenH
	pending2FA.Lock()
	p, ok := pending2FA.m[key]
	pending2FA.Unlock()
	if !ok || time.Now().After(p.exp) {
		writeErr(w, 400, "2FA kurulumu bulunamadı veya süresi doldu; yeniden başlat")
		return
	}
	if !useNewTOTP(si.Username, p.secret, req.Code) {
		s.st.AddFail(ip)
		writeErr(w, 400, newTOTPError(p.secret, req.Code))
		return
	}
	if _, err := s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error {
		u.TOTPSecret, u.UpdatedAt = p.secret, store.Now()
		return nil
	}); err != nil {
		userErr(w, err)
		return
	}
	pending2FA.Lock()
	delete(pending2FA.m, key)
	pending2FA.Unlock()
	s.st.DeleteUserSessions(si.Username)
	s.st.Audit(si.Username, ip, "2fa yenilendi", si.Username, true, "")
	s.issueSession(w, r, si.Username)
	writeJSON(w, map[string]any{"ok": true})
}

// ---------- kişiler ve uygulamalar ----------

func (s *Server) handleContacts(w http.ResponseWriter, r *http.Request) {
	type contact struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Title       string `json:"title"`
		Email       string `json:"email"`
		Phone       string `json:"phone"`
		Avatar      bool   `json:"avatar"`
		Online      bool   `json:"online"`
		LastSeen    int64  `json:"lastSeen"`
	}
	seen := s.presence()
	out := []contact{}
	for _, u := range s.st.Users() {
		if u.Status != store.StatusActive {
			continue
		}
		out = append(out, contact{u.Username, u.DisplayName, u.Title, u.Email, u.Phone, u.Avatar, isOnline(seen[u.Username]), seen[u.Username]})
	}
	key := func(c contact) string {
		if c.DisplayName != "" {
			return strings.ToLower(c.DisplayName)
		}
		return strings.ToLower(c.Username)
	}
	sort.Slice(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	writeJSON(w, out)
}

func (s *Server) handleApps(w http.ResponseWriter, r *http.Request) {
	type app struct {
		ID    string      `json:"id"`
		Level roles.Level `json:"level"`
	}
	role := sess(r).Role
	out := []app{}
	if role.IsAdmin() {
		out = append(out, app{roles.AppServer, roles.Manage})
	}
	for _, id := range roles.Apps {
		if l := role.Level(id); l.AtLeast(roles.View) {
			out = append(out, app{id, l})
		}
	}
	if role.IsAdmin() {
		out = append(out, app{roles.AppSettingsSystem, roles.Manage})
	}
	writeJSON(w, out)
}

// quotaText denetim kaydı için kota ("varsayılan" veya GB).
func quotaText(b int64) string {
	if b <= 0 {
		return "varsayılan"
	}
	return strconv.FormatFloat(float64(b)/(1<<30), 'f', -1, 64) + " GB"
}

// filesUsage kullanıcıların dosya kullanımı (çalışma alanı hazır değilse nil; listeyi bekletmez).
func (s *Server) filesUsage(ctx context.Context) map[string]int64 {
	if s.Files == nil || s.WS == nil {
		return nil
	}
	if _, ready := s.WS.Info(); !ready {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	m, err := s.Files.UsageAll(ctx)
	if err != nil {
		return nil
	}
	return m
}
