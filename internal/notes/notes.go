// Package notes Notlar uygulamasının verisini çalışma alanı veritabanında yönetir:
// notlar, klasörler, etiketler ve paylaşımlar.
//
// İzinler (her sorguda SQL ile uygulanır; istemciden gelen kimliklere güvenilmez):
//   - view: kendi notlarını ve kendisiyle paylaşılanları okur; oluşturamaz, düzenleyemez.
//   - edit / manage: kendi notlarını oluşturur, düzenler, siler; "düzenleyebilir"
//     izniyle paylaşılan notları düzenler.
//   - Kimse (Yönetici dahil) başkasının paylaşılmamış notunu okuyamaz.
package notes

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/OsmanxCan/kokpit/internal/attachments"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Kind eklerdeki tür adı.
const Kind = "note"

// Sınırlar.
const (
	MaxTitle      = 200
	MaxBodyBytes  = 1 << 20 // 1 MB
	MaxTag        = 40
	MaxTags       = 20
	MaxShares     = 50
	MaxFolderName = 100
	MaxFolders    = 500
	listLimit     = 1000
	excerptRunes  = 200
)

// Actor isteği yapan kullanıcı (değişmez kullanıcı kimliği; userref) ve Notlar
// uygulamasındaki seviyesi.
type Actor struct {
	User  string
	Level roles.Level
}

func (a Actor) canWrite() bool { return a.Level.AtLeast(roles.Edit) }

// Service not işlemleri.
type Service struct {
	ws  *workspace.Manager
	att *attachments.Attachments
	now func() time.Time

	// Names veritabanındaki kullanıcı kimliklerini API'deki kullanıcı adlarına (ve
	// tersine) çevirir. nil ise (paket testleri) kimlik kullanıcı adı sayılır.
	Names userref.Dir
	// ShareTarget kimliği verilen kullanıcı paylaşılabilir mi? (aktif ve Notlar ≥ view)
	ShareTarget func(userID string) bool
}

// New servis oluşturur ve eklerde "note" türünün erişim denetleyicisini kaydeder.
// ws nil olabilir (her işlem ErrNotReady döner).
func New(ws *workspace.Manager, att *attachments.Attachments) *Service {
	s := &Service{ws: ws, att: att, now: time.Now}
	if att != nil {
		att.Register(Kind, s.authorizeAttachment)
	}
	return s
}

func uerr(code int, msg string) error { return &workspace.Error{Code: code, Msg: msg} }

var (
	errNotFound       = uerr(http.StatusNotFound, "Not bulunamadı")
	errFolderNotFound = uerr(http.StatusNotFound, "Klasör bulunamadı")
	errReadOnly       = uerr(http.StatusForbidden, "Notlar uygulamasında sadece görüntüleme yetkin var")
	errNoEdit         = uerr(http.StatusForbidden, "Bu notu düzenleme iznin yok")
	errOwnerOnly      = uerr(http.StatusForbidden, "Bu işlemi sadece notun sahibi yapabilir")
	// errConflict Run içinde sürüm çakışmasını taşır (veritabanını "düşmüş" saydırmaz).
	errConflict = uerr(http.StatusConflict, "sürüm çakışması")
)

// ConflictError sürüm uyuşmazlığı (409); Current notun güncel hali.
type ConflictError struct {
	Current Note
}

func (e *ConflictError) Error() string {
	return "Not bu sırada başka bir yerde değiştirildi; güncel hali yüklendi"
}

func (s *Service) run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	if s.ws == nil {
		return workspace.ErrNotReady
	}
	return s.ws.Run(ctx, fn)
}

func (s *Service) displayName(id string) string { return userref.DisplayName(s.Names, id) }

// ---- veri tipleri ----

// Summary liste öğesi.
type Summary struct {
	ID         int64    `json:"id"`
	Title      string   `json:"title"`
	Excerpt    string   `json:"excerpt"`
	FolderID   *int64   `json:"folderId"`
	Tags       []string `json:"tags"`
	Pinned     bool     `json:"pinned"`
	Archived   bool     `json:"archived"`
	Owner      string   `json:"owner"`
	OwnerName  string   `json:"ownerName"`
	Shared     bool     `json:"shared"`
	CanEdit    bool     `json:"canEdit"`
	SharedWith int      `json:"sharedWith"`
	UpdatedAt  int64    `json:"updatedAt"`
	UpdatedBy  string   `json:"updatedBy"`
}

// Share paylaşım.
type Share struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	CanEdit     bool   `json:"canEdit"`

	id string // veritabanındaki kullanıcı kimliği
}

// Note ayrıntılı not.
type Note struct {
	ID          int64              `json:"id"`
	Title       string             `json:"title"`
	Body        string             `json:"body"`
	FolderID    *int64             `json:"folderId"`
	Tags        []string           `json:"tags"`
	Pinned      bool               `json:"pinned"`
	Archived    bool               `json:"archived"`
	Owner       string             `json:"owner"`
	OwnerName   string             `json:"ownerName"`
	CanEdit     bool               `json:"canEdit"`
	IsOwner     bool               `json:"isOwner"`
	Version     int                `json:"version"`
	CreatedAt   int64              `json:"createdAt"`
	UpdatedAt   int64              `json:"updatedAt"`
	UpdatedBy   string             `json:"updatedBy"`
	Shares      []Share            `json:"shares,omitempty"`
	Attachments []attachments.Info `json:"attachments"`
}

// Filter liste süzgeci.
type Filter struct {
	Folder   string // "", "all", "none" veya klasör kimliği
	Tag      string
	Q        string
	Archived bool
	Shared   string // "" hepsi, "1" sadece benimle paylaşılanlar, "0" sadece kendi notlarım
}

// Input yeni not.
type Input struct {
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	FolderID *int64   `json:"folderId"`
	Tags     []string `json:"tags"`
	Pinned   bool     `json:"pinned"`
}

// Patch not güncellemesi; nil alanlar değişmez. FolderID için Folder* (null = klasörsüz).
type Patch struct {
	Title    *string
	Body     *string
	FolderID **int64
	Tags     *[]string
	Pinned   *bool
	Archived *bool
	Version  int
}

// ---- yardımcılar ----

// accessCond notu okuyabilme koşulu (n takma adıyla): sahibi veya paylaşılmış.
const readCond = "(n.owner = ? OR EXISTS (SELECT 1 FROM kokpit_note_shares rs WHERE rs.note_id = n.id AND rs.username = ?))"

// writeCond notu düzenleyebilme koşulu.
const writeCond = "(n.owner = ? OR EXISTS (SELECT 1 FROM kokpit_note_shares ws WHERE ws.note_id = n.id AND ws.username = ? AND ws.can_edit = TRUE))"

func cleanTitle(t string) string { return workspace.CleanText(t, MaxTitle, false) }

func cleanBody(b string) (string, error) {
	if len(b) > MaxBodyBytes {
		return "", uerr(http.StatusRequestEntityTooLarge, "Not çok uzun (en fazla 1 MB)")
	}
	b = strings.ReplaceAll(b, "\r\n", "\n")
	b = workspace.CleanText(b, MaxBodyBytes, true)
	return b, nil
}

// NormalizeTags etiketleri temizler: küçük harfe çevirir, tekrarları atar,
// boşları atlar. 20'den fazla etiket veya 40 karakterden uzun etiket hatadır.
func NormalizeTags(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.ToLower(workspace.CleanText(t, 1000, false))
		t = strings.TrimPrefix(t, "#")
		t = strings.Join(strings.Fields(t), " ")
		if t == "" || seen[t] {
			continue
		}
		if utf8.RuneCountInString(t) > MaxTag {
			return nil, uerr(400, "Etiket en fazla 40 karakter olabilir")
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > MaxTags {
		return nil, uerr(400, "Bir notta en fazla 20 etiket olabilir")
	}
	sort.Strings(out)
	return out, nil
}

var (
	mdImage    = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	mdLink     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdLineHead = regexp.MustCompile(`(?m)^\s{0,3}(?:#{1,6}\s+|>\s?|[-*+]\s+\[[ xX]\]\s+|[-*+]\s+|\d+[.)]\s+)`)
	mdFence    = regexp.MustCompile("(?m)^\\s*(```|~~~).*$")
	mdRule     = regexp.MustCompile(`(?m)^\s*([-*_])(\s*[-*_]){2,}\s*$`)
	mdHTML     = regexp.MustCompile(`<[^>]{0,200}>`)
	mdMarks    = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "", "*", "", "|", " ")
)

// Excerpt gövdenin ilk 200 karakteri; Markdown işaretleri kabaca atılır.
func Excerpt(body string) string {
	s := mdFence.ReplaceAllString(body, "")
	s = mdRule.ReplaceAllString(s, "")
	s = mdImage.ReplaceAllString(s, "$1")
	s = mdLink.ReplaceAllString(s, "$1")
	s = mdLineHead.ReplaceAllString(s, "")
	s = mdHTML.ReplaceAllString(s, "")
	s = mdMarks.Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > excerptRunes {
		s = strings.TrimSpace(string([]rune(s)[:excerptRunes]))
	}
	return s
}

// LikePattern LIKE için kalıp: %, _ ve kaçış karakteri (!) kaçırılır ve
// küçük harfe çevrilir. Sorguda "ESCAPE '!'" kullanılır.
func LikePattern(q string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + r.Replace(strings.ToLower(q)) + "%"
}

func nullInt(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func insertID(ctx context.Context, tx *sql.Tx, pg bool, q string, args ...any) (int64, error) {
	if pg {
		var id int64
		err := tx.QueryRowContext(ctx, workspace.Rebind(q+" RETURNING id", pg), args...).Scan(&id)
		return id, err
	}
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func withTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ownFolder klasör bu kullanıcının mı?
func ownFolder(ctx context.Context, q queryer, pg bool, user string, id int64) error {
	var n int
	if err := q.QueryRowContext(ctx, workspace.Rebind("SELECT COUNT(*) FROM kokpit_note_folders WHERE id = ? AND owner = ?", pg), id, user).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return errFolderNotFound
	}
	return nil
}

func setTags(ctx context.Context, tx *sql.Tx, pg bool, noteID int64, tags []string) error {
	if _, err := tx.ExecContext(ctx, workspace.Rebind("DELETE FROM kokpit_note_tags WHERE note_id = ?", pg), noteID); err != nil {
		return err
	}
	for _, t := range tags {
		if _, err := tx.ExecContext(ctx, workspace.Rebind("INSERT INTO kokpit_note_tags (note_id, tag) VALUES (?, ?)", pg), noteID, t); err != nil {
			return err
		}
	}
	return nil
}

func tagsFor(ctx context.Context, q queryer, pg bool, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	for len(ids) > 0 {
		part := ids
		if len(part) > 500 {
			part = part[:500]
		}
		ids = ids[len(part):]
		ph := make([]string, len(part))
		args := make([]any, len(part))
		for i, id := range part {
			ph[i], args[i] = "?", id
		}
		rows, err := q.QueryContext(ctx, workspace.Rebind("SELECT note_id, tag FROM kokpit_note_tags WHERE note_id IN ("+strings.Join(ph, ", ")+") ORDER BY tag", pg), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var t string
			if err := rows.Scan(&id, &t); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = append(out[id], t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---- notlar ----

// List süzgece uyan okunabilir notlar: sabitlenenler önce, sonra son güncellenen.
func (s *Service) List(ctx context.Context, a Actor, f Filter) ([]Summary, error) {
	where := []string{readCond, "n.archived = ?"}
	args := []any{a.User, a.User, f.Archived}
	switch f.Folder {
	case "", "all":
	case "none":
		where = append(where, "n.owner = ?", "n.folder_id IS NULL")
		args = append(args, a.User)
	default:
		id, err := strconv.ParseInt(f.Folder, 10, 64)
		if err != nil || id <= 0 {
			return nil, uerr(400, "Geçersiz klasör")
		}
		where = append(where, "n.owner = ?", "n.folder_id = ?")
		args = append(args, a.User, id)
	}
	switch f.Shared {
	case "1":
		where = append(where, "n.owner <> ?")
		args = append(args, a.User)
	case "0":
		where = append(where, "n.owner = ?")
		args = append(args, a.User)
	}
	if tag := strings.TrimSpace(f.Tag); tag != "" {
		tags, err := NormalizeTags([]string{tag})
		if err != nil || len(tags) == 0 {
			return []Summary{}, nil
		}
		where = append(where, "EXISTS (SELECT 1 FROM kokpit_note_tags t WHERE t.note_id = n.id AND t.tag = ?)")
		args = append(args, tags[0])
	}
	q := workspace.CleanText(f.Q, 200, false)
	var out []Summary
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		out = []Summary{}
		w := append([]string{}, where...)
		qa := append([]any{a.User, a.User}, args...) // ilk iki: alt sorgular
		if q != "" {
			like := "LOWER(n.title) LIKE ? ESCAPE '!' OR LOWER(n.body) LIKE ? ESCAPE '!'"
			if pg {
				like = "n.title ILIKE ? ESCAPE '!' OR n.body ILIKE ? ESCAPE '!'"
			}
			w = append(w, "("+like+")")
			p := LikePattern(q)
			qa = append(qa, p, p)
		}
		sqlq := `SELECT n.id, n.title, SUBSTR(n.body, 1, 1000), n.folder_id, n.pinned, n.archived, n.owner, n.updated_at, n.updated_by,
	(SELECT ms.can_edit FROM kokpit_note_shares ms WHERE ms.note_id = n.id AND ms.username = ?),
	(SELECT COUNT(*) FROM kokpit_note_shares cs WHERE cs.note_id = n.id AND n.owner = ?)
FROM kokpit_notes n WHERE ` + strings.Join(w, " AND ") + `
ORDER BY n.pinned DESC, n.updated_at DESC, n.id DESC LIMIT ` + strconv.Itoa(listLimit)
		rows, err := db.QueryContext(ctx, workspace.Rebind(sqlq, pg), qa...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var it Summary
			var folder sql.NullInt64
			var updBy sql.NullString
			var myShare sql.NullBool
			var body string
			if err := rows.Scan(&it.ID, &it.Title, &body, &folder, &it.Pinned, &it.Archived, &it.Owner, &it.UpdatedAt, &updBy, &myShare, &it.SharedWith); err != nil {
				return err
			}
			if folder.Valid && it.Owner == a.User { // başkasının klasörü alıcı için anlamsız
				v := folder.Int64
				it.FolderID = &v
			}
			it.UpdatedBy = userref.Username(s.Names, updBy.String)
			it.Excerpt = Excerpt(body)
			it.Shared = it.Owner != a.User
			it.CanEdit = a.canWrite() && (!it.Shared || (myShare.Valid && myShare.Bool))
			it.Owner, it.OwnerName = userref.Ref(s.Names, it.Owner)
			it.Tags = []string{}
			out = append(out, it)
			ids = append(ids, it.ID)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		tags, err := tagsFor(ctx, db, pg, ids)
		if err != nil {
			return err
		}
		for i := range out {
			if t := tags[out[i].ID]; t != nil {
				out[i].Tags = t
			}
		}
		return nil
	})
	return out, err
}

// load notu okuma izniyle getirir (ekler hariç).
func (s *Service) load(ctx context.Context, q queryer, pg bool, a Actor, id int64) (Note, error) {
	var n Note
	if id <= 0 {
		return n, errNotFound
	}
	var folder sql.NullInt64
	var updBy sql.NullString
	var myShare sql.NullBool
	err := q.QueryRowContext(ctx, workspace.Rebind(`SELECT n.id, n.title, n.body, n.folder_id, n.pinned, n.archived, n.owner, n.version, n.created_at, n.updated_at, n.updated_by,
	(SELECT ms.can_edit FROM kokpit_note_shares ms WHERE ms.note_id = n.id AND ms.username = ?)
FROM kokpit_notes n WHERE n.id = ? AND `+readCond, pg), a.User, id, a.User, a.User).
		Scan(&n.ID, &n.Title, &n.Body, &folder, &n.Pinned, &n.Archived, &n.Owner, &n.Version, &n.CreatedAt, &n.UpdatedAt, &updBy, &myShare)
	if errors.Is(err, sql.ErrNoRows) {
		return n, errNotFound
	}
	if err != nil {
		return n, err
	}
	n.IsOwner = n.Owner == a.User
	if folder.Valid && n.IsOwner {
		v := folder.Int64
		n.FolderID = &v
	}
	n.UpdatedBy = userref.Username(s.Names, updBy.String)
	n.CanEdit = a.canWrite() && (n.IsOwner || (myShare.Valid && myShare.Bool))
	n.Owner, n.OwnerName = userref.Ref(s.Names, n.Owner)
	tags, err := tagsFor(ctx, q, pg, []int64{n.ID})
	if err != nil {
		return n, err
	}
	n.Tags = tags[n.ID]
	if n.Tags == nil {
		n.Tags = []string{}
	}
	if n.IsOwner {
		n.Shares = []Share{}
		rows, err := q.QueryContext(ctx, workspace.Rebind("SELECT username, can_edit FROM kokpit_note_shares WHERE note_id = ? ORDER BY username", pg), n.ID)
		if err != nil {
			return n, err
		}
		defer rows.Close()
		for rows.Next() {
			var sh Share
			if err := rows.Scan(&sh.id, &sh.CanEdit); err != nil {
				return n, err
			}
			sh.Username, sh.DisplayName = userref.Ref(s.Names, sh.id)
			n.Shares = append(n.Shares, sh)
		}
		if err := rows.Err(); err != nil {
			return n, err
		}
		sort.SliceStable(n.Shares, func(i, j int) bool { return n.Shares[i].Username < n.Shares[j].Username })
	}
	return n, nil
}

// Get okunabilir notu ekleriyle getirir.
func (s *Service) Get(ctx context.Context, a Actor, id int64) (Note, error) {
	var n Note
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var err error
		n, err = s.load(ctx, db, pg, a, id)
		return err
	})
	if err != nil {
		return n, err
	}
	return n, s.fillAttachments(ctx, &n)
}

func (s *Service) fillAttachments(ctx context.Context, n *Note) error {
	n.Attachments = []attachments.Info{}
	if s.att == nil {
		return nil
	}
	list, err := s.att.List(ctx, Kind, n.ID)
	if err != nil {
		return err
	}
	n.Attachments = list
	return nil
}

// Create yeni not (edit ≥).
func (s *Service) Create(ctx context.Context, a Actor, in Input) (Note, error) {
	if !a.canWrite() {
		return Note{}, errReadOnly
	}
	title := cleanTitle(in.Title)
	body, err := cleanBody(in.Body)
	if err != nil {
		return Note{}, err
	}
	tags, err := NormalizeTags(in.Tags)
	if err != nil {
		return Note{}, err
	}
	var id int64
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		return withTx(ctx, db, func(tx *sql.Tx) error {
			if in.FolderID != nil {
				if err := ownFolder(ctx, tx, pg, a.User, *in.FolderID); err != nil {
					return err
				}
			}
			now := s.now().Unix()
			var err error
			id, err = insertID(ctx, tx, pg, "INSERT INTO kokpit_notes (owner, folder_id, title, body, pinned, archived, version, created_at, updated_at, updated_by) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)",
				a.User, nullInt(in.FolderID), title, body, in.Pinned, false, now, now, a.User)
			if err != nil {
				return err
			}
			return setTags(ctx, tx, pg, id, tags)
		})
	})
	if err != nil {
		return Note{}, err
	}
	return s.Get(ctx, a, id)
}

// Update notu sürüm kontrolüyle günceller. Klasör, sabitleme ve arşiv sadece
// sahibi için uygulanır; düzenleme izinli diğer kullanıcılar başlık, gövde ve
// etiketleri değiştirebilir (diğer alanlar yok sayılır).
func (s *Service) Update(ctx context.Context, a Actor, id int64, p Patch) (Note, error) {
	if p.Version <= 0 {
		return Note{}, uerr(400, "Sürüm (version) gerekli")
	}
	var title, body *string
	if p.Title != nil {
		t := cleanTitle(*p.Title)
		title = &t
	}
	if p.Body != nil {
		b, err := cleanBody(*p.Body)
		if err != nil {
			return Note{}, err
		}
		body = &b
	}
	var tags []string
	if p.Tags != nil {
		var err error
		if tags, err = NormalizeTags(*p.Tags); err != nil {
			return Note{}, err
		}
	}
	var conflict *ConflictError
	raced := false
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		conflict, raced = nil, false
		return withTx(ctx, db, func(tx *sql.Tx) error {
			cur, err := s.load(ctx, tx, pg, a, id)
			if err != nil {
				return err
			}
			if !a.canWrite() {
				return errReadOnly
			}
			if !cur.CanEdit {
				return errNoEdit
			}
			if cur.Version != p.Version {
				conflict = &ConflictError{Current: cur}
				return errConflict
			}
			sets := []string{"version = version + 1", "updated_at = ?", "updated_by = ?"}
			args := []any{s.now().Unix(), a.User}
			if title != nil {
				sets, args = append(sets, "title = ?"), append(args, *title)
			}
			if body != nil {
				sets, args = append(sets, "body = ?"), append(args, *body)
			}
			if cur.IsOwner {
				if p.FolderID != nil {
					if *p.FolderID != nil {
						if err := ownFolder(ctx, tx, pg, a.User, **p.FolderID); err != nil {
							return err
						}
					}
					sets, args = append(sets, "folder_id = ?"), append(args, nullInt(*p.FolderID))
				}
				if p.Pinned != nil {
					sets, args = append(sets, "pinned = ?"), append(args, *p.Pinned)
				}
				if p.Archived != nil {
					sets, args = append(sets, "archived = ?"), append(args, *p.Archived)
				}
			}
			args = append(args, id, p.Version, a.User, a.User)
			res, err := tx.ExecContext(ctx, workspace.Rebind("UPDATE kokpit_notes n SET "+strings.Join(sets, ", ")+" WHERE n.id = ? AND n.version = ? AND "+writeCond, pg), args...)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				// arada değişti (veya izin kalktı): güncel hal işlem dışında okunur
				// (MySQL REPEATABLE READ'de işlem içindeki okuma eski anlık görüntüyü verir)
				raced = true
				return errConflict
			}
			if p.Tags != nil {
				return setTags(ctx, tx, pg, id, tags)
			}
			return nil
		})
	})
	if raced {
		cur, err := s.Get(ctx, a, id)
		if err != nil {
			return Note{}, err
		}
		if !cur.CanEdit {
			return Note{}, errNoEdit
		}
		return Note{}, &ConflictError{Current: cur}
	}
	if conflict != nil {
		s.fillAttachments(ctx, &conflict.Current)
		return Note{}, conflict
	}
	if err != nil {
		return Note{}, err
	}
	return s.Get(ctx, a, id)
}

// Delete notu ve eklerini siler (sadece sahibi, edit ≥).
func (s *Service) Delete(ctx context.Context, a Actor, id int64) error {
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		cur, err := s.load(ctx, db, pg, a, id)
		if err != nil {
			return err
		}
		if !a.canWrite() {
			return errReadOnly
		}
		if !cur.IsOwner {
			return errOwnerOnly
		}
		res, err := db.ExecContext(ctx, workspace.Rebind("DELETE FROM kokpit_notes WHERE id = ? AND owner = ?", pg), id, a.User)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	if s.att != nil {
		return s.att.DeleteFor(context.WithoutCancel(ctx), Kind, id)
	}
	return nil
}

// ShareInput paylaşım isteği.
type ShareInput struct {
	Username string `json:"username"`
	CanEdit  bool   `json:"canEdit"`
}

// SetShares paylaşımları verilen listeyle değiştirir (sadece sahibi, edit ≥) ve
// yeni eklenen kişilerin kullanıcı adlarını döner. Kullanıcı adı boş girdiler
// (silinmiş kullanıcıların paylaşımları) atlanır, yani kaldırılır.
func (s *Service) SetShares(ctx context.Context, a Actor, id int64, in []ShareInput) (addedNames []string, err error) {
	if len(in) > MaxShares {
		return nil, uerr(400, "Bir not en fazla 50 kişiyle paylaşılabilir")
	}
	want := map[string]bool{}
	var order []string
	for _, sh := range in {
		name := strings.TrimSpace(sh.Username)
		if name == "" {
			continue
		}
		u, ok := userref.ID(s.Names, name)
		if !ok || utf8.RuneCountInString(name) > 64 || s.ShareTarget == nil || !s.ShareTarget(u) {
			if ok && u == a.User {
				return nil, uerr(400, "Notu kendinle paylaşamazsın")
			}
			return nil, uerr(400, "Bu kullanıcıyla paylaşılamaz: "+workspace.CleanText(name, 64, false)+" (aktif olmalı ve Notlar uygulamasına erişimi olmalı)")
		}
		if u == a.User {
			return nil, uerr(400, "Notu kendinle paylaşamazsın")
		}
		if _, dup := want[u]; dup {
			want[u] = want[u] || sh.CanEdit
			continue
		}
		want[u] = sh.CanEdit
		order = append(order, u)
	}
	var added []string
	var title string
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		added = nil
		return withTx(ctx, db, func(tx *sql.Tx) error {
			cur, err := s.load(ctx, tx, pg, a, id)
			if err != nil {
				return err
			}
			if !a.canWrite() {
				return errReadOnly
			}
			if !cur.IsOwner {
				return errOwnerOnly
			}
			title = cur.Title
			had := map[string]bool{}
			for _, sh := range cur.Shares {
				had[sh.id] = true
			}
			// sahiplik SQL'de de doğrulanır
			if _, err := tx.ExecContext(ctx, workspace.Rebind("DELETE FROM kokpit_note_shares WHERE note_id IN (SELECT n.id FROM kokpit_notes n WHERE n.id = ? AND n.owner = ?)", pg), id, a.User); err != nil {
				return err
			}
			for _, u := range order {
				vals := "?, ?"
				if pg {
					vals = "CAST(? AS VARCHAR(64)), CAST(? AS BOOLEAN)"
				}
				res, err := tx.ExecContext(ctx, workspace.Rebind("INSERT INTO kokpit_note_shares (note_id, username, can_edit) SELECT n.id, "+vals+" FROM kokpit_notes n WHERE n.id = ? AND n.owner = ?", pg), u, want[u], id, a.User)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n != 1 {
					return errNotFound
				}
				if !had[u] {
					added = append(added, u)
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if s.ws != nil {
		if title == "" {
			title = "Adsız not"
		}
		for _, u := range added {
			if u == a.User {
				continue
			}
			s.ws.Notify(context.WithoutCancel(ctx), u, "note_shared", "Seninle bir not paylaşıldı", s.displayName(a.User)+": "+title, "/notlar?not="+strconv.FormatInt(id, 10))
		}
	}
	return userref.Usernames(s.Names, added), nil
}

// authorizeAttachment eklerin "note" türü için erişim denetimi.
func (s *Service) authorizeAttachment(ctx context.Context, user string, role roles.Role, refID int64, write bool) error {
	a := Actor{User: user, Level: role.Level(roles.AppNotes)}
	if !a.Level.AtLeast(roles.View) {
		return errNotFound
	}
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		cond := readCond
		if write {
			cond = writeCond
		}
		var n int
		if err := db.QueryRowContext(ctx, workspace.Rebind("SELECT COUNT(*) FROM kokpit_notes n WHERE n.id = ? AND "+readCond, pg), refID, user, user).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		if !write {
			return nil
		}
		if !a.canWrite() {
			return errReadOnly
		}
		if err := db.QueryRowContext(ctx, workspace.Rebind("SELECT COUNT(*) FROM kokpit_notes n WHERE n.id = ? AND "+cond, pg), refID, user, user).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errNoEdit
		}
		return nil
	})
}

// ---- etiketler ----

// TagCount etiket ve kullanım sayısı.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// Tags kullanıcının kendi notlarındaki etiketler.
func (s *Service) Tags(ctx context.Context, a Actor) ([]TagCount, error) {
	var out []TagCount
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		out = []TagCount{}
		rows, err := db.QueryContext(ctx, workspace.Rebind("SELECT t.tag, COUNT(*) FROM kokpit_note_tags t JOIN kokpit_notes n ON n.id = t.note_id WHERE n.owner = ? GROUP BY t.tag ORDER BY t.tag", pg), a.User)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var tc TagCount
			if err := rows.Scan(&tc.Tag, &tc.Count); err != nil {
				return err
			}
			out = append(out, tc)
		}
		return rows.Err()
	})
	return out, err
}
