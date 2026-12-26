package workspace

// Gerçek MySQL/MariaDB ve PostgreSQL ile entegrasyon testleri. Ortam değişkenleri
// yoksa atlanır:
//
//	KOKPIT_TEST_MYSQL=mysql://kokpit:kokpit-test@127.0.0.1:3306/testdb
//	KOKPIT_TEST_PG=postgres://postgres:kokpit-test@127.0.0.1:5432/testdb
//
// Testler hedef veritabanında bütün kokpit_ tablolarını (kokpitTables)
// siler/oluşturur. Kısıtlı kullanıcı testi MySQL'de root soketiyle
// (`mysql -uroot`) kullanıcı oluşturur; erişilemezse atlanır.

import (
	"context"
	"database/sql"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"

	"github.com/OsmanxCan/kokpit/internal/testdb"
)

func inputFromEnv(t *testing.T, env string) dbconn.Input {
	t.Helper()
	dsn := testdb.DSN(t, env)
	if dsn == "" {
		t.Skipf("%s ayarlı değil; entegrasyon testi atlandı", env)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	engine := u.Scheme
	if engine == "postgresql" {
		engine = "postgres"
	}
	if engine == "mysql" {
		engine = "mariadb"
	}
	return dbconn.Input{Name: "ws " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
		Password: pw, Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
}

func ictx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// rawDB testin kendi doğrudan bağlantısı (temizlik ve kontrol için).
func rawDB(t *testing.T, in dbconn.Input) *sql.DB {
	t.Helper()
	p, err := dbconn.Normalize(in)
	if err != nil {
		t.Fatal(err)
	}
	db, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { db.Close() })
	return db
}

// kokpitTables bütün Kokpit tabloları, bağımlılık sırasının tersiyle (önce
// başka tabloya bağlı olanlar) silinebilecek sırada.
var kokpitTables = []string{
	"kokpit_chat_yanki", "kokpit_chat_keys", "kokpit_chat_messages", "kokpit_chat_members", "kokpit_chats",
	"kokpit_playlist_items", "kokpit_playlists", "kokpit_media_progress", "kokpit_album_shares", "kokpit_album_items", "kokpit_albums",
	"kokpit_uploads", "kokpit_file_shares", "kokpit_files",
	"kokpit_task_comments", "kokpit_task_checklist", "kokpit_task_labels", "kokpit_task_assignees",
	"kokpit_tasks", "kokpit_task_columns", "kokpit_project_members", "kokpit_projects",
	"kokpit_attachments", "kokpit_note_shares", "kokpit_note_tags", "kokpit_notes", "kokpit_note_folders",
	"kokpit_notifications", "kokpit_schema_migrations",
}

func dropAll(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, tbl := range kokpitTables {
		if _, err := db.Exec("DROP TABLE IF EXISTS " + tbl); err != nil {
			t.Fatal(err)
		}
	}
}

func kokpitTableNames(t *testing.T, db *sql.DB, pg bool) []string {
	t.Helper()
	q := "SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME LIKE 'kokpit\\_%'"
	if pg {
		q = "SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_name LIKE 'kokpit\\_%'"
	}
	rows, err := db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		out = append(out, n)
	}
	return out
}

// Sürüm 1 ile kurulmuş bir veritabanı 3'e yükseltilir; eski veri korunur.
func TestUpgradeFrom1MySQL(t *testing.T)    { runUpgrade(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestUpgradeFrom1Postgres(t *testing.T) { runUpgrade(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func runUpgrade(t *testing.T, in dbconn.Input) {
	pg := in.Engine == "postgres"
	raw := rawDB(t, in)
	dropAll(t, raw)
	t.Cleanup(func() { dropAll(t, raw) })
	ctx := ictx(t)
	if v, err := migrate(ctx, raw, pg, migrations[:1], time.Now, nil); err != nil || v != 1 {
		t.Fatalf("v1: %d %v", v, err)
	}
	if _, err := raw.Exec(rebind("INSERT INTO kokpit_notifications (username, title, created_at) VALUES (?, ?, ?)", pg), "ali", "eski", 1); err != nil {
		t.Fatal(err)
	}
	m, st, _ := newTestManager(t)
	c, err := st.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(ctx); s.Ready || s.Migration != 1 {
		t.Fatalf("v1 durumu: %+v", s)
	}
	res, err := m.Setup(ctx, c.ID)
	if err != nil || res.From != 1 || res.To != Latest() {
		t.Fatalf("yükseltme: %+v %v", res, err)
	}
	if s := m.Status(ctx); !s.Ready || s.Migration != Latest() {
		t.Fatalf("güncel sürüm durumu: %+v", s)
	}
	// migration 6: kullanıcı adı kimliğe çevrildi
	if l := m.List(ctx, testAliID, 0); len(l.Items) != 1 || l.Items[0].Title != "eski" {
		t.Fatalf("eski veri: %+v", l)
	}
	// şema gerçekten kullanılabilir: yabancı anahtarlar ve basamaklı silme
	err = m.Run(ctx, func(db *sql.DB, pg bool) error {
		ins := func(q string, args ...any) int64 {
			t.Helper()
			if pg {
				var id int64
				if err := db.QueryRowContext(ctx, Rebind(q+" RETURNING id", pg), args...).Scan(&id); err != nil {
					t.Fatal(q, err)
				}
				return id
			}
			r, err := db.ExecContext(ctx, q, args...)
			if err != nil {
				t.Fatal(q, err)
			}
			id, _ := r.LastInsertId()
			return id
		}
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(ctx, Rebind(q, pg), args...); err != nil {
				t.Fatal(q, err)
			}
		}
		count := func(q string, args ...any) int {
			var n int
			if err := db.QueryRowContext(ctx, Rebind(q, pg), args...).Scan(&n); err != nil {
				t.Fatal(q, err)
			}
			return n
		}
		f := ins("INSERT INTO kokpit_note_folders (owner, name, created_at) VALUES (?, ?, ?)", "ali", "Klasör", 1)
		sub := ins("INSERT INTO kokpit_note_folders (owner, name, parent_id, created_at) VALUES (?, ?, ?, ?)", "ali", "Alt", f, 1)
		n := ins("INSERT INTO kokpit_notes (owner, folder_id, title, body, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)", "ali", sub, "Başlık", "gövde", 1, 1)
		exec("INSERT INTO kokpit_note_tags (note_id, tag) VALUES (?, ?), (?, ?)", n, "a", n, "A") // etiketler büyük/küçük harf duyarlı
		exec("INSERT INTO kokpit_note_shares (note_id, username, can_edit) VALUES (?, ?, ?)", n, "veli", true)
		if count("SELECT COUNT(*) FROM kokpit_notes WHERE id = ? AND pinned = FALSE AND archived = FALSE AND version = 1", n) != 1 {
			t.Fatal("varsayılanlar")
		}
		exec("DELETE FROM kokpit_note_folders WHERE id = ?", f) // alt klasör de silinir, not klasörsüz kalır
		if count("SELECT COUNT(*) FROM kokpit_note_folders WHERE owner = ?", "ali") != 0 || count("SELECT COUNT(*) FROM kokpit_notes WHERE id = ? AND folder_id IS NULL", n) != 1 {
			t.Fatal("klasör silme")
		}
		exec("DELETE FROM kokpit_notes WHERE id = ?", n)
		if count("SELECT COUNT(*) FROM kokpit_note_tags WHERE note_id = ?", n)+count("SELECT COUNT(*) FROM kokpit_note_shares WHERE note_id = ?", n) != 0 {
			t.Fatal("not silme basamaklı değil")
		}
		p := ins("INSERT INTO kokpit_projects (name, owner, created_at, updated_at) VALUES (?, ?, ?, ?)", "Proje", "ali", 1, 1)
		exec("INSERT INTO kokpit_project_members (project_id, username, role) VALUES (?, ?, ?)", p, "ali", "owner")
		col := ins("INSERT INTO kokpit_task_columns (project_id, name, position) VALUES (?, ?, ?)", p, "Yapılacak", 0)
		tk := ins("INSERT INTO kokpit_tasks (project_id, column_id, title, position, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)", p, col, "Görev", 1.5, "ali", 1, 1)
		exec("INSERT INTO kokpit_task_assignees (task_id, username) VALUES (?, ?)", tk, "veli")
		exec("INSERT INTO kokpit_task_labels (task_id, label) VALUES (?, ?)", tk, "acil")
		exec("INSERT INTO kokpit_task_checklist (task_id, text, position) VALUES (?, ?, ?)", tk, "alt", 0)
		exec("INSERT INTO kokpit_task_comments (task_id, author, body, created_at) VALUES (?, ?, ?, ?)", tk, "veli", "yorum", 1)
		// sütun, görevi varken silinemez (görevler kodda taşınır)
		if _, err := db.ExecContext(ctx, Rebind("DELETE FROM kokpit_task_columns WHERE id = ?", pg), col); err == nil {
			t.Fatal("görevli sütun silindi")
		}
		// proje silme: önce görevler (MySQL'de sütun kısıtı yüzünden), sonra proje
		exec("DELETE FROM kokpit_tasks WHERE project_id = ?", p)
		exec("DELETE FROM kokpit_projects WHERE id = ?", p)
		for _, tb := range []string{"kokpit_task_assignees", "kokpit_task_labels", "kokpit_task_checklist", "kokpit_task_comments", "kokpit_task_columns", "kokpit_project_members"} {
			if count("SELECT COUNT(*) FROM "+tb) != 0 {
				t.Fatalf("%s basamaklı silinmedi", tb)
			}
		}
		// 0.9: dosyalar (blob MySQL'de ayrılmış kelime), adlar büyük/küçük harf duyarlı, basamaklı silme
		blobCol := "`blob`"
		if pg {
			blobCol = "blob"
		}
		fd := ins(Rebind("INSERT INTO kokpit_files (owner, name, is_dir, created_at, updated_at) VALUES (?, ?, ?, ?, ?)", pg), "ali", "Klasör", true, 1, 1)
		f1 := ins(Rebind("INSERT INTO kokpit_files (owner, parent_id, name, is_dir, size, "+blobCol+", created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)", pg), "ali", fd, "a.txt", false, 3, "0123456789abcdef0123456789abcdef", 1, 1)
		ins(Rebind("INSERT INTO kokpit_files (owner, parent_id, name, is_dir, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)", pg), "ali", fd, "A.txt", false, 1, 1)
		if count("SELECT COUNT(*) FROM kokpit_files WHERE name = ?", "a.txt") != 1 {
			t.Fatal("dosya adları ikili karşılaştırılmalı")
		}
		if count("SELECT COUNT(*) FROM kokpit_files WHERE id = ? AND kind = 'other' AND version = 1 AND trashed = FALSE AND processed = FALSE AND mime = ''", f1) != 1 {
			t.Fatal("dosya varsayılanları")
		}
		al := ins(Rebind("INSERT INTO kokpit_albums (owner, name, created_at, updated_at) VALUES (?, ?, ?, ?)", pg), "ali", "Albüm", 1, 1)
		pl := ins(Rebind("INSERT INTO kokpit_playlists (owner, name, created_at, updated_at) VALUES (?, ?, ?, ?)", pg), "ali", "Liste", 1, 1)
		exec("INSERT INTO kokpit_file_shares (file_id, username, can_edit, created_at) VALUES (?, ?, ?, ?)", fd, "veli", false, 1)
		exec("INSERT INTO kokpit_album_items (album_id, file_id, added_at) VALUES (?, ?, ?)", al, f1, 1)
		exec("INSERT INTO kokpit_album_shares (album_id, username, created_at) VALUES (?, ?, ?)", al, "veli", 1)
		exec("INSERT INTO kokpit_media_progress (username, file_id, position, duration, updated_at) VALUES (?, ?, ?, ?, ?)", "veli", f1, 1.5, 10, 1)
		exec("INSERT INTO kokpit_playlist_items (playlist_id, file_id, position) VALUES (?, ?, ?)", pl, f1, 0)
		exec("INSERT INTO kokpit_uploads (id, owner, parent_id, name, size, received, "+blobCol+", created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)", "u1", "ali", fd, "b.bin", 10, 0, "0123456789abcdef0123456789abcdee", 1, 2)
		exec("DELETE FROM kokpit_files WHERE id = ?", fd)
		for _, tb := range []string{"kokpit_files", "kokpit_file_shares", "kokpit_album_items", "kokpit_media_progress", "kokpit_playlist_items"} {
			if count("SELECT COUNT(*) FROM "+tb) != 0 {
				t.Fatalf("%s basamaklı silinmedi", tb)
			}
		}
		exec("DELETE FROM kokpit_albums WHERE id = ?", al)
		exec("DELETE FROM kokpit_playlists WHERE id = ?", pl)
		if count("SELECT COUNT(*) FROM kokpit_album_shares")+count("SELECT COUNT(*) FROM kokpit_uploads") != 1 {
			t.Fatal("albüm paylaşımı basamaklı silinmedi")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func leftoverProbeTables(t *testing.T, db *sql.DB, pg bool) int {
	t.Helper()
	q := "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME LIKE 'kokpit\\_yetki\\_testi\\_%'"
	if pg {
		q = "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name LIKE 'kokpit\\_yetki\\_testi\\_%'"
	}
	var n int
	if err := db.QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestWorkspaceMySQL(t *testing.T)    { runWorkspace(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestWorkspacePostgres(t *testing.T) { runWorkspace(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func runWorkspace(t *testing.T, in dbconn.Input) {
	pg := in.Engine == "postgres"
	raw := rawDB(t, in)
	dropAll(t, raw)
	t.Cleanup(func() { dropAll(t, raw) })

	m, st, set := newTestManager(t)
	c, err := st.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	ctx := ictx(t)

	// kurulumdan önce: seçili değil → hazır değil
	if s := m.Status(ctx); s.Ready || s.Migration != 0 {
		t.Fatalf("önce: %+v", s)
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	s := m.Status(ctx)
	if s.Ready || s.Migration != 0 || s.Latest != Latest() || s.Version == "" || s.Engine != in.Engine || !strings.Contains(s.Error, "kurulumu") {
		t.Fatalf("kurulum öncesi durum: %+v", s)
	}
	if l := m.List(ctx, "ali", 0); l.Ready {
		t.Fatal("kurulumsuz liste hazır")
	}

	// kurulum
	res, err := m.Setup(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.From != 0 || res.To != Latest() || res.PrevConnID != c.ID {
		t.Fatalf("%+v", res)
	}
	if s := m.Status(ctx); !s.Ready || s.Migration != Latest() || s.Error != "" {
		t.Fatalf("kurulum sonrası: %+v", s)
	}
	if en, ready := m.Info(); !en || !ready {
		t.Fatal("Info")
	}
	if set.Get().Workspace.ConnID != c.ID {
		t.Fatal("ConnID kaydedilmedi")
	}
	if leftoverProbeTables(t, raw, pg) != 0 {
		t.Fatal("yetki deneme tablosu kaldı")
	}
	// temizlik listesi bütün tabloları kapsamalı
	known := map[string]bool{}
	for _, tb := range kokpitTables {
		known[tb] = true
	}
	for _, tb := range kokpitTableNames(t, raw, pg) {
		if !known[tb] {
			t.Errorf("kokpitTables listesinde olmayan tablo: %s", tb)
		}
	}
	if got := len(kokpitTableNames(t, raw, pg)); got != len(kokpitTables) {
		t.Errorf("tablo sayısı %d, beklenen %d", got, len(kokpitTables))
	}

	// tekrar çalıştırmak güvenli
	res, err = m.Setup(ctx, c.ID)
	if err != nil || res.From != Latest() || res.To != Latest() {
		t.Fatalf("tekrar: %+v %v", res, err)
	}
	var n int
	raw.QueryRow("SELECT COUNT(*) FROM kokpit_schema_migrations").Scan(&n)
	if n != Latest() {
		t.Fatalf("migration kaydı %d", n)
	}

	// iki Kokpit aynı anda kurarsa: kilit sayesinde tek kayıt, ikisi de başarılı
	dropAll(t, raw)
	m2, st2, _ := newTestManager(t)
	c2, err := st2.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, mm := range []struct {
		m  *Manager
		id string
	}{{m, c.ID}, {m2, c2.ID}} {
		wg.Add(1)
		go func(i int, mm *Manager, id string) {
			defer wg.Done()
			_, errs[i] = mm.Setup(ctx, id)
		}(i, mm.m, mm.id)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("eşzamanlı kurulum: %v / %v", errs[0], errs[1])
	}
	raw.QueryRow("SELECT COUNT(*) FROM kokpit_schema_migrations").Scan(&n)
	if n != Latest() {
		t.Fatalf("eşzamanlı kurulum kayıt sayısı %d", n)
	}

	// daha yeni şema: kurulum reddedilir, durum hazır değil
	if _, err := raw.Exec(rebind("INSERT INTO kokpit_schema_migrations (version, name, applied_at) VALUES (?, ?, ?)", pg), Latest()+1, "gelecek", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup(ctx, c.ID); err == nil || StatusOf(err) != 409 {
		t.Fatalf("yeni şema: %v", err)
	}
	if s := m.Status(ctx); s.Ready || !strings.Contains(s.Error, "daha yeni") {
		t.Fatalf("%+v", s)
	}
	raw.Exec(rebind("DELETE FROM kokpit_schema_migrations WHERE version = ?", pg), Latest()+1)
	m.Invalidate()

	// bildirimler: kullanıcıya özel
	for i, x := range []struct{ user, title string }{{"ali", "Bir"}, {"ali", "İki ğüşıöç Çalışma"}, {"veli", "Veli'nin"}, {"ali", "Üç"}} {
		if err := m.Notify(ctx, x.user, "test", x.title, "gövde\nsatır "+strconv.Itoa(i), "/apps/notes/"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Notify(ctx, "ali", "test", "kötü", "", "javascript:alert(1)"); err == nil {
		t.Fatal("geçersiz bağlantı kabul edildi")
	}
	ali := m.List(ctx, "ali", 0)
	if !ali.Ready || ali.Unread != 3 || len(ali.Items) != 3 {
		t.Fatalf("ali: %+v", ali)
	}
	for _, it := range ali.Items {
		if it.Title == "Veli'nin" || it.ReadAt != nil || it.Kind != "test" || !strings.HasPrefix(it.Link, "/apps/notes/") || it.CreatedAt == 0 {
			t.Fatalf("ali öğesi: %+v", it)
		}
	}
	if ali.Items[0].Title != "Üç" || ali.Items[1].Title != "İki ğüşıöç Çalışma" || !strings.Contains(ali.Items[1].Body, "\n") {
		t.Fatalf("sıra/karakter: %+v", ali.Items)
	}
	veli := m.List(ctx, "veli", 0)
	if veli.Unread != 1 || len(veli.Items) != 1 {
		t.Fatalf("veli: %+v", veli)
	}
	if l := m.List(ctx, "ali", 2); len(l.Items) != 2 || l.Unread != 3 {
		t.Fatalf("limit: %+v", l)
	}
	if l := m.List(ctx, "kimse", 0); !l.Ready || l.Unread != 0 || len(l.Items) != 0 {
		t.Fatalf("boş kullanıcı: %+v", l)
	}

	// veli, ali'nin bildirimlerini okundu yapamaz
	aliIDs := []int64{ali.Items[0].ID, ali.Items[1].ID, ali.Items[2].ID}
	if n, err := m.MarkRead(ctx, "veli", aliIDs, false); err != nil || n != 0 {
		t.Fatalf("başka kullanıcı: %d %v", n, err)
	}
	if n, err := m.MarkRead(ctx, "veli", nil, false); err == nil || n != 0 {
		t.Fatal("boş id listesi kabul edildi")
	}
	if m.List(ctx, "ali", 0).Unread != 3 {
		t.Fatal("ali'nin bildirimi değişti")
	}
	if n, err := m.MarkRead(ctx, "ali", []int64{aliIDs[0], aliIDs[0], veli.Items[0].ID}, false); err != nil || n != 1 {
		t.Fatalf("tekil okundu: %d %v", n, err)
	}
	ali = m.List(ctx, "ali", 0)
	if ali.Unread != 2 || ali.Items[0].ReadAt == nil || ali.Items[1].ReadAt != nil {
		t.Fatalf("okundu sonrası: %+v", ali)
	}
	if n, err := m.MarkRead(ctx, "ali", nil, true); err != nil || n != 2 {
		t.Fatalf("hepsi: %d %v", n, err)
	}
	if m.List(ctx, "ali", 0).Unread != 0 || m.List(ctx, "veli", 0).Unread != 1 {
		t.Fatal("hepsini okundu yapma kapsamı")
	}

	// kapalıyken boş; veri silinmez
	if _, err := m.Configure(false, c.ID); err != nil {
		t.Fatal(err)
	}
	if l := m.List(ctx, "veli", 0); l.Ready || len(l.Items) != 0 {
		t.Fatalf("kapalı: %+v", l)
	}
	if en, ready := m.Info(); en || !ready {
		t.Fatal("kapalı Info")
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	if l := m.List(ctx, "veli", 0); !l.Ready || len(l.Items) != 1 {
		t.Fatalf("yeniden açık: %+v", l)
	}

	// sadece okuma bağlantısı reddedilir
	roIn := in
	roIn.Name, roIn.ReadOnly = "ro", true
	ro, err := st.Create(roIn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup(ctx, ro.ID); err == nil || !strings.Contains(err.Error(), "okuma") {
		t.Fatalf("sadece okuma kuruldu: %v", err)
	}
	if _, err := m.Configure(true, ro.ID); err == nil {
		t.Fatal("sadece okuma seçildi")
	}
	if !m.ConnInUse(c.ID) || m.ConnInUse(ro.ID) {
		t.Fatal("ConnInUse")
	}

	// veritabanı ulaşılamaz olunca: bildirimler boş, durum hata, bekleme yok
	bad := in
	bad.Port = 1
	if _, err := st.Update(c.ID, bad); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if l := m.List(ctx, "veli", 0); l.Ready {
		t.Fatal("ulaşılamazken hazır")
	}
	if s := m.Status(ctx); s.Ready || s.Error == "" {
		t.Fatalf("%+v", s)
	}
	if err := m.Notify(ctx, "veli", "", "x", "", ""); err == nil {
		t.Fatal("ulaşılamazken bildirim eklendi")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("çok bekledi: %v", time.Since(start))
	}
	if _, err := st.Update(c.ID, in); err != nil { // geri al: önbellek OnChange ile temizlenir
		t.Fatal(err)
	}
	if s := m.Status(ctx); !s.Ready {
		t.Fatalf("geri dönünce: %+v", s)
	}
	if l := m.List(ctx, "veli", 0); !l.Ready || l.Unread != 1 {
		t.Fatalf("geri dönünce liste: %+v", l)
	}
}

// ---- yetki kontrolü: tablo oluşturamayan kullanıcı ----

const (
	restrictedUser = "kp_ws_kisitli"
	restrictedPass = "Kisitli-Test-123"
)

func mysqlRoot(t *testing.T, sql string) error {
	t.Helper()
	cmd := exec.Command("mysql", "-uroot", "--batch", "-e", sql)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return &Error{Msg: strings.TrimSpace(string(out))}
	}
	return nil
}

func TestPrivilegeCheckMySQL(t *testing.T) {
	in := inputFromEnv(t, "KOKPIT_TEST_MYSQL")
	if _, err := exec.LookPath("mysql"); err != nil {
		t.Skip("mysql istemcisi yok")
	}
	if err := mysqlRoot(t, "SELECT 1"); err != nil {
		t.Skipf("root soketiyle bağlanılamadı: %v", err)
	}
	dbq := "`" + strings.ReplaceAll(in.Database, "`", "``") + "`"
	drop := "DROP USER IF EXISTS '" + restrictedUser + "'@'%'"
	t.Cleanup(func() { mysqlRoot(t, drop) })
	grant := func(privs string) {
		t.Helper()
		if err := mysqlRoot(t, drop+"; CREATE USER '"+restrictedUser+"'@'%' IDENTIFIED BY '"+restrictedPass+"'; GRANT "+privs+" ON "+dbq+".* TO '"+restrictedUser+"'@'%'"); err != nil {
			t.Fatal(err)
		}
	}
	runRestricted(t, in, "mariadb", func() { grant("SELECT, INSERT, UPDATE, DELETE") }, "CREATE")
	// CREATE/DROP var, ALTER yok: deneme tablosu temizlenmeli
	runRestricted(t, in, "mariadb", func() { grant("SELECT, INSERT, UPDATE, DELETE, CREATE, DROP, INDEX") }, "ALTER")
}

func TestPrivilegeCheckPostgres(t *testing.T) {
	in := inputFromEnv(t, "KOKPIT_TEST_PG")
	raw := rawDB(t, in)
	clean := func() {
		raw.Exec("REVOKE ALL ON DATABASE " + in.Database + " FROM " + restrictedUser)
		raw.Exec("DROP ROLE IF EXISTS " + restrictedUser)
	}
	clean()
	t.Cleanup(clean)
	runRestricted(t, in, "postgres", func() {
		// PostgreSQL 15+: public şemasında sadece sahibi tablo oluşturabilir. Eski sürümler
		// için de garanti olsun diye rolün arama yolunu yetkisi olmayan bir şemaya alıyoruz.
		for _, s := range []string{
			"CREATE ROLE " + restrictedUser + " LOGIN PASSWORD '" + restrictedPass + "'",
			"GRANT CONNECT ON DATABASE " + in.Database + " TO " + restrictedUser,
			"CREATE SCHEMA IF NOT EXISTS kp_ws_yetkisiz",
			"ALTER ROLE " + restrictedUser + " SET search_path = kp_ws_yetkisiz",
		} {
			if _, err := raw.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { raw.Exec("DROP SCHEMA IF EXISTS kp_ws_yetkisiz") })
	}, "CREATE")
}

func runRestricted(t *testing.T, in dbconn.Input, engine string, prepare func(), wantStep string) {
	t.Helper()
	prepare()
	m, st, set := newTestManager(t)
	rin := in
	rin.Name, rin.Engine, rin.User, rin.Password = "kısıtlı", engine, restrictedUser, restrictedPass
	c, err := st.Create(rin)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Setup(ictx(t), c.ID)
	if err == nil || StatusOf(err) != 400 || !strings.Contains(err.Error(), "yetki") || !strings.Contains(err.Error(), wantStep) {
		t.Fatalf("kısıtlı kullanıcı (%s): %v", wantStep, err)
	}
	if strings.Contains(err.Error(), "elle silin") {
		t.Fatalf("deneme tablosu kaldı: %v", err)
	}
	if set.Get().Workspace.ConnID != "" {
		t.Fatal("başarısız kurulum bağlantıyı kaydetti")
	}
	if leftoverProbeTables(t, rawDB(t, in), engine == "postgres") != 0 {
		t.Fatal("deneme tablosu kaldı")
	}
}

// AutoMigrate: kurulmuş (v1) bir veritabanı açılışta yöneticiye gerek kalmadan son sürüme taşınır;
// hiç kurulmamış bir veritabanına dokunulmaz.
func TestAutoMigrateMySQL(t *testing.T)    { runAutoMigrate(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestAutoMigratePostgres(t *testing.T) { runAutoMigrate(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func runAutoMigrate(t *testing.T, in dbconn.Input) {
	pg := in.Engine == "postgres"
	raw := rawDB(t, in)
	dropAll(t, raw)
	t.Cleanup(func() { dropAll(t, raw) })
	ctx := ictx(t)
	m, st, _ := newTestManager(t)
	c, err := st.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	m.AutoMigrate(ctx) // kurulmamış: dokunmamalı
	if n := len(kokpitTableNames(t, raw, pg)); n != 0 {
		t.Fatalf("kurulmamış veritabanına tablo eklendi: %d", n)
	}
	if v, err := migrate(ctx, raw, pg, migrations[:1], time.Now, nil); err != nil || v != 1 {
		t.Fatalf("v1: %d %v", v, err)
	}
	m.Invalidate()
	m.AutoMigrate(ctx)
	if s := m.Status(ctx); !s.Ready || s.Migration != Latest() {
		t.Fatalf("otomatik güncelleme sonrası: %+v", s)
	}
}
