package server

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/chat"
	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"

	"github.com/OsmanxCan/kokpit/internal/testdb"
)

// Sohbet uçları ve WebSocket gerçek mux üzerinden (gerçek TCP; testte yazılmış
// küçük bir WebSocket istemcisiyle). KOKPIT_TEST_MYSQL / KOKPIT_TEST_PG yoksa
// atlanır; ayrı veritabanı (kp_chat_http) kullanır.

func TestChatRoutesNoWorkspace(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("uye", roles.Member)
	m := e.login("uye")
	if r := e.do("GET", "/api/chats", m, nil); r.Code != 503 {
		t.Fatalf("no workspace: %d %s", r.Code, r.Body)
	}
	rl, _ := e.s.Roles.Create(roles.Input{Name: "Sohbetsiz", Apps: map[string]roles.Level{"notes": roles.Edit}}, e.s.connExists)
	e.addUser("sohbetsiz", rl.ID)
	for _, p := range []string{"/api/chats", "/api/chat/ws", "/api/chats/unread"} {
		if r := e.do("GET", p, e.login("sohbetsiz"), nil); r.Code != 403 || r.errMsg() != msgNoAppAccess {
			t.Fatalf("no chat permission %s: %d %s", p, r.Code, r.Body)
		}
	}
}

func TestChatHTTPMySQL(t *testing.T)    { runChatHTTP(t, "KOKPIT_TEST_MYSQL") }
func TestChatHTTPPostgres(t *testing.T) { runChatHTTP(t, "KOKPIT_TEST_PG") }

func chatTestEnv(t *testing.T, env string) *testEnv {
	dsn := testdb.DSN(t, env)
	if dsn == "" {
		t.Skipf("%s ayarlı değil", env)
	}
	u, _ := url.Parse(dsn)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	engine := "mariadb"
	if strings.HasPrefix(u.Scheme, "postgres") {
		engine = "postgres"
	}
	pg := engine == "postgres"
	in := dbconn.Input{Name: "chat http", Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw,
		Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
	p, _ := dbconn.Normalize(in)
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	const wsDB = "kp_chat_http"
	drop, create := "DROP DATABASE IF EXISTS "+wsDB, "CREATE DATABASE "+wsDB+" CHARACTER SET utf8mb4"
	if pg {
		drop, create = drop+" WITH (FORCE)", "CREATE DATABASE "+wsDB
	}
	if _, err := admin.Exec(drop); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(create); err != nil {
		t.Fatal(err)
	}
	in.Database = wsDB
	e := newTestEnv(t)
	t.Cleanup(func() { e.s.DB.Close(); admin.Exec(drop) })
	c, err := e.s.DB.St.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	e.s.WS = workspace.New(e.s.DB.St, e.s.DB.Pools, e.s.set)
	e.s.WS.SetUserDirectory(func() map[string]string { return nil }) // boş veritabanı: taşınacak veri yok
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := e.s.WS.Setup(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.WS.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	e.s.Att = nil
	e.h = e.s.Handler()
	return e
}

// ---------- küçük WebSocket istemcisi ----------

type wsClient struct {
	t      *testing.T
	c      net.Conn
	frames chan map[string]any
	closed chan struct{}
}

// dialWS el sıkışmayı yapar; başarısızsa HTTP durum kodunu döner.
func dialWS(t *testing.T, srv *httptest.Server, cookie, origin string) (*wsClient, int) {
	t.Helper()
	u, _ := url.Parse(srv.URL)
	c, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 16)
	rand.Read(key)
	if origin == "" {
		origin = "http://" + u.Host
	}
	req := "GET /api/chat/ws HTTP/1.1\r\nHost: " + u.Host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + base64.StdEncoding.EncodeToString(key) + "\r\nOrigin: " + origin + "\r\n"
	if cookie != "" {
		req += "Cookie: " + cookieName + "=" + cookie + "\r\n"
	}
	if _, err := c.Write([]byte(req + "\r\n")); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		c.Close()
		return nil, resp.StatusCode
	}
	w := &wsClient{t: t, c: c, frames: make(chan map[string]any, 256), closed: make(chan struct{})}
	go w.readLoop(br)
	t.Cleanup(func() { c.Close() })
	return w, 101
}

func (w *wsClient) readLoop(br *bufio.Reader) {
	defer close(w.closed)
	for {
		var h [2]byte
		if _, err := io.ReadFull(br, h[:]); err != nil {
			return
		}
		op := h[0] & 0x0f
		n := uint64(h[1] & 0x7f)
		switch n {
		case 126:
			var b [2]byte
			io.ReadFull(br, b[:])
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			io.ReadFull(br, b[:])
			n = binary.BigEndian.Uint64(b[:])
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(br, p); err != nil {
			return
		}
		switch op {
		case 0x8: // kapatma
			return
		case 0x9: // ping → pong
			w.write(0xA, p)
		case 0x1:
			var m map[string]any
			if json.Unmarshal(p, &m) == nil {
				w.frames <- m
			}
		}
	}
}

func (w *wsClient) write(op byte, p []byte) {
	h := []byte{0x80 | op}
	switch n := len(p); {
	case n < 126:
		h = append(h, 0x80|byte(n))
	default:
		h = append(h, 0x80|126, byte(n>>8), byte(n))
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	h = append(h, mask...)
	b := make([]byte, len(p))
	for i := range p {
		b[i] = p[i] ^ mask[i%4]
	}
	w.c.Write(append(h, b...))
}

func (w *wsClient) send(v any) {
	b, _ := json.Marshal(v)
	w.write(0x1, b)
}

// expect typ türünde bir olay gelene kadar bekler (presence gibi diğerleri atlanır).
func (w *wsClient) expect(typ string) map[string]any {
	w.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m := <-w.frames:
			if m["type"] == typ {
				return m
			}
		case <-deadline:
			w.t.Fatalf("no %q event", typ)
			return nil
		case <-w.closed:
			w.t.Fatalf("connection closed while waiting for %q", typ)
			return nil
		}
	}
}

// next presence dışındaki ilk olay.
func (w *wsClient) next() map[string]any {
	w.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m := <-w.frames:
			if m["type"] != "presence" {
				return m
			}
		case <-deadline:
			w.t.Fatal("no event")
			return nil
		}
	}
}

// none süre boyunca (presence dışında) hiçbir olay gelmediğini doğrular.
func (w *wsClient) none(d time.Duration) {
	w.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case m := <-w.frames:
			if m["type"] != "presence" {
				w.t.Fatalf("unexpected event %v", m)
			}
		case <-deadline:
			return
		}
	}
}

func (w *wsClient) waitClosed() {
	w.t.Helper()
	select {
	case <-w.closed:
	case <-time.After(3 * time.Second):
		w.t.Fatal("socket not closed")
	}
}

func num(v any) int64 {
	f, _ := v.(float64)
	return int64(f)
}

func runChatHTTP(t *testing.T, env string) {
	e := chatTestEnv(t, env)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	e.addUser("yonetici", roles.Admin)
	for _, u := range []string{"ali", "veli", "zeki"} {
		e.addUser(u, roles.Member)
	}
	okur, _ := e.s.Roles.Create(roles.Input{Name: "Sohbet okuru", Apps: map[string]roles.Level{"chat": roles.View}}, e.s.connExists)
	e.addUser("okur", okur.ID)
	tok := map[string]string{}
	for _, u := range []string{"yonetici", "ali", "veli", "zeki", "okur"} {
		tok[u] = e.login(u)
	}
	do := func(user, method, path string, body any) resp { return e.do(method, path, tok[user], body) }
	must := func(r resp, code int, what string) resp {
		t.Helper()
		if r.Code != code {
			t.Fatalf("%s → %d %s (want %d)", what, r.Code, r.Body, code)
		}
		return r
	}

	// ---- REST: grup, izinler ----
	var g chat.Chat
	must(do("ali", "POST", "/api/chats/groups", map[string]any{"name": "Ekip", "members": []string{"veli", "zeki", "okur"}}), 200, "create group").json(&g)
	if g.MyRole != "admin" || len(g.Members) != 4 {
		t.Fatalf("group: %+v", g)
	}
	gid := strconv.FormatInt(g.ID, 10)
	must(do("okur", "POST", "/api/chats/"+gid+"/messages", map[string]any{"body": "x"}), 403, "view level send")
	must(do("okur", "POST", "/api/chats/direct", map[string]any{"username": "ali"}), 403, "view level direct")
	must(do("okur", "GET", "/api/chats/"+gid+"/messages", nil), 200, "view level read")
	must(do("yonetici", "GET", "/api/chats/"+gid, nil), 404, "admin reads foreign chat")
	must(do("yonetici", "GET", "/api/chats/"+gid+"/messages", nil), 404, "admin reads foreign messages")
	must(do("veli", "PATCH", "/api/chats/"+gid, map[string]any{"name": "x"}), 403, "member renames")
	must(do("ali", "GET", "/api/chats/abc", nil), 404, "bad id")

	// ---- WebSocket ----
	if _, code := dialWS(t, srv, "", ""); code != 401 {
		t.Fatalf("ws without session → %d", code)
	}
	if _, code := dialWS(t, srv, tok["ali"], "https://kotu.example"); code != 403 {
		t.Fatalf("ws foreign origin → %d", code)
	}
	wa, _ := dialWS(t, srv, tok["ali"], "")
	if m := wa.expect("hello"); m["user"] != "ali" {
		t.Fatalf("hello: %v", m)
	}
	wv, _ := dialWS(t, srv, tok["veli"], "")
	wv.expect("hello")
	wz, _ := dialWS(t, srv, tok["zeki"], "")
	wz.expect("hello")
	wo, _ := dialWS(t, srv, tok["okur"], "") // görüntüleme yetkisi bağlanabilir
	wo.expect("hello")

	// kullanıcı başına bağlantı sınırı: fazlası yükseltilmeden 429; kapanan yer geri verilir
	e.s.Chat.Hub.MaxPerUser = 2
	wz2, code := dialWS(t, srv, tok["zeki"], "")
	if code != 101 {
		t.Fatalf("2nd zeki socket → %d", code)
	}
	wz2.expect("hello")
	if _, code := dialWS(t, srv, tok["zeki"], ""); code != 429 {
		t.Fatalf("over per-user socket cap → %d", code)
	}
	if _, code := dialWS(t, srv, tok["veli"], ""); code != 101 { // sınır kullanıcı başına
		t.Fatalf("other user blocked by zeki's cap → %d", code)
	}
	wz2.c.Close()
	for deadline := time.Now().Add(2 * time.Second); ; {
		w3, code := dialWS(t, srv, tok["zeki"], "")
		if code == 101 {
			w3.c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slot not released after close → %d", code)
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.s.Chat.Hub.MaxPerUser = 0

	// mesaj herkese
	var m1 chat.Message
	must(do("ali", "POST", "/api/chats/"+gid+"/messages", map[string]any{"body": "Merhaba @veli"}), 200, "send").json(&m1)
	for _, w := range []*wsClient{wa, wv, wz, wo} {
		ev := w.expect("message.new")
		msg := ev["message"].(map[string]any)
		if num(msg["id"]) != m1.ID || msg["body"] != "Merhaba @veli" || num(msg["chatId"]) != g.ID {
			t.Fatalf("message.new: %v", ev)
		}
	}
	// yazıyor: sadece diğerlerine; görüntüleme yetkisi yazıyor gönderemez; ping → pong
	wv.send(map[string]any{"type": "typing", "chatId": g.ID})
	if ev := wa.expect("typing"); ev["username"] != "veli" || num(ev["chatId"]) != g.ID || ev["displayName"] != "veli" {
		t.Fatalf("typing: %v", ev)
	}
	wz.expect("typing")
	wv.send(map[string]any{"type": "ping"})
	if m := wv.next(); m["type"] != "pong" { // veli kendi yazıyor olayını almaz: ilk olay pong
		t.Fatalf("want pong, got %v", m)
	}
	wv.send(map[string]any{"type": "typing", "chatId": g.ID}) // hız sınırı: 2 sn içinde ikinci kez dağıtılmaz
	wo.send(map[string]any{"type": "typing", "chatId": g.ID})
	wv.send(map[string]any{"type": "typing", "chatId": 999999}) // üyesi olmadığı sohbet
	wa.none(300 * time.Millisecond)
	wv.none(100 * time.Millisecond)

	// okundu
	must(do("veli", "POST", "/api/chats/"+gid+"/read", map[string]any{"lastId": m1.ID}), 200, "read")
	if ev := wa.expect("read"); ev["username"] != "veli" || num(ev["lastId"]) != m1.ID {
		t.Fatalf("read: %v", ev)
	}
	var unread struct {
		Total int            `json:"total"`
		Chats map[string]int `json:"chats"`
	}
	must(do("zeki", "GET", "/api/chats/unread", nil), 200, "unread").json(&unread)
	if unread.Total != 1 || unread.Chats[gid] != 1 {
		t.Fatalf("unread: %+v", unread)
	}

	// düzenleme ve ek: message.updated; silme: message.deleted
	must(do("veli", "PATCH", "/api/chats/"+gid+"/messages/"+strconv.FormatInt(m1.ID, 10), map[string]any{"body": "x"}), 403, "edit other's")
	must(do("ali", "PATCH", "/api/chats/"+gid+"/messages/"+strconv.FormatInt(m1.ID, 10), map[string]any{"body": "Düzenlendi"}), 200, "edit")
	if ev := wv.expect("message.updated"); ev["message"].(map[string]any)["body"] != "Düzenlendi" {
		t.Fatalf("updated: %v", ev)
	}
	var fm chat.Message
	must(do("ali", "POST", "/api/chats/"+gid+"/messages", map[string]any{"body": ""}), 200, "file message").json(&fm)
	wv.expect("message.new")
	must(e.do("POST", "/api/attachments?kind=chat&ref="+strconv.FormatInt(fm.ID, 10), tok["veli"], multipartFile(t, "file", "a.txt", []byte("merhaba"))), 403, "upload to other's message")
	must(e.do("POST", "/api/attachments?kind=chat&ref="+strconv.FormatInt(fm.ID, 10), tok["ali"], multipartFile(t, "file", "a.txt", []byte("merhaba"))), 200, "upload")
	ev := wv.expect("message.updated")
	atts := ev["message"].(map[string]any)["attachments"].([]any)
	if len(atts) != 1 || atts[0].(map[string]any)["filename"] != "a.txt" {
		t.Fatalf("attachment event: %v", ev)
	}
	attURL := atts[0].(map[string]any)["url"].(string)
	must(do("zeki", "GET", attURL, nil), 200, "member downloads attachment")
	must(do("yonetici", "GET", attURL, nil), 404, "non-member downloads attachment")
	must(do("ali", "DELETE", "/api/chats/"+gid+"/messages/"+strconv.FormatInt(fm.ID, 10), nil), 200, "delete")
	if ev := wz.expect("message.deleted"); num(ev["id"]) != fm.ID || num(ev["chatId"]) != g.ID {
		t.Fatalf("deleted: %v", ev)
	}
	must(do("zeki", "GET", attURL, nil), 404, "attachment of deleted message")

	// ---- çıkarılan üye: chat.removed, sonra hiçbir olay ve geçmişe erişim yok ----
	must(do("ali", "PUT", "/api/chats/"+gid+"/members", map[string]any{"remove": []string{"zeki"}}), 200, "remove zeki")
	if ev := wz.expect("chat.removed"); num(ev["chatId"]) != g.ID {
		t.Fatalf("chat.removed: %v", ev)
	}
	if ev := wv.expect("chat.updated"); len(ev["chat"].(map[string]any)["members"].([]any)) != 3 {
		t.Fatalf("chat.updated: %v", ev)
	}
	var m2 chat.Message
	must(do("ali", "POST", "/api/chats/"+gid+"/messages", map[string]any{"body": "zeki yokken"}), 200, "send after removal").json(&m2)
	for {
		ev := wv.expect("message.new")
		if num(ev["message"].(map[string]any)["id"]) == m2.ID {
			break
		}
	}
	wz.none(400 * time.Millisecond)
	must(do("zeki", "GET", "/api/chats/"+gid+"/messages", nil), 404, "removed member history")
	var found []chat.SearchResult
	must(do("zeki", "GET", "/api/chat/search?q=Merhaba", nil), 200, "removed member search").json(&found)
	if len(found) != 0 {
		t.Fatalf("removed member found: %+v", found)
	}

	// ---- yeniden bağlanınca kaçanlar: after= ----
	wv.c.Close()
	wv.waitClosed()
	time.Sleep(50 * time.Millisecond)
	var m3, m4 chat.Message
	must(do("ali", "POST", "/api/chats/"+gid+"/messages", map[string]any{"body": "kaçan 1"}), 200, "missed 1").json(&m3)
	must(do("ali", "POST", "/api/chats/"+gid+"/messages", map[string]any{"body": "kaçan 2"}), 200, "missed 2").json(&m4)
	var page chat.Page
	must(do("veli", "GET", "/api/chats/"+gid+"/messages?after="+strconv.FormatInt(m2.ID, 10), nil), 200, "catch up").json(&page)
	if len(page.Messages) != 2 || page.Messages[0].ID != m3.ID || page.Messages[1].ID != m4.ID || page.HasMore {
		t.Fatalf("catch-up: %+v", page)
	}
	wv2, _ := dialWS(t, srv, tok["veli"], "")
	wv2.expect("hello")

	// arama ve liste
	must(do("veli", "GET", "/api/chat/search?q=ka%C3%A7an&chat="+gid, nil), 200, "search").json(&found)
	if len(found) != 2 || found[0].Message.ID != m4.ID || found[0].Chat.Name != "Ekip" {
		t.Fatalf("search: %+v", found)
	}
	var list []chat.Chat
	must(do("veli", "GET", "/api/chats", nil), 200, "list").json(&list)
	if len(list) != 1 || list[0].ID != g.ID || list[0].LastMessage == nil || list[0].LastMessage.ID != m4.ID {
		t.Fatalf("list: %+v", list)
	}
	// birebir ve tercihler
	var d chat.Chat
	must(do("ali", "POST", "/api/chats/direct", map[string]any{"username": "veli"}), 200, "direct").json(&d)
	if ev := wv2.expect("chat.updated"); num(ev["chat"].(map[string]any)["id"]) != d.ID {
		t.Fatalf("direct created event: %v", ev)
	}
	must(do("veli", "PUT", "/api/chats/"+strconv.FormatInt(d.ID, 10)+"/prefs", map[string]any{"hidden": true, "muted": true}), 200, "prefs")
	must(do("veli", "POST", "/api/chats/"+strconv.FormatInt(d.ID, 10)+"/leave", nil), 400, "leave direct")
	must(do("ali", "PUT", "/api/chats/"+gid+"/members/veli", map[string]any{"role": "admin"}), 200, "promote")
	must(do("ali", "PUT", "/api/chats/"+gid+"/members/veli", map[string]any{"role": "boss"}), 400, "bad role")
	must(do("ali", "POST", "/api/chats/"+gid+"/leave", nil), 200, "leave group")
	wa.expect("chat.removed")

	// ---- askıya alınan kullanıcının bağlantıları hemen kapanır ----
	must(do("yonetici", "PUT", "/api/users/veli", map[string]any{"status": "suspended"}), 200, "suspend")
	wv2.waitClosed()
	// rolü Sohbet'i kapsamayan kullanıcıya çevrilen okurun bağlantısı da kapanır
	if r := do("yonetici", "PUT", "/api/roles/"+okur.ID, map[string]any{"name": "Sohbet okuru", "apps": map[string]roles.Level{"notes": roles.View}}); r.Code != 200 {
		t.Fatalf("role update: %d %s", r.Code, r.Body)
	}
	wo.waitClosed()
	// silinen kullanıcı
	must(do("yonetici", "DELETE", "/api/users/zeki", nil), 200, "delete user")
	wz.waitClosed()
	if e.s.Chat.Hub.Online("zeki") || e.s.Chat.Hub.Online("veli") {
		t.Fatal("closed users still online")
	}
}
