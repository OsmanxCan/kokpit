package media

// Gerçek MySQL/MariaDB ve PostgreSQL ile entegrasyon testleri (KOKPIT_TEST_MYSQL,
// KOKPIT_TEST_PG; yoksa atlanır). Ayrı veritabanı: kp_media_test.

import (
	"context"
	"database/sql"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/config"
	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/settings"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"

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
	return dbconn.Input{Name: "media " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
		Password: pw, Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
}

func freshDB(t *testing.T, in dbconn.Input, name string) dbconn.Input {
	t.Helper()
	p, err := dbconn.Normalize(in)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	drop := "DROP DATABASE IF EXISTS " + name
	if in.Engine == "postgres" {
		drop += " WITH (FORCE)"
	}
	if _, err := admin.Exec(drop); err != nil {
		t.Fatal(err)
	}
	create := "CREATE DATABASE " + name
	if in.Engine != "postgres" {
		create += " CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"
	}
	if _, err := admin.Exec(create); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(drop); admin.Close() })
	in.Database = name
	return in
}

type env struct {
	svc *Service
	raw *sql.DB
	pg  bool
	now int64
}

func setup(t *testing.T, in dbconn.Input) *env {
	t.Helper()
	in = freshDB(t, in, "kp_media_test")
	dir := t.TempDir()
	st, err := dbconn.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	pools := dbconn.NewPools(st)
	t.Cleanup(pools.Close)
	set, err := settings.Open(dir, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	m := workspace.New(st, pools, set)
	m.SetUserDirectory(func() map[string]string { return nil }) // boş veritabanı: taşınacak veri yok
	c, err := st.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	if res, err := m.Setup(ctx, c.ID); err != nil {
		t.Fatalf("kurulum: %+v %v", res, err)
	}
	p, _ := st.Params(c.ID)
	raw, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	e := &env{raw: raw, pg: in.Engine == "postgres", now: 1_700_000_000}
	e.svc = New(m)
	e.svc.Names = userref.Identity(strings.ToUpper)
	e.svc.now = func() time.Time { e.now++; return time.Unix(e.now, 0) }
	return e
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.raw.Exec(workspace.Rebind(q, e.pg), args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (e *env) file(t *testing.T, owner, name, kind string, parent int64, dur float64) int64 {
	t.Helper()
	var p, d any
	if parent > 0 {
		p = parent
	}
	if dur > 0 {
		d = dur
	}
	isDir := kind == "dir"
	if isDir {
		kind = "other"
	}
	q := `INSERT INTO kokpit_files (owner, parent_id, name, is_dir, size, mime, kind, created_at, updated_at, duration, width, height)
		VALUES (?, ?, ?, ?, 100, 'video/mp4', ?, 1, 1, ?, 640, 360)`
	args := []any{owner, p, name, isDir, kind, d}
	if e.pg {
		var id int64
		if err := e.raw.QueryRow(workspace.Rebind(q+" RETURNING id", true), args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	r, err := e.raw.Exec(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func ids(items []Item) []int64 {
	out := []int64{}
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func eq(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var (
	ali  = Actor{User: "ali", Level: roles.Edit}
	aliV = Actor{User: "ali", Level: roles.View}
	ayse = Actor{User: "ayse", Level: roles.Edit}
	can  = Actor{User: "can", Level: roles.Edit}
	bg   = context.Background()
	stOf = workspace.StatusOf
)

func TestMediaMySQL(t *testing.T)    { runMedia(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestMediaPostgres(t *testing.T) { runMedia(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func runMedia(t *testing.T, in dbconn.Input) {
	e := setup(t, in)
	ctx := bg
	film := e.file(t, "ali", "Film_100%.mp4", "video", 0, 600)
	song := e.file(t, "ali", "b şarkı.mp3", "audio", 0, 200)
	clip := e.file(t, "ali", "a klip.webm", "video", 0, 0)
	e.file(t, "ali", "foto.jpg", "image", 0, 0)
	dir := e.file(t, "ali", "Ortak", "dir", 0, 0)
	shared := e.file(t, "ali", "c ortak.mp4", "video", dir, 90)
	gone := e.file(t, "ali", "silinen.mp4", "video", 0, 0)
	e.exec(t, "UPDATE kokpit_files SET deleted_at = 5 WHERE id = ?", gone)
	theirs := e.file(t, "ayse", "ayse.mp4", "video", 0, 30)

	// ---- kütüphane ----
	lib, err := e.svc.Library(ctx, ali, "", "", "all")
	if err != nil {
		t.Fatal(err)
	}
	if !eq(ids(lib), []int64{clip, song, shared, film}) { // ada göre (büyük/küçük harf duyarsız)
		t.Fatalf("library %v", ids(lib))
	}
	if lib[3].Width == nil || *lib[3].Width != 640 || lib[3].Duration == nil || *lib[3].Duration != 600 || lib[3].OwnerName != "ALI" || lib[1].Width != nil {
		t.Fatalf("fields %+v / %+v", lib[3], lib[1])
	}
	if lib, _ = e.svc.Library(ctx, ali, "audio", "", "all"); !eq(ids(lib), []int64{song}) {
		t.Fatalf("audio %v", ids(lib))
	}
	if lib, _ = e.svc.Library(ctx, ali, "video", "100%", "mine"); !eq(ids(lib), []int64{film}) {
		t.Fatalf("q escaped %v", ids(lib))
	}
	if lib, _ = e.svc.Library(ctx, ali, "", "a_k", "mine"); len(lib) != 0 {
		t.Fatalf("underscore matched %v", ids(lib))
	}
	if lib, _ = e.svc.Library(ctx, ali, "", "FİLM", "mine"); len(lib) > 1 {
		t.Fatalf("q %v", ids(lib))
	}
	if lib, _ = e.svc.Library(ctx, ali, "", "film", "mine"); !eq(ids(lib), []int64{film}) {
		t.Fatalf("case-insensitive %v", ids(lib))
	}
	if lib, _ = e.svc.Library(ctx, ali, "", "", "shared"); len(lib) != 0 {
		t.Fatalf("ali shared %v", ids(lib))
	}
	// paylaşım
	e.exec(t, "INSERT INTO kokpit_file_shares (file_id, username, can_edit, created_at) VALUES (?, 'ayse', FALSE, 1)", dir)
	if lib, _ = e.svc.Library(ctx, ayse, "", "", "shared"); !eq(ids(lib), []int64{shared}) {
		t.Fatalf("ayse shared %v", ids(lib))
	}
	if lib, _ = e.svc.Library(ctx, ayse, "", "", "all"); !eq(ids(lib), []int64{theirs, shared}) {
		t.Fatalf("ayse all %v", ids(lib))
	}
	if lib, _ = e.svc.Library(ctx, can, "", "", "all"); len(lib) != 0 {
		t.Fatalf("can %v", ids(lib))
	}

	// ---- oynatma konumu ----
	if err := e.svc.SetProgress(ctx, aliV, film, 120, 600); err != nil { // view yeterli
		t.Fatal(err)
	}
	if err := e.svc.SetProgress(ctx, ali, song, 3, 200); err != nil { // baştan 5 sn içinde: devam listesinde yok
		t.Fatal(err)
	}
	if err := e.svc.SetProgress(ctx, ali, clip, 50, 55); err != nil { // sona 10 sn kala: yok
		t.Fatal(err)
	}
	if err := e.svc.SetProgress(ctx, ayse, shared, 30, 90); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		a   Actor
		id  int64
		pos float64
		dur float64
		st  int
	}{
		{can, film, 10, 600, 404},  // başkasının dosyası
		{ayse, film, 10, 600, 404}, // paylaşılmamış
		{ali, gone, 10, 600, 404},  // silinmiş
		{ali, theirs, 10, 30, 404},
		{ali, e.file(t, "ali", "x.jpg", "image", 0, 0), 1, 2, 400},
		{ali, film, -1, 600, 400},
		{ali, film, 1e9, 600, 400},
	} {
		if err := e.svc.SetProgress(ctx, c.a, c.id, c.pos, c.dur); stOf(err) != c.st {
			t.Errorf("progress %s %d → %v (want %d)", c.a.User, c.id, err, c.st)
		}
	}
	// güncelleme (upsert) ve konum süreyle sınırlı
	if err := e.svc.SetProgress(ctx, ali, film, 700, 600); err != nil {
		t.Fatal(err)
	}
	lib, _ = e.svc.Library(ctx, ali, "video", "film", "mine")
	if lib[0].Progress == nil || lib[0].Progress.Position != 600 {
		t.Fatalf("progress clamp %+v", lib[0].Progress)
	}
	e.svc.SetProgress(ctx, ali, film, 120, 600)
	cont, err := e.svc.Continue(ctx, ali)
	if err != nil || !eq(ids(cont), []int64{film}) || cont[0].Progress.Position != 120 {
		t.Fatalf("continue %v %v", ids(cont), err)
	}
	// süre progress'te 0 ise dosyanın süresi kullanılır
	e.svc.SetProgress(ctx, ali, song, 60, 0)
	if cont, _ = e.svc.Continue(ctx, ali); !eq(ids(cont), []int64{song, film}) {
		t.Fatalf("continue order %v", ids(cont))
	}
	// ayşe'nin devam listesi: paylaşılan dosya; paylaşım kalkınca görünmez
	if cont, _ = e.svc.Continue(ctx, ayse); !eq(ids(cont), []int64{shared}) {
		t.Fatalf("ayse continue %v", ids(cont))
	}
	// ---- çalma listeleri ----
	if _, err := e.svc.CreatePlaylist(ctx, aliV, "x"); stOf(err) != 403 {
		t.Fatalf("view create %v", err)
	}
	pl, err := e.svc.CreatePlaylist(ctx, ali, "  Yol  ")
	if err != nil || pl.Name != "Yol" || pl.Count != 0 {
		t.Fatalf("create %+v %v", pl, err)
	}
	pl2, _ := e.svc.CreatePlaylist(ctx, ali, "İkinci")
	d, err := e.svc.SetPlaylistItems(ctx, ali, pl.ID, []int64{song, film, song, clip})
	if err != nil || !eq(ids(d.Items), []int64{song, film, clip}) || d.Playlist.Count != 3 {
		t.Fatalf("items %v %v", ids(d.Items), err)
	}
	if d.Items[1].Progress == nil {
		t.Fatal("progress missing in playlist")
	}
	// yeniden sıralama
	if d, _ = e.svc.SetPlaylistItems(ctx, ali, pl.ID, []int64{clip, song}); !eq(ids(d.Items), []int64{clip, song}) {
		t.Fatalf("reorder %v", ids(d.Items))
	}
	// okunamayan / medya olmayan dosyalar reddedilir
	for _, bad := range []int64{theirs, gone, dir, 99999} {
		if _, err := e.svc.SetPlaylistItems(ctx, ali, pl.ID, []int64{song, bad}); stOf(err) != 400 && stOf(err) != 404 {
			t.Fatalf("bad item %d: %v", bad, err)
		}
	}
	// başkasının dosyası (medya olsun olmasın), silinmiş ve hiç olmayan dosya aynı
	// "bulunamadı" hatasını alır; tür hatası sadece okunabilen dosyalar için
	aysePic := e.file(t, "ayse", "ayse.jpg", "image", 0, 0)
	for _, bad := range []int64{theirs, aysePic, gone, 99999} {
		if _, err := e.svc.SetPlaylistItems(ctx, ali, pl.ID, []int64{bad, song}); err != errFileNotFound {
			t.Fatalf("unreadable item %d: %v (want %v)", bad, err, errFileNotFound)
		}
	}
	if _, err := e.svc.SetPlaylistItems(ctx, ali, pl.ID, []int64{song, dir}); err != errNotMedia {
		t.Fatalf("own dir item: %v", err)
	}
	if d, _ = e.svc.PlaylistDetail(ctx, ali, pl.ID); !eq(ids(d.Items), []int64{clip, song}) {
		t.Fatalf("after rejects %v", ids(d.Items))
	}
	// ayşe paylaşılan dosyayı kendi listesine ekler; başkasının listesine erişemez
	apl, _ := e.svc.CreatePlaylist(ctx, ayse, "A")
	if _, err := e.svc.SetPlaylistItems(ctx, ayse, apl.ID, []int64{shared, theirs}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func() error{
		func() error { _, err := e.svc.PlaylistDetail(ctx, ayse, pl.ID); return err },
		func() error { _, err := e.svc.SetPlaylistItems(ctx, ayse, pl.ID, nil); return err },
		func() error { _, err := e.svc.RenamePlaylist(ctx, ayse, pl.ID, "x"); return err },
		func() error { return e.svc.DeletePlaylist(ctx, ayse, pl.ID) },
	} {
		if err := f(); stOf(err) != 404 {
			t.Fatalf("foreign playlist: %v", err)
		}
	}
	// paylaşım kalkınca ayşe'nin listesinde ve devam listesinde görünmez
	e.exec(t, "DELETE FROM kokpit_file_shares WHERE file_id = ?", dir)
	if d, _ = e.svc.PlaylistDetail(ctx, ayse, apl.ID); !eq(ids(d.Items), []int64{theirs}) {
		t.Fatalf("revoked still in playlist %v", ids(d.Items))
	}
	if cont, _ = e.svc.Continue(ctx, ayse); len(cont) != 0 {
		t.Fatalf("revoked still in continue %v", ids(cont))
	}
	// album paylaşımı (okuma kancası kuralları) çalma listesinde de geçerli
	e.exec(t, "UPDATE kokpit_files SET kind = 'video' WHERE id = ?", shared)
	e.exec(t, "INSERT INTO kokpit_albums (owner, name, created_at, updated_at) VALUES ('ali', 'Al', 1, 1)")
	var alb int64
	e.raw.QueryRow("SELECT id FROM kokpit_albums").Scan(&alb)
	e.exec(t, "INSERT INTO kokpit_album_items (album_id, file_id, added_at) VALUES (?, ?, 1)", alb, shared)
	e.exec(t, "INSERT INTO kokpit_album_shares (album_id, username, created_at) VALUES (?, 'ayse', 1)", alb)
	if d, _ = e.svc.PlaylistDetail(ctx, ayse, apl.ID); !eq(ids(d.Items), []int64{shared, theirs}) {
		t.Fatalf("album-shared item %v", ids(d.Items))
	}
	if err := e.svc.SetProgress(ctx, ayse, shared, 40, 90); err != nil {
		t.Fatalf("album-shared progress: %v", err)
	}
	// liste adı, sıralama ve silme
	if _, err := e.svc.RenamePlaylist(ctx, ali, pl2.ID, ""); stOf(err) != 400 {
		t.Fatalf("empty rename %v", err)
	}
	if p, err := e.svc.RenamePlaylist(ctx, ali, pl2.ID, "Son"); err != nil || p.Name != "Son" {
		t.Fatalf("rename %+v %v", p, err)
	}
	lists, _ := e.svc.Playlists(ctx, ali)
	if len(lists) != 2 || lists[0].ID != pl2.ID || lists[1].Count != 2 {
		t.Fatalf("playlists %+v", lists)
	}
	if err := e.svc.DeletePlaylist(ctx, ali, pl.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeletePlaylist(ctx, ali, pl.ID); stOf(err) != 404 {
		t.Fatalf("delete twice %v", err)
	}
	if lists, _ = e.svc.Playlists(ctx, ali); len(lists) != 1 {
		t.Fatalf("after delete %+v", lists)
	}
	// dosya kalıcı silinince ilerleme ve liste öğeleri de gider (CASCADE)
	e.exec(t, "DELETE FROM kokpit_files WHERE id = ?", theirs)
	var n int
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_playlist_items WHERE file_id = ?", e.pg), theirs).Scan(&n)
	if n != 0 {
		t.Fatal("cascade")
	}
}
