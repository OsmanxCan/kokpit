// Package gallery Galeri uygulamasının verisini yönetir: Dosyalarım'daki
// fotoğraf ve videoların zaman çizelgesi, albümler ve albüm paylaşımları.
//
// İzinler (her sorguda SQL ile):
//   - view: kendi ve kendisiyle paylaşılan fotoğrafları, kendi ve kendisiyle
//     paylaşılan albümleri görür.
//   - edit / manage: albüm oluşturur, değiştirir, siler, paylaşır. Albüme sadece
//     albüm sahibinin kendi dosyaları eklenir.
//   - Albüm paylaşımı yalnızca o albümdeki öğelere okuma izni verir (Dosyalarım'ın
//     okuma kancasıyla: içerik ve küçük resim).
//   - Konum (GPS) sadece sahibine ve sahibinin "konumu göster" ayarı açıksa döner;
//     albümü paylaşılan kişilere asla.
package gallery

import (
	"context"
	"database/sql"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Sınırlar.
const (
	MaxAlbumName   = 100
	MaxAlbums      = 1000
	MaxAddItems    = 1000
	MaxShares      = 50
	DefaultLimit   = 200
	MaxLimit       = 500
	maxTieRows     = 5000 // aynı zamanlı öğeler sayfaya eklenirken üst sınır
	maxAlbumItems  = 10000
	albumKindsCond = "f.kind IN ('image', 'video')"
)

// Actor isteği yapan kullanıcı ve Galeri'deki seviyesi.
type Actor struct {
	User  string
	Level roles.Level
}

func (a Actor) canWrite() bool { return a.Level.AtLeast(roles.Edit) }

// Service Galeri işlemleri.
type Service struct {
	ws  *workspace.Manager
	now func() time.Time

	// Names veritabanındaki kullanıcı kimliklerini API'deki kullanıcı adlarına (ve
	// tersine) çevirir (nil: kimlik = ad). Actor.User ve owner/username sütunları kimliktir.
	Names userref.Dir
	// ShareTarget kimliği verilen kullanıcıyla albüm paylaşılabilir mi? (aktif ve gallery ≥ view)
	ShareTarget func(userID string) bool
	// ShowLocation kullanıcının (kimlik) "konumu göster" ayarı (nil = kapalı).
	ShowLocation func(userID string) bool
}

// New servis oluşturur. ws nil olabilir (her işlem ErrNotReady döner).
func New(ws *workspace.Manager) *Service {
	return &Service{ws: ws, now: time.Now}
}

func uerr(code int, msg string) error { return &workspace.Error{Code: code, Msg: msg} }

var (
	errAlbumNotFound = uerr(http.StatusNotFound, "Albüm bulunamadı")
	errReadOnly      = uerr(http.StatusForbidden, "Galeri'de sadece görüntüleme yetkin var")
	errOwnerOnly     = uerr(http.StatusForbidden, "Bu işlemi sadece albümün sahibi yapabilir")
	errBadName       = uerr(http.StatusBadRequest, "Albüm adı 1–100 karakter olmalı")
	errNotOwnFiles   = uerr(http.StatusBadRequest, "Albüme sadece kendi fotoğraf ve videoların eklenebilir")
	errItemNotFound  = uerr(http.StatusNotFound, "Öğe bu albümde değil")
)

func (s *Service) run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	if s.ws == nil {
		return workspace.ErrNotReady
	}
	return s.ws.Run(ctx, fn)
}

func (s *Service) tx(ctx context.Context, fn func(tx *sql.Tx, pg bool) error) error {
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := fn(tx, pg); err != nil {
			tx.Rollback()
			return err
		}
		return tx.Commit()
	})
}

func rb(q string, pg bool) string { return workspace.Rebind(q, pg) }

func (s *Service) displayName(id string) string { return userref.DisplayName(s.Names, id) }

func (s *Service) showLocation(u string) bool { return s.ShowLocation != nil && s.ShowLocation(u) }

// ---- veri tipleri ----

// Location GPS konumu.
type Location struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Item zaman çizelgesi / albüm öğesi.
type Item struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	TakenAt   int64     `json:"takenAt"` // taken_at, yoksa created_at
	Width     *int      `json:"width"`
	Height    *int      `json:"height"`
	Duration  *float64  `json:"duration,omitempty"`
	Size      int64     `json:"size"`
	Kind      string    `json:"kind"`
	HasThumb  bool      `json:"hasThumb"`
	Owner     string    `json:"owner"`
	OwnerName string    `json:"ownerName"`
	Location  *Location `json:"location,omitempty"`
}

// Page zaman çizelgesi sayfası. Next, sonraki sayfa için before değeridir.
type Page struct {
	Items []Item `json:"items"`
	Next  *int64 `json:"next,omitempty"`
}

// Share albüm paylaşımı.
type Share struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

// Album albüm özeti.
type Album struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Owner      string  `json:"owner"`
	OwnerName  string  `json:"ownerName"`
	Count      int     `json:"count"`
	CoverID    *int64  `json:"coverId"`
	Shared     bool    `json:"shared"` // benimle paylaşılan
	SharedWith int     `json:"sharedWith"`
	CreatedAt  int64   `json:"createdAt"`
	UpdatedAt  int64   `json:"updatedAt"`
	Shares     []Share `json:"shares,omitempty"` // sadece sahibine

	ownerID string // veritabanındaki sahip kimliği
}

// AlbumDetail albüm ve öğeleri.
type AlbumDetail struct {
	Album Album  `json:"album"`
	Items []Item `json:"items"`
}

// itemCols Item sütunları (f takma adı). eff: zaman çizelgesindeki zaman.
const itemCols = `f.id, f.name, COALESCE(f.taken_at, f.created_at) AS eff, f.width, f.height, f.duration, f.size, f.kind,
	f.thumb IS NOT NULL, f.owner, f.gps_lat, f.gps_lon`

func (s *Service) scanItems(rows *sql.Rows, viewer string) ([]Item, error) {
	defer rows.Close()
	out := []Item{}
	showLoc := s.showLocation(viewer)
	type ref struct{ user, name string }
	names := map[string]ref{}
	for rows.Next() {
		var it Item
		var w, h sql.NullInt64
		var d, lat, lon sql.NullFloat64
		if err := rows.Scan(&it.ID, &it.Name, &it.TakenAt, &w, &h, &d, &it.Size, &it.Kind, &it.HasThumb, &it.Owner, &lat, &lon); err != nil {
			return nil, err
		}
		if w.Valid && h.Valid {
			wi, hi := int(w.Int64), int(h.Int64)
			it.Width, it.Height = &wi, &hi
		}
		if d.Valid {
			v := d.Float64
			it.Duration = &v
		}
		// gizlilik: konum sadece sahibine ve ayarı açıksa
		if it.Owner == viewer && showLoc && lat.Valid && lon.Valid {
			it.Location = &Location{Lat: lat.Float64, Lon: lon.Float64}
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

// ---- zaman çizelgesi ----

// Timeline okunabilir fotoğraf ve videolar, yeniden eskiye. before > 0 ise o
// zamandan öncekiler. Aynı zamana sahip öğeler sayfa sınırında bölünmez (sayfa
// limit'i biraz aşabilir), böylece Next tek bir sayı olarak güvenle kullanılır.
func (s *Service) Timeline(ctx context.Context, a Actor, before int64, limit int, source string) (Page, error) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	page := Page{Items: []Item{}}
	cte, cteArgs, cond, condArgs := Scope(a.User, source, false)
	base := cte + "SELECT " + itemCols + " FROM kokpit_files f WHERE " + cond + " AND f.is_dir = FALSE AND " + albumKindsCond
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		args := append(append([]any{}, cteArgs...), condArgs...)
		q := base
		if before > 0 {
			q += " AND COALESCE(f.taken_at, f.created_at) < ?"
			args = append(args, before)
		}
		q += " ORDER BY eff DESC, f.id DESC LIMIT ?"
		rows, err := db.QueryContext(ctx, rb(q, pg), append(args, limit+1)...)
		if err != nil {
			return err
		}
		items, err := s.scanItems(rows, a.User)
		if err != nil {
			return err
		}
		if len(items) <= limit {
			page.Items = items
			return nil
		}
		items = items[:limit]
		last := items[limit-1]
		// sınırdaki zamanla aynı olup henüz alınmamış öğeler
		targs := append(append([]any{}, cteArgs...), condArgs...)
		targs = append(targs, last.TakenAt, last.ID, maxTieRows)
		rows, err = db.QueryContext(ctx, rb(base+" AND COALESCE(f.taken_at, f.created_at) = ? AND f.id < ? ORDER BY f.id DESC LIMIT ?", pg), targs...)
		if err != nil {
			return err
		}
		ties, err := s.scanItems(rows, a.User)
		if err != nil {
			return err
		}
		page.Items = append(items, ties...)
		next := last.TakenAt
		page.Next = &next
		return nil
	})
	return page, err
}

// ---- albümler ----

const albumCols = `a.id, a.name, a.owner, a.created_at, a.updated_at,
	(SELECT COUNT(*) FROM kokpit_album_items ai JOIN kokpit_files f ON f.id = ai.file_id
		WHERE ai.album_id = a.id AND f.deleted_at IS NULL AND f.owner = a.owner),
	(SELECT COUNT(*) FROM kokpit_album_shares sx WHERE sx.album_id = a.id),
	(SELECT ai.file_id FROM kokpit_album_items ai JOIN kokpit_files f ON f.id = ai.file_id
		WHERE ai.album_id = a.id AND ai.file_id = a.cover_file_id AND f.deleted_at IS NULL AND f.owner = a.owner),
	(SELECT ai.file_id FROM kokpit_album_items ai JOIN kokpit_files f ON f.id = ai.file_id
		WHERE ai.album_id = a.id AND f.deleted_at IS NULL AND f.owner = a.owner ORDER BY ai.added_at DESC, ai.file_id DESC LIMIT 1)`

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Service) scanAlbum(sc interface{ Scan(...any) error }, viewer string) (Album, error) {
	var al Album
	var cover, latest sql.NullInt64
	if err := sc.Scan(&al.ID, &al.Name, &al.Owner, &al.CreatedAt, &al.UpdatedAt, &al.Count, &al.SharedWith, &cover, &latest); err != nil {
		return al, err
	}
	switch {
	case cover.Valid:
		al.CoverID = &cover.Int64
	case latest.Valid:
		al.CoverID = &latest.Int64
	}
	al.ownerID = al.Owner
	al.Shared = al.Owner != viewer
	al.Owner, al.OwnerName = userref.Ref(s.Names, al.ownerID)
	if al.Shared {
		al.SharedWith = 0
	}
	return al, nil
}

// albumShares sahibin albümlerinin paylaşımları.
func (s *Service) albumShares(ctx context.Context, db querier, pg bool, owner string, ids []int64) (map[int64][]Share, error) {
	out := map[int64][]Share{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, rb(`SELECT sx.album_id, sx.username FROM kokpit_album_shares sx JOIN kokpit_albums a ON a.id = sx.album_id
		WHERE a.owner = ? ORDER BY sx.username`, pg), owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for rows.Next() {
		var id int64
		var u string
		if err := rows.Scan(&id, &u); err != nil {
			return nil, err
		}
		if want[id] {
			name, dn := userref.Ref(s.Names, u)
			out[id] = append(out[id], Share{Username: name, DisplayName: dn})
		}
	}
	for id := range out {
		sort.SliceStable(out[id], func(i, j int) bool { return out[id][i].Username < out[id][j].Username })
	}
	return out, rows.Err()
}

// Albums kendi albümleri ve kendisiyle paylaşılanlar (son değişen önce).
func (s *Service) Albums(ctx context.Context, a Actor) ([]Album, error) {
	out := []Album{}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		out = out[:0]
		rows, err := db.QueryContext(ctx, rb("SELECT "+albumCols+` FROM kokpit_albums a
			WHERE a.owner = ? OR a.id IN (SELECT album_id FROM kokpit_album_shares WHERE username = ?)
			ORDER BY a.updated_at DESC, a.id DESC LIMIT ?`, pg), a.User, a.User, 2*MaxAlbums)
		if err != nil {
			return err
		}
		var own []int64
		for rows.Next() {
			al, err := s.scanAlbum(rows, a.User)
			if err != nil {
				rows.Close()
				return err
			}
			if !al.Shared {
				own = append(own, al.ID)
			}
			out = append(out, al)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		sh, err := s.albumShares(ctx, db, pg, a.User, own)
		if err != nil {
			return err
		}
		for i := range out {
			if !out[i].Shared {
				out[i].Shares = nonNil(sh[out[i].ID])
			}
		}
		return nil
	})
	return out, err
}

func nonNil(s []Share) []Share {
	if s == nil {
		return []Share{}
	}
	return s
}

// getAlbum albümü okur; kullanıcı sahibi değilse ve albüm onunla paylaşılmamışsa 404.
func (s *Service) getAlbum(ctx context.Context, db querier, pg bool, viewer string, id int64) (Album, error) {
	if id <= 0 {
		return Album{}, errAlbumNotFound
	}
	al, err := s.scanAlbum(db.QueryRowContext(ctx, rb("SELECT "+albumCols+` FROM kokpit_albums a
		WHERE a.id = ? AND (a.owner = ? OR EXISTS (SELECT 1 FROM kokpit_album_shares sx WHERE sx.album_id = a.id AND sx.username = ?))`, pg),
		id, viewer, viewer), viewer)
	if err == sql.ErrNoRows {
		return al, errAlbumNotFound
	}
	if err != nil {
		return al, err
	}
	if !al.Shared {
		sh, err := s.albumShares(ctx, db, pg, viewer, []int64{id})
		if err != nil {
			return al, err
		}
		al.Shares = nonNil(sh[id])
	}
	return al, nil
}

// ownAlbum sahibin albümünü kilitlemeden doğrular (değiştiren işlemler için).
func (s *Service) ownAlbum(ctx context.Context, db querier, pg bool, a Actor, id int64) error {
	if !a.canWrite() {
		return errReadOnly
	}
	var owner string
	err := db.QueryRowContext(ctx, rb("SELECT owner FROM kokpit_albums WHERE id = ? AND (owner = ? OR id IN (SELECT album_id FROM kokpit_album_shares WHERE username = ?))", pg), id, a.User, a.User).Scan(&owner)
	if err == sql.ErrNoRows {
		return errAlbumNotFound
	}
	if err != nil {
		return err
	}
	if owner != a.User {
		return errOwnerOnly
	}
	return nil
}

func cleanName(name string) (string, error) {
	name = workspace.CleanText(name, MaxAlbumName, false)
	if name == "" {
		return "", errBadName
	}
	return name, nil
}

func insertID(ctx context.Context, db querier, pg bool, q string, args ...any) (int64, error) {
	if pg {
		var id int64
		err := db.QueryRowContext(ctx, rb(q+" RETURNING id", pg), args...).Scan(&id)
		return id, err
	}
	res, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateAlbum yeni albüm.
func (s *Service) CreateAlbum(ctx context.Context, a Actor, name string) (Album, error) {
	var al Album
	if !a.canWrite() {
		return al, errReadOnly
	}
	name, err := cleanName(name)
	if err != nil {
		return al, err
	}
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		var n int
		if err := db.QueryRowContext(ctx, rb("SELECT COUNT(*) FROM kokpit_albums WHERE owner = ?", pg), a.User).Scan(&n); err != nil {
			return err
		}
		if n >= MaxAlbums {
			return uerr(400, "En fazla 1000 albüm oluşturulabilir")
		}
		now := s.now().Unix()
		id, err := insertID(ctx, db, pg, "INSERT INTO kokpit_albums (owner, name, cover_file_id, created_at, updated_at) VALUES (?, ?, NULL, ?, ?)", a.User, name, now, now)
		if err != nil {
			return err
		}
		al, err = s.getAlbum(ctx, db, pg, a.User, id)
		return err
	})
	return al, err
}

// AlbumUpdate PUT gövdesi. SetCover true ise CoverID uygulanır (nil = kapak seçimini kaldır).
type AlbumUpdate struct {
	Name     *string
	SetCover bool
	CoverID  *int64
}

// UpdateAlbum ad ve/veya kapak değiştirir (sadece sahip).
func (s *Service) UpdateAlbum(ctx context.Context, a Actor, id int64, u AlbumUpdate) (Album, error) {
	var al Album
	var name string
	if u.Name != nil {
		var err error
		if name, err = cleanName(*u.Name); err != nil {
			return al, err
		}
	}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		if err := s.ownAlbum(ctx, db, pg, a, id); err != nil {
			return err
		}
		sets := []string{"updated_at = ?"}
		args := []any{s.now().Unix()}
		if u.Name != nil {
			sets = append(sets, "name = ?")
			args = append(args, name)
		}
		if u.SetCover {
			if u.CoverID != nil && *u.CoverID > 0 {
				var ok int
				err := db.QueryRowContext(ctx, rb(`SELECT COUNT(*) FROM kokpit_album_items ai JOIN kokpit_files f ON f.id = ai.file_id
					WHERE ai.album_id = ? AND ai.file_id = ? AND f.deleted_at IS NULL`, pg), id, *u.CoverID).Scan(&ok)
				if err != nil {
					return err
				}
				if ok == 0 {
					return uerr(400, "Kapak, albümdeki öğelerden biri olmalı")
				}
				sets = append(sets, "cover_file_id = ?")
				args = append(args, *u.CoverID)
			} else {
				sets = append(sets, "cover_file_id = NULL")
			}
		}
		args = append(args, id, a.User)
		if _, err := db.ExecContext(ctx, rb("UPDATE kokpit_albums SET "+strings.Join(sets, ", ")+" WHERE id = ? AND owner = ?", pg), args...); err != nil {
			return err
		}
		var err error
		al, err = s.getAlbum(ctx, db, pg, a.User, id)
		return err
	})
	return al, err
}

// DeleteAlbum albümü siler (dosyalara dokunmaz).
func (s *Service) DeleteAlbum(ctx context.Context, a Actor, id int64) error {
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		if err := s.ownAlbum(ctx, db, pg, a, id); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, rb("DELETE FROM kokpit_albums WHERE id = ? AND owner = ?", pg), id, a.User)
		return err
	})
}

// AlbumDetail albüm ve öğeleri (yeniden eskiye). Paylaşılan kişiler konum görmez.
func (s *Service) AlbumDetail(ctx context.Context, a Actor, id int64) (AlbumDetail, error) {
	var d AlbumDetail
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		al, err := s.getAlbum(ctx, db, pg, a.User, id)
		if err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, rb("SELECT "+itemCols+` FROM kokpit_album_items ai JOIN kokpit_files f ON f.id = ai.file_id
			WHERE ai.album_id = ? AND f.owner = ? AND f.deleted_at IS NULL ORDER BY eff DESC, f.id DESC LIMIT ?`, pg), id, al.ownerID, maxAlbumItems)
		if err != nil {
			return err
		}
		items, err := s.scanItems(rows, a.User)
		if err != nil {
			return err
		}
		d = AlbumDetail{Album: al, Items: items}
		return nil
	})
	return d, err
}

func uniqueIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// AddItems albüme sahibin kendi fotoğraf/videolarını ekler; eklenen yeni öğe sayısı.
func (s *Service) AddItems(ctx context.Context, a Actor, id int64, fileIDs []int64) (int, error) {
	ids := uniqueIDs(fileIDs)
	if len(ids) == 0 {
		return 0, uerr(400, "Eklenecek dosya seçilmedi")
	}
	if len(ids) > MaxAddItems {
		return 0, uerr(400, "Tek seferde en fazla 1000 öğe eklenebilir")
	}
	added := 0
	err := s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		added = 0
		if err := s.ownAlbum(ctx, tx, pg, a, id); err != nil {
			return err
		}
		args := []any{a.User}
		for _, x := range ids {
			args = append(args, x)
		}
		var n int
		if err := tx.QueryRowContext(ctx, rb(`SELECT COUNT(*) FROM kokpit_files f WHERE f.owner = ? AND f.deleted_at IS NULL AND f.is_dir = FALSE AND `+
			albumKindsCond+` AND f.id IN (`+placeholders(len(ids))+`)`, pg), args...).Scan(&n); err != nil {
			return err
		}
		if n != len(ids) {
			return errNotOwnFiles
		}
		now := s.now().Unix()
		ins := "INSERT IGNORE INTO kokpit_album_items (album_id, file_id, added_at) VALUES (?, ?, ?)"
		if pg {
			ins = "INSERT INTO kokpit_album_items (album_id, file_id, added_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING"
		}
		ins = rb(ins, pg)
		for _, x := range ids {
			r, err := tx.ExecContext(ctx, ins, id, x, now)
			if err != nil {
				return err
			}
			if k, _ := r.RowsAffected(); k > 0 {
				added++
			}
		}
		_, err := tx.ExecContext(ctx, rb("UPDATE kokpit_albums SET updated_at = ? WHERE id = ?", pg), now, id)
		return err
	})
	return added, err
}

// RemoveItem öğeyi albümden çıkarır (dosya silinmez).
func (s *Service) RemoveItem(ctx context.Context, a Actor, id, fileID int64) error {
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		if err := s.ownAlbum(ctx, db, pg, a, id); err != nil {
			return err
		}
		r, err := db.ExecContext(ctx, rb("DELETE FROM kokpit_album_items WHERE album_id = ? AND file_id = ?", pg), id, fileID)
		if err != nil {
			return err
		}
		if k, _ := r.RowsAffected(); k == 0 {
			return errItemNotFound
		}
		_, err = db.ExecContext(ctx, rb("UPDATE kokpit_albums SET updated_at = ?, cover_file_id = CASE WHEN cover_file_id = ? THEN NULL ELSE cover_file_id END WHERE id = ?", pg), s.now().Unix(), fileID, id)
		return err
	})
}

// SetShares albümün paylaşıldığı kişileri değiştirir (sadece sahip). Yeni
// eklenenlere bildirim gider. Güncel paylaşım listesi döner.
func (s *Service) SetShares(ctx context.Context, a Actor, id int64, usernames []string) ([]Share, error) {
	seen := map[string]bool{} // kimlikler
	var want []string
	for _, name := range usernames {
		name = strings.TrimSpace(name)
		if name == "" { // silinmiş kullanıcının paylaşımı: kaldırılır
			continue
		}
		u, ok := userref.ID(s.Names, name)
		if ok && seen[u] {
			continue
		}
		if ok && u == a.User {
			return nil, uerr(400, "Albümü kendinle paylaşamazsın")
		}
		if !ok || len(name) > 64 || s.ShareTarget == nil || !s.ShareTarget(u) {
			return nil, uerr(400, "Kullanıcı bulunamadı veya Galeri'ye erişimi yok: "+workspace.CleanText(name, 64, false))
		}
		seen[u] = true
		want = append(want, u)
	}
	if len(want) > MaxShares {
		return nil, uerr(400, "Bir albüm en fazla 50 kişiyle paylaşılabilir")
	}
	sort.Strings(want)
	var added []string
	var albumName string
	err := s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		added = nil
		if err := s.ownAlbum(ctx, tx, pg, a, id); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, rb("SELECT name FROM kokpit_albums WHERE id = ?", pg), id).Scan(&albumName); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, rb("SELECT username FROM kokpit_album_shares WHERE album_id = ?", pg), id)
		if err != nil {
			return err
		}
		cur := map[string]bool{}
		for rows.Next() {
			var u string
			if err := rows.Scan(&u); err != nil {
				rows.Close()
				return err
			}
			cur[u] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		now := s.now().Unix()
		for u := range cur {
			if !seen[u] {
				if _, err := tx.ExecContext(ctx, rb("DELETE FROM kokpit_album_shares WHERE album_id = ? AND username = ?", pg), id, u); err != nil {
					return err
				}
			}
		}
		for _, u := range want {
			if cur[u] {
				continue
			}
			if _, err := tx.ExecContext(ctx, rb("INSERT INTO kokpit_album_shares (album_id, username, created_at) VALUES (?, ?, ?)", pg), id, u, now); err != nil {
				return err
			}
			added = append(added, u)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, u := range added {
		title := s.displayName(a.User) + " seninle bir albüm paylaştı: " + albumName
		s.ws.Notify(ctx, u, "album_shared", title, "", "/galeri?album="+strconv.FormatInt(id, 10))
	}
	out := []Share{}
	for _, u := range want {
		name, dn := userref.Ref(s.Names, u)
		out = append(out, Share{Username: name, DisplayName: dn})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Username < out[j].Username })
	return out, nil
}

// ReadHook Dosyalarım'ın okuma kancası: dosya, kullanıcıyla paylaşılan bir
// albümde ve albüm sahibine aitse true. Hata durumunda false (erişim yok).
func (s *Service) ReadHook(ctx context.Context, user string, fileID int64) bool {
	if user == "" || fileID <= 0 {
		return false
	}
	ok := false
	s.run(ctx, func(db *sql.DB, pg bool) error {
		var n int
		err := db.QueryRowContext(ctx, rb(`SELECT COUNT(*) FROM kokpit_album_items ai
			JOIN kokpit_album_shares sx ON sx.album_id = ai.album_id
			JOIN kokpit_albums al ON al.id = ai.album_id
			JOIN kokpit_files f ON f.id = ai.file_id
			WHERE ai.file_id = ? AND sx.username = ? AND f.owner = al.owner AND f.deleted_at IS NULL`, pg), fileID, user).Scan(&n)
		ok = err == nil && n > 0
		return err
	})
	return ok
}
