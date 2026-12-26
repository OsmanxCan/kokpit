package chat

import (
	"context"
	"time"
)

// pushMessage yeni mesajı, o an bağlı olmayan (uygulamayı açık tutmayan) üyelere
// telefon bildirimi olarak gönderir (1.2). Yazara, sessize alınmış sohbete, sistem
// mesajlarına ve bahsedilenlere (onlar ayrı bahsetme bildirimi alır) gönderilmez.
func (s *Service) pushMessage(m *Message) {
	if s.Push == nil || m == nil || m.Kind == MsgSystem || m.Deleted {
		return
	}
	mentioned := map[string]bool{}
	for _, id := range m.mentionIDs {
		mentioned[id] = true
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var kind, name string
		type member struct {
			id    string
			muted bool
		}
		var members []member
		err := s.read(ctx, func(c q) error {
			if err := c.row("SELECT kind, COALESCE(name, '') FROM kokpit_chats WHERE id = ?", m.ChatID).Scan(&kind, &name); err != nil {
				return err
			}
			rows, err := c.query("SELECT username, muted FROM kokpit_chat_members WHERE chat_id = ?", m.ChatID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var x member
				if err := rows.Scan(&x.id, &x.muted); err != nil {
					return err
				}
				members = append(members, x)
			}
			return rows.Err()
		})
		if err != nil {
			logErr("mesaj bildirimi", err)
			return
		}
		author := s.displayName(m.authorID)
		title, body := author, preview(m.Body, notifyPreview)
		if kind != KindDirect && name != "" {
			title = name
			body = author + ": " + body
		}
		if m.Body == "" && len(m.Attachments) > 0 {
			if kind != KindDirect && name != "" {
				body = author + " bir dosya gönderdi"
			} else {
				body = "Bir dosya gönderdi"
			}
		}
		for _, x := range members {
			if x.id == m.authorID || x.muted || mentioned[x.id] || !s.eligible(x.id) {
				continue
			}
			if s.Hub != nil && s.Hub.Online(x.id) {
				continue // uygulama açık: mesaj zaten anında görünüyor
			}
			s.Push(x.id, title, body, chatLink(m.ChatID, m.ID), "sohbet-"+itoa(m.ChatID))
		}
	}()
}

func itoa(n int64) string {
	b := [20]byte{}
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
		if n == 0 {
			break
		}
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
