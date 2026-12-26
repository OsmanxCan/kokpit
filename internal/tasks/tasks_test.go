package tasks

import (
	"encoding/json"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/roles"
)

func f(v float64) *float64 { return &v }

func TestBetween(t *testing.T) {
	cases := []struct {
		lo, hi *float64
		want   float64
		ok     bool
	}{
		{nil, nil, posStep, true},
		{nil, f(1024), 0, true},
		{f(2048), nil, 3072, true},
		{f(1024), f(2048), 1536, true},
		{f(1), f(1 + 1e-7), 0, false},
		{f(5), f(5), 0, false},
		{f(6), f(5), 0, false}, // bozuk sıra
	}
	for _, c := range cases {
		got, ok := between(c.lo, c.hi)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("between(%v,%v) = %v,%v want %v,%v", c.lo, c.hi, got, ok, c.want, c.ok)
		}
	}
	// art arda aynı araya ekleme sonunda yeniden numaralama ister
	lo, hi := 1024.0, 2048.0
	n := 0
	for {
		p, ok := between(&lo, &hi)
		if !ok {
			break
		}
		if p <= lo || p >= hi {
			t.Fatalf("out of range %v", p)
		}
		hi = p
		n++
		if n > 200 {
			t.Fatal("never renormalized")
		}
	}
	if n < 20 {
		t.Fatalf("renormalized too early: %d", n)
	}
}

func TestRenumberInsertPlacement(t *testing.T) {
	if r := renumber(3); r[0] != 1024 || r[2] != 3072 {
		t.Fatal(r)
	}
	ids := []int64{10, 20, 30}
	if g := insertAt(ids, 1, 99); len(g) != 4 || g[1] != 99 || g[2] != 20 {
		t.Fatal(g)
	}
	if g := insertAt(ids, -5, 99); g[0] != 99 {
		t.Fatal(g)
	}
	if g := insertAt(ids, 50, 99); g[3] != 99 {
		t.Fatal(g)
	}
	if len(ids) != 3 || ids[1] != 20 {
		t.Fatal("input modified")
	}
	cases := []struct {
		before, after int64
		idx           int
		ok            bool
	}{
		{0, 0, 3, true},
		{10, 0, 1, true},
		{30, 0, 3, true},
		{0, 10, 0, true},
		{0, 30, 2, true},
		{10, 20, 1, true},
		{10, 30, 1, true}, // yan yana değil: üstteki komşuya göre
		{77, 20, 1, true},
		{77, 0, 0, false},
		{0, 77, 0, false},
		{77, 78, 0, false},
	}
	for _, c := range cases {
		idx, ok := placement(ids, c.before, c.after)
		if idx != c.idx || ok != c.ok {
			t.Errorf("placement(%d,%d) = %d,%v want %d,%v", c.before, c.after, idx, ok, c.idx, c.ok)
		}
	}
	pos := []float64{1024, 2048}
	if p, ok := positionAt(pos, 0); !ok || p != 0 {
		t.Fatal(p)
	}
	if p, ok := positionAt(pos, 1); !ok || p != 1536 {
		t.Fatal(p)
	}
	if p, ok := positionAt(pos, 2); !ok || p != 3072 {
		t.Fatal(p)
	}
	if p, ok := positionAt(nil, 0); !ok || p != posStep {
		t.Fatal(p)
	}
}

func TestPermissionMatrix(t *testing.T) {
	type row struct {
		level                                      roles.Level
		member                                     string
		view, edit, comment, manage, delOther, own bool
	}
	N, V, E, M := roles.None, roles.View, roles.Edit, roles.Manage
	rows := []row{
		{N, "owner", false, false, false, false, false, false},
		{V, "", false, false, false, false, false, false},
		{V, "viewer", true, false, false, false, false, false},
		{V, "editor", true, false, false, false, false, false},
		{V, "owner", true, false, false, false, false, false},
		{E, "", false, false, false, false, false, false},
		{E, "viewer", true, false, true, false, false, true},
		{E, "editor", true, true, true, false, false, true},
		{E, "owner", true, true, true, true, true, true},
		{E, "bogus", false, false, false, false, false, false},
		{M, "", true, true, true, true, true, true},
		{M, "viewer", true, true, true, true, true, true},
	}
	for _, r := range rows {
		got := []bool{CanView(r.level, r.member), CanEditTasks(r.level, r.member), CanComment(r.level, r.member),
			CanManageProject(r.level, r.member), CanDeleteComment(r.level, r.member, false), CanDeleteComment(r.level, r.member, true)}
		want := []bool{r.view, r.edit, r.comment, r.manage, r.delOther, r.own}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s/%q check %d = %v want %v", r.level, r.member, i, got[i], want[i])
			}
		}
		if CanEditComment(r.level, r.member, true) != r.comment || CanEditComment(r.level, r.member, false) {
			t.Errorf("%s/%q edit comment", r.level, r.member)
		}
	}
	if CanCreateProject(V) || !CanCreateProject(E) || !CanCreateProject(M) || CanCreateProject(N) {
		t.Error("create project")
	}
	admin := roles.Builtins()[0]
	if EffectiveRole(admin.Level(roles.AppTasks), "") != RoleOwner {
		t.Error("admin is not owner everywhere")
	}
	if EffectiveRole(M, "viewer") != RoleOwner || EffectiveRole(E, "viewer") != RoleViewer || EffectiveRole(N, "owner") != "" {
		t.Error("effective role")
	}
}

func TestOptInt64AndHelpers(t *testing.T) {
	var in TaskInput
	if err := json.Unmarshal([]byte(`{"title":"x"}`), &in); err != nil || in.DueAt.Set {
		t.Fatal("absent", in.DueAt)
	}
	if err := json.Unmarshal([]byte(`{"dueAt":null}`), &in); err != nil || !in.DueAt.Set || in.DueAt.Value != nil {
		t.Fatal("null", in.DueAt)
	}
	in = TaskInput{}
	if err := json.Unmarshal([]byte(`{"dueAt":1700000000}`), &in); err != nil || !in.DueAt.Set || *in.DueAt.Value != 1700000000 {
		t.Fatal("value", in.DueAt)
	}
	if err := json.Unmarshal([]byte(`{"dueAt":"x"}`), &in); err == nil {
		t.Fatal("string accepted")
	}
	if p := likePattern("A%b_c!"); p != "%a!%b!_c!!%" {
		t.Fatal(p)
	}
	rm, add := diff([]string{"a", "b", "c"}, []string{"c", "d"})
	if len(rm) != 2 || rm[0] != "a" || len(add) != 1 || add[0] != "d" {
		t.Fatal(rm, add)
	}
	if s := cleanText(" a\x00b\u2028\nc ", 10, false); s != "abc" {
		t.Fatalf("%q", s)
	}
	if s := cleanText("a\r\nb", 10, true); s != "a\nb" {
		t.Fatalf("%q", s)
	}
	if s := cleanText("çğüşöıİ", 3, false); s != "çğü" {
		t.Fatalf("%q", s)
	}
	if _, err := cleanColor("#3b82f6"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"red;x", "#12345678901234567", "url(x)"} {
		if _, err := cleanColor(bad); err == nil {
			t.Fatalf("color %q accepted", bad)
		}
	}
	if l, err := cleanLabels([]string{" a ", "a", "", "b"}); err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	many := make([]string, 21)
	for i := range many {
		many[i] = string(rune('a' + i))
	}
	if _, err := cleanLabels(many); err == nil {
		t.Fatal("too many labels")
	}
	if placeholders(3) != "?, ?, ?" || placeholders(0) != "" {
		t.Fatal("placeholders")
	}
}
