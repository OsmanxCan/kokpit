package notes

// Gerçek MySQL/MariaDB ve PostgreSQL ile entegrasyon testleri (ortam değişkenleri
// yoksa atlanır):
//
//	KOKPIT_TEST_MYSQL=mysql://kokpit:kokpit-test@127.0.0.1:3306/testdb
//	KOKPIT_TEST_PG=postgres://postgres:kokpit-test@127.0.0.1:5432/testdb
//
// Diğer paketlerin testleriyle çakışmamak için ayrı bir veritabanı (kp_notes_test)
// oluşturulur ve sonunda silinir.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/attachments"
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
	return dbconn.Input{Name: "notes " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
		Password: pw, Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
}

// freshDB in'deki sunucuda boş bir veritabanı oluşturur ve onu gösteren girdiyi döner.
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
	att *attachments.Attachments
	dir string
	raw *sql.DB
	pg  bool
}

func setup(t *testing.T, in dbconn.Input) *env {
	t.Helper()
	in = freshDB(t, in, "kp_notes_test")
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
	if res, err := m.Setup(ctx, c.ID); err != nil || res.To != workspace.Latest() {
		t.Fatalf("kurulum: %+v %v", res, err)
	}
	p, _ := dbconn.Normalize(in)
	raw, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	attDir := filepath.Join(dir, "calisma-alani", "ekler")
	att := attachments.New(m, attDir)
	svc := New(m, att)
	targets := map[string]bool{"ali": true, "veli": true, "ayse": true, "zeki": true, "yonetici": true}
	svc.ShareTarget = func(u string) bool { return targets[u] }
	svc.Names = userref.Identity(func(u string) string {
		if u == "ali" {
			return "Ali Yılmaz"
		}
		return ""
	})
	return &env{m: m, svc: svc, att: att, dir: attDir, raw: raw, pg: in.Engine == "postgres"}
}

func TestNotesMySQL(t *testing.T)    { runNotes(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestNotesPostgres(t *testing.T) { runNotes(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func status(err error) int {
	if err == nil {
		return 200
	}
	var ce *ConflictError
	if errors.As(err, &ce) {
		return 409
	}
	return workspace.StatusOf(err)
}

func role(level roles.Level) roles.Role {
	return roles.Role{ID: "r-" + string(level), Apps: map[string]roles.Level{roles.AppNotes: level}}
}

func ids(list []Summary) string {
	var s []string
	for _, n := range list {
		s = append(s, n.Title)
	}
	return strings.Join(s, ",")
}

func runNotes(t *testing.T, in dbconn.Input) {
	e := setup(t, in)
	s := e.svc
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ali := Actor{User: "ali", Level: roles.Edit}
	veli := Actor{User: "veli", Level: roles.Edit}
	ayse := Actor{User: "ayse", Level: roles.View}
	zeki := Actor{User: "zeki", Level: roles.Edit}
	adm := Actor{User: "yonetici", Level: roles.Manage}

	// ---- oluşturma ----
	if _, err := s.Create(ctx, ayse, Input{Title: "x"}); status(err) != 403 {
		t.Fatalf("view create: %v", err)
	}
	a, err := s.Create(ctx, ali, Input{Title: "  Toplantı\x00 notları ", Body: "# Gündem\r\n- madde **bir**", Tags: []string{"İş", "Acil", "acil"}})
	if err != nil {
		t.Fatal(err)
	}
	if a.Title != "Toplantı notları" || a.Body != "# Gündem\n- madde **bir**" || a.Version != 1 || !a.IsOwner || !a.CanEdit ||
		a.Owner != "ali" || a.OwnerName != "Ali Yılmaz" || a.UpdatedBy != "ali" || a.CreatedAt == 0 || a.Shares == nil || len(a.Shares) != 0 ||
		a.Attachments == nil || len(a.Tags) != 2 || a.Tags[0] != "acil" {
		t.Fatalf("oluşturulan: %+v", a)
	}

	// ---- gizlilik: sahibi dışında kimse (yönetici dahil) göremez ----
	for _, x := range []Actor{veli, ayse, zeki, adm} {
		if _, err := s.Get(ctx, x, a.ID); status(err) != 404 {
			t.Fatalf("%s özel notu okudu: %v", x.User, err)
		}
		if l, err := s.List(ctx, x, Filter{}); err != nil || len(l) != 0 {
			t.Fatalf("%s listesi: %v %v", x.User, ids(l), err)
		}
		if _, err := s.Update(ctx, x, a.ID, Patch{Title: ptr("hack"), Version: 1}); status(err) != 404 {
			t.Fatalf("%s güncelledi: %v", x.User, err)
		}
		if err := s.Delete(ctx, x, a.ID); status(err) != 404 {
			t.Fatalf("%s sildi: %v", x.User, err)
		}
		if _, err := s.SetShares(ctx, x, a.ID, nil); status(err) != 404 {
			t.Fatalf("%s paylaştı: %v", x.User, err)
		}
	}

	// ---- paylaşım ----
	if _, err := s.SetShares(ctx, ali, a.ID, []ShareInput{{Username: "pasif"}}); status(err) != 400 {
		t.Fatalf("pasif kullanıcı: %v", err)
	}
	added, err := s.SetShares(ctx, ali, a.ID, []ShareInput{{Username: "veli"}, {Username: "ayse"}, {Username: "veli"}})
	if err != nil || strings.Join(added, ",") != "veli,ayse" {
		t.Fatalf("paylaş: %v %v", added, err)
	}
	nl := e.m.List(ctx, "veli", 0)
	if nl.Unread != 1 || nl.Items[0].Kind != "note_shared" || nl.Items[0].Link != "/notlar?not="+strconv.FormatInt(a.ID, 10) || !strings.Contains(nl.Items[0].Body, "Toplantı") {
		t.Fatalf("paylaşım bildirimi: %+v", nl)
	}
	if e.m.List(ctx, "ali", 0).Unread != 0 {
		t.Fatal("sahibine bildirim gitti")
	}
	g, err := s.Get(ctx, veli, a.ID)
	if err != nil || g.CanEdit || g.IsOwner || g.Shares != nil || g.FolderID != nil {
		t.Fatalf("paylaşılan (görüntüle): %+v %v", g, err)
	}
	if _, err := s.Update(ctx, veli, a.ID, Patch{Title: ptr("x"), Version: 1}); status(err) != 403 {
		t.Fatalf("salt okunur paylaşım düzenlendi: %v", err)
	}
	l, _ := s.List(ctx, veli, Filter{Shared: "1"})
	if len(l) != 1 || !l[0].Shared || l[0].CanEdit || l[0].SharedWith != 0 || l[0].OwnerName != "Ali Yılmaz" {
		t.Fatalf("paylaşılanlar: %+v", l)
	}
	if l, _ := s.List(ctx, veli, Filter{Shared: "0"}); len(l) != 0 {
		t.Fatal("shared=0 paylaşılanı gösterdi")
	}
	if l, _ := s.List(ctx, ali, Filter{}); len(l) != 1 || l[0].SharedWith != 2 || l[0].Shared || !l[0].CanEdit {
		t.Fatalf("sahibin listesi: %+v", l)
	}
	// düzenleme izni ver: yeni kişi yok → bildirim yok
	if added, err := s.SetShares(ctx, ali, a.ID, []ShareInput{{Username: "veli", CanEdit: true}, {Username: "ayse", CanEdit: true}}); err != nil || len(added) != 0 {
		t.Fatalf("izin değiştir: %v %v", added, err)
	}
	if e.m.List(ctx, "veli", 0).Unread != 1 {
		t.Fatal("tekrar bildirim")
	}
	// veli (düzenleyebilir): başlık/gövde/etiket değişir; sahip alanları yok sayılır
	u, err := s.Update(ctx, veli, a.ID, Patch{Title: ptr("Veli düzenledi"), Body: ptr("yeni gövde"), Tags: &[]string{"Veli"}, Pinned: ptr(true), Archived: ptr(true), Version: 1})
	if err != nil || u.Title != "Veli düzenledi" || u.Version != 2 || u.UpdatedBy != "veli" || u.Pinned || u.Archived || strings.Join(u.Tags, ",") != "veli" || !u.CanEdit {
		t.Fatalf("editör güncellemesi: %+v %v", u, err)
	}
	// ayse: paylaşımda düzenleme izni var ama uygulama seviyesi view → düzenleyemez
	if g, _ := s.Get(ctx, ayse, a.ID); g.CanEdit {
		t.Fatal("view seviyesinde canEdit")
	}
	if _, err := s.Update(ctx, ayse, a.ID, Patch{Title: ptr("x"), Version: 2}); status(err) != 403 {
		t.Fatalf("view seviyesi düzenledi: %v", err)
	}
	// sürüm çakışması: ali eski sürümle kaydetmeye çalışır
	_, err = s.Update(ctx, ali, a.ID, Patch{Body: ptr("ali'nin eski hali"), Version: 1})
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Current.Version != 2 || ce.Current.Title != "Veli düzenledi" || !ce.Current.IsOwner || ce.Current.Attachments == nil {
		t.Fatalf("çakışma: %v", err)
	}
	if g, _ := s.Get(ctx, ali, a.ID); g.Body != "yeni gövde" {
		t.Fatal("çakışmada üzerine yazıldı")
	}
	// eşzamanlı kayıt: aynı sürümle sadece biri başarılı olur, diğerleri güncel hali alır
	{
		c, _ := s.Create(ctx, ali, Input{Title: "yarış"})
		const k = 6
		errs := make(chan error, k)
		for i := 0; i < k; i++ {
			go func(i int) {
				_, err := s.Update(ctx, ali, c.ID, Patch{Body: ptr("sürüm " + strconv.Itoa(i)), Version: 1})
				errs <- err
			}(i)
		}
		ok := 0
		for i := 0; i < k; i++ {
			err := <-errs
			var ce *ConflictError
			switch {
			case err == nil:
				ok++
			case errors.As(err, &ce):
				if ce.Current.Version != 2 || !strings.HasPrefix(ce.Current.Body, "sürüm ") {
					t.Fatalf("yarış çakışması eski hali döndü: %+v", ce.Current)
				}
			default:
				t.Fatalf("yarış: %v", err)
			}
		}
		if ok != 1 {
			t.Fatalf("yarışta %d başarılı kayıt", ok)
		}
		if err := s.Delete(ctx, ali, c.ID); err != nil {
			t.Fatal(err)
		}
	}
	// sahibe özel işlemler
	if err := s.Delete(ctx, veli, a.ID); status(err) != 403 {
		t.Fatalf("editör sildi: %v", err)
	}
	if _, err := s.SetShares(ctx, veli, a.ID, nil); status(err) != 403 {
		t.Fatalf("editör paylaştı: %v", err)
	}
	// view seviyesindeki sahip kendi notunu okur ama değiştiremez
	aliView := Actor{User: "ali", Level: roles.View}
	if g, err := s.Get(ctx, aliView, a.ID); err != nil || g.CanEdit {
		t.Fatalf("view sahibi: %+v %v", g, err)
	}
	if err := s.Delete(ctx, aliView, a.ID); status(err) != 403 {
		t.Fatalf("view sahibi sildi: %v", err)
	}

	// ---- arama (özel karakterler) ----
	mk := func(x Actor, title, body string, tags ...string) Note {
		t.Helper()
		n, err := s.Create(ctx, x, Input{Title: title, Body: body, Tags: tags})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	mk(ali, "Yüzde 100% kesin", "alt_çizgi ve ünlem! işareti", "proje")
	mk(ali, "1000 adet", "altxçizgi", "proje")
	mk(ali, "Merhaba DÜNYA", `ters\bölü 'tırnak'`)
	mk(zeki, "Zeki'nin 100% gizli notu", "alt_çizgi")
	search := func(q string) string {
		t.Helper()
		l, err := s.List(ctx, ali, Filter{Q: q})
		if err != nil {
			t.Fatal(err)
		}
		return ids(l)
	}
	for q, want := range map[string]string{
		"0%":          "Yüzde 100% kesin",
		"%":           "Yüzde 100% kesin",
		"_":           "Yüzde 100% kesin",
		"alt_":        "Yüzde 100% kesin",
		"!":           "Yüzde 100% kesin",
		"merhaba dü":  "Merhaba DÜNYA",
		"MERHABA":     "Merhaba DÜNYA",
		`\b`:          "Merhaba DÜNYA",
		"'tırnak'":    "Merhaba DÜNYA",
		"zeki":        "", // başkasının notu aramada çıkmaz
		"yeni gövde":  "Veli düzenledi",
		"bulunamayan": "",
	} {
		if got := search(q); got != want {
			t.Errorf("arama %q = %q, beklenen %q", q, got, want)
		}
	}
	// etiket süzgeci ve etiket sayıları
	if l, _ := s.List(ctx, ali, Filter{Tag: "PROJE"}); len(l) != 2 {
		t.Fatalf("etiket süzgeci: %s", ids(l))
	}
	tags, err := s.Tags(ctx, ali)
	if err != nil || len(tags) != 2 || tags[0].Tag != "proje" || tags[0].Count != 2 || tags[1].Tag != "veli" {
		t.Fatalf("etiketler: %+v %v", tags, err)
	}
	if tags, _ := s.Tags(ctx, veli); len(tags) != 0 {
		t.Fatalf("başkasının etiketleri: %+v", tags)
	}

	// ---- klasörler ----
	if _, err := s.CreateFolder(ctx, ayse, FolderInput{Name: "x"}); status(err) != 403 {
		t.Fatal("view klasör")
	}
	f1, err := s.CreateFolder(ctx, ali, FolderInput{Name: "İş"})
	if err != nil {
		t.Fatal(err)
	}
	f2, _ := s.CreateFolder(ctx, ali, FolderInput{Name: "Alt", ParentID: &f1.ID})
	f3, _ := s.CreateFolder(ctx, ali, FolderInput{Name: "Torun", ParentID: &f2.ID})
	if f2.ParentID == nil || *f2.ParentID != f1.ID {
		t.Fatalf("alt klasör: %+v", f2)
	}
	if _, err := s.UpdateFolder(ctx, ali, f1.ID, FolderInput{Name: "İş", ParentID: &f3.ID}); status(err) != 400 {
		t.Fatalf("döngü: %v", err)
	}
	if _, err := s.UpdateFolder(ctx, ali, f1.ID, FolderInput{Name: "İş", ParentID: &f1.ID}); status(err) != 400 {
		t.Fatalf("kendi içine: %v", err)
	}
	if r, err := s.UpdateFolder(ctx, ali, f3.ID, FolderInput{Name: "Torun 2", ParentID: &f1.ID}); err != nil || r.Name != "Torun 2" || *r.ParentID != f1.ID {
		t.Fatalf("taşı: %+v %v", r, err)
	}
	s.UpdateFolder(ctx, ali, f3.ID, FolderInput{Name: "Torun", ParentID: &f2.ID})
	// başkasının klasörü kullanılamaz
	if _, err := s.Create(ctx, zeki, Input{Title: "x", FolderID: &f1.ID}); status(err) != 404 {
		t.Fatalf("başkasının klasörüne not: %v", err)
	}
	if _, err := s.CreateFolder(ctx, zeki, FolderInput{Name: "x", ParentID: &f1.ID}); status(err) != 404 {
		t.Fatalf("başkasının klasörüne klasör: %v", err)
	}
	if _, err := s.UpdateFolder(ctx, zeki, f1.ID, FolderInput{Name: "x"}); status(err) != 404 {
		t.Fatalf("başkasının klasörü: %v", err)
	}
	if err := s.DeleteFolder(ctx, zeki, f1.ID); status(err) != 404 {
		t.Fatalf("başkasının klasörü silindi: %v", err)
	}
	if fs, _ := s.Folders(ctx, zeki); len(fs) != 0 {
		t.Fatal("başkasının klasörleri görünüyor")
	}
	inF2, _ := s.Create(ctx, ali, Input{Title: "Klasördeki", FolderID: &f2.ID})
	// veli (editör) notun klasörünü değiştiremez
	if _, err := s.Update(ctx, ali, a.ID, Patch{FolderID: pp(&f1.ID), Version: 2}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.List(ctx, ali, Filter{Folder: strconv.FormatInt(f2.ID, 10)}); ids(l) != "Klasördeki" {
		t.Fatalf("klasör süzgeci: %s", ids(l))
	}
	if l, _ := s.List(ctx, veli, Filter{Folder: strconv.FormatInt(f1.ID, 10)}); len(l) != 0 {
		t.Fatal("başkasının klasör süzgeci")
	}
	if l, _ := s.List(ctx, ali, Filter{Folder: "none"}); len(l) != 3 {
		t.Fatalf("klasörsüz: %s", ids(l))
	}
	fs, _ := s.Folders(ctx, ali)
	counts := map[int64]int{}
	for _, f := range fs {
		counts[f.ID] = f.Count
	}
	if len(fs) != 3 || counts[f1.ID] != 1 || counts[f2.ID] != 1 || counts[f3.ID] != 0 {
		t.Fatalf("klasörler: %+v", fs)
	}
	if g, _ := s.Get(ctx, veli, a.ID); g.FolderID != nil {
		t.Fatal("paylaşılan kişiye sahibin klasörü gösterildi")
	}
	if err := s.DeleteFolder(ctx, ali, f2.ID); err != nil {
		t.Fatal(err)
	}
	fs, _ = s.Folders(ctx, ali)
	if len(fs) != 2 {
		t.Fatalf("silme sonrası: %+v", fs)
	}
	for _, f := range fs {
		if f.ID == f3.ID && (f.ParentID == nil || *f.ParentID != f1.ID) {
			t.Fatalf("alt klasör üste taşınmadı: %+v", f)
		}
	}
	if g, _ := s.Get(ctx, ali, inF2.ID); g.FolderID != nil {
		t.Fatal("not klasörsüz kalmadı")
	}
	// klasör null ile kaldırılır
	cur, _ := s.Get(ctx, ali, a.ID)
	if u, err := s.Update(ctx, ali, a.ID, Patch{FolderID: pp(nil), Version: cur.Version}); err != nil || u.FolderID != nil {
		t.Fatalf("klasörden çıkar: %+v %v", u, err)
	}

	// ---- sabitleme ve arşiv ----
	cur, _ = s.Get(ctx, ali, inF2.ID)
	if _, err := s.Update(ctx, ali, inF2.ID, Patch{Pinned: ptr(true), Version: cur.Version}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.List(ctx, ali, Filter{}); len(l) == 0 || l[0].Title != "Klasördeki" || !l[0].Pinned {
		t.Fatalf("sabitlenen önce: %s", ids(l))
	}
	cur, _ = s.Get(ctx, ali, inF2.ID)
	if _, err := s.Update(ctx, ali, inF2.ID, Patch{Archived: ptr(true), Version: cur.Version}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.List(ctx, ali, Filter{}); strings.Contains(ids(l), "Klasördeki") {
		t.Fatal("arşivlenen listede")
	}
	if l, _ := s.List(ctx, ali, Filter{Archived: true}); ids(l) != "Klasördeki" {
		t.Fatalf("arşiv: %s", ids(l))
	}

	// ---- ekler ----
	png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), bytes.Repeat([]byte{1}, 100)...)
	up := func(x Actor, r roles.Role, ref int64, name string, data []byte) (attachments.Info, error) {
		return e.att.Upload(ctx, x.User, r, Kind, ref, name, bytes.NewReader(data))
	}
	i1, err := up(ali, role(roles.Edit), a.ID, "../resim.png", png)
	if err != nil || i1.Mime != "image/png" || i1.Filename != "resim.png" || i1.Size != int64(len(png)) || i1.URL != "/api/attachments/"+strconv.FormatInt(i1.ID, 10) {
		t.Fatalf("yükle: %+v %v", i1, err)
	}
	i2, err := up(veli, role(roles.Edit), a.ID, "belge.html", []byte("<html><script>alert(1)</script>"))
	if err != nil || i2.Mime != "text/html" {
		t.Fatalf("editör yükledi: %+v %v", i2, err)
	}
	if _, err := up(ayse, role(roles.View), a.ID, "x.txt", []byte("x")); status(err) != 403 {
		t.Fatalf("view yükledi: %v", err)
	}
	if _, err := up(zeki, role(roles.Edit), a.ID, "x.txt", []byte("x")); status(err) != 404 {
		t.Fatalf("yabancı yükledi: %v", err)
	}
	if _, err := up(adm, roles.Role{ID: roles.Admin}, a.ID, "x.txt", []byte("x")); status(err) != 404 {
		t.Fatalf("yönetici yükledi: %v", err)
	}
	if _, err := up(ali, roles.Role{ID: "yok"}, a.ID, "x.txt", []byte("x")); status(err) != 404 {
		t.Fatalf("notes izni olmayan yükledi: %v", err)
	}
	if _, err := up(ali, role(roles.Edit), a.ID, "bos.txt", nil); status(err) != 400 {
		t.Fatalf("boş dosya: %v", err)
	}
	if _, err := e.att.Upload(ctx, "ali", role(roles.Edit), Kind, a.ID, "buyuk.bin", io.LimitReader(zeroReader{}, attachments.MaxSize+1)); status(err) != 413 {
		t.Fatalf("büyük dosya: %v", err)
	}
	if _, err := e.att.Upload(ctx, "ali", role(roles.Edit), Kind, a.ID, "tam.bin", io.LimitReader(zeroReader{}, attachments.MaxSize)); err != nil {
		t.Fatalf("20 MB tam sınır: %v", err)
	}
	if _, err := e.att.Upload(ctx, "ali", role(roles.Edit), "task", a.ID, "x", strings.NewReader("x")); status(err) != 400 {
		t.Fatalf("kayıtsız tür: %v", err)
	}
	// dosya izinleri ve geçici dosya kalmaması
	if fi, err := os.Stat(e.dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("klasör izni: %v %v", fi.Mode(), err)
	}
	ents, _ := os.ReadDir(e.dir)
	if len(ents) != 3 {
		t.Fatalf("diskteki dosyalar: %d", len(ents))
	}
	for _, en := range ents {
		fi, _ := en.Info()
		if strings.HasPrefix(en.Name(), ".") || fi.Mode().Perm() != 0o600 {
			t.Fatalf("dosya: %s %v", en.Name(), fi.Mode())
		}
	}
	// okuma: paylaşılan herkes (view dahil); yabancı ve yönetici göremez
	for _, x := range []struct {
		a    Actor
		r    roles.Role
		want int
	}{{ali, role(roles.Edit), 200}, {veli, role(roles.Edit), 200}, {ayse, role(roles.View), 200}, {zeki, role(roles.Edit), 404}, {adm, roles.Role{ID: roles.Admin}, 404}, {ayse, roles.Role{ID: "yok"}, 404}} {
		info, f, err := e.att.Open(ctx, x.a.User, x.r, i1.ID)
		if status(err) != x.want {
			t.Fatalf("%s okuma: %v", x.a.User, err)
		}
		if f != nil {
			b, _ := io.ReadAll(f)
			f.Close()
			if !bytes.Equal(b, png) || info.Filename != "resim.png" {
				t.Fatal("içerik")
			}
		}
	}
	g, _ = s.Get(ctx, ayse, a.ID)
	if len(g.Attachments) != 3 || g.Attachments[0].ID != i1.ID {
		t.Fatalf("not ekleri: %+v", g.Attachments)
	}
	// silme: düzenleme izni gerekir
	if err := e.att.Delete(ctx, "ayse", role(roles.View), i1.ID); status(err) != 403 {
		t.Fatalf("view sildi: %v", err)
	}
	if err := e.att.Delete(ctx, "zeki", role(roles.Edit), i1.ID); status(err) != 404 {
		t.Fatalf("yabancı sildi: %v", err)
	}
	if err := e.att.Delete(ctx, "veli", role(roles.Edit), i2.ID); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(e.dir); len(ents) != 2 {
		t.Fatalf("silinen ekin dosyası kaldı: %d", len(ents))
	}
	// paylaşım kaldırılınca erişim de kalkar
	if _, err := s.SetShares(ctx, ali, a.ID, []ShareInput{{Username: "ayse"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.att.Open(ctx, "veli", role(roles.Edit), i1.ID); status(err) != 404 {
		t.Fatalf("paylaşımı kalkan okudu: %v", err)
	}
	if _, err := s.Get(ctx, veli, a.ID); status(err) != 404 {
		t.Fatalf("paylaşımı kalkan not: %v", err)
	}

	// ---- not silinince ekleri ve paylaşımları da silinir ----
	other, _ := s.Create(ctx, ali, Input{Title: "başka"})
	keep, _ := up(ali, role(roles.Edit), other.ID, "kalsin.txt", []byte("kalsın"))
	if err := s.Delete(ctx, ali, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, ali, a.ID); status(err) != 404 {
		t.Fatal("silinen not duruyor")
	}
	ents, _ = os.ReadDir(e.dir)
	if len(ents) != 1 {
		t.Fatalf("not silinince dosyalar kaldı: %d", len(ents))
	}
	var n int
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_attachments WHERE kind = 'note' AND ref_id = ?", e.pg), a.ID).Scan(&n)
	if n != 0 {
		t.Fatal("ek kayıtları kaldı")
	}
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_note_shares WHERE note_id = ?", e.pg), a.ID).Scan(&n)
	if n != 0 {
		t.Fatal("paylaşımlar kaldı")
	}
	if _, f, err := e.att.Open(ctx, "ali", role(roles.Edit), keep.ID); err != nil {
		t.Fatalf("başka notun eki etkilendi: %v", err)
	} else {
		f.Close()
	}
	// veritabanı hâlâ hazır (hatalar bağlantıyı "düşmüş" saydırmadı)
	if st := e.m.Status(ctx); !st.Ready {
		t.Fatalf("durum: %+v", st)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func ptr[T any](v T) *T { return &v }

func pp(v *int64) **int64 { return &v }
