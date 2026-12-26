package workspace

import (
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
)

func TestPurgeMySQL(t *testing.T)    { runPurge(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestPurgePostgres(t *testing.T) { runPurge(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func runPurge(t *testing.T, in dbconn.Input) {
	pg := in.Engine == "postgres"
	raw := rawDB(t, in)
	dropAll(t, raw)
	t.Cleanup(func() { dropAll(t, raw) })
	ctx := ictx(t)
	if _, err := migrate(ctx, raw, pg, migrations, time.Now, func() map[string]string { return map[string]string{} }); err != nil {
		t.Fatal(err)
	}
	const owner, gone, old, keep = "u_aaaaaaaaaaaaaaaaaaaa", "u_bbbbbbbbbbbbbbbbbbbb", "silinmis:eski", "u_cccccccccccccccccccc"
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := raw.ExecContext(ctx, rebind(q, pg), args...); err != nil {
			t.Fatal(q, err)
		}
	}
	exec("INSERT INTO kokpit_notes (id, owner, title, body, created_at, updated_at, updated_by) VALUES (1, ?, 'n', 'b', 1, 1, ?)", owner, owner)
	for _, u := range []string{gone, old, keep} {
		exec("INSERT INTO kokpit_note_shares (note_id, username, can_edit) VALUES (1, ?, ?)", u, false)
	}
	exec("INSERT INTO kokpit_projects (id, name, owner, archived, created_at, updated_at) VALUES (1, 'p', ?, ?, 1, 1)", owner, false)
	exec("INSERT INTO kokpit_project_members (project_id, username, role) VALUES (1, ?, 'member')", gone)
	exec("INSERT INTO kokpit_chats (id, kind, name, created_by, created_at, updated_at) VALUES (1, 'group', 'g', ?, 1, 1)", owner)
	exec("INSERT INTO kokpit_chats (id, kind, direct_key, created_by, created_at, updated_at) VALUES (2, 'direct', 'x', ?, 1, 1)", owner)
	exec("INSERT INTO kokpit_chat_members (chat_id, username, role, joined_at) VALUES (1, ?, 'member', 1)", gone)
	exec("INSERT INTO kokpit_chat_members (chat_id, username, role, joined_at) VALUES (2, ?, 'member', 1)", gone)

	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := raw.QueryRowContext(ctx, rebind(q, pg), args...).Scan(&n); err != nil {
			t.Fatal(q, err)
		}
		return n
	}
	if _, err := purgeIDs(ctx, raw, pg, []string{gone}); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT COUNT(*) FROM kokpit_note_shares WHERE username = ?", gone); n != 0 {
		t.Fatal("paylaşım kaldı")
	}
	if n := count("SELECT COUNT(*) FROM kokpit_project_members WHERE username = ?", gone); n != 0 {
		t.Fatal("proje üyeliği kaldı")
	}
	if n := count("SELECT COUNT(*) FROM kokpit_chat_members WHERE username = ?", gone); n != 1 {
		t.Fatalf("grup üyeliği silinmeli, birebir sohbet kalmalı: %d", n)
	}
	// Tarama: geçerli olmayan "silinmis:" değeri temizlenir, geçerli kullanıcı kalır
	if _, err := purgeOrphans(ctx, raw, pg, map[string]bool{owner: true, keep: true}); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT COUNT(*) FROM kokpit_note_shares"); n != 1 {
		t.Fatalf("sadece geçerli kullanıcının paylaşımı kalmalı: %d", n)
	}
	if n := count("SELECT COUNT(*) FROM kokpit_notes"); n != 1 {
		t.Fatal("sahibinin notu silinmemeli")
	}
}
