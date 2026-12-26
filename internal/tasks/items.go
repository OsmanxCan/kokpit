package tasks

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// UserRef kullanıcı adı ve görünen adı.
type UserRef struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

// ChecklistItem yapılacaklar listesi maddesi.
type ChecklistItem struct {
	ID       int64  `json:"id"`
	Text     string `json:"text"`
	Done     bool   `json:"done"`
	Position int    `json:"position"`
}

// Comment görev yorumu (Markdown).
type Comment struct {
	ID         int64  `json:"id"`
	Author     string `json:"author"`
	AuthorName string `json:"authorName"`
	Body       string `json:"body"`
	CreatedAt  int64  `json:"createdAt"`
	EditedAt   *int64 `json:"editedAt"`
}

// Attachment görev eki (internal/attachments kaydı).
type Attachment struct {
	ID        int64  `json:"id"`
	Filename  string `json:"filename"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"createdAt"`
	URL       string `json:"url"`
}

// Task GET /api/tasks/{id}.
type Task struct {
	ID          int64           `json:"id"`
	ProjectID   int64           `json:"projectId"`
	ColumnID    int64           `json:"columnId"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Priority    int             `json:"priority"`
	DueAt       *int64          `json:"dueAt"`
	Position    float64         `json:"position"`
	Assignees   []UserRef       `json:"assignees"`
	Labels      []string        `json:"labels"`
	Checklist   []ChecklistItem `json:"checklist"`
	Comments    []Comment       `json:"comments"`
	Attachments []Attachment    `json:"attachments"`
	CreatedBy   string          `json:"createdBy"`
	CreatedAt   int64           `json:"createdAt"`
	UpdatedAt   int64           `json:"updatedAt"`
	CompletedAt *int64          `json:"completedAt"`
	Version     int             `json:"version"`
	CanEdit     bool            `json:"canEdit"`
	// Sözleşmeye ek: arayüz yorum kutusu ve yorum silme düğmesi için.
	CanComment bool   `json:"canComment"`
	MyRole     string `json:"myRole"`
}

// ChecklistCount liste görünümündeki özet.
type ChecklistCount struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// TaskItem GET /api/projects/{id}/tasks öğesi. Proje alanları sadece /api/tasks/mine'da.
type TaskItem struct {
	ID           int64          `json:"id"`
	ColumnID     int64          `json:"columnId"`
	Title        string         `json:"title"`
	Priority     int            `json:"priority"`
	DueAt        *int64         `json:"dueAt"`
	Position     float64        `json:"position"`
	Assignees    []string       `json:"assignees"`
	Labels       []string       `json:"labels"`
	Checklist    ChecklistCount `json:"checklist"`
	Comments     int            `json:"comments"`
	Attachments  int            `json:"attachments"`
	CompletedAt  *int64         `json:"completedAt"`
	UpdatedAt    int64          `json:"updatedAt"`
	ProjectID    int64          `json:"projectId,omitempty"`
	ProjectName  string         `json:"projectName,omitempty"`
	ProjectColor *string        `json:"projectColor,omitempty"`
}

// OptInt64 JSON'da alan yok / null / sayı ayrımı (dueAt: null = temizle).
type OptInt64 struct {
	Set   bool
	Value *int64
}

// UnmarshalJSON null'u da yakalar.
func (o *OptInt64) UnmarshalJSON(b []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		o.Value = nil
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	o.Value = &v
	return nil
}

// TaskInput görev oluşturma / düzenleme.
type TaskInput struct {
	Title       *string   `json:"title"`
	ColumnID    *int64    `json:"columnId"`
	Description *string   `json:"description"`
	Priority    *int      `json:"priority"`
	DueAt       OptInt64  `json:"dueAt"`
	Assignees   *[]string `json:"assignees"`
	Labels      *[]string `json:"labels"`
	Version     *int      `json:"version"`
}

const maxDue = 253402300799 // 9999-12-31

func checkPriority(p int) error {
	if p < 0 || p > 3 {
		return uerr(400, "Öncelik 0–3 arasında olmalı (0 yok, 1 düşük, 2 orta, 3 yüksek)")
	}
	return nil
}

func checkDue(v *int64) error {
	if v != nil && (*v <= 0 || *v > maxDue) {
		return uerr(400, "Geçersiz bitiş tarihi")
	}
	return nil
}

// ---------- okuma ----------

func (s *Store) loadTask(c q, a Actor, tid int64, member string) (*Task, error) {
	t := &Task{Assignees: []UserRef{}, Labels: []string{}, Checklist: []ChecklistItem{}, Comments: []Comment{}, Attachments: []Attachment{}}
	var desc sql.NullString
	var due, done sql.NullInt64
	err := c.row(`SELECT id, project_id, column_id, title, description, priority, due_at, position, created_by, created_at, updated_at, completed_at, version
FROM kokpit_tasks WHERE id = ?`, tid).Scan(&t.ID, &t.ProjectID, &t.ColumnID, &t.Title, &desc, &t.Priority, &due, &t.Position,
		&t.CreatedBy, &t.CreatedAt, &t.UpdatedAt, &done, &t.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Description, t.DueAt, t.CompletedAt = desc.String, ptrInt(due), ptrInt(done)
	t.CreatedBy = s.username(t.CreatedBy)
	t.CanEdit = CanEditTasks(a.Level, member)
	t.CanComment = CanComment(a.Level, member)
	t.MyRole = EffectiveRole(a.Level, member)

	as, err := stringList(c, "SELECT username FROM kokpit_task_assignees WHERE task_id = ? ORDER BY username", tid)
	if err != nil {
		return nil, err
	}
	for _, id := range as {
		u, dn := s.ref(id)
		t.Assignees = append(t.Assignees, UserRef{Username: u, DisplayName: dn})
	}
	sort.SliceStable(t.Assignees, func(i, j int) bool { return t.Assignees[i].Username < t.Assignees[j].Username })
	if t.Labels, err = stringList(c, "SELECT label FROM kokpit_task_labels WHERE task_id = ? ORDER BY label", tid); err != nil {
		return nil, err
	}
	if t.Checklist, err = loadChecklist(c, tid); err != nil {
		return nil, err
	}
	rows, err := c.query("SELECT id, author, body, created_at, edited_at FROM kokpit_task_comments WHERE task_id = ? ORDER BY created_at, id", tid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var cm Comment
		var ed sql.NullInt64
		if err := rows.Scan(&cm.ID, &cm.Author, &cm.Body, &cm.CreatedAt, &ed); err != nil {
			rows.Close()
			return nil, err
		}
		cm.EditedAt = ptrInt(ed)
		cm.Author, cm.AuthorName = s.ref(cm.Author)
		t.Comments = append(t.Comments, cm)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = c.query("SELECT id, filename, mime, size, created_at FROM kokpit_attachments WHERE kind = 'task' AND ref_id = ? ORDER BY id", tid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var at Attachment
		if err := rows.Scan(&at.ID, &at.Filename, &at.Mime, &at.Size, &at.CreatedAt); err != nil {
			return nil, err
		}
		at.URL = "/api/attachments/" + strconv.FormatInt(at.ID, 10)
		t.Attachments = append(t.Attachments, at)
	}
	return t, rows.Err()
}

func stringList(c q, query string, args ...any) ([]string, error) {
	out := []string{}
	rows, err := c.query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func loadChecklist(c q, tid int64) ([]ChecklistItem, error) {
	out := []ChecklistItem{}
	rows, err := c.query("SELECT id, text, done, position FROM kokpit_task_checklist WHERE task_id = ? ORDER BY position, id", tid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it ChecklistItem
		if err := rows.Scan(&it.ID, &it.Text, &it.Done, &it.Position); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// GetTask görev ayrıntısı.
func (s *Store) GetTask(ctx context.Context, a Actor, tid int64) (*Task, error) {
	var t *Task
	err := s.read(ctx, func(c q) error {
		_, member, err := taskAccess(c, a, tid)
		if err != nil {
			return err
		}
		t, err = s.loadTask(c, a, tid, member)
		return err
	})
	return t, err
}

// ListFilter proje görev listesi filtreleri.
type ListFilter struct {
	Assignee string
	Label    string
	Query    string
}

const itemCols = "t.id, t.column_id, t.title, t.priority, t.due_at, t.position, t.completed_at, t.updated_at"

func scanItem(rows *sql.Rows, extra ...any) (TaskItem, error) {
	var it TaskItem
	var due, done sql.NullInt64
	dst := append([]any{&it.ID, &it.ColumnID, &it.Title, &it.Priority, &due, &it.Position, &done, &it.UpdatedAt}, extra...)
	if err := rows.Scan(dst...); err != nil {
		return it, err
	}
	it.DueAt, it.CompletedAt = ptrInt(due), ptrInt(done)
	it.Assignees, it.Labels = []string{}, []string{}
	return it, nil
}

// ListTasks projenin görevleri (sütun ve sıraya göre).
func (s *Store) ListTasks(ctx context.Context, a Actor, pid int64, f ListFilter) ([]TaskItem, error) {
	out := []TaskItem{}
	err := s.read(ctx, func(c q) error {
		out = out[:0]
		if _, err := projectAccess(c, a, pid); err != nil {
			return err
		}
		where, args := []string{"t.project_id = ?"}, []any{pid}
		if name := strings.TrimSpace(f.Assignee); name != "" {
			u, _ := userref.ID(s.Names, name) // bilinmeyen kullanıcı: "" hiçbir satırla eşleşmez
			where = append(where, "EXISTS (SELECT 1 FROM kokpit_task_assignees x WHERE x.task_id = t.id AND x.username = ?)")
			args = append(args, u)
		}
		if l := cleanText(f.Label, maxLabel, false); l != "" {
			where = append(where, "EXISTS (SELECT 1 FROM kokpit_task_labels x WHERE x.task_id = t.id AND x.label = ?)")
			args = append(args, l)
		}
		if qs := cleanText(f.Query, maxQuery, false); qs != "" {
			where = append(where, "(LOWER(t.title) LIKE ? ESCAPE '!' OR LOWER(t.description) LIKE ? ESCAPE '!')")
			p := likePattern(qs)
			args = append(args, p, p)
		}
		rows, err := c.query("SELECT "+itemCols+" FROM kokpit_tasks t JOIN kokpit_task_columns col ON col.id = t.column_id WHERE "+
			strings.Join(where, " AND ")+" ORDER BY col.position, t.column_id, t.position, t.id", args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			it, err := scanItem(rows)
			if err != nil {
				rows.Close()
				return err
			}
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if err := fillItems(c, out); err != nil {
			return err
		}
		for i := range out {
			out[i].Assignees = s.usernames(out[i].Assignees)
		}
		return nil
	})
	return out, err
}

// fillItems atananları, etiketleri ve sayıları toplu sorgularla doldurur.
// Kimlikler bu kişinin erişebildiği görevlerden gelir (önceki sorgu üyelikle sınırlı).
func fillItems(c q, items []TaskItem) error {
	const chunk = 500
	for start := 0; start < len(items); start += chunk {
		end := min(start+chunk, len(items))
		part := items[start:end]
		idx := map[int64]*TaskItem{}
		args := make([]any, len(part))
		for i := range part {
			idx[part[i].ID] = &part[i]
			args[i] = part[i].ID
		}
		in := "(" + placeholders(len(part)) + ")"
		type pair struct {
			id int64
			s  string
		}
		pairs := func(query string) ([]pair, error) {
			rows, err := c.query(query, args...)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []pair
			for rows.Next() {
				var p pair
				if err := rows.Scan(&p.id, &p.s); err != nil {
					return nil, err
				}
				out = append(out, p)
			}
			return out, rows.Err()
		}
		ps, err := pairs("SELECT task_id, username FROM kokpit_task_assignees WHERE task_id IN " + in + " ORDER BY username")
		if err != nil {
			return err
		}
		for _, p := range ps {
			idx[p.id].Assignees = append(idx[p.id].Assignees, p.s)
		}
		if ps, err = pairs("SELECT task_id, label FROM kokpit_task_labels WHERE task_id IN " + in + " ORDER BY label"); err != nil {
			return err
		}
		for _, p := range ps {
			idx[p.id].Labels = append(idx[p.id].Labels, p.s)
		}
		counts := func(query string, set func(it *TaskItem, a, b int)) error {
			rows, err := c.query(query, args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id int64
				var a, b int
				if err := rows.Scan(&id, &a, &b); err != nil {
					return err
				}
				set(idx[id], a, b)
			}
			return rows.Err()
		}
		if err := counts("SELECT task_id, COUNT(*), SUM(CASE WHEN done THEN 1 ELSE 0 END) FROM kokpit_task_checklist WHERE task_id IN "+in+" GROUP BY task_id",
			func(it *TaskItem, total, done int) { it.Checklist = ChecklistCount{Done: done, Total: total} }); err != nil {
			return err
		}
		if err := counts("SELECT task_id, COUNT(*), 0 FROM kokpit_task_comments WHERE task_id IN "+in+" GROUP BY task_id",
			func(it *TaskItem, n, _ int) { it.Comments = n }); err != nil {
			return err
		}
		if err := counts("SELECT ref_id, COUNT(*), 0 FROM kokpit_attachments WHERE kind = 'task' AND ref_id IN "+in+" GROUP BY ref_id",
			func(it *TaskItem, n, _ int) { it.Attachments = n }); err != nil {
			return err
		}
	}
	return nil
}

// Mine aralıkları.
const (
	RangeAll     = "all"
	RangeWeek    = "week"
	RangeOverdue = "overdue"
)

// MyTasks bana atanan görevler (arşivlenmemiş ve üyesi olduğum projelerde).
// all: hepsi (açıklar önce); week: önümüzdeki 7 gün içinde bitecek açık görevler;
// overdue: süresi geçmiş açık görevler.
func (s *Store) MyTasks(ctx context.Context, a Actor, rng string) ([]TaskItem, error) {
	out := []TaskItem{}
	now := s.now()
	where, args := "", []any{a.Username, a.Username, isManage(a)}
	switch rng {
	case "", RangeAll:
	case RangeWeek:
		where = " AND t.completed_at IS NULL AND t.due_at IS NOT NULL AND t.due_at >= ? AND t.due_at <= ?"
		args = append(args, now, now+7*86400)
	case RangeOverdue:
		where = " AND t.completed_at IS NULL AND t.due_at IS NOT NULL AND t.due_at < ?"
		args = append(args, now)
	default:
		return nil, uerr(400, "Geçersiz aralık: all, week veya overdue olmalı")
	}
	if !a.Level.AtLeast(roles.View) {
		return out, nil
	}
	err := s.read(ctx, func(c q) error {
		out = out[:0]
		rows, err := c.query(`SELECT `+itemCols+`, p.id, p.name, p.color FROM kokpit_tasks t
JOIN kokpit_task_assignees ta ON ta.task_id = t.id AND ta.username = ?
JOIN kokpit_projects p ON p.id = t.project_id
LEFT JOIN kokpit_project_members m ON m.project_id = p.id AND m.username = ?
WHERE p.archived = FALSE AND (? OR m.username IS NOT NULL)`+where+`
ORDER BY CASE WHEN t.completed_at IS NULL THEN 0 ELSE 1 END, CASE WHEN t.due_at IS NULL THEN 1 ELSE 0 END, t.due_at, t.id`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var color sql.NullString
			var pid int64
			var pname string
			it, err := scanItem(rows, &pid, &pname, &color)
			if err != nil {
				rows.Close()
				return err
			}
			it.ProjectID, it.ProjectName = pid, pname
			cs := color.String
			it.ProjectColor = &cs
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if err := fillItems(c, out); err != nil {
			return err
		}
		for i := range out {
			out[i].Assignees = s.usernames(out[i].Assignees)
		}
		return nil
	})
	return out, err
}

// ---------- yazma ----------

// checkAssignees atanacak kişilerin (kimlikler) hepsi proje üyesi mi? name hata
// mesajı için kimliği kullanıcı adına çevirir.
func checkAssignees(c q, pid int64, users []string, name func(string) string) error {
	if len(users) == 0 {
		return nil
	}
	args := []any{pid}
	for _, u := range users {
		args = append(args, u)
	}
	got, err := stringList(c, "SELECT username FROM kokpit_project_members WHERE project_id = ? AND username IN ("+placeholders(len(users))+")", args...)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, u := range got {
		have[u] = true
	}
	for _, u := range users {
		if !have[u] {
			return uerr(400, "Atanan kişi projenin üyesi olmalı: "+name(u))
		}
	}
	return nil
}

// columnInfo sütun projeye ait mi ve tamamlandı sütunu mu?
func columnInfo(c q, pid, colID int64) (isDone bool, err error) {
	err = c.row("SELECT is_done FROM kokpit_task_columns WHERE id = ? AND project_id = ?", colID, pid).Scan(&isDone)
	if errors.Is(err, sql.ErrNoRows) {
		return false, uerr(400, "Sütun bu projede bulunamadı")
	}
	return isDone, err
}

func touchProject(c q, pid, now int64) error {
	_, err := c.exec("UPDATE kokpit_projects SET updated_at = ? WHERE id = ?", now, pid)
	return err
}

// endPosition sütunun sonundaki sıra.
func endPosition(c q, colID int64) (float64, error) {
	var mx sql.NullFloat64
	if err := c.row("SELECT MAX(position) FROM kokpit_tasks WHERE column_id = ?", colID).Scan(&mx); err != nil {
		return 0, err
	}
	if !mx.Valid {
		return posStep, nil
	}
	return mx.Float64 + posStep, nil
}

// CreateTask projede görev oluşturur (sütunun sonuna).
func (s *Store) CreateTask(ctx context.Context, a Actor, pid int64, in TaskInput) (*Task, error) {
	title := ""
	if in.Title != nil {
		title = cleanText(*in.Title, maxTitle, false)
	}
	if title == "" {
		return nil, uerr(400, "Görev başlığı gerekli")
	}
	desc := ""
	if in.Description != nil {
		desc = cleanText(*in.Description, maxDescription, true)
	}
	prio := 0
	if in.Priority != nil {
		prio = *in.Priority
	}
	if err := checkPriority(prio); err != nil {
		return nil, err
	}
	if err := checkDue(in.DueAt.Value); err != nil {
		return nil, err
	}
	var assignees, labels []string
	var err error
	if in.Assignees != nil {
		if assignees, err = cleanUsernames(*in.Assignees, maxAssignees, "Bir göreve"); err != nil {
			return nil, err
		}
		if assignees, err = s.toIDs(assignees, errNotAssignable); err != nil {
			return nil, err
		}
	}
	if in.Labels != nil {
		if labels, err = cleanLabels(*in.Labels); err != nil {
			return nil, err
		}
	}
	var t *Task
	err = s.tx(ctx, func(c q) error {
		member, err := projectAccess(c, a, pid)
		if err != nil {
			return err
		}
		if !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		var colID int64
		if in.ColumnID != nil && *in.ColumnID > 0 {
			colID = *in.ColumnID
		} else {
			err := c.row("SELECT id FROM kokpit_task_columns WHERE project_id = ? ORDER BY position, id LIMIT 1", pid).Scan(&colID)
			if errors.Is(err, sql.ErrNoRows) {
				return uerr(400, "Projede sütun yok; önce bir sütun ekleyin")
			}
			if err != nil {
				return err
			}
		}
		isDone, err := columnInfo(c, pid, colID)
		if err != nil {
			return err
		}
		if err := checkAssignees(c, pid, assignees, s.username); err != nil {
			return err
		}
		pos, err := endPosition(c, colID)
		if err != nil {
			return err
		}
		now := s.now()
		var completed any
		if isDone {
			completed = now
		}
		tid, err := c.insert(`INSERT INTO kokpit_tasks (project_id, column_id, title, description, priority, due_at, position, created_by, created_at, updated_at, completed_at, version)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`, pid, colID, title, desc, prio, nullInt(in.DueAt.Value), pos, a.Username, now, now, completed)
		if err != nil {
			return err
		}
		for _, u := range assignees {
			if _, err := c.exec("INSERT INTO kokpit_task_assignees (task_id, username) VALUES (?, ?)", tid, u); err != nil {
				return err
			}
		}
		for _, l := range labels {
			if _, err := c.exec("INSERT INTO kokpit_task_labels (task_id, label) VALUES (?, ?)", tid, l); err != nil {
				return err
			}
		}
		if err := touchProject(c, pid, now); err != nil {
			return err
		}
		t, err = s.loadTask(c, a, tid, member)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.notifyAssigned(ctx, a.Username, t, assignees)
	return t, nil
}

func (s *Store) notifyAssigned(ctx context.Context, actor string, t *Task, users []string) {
	s.notify(ctx, actor, users, "task_assigned", "Sana bir görev atandı", t.Title, link("/gorevler?gorev=", t.ID))
}

var errConflictMarker = uerr(409, "Görev başka bir yerde değiştirildi")

func errNotAssignable(name string) error {
	return uerr(400, "Atanan kişi projenin üyesi olmalı: "+workspace.CleanText(name, maxUsername, false))
}

// UpdateTask görevi düzenler (iyimser sürüm kontrolü: version uyuşmazsa *ConflictError).
func (s *Store) UpdateTask(ctx context.Context, a Actor, tid int64, in TaskInput) (*Task, error) {
	if in.Version == nil {
		return nil, errVersionRequired
	}
	sets, args := []string{}, []any{}
	if in.Title != nil {
		title := cleanText(*in.Title, maxTitle, false)
		if title == "" {
			return nil, uerr(400, "Görev başlığı gerekli")
		}
		sets, args = append(sets, "title = ?"), append(args, title)
	}
	if in.Description != nil {
		sets, args = append(sets, "description = ?"), append(args, cleanText(*in.Description, maxDescription, true))
	}
	if in.Priority != nil {
		if err := checkPriority(*in.Priority); err != nil {
			return nil, err
		}
		sets, args = append(sets, "priority = ?"), append(args, *in.Priority)
	}
	if err := checkDue(in.DueAt.Value); err != nil {
		return nil, err
	}
	var assignees, labels []string
	var err error
	if in.Assignees != nil {
		if assignees, err = cleanUsernames(*in.Assignees, maxAssignees, "Bir göreve"); err != nil {
			return nil, err
		}
		if assignees, err = s.toIDs(assignees, errNotAssignable); err != nil {
			return nil, err
		}
	}
	if in.Labels != nil {
		if labels, err = cleanLabels(*in.Labels); err != nil {
			return nil, err
		}
	}
	var t, current *Task
	var added []string
	err = s.tx(ctx, func(c q) error {
		added = added[:0]
		pid, member, err := taskAccess(c, a, tid)
		if err != nil {
			return err
		}
		if !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		var oldDue sql.NullInt64
		var ver int
		if err := c.row("SELECT due_at, version FROM kokpit_tasks WHERE id = ?", tid).Scan(&oldDue, &ver); err != nil {
			return err
		}
		if ver != *in.Version {
			if current, err = s.loadTask(c, a, tid, member); err != nil {
				return err
			}
			return errConflictMarker
		}
		if in.Assignees != nil {
			if err := checkAssignees(c, pid, assignees, s.username); err != nil {
				return err
			}
		}
		now := s.now()
		ss, aa := append([]string{}, sets...), append([]any{}, args...)
		if in.DueAt.Set {
			ss, aa = append(ss, "due_at = ?"), append(aa, nullInt(in.DueAt.Value))
			changed := (in.DueAt.Value == nil) != !oldDue.Valid || (in.DueAt.Value != nil && *in.DueAt.Value != oldDue.Int64)
			if changed {
				ss = append(ss, "due_notified_at = NULL")
			}
		}
		ss, aa = append(ss, "version = version + 1", "updated_at = ?"), append(aa, now, tid, *in.Version)
		r, err := c.exec("UPDATE kokpit_tasks SET "+strings.Join(ss, ", ")+" WHERE id = ? AND version = ?", aa...)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 { // arada başka biri değiştirdi
			if current, err = s.loadTask(c, a, tid, member); err != nil {
				return err
			}
			return errConflictMarker
		}
		if in.Assignees != nil {
			old, err := stringList(c, "SELECT username FROM kokpit_task_assignees WHERE task_id = ?", tid)
			if err != nil {
				return err
			}
			rm, add := diff(old, assignees)
			for _, u := range rm {
				if _, err := c.exec("DELETE FROM kokpit_task_assignees WHERE task_id = ? AND username = ?", tid, u); err != nil {
					return err
				}
			}
			for _, u := range add {
				if _, err := c.exec("INSERT INTO kokpit_task_assignees (task_id, username) VALUES (?, ?)", tid, u); err != nil {
					return err
				}
			}
			added = add
		}
		if in.Labels != nil {
			old, err := stringList(c, "SELECT label FROM kokpit_task_labels WHERE task_id = ?", tid)
			if err != nil {
				return err
			}
			rm, add := diff(old, labels)
			for _, l := range rm {
				if _, err := c.exec("DELETE FROM kokpit_task_labels WHERE task_id = ? AND label = ?", tid, l); err != nil {
					return err
				}
			}
			for _, l := range add {
				if _, err := c.exec("INSERT INTO kokpit_task_labels (task_id, label) VALUES (?, ?)", tid, l); err != nil {
					return err
				}
			}
		}
		if err := touchProject(c, pid, now); err != nil {
			return err
		}
		t, err = s.loadTask(c, a, tid, member)
		return err
	})
	if errors.Is(err, errConflictMarker) && current != nil {
		return nil, &ConflictError{Current: current}
	}
	if err != nil {
		return nil, err
	}
	s.notifyAssigned(ctx, a.Username, t, added)
	return t, nil
}

// diff eski ve yeni listeden çıkarılanlar ve eklenenler (yeni listenin sırasıyla).
func diff(old, cur []string) (removed, added []string) {
	o, n := map[string]bool{}, map[string]bool{}
	for _, x := range old {
		o[x] = true
	}
	for _, x := range cur {
		n[x] = true
		if !o[x] {
			added = append(added, x)
		}
	}
	for _, x := range old {
		if !n[x] {
			removed = append(removed, x)
		}
	}
	sort.Strings(removed)
	return removed, added
}

// MoveInput görev taşıma. BeforeID taşınan görevin hemen üstünde (önünde), AfterID
// hemen altında (arkasında) kalacak görev; ikisi de yoksa sütunun sonuna.
type MoveInput struct {
	ColumnID int64 `json:"columnId"`
	BeforeID int64 `json:"beforeId"`
	AfterID  int64 `json:"afterId"`
}

// MoveTask görevi sütuna/sıraya taşır. Tamamlandı sütununa girerken completed_at
// yazılır, çıkarken temizlenir.
func (s *Store) MoveTask(ctx context.Context, a Actor, tid int64, in MoveInput) (float64, error) {
	if in.ColumnID <= 0 {
		return 0, uerr(400, "Hedef sütun (columnId) gerekli")
	}
	if in.BeforeID == tid || in.AfterID == tid {
		return 0, uerr(400, "Görev kendisine göre konumlanamaz")
	}
	var pos float64
	err := s.tx(ctx, func(c q) error {
		pid, member, err := taskAccess(c, a, tid)
		if err != nil {
			return err
		}
		if !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		toDone, err := columnInfo(c, pid, in.ColumnID)
		if err != nil {
			return err
		}
		var fromDone bool
		var completed sql.NullInt64
		if err := c.row(`SELECT col.is_done, t.completed_at FROM kokpit_tasks t JOIN kokpit_task_columns col ON col.id = t.column_id WHERE t.id = ?`, tid).
			Scan(&fromDone, &completed); err != nil {
			return err
		}
		// hedef sütundaki diğer görevler (kilitlenerek: aynı anda iki taşıma aynı arayı almasın)
		lock := " FOR UPDATE"
		rows, err := c.query("SELECT id, position FROM kokpit_tasks WHERE column_id = ? AND id <> ? ORDER BY position, id"+lock, in.ColumnID, tid)
		if err != nil {
			return err
		}
		var ids []int64
		var ps []float64
		for rows.Next() {
			var id int64
			var p float64
			if err := rows.Scan(&id, &p); err != nil {
				rows.Close()
				return err
			}
			ids, ps = append(ids, id), append(ps, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		idx, ok := placement(ids, in.BeforeID, in.AfterID)
		if !ok {
			return uerr(400, "Komşu görev hedef sütunda bulunamadı; listeyi yenileyin")
		}
		now := s.now()
		p, ok := positionAt(ps, idx)
		if !ok { // ara çok daraldı: sütunu yeniden numarala
			all := insertAt(ids, idx, tid)
			np := renumber(len(all))
			for i, id := range all {
				if id == tid {
					p = np[i]
					continue
				}
				if _, err := c.exec("UPDATE kokpit_tasks SET position = ? WHERE id = ?", np[i], id); err != nil {
					return err
				}
			}
		}
		var comp any
		switch {
		case !toDone:
			comp = nil
		case fromDone && completed.Valid:
			comp = completed.Int64
		default:
			comp = now
		}
		if _, err := c.exec("UPDATE kokpit_tasks SET column_id = ?, position = ?, completed_at = ?, updated_at = ? WHERE id = ? AND project_id = ?",
			in.ColumnID, p, comp, now, tid, pid); err != nil {
			return err
		}
		pos = p
		return touchProject(c, pid, now)
	})
	return pos, err
}

// DeleteTask görevi ve eklerini siler.
func (s *Store) DeleteTask(ctx context.Context, a Actor, tid int64) error {
	err := s.tx(ctx, func(c q) error {
		pid, member, err := taskAccess(c, a, tid)
		if err != nil {
			return err
		}
		if !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		if _, err := c.exec("DELETE FROM kokpit_tasks WHERE id = ? AND project_id = ?", tid, pid); err != nil {
			return err
		}
		return touchProject(c, pid, s.now())
	})
	if err == nil {
		s.deleteAttachments(ctx, []int64{tid})
	}
	return err
}

// CanAccessTask ekler için: okuma = projeyi görebilen, yazma = görevi düzenleyebilen.
// Erişim yoksa 404, yazma yetkisi yoksa 403 (*workspace.Error).
func (s *Store) CanAccessTask(ctx context.Context, a Actor, tid int64, write bool) error {
	return s.read(ctx, func(c q) error {
		_, member, err := taskAccess(c, a, tid)
		if err != nil {
			return err
		}
		if write && !CanEditTasks(a.Level, member) {
			return errNoEdit
		}
		return nil
	})
}
