package fener

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Döndürülmüş (eski) log dosyaları: syslog.1, auth.log.2.gz, nginx/access.log-20240101
var logRotated = regexp.MustCompile(`(\.\d+(\.(gz|xz|bz2|zst))?|\.(gz|xz|bz2|zst)|-\d{8}(\.(gz|xz|bz2|zst))?)$`)

// Insight tek bir öneri: neyin ne kadar yer kapladığı ve (varsa) güvenli temizlik işlemi.
type Insight struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Desc   string `json:"desc"`
	Size   int64  `json:"size"`
	Path   string `json:"path,omitempty"`
	Action string `json:"action,omitempty"` // düğme metni; boşsa sadece bilgi
}

// Env dış komutlar ve dosya sistemi (testte değiştirilir).
type Env struct {
	Root     string // dosya sistemi kökü (testte geçici klasör)
	Run      func(ctx context.Context, name string, args ...string) (string, error)
	HasCmd   func(name string) bool
	Homes    func() []string // ev klasörleri (/root, /home/*)
	MinShown int64           // bundan küçük öneriler gösterilmez
}

// SystemEnv gerçek sistem.
func SystemEnv() Env {
	return Env{
		Root: "/",
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			return string(out), err
		},
		HasCmd: func(name string) bool { _, err := exec.LookPath(name); return err == nil },
		Homes: func() []string {
			out := []string{"/root"}
			if ents, err := os.ReadDir("/home"); err == nil {
				for _, e := range ents {
					if e.IsDir() {
						out = append(out, filepath.Join("/home", e.Name()))
					}
				}
			}
			return out
		},
		MinShown: 1 << 20,
	}
}

func (e Env) p(path string) string { return filepath.Join(e.Root, path) }

// usage bir yolun disk kullanımı (taramada varsa oradan, yoksa hızlıca ölçer).
func usage(r *Result, path string, match func(string, fs.DirEntry) bool) int64 {
	if match == nil && r != nil {
		if d, ok := r.Lookup(path); ok {
			return d.Size
		}
	}
	var total int64
	filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if match != nil && !match(p, d) {
			return nil
		}
		if info, err := d.Info(); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				total += st.Blocks * 512
			} else {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func rotatedLog(p string, d fs.DirEntry) bool {
	return !strings.Contains(p, "/journal/") && logRotated.MatchString(d.Name())
}

func pm2Log(p string, d fs.DirEntry) bool { return strings.HasSuffix(d.Name(), ".log") }

func (e Env) pm2Dirs() []string {
	var out []string
	for _, h := range e.Homes() {
		d := filepath.Join(e.Root, h, ".pm2", "logs")
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

func (e Env) trashDirs() []string {
	var out []string
	for _, h := range e.Homes() {
		d := filepath.Join(e.Root, h, ".local", "share", "Trash")
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

// Insights öneri listesi (son tarama varsa boyutlar oradan alınır).
func (e Env) Insights(ctx context.Context, r *Result) []Insight {
	var out []Insight
	add := func(in Insight) {
		if in.Size >= e.MinShown {
			out = append(out, in)
		}
	}
	add(Insight{ID: "journal", Title: "Sistem günlüğü (journal)", Path: "/var/log/journal", Size: usage(r, e.p("/var/log/journal"), nil),
		Desc: "systemd'nin tuttuğu sistem kayıtları. Temizlik son 200 MB'ı bırakır, eski kayıtları siler.", Action: "Son 200 MB kalsın"})
	add(Insight{ID: "rotated-logs", Title: "Eski (döndürülmüş) log dosyaları", Path: "/var/log",
		Size: usage(nil, e.p("/var/log"), rotatedLog),
		Desc: "/var/log içindeki syslog.1, auth.log.2.gz gibi arşivlenmiş eski loglar. Güncel log dosyalarına dokunulmaz.", Action: "Eski logları sil"})
	add(Insight{ID: "apt", Title: "APT paket önbelleği", Path: "/var/cache/apt/archives", Size: usage(r, e.p("/var/cache/apt/archives"), nil),
		Desc: "Kurulmuş paketlerin indirilen .deb dosyaları. Silmek kurulu programları etkilemez (apt-get clean).", Action: "Önbelleği temizle"})
	var pm2 int64
	for _, d := range e.pm2Dirs() {
		pm2 += usage(nil, d, pm2Log)
	}
	add(Insight{ID: "pm2-logs", Title: "PM2 uygulama logları", Size: pm2,
		Desc: "Node.js uygulamalarının PM2 log dosyaları (~/.pm2/logs). Temizlik dosyaları siler değil, içlerini boşaltır; uygulamalar çalışmaya devam eder.", Action: "Logları boşalt"})
	if e.HasCmd("docker") {
		add(Insight{ID: "docker", Title: "Docker", Path: "/var/lib/docker", Size: usage(r, e.p("/var/lib/docker"), nil),
			Desc: "İmajlar, konteynerler, birimler ve derleme önbelleği. Temizlik sadece hiçbir konteynerin kullanmadığı (etiketsiz) imajları ve derleme önbelleğini siler; çalışan konteynerlere ve birimlere dokunmaz.", Action: "Kullanılmayanları temizle"})
	}
	var crash int64
	for _, d := range []string{"/var/crash", "/var/lib/systemd/coredump"} {
		crash += usage(r, e.p(d), nil)
	}
	add(Insight{ID: "crash", Title: "Çökme dökümleri", Size: crash,
		Desc: "Çöken programların bıraktığı döküm dosyaları (/var/crash, /var/lib/systemd/coredump). Hata ayıklamıyorsan gereksizdir.", Action: "Dökümleri sil"})
	var trash int64
	for _, d := range e.trashDirs() {
		trash += usage(nil, d, nil)
	}
	add(Insight{ID: "trash", Title: "Çöp kutuları", Size: trash, Desc: "Kullanıcıların masaüstü çöp kutularında (~/.local/share/Trash) kalan dosyalar.", Action: "Çöpü boşalt"})
	// sadece bilgi
	add(Insight{ID: "snap", Title: "Snap paketleri", Path: "/var/lib/snapd/snaps", Size: usage(r, e.p("/var/lib/snapd/snaps"), nil),
		Desc: "Snap her paketin eski sürümlerini de tutar. Saklanan sürüm sayısını azaltmak için: sudo snap set system refresh.retain=2"})
	if r != nil {
		if t := r.Types["bagimlilik"]; t != nil {
			add(Insight{ID: "deps", Title: "Bağımlılık klasörleri (node_modules, vendor)", Size: t.Size,
				Desc: "Projelerin indirilmiş bağımlılıkları. Kullanılmayan eski projelerin node_modules klasörlerini Klasörler sekmesinden bulup silebilirsin; gerekince npm install ile geri gelir."})
		}
	}
	add(Insight{ID: "tmp", Title: "Geçici dosyalar (/tmp)", Path: "/tmp", Size: usage(r, e.p("/tmp"), nil),
		Desc: "Sunucu yeniden başlayınca genellikle temizlenir. Büyükse Klasörler sekmesinden içine bak."})
	return out
}

// ErrUnknownAction bilinmeyen temizlik işlemi.
var ErrUnknownAction = errors.New("bilinmeyen temizlik işlemi")

// Clean öneriye ait temizliği yapar; komut çıktısını (özet) döner.
func (e Env) Clean(ctx context.Context, id string) (string, error) {
	switch id {
	case "journal":
		return e.Run(ctx, "journalctl", "--vacuum-size=200M")
	case "rotated-logs":
		n, err := removeMatching(e.p("/var/log"), rotatedLog)
		return plural(n, "eski log dosyası silindi"), err
	case "apt":
		return e.Run(ctx, "apt-get", "clean")
	case "pm2-logs":
		var n int
		for _, d := range e.pm2Dirs() {
			filepath.WalkDir(d, func(p string, de fs.DirEntry, err error) error {
				if err == nil && !de.IsDir() && de.Type().IsRegular() && pm2Log(p, de) && os.Truncate(p, 0) == nil {
					n++
				}
				return nil
			})
		}
		return plural(n, "log dosyası boşaltıldı"), nil
	case "docker":
		if !e.HasCmd("docker") {
			return "", errors.New("docker bulunamadı")
		}
		a, err1 := e.Run(ctx, "docker", "image", "prune", "-f")
		b, err2 := e.Run(ctx, "docker", "builder", "prune", "-f")
		return strings.TrimSpace(a + "\n" + b), errors.Join(err1, err2)
	case "crash":
		var total int
		for _, d := range []string{"/var/crash", "/var/lib/systemd/coredump"} {
			n, _ := removeMatching(e.p(d), func(string, fs.DirEntry) bool { return true })
			total += n
		}
		return plural(total, "döküm dosyası silindi"), nil
	case "trash":
		var total int
		for _, d := range e.trashDirs() {
			for _, sub := range []string{"files", "info", "expunged"} {
				ents, _ := os.ReadDir(filepath.Join(d, sub))
				for _, x := range ents {
					if os.RemoveAll(filepath.Join(d, sub, x.Name())) == nil {
						total++
					}
				}
			}
		}
		return plural(total, "öğe çöpten silindi"), nil
	}
	return "", ErrUnknownAction
}

func plural(n int, what string) string {
	if n == 0 {
		return "Silinecek bir şey bulunamadı"
	}
	return itoa(n) + " " + what
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// removeMatching klasörün altındaki eşleşen normal dosyaları siler (bağlantılar izlenmez).
func removeMatching(dir string, match func(string, fs.DirEntry) bool) (int, error) {
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || !match(p, d) {
			return nil
		}
		if os.Remove(p) == nil {
			n++
		}
		return nil
	})
	return n, err
}

// Used yolun bulunduğu diskte kullanılan alan (bayt); df'nin "Used" sütunu.
func Used(path string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0
	}
	return int64(st.Blocks-st.Bfree) * int64(st.Bsize)
}

// Free yolun bulunduğu diskte boş alan (bayt).
func Free(path string) (free, total int64) {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0, 0
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize)
}
