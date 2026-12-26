package roles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBuiltinLevels(t *testing.T) {
	m := memberRole()
	want := map[string]Level{AppDatabase: None, AppContacts: View, AppNotes: Edit, AppTasks: Edit, AppFiles: Edit,
		AppGallery: Edit, AppMedia: Edit, AppChat: Edit}
	for app, l := range want {
		if m.Level(app) != l {
			t.Errorf("member %s = %s, want %s", app, m.Level(app), l)
		}
	}
	if m.Level(AppServer) != None || m.Level(AppSettingsSystem) != None || m.ConnAllowed("x") {
		t.Fatal("member must not get server / settings-system / connections")
	}
	a := adminRole()
	for _, app := range append(Apps, AppServer, AppSettingsSystem) {
		if a.Level(app) != Manage {
			t.Errorf("admin %s = %s", app, a.Level(app))
		}
	}
	if !a.ConnAllowed("anything") || a.Level("unknown") != None {
		t.Fatal("admin conn / unknown app")
	}
}

func TestLevelOrder(t *testing.T) {
	if !Manage.AtLeast(Edit) || !Edit.AtLeast(View) || View.AtLeast(Edit) || None.AtLeast(View) || Level("bogus").AtLeast(View) {
		t.Fatal("level order")
	}
}

func TestCustomRoleCRUD(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	conns := map[string]bool{"c1": true, "c2": true}
	exists := func(id string) bool { return conns[id] }

	// doğrulama
	bad := []Input{
		{Name: ""},
		{Name: "Yönetici"},
		{Name: "x", Apps: map[string]Level{"server": View}},
		{Name: "x", Apps: map[string]Level{"notes": "owner"}},
		{Name: "x", Apps: map[string]Level{"database": View}, DBConnections: []string{"nope"}},
	}
	for i, in := range bad {
		var ve *ValidationError
		if _, err := s.Create(in, exists); !errors.As(err, &ve) {
			t.Errorf("bad[%d]: %v", i, err)
		}
	}

	r, err := s.Create(Input{Name: "Muhasebe Ekibi", Apps: map[string]Level{"database": View, "notes": Edit},
		DBConnections: []string{"c1", "c1"}}, exists)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "muhasebe-ekibi" || r.Builtin || len(r.DBConnections) != 1 || r.Level(AppChat) != None || r.Level(AppNotes) != Edit {
		t.Fatalf("created: %+v", r)
	}
	if !r.ConnAllowed("c1") || r.ConnAllowed("c2") || r.Level(AppServer) != None {
		t.Fatal("conn filter")
	}
	if _, err := s.Create(Input{Name: "muhasebe ekibi"}, exists); err == nil {
		t.Fatal("duplicate name accepted")
	}
	r2, err := s.Create(Input{Name: "Muhasebe-Ekibi!"}, exists)
	if err != nil || r2.ID != "muhasebe-ekibi-2" {
		t.Fatalf("slug collision: %v %+v", err, r2)
	}

	// dosya 0600 ve yeniden açınca aynı
	fi, err := os.Stat(filepath.Join(dir, "roles.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm: %v %v", err, fi.Mode())
	}
	s2, _ := Open(dir)
	if got, ok := s2.Get("muhasebe-ekibi"); !ok || got.Level(AppDatabase) != View {
		t.Fatal("reload")
	}

	// silinmiş bağlantı: rolde varsa sessizce düşer, yeni bilinmeyen id hata
	delete(conns, "c1")
	u, err := s.Update(r.ID, Input{Name: r.Name, Apps: r.Apps, DBConnections: []string{"c1", "c2"}}, exists)
	if err != nil || len(u.DBConnections) != 1 || u.DBConnections[0] != "c2" {
		t.Fatalf("tolerate deleted: %v %+v", err, u)
	}
	if _, err := s.Update(r.ID, Input{Name: r.Name, Apps: r.Apps, DBConnections: []string{"c9"}}, exists); err == nil {
		t.Fatal("unknown conn accepted on update")
	}
	// database none → bağlantı listesi boşaltılır
	u, _ = s.Update(r.ID, Input{Name: r.Name, Apps: map[string]Level{"database": None}, DBConnections: []string{"c2"}}, exists)
	if len(u.DBConnections) != 0 || u.ConnAllowed("c2") {
		t.Fatal("database none keeps conns")
	}

	// hazır roller değiştirilemez / silinemez
	if _, err := s.Update(Admin, Input{Name: "x"}, exists); !errors.Is(err, ErrBuiltin) {
		t.Fatal("update builtin")
	}
	if err := s.Delete(Member, nil); !errors.Is(err, ErrBuiltin) {
		t.Fatal("delete builtin")
	}
	if err := s.Delete(r.ID, func(string) int { return 1 }); !errors.Is(err, ErrInUse) {
		t.Fatal("delete in use")
	}
	if err := s.Delete(r.ID, func(string) int { return 0 }); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(r.ID); ok {
		t.Fatal("still there")
	}
	if err := s.Delete(r.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatal("delete missing")
	}
}

func TestResolveUnknownDenies(t *testing.T) {
	var s *Store
	r := s.Resolve("deleted-role")
	if r.IsAdmin() || r.Can(AppContacts, View) || r.ConnAllowed("c1") {
		t.Fatal("unknown role must have no permissions")
	}
	if !s.Resolve(Admin).IsAdmin() {
		t.Fatal("admin")
	}
}
