// Package dbapp Database uygulamasının iş mantığı: gezgin, satırlar, SQL editörü,
// dışa/içe aktarma ve döküm.
package dbapp

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Stmt bölünmüş tek SQL ifadesi.
type Stmt struct {
	Text  string // baştaki/sondaki boşluk kırpılmış metin (yorumlar dahil)
	Start int    // özgün metindeki bayt konumu (Text'in başı)
	Skel  string // yorumları atılmış, metin/tanımlayıcı içerikleri boşaltılmış iskelet
}

type tokKind int

const (
	tkCode tokKind = iota
	tkString
	tkIdent
	tkComment
	tkSemi
)

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b >= 0x80
}

// lex metni parçalara ayırır ve her parça için fn çağırır.
func lex(s string, pg bool, fn func(k tokKind, start, end int)) {
	n := len(s)
	i := 0
	codeStart := 0
	inExec := false // MySQL /*! ... */ çalıştırılabilir yorumu içindeyiz
	flush := func(end int) {
		if end > codeStart {
			fn(tkCode, codeStart, end)
		}
	}
	for i < n {
		c := s[i]
		switch {
		case c == '\'':
			flush(i)
			st := i
			backslash := !pg
			if pg && i > 0 && (s[i-1] == 'e' || s[i-1] == 'E') && (i < 2 || !isIdentByte(s[i-2])) {
				backslash = true
			}
			i++
			for i < n {
				if backslash && s[i] == '\\' {
					i += 2
					continue
				}
				if s[i] == '\'' {
					if i+1 < n && s[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			if i > n {
				i = n
			}
			fn(tkString, st, i)
			codeStart = i
		case c == '"' || (c == '`' && !pg):
			flush(i)
			st := i
			q := c
			kind := tkIdent
			backslash := false
			if c == '"' && !pg {
				kind, backslash = tkString, true
			}
			i++
			for i < n {
				if backslash && s[i] == '\\' {
					i += 2
					continue
				}
				if s[i] == q {
					if i+1 < n && s[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			if i > n {
				i = n
			}
			fn(kind, st, i)
			codeStart = i
		case c == '-' && i+1 < n && s[i+1] == '-' && (pg || i+2 >= n || s[i+2] == ' ' || s[i+2] == '\t' || s[i+2] == '\n' || s[i+2] == '\r' || s[i+2] < 0x20):
			flush(i)
			st := i
			for i < n && s[i] != '\n' {
				i++
			}
			fn(tkComment, st, i)
			codeStart = i
		case c == '#' && !pg:
			flush(i)
			st := i
			for i < n && s[i] != '\n' {
				i++
			}
			fn(tkComment, st, i)
			codeStart = i
		case c == '/' && i+1 < n && s[i+1] == '*':
			if !pg && !inExec && i+2 < n && (s[i+2] == '!' || (s[i+2] == 'M' && i+3 < n && s[i+3] == '!')) {
				// MySQL/MariaDB çalıştırılabilir yorumu: içi kod sayılır
				flush(i)
				st := i
				i += 3
				if s[i-1] == 'M' {
					i++
				}
				for i < n && s[i] >= '0' && s[i] <= '9' {
					i++
				}
				fn(tkComment, st, i)
				codeStart = i
				inExec = true
				continue
			}
			flush(i)
			st := i
			depth := 0
			i += 2
			depth = 1
			for i < n && depth > 0 {
				if pg && s[i] == '/' && i+1 < n && s[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if s[i] == '*' && i+1 < n && s[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			fn(tkComment, st, i)
			codeStart = i
		case c == '*' && inExec && i+1 < n && s[i+1] == '/':
			flush(i)
			fn(tkComment, i, i+2)
			i += 2
			codeStart = i
			inExec = false
		case c == '$' && pg && (i == 0 || !isIdentByte(s[i-1])):
			// dolar tırnağı: $etiket$ ... $etiket$
			j := i + 1
			for j < n && (s[j] == '_' || (s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z') || s[j] >= 0x80 || (j > i+1 && s[j] >= '0' && s[j] <= '9')) {
				j++
			}
			if j < n && s[j] == '$' {
				tag := s[i : j+1]
				flush(i)
				st := i
				end := strings.Index(s[j+1:], tag)
				if end < 0 {
					i = n
				} else {
					i = j + 1 + end + len(tag)
				}
				fn(tkString, st, i)
				codeStart = i
				continue
			}
			i++
		case c == ';':
			flush(i)
			fn(tkSemi, i, i+1)
			i++
			codeStart = i
		default:
			i++
		}
	}
	flush(n)
}

// Split SQL metnini ifadelere böler (tırnaklar, yorumlar, PG dolar tırnakları korunur).
// Sadece yorumdan oluşan ifadeler atlanır. MySQL'de istemcideki gibi "DELIMITER $$"
// satırıyla ayırıcı değiştirilebilir (prosedür, tetikleyici gövdeleri için).
func Split(s string, pg bool) []Stmt {
	if !pg && delimiterLine.MatchString(s) {
		return splitDelimited(s)
	}
	return splitPlain(s, pg)
}

var delimiterLine = regexp.MustCompile(`(?im)^[ \t]*DELIMITER[ \t]+(\S+)[ \t]*$`)

// splitDelimited DELIMITER satırlarına göre bölümleri ayırır: ";" bölümleri normal
// bölünür, özel ayırıcılı bölümlerde ifade ayırıcının geçtiği yerde biter.
func splitDelimited(s string) []Stmt {
	var out []Stmt
	delim := ";"
	pos := 0
	part := func(end int) {
		if end <= pos {
			return
		}
		seg := s[pos:end]
		if delim == ";" {
			for _, st := range splitPlain(seg, false) {
				st.Start += pos
				out = append(out, st)
			}
			return
		}
		for off := 0; off < len(seg); {
			i := strings.Index(seg[off:], delim)
			end := len(seg)
			if i >= 0 {
				end = off + i
			}
			raw := seg[off:end]
			if t := strings.TrimSpace(raw); t != "" {
				if sk := strings.TrimSpace(skeletonOf(t)); sk != "" {
					out = append(out, Stmt{Text: t, Start: pos + off + strings.Index(raw, t), Skel: sk})
				}
			}
			if i < 0 {
				break
			}
			off = end + len(delim)
		}
	}
	for _, m := range delimiterLine.FindAllStringSubmatchIndex(s, -1) {
		part(m[0])
		delim = s[m[2]:m[3]]
		pos = m[1]
	}
	part(len(s))
	return out
}

// skeletonOf bölünmeyecek bir ifadenin iskeleti (";" iskelette kalır).
func skeletonOf(t string) string {
	var b strings.Builder
	lex(t, false, func(k tokKind, a, c int) {
		switch k {
		case tkCode:
			b.WriteString(t[a:c])
		case tkSemi:
			b.WriteString(" ; ")
		case tkString:
			b.WriteString(" '' ")
		case tkIdent:
			b.WriteString(" _q_ ")
		case tkComment:
			b.WriteByte(' ')
		}
	})
	return b.String()
}

func splitPlain(s string, pg bool) []Stmt {
	var out []Stmt
	start := 0
	var skel strings.Builder
	emit := func(end int) {
		raw := s[start:end]
		trimmed := strings.TrimSpace(raw)
		sk := strings.TrimSpace(skel.String())
		skel.Reset()
		if sk == "" {
			return
		}
		off := start + strings.Index(raw, trimmed)
		out = append(out, Stmt{Text: trimmed, Start: off, Skel: sk})
	}
	lex(s, pg, func(k tokKind, a, b int) {
		switch k {
		case tkSemi:
			emit(a)
			start = b
		case tkCode:
			skel.WriteString(s[a:b])
		case tkString:
			skel.WriteString(" '' ")
		case tkIdent:
			skel.WriteString(" _q_ ")
		case tkComment:
			skel.WriteByte(' ')
		}
	})
	emit(len(s))
	return out
}

// words iskeletteki kelimeleri büyük harfle ve parantez derinliğiyle döner.
type word struct {
	w     string
	depth int
}

func skelWords(sk string) []word {
	var out []word
	depth := 0
	i := 0
	for i < len(sk) {
		c := sk[i]
		switch {
		case c == '(':
			depth++
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			i++
		case isIdentByte(c) && c != '$':
			j := i
			for j < len(sk) && isIdentByte(sk[j]) {
				j++
			}
			out = append(out, word{strings.ToUpper(sk[i:j]), depth})
			i = j
		default:
			i++
		}
	}
	return out
}

var dmlVerbs = map[string]bool{"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "REPLACE": true, "VALUES": true, "TABLE": true}

// Verb ifadenin ana fiili (WITH ... SELECT için SELECT; EXPLAIN ANALYZE x için x'in fiili).
func Verb(st Stmt) string {
	v, _ := verbAt(skelWords(st.Skel))
	return v
}

// verbAt ana fiil ve kelime listesindeki konumu.
func verbAt(ws []word) (string, int) {
	if len(ws) == 0 {
		return "", -1
	}
	first := ws[0].w
	if first == "WITH" {
		for i := 1; i < len(ws); i++ {
			if ws[i].depth == 0 && dmlVerbs[ws[i].w] {
				return ws[i].w, i
			}
		}
		return "WITH", 0
	}
	if first == "EXPLAIN" {
		analyze := false
		for i := 1; i < len(ws) && i < 6; i++ {
			if ws[i].w == "ANALYZE" || ws[i].w == "ANALYSE" {
				analyze = true
			}
		}
		if analyze {
			for i := 1; i < len(ws); i++ {
				if ws[i].depth == 0 && (dmlVerbs[ws[i].w] || ws[i].w == "WITH") {
					sub, j := verbAt(ws[i:])
					return sub, i + j
				}
			}
		}
		return "EXPLAIN", 0
	}
	return first, 0
}

func hasWord(ws []word, w string) bool {
	for _, x := range ws {
		if x.w == w {
			return true
		}
	}
	return false
}

// IsPureRead denetim kaydı gerekmeyen saf okuma ifadesi mi (SELECT/SHOW/EXPLAIN/DESCRIBE/WITH…SELECT)?
func IsPureRead(st Stmt) bool {
	ws := skelWords(st.Skel)
	v, _ := verbAt(ws)
	switch v {
	case "SHOW", "EXPLAIN", "DESCRIBE", "DESC":
		return true
	case "SELECT":
		// SELECT ... INTO (PG'de tablo oluşturur, MySQL'de dosyaya yazar) saf okuma değildir
		return !hasWord(ws, "INTO") && !hasWord(ws, "OUTFILE") && !hasWord(ws, "DUMPFILE")
	}
	return false
}

// Salt okunur işlemde bile yan etkisi olan fonksiyonlar (oturum sonlandırma, dosya
// okuma/yazma, kilit, bekleme, ayar değiştirme). Ham metinde aranır: tırnaklı yazım
// ("pg_terminate_backend"(...)) ve metin içindeki geçişler de yakalanır; ikincisi
// zararsız bir yanlış alarmdır.
var (
	pgSideEffect = regexp.MustCompile(`(?i)["]?\b(pg_terminate_backend|pg_cancel_backend|pg_reload_conf|pg_rotate_logfile|pg_switch_wal|pg_promote|` +
		`pg_create_restore_point|pg_read_file|pg_read_binary_file|pg_ls_dir|pg_ls_logdir|pg_ls_waldir|pg_stat_file|pg_file_write|pg_file_unlink|pg_file_rename|` +
		`lo_import|lo_export|lo_unlink|lo_create|lo_creat|lo_from_bytea|lo_put|dblink|dblink_exec|dblink_connect|set_config|` +
		`pg_advisory_lock|pg_advisory_xact_lock|pg_advisory_lock_shared|pg_try_advisory_lock|pg_sleep|pg_sleep_for|pg_sleep_until|` +
		`nextval|setval|pg_logical_emit_message|pg_drop_replication_slot|pg_create_logical_replication_slot|pg_create_physical_replication_slot|` +
		`pg_replication_origin_create|pg_replication_origin_drop|pg_notify)\b["]?\s*\(`)
	mysqlSideEffect = regexp.MustCompile("(?i)[`]?\\b(sleep|benchmark|get_lock|release_lock|release_all_locks|load_file|sys_exec|sys_eval|" +
		"master_pos_wait|source_pos_wait|wait_for_executed_gtid_set|wait_until_sql_thread_after_gtids)\\b[`]?\\s*\\(")
)

func sideEffectCall(text string, pg bool) bool {
	if pg {
		return pgSideEffect.MatchString(text)
	}
	return mysqlSideEffect.MatchString(text)
}

// ReadOnlyAllowed sadece okuma bağlantısında çalıştırılabilecek ifade mi?
// Veritabanı düzeyindeki salt okunur işleme ek, kod düzeyinde bir izin listesidir
// (MySQL'de DDL örtük COMMIT yapıp salt okunur işlemi bitirebildiği için gerekli).
func ReadOnlyAllowed(st Stmt, pg bool) bool {
	ws := skelWords(st.Skel)
	v, _ := verbAt(ws)
	if hasWord(ws, "OUTFILE") || hasWord(ws, "DUMPFILE") {
		return false
	}
	if sideEffectCall(st.Text, pg) {
		return false
	}
	switch v {
	case "SELECT", "SHOW", "EXPLAIN", "DESCRIBE", "DESC", "VALUES", "TABLE":
		return true
	case "USE":
		return !pg
	}
	return false
}

// ReturnsRows ifade satır döndürebilir mi (Query ile mi çalıştırılmalı)?
func ReturnsRows(st Stmt) bool {
	ws := skelWords(st.Skel)
	if len(ws) == 0 {
		return false
	}
	switch ws[0].w {
	case "SELECT", "SHOW", "EXPLAIN", "DESCRIBE", "DESC", "WITH", "VALUES", "TABLE", "CALL", "CHECK", "ANALYZE", "OPTIMIZE", "REPAIR", "CHECKSUM", "FETCH", "EXECUTE", "HELP":
		return true
	}
	return hasWord(ws, "RETURNING")
}

func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// Dangers ifade için onay gerektiren nedenler (boşsa güvenli).
func Dangers(st Stmt) []string {
	ws := skelWords(st.Skel)
	if len(ws) == 0 {
		return nil
	}
	v, at := verbAt(ws)
	sn := snippet(st.Text, 120)
	var out []string
	switch ws[0].w {
	case "DROP":
		out = append(out, "DROP (kalıcı silme): "+sn)
	case "TRUNCATE":
		out = append(out, "TRUNCATE (tüm satırlar silinir): "+sn)
	case "ALTER":
		out = append(out, "ALTER (yapı değişikliği): "+sn)
	case "GRANT", "REVOKE":
		out = append(out, "Yetki değişikliği ("+ws[0].w+"): "+sn)
	case "RENAME":
		out = append(out, "RENAME (yeniden adlandırma): "+sn)
	case "CREATE":
		if len(ws) > 1 && (ws[1].w == "USER" || ws[1].w == "ROLE") {
			out = append(out, "Kullanıcı/rol oluşturma: "+sn)
		}
	}
	if v == "UPDATE" || v == "DELETE" {
		where := false
		for i := at + 1; i < len(ws); i++ {
			if ws[i].depth == ws[at].depth && ws[i].w == "WHERE" {
				where = true
				break
			}
		}
		if !where {
			out = append(out, "WHERE'siz "+v+" (tüm satırları etkiler): "+sn)
		}
	}
	return out
}

var (
	redactIdentified = regexp.MustCompile(`(?i)(IDENTIFIED\s+(?:WITH\s+\S+\s+)?(?:BY|AS)\s+(?:PASSWORD\s*)?)('(?:[^'\\]|\\.|'')*'|"(?:[^"\\]|\\.)*")`)
	redactPassword   = regexp.MustCompile(`(?i)(\bPASSWORD\s*(?:=\s*)?(?:\w*\s*\(\s*)?)('(?:[^'\\]|\\.|'')*'|"(?:[^"\\]|\\.)*")`)
)

// Redact SQL metnindeki şifre değişmezlerini gizler (geçmiş ve denetim kaydı için).
func Redact(s string) string {
	s = redactIdentified.ReplaceAllString(s, "${1}'***'")
	s = redactPassword.ReplaceAllString(s, "${1}'***'")
	return s
}

// Truncate metni en fazla n karaktere kısaltır.
func Truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// QuoteIdent motor için tanımlayıcıyı tırnaklar.
func QuoteIdent(name string, pg bool) string {
	if pg {
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// validIdent tanımlayıcı olarak kabul edilebilir mi (varlık kontrolünden önce kaba eleme).
func validIdent(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return r == 0 || unicode.IsControl(r) })
}

// EscapeLike LIKE desenindeki özel karakterleri '!' kaçış karakteriyle kaçırır.
func EscapeLike(s string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return r.Replace(s)
}
