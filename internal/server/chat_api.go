package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/OsmanxCan/kokpit/internal/chat"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/wsock"
)

// chatRoutes Sohbet uygulaması (sözleşme: chat-api). Bütün rotalar chat ≥ view;
// üyelik ve düzenleme yetkisi kontrolleri internal/chat'te, SQL içinde yapılır.
// Kimse (Yönetici dahil) üyesi olmadığı sohbeti okuyamaz.
func (s *Server) chatRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	_ = a // oturum sarmalayıcısı requireApp içinde
	svc := s.chatService()
	v := func(h http.HandlerFunc) http.HandlerFunc { return s.requireApp(roles.AppChat, roles.View, h) }

	mux.HandleFunc("GET /api/chats", v(s.handleChats))
	mux.HandleFunc("GET /api/chats/unread", v(s.handleChatsUnread))
	mux.HandleFunc("POST /api/chats/direct", v(s.handleChatDirect))
	mux.HandleFunc("POST /api/chats/groups", v(s.handleChatGroup))
	mux.HandleFunc("GET /api/chats/{id}", v(s.handleChatGet))
	mux.HandleFunc("PATCH /api/chats/{id}", v(s.handleChatRename))
	mux.HandleFunc("PUT /api/chats/{id}/members", v(s.handleChatMembers))
	mux.HandleFunc("PUT /api/chats/{id}/members/{username}", v(s.handleChatMemberRole))
	mux.HandleFunc("POST /api/chats/{id}/leave", v(s.handleChatLeave))
	mux.HandleFunc("PUT /api/chats/{id}/prefs", v(s.handleChatPrefs))
	mux.HandleFunc("GET /api/chats/{id}/messages", v(s.handleChatMessages))
	mux.HandleFunc("POST /api/chats/{id}/messages", v(s.handleChatSend))
	mux.HandleFunc("PATCH /api/chats/{id}/messages/{mid}", v(s.handleChatEdit))
	mux.HandleFunc("DELETE /api/chats/{id}/messages/{mid}", v(s.handleChatDelete))
	mux.HandleFunc("POST /api/chats/{id}/read", v(s.handleChatRead))
	mux.HandleFunc("GET /api/chat/search", v(s.handleChatSearch))
	mux.HandleFunc("GET /api/chat/ws", v(s.handleChatWS))

	// mesaj ekleri: okuma = sohbet üyesi; yükleme/silme = mesajın yazarı, 10 dakika içinde
	s.attStore().Register(chat.AttachmentKind, func(ctx context.Context, user string, role roles.Role, refID int64, write bool) error {
		return svc.AuthorizeAttachment(ctx, user, role.Level(roles.AppChat), refID, write)
	})
}

const chatTimeout = 10 * time.Second

// chatService uygulama boyunca tek Sohbet servisi (Hub bellekte). Çalışma alanı
// veya ek deposu değişmişse (testler) yeniden kurulur.
func (s *Server) chatService() *chat.Service {
	att := s.attStore()
	if s.Chat == nil || s.Chat.B != chat.Backend(s.WS) || s.Chat.Att != chat.Attachments(att) {
		svc := chat.New(s.WS, att, s.chatUser)
		svc.Names = s.users()
		svc.Online = s.sessionOnline()
		svc.Hub.Allowed = s.chatAllowed
		if s.Push != nil {
			svc.Push = func(user, title, body, link, tag string) { s.PushUser(user, title, body, link, tag, true) }
		}
		s.Chat = svc
	}
	return s.Chat
}

// sessionOnline oturuma dayalı çevrimiçi bilgisi (kullanıcı kimliğiyle); oturum listesi
// 2 saniye önbelleklenir (sohbet listesinde her üye için ayrı ayrı taranmasın).
func (s *Server) sessionOnline() func(string) bool {
	var mu sync.Mutex
	var at time.Time
	var seen map[string]int64
	return func(id string) bool {
		u, ok := s.st.UserByID(id)
		if !ok {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		if seen == nil || time.Since(at) > 2*time.Second {
			seen, at = s.st.LastSeen(), time.Now()
		}
		return isOnline(seen[u.Username])
	}
}

// chatUser kimliği verilen kullanıcının görünen adı, profil fotoğrafı ve sohbete
// eklenebilirliği (aktif + chat ≥ view).
func (s *Server) chatUser(id string) (chat.User, bool) {
	u, ok := s.st.UserByID(id)
	if !ok {
		return chat.User{}, false
	}
	eligible := u.Status == store.StatusActive && s.Roles.Resolve(u.Role).Can(roles.AppChat, roles.View)
	return chat.User{DisplayName: u.DisplayName, Avatar: u.Avatar, Eligible: eligible}, true
}

// chatAllowed kullanıcı şu anda Sohbet'i kullanabilir mi? (Hub her olayda ve
// periyodik olarak sorar; hayırsa bağlantıları kapatılır.)
// Hub kullanıcıları kimlikle tutar.
func (s *Server) chatAllowed(id string) bool {
	u, ok := s.st.UserByID(id)
	if !ok || u.Status != store.StatusActive {
		return false
	}
	rl := s.Roles.Resolve(u.Role)
	return rl.Can(roles.AppChat, roles.View) && (rl.IsAdmin() || s.workspaceEnabled())
}

// chatRecheck kullanıcı askıya alınınca, silinince veya rolü değişince açık
// Sohbet bağlantılarını hemen kapatır (izni kalktıysa).
func (s *Server) chatRecheck(id string) {
	if s.Chat != nil && id != "" && !s.chatAllowed(id) {
		s.Chat.Hub.CloseUser(id, chat.CloseForbidden, "forbidden")
	}
}

// chatRecheckAll bağlı bütün kullanıcıları yeniden denetler (rol değişince).
func (s *Server) chatRecheckAll() {
	if s.Chat == nil {
		return
	}
	for _, u := range s.Chat.Hub.Users() {
		s.chatRecheck(u)
	}
}

func chatActor(r *http.Request) chat.Actor {
	si := sess(r)
	return chat.Actor{Username: si.UserID, Level: si.Role.Level(roles.AppChat)}
}

func chatCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), chatTimeout)
}

// chatErr kullanıcı hataları olduğu gibi; veritabanı ayrıntısı gizlenir.
func chatErr(w http.ResponseWriter, err error) {
	if !chat.IsUserError(err) && !errors.Is(err, context.DeadlineExceeded) {
		log.Printf("sohbet: %v", err)
		writeErr(w, http.StatusInternalServerError, "Veritabanı hatası; işlem yapılamadı")
		return
	}
	wsErr(w, err)
}

func chatPathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 404, "Bulunamadı")
		return 0, false
	}
	return id, true
}

func queryID(r *http.Request, name string) int64 {
	v, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

const chatJSONLimit = 64 << 10

func (s *Server) handleChats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := chatCtx(r)
	defer cancel()
	list, err := s.chatService().List(ctx, chatActor(r))
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleChatsUnread(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := chatCtx(r)
	defer cancel()
	u, err := s.chatService().UnreadSummary(ctx, chatActor(r))
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, u)
}

func (s *Server) handleChatDirect(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
	}
	if !readJSONLimit(w, r, &in, chatJSONLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	c, err := s.chatService().Direct(ctx, chatActor(r), in.Username)
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleChatGroup(w http.ResponseWriter, r *http.Request) {
	var in chat.GroupInput
	if !readJSONLimit(w, r, &in, chatJSONLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	c, err := s.chatService().CreateGroup(ctx, chatActor(r), in)
	if err != nil {
		chatErr(w, err)
		return
	}
	s.st.Audit(sess(r).Username, clientIP(r), "sohbet grubu oluştur", c.Name, true, "#"+strconv.FormatInt(c.ID, 10))
	writeJSON(w, c)
}

func (s *Server) handleChatGet(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	c, err := s.chatService().Get(ctx, chatActor(r), id)
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleChatRename(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Name *string `json:"name"`
	}
	if !readJSONLimit(w, r, &in, chatJSONLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	svc := s.chatService()
	var c *chat.Chat
	var err error
	if in.Name == nil {
		c, err = svc.Get(ctx, chatActor(r), id)
	} else {
		c, err = svc.Rename(ctx, chatActor(r), id, *in.Name)
	}
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleChatMembers(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	var in chat.MembersInput
	if !readJSONLimit(w, r, &in, chatJSONLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	c, err := s.chatService().SetMembers(ctx, chatActor(r), id, in)
	if err != nil {
		chatErr(w, err)
		return
	}
	s.st.Audit(sess(r).Username, clientIP(r), "sohbet üyeleri", "#"+strconv.FormatInt(id, 10), true,
		"+"+strconv.Itoa(len(in.Add))+" -"+strconv.Itoa(len(in.Remove)))
	if c == nil { // kendini çıkardı
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleChatMemberRole(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !readJSONLimit(w, r, &in, chatJSONLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	c, err := s.chatService().SetRole(ctx, chatActor(r), id, r.PathValue("username"), in.Role)
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleChatLeave(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	if err := s.chatService().Leave(ctx, chatActor(r), id); err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleChatPrefs(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	var in chat.Prefs
	if !readJSONLimit(w, r, &in, chatJSONLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	c, err := s.chatService().SetPrefs(ctx, chatActor(r), id, in)
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleChatMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	ctx, cancel := chatCtx(r)
	defer cancel()
	p, err := s.chatService().Messages(ctx, chatActor(r), id, queryID(r, "before"), queryID(r, "after"), limit)
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, p)
}

const chatBodyLimit = 64 << 10 // 4000 karakter + JSON kaçışları

func (s *Server) handleChatSend(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		Body    string `json:"body"`
		ReplyTo int64  `json:"replyTo"`
	}
	if !readJSONLimit(w, r, &in, chatBodyLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	m, err := s.chatService().Send(ctx, chatActor(r), id, in.Body, in.ReplyTo)
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, m)
}

func (s *Server) handleChatEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	mid, ok := chatPathID(w, r, "mid")
	if !ok {
		return
	}
	var in struct {
		Body string `json:"body"`
	}
	if !readJSONLimit(w, r, &in, chatBodyLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	m, err := s.chatService().Edit(ctx, chatActor(r), id, mid, in.Body)
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, m)
}

func (s *Server) handleChatDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	mid, ok := chatPathID(w, r, "mid")
	if !ok {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	if err := s.chatService().Delete(ctx, chatActor(r), id, mid); err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleChatRead(w http.ResponseWriter, r *http.Request) {
	id, ok := chatPathID(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		LastID int64 `json:"lastId"`
	}
	if !readJSONLimit(w, r, &in, chatJSONLimit) {
		return
	}
	ctx, cancel := chatCtx(r)
	defer cancel()
	if err := s.chatService().MarkRead(ctx, chatActor(r), id, in.LastID); err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleChatSearch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := chatCtx(r)
	defer cancel()
	res, err := s.chatService().Search(ctx, chatActor(r), r.URL.Query().Get("q"), queryID(r, "chat"))
	if err != nil {
		chatErr(w, err)
		return
	}
	writeJSON(w, res)
}

// chatAttached sohbet mesajına ek yüklenince message.updated yayınlar.
func (s *Server) chatAttached(kind string, ref int64) {
	if kind == chat.AttachmentKind && s.Chat != nil {
		s.Chat.AttachmentChanged(context.Background(), ref)
	}
}

// chatLevel kullanıcının şu anki chat seviyesi (WebSocket mesajları için; rol değişmiş olabilir).
func (s *Server) chatLevel(id string) roles.Level {
	if !s.chatAllowed(id) {
		return roles.None
	}
	u, _ := s.st.UserByID(id)
	return s.Roles.Resolve(u.Role).Level(roles.AppChat)
}

// handleChatWS gerçek zamanlı olaylar (WebSocket). Origin, Host ile aynı olmalı
// (wsock.Upgrade). Oturum her ping aralığında yeniden doğrulanır; 75 sn hiçbir
// çerçeve gelmezse bağlantı kapanır. Kullanıcı başına aynı anda en fazla
// chat.DefaultMaxPerUser bağlantı açılabilir; fazlası yükseltilmeden 429 alır.
func (s *Server) handleChatWS(w http.ResponseWriter, r *http.Request) {
	svc := s.chatService()
	user, name := sess(r).UserID, sess(r).Username
	release, ok := svc.Hub.Acquire(user)
	if !ok {
		writeErr(w, 429, "Çok fazla açık sohbet bağlantısı")
		return
	}
	defer release()
	conn, err := wsock.Upgrade(w, r)
	if err != nil {
		return
	}
	conn.MaxMessage = 4 << 10
	conn.ReadIdle = chat.IdleTimeout
	conn.WriteTimeout = 10 * time.Second
	valid := func() bool {
		si, ok := s.session(r)
		return ok && si.UserID == user && si.Role.Can(roles.AppChat, roles.View)
	}
	c := svc.Hub.Register(user, conn, valid)
	c.Send(map[string]any{"type": "hello", "user": name})
	for {
		op, data, err := conn.Read()
		if err != nil {
			break
		}
		select {
		case <-c.Done():
			conn.Abort()
			return
		default:
		}
		if op != 1 {
			continue
		}
		var m struct {
			Type   string `json:"type"`
			ChatID int64  `json:"chatId"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.Type {
		case "ping":
			c.Send(map[string]any{"type": "pong"})
		case "typing":
			svc.Typing(context.Background(), chat.Actor{Username: user, Level: s.chatLevel(user)}, m.ChatID)
		}
	}
	c.Close(1000, "")
}
