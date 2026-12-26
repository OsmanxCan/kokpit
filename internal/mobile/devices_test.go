package mobile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/yanki"
)

func key(t *testing.T) yanki.Public {
	id, err := yanki.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id.Public
}

func TestRegistry(t *testing.T) {
	dir := t.TempDir()
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	r.Now = func() time.Time { return now }
	phone := key(t)
	tok, d, err := r.Enroll("u_a", "Tecno", "1.1.1.1", phone)
	if err != nil || len(tok) != 64 {
		t.Fatal(err)
	}
	for _, f := range []string{"cihazlar.json", "yanki-kimlik"} {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatal(f, err)
		}
	}
	// yeniden açılınca kayıt ve sunucu kimliği aynı
	r2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	r2.Now = r.Now
	if x, ok := r2.Find(tok); !ok || x.ID != d.ID || r2.Server.Public != r.Server.Public {
		t.Fatal("kayıt okunamadı")
	}
	if _, ok := r.Find("yanlış"); ok {
		t.Fatal("yanlış anahtar")
	}
	// aynı telefon başka hesapla kaydedilince eskisi düşer
	tok2, _, err := r.Enroll("u_b", "Tecno", "", phone)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Find(tok); ok {
		t.Fatal("eski kayıt duruyor")
	}
	now = now.Add(Idle - time.Hour)
	r.Touch(r.List("u_b")[0].ID, "2.2.2.2", true)
	now = now.Add(Idle - time.Hour)
	if x, ok := r.Find(tok2); !ok || x.IP != "2.2.2.2" || x.LastSync == 0 {
		t.Fatal("dokunulan kayıt düştü")
	}
	now = now.Add(2 * time.Hour)
	if _, ok := r.Find(tok2); ok {
		t.Fatal("eski kayıt geçerli")
	}
	for i := 0; i < MaxPerUser; i++ {
		if _, _, err := r.Enroll("u_c", "x", "", key(t)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := r.Enroll("u_c", "x", "", key(t)); !errors.Is(err, ErrTooMany) {
		t.Fatal(err)
	}
	if ok, _ := r.Remove("u_a", r.List("u_c")[0].ID); ok {
		t.Fatal("başkasının cihazı silindi")
	}
	if ok, err := r.ForgetUser("u_c"); !ok || err != nil || len(r.List("u_c")) != 0 {
		t.Fatal(err)
	}
}
