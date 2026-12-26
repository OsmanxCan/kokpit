package chat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/yanki"
)

// Yankı (2.0): telefon uygulamasının sohbetleri internetsiz de sürdürebilmesi için her
// sohbetin bir Yankı grubu vardır. Anahtarını sunucu üretir ve üyelerin telefonlarına
// verir; internetsiz yazılan mesajı herhangi bir telefon sunucuya getirebilir.

const (
	MeshLimit  = 600 // kullanıcı başına MeshWindow içinde Yankı ile en fazla mesaj
	MeshWindow = 10 * time.Minute
	// MeshLifetime paketlerin telefonlar arasında taşındığı süre.
	MeshLifetime = 72 * time.Hour
	// keyGrace eski anahtarla yazılmış mesajların kabul edildiği süre.
	keyGrace  = 30 * 24 * time.Hour
	meshFirst = 500 // ilk eşitlemede en fazla mesaj
	meshBatch = 500
	carryMax  = 200
)

// ErrMeshLater mesaj şimdi alınamadı, telefon sonra yeniden göndermeli.
var ErrMeshLater = errors.New("çok fazla mesaj; sonra yeniden denenecek")

// MeshKey sohbetin Yankı grubu.
type MeshKey struct {
	ID      string `json:"id"`
	Key     string `json:"key"`
	Current bool   `json:"current"` // yeni mesajlar bununla yazılır
}

// MeshMember sohbetin üyesi.
type MeshMember struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MeshChat telefonun internetsiz de kullanabilmesi için bir sohbet.
type MeshChat struct {
	ID      int64        `json:"id"`
	Title   string       `json:"title"`
	Direct  bool         `json:"direct"`
	Members []MeshMember `json:"members"`
	Keys    []MeshKey    `json:"keys"`
}

// MeshMessage telefona giden mesaj. ClientID, Bluetooth ile gelen kopyasıyla aynıdır.
type MeshMessage struct {
	ID         int64  `json:"id"`
	ClientID   string `json:"clientId"`
	ChatID     int64  `json:"chatId"`
	AuthorID   string `json:"authorId"`
	AuthorName string `json:"authorName"`
	Body       string `json:"body"`
	System     bool   `json:"system,omitempty"`
	Deleted    bool   `json:"deleted,omitempty"`
	Edited     bool   `json:"edited,omitempty"`
	Files      int    `json:"files,omitempty"`
	SentAt     int64  `json:"sentAt"` // ms
}

// MeshNews bir eşitleme adımında telefona gidenler.
type MeshNews struct {
	Messages []MeshMessage `json:"messages"`
	Cursor   int64         `json:"cursor"`
	Changed  int64         `json:"changed"`
	More     bool          `json:"more"`
}

// Changed bir sonraki mesaj değişikliğinde kapanan kanal (uzun bekleyen istekler için).
func (s *Service) Changed() <-chan struct{} {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.wake == nil {
		s.wake = make(chan struct{})
	}
	return s.wake
}

func (s *Service) bump() {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.wake != nil {
		close(s.wake)
		s.wake = nil
	}
}

// RelayID web'den yazılmış mesajın Yankı paket kimliği: her köprü aynı kimliği üretir, telefon
// mesajı bir kez gösterir. server, sunucunun açık kimliğidir.
func RelayID(server yanki.Public, msgID int64) [16]byte {
	h := sha256.Sum256([]byte("yanki1 relay" + string(server[:]) + strconv.FormatInt(msgID, 10)))
	return [16]byte(h[:16])
}

func membersOf(c q, chatIDs []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(chatIDs) == 0 {
		return out, nil
	}
	rows, err := c.query("SELECT chat_id, username FROM kokpit_chat_members WHERE chat_id IN ("+placeholders(len(chatIDs))+") ORDER BY username", idArgs(chatIDs)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var u string
		if err := rows.Scan(&id, &u); err != nil {
			return nil, err
		}
		out[id] = append(out[id], u)
	}
	return out, rows.Err()
}

// meshKeys sohbetin anahtarları; gerekirse yenisini üretir. Anahtarı almış bir üye sohbetten
// ayrıldıysa yeni anahtar gerekir, yoksa yakındaki eski üye yeni mesajları okuyabilirdi.
func (s *Service) meshKeys(c q, chatID int64, members []string) ([]MeshKey, error) {
	if err := lockChat(c, chatID); err != nil { // iki telefon aynı anda iki anahtar üretmesin
		return nil, err
	}
	rows, err := c.query("SELECT group_id, secret, members, replaced_at FROM kokpit_chat_keys WHERE chat_id = ? AND (replaced_at IS NULL OR replaced_at > ?)", chatID, s.now()-int64(keyGrace.Seconds()))
	if err != nil {
		return nil, err
	}
	var out []MeshKey
	current, holders := "", ""
	for rows.Next() {
		var k MeshKey
		var m string
		var replaced sql.NullInt64
		if err := rows.Scan(&k.ID, &k.Key, &m, &replaced); err != nil {
			rows.Close()
			return nil, err
		}
		if !replaced.Valid {
			k.Current, current, holders = true, k.ID, m
		}
		out = append(out, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := strings.Join(members, ",")
	if current != "" && holders == now {
		return out, nil
	}
	if current != "" {
		in := map[string]bool{}
		for _, m := range members {
			in[m] = true
		}
		left := false
		for _, m := range strings.Split(holders, ",") {
			left = left || !in[m]
		}
		if !left { // sadece yeni üye gelmiş
			_, err := c.exec("UPDATE kokpit_chat_keys SET members = ? WHERE group_id = ?", now, current)
			return out, err
		}
		if _, err := c.exec("UPDATE kokpit_chat_keys SET replaced_at = ? WHERE chat_id = ? AND replaced_at IS NULL", s.now(), chatID); err != nil {
			return nil, err
		}
		for i := range out {
			out[i].Current = false
		}
	}
	g := yanki.NewGroup()
	k := MeshKey{ID: hex.EncodeToString(g.ID[:]), Key: hex.EncodeToString(g.Key[:]), Current: true}
	if _, err := c.exec("INSERT INTO kokpit_chat_keys (group_id, chat_id, secret, members) VALUES (?, ?, ?, ?)", k.ID, chatID, k.Key, now); err != nil {
		return nil, err
	}
	return append(out, k), nil
}

// MeshChats kullanıcının sohbetleri, üyeleri ve Yankı anahtarları.
func (s *Service) MeshChats(ctx context.Context, a Actor) ([]MeshChat, error) {
	out := []MeshChat{}
	if !a.Level.AtLeast(roles.View) {
		return out, nil
	}
	err := s.tx(ctx, func(c q) error {
		out = []MeshChat{}
		ids, err := c.int64s("SELECT chat_id FROM kokpit_chat_members WHERE username = ? ORDER BY chat_id", a.Username)
		if err != nil || len(ids) == 0 {
			return err
		}
		members, err := membersOf(c, ids)
		if err != nil {
			return err
		}
		for _, id := range ids {
			x := MeshChat{ID: id}
			var kind string
			if err := c.row("SELECT kind, COALESCE(name, '') FROM kokpit_chats WHERE id = ?", id).Scan(&kind, &x.Title); err != nil {
				return err
			}
			x.Direct = kind == KindDirect
			for _, m := range members[id] {
				x.Members = append(x.Members, MeshMember{m, s.displayName(m)})
				if x.Direct && m != a.Username {
					x.Title = s.displayName(m)
				}
			}
			if x.Keys, err = s.meshKeys(c, id, members[id]); err != nil {
				return err
			}
			out = append(out, x)
		}
		return nil
	})
	return out, err
}

// MeshGroup bir Yankı grubunun hangi sohbete ait olduğu.
type MeshGroup struct {
	yanki.Group
	ChatID int64
}

// MeshGroups geçerli bütün anahtarlar (gelen paketi açmak için).
func (s *Service) MeshGroups(ctx context.Context) ([]MeshGroup, error) {
	var out []MeshGroup
	err := s.read(ctx, func(c q) error {
		out = nil
		rows, err := c.query("SELECT group_id, secret, chat_id FROM kokpit_chat_keys WHERE replaced_at IS NULL OR replaced_at > ?", s.now()-int64(keyGrace.Seconds()))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g MeshGroup
			var id, key string
			if err := rows.Scan(&id, &key, &g.ChatID); err != nil {
				return err
			}
			a, err1 := hex.DecodeString(id)
			b, err2 := hex.DecodeString(key)
			if err1 != nil || err2 != nil || len(a) != 16 || len(b) != 32 {
				continue
			}
			copy(g.ID[:], a)
			copy(g.Key[:], b)
			out = append(out, g)
		}
		return rows.Err()
	})
	return out, err
}

// MeshDeliver telefonda yazılmış mesajı kaydeder. clientID daha önce geldiyse hiçbir şey
// yapmaz: aynı mesajı birden çok telefon getirebilir. sentAt milisaniye.
func (s *Service) MeshDeliver(ctx context.Context, a Actor, chatID int64, clientID string, sentAt int64, body string) error {
	if !a.Level.AtLeast(roles.Edit) {
		return errNoSend
	}
	body, err := cleanBody(body)
	if err != nil {
		return err
	}
	if body == "" {
		return uerr(400, "Mesaj boş")
	}
	known := func(c q) (bool, error) {
		var n int
		err := c.row("SELECT COUNT(*) FROM kokpit_chat_yanki WHERE client_id = ?", clientID).Scan(&n)
		return n > 0, err
	}
	var dup bool
	if err := s.read(ctx, func(c q) (err error) { dup, err = known(c); return }); err != nil || dup {
		return err
	}
	if !s.meshLimit.Allow(a.Username) {
		return ErrMeshLater
	}
	var m *Message
	err = s.tx(ctx, func(c q) error {
		m = nil
		if err := lockChat(c, chatID); err != nil { // aynı paketi iki köprü aynı anda getirebilir
			return err
		}
		if _, _, err := memberRole(c, chatID, a.Username); err != nil {
			return err
		}
		if dup, err := known(c); err != nil || dup {
			return err
		}
		id, err := s.insertMessage(c, chatID, a.Username, MsgText, body, 0)
		if err != nil {
			return err
		}
		if _, err := c.exec("INSERT INTO kokpit_chat_yanki (message_id, client_id, sent_at) VALUES (?, ?, ?)", id, clientID, sentAt); err != nil {
			return err
		}
		m, err = s.message(c, id)
		return err
	})
	if err != nil || m == nil {
		return err
	}
	s.emitMessage(ctx, "message.new", m)
	s.notifyMentions(ctx, m, m.Mentions)
	return nil
}

type meshRow struct {
	clientID string
	sentAt   int64
}

func meshRows(c q, ids []int64) (map[int64]meshRow, error) {
	out := map[int64]meshRow{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := c.query("SELECT message_id, client_id, sent_at FROM kokpit_chat_yanki WHERE message_id IN ("+placeholders(len(ids))+")", idArgs(ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var x meshRow
		if err := rows.Scan(&id, &x.clientID, &x.sentAt); err != nil {
			return nil, err
		}
		out[id] = x
	}
	return out, rows.Err()
}

func (s *Service) meshMessages(c q, server yanki.Public, list []*Message) ([]MeshMessage, error) {
	if err := s.fill(c, list, nil); err != nil {
		return nil, err
	}
	ids := make([]int64, len(list))
	for i, m := range list {
		ids[i] = m.ID
	}
	extra, err := meshRows(c, ids)
	if err != nil {
		return nil, err
	}
	out := make([]MeshMessage, 0, len(list))
	for _, m := range list {
		x := MeshMessage{ID: m.ID, ChatID: m.ChatID, AuthorID: m.authorID, AuthorName: s.displayName(m.authorID), Body: m.Body,
			System: m.Kind == MsgSystem, Deleted: m.Deleted, Edited: m.EditedAt != nil, Files: len(m.Attachments), SentAt: m.CreatedAt * 1000}
		if e, ok := extra[m.ID]; ok {
			x.ClientID, x.SentAt = e.clientID, e.sentAt
		} else {
			id := RelayID(server, m.ID)
			x.ClientID = hex.EncodeToString(id[:])
		}
		out = append(out, x)
	}
	return out, nil
}

// MeshNews after'dan sonra yazılan ve changed'den beri düzenlenen veya silinen mesajlar.
// after 0 ise en yeni mesajlar.
func (s *Service) MeshNews(ctx context.Context, a Actor, server yanki.Public, after, changed int64) (MeshNews, error) {
	out := MeshNews{Messages: []MeshMessage{}, Cursor: after, Changed: s.now()}
	if !a.Level.AtLeast(roles.View) {
		return out, nil
	}
	err := s.read(ctx, func(c q) error {
		mine := "FROM kokpit_chat_messages WHERE chat_id IN (SELECT chat_id FROM kokpit_chat_members WHERE username = ?)"
		var list []*Message
		var err error
		if after <= 0 {
			list, err = c.messages("SELECT "+msgCols+" "+mine+" ORDER BY id DESC LIMIT ?", a.Username, meshFirst)
			sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		} else {
			list, err = c.messages("SELECT "+msgCols+" "+mine+" AND id > ? ORDER BY id LIMIT ?", a.Username, after, meshBatch)
			out.More = len(list) == meshBatch
		}
		if err != nil {
			return err
		}
		if len(list) > 0 {
			out.Cursor = list[len(list)-1].ID
		}
		if after > 0 && changed > 0 {
			old, err := c.messages("SELECT "+msgCols+" "+mine+" AND id <= ? AND (edited_at >= ? OR deleted_at >= ?) ORDER BY id DESC LIMIT ?", a.Username, after, changed, changed, meshBatch)
			if err != nil {
				return err
			}
			list = append(old, list...)
		}
		out.Messages, err = s.meshMessages(c, server, list)
		return err
	})
	return out, err
}

// MeshCarry internetsiz kalmış üyelere götürülmek üzere köprü telefona verilecek paketler.
// lastSync, kullanıcının en uzun süredir eşitlenmemiş telefonunun son eşitleme zamanıdır
// (telefonu yoksa false). Paketler sohbetin anahtarıyla şifrelidir; köprü okuyamaz.
func (s *Service) MeshCarry(ctx context.Context, server *yanki.Identity, after int64, lastSync func(user string) (int64, bool)) (packets [][]byte, cursor int64, err error) {
	cursor = after
	err = s.read(ctx, func(c q) error {
		packets, cursor = nil, after
		list, err := c.messages("SELECT "+msgCols+" FROM kokpit_chat_messages WHERE id > ? AND created_at > ? AND kind = ? AND deleted_at IS NULL AND body <> '' ORDER BY id LIMIT ?",
			after, s.now()-int64(MeshLifetime.Seconds()), MsgText, carryMax)
		if err != nil || len(list) == 0 {
			return err
		}
		cursor = list[len(list)-1].ID
		seen := map[int64]bool{}
		var chats []int64
		for _, m := range list {
			if !seen[m.ChatID] {
				seen[m.ChatID] = true
				chats = append(chats, m.ChatID)
			}
		}
		members, err := membersOf(c, chats)
		if err != nil {
			return err
		}
		keys := map[int64]yanki.Group{}
		rows, err := c.query("SELECT group_id, secret, chat_id FROM kokpit_chat_keys WHERE replaced_at IS NULL AND chat_id IN ("+placeholders(len(chats))+")", idArgs(chats)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id, key string
			var chat int64
			if err := rows.Scan(&id, &key, &chat); err != nil {
				rows.Close()
				return err
			}
			var g yanki.Group
			a, _ := hex.DecodeString(id)
			b, _ := hex.DecodeString(key)
			copy(g.ID[:], a)
			copy(g.Key[:], b)
			keys[chat] = g
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		var waiting []*Message
		for _, m := range list {
			if _, ok := keys[m.ChatID]; !ok {
				continue // hiçbir üyenin telefonu bu sohbeti almamış
			}
			for _, u := range members[m.ChatID] {
				if at, ok := lastSync(u); ok && at <= m.CreatedAt {
					waiting = append(waiting, m)
					break
				}
			}
		}
		msgs, err := s.meshMessages(c, server.Public, waiting)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			var id [16]byte
			b, _ := hex.DecodeString(m.ClientID)
			copy(id[:], b)
			p, err := server.SealGroup(keys[m.ChatID], id, m.SentAt, yanki.EncodeRelayed(m.AuthorID, yanki.Text{Name: m.AuthorName, Body: m.Body}))
			if err != nil {
				return err
			}
			packets = append(packets, p.Encode())
		}
		return nil
	})
	return packets, cursor, err
}
