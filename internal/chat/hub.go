package chat

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"
)

// Hub gerçek zamanlı dağıtım: kullanıcı başına açık WebSocket bağlantıları (bellekte;
// tek Kokpit örneği). Bir olay gönderilirken sohbet üyeliği veritabanından yeniden
// okunur ve kullanıcının hâlâ izinli olduğu (Allowed) kontrol edilir: üyelikten
// çıkarılan kullanıcı o andan sonra hiçbir olay almaz, izni kalkan kullanıcının
// bağlantıları kapatılır.
//
// Her bağlantının sınırlı bir gönderme kuyruğu vardır; kuyruk doluysa (yavaş
// istemci) bağlantı beklenmeden kapatılır, yayın hiçbir zaman bloklanmaz.
type Hub struct {
	// Allowed kullanıcı hâlâ aktif ve chat ≥ görüntüle mi? (nil = herkes)
	Allowed func(username string) bool
	// PingInterval sunucunun ping gönderme ve bağlantıyı yeniden doğrulama aralığı.
	PingInterval time.Duration
	// QueueSize bağlantı başına gönderme kuyruğu.
	QueueSize int
	// MaxPerUser kullanıcı başına aynı anda açık en fazla bağlantı (≤ 0 = DefaultMaxPerUser).
	MaxPerUser int

	members func(ctx context.Context, chatID int64) ([]string, error)
	peers   func(ctx context.Context, username string) ([]string, error)
	// name kullanıcı kimliğinin API'deki kullanıcı adı (presence olayı için; nil: kimlik).
	name func(id string) string

	mu      sync.RWMutex
	clients map[string]map[*Client]struct{}
	slots   map[string]int // Acquire ile ayrılmış bağlantı yerleri
}

// Varsayılan süreler.
const (
	PingInterval      = 30 * time.Second
	IdleTimeout       = 75 * time.Second
	DefaultQueue      = 64
	DefaultMaxPerUser = 8    // kullanıcı başına aynı anda açık en fazla sohbet bağlantısı
	CloseSession      = 4001 // oturum sona erdi
	CloseForbidden    = 4003 // hesap askıya alındı / izin kalktı
	CloseSlow         = 4008 // istemci olayları yeterince hızlı okumuyor
)

// NewHub boş bir Hub.
func NewHub() *Hub {
	return &Hub{PingInterval: PingInterval, QueueSize: DefaultQueue, MaxPerUser: DefaultMaxPerUser,
		clients: map[string]map[*Client]struct{}{}, slots: map[string]int{}}
}

// Acquire kullanıcı için bir bağlantı yeri ayırır (WebSocket yükseltmesinden önce
// çağrılır). Sınır doluysa false döner; aksi hâlde bağlantı bitince release
// çağrılmalıdır (bir kez çalışır).
func (h *Hub) Acquire(user string) (release func(), ok bool) {
	max := h.MaxPerUser
	if max <= 0 {
		max = DefaultMaxPerUser
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.slots == nil {
		h.slots = map[string]int{}
	}
	if h.slots[user] >= max {
		return nil, false
	}
	h.slots[user]++
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.slots[user]--; h.slots[user] <= 0 {
				delete(h.slots, user)
			}
		})
	}, true
}

// Sink bir bağlantının yazma tarafı (wsock.Conn sağlar).
type Sink interface {
	WriteText(p []byte) error
	Ping() error
	Close(code uint16, reason string)
	Abort()
}

// Client Hub'a kayıtlı tek bir bağlantı.
type Client struct {
	hub   *Hub
	user  string
	sink  Sink
	valid func() bool
	send  chan []byte
	done  chan struct{}
	once  sync.Once
}

// User bağlantının kullanıcısı.
func (c *Client) User() string { return c.user }

// Done bağlantı kapanınca kapanır.
func (c *Client) Done() <-chan struct{} { return c.done }

// Register bağlantıyı kaydeder ve yazıcı goroutine'ini başlatır. valid her ping
// aralığında çağrılır (oturum hâlâ geçerli mi?); false ise bağlantı kapanır.
func (h *Hub) Register(user string, sink Sink, valid func() bool) *Client {
	q := h.QueueSize
	if q <= 0 {
		q = DefaultQueue
	}
	c := &Client{hub: h, user: user, sink: sink, valid: valid, send: make(chan []byte, q), done: make(chan struct{})}
	h.mu.Lock()
	m := h.clients[user]
	first := len(m) == 0
	if m == nil {
		m = map[*Client]struct{}{}
		h.clients[user] = m
	}
	m[c] = struct{}{}
	h.mu.Unlock()
	go c.writer()
	if first {
		go h.announce(user)
	}
	return c
}

func (h *Hub) remove(c *Client) {
	h.mu.Lock()
	m := h.clients[c.user]
	_, had := m[c]
	delete(m, c)
	last := had && len(m) == 0
	if len(m) == 0 {
		delete(h.clients, c.user)
	}
	h.mu.Unlock()
	if last {
		go h.announce(c.user)
	}
}

// Close bağlantıyı kapatma çerçevesiyle kapatır (bloklamaz).
func (c *Client) Close(code uint16, reason string) {
	c.once.Do(func() {
		c.hub.remove(c)
		close(c.done)
		go c.sink.Close(code, reason)
	})
}

// abort bağlantıyı hemen keser (yavaş istemci; bloklamaz).
func (c *Client) abort() {
	c.once.Do(func() {
		c.hub.remove(c)
		close(c.done)
		go c.sink.Abort()
	})
}

// enqueue çerçeveyi kuyruğa ekler; kuyruk doluysa bağlantıyı keser.
func (c *Client) enqueue(b []byte) bool {
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.send <- b:
		return true
	default:
		log.Printf("sohbet: %s bağlantısı olayları okumuyor; kapatıldı", c.user)
		c.abort()
		return false
	}
}

// Send olayı (JSON) bu bağlantıya gönderir.
func (c *Client) Send(v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return c.enqueue(b)
}

func (c *Client) writer() {
	iv := c.hub.PingInterval
	if iv <= 0 {
		iv = PingInterval
	}
	t := time.NewTicker(iv)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case b := <-c.send:
			if c.sink.WriteText(b) != nil {
				c.abort()
				return
			}
		case <-t.C:
			if c.valid != nil && !c.valid() {
				c.Close(CloseSession, "session")
				return
			}
			if !c.hub.allowed(c.user) {
				c.Close(CloseForbidden, "forbidden")
				return
			}
			if c.sink.Ping() != nil {
				c.abort()
				return
			}
		}
	}
}

func (h *Hub) allowed(u string) bool { return h.Allowed == nil || h.Allowed(u) }

func (h *Hub) snapshot(user string) []*Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	m := h.clients[user]
	out := make([]*Client, 0, len(m))
	for c := range m {
		out = append(out, c)
	}
	return out
}

// Online kullanıcının en az bir açık bağlantısı var mı?
func (h *Hub) Online(user string) bool {
	if h == nil {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients[user]) > 0
}

// Connected verilen kullanıcılardan bağlı olanlar.
func (h *Hub) Connected(users []string) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []string
	for _, u := range users {
		if len(h.clients[u]) > 0 {
			out = append(out, u)
		}
	}
	return out
}

// Users bağlı kullanıcılar.
func (h *Hub) Users() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.clients))
	for u := range h.clients {
		out = append(out, u)
	}
	return out
}

func (h *Hub) anyConnected() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients) > 0
}

// CloseUser kullanıcının bütün bağlantılarını kapatır (askıya alma, silme, izin kaybı).
func (h *Hub) CloseUser(user string, code uint16, reason string) {
	if h == nil {
		return
	}
	for _, c := range h.snapshot(user) {
		c.Close(code, reason)
	}
}

// SendUser olayı kullanıcının bütün bağlantılarına gönderir. Kullanıcının izni
// kalktıysa bağlantıları kapatılır ve olay gönderilmez.
func (h *Hub) SendUser(user string, v any) {
	if h == nil {
		return
	}
	cs := h.snapshot(user)
	if len(cs) == 0 {
		return
	}
	if !h.allowed(user) {
		h.CloseUser(user, CloseForbidden, "forbidden")
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	for _, c := range cs {
		c.enqueue(b)
	}
}

// ToChat olayı sohbetin şu anki üyelerinden bağlı olanlara gönderir (except hariç).
// Üyelik gönderim anında veritabanından okunur.
func (h *Hub) ToChat(ctx context.Context, chatID int64, v any, except string) {
	if h == nil || h.members == nil || !h.anyConnected() {
		return
	}
	members, err := h.members(ctx, chatID)
	if err != nil {
		logErr("üyeler okunamadı (yayın)", err)
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	for _, u := range members {
		if u == except {
			continue
		}
		cs := h.snapshot(u)
		if len(cs) == 0 {
			continue
		}
		if !h.allowed(u) {
			h.CloseUser(u, CloseForbidden, "forbidden")
			continue
		}
		for _, c := range cs {
			c.enqueue(b)
		}
	}
}

// announce kullanıcının güncel çevrimiçi durumunu ortak sohbeti olan bağlı
// kullanıcılara gönderir. Durum gönderim anında okunur (hızlı bağlan/kop sırası
// karışsa da son durum doğru gider).
func (h *Hub) announce(user string) {
	if h.peers == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), broadcastTimeout)
	defer cancel()
	peers, err := h.peers(ctx, user)
	if err != nil {
		logErr("çevrimiçi durumu yayını", err)
		return
	}
	name := user
	if h.name != nil {
		name = h.name(user)
	}
	if name == "" {
		return
	}
	ev := map[string]any{"type": "presence", "username": name, "online": h.Online(user)}
	for _, p := range h.Connected(peers) {
		if p != user {
			h.SendUser(p, ev)
		}
	}
}
