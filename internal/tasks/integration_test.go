package tasks

// Gerçek MySQL/MariaDB ve PostgreSQL ile entegrasyon testleri. Ortam değişkenleri
// yoksa atlanır:
//
//	KOKPIT_TEST_MYSQL=mysql://kokpit:kokpit-test@127.0.0.1:3306/testdb
//	KOKPIT_TEST_PG=postgres://postgres:kokpit-test@127.0.0.1:5432/testdb
//
// Diğer paketlerin testleriyle çakışmamak için ayrı bir veritabanı (kp_tasks_test)
// oluşturulur ve sonunda silinir.

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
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
	"github.com/OsmanxCan/kokpit/internal/workspace"

	"github.com/OsmanxCan/kokpit/internal/testdb"
)

type sentNote struct{ user, kind, title, body, link string }

// recBackend gerçek Manager; bildirimleri ayrıca kaydeder.
type recBackend struct {
	*workspace.Manager
	mu   sync.Mutex
	sent []sentNote
}

func (b *recBackend) Notify(ctx context.Context, user, kind, title, body, link string) error {
	b.mu.Lock()
	b.sent = append(b.sent, sentNote{user, kind, title, body, link})
	b.mu.Unlock()
	return b.Manager.Notify(ctx, user, kind, title, body, link)
}

func (b *recBackend) take() []sentNote {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sent
	b.sent = nil
	return s
}

type fakeAtt struct {
	mu      sync.Mutex
	deleted []int64
}

func (f *fakeAtt) DeleteForMany(_ context.Context, kind string, ids []int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if kind == "task" {
		f.deleted = append(f.deleted, ids...)
	}
	return nil
}

// TestDB test için kurulmuş çalışma alanı veritabanı (sunucu testleri de kullanır).
type TestDB struct {
	M   *workspace.Manager
	Raw *sql.DB
	PG  bool
}

// SetupTestDB env'deki sunucuda dbName adlı boş bir veritabanı oluşturur, Kokpit
// migration'larını kurar ve çalışma alanını açar. env yoksa testi atlar.
func SetupTestDB(t *testing.T, env, dbName string) *TestDB {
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
	pg := engine == "postgres"
	in := dbconn.Input{Name: "tasks " + engine, Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(),
		Password: pw, Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
	p, err := dbconn.Normalize(in)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	drop := "DROP DATABASE IF EXISTS " + dbName
	create := "CREATE DATABASE " + dbName + " CHARACTER SET utf8mb4"
	if pg {
		drop += " WITH (FORCE)"
		create = "CREATE DATABASE " + dbName
	}
	if _, err := admin.Exec(drop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(create); err != nil {
		t.Fatal(err)
	}
	in.Database = dbName
	dir := t.TempDir()
	st, err := dbconn.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	pools := dbconn.NewPools(st)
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := m.Setup(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(ctx); !s.Ready {
		t.Fatalf("workspace not ready: %+v", s)
	}
	pp, _ := dbconn.Normalize(in)
	raw, err := dbconn.OpenDB(pp, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		raw.Close()
		pools.Close()
		admin.Exec(drop)
	})
	return &TestDB{M: m, Raw: raw, PG: pg}
}

func TestTasksMySQL(t *testing.T)    { runTasks(t, SetupTestDB(t, "KOKPIT_TEST_MYSQL", "kp_tasks_test")) }
func TestTasksPostgres(t *testing.T) { runTasks(t, SetupTestDB(t, "KOKPIT_TEST_PG", "kp_tasks_test")) }

func code(err error) int {
	if err == nil {
		return 200
	}
	return StatusOf(err)
}

func runTasks(t *testing.T, tdb *TestDB) {
	ctx := context.Background()
	b := &recBackend{Manager: tdb.M}
	att := &fakeAtt{}
	users := map[string]bool{"ali": true, "veli": true, "ayse": true, "mehmet": true, "zeynep": true, "pasif": false, "yonetici": true}
	s := New(b, att, func(u string) (string, bool, bool) {
		el, ok := users[u]
		return strings.ToUpper(u[:1]) + u[1:], el, ok
	})
	clock := time.Unix(1_800_000_000, 0)
	s.Now = func() time.Time { return clock }

	ali := Actor{"ali", roles.Edit}       // proje sahibi
	veli := Actor{"veli", roles.Edit}     // düzenleyici
	ayse := Actor{"ayse", roles.Edit}     // izleyici
	mehmet := Actor{"mehmet", roles.Edit} // üye değil
	zeynep := Actor{"zeynep", roles.View} // düzenleyici ama uygulamada sadece görüntüle
	yonetici := Actor{"yonetici", roles.Manage}

	// --- proje oluşturma
	if _, err := s.CreateProject(ctx, zeynep, ProjectInput{Name: ptr("x")}); code(err) != 403 {
		t.Fatalf("view-level create: %v", err)
	}
	if _, err := s.CreateProject(ctx, ali, ProjectInput{Name: ptr("  ")}); code(err) != 400 {
		t.Fatalf("empty name: %v", err)
	}
	p, err := s.CreateProject(ctx, ali, ProjectInput{Name: ptr("Kokpit 0.8"), Description: ptr("açıklama"), Color: ptr("#3b82f6")})
	if err != nil {
		t.Fatal(err)
	}
	if p.MyRole != RoleOwner || len(p.Columns) != 3 || !p.Columns[2].IsDone || p.Columns[0].Name != "Yapılacak" || len(p.Members) != 1 || p.Members[0].DisplayName != "Ali" {
		t.Fatalf("project: %+v", p)
	}
	pid := p.ID
	todo, doing, done := p.Columns[0].ID, p.Columns[1].ID, p.Columns[2].ID

	// --- üyeler
	if _, _, err := s.SetMembers(ctx, ali, pid, []MemberInput{{"veli", RoleEditor}}); code(err) != 400 {
		t.Fatalf("no owner: %v", err)
	}
	if _, _, err := s.SetMembers(ctx, ali, pid, []MemberInput{{"ali", RoleOwner}, {"pasif", RoleViewer}}); code(err) != 400 {
		t.Fatalf("inactive member: %v", err)
	}
	if _, _, err := s.SetMembers(ctx, ali, pid, []MemberInput{{"ali", RoleOwner}, {"yok", RoleViewer}}); code(err) != 400 {
		t.Fatalf("unknown member: %v", err)
	}
	if _, _, err := s.SetMembers(ctx, ali, pid, []MemberInput{{"ali", RoleOwner}, {"veli", "admin"}}); code(err) != 400 {
		t.Fatalf("bad role: %v", err)
	}
	b.take()
	p, added, err := s.SetMembers(ctx, ali, pid, []MemberInput{{"ali", RoleOwner}, {"veli", RoleEditor}, {"ayse", RoleViewer}, {"zeynep", RoleEditor}})
	if err != nil || len(p.Members) != 4 || len(added) != 3 {
		t.Fatalf("members: %v %+v", err, p)
	}
	notes := b.take()
	if len(notes) != 3 || notes[0].kind != "project_added" || notes[0].link != "/gorevler?proje="+strconv.FormatInt(pid, 10) {
		t.Fatalf("project_added notes: %+v", notes)
	}
	for _, n := range notes {
		if n.user == "ali" {
			t.Fatal("actor notified")
		}
	}
	if _, _, err := s.SetMembers(ctx, veli, pid, []MemberInput{{"veli", RoleOwner}}); code(err) != 403 {
		t.Fatalf("editor changed members: %v", err)
	}
	if _, err := s.UpdateProject(ctx, veli, pid, ProjectInput{Name: ptr("x")}); code(err) != 403 {
		t.Fatalf("editor renamed project: %v", err)
	}
	if _, err := s.CreateColumn(ctx, veli, pid, ColumnInput{Name: ptr("x")}); code(err) != 403 {
		t.Fatalf("editor added column: %v", err)
	}

	// --- izolasyon: üye olmayan göremez
	if _, err := s.GetProject(ctx, mehmet, pid); code(err) != 404 {
		t.Fatalf("non-member get project: %v", err)
	}
	if l, _ := s.ListProjects(ctx, mehmet, false); len(l) != 0 {
		t.Fatalf("non-member list: %+v", l)
	}
	if _, err := s.ListTasks(ctx, mehmet, pid, ListFilter{}); code(err) != 404 {
		t.Fatalf("non-member list tasks: %v", err)
	}
	if _, err := s.CreateTask(ctx, mehmet, pid, TaskInput{Title: ptr("x")}); code(err) != 404 {
		t.Fatalf("non-member create task: %v", err)
	}
	l, err := s.ListProjects(ctx, ayse, false)
	if err != nil || len(l) != 1 || l[0].MyRole != RoleViewer || l[0].Members != 4 {
		t.Fatalf("viewer list: %v %+v", err, l)
	}
	if l, _ := s.ListProjects(ctx, yonetici, false); len(l) != 1 || l[0].MyRole != RoleOwner {
		t.Fatalf("manage list: %+v", l)
	}

	// --- görev oluşturma
	b.take()
	if _, err := s.CreateTask(ctx, ayse, pid, TaskInput{Title: ptr("x")}); code(err) != 403 {
		t.Fatalf("viewer create: %v", err)
	}
	if _, err := s.CreateTask(ctx, zeynep, pid, TaskInput{Title: ptr("x")}); code(err) != 403 {
		t.Fatalf("view-level editor create: %v", err)
	}
	if _, err := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("x"), Assignees: &[]string{"mehmet"}}); code(err) != 400 {
		t.Fatalf("non-member assignee: %v", err)
	}
	if _, err := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("x"), Priority: iptr(5)}); code(err) != 400 {
		t.Fatalf("priority: %v", err)
	}
	if _, err := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("x"), ColumnID: &done}); err != nil {
		t.Fatal(err)
	}
	due := clock.Unix() + 3600
	t1, err := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("Birinci görev"), Description: ptr("**md**"), Priority: iptr(3),
		DueAt: OptInt64{Set: true, Value: &due}, Assignees: &[]string{"veli", "ayse"}, Labels: &[]string{"ön yüz", "acil", "acil"}})
	if err != nil {
		t.Fatal(err)
	}
	if t1.ColumnID != todo || t1.Version != 1 || len(t1.Assignees) != 2 || len(t1.Labels) != 2 || !t1.CanEdit || t1.CompletedAt != nil || *t1.DueAt != due {
		t.Fatalf("task: %+v", t1)
	}
	notes = b.take()
	if len(notes) != 1 || notes[0].user != "ayse" || notes[0].kind != "task_assigned" || notes[0].title != "Sana bir görev atandı" ||
		notes[0].body != "Birinci görev" || notes[0].link != "/gorevler?gorev="+strconv.FormatInt(t1.ID, 10) {
		t.Fatalf("assign notes (actor must be skipped): %+v", notes)
	}
	t2, _ := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("İkinci")})
	t3, _ := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("Üçüncü 100%_özel")})
	if t2.Position <= t1.Position || t3.Position <= t2.Position {
		t.Fatalf("positions %v %v %v", t1.Position, t2.Position, t3.Position)
	}
	// tamamlandı sütununda oluşturulan görev
	items, _ := s.ListTasks(ctx, ali, pid, ListFilter{})
	var inDone *TaskItem
	for i := range items {
		if items[i].ColumnID == done {
			inDone = &items[i]
		}
	}
	if inDone == nil || inDone.CompletedAt == nil {
		t.Fatalf("created in done column: %+v", items)
	}

	// --- izleyici ve üye olmayan: görev erişimi
	if g, err := s.GetTask(ctx, ayse, t1.ID); err != nil || g.CanEdit || !g.CanComment {
		t.Fatalf("viewer get: %v %+v", err, g)
	}
	if g, err := s.GetTask(ctx, zeynep, t1.ID); err != nil || g.CanEdit || g.CanComment {
		t.Fatalf("view-level get: %v %+v", err, g)
	}
	if _, err := s.GetTask(ctx, mehmet, t1.ID); code(err) != 404 {
		t.Fatalf("non-member get task: %v", err)
	}
	if err := s.CanAccessTask(ctx, mehmet, t1.ID, false); code(err) != 404 {
		t.Fatalf("non-member attachment read: %v", err)
	}
	if err := s.CanAccessTask(ctx, ayse, t1.ID, false); err != nil {
		t.Fatalf("viewer attachment read: %v", err)
	}
	if err := s.CanAccessTask(ctx, ayse, t1.ID, true); code(err) != 403 {
		t.Fatalf("viewer attachment write: %v", err)
	}
	if err := s.CanAccessTask(ctx, veli, t1.ID, true); err != nil {
		t.Fatalf("editor attachment write: %v", err)
	}
	if _, err := s.UpdateTask(ctx, ayse, t1.ID, TaskInput{Title: ptr("x"), Version: iptr(1)}); code(err) != 403 {
		t.Fatalf("viewer update: %v", err)
	}
	if _, err := s.UpdateTask(ctx, mehmet, t1.ID, TaskInput{Title: ptr("x"), Version: iptr(1)}); code(err) != 404 {
		t.Fatalf("non-member update: %v", err)
	}
	if _, err := s.MoveTask(ctx, ayse, t1.ID, MoveInput{ColumnID: doing}); code(err) != 403 {
		t.Fatalf("viewer move: %v", err)
	}
	if err := s.DeleteTask(ctx, mehmet, t1.ID); code(err) != 404 {
		t.Fatalf("non-member delete: %v", err)
	}
	if g, err := s.GetTask(ctx, yonetici, t1.ID); err != nil || !g.CanEdit || g.MyRole != RoleOwner {
		t.Fatalf("manage get: %v", err)
	}

	// --- filtreler
	if l, _ := s.ListTasks(ctx, ali, pid, ListFilter{Assignee: "ayse"}); len(l) != 1 || l[0].ID != t1.ID {
		t.Fatalf("assignee filter: %+v", l)
	}
	if l, _ := s.ListTasks(ctx, ali, pid, ListFilter{Label: "acil"}); len(l) != 1 || l[0].ID != t1.ID || len(l[0].Labels) != 2 {
		t.Fatalf("label filter: %+v", l)
	}
	if l, _ := s.ListTasks(ctx, ali, pid, ListFilter{Query: "100%_"}); len(l) != 1 || l[0].ID != t3.ID {
		t.Fatalf("q filter escaped: %+v", l)
	}
	if l, _ := s.ListTasks(ctx, ali, pid, ListFilter{Query: "%"}); len(l) != 1 {
		t.Fatalf("q %% literal: %+v", l)
	}
	if l, _ := s.ListTasks(ctx, ali, pid, ListFilter{Query: "MD"}); len(l) != 1 || l[0].ID != t1.ID {
		t.Fatalf("q description case-insensitive: %+v", l)
	}

	// --- sürüm çakışması
	b.take()
	u1, err := s.UpdateTask(ctx, veli, t1.ID, TaskInput{Title: ptr("Birinci (düzenlendi)"), Assignees: &[]string{"veli", "ayse", "ali"}, Version: iptr(1)})
	if err != nil || u1.Version != 2 || u1.Title != "Birinci (düzenlendi)" || len(u1.Assignees) != 3 {
		t.Fatalf("update: %v %+v", err, u1)
	}
	if notes = b.take(); len(notes) != 1 || notes[0].user != "ali" {
		t.Fatalf("only new assignee notified: %+v", notes)
	}
	_, err = s.UpdateTask(ctx, ali, t1.ID, TaskInput{Title: ptr("eski"), Version: iptr(1)})
	var ce *ConflictError
	if !errors.As(err, &ce) || code(err) != 409 || ce.Current == nil || ce.Current.Version != 2 || ce.Current.Title != "Birinci (düzenlendi)" {
		t.Fatalf("conflict: %v", err)
	}
	if _, err := s.UpdateTask(ctx, ali, t1.ID, TaskInput{Title: ptr("x")}); code(err) != 400 {
		t.Fatalf("missing version: %v", err)
	}
	// atananı çıkarma, etiket değiştirme, tarih temizleme
	u2, err := s.UpdateTask(ctx, ali, t1.ID, TaskInput{Assignees: &[]string{"veli"}, Labels: &[]string{"yeni"}, DueAt: OptInt64{Set: true}, Version: iptr(2)})
	if err != nil || len(u2.Assignees) != 1 || u2.Labels[0] != "yeni" || u2.DueAt != nil || u2.Title != "Birinci (düzenlendi)" {
		t.Fatalf("update 2: %v %+v", err, u2)
	}
	if notes = b.take(); len(notes) != 0 {
		t.Fatalf("no notes expected: %+v", notes)
	}

	// --- taşıma ve sıralama
	pos, err := s.MoveTask(ctx, veli, t3.ID, MoveInput{ColumnID: todo, AfterID: t1.ID}) // en üste
	if err != nil {
		t.Fatal(err)
	}
	order := func(col int64) []int64 {
		l, err := s.ListTasks(ctx, ali, pid, ListFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, x := range l {
			if x.ColumnID == col {
				ids = append(ids, x.ID)
			}
		}
		return ids
	}
	if o := order(todo); !eq(o, t3.ID, t1.ID, t2.ID) || pos >= t1.Position {
		t.Fatalf("move to top: %v pos %v", o, pos)
	}
	if _, err := s.MoveTask(ctx, veli, t3.ID, MoveInput{ColumnID: todo, BeforeID: t1.ID, AfterID: t2.ID}); err != nil {
		t.Fatal(err)
	}
	if o := order(todo); !eq(o, t1.ID, t3.ID, t2.ID) {
		t.Fatalf("move between: %v", o)
	}
	if _, err := s.MoveTask(ctx, veli, t3.ID, MoveInput{ColumnID: todo, BeforeID: 999999}); code(err) != 400 {
		t.Fatalf("missing neighbour: %v", err)
	}
	// başka projenin sütunu
	p2, _ := s.CreateProject(ctx, mehmet, ProjectInput{Name: ptr("Gizli")})
	if _, err := s.MoveTask(ctx, veli, t3.ID, MoveInput{ColumnID: p2.Columns[0].ID}); code(err) != 400 {
		t.Fatalf("foreign column: %v", err)
	}
	if _, err := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("x"), ColumnID: &p2.Columns[0].ID}); code(err) != 400 {
		t.Fatalf("create in foreign column: %v", err)
	}
	// tamamlandı sütunu completed_at
	clock = clock.Add(time.Minute)
	if _, err := s.MoveTask(ctx, veli, t2.ID, MoveInput{ColumnID: done}); err != nil {
		t.Fatal(err)
	}
	g, _ := s.GetTask(ctx, ali, t2.ID)
	if g.CompletedAt == nil || *g.CompletedAt != clock.Unix() || g.ColumnID != done {
		t.Fatalf("done column: %+v", g)
	}
	firstDone := *g.CompletedAt
	clock = clock.Add(time.Minute)
	s.MoveTask(ctx, veli, t2.ID, MoveInput{ColumnID: done, AfterID: inDone.ID}) // done içinde sıralama: tarih değişmez
	if g, _ = s.GetTask(ctx, ali, t2.ID); g.CompletedAt == nil || *g.CompletedAt != firstDone {
		t.Fatalf("reorder within done changed completed_at: %+v", g.CompletedAt)
	}
	s.MoveTask(ctx, veli, t2.ID, MoveInput{ColumnID: doing})
	if g, _ = s.GetTask(ctx, ali, t2.ID); g.CompletedAt != nil {
		t.Fatal("completed_at not cleared")
	}
	if l, _ := s.ListProjects(ctx, ali, false); l[0].Done != 1 || l[0].Open != 3 {
		t.Fatalf("open/done counts: %+v", l[0])
	}

	// yeniden numaralama: aynı araya defalarca ekle
	extra := []int64{}
	for i := 0; i < 3; i++ {
		x, _ := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("r" + strconv.Itoa(i)), ColumnID: &doing})
		extra = append(extra, x.ID)
	}
	// doing: t2, r0, r1, r2 → r2'yi sürekli t2 ile r0 arasına taşı, sonra r1'i…
	a, bID := t2.ID, extra[0]
	movers := []int64{extra[1], extra[2]}
	for i := 0; i < 70; i++ {
		m := movers[i%2]
		if _, err := s.MoveTask(ctx, veli, m, MoveInput{ColumnID: doing, BeforeID: a, AfterID: bID}); err != nil {
			t.Fatal(err)
		}
		bID = m
	}
	o := order(doing)
	if len(o) != 4 || o[0] != t2.ID || o[3] != extra[0] {
		t.Fatalf("after many moves: %v", o)
	}
	var minGapSeen float64 = 1e18
	var maxPos float64
	rows, err := tdb.Raw.Query(rebind("SELECT position FROM kokpit_tasks WHERE column_id = ? ORDER BY position", tdb.PG), doing)
	if err != nil {
		t.Fatal(err)
	}
	var prev *float64
	for rows.Next() {
		var p float64
		rows.Scan(&p)
		if prev != nil && p-*prev < minGapSeen {
			minGapSeen = p - *prev
		}
		prev = &p
		maxPos = p
	}
	rows.Close()
	if minGapSeen < minGap {
		t.Fatalf("gap below threshold: %v", minGapSeen)
	}
	// r0 başta 2048'deydi; yeniden numaralama [t2, x, y, r0] → 1024…4096 yapar
	if maxPos != 4*posStep {
		t.Fatalf("expected renormalized positions, r0 at %v", maxPos)
	}

	// --- yapılacaklar listesi
	if _, err := s.AddChecklist(ctx, ayse, t1.ID, ChecklistInput{Text: ptr("x")}); code(err) != 403 {
		t.Fatalf("viewer checklist: %v", err)
	}
	c1, err := s.AddChecklist(ctx, veli, t1.ID, ChecklistInput{Text: ptr("bir")})
	if err != nil {
		t.Fatal(err)
	}
	c2, _ := s.AddChecklist(ctx, veli, t1.ID, ChecklistInput{Text: ptr("iki")})
	c3, _ := s.AddChecklist(ctx, veli, t1.ID, ChecklistInput{Text: ptr("üç")})
	if c1.Position != 0 || c3.Position != 2 {
		t.Fatal("checklist positions")
	}
	if it, err := s.UpdateChecklist(ctx, veli, c2.ID, ChecklistInput{Done: bptr(true), Text: ptr("iki!")}); err != nil || !it.Done || it.Text != "iki!" {
		t.Fatalf("checklist update: %v %+v", err, it)
	}
	if it, err := s.UpdateChecklist(ctx, veli, c3.ID, ChecklistInput{Position: iptr(0)}); err != nil || it.Position != 0 {
		t.Fatalf("checklist reorder: %v %+v", err, it)
	}
	if _, err := s.UpdateChecklist(ctx, mehmet, c3.ID, ChecklistInput{Done: bptr(true)}); code(err) != 404 {
		t.Fatalf("non-member checklist: %v", err)
	}
	if err := s.DeleteChecklist(ctx, ayse, c1.ID); code(err) != 403 {
		t.Fatalf("viewer delete checklist: %v", err)
	}
	if err := s.DeleteChecklist(ctx, veli, c1.ID); err != nil {
		t.Fatal(err)
	}
	g, _ = s.GetTask(ctx, ali, t1.ID)
	if len(g.Checklist) != 2 || g.Checklist[0].ID != c3.ID || g.Checklist[1].ID != c2.ID {
		t.Fatalf("checklist: %+v", g.Checklist)
	}
	if l, _ := s.ListTasks(ctx, ali, pid, ListFilter{Assignee: "veli"}); len(l) != 1 || l[0].Checklist.Total != 2 || l[0].Checklist.Done != 1 {
		t.Fatalf("checklist counts: %+v", l)
	}

	// --- yorumlar (t1: oluşturan veli, atanan veli)
	b.take()
	cm, err := s.AddComment(ctx, ayse, t1.ID, "izleyici yorumu")
	if err != nil {
		t.Fatalf("viewer comment: %v", err)
	}
	if notes = b.take(); len(notes) != 1 || notes[0].user != "veli" || notes[0].kind != "task_comment" {
		t.Fatalf("comment notes: %+v", notes)
	}
	if _, err := s.AddComment(ctx, veli, t1.ID, "kendi"); err != nil {
		t.Fatal(err)
	}
	if notes = b.take(); len(notes) != 0 {
		t.Fatalf("actor notified on own comment: %+v", notes)
	}
	if _, err := s.AddComment(ctx, zeynep, t1.ID, "x"); code(err) != 403 {
		t.Fatalf("view-level comment: %v", err)
	}
	if _, err := s.AddComment(ctx, mehmet, t1.ID, "x"); code(err) != 404 {
		t.Fatalf("non-member comment: %v", err)
	}
	if _, err := s.AddComment(ctx, ayse, t1.ID, "   "); code(err) != 400 {
		t.Fatalf("empty comment: %v", err)
	}
	if _, err := s.UpdateComment(ctx, veli, cm.ID, "başkası"); code(err) != 403 {
		t.Fatalf("non-author edit: %v", err)
	}
	if _, err := s.UpdateComment(ctx, ali, cm.ID, "sahip"); code(err) != 403 {
		t.Fatalf("owner edit others: %v", err)
	}
	if e, err := s.UpdateComment(ctx, ayse, cm.ID, "düzenlendi"); err != nil || e.Body != "düzenlendi" || e.EditedAt == nil {
		t.Fatalf("author edit: %v %+v", err, e)
	}
	if err := s.DeleteComment(ctx, veli, cm.ID); code(err) != 403 {
		t.Fatalf("editor delete others: %v", err)
	}
	if err := s.DeleteComment(ctx, mehmet, cm.ID); code(err) != 404 {
		t.Fatalf("non-member delete comment: %v", err)
	}
	if err := s.DeleteComment(ctx, ali, cm.ID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	cm2, _ := s.AddComment(ctx, ayse, t1.ID, "tekrar")
	if err := s.DeleteComment(ctx, ayse, cm2.ID); err != nil {
		t.Fatalf("author delete: %v", err)
	}
	g, _ = s.GetTask(ctx, ali, t1.ID)
	if len(g.Comments) != 1 || g.Comments[0].AuthorName != "Veli" {
		t.Fatalf("comments: %+v", g.Comments)
	}

	// --- bana atananlar
	now := clock.Unix()
	week := now + 3*86400
	past := now - 3600
	s.UpdateTask(ctx, ali, t1.ID, TaskInput{DueAt: OptInt64{Set: true, Value: &week}, Assignees: &[]string{"veli", "ayse"}, Version: iptr(3)})
	s.UpdateTask(ctx, ali, t3.ID, TaskInput{DueAt: OptInt64{Set: true, Value: &past}, Assignees: &[]string{"ayse"}, Version: iptr(1)})
	s.UpdateTask(ctx, ali, t2.ID, TaskInput{Assignees: &[]string{"ayse"}, Version: iptr(1)})
	s.MoveTask(ctx, ali, t2.ID, MoveInput{ColumnID: done})
	mine := func(a Actor, r string) []int64 {
		l, err := s.MyTasks(ctx, a, r)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, x := range l {
			if x.ProjectName != "Kokpit 0.8" || x.ProjectID != pid || x.ProjectColor == nil || *x.ProjectColor != "#3b82f6" {
				t.Fatalf("mine project fields: %+v", x)
			}
			ids = append(ids, x.ID)
		}
		return ids
	}
	if m := mine(ayse, "all"); !eq(m, t3.ID, t1.ID, t2.ID) {
		t.Fatalf("mine all: %v", m)
	}
	if m := mine(ayse, "week"); !eq(m, t1.ID) {
		t.Fatalf("mine week: %v", m)
	}
	if m := mine(ayse, "overdue"); !eq(m, t3.ID) {
		t.Fatalf("mine overdue: %v", m)
	}
	if _, err := s.MyTasks(ctx, ayse, "bogus"); code(err) != 400 {
		t.Fatal("bad range")
	}
	if m := mine(mehmet, "all"); len(m) != 0 {
		t.Fatalf("mehmet mine: %v", m)
	}

	// --- süresi yaklaşıyor
	b.take()
	soon := now + 2*3600
	s.UpdateTask(ctx, ali, t1.ID, TaskInput{DueAt: OptInt64{Set: true, Value: &soon}, Version: iptr(4)})
	n, err := s.NotifyDueSoon(ctx)
	if err != nil || n != 1 {
		t.Fatalf("due soon: %d %v", n, err)
	}
	notes = b.take()
	sort.Slice(notes, func(i, j int) bool { return notes[i].user < notes[j].user })
	if len(notes) != 2 || notes[0].user != "ayse" || notes[1].user != "veli" || notes[0].kind != "task_due" {
		t.Fatalf("due notes: %+v", notes)
	}
	if n, _ := s.NotifyDueSoon(ctx); n != 0 || len(b.take()) != 0 {
		t.Fatal("notified twice")
	}
	// aynı tarih yeniden yazılınca sıfırlanmaz; değişince sıfırlanır
	s.UpdateTask(ctx, ali, t1.ID, TaskInput{DueAt: OptInt64{Set: true, Value: &soon}, Version: iptr(5)})
	if n, _ := s.NotifyDueSoon(ctx); n != 0 {
		t.Fatal("same due reset notification")
	}
	soon2 := soon + 60
	s.UpdateTask(ctx, ali, t1.ID, TaskInput{DueAt: OptInt64{Set: true, Value: &soon2}, Version: iptr(6)})
	if n, _ := s.NotifyDueSoon(ctx); n != 1 {
		t.Fatal("due change did not reset")
	}
	b.take()
	// atanansız görev → oluşturana; tamamlanmış görev → yok
	t4, _ := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("atanansız"), DueAt: OptInt64{Set: true, Value: &soon}})
	t5, _ := s.CreateTask(ctx, veli, pid, TaskInput{Title: ptr("bitti"), ColumnID: &done, DueAt: OptInt64{Set: true, Value: &soon}, Assignees: &[]string{"ayse"}})
	b.take()
	if n, _ := s.NotifyDueSoon(ctx); n != 1 {
		t.Fatalf("due t4: %d", n)
	}
	if notes = b.take(); len(notes) != 1 || notes[0].user != "veli" || !strings.HasSuffix(notes[0].link, strconv.FormatInt(t4.ID, 10)) {
		t.Fatalf("creator due note: %+v", notes)
	}
	_ = t5
	// gerçek bildirim tablosuna da yazıldı
	if l := tdb.M.List(ctx, "veli", 50); !l.Ready || l.Unread == 0 {
		t.Fatalf("notifications table: %+v", l)
	}

	// --- sütunlar
	if _, err := s.CreateColumn(ctx, ali, pid, ColumnInput{Name: ptr("")}); code(err) != 400 {
		t.Fatal("empty column name")
	}
	review, err := s.CreateColumn(ctx, ali, pid, ColumnInput{Name: ptr("İnceleme")})
	if err != nil || review.Position != 3 {
		t.Fatalf("column: %v %+v", err, review)
	}
	if c, err := s.UpdateColumn(ctx, ali, review.ID, ColumnInput{Position: iptr(1), Name: ptr("Gözden geçir")}); err != nil || c.Position != 1 || c.Name != "Gözden geçir" {
		t.Fatalf("column reorder: %v %+v", err, c)
	}
	if _, err := s.UpdateColumn(ctx, mehmet, review.ID, ColumnInput{Name: ptr("x")}); code(err) != 404 {
		t.Fatalf("non-member column: %v", err)
	}
	pp, _ := s.GetProject(ctx, ali, pid)
	if pp.Columns[1].ID != review.ID || pp.Columns[3].ID != done || pp.Columns[3].Position != 3 {
		t.Fatalf("columns: %+v", pp.Columns)
	}
	// sütunu tamamlandı yap → görevlerine completed_at
	s.MoveTask(ctx, ali, t4.ID, MoveInput{ColumnID: review.ID})
	if _, err := s.UpdateColumn(ctx, ali, review.ID, ColumnInput{IsDone: bptr(true)}); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.GetTask(ctx, ali, t4.ID); g.CompletedAt == nil {
		t.Fatal("isDone column did not complete tasks")
	}
	// görevli sütunu silme: moveTo gerekli
	if err := s.DeleteColumn(ctx, ali, review.ID, 0); code(err) != 400 {
		t.Fatalf("delete without moveTo: %v", err)
	}
	if err := s.DeleteColumn(ctx, ali, review.ID, p2.Columns[0].ID); code(err) != 400 {
		t.Fatalf("moveTo foreign column: %v", err)
	}
	if err := s.DeleteColumn(ctx, veli, review.ID, todo); code(err) != 403 {
		t.Fatalf("editor delete column: %v", err)
	}
	if err := s.DeleteColumn(ctx, ali, review.ID, todo); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.GetTask(ctx, ali, t4.ID); g.ColumnID != todo || g.CompletedAt != nil {
		t.Fatalf("moved task: %+v", g)
	}
	if o := order(todo); o[len(o)-1] != t4.ID {
		t.Fatalf("moved to end: %v", o)
	}
	pp, _ = s.GetProject(ctx, ali, pid)
	for i, c := range pp.Columns {
		if c.Position != i {
			t.Fatalf("positions not compacted: %+v", pp.Columns)
		}
	}
	// son sütun silinemez
	solo, _ := s.CreateProject(ctx, ali, ProjectInput{Name: ptr("tek")})
	s.DeleteColumn(ctx, ali, solo.Columns[0].ID, 0)
	s.DeleteColumn(ctx, ali, solo.Columns[1].ID, 0)
	if err := s.DeleteColumn(ctx, ali, solo.Columns[2].ID, 0); code(err) != 400 {
		t.Fatalf("delete last column: %v", err)
	}

	// --- proje ayarları, arşiv
	if up, err := s.UpdateProject(ctx, ali, pid, ProjectInput{Name: ptr("Yeni ad"), Archived: bptr(true)}); err != nil || !up.Archived || up.Name != "Yeni ad" {
		t.Fatalf("update project: %v", err)
	}
	if l, _ := s.ListProjects(ctx, ayse, false); len(l) != 0 {
		t.Fatal("archived listed")
	}
	if l, _ := s.ListProjects(ctx, ayse, true); len(l) != 1 {
		t.Fatal("archived not listed")
	}
	if m := mine(ayse, "all"); len(m) != 0 {
		t.Fatal("archived tasks in mine")
	}
	s.UpdateProject(ctx, ali, pid, ProjectInput{Name: ptr("Kokpit 0.8"), Archived: bptr(false)})

	// --- görev silme ekleri siler
	if err := s.DeleteTask(ctx, ayse, t3.ID); code(err) != 403 {
		t.Fatalf("viewer delete: %v", err)
	}
	if err := s.DeleteTask(ctx, veli, t3.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTask(ctx, ali, t3.ID); code(err) != 404 {
		t.Fatal("deleted task still there")
	}
	if len(att.deleted) != 1 || att.deleted[0] != t3.ID {
		t.Fatalf("attachments: %v", att.deleted)
	}

	// --- kendini çıkarma, yönetici her projede sahip
	p, _, err = s.SetMembers(ctx, yonetici, p2.ID, []MemberInput{{"mehmet", RoleOwner}, {"ali", RoleViewer}})
	if err != nil || p == nil || p.MyRole != RoleOwner {
		t.Fatalf("manage set members on foreign project: %v", err)
	}
	if p, _, err = s.SetMembers(ctx, mehmet, p2.ID, []MemberInput{{"ali", RoleOwner}}); err != nil || p != nil {
		t.Fatalf("self removal: %v %+v", err, p)
	}
	if _, err := s.GetProject(ctx, mehmet, p2.ID); code(err) != 404 {
		t.Fatal("removed member still sees project")
	}

	// --- proje silme (görevlerle; MySQL'de sütun FK'si önce görevlerin silinmesini gerektirir)
	att.deleted = nil
	if _, err := s.DeleteProject(ctx, veli, pid); code(err) != 403 {
		t.Fatalf("editor delete project: %v", err)
	}
	var ntasks int
	tdb.Raw.QueryRow(rebind("SELECT COUNT(*) FROM kokpit_tasks WHERE project_id = ?", tdb.PG), pid).Scan(&ntasks)
	if ntasks < 4 {
		t.Fatalf("expected tasks before delete, got %d", ntasks)
	}
	name, err := s.DeleteProject(ctx, ali, pid)
	if err != nil || name != "Kokpit 0.8" {
		t.Fatalf("delete project: %v", err)
	}
	if len(att.deleted) != ntasks {
		t.Fatalf("attachments for %d tasks, want %d", len(att.deleted), ntasks)
	}
	for _, tbl := range []string{"kokpit_tasks", "kokpit_task_columns", "kokpit_project_members", "kokpit_task_comments", "kokpit_task_checklist", "kokpit_task_assignees"} {
		var n int
		q := "SELECT COUNT(*) FROM " + tbl
		switch tbl {
		case "kokpit_tasks", "kokpit_task_columns", "kokpit_project_members":
			q += " WHERE project_id = " + strconv.FormatInt(pid, 10)
		}
		tdb.Raw.QueryRow(q).Scan(&n)
		if tbl == "kokpit_tasks" || tbl == "kokpit_task_columns" || tbl == "kokpit_project_members" {
			if n != 0 {
				t.Fatalf("%s rows left: %d", tbl, n)
			}
		}
	}
	if _, err := s.GetProject(ctx, yonetici, pid); code(err) != 404 {
		t.Fatal("project still exists")
	}

	// çalışma alanı kapalı → 503
	tdb.M.Configure(false, "")
	if _, err := s.ListProjects(ctx, ali, false); code(err) != 503 {
		t.Fatalf("not ready: %v", err)
	}
}

func ptr(s string) *string { return &s }
func iptr(i int) *int      { return &i }
func bptr(b bool) *bool    { return &b }

func eq(got []int64, want ...int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
