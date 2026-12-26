package chat

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
)

func TestChatPushMySQL(t *testing.T)    { runChatPush(t, inputFromEnv(t, "KOKPIT_TEST_MYSQL")) }
func TestChatPushPostgres(t *testing.T) { runChatPush(t, inputFromEnv(t, "KOKPIT_TEST_PG")) }

func runChatPush(t *testing.T, in dbconn.Input) {
	e := setup(t, in)
	s := e.s
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	type got struct{ user, title, body, link string }
	var mu sync.Mutex
	var pushes []got
	s.Push = func(user, title, body, link, tag string) {
		mu.Lock()
		pushes = append(pushes, got{user, title, body, link})
		mu.Unlock()
	}
	wait := func(n int) []got {
		t.Helper()
		for i := 0; i < 100; i++ {
			mu.Lock()
			c := len(pushes)
			mu.Unlock()
			if c >= n {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond) // fazladan gönderim olmadığını görmek için
		mu.Lock()
		defer mu.Unlock()
		out := pushes
		pushes = nil
		return out
	}
	ali, veli := Actor{"ali", roles.Edit}, Actor{"veli", roles.Edit}
	d, err := s.Direct(ctx, ali, "veli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(ctx, ali, d.ID, "selam", 0); err != nil {
		t.Fatal(err)
	}
	p := wait(1)
	if len(p) != 1 || p[0].user != "veli" || p[0].title != "Ali Yılmaz" || p[0].body != "selam" {
		t.Fatalf("birebir bildirim: %+v", p)
	}
	// sessize alınmış sohbet: bildirim yok
	muted := true
	if _, err := s.SetPrefs(ctx, veli, d.ID, Prefs{Muted: &muted}); err != nil {
		t.Fatal(err)
	}
	s.Send(ctx, ali, d.ID, "ikinci", 0)
	if p := wait(1); len(p) != 0 {
		t.Fatalf("sessizdeyken bildirim gitti: %+v", p)
	}
	// grup: başlık grup adı, metin "yazar: mesaj"; bahsedilene mesaj bildirimi değil bahsetme gider
	g, err := s.CreateGroup(ctx, ali, GroupInput{Name: "Ekip", Members: []string{"veli", "zeki"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(ctx, ali, g.ID, "toplantı @zeki", 0); err != nil {
		t.Fatal(err)
	}
	p = wait(1)
	if len(p) != 1 || p[0].user != "veli" || p[0].title != "Ekip" || p[0].body != "Ali Yılmaz: toplantı @zeki" {
		t.Fatalf("grup bildirimi: %+v", p)
	}
}
