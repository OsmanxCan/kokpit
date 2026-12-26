package gallery

// Gerçek MySQL/MariaDB ve PostgreSQL ile entegrasyon testleri (ortam değişkenleri
// yoksa atlanır):
//
//	KOKPIT_TEST_MYSQL=mysql://kokpit:kokpit-test@127.0.0.1:3306/testdb
//	KOKPIT_TEST_PG=postgres://postgres:kokpit-test@127.0.0.1:5432/testdb
//
// Ayrı bir veritabanı (kp_gallery_test) oluşturulur ve sonunda silinir.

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
	return dbconn.Input{Name: "gallery " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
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
	m   *workspace.Manager
	svc *Service
	raw *sql.DB
	pg  bool
	loc map[string]bool
	now int64
}

func setup(t *testing.T, in dbconn.Input) *env {
	t.Helper()
	in = freshDB(t, in, "kp_gallery_test")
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
	e := &env{m: m, raw: raw, pg: in.Engine == "postgres", loc: map[string]bool{}, now: 1_700_000_000}
	e.svc = New(m)
	e.svc.Names = userref.Identity(strings.ToUpper)
	e.svc.ShareTarget = func(u string) bool { return u == "ali" || u == "ayse" || u == "can" }
	e.svc.ShowLocation = func(u string) bool { return e.loc[u] }
	e.svc.now = func() time.Time { e.now++; return time.Unix(e.now, 0) }
	return e
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.raw.Exec(workspace.Rebind(q, e.pg), args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

type fileOpt struct {
	parent  int64
	dir     bool
	kind    string
	taken   int64
	created int64
	deleted bool
	gps     bool
	thumb   bool
}

// file kokpit_files'a doğrudan kayıt ekler.
func (e *env) file(t *testing.T, owner, name string, o fileOpt) int64 {
	t.Helper()
	if o.kind == "" {
		o.kind = "image"
	}
	if o.dir {
		o.kind = "other"
	}
	if o.created == 0 {
		o.created = 1000
	}
	var parent, taken, del, lat, lon, thumb any
	if o.parent > 0 {
		parent = o.parent
	}
	if o.taken > 0 {
		taken = o.taken
	}
	if o.deleted {
		del = int64(5)
	}
	if o.gps {
		lat, lon = 41.0, 29.0
	}
	if o.thumb {
		thumb = "ab/cd"
	}
	q := `INSERT INTO kokpit_files (owner, parent_id, name, is_dir, size, mime, kind, created_at, updated_at, deleted_at, taken_at, width, height, gps_lat, gps_lon, thumb)
		VALUES (?, ?, ?, ?, 10, 'image/jpeg', ?, ?, ?, ?, ?, 4, 3, ?, ?, ?)`
	args := []any{owner, parent, name, o.dir, o.kind, o.created, o.created, del, taken, lat, lon, thumb}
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

func (e *env) share(t *testing.T, fileID int64, user string) {
	e.exec(t, "INSERT INTO kokpit_file_shares (file_id, username, can_edit, created_at) VALUES (?, ?, FALSE, 1)", fileID, user)
}

func ids(items []Item) []int64 {
	var out []int64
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
	ali    = Actor{User: "ali", Level: roles.Edit}
	ayse   = Actor{User: "ayse", Level: roles.Edit}
	can    = Actor{User: "can", Level: roles.Edit}
	canV   = Actor{User: "can", Level: roles.View}
	ayseV  = Actor{User: "ayse", Level: roles.View}
	bgCtx  = context.Background()
	status = workspace.StatusOf
)

func TestGalleryMySQL(t *testing.T)    { runGallery(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestGalleryPostgres(t *testing.T) { runGallery(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func runGallery(t *testing.T, in dbconn.Input) {
	e := setup(t, in)
	ctx := bgCtx

	// ali'nin dosyaları
	p1 := e.file(t, "ali", "p1.jpg", fileOpt{taken: 300, gps: true, thumb: true})
	p2 := e.file(t, "ali", "p2.jpg", fileOpt{created: 200}) // EXIF tarihi yok: created_at
	p3 := e.file(t, "ali", "p3.jpg", fileOpt{taken: 200})   // p2 ile aynı zaman
	v1 := e.file(t, "ali", "v1.mp4", fileOpt{kind: "video", taken: 100})
	e.file(t, "ali", "doc.pdf", fileOpt{kind: "other", taken: 400})
	e.file(t, "ali", "gone.jpg", fileOpt{taken: 500, deleted: true})
	folder := e.file(t, "ali", "Tatil", fileOpt{dir: true})
	sub := e.file(t, "ali", "Alt", fileOpt{dir: true, parent: folder})
	s1 := e.file(t, "ali", "s1.jpg", fileOpt{parent: folder, taken: 250, gps: true})
	s2 := e.file(t, "ali", "s2.jpg", fileOpt{parent: sub, taken: 150})
	e.file(t, "ali", "s3.jpg", fileOpt{parent: sub, taken: 160, deleted: true})
	// ayşe'nin dosyası
	y1 := e.file(t, "ayse", "y1.jpg", fileOpt{taken: 260, gps: true})

	// ---- zaman çizelgesi: sıralama, kaynak, sayfalama ----
	pg, err := e.svc.Timeline(ctx, ali, 0, 0, "mine")
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{p1, s1, p3, p2, s2, v1}
	if !eq(ids(pg.Items), want) || pg.Next != nil {
		t.Fatalf("mine: %v want %v", ids(pg.Items), want)
	}
	if pg.Items[0].Location != nil {
		t.Fatal("location shown while setting is off")
	}
	if !pg.Items[0].HasThumb || pg.Items[1].HasThumb || pg.Items[0].OwnerName != "ALI" || *pg.Items[0].Width != 4 {
		t.Fatalf("item fields %+v", pg.Items[0])
	}
	// sayfalama: limit 2 → [p1, s1], next=250; sonra [p3, p2] (aynı zaman bölünmez) ...
	var got []int64
	var before int64
	pages := 0
	for {
		pg, err := e.svc.Timeline(ctx, ali, before, 2, "mine")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ids(pg.Items)...)
		pages++
		if pg.Next == nil {
			break
		}
		before = *pg.Next
		if pages > 10 {
			t.Fatal("pagination loop")
		}
	}
	if !eq(got, want) {
		t.Fatalf("paged %v want %v", got, want)
	}
	// limit 3: p3/p2 aynı zamanda → üçüncü öğe p3 iken p2 de eklenir
	pg, _ = e.svc.Timeline(ctx, ali, 0, 3, "mine")
	if !eq(ids(pg.Items), []int64{p1, s1, p3, p2}) || pg.Next == nil || *pg.Next != 200 {
		t.Fatalf("tie page %v next %v", ids(pg.Items), pg.Next)
	}

	// ayşe: klasör paylaşımı → klasördeki ve alt klasördeki canlı öğeler
	e.share(t, folder, "ayse")
	pg, _ = e.svc.Timeline(ctx, ayse, 0, 0, "shared")
	if !eq(ids(pg.Items), []int64{s1, s2}) {
		t.Fatalf("ayse shared %v", ids(pg.Items))
	}
	if pg.Items[0].Location != nil {
		t.Fatal("location leaked to share viewer")
	}
	pg, _ = e.svc.Timeline(ctx, ayse, 0, 0, "all")
	if !eq(ids(pg.Items), []int64{y1, s1, s2}) {
		t.Fatalf("ayse all %v", ids(pg.Items))
	}
	pg, _ = e.svc.Timeline(ctx, ayse, 0, 0, "mine")
	if !eq(ids(pg.Items), []int64{y1}) {
		t.Fatalf("ayse mine %v", ids(pg.Items))
	}
	// can hiçbir şey görmez
	if pg, _ = e.svc.Timeline(ctx, can, 0, 0, "all"); len(pg.Items) != 0 {
		t.Fatalf("can sees %v", ids(pg.Items))
	}

	// ---- konum gizliliği ----
	e.loc["ali"] = true
	pg, _ = e.svc.Timeline(ctx, ali, 0, 0, "mine")
	if pg.Items[0].Location == nil || pg.Items[0].Location.Lat != 41 {
		t.Fatal("owner location missing with setting on")
	}
	e.loc["ayse"] = true // ayşe'nin ayarı ali'nin fotoğraflarının konumunu açmaz
	pg, _ = e.svc.Timeline(ctx, ayse, 0, 0, "all")
	for _, it := range pg.Items {
		if it.Owner != "ayse" && it.Location != nil {
			t.Fatal("location of others' photo shown")
		}
		if it.Owner == "ayse" && it.Location == nil {
			t.Fatal("own location missing")
		}
	}
	e.loc["ayse"] = false

	// ---- albümler ----
	if _, err := e.svc.CreateAlbum(ctx, canV, "x"); status(err) != 403 {
		t.Fatalf("view create: %v", err)
	}
	if _, err := e.svc.CreateAlbum(ctx, ali, "  "); status(err) != 400 {
		t.Fatalf("empty name: %v", err)
	}
	al, err := e.svc.CreateAlbum(ctx, ali, "Yaz 2024")
	if err != nil || al.Name != "Yaz 2024" || al.Owner != "ali" || al.Count != 0 || al.Shared || al.CoverID != nil {
		t.Fatalf("create: %+v %v", al, err)
	}
	// sadece kendi fotoğraf/videoları
	for _, bad := range [][]int64{{y1}, {folder}, {p1, 999999}, {e.file(t, "ali", "x.pdf", fileOpt{kind: "other"})}} {
		if _, err := e.svc.AddItems(ctx, ali, al.ID, bad); status(err) != 400 {
			t.Fatalf("add %v: %v", bad, err)
		}
	}
	if _, err := e.svc.AddItems(ctx, ayse, al.ID, []int64{y1}); status(err) != 404 {
		t.Fatalf("foreign add: %v", err)
	}
	n, err := e.svc.AddItems(ctx, ali, al.ID, []int64{p1, p2, v1, p1})
	if err != nil || n != 3 {
		t.Fatalf("add: %d %v", n, err)
	}
	if n, _ = e.svc.AddItems(ctx, ali, al.ID, []int64{p1, s1}); n != 1 {
		t.Fatalf("re-add: %d", n)
	}
	d, err := e.svc.AlbumDetail(ctx, ali, al.ID)
	if err != nil || !eq(ids(d.Items), []int64{p1, s1, p2, v1}) || d.Album.Count != 4 || d.Album.CoverID == nil || *d.Album.CoverID != s1 {
		t.Fatalf("detail: %+v %v %v", d.Album, ids(d.Items), err)
	}
	if d.Items[0].Location == nil {
		t.Fatal("owner album location missing")
	}
	// kapak
	if _, err := e.svc.UpdateAlbum(ctx, ali, al.ID, AlbumUpdate{SetCover: true, CoverID: &y1}); status(err) != 400 {
		t.Fatalf("foreign cover: %v", err)
	}
	nm := "Yaz"
	al, err = e.svc.UpdateAlbum(ctx, ali, al.ID, AlbumUpdate{Name: &nm, SetCover: true, CoverID: &p2})
	if err != nil || al.Name != "Yaz" || *al.CoverID != p2 {
		t.Fatalf("update: %+v %v", al, err)
	}
	if _, err := e.svc.UpdateAlbum(ctx, ayse, al.ID, AlbumUpdate{Name: &nm}); status(err) != 404 {
		t.Fatalf("foreign update: %v", err)
	}
	// başkası göremez
	if _, err := e.svc.AlbumDetail(ctx, ayse, al.ID); status(err) != 404 {
		t.Fatalf("unshared detail: %v", err)
	}
	if e.svc.ReadHook(ctx, "ayse", p1) {
		t.Fatal("hook grants before share")
	}

	// ---- paylaşım ----
	if _, err := e.svc.SetShares(ctx, ali, al.ID, []string{"ali"}); status(err) != 400 {
		t.Fatalf("self share: %v", err)
	}
	if _, err := e.svc.SetShares(ctx, ali, al.ID, []string{"yok"}); status(err) != 400 {
		t.Fatalf("unknown share: %v", err)
	}
	sh, err := e.svc.SetShares(ctx, ali, al.ID, []string{"ayse", "ayse"})
	if err != nil || len(sh) != 1 || sh[0].Username != "ayse" || sh[0].DisplayName != "AYSE" {
		t.Fatalf("share: %+v %v", sh, err)
	}
	var notif int
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_notifications WHERE username = ? AND kind = 'album_shared' AND link = ?", e.pg), "ayse", "/galeri?album="+strconv.FormatInt(al.ID, 10)).Scan(&notif)
	if notif != 1 {
		t.Fatalf("notifications: %d", notif)
	}
	e.svc.SetShares(ctx, ali, al.ID, []string{"ayse"}) // tekrar: yeni bildirim yok
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_notifications WHERE username = ?", e.pg), "ayse").Scan(&notif)
	if notif != 1 {
		t.Fatalf("notifications after repeat: %d", notif)
	}
	// ayşe (görüntüleme yetkisiyle) albümü görür, konum görmez, değiştiremez
	list, _ := e.svc.Albums(ctx, ayseV)
	if len(list) != 1 || !list[0].Shared || list[0].SharedWith != 0 || list[0].Shares != nil || list[0].OwnerName != "ALI" || list[0].Count != 4 {
		t.Fatalf("ayse albums %+v", list)
	}
	d, err = e.svc.AlbumDetail(ctx, ayseV, al.ID)
	if err != nil || len(d.Items) != 4 || d.Album.Shares != nil {
		t.Fatalf("ayse detail %v %+v", err, d.Album)
	}
	for _, it := range d.Items {
		if it.Location != nil {
			t.Fatal("location leaked through album share")
		}
	}
	if _, err := e.svc.AddItems(ctx, ayse, al.ID, []int64{y1}); status(err) != 403 {
		t.Fatalf("share viewer add: %v", err)
	}
	if err := e.svc.DeleteAlbum(ctx, ayse, al.ID); status(err) != 403 {
		t.Fatalf("share viewer delete: %v", err)
	}
	if _, err := e.svc.SetShares(ctx, ayse, al.ID, nil); status(err) != 403 {
		t.Fatalf("share viewer reshare: %v", err)
	}
	// sahip listesi paylaşımları içerir
	list, _ = e.svc.Albums(ctx, ali)
	if len(list) != 1 || list[0].SharedWith != 1 || len(list[0].Shares) != 1 {
		t.Fatalf("ali albums %+v", list)
	}
	// okuma kancası: sadece albümdeki öğeler
	if !e.svc.ReadHook(ctx, "ayse", p1) || !e.svc.ReadHook(ctx, "ayse", v1) {
		t.Fatal("hook denies album item")
	}
	if e.svc.ReadHook(ctx, "ayse", p3) || e.svc.ReadHook(ctx, "can", p1) || e.svc.ReadHook(ctx, "ayse", y1) {
		t.Fatal("hook grants non-album item")
	}
	// çöpe atılan öğe: albümde görünmez, kanca reddeder
	e.exec(t, "UPDATE kokpit_files SET deleted_at = 9 WHERE id = ?", v1)
	if e.svc.ReadHook(ctx, "ayse", v1) {
		t.Fatal("hook grants trashed item")
	}
	if d, _ = e.svc.AlbumDetail(ctx, ayse, al.ID); len(d.Items) != 3 || d.Album.Count != 3 {
		t.Fatalf("trashed still listed: %v", ids(d.Items))
	}
	e.exec(t, "UPDATE kokpit_files SET deleted_at = NULL WHERE id = ?", v1)
	// albümden çıkarma
	if err := e.svc.RemoveItem(ctx, ali, al.ID, p2); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveItem(ctx, ali, al.ID, p2); status(err) != 404 {
		t.Fatalf("remove twice: %v", err)
	}
	if e.svc.ReadHook(ctx, "ayse", p2) {
		t.Fatal("hook grants removed item")
	}
	if d, _ = e.svc.AlbumDetail(ctx, ali, al.ID); d.Album.CoverID == nil || *d.Album.CoverID == p2 {
		t.Fatalf("cover not reset: %v", d.Album.CoverID)
	}
	// paylaşımı kaldırma: erişim biter
	if sh, err = e.svc.SetShares(ctx, ali, al.ID, []string{}); err != nil || len(sh) != 0 {
		t.Fatalf("unshare %v %v", sh, err)
	}
	if e.svc.ReadHook(ctx, "ayse", p1) {
		t.Fatal("hook grants after unshare")
	}
	if _, err := e.svc.AlbumDetail(ctx, ayse, al.ID); status(err) != 404 {
		t.Fatalf("detail after unshare: %v", err)
	}
	if list, _ = e.svc.Albums(ctx, ayse); len(list) != 0 {
		t.Fatalf("ayse still sees %+v", list)
	}
	// silme
	e.svc.SetShares(ctx, ali, al.ID, []string{"ayse", "can"})
	if err := e.svc.DeleteAlbum(ctx, ali, al.ID); err != nil {
		t.Fatal(err)
	}
	if e.svc.ReadHook(ctx, "can", p1) {
		t.Fatal("hook grants after delete")
	}
	if list, _ = e.svc.Albums(ctx, ali); len(list) != 0 {
		t.Fatal("album not deleted")
	}
	var left int
	e.raw.QueryRow("SELECT COUNT(*) FROM kokpit_album_items").Scan(&left)
	if left != 0 {
		t.Fatal("items not cascaded")
	}
	if err := e.svc.DeleteAlbum(ctx, ali, al.ID); status(err) != 404 {
		t.Fatalf("delete twice: %v", err)
	}
}
