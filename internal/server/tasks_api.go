package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/store"
	"github.com/OsmanxCan/kokpit/internal/tasks"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// tasksRoutes Görevler uygulaması (sözleşme: "Tasks"). Bütün rotalar tasks ≥ view;
// proje rolüne göre ayrıntılı kontroller internal/tasks'ta, SQL içinde yapılır.
func (s *Server) tasksRoutes(mux *http.ServeMux, a func(http.HandlerFunc) http.HandlerFunc) {
	_ = a // oturum sarmalayıcısı requireApp içinde
	v := func(h http.HandlerFunc) http.HandlerFunc { return s.requireApp(roles.AppTasks, roles.View, h) }

	mux.HandleFunc("GET /api/projects", v(s.handleProjects))
	mux.HandleFunc("POST /api/projects", v(s.handleProjectCreate))
	mux.HandleFunc("GET /api/projects/{id}", v(s.handleProjectGet))
	mux.HandleFunc("PUT /api/projects/{id}", v(s.handleProjectUpdate))
	mux.HandleFunc("DELETE /api/projects/{id}", v(s.handleProjectDelete))
	mux.HandleFunc("PUT /api/projects/{id}/members", v(s.handleProjectMembers))
	mux.HandleFunc("POST /api/projects/{id}/columns", v(s.handleColumnCreate))
	mux.HandleFunc("PUT /api/columns/{id}", v(s.handleColumnUpdate))
	mux.HandleFunc("DELETE /api/columns/{id}", v(s.handleColumnDelete))
	mux.HandleFunc("GET /api/projects/{id}/tasks", v(s.handleProjectTasks))
	mux.HandleFunc("POST /api/projects/{id}/tasks", v(s.handleTaskCreate))
	mux.HandleFunc("GET /api/tasks/mine", v(s.handleMyTasks))
	mux.HandleFunc("GET /api/tasks/{id}", v(s.handleTaskGet))
	mux.HandleFunc("PUT /api/tasks/{id}", v(s.handleTaskUpdate))
	mux.HandleFunc("DELETE /api/tasks/{id}", v(s.handleTaskDelete))
	mux.HandleFunc("POST /api/tasks/{id}/move", v(s.handleTaskMove))
	mux.HandleFunc("POST /api/tasks/{id}/checklist", v(s.handleChecklistAdd))
	mux.HandleFunc("PUT /api/checklist/{id}", v(s.handleChecklistUpdate))
	mux.HandleFunc("DELETE /api/checklist/{id}", v(s.handleChecklistDelete))
	mux.HandleFunc("POST /api/tasks/{id}/comments", v(s.handleCommentAdd))
	mux.HandleFunc("PUT /api/comments/{id}", v(s.handleCommentUpdate))
	mux.HandleFunc("DELETE /api/comments/{id}", v(s.handleCommentDelete))

	// görev ekleri: okuma = projeyi gören, yükleme/silme = görevi düzenleyebilen
	s.attStore().Register("task", func(ctx context.Context, user string, role roles.Role, refID int64, write bool) error {
		ts := s.tasksStore()
		if ts == nil {
			return workspace.ErrNotReady
		}
		return ts.CanAccessTask(ctx, tasks.Actor{Username: user, Level: role.Level(roles.AppTasks)}, refID, write)
	})
}

const tasksTimeout = 10 * time.Second

// tasksStore istek başına Store (WS yoksa nil).
func (s *Server) tasksStore() *tasks.Store {
	if s.WS == nil {
		return nil
	}
	ts := tasks.New(s.WS, nil, s.taskUserInfo)
	ts.Names = s.users()
	if s.Att != nil { // rotalar kaydedilirken attStore() ile oluşturulur
		ts.Att = s.Att
	}
	return ts
}

// taskUserInfo kimliği verilen kullanıcının görünen adı ve proje üyesi yapılabilirliği
// (aktif + tasks ≥ view).
func (s *Server) taskUserInfo(id string) (string, bool, bool) {
	u, ok := s.st.UserByID(id)
	if !ok {
		return "", false, false
	}
	eligible := u.Status == store.StatusActive && s.Roles.Resolve(u.Role).Can(roles.AppTasks, roles.View)
	return u.DisplayName, eligible, true
}

func taskActor(r *http.Request) tasks.Actor {
	si := sess(r)
	return tasks.Actor{Username: si.UserID, Level: si.Role.Level(roles.AppTasks)}
}

// tasksCtx Store ve zaman aşımlı bağlam; çalışma alanı yoksa 503 yazar ve ok=false döner.
func (s *Server) tasksCtx(w http.ResponseWriter, r *http.Request) (*tasks.Store, context.Context, context.CancelFunc, bool) {
	ts := s.tasksStore()
	if ts == nil {
		wsErr(w, workspace.ErrNotReady)
		return nil, nil, nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), tasksTimeout)
	return ts, ctx, cancel, true
}

// tasksErr hatayı yazar: kullanıcı hataları olduğu gibi, 409'da güncel görev,
// veritabanı ayrıntısı ise gizlenir (günlüğe yazılır).
func tasksErr(w http.ResponseWriter, err error) {
	var ce *tasks.ConflictError
	if errors.As(err, &ce) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]any{"error": ce.Error(), "current": ce.Current})
		return
	}
	if !tasks.IsUserError(err) {
		if errors.Is(err, context.DeadlineExceeded) {
			wsErr(w, err)
			return
		}
		log.Printf("görevler: %v", err)
		writeErr(w, http.StatusInternalServerError, "Veritabanı hatası; işlem yapılamadı")
		return
	}
	wsErr(w, err)
}

func taskPathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 404, "Bulunamadı")
		return 0, false
	}
	return id, true
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	list, err := ts.ListProjects(ctx, taskActor(r), r.URL.Query().Get("archived") == "1")
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleProjectCreate(w http.ResponseWriter, r *http.Request) {
	var in tasks.ProjectInput
	if !readJSONLimit(w, r, &in, 64<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	p, err := ts.CreateProject(ctx, taskActor(r), in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	s.st.Audit(sess(r).Username, clientIP(r), "proje oluştur", p.Name, true, "")
	writeJSON(w, p)
}

func (s *Server) handleProjectGet(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	p, err := ts.GetProject(ctx, taskActor(r), id)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, p)
}

func (s *Server) handleProjectUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.ProjectInput
	if !readJSONLimit(w, r, &in, 64<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	p, err := ts.UpdateProject(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, p)
}

func (s *Server) handleProjectDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	name, err := ts.DeleteProject(ctx, taskActor(r), id)
	if err != nil {
		tasksErr(w, err)
		return
	}
	s.st.Audit(sess(r).Username, clientIP(r), "proje sil", name, true, "#"+strconv.FormatInt(id, 10))
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleProjectMembers(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Members []tasks.MemberInput `json:"members"`
	}
	if !readJSONLimit(w, r, &in, 64<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	p, _, err := ts.SetMembers(ctx, taskActor(r), id, in.Members)
	if err != nil {
		tasksErr(w, err)
		return
	}
	s.st.Audit(sess(r).Username, clientIP(r), "proje üyeleri", "#"+strconv.FormatInt(id, 10), true, strconv.Itoa(len(in.Members))+" üye")
	if p == nil { // kendini projeden çıkardı
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	writeJSON(w, p)
}

func (s *Server) handleColumnCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.ColumnInput
	if !readJSONLimit(w, r, &in, 16<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	c, err := ts.CreateColumn(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleColumnUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.ColumnInput
	if !readJSONLimit(w, r, &in, 16<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	c, err := ts.UpdateColumn(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleColumnDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var moveTo int64
	if v := r.URL.Query().Get("moveTo"); v != "" {
		var err error
		if moveTo, err = strconv.ParseInt(v, 10, 64); err != nil || moveTo <= 0 {
			writeErr(w, 400, "Geçersiz hedef sütun (moveTo)")
			return
		}
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	if err := ts.DeleteColumn(ctx, taskActor(r), id, moveTo); err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleProjectTasks(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	qv := r.URL.Query()
	list, err := ts.ListTasks(ctx, taskActor(r), id, tasks.ListFilter{Assignee: qv.Get("assignee"), Label: qv.Get("label"), Query: qv.Get("q")})
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleTaskCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.TaskInput
	if !readJSONLimit(w, r, &in, 256<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	t, err := ts.CreateTask(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, t)
}

func (s *Server) handleMyTasks(w http.ResponseWriter, r *http.Request) {
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	list, err := ts.MyTasks(ctx, taskActor(r), r.URL.Query().Get("range"))
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, list)
}

func (s *Server) handleTaskGet(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	t, err := ts.GetTask(ctx, taskActor(r), id)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, t)
}

func (s *Server) handleTaskUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.TaskInput
	if !readJSONLimit(w, r, &in, 256<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	t, err := ts.UpdateTask(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, t)
}

func (s *Server) handleTaskDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	if err := ts.DeleteTask(ctx, taskActor(r), id); err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleTaskMove(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.MoveInput
	if !readJSONLimit(w, r, &in, 4<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	pos, err := ts.MoveTask(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "position": pos})
}

func (s *Server) handleChecklistAdd(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.ChecklistInput
	if !readJSONLimit(w, r, &in, 16<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	it, err := ts.AddChecklist(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, it)
}

func (s *Server) handleChecklistUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in tasks.ChecklistInput
	if !readJSONLimit(w, r, &in, 16<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	it, err := ts.UpdateChecklist(ctx, taskActor(r), id, in)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, it)
}

func (s *Server) handleChecklistDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	if err := ts.DeleteChecklist(ctx, taskActor(r), id); err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

type commentReq struct {
	Body string `json:"body"`
}

func (s *Server) handleCommentAdd(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in commentReq
	if !readJSONLimit(w, r, &in, 128<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	c, err := ts.AddComment(ctx, taskActor(r), id, in.Body)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleCommentUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in commentReq
	if !readJSONLimit(w, r, &in, 128<<10) {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	c, err := ts.UpdateComment(ctx, taskActor(r), id, in.Body)
	if err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleCommentDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	ts, ctx, cancel, ok := s.tasksCtx(w, r)
	if !ok {
		return
	}
	defer cancel()
	if err := ts.DeleteComment(ctx, taskActor(r), id); err != nil {
		tasksErr(w, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
