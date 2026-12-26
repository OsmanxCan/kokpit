package cloudflare

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeDNS sayfalı alan adı listesi ve kayıt ekleme/silme/güncelleme yapan sahte API.
type fakeDNS struct {
	mu      sync.Mutex
	zones   int
	pages   []int // istenen sayfalar
	recs    map[string]Record
	seq     int
	patched map[string]bool
}

func (f *fakeDNS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := r.URL.Path
	reply := func(v any, info map[string]int) {
		m := map[string]any{"success": true, "result": v}
		if info != nil {
			m["result_info"] = info
		}
		json.NewEncoder(w).Encode(m)
	}
	switch {
	case p == "/zones":
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		f.pages = append(f.pages, page)
		per := 50
		total := (f.zones + per - 1) / per
		var l []map[string]any
		for i := (page - 1) * per; i < page*per && i < f.zones; i++ {
			name := fmt.Sprintf("alan%03d.com", i)
			if i == f.zones-1 {
				name = "example.com" // son sayfadaki alan adı
			}
			l = append(l, map[string]any{"id": fmt.Sprintf("z%d", i), "name": name, "status": "active", "plan": map[string]string{"name": "Free"}})
		}
		reply(l, map[string]int{"page": page, "total_pages": total})
	case strings.HasSuffix(p, "/dns_records") && r.Method == "GET":
		name := r.URL.Query().Get("name")
		l := []Record{}
		for _, x := range f.recs {
			if x.Name == name {
				l = append(l, x)
			}
		}
		reply(l, nil)
	case strings.HasSuffix(p, "/dns_records") && r.Method == "POST":
		var b Record
		json.NewDecoder(r.Body).Decode(&b)
		f.seq++
		b.ID = fmt.Sprintf("d%d", f.seq)
		f.recs[b.ID] = b
		reply(b, nil)
	case strings.Contains(p, "/dns_records/"):
		id := p[strings.LastIndex(p, "/")+1:]
		x, ok := f.recs[id]
		if !ok {
			w.WriteHeader(404)
			json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": 81044, "message": "Record not found"}}})
			return
		}
		if r.Method == "DELETE" {
			delete(f.recs, id)
		} else if r.Method == "PATCH" {
			var b map[string]any
			json.NewDecoder(r.Body).Decode(&b)
			x.Proxied = b["proxied"] == true
			f.recs[id] = x
			f.patched[id] = true
		}
		reply(x, nil)
	default:
		w.WriteHeader(404)
	}
}

func newFakeDNS(t *testing.T, zones int) (*fakeDNS, *Client) {
	f := &fakeDNS{zones: zones, recs: map[string]Record{}, patched: map[string]bool{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := Open(t.TempDir(), func() string { return "t" })
	c.API = srv.URL
	return f, c
}

func TestListZonesPagination(t *testing.T) {
	f, c := newFakeDNS(t, 120)
	zs, err := c.Zones(t.Context(), true)
	if err != nil || len(zs) != 120 {
		t.Fatalf("%v %d", err, len(zs))
	}
	if fmt.Sprint(f.pages) != "[1 2 3]" {
		t.Fatalf("sayfalar: %v", f.pages)
	}
	// son sayfadaki alan adı da bulunur
	if z, _, err := c.FindRecords("app.example.com"); err != nil || z != "z119" {
		t.Fatalf("bölge: %s %v", z, err)
	}

	// çok büyük hesap: sınırda durur
	f2, c2 := newFakeDNS(t, 50*maxZonePages+500)
	if zs, err := c2.Zones(t.Context(), true); err != nil || len(zs) != 50*maxZonePages || len(f2.pages) != maxZonePages {
		t.Fatalf("sınır: %v %d %d", err, len(zs), len(f2.pages))
	}
}

func TestEnsureA(t *testing.T) {
	f, c := newFakeDNS(t, 1) // tek alan adı: example.com
	z, id, created, err := c.EnsureA("app.example.com", "A", "203.0.113.10", false, "Kokpit", false)
	if err != nil || z != "z0" || !created || f.recs[id].Proxied || f.recs[id].Content != "203.0.113.10" {
		t.Fatalf("oluşturma: %v %s %v %+v", err, z, created, f.recs)
	}
	// aynı kayıt: dokunulmaz
	if _, id2, created, err := c.EnsureA("app.example.com", "A", "203.0.113.10", true, "Kokpit", false); err != nil || created || id2 != id {
		t.Fatalf("tekrar: %v %v %s", err, created, id2)
	}
	// proxy aç
	if err := c.SetProxied(z, id, true); err != nil || !f.recs[id].Proxied || !f.patched[id] {
		t.Fatalf("proxy: %v %+v", err, f.recs[id])
	}
	// IP/tür uyuşmazlığı
	if _, _, _, err := c.EnsureA("app.example.com", "AAAA", "203.0.113.10", true, "", false); err == nil {
		t.Fatal("AAAA için IPv4 kabul edildi")
	}

	// tünelden kalan CNAME: değiştir seçilmeden hata, seçilince silinip A oluşturulur
	f.recs["c1"] = Record{ID: "c1", Type: "CNAME", Name: "eski.example.com", Content: "x.cfargotunnel.com", Proxied: true}
	_, recs, _ := c.FindRecords("eski.example.com")
	if l := ConflictsA(recs, "A", "203.0.113.10"); len(l) != 1 || l[0].ID != "c1" {
		t.Fatalf("çakışma: %+v", l)
	}
	if _, _, _, err := c.EnsureA("eski.example.com", "A", "203.0.113.10", true, "", false); err == nil || !strings.Contains(err.Error(), "CNAME") {
		t.Fatalf("çakışma hatası: %v", err)
	}
	if _, ok := f.recs["c1"]; !ok {
		t.Fatal("değiştir seçilmeden kayıt silindi")
	}
	_, nid, created, err := c.EnsureA("eski.example.com", "A", "203.0.113.10", true, "", true)
	if err != nil || !created || !f.recs[nid].Proxied {
		t.Fatalf("değiştirme: %v %v", err, created)
	}
	if _, ok := f.recs["c1"]; ok {
		t.Fatal("CNAME silinmedi")
	}
	// TXT ve aynı adresteki A çakışma sayılmaz; başka adrese giden A sayılır
	l := ConflictsA([]Record{{Type: "TXT"}, {Type: "A", Content: "203.0.113.10"}, {Type: "AAAA", Content: "2001:db8::1"}, {Type: "A", Content: "198.51.100.1"}}, "A", "203.0.113.10")
	if len(l) != 1 || l[0].Content != "198.51.100.1" {
		t.Fatalf("çakışma kuralı: %+v", l)
	}
}
