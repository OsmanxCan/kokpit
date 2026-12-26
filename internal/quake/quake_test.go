package quake

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWatcher(t *testing.T) {
	now := time.Date(2023, 2, 6, 1, 25, 0, 0, time.UTC)
	afad := `[{"rms":"0.5","eventID":"543428","location":"Pazarcık (Kahramanmaraş)","latitude":"37.288","longitude":"37.043","depth":"8.6","type":"MW","magnitude":"7.7","country":"Türkiye","date":"2023-02-06T01:17:32","isEventUpdate":false},
	 {"eventID":"1","latitude":"200","longitude":"0","magnitude":"6","date":"2023-02-06T01:17:32"},{"eventID":"2","latitude":"38","longitude":"38","magnitude":"5","date":"bozuk"}]`
	emsc := `{"type":"FeatureCollection","features":[{"id":"20230206_0000008","properties":{"unid":"20230206_0000008","time":"2023-02-06T01:17:36.1Z","lat":37.17,"lon":37.08,"mag":7.8,"flynn_region":"CENTRAL TURKEY"}},
	 {"id":"x","properties":{"unid":"x","time":"2023-02-06T01:20:00Z","lat":-20,"lon":-70,"mag":5.1,"flynn_region":"CHILE"}}]}`
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		if r.URL.Query().Get("minmag") != "4.5" || r.URL.Query().Get("format") != "json" {
			t.Errorf("sorgu: %s", r.URL)
		}
		if r.URL.Path == "/afad" {
			w.Write([]byte(afad))
		} else {
			w.Write([]byte(emsc))
		}
	}))
	defer srv.Close()
	w := New(func() bool { return true })
	w.AFAD, w.EMSC, w.Now = srv.URL+"/afad", srv.URL+"/emsc", func() time.Time { return now }
	ch := w.Changed()
	w.Poll(context.Background())
	l := w.Recent()
	if len(l) != 2 || l[0].Place != "CHILE" || l[1].ID != "afad-543428" || l[1].Magnitude != 7.8 || l[1].Source != "AFAD, EMSC" {
		t.Fatalf("%+v", l)
	}
	select {
	case <-ch:
	default:
		t.Fatal("değişiklik bildirilmedi")
	}
	// ikinci sorguda ve kaynak bozulunca hiçbir şey değişmez
	ch = w.Changed()
	w.Poll(context.Background())
	status = 500
	w.Poll(context.Background())
	select {
	case <-ch:
		t.Fatal("boşuna değişti")
	default:
	}
	if len(w.Recent()) != 2 {
		t.Fatal("liste kayboldu")
	}
	// Türkiye saatiyle yazılmış kayıt
	q, _ := parseAFAD([]byte(`[{"eventID":7,"latitude":37,"longitude":37,"magnitude":5,"date":"2023-02-06T04:17:32","location":"x"}]`), now)
	if len(q) != 1 || q[0].ID != "afad-7" || q[0].At != time.Date(2023, 2, 6, 1, 17, 32, 0, time.UTC).UnixMilli() {
		t.Fatalf("%+v", q)
	}
	now = now.Add(Keep + time.Hour)
	w.Poll(context.Background())
	if len(w.Recent()) != 0 {
		t.Fatal("eskiler duruyor")
	}
}
