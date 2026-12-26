package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/OsmanxCan/kokpit/internal/fener"
	"github.com/OsmanxCan/kokpit/internal/files"
)

// Dosya Feneri (1.3): diskte ne, nerede, ne kadar yer kaplıyor. Sadece yönetici.
// Silme, dosya gezginiyle aynı kurala bağlıdır: sadece silme izni verilmiş klasörlerin içinde.

func (s *Server) fenerRoutes(mux *http.ServeMux, adm func(http.HandlerFunc) http.HandlerFunc) {
	if s.Fener == nil {
		s.Fener = &fener.Manager{}
	}
	if s.FenerEnv.Run == nil {
		s.FenerEnv = fener.SystemEnv()
	}
	mux.HandleFunc("GET /api/fener", adm(s.handleFenerStatus))
	mux.HandleFunc("POST /api/fener/scan", adm(s.handleFenerScan))
	mux.HandleFunc("POST /api/fener/cancel", adm(s.handleFenerCancel))
	mux.HandleFunc("GET /api/fener/dir", adm(s.handleFenerDir))
	mux.HandleFunc("GET /api/fener/top", adm(s.handleFenerTop))
	mux.HandleFunc("GET /api/fener/types", adm(s.handleFenerTypes))
	mux.HandleFunc("GET /api/fener/insights", adm(s.handleFenerInsights))
	mux.HandleFunc("POST /api/fener/clean", adm(s.handleFenerClean))
	mux.HandleFunc("POST /api/fener/delete", adm(s.handleFenerDelete))
}

type fenerDisk struct {
	Mount  string `json:"mount"`
	FSType string `json:"fstype"`
	Total  int64  `json:"total"`
	Used   int64  `json:"used"`
	Free   int64  `json:"free"`
}

func (s *Server) fenerDisks() []fenerDisk {
	var out []fenerDisk
	if s.sys != nil {
		for _, d := range s.sys.Latest().Disks {
			free, total := fener.Free(d.Mount)
			if total == 0 {
				total = int64(d.Total)
			}
			out = append(out, fenerDisk{Mount: d.Mount, FSType: d.FSType, Total: total, Used: int64(d.Used), Free: free})
		}
	}
	if len(out) == 0 {
		free, total := fener.Free("/")
		out = append(out, fenerDisk{Mount: "/", Total: total, Used: fener.Used("/"), Free: free})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mount < out[j].Mount })
	return out
}

func (s *Server) handleFenerStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"status": s.Fener.Status(), "disks": s.fenerDisks()})
}

func (s *Server) handleFenerScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Root string `json:"root"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	root := strings.TrimSpace(req.Root)
	if root == "" {
		root = "/"
	}
	if !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
		writeErr(w, 400, "Taranacak yol / ile başlamalı")
		return
	}
	root = filepath.Clean(root)
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		writeErr(w, 400, "Klasör bulunamadı: "+root)
		return
	}
	if err := s.Fener.Start(root); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	s.st.Audit(sess(r).Username, clientIP(r), "dosya feneri taraması", root, true, "")
	writeJSON(w, s.Fener.Status())
}

func (s *Server) handleFenerCancel(w http.ResponseWriter, r *http.Request) {
	s.Fener.Cancel()
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) fenerResult(w http.ResponseWriter) *fener.Result {
	res := s.Fener.Result()
	if res == nil {
		writeErr(w, 404, "Henüz tarama yapılmadı")
	}
	return res
}

// fenerTarget silme ve "dosya gezgininde aç" için yolun bağlı olduğu izinli klasör.
type fenerTarget struct {
	Root      string `json:"root"`
	Rel       string `json:"rel"`
	Deletable bool   `json:"deletable"`
}

func (s *Server) fenerTargets() func(p string) *fenerTarget {
	type base struct {
		root files.Root
		real string
	}
	var bases []base
	for _, rt := range s.set.Get().FileRoots {
		if real, err := filepath.EvalSymlinks(rt.Path); err == nil {
			bases = append(bases, base{rt, real})
		}
	}
	// en uzun eşleşme önce (iç içe kökler)
	sort.Slice(bases, func(i, j int) bool { return len(bases[i].real) > len(bases[j].real) })
	return func(p string) *fenerTarget {
		for _, b := range bases {
			if p == b.real || strings.HasPrefix(p, b.real+"/") {
				rel := "/" + strings.TrimPrefix(strings.TrimPrefix(p, b.real), "/")
				return &fenerTarget{Root: b.root.Name, Rel: rel, Deletable: b.root.Delete && p != b.real}
			}
		}
		return nil
	}
}

type fenerDirItem struct {
	Name   string       `json:"name"`
	Path   string       `json:"path"`
	Size   int64        `json:"size"`
	Files  int64        `json:"files"`
	MTime  int64        `json:"mtime"`
	Mount  bool         `json:"mount,omitempty"`
	Err    string       `json:"error,omitempty"`
	Target *fenerTarget `json:"target,omitempty"`
}

type fenerFileItem struct {
	Name   string       `json:"name"`
	Path   string       `json:"path"`
	Size   int64        `json:"size"`
	MTime  int64        `json:"mtime"`
	Target *fenerTarget `json:"target,omitempty"`
}

func (s *Server) handleFenerDir(w http.ResponseWriter, r *http.Request) {
	res := s.fenerResult(w)
	if res == nil {
		return
	}
	p := r.URL.Query().Get("path")
	if p == "" {
		p = res.RootPath
	}
	d, ok := res.Lookup(p)
	if !ok {
		writeErr(w, 404, "Bu klasör son taramada yok")
		return
	}
	tgt := s.fenerTargets()
	path := d.Path()
	out := map[string]any{"path": path, "name": d.Name, "size": d.Size, "files": d.Files, "mtime": d.MTime, "error": d.Err,
		"root": res.RootPath, "target": tgt(path)}
	if path != res.RootPath {
		out["parent"] = filepath.Dir(path)
	}
	dirs := make([]fenerDirItem, 0, len(d.Dirs))
	for _, c := range d.Dirs {
		cp := c.Path()
		dirs = append(dirs, fenerDirItem{Name: c.Name, Path: cp, Size: c.Size, Files: c.Files, MTime: c.MTime, Mount: c.Mount, Err: c.Err, Target: tgt(cp)})
	}
	fl := make([]fenerFileItem, 0, len(d.Big))
	var listed int64
	for _, f := range d.Big {
		fp := filepath.Join(path, f.Name)
		listed += f.Size
		fl = append(fl, fenerFileItem{Name: f.Name, Path: fp, Size: f.Size, MTime: f.MTime, Target: tgt(fp)})
	}
	out["dirs"], out["fileList"] = dirs, fl
	out["otherFiles"] = map[string]int64{"count": d.OwnFiles - int64(len(d.Big)), "size": d.OwnSize - listed}
	writeJSON(w, out)
}

func (s *Server) handleFenerTop(w http.ResponseWriter, r *http.Request) {
	res := s.fenerResult(w)
	if res == nil {
		return
	}
	tgt := s.fenerTargets()
	out := make([]fenerFileItem, 0, len(res.Top))
	for _, f := range res.Top {
		out = append(out, fenerFileItem{Name: f.Name, Path: f.Path, Size: f.Size, MTime: f.MTime, Target: tgt(f.Path)})
	}
	writeJSON(w, out)
}

func (s *Server) handleFenerTypes(w http.ResponseWriter, r *http.Request) {
	res := s.fenerResult(w)
	if res == nil {
		return
	}
	type item struct {
		Type string `json:"type"`
		fener.TypeStat
	}
	out := []item{}
	for k, v := range res.Types {
		out = append(out, item{k, *v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	writeJSON(w, out)
}

func (s *Server) handleFenerInsights(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, s.FenerEnv.Insights(ctx, s.Fener.Result()))
}

func (s *Server) handleFenerClean(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	before, _ := fener.Free("/")
	out, err := s.FenerEnv.Clean(r.Context(), req.ID)
	after, _ := fener.Free("/")
	s.st.Audit(sess(r).Username, clientIP(r), "dosya feneri temizlik", req.ID, err == nil, errStr(err))
	if err == fener.ErrUnknownAction {
		writeErr(w, 400, err.Error())
		return
	}
	resp := map[string]any{"output": strings.TrimSpace(trimOut(out, 2000)), "freed": max(0, after-before)}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, resp)
}

func trimOut(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (s *Server) handleFenerDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	p := filepath.Clean(strings.TrimSpace(req.Path))
	if !filepath.IsAbs(p) {
		writeErr(w, 400, "Geçersiz yol")
		return
	}
	t := s.fenerTargets()(p)
	if t == nil || !t.Deletable {
		writeErr(w, 403, "Bu konumda silme izni yok. Ayarlar → Dosyalar ve terminal bölümünden klasöre silme izni verebilirsin.")
		return
	}
	root, ok := s.set.Root(t.Root)
	if !ok {
		writeErr(w, 403, "İzinli klasör bulunamadı")
		return
	}
	j, err := files.Resolve(root, t.Rel)
	if err == nil {
		err = files.Delete(j)
	}
	s.st.Audit(sess(r).Username, clientIP(r), "dosya feneri sil", p, err == nil, errStr(err))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if res := s.Fener.Result(); res != nil {
		res.Forget(p)
	}
	writeJSON(w, map[string]any{"ok": true})
}
