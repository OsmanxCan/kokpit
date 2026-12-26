package dbconn

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreCRUDAndEncryption(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	changed := []string{}
	s.OnChange = func(id string) { changed = append(changed, id) }
	c, err := s.Create(Input{Name: "yerel", Engine: "mysql", Host: "127.0.0.1", User: "u", Password: "çok-gizli-şifre", Database: "db"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 3306 || c.TLS != TLSPrefer || !c.PasswordSet || len(c.ID) != 16 {
		t.Fatalf("varsayılanlar: %+v", c)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "db", "connections.json"))
	if strings.Contains(string(raw), "çok-gizli-şifre") || strings.Contains(string(raw), `"password"`) {
		t.Fatal("şifre diskte düz metin")
	}
	st, _ := os.Stat(filepath.Join(dir, "db", "connections.json"))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("izin: %v", st.Mode())
	}

	// yeniden açınca şifre çözülebilmeli
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s2.Params(c.ID)
	if err != nil || p.Password != "çok-gizli-şifre" {
		t.Fatalf("şifre çözülemedi: %v %q", err, p.Password)
	}

	// boş şifre = mevcut şifre korunur
	if _, err := s.Update(c.ID, Input{Name: "yeni ad", Engine: "mysql", Host: "127.0.0.1", User: "u2"}); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Params(c.ID)
	if p.Password != "çok-gizli-şifre" || p.Name != "yeni ad" || p.User != "u2" || p.CreatedAt != c.CreatedAt {
		t.Fatalf("güncelleme: %+v", p)
	}
	// sunucu değişip şifre verilmezse kayıtlı şifre yeni adrese gitmez
	if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "evil.example", User: "u"}); err != ErrPasswordNeeded {
		t.Fatalf("ErrPasswordNeeded bekleniyordu: %v", err)
	}
	if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "127.0.0.1", Port: 3307, User: "u"}); err != ErrPasswordNeeded {
		t.Fatalf("port değişimi: %v", err)
	}
	// TLS zayıflatılırsa şifre yeniden istenir; güçlendirmek kayıtlı şifreyi korur
	if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "127.0.0.1", User: "u", TLS: TLSOff}); err != ErrPasswordNeededTLS {
		t.Fatalf("prefer → off: %v", err)
	}
	if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "127.0.0.1", User: "u", TLS: TLSVerify}); err != nil {
		t.Fatalf("prefer → verify: %v", err)
	}
	for _, weaker := range []string{TLSRequire, TLSPrefer, TLSOff} {
		if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "127.0.0.1", User: "u", TLS: weaker}); err != ErrPasswordNeededTLS {
			t.Fatalf("verify → %s: %v", weaker, err)
		}
	}
	if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "127.0.0.1", User: "u", TLS: TLSVerify}); err != nil {
		t.Fatalf("same TLS: %v", err)
	}
	if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "127.0.0.1", User: "u", TLS: TLSOff, Password: "yeni"}); err != nil {
		t.Fatalf("downgrade with new password: %v", err)
	}
	if p, _ = s.Params(c.ID); p.TLS != TLSOff || p.Password != "yeni" {
		t.Fatalf("downgrade: %+v", p)
	}
	if _, err := s.Update(c.ID, Input{Name: "x", Engine: "mysql", Host: "other.example", User: "u", Password: "yeni"}); err != nil {
		t.Fatal(err)
	}
	if len(changed) != 5 {
		t.Fatalf("OnChange: %v", changed)
	}
	if list := s.List(); len(list) != 1 || list[0].Host != "other.example" {
		t.Fatalf("liste: %+v", list)
	}
	if _, err := s.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(c.ID); err != ErrNotFound {
		t.Fatal("silinmedi")
	}
	if _, err := s.Delete(c.ID); err != ErrNotFound {
		t.Fatal("iki kez silme")
	}
}

func TestNormalize(t *testing.T) {
	bad := []Input{
		{Engine: "oracle", Host: "h", User: "u"},
		{Engine: "mysql", Host: "", User: "u"},
		{Engine: "mysql", Host: "a b", User: "u"},
		{Engine: "mysql", Host: "-h", User: "u"},
		{Engine: "mysql", Host: "h/x", User: "u"},
		{Engine: "mysql", Host: "h", User: ""},
		{Engine: "mysql", Host: "h", User: "u", Port: 70000},
		{Engine: "mysql", Host: "h", User: "u", TLS: "maybe"},
		{Engine: "mysql", Host: "h", User: "u\x01b"},
	}
	for _, in := range bad {
		if _, err := Normalize(in); err == nil {
			t.Errorf("hata bekleniyordu: %+v", in)
		}
	}
	p, err := Normalize(Input{Engine: "Postgres", Host: " db.example.com ", User: "u"})
	if err != nil || p.Port != 5432 || p.Engine != Postgres || p.Name != "db.example.com" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestDriverConfigs(t *testing.T) {
	p := Params{Conn: Conn{Engine: MySQL, Host: "db.example.com", Port: 3306, User: "u", TLS: TLSVerify}, Password: "p'w\\"}
	c := MySQLConfig(p, "x")
	if c.TLS == nil || c.TLS.ServerName != "db.example.com" || c.TLS.InsecureSkipVerify || c.MultiStatements || c.Timeout != ConnectTimeout {
		t.Fatalf("mysql verify: %+v", c)
	}
	p.TLS = TLSRequire
	if c := MySQLConfig(p, ""); c.TLS == nil || !c.TLS.InsecureSkipVerify {
		t.Fatal("mysql require")
	}
	p.TLS = TLSPrefer
	if c := MySQLConfig(p, ""); c.TLSConfig != "preferred" {
		t.Fatal("mysql prefer")
	}
	p.TLS = TLSOff
	if c := MySQLConfig(p, ""); c.TLS != nil || c.TLSConfig != "" {
		t.Fatal("mysql off")
	}

	p.Engine, p.TLS = Postgres, TLSVerify
	pc, err := PGConfig(p, "")
	if err != nil {
		t.Fatal(err)
	}
	if pc.Password != "p'w\\" || pc.Database != "postgres" || pc.TLSConfig == nil || pc.TLSConfig.InsecureSkipVerify {
		t.Fatalf("pg verify: %+v", pc)
	}
	p.TLS = TLSOff
	if pc, _ := PGConfig(p, "başka db"); pc.TLSConfig != nil || pc.Database != "başka db" {
		t.Fatal("pg off")
	}
}

func TestPoolsDrop(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ps := NewPools(s)
	defer ps.Close()
	c, _ := s.Create(Input{Engine: "postgres", Host: "127.0.0.1", User: "u"})
	if _, _, err := ps.Get(c.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ps.Get(c.ID, "other"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ps.Get(c.ID, ""); err != nil || ps.Len() != 2 {
		t.Fatalf("havuz sayısı %d", ps.Len())
	}
	s.Update(c.ID, Input{Engine: "postgres", Host: "127.0.0.1", User: "u2"})
	if ps.Len() != 0 {
		t.Fatal("düzenlemede havuzlar kapanmadı")
	}
	ps.Get(c.ID, "")
	ps.evictIdle(0)
	if ps.Len() != 0 {
		t.Fatal("boşta havuz atılmadı")
	}
	if _, _, err := ps.Get("yok", ""); err != ErrNotFound {
		t.Fatal("bilinmeyen id")
	}
}
