package server

import (
	"strings"
	"sync"
	"time"
)

// Telefon uygulamasına gidecek bildirimler. Web Push aboneliği gerektirmez: telefon eşitlerken
// alır. Sadece bellekte durur; panelin kendi bildirim listesi kalıcıdır.

const (
	noticeKeep = 24 * time.Hour
	noticeMax  = 50 // kullanıcı başına
)

type notice struct {
	ID     int64  `json:"id"` // artan; Unix milisaniyesinden başlar, yeniden başlatınca geri gitmez
	Title  string `json:"title"`
	Body   string `json:"body"`
	Link   string `json:"link"`
	Tag    string `json:"tag"`
	Urgent bool   `json:"urgent"`
}

type noticeBox struct {
	mu      sync.Mutex
	last    int64
	users   map[string][]notice
	changed chan struct{}
}

func (b *noticeBox) add(user string, n notice) {
	// Sohbet mesajını telefon zaten mesaj olarak alıyor.
	if strings.HasPrefix(n.Link, "/sohbet") {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.last = max(b.last+1, now.UnixMilli())
	n.ID = b.last
	if b.users == nil {
		b.users = map[string][]notice{}
	}
	l := append(b.users[user], n)
	for len(l) > noticeMax || l[0].ID < now.Add(-noticeKeep).UnixMilli() {
		l = l[1:]
	}
	b.users[user] = l
	if b.changed != nil {
		close(b.changed)
		b.changed = nil
	}
}

// since telefonun görmediği bildirimler ve son numara. after 0 (yeni bağlanan telefon) ise
// eskiler gönderilmez, sadece numara verilir.
func (b *noticeBox) since(user string, after int64) ([]notice, int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if after == 0 {
		return nil, max(b.last, time.Now().UnixMilli()-1)
	}
	last := after
	var out []notice
	for _, n := range b.users[user] {
		if n.ID > after {
			out = append(out, n)
			last = n.ID
		}
	}
	return out, last
}

func (b *noticeBox) wait() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.changed == nil {
		b.changed = make(chan struct{})
	}
	return b.changed
}
