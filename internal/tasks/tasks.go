// Package tasks çalışma alanının Tasks uygulaması: projeler, Kanban sütunları,
// görevler, yapılacaklar listesi, yorumlar ve "süresi yaklaşıyor" bildirimleri.
//
// Bütün veri çalışma alanı veritabanındadır (internal/workspace, migration 3).
// Her sorgu parametrelidir ve proje üyeliğiyle SQL içinde sınırlandırılır:
// istemciden gelen kimlikler (proje, görev, sütun, yorum…) üyelik kontrolü
// yapılmadan asla kullanılmaz. Üye olmayan biri için proje/görev "bulunamadı" (404) olur.
package tasks

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Backend çalışma alanı veritabanı (workspace.Manager bunu sağlar).
type Backend interface {
	// Run hazır veritabanında fn'i çalıştırır; hazır değilse workspace.ErrNotReady döner.
	// fn'den dönen *workspace.Error kullanıcı hatasıdır (bağlantı hatası sayılmaz).
	Run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error
	Notify(ctx context.Context, username, kind, title, body, link string) error
}

// Attachments görev eklerini silmek için (internal/attachments sağlar).
type Attachments interface {
	DeleteForMany(ctx context.Context, kind string, refIDs []int64) error
}

// UserInfo kimliği verilen kullanıcının görünen adı; eligible = aktif ve tasks
// uygulamasında en az "görüntüle" yetkisi var (proje üyesi yapılabilir). exists=false
// ise kullanıcı yok (silinmiş).
type UserInfo func(userID string) (displayName string, eligible, exists bool)

// Actor işlemi yapan kullanıcı (değişmez kullanıcı kimliği; userref) ve tasks
// uygulamasındaki seviyesi (Yönetici = manage). Veritabanındaki kullanıcı sütunları kimlik tutar.
type Actor struct {
	Username string
	Level    roles.Level
}

// Store Tasks işlemleri. Sıfır maliyetli bir yapı; istek başına oluşturulabilir.
type Store struct {
	B     Backend
	Att   Attachments // nil olabilir (ekler silinmez)
	Users UserInfo    // nil olabilir (adlar kullanıcı adıyla gösterilir, üye eklenemez)
	Names userref.Dir // kimlik ↔ kullanıcı adı (nil: kimlik = ad)
	Now   func() time.Time
}

// New Store oluşturur.
func New(b Backend, att Attachments, users UserInfo) *Store {
	return &Store{B: b, Att: att, Users: users, Now: time.Now}
}

func (s *Store) now() int64 {
	if s.Now == nil {
		return time.Now().Unix()
	}
	return s.Now().Unix()
}

func (s *Store) displayName(id string) string {
	_, dn := s.ref(id)
	return dn
}

// ref kimliğin API'deki kullanıcı adı ve görünen adı (silinmiş: "", "Silinmiş kullanıcı").
func (s *Store) ref(id string) (username, displayName string) {
	username, displayName = userref.Ref(s.Names, id)
	if s.Users != nil && (s.Names == nil || username != "") {
		if d, _, ok := s.Users(id); ok && d != "" {
			displayName = d
		}
	}
	return username, displayName
}

func (s *Store) username(id string) string { return userref.Username(s.Names, id) }

// toIDs temizlenmiş kullanıcı adlarını kimliklere çevirir; bilinmeyen ad için unknown hatası.
func (s *Store) toIDs(names []string, unknown func(name string) error) ([]string, error) {
	out := make([]string, 0, len(names))
	for _, n := range names {
		id, ok := userref.ID(s.Names, n)
		if !ok {
			return nil, unknown(n)
		}
		out = append(out, id)
	}
	return out, nil
}

// usernames kimlik listesini kullanıcı adlarına çevirir (silinmişler atlanır) ve sıralar.
func (s *Store) usernames(ids []string) []string {
	out := userref.Usernames(s.Names, ids)
	sort.Strings(out)
	return out
}

// ---------- hatalar ----------

// uerr kullanıcı hatası. workspace.Error kullanılır: Run bunu bağlantı hatası saymaz.
func uerr(code int, msg string) error { return &workspace.Error{Code: code, Msg: msg} }

var (
	errProjectNotFound = uerr(http.StatusNotFound, "Proje bulunamadı")
	errTaskNotFound    = uerr(http.StatusNotFound, "Görev bulunamadı")
	errColumnNotFound  = uerr(http.StatusNotFound, "Sütun bulunamadı")
	errItemNotFound    = uerr(http.StatusNotFound, "Madde bulunamadı")
	errCommentNotFound = uerr(http.StatusNotFound, "Yorum bulunamadı")
	errNoEdit          = uerr(http.StatusForbidden, "Bu projede görevleri düzenleme yetkin yok")
	errNoComment       = uerr(http.StatusForbidden, "Bu projede yorum yazma yetkin yok")
	errNoManage        = uerr(http.StatusForbidden, "Proje ayarlarını sadece proje sahibi değiştirebilir")
	errNoCreate        = uerr(http.StatusForbidden, "Proje oluşturmak için Görevler uygulamasında düzenleme yetkisi gerekir")
	errVersionRequired = uerr(http.StatusBadRequest, "Sürüm (version) gerekli")
)

// ConflictError 409: görev başka bir yerde değiştirildi. Current güncel görevdir.
type ConflictError struct {
	Current *Task
}

func (e *ConflictError) Error() string {
	return "Görev başka bir yerde değiştirildi; güncel hali yüklendi"
}

// StatusOf hatanın HTTP kodu.
func StatusOf(err error) int {
	var ce *ConflictError
	if errors.As(err, &ce) {
		return http.StatusConflict
	}
	return workspace.StatusOf(err)
}

// IsUserError hata kullanıcıya gösterilebilir mi? (değilse veritabanı ayrıntısı gizlenir)
func IsUserError(err error) bool {
	var we *workspace.Error
	var ce *ConflictError
	return errors.As(err, &we) || errors.As(err, &ce)
}

// ---------- izinler ----------

// Proje rolleri.
const (
	RoleOwner  = "owner"
	RoleEditor = "editor"
	RoleViewer = "viewer"
)

func validRole(r string) bool { return r == RoleOwner || r == RoleEditor || r == RoleViewer }

// EffectiveRole uygulama seviyesi ve üyelik rolünden (yoksa "") projedeki etkin rol.
// "manage" (ve Yönetici) her projede sahip gibi davranır. "" = erişim yok.
func EffectiveRole(level roles.Level, member string) string {
	if !level.AtLeast(roles.View) {
		return ""
	}
	if level.AtLeast(roles.Manage) {
		return RoleOwner
	}
	if validRole(member) {
		return member
	}
	return ""
}

// CanView projeyi ve görevlerini görebilir mi?
func CanView(level roles.Level, member string) bool { return EffectiveRole(level, member) != "" }

// CanEditTasks görev oluşturma/düzenleme/taşıma/silme (sahip veya düzenleyici, uygulamada ≥ edit).
func CanEditTasks(level roles.Level, member string) bool {
	r := EffectiveRole(level, member)
	return level.AtLeast(roles.Edit) && (r == RoleOwner || r == RoleEditor)
}

// CanComment yorum yazma: her proje rolü (izleyici dahil), uygulamada ≥ edit.
// Uygulamada sadece "görüntüle" yetkisi olan kullanıcı salt okurdur.
func CanComment(level roles.Level, member string) bool {
	return level.AtLeast(roles.Edit) && EffectiveRole(level, member) != ""
}

// CanManageProject proje ayarları, üyeler, sütunlar, silme: proje sahibi veya manage.
func CanManageProject(level roles.Level, member string) bool {
	return level.AtLeast(roles.Edit) && EffectiveRole(level, member) == RoleOwner
}

// CanCreateProject yeni proje (oluşturan sahip olur).
func CanCreateProject(level roles.Level) bool { return level.AtLeast(roles.Edit) }

// CanEditComment yorumu sadece yazarı düzenler.
func CanEditComment(level roles.Level, member string, isAuthor bool) bool {
	return isAuthor && CanComment(level, member)
}

// CanDeleteComment yorumu yazarı veya proje sahibi siler.
func CanDeleteComment(level roles.Level, member string, isAuthor bool) bool {
	if isAuthor && CanComment(level, member) {
		return true
	}
	return CanManageProject(level, member)
}

// ---------- yardımcılar ----------

// rebind "?" yer tutucularını PostgreSQL için $1, $2... yapar.
func rebind(q string, pg bool) string { return workspace.Rebind(q, pg) }

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// q bir sorgu yardımcısı: motor farkını (yer tutucu) gizler.
type q struct {
	ctx context.Context
	x   execer
	pg  bool
}

func (c q) exec(query string, args ...any) (sql.Result, error) {
	return c.x.ExecContext(c.ctx, rebind(query, c.pg), args...)
}

func (c q) query(query string, args ...any) (*sql.Rows, error) {
	return c.x.QueryContext(c.ctx, rebind(query, c.pg), args...)
}

func (c q) row(query string, args ...any) *sql.Row {
	return c.x.QueryRowContext(c.ctx, rebind(query, c.pg), args...)
}

// insert satır ekler ve yeni kimliği döner (PostgreSQL'de RETURNING id).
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

// tx fn'i tek işlem içinde çalıştırır.
func (s *Store) tx(ctx context.Context, fn func(c q) error) error {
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

// read fn'i işlemsiz çalıştırır (sadece okuma).
func (s *Store) read(ctx context.Context, fn func(c q) error) error {
	return s.B.Run(ctx, func(db *sql.DB, pg bool) error {
		return fn(q{ctx: ctx, x: db, pg: pg})
	})
}

// cleanText geçersiz UTF-8 ve kontrol karakterlerini temizler, rune sınırında keser.
func cleanText(s string, max int, multiline bool) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		if multiline && (r == '\n' || r == '\t') {
			return r
		}
		if r == '\r' && multiline {
			return -1
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		s = strings.TrimSpace(string([]rune(s)[:max]))
	}
	return s
}

// Metin sınırları.
const (
	maxProjectName  = 100
	maxProjectDesc  = 5000
	maxColor        = 16
	maxColumnName   = 60
	maxColumns      = 30
	maxTitle        = 200
	maxDescription  = 50000
	maxLabel        = 40
	maxLabels       = 20
	maxAssignees    = 50
	maxMembers      = 200
	maxChecklist    = 300
	maxChecklistLen = 200
	maxComment      = 10000
	maxUsername     = 64
	maxQuery        = 100
)

func cleanColor(c string) (string, error) {
	c = strings.TrimSpace(c)
	if len(c) > maxColor {
		return "", uerr(400, "Renk en fazla 16 karakter olabilir")
	}
	for _, r := range c {
		if !(r == '#' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return "", uerr(400, "Geçersiz renk (örnek: #3b82f6)")
		}
	}
	return c, nil
}

func cleanLabels(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, l := range in {
		l = cleanText(l, maxLabel, false)
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
	}
	if len(out) > maxLabels {
		return nil, uerr(400, "Bir görevde en fazla 20 etiket olabilir")
	}
	return out, nil
}

func cleanUsernames(in []string, max int, what string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, u := range in {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		if utf8.RuneCountInString(u) > maxUsername || strings.ContainsFunc(u, unicode.IsControl) {
			return nil, uerr(400, "Geçersiz kullanıcı adı")
		}
		seen[u] = true
		out = append(out, u)
	}
	if len(out) > max {
		return nil, uerr(400, what+" en fazla "+strconv.Itoa(max)+" kişi olabilir")
	}
	return out, nil
}

// likePattern LIKE için %…% kalıbı; özel karakterler "!" ile kaçırılır (ESCAPE '!').
func likePattern(s string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + strings.ToLower(r.Replace(s)) + "%"
}

// placeholders "?, ?, ?" üretir.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?, ", n-1) + "?"
}

func nullInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func ptrInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

func link(prefix string, id int64) string { return prefix + strconv.FormatInt(id, 10) }

// notify bildirimleri gönderir (işlem bittikten sonra). Yapan kişiye asla gitmez.
// Hata olursa işlem başarısız sayılmaz; günlüğe yazılır.
func (s *Store) notify(ctx context.Context, actor string, users []string, kind, title, body, lnk string) {
	seen := map[string]bool{actor: true}
	for _, u := range users {
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		if err := s.B.Notify(ctx, u, kind, title, body, lnk); err != nil && !errors.Is(err, workspace.ErrNotReady) {
			log.Printf("görevler: bildirim gönderilemedi (%s → %s): %v", kind, u, err)
		}
	}
}

// deleteAttachments görevlerin eklerini siler (görevler silindikten sonra).
func (s *Store) deleteAttachments(ctx context.Context, ids []int64) {
	if s.Att == nil || len(ids) == 0 {
		return
	}
	if err := s.Att.DeleteForMany(ctx, "task", ids); err != nil {
		log.Printf("görevler: %d görevin ekleri silinemedi: %v", len(ids), err)
	}
}
