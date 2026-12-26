package workspace

import (
	"context"
	"database/sql"
	"strings"
)

// Silinen kullanıcıların bağlantı kayıtları: paylaşımlar, üyelikler, atamalar,
// bildirimler ve izleme ilerlemesi. Kullanıcının sahibi olduğu içerik (not, dosya,
// proje, mesaj) dokunulmadan kalır. Birebir sohbet üyelikleri de kalır: karşı taraf
// geçmişi görmeye devam eder.
var purgeColumns = []UserColumn{
	{"kokpit_note_shares", "username"},
	{"kokpit_project_members", "username"},
	{"kokpit_task_assignees", "username"},
	{"kokpit_file_shares", "username"},
	{"kokpit_album_shares", "username"},
	{"kokpit_media_progress", "username"},
	{"kokpit_notifications", "username"},
}

const groupChatMembers = "DELETE FROM kokpit_chat_members WHERE username = ? AND chat_id IN (SELECT id FROM kokpit_chats WHERE kind <> 'direct')"

func purgeIDs(ctx context.Context, db *sql.DB, pg bool, ids []string) (int64, error) {
	var n int64
	for _, id := range ids {
		for _, c := range purgeColumns {
			res, err := db.ExecContext(ctx, rebind("DELETE FROM "+c.Table+" WHERE "+c.Column+" = ?", pg), id)
			if err != nil {
				return n, err
			}
			k, _ := res.RowsAffected()
			n += k
		}
		res, err := db.ExecContext(ctx, rebind(groupChatMembers, pg), id)
		if err != nil {
			return n, err
		}
		k, _ := res.RowsAffected()
		n += k
	}
	return n, nil
}

// PurgeUser silinen kullanıcının (kimlik) bağlantı kayıtlarını siler.
func (m *Manager) PurgeUser(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	return m.Run(ctx, func(db *sql.DB, pg bool) error {
		_, err := purgeIDs(ctx, db, pg, []string{id})
		return err
	})
}

// PurgeOrphans artık var olmayan kullanıcılara (valid'de olmayan kimlikler ve eski
// "silinmis:" değerleri) ait bağlantı kayıtlarını siler; silinen satır sayısını döner.
// Çalışma alanı kapalıyken silinen kullanıcılar ve eski sürümlerden kalanlar için.
func (m *Manager) PurgeOrphans(ctx context.Context, valid map[string]bool) (int64, error) {
	var total int64
	err := m.Run(ctx, func(db *sql.DB, pg bool) error {
		n, err := purgeOrphans(ctx, db, pg, valid)
		total = n
		return err
	})
	return total, err
}

func purgeOrphans(ctx context.Context, db *sql.DB, pg bool, valid map[string]bool) (int64, error) {
	{
		seen := map[string]bool{}
		cols := append(append([]UserColumn{}, purgeColumns...), UserColumn{"kokpit_chat_members", "username"})
		for _, c := range cols {
			vals, err := distinctStrings(ctx, db, "SELECT DISTINCT "+c.Column+" FROM "+c.Table)
			if err != nil {
				return 0, err
			}
			for _, v := range vals {
				if !valid[v] && (strings.HasPrefix(v, "u_") || strings.HasPrefix(v, "silinmis:")) {
					seen[v] = true
				}
			}
		}
		ids := make([]string, 0, len(seen))
		for v := range seen {
			ids = append(ids, v)
		}
		return purgeIDs(ctx, db, pg, ids)
	}
}
