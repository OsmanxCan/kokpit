// Package myfiles kişisel dosyalar (Dosyalarım + Kod) uygulamasının verisini yönetir.
//
// Dosyaların içeriği diskte opak blob'lar olarak durur:
// <depo>/calisma-alani/dosyalar/<2 onaltılık>/<32 onaltılık> (klasörler 0700, dosyalar 0600).
// Klasör ağacı sadece veritabanındadır (kokpit_files); yeniden adlandırma ve taşıma diske
// dokunmaz ve kullanıcıdan gelen hiçbir ad dosya sistemi yoluna dönüşmez.
//
// İzinler (her sorguda SQL ile uygulanır; istemciden gelen kimliklere güvenilmez):
//   - view: kendi dosyalarını ve kendisiyle paylaşılanları okur.
//   - edit / manage: kendi dosyalarında ve "düzenleyebilir" izniyle paylaşılan
//     klasörlerde oluşturur, yükler, değiştirir, siler.
//   - Bir klasörün paylaşımı içindeki her şeye (alt klasörler dahil) geçerlidir.
//   - Kimse (Yönetici dahil) başkasının paylaşılmamış dosyasını okuyamaz.
//
// Ağaçtaki her öğenin sahibi, bulunduğu klasörün sahibidir: paylaşılan bir klasöre
// başka bir kullanıcının yüklediği dosya da klasör sahibinin alanına (ve kotasına) yazılır.
package myfiles

import (
	"context"
	"database/sql"
	"errors"
	"hash/fnv"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/userref"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Sınırlar.
const (
	MaxNameBytes   = 255
	MaxFileSize    = int64(20) << 30 // tek dosya: 20 GB
	ChunkSize      = int64(8) << 20  // yükleme parçası: 8 MiB
	MaxSmallUpload = int64(100) << 20
	MaxTextBytes   = 5 << 20
	MaxShares      = 50
	MaxDepth       = 64 // klasör derinliği (özyinelemeli sorguların sınırı)
	MaxZipBytes    = int64(10) << 30
	MaxZipEntries  = 50000
	MaxCopyEntries = 10000
	MaxThumbBytes  = 4 << 20
	UploadTTL      = 24 * time.Hour
	TrashTTL       = 30 * 24 * time.Hour
	listLimit      = 10000
)

// Kind değerleri.
const (
	KindImage = "image"
	KindVideo = "video"
	KindAudio = "audio"
	KindText  = "text"
	KindOther = "other"
)

// Actor isteği yapan kullanıcı (değişmez kullanıcı kimliği; userref) ve files
// uygulamasındaki seviyesi. Veritabanındaki owner/username sütunları kimlik tutar.
type Actor struct {
	User  string
	Level roles.Level
}

func (a Actor) canWrite() bool { return a.Level.AtLeast(roles.Edit) }

// Service dosya işlemleri.
type Service struct {
	ws  *workspace.Manager
	dir string
	now func() time.Time

	// Names kullanıcı kimliklerini API'deki kullanıcı adlarına çevirir (nil: kimlik = ad).
	Names userref.Dir
	// ShareTarget kimliği verilen kullanıcı paylaşılabilir mi? (aktif ve files ≥ view)
	ShareTarget func(userID string) bool
	// Quota kullanıcının kotası (bayt; 0 = sınırsız).
	Quota func(userID string) int64

	locks [64]sync.Mutex // sahip başına ağaç değişiklikleri (ad çakışması ve kota kontrolü için)
	ulock [64]sync.Mutex // yükleme oturumu başına parça yazımı

	workOnce sync.Once
	work     chan int64
	inflight sync.Map
	jobs     atomic.Int64 // kuyruktaki + işlenmekte olan işler (Drain için)
}

// New servis oluşturur. dir blob klasörüdür (yoksa ilk yazımda 0700 ile oluşturulur).
// ws nil olabilir (her işlem ErrNotReady döner).
func New(ws *workspace.Manager, dir string) *Service {
	return &Service{ws: ws, dir: dir, now: time.Now}
}

// Dir blob klasörü.
func (s *Service) Dir() string { return s.dir }

func uerr(code int, msg string) error { return &workspace.Error{Code: code, Msg: msg} }

var (
	// ErrNotFound öğe yok veya okunamıyor (varlığı sızdırılmaz).
	ErrNotFound     = uerr(http.StatusNotFound, "Dosya bulunamadı")
	errFolderGone   = uerr(http.StatusNotFound, "Klasör bulunamadı")
	errReadOnly     = uerr(http.StatusForbidden, "Dosyalar uygulamasında sadece görüntüleme yetkin var")
	errNoEdit       = uerr(http.StatusForbidden, "Bu öğeyi değiştirme iznin yok")
	errOwnerOnly    = uerr(http.StatusForbidden, "Bu işlemi sadece öğenin sahibi yapabilir")
	errNameTaken    = uerr(http.StatusConflict, "Bu adda bir öğe zaten var")
	errQuota        = uerr(http.StatusRequestEntityTooLarge, "Depolama kotası doldu")
	errNotDir       = uerr(http.StatusBadRequest, "Hedef bir klasör değil")
	errIsDir        = uerr(http.StatusBadRequest, "Bu işlem klasörlerde yapılamaz")
	errInDescendant = uerr(http.StatusBadRequest, "Bir klasör kendi içine taşınamaz veya kopyalanamaz")
	errOtherOwner   = uerr(http.StatusForbidden, "Öğe başka bir kullanıcının alanına taşınamaz; kopyalayın")
	errTooDeep      = uerr(http.StatusBadRequest, "Klasör derinliği sınırı aşıldı")
	errInTrash      = uerr(http.StatusConflict, "Öğe çöp kutusunda; önce geri yükleyin")
	errNotInTrash   = uerr(http.StatusConflict, "Kalıcı silme sadece çöp kutusundaki öğeler için yapılabilir")
	errNotText      = uerr(http.StatusUnsupportedMediaType, "Dosya metin olarak açılamıyor (en fazla 5 MB, geçerli UTF-8)")
	errTextTooLarge = uerr(http.StatusRequestEntityTooLarge, "Metin çok uzun (en fazla 5 MB)")
	errTooLarge     = uerr(http.StatusRequestEntityTooLarge, "Dosya çok büyük (en fazla 20 GB)")
)

// ConflictError sürüm uyuşmazlığı (409); Current dosyanın güncel hali.
type ConflictError struct {
	Current File
}

func (e *ConflictError) Error() string {
	return "Dosya bu sırada başka bir yerde değiştirildi; güncel hali yüklendi"
}

func (s *Service) run(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	if s == nil || s.ws == nil {
		return workspace.ErrNotReady
	}
	return s.ws.Run(ctx, fn)
}

// tx fn'i tek bir işlem (transaction) içinde çalıştırır.
func (s *Service) tx(ctx context.Context, fn func(tx *sql.Tx, pg bool) error) error {
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if err := fn(tx, pg); err != nil {
			tx.Rollback()
			return err
		}
		return tx.Commit()
	})
}

// q "?" yer tutucularını ve `blob` gibi tırnaklı adları motora göre çevirir
// (blob MySQL'de ayrılmış kelime: sorgularda her zaman `blob` yazılır).
func q(pg bool, query string) string {
	if pg {
		query = strings.ReplaceAll(query, "`", `"`)
	}
	return workspace.Rebind(query, pg)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertID(ctx context.Context, tx querier, pg bool, query string, args ...any) (int64, error) {
	if pg {
		var id int64
		err := tx.QueryRowContext(ctx, q(pg, query+" RETURNING id"), args...).Scan(&id)
		return id, err
	}
	res, err := tx.ExecContext(ctx, q(pg, query), args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Service) lockOwner(owner string) func() {
	h := fnv.New32a()
	h.Write([]byte(owner))
	m := &s.locks[h.Sum32()%uint32(len(s.locks))]
	m.Lock()
	return m.Unlock
}

func (s *Service) lockUpload(id string) func() {
	h := fnv.New32a()
	h.Write([]byte(id))
	m := &s.ulock[h.Sum32()%uint32(len(s.ulock))]
	m.Lock()
	return m.Unlock
}

func (s *Service) displayName(id string) string { return userref.DisplayName(s.Names, id) }

func (s *Service) quota(u string) int64 {
	if s.Quota == nil {
		return 0
	}
	if q := s.Quota(u); q > 0 {
		return q
	}
	return 0
}

// ---- adlar ----

// CleanName dosya veya klasör adını doğrular: "/", "\", NUL ve kontrol (ve yön)
// karakterleri, "." ve ".." kabul edilmez; en fazla 255 bayt. Baştaki ve sondaki
// boşluklar atılır.
func CleanName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", uerr(400, "Ad geçersiz karakterler içeriyor")
	}
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", uerr(400, "Ad boş olamaz")
	case name == "." || name == "..":
		return "", uerr(400, "Ad \".\" veya \"..\" olamaz")
	case len(name) > MaxNameBytes:
		return "", uerr(400, "Ad çok uzun (en fazla 255 bayt)")
	case strings.ContainsAny(name, "/\\\x00"):
		return "", uerr(400, "Ad \"/\" veya \"\\\" içeremez")
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\uFEFF' {
			return "", uerr(400, "Ad kontrol karakterleri içeremez")
		}
	}
	return name, nil
}

// numbered "ad (n).uzantı" biçiminde ad üretir (klasörlerde uzantı ayrılmaz).
func numbered(name string, n int, isDir bool) string {
	base, ext := name, ""
	if !isDir {
		ext = filepath.Ext(name)
		if ext == name || len(ext) > 16 {
			ext = ""
		}
		base = strings.TrimSuffix(name, ext)
	}
	suffix := " (" + itoa(n) + ")"
	for len(base)+len(suffix)+len(ext) > MaxNameBytes && base != "" {
		_, size := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-size]
	}
	return base + suffix + ext
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// likePattern LIKE için kalıp ("ESCAPE '!'" ile kullanılır), küçük harfli.
func likePattern(s string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + r.Replace(strings.ToLower(s)) + "%"
}

var blobRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ---- tür tespiti ----

var textExts = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".json": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".tsx": true,
	".jsx": true, ".css": true, ".scss": true, ".sass": true, ".less": true, ".html": true, ".htm": true, ".xml": true, ".svg": true,
	".yml": true, ".yaml": true, ".toml": true, ".ini": true, ".cfg": true, ".conf": true, ".env": true, ".sh": true, ".bash": true,
	".zsh": true, ".fish": true, ".py": true, ".rb": true, ".go": true, ".rs": true, ".c": true, ".h": true, ".cc": true, ".cpp": true,
	".hpp": true, ".cs": true, ".java": true, ".kt": true, ".kts": true, ".swift": true, ".php": true, ".pl": true, ".lua": true,
	".sql": true, ".csv": true, ".tsv": true, ".log": true, ".vue": true, ".svelte": true, ".dart": true, ".r": true, ".scala": true,
	".gradle": true, ".properties": true, ".dockerfile": true, ".makefile": true, ".mk": true, ".bat": true, ".ps1": true, ".tex": true,
	".rst": true, ".adoc": true, ".gitignore": true, ".editorconfig": true, ".lock": true, ".graphql": true, ".proto": true, ".srt": true,
	".vtt": true, ".patch": true, ".diff": true,
}

var textNames = map[string]bool{"dockerfile": true, "makefile": true, "license": true, "readme": true, "procfile": true, "caddyfile": true}

var textMimes = map[string]string{
	".md": "text/markdown", ".markdown": "text/markdown", ".json": "application/json", ".js": "text/javascript", ".mjs": "text/javascript",
	".css": "text/css", ".html": "text/html", ".htm": "text/html", ".xml": "text/xml", ".svg": "image/svg+xml", ".csv": "text/csv",
	".yml": "text/yaml", ".yaml": "text/yaml", ".ts": "text/x-typescript", ".tsx": "text/x-typescript", ".py": "text/x-python",
	".go": "text/x-go", ".sh": "text/x-shellscript", ".sql": "text/x-sql", ".vtt": "text/vtt",
}

var videoExts = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".mkv": "video/x-matroska",
	".avi": "video/x-msvideo", ".ogv": "video/ogg", ".3gp": "video/3gpp", ".ts": "", ".mpeg": "video/mpeg", ".mpg": "video/mpeg",
}

var audioExts = map[string]string{
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
	".wav": "audio/wav", ".flac": "audio/flac", ".weba": "audio/webm", ".mid": "audio/midi", ".midi": "audio/midi",
}

var imageExts = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp",
	".heic": "image/heic", ".heif": "image/heif", ".avif": "image/avif", ".ico": "image/x-icon", ".tif": "image/tiff", ".tiff": "image/tiff",
}

// sniffMime http.DetectContentType sonucunun parametresiz hali.
func sniffMime(head []byte) string {
	m := http.DetectContentType(head)
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = m[:i]
	}
	return strings.TrimSpace(m)
}

// validUTF8Head baştaki baytlar geçerli UTF-8 mi (sonda yarım kalmış karakter
// kabul edilir) ve NUL içermiyor mu?
func validUTF8Head(head []byte, truncated bool) bool {
	if truncated {
		for i := 0; i < utf8.UTFMax && len(head) > 0; i++ {
			if utf8.Valid(head) {
				break
			}
			head = head[:len(head)-1]
		}
	}
	if !utf8.Valid(head) {
		return false
	}
	for _, b := range head {
		if b == 0 {
			return false
		}
	}
	return true
}

// DetectKind dosyanın türünü ve MIME türünü koklanan içerik ve uzantıdan bulur.
// head dosyanın ilk baytlarıdır (en fazla 8 KB yeterli); truncated head'in dosyanın
// tamamı olmadığını belirtir.
func DetectKind(name string, head []byte, truncated bool) (kind, mime string) {
	ext := strings.ToLower(filepath.Ext(name))
	sn := sniffMime(head)
	switch {
	case strings.HasPrefix(sn, "image/") && sn != "image/svg+xml":
		return KindImage, sn
	case strings.HasPrefix(sn, "video/"):
		return KindVideo, sn
	case strings.HasPrefix(sn, "audio/"):
		if m := videoExts[ext]; m != "" && ext == ".mp4" { // mp4 bazen ses olarak koklanır
			return KindVideo, m
		}
		return KindAudio, sn
	case sn == "application/ogg":
		if ext == ".ogv" {
			return KindVideo, "video/ogg"
		}
		return KindAudio, "audio/ogg"
	case sn == "application/pdf":
		return KindOther, sn
	}
	// İkili ama koklanamayan biçimler: uzantıya bak
	if sn == "application/octet-stream" {
		if m, ok := imageExts[ext]; ok && ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".gif" {
			return KindImage, m // HEIC, AVIF, TIFF (koklanamaz)
		}
		if m := videoExts[ext]; m != "" {
			return KindVideo, m
		}
		if m := audioExts[ext]; m != "" {
			return KindAudio, m
		}
	}
	if len(head) == 0 { // boş dosya: uzantıya göre metin
		if textExts[ext] || textNames[strings.ToLower(name)] {
			return KindText, textMime(ext, "text/plain")
		}
		return KindOther, "application/octet-stream"
	}
	if validUTF8Head(head, truncated) && (strings.HasPrefix(sn, "text/") || textExts[ext] || textNames[strings.ToLower(name)]) {
		return KindText, textMime(ext, sn)
	}
	if sn == "" {
		sn = "application/octet-stream"
	}
	return KindOther, sn
}

func textMime(ext, sniffed string) string {
	if m := textMimes[ext]; m != "" {
		return m
	}
	if strings.HasPrefix(sniffed, "text/") {
		return sniffed
	}
	return "text/plain"
}

// ---- sunum kuralları ----

var inlineImages = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true, "image/avif": true,
	"image/x-icon": true, "image/vnd.microsoft.icon": true, "image/heic": true, "image/heif": true, "image/tiff": true,
}

// ServeMode içeriğin hangi Content-Type ve Content-Disposition ile sunulacağı:
// sadece resimler (SVG hariç), video, ses, PDF ve metin (text/plain olarak) sayfada
// gösterilir; geri kalan her şey (SVG ve HTML dahil, metin değillerse) indirilir.
func ServeMode(kind, mime string, download bool) (ctype string, inline bool) {
	if download {
		return "application/octet-stream", false
	}
	switch {
	case kind == KindText:
		return "text/plain; charset=utf-8", true
	case mime == "image/svg+xml" || strings.Contains(mime, "html") || strings.Contains(mime, "xml") || strings.Contains(mime, "javascript"):
		return "application/octet-stream", false
	case inlineImages[mime]:
		return mime, true
	case (kind == KindVideo || kind == KindAudio) && (strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/")):
		return mime, true
	case mime == "application/pdf":
		return mime, true
	}
	return "application/octet-stream", false
}

// ---- veri tipleri ----

// File API biçimi.
type File struct {
	ID         int64    `json:"id"`
	ParentID   *int64   `json:"parentId"`
	Name       string   `json:"name"`
	IsDir      bool     `json:"isDir"`
	Size       int64    `json:"size"`
	Mime       string   `json:"mime"`
	Kind       string   `json:"kind"`
	Version    int      `json:"version"`
	Owner      string   `json:"owner"`
	OwnerName  string   `json:"ownerName"`
	CreatedAt  int64    `json:"createdAt"`
	UpdatedAt  int64    `json:"updatedAt"`
	Shared     bool     `json:"shared"`
	CanEdit    bool     `json:"canEdit"`
	SharedWith int      `json:"sharedWith"`
	TakenAt    *int64   `json:"takenAt,omitempty"`
	Width      *int     `json:"width,omitempty"`
	Height     *int     `json:"height,omitempty"`
	Duration   *float64 `json:"duration,omitempty"`
	HasThumb   bool     `json:"hasThumb"`
	DeletedAt  *int64   `json:"deletedAt,omitempty"`
	Shares     []Share  `json:"shares,omitempty"`

	blob      string
	sha       string
	thumb     string
	trashed   bool
	processed bool
	lat, lon  *float64
}

// Share paylaşım.
type Share struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	CanEdit     bool   `json:"canEdit"`

	id string // veritabanındaki kullanıcı kimliği
}

// ShareInput paylaşım isteği.
type ShareInput struct {
	Username string `json:"username"`
	CanEdit  bool   `json:"canEdit"`
}

// Crumb yol öğesi.
type Crumb struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Usage kullanım.
type Usage struct {
	Used  int64 `json:"used"`
	Quota int64 `json:"quota"`
}

// Listing GET /api/myfiles yanıtı.
type Listing struct {
	Folder *File   `json:"folder"`
	Path   []Crumb `json:"path"`
	Items  []File  `json:"items"`
	Usage  Usage   `json:"usage"`
}

const fcols = "f.id, f.owner, f.parent_id, f.name, f.is_dir, f.size, f.mime, f.`blob`, f.sha256, f.version, f.kind, f.created_at, f.updated_at, f.deleted_at, f.trashed, f.taken_at, f.width, f.height, f.duration, f.gps_lat, f.gps_lon, f.thumb, f.processed"

func scanFile(sc interface{ Scan(...any) error }, extra ...any) (File, error) {
	var f File
	var parent, deleted, taken sql.NullInt64
	var blob, sha, thumb sql.NullString
	var w, h sql.NullInt64
	var dur, lat, lon sql.NullFloat64
	dst := []any{&f.ID, &f.Owner, &parent, &f.Name, &f.IsDir, &f.Size, &f.Mime, &blob, &sha, &f.Version, &f.Kind,
		&f.CreatedAt, &f.UpdatedAt, &deleted, &f.trashed, &taken, &w, &h, &dur, &lat, &lon, &thumb, &f.processed}
	if err := sc.Scan(append(dst, extra...)...); err != nil {
		return f, err
	}
	if parent.Valid {
		v := parent.Int64
		f.ParentID = &v
	}
	if deleted.Valid {
		v := deleted.Int64
		f.DeletedAt = &v
	}
	if taken.Valid {
		v := taken.Int64
		f.TakenAt = &v
	}
	if w.Valid {
		v := int(w.Int64)
		f.Width = &v
	}
	if h.Valid {
		v := int(h.Int64)
		f.Height = &v
	}
	if dur.Valid {
		v := dur.Float64
		f.Duration = &v
	}
	if lat.Valid && lon.Valid {
		a, b := lat.Float64, lon.Float64
		f.lat, f.lon = &a, &b
	}
	f.blob, f.sha, f.thumb = blob.String, sha.String, thumb.String
	f.HasThumb = f.thumb != ""
	return f, nil
}

// getRow öğeyi erişim denetimi olmadan okur.
func getRow(ctx context.Context, db querier, pg bool, id int64) (File, error) {
	f, err := scanFile(db.QueryRowContext(ctx, q(pg, "SELECT "+fcols+" FROM kokpit_files f WHERE f.id = ?"), id))
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, err
}

// ---- erişim ----

// access kullanıcının bir öğeye erişimi.
type access struct {
	f          File
	owner      bool    // kullanıcı sahibi
	shared     bool    // paylaşımla (doğrudan veya üst klasörden)
	shareEdit  bool    // paylaşımlardan biri düzenleme izinli
	hook       bool    // sadece okuma kancasıyla (albüm paylaşımı gibi)
	chain      []Crumb // kökten öğeye (sahip için) veya paylaşım kökünden öğeye
	anc        []int64 // kökten öğeye bütün kimlikler (öğe dahil)
	sharedRoot int64   // paylaşılan en üst öğe (paylaşımla erişimde)
}

func (a *access) canRead() bool { return a.owner || a.shared || a.hook }

func (a *access) canEdit(act Actor) bool {
	return act.canWrite() && (a.owner || (a.shared && a.shareEdit))
}

// resolve öğeyi ve üst zincirini okur, kullanıcının erişimini (sahiplik veya paylaşım)
// hesaplar. Okuyamıyorsa (silinmiş öğeler sahibi dışında okunamaz) ErrNotFound döner.
// Okuma kancalarına bakmaz (bkz. readAccess).
func (s *Service) resolve(ctx context.Context, db querier, pg bool, user string, id int64) (*access, error) {
	if id <= 0 || user == "" {
		return nil, ErrNotFound
	}
	f, err := getRow(ctx, db, pg, id)
	if err != nil {
		return nil, err
	}
	a := &access{f: f, owner: f.Owner == user}
	rows, err := db.QueryContext(ctx, q(pg, `WITH RECURSIVE anc (id, parent_id, lvl) AS (
	SELECT id, parent_id, 0 FROM kokpit_files WHERE id = ?
	UNION ALL
	SELECT p.id, p.parent_id, anc.lvl + 1 FROM kokpit_files p JOIN anc ON p.id = anc.parent_id WHERE anc.lvl < ?
)
SELECT anc.id, f.name, f.owner, sh.can_edit FROM anc JOIN kokpit_files f ON f.id = anc.id
LEFT JOIN kokpit_file_shares sh ON sh.file_id = anc.id AND sh.username = ?
ORDER BY anc.lvl DESC`), id, MaxDepth+2, user)
	if err != nil {
		return nil, err
	}
	type link struct {
		c      Crumb
		owner  string
		shared bool
		edit   bool
	}
	var chain []link
	for rows.Next() {
		var l link
		var edit sql.NullBool
		if err := rows.Scan(&l.c.ID, &l.c.Name, &l.owner, &edit); err != nil {
			rows.Close()
			return nil, err
		}
		l.shared, l.edit = edit.Valid, edit.Valid && edit.Bool
		chain = append(chain, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rootIdx := -1
	for i, l := range chain {
		a.anc = append(a.anc, l.c.ID)
		if l.owner != f.Owner { // olmaması gerekir: ağaç tek sahipli
			continue
		}
		if l.shared && !a.owner {
			if rootIdx < 0 {
				rootIdx = i
			}
			a.shared = true
			if l.edit {
				a.shareEdit = true
			}
		}
	}
	start := 0
	if !a.owner && rootIdx >= 0 {
		start = rootIdx
		a.sharedRoot = chain[rootIdx].c.ID
	}
	for _, l := range chain[start:] {
		a.chain = append(a.chain, l.c)
	}
	if !a.canRead() || (!a.owner && f.DeletedAt != nil) {
		return nil, ErrNotFound
	}
	return a, nil
}

// view File'ı kullanıcıya göre tamamlar.
// Sahip kimliği burada API'deki kullanıcı adına çevrilir (dönen kopya karşılaştırmada
// kullanılmamalı; a.owner kullanılır).
func (s *Service) view(f File, a *access, act Actor) File {
	f.Owner, f.OwnerName = userref.Ref(s.Names, f.Owner)
	if a != nil {
		f.Shared = !a.owner
		f.CanEdit = a.canEdit(act)
	}
	if !(a != nil && a.owner) {
		f.SharedWith = 0
	}
	return f
}

// usage sahibin kullandığı alan: dosyaları (çöp kutusu dahil, kalıcı silinmemiş her
// şey) ve yüklediği not, görev ve sohbet ekleri (kokpit_attachments).
func usage(ctx context.Context, db querier, pg bool, owner string) (int64, error) {
	var files, att int64
	if err := db.QueryRowContext(ctx, q(pg, "SELECT COALESCE(SUM(size), 0) FROM kokpit_files WHERE owner = ? AND is_dir = FALSE"), owner).Scan(&files); err != nil {
		return 0, err
	}
	err := db.QueryRowContext(ctx, q(pg, "SELECT COALESCE(SUM(size), 0) FROM kokpit_attachments WHERE owner = ?"), owner).Scan(&att)
	return files + att, err
}

// reserved sahibin süren yüklemeleri için ayrılan alan.
func reserved(ctx context.Context, db querier, pg bool, owner string, now int64, except string) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, q(pg, "SELECT COALESCE(SUM(size), 0) FROM kokpit_uploads WHERE owner = ? AND expires_at > ? AND id <> ?"), owner, now, except).Scan(&n)
	return n, err
}

// checkQuota sahibin kotasına add bayt daha sığıyor mu?
func (s *Service) checkQuota(ctx context.Context, db querier, pg bool, owner string, add int64, withReserved bool, except string) error {
	limit := s.quota(owner)
	if limit <= 0 || add <= 0 {
		return nil
	}
	used, err := usage(ctx, db, pg, owner)
	if err != nil {
		return err
	}
	if withReserved {
		r, err := reserved(ctx, db, pg, owner, s.now().Unix(), except)
		if err != nil {
			return err
		}
		used += r
	}
	if used+add > limit {
		return errQuota
	}
	return nil
}

// ReserveAttachment ekin (not, görev, sohbet) size baytı sahibin kotasına sığıyorsa
// insert'i çalıştırır; sığmıyorsa 413 "Depolama kotası doldu" döner. Kontrol ve kayıt
// Dosyalarım'ın sahip kilidi altında yapılır (aynı anda yüklenen dosyalarla yarışmaz).
// Süren parça parça yüklemelerin ayırdığı alan da sayılır (Dosyalarım'daki kuralla aynı).
func (s *Service) ReserveAttachment(ctx context.Context, owner string, size int64, insert func() error) error {
	unlock := s.lockOwner(owner)
	defer unlock()
	if err := s.run(ctx, func(db *sql.DB, pg bool) error {
		return s.checkQuota(ctx, db, pg, owner, size, true, "")
	}); err != nil {
		return err
	}
	return insert()
}

// Usage kullanıcının kullanımı ve kotası.
func (s *Service) Usage(ctx context.Context, user string) (Usage, error) {
	u := Usage{Quota: s.quota(user)}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var err error
		u.Used, err = usage(ctx, db, pg, user)
		return err
	})
	return u, err
}

// UsageAll bütün kullanıcıların kullanımı (yönetici kullanıcı listesi için).
func (s *Service) UsageAll(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		clear(out)
		for _, query := range []string{
			"SELECT owner, COALESCE(SUM(size), 0) FROM kokpit_files WHERE is_dir = FALSE GROUP BY owner",
			"SELECT owner, COALESCE(SUM(size), 0) FROM kokpit_attachments GROUP BY owner",
		} {
			rows, err := db.QueryContext(ctx, query)
			if err != nil {
				return err
			}
			for rows.Next() {
				var o string
				var n int64
				if err := rows.Scan(&o, &n); err != nil {
					rows.Close()
					return err
				}
				out[o] += n
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// Manager servisin çalışma alanı yöneticisi.
func (s *Service) Manager() *workspace.Manager { return s.ws }
