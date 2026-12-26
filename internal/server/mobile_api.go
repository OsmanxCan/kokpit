package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/chat"
	"github.com/OsmanxCan/kokpit/internal/mobile"
	"github.com/OsmanxCan/kokpit/internal/quake"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/workspace"
	"github.com/OsmanxCan/kokpit/internal/yanki"
)

// Kokpit Mobil (2.0). Telefon şifre ve 2FA ile bir kez kaydedilir, sonra kendi anahtarıyla
// (Authorization: Bearer) bağlanır. Eşitleme tek istekte yapılır: telefon elindeki Yankı
// paketlerini bırakır; yeni mesajları ve internetsiz üyelere götüreceği paketleri alır.

const (
	msgNotOnDevice = "Bu bölüm telefon uygulamasından açılamıyor"
	msgMobileOff   = "Telefon uygulaması desteği kullanılamıyor"

	mobileBody    = 1 << 20 // bayt
	mobilePackets = 200     // istek başına
	mobileWaitMax = 50 * time.Second
	mobileAge     = 30 * 24 * time.Hour // bundan eski mesaj kabul edilmez
	mobileAhead   = 24 * time.Hour      // telefonun saati en fazla bu kadar ileri olabilir
)

// Telefonun kullanabildiği yollar; hem uygulamanın kendi istekleri hem de içinde açılan panel
// ekranları için geçerlidir. Varsayılan ret: anahtarı ele geçirilen telefonla terminale, sunucu
// dosyalarına, güvenlik duvarına, deploy'a ve Cloudflare'e ulaşılamaz.
var (
	devicePaths = []string{
		"/api/auth/", "/api/mobile/", "/api/me/", "/api/avatars/", "/api/apps", "/api/contacts",
		"/api/notifications", "/api/chats", "/api/chat/", "/api/notes", "/api/attachments",
		"/api/projects", "/api/columns/", "/api/tasks/", "/api/checklist/", "/api/comments/",
		"/api/myfiles", "/api/gallery/", "/api/media/", "/api/db/",
	}
	// Sadece yöneticiye ve telefonun ekran kilidi açılınca.
	deviceAdminPaths = []string{
		"/api/system", "/api/uptime", "/api/fener", "/api/settings", "/api/users", "/api/roles",
		"/api/workspace", "/api/telegram/",
	}
)

func pathIn(path string, list []string) bool {
	for _, p := range list {
		if path == p || strings.HasPrefix(path, strings.TrimSuffix(p, "/")+"/") {
			return true
		}
	}
	return false
}

// deviceDenied telefon bu yolu kullanamıyorsa nedenini döner. Rol kuralları ayrıca denetlenir.
func deviceDenied(si *sessionInfo, path string) string {
	if pathIn(path, devicePaths) {
		return ""
	}
	if !pathIn(path, deviceAdminPaths) {
		return msgNotOnDevice
	}
	if si.Admin() && !si.DeviceAdmin {
		return "Yönetici ekranı kilitli; uygulamanın ana ekranından yeniden aç"
	}
	return ""
}

func (s *Server) mobileRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /api/mobile/enroll", s.handleMobileEnroll)
	mux.HandleFunc("GET /api/mobile/devices", a(s.handleMobileDevices))
	mux.HandleFunc("DELETE /api/mobile/devices/{id}", a(s.handleMobileDeviceDelete))
	mux.HandleFunc("POST /api/mobile/session", a(s.handleMobileSession))
	mux.HandleFunc("POST /api/mobile/sync", a(s.handleMobileSync))
}

func bearer(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// deviceSession kayıtlı cihazın oturumu. Şifre veya 2FA değişince eski kayıtlar düşer,
// hesap ve rol kuralları her istekte yeniden denetlenir.
func (s *Server) deviceSession(r *http.Request, token string) (*sessionInfo, bool) {
	if s.Mobile == nil {
		return nil, false
	}
	d, ok := s.Mobile.Find(token)
	if !ok {
		return nil, false
	}
	u, ok := s.st.UserByID(d.UserID)
	if !ok || d.CreatedAt < u.UpdatedAt || u.Status != store.StatusActive {
		return nil, false
	}
	role := s.Roles.Resolve(u.Role)
	if !role.IsAdmin() && !s.workspaceEnabled() {
		return nil, false
	}
	if store.Now()-d.LastSeen > 30 {
		s.Mobile.Touch(d.ID, clientIP(r), false)
	}
	return &sessionInfo{Username: u.Username, UserID: u.ID, User: u.Public(), Role: role, Device: d.ID, DeviceAdmin: true}, true
}

func (s *Server) handleMobileEnroll(w http.ResponseWriter, r *http.Request) {
	if s.Mobile == nil {
		writeErr(w, 503, msgMobileOff)
		return
	}
	var req struct {
		loginRequest
		Device   string
		Identity string
	}
	if !readLogin(w, r, &req) {
		return
	}
	raw, err := hex.DecodeString(req.Identity)
	identity, err2 := yanki.ParsePublic(raw)
	if err != nil || err2 != nil {
		writeErr(w, 400, "Telefonun kimliği geçersiz")
		return
	}
	username, ok := s.checkLogin(w, r, req.loginRequest)
	if !ok {
		return
	}
	u, _ := s.st.User(username)
	name := workspace.CleanText(req.Device, 80, false)
	if name == "" {
		name = "Telefon"
	}
	ip := clientIP(r)
	token, d, err := s.Mobile.Enroll(u.ID, name, ip, identity)
	s.st.Audit(username, ip, "telefon kaydedildi", name, err == nil, errStr(err))
	if err != nil {
		code := 500
		if errors.Is(err, mobile.ErrTooMany) {
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	s.alerts.Fire("panel_login", ip+username, map[string]string{"kullanici": username, "ip": ip})
	writeJSON(w, map[string]any{
		"token": token, "deviceId": d.ID, "userId": u.ID, "username": username, "displayName": u.DisplayName,
		"server": s.Mobile.Server.Public.String(),
	})
}

// handleMobileSession uygulamanın içinde açılacak panel ekranları için çerez oturumu verir.
// Telefon her ekran açılışında yenisini ister; öncekiler kapanır.
func (s *Server) handleMobileSession(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	if _, ok := bearer(r); !ok || si.Device == "" {
		writeErr(w, 403, "Bu işlem sadece telefon uygulamasından yapılır")
		return
	}
	var req struct {
		// Admin: kullanıcı telefonun ekran kilidini açtı ve yönetici ekranı istiyor.
		Admin bool `json:"admin"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	for _, x := range s.st.Sessions() {
		if x.Device == si.Device {
			s.st.DeleteSession(x.TokenHash)
		}
	}
	s.openSession(w, r, si.Username, si.Device, req.Admin && si.Admin())
	writeJSON(w, map[string]any{"ok": true})
}

type deviceView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IP        string `json:"ip"`
	CreatedAt int64  `json:"createdAt"`
	LastSeen  int64  `json:"lastSeen"`
	Current   bool   `json:"current"`
}

func (s *Server) handleMobileDevices(w http.ResponseWriter, r *http.Request) {
	out := []deviceView{}
	if s.Mobile != nil {
		u, _ := s.st.User(sess(r).Username)
		for _, d := range s.Mobile.List(sess(r).UserID) {
			if d.CreatedAt >= u.UpdatedAt { // şifre değişince geçersiz kalanlar gösterilmez
				out = append(out, deviceView{d.ID, d.Name, d.IP, d.CreatedAt, d.LastSeen, d.ID == sess(r).Device})
			}
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleMobileDeviceDelete(w http.ResponseWriter, r *http.Request) {
	if s.Mobile == nil {
		writeErr(w, 503, msgMobileOff)
		return
	}
	id := r.PathValue("id")
	if d := sess(r).Device; d != "" && d != id {
		writeErr(w, 403, "Telefon sadece kendi kaydını silebilir")
		return
	}
	ok, err := s.Mobile.Remove(sess(r).UserID, id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !ok {
		writeErr(w, 404, "Cihaz bulunamadı")
		return
	}
	s.st.Audit(sess(r).Username, clientIP(r), "telefon kaldırıldı", id, true, "")
	writeJSON(w, map[string]any{"ok": true})
}

type syncRequest struct {
	Cursor     int64    `json:"cursor"`
	Changed    int64    `json:"changed"`
	Carry      int64    `json:"carry"`
	ChatsHash  string   `json:"chatsHash"`
	Packets    [][]byte `json:"packets"`
	QuakesHash string   `json:"quakesHash"`
	Notices    int64    `json:"notices"` // alınan son bildirimin numarası
	// Wait: yeni bir şey yoksa bu kadar saniye beklenir.
	Wait int `json:"wait"`
}

// meshPerson bir üyenin telefonları: Bluetooth'tan gelen mesajı doğrulamak için.
type meshPerson struct {
	UserID     string   `json:"userId"`
	Identities []string `json:"identities"`
}

type syncResponse struct {
	chat.MeshNews
	// Chats ve People değişmediyse null; boş liste "hiç sohbetin kalmadı" demektir.
	Chats     []chat.MeshChat `json:"chats"`
	People    []meshPerson    `json:"people"`
	ChatsHash string          `json:"chatsHash"`
	// Accepted bu paketlerle işimiz bitti (kaydedildi veya bu sunucuya ait değil).
	Accepted []string `json:"accepted"`
	Packets  [][]byte `json:"packets"`
	Carry    int64    `json:"carry"`
	// Workspace çalışma alanı kullanılamıyorsa false; mesajlar sonra eşitlenir.
	Workspace bool `json:"workspace"`
	// Quakes son depremler; değişmediyse null. Yakın olup olmadığına telefon karar verir,
	// konumu sunucuya gelmez.
	Quakes     []quake.Quake `json:"quakes"`
	QuakesHash string        `json:"quakesHash"`
	// Notices görev, paylaşım ve sunucu uyarısı bildirimleri (sohbet mesajları Messages'ta).
	Notices    []notice `json:"notices"`
	LastNotice int64    `json:"lastNotice"`
}

func (s *Server) handleMobileSync(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	if si.Device == "" || s.Mobile == nil {
		writeErr(w, 403, "Bu işlem sadece telefon uygulamasından yapılır")
		return
	}
	var req syncRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, mobileBody)).Decode(&req); err != nil || len(req.Packets) > mobilePackets {
		writeErr(w, 400, "Geçersiz istek")
		return
	}
	svc := s.chatService()
	out := syncResponse{Accepted: []string{}, Packets: [][]byte{}}
	out.Accepted = s.meshAccept(r.Context(), svc, req.Packets)

	wait := min(time.Duration(req.Wait)*time.Second, mobileWaitMax)
	timeout := time.NewTimer(max(wait, 0))
	defer timeout.Stop()
	for {
		changed := svc.Changed() // sorgudan önce: arada gelen mesaj kaçmasın
		var shaken <-chan struct{}
		if s.Quakes != nil {
			shaken = s.Quakes.Changed()
		}
		noticed := s.notices.wait()
		ready, err := s.meshCollect(r.Context(), svc, si, req, &out)
		if err != nil {
			chatErr(w, err)
			return
		}
		if ready || len(req.Packets) > 0 || wait <= 0 {
			break
		}
		select {
		case <-changed:
			continue
		case <-shaken:
			continue
		case <-noticed:
			continue
		case <-timeout.C:
		case <-r.Context().Done():
			return
		}
		break
	}
	if out.Workspace {
		s.Mobile.Touch(si.Device, clientIP(r), true)
	}
	writeJSON(w, out)
}

// meshCollect telefona verilecekleri toplar; verilecek bir şey varsa true.
func (s *Server) meshCollect(ctx context.Context, svc *chat.Service, si *sessionInfo, req syncRequest, out *syncResponse) (bool, error) {
	news := s.meshQuakes(req, out)
	out.Notices, out.LastNotice = s.notices.since(si.UserID, req.Notices)
	news = news || len(out.Notices) > 0
	actor := chat.Actor{Username: si.UserID, Level: si.Role.Level(roles.AppChat)}
	server := s.Mobile.Server
	chats, err := svc.MeshChats(ctx, actor)
	if errors.Is(err, workspace.ErrNotReady) {
		// Sohbet kullanılamıyor; telefon internetsiz bölümü yine kullanır.
		out.MeshNews = chat.MeshNews{Messages: []chat.MeshMessage{}, Cursor: req.Cursor, Changed: req.Changed}
		out.Carry, out.ChatsHash, out.Workspace = req.Carry, req.ChatsHash, false
		return news, nil
	}
	if err != nil {
		return false, err
	}
	out.Workspace = true
	devices := s.Mobile.ByUser()
	people := []meshPerson{}
	seen := map[string]bool{}
	for _, c := range chats {
		for _, m := range c.Members {
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			p := meshPerson{UserID: m.ID, Identities: []string{}}
			for _, d := range devices[m.ID] {
				if s.deviceValid(d) {
					p.Identities = append(p.Identities, d.Identity)
				}
			}
			people = append(people, p)
		}
	}
	b, _ := json.Marshal([]any{chats, people})
	h := sha256.Sum256(b)
	out.ChatsHash = hex.EncodeToString(h[:16])
	out.Chats, out.People = nil, nil
	if out.ChatsHash != req.ChatsHash {
		out.Chats, out.People = chats, people
	}
	if out.MeshNews, err = svc.MeshNews(ctx, actor, server.Public, req.Cursor, req.Changed); err != nil {
		return false, err
	}
	carry, next, err := svc.MeshCarry(ctx, server, req.Carry, func(user string) (int64, bool) {
		oldest, found := int64(0), false
		for _, d := range devices[user] {
			if d.ID != si.Device && s.deviceValid(d) && (!found || d.LastSync < oldest) {
				oldest, found = d.LastSync, true
			}
		}
		return oldest, found
	})
	if err != nil {
		return false, err
	}
	out.Carry = next
	if carry != nil {
		out.Packets = carry
	}
	return news || out.Chats != nil || len(out.Messages) > 0 || len(out.Packets) > 0, nil
}

// meshQuakes deprem listesini ekler; telefonun bilmediği bir şey varsa true.
func (s *Server) meshQuakes(req syncRequest, out *syncResponse) bool {
	out.Quakes, out.QuakesHash = nil, ""
	if s.Quakes == nil {
		return false
	}
	list := s.Quakes.Recent()
	b, _ := json.Marshal(list)
	h := sha256.Sum256(b)
	out.QuakesHash = hex.EncodeToString(h[:8])
	if out.QuakesHash == req.QuakesHash || req.QuakesHash == "" && len(list) == 0 {
		return false
	}
	out.Quakes = list
	return true
}

// deviceValid cihaz hâlâ kullanıcısı adına konuşabilir mi? (deviceSession ile aynı kurallar)
func (s *Server) deviceValid(d mobile.Device) bool {
	u, ok := s.st.UserByID(d.UserID)
	return ok && u.Status == store.StatusActive && d.CreatedAt >= u.UpdatedAt && store.Now()-d.LastSeen <= int64(mobile.Idle.Seconds())
}

// meshAccept telefonun getirdiği paketlerden bu sunucunun sohbetlerine ait olanları kaydeder.
// Paketi getiren değil, imzalayan önemlidir: herkes herkesin mesajını getirebilir.
func (s *Server) meshAccept(ctx context.Context, svc *chat.Service, raw [][]byte) []string {
	done := []string{}
	if len(raw) == 0 {
		return done
	}
	groups, err := svc.MeshGroups(ctx)
	if err != nil {
		return done // çalışma alanı kapalı; telefon sonra yeniden getirir
	}
	authors := map[string]mobile.Device{}
	for _, list := range s.Mobile.ByUser() {
		for _, d := range list {
			if s.deviceValid(d) {
				authors[d.Identity] = d
			}
		}
	}
	now := time.Now()
	for _, b := range raw {
		p, err := yanki.Decode(b)
		if err != nil {
			continue
		}
		if s.meshDeliver(ctx, svc, groups, authors, p, now) {
			done = append(done, p.Hex())
		}
	}
	return done
}

// meshDeliver paketle iş bittiyse true (kaydedildi, bize ait değil veya hiç kabul edilmeyecek).
func (s *Server) meshDeliver(ctx context.Context, svc *chat.Service, groups []chat.MeshGroup, authors map[string]mobile.Device, p *yanki.Packet, now time.Time) bool {
	if p.Kind != yanki.KindGroup {
		return true
	}
	at := time.UnixMilli(p.CreatedAt)
	if at.Before(now.Add(-mobileAge)) || at.After(now.Add(mobileAhead)) {
		return true
	}
	for _, g := range groups {
		o, err := yanki.OpenGroup(p, g.Group)
		if err != nil {
			continue
		}
		d, ok := authors[o.Sender.String()]
		text, isText := yanki.DecodeText(o.Content)
		if !ok || !isText { // sunucunun kendi ilettikleri de buraya düşer
			return true
		}
		u, _ := s.st.UserByID(d.UserID)
		role := s.Roles.Resolve(u.Role)
		actor := chat.Actor{Username: u.ID, Level: role.Level(roles.AppChat)}
		err = svc.MeshDeliver(ctx, actor, g.ChatID, p.Hex(), p.CreatedAt, text.Body)
		// Kalıcı ret (üye değil, yetkisi yok, geçersiz metin) dışındaki hatalar geçicidir: mesaj
		// kaybolmasın diye telefon yeniden getirir.
		var we *workspace.Error
		return err == nil || errors.As(err, &we) && we.Code >= 400 && we.Code < 500
	}
	return true
}
