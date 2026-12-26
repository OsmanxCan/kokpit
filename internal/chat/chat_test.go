package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/roles"
)

func TestParseMentions(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"merhaba @ali", []string{"ali"}},
		{"@ali ve @veli.  @ali tekrar", []string{"ali", "veli"}},
		{"cümle sonu @ayse.", []string{"ayse"}},
		{"e-posta ali@ornek.com sayılmaz", nil},
		{"(@zeki) ve @mehmet_1, @a.b-c!", []string{"zeki", "mehmet_1", "a.b-c"}},
		{"@@ali çift", nil},
		{"`@kod` içinde değil ama @dis", []string{"dis"}},
		{"```\n@blok\n```\nsonra @son", []string{"son"}},
		{"kapanmayan `@acik", []string{"acik"}},
		{"Türkçe @çağla sayılmaz (ASCII kullanıcı adları)", nil},
		{"@", nil},
		{"tek @. nokta", nil},
		{"satır\n@yeni", []string{"yeni"}},
	}
	for _, c := range cases {
		if got := ParseMentions(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseMentions(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	members := map[string]string{"ali": "u_ali", "veli": "u_veli"}
	if got := mentionsOf("@ali @yabanci @veli", members); !reflect.DeepEqual(got, []string{"ali", "veli"}) {
		t.Fatalf("mentionsOf: %q", got)
	}
	if got := mentionsOf("", members); got == nil || len(got) != 0 {
		t.Fatalf("mentionsOf empty should be [] not nil: %#v", got)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(3, 10*time.Second)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if !l.Allow("ali") {
			t.Fatalf("hit %d rejected", i)
		}
	}
	if l.Allow("ali") {
		t.Fatal("4th hit allowed")
	}
	if !l.Allow("veli") {
		t.Fatal("other key limited")
	}
	now = now.Add(5 * time.Second)
	if l.Allow("ali") {
		t.Fatal("allowed within window")
	}
	now = now.Add(5*time.Second + time.Millisecond)
	if !l.Allow("ali") {
		t.Fatal("not allowed after window")
	}
	// varsayılan gönderim sınırı: 20 / 10 sn
	s := NewLimiter(SendLimit, SendWindow)
	n := 0
	for i := 0; i < 30; i++ {
		if s.Allow("x") {
			n++
		}
	}
	if n != 20 {
		t.Fatalf("send limit allowed %d", n)
	}
}

func TestDirectKeyAndClean(t *testing.T) {
	if DirectKey("veli", "ali") != "ali|veli" || DirectKey("ali", "veli") != "ali|veli" {
		t.Fatal("direct key not sorted")
	}
	if DirectKey("B", "a") != "B|a" { // ikili sıralama (büyük harf önce)
		t.Fatal("binary order")
	}
	if validUsername("a|b") || validUsername("") || validUsername("a b") || !validUsername("ali.veli-1") {
		t.Fatal("validUsername")
	}
	b, err := cleanBody("  satır\r\nikinci\x00\x07 \u2028")
	if err != nil || b != "satır\nikinci" {
		t.Fatalf("cleanBody: %q %v", b, err)
	}
	if _, err := cleanBody(strings.Repeat("ş", MaxBody)); err != nil {
		t.Fatal("4000 runes rejected")
	}
	if _, err := cleanBody(strings.Repeat("ş", MaxBody+1)); err == nil {
		t.Fatal("4001 runes accepted")
	}
	if likePattern("50%_a!") != "%50!%!_a!!%" {
		t.Fatalf("likePattern: %s", likePattern("50%_a!"))
	}
	if chatLink(3, 9) != "/sohbet?sohbet=3&mesaj=9" {
		t.Fatal(chatLink(3, 9))
	}
}

// ---------- Hub ----------

type fakeSink struct {
	mu     sync.Mutex
	frames []string
	got    chan string
	block  chan struct{} // nil değilse WriteText bu kanal kapanana kadar bekler
	closed chan uint16
	once   sync.Once
}

func newSink() *fakeSink {
	return &fakeSink{got: make(chan string, 1000), closed: make(chan uint16, 1)}
}

func (f *fakeSink) WriteText(p []byte) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	f.frames = append(f.frames, string(p))
	f.mu.Unlock()
	f.got <- string(p)
	return nil
}
func (f *fakeSink) Ping() error { return nil }
func (f *fakeSink) Close(code uint16, reason string) {
	f.once.Do(func() { f.closed <- code })
}
func (f *fakeSink) Abort() { f.once.Do(func() { f.closed <- 0 }) }

func (f *fakeSink) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case s := <-f.got:
		var m map[string]any
		json.Unmarshal([]byte(s), &m)
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("no frame")
		return nil
	}
}

func (f *fakeSink) none(t *testing.T) {
	t.Helper()
	select {
	case s := <-f.got:
		t.Fatalf("unexpected frame %s", s)
	case <-time.After(50 * time.Millisecond):
	}
}

func (f *fakeSink) waitClosed(t *testing.T) uint16 {
	t.Helper()
	select {
	case c := <-f.closed:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("not closed")
		return 0
	}
}

func TestHubRouting(t *testing.T) {
	h := NewHub()
	var mu sync.Mutex
	members := map[int64][]string{1: {"ali", "veli"}, 2: {"ali", "zeki"}}
	allowed := map[string]bool{"ali": true, "veli": true, "zeki": true, "ayse": true}
	h.members = func(ctx context.Context, id int64) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), members[id]...), nil
	}
	h.peers = func(ctx context.Context, u string) ([]string, error) { return nil, nil }
	h.Allowed = func(u string) bool { mu.Lock(); defer mu.Unlock(); return allowed[u] }

	ali1, ali2, veli, zeki, ayse := newSink(), newSink(), newSink(), newSink(), newSink()
	h.Register("ali", ali1, nil)
	h.Register("ali", ali2, nil)
	h.Register("veli", veli, nil)
	h.Register("zeki", zeki, nil)
	h.Register("ayse", ayse, nil)
	if !h.Online("ali") || h.Online("yok") {
		t.Fatal("online")
	}

	ctx := context.Background()
	h.ToChat(ctx, 1, map[string]any{"type": "message.new", "n": 1}, "")
	for _, s := range []*fakeSink{ali1, ali2, veli} {
		if m := s.next(t); m["type"] != "message.new" {
			t.Fatalf("frame %v", m)
		}
	}
	zeki.none(t)
	ayse.none(t)

	// except: yazan kullanıcının bağlantıları hariç
	h.ToChat(ctx, 1, map[string]any{"type": "typing"}, "ali")
	if veli.next(t)["type"] != "typing" {
		t.Fatal("typing")
	}
	ali1.none(t)
	ali2.none(t)

	// üyelik gönderim anında okunur: veli çıkarıldı → hiçbir şey almaz
	mu.Lock()
	members[1] = []string{"ali"}
	mu.Unlock()
	h.ToChat(ctx, 1, map[string]any{"type": "message.new", "n": 2}, "")
	ali1.next(t)
	ali2.next(t)
	veli.none(t)

	// izni kalkan kullanıcı: olay yerine bağlantı kapanır
	mu.Lock()
	allowed["zeki"] = false
	mu.Unlock()
	h.ToChat(ctx, 2, map[string]any{"type": "message.new"}, "")
	ali1.next(t)
	if code := zeki.waitClosed(t); code != CloseForbidden {
		t.Fatalf("zeki close code %d", code)
	}
	zeki.none(t)
	if h.Online("zeki") {
		t.Fatal("zeki still registered")
	}

	// CloseUser bütün bağlantıları kapatır
	h.CloseUser("ali", CloseForbidden, "x")
	ali1.waitClosed(t)
	ali2.waitClosed(t)
	if h.Online("ali") {
		t.Fatal("ali online after CloseUser")
	}
	h.SendUser("ali", map[string]any{"type": "x"})
	ali1.none(t)
}

func TestHubSlowConsumer(t *testing.T) {
	h := NewHub()
	h.QueueSize = 4
	h.members = func(ctx context.Context, id int64) ([]string, error) { return []string{"yavas", "hizli"}, nil }
	slow := newSink()
	slow.block = make(chan struct{})
	defer close(slow.block)
	fast := newSink()
	h.Register("yavas", slow, nil)
	h.Register("hizli", fast, nil)

	done := make(chan struct{})
	go func() {
		for i := 0; i < 20; i++ {
			h.ToChat(context.Background(), 1, map[string]any{"type": "message.new", "i": i}, "")
			time.Sleep(2 * time.Millisecond) // hızlı istemci yetişir; yavaş olan hiç okumaz
		}
		close(done)
	}()
	select {
	case <-done: // yayın yavaş istemci yüzünden bloklanmadı
	case <-time.After(2 * time.Second):
		t.Fatal("broadcast blocked by slow consumer")
	}
	if code := slow.waitClosed(t); code != 0 {
		t.Fatalf("slow consumer should be aborted, got close %d", code)
	}
	if h.Online("yavas") {
		t.Fatal("slow consumer still registered")
	}
	for i := 0; i < 20; i++ {
		fast.next(t)
	}
}

func TestHubPresence(t *testing.T) {
	h := NewHub()
	h.members = func(ctx context.Context, id int64) ([]string, error) { return nil, nil }
	h.peers = func(ctx context.Context, u string) ([]string, error) {
		if u == "ali" {
			return []string{"veli", "zeki"}, nil
		}
		return []string{"ali"}, nil
	}
	veli := newSink()
	h.Register("veli", veli, nil)
	veli.none(t) // ortak sohbetli tek kişi (ali) bağlı değil
	ali := newSink()
	c1 := h.Register("ali", ali, nil)
	if m := veli.next(t); m["type"] != "presence" || m["username"] != "ali" || m["online"] != true {
		t.Fatalf("presence online: %v", m)
	}
	ali.none(t) // kendi durumu kendisine gitmez
	ali2 := newSink()
	c2 := h.Register("ali", ali2, nil) // ikinci sekme: yeni yayın yok
	veli.none(t)
	c1.Close(1000, "")
	veli.none(t) // hâlâ bir bağlantısı var
	c2.Close(1000, "")
	if m := veli.next(t); m["type"] != "presence" || m["username"] != "ali" || m["online"] != false {
		t.Fatalf("presence offline: %v", m)
	}
}

func TestHubValidityCheck(t *testing.T) {
	h := NewHub()
	h.PingInterval = 20 * time.Millisecond
	var mu sync.Mutex
	ok := true
	s := newSink()
	c := h.Register("ali", s, func() bool { mu.Lock(); defer mu.Unlock(); return ok })
	time.Sleep(60 * time.Millisecond)
	select {
	case <-c.Done():
		t.Fatal("closed while valid")
	default:
	}
	mu.Lock()
	ok = false
	mu.Unlock()
	if code := s.waitClosed(t); code != CloseSession {
		t.Fatalf("close code %d", code)
	}
	<-c.Done()
}

func TestHubAcquireCap(t *testing.T) {
	h := NewHub()
	h.MaxPerUser = 2
	r1, ok1 := h.Acquire("ali")
	r2, ok2 := h.Acquire("ali")
	if !ok1 || !ok2 {
		t.Fatal("slots within cap rejected")
	}
	if _, ok := h.Acquire("ali"); ok {
		t.Fatal("slot over cap granted")
	}
	if r, ok := h.Acquire("veli"); !ok {
		t.Fatal("cap is not per user")
	} else {
		r()
	}
	r1()
	r1() // ikinci çağrı etkisiz
	r3, ok := h.Acquire("ali")
	if !ok {
		t.Fatal("released slot not reusable")
	}
	if _, ok := h.Acquire("ali"); ok {
		t.Fatal("double release freed two slots")
	}
	r2()
	r3()
	h.mu.RLock()
	n := len(h.slots)
	h.mu.RUnlock()
	if n != 0 {
		t.Fatalf("slots leaked: %d", n)
	}
	// varsayılan sınır
	h2 := NewHub()
	for i := 0; i < DefaultMaxPerUser; i++ {
		if _, ok := h2.Acquire("ali"); !ok {
			t.Fatalf("default slot %d rejected", i)
		}
	}
	if _, ok := h2.Acquire("ali"); ok {
		t.Fatal("default cap not enforced")
	}
}

// countingBackend veritabanı çağrılarını sayar (hepsi hata döner).
type countingBackend struct {
	mu sync.Mutex
	n  int
}

func (b *countingBackend) Run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	b.mu.Lock()
	b.n++
	b.mu.Unlock()
	return errors.New("db yok")
}
func (b *countingBackend) Notify(ctx context.Context, username, kind, title, body, link string) error {
	return nil
}
func (b *countingBackend) calls() int { b.mu.Lock(); defer b.mu.Unlock(); return b.n }

func TestTypingUserLimit(t *testing.T) {
	b := &countingBackend{}
	s := New(b, nil, nil)
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	s.typingLimit.now, s.typingUserLimit.now = clock, clock
	ali := Actor{Username: "ali", Level: roles.Edit}
	ctx := context.Background()
	// her çerçeve farklı sohbet: sohbet başına sınır aşılmaz ama kullanıcı sınırı aşılır
	for i := int64(1); i <= 50; i++ {
		s.Typing(ctx, ali, i)
	}
	if got := b.calls(); got != typingUserMax {
		t.Fatalf("db queries for 50 typing frames across chats = %d, want %d", got, typingUserMax)
	}
	// başka kullanıcı etkilenmez
	s.Typing(ctx, Actor{Username: "veli", Level: roles.Edit}, 1)
	if got := b.calls(); got != typingUserMax+1 {
		t.Fatalf("other user limited: %d", got)
	}
	// pencere geçince yeniden; sohbet başına sınır hâlâ geçerli
	now = now.Add(typingInterval + time.Millisecond)
	s.Typing(ctx, ali, 100)
	s.Typing(ctx, ali, 100)
	if got := b.calls(); got != typingUserMax+2 {
		t.Fatalf("after window: %d", got)
	}
}
