package tasks

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// DueInterval "süresi yaklaşıyor" kontrolünün aralığı.
const DueInterval = 15 * time.Minute

// dueWindow bitişine bu kadar kalan görevler için bildirim gider.
const dueWindow = 24 * 60 * 60

type dueTask struct {
	id      int64
	pid     int64
	title   string
	creator string
}

// NotifyDueSoon bitişine 24 saatten az kalmış, tamamlanmamış ve henüz bildirilmemiş
// görevler için atananlara (yoksa oluşturana) bildirim gönderir ve due_notified_at
// yazar. Alıcılar hâlâ proje üyesi olmalı; arşivlenmiş projeler atlanır. Aynı görev
// iki kez bildirilmez (bitiş tarihi değişince sıfırlanır). Gönderilen görev sayısını döner.
func (s *Store) NotifyDueSoon(ctx context.Context) (int, error) {
	now := s.now()
	type job struct {
		t     dueTask
		users []string
	}
	var jobs []job
	err := s.tx(ctx, func(c q) error {
		jobs = jobs[:0]
		rows, err := c.query(`SELECT t.id, t.project_id, t.title, t.created_by FROM kokpit_tasks t
JOIN kokpit_projects p ON p.id = t.project_id
WHERE t.due_at IS NOT NULL AND t.due_at >= ? AND t.due_at <= ? AND t.completed_at IS NULL AND t.due_notified_at IS NULL AND p.archived = FALSE
ORDER BY t.due_at, t.id`, now, now+dueWindow)
		if err != nil {
			return err
		}
		var list []dueTask
		for rows.Next() {
			var d dueTask
			if err := rows.Scan(&d.id, &d.pid, &d.title, &d.creator); err != nil {
				rows.Close()
				return err
			}
			list = append(list, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, d := range list {
			// iki Kokpit aynı veritabanını kullansa da tek bildirim: önce işaretle
			r, err := c.exec("UPDATE kokpit_tasks SET due_notified_at = ? WHERE id = ? AND due_notified_at IS NULL", now, d.id)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n == 0 {
				continue
			}
			users, err := stringList(c, `SELECT a.username FROM kokpit_task_assignees a
JOIN kokpit_project_members m ON m.project_id = ? AND m.username = a.username
WHERE a.task_id = ? ORDER BY a.username`, d.pid, d.id)
			if err != nil {
				return err
			}
			if len(users) == 0 {
				if users, err = stringList(c, "SELECT username FROM kokpit_project_members WHERE project_id = ? AND username = ?", d.pid, d.creator); err != nil {
					return err
				}
			}
			jobs = append(jobs, job{d, users})
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, j := range jobs {
		s.notify(ctx, "", j.users, "task_due", "Görevin süresi yaklaşıyor", j.t.title, link("/gorevler?gorev=", j.t.id))
	}
	return len(jobs), nil
}

// RunDueJob ctx bitene kadar her DueInterval'da NotifyDueSoon çalıştırır.
// Çalışma alanı hazır değilse sessizce bekler.
func (s *Store) RunDueJob(ctx context.Context) {
	tick := func() {
		c, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if _, err := s.NotifyDueSoon(c); err != nil && !errors.Is(err, workspace.ErrNotReady) && ctx.Err() == nil {
			log.Printf("görevler: süre bildirimi kontrolü başarısız: %v", err)
		}
	}
	t := time.NewTimer(time.Minute) // açılışta biraz bekle
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
			t.Reset(DueInterval)
		}
	}
}
