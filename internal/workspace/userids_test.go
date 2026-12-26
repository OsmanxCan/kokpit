package workspace

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
)

// Her tablodaki kullanıcı sütunu (owner, username, author, created_by, updated_by)
// UserColumns'ta olmalı: yoksa migration 6 o sütunu çevirmez ve eski kullanıcı adları kalır.
func TestUserColumnsComplete(t *testing.T) {
	tableRe := regexp.MustCompile(`CREATE TABLE IF NOT EXISTS (kokpit_[a-z_]+) \(([\s\S]*?)\n\)`)
	colRe := regexp.MustCompile(`(?m)^\s*(owner|username|author|created_by|updated_by)\s+VARCHAR`)
	listed := map[UserColumn]bool{}
	for _, c := range UserColumns {
		listed[c] = true
	}
	found := map[UserColumn]bool{}
	for _, m := range migrations {
		for _, s := range m.Postgres {
			for _, tm := range tableRe.FindAllStringSubmatch(s, -1) {
				for _, cm := range colRe.FindAllStringSubmatch(tm[2], -1) {
					c := UserColumn{tm[1], cm[1]}
					found[c] = true
					if !listed[c] {
						t.Errorf("%s.%s UserColumns listesinde yok", c.Table, c.Column)
					}
				}
			}
		}
	}
	for c := range listed {
		if !found[c] {
			t.Errorf("UserColumns'taki %s.%s şemada bulunamadı", c.Table, c.Column)
		}
	}
	if len(found) < 20 {
		t.Fatalf("şema ayrıştırılamadı: %d sütun", len(found))
	}
}

func TestValidateDataMigration(t *testing.T) {
	noop := func(context.Context, *sql.Tx, bool, map[string]string) error { return nil }
	if err := validate([]Migration{{Version: 1, Name: "d", Data: noop}}); err != nil {
		t.Fatal(err)
	}
	if err := validate([]Migration{{Version: 1, Name: "d", Data: noop, MySQL: []string{"ALTER"}}}); err == nil {
		t.Fatal("MySQL DDL + veri taşıması kabul edildi")
	}
	if migrations[5].Data == nil || migrations[5].Version != 6 {
		t.Fatal("migration 6 veri taşıması olmalı")
	}
}

// Migration 6: kullanıcı adlarıyla doldurulmuş bir v5 veritabanı kimliklere çevrilir;
// silinmiş kullanıcının verisi "silinmis:" olur, direct_key yeniden kurulur, tekrar
// çalıştırmak hiçbir şeyi değiştirmez; kullanıcı dizini yoksa migration reddedilir.
func TestMigration6MySQL(t *testing.T)    { runMigration6(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestMigration6Postgres(t *testing.T) { runMigration6(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

const (
	m6Ali  = "u_aaaaaaaaaaaaaaaaaaaa"
	m6Veli = "u_bbbbbbbbbbbbbbbbbbbb"
)

func runMigration6(t *testing.T, in dbconn.Input) {
	pg := in.Engine == "postgres"
	raw := rawDB(t, in)
	dropAll(t, raw)
	t.Cleanup(func() { dropAll(t, raw) })
	ctx := ictx(t)
	if v, err := migrate(ctx, raw, pg, migrations[:5], time.Now, nil); err != nil || v != 5 {
		t.Fatalf("v5: %d %v", v, err)
	}
	ins := func(q string, args ...any) int64 {
		t.Helper()
		if !pg {
			q = strings.ReplaceAll(q, "blob", "`blob`")
		}
		if strings.HasPrefix(q, "INSERT INTO kokpit_uploads") || strings.Contains(q, "_shares") || strings.Contains(q, "_members") ||
			strings.Contains(q, "_assignees") || strings.Contains(q, "media_progress") {
			if _, err := raw.ExecContext(ctx, rebind(q, pg), args...); err != nil {
				t.Fatal(q, err)
			}
			return 0
		}
		if pg {
			var id int64
			if err := raw.QueryRowContext(ctx, rebind(q+" RETURNING id", pg), args...).Scan(&id); err != nil {
				t.Fatal(q, err)
			}
			return id
		}
		r, err := raw.ExecContext(ctx, q, args...)
		if err != nil {
			t.Fatal(q, err)
		}
		id, _ := r.LastInsertId()
		return id
	}
	users := []string{"ali", "veli", "eski"} // eski: artık bulunmayan (silinmiş) kullanıcı
	var fileID, chatID int64
	for i, u := range users {
		ins("INSERT INTO kokpit_notifications (username, title, created_at) VALUES (?, ?, ?)", u, "b", 1)
		ins("INSERT INTO kokpit_note_folders (owner, name, created_at) VALUES (?, ?, ?)", u, "k", 1)
		note := ins("INSERT INTO kokpit_notes (owner, title, body, created_at, updated_at, updated_by) VALUES (?, ?, ?, ?, ?, ?)", u, "n", "gizli", 1, 1, u)
		for _, s := range users {
			ins("INSERT INTO kokpit_note_shares (note_id, username, can_edit) VALUES (?, ?, ?)", note, s, false)
		}
		ins("INSERT INTO kokpit_attachments (owner, kind, ref_id, filename, mime, size, stored, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)", u, "note", note, "a", "x", 1, "s", 1)
		pid := ins("INSERT INTO kokpit_projects (name, owner, created_at, updated_at) VALUES (?, ?, ?, ?)", "p", u, 1, 1)
		col := ins("INSERT INTO kokpit_task_columns (project_id, name, position) VALUES (?, ?, ?)", pid, "c", 0)
		tid := ins("INSERT INTO kokpit_tasks (project_id, column_id, title, position, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)", pid, col, "t", 1, u, 1, 1)
		for _, s := range users {
			ins("INSERT INTO kokpit_project_members (project_id, username, role) VALUES (?, ?, ?)", pid, s, "editor")
			ins("INSERT INTO kokpit_task_assignees (task_id, username) VALUES (?, ?)", tid, s)
		}
		ins("INSERT INTO kokpit_task_comments (task_id, author, body, created_at) VALUES (?, ?, ?, ?)", tid, u, "y", 1)
		fileID = ins("INSERT INTO kokpit_files (owner, name, is_dir, created_at, updated_at) VALUES (?, ?, ?, ?, ?)", u, "f", false, 1, 1)
		for _, s := range users {
			ins("INSERT INTO kokpit_file_shares (file_id, username, can_edit, created_at) VALUES (?, ?, ?, ?)", fileID, s, false, 1)
			ins("INSERT INTO kokpit_media_progress (username, file_id, updated_at) VALUES (?, ?, ?)", s, fileID, 1)
		}
		ins("INSERT INTO kokpit_uploads (id, owner, name, size, blob, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)", "up"+u, u, "x", 1, "b", 1, 2)
		al := ins("INSERT INTO kokpit_albums (owner, name, created_at, updated_at) VALUES (?, ?, ?, ?)", u, "a", 1, 1)
		for _, s := range users {
			ins("INSERT INTO kokpit_album_shares (album_id, username, created_at) VALUES (?, ?, ?)", al, s, 1)
		}
		ins("INSERT INTO kokpit_playlists (owner, name, created_at, updated_at) VALUES (?, ?, ?, ?)", u, "l", 1, 1)
		chatID = ins("INSERT INTO kokpit_chats (kind, name, direct_key, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)", "group", "g", nil, u, 1, 1)
		for _, s := range users {
			ins("INSERT INTO kokpit_chat_members (chat_id, username, role, joined_at) VALUES (?, ?, ?, ?)", chatID, s, "member", i)
		}
		ins("INSERT INTO kokpit_chat_messages (chat_id, author, body, created_at) VALUES (?, ?, ?, ?)", chatID, u, "@veli merhaba", 1)
	}
	d1 := ins("INSERT INTO kokpit_chats (kind, direct_key, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?)", "direct", "ali|veli", "ali", 1, 1)
	d2 := ins("INSERT INTO kokpit_chats (kind, direct_key, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?)", "direct", "eski|veli", "veli", 1, 1)

	// kullanıcı dizini olmadan migration 6 çalışmaz; hiçbir şey değişmez
	if _, err := migrate(ctx, raw, pg, migrations, time.Now, nil); !errors.Is(err, ErrNoUserDirectory) {
		t.Fatalf("dizinsiz migration: %v", err)
	}
	if v, _ := currentVersion(ctx, raw, pg); v != 5 {
		t.Fatalf("dizinsiz migration sürümü değiştirdi: %d", v)
	}

	dir := func() map[string]string { return map[string]string{"ali": m6Ali, "veli": m6Veli} }
	if v, err := migrate(ctx, raw, pg, migrations, time.Now, dir); err != nil || v != Latest() {
		t.Fatalf("migration 6: %d %v", v, err)
	}
	want := []string{"silinmis:eski", m6Ali, m6Veli}
	snapshot := func() map[UserColumn][]string {
		out := map[UserColumn][]string{}
		for _, c := range UserColumns {
			rows, err := raw.QueryContext(ctx, "SELECT DISTINCT "+c.Column+" FROM "+c.Table)
			if err != nil {
				t.Fatal(err)
			}
			var vals []string
			for rows.Next() {
				var v sql.NullString
				rows.Scan(&v)
				vals = append(vals, v.String)
			}
			rows.Close()
			sort.Strings(vals)
			out[c] = vals
		}
		return out
	}
	before := snapshot()
	for _, c := range UserColumns {
		if strings.Join(before[c], ",") != strings.Join(want, ",") {
			t.Errorf("%s.%s = %v, beklenen %v", c.Table, c.Column, before[c], want)
		}
	}
	key := func(id int64) string {
		var k string
		if err := raw.QueryRowContext(ctx, rebind("SELECT direct_key FROM kokpit_chats WHERE id = ?", pg), id).Scan(&k); err != nil {
			t.Fatal(err)
		}
		return k
	}
	if k := key(d1); k != m6Ali+"|"+m6Veli {
		t.Errorf("direct_key: %s", k)
	}
	if k := key(d2); k != "silinmis:eski|"+m6Veli {
		t.Errorf("silinmiş kullanıcının direct_key'i: %s", k)
	}
	var body string
	raw.QueryRowContext(ctx, "SELECT body FROM kokpit_chat_messages ORDER BY id LIMIT 1").Scan(&body)
	if body != "@veli merhaba" {
		t.Errorf("mesaj metni değişmemeli (bahsetmeler kullanıcı adıyla kalır): %q", body)
	}

	// tekrar çalıştırmak (ör. MySQL'de yarıda kalmış bir denemeden sonra) değiştirmez
	tx, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateUserIDs(ctx, tx, pg, dir()); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	after := snapshot()
	for _, c := range UserColumns {
		if strings.Join(before[c], ",") != strings.Join(after[c], ",") {
			t.Errorf("tekrar çalıştırma %s.%s değiştirdi: %v → %v", c.Table, c.Column, before[c], after[c])
		}
	}
	if key(d1) != m6Ali+"|"+m6Veli || key(d2) != "silinmis:eski|"+m6Veli {
		t.Error("tekrar çalıştırma direct_key değiştirdi")
	}
	// sonradan aynı adla açılan "eski" (yeni kimlik) hiçbir eski satırla eşleşmez
	var n int
	if err := raw.QueryRowContext(ctx, rebind("SELECT COUNT(*) FROM kokpit_notes WHERE owner = ? OR owner = ?", pg), "eski", "u_cccccccccccccccccccc").Scan(&n); err != nil || n != 0 {
		t.Fatalf("eski kullanıcının notları eşleşti: %d %v", n, err)
	}
	if v, err := migrate(ctx, raw, pg, migrations, time.Now, dir); err != nil || v != Latest() {
		t.Fatalf("ikinci migrate: %d %v", v, err)
	}
	_ = chatID
}
