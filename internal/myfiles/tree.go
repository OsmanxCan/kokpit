package myfiles

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// ownerOf kilit seçimi için hedef klasörün sahibi (erişim denetimi yapmaz;
// asıl denetim kilit altında işlem içinde yapılır).
func (s *Service) ownerOf(ctx context.Context, user string, id *int64) string {
	if id == nil || *id <= 0 {
		return user
	}
	owner := user
	s.run(ctx, func(db *sql.DB, pg bool) error {
		var o string
		if err := db.QueryRowContext(ctx, q(pg, "SELECT owner FROM kokpit_files WHERE id = ?"), *id).Scan(&o); err == nil {
			owner = o
		}
		return nil
	})
	return owner
}

// parentTarget yeni öğenin yazılacağı klasörü denetler ve sahibini döner
// (nil = kullanıcının kendi kökü).
func (s *Service) parentTarget(ctx context.Context, db querier, pg bool, act Actor, parent *int64) (string, *access, error) {
	if !act.canWrite() {
		return "", nil, errReadOnly
	}
	if parent == nil {
		return act.User, nil, nil
	}
	pa, err := s.resolve(ctx, db, pg, act.User, *parent)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", nil, errFolderGone
		}
		return "", nil, err
	}
	switch {
	case !pa.f.IsDir:
		return "", nil, errNotDir
	case pa.f.DeletedAt != nil:
		return "", nil, errFolderGone
	case !pa.canEdit(act):
		return "", nil, errNoEdit
	}
	return pa.f.Owner, pa, nil
}

func parentCond(parent *int64) (string, []any) {
	if parent == nil {
		return "parent_id IS NULL", nil
	}
	return "parent_id = ?", []any{*parent}
}

// freeName ad çakışmasını denetler: çakışma yoksa adı, autoRename ise ilk boş
// "ad (n)" biçimini döner; değilse errNameTaken.
func freeName(ctx context.Context, db querier, pg bool, owner string, parent *int64, name string, isDir, autoRename bool, except int64) (string, error) {
	pc, pargs := parentCond(parent)
	base := []any{owner}
	base = append(base, pargs...)
	var n int
	if err := db.QueryRowContext(ctx, q(pg, "SELECT COUNT(*) FROM kokpit_files WHERE owner = ? AND "+pc+" AND deleted_at IS NULL AND name = ? AND id <> ?"),
		append(append([]any{}, base...), name, except)...).Scan(&n); err != nil {
		return "", err
	}
	if n == 0 {
		return name, nil
	}
	if !autoRename {
		return "", errNameTaken
	}
	taken := map[string]bool{}
	rows, err := db.QueryContext(ctx, q(pg, "SELECT name FROM kokpit_files WHERE owner = ? AND "+pc+" AND deleted_at IS NULL AND id <> ?"), append(base, except)...)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			rows.Close()
			return "", err
		}
		taken[x] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	for i := 2; i < 100000; i++ {
		if c := numbered(name, i, isDir); !taken[c] {
			return c, nil
		}
	}
	return "", errNameTaken
}

// newRow yeni kayıt.
type newRow struct {
	owner     string
	parent    *int64
	name      string
	isDir     bool
	size      int64
	mime      string
	blob      string
	sha       string
	kind      string
	processed bool
	// kopyalarda üst veri
	takenAt       *int64
	width, height *int
	duration      *float64
	lat, lon      *float64
	thumb         string
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func nullI64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullF(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func (s *Service) insertRow(ctx context.Context, tx querier, pg bool, r newRow) (int64, error) {
	now := s.now().Unix()
	if r.kind == "" {
		r.kind = KindOther
	}
	return insertID(ctx, tx, pg, "INSERT INTO kokpit_files (owner, parent_id, name, is_dir, size, mime, `blob`, sha256, version, kind, created_at, updated_at, trashed, processed, taken_at, width, height, duration, gps_lat, gps_lon, thumb) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, FALSE, ?, ?, ?, ?, ?, ?, ?, ?)",
		r.owner, nullI64(r.parent), r.name, r.isDir, r.size, r.mime, nullStr(r.blob), nullStr(r.sha), r.kind, now, now, r.processed,
		nullI64(r.takenAt), nullInt(r.width), nullInt(r.height), nullF(r.duration), nullF(r.lat), nullF(r.lon), nullStr(r.thumb))
}

// needsProcessing işlemci (küçük resim, EXIF, süre) bu türle ilgilenir mi?
func needsProcessing(kind string) bool {
	return kind == KindImage || kind == KindVideo || kind == KindAudio
}

// ---- okuma ----

// Get öğe (sahibi için paylaşımlarla). Okuma kancaları (albüm paylaşımı) da geçerlidir.
func (s *Service) Get(ctx context.Context, act Actor, id int64) (File, error) {
	a, err := s.readAccess(ctx, act.User, id)
	if err != nil {
		return File{}, err
	}
	f := s.view(a.f, a, act)
	if a.owner {
		err = s.run(ctx, func(db *sql.DB, pg bool) error {
			var err error
			f.Shares, err = s.shares(ctx, db, pg, id)
			return err
		})
		f.SharedWith = len(f.Shares)
	}
	return f, err
}

func (s *Service) shares(ctx context.Context, db querier, pg bool, id int64) ([]Share, error) {
	out := []Share{}
	rows, err := db.QueryContext(ctx, q(pg, "SELECT username, can_edit FROM kokpit_file_shares WHERE file_id = ? ORDER BY username"), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sh Share
		if err := rows.Scan(&sh.id, &sh.CanEdit); err != nil {
			return nil, err
		}
		sh.Username, sh.DisplayName = userref.Ref(s.Names, sh.id)
		out = append(out, sh)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Username < out[j].Username })
	return out, rows.Err()
}

// readAccess okuma erişimi; sahiplik/paylaşım yoksa okuma kancalarına sorar.
// Kancalar veritabanı bağlantısı tutulmadan çağrılır.
func (s *Service) readAccess(ctx context.Context, user string, id int64) (*access, error) {
	var a *access
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var err error
		a, err = s.resolve(ctx, db, pg, user, id)
		return err
	})
	if err == nil || !errors.Is(err, ErrNotFound) || id <= 0 || user == "" {
		return a, err
	}
	if !s.readHook(ctx, user, id) {
		return nil, ErrNotFound
	}
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		f, err := getRow(ctx, db, pg, id)
		if err != nil {
			return err
		}
		if f.DeletedAt != nil {
			return ErrNotFound
		}
		a = &access{f: f, hook: true, chain: []Crumb{{ID: f.ID, Name: f.Name}}}
		return nil
	})
	return a, err
}

// ListQuery GET /api/myfiles parametreleri.
type ListQuery struct {
	Parent string // "", "root" veya kimlik
	View   string // files | shared | trash | recent
	Q      string
	Kind   string
}

const listExtra = ", (SELECT COUNT(*) FROM kokpit_file_shares sc WHERE sc.file_id = f.id), (SELECT MAX(CASE WHEN ss.can_edit THEN 1 ELSE 0 END) FROM kokpit_file_shares ss WHERE ss.file_id = f.id AND ss.username = ?)"

// listRows liste sorgusu: her satır için paylaşım sayısı ve kullanıcıya doğrudan paylaşım.
type listed struct {
	f      File
	direct int // -1 yok, 0 görüntüleme, 1 düzenleme
}

func listRows(ctx context.Context, db querier, pg bool, user, where string, order string, args ...any) ([]listed, error) {
	rows, err := db.QueryContext(ctx, q(pg, "SELECT "+fcols+listExtra+" FROM kokpit_files f WHERE "+where+" "+order), append([]any{user}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []listed
	for rows.Next() {
		var n int
		var d sql.NullInt64
		f, err := scanFile(rows, &n, &d)
		if err != nil {
			return nil, err
		}
		f.SharedWith = n
		l := listed{f: f, direct: -1}
		if d.Valid {
			l.direct = int(d.Int64)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func validKind(k string) bool {
	switch k {
	case KindImage, KindVideo, KindAudio, KindText, KindOther:
		return true
	}
	return false
}

func sortItems(items []File) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if la != lb {
			return la < lb
		}
		return a.Name < b.Name
	})
}

// List klasör içeriği, paylaşılanlar, çöp kutusu, son dosyalar veya arama.
func (s *Service) List(ctx context.Context, act Actor, lq ListQuery) (Listing, error) {
	out := Listing{Path: []Crumb{}, Items: []File{}}
	kind := ""
	if validKind(lq.Kind) {
		kind = lq.Kind
	}
	kindCond := func(where string, args []any) (string, []any) {
		if kind != "" {
			return where + " AND f.kind = ?", append(args, kind)
		}
		return where, args
	}
	var parentID int64
	if lq.Parent != "" && lq.Parent != "root" {
		id, err := strconv.ParseInt(lq.Parent, 10, 64)
		if err != nil || id <= 0 {
			return out, errFolderGone
		}
		parentID = id
	}
	qtext := strings.TrimSpace(lq.Q)
	if len(qtext) > 200 {
		qtext = qtext[:200]
	}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var rows []listed
		var err error
		out.Items = out.Items[:0]
		var base *access
		switch {
		case qtext != "":
			w, args := kindCond("f.owner = ? AND f.deleted_at IS NULL AND LOWER(f.name) LIKE ? ESCAPE '!'", []any{act.User, likePattern(qtext)})
			rows, err = listRows(ctx, db, pg, act.User, w, "ORDER BY f.updated_at DESC LIMIT 500", args...)
		case lq.View == "trash":
			w, args := kindCond("f.owner = ? AND f.trashed = TRUE", []any{act.User})
			rows, err = listRows(ctx, db, pg, act.User, w, "ORDER BY f.deleted_at DESC, f.id DESC LIMIT ?", append(args, listLimit)...)
		case lq.View == "recent":
			w, args := kindCond("f.owner = ? AND f.is_dir = FALSE AND f.deleted_at IS NULL", []any{act.User})
			rows, err = listRows(ctx, db, pg, act.User, w, "ORDER BY f.updated_at DESC, f.id DESC LIMIT 100", args...)
		case parentID > 0:
			base, err = s.resolve(ctx, db, pg, act.User, parentID)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					return errFolderGone
				}
				return err
			}
			if !base.f.IsDir {
				return errNotDir
			}
			if base.f.DeletedAt != nil {
				return errInTrash
			}
			fv := s.view(base.f, base, act)
			if base.owner {
				fv.SharedWith, _ = countShares(ctx, db, pg, base.f.ID)
			}
			out.Folder = &fv
			out.Path = base.chain
			w, args := kindCond("f.parent_id = ? AND f.deleted_at IS NULL", []any{parentID})
			rows, err = listRows(ctx, db, pg, act.User, w, "LIMIT ?", append(args, listLimit)...)
		case lq.View == "shared":
			rows, err = s.sharedRoots(ctx, db, pg, act.User, kind)
		default:
			w, args := kindCond("f.owner = ? AND f.parent_id IS NULL AND f.deleted_at IS NULL", []any{act.User})
			rows, err = listRows(ctx, db, pg, act.User, w, "LIMIT ?", append(args, listLimit)...)
		}
		if err != nil {
			return err
		}
		for _, l := range rows {
			f := l.f
			isOwner := f.Owner == act.User
			f.Owner, f.OwnerName = userref.Ref(s.Names, f.Owner)
			f.Shared = !isOwner
			edit := isOwner || l.direct == 1 || (base != nil && base.shared && base.shareEdit)
			f.CanEdit = act.canWrite() && edit
			if !isOwner {
				f.SharedWith = 0
			}
			out.Items = append(out.Items, f)
		}
		used, err := usage(ctx, db, pg, act.User)
		out.Usage = Usage{Used: used, Quota: s.quota(act.User)}
		return err
	})
	if err != nil {
		return Listing{Path: []Crumb{}, Items: []File{}}, err
	}
	if qtext == "" && lq.View != "trash" && lq.View != "recent" {
		sortItems(out.Items)
	}
	return out, nil
}

func countShares(ctx context.Context, db querier, pg bool, id int64) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, q(pg, "SELECT COUNT(*) FROM kokpit_file_shares WHERE file_id = ?"), id).Scan(&n)
	return n, err
}

// sharedRoots kullanıcıyla paylaşılan en üst öğeler (üst klasörü de paylaşılmış
// olanlar listelenmez; onlar o klasörün içinde görünür).
func (s *Service) sharedRoots(ctx context.Context, db querier, pg bool, user, kind string) ([]listed, error) {
	nested := map[int64]bool{}
	rows, err := db.QueryContext(ctx, q(pg, `WITH RECURSIVE up (start_id, id, lvl) AS (
	SELECT f.id, f.parent_id, 1 FROM kokpit_files f JOIN kokpit_file_shares s ON s.file_id = f.id
	WHERE s.username = ? AND f.deleted_at IS NULL AND f.parent_id IS NOT NULL
	UNION ALL
	SELECT up.start_id, p.parent_id, up.lvl + 1 FROM up JOIN kokpit_files p ON p.id = up.id WHERE p.parent_id IS NOT NULL AND up.lvl < ?
)
SELECT DISTINCT up.start_id FROM up JOIN kokpit_file_shares s ON s.file_id = up.id AND s.username = ?`), user, MaxDepth+2, user)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		nested[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	where := "f.owner <> ? AND f.deleted_at IS NULL AND EXISTS (SELECT 1 FROM kokpit_file_shares d WHERE d.file_id = f.id AND d.username = ?)"
	args := []any{user, user}
	if kind != "" {
		where += " AND f.kind = ?"
		args = append(args, kind)
	}
	all, err := listRows(ctx, db, pg, user, where, "LIMIT ?", append(args, listLimit)...)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, l := range all {
		if !nested[l.f.ID] {
			out = append(out, l)
		}
	}
	return out, nil
}

// ---- oluşturma ----

// CreateFolder klasör oluşturur.
func (s *Service) CreateFolder(ctx context.Context, act Actor, parent *int64, name string, autoRename bool) (File, error) {
	name, err := CleanName(name)
	if err != nil {
		return File{}, err
	}
	if !act.canWrite() {
		return File{}, errReadOnly
	}
	unlock := s.lockOwner(s.ownerOf(ctx, act.User, parent))
	defer unlock()
	var id int64
	err = s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		owner, pa, err := s.parentTarget(ctx, tx, pg, act, parent)
		if err != nil {
			return err
		}
		if pa != nil && len(pa.anc)+1 > MaxDepth {
			return errTooDeep
		}
		name, err := freeName(ctx, tx, pg, owner, parent, name, true, autoRename, 0)
		if err != nil {
			return err
		}
		id, err = s.insertRow(ctx, tx, pg, newRow{owner: owner, parent: parent, name: name, isDir: true, kind: KindOther, processed: true})
		return err
	})
	if err != nil {
		return File{}, err
	}
	return s.Get(ctx, act, id)
}

// ---- değiştirme ----

// Patch yeniden adlandırma ve/veya taşıma. ParentID nil değilse taşıma yapılır
// (*ParentID nil = kullanıcının kökü). Version verilirse güncel sürümle aynı olmalı.
type Patch struct {
	Name       *string
	ParentID   **int64
	Version    int
	AutoRename bool
}

// Update öğeyi yeniden adlandırır veya taşır.
func (s *Service) Update(ctx context.Context, act Actor, id int64, p Patch) (File, error) {
	if !act.canWrite() {
		return File{}, errReadOnly
	}
	var newName string
	if p.Name != nil {
		n, err := CleanName(*p.Name)
		if err != nil {
			return File{}, err
		}
		newName = n
	}
	unlock := s.lockOwner(s.ownerOf(ctx, act.User, &id))
	defer unlock()
	var conflict *ConflictError
	err := s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		a, err := s.resolve(ctx, tx, pg, act.User, id)
		if err != nil {
			return err
		}
		f := a.f
		if !a.canEdit(act) {
			return errNoEdit
		}
		if f.DeletedAt != nil {
			return errInTrash
		}
		if p.Version != 0 && p.Version != f.Version {
			conflict = &ConflictError{Current: s.view(f, a, act)}
			return errConflict
		}
		parent := f.ParentID
		if p.ParentID != nil {
			parent = *p.ParentID
			if parent == nil {
				if f.Owner != act.User {
					return errOtherOwner
				}
			} else {
				if *parent == f.ID {
					return errInDescendant
				}
				da, err := s.resolve(ctx, tx, pg, act.User, *parent)
				if err != nil {
					if errors.Is(err, ErrNotFound) {
						return errFolderGone
					}
					return err
				}
				switch {
				case !da.f.IsDir:
					return errNotDir
				case da.f.DeletedAt != nil:
					return errFolderGone
				case !da.canEdit(act):
					return errNoEdit
				case da.f.Owner != f.Owner:
					return errOtherOwner
				}
				for _, x := range da.anc {
					if x == f.ID {
						return errInDescendant
					}
				}
				if f.IsDir {
					h, err := subtreeHeight(ctx, tx, pg, f.ID)
					if err != nil {
						return err
					}
					if len(da.anc)+1+h > MaxDepth {
						return errTooDeep
					}
				}
			}
		}
		name := f.Name
		if p.Name != nil {
			name = newName
		}
		if sameParent(parent, f.ParentID) && name == f.Name {
			return nil
		}
		name, err = freeName(ctx, tx, pg, f.Owner, parent, name, f.IsDir, p.AutoRename, f.ID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET name = ?, parent_id = ?, updated_at = ? WHERE id = ?"), name, nullI64(parent), s.now().Unix(), f.ID)
		return err
	})
	if conflict != nil {
		return File{}, conflict
	}
	if err != nil {
		return File{}, err
	}
	return s.Get(ctx, act, id)
}

// errConflict Run içinde sürüm çakışmasını taşır (veritabanını "düşmüş" saydırmaz).
var errConflict = uerr(409, "sürüm çakışması")

func sameParent(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// node alt ağaçtaki öğe.
type node struct {
	f   File
	lvl int
}

// subtree id'nin altındaki öğeler (kendisi hariç), üstten alta. cond hem başlangıçta
// hem özyinelemede çocuk (c) için koşuldur ("" = hepsi); koşulu tutmayan öğenin altına inilmez.
func subtree(ctx context.Context, db querier, pg bool, id int64, cond string) ([]node, error) {
	c := ""
	if cond != "" {
		c = " AND " + cond
	}
	rows, err := db.QueryContext(ctx, q(pg, `WITH RECURSIVE d (id, lvl) AS (
	SELECT c.id, 1 FROM kokpit_files c WHERE c.parent_id = ?`+c+`
	UNION ALL
	SELECT c.id, d.lvl + 1 FROM kokpit_files c JOIN d ON c.parent_id = d.id WHERE d.lvl < ?`+c+`
)
SELECT `+fcols+`, d.lvl FROM d JOIN kokpit_files f ON f.id = d.id ORDER BY d.lvl, f.id`), id, MaxDepth+2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []node
	for rows.Next() {
		var n node
		f, err := scanFile(rows, &n.lvl)
		if err != nil {
			return nil, err
		}
		n.f = f
		out = append(out, n)
	}
	return out, rows.Err()
}

func subtreeHeight(ctx context.Context, db querier, pg bool, id int64) (int, error) {
	var h sql.NullInt64
	err := db.QueryRowContext(ctx, q(pg, `WITH RECURSIVE d (id, lvl) AS (
	SELECT c.id, 1 FROM kokpit_files c WHERE c.parent_id = ?
	UNION ALL
	SELECT c.id, d.lvl + 1 FROM kokpit_files c JOIN d ON c.parent_id = d.id WHERE d.lvl < ?
)
SELECT MAX(lvl) FROM d`), id, MaxDepth+2).Scan(&h)
	return int(h.Int64), err
}

func idChunks(ids []int64, size int) [][]int64 {
	var out [][]int64
	for len(ids) > 0 {
		n := min(size, len(ids))
		out = append(out, ids[:n])
		ids = ids[n:]
	}
	return out
}

func inList(ids []int64) (string, []any) {
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i], args[i] = "?", id
	}
	return "(" + strings.Join(ph, ", ") + ")", args
}

// ---- çöp kutusu ----

// Delete öğeyi (ve içindekileri) sahibinin çöp kutusuna taşır.
func (s *Service) Delete(ctx context.Context, act Actor, id int64) error {
	if !act.canWrite() {
		return errReadOnly
	}
	unlock := s.lockOwner(s.ownerOf(ctx, act.User, &id))
	defer unlock()
	return s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		a, err := s.resolve(ctx, tx, pg, act.User, id)
		if err != nil {
			return err
		}
		if !a.canEdit(act) {
			return errNoEdit
		}
		if a.f.DeletedAt != nil {
			return errInTrash
		}
		now := s.now().Unix()
		if _, err := tx.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET trashed = TRUE, deleted_at = ? WHERE id = ?"), now, id); err != nil {
			return err
		}
		if !a.f.IsDir {
			return nil
		}
		nodes, err := subtree(ctx, tx, pg, id, "c.deleted_at IS NULL")
		if err != nil {
			return err
		}
		ids := make([]int64, len(nodes))
		for i, n := range nodes {
			ids[i] = n.f.ID
		}
		for _, part := range idChunks(ids, 500) {
			in, args := inList(part)
			if _, err := tx.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET deleted_at = ? WHERE id IN "+in), append([]any{now}, args...)...); err != nil {
				return err
			}
		}
		return nil
	})
}

// Restore çöp kutusundaki öğeyi geri yükler (sadece sahibi). Eski klasörü yoksa
// veya o da silinmişse köke; ad çakışırsa "ad (2)" olarak.
func (s *Service) Restore(ctx context.Context, act Actor, id int64) (File, error) {
	if !act.canWrite() {
		return File{}, errReadOnly
	}
	unlock := s.lockOwner(act.User)
	defer unlock()
	err := s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		f, err := getRow(ctx, tx, pg, id)
		if err != nil {
			return err
		}
		if f.Owner != act.User {
			return ErrNotFound
		}
		if !f.trashed {
			return uerr(409, "Öğe çöp kutusunda değil")
		}
		parent := f.ParentID
		if parent != nil {
			p, err := getRow(ctx, tx, pg, *parent)
			if err != nil || p.DeletedAt != nil {
				parent = nil
			}
		}
		name, err := freeName(ctx, tx, pg, f.Owner, parent, f.Name, f.IsDir, true, f.ID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET trashed = FALSE, deleted_at = NULL, parent_id = ?, name = ? WHERE id = ?"), nullI64(parent), name, id); err != nil {
			return err
		}
		if !f.IsDir {
			return nil
		}
		nodes, err := subtree(ctx, tx, pg, id, "c.trashed = FALSE")
		if err != nil {
			return err
		}
		ids := make([]int64, len(nodes))
		for i, n := range nodes {
			ids[i] = n.f.ID
		}
		for _, part := range idChunks(ids, 500) {
			in, args := inList(part)
			if _, err := tx.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET deleted_at = NULL WHERE id IN "+in), args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return File{}, err
	}
	return s.Get(ctx, act, id)
}

// DeletePermanent çöp kutusundaki öğeyi kalıcı siler (sadece sahibi). Boşalan alanı döner.
func (s *Service) DeletePermanent(ctx context.Context, act Actor, id int64) (int64, error) {
	if !act.canWrite() {
		return 0, errReadOnly
	}
	unlock := s.lockOwner(act.User)
	defer unlock()
	return s.purge(ctx, id, func(f File) error {
		if f.Owner != act.User {
			return ErrNotFound
		}
		if !f.trashed {
			return errNotInTrash
		}
		return nil
	})
}

// purge öğeyi ve altındakileri kalıcı siler, sonra blob'ları kaldırır.
func (s *Service) purge(ctx context.Context, id int64, check func(File) error) (int64, error) {
	var freed int64
	var blobs []string
	err := s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		freed, blobs = 0, blobs[:0]
		f, err := getRow(ctx, tx, pg, id)
		if err != nil {
			return err
		}
		if err := check(f); err != nil {
			return err
		}
		nodes, err := subtree(ctx, tx, pg, id, "")
		if err != nil {
			return err
		}
		all := append(nodes, node{f: f})
		for _, n := range all {
			if !n.f.IsDir {
				freed += n.f.Size
			}
			for _, b := range []string{n.f.blob, n.f.thumb} {
				if b != "" {
					blobs = append(blobs, b)
				}
			}
		}
		// en derin seviyeden başlayarak, seviye seviye sil: MySQL'de ON DELETE CASCADE
		// zinciri 15 seviyeyle sınırlı ve aynı ifadedeki satırların sırası belirsiz
		byLevel := map[int][]int64{0: {id}}
		maxLvl := 0
		for _, n := range nodes {
			byLevel[n.lvl] = append(byLevel[n.lvl], n.f.ID)
			maxLvl = max(maxLvl, n.lvl)
		}
		for lvl := maxLvl; lvl >= 0; lvl-- {
			for _, part := range idChunks(byLevel[lvl], 200) {
				in, args := inList(part)
				if _, err := tx.ExecContext(ctx, q(pg, "DELETE FROM kokpit_files WHERE id IN "+in), args...); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, b := range blobs {
		s.removeBlob(b)
	}
	return freed, nil
}

// EmptyTrash kullanıcının çöp kutusunu boşaltır.
func (s *Service) EmptyTrash(ctx context.Context, act Actor) (int64, error) {
	if !act.canWrite() {
		return 0, errReadOnly
	}
	var ids []int64
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		ids = ids[:0]
		rows, err := db.QueryContext(ctx, q(pg, "SELECT id FROM kokpit_files WHERE owner = ? AND trashed = TRUE"), act.User)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	var freed int64
	for _, id := range ids {
		n, err := s.DeletePermanent(ctx, act, id)
		if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, errNotInTrash) {
			return freed, err
		}
		freed += n
	}
	return freed, nil
}

// PurgeTrash çöp kutusunda before'dan önce silinmiş öğeleri kalıcı siler (arka plan işi).
func (s *Service) PurgeTrash(ctx context.Context, before int64) (int, int64, error) {
	count, freed := 0, int64(0)
	for {
		type item struct {
			id    int64
			owner string
		}
		var list []item
		err := s.run(ctx, func(db *sql.DB, pg bool) error {
			list = list[:0]
			rows, err := db.QueryContext(ctx, q(pg, "SELECT id, owner FROM kokpit_files WHERE trashed = TRUE AND deleted_at < ? ORDER BY id LIMIT 200"), before)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var it item
				if err := rows.Scan(&it.id, &it.owner); err != nil {
					return err
				}
				list = append(list, it)
			}
			return rows.Err()
		})
		if err != nil {
			return count, freed, err
		}
		if len(list) == 0 {
			return count, freed, nil
		}
		for _, it := range list {
			unlock := s.lockOwner(it.owner)
			n, err := s.purge(ctx, it.id, func(f File) error {
				if !f.trashed || f.DeletedAt == nil || *f.DeletedAt >= before {
					return ErrNotFound
				}
				return nil
			})
			unlock()
			if err != nil && !errors.Is(err, ErrNotFound) {
				return count, freed, err
			}
			if err == nil {
				count++
				freed += n
			}
		}
		if len(list) < 200 {
			return count, freed, nil
		}
	}
}

// ---- kopyalama ----

// Copy öğeyi (klasörse içindekilerle) hedef klasöre kopyalar. Blob'lar kopyalanır;
// hedefin sahibinin kotası denetlenir. Ad çakışırsa "ad (2)" olarak kopyalanır.
func (s *Service) Copy(ctx context.Context, act Actor, id int64, parent *int64) (File, error) {
	if !act.canWrite() {
		return File{}, errReadOnly
	}
	src, err := s.readAccess(ctx, act.User, id)
	if err != nil {
		return File{}, err
	}
	if src.f.DeletedAt != nil {
		return File{}, errInTrash
	}
	unlock := s.lockOwner(s.ownerOf(ctx, act.User, parent))
	defer unlock()
	var newID int64
	var created []string
	err = s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		owner, pa, err := s.parentTarget(ctx, tx, pg, act, parent)
		if err != nil {
			return err
		}
		f, err := getRow(ctx, tx, pg, id)
		if err != nil {
			return err
		}
		if f.DeletedAt != nil {
			return errInTrash
		}
		var nodes []node
		if f.IsDir {
			if pa != nil {
				for _, x := range pa.anc {
					if x == f.ID {
						return errInDescendant
					}
				}
			}
			nodes, err = subtree(ctx, tx, pg, f.ID, "c.deleted_at IS NULL")
			if err != nil {
				return err
			}
			if len(nodes)+1 > MaxCopyEntries {
				return uerr(413, "Kopyalanacak öğe sayısı çok fazla (en fazla 10.000)")
			}
			h := 0
			for _, n := range nodes {
				h = max(h, n.lvl)
			}
			depth := 0
			if pa != nil {
				depth = len(pa.anc)
			}
			if depth+1+h > MaxDepth {
				return errTooDeep
			}
		}
		total := int64(0)
		if !f.IsDir {
			total = f.Size
		}
		for _, n := range nodes {
			if !n.f.IsDir {
				total += n.f.Size
			}
		}
		if err := s.checkQuota(ctx, tx, pg, owner, total, true, ""); err != nil {
			return err
		}
		name, err := freeName(ctx, tx, pg, owner, parent, f.Name, f.IsDir, true, 0)
		if err != nil {
			return err
		}
		copyRow := func(src File, parent *int64, name string) (int64, error) {
			r := newRow{owner: owner, parent: parent, name: name, isDir: src.IsDir, size: src.Size, mime: src.Mime, sha: src.sha,
				kind: src.Kind, processed: src.processed, takenAt: src.TakenAt, width: src.Width, height: src.Height,
				duration: src.Duration, lat: src.lat, lon: src.lon}
			if src.blob != "" {
				b, err := s.copyBlob(src.blob)
				if err != nil {
					return 0, err
				}
				created = append(created, b)
				r.blob = b
			}
			if src.thumb != "" {
				if b, err := s.copyBlob(src.thumb); err == nil {
					created = append(created, b)
					r.thumb = b
				}
			}
			if r.thumb == "" && needsProcessing(r.kind) {
				r.processed = false
			}
			return s.insertRow(ctx, tx, pg, r)
		}
		newID, err = copyRow(f, parent, name)
		if err != nil {
			return err
		}
		mapping := map[int64]int64{f.ID: newID}
		for _, n := range nodes {
			np, ok := mapping[*n.f.ParentID]
			if !ok {
				continue
			}
			nid, err := copyRow(n.f, &np, n.f.Name)
			if err != nil {
				return err
			}
			mapping[n.f.ID] = nid
		}
		return nil
	})
	if err != nil {
		for _, b := range created {
			s.removeBlob(b)
		}
		return File{}, err
	}
	s.enqueueUnprocessed(ctx, newID)
	return s.Get(ctx, act, newID)
}

// ---- paylaşım ----

// SetShares öğenin paylaşımlarını verilen listeyle değiştirir (sadece sahibi).
// Yeni eklenen kullanıcıların adlarını döner (bildirim gönderilir). Kullanıcı adı boş
// girdiler (silinmiş kullanıcıların paylaşımları) atlanır, yani kaldırılır.
func (s *Service) SetShares(ctx context.Context, act Actor, id int64, in []ShareInput) ([]string, error) {
	if !act.canWrite() {
		return nil, errReadOnly
	}
	if len(in) > MaxShares {
		return nil, uerr(400, "En fazla 50 kişiyle paylaşılabilir")
	}
	want := map[string]bool{}
	var order []string
	for _, sh := range in {
		name := strings.TrimSpace(sh.Username)
		if name == "" {
			continue
		}
		u, ok := userref.ID(s.Names, name)
		if ok && u == act.User {
			return nil, uerr(400, "Kendinle paylaşamazsın")
		}
		if !ok || s.ShareTarget == nil || !s.ShareTarget(u) {
			return nil, uerr(400, "Bu kullanıcıyla paylaşılamaz: "+workspace.CleanText(name, 64, false))
		}
		if _, dup := want[u]; !dup {
			order = append(order, u)
		}
		want[u] = want[u] || sh.CanEdit
	}
	var added []string
	var f File
	err := s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		added = added[:0]
		a, err := s.resolve(ctx, tx, pg, act.User, id)
		if err != nil {
			return err
		}
		if !a.owner {
			return errOwnerOnly
		}
		if a.f.DeletedAt != nil {
			return errInTrash
		}
		f = a.f
		old, err := s.shares(ctx, tx, pg, id)
		if err != nil {
			return err
		}
		had := map[string]bool{}
		for _, o := range old {
			had[o.id] = true
		}
		if _, err := tx.ExecContext(ctx, q(pg, "DELETE FROM kokpit_file_shares WHERE file_id = ?"), id); err != nil {
			return err
		}
		now := s.now().Unix()
		for _, u := range order {
			if _, err := tx.ExecContext(ctx, q(pg, "INSERT INTO kokpit_file_shares (file_id, username, can_edit, created_at) VALUES (?, ?, ?, ?)"), id, u, want[u], now); err != nil {
				return err
			}
			if !had[u] {
				added = append(added, u)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.ws != nil {
		what, link := "bir dosya", "/dosyalarim?dosya="+strconv.FormatInt(id, 10)
		if f.IsDir {
			what, link = "bir klasör", "/dosyalarim?klasor="+strconv.FormatInt(id, 10)
		}
		for _, u := range added {
			s.ws.Notify(context.WithoutCancel(ctx), u, "file_shared", s.displayName(act.User)+" seninle "+what+" paylaştı", f.Name, link)
		}
	}
	return userref.Usernames(s.Names, added), nil
}
