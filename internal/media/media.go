// Package media Medya uygulamasının verisini yönetir: Dosyalarım'daki video ve
// ses dosyalarının kütüphanesi, kaldığın yerden devam (oynatma konumu) ve
// çalma listeleri. Oynatma Dosyalarım'ın içerik ucuyla (Range) yapılır.
//
// İzinler: view → kütüphane, devam listesi, kendi oynatma konumu ve kendi çalma
// listelerini okuma; edit/manage → çalma listesi oluşturma, değiştirme, silme.
// Çalma listeleri sadece sahibine görünür; içindeki öğeler her okumada
// kullanıcının hâlâ okuyabildikleriyle sınırlanır.
package media

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/gallery"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Sınırlar.
const (
	MaxPlaylistName  = 100
	MaxPlaylists     = 500
	MaxPlaylistItems = 1000
	libraryLimit     = 5000
	continueLimit    = 20
	maxSeconds       = 1e7
	// Kaldığın yerden devam: baştan 5 sn sonra ve sona 10 sn kalana kadar.
	continueHead = 5
	continueTail = 10
)

// Actor isteği yapan kullanıcı ve Medya'daki seviyesi.
type Actor struct {
	User  string
	Level roles.Level
}

func (a Actor) canWrite() bool { return a.Level.AtLeast(roles.Edit) }

// Service Medya işlemleri.
type Service struct {
	ws  *workspace.Manager
	now func() time.Time

	// Names kullanıcı kimliklerini (Actor.User, owner/username sütunları) API'deki
	// kullanıcı adlarına çevirir (nil: kimlik = ad).
	Names userref.Dir
	// CanRead Dosyalarım'ın erişim denetimi (okuma kancaları dahil). nil ise
	// aynı kurallar burada SQL ile uygulanır.
	CanRead func(ctx context.Context, user string, fileID int64) error
}

// New servis oluşturur. ws nil olabilir (her işlem ErrNotReady döner).
func New(ws *workspace.Manager) *Service { return &Service{ws: ws, now: time.Now} }

func uerr(code int, msg string) error { return &workspace.Error{Code: code, Msg: msg} }

var (
	errFileNotFound     = uerr(http.StatusNotFound, "Dosya bulunamadı")
	errPlaylistNotFound = uerr(http.StatusNotFound, "Çalma listesi bulunamadı")
	errReadOnly         = uerr(http.StatusForbidden, "Medya'da sadece görüntüleme yetkin var")
	errBadName          = uerr(http.StatusBadRequest, "Çalma listesi adı 1–100 karakter olmalı")
	errNotMedia         = uerr(http.StatusBadRequest, "Sadece video ve ses dosyaları eklenebilir")
)

func (s *Service) run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	if s.ws == nil {
		return workspace.ErrNotReady
	}
	return s.ws.Run(ctx, fn)
}

func rb(q string, pg bool) string { return workspace.Rebind(q, pg) }

// Progress oynatma konumu.
type Progress struct {
	Position  float64 `json:"position"`
	Duration  float64 `json:"duration"`
	UpdatedAt int64   `json:"updatedAt"`
}

// Item kütüphane öğesi.
type Item struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Size      int64     `json:"size"`
	Duration  *float64  `json:"duration,omitempty"`
	Width     *int      `json:"width,omitempty"`
	Height    *int      `json:"height,omitempty"`
	HasThumb  bool      `json:"hasThumb"`
	Owner     string    `json:"owner"`
	OwnerName string    `json:"ownerName"`
	Progress  *Progress `json:"progress,omitempty"`
}

// Playlist çalma listesi.
type Playlist struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Count     int    `json:"count"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// PlaylistDetail liste ve öğeleri (sırasıyla).
type PlaylistDetail struct {
	Playlist Playlist `json:"playlist"`
	Items    []Item   `json:"items"`
}

// itemCols Item sütunları (f dosya, p oynatma konumu LEFT JOIN).
const itemCols = `f.id, f.name, f.kind, f.size, f.duration, f.width, f.height, f.thumb IS NOT NULL, f.owner,
	p.position, p.duration, p.updated_at`

const progressJoin = ` LEFT JOIN kokpit_media_progress p ON p.file_id = f.id AND p.username = ?`

const mediaKinds = "f.kind IN ('video', 'audio')"

func (s *Service) scan(rows *sql.Rows) ([]Item, error) {
	defer rows.Close()
	out := []Item{}
	type ref struct{ user, name string }
	names := map[string]ref{}
	for rows.Next() {
		var it Item
		var dur, pPos, pDur sql.NullFloat64
		var w, h, pAt sql.NullInt64
		if err := rows.Scan(&it.ID, &it.Name, &it.Kind, &it.Size, &dur, &w, &h, &it.HasThumb, &it.Owner, &pPos, &pDur, &pAt); err != nil {
			return nil, err
		}
		if dur.Valid {
			v := dur.Float64
			it.Duration = &v
		}
		if w.Valid && h.Valid && it.Kind == "video" {
			wi, hi := int(w.Int64), int(h.Int64)
			it.Width, it.Height = &wi, &hi
		}
		if pPos.Valid {
			it.Progress = &Progress{Position: pPos.Float64, Duration: pDur.Float64, UpdatedAt: pAt.Int64}
		}
		n, ok := names[it.Owner]
		if !ok {
			n.user, n.name = userref.Ref(s.Names, it.Owner)
			names[it.Owner] = n
		}
		it.Owner, it.OwnerName = n.user, n.name
		out = append(out, it)
	}
	return out, rows.Err()
}

// likePattern LIKE için kaçışlı desen (kaçış karakteri !).
func likePattern(q string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + strings.ToLower(r.Replace(q)) + "%"
}

// Library okunabilir video ve ses dosyaları (ada göre). kind boşsa ikisi birden.
func (s *Service) Library(ctx context.Context, a Actor, kind, q, source string) ([]Item, error) {
	cte, cteArgs, cond, condArgs := gallery.Scope(a.User, source, false)
	query := cte + "SELECT " + itemCols + " FROM kokpit_files f" + progressJoin + " WHERE " + cond + " AND f.is_dir = FALSE AND "
	args := append(append(append([]any{}, cteArgs...), a.User), condArgs...)
	switch kind {
	case "video", "audio":
		query += "f.kind = ?"
		args = append(args, kind)
	default:
		query += mediaKinds
	}
	if q = workspace.CleanText(q, 100, false); q != "" {
		query += " AND LOWER(f.name) LIKE ? ESCAPE '!'"
		args = append(args, likePattern(q))
	}
	query += " ORDER BY LOWER(f.name), f.id LIMIT ?"
	args = append(args, libraryLimit)
	var out []Item
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		rows, err := db.QueryContext(ctx, rb(query, pg), args...)
		if err != nil {
			return err
		}
		out, err = s.scan(rows)
		return err
	})
	return out, err
}

// Continue yarıda bırakılanlar (son oynatılan önce).
func (s *Service) Continue(ctx context.Context, a Actor) ([]Item, error) {
	cte, cteArgs, cond, condArgs := gallery.Scope(a.User, gallery.SourceAll, true)
	query := cte + "SELECT " + itemCols + ` FROM kokpit_media_progress p JOIN kokpit_files f ON f.id = p.file_id
		WHERE p.username = ? AND ` + cond + ` AND ` + mediaKinds + ` AND p.position > ?
		AND p.position < (CASE WHEN p.duration > 0 THEN p.duration ELSE COALESCE(f.duration, 0) END) - ?
		ORDER BY p.updated_at DESC, f.id DESC LIMIT ?`
	args := append(append(append([]any{}, cteArgs...), a.User), condArgs...)
	args = append(args, continueHead, continueTail, continueLimit)
	var out []Item
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		rows, err := db.QueryContext(ctx, rb(query, pg), args...)
		if err != nil {
			return err
		}
		out, err = s.scan(rows)
		return err
	})
	return out, err
}

// canRead dosya okunabilir mi? (Dosyalarım'ın denetimi veya aynı kurallarla SQL)
func (s *Service) canRead(ctx context.Context, db *sql.DB, pg bool, user string, id int64) error {
	if s.CanRead != nil {
		if err := s.CanRead(ctx, user, id); err != nil {
			var we *workspace.Error
			if errors.As(err, &we) && we.Code != http.StatusNotFound {
				return err
			}
			return errFileNotFound
		}
		return nil
	}
	cte, cteArgs, cond, condArgs := gallery.Scope(user, gallery.SourceAll, true)
	var n int
	err := db.QueryRowContext(ctx, rb(cte+"SELECT COUNT(*) FROM kokpit_files f WHERE f.id = ? AND "+cond, pg),
		append(append(append([]any{}, cteArgs...), id), condArgs...)...).Scan(&n)
	if err != nil {
		return err
	}
	if n == 0 {
		return errFileNotFound
	}
	return nil
}

func validSeconds(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= maxSeconds
}

// SetProgress oynatma konumunu kaydeder (sadece okunabilen video/ses dosyaları).
func (s *Service) SetProgress(ctx context.Context, a Actor, fileID int64, position, duration float64) error {
	if fileID <= 0 {
		return errFileNotFound
	}
	if !validSeconds(position) || !validSeconds(duration) {
		return uerr(400, "Geçersiz oynatma konumu")
	}
	if duration > 0 && position > duration {
		position = duration
	}
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		if err := s.canRead(ctx, db, pg, a.User, fileID); err != nil {
			return err
		}
		var kind string
		err := db.QueryRowContext(ctx, rb("SELECT kind FROM kokpit_files WHERE id = ? AND deleted_at IS NULL AND is_dir = FALSE", pg), fileID).Scan(&kind)
		if err == sql.ErrNoRows {
			return errFileNotFound
		}
		if err != nil {
			return err
		}
		if kind != "video" && kind != "audio" {
			return errNotMedia
		}
		q := `INSERT INTO kokpit_media_progress (username, file_id, position, duration, updated_at) VALUES (?, ?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE position = VALUES(position), duration = VALUES(duration), updated_at = VALUES(updated_at)`
		if pg {
			q = `INSERT INTO kokpit_media_progress (username, file_id, position, duration, updated_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (username, file_id) DO UPDATE SET position = EXCLUDED.position, duration = EXCLUDED.duration, updated_at = EXCLUDED.updated_at`
		}
		_, err = db.ExecContext(ctx, rb(q, pg), a.User, fileID, position, duration, s.now().Unix())
		return err
	})
}

// ---- çalma listeleri ----

const playlistCols = `pl.id, pl.name, pl.created_at, pl.updated_at,
	(SELECT COUNT(*) FROM kokpit_playlist_items pi JOIN kokpit_files f ON f.id = pi.file_id WHERE pi.playlist_id = pl.id AND f.deleted_at IS NULL)`

func scanPlaylist(sc interface{ Scan(...any) error }) (Playlist, error) {
	var p Playlist
	err := sc.Scan(&p.ID, &p.Name, &p.CreatedAt, &p.UpdatedAt, &p.Count)
	return p, err
}

// Playlists kullanıcının çalma listeleri (son değişen önce).
func (s *Service) Playlists(ctx context.Context, a Actor) ([]Playlist, error) {
	out := []Playlist{}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		out = out[:0]
		rows, err := db.QueryContext(ctx, rb("SELECT "+playlistCols+" FROM kokpit_playlists pl WHERE pl.owner = ? ORDER BY pl.updated_at DESC, pl.id DESC", pg), a.User)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			p, err := scanPlaylist(rows)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getPlaylist(ctx context.Context, db querier, pg bool, user string, id int64) (Playlist, error) {
	p, err := scanPlaylist(db.QueryRowContext(ctx, rb("SELECT "+playlistCols+" FROM kokpit_playlists pl WHERE pl.id = ? AND pl.owner = ?", pg), id, user))
	if err == sql.ErrNoRows {
		return p, errPlaylistNotFound
	}
	return p, err
}

func cleanName(n string) (string, error) {
	n = workspace.CleanText(n, MaxPlaylistName, false)
	if n == "" {
		return "", errBadName
	}
	return n, nil
}

// CreatePlaylist yeni çalma listesi.
func (s *Service) CreatePlaylist(ctx context.Context, a Actor, name string) (Playlist, error) {
	var p Playlist
	if !a.canWrite() {
		return p, errReadOnly
	}
	name, err := cleanName(name)
	if err != nil {
		return p, err
	}
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		var n int
		if err := db.QueryRowContext(ctx, rb("SELECT COUNT(*) FROM kokpit_playlists WHERE owner = ?", pg), a.User).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPlaylists {
			return uerr(400, "En fazla 500 çalma listesi oluşturulabilir")
		}
		now := s.now().Unix()
		var id int64
		q := "INSERT INTO kokpit_playlists (owner, name, created_at, updated_at) VALUES (?, ?, ?, ?)"
		if pg {
			if err := db.QueryRowContext(ctx, rb(q+" RETURNING id", pg), a.User, name, now, now).Scan(&id); err != nil {
				return err
			}
		} else {
			r, err := db.ExecContext(ctx, q, a.User, name, now, now)
			if err != nil {
				return err
			}
			if id, err = r.LastInsertId(); err != nil {
				return err
			}
		}
		p, err = getPlaylist(ctx, db, pg, a.User, id)
		return err
	})
	return p, err
}

// RenamePlaylist adı değiştirir.
func (s *Service) RenamePlaylist(ctx context.Context, a Actor, id int64, name string) (Playlist, error) {
	var p Playlist
	if !a.canWrite() {
		return p, errReadOnly
	}
	name, err := cleanName(name)
	if err != nil {
		return p, err
	}
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		r, err := db.ExecContext(ctx, rb("UPDATE kokpit_playlists SET name = ?, updated_at = ? WHERE id = ? AND owner = ?", pg), name, s.now().Unix(), id, a.User)
		if err != nil {
			return err
		}
		if k, _ := r.RowsAffected(); k == 0 {
			if _, err := getPlaylist(ctx, db, pg, a.User, id); err != nil {
				return err
			}
		}
		p, err = getPlaylist(ctx, db, pg, a.User, id)
		return err
	})
	return p, err
}

// DeletePlaylist listeyi siler (dosyalara dokunmaz).
func (s *Service) DeletePlaylist(ctx context.Context, a Actor, id int64) error {
	if !a.canWrite() {
		return errReadOnly
	}
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		r, err := db.ExecContext(ctx, rb("DELETE FROM kokpit_playlists WHERE id = ? AND owner = ?", pg), id, a.User)
		if err != nil {
			return err
		}
		if k, _ := r.RowsAffected(); k == 0 {
			return errPlaylistNotFound
		}
		return nil
	})
}

// PlaylistDetail liste ve kullanıcının hâlâ okuyabildiği öğeleri (sırasıyla).
func (s *Service) PlaylistDetail(ctx context.Context, a Actor, id int64) (PlaylistDetail, error) {
	var d PlaylistDetail
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		p, err := getPlaylist(ctx, db, pg, a.User, id)
		if err != nil {
			return err
		}
		cte, cteArgs, cond, condArgs := gallery.Scope(a.User, gallery.SourceAll, true)
		query := cte + "SELECT " + itemCols + ` FROM kokpit_playlist_items pi JOIN kokpit_files f ON f.id = pi.file_id` + progressJoin +
			` WHERE pi.playlist_id = ? AND ` + cond + ` AND ` + mediaKinds + ` ORDER BY pi.position, f.id`
		args := append(append(append([]any{}, cteArgs...), a.User, id), condArgs...)
		rows, err := db.QueryContext(ctx, rb(query, pg), args...)
		if err != nil {
			return err
		}
		items, err := s.scan(rows)
		if err != nil {
			return err
		}
		p.Count = len(items)
		d = PlaylistDetail{Playlist: p, Items: items}
		return nil
	})
	return d, err
}

// SetPlaylistItems listenin öğelerini verilen sırayla değiştirir (sadece okunabilen
// video/ses dosyaları; tekrarlar atlanır).
func (s *Service) SetPlaylistItems(ctx context.Context, a Actor, id int64, fileIDs []int64) (PlaylistDetail, error) {
	if !a.canWrite() {
		return PlaylistDetail{}, errReadOnly
	}
	seen := map[int64]bool{}
	var ids []int64
	for _, x := range fileIDs {
		if x > 0 && !seen[x] {
			seen[x] = true
			ids = append(ids, x)
		}
	}
	if len(ids) > MaxPlaylistItems {
		return PlaylistDetail{}, uerr(400, "Bir çalma listesinde en fazla 1000 öğe olabilir")
	}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		if _, err := getPlaylist(ctx, db, pg, a.User, id); err != nil {
			return err
		}
		if len(ids) > 0 {
			// önce okuma izni: okunamayan ve olmayan dosyalar aynı hatayı alır (başkasının
			// dosyasının varlığı veya türü sızmasın); tür denetimi sadece okunabilenler için
			for _, x := range ids {
				if err := s.canRead(ctx, db, pg, a.User, x); err != nil {
					return err
				}
			}
			args := []any{}
			for _, x := range ids {
				args = append(args, x)
			}
			var n int
			if err := db.QueryRowContext(ctx, rb("SELECT COUNT(*) FROM kokpit_files f WHERE f.deleted_at IS NULL AND f.is_dir = FALSE AND "+mediaKinds+
				" AND f.id IN ("+strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")+")", pg), args...).Scan(&n); err != nil {
				return err
			}
			if n != len(ids) {
				return errNotMedia
			}
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, rb("DELETE FROM kokpit_playlist_items WHERE playlist_id = ?", pg), id); err != nil {
			return err
		}
		ins := rb("INSERT INTO kokpit_playlist_items (playlist_id, file_id, position) VALUES (?, ?, ?)", pg)
		for i, x := range ids {
			if _, err := tx.ExecContext(ctx, ins, id, x, i); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, rb("UPDATE kokpit_playlists SET updated_at = ? WHERE id = ? AND owner = ?", pg), s.now().Unix(), id, a.User); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		return PlaylistDetail{}, err
	}
	return s.PlaylistDetail(ctx, a, id)
}
