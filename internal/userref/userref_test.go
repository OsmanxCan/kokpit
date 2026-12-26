package userref

import (
	"strings"
	"testing"
)

func TestNewIDFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := NewID()
		if !IsIDFormat(id) || len(id) != 22 || !strings.HasPrefix(id, "u_") {
			t.Fatalf("geçersiz kimlik %q", id)
		}
		if seen[id] {
			t.Fatal("tekrar eden kimlik", id)
		}
		seen[id] = true
	}
}

func TestLegacyIDDeterministic(t *testing.T) {
	a, b := LegacyID("ali", 100), LegacyID("ali", 100)
	if a != b || !IsIDFormat(a) {
		t.Fatal(a, b)
	}
	if LegacyID("ali", 101) == a || LegacyID("veli", 100) == a {
		t.Fatal("farklı kullanıcılar aynı kimliği aldı")
	}
}

func TestIsIDFormat(t *testing.T) {
	for v, want := range map[string]bool{
		"u_0123456789abcdef0123":  true,
		"u_0123456789ABCDEF0123":  false, // büyük harf
		"u_0123456789abcdef012":   false, // kısa
		"u_0123456789abcdef01234": false,
		"x_0123456789abcdef0123":  false,
		"u_ali":                   false,
		"ali":                     false,
		"":                        false,
	} {
		if IsIDFormat(v) != want {
			t.Errorf("IsIDFormat(%q) = %v", v, !want)
		}
	}
}

func TestReservedUsername(t *testing.T) {
	for v, want := range map[string]bool{
		"u_ali": true, "U_ali": true, "u_": true, "u_0123456789abcdef0123": true,
		"ali": false, "u.ali": false, "uali": false, "au_": false, "u": false, "": false,
	} {
		if ReservedUsername(v) != want {
			t.Errorf("ReservedUsername(%q) = %v", v, !want)
		}
	}
}

func TestRef(t *testing.T) {
	d := NewStatic().Add("u_1", "ali", "Ali Yılmaz").Add("u_2", "veli", "")
	if u, n := Ref(d, "u_1"); u != "ali" || n != "Ali Yılmaz" {
		t.Fatal(u, n)
	}
	if u, n := Ref(d, "u_2"); u != "veli" || n != "veli" {
		t.Fatal("görünen ad boşken kullanıcı adı", u, n)
	}
	for _, id := range []string{"u_9", "", "silinmis:ali", "ali"} {
		if u, n := Ref(d, id); u != "" || n != DeletedName {
			t.Fatalf("%q silinmiş görünmeli: %q %q", id, u, n)
		}
	}
	// dizin yoksa (paket testleri) kimlik kullanıcı adıdır
	if u, n := Ref(nil, "ali"); u != "ali" || n != "ali" {
		t.Fatal(u, n)
	}
	if id, ok := ID(d, "veli"); !ok || id != "u_2" {
		t.Fatal(id, ok)
	}
	if _, ok := ID(d, "yok"); ok {
		t.Fatal("olmayan kullanıcı")
	}
	if _, ok := ID(d, ""); ok {
		t.Fatal("boş ad")
	}
	if id, ok := ID(nil, "ali"); !ok || id != "ali" {
		t.Fatal(id, ok)
	}
	if got := Usernames(d, []string{"u_2", "u_9", "u_1"}); strings.Join(got, ",") != "veli,ali" {
		t.Fatal(got)
	}
	// silinip aynı adla yeniden açılan kullanıcı yeni kimlik alır; eski kimlik eşleşmez
	d.Remove("ali")
	d.Add("u_3", "ali", "Yeni Ali")
	if u, _ := Ref(d, "u_1"); u != "" {
		t.Fatal("eski kimlik yeni kullanıcıya bağlandı")
	}
	if id, _ := ID(d, "ali"); id != "u_3" {
		t.Fatal(id)
	}
}

func TestTranslate(t *testing.T) {
	ali, veli := "u_aaaaaaaaaaaaaaaaaaaa", "u_bbbbbbbbbbbbbbbbbbbb"
	byName := map[string]string{"ali": ali, "veli": veli}
	ids := map[string]bool{ali: true, veli: true}
	cases := []struct {
		in, out string
		changed bool
	}{
		{"ali", ali, true},
		{"veli", veli, true},
		{ali, ali, false},                                           // zaten kimlik (tekrar çalıştırma)
		{"silinmis:eski", "silinmis:eski", false},                   // zaten işaretli
		{"eski", "silinmis:eski", true},                             // silinmiş kullanıcı
		{"u_cccccccccccccccccccc", "u_cccccccccccccccccccc", false}, // taşındıktan sonra silinmiş
		{"", "", false},
	}
	for _, c := range cases {
		got, ch := Translate(c.in, ids, byName)
		if got != c.out || ch != c.changed {
			t.Errorf("Translate(%q) = %q, %v; beklenen %q, %v", c.in, got, ch, c.out, c.changed)
		}
	}
	// "u_" ile başlayan eski bir kullanıcı adı kimlik sanılmaz
	byName["u_eski"] = "u_dddddddddddddddddddd"
	if got, _ := Translate("u_eski", ids, byName); got != "u_dddddddddddddddddddd" {
		t.Fatal(got)
	}
	long := strings.Repeat("x", 60)
	if got, _ := Translate(long, ids, byName); len(got) > 64 || !strings.HasPrefix(got, DeletedPrefix) {
		t.Fatal(got)
	}
	if DeletedValue(long) != DeletedValue(long) || DeletedValue(long) == DeletedValue(long+"y") {
		t.Fatal("uzun değerler tutarlı ve ayırt edici olmalı")
	}
	if got := TranslateDirectKey("veli|ali", ids, byName); got != ali+"|"+veli {
		t.Fatal(got)
	}
	if got := TranslateDirectKey("eski|veli", ids, byName); got != "silinmis:eski|"+veli {
		t.Fatal(got)
	}
	if got := TranslateDirectKey(ali+"|"+veli, ids, byName); got != ali+"|"+veli {
		t.Fatal("tekrar çalıştırma anahtarı değiştirdi", got)
	}
}
