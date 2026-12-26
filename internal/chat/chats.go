package chat

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Member sohbet üyesi (API biçimi).
type Member struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	Online      bool   `json:"online"`
	Avatar      bool   `json:"avatar"`
	// LastReadID üyenin okundu işareti (okundu bilgisi için; sadece sohbet üyelerine gösterilir).
	LastReadID int64 `json:"lastReadId"`

	id       string // veritabanındaki kullanıcı kimliği
	joinedAt int64
}

// Chat sohbet (API biçimi; isteyen kullanıcıya göre).
type Chat struct {
	ID          int64    `json:"id"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Members     []Member `json:"members"`
	MyRole      string   `json:"myRole"`
	Unread      int      `json:"unread"`
	Muted       bool     `json:"muted"`
	Hidden      bool     `json:"hidden"`
	LastMessage *Message `json:"lastMessage,omitempty"`
	UpdatedAt   int64    `json:"updatedAt"`

	rawName  string
	lastID   int64
	lastRead int64
}

// ChatRef arama sonucundaki kısa sohbet bilgisi.
type ChatRef struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Unread GET /api/chats/unread yanıtı. Total sessize alınmış sohbetleri saymaz;
// Chats bütün görünür (gizli olmayan) sohbetlerin okunmamış sayısıdır.
type Unread struct {
	Total int            `json:"total"`
	Chats map[string]int `json:"chats"`
}

// GroupInput yeni grup.
type GroupInput struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// MembersInput üye ekleme/çıkarma.
type MembersInput struct {
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
}

// Prefs kullanıcının sohbet tercihleri (nil = değişmez).
type Prefs struct {
	Muted  *bool `json:"muted"`
	Hidden *bool `json:"hidden"`
}

const chatCols = "c.id, c.kind, c.name, c.updated_at, c.last_message_id, cm.role, cm.muted, cm.hidden, cm.last_read_id"

// loadChats kullanıcının üyesi olduğu sohbetleri (where koşuluyla) tam görünümüyle yükler.
func (s *Service) loadChats(c q, user, where string, args ...any) ([]Chat, error) {
	query := "SELECT " + chatCols + " FROM kokpit_chats c JOIN kokpit_chat_members cm ON cm.chat_id = c.id AND cm.username = ?"
	if where != "" {
		query += " WHERE " + where
	}
	query += " ORDER BY COALESCE(c.last_message_at, c.created_at) DESC, COALESCE(c.last_message_id, 0) DESC, c.id DESC"
	rows, err := c.query(query, append([]any{user}, args...)...)
	if err != nil {
		return nil, err
	}
	var list []Chat
	for rows.Next() {
		var ch Chat
		var name sql.NullString
		var last sql.NullInt64
		if err := rows.Scan(&ch.ID, &ch.Kind, &name, &ch.UpdatedAt, &last, &ch.MyRole, &ch.Muted, &ch.Hidden, &ch.lastRead); err != nil {
			rows.Close()
			return nil, err
		}
		ch.rawName, ch.lastID = name.String, last.Int64
		list = append(list, ch)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return []Chat{}, nil
	}
	ids := make([]int64, len(list))
	var lastIDs []int64
	for i, ch := range list {
		ids[i] = ch.ID
		if ch.lastID > 0 {
			lastIDs = append(lastIDs, ch.lastID)
		}
	}
	members, err := s.membersOf(c, ids)
	if err != nil {
		return nil, err
	}
	unread, err := unreadCounts(c, user, ids)
	if err != nil {
		return nil, err
	}
	msgs, err := s.messagesByID(c, lastIDs, members)
	if err != nil {
		return nil, err
	}
	for i := range list {
		ch := &list[i]
		ch.Members = members[ch.ID]
		if ch.Members == nil {
			ch.Members = []Member{}
		}
		ch.Unread = unread[ch.ID]
		ch.Name = s.chatName(ch.Kind, ch.rawName, user, ch.Members)
		if m, ok := msgs[ch.lastID]; ok {
			ch.LastMessage = m
		}
	}
	return list, nil
}

// chatName grup adı veya birebir sohbette karşı tarafın görünen adı.
func (s *Service) chatName(kind, raw, user string, members []Member) string {
	if kind == KindGroup {
		return raw
	}
	for _, m := range members {
		if m.id != user {
			return m.DisplayName
		}
	}
	return s.displayName(user)
}

// membersOf sohbetlerin üyeleri (katılma sırasıyla).
func (s *Service) membersOf(c q, ids []int64) (map[int64][]Member, error) {
	out := map[int64][]Member{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := c.query("SELECT chat_id, username, role, joined_at, last_read_id FROM kokpit_chat_members WHERE chat_id IN ("+placeholders(len(ids))+") ORDER BY joined_at, username", idArgs(ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var m Member
		if err := rows.Scan(&id, &m.id, &m.Role, &m.joinedAt, &m.LastReadID); err != nil {
			return nil, err
		}
		u, ok := s.user(m.id)
		m.Username = s.username(m.id)
		m.DisplayName = u.DisplayName
		if m.DisplayName == "" || !ok {
			m.DisplayName = s.displayName(m.id)
		}
		m.Avatar = u.Avatar
		m.Online = m.Username != "" && s.online(m.id)
		out[id] = append(out[id], m)
	}
	return out, rows.Err()
}

// unreadCounts sohbet başına okunmamış mesaj sayısı: okundu işaretinden sonraki,
// başkasının yazdığı, silinmemiş metin mesajları.
func unreadCounts(c q, user string, ids []int64) (map[int64]int, error) {
	out := map[int64]int{}
	query := "SELECT m.chat_id, COUNT(*) FROM kokpit_chat_messages m JOIN kokpit_chat_members cm ON cm.chat_id = m.chat_id AND cm.username = ?" +
		" WHERE m.id > cm.last_read_id AND m.author <> ? AND m.kind = 'text' AND m.deleted_at IS NULL"
	args := []any{user, user}
	if ids != nil {
		query += " AND m.chat_id IN (" + placeholders(len(ids)) + ")"
		args = append(args, idArgs(ids)...)
	}
	rows, err := c.query(query+" GROUP BY m.chat_id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// List kullanıcının gizli olmayan sohbetleri, son etkinliğe göre (yeniden eskiye).
func (s *Service) List(ctx context.Context, a Actor) ([]Chat, error) {
	if !a.Level.AtLeast(roles.View) {
		return nil, errChatNotFound
	}
	var out []Chat
	err := s.read(ctx, func(c q) error {
		var err error
		out, err = s.loadChats(c, a.Username, "cm.hidden = ?", false)
		return err
	})
	return out, err
}

// Get tek sohbet (üye değilse 404).
func (s *Service) Get(ctx context.Context, a Actor, id int64) (*Chat, error) {
	if !a.Level.AtLeast(roles.View) || id <= 0 {
		return nil, errChatNotFound
	}
	var out *Chat
	err := s.read(ctx, func(c q) error {
		var err error
		out, err = s.getChat(c, a.Username, id)
		return err
	})
	return out, err
}

func (s *Service) getChat(c q, user string, id int64) (*Chat, error) {
	list, err := s.loadChats(c, user, "c.id = ?", id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errChatNotFound
	}
	return &list[0], nil
}

// UnreadSummary okunmamış sayıları (rozetler için ucuz sorgu).
func (s *Service) UnreadSummary(ctx context.Context, a Actor) (Unread, error) {
	out := Unread{Chats: map[string]int{}}
	if !a.Level.AtLeast(roles.View) {
		return out, nil
	}
	err := s.read(ctx, func(c q) error {
		out.Total, out.Chats = 0, map[string]int{}
		counts, err := unreadCounts(c, a.Username, nil)
		if err != nil || len(counts) == 0 {
			return err
		}
		rows, err := c.query("SELECT chat_id, muted, hidden FROM kokpit_chat_members WHERE username = ?", a.Username)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var muted, hidden bool
			if err := rows.Scan(&id, &muted, &hidden); err != nil {
				return err
			}
			n := counts[id]
			if n == 0 || hidden {
				continue
			}
			out.Chats[strconv.FormatInt(id, 10)] = n
			if !muted {
				out.Total += n
			}
		}
		return rows.Err()
	})
	return out, err
}

// memberRole kullanıcının sohbetteki rolü ve sohbet türü; üye değilse 404.
func memberRole(c q, chatID int64, user string) (role, kind string, err error) {
	err = c.row("SELECT cm.role, c.kind FROM kokpit_chat_members cm JOIN kokpit_chats c ON c.id = cm.chat_id WHERE cm.chat_id = ? AND cm.username = ?", chatID, user).Scan(&role, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errChatNotFound
	}
	return role, kind, err
}

// lockChat sohbet satırını kilitler (yönetici ve üye değişiklikleri sırayla yapılsın).
func lockChat(c q, chatID int64) error {
	var id int64
	err := c.row("SELECT id FROM kokpit_chats WHERE id = ? FOR UPDATE", chatID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return errChatNotFound
	}
	return err
}

// memberNames sohbetin şu anki üyeleri (Hub yayınları için).
func (s *Service) memberNames(ctx context.Context, chatID int64) ([]string, error) {
	var out []string
	err := s.read(ctx, func(c q) error {
		var err error
		out, err = c.strings("SELECT username FROM kokpit_chat_members WHERE chat_id = ?", chatID)
		return err
	})
	return out, err
}

// peerNames kullanıcıyla en az bir ortak sohbeti olan kullanıcılar.
func (s *Service) peerNames(ctx context.Context, user string) ([]string, error) {
	var out []string
	err := s.read(ctx, func(c q) error {
		var err error
		out, err = c.strings("SELECT DISTINCT m2.username FROM kokpit_chat_members m1 JOIN kokpit_chat_members m2 ON m2.chat_id = m1.chat_id WHERE m1.username = ? AND m2.username <> ?", user, user)
		return err
	})
	return out, err
}

// IsMember kullanıcı sohbetin üyesi mi?
func (s *Service) IsMember(ctx context.Context, user string, chatID int64) (bool, error) {
	var ok bool
	err := s.read(ctx, func(c q) error {
		_, _, err := memberRole(c, chatID, user)
		if errors.Is(err, errChatNotFound) {
			return nil
		}
		ok = err == nil
		return err
	})
	return ok, err
}

// eligible kullanıcı sohbete eklenebilir mi (var, aktif, chat ≥ görüntüle)?
func (s *Service) eligible(u string) bool {
	x, ok := s.user(u)
	return ok && x.Eligible
}

func errNotEligible(name string) error {
	return uerr(400, "Kullanıcı sohbete eklenemez (bulunamadı, aktif değil veya Sohbet yetkisi yok): "+workspace.CleanText(name, maxUsername, false))
}

// resolveAll istekteki kullanıcı adlarını (temizlenmiş) kimliklere çevirir; bilinmeyen
// veya uygun olmayan ad varsa errNotEligible. self (isteyen) uygunluk denetiminden muaftır.
func (s *Service) resolveAll(names []string, self string) ([]string, error) {
	out := make([]string, 0, len(names))
	for _, n := range names {
		id, ok := s.resolve(n)
		if !ok || (id != self && !s.eligible(id)) {
			return nil, errNotEligible(n)
		}
		out = append(out, id)
	}
	return out, nil
}

// ---------- birebir sohbet ----------

// Direct karşı tarafla birebir sohbeti döner, yoksa oluşturur; isteyen için gizliyse açar.
func (s *Service) Direct(ctx context.Context, a Actor, other string) (*Chat, error) {
	if !a.Level.AtLeast(roles.Edit) {
		return nil, errNoCreate
	}
	otherName := trimSpace(other)
	if !validUsername(otherName) {
		return nil, errBadUser
	}
	other, ok := s.resolve(otherName)
	if ok && other == a.Username {
		return nil, uerr(400, "Kendinle sohbet başlatamazsın")
	}
	if !ok || !s.eligible(other) {
		return nil, errNotEligible(otherName)
	}
	key := DirectKey(a.Username, other)
	var out *Chat
	created, unhid := false, false
	for attempt := 0; attempt < 2; attempt++ {
		err := s.tx(ctx, func(c q) error {
			created, unhid = false, false
			var id int64
			err := c.row("SELECT id FROM kokpit_chats WHERE direct_key = ?", key).Scan(&id)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				now := s.now()
				id, err = c.insert("INSERT INTO kokpit_chats (kind, name, direct_key, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
					KindDirect, nil, key, a.Username, now, now)
				if err != nil {
					return err
				}
				for _, u := range []string{a.Username, other} {
					if _, err := c.exec("INSERT INTO kokpit_chat_members (chat_id, username, role, joined_at) VALUES (?, ?, ?, ?)", id, u, RoleMember, now); err != nil {
						return err
					}
				}
				created = true
			case err != nil:
				return err
			default:
				r, err := c.exec("UPDATE kokpit_chat_members SET hidden = ? WHERE chat_id = ? AND username = ? AND hidden = ?", false, id, a.Username, true)
				if err != nil {
					return err
				}
				n, _ := r.RowsAffected()
				unhid = n > 0
			}
			out, err = s.getChat(c, a.Username, id)
			return err
		})
		if err == nil {
			break
		}
		if attempt == 0 && isUniqueViolation(err) { // aynı anda iki istek: diğeri oluşturdu
			continue
		}
		return nil, err
	}
	switch {
	case created:
		s.emitChatUpdated(ctx, out.ID, nil)
	case unhid:
		s.emitChatUpdated(ctx, out.ID, []string{a.Username})
	}
	return out, nil
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}

// ---------- gruplar ----------

// CreateGroup grup oluşturur; oluşturan grup yöneticisidir.
func (s *Service) CreateGroup(ctx context.Context, a Actor, in GroupInput) (*Chat, error) {
	if !a.Level.AtLeast(roles.Edit) {
		return nil, errNoCreate
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return nil, err
	}
	names, err := cleanUsernames(in.Members)
	if err != nil {
		return nil, err
	}
	members, err := s.resolveAll(names, a.Username)
	if err != nil {
		return nil, err
	}
	var others []string
	seen := map[string]bool{}
	for _, u := range members {
		if u == a.Username || seen[u] {
			continue
		}
		seen[u] = true
		others = append(others, u)
	}
	if len(others)+1 > maxGroupMembers {
		return nil, uerr(400, "Bir grupta en fazla "+strconv.Itoa(maxGroupMembers)+" kişi olabilir")
	}
	var out *Chat
	err = s.tx(ctx, func(c q) error {
		now := s.now()
		id, err := c.insert("INSERT INTO kokpit_chats (kind, name, direct_key, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
			KindGroup, name, nil, a.Username, now, now)
		if err != nil {
			return err
		}
		if _, err := c.exec("INSERT INTO kokpit_chat_members (chat_id, username, role, joined_at) VALUES (?, ?, ?, ?)", id, a.Username, RoleAdmin, now); err != nil {
			return err
		}
		for _, u := range others {
			if _, err := c.exec("INSERT INTO kokpit_chat_members (chat_id, username, role, joined_at) VALUES (?, ?, ?, ?)", id, u, RoleMember, now); err != nil {
				return err
			}
		}
		if _, err := s.systemMessage(c, id, a.Username, s.displayName(a.Username)+" grubu oluşturdu"); err != nil {
			return err
		}
		out, err = s.getChat(c, a.Username, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.emitChatUpdated(ctx, out.ID, nil)
	return out, nil
}

// requireGroupAdmin grup yöneticisi kontrolü (kilitli işlem içinde).
func requireGroupAdmin(c q, a Actor, chatID int64) error {
	if err := lockChat(c, chatID); err != nil {
		return err
	}
	role, kind, err := memberRole(c, chatID, a.Username)
	if err != nil {
		return err
	}
	if !a.Level.AtLeast(roles.Edit) {
		return errNoModify
	}
	if kind != KindGroup {
		return errNotGroup
	}
	if role != RoleAdmin {
		return errNotAdmin
	}
	return nil
}

// Rename grubun adını değiştirir (grup yöneticisi).
func (s *Service) Rename(ctx context.Context, a Actor, id int64, name string) (*Chat, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	var out *Chat
	var sys []int64
	err = s.tx(ctx, func(c q) error {
		sys = sys[:0]
		if err := requireGroupAdmin(c, a, id); err != nil {
			return err
		}
		var old sql.NullString
		if err := c.row("SELECT name FROM kokpit_chats WHERE id = ?", id).Scan(&old); err != nil {
			return err
		}
		if old.String != name {
			if _, err := c.exec("UPDATE kokpit_chats SET name = ?, updated_at = ? WHERE id = ?", name, s.now(), id); err != nil {
				return err
			}
			mid, err := s.systemMessage(c, id, a.Username, s.displayName(a.Username)+" grubun adını “"+name+"” olarak değiştirdi")
			if err != nil {
				return err
			}
			sys = append(sys, mid)
		}
		var err error
		out, err = s.getChat(c, a.Username, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(sys) > 0 {
		s.emitMessages(ctx, id, sys)
		s.emitChatUpdated(ctx, id, nil)
	}
	return out, nil
}

// changeResult üye değişikliğinin yayınlanacak sonuçları.
type changeResult struct {
	removed     []string
	sys         []int64
	deleted     bool    // sohbet boşaldı ve silindi
	deletedMsgs []int64 // silinen sohbetin mesajları (ekleri silinecek)
}

// SetMembers üye ekler/çıkarır (grup yöneticisi). Kendini çıkarmak gruptan ayrılmaktır.
// Dönen *Chat isteyenin görünümüdür; kendini çıkardıysa nil.
func (s *Service) SetMembers(ctx context.Context, a Actor, id int64, in MembersInput) (*Chat, error) {
	addNames, err := cleanUsernames(in.Add)
	if err != nil {
		return nil, err
	}
	removeNames, err := cleanUsernames(in.Remove)
	if err != nil {
		return nil, err
	}
	if len(addNames) == 0 && len(removeNames) == 0 {
		return nil, uerr(400, "Eklenecek veya çıkarılacak üye seçilmedi")
	}
	rm := map[string]bool{}
	var remove []string
	for _, n := range removeNames {
		if u, ok := s.resolve(n); ok && !rm[u] { // bilinmeyen kullanıcı zaten üye olamaz
			rm[u] = true
			remove = append(remove, u)
		}
	}
	var add []string
	for _, n := range addNames {
		u, ok := s.resolve(n)
		if ok && rm[u] {
			return nil, uerr(400, "Aynı kişi hem eklenip hem çıkarılamaz: "+n)
		}
		if !ok || !s.eligible(u) {
			return nil, errNotEligible(n)
		}
		add = append(add, u)
	}
	var out *Chat
	var res changeResult
	err = s.tx(ctx, func(c q) error {
		res = changeResult{}
		if err := requireGroupAdmin(c, a, id); err != nil {
			return err
		}
		current, err := c.strings("SELECT username FROM kokpit_chat_members WHERE chat_id = ?", id)
		if err != nil {
			return err
		}
		cur := map[string]bool{}
		for _, u := range current {
			cur[u] = true
		}
		now := s.now()
		var added []string
		for _, u := range add {
			if cur[u] {
				continue
			}
			if _, err := c.exec("INSERT INTO kokpit_chat_members (chat_id, username, role, joined_at) VALUES (?, ?, ?, ?)", id, u, RoleMember, now); err != nil {
				return err
			}
			cur[u] = true
			added = append(added, u)
		}
		if len(cur) > maxGroupMembers {
			return uerr(400, "Bir grupta en fazla "+strconv.Itoa(maxGroupMembers)+" kişi olabilir")
		}
		for _, u := range added {
			mid, err := s.systemMessage(c, id, a.Username, s.displayName(u)+" gruba eklendi")
			if err != nil {
				return err
			}
			res.sys = append(res.sys, mid)
		}
		for _, u := range remove {
			if !cur[u] {
				continue
			}
			if _, err := c.exec("DELETE FROM kokpit_chat_members WHERE chat_id = ? AND username = ?", id, u); err != nil {
				return err
			}
			res.removed = append(res.removed, u)
			text := s.displayName(u) + " gruptan çıkarıldı"
			if u == a.Username {
				text = s.displayName(u) + " gruptan ayrıldı"
			}
			mid, err := s.systemMessage(c, id, a.Username, text)
			if err != nil {
				return err
			}
			res.sys = append(res.sys, mid)
		}
		if err := s.afterRemoval(c, id, a.Username, &res); err != nil {
			return err
		}
		if res.deleted || rm[a.Username] {
			return nil
		}
		if len(added) > 0 || len(res.removed) > 0 {
			if _, err := c.exec("UPDATE kokpit_chats SET updated_at = ? WHERE id = ?", now, id); err != nil {
				return err
			}
		}
		out, err = s.getChat(c, a.Username, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.emitChange(ctx, id, &res)
	return out, nil
}

// afterRemoval üye çıkınca: yönetici kalmadıysa en eski üye yönetici olur; kimse
// kalmadıysa sohbet (mesajlarıyla) silinir.
func (s *Service) afterRemoval(c q, id int64, actor string, res *changeResult) error {
	if len(res.removed) == 0 {
		return nil
	}
	var n, admins int
	if err := c.row("SELECT COUNT(*), COALESCE(SUM(CASE WHEN role = 'admin' THEN 1 ELSE 0 END), 0) FROM kokpit_chat_members WHERE chat_id = ?", id).Scan(&n, &admins); err != nil {
		return err
	}
	if n == 0 {
		ids, err := c.int64s("SELECT id FROM kokpit_chat_messages WHERE chat_id = ?", id)
		if err != nil {
			return err
		}
		if _, err := c.exec("DELETE FROM kokpit_chats WHERE id = ?", id); err != nil {
			return err
		}
		res.deleted, res.deletedMsgs, res.sys = true, ids, nil
		return nil
	}
	if admins > 0 {
		return nil
	}
	var next string
	if err := c.row("SELECT username FROM kokpit_chat_members WHERE chat_id = ? ORDER BY joined_at, username LIMIT 1", id).Scan(&next); err != nil {
		return err
	}
	if _, err := c.exec("UPDATE kokpit_chat_members SET role = ? WHERE chat_id = ? AND username = ?", RoleAdmin, id, next); err != nil {
		return err
	}
	mid, err := s.systemMessage(c, id, actor, s.displayName(next)+" artık grup yöneticisi")
	if err != nil {
		return err
	}
	res.sys = append(res.sys, mid)
	return nil
}

// Leave gruptan ayrılır (birebir sohbetten ayrılınamaz; gizlenebilir). Görüntüleme
// yetkisi yeterlidir.
func (s *Service) Leave(ctx context.Context, a Actor, id int64) error {
	if !a.Level.AtLeast(roles.View) {
		return errChatNotFound
	}
	var res changeResult
	err := s.tx(ctx, func(c q) error {
		res = changeResult{}
		if err := lockChat(c, id); err != nil {
			return err
		}
		_, kind, err := memberRole(c, id, a.Username)
		if err != nil {
			return err
		}
		if kind != KindGroup {
			return uerr(400, "Birebir sohbetten ayrılamazsın; sohbeti gizleyebilirsin")
		}
		if _, err := c.exec("DELETE FROM kokpit_chat_members WHERE chat_id = ? AND username = ?", id, a.Username); err != nil {
			return err
		}
		res.removed = []string{a.Username}
		mid, err := s.systemMessage(c, id, a.Username, s.displayName(a.Username)+" gruptan ayrıldı")
		if err != nil {
			return err
		}
		res.sys = append(res.sys, mid)
		if err := s.afterRemoval(c, id, a.Username, &res); err != nil {
			return err
		}
		if !res.deleted {
			_, err = c.exec("UPDATE kokpit_chats SET updated_at = ? WHERE id = ?", s.now(), id)
		}
		return err
	})
	if err != nil {
		return err
	}
	s.emitChange(ctx, id, &res)
	return nil
}

// SetRole üyenin grup rolünü değiştirir (grup yöneticisi). En az bir yönetici kalmalı.
func (s *Service) SetRole(ctx context.Context, a Actor, id int64, name, role string) (*Chat, error) {
	if role != RoleAdmin && role != RoleMember {
		return nil, uerr(400, "Rol admin veya member olmalı")
	}
	username, ok := s.resolve(trimSpace(name))
	if !ok {
		username = "" // hiçbir üyeyle eşleşmez: "Kişi bu grubun üyesi değil"
	}
	var out *Chat
	var sys []int64
	err := s.tx(ctx, func(c q) error {
		sys = sys[:0]
		if err := requireGroupAdmin(c, a, id); err != nil {
			return err
		}
		cur, _, err := memberRole(c, id, username)
		if errors.Is(err, errChatNotFound) {
			return uerr(404, "Kişi bu grubun üyesi değil")
		}
		if err != nil {
			return err
		}
		if cur != role {
			if role == RoleMember {
				var admins int
				if err := c.row("SELECT COUNT(*) FROM kokpit_chat_members WHERE chat_id = ? AND role = 'admin'", id).Scan(&admins); err != nil {
					return err
				}
				if admins <= 1 {
					return errLastAdmin
				}
			}
			if _, err := c.exec("UPDATE kokpit_chat_members SET role = ? WHERE chat_id = ? AND username = ?", role, id, username); err != nil {
				return err
			}
			if _, err := c.exec("UPDATE kokpit_chats SET updated_at = ? WHERE id = ?", s.now(), id); err != nil {
				return err
			}
			text := s.displayName(username) + " grup yöneticisi yapıldı"
			if role == RoleMember {
				text = s.displayName(username) + " artık grup yöneticisi değil"
			}
			mid, err := s.systemMessage(c, id, a.Username, text)
			if err != nil {
				return err
			}
			sys = append(sys, mid)
		}
		out, err = s.getChat(c, a.Username, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(sys) > 0 {
		s.emitMessages(ctx, id, sys)
		s.emitChatUpdated(ctx, id, nil)
	}
	return out, nil
}

// SetPrefs kullanıcının sessiz/gizli tercihleri (görüntüleme yetkisi yeterli).
func (s *Service) SetPrefs(ctx context.Context, a Actor, id int64, p Prefs) (*Chat, error) {
	if !a.Level.AtLeast(roles.View) {
		return nil, errChatNotFound
	}
	var out *Chat
	err := s.tx(ctx, func(c q) error {
		if _, _, err := memberRole(c, id, a.Username); err != nil {
			return err
		}
		if p.Muted != nil {
			if _, err := c.exec("UPDATE kokpit_chat_members SET muted = ? WHERE chat_id = ? AND username = ?", *p.Muted, id, a.Username); err != nil {
				return err
			}
		}
		if p.Hidden != nil {
			if _, err := c.exec("UPDATE kokpit_chat_members SET hidden = ? WHERE chat_id = ? AND username = ?", *p.Hidden, id, a.Username); err != nil {
				return err
			}
		}
		var err error
		out, err = s.getChat(c, a.Username, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.emitChatUpdated(ctx, id, []string{a.Username})
	return out, nil
}

// ---------- yayınlar ----------

// emitChatUpdated chat.updated olayını (her üyeye kendi görünümüyle) gönderir.
// only boş değilse sadece o kullanıcılara.
func (s *Service) emitChatUpdated(ctx context.Context, id int64, only []string) {
	if s.Hub == nil || !s.Hub.anyConnected() {
		return
	}
	ctx, cancel := bg(ctx)
	defer cancel()
	users := only
	if users == nil {
		var err error
		if users, err = s.memberNames(ctx, id); err != nil {
			logErr("chat.updated", err)
			return
		}
	}
	for _, u := range s.Hub.Connected(users) {
		ch, err := s.Get(ctx, Actor{Username: u, Level: roles.View}, id)
		if err != nil { // bu arada çıkarıldı
			continue
		}
		s.Hub.SendUser(u, map[string]any{"type": "chat.updated", "chat": ch})
	}
}

// emitChange üye değişikliğinin olaylarını gönderir ve silinen sohbetin eklerini temizler.
func (s *Service) emitChange(ctx context.Context, id int64, res *changeResult) {
	for _, u := range res.removed {
		s.Hub.SendUser(u, map[string]any{"type": "chat.removed", "chatId": id})
	}
	if res.deleted {
		if s.Att != nil && len(res.deletedMsgs) > 0 {
			bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*broadcastTimeout)
			logErr("silinen sohbetin ekleri", s.Att.DeleteForMany(bctx, AttachmentKind, res.deletedMsgs))
			cancel()
		}
		return
	}
	s.emitMessages(ctx, id, res.sys)
	s.emitChatUpdated(ctx, id, nil)
}
