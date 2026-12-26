package workspace

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/config"
	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/settings"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMigrationsValid(t *testing.T) {
	if err := validate(migrations); err != nil {
		t.Fatal(err)
	}
	if Latest() != 6 {
		t.Fatalf("Latest=%d (1.0: 6 beklenir)", Latest())
	}
	if Latest() != len(migrations) || Latest() < 1 {
		t.Fatalf("Latest=%d len=%d", Latest(), len(migrations))
	}
	nameRe := regexp.MustCompile(`(?i)\b(?:CREATE TABLE IF NOT EXISTS|CREATE INDEX IF NOT EXISTS|INDEX|ON|REFERENCES|CONSTRAINT)\s+([a-z_0-9]+)`)
	for _, m := range migrations {
		for _, s := range append(append([]string{}, m.MySQL...), m.Postgres...) {
			for _, g := range nameRe.FindAllStringSubmatch(s, -1) {
				if u := strings.ToUpper(g[1]); u == "DELETE" || u == "UPDATE" {
					continue // ON DELETE / ON UPDATE
				}
				if !strings.HasPrefix(g[1], "kokpit_") {
					t.Errorf("migration %d: %q kokpit_ önekli değil", m.Version, g[1])
				}
			}
		}
		for _, s := range m.MySQL {
			if strings.Contains(s, "CREATE TABLE") && !strings.Contains(s, "utf8mb4") {
				t.Errorf("migration %d: MySQL tablosu utf8mb4 değil", m.Version)
			}
			if strings.Contains(s, "CREATE TABLE") && !strings.Contains(s, "IF NOT EXISTS") {
				t.Errorf("migration %d: MySQL ifadesi tekrar çalıştırılabilir olmalı", m.Version)
			}
		}
	}
}

func mk(vs ...int) []Migration {
	var out []Migration
	for _, v := range vs {
		out = append(out, Migration{Version: v, Name: "m", MySQL: []string{"x"}, Postgres: []string{"y"}})
	}
	return out
}

func TestValidateOrdering(t *testing.T) {
	if err := validate(mk(1, 2, 3)); err != nil {
		t.Fatal(err)
	}
	if err := validate(nil); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]Migration{mk(2), mk(1, 3), mk(1, 1), mk(2, 1), mk(0, 1)} {
		if validate(bad) == nil {
			t.Errorf("geçersiz liste kabul edildi: %+v", bad)
		}
	}
	noPG := mk(1)
	noPG[0].Postgres = nil
	if validate(noPG) == nil {
		t.Error("PostgreSQL ifadesi olmayan migration kabul edildi")
	}
	noName := mk(1)
	noName[0].Name = ""
	if validate(noName) == nil {
		t.Error("adsız migration kabul edildi")
	}
}

func TestPending(t *testing.T) {
	list := mk(1, 2, 3)
	ver := func(ms []Migration) []int {
		out := []int{}
		for _, m := range ms {
			out = append(out, m.Version)
		}
		return out
	}
	cases := map[int]string{0: "[1 2 3]", 1: "[2 3]", 2: "[3]", 3: "[]", 7: "[]"}
	for cur, want := range cases {
		if got := fmt.Sprint(ver(pending(list, cur))); got != want {
			t.Errorf("pending(%d) = %s, beklenen %s", cur, got, want)
		}
	}
	if latestOf(list) != 3 || latestOf(nil) != 0 {
		t.Error("latestOf")
	}
}

func TestRebind(t *testing.T) {
	q := "UPDATE t SET a = ? WHERE b = ? AND c IN (?, ?)"
	if rebind(q, false) != q {
		t.Fatal("mysql değişmemeli")
	}
	if got := rebind(q, true); got != "UPDATE t SET a = $1 WHERE b = $2 AND c IN ($3, $4)" {
		t.Fatal(got)
	}
	if got := rebind(strings.Repeat("?,", 11), true); !strings.HasSuffix(got, "$10,$11,") {
		t.Fatal(got)
	}
}

func TestValidLink(t *testing.T) {
	for _, ok := range []string{"", "/", "/apps/notes/12", "/a?b=c#d"} {
		if !validLink(ok) {
			t.Errorf("%q reddedildi", ok)
		}
	}
	for _, bad := range []string{"//evil.com", "https://evil.com", "javascript:alert(1)", "/a b", "/\\evil", "/a\nb", "notes", "/" + strings.Repeat("a", 300)} {
		if validLink(bad) {
			t.Errorf("%q kabul edildi", bad)
		}
	}
}

func TestCleanText(t *testing.T) {
	if got := cleanText("  a\x00b\x1b[31m  ", 10, false); got != "ab[31m" {
		t.Fatalf("%q", got)
	}
	if got := cleanText("satır\nikinci\tx", 50, true); got != "satır\nikinci\tx" {
		t.Fatalf("%q", got)
	}
	if got := cleanText("satır\nikinci", 50, false); got != "satırikinci" {
		t.Fatalf("%q", got)
	}
	if got := cleanText("ğğğğğ", 3, false); got != "ğğğ" {
		t.Fatalf("rune sınırı: %q", got)
	}
	if got := cleanText("a\xffb", 10, false); got != "a\uFFFDb" {
		t.Fatalf("utf8: %q", got)
	}
}

// newTestManager veritabanısız bir yönetici (ayarlar ve bağlantı mağazası geçici klasörde).
func newTestManager(t *testing.T) (*Manager, *dbconn.Store, *settings.Store) {
	t.Helper()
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
	m := New(st, pools, set)
	m.SetUserDirectory(func() map[string]string { return map[string]string{"ali": testAliID} })
	return m, st, set
}

// testAliID test dizinindeki "ali" kullanıcısının kimliği.
const testAliID = "u_a11a11a11a11a11a11a1"

func TestNotConfigured(t *testing.T) {
	m, _, _ := newTestManager(t)
	ctx := context.Background()
	if en, ready := m.Info(); en || ready {
		t.Fatal("Info")
	}
	st := m.Status(ctx)
	if st.Ready || st.Latest != Latest() || st.Error == "" {
		t.Fatalf("%+v", st)
	}
	l := m.List(ctx, "ali", 10)
	if l.Ready || l.Items == nil || len(l.Items) != 0 {
		t.Fatalf("%+v", l)
	}
	if err := m.Notify(ctx, "ali", "x", "başlık", "", ""); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	if _, err := m.MarkRead(ctx, "ali", nil, true); !errors.Is(err, ErrNotReady) {
		t.Fatal(err)
	}
	if _, err := m.Configure(true, ""); err == nil || StatusOf(err) != 400 {
		t.Fatal("bağlantısız açma kabul edildi", err)
	}
	if _, err := m.Configure(false, "yok"); StatusOf(err) != 404 {
		t.Fatal(err)
	}
	if _, err := m.Setup(ctx, "yok"); StatusOf(err) != 404 {
		t.Fatal(err)
	}
	if m.ConnInUse("") || m.ConnInUse("x") {
		t.Fatal("ConnInUse")
	}
}

// Ulaşılamayan veritabanı: hiçbir çağrı uzun süre beklememeli; bildirimler boş döner.
func TestUnreachableDegrades(t *testing.T) {
	m, st, _ := newTestManager(t)
	c, err := st.Create(dbconn.Input{Engine: "mariadb", Host: "127.0.0.1", Port: 1, User: "x", Password: "y", Database: "d", TLS: "off"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	if !m.ConnInUse(c.ID) {
		t.Fatal("ConnInUse")
	}
	start := time.Now()
	en, _ := m.Info()
	if !en || time.Since(start) > 50*time.Millisecond {
		t.Fatalf("Info yavaş veya yanlış: %v %v", en, time.Since(start))
	}
	ctx := context.Background()
	if l := m.List(ctx, "ali", 0); l.Ready || len(l.Items) != 0 {
		t.Fatalf("%+v", l)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("List çok bekledi: %v", time.Since(start))
	}
	s := m.Status(ctx)
	if s.Ready || !strings.Contains(s.Error, "ulaşılamadı") {
		t.Fatalf("%+v", s)
	}
	if _, ready := m.Info(); ready {
		t.Fatal("hazır görünüyor")
	}
	if _, err := m.Setup(ctx, c.ID); err == nil || StatusOf(err) != 400 {
		t.Fatal(err)
	}
}

func TestNotifyValidation(t *testing.T) {
	m, _, _ := newTestManager(t)
	ctx := context.Background()
	if err := m.Notify(ctx, "", "k", "t", "", ""); StatusOf(err) != 400 {
		t.Fatal(err)
	}
	if err := m.Notify(ctx, "ali", "k", "  \x00 ", "", ""); StatusOf(err) != 400 {
		t.Fatal(err)
	}
	if err := m.Notify(ctx, "ali", "k", "t", "", "https://evil.com"); StatusOf(err) != 400 {
		t.Fatal(err)
	}
	if _, err := m.MarkRead(ctx, "ali", []int64{0, -1}, false); StatusOf(err) != 400 {
		t.Fatal(err)
	}
}

// Run sadece bağlantı hatalarında veritabanını "düşmüş" sayar.
func TestIsConnErr(t *testing.T) {
	notConn := []error{
		userErr(404, "yok"), fmt.Errorf("sarılı: %w", &Error{Code: 409, Msg: "x"}), sql.ErrNoRows, context.Canceled,
		context.DeadlineExceeded, &mysql.MySQLError{Number: 1062, Message: "Duplicate"}, &pgconn.PgError{Code: "23505"},
	}
	for _, err := range notConn {
		if isConnErr(err) {
			t.Errorf("%v bağlantı hatası sayıldı", err)
		}
	}
	for _, err := range []error{errors.New("dial tcp 127.0.0.1:1: connection refused"), driver.ErrBadConn} {
		if !isConnErr(err) {
			t.Errorf("%v bağlantı hatası sayılmadı", err)
		}
	}
}
