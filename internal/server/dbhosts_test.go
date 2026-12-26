package server

import "testing"

func TestHostAllowed(t *testing.T) {
	list, err := cleanDBHosts([]string{" DB.Ornek.com ", "10.0.0.0/24", "192.168.1.5", "db.ornek.com"})
	if err != nil || len(list) != 3 {
		t.Fatalf("%v %v", list, err)
	}
	for h, want := range map[string]bool{
		"db.ornek.com": true, "DB.ornek.com": true, "10.0.0.42": true, "10.0.1.1": false,
		"192.168.1.5": true, "127.0.0.1": false, "localhost": false, "evil.db.ornek.com": false, "": false,
	} {
		if got := hostAllowed(list, h); got != want {
			t.Errorf("%q: %v, beklenen %v", h, got, want)
		}
	}
	if _, err := cleanDBHosts([]string{"bad host;"}); err == nil {
		t.Fatal("geçersiz adres kabul edildi")
	}
}
