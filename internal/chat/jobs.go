package chat

import (
	"context"
	"time"
)

type emptyMsg struct{ id, chatID int64 }

// CleanupEmpty 10 dakikadan eski, gövdesi boş ve eki olmayan (dosyaları hiç
// yüklenmemiş) metin mesajlarını kalıcı olarak siler. Silinen mesaj sohbetin son
// mesajıysa son mesaj yeniden hesaplanır; üyelere message.deleted gönderilir.
func (s *Service) CleanupEmpty(ctx context.Context) (int, error) {
	cut := s.now() - int64(AttachWindow.Seconds())
	var gone []emptyMsg
	err := s.tx(ctx, func(c q) error {
		gone = gone[:0]
		const cond = " m.kind = 'text' AND m.body = '' AND m.deleted_at IS NULL AND m.created_at < ?" +
			" AND NOT EXISTS (SELECT 1 FROM kokpit_attachments a WHERE a.kind = 'chat' AND a.ref_id = m.id)"
		rows, err := c.query("SELECT m.id, m.chat_id FROM kokpit_chat_messages m WHERE"+cond+" ORDER BY m.id LIMIT 500", cut)
		if err != nil {
			return err
		}
		for rows.Next() {
			var e emptyMsg
			if err := rows.Scan(&e.id, &e.chatID); err != nil {
				rows.Close()
				return err
			}
			gone = append(gone, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil || len(gone) == 0 {
			return err
		}
		ids := make([]int64, len(gone))
		chats := map[int64]bool{}
		for i, e := range gone {
			ids[i] = e.id
			chats[e.chatID] = true
		}
		// koşul yeniden uygulanır: bu arada ek gelen mesaj silinmez
		left, err := c.int64s("SELECT m.id FROM kokpit_chat_messages m WHERE m.id IN ("+placeholders(len(ids))+") AND"+cond, append(idArgs(ids), cut)...)
		if err != nil {
			return err
		}
		keep := map[int64]bool{}
		for _, id := range left {
			keep[id] = true
		}
		kept := gone[:0]
		for _, e := range gone {
			if keep[e.id] {
				kept = append(kept, e)
			}
		}
		gone = kept
		if len(left) == 0 {
			return nil
		}
		if _, err := c.exec("DELETE FROM kokpit_chat_messages WHERE id IN ("+placeholders(len(left))+")", idArgs(left)...); err != nil {
			return err
		}
		for id := range chats {
			if _, err := c.exec("UPDATE kokpit_chats SET last_message_id = (SELECT MAX(x.id) FROM kokpit_chat_messages x WHERE x.chat_id = ?),"+
				" last_message_at = (SELECT MAX(x.created_at) FROM kokpit_chat_messages x WHERE x.chat_id = ?) WHERE id = ?", id, id, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, e := range gone {
		s.emitDeleted(ctx, e.chatID, e.id)
	}
	return len(gone), nil
}

// RunJobs ctx bitene kadar boş mesaj temizliğini çalıştırır (çalışma alanı hazır
// değilse sessizce bekler).
func (s *Service) RunJobs(ctx context.Context) {
	t := time.NewTicker(CleanupInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c, cancel := context.WithTimeout(ctx, time.Minute)
			_, err := s.CleanupEmpty(c)
			cancel()
			if ctx.Err() == nil {
				logErr("boş mesaj temizliği", err)
			}
		}
	}
}
