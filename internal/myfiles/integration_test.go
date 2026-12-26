package myfiles

// Gerçek MySQL/MariaDB ve PostgreSQL ile entegrasyon testleri (ortam değişkenleri
// yoksa atlanır):
//
//	KOKPIT_TEST_MYSQL=mysql://kokpit:kokpit-test@127.0.0.1:3306/testdb
//	KOKPIT_TEST_PG=postgres://postgres:kokpit-test@127.0.0.1:5432/testdb
//
// Diğer paketlerin testleriyle çakışmamak için ayrı bir veritabanı (kp_files_test)
// oluşturulur ve sonunda silinir.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	return dbconn.Input{Name: "files " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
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
	m     *workspace.Manager
	s     *Service
	raw   *sql.DB
	pg    bool
	mu    sync.Mutex
	quota map[string]int64
}

func setup(t *testing.T, in dbconn.Input) *env {
	t.Helper()
	in = freshDB(t, in, "kp_files_test")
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
	e := &env{m: m, raw: raw, pg: in.Engine == "postgres", quota: map[string]int64{}}
	s := New(m, filepath.Join(dir, "dosyalar"))
	targets := map[string]bool{"ali": true, "veli": true, "zeki": true, "yonetici": true}
	s.ShareTarget = func(u string) bool { return targets[u] }
	s.Names = userref.Identity(func(u string) string {
		if u == "ali" {
			return "Ali Yılmaz"
		}
		return ""
	})
	s.Quota = func(u string) int64 {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.quota[u]
	}
	s.Install()
	t.Cleanup(func() { def.CompareAndSwap(s, nil) })
	e.s = s
	return e
}

func (e *env) setQuota(u string, n int64) {
	e.mu.Lock()
	e.quota[u] = n
	e.mu.Unlock()
}

func TestFilesMySQL(t *testing.T)    { runFiles(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestFilesPostgres(t *testing.T) { runFiles(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func status(err error) int {
	if err == nil {
		return 200
	}
	var ce *ConflictError
	var oe *OffsetError
	if errors.As(err, &ce) || errors.As(err, &oe) {
		return 409
	}
	return workspace.StatusOf(err)
}

func ed(u string) Actor { return Actor{User: u, Level: roles.Edit} }
func vw(u string) Actor { return Actor{User: u, Level: roles.View} }

func ptr(id int64) *int64 { return &id }

func names(items []File) string {
	var n []string
	for _, f := range items {
		n = append(n, f.Name)
	}
	return strings.Join(n, ",")
}

func runFiles(t *testing.T, in dbconn.Input) {
	e := setup(t, in)
	ctx := context.Background()
	s := e.s
	must := func(f File, err error) File {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	expect := func(code int, err error, what string) {
		t.Helper()
		if got := status(err); got != code {
			t.Fatalf("%s: %d (%v), want %d", what, got, err, code)
		}
	}
	upload := func(a Actor, parent *int64, name, content string) File {
		t.Helper()
		return must(s.Upload(ctx, a, parent, name, false, strings.NewReader(content)))
	}
	read := func(a Actor, id int64) string {
		t.Helper()
		_, fh, err := s.Open(ctx, a, id)
		if err != nil {
			t.Fatal(err)
		}
		defer fh.Close()
		b, _ := io.ReadAll(fh)
		return string(b)
	}

	t.Run("tree", func(t *testing.T) {
		docs := must(s.CreateFolder(ctx, ed("ali"), nil, "Belgeler", false))
		if !docs.IsDir || docs.Owner != "ali" || docs.OwnerName != "Ali Yılmaz" || docs.ParentID != nil || !docs.CanEdit || docs.Shared {
			t.Fatalf("folder: %+v", docs)
		}
		expect(409, func() error { _, err := s.CreateFolder(ctx, ed("ali"), nil, "Belgeler", false); return err }(), "duplicate folder")
		d2 := must(s.CreateFolder(ctx, ed("ali"), nil, "Belgeler", true))
		if d2.Name != "Belgeler (2)" {
			t.Fatalf("autoRename: %q", d2.Name)
		}
		// büyük/küçük harf farklı adlar ayrı öğe
		must(s.CreateFolder(ctx, ed("ali"), nil, "belgeler", false))
		expect(400, func() error { _, err := s.CreateFolder(ctx, ed("ali"), nil, "../x", false); return err }(), "bad name")
		expect(403, func() error { _, err := s.CreateFolder(ctx, vw("ali"), nil, "x", false); return err }(), "view level create")
		sub := must(s.CreateFolder(ctx, ed("ali"), &docs.ID, "Alt", false))
		f := upload(ed("ali"), &sub.ID, "not.txt", "merhaba")
		if f.Kind != KindText || f.Size != 7 || f.Owner != "ali" || f.Version != 1 || *f.ParentID != sub.ID {
			t.Fatalf("file: %+v", f)
		}
		expect(409, func() error {
			_, err := s.Upload(ctx, ed("ali"), &sub.ID, "not.txt", false, strings.NewReader("x"))
			return err
		}(), "duplicate upload")
		l, err := s.List(ctx, ed("ali"), ListQuery{Parent: strconv.FormatInt(sub.ID, 10)})
		if err != nil || l.Folder == nil || l.Folder.ID != sub.ID || len(l.Path) != 2 || l.Path[0].Name != "Belgeler" || l.Path[1].Name != "Alt" || names(l.Items) != "not.txt" || l.Usage.Used != 7 {
			t.Fatalf("list: %+v %v", l, err)
		}
		l, _ = s.List(ctx, ed("ali"), ListQuery{})
		if names(l.Items) != "Belgeler,belgeler,Belgeler (2)" && names(l.Items) != "Belgeler,Belgeler (2),belgeler" {
			t.Fatalf("root: %s", names(l.Items))
		}
		// arama (LIKE kaçışlı) ve tür süzgeci
		upload(ed("ali"), nil, "yüzde_100%.txt", "x")
		l, _ = s.List(ctx, ed("ali"), ListQuery{Q: "_100%"})
		if names(l.Items) != "yüzde_100%.txt" {
			t.Fatalf("search: %s", names(l.Items))
		}
		l, _ = s.List(ctx, ed("ali"), ListQuery{Q: "NOT"})
		if names(l.Items) != "not.txt" {
			t.Fatalf("search case: %s", names(l.Items))
		}
		l, _ = s.List(ctx, ed("ali"), ListQuery{View: "recent", Kind: "text"})
		if len(l.Items) != 2 {
			t.Fatalf("recent: %s", names(l.Items))
		}
		// yeniden adlandırma ve taşıma
		r := must(s.Update(ctx, ed("ali"), f.ID, Patch{Name: strPtr("yeni.txt")}))
		if r.Name != "yeni.txt" {
			t.Fatal(r.Name)
		}
		expect(409, func() error { _, err := s.Update(ctx, ed("ali"), f.ID, Patch{Version: 99}); return err }(), "version mismatch")
		root := (*int64)(nil)
		r = must(s.Update(ctx, ed("ali"), f.ID, Patch{ParentID: &root}))
		if r.ParentID != nil {
			t.Fatal("move to root")
		}
		// klasör kendi içine taşınamaz
		docsP := &docs.ID
		subP := &sub.ID
		expect(400, func() error { _, err := s.Update(ctx, ed("ali"), docs.ID, Patch{ParentID: &subP}); return err }(), "move into descendant")
		expect(400, func() error { _, err := s.Update(ctx, ed("ali"), docs.ID, Patch{ParentID: &docsP}); return err }(), "move into self")
		// hedefte aynı ad: 409, autoRename ile "(2)"
		upload(ed("ali"), &sub.ID, "yeni.txt", "baska")
		expect(409, func() error { _, err := s.Update(ctx, ed("ali"), f.ID, Patch{ParentID: &subP}); return err }(), "move conflict")
		r = must(s.Update(ctx, ed("ali"), f.ID, Patch{ParentID: &subP, AutoRename: true}))
		if r.Name != "yeni (2).txt" || *r.ParentID != sub.ID {
			t.Fatalf("move autoRename: %+v", r)
		}
		// dosyanın içine taşınamaz
		fp := &f.ID
		expect(400, func() error { _, err := s.Update(ctx, ed("ali"), d2.ID, Patch{ParentID: &fp}); return err }(), "move into file")
		if read(ed("ali"), f.ID) != "merhaba" {
			t.Fatal("content after move")
		}
	})

	t.Run("shares", func(t *testing.T) {
		proj := must(s.CreateFolder(ctx, ed("ali"), nil, "Proje", false))
		inner := must(s.CreateFolder(ctx, ed("ali"), &proj.ID, "İç", false))
		doc := upload(ed("ali"), &inner.ID, "plan.md", "# plan")
		priv := upload(ed("ali"), nil, "gizli.txt", "özel")
		// paylaşılmamış dosya: başkaları ve yönetici okuyamaz
		for _, u := range []string{"veli", "zeki", "yonetici"} {
			expect(404, func() error { _, err := s.Get(ctx, ed(u), priv.ID); return err }(), u+" private get")
			expect(404, func() error { _, _, err := s.Open(ctx, ed(u), priv.ID); return err }(), u+" private open")
			expect(404, CanRead(ctx, u, priv.ID), u+" private CanRead")
			expect(404, func() error { _, err := s.GetText(ctx, ed(u), priv.ID); return err }(), u+" private text")
		}
		expect(400, func() error {
			_, err := s.SetShares(ctx, ed("ali"), proj.ID, []ShareInput{{Username: "bilinmeyen"}})
			return err
		}(), "share target")
		expect(400, func() error {
			_, err := s.SetShares(ctx, ed("ali"), proj.ID, []ShareInput{{Username: "ali"}})
			return err
		}(), "share self")
		added, err := s.SetShares(ctx, ed("ali"), proj.ID, []ShareInput{{Username: "veli"}})
		if err != nil || len(added) != 1 {
			t.Fatal(added, err)
		}
		// bildirim
		if nl := e.m.List(ctx, "veli", 10); len(nl.Items) == 0 || nl.Items[0].Kind != "file_shared" || nl.Items[0].Link != "/dosyalarim?klasor="+strconv.FormatInt(proj.ID, 10) {
			t.Fatalf("notification: %+v", nl)
		}
		// iç içe paylaşım: sadece en üstteki "paylaşılanlar"da
		if _, err := s.SetShares(ctx, ed("ali"), inner.ID, []ShareInput{{Username: "veli"}}); err != nil {
			t.Fatal(err)
		}
		l, err := s.List(ctx, ed("veli"), ListQuery{View: "shared"})
		if err != nil || names(l.Items) != "Proje" || !l.Items[0].Shared || l.Items[0].CanEdit || l.Items[0].SharedWith != 0 {
			t.Fatalf("shared roots: %+v %v", l.Items, err)
		}
		// paylaşım aşağı doğru miras
		l, err = s.List(ctx, ed("veli"), ListQuery{Parent: strconv.FormatInt(inner.ID, 10)})
		if err != nil || names(l.Items) != "plan.md" || len(l.Path) != 2 || l.Path[0].ID != proj.ID {
			t.Fatalf("shared list: %+v %v", l, err)
		}
		g := must(s.Get(ctx, ed("veli"), doc.ID))
		if !g.Shared || g.CanEdit || g.Shares != nil {
			t.Fatalf("shared get: %+v", g)
		}
		if read(ed("veli"), doc.ID) != "# plan" || CanRead(ctx, "veli", doc.ID) != nil {
			t.Fatal("shared read")
		}
		// paylaşılmayan kullanıcı ve yönetici
		for _, u := range []string{"zeki", "yonetici"} {
			expect(404, func() error { _, err := s.Get(ctx, ed(u), doc.ID); return err }(), u+" get shared-to-other")
			expect(404, func() error {
				_, err := s.List(ctx, ed(u), ListQuery{Parent: strconv.FormatInt(proj.ID, 10)})
				return err
			}(), u+" list")
		}
		// görüntüleme paylaşımı: değiştiremez
		expect(403, func() error { _, err := s.CreateFolder(ctx, ed("veli"), &proj.ID, "x", false); return err }(), "view share create")
		expect(403, func() error { _, err := s.PutText(ctx, ed("veli"), doc.ID, "x", 1); return err }(), "view share edit")
		expect(403, s.Delete(ctx, ed("veli"), doc.ID), "view share delete")
		expect(403, func() error { _, err := s.SetShares(ctx, ed("veli"), proj.ID, nil); return err }(), "non-owner share")
		// düzenleme paylaşımı
		if _, err := s.SetShares(ctx, ed("ali"), proj.ID, []ShareInput{{Username: "veli", CanEdit: true}, {Username: "zeki"}}); err != nil {
			t.Fatal(err)
		}
		og := must(s.Get(ctx, ed("ali"), proj.ID))
		if og.SharedWith != 2 || len(og.Shares) != 2 || !og.Shares[0].CanEdit || og.Shares[0].Username != "veli" {
			t.Fatalf("owner shares: %+v", og)
		}
		g = must(s.Get(ctx, ed("veli"), doc.ID))
		if !g.CanEdit {
			t.Fatal("edit share canEdit")
		}
		if g := must(s.Get(ctx, vw("veli"), doc.ID)); g.CanEdit {
			t.Fatal("view level with edit share")
		}
		nf := must(s.CreateFolder(ctx, ed("veli"), &inner.ID, "Veli'nin", false))
		if nf.Owner != "ali" || !nf.Shared || !nf.CanEdit {
			t.Fatalf("created in shared: %+v", nf)
		}
		nfP := &nf.ID
		must(s.Update(ctx, ed("veli"), doc.ID, Patch{ParentID: &nfP}))
		// paylaşılan ağacın dışına (kendi köküne veya sahibin paylaşılmamış klasörüne) taşıyamaz
		root := (*int64)(nil)
		expect(403, func() error { _, err := s.Update(ctx, ed("veli"), doc.ID, Patch{ParentID: &root}); return err }(), "move out to own root")
		other := must(s.CreateFolder(ctx, ed("ali"), nil, "Paylaşılmayan", false))
		otherP := &other.ID
		expect(404, func() error { _, err := s.Update(ctx, ed("veli"), doc.ID, Patch{ParentID: &otherP}); return err }(), "move to unshared")
		// sahibi de kendi dosyasını başkasının klasörüne taşıyamaz
		vf := must(s.CreateFolder(ctx, ed("veli"), nil, "VeliKlasör", false))
		if _, err := s.SetShares(ctx, ed("veli"), vf.ID, []ShareInput{{Username: "ali", CanEdit: true}}); err != nil {
			t.Fatal(err)
		}
		vfP := &vf.ID
		expect(403, func() error { _, err := s.Update(ctx, ed("ali"), priv.ID, Patch{ParentID: &vfP}); return err }(), "move into other's folder")
		// kopyalama ise olur (hedef sahibin alanına)
		cp := must(s.Copy(ctx, ed("ali"), priv.ID, &vf.ID))
		if cp.Owner != "veli" || read(ed("veli"), cp.ID) != "özel" {
			t.Fatalf("copy into other's: %+v", cp)
		}
		// görüntüleme paylaşımlı zeki: okur, yazamaz
		if read(ed("zeki"), doc.ID) != "# plan" {
			t.Fatal("zeki read")
		}
		expect(403, func() error {
			_, err := s.Upload(ctx, ed("zeki"), &inner.ID, "z.txt", false, strings.NewReader("z"))
			return err
		}(), "zeki upload")
		// veli'nin sildiği öğe ali'nin çöp kutusuna gider
		if err := s.Delete(ctx, ed("veli"), nf.ID); err != nil {
			t.Fatal(err)
		}
		expect(404, func() error { _, err := s.Get(ctx, ed("veli"), doc.ID); return err }(), "deleted for sharee")
		l, _ = s.List(ctx, ed("ali"), ListQuery{View: "trash"})
		if names(l.Items) != "Veli'nin" {
			t.Fatalf("owner trash: %s", names(l.Items))
		}
		if l, _ := s.List(ctx, ed("veli"), ListQuery{View: "trash"}); len(l.Items) != 0 {
			t.Fatal("sharee trash")
		}
		expect(404, func() error { _, err := s.Restore(ctx, ed("veli"), nf.ID); return err }(), "sharee restore")
		must(s.Restore(ctx, ed("ali"), nf.ID))
		// paylaşımı kaldırınca erişim biter
		if _, err := s.SetShares(ctx, ed("ali"), proj.ID, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetShares(ctx, ed("ali"), inner.ID, nil); err != nil {
			t.Fatal(err)
		}
		expect(404, func() error { _, err := s.Get(ctx, ed("veli"), doc.ID); return err }(), "after unshare")
		if l, _ := s.List(ctx, ed("veli"), ListQuery{View: "shared"}); len(l.Items) != 0 {
			t.Fatalf("shared after unshare: %s", names(l.Items))
		}
	})

	t.Run("trash", func(t *testing.T) {
		tf := must(s.CreateFolder(ctx, ed("ali"), nil, "Çöp", false))
		child := must(s.CreateFolder(ctx, ed("ali"), &tf.ID, "Çocuk", false))
		f1 := upload(ed("ali"), &child.ID, "a.txt", "12345")
		f2 := upload(ed("ali"), &tf.ID, "b.txt", "123")
		// önce iç dosyayı ayrı sil, sonra klasörü
		if err := s.Delete(ctx, ed("ali"), f2.ID); err != nil {
			t.Fatal(err)
		}
		expect(409, s.Delete(ctx, ed("ali"), f2.ID), "delete twice")
		expect(409, func() error { _, err := s.DeletePermanent(ctx, ed("ali"), f1.ID); return err }(), "permanent live")
		if err := s.Delete(ctx, ed("ali"), tf.ID); err != nil {
			t.Fatal(err)
		}
		l, _ := s.List(ctx, ed("ali"), ListQuery{View: "trash"})
		if !strings.Contains(names(l.Items), "Çöp") || !strings.Contains(names(l.Items), "b.txt") || strings.Contains(names(l.Items), "a.txt") {
			t.Fatalf("trash: %s", names(l.Items))
		}
		expect(409, func() error { _, err := s.Update(ctx, ed("ali"), f1.ID, Patch{Name: strPtr("x")}); return err }(), "rename in trash")
		// kota çöpü de sayar
		u, _ := s.Usage(ctx, "ali")
		// klasörü geri yükle: ayrıca silinmiş b.txt çöpte kalır
		must(s.Restore(ctx, ed("ali"), tf.ID))
		l, _ = s.List(ctx, ed("ali"), ListQuery{Parent: strconv.FormatInt(tf.ID, 10)})
		if names(l.Items) != "Çocuk" {
			t.Fatalf("after restore: %s", names(l.Items))
		}
		if read(ed("ali"), f1.ID) != "12345" {
			t.Fatal("restored content")
		}
		// klasörü silinmişken b.txt geri yüklenirse köke döner (klasör canlıysa kendi yerine)
		rb := must(s.Restore(ctx, ed("ali"), f2.ID))
		if rb.ParentID == nil || *rb.ParentID != tf.ID {
			t.Fatalf("restore into live parent: %+v", rb)
		}
		if err := s.Delete(ctx, ed("ali"), tf.ID); err != nil {
			t.Fatal(err)
		}
		u2, _ := s.Usage(ctx, "ali")
		if u2.Used != u.Used || u.Used < 8 {
			t.Fatalf("usage counts trash: %d %d", u.Used, u2.Used)
		}
		// kalıcı silme: blob'lar diskten silinir
		var blobs []string
		e.raw.QueryRow(q(e.pg, "SELECT `blob` FROM kokpit_files WHERE id = ?"), f1.ID).Scan(new(string))
		for _, id := range []int64{f1.ID, f2.ID} {
			var b string
			if err := e.raw.QueryRow(q(e.pg, "SELECT `blob` FROM kokpit_files WHERE id = ?"), id).Scan(&b); err != nil {
				t.Fatal(err)
			}
			blobs = append(blobs, b)
		}
		freed, err := s.DeletePermanent(ctx, ed("ali"), tf.ID)
		if err != nil || freed != 8 {
			t.Fatalf("permanent: %d %v", freed, err)
		}
		for _, b := range blobs {
			p, _ := s.blobPath(b)
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("blob not removed: %v", err)
			}
		}
		var n int
		e.raw.QueryRow(q(e.pg, "SELECT COUNT(*) FROM kokpit_files WHERE id IN (?, ?, ?, ?)"), tf.ID, child.ID, f1.ID, f2.ID).Scan(&n)
		if n != 0 {
			t.Fatalf("rows left: %d", n)
		}
		// derin ağaç kalıcı silme (MySQL zincirleme silme sınırı)
		parent := (*int64)(nil)
		var top int64
		for i := 0; i < 20; i++ {
			d := must(s.CreateFolder(ctx, ed("ali"), parent, "d"+strconv.Itoa(i), false))
			if i == 0 {
				top = d.ID
			}
			parent = &d.ID
		}
		upload(ed("ali"), parent, "derin.txt", "x")
		if err := s.Delete(ctx, ed("ali"), top); err != nil {
			t.Fatal(err)
		}
		// boşalt
		x := upload(ed("ali"), nil, "boşalt.txt", "1234")
		s.Delete(ctx, ed("ali"), x.ID)
		freed, err = s.EmptyTrash(ctx, ed("ali"))
		if err != nil || freed < 5 {
			t.Fatalf("empty: %d %v", freed, err)
		}
		if l, _ := s.List(ctx, ed("ali"), ListQuery{View: "trash"}); len(l.Items) != 0 {
			t.Fatalf("trash after empty: %s", names(l.Items))
		}
		// 30 gün temizliği
		old := upload(ed("ali"), nil, "eski.txt", "e")
		fresh := upload(ed("ali"), nil, "taze.txt", "t")
		s.Delete(ctx, ed("ali"), old.ID)
		s.Delete(ctx, ed("ali"), fresh.ID)
		e.raw.Exec(q(e.pg, "UPDATE kokpit_files SET deleted_at = ? WHERE id = ?"), time.Now().Add(-31*24*time.Hour).Unix(), old.ID)
		cnt, _, err := s.PurgeTrash(ctx, time.Now().Add(-TrashTTL).Unix())
		if err != nil || cnt != 1 {
			t.Fatalf("purge: %d %v", cnt, err)
		}
		expect(404, func() error { _, err := s.Get(ctx, ed("ali"), old.ID); return err }(), "purged")
		if _, err := s.Get(ctx, ed("ali"), fresh.ID); err != nil {
			t.Fatal("fresh purged", err)
		}
		s.EmptyTrash(ctx, ed("ali"))
	})

	t.Run("quota", func(t *testing.T) {
		e.setQuota("zeki", 100)
		defer e.setQuota("zeki", 0)
		z := ed("zeki")
		upload(z, nil, "a.bin", strings.Repeat("a", 60))
		expect(413, func() error {
			_, err := s.Upload(ctx, z, nil, "b.bin", false, strings.NewReader(strings.Repeat("b", 50)))
			return err
		}(), "quota small upload")
		expect(413, func() error { _, err := s.StartUpload(ctx, z, nil, "c.bin", 50, false); return err }(), "quota chunked start")
		info, err := s.StartUpload(ctx, z, nil, "c.bin", 30, false)
		if err != nil {
			t.Fatal(err)
		}
		// süren yükleme alanı ayırır
		expect(413, func() error { _, err := s.CreateText(ctx, z, nil, "t.txt", strings.Repeat("t", 20), false); return err }(), "reserved by upload")
		if _, err := s.WriteChunk(ctx, z, info.ID, 0, strings.NewReader(strings.Repeat("c", 30))); err != nil {
			t.Fatal(err)
		}
		e.setQuota("zeki", 80) // tamamlarken yeniden denetlenir
		expect(413, func() error { _, err := s.CompleteUpload(ctx, z, info.ID); return err }(), "quota on complete")
		e.setQuota("zeki", 100)
		must(s.CompleteUpload(ctx, z, info.ID))
		// kopyalama ve metin düzenleme de kotayı sayar
		big := must(s.CreateText(ctx, z, nil, "k.txt", "", false))
		expect(413, func() error { _, err := s.PutText(ctx, z, big.ID, strings.Repeat("x", 20), big.Version); return err }(), "quota text put")
		expect(413, func() error { _, err := s.Copy(ctx, z, info2ID(t, e, "zeki", "a.bin"), nil); return err }(), "quota copy")
		u, _ := s.Usage(ctx, "zeki")
		if u.Used != 90 || u.Quota != 100 {
			t.Fatalf("usage: %+v", u)
		}
	})

	t.Run("uploads", func(t *testing.T) {
		a := ed("ali")
		dir := must(s.CreateFolder(ctx, a, nil, "Yüklemeler", false))
		expect(413, func() error { _, err := s.StartUpload(ctx, a, nil, "dev.bin", MaxFileSize+1, false); return err }(), "max size")
		expect(403, func() error { _, err := s.StartUpload(ctx, vw("ali"), nil, "x", 1, false); return err }(), "view upload")
		upload(a, &dir.ID, "var.txt", "x")
		expect(409, func() error { _, err := s.StartUpload(ctx, a, &dir.ID, "var.txt", 1, false); return err }(), "upload name conflict")
		info, err := s.StartUpload(ctx, a, &dir.ID, "hello.txt", 10, false)
		if err != nil || info.ChunkSize != ChunkSize || len(info.ID) != 32 {
			t.Fatal(info, err)
		}
		// başkası oturumu göremez
		expect(404, func() error { _, err := s.UploadStatus(ctx, ed("veli"), info.ID); return err }(), "other user status")
		expect(404, func() error { _, err := s.WriteChunk(ctx, ed("veli"), info.ID, 0, strings.NewReader("x")); return err }(), "other user chunk")
		if n, err := s.WriteChunk(ctx, a, info.ID, 0, strings.NewReader("hello")); err != nil || n != 5 {
			t.Fatal(n, err)
		}
		_, err = s.WriteChunk(ctx, a, info.ID, 0, strings.NewReader("hello"))
		var oe *OffsetError
		if !errors.As(err, &oe) || oe.Received != 5 {
			t.Fatalf("wrong offset: %v", err)
		}
		expect(409, func() error { _, err := s.WriteChunk(ctx, a, info.ID, 7, strings.NewReader("x")); return err }(), "gap offset")
		expect(409, func() error { _, err := s.CompleteUpload(ctx, a, info.ID); return err }(), "incomplete")
		st, _ := s.UploadStatus(ctx, a, info.ID)
		if st.Received != 5 || st.Size != 10 {
			t.Fatalf("status: %+v", st)
		}
		expect(413, func() error { _, err := s.WriteChunk(ctx, a, info.ID, 5, strings.NewReader("world!!")); return err }(), "chunk beyond size")
		if st, _ := s.UploadStatus(ctx, a, info.ID); st.Received != 5 {
			t.Fatal("received changed after failed chunk")
		}
		if n, err := s.WriteChunk(ctx, a, info.ID, 5, strings.NewReader("world")); err != nil || n != 10 {
			t.Fatal(n, err)
		}
		f := must(s.CompleteUpload(ctx, a, info.ID))
		sum := sha256.Sum256([]byte("helloworld"))
		if f.Name != "hello.txt" || f.Size != 10 || f.Kind != KindText || read(a, f.ID) != "helloworld" || f.sha != "" && f.sha != hex.EncodeToString(sum[:]) {
			t.Fatalf("completed: %+v", f)
		}
		var sha string
		e.raw.QueryRow(q(e.pg, "SELECT sha256 FROM kokpit_files WHERE id = ?"), f.ID).Scan(&sha)
		if sha != hex.EncodeToString(sum[:]) {
			t.Fatal("sha", sha)
		}
		expect(404, func() error { _, err := s.UploadStatus(ctx, a, info.ID); return err }(), "session gone after complete")
		// büyük parça sınırı
		info, _ = s.StartUpload(ctx, a, nil, "buyuk.bin", ChunkSize*2, false)
		expect(413, func() error {
			_, err := s.WriteChunk(ctx, a, info.ID, 0, bytes.NewReader(make([]byte, ChunkSize+1)))
			return err
		}(), "chunk > 8 MiB")
		if n, err := s.WriteChunk(ctx, a, info.ID, 0, bytes.NewReader(make([]byte, ChunkSize))); err != nil || n != ChunkSize {
			t.Fatal(n, err)
		}
		// iptal blob'u siler
		var blob string
		e.raw.QueryRow(q(e.pg, "SELECT `blob` FROM kokpit_uploads WHERE id = ?"), info.ID).Scan(&blob)
		p, _ := s.blobPath(blob)
		if fi, err := os.Stat(p); err != nil || fi.Size() != ChunkSize || fi.Mode().Perm() != 0o600 {
			t.Fatal("partial blob", err)
		}
		if err := s.CancelUpload(ctx, a, info.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("cancel left blob")
		}
		// tamamlanırken aynı adda dosya oluştuysa "(2)"
		info, _ = s.StartUpload(ctx, a, &dir.ID, "yarış.txt", 1, false)
		upload(a, &dir.ID, "yarış.txt", "önce")
		s.WriteChunk(ctx, a, info.ID, 0, strings.NewReader("x"))
		if f := must(s.CompleteUpload(ctx, a, info.ID)); f.Name != "yarış (2).txt" {
			t.Fatal(f.Name)
		}
		// boş dosya
		info, _ = s.StartUpload(ctx, a, nil, "bos.txt", 0, true)
		if f := must(s.CompleteUpload(ctx, a, info.ID)); f.Size != 0 || f.Kind != KindText {
			t.Fatalf("empty: %+v", f)
		}
		// klasör silindiyse tamamlanamaz
		gone := must(s.CreateFolder(ctx, a, nil, "Gidecek", false))
		info, _ = s.StartUpload(ctx, a, &gone.ID, "x.txt", 1, false)
		s.WriteChunk(ctx, a, info.ID, 0, strings.NewReader("x"))
		s.Delete(ctx, a, gone.ID)
		expect(404, func() error { _, err := s.CompleteUpload(ctx, a, info.ID); return err }(), "complete into deleted")
		// süre dolunca temizlik
		e.raw.QueryRow(q(e.pg, "SELECT `blob` FROM kokpit_uploads WHERE id = ?"), info.ID).Scan(&blob)
		p, _ = s.blobPath(blob)
		s.now = func() time.Time { return time.Now().Add(UploadTTL + time.Hour) }
		expect(404, func() error { _, err := s.UploadStatus(ctx, a, info.ID); return err }(), "expired status")
		n, err := s.CleanupUploads(ctx)
		s.now = time.Now
		if err != nil || n < 1 {
			t.Fatal(n, err)
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatal("expired blob left")
		}
	})

	t.Run("copy", func(t *testing.T) {
		a := ed("ali")
		src := must(s.CreateFolder(ctx, a, nil, "Kaynak", false))
		in := must(s.CreateFolder(ctx, a, &src.ID, "İç", false))
		f := upload(a, &in.ID, "k.txt", "kopya")
		del := upload(a, &src.ID, "silinen.txt", "s")
		s.Delete(ctx, a, del.ID)
		cp := must(s.Copy(ctx, a, src.ID, nil))
		if cp.Name != "Kaynak (2)" || !cp.IsDir {
			t.Fatalf("copy: %+v", cp)
		}
		l, _ := s.List(ctx, a, ListQuery{Parent: strconv.FormatInt(cp.ID, 10)})
		if names(l.Items) != "İç" {
			t.Fatalf("copied (no deleted): %s", names(l.Items))
		}
		l, _ = s.List(ctx, a, ListQuery{Parent: strconv.FormatInt(l.Items[0].ID, 10)})
		if names(l.Items) != "k.txt" || read(a, l.Items[0].ID) != "kopya" {
			t.Fatal("copied content")
		}
		var b1, b2 string
		e.raw.QueryRow(q(e.pg, "SELECT `blob` FROM kokpit_files WHERE id = ?"), f.ID).Scan(&b1)
		e.raw.QueryRow(q(e.pg, "SELECT `blob` FROM kokpit_files WHERE id = ?"), l.Items[0].ID).Scan(&b2)
		if b1 == b2 || b2 == "" {
			t.Fatal("blob not copied")
		}
		expect(400, func() error { _, err := s.Copy(ctx, a, src.ID, &in.ID); return err }(), "copy into own descendant")
		expect(404, func() error { _, err := s.Copy(ctx, ed("veli"), f.ID, nil); return err }(), "copy unreadable")
	})

	t.Run("text", func(t *testing.T) {
		a := ed("ali")
		f := must(s.CreateText(ctx, a, nil, "kod.go", "package main\n", false))
		if f.Kind != KindText || f.Version != 1 || f.Mime != "text/x-go" {
			t.Fatalf("create text: %+v", f)
		}
		expect(409, func() error { _, err := s.CreateText(ctx, a, nil, "kod.go", "", false); return err }(), "text conflict")
		tx, err := s.GetText(ctx, a, f.ID)
		if err != nil || tx.Text != "package main\n" || tx.Version != 1 {
			t.Fatal(tx, err)
		}
		var oldBlob string
		e.raw.QueryRow(q(e.pg, "SELECT `blob` FROM kokpit_files WHERE id = ?"), f.ID).Scan(&oldBlob)
		f2 := must(s.PutText(ctx, a, f.ID, "package main\n\nfunc main() {}\n", 1))
		if f2.Version != 2 || f2.Size != 29 {
			t.Fatalf("put: %+v", f2)
		}
		if p, _ := s.blobPath(oldBlob); fileExists(p) {
			t.Fatal("old blob left")
		}
		_, err = s.PutText(ctx, a, f.ID, "çakışan", 1)
		var ce *ConflictError
		if !errors.As(err, &ce) || ce.Current.Version != 2 || ce.Current.ID != f.ID {
			t.Fatalf("conflict: %v", err)
		}
		if tx, _ := s.GetText(ctx, a, f.ID); tx.Version != 2 || !strings.Contains(tx.Text, "func main") {
			t.Fatal("text after conflict")
		}
		bin := upload(a, nil, "resim.png", string(pngBytes(t)))
		expect(415, func() error { _, err := s.GetText(ctx, a, bin.ID); return err }(), "binary as text")
		dir := must(s.CreateFolder(ctx, a, nil, "MetinKlasör", false))
		expect(400, func() error { _, err := s.GetText(ctx, a, dir.ID); return err }(), "dir as text")
		expect(413, func() error { _, err := s.PutText(ctx, a, f.ID, strings.Repeat("x", MaxTextBytes+1), 2); return err }(), "text too large")
	})

	t.Run("zip", func(t *testing.T) {
		a := ed("ali")
		z := must(s.CreateFolder(ctx, a, nil, "Arşiv", false))
		sub := must(s.CreateFolder(ctx, a, &z.ID, "alt", false))
		upload(a, &z.ID, "a.txt", "AAA")
		upload(a, &sub.ID, "b.txt", "BBBB")
		gone := upload(a, &sub.ID, "silinen.txt", "x")
		s.Delete(ctx, a, gone.ID)
		job, err := s.PrepareZip(ctx, a, z.ID)
		if err != nil || job.Name != "Arşiv.zip" {
			t.Fatal(job, err)
		}
		var buf bytes.Buffer
		if err := job.Write(ctx, &buf); err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		var list []string
		for _, zf := range zr.File {
			list = append(list, zf.Name)
			if !strings.HasSuffix(zf.Name, "/") {
				rc, _ := zf.Open()
				b, _ := io.ReadAll(rc)
				rc.Close()
				got[zf.Name] = string(b)
			}
		}
		sort.Strings(list)
		if strings.Join(list, "|") != "Arşiv/|Arşiv/a.txt|Arşiv/alt/|Arşiv/alt/b.txt" || got["Arşiv/a.txt"] != "AAA" || got["Arşiv/alt/b.txt"] != "BBBB" {
			t.Fatalf("zip: %v %v", list, got)
		}
		expect(404, func() error { _, err := s.PrepareZip(ctx, ed("veli"), z.ID); return err }(), "zip unreadable")
		f := upload(a, nil, "tek.txt", "x")
		expect(400, func() error { _, err := s.PrepareZip(ctx, a, f.ID); return err }(), "zip file")
	})

	t.Run("hooks", func(t *testing.T) {
		a := ed("ali")
		f := upload(a, nil, "albüm.png", string(pngBytes(t)))
		// kancalar paket düzeyinde ve kaldırılamaz: her motor ve her çalıştırma (-count) için ayrı kullanıcı
		albumcu := "albumcu-" + in.Engine + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		expect(404, CanRead(ctx, albumcu, f.ID), "before hook")
		hookFile := f.ID
		RegisterReadHook(func(ctx context.Context, user string, id int64) bool {
			return user == albumcu && id == hookFile
		})
		if err := CanRead(ctx, albumcu, f.ID); err != nil {
			t.Fatal("hook CanRead", err)
		}
		if _, fh, err := s.Open(ctx, ed(albumcu), f.ID); err != nil {
			t.Fatal(err)
		} else {
			fh.Close()
		}
		g := must(s.Get(ctx, vw(albumcu), f.ID))
		if !g.Shared || g.CanEdit {
			t.Fatalf("hook get: %+v", g)
		}
		// kanca yazma izni vermez ve silinmiş dosyayı açmaz
		expect(404, s.Delete(ctx, ed(albumcu), f.ID), "hook delete")
		expect(404, CanRead(ctx, "albumcu2", f.ID), "hook other user")
		s.Delete(ctx, a, f.ID)
		expect(404, CanRead(ctx, albumcu, f.ID), "hook deleted")
		expect(404, CanRead(ctx, "ali", f.ID), "owner CanRead deleted")
		s.Restore(ctx, a, f.ID)

		// işlemci: içerik oluşunca arka planda çağrılır
		var mu sync.Mutex
		seen := map[int64]int{}
		done := make(chan int64, 10)
		SetProcessor(func(ctx context.Context, id int64) {
			p, mt, err := Blob(ctx, id)
			if err != nil || mt == "" || !fileExists(p) {
				t.Errorf("Blob: %s %s %v", p, mt, err)
			}
			w, h, ta := 4, 3, int64(1700000000)
			lat, lon := 41.0, 29.0
			if err := SetMeta(ctx, id, Meta{TakenAt: &ta, Width: &w, Height: &h, Lat: &lat, Lon: &lon}); err != nil {
				t.Error(err)
			}
			if err := SaveThumb(ctx, id, []byte{0xFF, 0xD8, 0xFF, 0xD9}); err != nil {
				t.Error(err)
			}
			if err := MarkProcessed(ctx, id); err != nil {
				t.Error(err)
			}
			mu.Lock()
			seen[id]++
			mu.Unlock()
			select { // alt test bittikten sonra kimse okumasa da işçi takılmaz
			case done <- id:
			default:
			}
		})
		defer SetProcessor(nil)
		// alt test bitmeden arka plandaki bütün işler (Backfill, Copy) tamamlanmalı;
		// yoksa işlemci bitmiş testte t.Errorf çağırır ("Fail in goroutine after … completed")
		defer func() {
			dctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := s.Drain(dctx); err != nil {
				t.Error("işçi havuzu boşalmadı:", err)
			}
		}()
		img := upload(a, nil, "yeni.png", string(pngBytes(t)))
		txt := upload(a, nil, "metin.txt", "işlenmez")
		select {
		case id := <-done:
			if id != img.ID {
				t.Fatalf("processed %d want %d", id, img.ID)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("processor not called")
		}
		g = must(s.Get(ctx, a, img.ID))
		if !g.HasThumb || g.Width == nil || *g.Width != 4 || g.TakenAt == nil || *g.TakenAt != 1700000000 {
			t.Fatalf("meta: %+v", g)
		}
		_, th, err := s.OpenThumb(ctx, a, img.ID)
		if err != nil {
			t.Fatal(err)
		}
		th.Close()
		expect(404, func() error { _, _, err := s.OpenThumb(ctx, a, txt.ID); return err }(), "no thumb")
		expect(404, func() error { _, _, err := s.OpenThumb(ctx, ed("veli"), img.ID); return err }(), "thumb unreadable")
		var processed bool
		e.raw.QueryRow(q(e.pg, "SELECT processed FROM kokpit_files WHERE id = ?"), txt.ID).Scan(&processed)
		if !processed {
			t.Fatal("text file should be processed=true")
		}
		// başlangıç taraması processed=false dosyaları işler (f: işlemci yokken yüklendi)
		n, err := s.Backfill(ctx)
		if err != nil || n < 1 {
			t.Fatal(n, err)
		}
		deadline := time.After(10 * time.Second)
		for {
			mu.Lock()
			c := seen[f.ID]
			mu.Unlock()
			if c > 0 {
				break
			}
			select {
			case <-done:
			case <-deadline:
				t.Fatal("backfill did not process")
			}
		}
		// kopyalama küçük resmi de kopyalar
		cp := must(s.Copy(ctx, a, img.ID, nil))
		if !cp.HasThumb || cp.Width == nil {
			t.Fatalf("copy meta: %+v", cp)
		}
	})
}

func strPtr(s string) *string { return &s }

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func info2ID(t *testing.T, e *env, owner, name string) int64 {
	t.Helper()
	var id int64
	if err := e.raw.QueryRow(q(e.pg, "SELECT id FROM kokpit_files WHERE owner = ? AND name = ? AND deleted_at IS NULL"), owner, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
