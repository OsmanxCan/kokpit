package chat

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// Attachment mesaj eki (API biçimi).
type Attachment struct {
	ID       int64  `json:"id"`
	Filename string `json:"filename"`
	Mime     string `json:"mime"`
	Size     int64  `json:"size"`
	URL      string `json:"url"`
}

// ReplyRef yanıtlanan mesajın özeti.
type ReplyRef struct {
	ID         int64  `json:"id"`
	Author     string `json:"author"`
	AuthorName string `json:"authorName"`
	Body       string `json:"body"`
	Deleted    bool   `json:"deleted"`
}

// Message mesaj (API biçimi). Silinmiş mesajın gövdesi boştur ("Bu mesaj silindi"
// arayüzde gösterilir), ekleri ve bahsetmeleri yoktur.
type Message struct {
	ID         int64     `json:"id"`
	ChatID     int64     `json:"chatId"`
	Author     string    `json:"author"`
	AuthorName string    `json:"authorName"`
	Kind       string    `json:"kind"`
	Body       string    `json:"body"`
	ReplyTo    *ReplyRef `json:"replyTo,omitempty"`
	CreatedAt  int64     `json:"createdAt"`
	EditedAt   *int64    `json:"editedAt,omitempty"`
	// SentAt telefonda internetsiz yazılıp sonradan gelen mesajın yazılma zamanı (Unix saniyesi).
	SentAt      *int64       `json:"sentAt,omitempty"`
	Deleted     bool         `json:"deleted"`
	Attachments []Attachment `json:"attachments"`
	Mentions    []string     `json:"mentions"`

	replyID    int64
	authorID   string            // yazarın kullanıcı kimliği
	mentionIDs map[string]string // bahsedilen kullanıcı adı → kimlik (bildirimler için)
}

// Page GET messages yanıtı (eskiden yeniye).
type Page struct {
	Messages []Message `json:"messages"`
	HasMore  bool      `json:"hasMore"`
}

// SearchResult arama sonucu.
type SearchResult struct {
	Message Message `json:"message"`
	Chat    ChatRef `json:"chat"`
}

const msgCols = "id, chat_id, author, kind, body, reply_to, created_at, edited_at, deleted_at"

func scanMessage(sc interface{ Scan(...any) error }) (*Message, error) {
	var m Message
	var reply, edited, deleted sql.NullInt64
	if err := sc.Scan(&m.ID, &m.ChatID, &m.Author, &m.Kind, &m.Body, &reply, &m.CreatedAt, &edited, &deleted); err != nil {
		return nil, err
	}
	m.replyID, m.authorID = reply.Int64, m.Author
	m.EditedAt = ptrInt(edited)
	m.Deleted = deleted.Valid
	if m.Deleted {
		m.Body = deletedBody
	}
	m.Attachments = []Attachment{}
	m.Mentions = []string{}
	return &m, nil
}

func (c q) messages(query string, args ...any) ([]*Message, error) {
	rows, err := c.query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// fill eklerini, yanıt özetlerini, yazar adlarını ve bahsetmeleri doldurur.
// members bilinen sohbet üyeleri; eksik sohbetler sorgulanır.
func (s *Service) fill(c q, msgs []*Message, members map[int64][]Member) error {
	if len(msgs) == 0 {
		return nil
	}
	if members == nil {
		members = map[int64][]Member{}
	}
	var missing []int64
	seenChat := map[int64]bool{}
	byID := map[int64]*Message{}
	var live, replies []int64
	for _, m := range msgs {
		if _, ok := members[m.ChatID]; !ok && !seenChat[m.ChatID] {
			seenChat[m.ChatID] = true
			missing = append(missing, m.ChatID)
		}
		byID[m.ID] = m
		if !m.Deleted && m.Kind == MsgText {
			live = append(live, m.ID)
		}
		if m.replyID > 0 {
			replies = append(replies, m.replyID)
		}
	}
	if len(missing) > 0 {
		more, err := s.membersOf(c, missing)
		if err != nil {
			return err
		}
		for _, id := range missing {
			members[id] = more[id]
		}
	}
	if len(live) > 0 {
		sent, err := meshRows(c, live)
		if err != nil {
			return err
		}
		for id, x := range sent {
			if at := x.sentAt / 1000; byID[id].CreatedAt-at > 60 { // hemen gelen mesajda gösterme
				byID[id].SentAt = &at
			}
		}
	}
	if len(live) > 0 {
		rows, err := c.query("SELECT id, ref_id, filename, mime, size FROM kokpit_attachments WHERE kind = ? AND ref_id IN ("+placeholders(len(live))+") ORDER BY created_at, id",
			append([]any{AttachmentKind}, idArgs(live)...)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var a Attachment
			var ref int64
			if err := rows.Scan(&a.ID, &ref, &a.Filename, &a.Mime, &a.Size); err != nil {
				rows.Close()
				return err
			}
			a.URL = "/api/attachments/" + strconv.FormatInt(a.ID, 10)
			if m := byID[ref]; m != nil {
				m.Attachments = append(m.Attachments, a)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	refs := map[int64]*Message{}
	if len(replies) > 0 {
		list, err := c.messages("SELECT "+msgCols+" FROM kokpit_chat_messages WHERE id IN ("+placeholders(len(replies))+")", idArgs(replies)...)
		if err != nil {
			return err
		}
		for _, r := range list {
			refs[r.ID] = r
		}
	}
	sets := map[int64]map[string]string{}
	for _, m := range msgs {
		m.Author, m.AuthorName = s.username(m.authorID), s.displayName(m.authorID)
		if r := refs[m.replyID]; r != nil && r.ChatID == m.ChatID { // başka sohbetteki mesaj asla gösterilmez
			m.ReplyTo = &ReplyRef{ID: r.ID, Author: s.username(r.authorID), AuthorName: s.displayName(r.authorID), Body: preview(r.Body, replyPreview), Deleted: r.Deleted}
		}
		if m.Deleted || m.Kind != MsgText {
			continue
		}
		set := sets[m.ChatID]
		if set == nil { // üyelerin güncel kullanıcı adı → kimlik (silinmişler bahsedilemez)
			set = map[string]string{}
			for _, x := range members[m.ChatID] {
				if x.Username != "" {
					set[x.Username] = x.id
				}
			}
			sets[m.ChatID] = set
		}
		m.Mentions = mentionsOf(m.Body, set)
		m.mentionIDs = map[string]string{}
		for _, u := range m.Mentions {
			m.mentionIDs[u] = set[u]
		}
	}
	return nil
}

// messagesByID mesajları kimliklerle (doldurulmuş) yükler; erişim denetimi yok.
func (s *Service) messagesByID(c q, ids []int64, members map[int64][]Member) (map[int64]*Message, error) {
	out := map[int64]*Message{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := c.messages("SELECT "+msgCols+" FROM kokpit_chat_messages WHERE id IN ("+placeholders(len(ids))+")", idArgs(ids)...)
	if err != nil {
		return nil, err
	}
	if err := s.fill(c, list, members); err != nil {
		return nil, err
	}
	for _, m := range list {
		out[m.ID] = m
	}
	return out, nil
}

func (s *Service) message(c q, id int64) (*Message, error) {
	m, err := s.messagesByID(c, []int64{id}, nil)
	if err != nil {
		return nil, err
	}
	if m[id] == nil {
		return nil, errMessageNotFound
	}
	return m[id], nil
}

// insertMessage mesajı ekler, sohbetin son mesajını ilerletir ve gizleyenler için sohbeti açar.
func (s *Service) insertMessage(c q, chatID int64, author, kind, body string, replyTo int64) (int64, error) {
	now := s.now()
	var reply any
	if replyTo > 0 {
		reply = replyTo
	}
	id, err := c.insert("INSERT INTO kokpit_chat_messages (chat_id, author, kind, body, reply_to, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		chatID, author, kind, body, reply, now)
	if err != nil {
		return 0, err
	}
	if _, err := c.exec("UPDATE kokpit_chats SET last_message_id = ?, last_message_at = ?, updated_at = ? WHERE id = ? AND (last_message_id IS NULL OR last_message_id < ?)",
		id, now, now, chatID, id); err != nil {
		return 0, err
	}
	if _, err := c.exec("UPDATE kokpit_chat_members SET hidden = ? WHERE chat_id = ? AND hidden = ?", false, chatID, true); err != nil {
		return 0, err
	}
	return id, nil
}

// systemMessage sistem mesajı ekler ("Ayşe gruba eklendi").
func (s *Service) systemMessage(c q, chatID int64, actor, text string) (int64, error) {
	return s.insertMessage(c, chatID, actor, MsgSystem, text, 0)
}

// emitMessages yeni mesajları (message.new) sohbetin üyelerine gönderir.
func (s *Service) emitMessages(ctx context.Context, chatID int64, ids []int64) {
	s.bump()
	if len(ids) == 0 || ((s.Hub == nil || !s.Hub.anyConnected()) && s.Push == nil) {
		return
	}
	ctx, cancel := bg(ctx)
	defer cancel()
	var msgs map[int64]*Message
	err := s.read(ctx, func(c q) error {
		var err error
		msgs, err = s.messagesByID(c, ids, nil)
		return err
	})
	if err != nil {
		logErr("message.new", err)
		return
	}
	for _, id := range ids {
		if m := msgs[id]; m != nil {
			s.Hub.ToChat(ctx, chatID, map[string]any{"type": "message.new", "message": m}, "")
			s.pushMessage(m)
		}
	}
}

func (s *Service) emitMessage(ctx context.Context, typ string, m *Message) {
	s.bump()
	ctx, cancel := bg(ctx)
	defer cancel()
	s.Hub.ToChat(ctx, m.ChatID, map[string]any{"type": typ, "message": m}, "")
	if typ == "message.new" {
		s.pushMessage(m)
	}
}

// ---------- okuma ----------

// Messages sohbetin mesajları. after verilirse ondan sonrakiler (yeniden bağlanınca
// kaçanlar), before verilirse ondan öncekiler, ikisi de yoksa en yeniler; her
// durumda eskiden yeniye sıralı.
func (s *Service) Messages(ctx context.Context, a Actor, chatID, before, after int64, limit int) (Page, error) {
	out := Page{Messages: []Message{}}
	if !a.Level.AtLeast(roles.View) {
		return out, errChatNotFound
	}
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	err := s.read(ctx, func(c q) error {
		out = Page{Messages: []Message{}}
		if _, _, err := memberRole(c, chatID, a.Username); err != nil {
			return err
		}
		where := "chat_id = ?"
		args := []any{chatID}
		if after > 0 {
			where += " AND id > ?"
			args = append(args, after)
		}
		if before > 0 {
			where += " AND id < ?"
			args = append(args, before)
		}
		order := " ORDER BY id DESC"
		if after > 0 {
			order = " ORDER BY id ASC"
		}
		list, err := c.messages("SELECT "+msgCols+" FROM kokpit_chat_messages WHERE "+where+order+" LIMIT ?", append(args, limit+1)...)
		if err != nil {
			return err
		}
		if len(list) > limit {
			out.HasMore = true
			list = list[:limit]
		}
		if after <= 0 { // en yeniden geriye okundu: eskiden yeniye çevir
			for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
				list[i], list[j] = list[j], list[i]
			}
		}
		if err := s.fill(c, list, nil); err != nil {
			return err
		}
		for _, m := range list {
			out.Messages = append(out.Messages, *m)
		}
		return nil
	})
	return out, err
}

// ---------- yazma ----------

// Send mesaj gönderir (chat ≥ düzenle ve üye). Gövde boş olabilir (dosyalar
// ardından eklenecekse); 10 dakika içinde ek gelmezse temizlik işi siler.
func (s *Service) Send(ctx context.Context, a Actor, chatID int64, body string, replyTo int64) (*Message, error) {
	if !a.Level.AtLeast(roles.Edit) {
		return nil, errNoSend
	}
	body, err := cleanBody(body)
	if err != nil {
		return nil, err
	}
	if !s.sendLimit.Allow(a.Username) {
		return nil, errRateLimited
	}
	var m *Message
	err = s.tx(ctx, func(c q) error {
		if _, _, err := memberRole(c, chatID, a.Username); err != nil {
			return err
		}
		if replyTo > 0 {
			var rc int64
			err := c.row("SELECT chat_id FROM kokpit_chat_messages WHERE id = ?", replyTo).Scan(&rc)
			if errors.Is(err, sql.ErrNoRows) || err == nil && rc != chatID {
				return uerr(400, "Yanıtlanan mesaj bu sohbette bulunamadı")
			}
			if err != nil {
				return err
			}
		}
		id, err := s.insertMessage(c, chatID, a.Username, MsgText, body, replyTo)
		if err != nil {
			return err
		}
		if _, err := c.exec("UPDATE kokpit_chat_members SET last_read_id = ? WHERE chat_id = ? AND username = ? AND last_read_id < ?", id, chatID, a.Username, id); err != nil {
			return err
		}
		m, err = s.message(c, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.emitMessage(ctx, "message.new", m)
	s.notifyMentions(ctx, m, m.Mentions)
	return m, nil
}

// notifyMentions bahsedilen üyelere (kullanıcı adları, mesajın Mentions'ından) panel
// içi bildirim gönderir (yazara asla; sessize alınmış sohbetlerde de). Adlar mesaj
// okunurken sohbetin o anki üyelerinin kimliklerine çevrilmiştir.
func (s *Service) notifyMentions(ctx context.Context, m *Message, names []string) {
	if len(names) == 0 || s.B == nil {
		return
	}
	ctx, cancel := bg(ctx)
	defer cancel()
	title := s.displayName(m.authorID) + " senden bahsetti"
	body := preview(m.Body, notifyPreview)
	for _, name := range names {
		u := m.mentionIDs[name]
		if u == "" || u == m.authorID || !s.eligible(u) {
			continue
		}
		logErr("bahsetme bildirimi", s.B.Notify(ctx, u, NotifyKind, title, body, chatLink(m.ChatID, m.ID)))
	}
}

type msgMeta struct {
	author, kind, body string
	deleted            bool
	createdAt          int64
}

func messageMeta(c q, chatID, id int64) (msgMeta, error) {
	var x msgMeta
	var deleted sql.NullInt64
	err := c.row("SELECT author, kind, body, deleted_at, created_at FROM kokpit_chat_messages WHERE id = ? AND chat_id = ?", id, chatID).Scan(&x.author, &x.kind, &x.body, &deleted, &x.createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return x, errMessageNotFound
	}
	x.deleted = deleted.Valid
	return x, err
}

// Edit mesajı düzenler (sadece yazarı; sistem ve silinmiş mesajlar düzenlenemez).
// Yeni eklenen bahsetmeler bildirilir.
func (s *Service) Edit(ctx context.Context, a Actor, chatID, id int64, body string) (*Message, error) {
	if !a.Level.AtLeast(roles.Edit) {
		return nil, errNoModify
	}
	body, err := cleanBody(body)
	if err != nil {
		return nil, err
	}
	var m *Message
	var oldBody string
	changed := false
	err = s.tx(ctx, func(c q) error {
		changed = false
		if _, _, err := memberRole(c, chatID, a.Username); err != nil {
			return err
		}
		x, err := messageMeta(c, chatID, id)
		if err != nil {
			return err
		}
		switch {
		case x.kind != MsgText:
			return uerr(400, "Sistem mesajları düzenlenemez")
		case x.author != a.Username:
			return uerr(403, "Sadece kendi mesajını düzenleyebilirsin")
		case x.deleted:
			return uerr(400, "Silinmiş mesaj düzenlenemez")
		}
		if body == "" {
			var n int
			if err := c.row("SELECT COUNT(*) FROM kokpit_attachments WHERE kind = ? AND ref_id = ?", AttachmentKind, id).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return uerr(400, "Mesaj boş olamaz")
			}
		}
		oldBody = x.body
		if x.body != body {
			if _, err := c.exec("UPDATE kokpit_chat_messages SET body = ?, edited_at = ? WHERE id = ?", body, s.now(), id); err != nil {
				return err
			}
			changed = true
		}
		m, err = s.message(c, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.emitMessage(ctx, "message.updated", m)
		old := map[string]bool{}
		for _, u := range ParseMentions(oldBody) {
			old[u] = true
		}
		var fresh []string
		for _, u := range m.Mentions {
			if !old[u] {
				fresh = append(fresh, u)
			}
		}
		s.notifyMentions(ctx, m, fresh)
	}
	return m, nil
}

// Delete mesajı siler (yumuşak silme: gövde temizlenir). Yazarı veya grup
// yöneticisi silebilir; ekleri de silinir.
func (s *Service) Delete(ctx context.Context, a Actor, chatID, id int64) error {
	if !a.Level.AtLeast(roles.Edit) {
		return errNoModify
	}
	done := false
	err := s.tx(ctx, func(c q) error {
		done = false
		role, kind, err := memberRole(c, chatID, a.Username)
		if err != nil {
			return err
		}
		x, err := messageMeta(c, chatID, id)
		if err != nil {
			return err
		}
		if x.kind != MsgText {
			return uerr(400, "Sistem mesajları silinemez")
		}
		if x.author != a.Username && !(kind == KindGroup && role == RoleAdmin) {
			return uerr(403, "Bu mesajı silme yetkin yok")
		}
		if x.deleted {
			return nil
		}
		if _, err := c.exec("UPDATE kokpit_chat_messages SET body = ?, deleted_at = ? WHERE id = ?", deletedBody, s.now(), id); err != nil {
			return err
		}
		done = true
		return nil
	})
	if err != nil || !done {
		return err
	}
	if s.Att != nil {
		bctx, cancel := bg(ctx)
		logErr("silinen mesajın ekleri", s.Att.DeleteFor(bctx, AttachmentKind, id))
		cancel()
	}
	s.emitDeleted(ctx, chatID, id)
	return nil
}

func (s *Service) emitDeleted(ctx context.Context, chatID, id int64) {
	ctx, cancel := bg(ctx)
	defer cancel()
	s.Hub.ToChat(ctx, chatID, map[string]any{"type": "message.deleted", "chatId": chatID, "id": id}, "")
}

// MarkRead okundu işaretini ilerletir (geri gitmez; sohbetin son mesajını aşamaz).
func (s *Service) MarkRead(ctx context.Context, a Actor, chatID, lastID int64) error {
	if !a.Level.AtLeast(roles.View) {
		return errChatNotFound
	}
	if lastID <= 0 {
		return uerr(400, "Geçersiz mesaj (lastId)")
	}
	var moved int64
	err := s.tx(ctx, func(c q) error {
		moved = 0
		if _, _, err := memberRole(c, chatID, a.Username); err != nil {
			return err
		}
		var max int64
		if err := c.row("SELECT COALESCE(MAX(id), 0) FROM kokpit_chat_messages WHERE chat_id = ?", chatID).Scan(&max); err != nil {
			return err
		}
		if lastID > max {
			lastID = max
		}
		if lastID <= 0 {
			return nil
		}
		r, err := c.exec("UPDATE kokpit_chat_members SET last_read_id = ? WHERE chat_id = ? AND username = ? AND last_read_id < ?", lastID, chatID, a.Username, lastID)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			moved = lastID
		}
		return nil
	})
	if err != nil || moved == 0 {
		return err
	}
	bctx, cancel := bg(ctx)
	defer cancel()
	s.Hub.ToChat(bctx, chatID, map[string]any{"type": "read", "chatId": chatID, "username": s.username(a.Username), "lastId": moved}, "")
	return nil
}

// Search üyesi olunan sohbetlerdeki mesajlarda arar (yeniden eskiye, en fazla 50).
func (s *Service) Search(ctx context.Context, a Actor, query string, chatID int64) ([]SearchResult, error) {
	out := []SearchResult{}
	if !a.Level.AtLeast(roles.View) {
		return out, nil
	}
	query = strings.TrimSpace(strings.ToValidUTF8(query, ""))
	if query == "" {
		return out, nil
	}
	if len([]rune(query)) > maxQuery {
		return nil, uerr(400, "Arama metni en fazla 100 karakter olabilir")
	}
	err := s.read(ctx, func(c q) error {
		out = []SearchResult{}
		where := "m.kind = 'text' AND m.deleted_at IS NULL AND LOWER(m.body) LIKE ? ESCAPE '!'"
		args := []any{a.Username, likePattern(query)}
		if chatID > 0 {
			where += " AND m.chat_id = ?"
			args = append(args, chatID)
		}
		list, err := c.messages("SELECT m.id, m.chat_id, m.author, m.kind, m.body, m.reply_to, m.created_at, m.edited_at, m.deleted_at FROM kokpit_chat_messages m"+
			" JOIN kokpit_chat_members cm ON cm.chat_id = m.chat_id AND cm.username = ? WHERE "+where+" ORDER BY m.id DESC LIMIT ?", append(args, searchLimit)...)
		if err != nil || len(list) == 0 {
			return err
		}
		var ids []int64
		seen := map[int64]bool{}
		for _, m := range list {
			if !seen[m.ChatID] {
				seen[m.ChatID] = true
				ids = append(ids, m.ChatID)
			}
		}
		members, err := s.membersOf(c, ids)
		if err != nil {
			return err
		}
		refs := map[int64]ChatRef{}
		rows, err := c.query("SELECT id, kind, name FROM kokpit_chats WHERE id IN ("+placeholders(len(ids))+")", idArgs(ids)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var r ChatRef
			var name sql.NullString
			if err := rows.Scan(&r.ID, &r.Kind, &name); err != nil {
				rows.Close()
				return err
			}
			r.Name = s.chatName(r.Kind, name.String, a.Username, members[r.ID])
			refs[r.ID] = r
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if err := s.fill(c, list, members); err != nil {
			return err
		}
		for _, m := range list {
			out = append(out, SearchResult{Message: *m, Chat: refs[m.ChatID]})
		}
		return nil
	})
	return out, err
}

// Typing "yazıyor" olayını sohbetin diğer üyelerine dağıtır (chat ≥ düzenle, üye;
// sohbet başına 2 saniyede en fazla bir kez, kullanıcı başına tüm sohbetlerde
// 2 saniyede en fazla 5 kez — fazlası veritabanına gitmeden sessizce atılır).
func (s *Service) Typing(ctx context.Context, a Actor, chatID int64) {
	if !a.Level.AtLeast(roles.Edit) || chatID <= 0 {
		return
	}
	if !s.typingUserLimit.Allow(a.Username) {
		return
	}
	if !s.typingLimit.Allow(a.Username + "|" + strconv.FormatInt(chatID, 10)) {
		return
	}
	ctx, cancel := bg(ctx)
	defer cancel()
	if ok, err := s.IsMember(ctx, a.Username, chatID); err != nil || !ok {
		return
	}
	s.Hub.ToChat(ctx, chatID, map[string]any{"type": "typing", "chatId": chatID, "username": s.username(a.Username), "displayName": s.displayName(a.Username)}, a.Username)
}

// ---------- ekler ----------

// AuthorizeAttachment kind "chat" ekleri için erişim: okuma = mesajın sohbetinin
// üyesi; yazma (yükleme, silme) = mesajın yazarı, chat ≥ düzenle, mesaj silinmemiş
// ve en fazla 10 dakikalık.
func (s *Service) AuthorizeAttachment(ctx context.Context, user string, level roles.Level, msgID int64, write bool) error {
	if !level.AtLeast(roles.View) {
		return errMessageNotFound
	}
	return s.read(ctx, func(c q) error {
		var chatID, created int64
		var author, kind string
		var deleted sql.NullInt64
		err := c.row("SELECT m.chat_id, m.author, m.kind, m.created_at, m.deleted_at FROM kokpit_chat_messages m JOIN kokpit_chat_members cm ON cm.chat_id = m.chat_id AND cm.username = ? WHERE m.id = ?",
			user, msgID).Scan(&chatID, &author, &kind, &created, &deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return errMessageNotFound
		}
		if err != nil || !write {
			return err
		}
		switch {
		case !level.AtLeast(roles.Edit):
			return errNoSend
		case author != user || kind != MsgText:
			return uerr(403, "Sadece kendi mesajına dosya ekleyebilirsin")
		case deleted.Valid:
			return uerr(403, "Silinmiş mesaja dosya eklenemez")
		case s.now()-created > int64(AttachWindow.Seconds()):
			return uerr(403, "Mesaja dosya ekleme süresi (10 dakika) doldu")
		}
		return nil
	})
}

// AttachmentChanged mesaja ek yüklenince message.updated yayınlar.
func (s *Service) AttachmentChanged(ctx context.Context, msgID int64) {
	if s.Hub == nil || !s.Hub.anyConnected() {
		return
	}
	ctx, cancel := bg(ctx)
	defer cancel()
	var m *Message
	if err := s.read(ctx, func(c q) error {
		var err error
		m, err = s.message(c, msgID)
		return err
	}); err != nil {
		logErr("message.updated (ek)", err)
		return
	}
	s.emitMessage(ctx, "message.updated", m)
}

// isUniqueViolation benzersizlik kısıtı ihlali mi (MySQL 1062, PostgreSQL 23505)?
func isUniqueViolation(err error) bool {
	var me *mysql.MySQLError
	var pe *pgconn.PgError
	return errors.As(err, &me) && me.Number == 1062 || errors.As(err, &pe) && pe.Code == "23505"
}
