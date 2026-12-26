// Package chat çalışma alanının Sohbet uygulaması: birebir sohbetler, gruplar,
// mesajlar, okundu işaretleri, bahsetmeler (@kullanıcı) ve gerçek zamanlı
// dağıtım (Hub).
//
// Bütün veri çalışma alanı veritabanındadır (internal/workspace, migration 5).
// Her sorgu parametrelidir ve sohbet üyeliğiyle SQL içinde sınırlandırılır:
// üyesi olmadığı sohbeti kimse (Yönetici dahil) okuyamaz; böyle bir sohbet
// "bulunamadı" (404) olur. Gruptan çıkarılan veya ayrılan kullanıcının üyelik
// satırı silinir, böylece bütün geçmişe erişimi hemen biter.
package chat

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Backend çalışma alanı veritabanı ve bildirimler (workspace.Manager sağlar).
type Backend interface {
	Run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error
	Notify(ctx context.Context, username, kind, title, body, link string) error
}

// Attachments mesaj eklerini silmek için (internal/attachments sağlar).
type Attachments interface {
	DeleteFor(ctx context.Context, kind string, refID int64) error
	DeleteForMany(ctx context.Context, kind string, refIDs []int64) error
}

// User kullanıcı bilgisi. Eligible = aktif ve chat uygulamasında en az "görüntüle"
// yetkisi var (sohbete eklenebilir, bildirim alabilir).
type User struct {
	DisplayName string
	Avatar      bool
	Eligible    bool
}

// UserLookup kimliği verilen kullanıcıyı bulur (ok=false: kullanıcı yok / silinmiş).
type UserLookup func(userID string) (u User, ok bool)

// Actor işlemi yapan kullanıcı ve chat uygulamasındaki seviyesi (Yönetici = manage).
// Username değişmez kullanıcı kimliğidir (userref); veritabanındaki kullanıcı
// sütunları, Hub bağlantıları ve hız sınırları kimlikle tutulur. API'ye çıkan her
// kullanıcı Names ile kullanıcı adına çevrilir.
type Actor struct {
	Username string
	Level    roles.Level
}

// AttachmentKind kokpit_attachments.kind değeri.
const AttachmentKind = "chat"

// Sınırlar ve süreler.
const (
	MaxBody          = 4000
	maxName          = 100
	maxUsername      = 64
	maxGroupMembers  = 256
	maxQuery         = 100
	DefaultLimit     = 50
	MaxLimit         = 100
	searchLimit      = 50
	replyPreview     = 200
	notifyPreview    = 120
	AttachWindow     = 10 * time.Minute // yazar bu süre içinde mesaja dosya ekleyebilir
	SendLimit        = 20               // kullanıcı başına SendWindow içinde en fazla mesaj
	SendWindow       = 10 * time.Second //
	typingInterval   = 2 * time.Second  // sohbet başına "yazıyor" en sık bu aralıkla dağıtılır
	typingUserMax    = 5                // kullanıcı başına typingInterval içinde (tüm sohbetler) en fazla "yazıyor"
	CleanupInterval  = 2 * time.Minute
	broadcastTimeout = 5 * time.Second
)

// Sohbet türleri, üye rolleri ve mesaj türleri.
const (
	KindDirect  = "direct"
	KindGroup   = "group"
	RoleAdmin   = "admin"
	RoleMember  = "member"
	MsgText     = "text"
	MsgSystem   = "system"
	NotifyKind  = "chat_mention"
	linkPrefix  = "/sohbet?sohbet="
	deletedBody = ""
)

// Service Sohbet işlemleri; uygulama boyunca tek örnek (hız sınırları ve Hub bellekte).
type Service struct {
	B     Backend
	Att   Attachments // nil olabilir (ekler silinmez)
	Users UserLookup  // nil olabilir (adlar kullanıcı adıyla gösterilir, kimse eklenemez)
	Names userref.Dir // kimlik ↔ kullanıcı adı (nil: kimlik = ad; paket testleri)
	// Online oturuma dayalı çevrimiçi bilgisi (nil olabilir); Hub bağlantılarıyla birleştirilir.
	Online func(username string) bool
	Hub    *Hub
	Now    func() time.Time
	// Push, nil değilse, bağlı olmayan üyelere telefon bildirimi gönderir (kullanıcı kimliği).
	Push func(user, title, body, link, tag string)

	sendLimit       *Limiter
	typingLimit     *Limiter // kullanıcı + sohbet
	typingUserLimit *Limiter // kullanıcı (tüm sohbetler; veritabanına gitmeden önce)
	meshLimit       *Limiter // Yankı ile gelen mesajlar

	wakeMu sync.Mutex
	wake   chan struct{} // bir mesaj değişince kapanır, bkz. Changed
}

// New Service ve Hub'ını oluşturur.
func New(b Backend, att Attachments, users UserLookup) *Service {
	s := &Service{B: b, Att: att, Users: users, Now: time.Now,
		sendLimit: NewLimiter(SendLimit, SendWindow), typingLimit: NewLimiter(1, typingInterval),
		typingUserLimit: NewLimiter(typingUserMax, typingInterval), meshLimit: NewLimiter(MeshLimit, MeshWindow)}
	s.Hub = NewHub()
	s.Hub.members = s.memberNames
	s.Hub.peers = s.peerNames
	s.Hub.name = s.username
	return s
}

func (s *Service) now() int64 {
	if s.Now == nil {
		return time.Now().Unix()
	}
	return s.Now().Unix()
}

func (s *Service) user(u string) (User, bool) {
	if s.Users == nil {
		return User{}, false
	}
	return s.Users(u)
}

func (s *Service) displayName(id string) string {
	if x, ok := s.user(id); ok && x.DisplayName != "" {
		return x.DisplayName
	}
	return userref.DisplayName(s.Names, id)
}

// username kimliğin API'deki kullanıcı adı (silinmişse "").
func (s *Service) username(id string) string { return userref.Username(s.Names, id) }

// resolve istekteki kullanıcı adının kimliği.
func (s *Service) resolve(name string) (string, bool) {
	if !validUsername(name) {
		return "", false
	}
	return userref.ID(s.Names, name)
}

func (s *Service) online(u string) bool {
	if s.Hub != nil && s.Hub.Online(u) {
		return true
	}
	return s.Online != nil && s.Online(u)
}

// ---------- hatalar ----------

func uerr(code int, msg string) error { return &workspace.Error{Code: code, Msg: msg} }

var (
	errChatNotFound    = uerr(http.StatusNotFound, "Sohbet bulunamadı")
	errMessageNotFound = uerr(http.StatusNotFound, "Mesaj bulunamadı")
	errNoSend          = uerr(http.StatusForbidden, "Sohbette mesaj göndermek için düzenleme yetkisi gerekir")
	errNoCreate        = uerr(http.StatusForbidden, "Sohbet başlatmak için düzenleme yetkisi gerekir")
	errNoModify        = uerr(http.StatusForbidden, "Bu işlem için düzenleme yetkisi gerekir")
	errNotAdmin        = uerr(http.StatusForbidden, "Bu işlemi sadece grup yöneticileri yapabilir")
	errNotGroup        = uerr(http.StatusBadRequest, "Bu işlem sadece gruplarda yapılabilir")
	errLastAdmin       = uerr(http.StatusConflict, "Grupta en az bir yönetici kalmalı")
	errRateLimited     = uerr(http.StatusTooManyRequests, "Çok hızlı mesaj gönderiyorsun")
	errBodyTooLong     = uerr(http.StatusBadRequest, "Mesaj en fazla 4000 karakter olabilir")
	errBadUser         = uerr(http.StatusBadRequest, "Geçersiz kullanıcı adı")
)

// IsUserError hata kullanıcıya gösterilebilir mi? (değilse veritabanı ayrıntısı gizlenir)
func IsUserError(err error) bool {
	var we *workspace.Error
	return errors.As(err, &we)
}

// ---------- SQL yardımcıları ----------

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// q motor farkını (yer tutucu) gizleyen sorgu yardımcısı.
type q struct {
	ctx context.Context
	x   execer
	pg  bool
}

func (c q) exec(query string, args ...any) (sql.Result, error) {
	return c.x.ExecContext(c.ctx, workspace.Rebind(query, c.pg), args...)
}

func (c q) query(query string, args ...any) (*sql.Rows, error) {
	return c.x.QueryContext(c.ctx, workspace.Rebind(query, c.pg), args...)
}

func (c q) row(query string, args ...any) *sql.Row {
	return c.x.QueryRowContext(c.ctx, workspace.Rebind(query, c.pg), args...)
}

func (c q) insert(query string, args ...any) (int64, error) {
	if c.pg {
		var id int64
		err := c.row(query+" RETURNING id", args...).Scan(&id)
		return id, err
	}
	r, err := c.exec(query, args...)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// int64s satırlardaki tek sütunluk kimlikleri okur.
func (c q) int64s(query string, args ...any) ([]int64, error) {
	rows, err := c.query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (c q) strings(query string, args ...any) ([]string, error) {
	rows, err := c.query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) tx(ctx context.Context, fn func(c q) error) error {
	if s == nil || s.B == nil {
		return workspace.ErrNotReady
	}
	return s.B.Run(ctx, func(db *sql.DB, pg bool) error {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer t.Rollback()
		if err := fn(q{ctx: ctx, x: t, pg: pg}); err != nil {
			return err
		}
		return t.Commit()
	})
}

func (s *Service) read(ctx context.Context, fn func(c q) error) error {
	if s == nil || s.B == nil {
		return workspace.ErrNotReady
	}
	return s.B.Run(ctx, func(db *sql.DB, pg bool) error {
		return fn(q{ctx: ctx, x: db, pg: pg})
	})
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?, ", n-1) + "?"
}

func idArgs(ids []int64) []any {
	out := make([]any, len(ids))
	for i, v := range ids {
		out[i] = v
	}
	return out
}

// likePattern LIKE için %…% kalıbı; özel karakterler "!" ile kaçırılır (ESCAPE '!').
func likePattern(s string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + strings.ToLower(r.Replace(s)) + "%"
}

// cleanBody mesaj metnini temizler: geçersiz UTF-8 ve kontrol karakterleri
// (satır sonu ve sekme hariç) atılır, \r\n → \n. 4000 karakterden uzunsa hata.
func cleanBody(s string) (string, error) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxBody {
		return "", errBodyTooLong
	}
	return s, nil
}

func cleanName(s string) (string, error) {
	s = workspace.CleanText(s, maxName+1, false)
	if s == "" {
		return "", uerr(400, "Grup adı gerekli")
	}
	if utf8.RuneCountInString(s) > maxName {
		return "", uerr(400, "Grup adı en fazla 100 karakter olabilir")
	}
	return s, nil
}

func validUsername(u string) bool {
	return u != "" && utf8.RuneCountInString(u) <= maxUsername && !strings.ContainsFunc(u, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) || r == '|' })
}

// cleanUsernames boşları ve tekrarları atar; geçersiz ad varsa hata.
func cleanUsernames(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, u := range in {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		if !validUsername(u) {
			return nil, errBadUser
		}
		seen[u] = true
		out = append(out, u)
	}
	return out, nil
}

// DirectKey birebir sohbet anahtarı: sıralı iki kullanıcı adı, "|" ile.
func DirectKey(a, b string) string {
	if b < a {
		a, b = b, a
	}
	return a + "|" + b
}

func preview(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func chatLink(chatID, msgID int64) string {
	l := linkPrefix + strconv.FormatInt(chatID, 10)
	if msgID > 0 {
		l += "&mesaj=" + strconv.FormatInt(msgID, 10)
	}
	return l
}

func ptrInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

func logErr(what string, err error) {
	if err != nil && !errors.Is(err, workspace.ErrNotReady) && !errors.Is(err, context.Canceled) {
		log.Printf("sohbet: %s: %v", what, err)
	}
}

// bg istekten bağımsız, kısa süreli bağlam (yayınlar ve bildirimler istek bitse de tamamlanır).
func bg(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), broadcastTimeout)
}
