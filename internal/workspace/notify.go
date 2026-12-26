package workspace

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// Notification panel içi bildirim (API biçimi).
type Notification struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Link      string `json:"link"`
	CreatedAt int64  `json:"createdAt"`
	ReadAt    *int64 `json:"readAt,omitempty"`
}

// NotificationList GET /api/notifications yanıtı. Çalışma alanı hazır değilse boştur.
type NotificationList struct {
	Ready  bool           `json:"ready"`
	Unread int            `json:"unread"`
	Items  []Notification `json:"items"`
}

const (
	DefaultListLimit = 50
	MaxListLimit     = 200
	maxMarkIDs       = 500
	maxBodyRunes     = 10000
)

// firstWait durum yenilenirken bildirim isteklerinin en fazla bekleyeceği süre.
const firstWait = 1500 * time.Millisecond

// readyConn çalışma alanı açık ve hazırsa bağlantı kimliği. En fazla firstWait kadar bekler.
func (m *Manager) readyConn() (string, bool) {
	w := m.cfg()
	if !w.Enabled || w.ConnID == "" {
		return "", false
	}
	m.mu.Lock()
	// durum bilinmiyorsa veya eski bilgi "hazır değil" diyorsa yenilemeyi kısa süre bekle;
	// eski bilgi "hazır" ise beklemeden kullanılır (yenileme arka planda)
	if m.c == nil || m.c.conn != w.ConnID || (!m.freshLocked(w.ConnID) && !m.c.st.Ready) {
		ch := m.kick(w.ConnID)
		m.mu.Unlock()
		select {
		case <-ch:
		case <-time.After(firstWait):
		}
	} else {
		m.mu.Unlock()
	}
	return w.ConnID, m.cachedReady(w.ConnID)
}

// Run hazır çalışma alanı veritabanında fn'i çalıştırır (hazır değilse
// ErrNotReady). Bağlantı hatalarında durumu "ulaşılamıyor" olarak işaretler;
// kullanıcı hataları (*Error), sql.ErrNoRows, bağlam hataları ve sunucunun
// yanıt verdiği SQL hataları (kısıt ihlali gibi) veritabanını düşmüş saymaz.
func (m *Manager) Run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	if m == nil {
		return ErrNotReady
	}
	conn, ok := m.readyConn()
	if !ok {
		return ErrNotReady
	}
	err := m.withDB(ctx, conn, func(db *sql.DB, p dbconn.Params) error {
		return fn(db, p.Engine == dbconn.Postgres)
	})
	if err != nil && isConnErr(err) {
		m.markDown(conn, err)
	}
	return err
}

func (m *Manager) run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	return m.Run(ctx, fn)
}

// isConnErr hata veritabanına ulaşılamadığını mı gösteriyor?
func isConnErr(err error) bool {
	var ue *Error
	var me *mysql.MySQLError
	var pe *pgconn.PgError
	switch {
	case errors.As(err, &ue), errors.Is(err, sql.ErrNoRows), errors.Is(err, sql.ErrTxDone),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &me), errors.As(err, &pe):
		return false
	}
	return true
}

// List kullanıcının son bildirimleri ve okunmamış sayısı. Hazır değilse (veya
// sorgu başarısızsa) boş liste ve Ready=false döner; hata vermez.
func (m *Manager) List(ctx context.Context, username string, limit int) NotificationList {
	out := NotificationList{Items: []Notification{}}
	if username == "" {
		return out
	}
	if limit <= 0 {
		limit = DefaultListLimit
	}
	if limit > MaxListLimit {
		limit = MaxListLimit
	}
	var items []Notification
	var unread int
	err := m.run(ctx, func(db *sql.DB, pg bool) error {
		items = items[:0]
		if err := db.QueryRowContext(ctx, rebind("SELECT COUNT(*) FROM kokpit_notifications WHERE username = ? AND read_at IS NULL", pg), username).Scan(&unread); err != nil {
			return err
		}
		rows, err := db.QueryContext(ctx, rebind("SELECT id, kind, title, body, link, created_at, read_at FROM kokpit_notifications WHERE username = ? ORDER BY created_at DESC, id DESC LIMIT ?", pg), username, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n Notification
			var kind, body, link sql.NullString
			var readAt sql.NullInt64
			if err := rows.Scan(&n.ID, &kind, &n.Title, &body, &link, &n.CreatedAt, &readAt); err != nil {
				return err
			}
			n.Kind, n.Body, n.Link = kind.String, body.String, link.String
			if readAt.Valid {
				v := readAt.Int64
				n.ReadAt = &v
			}
			items = append(items, n)
		}
		return rows.Err()
	})
	if err != nil {
		return out
	}
	out.Ready, out.Unread = true, unread
	if items != nil {
		out.Items = items
	}
	return out
}

// MarkRead kullanıcının bildirimlerini okundu yapar: all=true ise hepsini, değilse
// verilen id'leri. Başka kullanıcının bildirimi SQL'deki username koşuluyla asla etkilenmez.
func (m *Manager) MarkRead(ctx context.Context, username string, ids []int64, all bool) (int64, error) {
	if username == "" {
		return 0, userErr(400, "Kullanıcı yok")
	}
	q := "UPDATE kokpit_notifications SET read_at = ? WHERE username = ? AND read_at IS NULL"
	args := []any{m.now().Unix(), username}
	if !all {
		seen := map[int64]bool{}
		var ph []string
		for _, id := range ids {
			if id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			ph = append(ph, "?")
			args = append(args, id)
		}
		if len(ph) == 0 {
			return 0, userErr(400, "Okundu yapılacak bildirim seçilmedi")
		}
		if len(ph) > maxMarkIDs {
			return 0, userErr(400, "Tek seferde en fazla 500 bildirim okundu yapılabilir")
		}
		q += " AND id IN (" + strings.Join(ph, ", ") + ")"
	}
	var n int64
	err := m.run(ctx, func(db *sql.DB, pg bool) error {
		r, err := db.ExecContext(ctx, rebind(q, pg), args...)
		if err != nil {
			return err
		}
		n, _ = r.RowsAffected()
		return nil
	})
	return n, err
}

// CleanText geçersiz UTF-8 ve kontrol karakterlerini temizler, kırpar ve rune
// sınırında keser (diğer çalışma alanı paketleri için).
func CleanText(s string, max int, keepNewlines bool) string { return cleanText(s, max, keepNewlines) }

// cleanText geçersiz UTF-8 ve kontrol karakterlerini temizler, rune sınırında keser.
func cleanText(s string, max int, keepNewlines bool) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Map(func(r rune) rune {
		if keepNewlines && (r == '\n' || r == '\t') {
			return r
		}
		if unicode.IsControl(r) {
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

// validLink sadece panel içi göreli yollar ("/..."): başka siteye veya
// javascript: adresine yönlendirme yapılamaz.
func validLink(l string) bool {
	if l == "" {
		return true
	}
	if len(l) > 300 || !strings.HasPrefix(l, "/") || strings.HasPrefix(l, "//") || strings.ContainsAny(l, "\\") {
		return false
	}
	return !strings.ContainsFunc(l, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Notify kullanıcıya panel içi bildirim ekler (0.8+ uygulamaları için).
// Çalışma alanı hazır değilse ErrNotReady döner; çağıranlar bunu yok sayabilir.
func (m *Manager) Notify(ctx context.Context, username, kind, title, body, link string) error {
	username = strings.TrimSpace(username)
	if username == "" || utf8.RuneCountInString(username) > 64 {
		return userErr(400, "Geçersiz kullanıcı adı")
	}
	kind = cleanText(kind, 32, false)
	title = cleanText(title, 200, false)
	body = cleanText(body, maxBodyRunes, true)
	link = strings.TrimSpace(link)
	if title == "" {
		return userErr(400, "Bildirim başlığı gerekli")
	}
	if !validLink(link) {
		return userErr(400, "Bildirim bağlantısı panel içi bir yol olmalı (/ ile başlamalı)")
	}
	err := m.run(ctx, func(db *sql.DB, pg bool) error {
		_, err := db.ExecContext(ctx, rebind("INSERT INTO kokpit_notifications (username, kind, title, body, link, created_at) VALUES (?, ?, ?, ?, ?, ?)", pg),
			username, nullStr(kind), title, nullStr(body), nullStr(link), m.now().Unix())
		return err
	})
	if err == nil && m.OnNotify != nil {
		go m.OnNotify(username, kind, title, body, link) // telefon bildirimi (1.2)
	}
	return err
}
