// Package testdb entegrasyon testlerine paket başına ayrı veritabanı verir.
//
// KOKPIT_TEST_MYSQL / KOKPIT_TEST_PG ortam değişkenlerindeki adresin veritabanı adına
// test paketinin adı eklenir (testdb → testdb_workspace). Böylece "go test ./..." paketleri
// paralel çalıştırdığında testler birbirinin tablolarını silmez. Veritabanı yoksa
// oluşturulur; kullanıcının buna yetkisi yoksa ortak veritabanına düşer (o zaman
// "go test -p 1" gerekir). Sadece testlerden içe aktarılır, panele derlenmez.
package testdb

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
)

var (
	created sync.Map // ad → hata (nil = hazır)
	nonWord = regexp.MustCompile(`[^a-z0-9_]+`)
)

// DSN ortam değişkenindeki adresi bu test paketine özel veritabanıyla döner ("" = ayarlı değil).
func DSN(t testing.TB, env string) string {
	t.Helper()
	raw := os.Getenv(env)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("%s: %v", env, err)
	}
	base := strings.TrimPrefix(u.Path, "/")
	if base == "" {
		base = "kokpit_test"
	}
	pkg := nonWord.ReplaceAllString(strings.ToLower(strings.TrimSuffix(filepath.Base(os.Args[0]), ".test")), "_")
	name := base + "_" + pkg
	if len(name) > 60 {
		name = name[:60]
	}
	v, _ := created.LoadOrStore(u.Scheme+"|"+name, sync.OnceValue(func() error { return create(u, name) }))
	if err := v.(func() error)(); err != nil {
		t.Logf("%s için ayrı test veritabanı açılamadı (%v); ortak veritabanı kullanılıyor, paketleri -p 1 ile çalıştır", env, err)
		return raw
	}
	u.Path = "/" + name
	return u.String()
}

func create(u *url.URL, name string) error {
	pw, _ := u.User.Password()
	switch u.Scheme {
	case "mysql", "mariadb":
		cfg := mysql.NewConfig()
		cfg.User, cfg.Passwd, cfg.Net, cfg.Addr = u.User.Username(), pw, "tcp", u.Host
		db, err := sql.Open("mysql", cfg.FormatDSN())
		if err != nil {
			return err
		}
		defer db.Close()
		_, err = db.Exec("CREATE DATABASE IF NOT EXISTS `" + name + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci")
		return err
	case "postgres", "postgresql":
		db, err := sql.Open("pgx", u.String())
		if err != nil {
			return err
		}
		defer db.Close()
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM pg_database WHERE datname = $1", name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(`CREATE DATABASE "` + name + `"`); err != nil && !strings.Contains(err.Error(), "already exists") {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("bilinmeyen şema: %s", u.Scheme)
}
