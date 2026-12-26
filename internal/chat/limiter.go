package chat

import (
	"sync"
	"time"
)

// Limiter anahtar başına kayan pencereli hız sınırı: window içinde en fazla n olay.
type Limiter struct {
	n      int
	window time.Duration
	now    func() time.Time

	mu    sync.Mutex
	hits  map[string][]time.Time
	calls int
}

// NewLimiter n olay / window sınırı oluşturur.
func NewLimiter(n int, window time.Duration) *Limiter {
	return &Limiter{n: n, window: window, now: time.Now, hits: map[string][]time.Time{}}
}

// Allow olay sınır içindeyse kaydeder ve true döner.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cut := now.Add(-l.window)
	l.calls++
	if l.calls%1024 == 0 { // eski anahtarları ara sıra temizle (bellek sınırlı kalsın)
		for k, v := range l.hits {
			if len(v) == 0 || !v[len(v)-1].After(cut) {
				delete(l.hits, k)
			}
		}
	}
	h := l.hits[key]
	i := 0
	for i < len(h) && !h[i].After(cut) {
		i++
	}
	h = h[i:]
	if len(h) >= l.n {
		l.hits[key] = h
		return false
	}
	l.hits[key] = append(h, now)
	return true
}
