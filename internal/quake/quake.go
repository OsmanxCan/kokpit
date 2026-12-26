// Package quake son depremleri AFAD'dan ve EMSC'den (Avrupa-Akdeniz Sismoloji Merkezi) izler.
// Bu bir erken uyarı değildir: kayıtlar deprem çözümlendikten sonra yayımlanır.
package quake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Every kaynakların sorulma aralığı.
	Every = time.Minute
	// Keep bir depremin listede kaldığı süre.
	Keep = 6 * time.Hour
	// MinMagnitude bundan küçükler izlenmez.
	MinMagnitude = 4.5
	maxBody      = 2 << 20
	maxList      = 50
)

// Quake bir deprem. At Unix milisaniyesi.
type Quake struct {
	ID        string  `json:"id"`
	At        int64   `json:"at"`
	Magnitude float64 `json:"magnitude"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Place     string  `json:"place"`
	Source    string  `json:"source"`
}

// Watcher depremleri izler. Wanted false dönerken hiçbir istek yapılmaz.
type Watcher struct {
	Wanted func() bool
	Now    func() time.Time
	// AFAD ve EMSC adresleri (testte değiştirilir).
	AFAD, EMSC string

	client  *http.Client
	mu      sync.Mutex
	raw     map[string]Quake // kaynakların kendi kayıtları
	list    []Quake
	changed chan struct{}
	broken  map[string]bool
}

// New gerçek kaynaklarla bir izleyici döner; Run çağrılınca başlar.
func New(wanted func() bool) *Watcher {
	return &Watcher{Wanted: wanted, Now: time.Now, AFAD: "https://deprem.afad.gov.tr/apiv2/event/filter",
		EMSC: "https://www.seismicportal.eu/fdsnws/event/1/query", client: &http.Client{Timeout: 15 * time.Second}, broken: map[string]bool{}, raw: map[string]Quake{}}
}

// Run ctx bitene kadar izler.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		if w.Wanted() {
			w.Poll(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Recent son depremler, yeniden eskiye.
func (w *Watcher) Recent() []Quake {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Quake{}, w.list...)
}

// Changed liste değişince kapanan kanal.
func (w *Watcher) Changed() <-chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.changed == nil {
		w.changed = make(chan struct{})
	}
	return w.changed
}

// Poll iki kaynağı da bir kez sorar. Biri yanıt vermezse diğeri yeter.
func (w *Watcher) Poll(ctx context.Context) {
	now := w.Now().UTC()
	from, to := now.Add(-Keep).Format("2006-01-02T15:04:05"), now.Add(Keep).Format("2006-01-02T15:04:05")
	afad := url.Values{"start": {from}, "end": {to}, "minmag": {fmt.Sprint(MinMagnitude)}, "orderby": {"timedesc"}, "limit": {"100"}, "format": {"json"}}
	emsc := url.Values{"start": {from}, "minmag": {fmt.Sprint(MinMagnitude)}, "limit": {"100"}, "format": {"json"}}
	var found []Quake
	for _, s := range []struct {
		name, url string
		parse     func([]byte, time.Time) ([]Quake, error)
	}{{"AFAD", w.AFAD + "?" + afad.Encode(), parseAFAD}, {"EMSC", w.EMSC + "?" + emsc.Encode(), parseEMSC}} {
		b, err := w.get(ctx, s.url)
		var l []Quake
		if err == nil && len(b) > 0 {
			if l, err = s.parse(b, now); err != nil {
				err = errors.New("yanıt beklenen biçimde değil")
			}
		}
		w.report(s.name, err)
		found = append(found, l...)
	}
	w.merge(found, now)
}

func (w *Watcher) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Kokpit (+https://github.com/OsmanxCan/kokpit)")
	r, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNoContent { // EMSC: kayıt yok
		return nil, nil
	}
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("yanıt kodu %d", r.StatusCode)
	}
	return io.ReadAll(io.LimitReader(r.Body, maxBody))
}

// report hata durumunu sadece değişince kaydeder (her dakika aynı satır yazılmasın).
func (w *Watcher) report(name string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.broken[name] == (err != nil) {
		return
	}
	w.broken[name] = err != nil
	if err != nil {
		log.Printf("deprem verisi alınamıyor (%s): %v", name, err)
	} else {
		log.Printf("deprem verisi yeniden alınıyor (%s)", name)
	}
}

// merge gelenleri kaynak kayıtlarına işler ve listeyi yeniden kurar. İki kaynaktaki aynı deprem
// tek kayıt olur (AFAD'ınki); büyüklükler farklıysa büyük olan yazılır: gereksiz soru,
// sorulmamış sorudan iyidir.
func (w *Watcher) merge(found []Quake, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	oldest := now.Add(-Keep).UnixMilli()
	for _, q := range found {
		if q.At <= now.Add(5*time.Minute).UnixMilli() && valid(q) {
			w.raw[q.ID] = q
		}
	}
	all := make([]Quake, 0, len(w.raw))
	for id, q := range w.raw {
		if q.At < oldest {
			delete(w.raw, id)
		} else {
			all = append(all, q)
		}
	}
	sort.Slice(all, func(i, j int) bool { // önce AFAD, içinde yeniden eskiye
		if all[i].Source != all[j].Source {
			return all[i].Source < all[j].Source
		}
		if all[i].At != all[j].At {
			return all[i].At > all[j].At
		}
		return all[i].ID < all[j].ID
	})
	var next []Quake
	for _, q := range all {
		twin := slices.IndexFunc(next, func(x Quake) bool { return x.Source != q.Source && same(x, q) })
		if twin < 0 {
			next = append(next, q)
			continue
		}
		next[twin].Magnitude = max(next[twin].Magnitude, q.Magnitude)
		next[twin].Source = "AFAD, EMSC"
	}
	sort.SliceStable(next, func(i, j int) bool { return next[i].At > next[j].At })
	if len(next) > maxList {
		next = next[:maxList]
	}
	if slices.Equal(next, w.list) {
		return
	}
	w.list = next
	if w.changed != nil {
		close(w.changed)
		w.changed = nil
	}
}

func valid(q Quake) bool {
	return q.ID != "" && q.Magnitude >= MinMagnitude && q.Magnitude <= 10 && math.Abs(q.Latitude) <= 90 && math.Abs(q.Longitude) <= 180
}

// same iki kaynağın aynı depremi mi? (zaman ve yer çözümleri biraz farklı olur)
func same(a, b Quake) bool {
	dt := a.At - b.At
	if dt < 0 {
		dt = -dt
	}
	return dt <= 45_000 && math.Hypot(a.Latitude-b.Latitude, (a.Longitude-b.Longitude)*math.Cos(a.Latitude*math.Pi/180)) < 1.5
}

// number AFAD sayıları metin olarak da yazar.
type number float64

func (n *number) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseFloat(strings.Trim(string(b), `" `), 64)
	*n = number(v)
	return err
}

func parseAFAD(b []byte, now time.Time) ([]Quake, error) {
	var l []struct {
		EventID   json.RawMessage
		Date      string
		Latitude  number
		Longitude number
		Magnitude number
		Location  string
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	var out []Quake
	for _, x := range l {
		at, err := parseTime(x.Date)
		if err != nil {
			continue
		}
		// Belgede saat dilimi yazmıyor. Türkiye saatiyle gelirse kayıt üç saat ileride görünür.
		if at.After(now.Add(5 * time.Minute)) {
			at = at.Add(-3 * time.Hour)
		}
		out = append(out, Quake{ID: "afad-" + strings.Trim(string(x.EventID), `"`), At: at.UnixMilli(), Magnitude: float64(x.Magnitude),
			Latitude: float64(x.Latitude), Longitude: float64(x.Longitude), Place: x.Location, Source: "AFAD"})
	}
	return out, nil
}

func parseEMSC(b []byte, _ time.Time) ([]Quake, error) {
	var l struct {
		Features []struct {
			ID         string
			Properties struct {
				Time         string
				Lat, Lon     number
				Mag          number
				FlynnRegion  string `json:"flynn_region"`
				Unid, Source string
			}
		}
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, err
	}
	var out []Quake
	for _, f := range l.Features {
		p := f.Properties
		at, err := parseTime(p.Time)
		id := p.Unid
		if id == "" {
			id = f.ID
		}
		if err != nil || id == "" {
			continue
		}
		out = append(out, Quake{ID: "emsc-" + id, At: at.UnixMilli(), Magnitude: float64(p.Mag), Latitude: float64(p.Lat), Longitude: float64(p.Lon), Place: p.FlynnRegion, Source: "EMSC"})
	}
	return out, nil
}

func parseTime(s string) (time.Time, error) {
	for _, f := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
		if t, err := time.Parse(f, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("tarih anlaşılamadı: %q", s)
}
