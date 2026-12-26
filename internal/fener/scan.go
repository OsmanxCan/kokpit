// Package fener diskte neyin ne kadar yer kapladığını bulur (Dosya Feneri, 1.3).
//
// Tarama seçilen kökten başlar ve aynı dosya sisteminde kalır (/proc, /sys, başka
// diskler atlanır). Boyutlar gerçek disk kullanımıdır (blok sayısı × 512); sabit
// bağlantılı dosyalar bir kez sayılır. Bellek sınırlı kalsın diye her klasörün sadece
// en büyük dosyaları tutulur, geri kalanı toplam olarak saklanır.
package fener

import (
	"container/heap"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	filesPerDir = 40  // klasör başına tutulan en büyük dosya sayısı
	topFiles    = 200 // bütün diskteki en büyük dosyalar
	workers     = 8
)

// File bir dosya (klasör içinde ad, en büyükler listesinde tam yol).
type File struct {
	Name  string `json:"name"`
	Path  string `json:"path,omitempty"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

// Dir taranan bir klasör.
type Dir struct {
	Name     string
	parent   *Dir
	Size     int64 // kendisi ve altındakilerin disk kullanımı
	Files    int64 // altındaki toplam dosya sayısı
	Dirs     []*Dir
	Big      []File // doğrudan içindeki en büyük dosyalar
	OwnSize  int64  // doğrudan içindeki dosyaların toplamı
	OwnFiles int64
	MTime    int64
	Err      string // okunamadıysa
	Mount    bool   // başka bir dosya sistemi (atlandı)
}

// Path klasörün tam yolu.
func (d *Dir) Path() string {
	var parts []string
	for x := d; x != nil; x = x.parent {
		parts = append(parts, x.Name)
	}
	p := ""
	for i := len(parts) - 1; i >= 0; i-- {
		p = filepath.Join(p, parts[i])
	}
	return p
}

// Result tamamlanmış tarama.
type Result struct {
	Root     *Dir
	RootPath string
	Started  time.Time
	Finished time.Time
	Top      []File
	Types    map[string]*TypeStat
	Errors   int64
	Skipped  []string // atlanan bağlama noktaları
	index    map[string]*Dir
	mu       sync.RWMutex
}

// TypeStat bir dosya türünün toplamı.
type TypeStat struct {
	Size  int64 `json:"size"`
	Count int64 `json:"count"`
}

// Progress süren taramanın durumu.
type Progress struct {
	Files   int64  `json:"files"`
	Dirs    int64  `json:"dirs"`
	Bytes   int64  `json:"bytes"`
	Current string `json:"current"`
}

// ---------- en büyük dosyalar yığını ----------

type fileHeap []File

func (h fileHeap) Len() int           { return len(h) }
func (h fileHeap) Less(i, j int) bool { return h[i].Size < h[j].Size }
func (h fileHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *fileHeap) Push(x any)        { *h = append(*h, x.(File)) }
func (h *fileHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// keep yığına ekler, n'yi aşarsa en küçüğü atar. Yol sadece gerekirse üretilir.
func keep(h *fileHeap, n int, size int64, mk func() File) {
	if h.Len() < n {
		heap.Push(h, mk())
		return
	}
	if size > (*h)[0].Size {
		(*h)[0] = mk()
		heap.Fix(h, 0)
	}
}

func sortedDesc(h fileHeap) []File {
	out := append([]File(nil), h...)
	sort.Slice(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	return out
}

// ---------- tarama ----------

type scanner struct {
	dev      uint64
	progress *Progress
	errs     atomic.Int64
	seenMu   sync.Mutex
	seen     map[[2]uint64]bool
	mu       sync.Mutex
	queue    []*Dir
	pending  int
	cond     *sync.Cond
	skipMu   sync.Mutex
	skipped  []string
}

type local struct {
	top   fileHeap
	types map[string]*TypeStat
}

// Scan kökten başlayarak klasör ağacını çıkarır. ctx iptal edilirse yarıda bırakır.
func Scan(ctx context.Context, root string, prog *Progress) (*Result, error) {
	root = filepath.Clean(root)
	fi, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New("taranacak yol bir klasör olmalı")
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("dosya sistemi bilgisi okunamadı")
	}
	if prog == nil {
		prog = &Progress{}
	}
	s := &scanner{dev: uint64(st.Dev), progress: prog, seen: map[[2]uint64]bool{}}
	s.cond = sync.NewCond(&s.mu)
	rootDir := &Dir{Name: root, MTime: fi.ModTime().Unix()}
	res := &Result{Root: rootDir, RootPath: root, Started: time.Now(), Types: map[string]*TypeStat{}}

	s.queue = []*Dir{rootDir}
	s.pending = 1
	locals := make([]*local, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		l := &local{types: map[string]*TypeStat{}}
		locals[i] = l
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				d := s.pop()
				if d == nil {
					return
				}
				if ctx.Err() == nil {
					s.readDir(d, l)
				}
				s.done()
			}
		}()
	}
	// iptal edilince bekleyen işçileri uyandır
	stop := context.AfterFunc(ctx, func() { s.mu.Lock(); s.cond.Broadcast(); s.mu.Unlock() })
	wg.Wait()
	stop()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// birleştir
	var top fileHeap
	for _, l := range locals {
		for _, f := range l.top {
			f := f
			keep(&top, topFiles, f.Size, func() File { return f })
		}
		for k, v := range l.types {
			t := res.Types[k]
			if t == nil {
				t = &TypeStat{}
				res.Types[k] = t
			}
			t.Size += v.Size
			t.Count += v.Count
		}
	}
	res.Top = sortedDesc(top)
	aggregate(rootDir)
	res.Errors = s.errs.Load()
	res.Skipped = s.skipped
	res.Finished = time.Now()
	res.buildIndex()
	return res, nil
}

func (s *scanner) pop() *Dir {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.queue) == 0 && s.pending > 0 {
		s.cond.Wait()
	}
	if len(s.queue) == 0 {
		return nil
	}
	d := s.queue[len(s.queue)-1]
	s.queue = s.queue[:len(s.queue)-1]
	return d
}

func (s *scanner) push(ds []*Dir) {
	if len(ds) == 0 {
		return
	}
	s.mu.Lock()
	s.queue = append(s.queue, ds...)
	s.pending += len(ds)
	s.mu.Unlock()
	s.cond.Broadcast()
}

func (s *scanner) done() {
	s.mu.Lock()
	s.pending--
	if s.pending == 0 {
		s.cond.Broadcast()
	}
	s.mu.Unlock()
}

func (s *scanner) readDir(d *Dir, l *local) {
	p := d.Path()
	atomic.AddInt64(&s.progress.Dirs, 1)
	if atomic.LoadInt64(&s.progress.Dirs)%64 == 1 {
		s.progress.setCurrent(p)
	}
	f, err := os.Open(p)
	if err != nil {
		d.Err = shortErr(err)
		s.errs.Add(1)
		return
	}
	defer f.Close()
	var big fileHeap
	var children []*Dir
	for {
		ents, err := f.ReadDir(512)
		for _, e := range ents {
			info, ierr := e.Info() // lstat: bağlantılar izlenmez
			if ierr != nil {
				continue
			}
			st, _ := info.Sys().(*syscall.Stat_t)
			if info.IsDir() {
				c := &Dir{Name: e.Name(), parent: d, MTime: info.ModTime().Unix()}
				if st != nil && uint64(st.Dev) != s.dev {
					c.Mount = true // başka dosya sistemi: girme
					s.skipMu.Lock()
					s.skipped = append(s.skipped, filepath.Join(p, e.Name()))
					s.skipMu.Unlock()
				} else {
					children = append(children, c)
				}
				d.Dirs = append(d.Dirs, c)
				if st != nil {
					d.OwnSize += st.Blocks * 512 // klasör girdisinin kendisi
				}
				continue
			}
			size := info.Size()
			if st != nil {
				size = st.Blocks * 512
				if st.Nlink > 1 { // sabit bağlantı: bir kez say
					key := [2]uint64{uint64(st.Dev), st.Ino}
					s.seenMu.Lock()
					dup := s.seen[key]
					s.seen[key] = true
					s.seenMu.Unlock()
					if dup {
						continue
					}
				}
			}
			d.OwnSize += size
			d.OwnFiles++
			atomic.AddInt64(&s.progress.Files, 1)
			atomic.AddInt64(&s.progress.Bytes, size)
			name, mt := e.Name(), info.ModTime().Unix()
			keep(&big, filesPerDir, size, func() File { return File{Name: name, Size: size, MTime: mt} })
			keep(&l.top, topFiles, size, func() File { return File{Name: name, Path: filepath.Join(p, name), Size: size, MTime: mt} })
			t := classify(p, name)
			ts := l.types[t]
			if ts == nil {
				ts = &TypeStat{}
				l.types[t] = ts
			}
			ts.Size += size
			ts.Count++
		}
		if err != nil {
			break
		}
	}
	d.Big = sortedDesc(big)
	s.push(children)
}

func shortErr(err error) string {
	switch {
	case errors.Is(err, os.ErrPermission):
		return "erişim izni yok"
	case errors.Is(err, os.ErrNotExist):
		return "tarama sırasında silindi"
	}
	return err.Error()
}

var curMu sync.Mutex

func (p *Progress) setCurrent(s string) {
	curMu.Lock()
	p.Current = s
	curMu.Unlock()
}

// Snapshot ilerlemenin kopyası (eşzamanlı okuma için).
func (p *Progress) Snapshot() Progress {
	curMu.Lock()
	defer curMu.Unlock()
	return Progress{Files: atomic.LoadInt64(&p.Files), Dirs: atomic.LoadInt64(&p.Dirs), Bytes: atomic.LoadInt64(&p.Bytes), Current: p.Current}
}

// aggregate alt klasörlerin toplamlarını yukarı taşır ve çocukları boyuta göre sıralar.
func aggregate(d *Dir) {
	// derin ağaçlarda yığın taşmasın diye yinelemeli
	type frame struct {
		d    *Dir
		seen bool
	}
	stack := []frame{{d, false}}
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !f.seen {
			stack = append(stack, frame{f.d, true})
			for _, c := range f.d.Dirs {
				stack = append(stack, frame{c, false})
			}
			continue
		}
		x := f.d
		x.Size, x.Files = x.OwnSize, x.OwnFiles
		for _, c := range x.Dirs {
			x.Size += c.Size
			x.Files += c.Files
		}
		sort.Slice(x.Dirs, func(i, j int) bool { return x.Dirs[i].Size > x.Dirs[j].Size })
	}
}

func (r *Result) buildIndex() {
	r.index = map[string]*Dir{}
	stack := []*Dir{r.Root}
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		r.index[d.Path()] = d
		stack = append(stack, d.Dirs...)
	}
}

// Lookup yolun klasörünü döner.
func (r *Result) Lookup(p string) (*Dir, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.index[filepath.Clean(p)]
	return d, ok
}

// Forget silinen bir yolu sonuçtan çıkarır ve üst klasörlerin boyutlarını düşürür.
func (r *Result) Forget(p string) {
	p = filepath.Clean(p)
	r.mu.Lock()
	defer r.mu.Unlock()
	parentPath := filepath.Dir(p)
	parent, ok := r.index[parentPath]
	if !ok {
		return
	}
	name := filepath.Base(p)
	var freed, files int64
	if d, ok := r.index[p]; ok {
		freed, files = d.Size, d.Files
		for i, c := range parent.Dirs {
			if c == d {
				parent.Dirs = append(parent.Dirs[:i], parent.Dirs[i+1:]...)
				break
			}
		}
		prefix := p + string(filepath.Separator)
		for k := range r.index {
			if k == p || strings.HasPrefix(k, prefix) {
				delete(r.index, k)
			}
		}
	} else {
		for i, f := range parent.Big {
			if f.Name == name {
				freed, files = f.Size, 1
				parent.Big = append(parent.Big[:i], parent.Big[i+1:]...)
				break
			}
		}
		parent.OwnSize -= freed
		parent.OwnFiles -= files
	}
	for x := parent; x != nil; x = x.parent {
		x.Size -= freed
		x.Files -= files
	}
	top := r.Top[:0:0]
	for _, f := range r.Top {
		if f.Path != p && !strings.HasPrefix(f.Path, p+string(filepath.Separator)) {
			top = append(top, f)
		}
	}
	r.Top = top
}

// ---------- dosya türleri ----------

var typeByExt = map[string]string{}

func init() {
	groups := map[string]string{
		"video":   "mp4 mkv mov avi webm m4v flv wmv ts m2ts",
		"gorsel":  "jpg jpeg png gif webp heic heif bmp tif tiff svg raw cr2 nef psd ico avif",
		"ses":     "mp3 flac wav ogg m4a aac opus wma",
		"arsiv":   "zip tar gz tgz bz2 xz zst 7z rar iso img deb rpm apk jar war whl snap",
		"belge":   "pdf doc docx xls xlsx ppt pptx odt ods odp txt md csv epub",
		"veri":    "sql db sqlite sqlite3 ibd frm myd myi wal bak dump rdb aof mdb",
		"kod":     "js mjs cjs ts tsx jsx go py rb php java c h cpp hpp rs css scss html vue map json yml yaml",
		"program": "so a o dll exe bin wasm pyc class",
	}
	for t, exts := range groups {
		for _, e := range strings.Fields(exts) {
			typeByExt[e] = t
		}
	}
}

// logName log dosyası adı: app.log, app.log.1, app.log.2.gz, access.log-20250101
var logName = regexp.MustCompile(`\.log((\.\d+)?(\.(gz|xz|bz2|zst))?|-\d{8}(\.(gz|xz|bz2|zst))?)$`)

// classify dosyanın tür grubu (yol bilgisi de kullanılır: loglar, bağımlılıklar, Docker).
func classify(dir, name string) string {
	switch {
	case strings.Contains(dir, "/node_modules") || strings.Contains(dir, "/vendor/") || strings.Contains(dir, "/site-packages"):
		return "bagimlilik"
	case strings.HasPrefix(dir, "/var/lib/docker") || strings.HasPrefix(dir, "/var/lib/containerd"):
		return "docker"
	case strings.HasPrefix(dir, "/var/log") || strings.Contains(dir, "/.pm2/logs") || logName.MatchString(name):
		return "log"
	case strings.Contains(dir, "/.cache") || strings.HasPrefix(dir, "/var/cache"):
		return "onbellek"
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if t, ok := typeByExt[ext]; ok {
		return t
	}
	return "diger"
}
