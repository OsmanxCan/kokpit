package chat

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParseMentions metindeki @kullanıcı adaylarını (ilk geçiş sırasıyla, tekrarsız) döner.
// Kullanıcı adı karakterleri: harf, rakam, ".", "_", "-". "@"den önce harf/rakam
// veya kullanıcı adı karakteri varsa (e-posta adresi gibi) sayılmaz; sondaki
// noktalar (cümle sonu) atılır. Kod blokları (```) ve satır içi kod (`) atlanır.
func ParseMentions(body string) []string {
	var out []string
	seen := map[string]bool{}
	text := stripCode(body)
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r != '@' {
			i += size
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:i])
			if isNameRune(prev) || prev == '@' {
				i += size
				continue
			}
		}
		j := i + size
		for j < len(text) {
			r2, s2 := utf8.DecodeRuneInString(text[j:])
			if !isNameRune(r2) {
				break
			}
			j += s2
		}
		name := strings.TrimRight(text[i+size:j], ".")
		if name != "" && len(name) <= maxUsername && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
		i = j
	}
	return out
}

func isNameRune(r rune) bool {
	return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-')
}

// stripCode kod bloklarını ve satır içi kodu boşlukla değiştirir.
func stripCode(s string) string {
	if !strings.Contains(s, "`") {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		i := strings.IndexByte(s, '`')
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		s = s[i:]
		n := 0
		for n < len(s) && s[n] == '`' {
			n++
		}
		fence := s[:n]
		end := strings.Index(s[n:], fence)
		if end < 0 { // kapanmayan kod: geri kalanı normal metin
			b.WriteString(s)
			break
		}
		b.WriteByte(' ')
		s = s[n+end+n:]
	}
	return b.String()
}

// mentionsOf metindeki, members kümesinde olan kullanıcı adları (yazar hariç değil).
func mentionsOf(body string, members map[string]string) []string {
	out := []string{}
	if body == "" || len(members) == 0 {
		return out
	}
	for _, u := range ParseMentions(body) {
		if _, ok := members[u]; ok {
			out = append(out, u)
		}
	}
	return out
}
