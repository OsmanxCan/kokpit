package tasks

import (
	"context"
	"database/sql"
	"errors"

	"github.com/OsmanxCan/kokpit/internal/roles"
)

// ---------- sütunlar ----------

// ColumnInput sütun oluşturma / düzenleme. Position hedef sıra (0'dan başlar).
type ColumnInput struct {
	Name     *string `json:"name"`
	IsDone   *bool   `json:"isDone"`
	Position *int    `json:"position"`
}

// columnAccess sütunun projesi ve kişinin üyelik rolü (SQL'de üyelikle).
func columnAccess(c q, a Actor, colID int64) (pid int64, member string, err error) {
	if !a.Level.AtLeast(roles.View) || colID <= 0 {
		return 0, "", errColumnNotFound
	}
	var role sql.NullString
	err = c.row(`SELECT col.project_id, m.role FROM kokpit_task_columns col
LEFT JOIN kokpit_project_members m ON m.project_id = col.project_id AND m.username = ?
WHERE col.id = ? AND (? OR m.username IS NOT NULL)`, a.Username, colID, isManage(a)).Scan(&pid, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", errColumnNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if !CanView(a.Level, role.String) {
		return 0, "", errColumnNotFound
	}
	return pid, role.String, nil
}

func getColumn(c q, colID int64) (Column, error) {
	var col Column
	err := c.row("SELECT id, name, position, is_done FROM kokpit_task_columns WHERE id = ?", colID).Scan(&col.ID, &col.Name, &col.Position, &col.IsDone)
	if errors.Is(err, sql.ErrNoRows) {
		return col, errColumnNotFound
	}
	return col, err
}

// CreateColumn projeye sütun ekler (sona).
func (s *Store) CreateColumn(ctx context.Context, a Actor, pid int64, in ColumnInput) (*Column, error) {
	name := ""
	if in.Name != nil {
		name = cleanText(*in.Name, maxColumnName, false)
	}
	if name == "" {
		return nil, uerr(400, "Sütun adı gerekli")
	}
	isDone := in.IsDone != nil && *in.IsDone
	var col Column
	err := s.tx(ctx, func(c q) error {
		member, err := projectAccess(c, a, pid)
		if err != nil {
			return err
		}
		if !CanManageProject(a.Level, member) {
			return errNoManage
		}
		var n int
		var mx sql.NullInt64
		if err := c.row("SELECT COUNT(*), MAX(position) FROM kokpit_task_columns WHERE project_id = ?", pid).Scan(&n, &mx); err != nil {
			return err
		}
		if n >= maxColumns {
			return uerr(400, "Bir projede en fazla 30 sütun olabilir")
		}
		pos := 0
		if mx.Valid {
			pos = int(mx.Int64) + 1
		}
		id, err := c.insert("INSERT INTO kokpit_task_columns (project_id, name, position, is_done) VALUES (?, ?, ?, ?)", pid, name, pos, isDone)
		if err != nil {
			return err
		}
		col = Column{ID: id, Name: name, Position: pos, IsDone: isDone}
		return touchProject(c, pid, s.now())
	})
	if err != nil {
		return nil, err
	}
	return &col, nil
}

// setDone sütundaki görevlerin completed_at'ini sütunun yeni durumuna göre ayarlar.
func setDone(c q, colID int64, done bool, now int64) error {
	if done {
		_, err := c.exec("UPDATE kokpit_tasks SET completed_at = ? WHERE column_id = ? AND completed_at IS NULL", now, colID)
		return err
	}
	_, err := c.exec("UPDATE kokpit_tasks SET completed_at = NULL WHERE column_id = ?", colID)
	return err
}

// UpdateColumn ad, tamamlandı durumu ve sıra (proje sahibi veya manage).
func (s *Store) UpdateColumn(ctx context.Context, a Actor, colID int64, in ColumnInput) (*Column, error) {
	var col Column
	err := s.tx(ctx, func(c q) error {
		pid, member, err := columnAccess(c, a, colID)
		if err != nil {
			return err
		}
		if !CanManageProject(a.Level, member) {
			return errNoManage
		}
		cur, err := getColumn(c, colID)
		if err != nil {
			return err
		}
		now := s.now()
		if in.Name != nil {
			name := cleanText(*in.Name, maxColumnName, false)
			if name == "" {
				return uerr(400, "Sütun adı gerekli")
			}
			if _, err := c.exec("UPDATE kokpit_task_columns SET name = ? WHERE id = ?", name, colID); err != nil {
				return err
			}
		}
		if in.IsDone != nil && *in.IsDone != cur.IsDone {
			if _, err := c.exec("UPDATE kokpit_task_columns SET is_done = ? WHERE id = ?", *in.IsDone, colID); err != nil {
				return err
			}
			if err := setDone(c, colID, *in.IsDone, now); err != nil {
				return err
			}
		}
		if in.Position != nil {
			cols, err := loadColumns(c, pid)
			if err != nil {
				return err
			}
			var ids []int64
			for _, x := range cols {
				if x.ID != colID {
					ids = append(ids, x.ID)
				}
			}
			ids = insertAt(ids, *in.Position, colID)
			for i, id := range ids {
				if _, err := c.exec("UPDATE kokpit_task_columns SET position = ? WHERE id = ? AND project_id = ?", i, id, pid); err != nil {
					return err
				}
			}
		}
		if err := touchProject(c, pid, now); err != nil {
			return err
		}
		col, err = getColumn(c, colID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &col, nil
}

// DeleteColumn sütunu siler. Görev varsa moveTo (aynı projede başka bir sütun) gerekli;
// görevler hedefin sonuna eski sıralarıyla taşınır. Son sütun silinemez.
func (s *Store) DeleteColumn(ctx context.Context, a Actor, colID, moveTo int64) error {
	return s.tx(ctx, func(c q) error {
		pid, member, err := columnAccess(c, a, colID)
		if err != nil {
			return err
		}
		if !CanManageProject(a.Level, member) {
			return errNoManage
		}
		var ncol, ntask int
		if err := c.row("SELECT COUNT(*) FROM kokpit_task_columns WHERE project_id = ?", pid).Scan(&ncol); err != nil {
			return err
		}
		if ncol <= 1 {
			return uerr(400, "Projenin son sütunu silinemez")
		}
		if err := c.row("SELECT COUNT(*) FROM kokpit_tasks WHERE column_id = ?", colID).Scan(&ntask); err != nil {
			return err
		}
		now := s.now()
		if ntask > 0 {
			if moveTo <= 0 {
				return uerr(400, "Sütunda görevler var; taşınacakları sütunu seçin (moveTo)")
			}
			if moveTo == colID {
				return uerr(400, "Görevler silinen sütuna taşınamaz")
			}
			toDone, err := columnInfo(c, pid, moveTo)
			if err != nil {
				return err
			}
			end, err := endPosition(c, moveTo)
			if err != nil {
				return err
			}
			ids, err := idList(c, "SELECT id FROM kokpit_tasks WHERE column_id = ? ORDER BY position, id", colID)
			if err != nil {
				return err
			}
			for i, id := range ids {
				if _, err := c.exec("UPDATE kokpit_tasks SET column_id = ?, position = ?, updated_at = ? WHERE id = ?", moveTo, end+posStep*float64(i), now, id); err != nil {
					return err
				}
			}
			if toDone {
				_, err = c.exec("UPDATE kokpit_tasks SET completed_at = ? WHERE column_id = ? AND completed_at IS NULL", now, moveTo)
			} else {
				_, err = c.exec("UPDATE kokpit_tasks SET completed_at = NULL WHERE column_id = ?", moveTo)
			}
			if err != nil {
				return err
			}
		}
		if _, err := c.exec("DELETE FROM kokpit_task_columns WHERE id = ? AND project_id = ?", colID, pid); err != nil {
			return err
		}
		// sıraları sıkıştır
		cols, err := loadColumns(c, pid)
		if err != nil {
			return err
		}
		for i, x := range cols {
			if x.Position != i {
				if _, err := c.exec("UPDATE kokpit_task_columns SET position = ? WHERE id = ?", i, x.ID); err != nil {
					return err
				}
			}
		}
		return touchProject(c, pid, now)
	})
}

func idList(c q, query string, args ...any) ([]int64, error) {
	var out []int64
	rows, err := c.query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ---------- yapılacaklar listesi ----------

// ChecklistInput madde oluşturma / düzenleme. Position hedef sıra (0'dan başlar).
type ChecklistInput struct {
	Text     *string `json:"text"`
	Done     *bool   `json:"done"`
	Position *int    `json:"position"`
}

func itemAccess(c q, a Actor, itemID int64) (tid, pid int64, member string, err error) {
	if !a.Level.AtLeast(roles.View) || itemID <= 0 {
		return 0, 0, "", errItemNotFound
	}
	var role sql.NullString
	err = c.row(`SELECT ck.task_id, t.project_id, m.role FROM kokpit_task_checklist ck
JOIN kokpit_tasks t ON t.id = ck.task_id
LEFT JOIN kokpit_project_members m ON m.project_id = t.project_id AND m.username = ?
WHERE ck.id = ? AND (? OR m.username IS NOT NULL)`, a.Username, itemID, isManage(a)).Scan(&tid, &pid, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, "", errItemNotFound
	}
	if err != nil {
		return 0, 0, "", err
	}
	if !CanView(a.Level, role.String) {
		return 0, 0, "", errItemNotFound
	}
	return tid, pid, role.String, nil
}

func touchTask(c q, tid, now int64) error {
	_, err := c.exec("UPDATE kokpit_tasks SET updated_at = ? WHERE id = ?", now, tid)
	return err
}

func getItem(c q, id int64) (ChecklistItem, error) {
	var it ChecklistItem
	err := c.row("SELECT id, text, done, position FROM kokpit_task_checklist WHERE id = ?", id).Scan(&it.ID, &it.Text, &it.Done, &it.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return it, errItemNotFound
	}
	return it, err
}

// AddChecklist göreve madde ekler (sona).
func (s *Store) AddChecklist(ctx context.Context, a Actor, tid int64, in ChecklistInput) (*ChecklistItem, error) {
	text := ""
	if in.Text != nil {
		text = cleanText(*in.Text, maxChecklist, false)
	}
	if text == "" {
		return nil, uerr(400, "Madde metni gerekli")
	}
	var it ChecklistItem
	err := s.tx(ctx, func(c q) error {
		_, member, err := taskAccess(c, a, tid)
		if err != nil {
			return err
		}
		if !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		var n int
		var mx sql.NullInt64
		if err := c.row("SELECT COUNT(*), MAX(position) FROM kokpit_task_checklist WHERE task_id = ?", tid).Scan(&n, &mx); err != nil {
			return err
		}
		if n >= maxChecklistLen {
			return uerr(400, "Bir görevde en fazla 200 madde olabilir")
		}
		pos := 0
		if mx.Valid {
			pos = int(mx.Int64) + 1
		}
		id, err := c.insert("INSERT INTO kokpit_task_checklist (task_id, text, done, position) VALUES (?, ?, FALSE, ?)", tid, text, pos)
		if err != nil {
			return err
		}
		it = ChecklistItem{ID: id, Text: text, Position: pos}
		return touchTask(c, tid, s.now())
	})
	if err != nil {
		return nil, err
	}
	return &it, nil
}

// UpdateChecklist maddeyi düzenler / işaretler / sıralar.
func (s *Store) UpdateChecklist(ctx context.Context, a Actor, itemID int64, in ChecklistInput) (*ChecklistItem, error) {
	var it ChecklistItem
	err := s.tx(ctx, func(c q) error {
		tid, _, member, err := itemAccess(c, a, itemID)
		if err != nil {
			return err
		}
		if !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		if in.Text != nil {
			text := cleanText(*in.Text, maxChecklist, false)
			if text == "" {
				return uerr(400, "Madde metni gerekli")
			}
			if _, err := c.exec("UPDATE kokpit_task_checklist SET text = ? WHERE id = ?", text, itemID); err != nil {
				return err
			}
		}
		if in.Done != nil {
			if _, err := c.exec("UPDATE kokpit_task_checklist SET done = ? WHERE id = ?", *in.Done, itemID); err != nil {
				return err
			}
		}
		if in.Position != nil {
			all, err := idList(c, "SELECT id FROM kokpit_task_checklist WHERE task_id = ? AND id <> ? ORDER BY position, id", tid, itemID)
			if err != nil {
				return err
			}
			for i, id := range insertAt(all, *in.Position, itemID) {
				if _, err := c.exec("UPDATE kokpit_task_checklist SET position = ? WHERE id = ? AND task_id = ?", i, id, tid); err != nil {
					return err
				}
			}
		}
		if err := touchTask(c, tid, s.now()); err != nil {
			return err
		}
		it, err = getItem(c, itemID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &it, nil
}

// DeleteChecklist maddeyi siler.
func (s *Store) DeleteChecklist(ctx context.Context, a Actor, itemID int64) error {
	return s.tx(ctx, func(c q) error {
		tid, _, member, err := itemAccess(c, a, itemID)
		if err != nil {
			return err
		}
		if !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		if _, err := c.exec("DELETE FROM kokpit_task_checklist WHERE id = ? AND task_id = ?", itemID, tid); err != nil {
			return err
		}
		return touchTask(c, tid, s.now())
	})
}

// ---------- yorumlar ----------

func commentAccess(c q, a Actor, cid int64) (tid int64, author, member string, err error) {
	if !a.Level.AtLeast(roles.View) || cid <= 0 {
		return 0, "", "", errCommentNotFound
	}
	var role sql.NullString
	err = c.row(`SELECT cm.task_id, cm.author, m.role FROM kokpit_task_comments cm
JOIN kokpit_tasks t ON t.id = cm.task_id
LEFT JOIN kokpit_project_members m ON m.project_id = t.project_id AND m.username = ?
WHERE cm.id = ? AND (? OR m.username IS NOT NULL)`, a.Username, cid, isManage(a)).Scan(&tid, &author, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", "", errCommentNotFound
	}
	if err != nil {
		return 0, "", "", err
	}
	if !CanView(a.Level, role.String) {
		return 0, "", "", errCommentNotFound
	}
	return tid, author, role.String, nil
}

func (s *Store) getComment(c q, cid int64) (*Comment, error) {
	cm := &Comment{}
	var ed sql.NullInt64
	err := c.row("SELECT id, author, body, created_at, edited_at FROM kokpit_task_comments WHERE id = ?", cid).Scan(&cm.ID, &cm.Author, &cm.Body, &cm.CreatedAt, &ed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errCommentNotFound
	}
	if err != nil {
		return nil, err
	}
	cm.EditedAt = ptrInt(ed)
	cm.Author, cm.AuthorName = s.ref(cm.Author)
	return cm, nil
}

// AddComment göreve yorum ekler (izleyiciler dahil her proje üyesi; uygulamada ≥ edit).
// Atananlara ve görevi oluşturana (hâlâ üyelerse) bildirim gider; yazana gitmez.
func (s *Store) AddComment(ctx context.Context, a Actor, tid int64, body string) (*Comment, error) {
	body = cleanText(body, maxComment, true)
	if body == "" {
		return nil, uerr(400, "Yorum boş olamaz")
	}
	var cm *Comment
	var title string
	var recipients []string
	err := s.tx(ctx, func(c q) error {
		pid, member, err := taskAccess(c, a, tid)
		if err != nil {
			return err
		}
		if !CanComment(a.Level, member) {
			return errNoComment
		}
		now := s.now()
		id, err := c.insert("INSERT INTO kokpit_task_comments (task_id, author, body, created_at) VALUES (?, ?, ?, ?)", tid, a.Username, body, now)
		if err != nil {
			return err
		}
		var creator string
		if err := c.row("SELECT title, created_by FROM kokpit_tasks WHERE id = ?", tid).Scan(&title, &creator); err != nil {
			return err
		}
		if recipients, err = stringList(c, `SELECT m.username FROM kokpit_project_members m
WHERE m.project_id = ? AND (m.username = ? OR m.username IN (SELECT username FROM kokpit_task_assignees WHERE task_id = ?))
ORDER BY m.username`, pid, creator, tid); err != nil {
			return err
		}
		if err := touchTask(c, tid, now); err != nil {
			return err
		}
		cm, err = s.getComment(c, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.notify(ctx, a.Username, recipients, "task_comment", "Görevine yorum yapıldı", title, link("/gorevler?gorev=", tid))
	return cm, nil
}

// UpdateComment yorumu düzenler (sadece yazarı).
func (s *Store) UpdateComment(ctx context.Context, a Actor, cid int64, body string) (*Comment, error) {
	body = cleanText(body, maxComment, true)
	if body == "" {
		return nil, uerr(400, "Yorum boş olamaz")
	}
	var cm *Comment
	err := s.tx(ctx, func(c q) error {
		_, author, member, err := commentAccess(c, a, cid)
		if err != nil {
			return err
		}
		if !CanEditComment(a.Level, member, author == a.Username) {
			return uerr(403, "Yorumu sadece yazan düzenleyebilir")
		}
		if _, err := c.exec("UPDATE kokpit_task_comments SET body = ?, edited_at = ? WHERE id = ? AND author = ?", body, s.now(), cid, a.Username); err != nil {
			return err
		}
		cm, err = s.getComment(c, cid)
		return err
	})
	return cm, err
}

// DeleteComment yorumu siler (yazarı veya proje sahibi).
func (s *Store) DeleteComment(ctx context.Context, a Actor, cid int64) error {
	return s.tx(ctx, func(c q) error {
		tid, author, member, err := commentAccess(c, a, cid)
		if err != nil {
			return err
		}
		if !CanDeleteComment(a.Level, member, author == a.Username) {
			return uerr(403, "Yorumu sadece yazan veya proje sahibi silebilir")
		}
		_, err = c.exec("DELETE FROM kokpit_task_comments WHERE id = ? AND task_id = ?", cid, tid)
		return err
	})
}
