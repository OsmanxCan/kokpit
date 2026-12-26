package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/OsmanxCan/kokpit/internal/userref"
)

func TestUserIDsAssignedAndStable(t *testing.T) {
	dir := t.TempDir()
	// 0.9 ve öncesinden kalan, kimliksiz kayıtlar
	old := map[string]*User{
		"ali":  {Username: "ali", PassHash: "x", CreatedAt: 100},
		"veli": {Username: "veli", PassHash: "y", CreatedAt: 200, Role: RoleMember, Status: StatusActive},
	}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(dir, "users.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ali, ok := st.User("ali")
	if !ok || !userref.IsIDFormat(ali.ID) || ali.ID != userref.LegacyID("ali", 100) {
		t.Fatalf("eski kullanıcıya kimlik verilmedi: %+v", ali)
	}
	// kimlik dosyaya yazıldı: ikinci açılış (veya aynı anda çalışan komut) aynısını görür
	st2, _ := Open(dir)
	if a2, _ := st2.User("ali"); a2.ID != ali.ID {
		t.Fatal("kimlik kalıcı değil", a2.ID, ali.ID)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "users.json"))
	var saved map[string]User
	json.Unmarshal(raw, &saved)
	if saved["ali"].ID != ali.ID || saved["veli"].ID == "" {
		t.Fatal("kimlikler kaydedilmedi", string(raw))
	}

	if u, ok := st.UserByID(ali.ID); !ok || u.Username != "ali" {
		t.Fatal("kimlikle bulunamadı")
	}
	if _, ok := st.UserByID("u_00000000000000000000"); ok {
		t.Fatal("olmayan kimlik bulundu")
	}
	m := st.UserIDs()
	if len(m) != 2 || m["ali"] != ali.ID {
		t.Fatal(m)
	}

	// değişiklikler kimliği korur
	if _, err := st.ModifyUser("ali", func(u *User, _ []User) error { u.ID = "u_hack"; u.DisplayName = "Ali"; return nil }); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.User("ali"); a.ID != ali.ID || a.DisplayName != "Ali" {
		t.Fatal("ModifyUser kimliği değiştirdi", a.ID)
	}
	u, _ := st.User("ali")
	u.ID, u.PassHash = "", "z"
	if err := st.UpsertUser(u); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.User("ali"); a.ID != ali.ID || a.PassHash != "z" {
		t.Fatal("UpsertUser kimliği değiştirdi", a.ID)
	}

	// silip aynı adla yeniden oluşturmak yeni kimlik verir (verilen kimlik yok sayılır)
	if err := st.DeleteUser("ali"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.UserByID(ali.ID); ok {
		t.Fatal("silinen kullanıcının kimliği hâlâ bulunuyor")
	}
	if err := st.CreateUser(User{Username: "ali", ID: ali.ID}); err != nil {
		t.Fatal(err)
	}
	na, _ := st.User("ali")
	if na.ID == ali.ID || !userref.IsIDFormat(na.ID) {
		t.Fatal("yeniden oluşturulan kullanıcı eski kimliği aldı", na.ID)
	}
	// Upsert ile yeni kullanıcı da yeni kimlik alır
	if err := st.UpsertUser(User{Username: "zeki", ID: ali.ID}); err != nil {
		t.Fatal(err)
	}
	if z, _ := st.User("zeki"); z.ID == ali.ID || z.ID == na.ID || !userref.IsIDFormat(z.ID) {
		t.Fatal("Upsert kimliği", z.ID)
	}
}

func TestReservedUsernames(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"u_ali", "U_x", "u_0123456789abcdef0123"} {
		if err := st.CreateUser(User{Username: name}); !errors.Is(err, ErrReservedUsername) {
			t.Fatalf("%s: %v", name, err)
		}
		if err := st.UpsertUser(User{Username: name}); !errors.Is(err, ErrReservedUsername) {
			t.Fatalf("upsert %s: %v", name, err)
		}
	}
	if err := st.CreateUser(User{Username: "uali"}); err != nil {
		t.Fatal(err)
	}
}
