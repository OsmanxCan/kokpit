package chat

// Gerçek MySQL/MariaDB ve PostgreSQL ile entegrasyon testleri (ortam değişkenleri
// yoksa atlanır):
//
//	KOKPIT_TEST_MYSQL=mysql://kokpit:kokpit-test@127.0.0.1:3306/testdb
//	KOKPIT_TEST_PG=postgres://postgres:kokpit-test@127.0.0.1:5432/testdb
//
// Diğer paketlerle çakışmamak için ayrı bir veritabanı (kp_chat_test) oluşturulur
// ve sonunda silinir.

import (
	"bytes"
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/attachments"
	"github.com/OsmanxCan/kokpit/internal/config"
	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/settings"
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
	return dbconn.Input{Name: "chat " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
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

// recBackend bildirimleri kaydeder (gerçek Manager'a da yazar).
type recBackend struct {
	*workspace.Manager
	mu   sync.Mutex
	sent []string // "kullanıcı|tür|başlık|gövde|bağlantı"
}

func (b *recBackend) Notify(ctx context.Context, user, kind, title, body, link string) error {
	b.mu.Lock()
	b.sent = append(b.sent, user+"|"+kind+"|"+title+"|"+body+"|"+link)
	b.mu.Unlock()
	return b.Manager.Notify(ctx, user, kind, title, body, link)
}

func (b *recBackend) take() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.sent
	b.sent = nil
	return out
}

type ienv struct {
	s   *Service
	b   *recBackend
	att *attachments.Attachments
	dir string
	raw *sql.DB
	pg  bool
	now *time.Time
}

func setup(t *testing.T, in dbconn.Input) *ienv {
	t.Helper()
	in = freshDB(t, in, "kp_chat_test")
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
	attDir := filepath.Join(dir, "ekler")
	att := attachments.New(m, attDir)
	b := &recBackend{Manager: m}
	users := map[string]User{
		"ali":      {DisplayName: "Ali Yılmaz", Eligible: true, Avatar: true},
		"veli":     {DisplayName: "Veli", Eligible: true},
		"ayse":     {DisplayName: "Ayşe", Eligible: true}, // chat: view
		"zeki":     {DisplayName: "Zeki", Eligible: true},
		"mehmet":   {DisplayName: "Mehmet", Eligible: true},
		"yonetici": {DisplayName: "Yönetici", Eligible: true},
		"hic":      {DisplayName: "Hiç", Eligible: false}, // chat izni yok
	}
	svc := New(b, att, func(u string) (User, bool) { x, ok := users[u]; return x, ok })
	now := time.Now()
	svc.Now = func() time.Time { return now }
	att.Register(AttachmentKind, func(ctx context.Context, user string, role roles.Role, refID int64, write bool) error {
		return svc.AuthorizeAttachment(ctx, user, role.Level(roles.AppChat), refID, write)
	})
	return &ienv{s: svc, b: b, att: att, dir: attDir, raw: raw, pg: in.Engine == "postgres", now: &now}
}

func TestChatMySQL(t *testing.T)    { runChat(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestChatPostgres(t *testing.T) { runChat(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func code(err error) int {
	if err == nil {
		return 200
	}
	return workspace.StatusOf(err)
}

func chatRole(l roles.Level) roles.Role {
	return roles.Role{ID: "r-" + string(l), Apps: map[string]roles.Level{roles.AppChat: l}}
}

func runChat(t *testing.T, in dbconn.Input) {
	e := setup(t, in)
	s := e.s
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ali := Actor{"ali", roles.Edit}
	veli := Actor{"veli", roles.Edit}
	ayse := Actor{"ayse", roles.View}
	zeki := Actor{"zeki", roles.Edit}
	mehmet := Actor{"mehmet", roles.Edit}
	adm := Actor{"yonetici", roles.Manage}
	must := func(err error, what string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	want := func(err error, c int, what string) {
		t.Helper()
		if code(err) != c {
			t.Fatalf("%s: got %d (%v), want %d", what, code(err), err, c)
		}
	}

	// ---- birebir: benzersizlik ----
	d1, err := s.Direct(ctx, ali, "veli")
	must(err, "direct")
	if d1.Kind != KindDirect || d1.Name != "Veli" || len(d1.Members) != 2 || d1.MyRole != RoleMember || d1.Unread != 0 || d1.LastMessage != nil {
		t.Fatalf("direct: %+v", d1)
	}
	d2, err := s.Direct(ctx, veli, " ali ")
	must(err, "direct reverse")
	if d2.ID != d1.ID || d2.Name != "Ali Yılmaz" {
		t.Fatalf("direct not unique: %d vs %d (%s)", d1.ID, d2.ID, d2.Name)
	}
	var wg sync.WaitGroup
	ids := make([]int64, 6)
	errs := make([]error, 6)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			a := zeki
			other := "mehmet"
			if i%2 == 1 {
				a, other = mehmet, "zeki"
			}
			c, err := s.Direct(ctx, a, other)
			errs[i] = err
			if c != nil {
				ids[i] = c.ID
			}
		}(i)
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil || ids[i] != ids[0] {
			t.Fatalf("concurrent direct: %v %v", ids, errs)
		}
	}
	var n int
	e.raw.QueryRow("SELECT COUNT(*) FROM kokpit_chats WHERE kind = 'direct'").Scan(&n)
	if n != 2 {
		t.Fatalf("direct chats: %d", n)
	}
	_, err = s.Direct(ctx, ali, "ali")
	want(err, 400, "self chat")
	_, err = s.Direct(ctx, ali, "hic")
	want(err, 400, "ineligible target")
	_, err = s.Direct(ctx, ali, "yok")
	want(err, 400, "missing target")
	_, err = s.Direct(ctx, ayse, "ali")
	want(err, 403, "view-level direct")

	// ---- görüntüleme yetkisi: okur ama gönderemez ----
	da, err := s.Direct(ctx, ali, "ayse")
	must(err, "direct ayse")
	m1, err := s.Send(ctx, ali, da.ID, "Merhaba **Ayşe**", 0)
	must(err, "send")
	if m1.Author != "ali" || m1.AuthorName != "Ali Yılmaz" || m1.Kind != MsgText || m1.Body != "Merhaba **Ayşe**" || m1.Deleted || m1.Attachments == nil || m1.Mentions == nil {
		t.Fatalf("message: %+v", m1)
	}
	_, err = s.Send(ctx, ayse, da.ID, "cevap", 0)
	want(err, 403, "view-level send")
	p, err := s.Messages(ctx, ayse, da.ID, 0, 0, 0)
	must(err, "view-level read")
	if len(p.Messages) != 1 || p.Messages[0].ID != m1.ID || p.HasMore {
		t.Fatalf("ayse page: %+v", p)
	}
	_, err = s.Edit(ctx, ayse, da.ID, m1.ID, "x")
	want(err, 403, "view-level edit")
	want(s.MarkRead(ctx, ayse, da.ID, m1.ID), 200, "view-level read pointer")

	// ---- üye olmayanlar (yönetici dahil) okuyamaz ----
	for _, x := range []Actor{veli, zeki, adm} {
		_, err := s.Get(ctx, x, da.ID)
		want(err, 404, x.Username+" get foreign chat")
		_, err = s.Messages(ctx, x, da.ID, 0, 0, 0)
		want(err, 404, x.Username+" foreign messages")
		_, err = s.Send(ctx, x, da.ID, "sızma", 0)
		want(err, 404, x.Username+" foreign send")
		want(s.MarkRead(ctx, x, da.ID, m1.ID), 404, x.Username+" foreign read")
		_, err = s.SetPrefs(ctx, x, da.ID, Prefs{})
		want(err, 404, x.Username+" foreign prefs")
		want(s.Delete(ctx, x, da.ID, m1.ID), 404, x.Username+" foreign delete")
		res, err := s.Search(ctx, x, "Merhaba", 0)
		must(err, "search")
		if len(res) != 0 {
			t.Fatalf("%s found foreign message", x.Username)
		}
		res, _ = s.Search(ctx, x, "Merhaba", da.ID)
		if len(res) != 0 {
			t.Fatalf("%s found foreign message with chat filter", x.Username)
		}
		want(s.AuthorizeAttachment(ctx, x.Username, x.Level, m1.ID, false), 404, x.Username+" foreign attachment")
	}
	// başka sohbetteki mesaja yanıt verilemez
	_, err = s.Send(ctx, veli, d1.ID, "yanıt", m1.ID)
	want(err, 400, "cross-chat reply")

	// ---- grup ve yönetici kuralları ----
	_, err = s.CreateGroup(ctx, ayse, GroupInput{Name: "x"})
	want(err, 403, "view-level group")
	_, err = s.CreateGroup(ctx, ali, GroupInput{Name: "  "})
	want(err, 400, "empty group name")
	_, err = s.CreateGroup(ctx, ali, GroupInput{Name: "Ekip", Members: []string{"hic"}})
	want(err, 400, "ineligible member")
	g, err := s.CreateGroup(ctx, ali, GroupInput{Name: " Proje\x00 Ekibi ", Members: []string{"veli", "ayse", "veli", "ali", ""}})
	must(err, "group")
	if g.Kind != KindGroup || g.Name != "Proje Ekibi" || g.MyRole != RoleAdmin || len(g.Members) != 3 || g.LastMessage == nil ||
		g.LastMessage.Kind != MsgSystem || g.LastMessage.Body != "Ali Yılmaz grubu oluşturdu" {
		t.Fatalf("group: %+v %+v", g, g.LastMessage)
	}
	vg, err := s.Get(ctx, veli, g.ID)
	must(err, "veli get group")
	if vg.MyRole != RoleMember || vg.Name != "Proje Ekibi" || vg.Unread != 0 { // sistem mesajları okunmamış sayılmaz
		t.Fatalf("veli view: %+v", vg)
	}
	_, err = s.Rename(ctx, veli, g.ID, "Yeni")
	want(err, 403, "member rename")
	_, err = s.SetMembers(ctx, veli, g.ID, MembersInput{Add: []string{"zeki"}})
	want(err, 403, "member add")
	_, err = s.SetRole(ctx, veli, g.ID, "veli", RoleAdmin)
	want(err, 403, "member self-promote")
	_, err = s.Rename(ctx, ali, d1.ID, "x")
	want(err, 400, "rename direct")
	_, err = s.SetRole(ctx, ali, g.ID, "ali", RoleMember)
	want(err, 409, "demote last admin")
	_, err = s.SetRole(ctx, ali, g.ID, "zeki", RoleAdmin)
	want(err, 404, "role for non-member")
	want(s.Leave(ctx, ali, d1.ID), 400, "leave direct")

	g2, err := s.Rename(ctx, ali, g.ID, "Ekip")
	must(err, "rename")
	if g2.Name != "Ekip" || g2.LastMessage.Body != "Ali Yılmaz grubun adını “Ekip” olarak değiştirdi" {
		t.Fatalf("rename: %+v", g2.LastMessage)
	}
	g2, err = s.SetMembers(ctx, ali, g.ID, MembersInput{Add: []string{"zeki", "mehmet"}})
	must(err, "add")
	if len(g2.Members) != 5 {
		t.Fatalf("members after add: %d", len(g2.Members))
	}
	_, err = s.SetMembers(ctx, ali, g.ID, MembersInput{Add: []string{"hic"}})
	want(err, 400, "add ineligible")

	// mesajlar, bahsetmeler ve bildirimler
	e.b.take()
	gm1, err := s.Send(ctx, veli, g.ID, "@ali @zeki @hic @veli bakar mısınız? `@mehmet`", 0)
	must(err, "group send")
	if strings.Join(gm1.Mentions, ",") != "ali,zeki,veli" {
		t.Fatalf("mentions: %v", gm1.Mentions)
	}
	notes := e.b.take()
	if len(notes) != 2 || !strings.HasPrefix(notes[0], "ali|chat_mention|Veli senden bahsetti|@ali @zeki") ||
		!strings.HasSuffix(notes[0], "|/sohbet?sohbet="+strconv.FormatInt(g.ID, 10)+"&mesaj="+strconv.FormatInt(gm1.ID, 10)) ||
		!strings.HasPrefix(notes[1], "zeki|") {
		t.Fatalf("notifications: %q", notes)
	}
	var nn int
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_notifications WHERE username = ? AND kind = 'chat_mention'", e.pg), "ali").Scan(&nn)
	if nn != 1 {
		t.Fatalf("stored notifications: %d", nn)
	}
	// sessize alınmış sohbette de bahsetme bildirilir; düzenlemede sadece yeni bahsetmeler
	_, err = s.SetPrefs(ctx, zeki, g.ID, Prefs{Muted: ptr(true)})
	must(err, "mute")
	gm2, err := s.Send(ctx, ali, g.ID, "uzun "+strings.Repeat("x", 200)+" @zeki", 0)
	must(err, "send mention muted")
	if notes := e.b.take(); len(notes) != 1 || !strings.HasPrefix(notes[0], "zeki|chat_mention|Ali Yılmaz senden bahsetti|uzun xxx") ||
		len([]rune(strings.Split(notes[0], "|")[3])) != 120 {
		t.Fatalf("muted mention: %q", notes)
	}
	_, err = s.Edit(ctx, ali, g.ID, gm2.ID, "@zeki @mehmet düzeltme")
	must(err, "edit mention")
	if notes := e.b.take(); len(notes) != 1 || !strings.HasPrefix(notes[0], "mehmet|") {
		t.Fatalf("edit mentions: %q", notes)
	}

	// okunmamış sayıları
	vg, _ = s.Get(ctx, veli, g.ID)
	if vg.Unread != 1 {
		t.Fatalf("veli unread: %d", vg.Unread)
	}
	zg, _ := s.Get(ctx, zeki, g.ID)
	if zg.Unread != 2 || !zg.Muted {
		t.Fatalf("zeki unread: %d muted=%v", zg.Unread, zg.Muted)
	}
	_, err = s.Send(ctx, mehmet, d1.ID, "x", 0)
	want(err, 404, "mehmet in ali-veli direct")
	_, err = s.Send(ctx, zeki, ids[0], "selam mehmet", 0)
	must(err, "zeki→mehmet")
	u, err := s.UnreadSummary(ctx, zeki)
	must(err, "unread summary")
	if u.Chats[strconv.FormatInt(g.ID, 10)] != 2 || u.Total != 0 { // grup sessize alınmış: toplamda yok
		t.Fatalf("zeki summary: %+v", u)
	}
	u, _ = s.UnreadSummary(ctx, mehmet)
	if u.Total != 3 || u.Chats[strconv.FormatInt(ids[0], 10)] != 1 {
		t.Fatalf("mehmet summary: %+v", u)
	}
	// okundu işareti: ileri gider, geri gitmez, son mesajı aşmaz
	must(s.MarkRead(ctx, zeki, g.ID, gm1.ID), "read")
	zg, _ = s.Get(ctx, zeki, g.ID)
	if zg.Unread != 1 {
		t.Fatalf("after read: %d", zg.Unread)
	}
	must(s.MarkRead(ctx, zeki, g.ID, 1), "read backwards")
	must(s.MarkRead(ctx, zeki, g.ID, 1<<40), "read beyond")
	var lr int64
	e.raw.QueryRow(workspace.Rebind("SELECT last_read_id FROM kokpit_chat_members WHERE chat_id = ? AND username = ?", e.pg), g.ID, "zeki").Scan(&lr)
	if lr != gm2.ID {
		t.Fatalf("last_read_id %d want %d", lr, gm2.ID)
	}
	for _, m := range zg.Members { // okundu bilgisi üye listesinde (zg okundu işaretinden önce okundu)
		if m.Username == "veli" && m.LastReadID != gm1.ID {
			t.Fatalf("veli lastReadId in members: %d want %d", m.LastReadID, gm1.ID)
		}
	}
	zg, _ = s.Get(ctx, zeki, g.ID)
	for _, m := range zg.Members {
		if m.Username == "zeki" && m.LastReadID != gm2.ID {
			t.Fatalf("zeki lastReadId in members: %d", m.LastReadID)
		}
	}
	want(s.MarkRead(ctx, zeki, g.ID, 0), 400, "read 0")
	// kendi mesajı okundu işaretini ilerletir (veli'nin önceki mesajı da okunmuş sayılır)
	ag, _ := s.Get(ctx, ali, g.ID)
	if ag.Unread != 0 {
		t.Fatalf("ali unread: %d", ag.Unread)
	}

	// ---- düzenleme ve silme ----
	_, err = s.Edit(ctx, zeki, g.ID, gm1.ID, "değiştirdim")
	want(err, 403, "edit other's")
	em, err := s.Edit(ctx, veli, g.ID, gm1.ID, "  düzenlendi  ")
	must(err, "edit own")
	if em.Body != "düzenlendi" || em.EditedAt == nil || len(em.Mentions) != 0 {
		t.Fatalf("edited: %+v", em)
	}
	_, err = s.Edit(ctx, veli, g.ID, gm1.ID, " ")
	want(err, 400, "edit to empty")
	_, err = s.Edit(ctx, ali, g.ID, g.LastMessage.ID, "x")
	want(err, 400, "edit system")
	want(s.Delete(ctx, ali, g.ID, g.LastMessage.ID), 400, "delete system")
	want(s.Delete(ctx, zeki, g.ID, gm1.ID), 403, "member deletes other's")
	want(s.Delete(ctx, ali, g.ID, gm1.ID), 200, "group admin deletes other's")
	want(s.Delete(ctx, ali, g.ID, gm1.ID), 200, "delete twice")
	_, err = s.Edit(ctx, veli, g.ID, gm1.ID, "geri")
	want(err, 400, "edit deleted")
	rp, _ := s.Send(ctx, zeki, g.ID, "yanıt", gm1.ID)
	if rp.ReplyTo == nil || !rp.ReplyTo.Deleted || rp.ReplyTo.Body != "" || rp.ReplyTo.Author != "veli" || rp.ReplyTo.AuthorName != "Veli" {
		t.Fatalf("reply to deleted: %+v", rp.ReplyTo)
	}
	// birebirde karşı taraf silemez; yazar siler
	dm, _ := s.Send(ctx, veli, d1.ID, "silinecek", 0)
	want(s.Delete(ctx, ali, d1.ID, dm.ID), 403, "direct: other deletes")
	want(s.Delete(ctx, veli, d1.ID, dm.ID), 200, "direct: author deletes")
	pg, _ := s.Messages(ctx, ali, d1.ID, 0, 0, 0)
	if last := pg.Messages[len(pg.Messages)-1]; !last.Deleted || last.Body != "" || len(last.Attachments) != 0 {
		t.Fatalf("deleted view: %+v", last)
	}

	// ---- arama: üyelik, LIKE kaçışı, sohbet filtresi ----
	_, err = s.Send(ctx, ali, g.ID, "indirim %50_oran!", 0)
	must(err, "send pct")
	_, err = s.Send(ctx, ali, g.ID, "indirim 50 oran", 0)
	must(err, "send plain")
	res, err := s.Search(ctx, veli, "%50_", 0)
	must(err, "search escaped")
	if len(res) != 1 || res[0].Message.Body != "indirim %50_oran!" || res[0].Chat.ID != g.ID || res[0].Chat.Name != "Ekip" || res[0].Chat.Kind != KindGroup {
		t.Fatalf("escaped search: %+v", res)
	}
	res, _ = s.Search(ctx, veli, "İNDİRİM", 0)
	res2, _ := s.Search(ctx, veli, "indirim", 0)
	if len(res2) != 2 || res2[0].Message.ID < res2[1].Message.ID {
		t.Fatalf("search order: %+v", res2)
	}
	_ = res
	res, _ = s.Search(ctx, veli, "indirim", d1.ID)
	if len(res) != 0 {
		t.Fatalf("chat filter: %+v", res)
	}
	res, _ = s.Search(ctx, veli, "silinecek", 0)
	if len(res) != 0 {
		t.Fatal("deleted message found")
	}
	_, err = s.Search(ctx, veli, strings.Repeat("a", 101), 0)
	want(err, 400, "long query")

	// ---- sayfalama ----
	all, _ := s.Messages(ctx, veli, g.ID, 0, 0, 100)
	if len(all.Messages) < 8 || all.HasMore {
		t.Fatalf("all: %d", len(all.Messages))
	}
	for i := 1; i < len(all.Messages); i++ {
		if all.Messages[i].ID <= all.Messages[i-1].ID {
			t.Fatal("not ascending")
		}
	}
	last3, _ := s.Messages(ctx, veli, g.ID, 0, 0, 3)
	if !last3.HasMore || len(last3.Messages) != 3 || last3.Messages[2].ID != all.Messages[len(all.Messages)-1].ID {
		t.Fatalf("latest page: %+v", last3)
	}
	prev, _ := s.Messages(ctx, veli, g.ID, last3.Messages[0].ID, 0, 3)
	if len(prev.Messages) != 3 || prev.Messages[2].ID >= last3.Messages[0].ID {
		t.Fatalf("before page: %+v", prev)
	}
	after, _ := s.Messages(ctx, veli, g.ID, 0, all.Messages[1].ID, 2)
	if len(after.Messages) != 2 || after.Messages[0].ID != all.Messages[2].ID || !after.HasMore {
		t.Fatalf("after page: %+v", after)
	}

	// ---- gizleme ----
	_, err = s.SetPrefs(ctx, ali, d1.ID, Prefs{Hidden: ptr(true)})
	must(err, "hide")
	list, _ := s.List(ctx, ali)
	for _, c := range list {
		if c.ID == d1.ID {
			t.Fatal("hidden chat listed")
		}
	}
	if h, _ := s.Get(ctx, ali, d1.ID); !h.Hidden {
		t.Fatal("get hidden")
	}
	_, err = s.Send(ctx, veli, d1.ID, "yeni mesaj", 0)
	must(err, "send to hidden")
	list, _ = s.List(ctx, ali)
	if len(list) == 0 || list[0].ID != d1.ID || list[0].Hidden { // en yeni etkinlik en üstte
		t.Fatalf("unhidden on new message: %+v", list)
	}
	_, _ = s.SetPrefs(ctx, ali, d1.ID, Prefs{Hidden: ptr(true)})
	d3, err := s.Direct(ctx, ali, "veli")
	must(err, "direct unhide")
	if d3.Hidden || d3.ID != d1.ID {
		t.Fatalf("direct should unhide: %+v", d3)
	}

	// ---- ekler: okuma = üye, yazma = yazar ve 10 dakika ----
	am, err := s.Send(ctx, veli, g.ID, "", 0)
	must(err, "empty message for attachment")
	info, err := e.att.Upload(ctx, "veli", chatRole(roles.Edit), AttachmentKind, am.ID, "rapor.txt", bytes.NewReader([]byte("içerik")))
	must(err, "upload by author")
	_, err = e.att.Upload(ctx, "zeki", chatRole(roles.Edit), AttachmentKind, am.ID, "x.txt", bytes.NewReader([]byte("x")))
	want(err, 403, "upload by other member")
	_, err = e.att.Upload(ctx, "yonetici", chatRole(roles.Manage), AttachmentKind, am.ID, "x.txt", bytes.NewReader([]byte("x")))
	want(err, 404, "upload by non-member admin")
	_, err = e.att.Upload(ctx, "veli", chatRole(roles.View), AttachmentKind, am.ID, "x.txt", bytes.NewReader([]byte("x")))
	want(err, 403, "upload with view level")
	if _, f, err := e.att.Open(ctx, "zeki", chatRole(roles.View), info.ID); err != nil {
		t.Fatalf("member read attachment: %v", err)
	} else {
		f.Close()
	}
	if _, _, err := e.att.Open(ctx, "yonetici", chatRole(roles.Manage), info.ID); code(err) != 404 {
		t.Fatalf("non-member read attachment: %v", err)
	}
	gmsgs, _ := s.Messages(ctx, zeki, g.ID, 0, 0, 1)
	if a := gmsgs.Messages[0].Attachments; len(a) != 1 || a[0].Filename != "rapor.txt" || a[0].URL != "/api/attachments/"+strconv.FormatInt(info.ID, 10) || a[0].Size != int64(len("içerik")) {
		t.Fatalf("attachments in message: %+v", gmsgs.Messages[0])
	}
	*e.now = e.now.Add(11 * time.Minute)
	_, err = e.att.Upload(ctx, "veli", chatRole(roles.Edit), AttachmentKind, am.ID, "gec.txt", bytes.NewReader([]byte("x")))
	want(err, 403, "upload after window")
	// eki olan boş mesaj temizlenmez; eksiz boş mesaj temizlenir
	empty, err := s.Send(ctx, veli, g.ID, "", 0)
	must(err, "empty message")
	nDel, err := s.CleanupEmpty(ctx)
	if err != nil || nDel != 0 {
		t.Fatalf("cleanup too early: %d %v", nDel, err)
	}
	*e.now = e.now.Add(11 * time.Minute)
	nDel, err = s.CleanupEmpty(ctx)
	if err != nil || nDel != 1 {
		t.Fatalf("cleanup: %d %v", nDel, err)
	}
	var cnt int
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_chat_messages WHERE id IN (?, ?)", e.pg), am.ID, empty.ID).Scan(&cnt)
	if cnt != 1 {
		t.Fatalf("cleanup kept %d", cnt)
	}
	var lastID int64
	e.raw.QueryRow(workspace.Rebind("SELECT last_message_id FROM kokpit_chats WHERE id = ?", e.pg), g.ID).Scan(&lastID)
	if lastID != am.ID {
		t.Fatalf("last message after cleanup: %d want %d", lastID, am.ID)
	}
	// mesaj silinince ekleri (kayıt ve dosya) silinir
	want(s.Delete(ctx, veli, g.ID, am.ID), 200, "delete message with attachment")
	if _, _, err := e.att.Open(ctx, "veli", chatRole(roles.Edit), info.ID); code(err) != 404 {
		t.Fatalf("attachment after delete: %v", err)
	}
	files, _ := os.ReadDir(e.dir)
	for _, f := range files {
		if !strings.HasPrefix(f.Name(), ".") {
			t.Fatalf("attachment file left: %s", f.Name())
		}
	}

	// ---- çıkarma: geçmişe erişim hemen biter; halef ----
	before, _ := s.Messages(ctx, zeki, g.ID, 0, 0, 100)
	if len(before.Messages) == 0 {
		t.Fatal("zeki sees nothing")
	}
	g3, err := s.SetMembers(ctx, ali, g.ID, MembersInput{Remove: []string{"zeki"}})
	must(err, "remove zeki")
	if len(g3.Members) != 4 || g3.LastMessage.Body != "Zeki gruptan çıkarıldı" {
		t.Fatalf("after remove: %+v", g3.LastMessage)
	}
	_, err = s.Messages(ctx, zeki, g.ID, 0, 0, 0)
	want(err, 404, "removed member reads history")
	_, err = s.Get(ctx, zeki, g.ID)
	want(err, 404, "removed member get")
	_, err = s.Send(ctx, zeki, g.ID, "hâlâ burada mıyım", 0)
	want(err, 404, "removed member send")
	if res, _ := s.Search(ctx, zeki, "indirim", 0); len(res) != 0 {
		t.Fatal("removed member searches history")
	}
	if l, _ := s.List(ctx, zeki); containsChat(l, g.ID) {
		t.Fatal("removed member lists chat")
	}
	want(s.AuthorizeAttachment(ctx, "zeki", roles.Edit, rp.ID, false), 404, "removed member attachment")
	if u, _ := s.UnreadSummary(ctx, zeki); u.Chats[strconv.FormatInt(g.ID, 10)] != 0 {
		t.Fatal("removed member unread")
	}

	// yönetici yükseltme / düşürme
	_, err = s.SetRole(ctx, ali, g.ID, "veli", RoleAdmin)
	must(err, "promote")
	g4, err := s.SetRole(ctx, veli, g.ID, "ali", RoleMember)
	must(err, "admin demotes admin")
	if g4.MyRole != RoleAdmin || g4.LastMessage.Body != "Ali Yılmaz artık grup yöneticisi değil" {
		t.Fatalf("demote: %+v %s", g4.MyRole, g4.LastMessage.Body)
	}
	_, err = s.Rename(ctx, ali, g.ID, "x")
	want(err, 403, "demoted admin renames")
	// son yönetici ayrılınca en eski üye (ali, grubu oluşturan) yönetici olur
	must(s.Leave(ctx, veli, g.ID), "admin leaves")
	ag, err = s.Get(ctx, ali, g.ID)
	must(err, "ali after succession")
	if ag.MyRole != RoleAdmin || ag.LastMessage.Kind != MsgSystem || ag.LastMessage.Body != "Ali Yılmaz artık grup yöneticisi" {
		t.Fatalf("succession: %s %+v", ag.MyRole, ag.LastMessage)
	}
	_, err = s.Get(ctx, veli, g.ID)
	want(err, 404, "left member get")
	// kendini çıkarmak = ayrılmak; görüntüleme yetkisi ayrılabilir
	out, err := s.SetMembers(ctx, ali, g.ID, MembersInput{Remove: []string{"ali"}})
	if err != nil || out != nil {
		t.Fatalf("self remove: %+v %v", out, err)
	}
	ayG, _ := s.Get(ctx, ayse, g.ID)
	if ayG == nil {
		t.Fatal("ayse lost group")
	}
	// ali ayrıldı: halef en eski kalan üye
	must(s.Leave(ctx, ayse, g.ID), "view-level leaves")
	mg, err := s.Get(ctx, mehmet, g.ID)
	must(err, "mehmet get")
	if mg.MyRole != RoleAdmin || len(mg.Members) != 1 {
		t.Fatalf("mehmet: %+v", mg)
	}
	// son üye ayrılınca grup silinir
	must(s.Leave(ctx, mehmet, g.ID), "last member leaves")
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_chats WHERE id = ?", e.pg), g.ID).Scan(&cnt)
	if cnt != 0 {
		t.Fatal("empty group not deleted")
	}
	e.raw.QueryRow(workspace.Rebind("SELECT COUNT(*) FROM kokpit_chat_messages WHERE chat_id = ?", e.pg), g.ID).Scan(&cnt)
	if cnt != 0 {
		t.Fatal("messages of deleted group left")
	}

	// ---- hız sınırı ----
	rl, err := s.CreateGroup(ctx, mehmet, GroupInput{Name: "Hız"})
	must(err, "rate group")
	s.sendLimit = NewLimiter(SendLimit, SendWindow) // önceki denemeler (başarısızlar dahil) sayılır
	for i := 0; i < SendLimit; i++ {
		if _, err := s.Send(ctx, mehmet, rl.ID, "m"+strconv.Itoa(i), 0); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}
	_, err = s.Send(ctx, mehmet, rl.ID, "fazla", 0)
	want(err, 429, "rate limit")
	_, err = s.Send(ctx, mehmet, rl.ID, strings.Repeat("a", MaxBody+1), 0)
	want(err, 400, "body too long")
}

func containsChat(l []Chat, id int64) bool {
	for _, c := range l {
		if c.ID == id {
			return true
		}
	}
	return false
}

func ptr[T any](v T) *T { return &v }
