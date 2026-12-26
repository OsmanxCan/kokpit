package tasks

import (
	"context"
	"database/sql"
	"errors"
	"sort"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// ProjectSummary GET /api/projects öğesi.
type ProjectSummary struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
	Owner       string `json:"owner"`
	Archived    bool   `json:"archived"`
	MyRole      string `json:"myRole"`
	Members     int    `json:"members"`
	Open        int    `json:"open"`
	Done        int    `json:"done"`
	UpdatedAt   int64  `json:"updatedAt"`
}

// Member proje üyesi.
type Member struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
}

// Column Kanban sütunu.
type Column struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	IsDone   bool   `json:"isDone"`
}

// Project GET /api/projects/{id}.
type Project struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Color       string   `json:"color"`
	Owner       string   `json:"owner"`
	Archived    bool     `json:"archived"`
	CreatedAt   int64    `json:"createdAt"`
	UpdatedAt   int64    `json:"updatedAt"`
	MyRole      string   `json:"myRole"`
	Members     []Member `json:"members"`
	Columns     []Column `json:"columns"`
}

func isManage(a Actor) bool { return a.Level.AtLeast(roles.Manage) }

// projectAccess projeye erişimi SQL'de üyelikle kontrol eder ve kişinin üyelik
// rolünü döner. Üye değilse (ve manage değilse) proje yokmuş gibi 404.
func projectAccess(c q, a Actor, pid int64) (member string, err error) {
	if !a.Level.AtLeast(roles.View) || pid <= 0 {
		return "", errProjectNotFound
	}
	var role sql.NullString
	err = c.row(`SELECT m.role FROM kokpit_projects p
LEFT JOIN kokpit_project_members m ON m.project_id = p.id AND m.username = ?
WHERE p.id = ? AND (? OR m.username IS NOT NULL)`, a.Username, pid, isManage(a)).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errProjectNotFound
	}
	if err != nil {
		return "", err
	}
	if !CanView(a.Level, role.String) {
		return "", errProjectNotFound
	}
	return role.String, nil
}

// taskAccess görevin projesini ve kişinin o projedeki üyelik rolünü döner (SQL'de üyelikle).
func taskAccess(c q, a Actor, tid int64) (pid int64, member string, err error) {
	if !a.Level.AtLeast(roles.View) || tid <= 0 {
		return 0, "", errTaskNotFound
	}
	var role sql.NullString
	err = c.row(`SELECT t.project_id, m.role FROM kokpit_tasks t
LEFT JOIN kokpit_project_members m ON m.project_id = t.project_id AND m.username = ?
WHERE t.id = ? AND (? OR m.username IS NOT NULL)`, a.Username, tid, isManage(a)).Scan(&pid, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", errTaskNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if !CanView(a.Level, role.String) {
		return 0, "", errTaskNotFound
	}
	return pid, role.String, nil
}

// ListProjects kişinin üyesi olduğu (manage: bütün) projeler.
func (s *Store) ListProjects(ctx context.Context, a Actor, archived bool) ([]ProjectSummary, error) {
	out := []ProjectSummary{}
	if !a.Level.AtLeast(roles.View) {
		return out, nil
	}
	err := s.read(ctx, func(c q) error {
		out = out[:0]
		rows, err := c.query(`SELECT p.id, p.name, p.description, p.color, p.owner, p.archived, p.updated_at, m.role,
(SELECT COUNT(*) FROM kokpit_project_members x WHERE x.project_id = p.id),
(SELECT COUNT(*) FROM kokpit_tasks t WHERE t.project_id = p.id AND t.completed_at IS NULL),
(SELECT COUNT(*) FROM kokpit_tasks t WHERE t.project_id = p.id AND t.completed_at IS NOT NULL)
FROM kokpit_projects p
LEFT JOIN kokpit_project_members m ON m.project_id = p.id AND m.username = ?
WHERE p.archived = ? AND (? OR m.username IS NOT NULL)
ORDER BY p.updated_at DESC, p.id DESC`, a.Username, archived, isManage(a))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p ProjectSummary
			var desc, color, role sql.NullString
			if err := rows.Scan(&p.ID, &p.Name, &desc, &color, &p.Owner, &p.Archived, &p.UpdatedAt, &role, &p.Members, &p.Open, &p.Done); err != nil {
				return err
			}
			p.Description, p.Color = desc.String, color.String
			p.Owner = s.username(p.Owner)
			p.MyRole = EffectiveRole(a.Level, role.String)
			if p.MyRole == "" {
				continue
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) loadProject(c q, a Actor, pid int64, member string) (*Project, error) {
	p := &Project{Members: []Member{}, Columns: []Column{}}
	var desc, color sql.NullString
	err := c.row("SELECT id, name, description, color, owner, archived, created_at, updated_at FROM kokpit_projects WHERE id = ?", pid).
		Scan(&p.ID, &p.Name, &desc, &color, &p.Owner, &p.Archived, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	p.Description, p.Color = desc.String, color.String
	p.Owner = s.username(p.Owner)
	p.MyRole = EffectiveRole(a.Level, member)
	rows, err := c.query("SELECT username, role FROM kokpit_project_members WHERE project_id = ? ORDER BY username", pid)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m Member
		var id string
		if err := rows.Scan(&id, &m.Role); err != nil {
			rows.Close()
			return nil, err
		}
		m.Username, m.DisplayName = s.ref(id)
		p.Members = append(p.Members, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(p.Members, func(i, j int) bool { return p.Members[i].Username < p.Members[j].Username })
	cols, err := loadColumns(c, pid)
	if err != nil {
		return nil, err
	}
	p.Columns = cols
	return p, nil
}

func loadColumns(c q, pid int64) ([]Column, error) {
	out := []Column{}
	rows, err := c.query("SELECT id, name, position, is_done FROM kokpit_task_columns WHERE project_id = ? ORDER BY position, id", pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var col Column
		if err := rows.Scan(&col.ID, &col.Name, &col.Position, &col.IsDone); err != nil {
			return nil, err
		}
		out = append(out, col)
	}
	return out, rows.Err()
}

// GetProject proje ayrıntısı (üyeler ve sütunlar).
func (s *Store) GetProject(ctx context.Context, a Actor, pid int64) (*Project, error) {
	var p *Project
	err := s.read(ctx, func(c q) error {
		member, err := projectAccess(c, a, pid)
		if err != nil {
			return err
		}
		p, err = s.loadProject(c, a, pid, member)
		return err
	})
	return p, err
}

// ProjectInput proje oluşturma / düzenleme.
type ProjectInput struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Color       *string `json:"color"`
	Archived    *bool   `json:"archived"`
}

// DefaultColumns yeni projenin sütunları.
var DefaultColumns = []struct {
	Name   string
	IsDone bool
}{{"Yapılacak", false}, {"Yapılıyor", false}, {"Tamamlandı", true}}

// CreateProject yeni proje; oluşturan sahip olur, varsayılan sütunlar eklenir.
func (s *Store) CreateProject(ctx context.Context, a Actor, in ProjectInput) (*Project, error) {
	if !CanCreateProject(a.Level) {
		return nil, errNoCreate
	}
	name := ""
	if in.Name != nil {
		name = cleanText(*in.Name, maxProjectName, false)
	}
	if name == "" {
		return nil, uerr(400, "Proje adı gerekli")
	}
	desc, color := "", ""
	if in.Description != nil {
		desc = cleanText(*in.Description, maxProjectDesc, true)
	}
	if in.Color != nil {
		var err error
		if color, err = cleanColor(*in.Color); err != nil {
			return nil, err
		}
	}
	var p *Project
	err := s.tx(ctx, func(c q) error {
		now := s.now()
		pid, err := c.insert("INSERT INTO kokpit_projects (name, description, color, owner, archived, created_at, updated_at) VALUES (?, ?, ?, ?, FALSE, ?, ?)",
			name, desc, color, a.Username, now, now)
		if err != nil {
			return err
		}
		if _, err := c.exec("INSERT INTO kokpit_project_members (project_id, username, role) VALUES (?, ?, ?)", pid, a.Username, RoleOwner); err != nil {
			return err
		}
		for i, col := range DefaultColumns {
			if _, err := c.exec("INSERT INTO kokpit_task_columns (project_id, name, position, is_done) VALUES (?, ?, ?, ?)", pid, col.Name, i, col.IsDone); err != nil {
				return err
			}
		}
		p, err = s.loadProject(c, a, pid, RoleOwner)
		return err
	})
	return p, err
}

// UpdateProject ad, açıklama, renk, arşiv (proje sahibi veya manage).
func (s *Store) UpdateProject(ctx context.Context, a Actor, pid int64, in ProjectInput) (*Project, error) {
	var p *Project
	err := s.tx(ctx, func(c q) error {
		member, err := projectAccess(c, a, pid)
		if err != nil {
			return err
		}
		if !CanManageProject(a.Level, member) {
			return errNoManage
		}
		sets, args := []string{}, []any{}
		if in.Name != nil {
			name := cleanText(*in.Name, maxProjectName, false)
			if name == "" {
				return uerr(400, "Proje adı gerekli")
			}
			sets, args = append(sets, "name = ?"), append(args, name)
		}
		if in.Description != nil {
			sets, args = append(sets, "description = ?"), append(args, cleanText(*in.Description, maxProjectDesc, true))
		}
		if in.Color != nil {
			color, err := cleanColor(*in.Color)
			if err != nil {
				return err
			}
			sets, args = append(sets, "color = ?"), append(args, color)
		}
		if in.Archived != nil {
			sets, args = append(sets, "archived = ?"), append(args, *in.Archived)
		}
		sets, args = append(sets, "updated_at = ?"), append(args, s.now())
		args = append(args, pid)
		if _, err := c.exec("UPDATE kokpit_projects SET "+joinSets(sets)+" WHERE id = ?", args...); err != nil {
			return err
		}
		p, err = s.loadProject(c, a, pid, member)
		return err
	})
	return p, err
}

func joinSets(s []string) string {
	out := ""
	for i, x := range s {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

// DeleteProject projeyi, görevlerini ve eklerini siler (proje sahibi veya manage).
func (s *Store) DeleteProject(ctx context.Context, a Actor, pid int64) (name string, err error) {
	var ids []int64
	err = s.tx(ctx, func(c q) error {
		member, err := projectAccess(c, a, pid)
		if err != nil {
			return err
		}
		if !CanManageProject(a.Level, member) {
			return errNoManage
		}
		if err := c.row("SELECT name FROM kokpit_projects WHERE id = ?", pid).Scan(&name); err != nil {
			return err
		}
		ids = ids[:0]
		rows, err := c.query("SELECT id FROM kokpit_tasks WHERE project_id = ?", pid)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		// görevler sütunlara kaskatsız bağlı: önce görevler, sonra proje (sütunlar kaskatla)
		if _, err := c.exec("DELETE FROM kokpit_tasks WHERE project_id = ?", pid); err != nil {
			return err
		}
		_, err = c.exec("DELETE FROM kokpit_projects WHERE id = ?", pid)
		return err
	})
	if err == nil {
		s.deleteAttachments(ctx, ids)
	}
	return name, err
}

// MemberInput üye listesi öğesi.
type MemberInput struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

// SetMembers üye listesini değiştirir (proje sahibi veya manage). En az bir sahip
// kalmalı; yeni eklenenler aktif ve Görevler'de en az görüntüle yetkili olmalı.
// Yeni eklenenlere bildirim gider. addedNames yeni eklenen kullanıcıların adları.
// Kullanıcı adı boş girdiler (silinmiş kullanıcılar) atlanır, yani projeden çıkarılır.
func (s *Store) SetMembers(ctx context.Context, a Actor, pid int64, in []MemberInput) (p *Project, addedNames []string, err error) {
	want := map[string]string{}
	nameOf := map[string]string{} // kimlik → istekteki kullanıcı adı (hata mesajları)
	var order []string
	var added []string
	owners := 0
	for _, m := range in {
		names, err := cleanUsernames([]string{m.Username}, 1, "")
		if err != nil {
			return nil, nil, err
		}
		if len(names) == 0 {
			continue
		}
		name := names[0]
		u, ok := userref.ID(s.Names, name)
		if !ok {
			return nil, nil, uerr(400, "Kullanıcı bulunamadı: "+workspace.CleanText(name, maxUsername, false))
		}
		nameOf[u] = name
		if !validRole(m.Role) {
			return nil, nil, uerr(400, "Geçersiz proje rolü: owner, editor veya viewer olmalı")
		}
		if _, dup := want[u]; dup {
			return nil, nil, uerr(400, "Bir kullanıcı listede iki kez geçiyor: "+name)
		}
		want[u] = m.Role
		order = append(order, u)
		if m.Role == RoleOwner {
			owners++
		}
	}
	if len(want) > maxMembers {
		return nil, nil, uerr(400, "Bir projede en fazla 200 üye olabilir")
	}
	if owners == 0 {
		return nil, nil, uerr(400, "Projede en az bir sahip (owner) kalmalı")
	}
	var projName string
	err = s.tx(ctx, func(c q) error {
		added = added[:0]
		member, err := projectAccess(c, a, pid)
		if err != nil {
			return err
		}
		if !CanManageProject(a.Level, member) {
			return errNoManage
		}
		var owner string
		if err := c.row("SELECT name, owner FROM kokpit_projects WHERE id = ?", pid).Scan(&projName, &owner); err != nil {
			return err
		}
		cur := map[string]string{}
		rows, err := c.query("SELECT username, role FROM kokpit_project_members WHERE project_id = ?", pid)
		if err != nil {
			return err
		}
		for rows.Next() {
			var u, r string
			if err := rows.Scan(&u, &r); err != nil {
				rows.Close()
				return err
			}
			cur[u] = r
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, u := range order {
			if _, ok := cur[u]; ok {
				continue
			}
			eligible, exists := false, false
			if s.Users != nil {
				_, eligible, exists = s.Users(u)
			}
			if !exists {
				return uerr(400, "Kullanıcı bulunamadı: "+nameOf[u])
			}
			if !eligible {
				return uerr(400, nameOf[u]+" aktif değil veya Görevler uygulamasına erişimi yok")
			}
		}
		for u := range cur {
			if _, keep := want[u]; !keep {
				if _, err := c.exec("DELETE FROM kokpit_project_members WHERE project_id = ? AND username = ?", pid, u); err != nil {
					return err
				}
			}
		}
		for _, u := range order {
			r := want[u]
			old, ok := cur[u]
			switch {
			case !ok:
				if _, err := c.exec("INSERT INTO kokpit_project_members (project_id, username, role) VALUES (?, ?, ?)", pid, u, r); err != nil {
					return err
				}
				added = append(added, u)
			case old != r:
				if _, err := c.exec("UPDATE kokpit_project_members SET role = ? WHERE project_id = ? AND username = ?", r, pid, u); err != nil {
					return err
				}
			}
		}
		// projenin "sahibi" alanı: mevcut sahip artık sahip değilse ilk sahip
		if want[owner] != RoleOwner {
			var os []string
			for u, r := range want {
				if r == RoleOwner {
					os = append(os, u)
				}
			}
			sort.Strings(os)
			owner = os[0]
		}
		if _, err := c.exec("UPDATE kokpit_projects SET owner = ?, updated_at = ? WHERE id = ?", owner, s.now(), pid); err != nil {
			return err
		}
		newMember := member
		if r, ok := want[a.Username]; ok {
			newMember = r
		} else {
			newMember = ""
		}
		if !CanView(a.Level, newMember) {
			p = nil // kendini çıkardı
			return nil
		}
		p, err = s.loadProject(c, a, pid, newMember)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	s.notify(ctx, a.Username, added, "project_added", "Bir projeye eklendin", projName, link("/gorevler?proje=", pid))
	return p, s.usernames(added), nil
}
