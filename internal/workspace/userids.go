package workspace

import (
	"context"
	"database/sql"

	"github.com/OsmanxCan/kokpit/internal/userref"
)

// UserColumn kullanıcıya başvuran bir sütun (tablo, sütun).
type UserColumn struct{ Table, Column string }

// UserColumns kullanıcıya başvuran bütün sütunlar. 1.0'dan (migration 6) itibaren
// bunlar kullanıcı adı değil, değişmez kullanıcı kimliği (store.User.ID) tutar.
// Yeni bir tabloya kullanıcı sütunu eklenirse buraya da eklenmeli (testler denetler).
// kokpit_chats.direct_key ayrıca çevrilir (iki kimlik, sıralı, "|" ile).
var UserColumns = []UserColumn{
	{"kokpit_notifications", "username"},
	{"kokpit_note_folders", "owner"},
	{"kokpit_notes", "owner"},
	{"kokpit_notes", "updated_by"},
	{"kokpit_note_shares", "username"},
	{"kokpit_attachments", "owner"},
	{"kokpit_projects", "owner"},
	{"kokpit_project_members", "username"},
	{"kokpit_tasks", "created_by"},
	{"kokpit_task_assignees", "username"},
	{"kokpit_task_comments", "author"},
	{"kokpit_files", "owner"},
	{"kokpit_file_shares", "username"},
	{"kokpit_uploads", "owner"},
	{"kokpit_albums", "owner"},
	{"kokpit_album_shares", "username"},
	{"kokpit_media_progress", "username"},
	{"kokpit_playlists", "owner"},
	{"kokpit_chats", "created_by"},
	{"kokpit_chat_members", "username"},
	{"kokpit_chat_messages", "author"},
}

// SetUserDirectory kullanıcı adı → kimlik eşlemesini veren kancayı bağlar (main.go,
// StartAutoMigrate'ten önce). Kullanıcı kimlikleri taşıması (migration 6) bu olmadan
// çalışmaz: Setup ve AutoMigrate hata verir.
func (m *Manager) SetUserDirectory(fn func() map[string]string) {
	m.mu.Lock()
	m.users = fn
	m.mu.Unlock()
}

func (m *Manager) userDirectory() func() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.users
}

// migrateUserIDs migration 6: bütün kullanıcı sütunlarındaki kullanıcı adlarını
// değişmez kullanıcı kimliklerine çevirir (userref.Translate):
//   - mevcut kullanıcının adı → kimliği;
//   - artık bulunmayan (önceden silinmiş) kullanıcının adı → "silinmis:<ad>", hiçbir
//     kullanıcıyla eşleşmez: aynı adla açılan yeni hesap eski veriyi devralmaz;
//   - zaten kimlik veya "silinmis:" olan değerler olduğu gibi kalır (tekrar çalıştırmak güvenli).
//
// Birebir sohbet anahtarları (direct_key) iki kimlikten yeniden oluşturulur. Değerler
// tek tek değil, farklı değer başına bir UPDATE ile çevrilir (kullanıcı sayısı kadar).
func migrateUserIDs(ctx context.Context, tx *sql.Tx, pg bool, byName map[string]string) error {
	ids := make(map[string]bool, len(byName))
	for _, id := range byName {
		ids[id] = true
	}
	for _, c := range UserColumns {
		vals, err := distinctStrings(ctx, tx, "SELECT DISTINCT "+c.Column+" FROM "+c.Table+" WHERE "+c.Column+" IS NOT NULL")
		if err != nil {
			return err
		}
		upd := rebind("UPDATE "+c.Table+" SET "+c.Column+" = ? WHERE "+c.Column+" = ?", pg)
		for _, v := range vals {
			nv, changed := userref.Translate(v, ids, byName)
			if !changed {
				continue
			}
			if _, err := tx.ExecContext(ctx, upd, nv, v); err != nil {
				return err
			}
		}
	}
	type key struct {
		id  int64
		key string
	}
	var keys []key
	rows, err := tx.QueryContext(ctx, "SELECT id, direct_key FROM kokpit_chats WHERE direct_key IS NOT NULL")
	if err != nil {
		return err
	}
	for rows.Next() {
		var k key
		if err := rows.Scan(&k.id, &k.key); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	upd := rebind("UPDATE kokpit_chats SET direct_key = ? WHERE id = ?", pg)
	for _, k := range keys {
		if nk := userref.TranslateDirectKey(k.key, ids, byName); nk != k.key {
			if _, err := tx.ExecContext(ctx, upd, nk, k.id); err != nil {
				return err
			}
		}
	}
	return nil
}

type rowQuerier interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

func distinctStrings(ctx context.Context, tx rowQuerier, q string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, q)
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
