// Package attachments notlara ve görevlere eklenen dosyaları yönetir. Dosyaların
// kendisi diskte (<veri klasörü>/calisma-alani/ekler/<rastgele ad>, klasör 0700,
// dosyalar 0600), kayıtları çalışma alanı veritabanında (kokpit_attachments).
//
// Erişim, ekin bağlı olduğu kaydınkiyle aynıdır: her tür ("note", "task") kendi
// Authorizer'ını kaydeder. İndirme için okuma, yükleme ve silme için düzenleme
// izni gerekir. Kayıtlı Authorizer'ı olmayan türe hiçbir işlem yapılamaz.
package attachments

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// MaxSize tek bir ekin en büyük boyutu.
const MaxSize int64 = 20 << 20

// Kullanıcılar (owner, Authorizer'ların user parametresi) değişmez kullanıcı
// kimliğiyle tutulur (userref); kullanıcı adı değil.

// Authorizer kullanıcının refID kaydına erişimini denetler: write=false okuma,
// write=true düzenleme. İzin yoksa *workspace.Error döner (okuyamıyorsa 404,
// okuyup düzenleyemiyorsa 403).
type Authorizer func(ctx context.Context, user string, role roles.Role, refID int64, write bool) error

// Info ek kaydı (API biçimi).
type Info struct {
	ID        int64  `json:"id"`
	Filename  string `json:"filename"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"createdAt"`
	URL       string `json:"url"`

	Owner  string `json:"-"`
	Kind   string `json:"-"`
	RefID  int64  `json:"-"`
	stored string
}

// Attachments ek deposu.
type Attachments struct {
	ws  *workspace.Manager
	dir string
	now func() time.Time

	mu   sync.RWMutex
	auth map[string]Authorizer

	// Quota eklerin yükleyenin depolama kotasına sayılması (Dosyalarım ile ortak kota).
	// Ekin size baytı kotaya sığıyorsa insert'i (kotayla aynı kilit altında) çalıştırır,
	// sığmıyorsa 413 hatası döner. nil ise kota uygulanmaz.
	Quota func(ctx context.Context, user string, size int64, insert func() error) error
}

// New ek deposu oluşturur; dir yoksa ilk yüklemede 0700 ile oluşturulur.
// ws nil olabilir (her işlem ErrNotReady döner).
func New(ws *workspace.Manager, dir string) *Attachments {
	return &Attachments{ws: ws, dir: dir, now: time.Now, auth: map[string]Authorizer{}}
}

// Dir eklerin klasörü.
func (a *Attachments) Dir() string { return a.dir }

// Register bir tür için erişim denetleyicisi kaydeder ("note", "task").
func (a *Attachments) Register(kind string, fn Authorizer) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.auth[kind] = fn
}

func uerr(code int, msg string) error { return &workspace.Error{Code: code, Msg: msg} }

var (
	errNotFound  = uerr(http.StatusNotFound, "Ek bulunamadı")
	errBadKind   = uerr(http.StatusBadRequest, "Geçersiz ek türü")
	errTooLarge  = uerr(http.StatusRequestEntityTooLarge, "Dosya çok büyük (en fazla 20 MB)")
	errEmptyFile = uerr(http.StatusBadRequest, "Dosya boş")
)

// Authorize kayıtlı denetleyiciyle erişimi kontrol eder.
func (a *Attachments) Authorize(ctx context.Context, kind, user string, role roles.Role, refID int64, write bool) error {
	a.mu.RLock()
	fn := a.auth[kind]
	a.mu.RUnlock()
	if fn == nil {
		return errBadKind
	}
	if refID <= 0 || user == "" {
		return uerr(http.StatusNotFound, "Kayıt bulunamadı")
	}
	return fn(ctx, user, role, refID, write)
}

var storedRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (a *Attachments) path(stored string) (string, error) {
	if !storedRe.MatchString(stored) { // veritabanındaki değer bozulsa bile klasör dışına çıkılamaz
		return "", errNotFound
	}
	return filepath.Join(a.dir, stored), nil
}

func (a *Attachments) ensureDir() error {
	if a.dir == "" {
		return errors.New("ek klasörü yapılandırılmamış")
	}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(a.dir, 0o700)
}

// CleanFilename dosya adını güvenli hale getirir: yol kısımları, kontrol ve
// yön karakterleri atılır, 255 karakterle sınırlanır.
func CleanFilename(name string) string {
	name = strings.ToValidUTF8(name, "")
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '"' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	name = strings.Trim(name, ".")
	if utf8.RuneCountInString(name) > 255 {
		ext := filepath.Ext(name)
		if utf8.RuneCountInString(ext) > 20 {
			ext = ""
		}
		r := []rune(strings.TrimSuffix(name, ext))
		name = string(r[:255-utf8.RuneCountInString(ext)]) + ext
	}
	for len(name) > 255 { // 255 bayt sınırı (VARCHAR(255) utf8mb4 için rune yeterli ama emin olalım)
		r := []rune(name)
		name = string(r[:len(r)-1])
	}
	if name == "" {
		name = "dosya"
	}
	return name
}

// inlineTypes tarayıcıda gösterilebilecek resim türleri (koklanan içeriğe göre).
var inlineTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// Inline bu MIME türü sayfada gösterilebilir mi?
func Inline(mime string) bool { return inlineTypes[mime] }

// sniff ilk baytlardan MIME türü (parametreler atılır).
func sniff(head []byte) string {
	m := http.DetectContentType(head)
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = m[:i]
	}
	m = strings.TrimSpace(m)
	if len(m) > 100 {
		m = "application/octet-stream"
	}
	return m
}

func randName() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *Attachments) withDB(ctx context.Context, fn func(db *sql.DB, pg bool) error) error {
	if a.ws == nil {
		return workspace.ErrNotReady
	}
	return a.ws.Run(ctx, fn)
}

// Upload r'deki dosyayı (en fazla MaxSize) kaydeder. Kullanıcının kayıtta
// düzenleme izni olmalı.
func (a *Attachments) Upload(ctx context.Context, user string, role roles.Role, kind string, refID int64, filename string, r io.Reader) (Info, error) {
	var info Info
	if err := a.Authorize(ctx, kind, user, role, refID, true); err != nil {
		return info, err
	}
	if err := a.ensureDir(); err != nil {
		return info, err
	}
	stored := randName()
	final := filepath.Join(a.dir, stored)
	tmp, err := os.CreateTemp(a.dir, ".yukleniyor-*")
	if err != nil {
		return info, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // başarılıysa yeniden adlandırılmış olur
	n, err := io.Copy(tmp, io.LimitReader(r, MaxSize+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return info, errTooLarge
		}
		return info, uerr(http.StatusBadRequest, "Dosya alınamadı: "+err.Error())
	}
	if n > MaxSize {
		return info, errTooLarge
	}
	if n == 0 {
		return info, errEmptyFile
	}
	f, err := os.Open(tmpName)
	if err != nil {
		return info, err
	}
	head := make([]byte, 512)
	hn, _ := io.ReadFull(f, head)
	f.Close()
	info = Info{Filename: CleanFilename(filename), Mime: sniff(head[:hn]), Size: n, CreatedAt: a.now().Unix(),
		Owner: user, Kind: kind, RefID: refID, stored: stored}
	if err := os.Rename(tmpName, final); err != nil {
		return Info{}, err
	}
	os.Chmod(final, 0o600)
	insert := func() error {
		return a.withDB(ctx, func(db *sql.DB, pg bool) error {
			q := "INSERT INTO kokpit_attachments (owner, kind, ref_id, filename, mime, size, stored, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)"
			args := []any{user, kind, refID, info.Filename, info.Mime, info.Size, stored, info.CreatedAt}
			if pg {
				return db.QueryRowContext(ctx, workspace.Rebind(q+" RETURNING id", pg), args...).Scan(&info.ID)
			}
			res, err := db.ExecContext(ctx, q, args...)
			if err != nil {
				return err
			}
			info.ID, err = res.LastInsertId()
			return err
		})
	}
	if a.Quota != nil {
		err = a.Quota(ctx, user, info.Size, insert)
	} else {
		err = insert()
	}
	if err != nil {
		os.Remove(final)
		return Info{}, err
	}
	// kayıt bu sırada silindiyse (veya erişim kalktıysa) eki geri al
	if err := a.Authorize(ctx, kind, user, role, refID, true); err != nil {
		a.deleteRows(context.WithoutCancel(ctx), []Info{info})
		return Info{}, err
	}
	info.URL = "/api/attachments/" + strconv.FormatInt(info.ID, 10)
	return info, nil
}

const cols = "id, owner, kind, ref_id, filename, mime, size, stored, created_at"

func scanInfo(sc interface{ Scan(...any) error }) (Info, error) {
	var i Info
	err := sc.Scan(&i.ID, &i.Owner, &i.Kind, &i.RefID, &i.Filename, &i.Mime, &i.Size, &i.stored, &i.CreatedAt)
	i.URL = "/api/attachments/" + strconv.FormatInt(i.ID, 10)
	return i, err
}

// get ek kaydı (erişim denetimi yok).
func (a *Attachments) get(ctx context.Context, id int64) (Info, error) {
	var info Info
	if id <= 0 {
		return info, errNotFound
	}
	err := a.withDB(ctx, func(db *sql.DB, pg bool) error {
		var err error
		info, err = scanInfo(db.QueryRowContext(ctx, workspace.Rebind("SELECT "+cols+" FROM kokpit_attachments WHERE id = ?", pg), id))
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	})
	return info, err
}

// authorizeAttachment eki okur ve bağlı kayıttaki erişimi denetler. Kayıt
// okunamıyorsa ek "bulunamadı" sayılır (varlığı sızdırılmaz).
func (a *Attachments) authorizeAttachment(ctx context.Context, user string, role roles.Role, id int64, write bool) (Info, error) {
	info, err := a.get(ctx, id)
	if err != nil {
		return info, err
	}
	if err := a.Authorize(ctx, info.Kind, user, role, info.RefID, write); err != nil {
		if workspace.StatusOf(err) == http.StatusNotFound || errors.Is(err, errBadKind) {
			return Info{}, errNotFound
		}
		return Info{}, err
	}
	return info, nil
}

// Open okuma izniyle eki açar; çağıran dosyayı kapatır.
func (a *Attachments) Open(ctx context.Context, user string, role roles.Role, id int64) (Info, *os.File, error) {
	info, err := a.authorizeAttachment(ctx, user, role, id, false)
	if err != nil {
		return info, nil, err
	}
	p, err := a.path(info.stored)
	if err != nil {
		return info, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return info, nil, uerr(http.StatusNotFound, "Ek dosyası diskte bulunamadı")
	}
	return info, f, nil
}

// Delete düzenleme izniyle eki siler.
func (a *Attachments) Delete(ctx context.Context, user string, role roles.Role, id int64) error {
	info, err := a.authorizeAttachment(ctx, user, role, id, true)
	if err != nil {
		return err
	}
	return a.deleteRows(ctx, []Info{info})
}

// List kaydın ekleri (eskiden yeniye). Erişim denetimi YAPMAZ: çağıran kaydı
// okuyabildiğini önceden doğrulamış olmalı.
func (a *Attachments) List(ctx context.Context, kind string, refID int64) ([]Info, error) {
	out := []Info{}
	err := a.withDB(ctx, func(db *sql.DB, pg bool) error {
		out = out[:0]
		rows, err := db.QueryContext(ctx, workspace.Rebind("SELECT "+cols+" FROM kokpit_attachments WHERE kind = ? AND ref_id = ? ORDER BY created_at, id", pg), kind, refID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			i, err := scanInfo(rows)
			if err != nil {
				return err
			}
			out = append(out, i)
		}
		return rows.Err()
	})
	return out, err
}

// DeleteFor kaydın bütün eklerini (veritabanı kayıtları ve dosyalar) siler.
// Not veya görev silindikten sonra çağrılır; erişim denetimi yapmaz.
func (a *Attachments) DeleteFor(ctx context.Context, kind string, refID int64) error {
	return a.DeleteForMany(ctx, kind, []int64{refID})
}

// DeleteForMany birden çok kaydın eklerini siler (örneğin proje silinince görevlerinki).
func (a *Attachments) DeleteForMany(ctx context.Context, kind string, refIDs []int64) error {
	const chunk = 200
	for len(refIDs) > 0 {
		part := refIDs
		if len(part) > chunk {
			part = part[:chunk]
		}
		refIDs = refIDs[len(part):]
		var list []Info
		err := a.withDB(ctx, func(db *sql.DB, pg bool) error {
			list = list[:0]
			ph := make([]string, len(part))
			args := []any{kind}
			for i, id := range part {
				ph[i] = "?"
				args = append(args, id)
			}
			rows, err := db.QueryContext(ctx, workspace.Rebind("SELECT "+cols+" FROM kokpit_attachments WHERE kind = ? AND ref_id IN ("+strings.Join(ph, ", ")+")", pg), args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				i, err := scanInfo(rows)
				if err != nil {
					return err
				}
				list = append(list, i)
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
		if err := a.deleteRows(ctx, list); err != nil {
			return err
		}
	}
	return nil
}

// deleteRows kayıtları siler, sonra dosyaları kaldırır.
func (a *Attachments) deleteRows(ctx context.Context, list []Info) error {
	if len(list) == 0 {
		return nil
	}
	err := a.withDB(ctx, func(db *sql.DB, pg bool) error {
		ph := make([]string, len(list))
		args := make([]any, len(list))
		for i, it := range list {
			ph[i], args[i] = "?", it.ID
		}
		_, err := db.ExecContext(ctx, workspace.Rebind("DELETE FROM kokpit_attachments WHERE id IN ("+strings.Join(ph, ", ")+")", pg), args...)
		return err
	})
	if err != nil {
		return err
	}
	for _, it := range list {
		if p, err := a.path(it.stored); err == nil {
			os.Remove(p)
		}
	}
	return nil
}
