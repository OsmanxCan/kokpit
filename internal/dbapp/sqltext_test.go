package dbapp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func texts(st []Stmt) []string {
	var out []string
	for _, s := range st {
		out = append(out, s.Text)
	}
	return out
}

func TestSplitMySQL(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"SELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"SELECT 'a;b'; SELECT \"c;d\"", []string{"SELECT 'a;b'", "SELECT \"c;d\""}},
		{"SELECT 'it\\'s;'; SELECT 2", []string{"SELECT 'it\\'s;'", "SELECT 2"}},
		{"SELECT 'x'';y'; SELECT 2", []string{"SELECT 'x'';y'", "SELECT 2"}},
		{"SELECT `a;b` FROM t; SELECT 2", []string{"SELECT `a;b` FROM t", "SELECT 2"}},
		{"SELECT 1 -- yorum; değil\n; SELECT 2", []string{"SELECT 1 -- yorum; değil", "SELECT 2"}},
		{"SELECT 1 # yorum;\n; SELECT 2", []string{"SELECT 1 # yorum;", "SELECT 2"}},
		{"SELECT 1 /* a; b */; SELECT 2;", []string{"SELECT 1 /* a; b */", "SELECT 2"}},
		{"SELECT 5--1; SELECT 2", []string{"SELECT 5--1", "SELECT 2"}}, // MySQL'de -- sonrası boşluk yoksa yorum değil
		{"-- sadece yorum\n;  ;\n/* x */", nil},
		{"SELECT '$a$;'; SELECT 2", []string{"SELECT '$a$;'", "SELECT 2"}},
	}
	for _, c := range cases {
		got := texts(Split(c.in, false))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Split(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSplitPostgres(t *testing.T) {
	fn := "CREATE FUNCTION f() RETURNS int AS $$ BEGIN RETURN 1; END; $$ LANGUAGE plpgsql"
	fn2 := "DO $body$ BEGIN PERFORM 1; RAISE NOTICE 'x;y'; END $body$"
	cases := []struct {
		in   string
		want []string
	}{
		{fn + "; SELECT 2", []string{fn, "SELECT 2"}},
		{fn2 + ";SELECT 3;", []string{fn2, "SELECT 3"}},
		{`SELECT "a;b" FROM t; SELECT 2`, []string{`SELECT "a;b" FROM t`, "SELECT 2"}},
		{`SELECT 'a\'; SELECT 2`, []string{`SELECT 'a\'`, "SELECT 2"}}, // standart dizgede \ kaçış değil
		{`SELECT E'a\';b'; SELECT 2`, []string{`SELECT E'a\';b'`, "SELECT 2"}},
		{"SELECT 1 /* dış /* iç; */ hâlâ; */; SELECT 2", []string{"SELECT 1 /* dış /* iç; */ hâlâ; */", "SELECT 2"}},
		{"SELECT 1 # 2; SELECT 3", []string{"SELECT 1 # 2", "SELECT 3"}}, // PG'de # operatör
		{"SELECT $1::int; SELECT a$b$ FROM t; SELECT 4", []string{"SELECT $1::int", "SELECT a$b$ FROM t", "SELECT 4"}},
		{"SELECT 1--x;\n;SELECT 2", []string{"SELECT 1--x;", "SELECT 2"}},
	}
	for _, c := range cases {
		got := texts(Split(c.in, true))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Split(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSplitStartOffset(t *testing.T) {
	s := "  SELECT 1;\n  SELECT çğ; SELECT 3"
	st := Split(s, false)
	for _, x := range st {
		if s[x.Start:x.Start+len(x.Text)] != x.Text {
			t.Fatalf("offset yanlış: %q @%d", x.Text, x.Start)
		}
	}
}

func TestSplitUnterminated(t *testing.T) {
	// kapanmamış tırnak/yorum panik yapmamalı
	for _, s := range []string{"SELECT 'abc", "SELECT \"abc", "SELECT `a", "SELECT /* x", "SELECT $$ x", "SELECT 'a\\"} {
		Split(s, false)
		Split(s, true)
	}
}

func dangersOf(s string, pg bool) []string {
	var out []string
	for _, st := range Split(s, pg) {
		out = append(out, Dangers(st)...)
	}
	return out
}

func TestDangers(t *testing.T) {
	danger := []string{
		"DROP TABLE x", "drop database y", "TRUNCATE t", "  alter table t add c int",
		"UPDATE t SET a = 1", "delete from t", "DELETE FROM t LIMIT 5",
		"GRANT ALL ON *.* TO x", "REVOKE SELECT ON t FROM x", "CREATE USER x IDENTIFIED BY 'p'",
		"/* gizli */ DROP TABLE x", "-- yorum\nDELETE FROM t",
		"UPDATE t SET a = 'WHERE'", "UPDATE `where` SET a = 1", "DELETE FROM t USING (SELECT 1 WHERE true) s",
		"WITH x AS (SELECT id FROM t WHERE a=1) DELETE FROM t",
		"/*!40101 DROP TABLE x */", "RENAME TABLE a TO b", "CREATE ROLE r",
	}
	for _, s := range danger {
		if len(dangersOf(s, false)) == 0 {
			t.Errorf("tehlikeli sayılmadı: %q", s)
		}
	}
	safe := []string{
		"SELECT * FROM t", "UPDATE t SET a = 1 WHERE id = 2", "delete from t where id in (select 1)",
		"INSERT INTO t VALUES (1)", "CREATE TABLE drop_me (a int)", "SELECT 'DROP TABLE x'",
		"-- DROP TABLE x\nSELECT 1", "WITH x AS (DELETE FROM t WHERE id=1 RETURNING *) SELECT * FROM x",
		"WITH x AS (SELECT 1) UPDATE t SET a=1 WHERE id IN (SELECT * FROM x)",
		"SELECT `drop` FROM t", "CREATE INDEX i ON t(a)",
	}
	for _, s := range safe {
		if d := dangersOf(s, false); len(d) != 0 {
			t.Errorf("güvenli ifade tehlikeli sayıldı: %q → %v", s, d)
		}
	}
	if len(dangersOf(`UPDATE t SET "where" = 1`, true)) == 0 {
		t.Error("PG tırnaklı tanımlayıcı WHERE sayıldı")
	}
}

func TestPureReadAndReadOnly(t *testing.T) {
	pure := []string{"SELECT 1", "show tables", "EXPLAIN SELECT 1", "DESCRIBE t", "desc t",
		"WITH a AS (SELECT 1) SELECT * FROM a", "/* x */ SELECT 1"}
	for _, s := range pure {
		if !IsPureRead(Split(s, false)[0]) {
			t.Errorf("saf okuma sayılmadı: %q", s)
		}
	}
	notPure := []string{"INSERT INTO t VALUES (1)", "SET @a = 1", "SELECT * INTO new_t FROM t",
		"SELECT * FROM t INTO OUTFILE '/tmp/x'", "WITH a AS (SELECT 1) DELETE FROM t", "EXPLAIN ANALYZE DELETE FROM t",
		"CALL p()", "USE db", "/*!40101 DROP TABLE x */"}
	for _, s := range notPure {
		if IsPureRead(Split(s, false)[0]) {
			t.Errorf("saf okuma sayıldı: %q", s)
		}
	}
	roOK := []string{"SELECT 1", "SHOW TABLES", "EXPLAIN SELECT 1", "USE db", "WITH a AS (SELECT 1) SELECT 1", "TABLE t", "VALUES (1)"}
	for _, s := range roOK {
		if !ReadOnlyAllowed(Split(s, false)[0], false) {
			t.Errorf("salt okumada reddedildi: %q", s)
		}
	}
	roBad := []string{"INSERT INTO t VALUES (1)", "SET SESSION TRANSACTION READ WRITE", "COMMIT", "CREATE TABLE x (a int)",
		"SELECT * FROM t INTO OUTFILE '/tmp/x'", "DO SLEEP(1)", "WITH a AS (SELECT 1) DELETE FROM t", "CALL p()",
		"/*!40101 DROP TABLE x */", "LOCK TABLES t WRITE", "BEGIN", "START TRANSACTION READ WRITE"}
	for _, s := range roBad {
		if ReadOnlyAllowed(Split(s, false)[0], false) {
			t.Errorf("salt okumada izin verildi: %q", s)
		}
	}
	if ReadOnlyAllowed(Split("USE db", true)[0], true) {
		t.Error("PG'de USE izinli olmamalı")
	}
}

func TestReturnsRows(t *testing.T) {
	for _, s := range []string{"SELECT 1", "SHOW TABLES", "WITH a AS (SELECT 1) SELECT * FROM a", "INSERT INTO t VALUES (1) RETURNING id", "CALL p()"} {
		if !ReturnsRows(Split(s, false)[0]) {
			t.Errorf("satır döndürür sayılmadı: %q", s)
		}
	}
	for _, s := range []string{"INSERT INTO t VALUES (1)", "UPDATE t SET a=1 WHERE b=2", "CREATE TABLE x (a int)", "SET @a=1"} {
		if ReturnsRows(Split(s, false)[0]) {
			t.Errorf("satır döndürür sayıldı: %q", s)
		}
	}
}

func TestRedact(t *testing.T) {
	cases := map[string]string{
		"CREATE USER 'a'@'%' IDENTIFIED BY 'gizli123'":                 "gizli123",
		"ALTER USER a IDENTIFIED WITH mysql_native_password BY 'p@ss'": "p@ss",
		"SET PASSWORD FOR a = PASSWORD('eski')":                        "eski",
		"SET PASSWORD = 'yeni'":                                        "yeni",
		"CREATE ROLE x LOGIN PASSWORD 'pgsifre'":                       "pgsifre",
		"ALTER ROLE x WITH ENCRYPTED PASSWORD 'p''q'":                  "p''q",
		"GRANT ALL ON *.* TO a IDENTIFIED BY \"dq\"":                   "dq",
	}
	for in, secret := range cases {
		out := Redact(in)
		if strings.Contains(out, secret) || !strings.Contains(out, "***") {
			t.Errorf("Redact(%q) = %q", in, out)
		}
	}
	if Redact("SELECT password FROM users") != "SELECT password FROM users" {
		t.Error("sütun adı değişmemeli")
	}
}

func TestQuoteIdent(t *testing.T) {
	if got := QuoteIdent("a`b", false); got != "`a``b`" {
		t.Errorf("mysql: %s", got)
	}
	if got := QuoteIdent(`a"b`, true); got != `"a""b"` {
		t.Errorf("pg: %s", got)
	}
	if validIdent("") || validIdent("a\x00b") || validIdent("a\nb") || !validIdent("tablo_ğ") {
		t.Error("validIdent")
	}
}

func TestEscapeLike(t *testing.T) {
	if got := EscapeLike("50%_a!b"); got != "50!%!_a!!b" {
		t.Errorf("EscapeLike = %q", got)
	}
}

func TestEncode(t *testing.T) {
	bin := make([]byte, 100)
	bin[0] = 0xff
	cases := []struct {
		v    any
		ty   string
		want any
	}{
		{nil, "", nil},
		{[]byte("merhaba"), "varchar", "merhaba"},
		{int64(-5), "int", "-5"},
		{float64(1.5), "float8", "1.5"},
		{true, "bool", "true"},
		{"x", "text", "x"},
	}
	for _, c := range cases {
		if got := Encode(c.v, c.ty, false); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Encode(%v) = %#v, want %#v", c.v, got, c.want)
		}
	}
	b, ok := Encode(bin, "blob", false).(Bin)
	if !ok || b.Size != 100 || len(b.B64) != 88 { // 64 bayt → 88 base64 karakter
		t.Errorf("bin önizleme: %#v", b)
	}
	if full := Encode(bin, "blob", true).(Bin); len(full.B64) != 136 {
		t.Errorf("bin tam: %d", len(full.B64))
	}
	j, _ := json.Marshal(b)
	if !strings.Contains(string(j), `"$bin"`) || !strings.Contains(string(j), `"size":100`) {
		t.Errorf("json: %s", j)
	}
}

func TestArgString(t *testing.T) {
	cases := []struct {
		raw  string
		pg   bool
		want any
	}{
		{`null`, false, nil},
		{``, false, nil},
		{`"abc"`, false, "abc"},
		{`12.50`, false, "12.50"},
		{`12345678901234567890`, true, "12345678901234567890"},
		{`true`, false, "1"},
		{`true`, true, "true"},
		{`{"a":1}`, true, `{"a":1}`},
	}
	for _, c := range cases {
		got, err := argString(json.RawMessage(c.raw), c.pg)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("argString(%s) = %#v, %v", c.raw, got, err)
		}
	}
	if _, err := argString(json.RawMessage(`{"$bin":"AA==","size":1}`), false); err == nil {
		t.Error("$bin kabul edilmemeli")
	}
}

func TestBuildWhere(t *testing.T) {
	cols := map[string]string{"id": "integer", "ad": "text", "x`y": "int"}
	my := &target{pg: false}
	p := &params{pg: false}
	w, err := buildWhere(my, cols, []Filter{
		{Column: "id", Op: ">=", Value: json.RawMessage(`5`)},
		{Column: "ad", Op: "like", Value: json.RawMessage(`"50%"`)},
		{Column: "x`y", Op: "null"},
		{Column: "ad", Op: "!=", Value: json.RawMessage(`"a' OR 1=1 --"`)},
	}, p)
	if err != nil {
		t.Fatal(err)
	}
	want := " WHERE `id` >= ? AND `ad` LIKE ? ESCAPE '!' AND `x``y` IS NULL AND `ad` <> ?"
	if w != want {
		t.Errorf("mysql where:\n%s\n%s", w, want)
	}
	if !reflect.DeepEqual(p.args, []any{"5", "%50!%%", "a' OR 1=1 --"}) {
		t.Errorf("args: %#v", p.args)
	}

	pg := &target{pg: true}
	p = &params{pg: true}
	w, err = buildWhere(pg, cols, []Filter{{Column: "id", Op: "=", Value: json.RawMessage(`"7"`)}, {Column: "ad", Op: "like", Value: json.RawMessage(`"a_"`)}}, p)
	if err != nil {
		t.Fatal(err)
	}
	if w != ` WHERE "id" = CAST($1::text AS integer) AND "ad"::text ILIKE $2::text ESCAPE '!'` {
		t.Errorf("pg where: %s", w)
	}
	bad := [][]Filter{
		{{Column: "yok", Op: "=", Value: json.RawMessage(`1`)}},
		{{Column: "id", Op: "; DROP", Value: json.RawMessage(`1`)}},
		{{Column: "id", Op: "="}},
	}
	for _, f := range bad {
		if _, err := buildWhere(my, cols, f, &params{}); err == nil {
			t.Errorf("hata bekleniyordu: %+v", f)
		}
	}
}

func TestSafeFilename(t *testing.T) {
	if got := SafeFilename(`../a b"c;.csv`); got != "a_b_c_.csv" {
		t.Errorf("SafeFilename = %q", got)
	}
	if SafeFilename("...") != "veri" {
		t.Error("boş ad")
	}
}

func TestGrantCanWrite(t *testing.T) {
	yes := []string{"GRANT ALL PRIVILEGES ON *.* TO `a`@`%`", "GRANT SELECT, INSERT ON `db`.* TO 'a'@'%'", "GRANT UPDATE (c1, c2) ON db.t TO a"}
	no := []string{"GRANT USAGE ON *.* TO `a`@`%` IDENTIFIED BY PASSWORD '*AB'", "GRANT SELECT ON `db_update`.* TO a", "GRANT `role_insert` TO a", "GRANT PROXY ON ''@'' TO 'root'"}
	for _, g := range yes {
		if !grantCanWrite(g) {
			t.Errorf("yazma sayılmadı: %s", g)
		}
	}
	for _, g := range no {
		if grantCanWrite(g) {
			t.Errorf("yazma sayıldı: %s", g)
		}
	}
	if out := grantPwRe.ReplaceAllString("GRANT USAGE ON *.* TO `a`@`%` IDENTIFIED BY PASSWORD '*ABCDEF'", "${1}'***'"); strings.Contains(out, "ABCDEF") {
		t.Errorf("özet gizlenmedi: %s", out)
	}
}

func TestOptQuote(t *testing.T) {
	if got := optQuote("a\"b\\c\nd"); got != `"a\"b\\c\nd"` {
		t.Errorf("optQuote = %s", got)
	}
}

func TestReadOnlySideEffects(t *testing.T) {
	cases := []struct {
		sql string
		pg  bool
		ok  bool
	}{
		{"SELECT pg_terminate_backend(123)", true, false},
		{`SELECT "pg_terminate_backend"(123)`, true, false},
		{"SELECT PG_READ_FILE('/etc/passwd')", true, false},
		{"SELECT set_config('x', 'y', false)", true, false},
		{"SELECT * FROM pg_stat_activity", true, true},
		{"SELECT nextvalue FROM t", true, true},
		{"SELECT SLEEP(100)", false, false},
		{"SELECT `sleep` (1)", false, false},
		{"SELECT LOAD_FILE('/etc/passwd')", false, false},
		{"SELECT get_lock('a', 10)", false, false},
		{"SELECT sleeping FROM t", false, true},
		{"SELECT 1", false, true},
	}
	for _, c := range cases {
		st := Split(c.sql, c.pg)[0]
		if got := ReadOnlyAllowed(st, c.pg); got != c.ok {
			t.Errorf("%q (pg=%v): %v, beklenen %v", c.sql, c.pg, got, c.ok)
		}
	}
}

func TestSplitDelimiter(t *testing.T) {
	src := "SELECT 1;\nDELIMITER $$\nCREATE PROCEDURE p() BEGIN SELECT 1; SELECT 'a;b'; END$$\nCREATE TRIGGER x BEFORE INSERT ON t FOR EACH ROW BEGIN SET NEW.a = 1; END $$\ndelimiter ;\nSELECT 2; SELECT 3"
	got := Split(src, false)
	var texts []string
	for _, s := range got {
		texts = append(texts, s.Text)
		if src[s.Start:s.Start+len(s.Text)] != s.Text {
			t.Errorf("konum yanlış: %q", s.Text)
		}
	}
	if len(got) != 5 || !strings.HasPrefix(texts[1], "CREATE PROCEDURE") || !strings.HasSuffix(texts[1], "END") || texts[4] != "SELECT 3" {
		t.Fatalf("bölme yanlış: %q", texts)
	}
	if len(Split("SELECT 'DELIMITER $$'; SELECT 2", false)) != 2 {
		t.Fatal("metin içindeki DELIMITER ayırıcı sayılmamalı")
	}
}
