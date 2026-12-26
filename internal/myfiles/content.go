package myfiles

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// ---- blob'lar ----

const headSize = 8 << 10

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// blobPath blob adının diskteki yolu. Ad veritabanından gelse bile sadece
// 32 onaltılık karakter kabul edilir: klasör dışına çıkılamaz.
func (s *Service) blobPath(name string) (string, error) {
	if !blobRe.MatchString(name) || s.dir == "" {
		return "", ErrNotFound
	}
	return filepath.Join(s.dir, name[:2], name), nil
}

func (s *Service) ensureDir(sub string) error {
	if s.dir == "" {
		return errors.New("dosya deposu yapılandırılmamış")
	}
	for _, d := range []string{s.dir, filepath.Join(s.dir, sub)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// createBlob yeni, boş bir blob dosyası oluşturur (0600).
func (s *Service) createBlob() (string, *os.File, error) {
	for i := 0; i < 5; i++ {
		name := randHex(16)
		if err := s.ensureDir(name[:2]); err != nil {
			return "", nil, err
		}
		p, _ := s.blobPath(name)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		return name, f, nil
	}
	return "", nil, errors.New("blob oluşturulamadı")
}

func (s *Service) removeBlob(name string) {
	if p, err := s.blobPath(name); err == nil {
		os.Remove(p)
	}
}

func (s *Service) copyBlob(name string) (string, error) {
	p, err := s.blobPath(name)
	if err != nil {
		return "", err
	}
	src, err := os.Open(p)
	if err != nil {
		return "", uerr(404, "Dosya içeriği diskte bulunamadı")
	}
	defer src.Close()
	nb, dst, err := s.createBlob()
	if err != nil {
		return "", err
	}
	_, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		s.removeBlob(nb)
		return "", err
	}
	return nb, nil
}

// written yazılan blob'un özeti.
type written struct {
	blob      string
	size      int64
	sha       string
	head      []byte
	truncated bool
}

// headWriter ilk headSize baytı tutar.
type headWriter struct{ b []byte }

func (h *headWriter) Write(p []byte) (int, error) {
	if room := headSize - len(h.b); room > 0 {
		h.b = append(h.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// writeBlob r'yi (en fazla limit bayt) yeni bir blob'a yazar. limit aşılırsa tooLarge döner.
func (s *Service) writeBlob(r io.Reader, limit int64, tooLarge error) (written, error) {
	var w written
	name, f, err := s.createBlob()
	if err != nil {
		return w, err
	}
	h := sha256.New()
	hw := &headWriter{}
	n, err := io.Copy(io.MultiWriter(f, h, hw), io.LimitReader(r, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = tooLarge
	}
	if err != nil {
		s.removeBlob(name)
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return w, tooLarge
		}
		return w, err
	}
	return written{blob: name, size: n, sha: hex.EncodeToString(h.Sum(nil)), head: hw.b, truncated: n > int64(len(hw.b))}, nil
}

// hashBlob var olan blob'un özetini ve ilk baytlarını hesaplar.
func (s *Service) hashBlob(ctx context.Context, name string) (written, error) {
	w := written{blob: name}
	p, err := s.blobPath(name)
	if err != nil {
		return w, err
	}
	f, err := os.Open(p)
	if err != nil {
		return w, err
	}
	defer f.Close()
	h := sha256.New()
	hw := &headWriter{}
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return w, err
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			hw.Write(buf[:n])
			w.size += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return w, rerr
		}
	}
	w.sha, w.head, w.truncated = hex.EncodeToString(h.Sum(nil)), hw.b, w.size > int64(len(hw.b))
	return w, nil
}

// createFromBlob yazılmış blob'u hedef klasöre dosya olarak kaydeder (kota, ad
// çakışması kilit altında, işlem içinde). post aynı işlemde çalışır (yükleme
// oturumunu silmek gibi). Hata olursa blob'u silmek çağıranın işidir.
func (s *Service) createFromBlob(ctx context.Context, act Actor, parent *int64, name string, autoRename bool, w written, except string, post func(*sql.Tx, bool) error) (File, error) {
	unlock := s.lockOwner(s.ownerOf(ctx, act.User, parent))
	defer unlock()
	kind, mt := DetectKind(name, w.head, w.truncated)
	var id int64
	err := s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		owner, _, err := s.parentTarget(ctx, tx, pg, act, parent)
		if err != nil {
			return err
		}
		if err := s.checkQuota(ctx, tx, pg, owner, w.size, true, except); err != nil {
			return err
		}
		name, err := freeName(ctx, tx, pg, owner, parent, name, false, autoRename, 0)
		if err != nil {
			return err
		}
		id, err = s.insertRow(ctx, tx, pg, newRow{owner: owner, parent: parent, name: name, size: w.size, mime: mt, blob: w.blob,
			sha: w.sha, kind: kind, processed: !needsProcessing(kind)})
		if err != nil {
			return err
		}
		if post != nil {
			return post(tx, pg)
		}
		return nil
	})
	if err != nil {
		return File{}, err
	}
	if needsProcessing(kind) {
		s.enqueue(id)
	}
	return s.Get(ctx, act, id)
}

// precheck yükleme başlamadan hedefe yazma iznini denetler.
func (s *Service) precheck(ctx context.Context, act Actor, parent *int64) error {
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		_, _, err := s.parentTarget(ctx, db, pg, act, parent)
		return err
	})
}

// Upload tek parça yükleme (en fazla 100 MB).
func (s *Service) Upload(ctx context.Context, act Actor, parent *int64, name string, autoRename bool, r io.Reader) (File, error) {
	name, err := CleanName(name)
	if err != nil {
		return File{}, err
	}
	if err := s.precheck(ctx, act, parent); err != nil {
		return File{}, err
	}
	w, err := s.writeBlob(r, MaxSmallUpload, uerr(413, "Dosya çok büyük (en fazla 100 MB; daha büyük dosyalar parça parça yüklenir)"))
	if err != nil {
		return File{}, err
	}
	f, err := s.createFromBlob(ctx, act, parent, name, autoRename, w, "", nil)
	if err != nil {
		s.removeBlob(w.blob)
	}
	return f, err
}

// ---- parça parça yükleme ----

// UploadInfo yükleme oturumu.
type UploadInfo struct {
	ID        string `json:"id"`
	Size      int64  `json:"size"`
	Received  int64  `json:"received"`
	ChunkSize int64  `json:"chunkSize,omitempty"`
}

// OffsetError parça yanlış konumdan gönderildi (409); Received güncel konum.
type OffsetError struct{ Received int64 }

func (e *OffsetError) Error() string {
	return "Parça beklenen konumdan gönderilmedi; yüklemeye kaldığı yerden devam edin"
}

var errUploadGone = uerr(404, "Yükleme oturumu bulunamadı veya süresi doldu")

type upload struct {
	id, owner, name, blob string
	parent                *int64
	size, received        int64
	expires               int64
}

func (s *Service) getUpload(ctx context.Context, db querier, pg bool, user, id string) (upload, error) {
	var u upload
	if user == "" || len(id) != 32 || !blobRe.MatchString(id) {
		return u, errUploadGone
	}
	var parent sql.NullInt64
	err := db.QueryRowContext(ctx, q(pg, "SELECT id, owner, parent_id, name, size, received, `blob`, expires_at FROM kokpit_uploads WHERE id = ? AND owner = ?"), id, user).
		Scan(&u.id, &u.owner, &parent, &u.name, &u.size, &u.received, &u.blob, &u.expires)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && u.expires <= s.now().Unix()) {
		return u, errUploadGone
	}
	if parent.Valid {
		v := parent.Int64
		u.parent = &v
	}
	return u, err
}

// StartUpload yükleme oturumu açar; kota ve ad çakışması baştan denetlenir.
func (s *Service) StartUpload(ctx context.Context, act Actor, parent *int64, name string, size int64, autoRename bool) (UploadInfo, error) {
	var info UploadInfo
	name, err := CleanName(name)
	if err != nil {
		return info, err
	}
	if size < 0 {
		return info, uerr(400, "Geçersiz boyut")
	}
	if size > MaxFileSize {
		return info, errTooLarge
	}
	if !act.canWrite() {
		return info, errReadOnly
	}
	unlock := s.lockOwner(s.ownerOf(ctx, act.User, parent))
	defer unlock()
	bname := randHex(16)
	id := randHex(16)
	err = s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		owner, _, err := s.parentTarget(ctx, tx, pg, act, parent)
		if err != nil {
			return err
		}
		if err := s.checkQuota(ctx, tx, pg, owner, size, true, ""); err != nil {
			return err
		}
		if name, err = freeName(ctx, tx, pg, owner, parent, name, false, autoRename, 0); err != nil {
			return err
		}
		now := s.now()
		_, err = tx.ExecContext(ctx, q(pg, "INSERT INTO kokpit_uploads (id, owner, parent_id, name, size, received, `blob`, created_at, expires_at) VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?)"),
			id, act.User, nullI64(parent), name, size, bname, now.Unix(), now.Add(UploadTTL).Unix())
		return err
	})
	if err != nil {
		return info, err
	}
	// boş blob dosyası (parçalar buna yazılır); oluşturulamazsa oturum geri alınır
	err = s.ensureDir(bname[:2])
	if err == nil {
		p, _ := s.blobPath(bname)
		var f *os.File
		if f, err = os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			f.Close()
		}
	}
	if err != nil {
		cctx := context.WithoutCancel(ctx)
		s.run(cctx, func(db *sql.DB, pg bool) error {
			_, err := db.ExecContext(cctx, q(pg, "DELETE FROM kokpit_uploads WHERE id = ?"), id)
			return err
		})
		return info, err
	}
	return UploadInfo{ID: id, Size: size, Received: 0, ChunkSize: ChunkSize}, nil
}

// UploadStatus yükleme oturumunun durumu (sadece başlatan kullanıcı).
func (s *Service) UploadStatus(ctx context.Context, act Actor, id string) (UploadInfo, error) {
	var info UploadInfo
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		u, err := s.getUpload(ctx, db, pg, act.User, id)
		info = UploadInfo{ID: u.id, Size: u.size, Received: u.received}
		return err
	})
	return info, err
}

// WriteChunk offset konumundan bir parça yazar. offset şu ana kadar alınan bayt
// sayısına eşit olmalı (sırayla); parça en fazla ChunkSize.
func (s *Service) WriteChunk(ctx context.Context, act Actor, id string, offset int64, r io.Reader) (int64, error) {
	if !act.canWrite() {
		return 0, errReadOnly
	}
	unlock := s.lockUpload(id)
	defer unlock()
	var u upload
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var err error
		u, err = s.getUpload(ctx, db, pg, act.User, id)
		return err
	})
	if err != nil {
		return 0, err
	}
	if offset != u.received {
		return u.received, &OffsetError{Received: u.received}
	}
	remaining := u.size - u.received
	limit := min(ChunkSize, remaining)
	p, err := s.blobPath(u.blob)
	if err != nil {
		return u.received, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0o600)
	if err != nil {
		return u.received, uerr(410, "Yüklenen parçalar diskte bulunamadı; yüklemeyi yeniden başlatın")
	}
	defer f.Close()
	if err := f.Truncate(u.received); err != nil { // yarım kalmış önceki yazımı at
		return u.received, err
	}
	n, err := io.Copy(io.NewOffsetWriter(f, u.received), io.LimitReader(r, limit+1))
	if err == nil && n > limit {
		err = uerr(413, "Parça çok büyük veya dosya boyutunu aşıyor (parça en fazla 8 MiB)")
	}
	if err == nil && n == 0 && remaining > 0 {
		err = uerr(400, "Boş parça")
	}
	if err != nil {
		f.Truncate(u.received)
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			err = uerr(413, "Parça çok büyük (en fazla 8 MiB)")
		}
		return u.received, err
	}
	newRecv := u.received + n
	err = s.run(ctx, func(db *sql.DB, pg bool) error {
		res, err := db.ExecContext(ctx, q(pg, "UPDATE kokpit_uploads SET received = ? WHERE id = ? AND owner = ? AND received = ?"), newRecv, id, act.User, u.received)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errUploadGone
		}
		return nil
	})
	if err != nil {
		f.Truncate(u.received)
		return u.received, err
	}
	return newRecv, nil
}

// CompleteUpload bütün parçalar geldiyse dosyayı kaydeder. Kota ve ad çakışması
// yeniden denetlenir (bu arada aynı adda öğe oluştuysa "ad (2)" olarak kaydedilir).
func (s *Service) CompleteUpload(ctx context.Context, act Actor, id string) (File, error) {
	if !act.canWrite() {
		return File{}, errReadOnly
	}
	unlock := s.lockUpload(id)
	defer unlock()
	var u upload
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var err error
		u, err = s.getUpload(ctx, db, pg, act.User, id)
		return err
	})
	if err != nil {
		return File{}, err
	}
	if u.received != u.size {
		return File{}, &OffsetError{Received: u.received}
	}
	w, err := s.hashBlob(ctx, u.blob)
	if err != nil {
		return File{}, uerr(410, "Yüklenen parçalar diskte bulunamadı; yüklemeyi yeniden başlatın")
	}
	if w.size != u.size {
		return File{}, uerr(409, "Yüklenen dosyanın boyutu beklenenden farklı; yüklemeyi yeniden başlatın")
	}
	return s.createFromBlob(ctx, act, u.parent, u.name, true, w, u.id, func(tx *sql.Tx, pg bool) error {
		_, err := tx.ExecContext(ctx, q(pg, "DELETE FROM kokpit_uploads WHERE id = ?"), u.id)
		return err
	})
}

// CancelUpload yükleme oturumunu ve yüklenen parçaları siler.
func (s *Service) CancelUpload(ctx context.Context, act Actor, id string) error {
	unlock := s.lockUpload(id)
	defer unlock()
	var u upload
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var err error
		if u, err = s.getUpload(ctx, db, pg, act.User, id); err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, q(pg, "DELETE FROM kokpit_uploads WHERE id = ?"), id)
		return err
	})
	if err == nil {
		s.removeBlob(u.blob)
	}
	return err
}

// CleanupUploads süresi dolmuş yükleme oturumlarını ve yarım blob'larını siler.
func (s *Service) CleanupUploads(ctx context.Context) (int, error) {
	count := 0
	for {
		type exp struct{ id, blob string }
		var list []exp
		err := s.run(ctx, func(db *sql.DB, pg bool) error {
			list = list[:0]
			rows, err := db.QueryContext(ctx, q(pg, "SELECT id, `blob` FROM kokpit_uploads WHERE expires_at <= ? LIMIT 200"), s.now().Unix())
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var e exp
				if err := rows.Scan(&e.id, &e.blob); err != nil {
					return err
				}
				list = append(list, e)
			}
			return rows.Err()
		})
		if err != nil || len(list) == 0 {
			return count, err
		}
		for _, e := range list {
			unlock := s.lockUpload(e.id)
			err := s.run(ctx, func(db *sql.DB, pg bool) error {
				_, err := db.ExecContext(ctx, q(pg, "DELETE FROM kokpit_uploads WHERE id = ?"), e.id)
				return err
			})
			if err == nil {
				s.removeBlob(e.blob)
				count++
			}
			unlock()
			if err != nil {
				return count, err
			}
		}
		if len(list) < 200 {
			return count, nil
		}
	}
}

// ---- içerik ----

// Open okuma izniyle dosya içeriğini açar (sahibi çöp kutusundakileri de açabilir).
// Çağıran dosyayı kapatır.
func (s *Service) Open(ctx context.Context, act Actor, id int64) (File, *os.File, error) {
	a, err := s.readAccess(ctx, act.User, id)
	if err != nil {
		return File{}, nil, err
	}
	if a.f.IsDir {
		return File{}, nil, errIsDir
	}
	p, err := s.blobPath(a.f.blob)
	if err != nil {
		return File{}, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return File{}, nil, uerr(404, "Dosya içeriği diskte bulunamadı")
	}
	return s.view(a.f, a, act), f, nil
}

// OpenThumb küçük resmi açar (yoksa 404).
func (s *Service) OpenThumb(ctx context.Context, act Actor, id int64) (File, *os.File, error) {
	a, err := s.readAccess(ctx, act.User, id)
	if err != nil {
		return File{}, nil, err
	}
	if a.f.thumb == "" {
		return File{}, nil, uerr(404, "Küçük resim yok")
	}
	p, err := s.blobPath(a.f.thumb)
	if err != nil {
		return File{}, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return File{}, nil, uerr(404, "Küçük resim yok")
	}
	return a.f, f, nil
}

// ETag içerik sürümü ve özetinden.
func ETag(f File) string {
	sha := f.sha
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return `"` + itoa(f.Version) + "-" + sha + `"`
}

// ThumbETag küçük resmin ETag'i.
func ThumbETag(f File) string { return `"t-` + f.thumb + `"` }

// SetContentHeaders içerik yanıtının güvenlik başlıklarını yazar.
func SetContentHeaders(h http.Header, f File, download bool) {
	ctype, inline := ServeMode(f.Kind, f.Mime, download)
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	if cd := mime.FormatMediaType(disp, map[string]string{"filename": f.Name}); cd != "" {
		h.Set("Content-Disposition", cd)
	} else {
		h.Set("Content-Disposition", disp)
	}
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", ETag(f))
}

// ModTime içerik değişiklik zamanı.
func ModTime(f File) time.Time { return time.Unix(f.UpdatedAt, 0) }

// ---- metin ----

// Text GET /text yanıtı.
type Text struct {
	Text    string `json:"text"`
	Version int    `json:"version"`
	Mime    string `json:"mime"`
}

// GetText dosyayı metin olarak okur (en fazla 5 MB, geçerli UTF-8).
func (s *Service) GetText(ctx context.Context, act Actor, id int64) (Text, error) {
	f, fh, err := s.Open(ctx, act, id)
	if err != nil {
		return Text{}, err
	}
	defer fh.Close()
	if f.Size > MaxTextBytes {
		return Text{}, errNotText
	}
	b, err := io.ReadAll(io.LimitReader(fh, MaxTextBytes+1))
	if err != nil {
		return Text{}, err
	}
	if len(b) > MaxTextBytes || !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
		return Text{}, errNotText
	}
	return Text{Text: string(b), Version: f.Version, Mime: f.Mime}, nil
}

// PutText dosyanın içeriğini metinle değiştirir; version güncel sürümle aynı olmalı
// (değilse *ConflictError).
func (s *Service) PutText(ctx context.Context, act Actor, id int64, text string, version int) (File, error) {
	if !act.canWrite() {
		return File{}, errReadOnly
	}
	if len(text) > MaxTextBytes {
		return File{}, errTextTooLarge
	}
	if !utf8.ValidString(text) {
		return File{}, uerr(400, "Metin geçerli UTF-8 değil")
	}
	w, err := s.writeBlob(strings.NewReader(text), MaxTextBytes, errTextTooLarge)
	if err != nil {
		return File{}, err
	}
	unlock := s.lockOwner(s.ownerOf(ctx, act.User, &id))
	defer unlock()
	var conflict *ConflictError
	var oldBlob, oldThumb, kind string
	err = s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		a, err := s.resolve(ctx, tx, pg, act.User, id)
		if err != nil {
			return err
		}
		f := a.f
		switch {
		case !a.canEdit(act):
			return errNoEdit
		case f.IsDir:
			return errIsDir
		case f.DeletedAt != nil:
			return errInTrash
		}
		if version != f.Version {
			conflict = &ConflictError{Current: s.view(f, a, act)}
			return errConflict
		}
		if err := s.checkQuota(ctx, tx, pg, f.Owner, w.size-f.Size, true, ""); err != nil {
			return err
		}
		var mt string
		kind, mt = DetectKind(f.Name, w.head, w.truncated)
		if kind == KindText && f.Kind == KindText {
			mt = f.Mime
		}
		oldBlob, oldThumb = f.blob, f.thumb
		res, err := tx.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET `blob` = ?, sha256 = ?, size = ?, mime = ?, kind = ?, version = version + 1, updated_at = ?, thumb = NULL, processed = ? WHERE id = ? AND version = ?"),
			w.blob, w.sha, w.size, mt, kind, s.now().Unix(), !needsProcessing(kind), id, f.Version)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			conflict = &ConflictError{Current: s.view(f, a, act)}
			return errConflict
		}
		return nil
	})
	if conflict != nil {
		s.removeBlob(w.blob)
		return File{}, conflict
	}
	if err != nil {
		s.removeBlob(w.blob)
		return File{}, err
	}
	for _, b := range []string{oldBlob, oldThumb} {
		if b != "" {
			s.removeBlob(b)
		}
	}
	if needsProcessing(kind) {
		s.enqueue(id)
	}
	return s.Get(ctx, act, id)
}

// CreateText metin dosyası oluşturur.
func (s *Service) CreateText(ctx context.Context, act Actor, parent *int64, name, text string, autoRename bool) (File, error) {
	name, err := CleanName(name)
	if err != nil {
		return File{}, err
	}
	if len(text) > MaxTextBytes {
		return File{}, errTextTooLarge
	}
	if !utf8.ValidString(text) {
		return File{}, uerr(400, "Metin geçerli UTF-8 değil")
	}
	if err := s.precheck(ctx, act, parent); err != nil {
		return File{}, err
	}
	w, err := s.writeBlob(strings.NewReader(text), MaxTextBytes, errTextTooLarge)
	if err != nil {
		return File{}, err
	}
	f, err := s.createFromBlob(ctx, act, parent, name, autoRename, w, "", nil)
	if err != nil {
		s.removeBlob(w.blob)
	}
	return f, err
}

// ---- zip ----

// ZipJob hazırlanmış klasör arşivi.
type ZipJob struct {
	Name    string // arşiv adı (klasör adı + .zip)
	s       *Service
	entries []zipEntry
}

type zipEntry struct {
	path    string
	dir     bool
	blob    string
	kind    string
	modTime int64
}

// PrepareZip klasörün (okuma izniyle) arşivini hazırlar; silinmiş öğeler atlanır.
// Sınırlar (10 GB, 50.000 öğe) yazmaya başlamadan denetlenir.
func (s *Service) PrepareZip(ctx context.Context, act Actor, id int64) (*ZipJob, error) {
	job := &ZipJob{s: s}
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		a, err := s.resolve(ctx, db, pg, act.User, id)
		if err != nil {
			return err
		}
		if !a.f.IsDir {
			return errNotDir
		}
		if a.f.DeletedAt != nil {
			return errInTrash
		}
		job.Name = a.f.Name + ".zip"
		nodes, err := subtree(ctx, db, pg, id, "c.deleted_at IS NULL")
		if err != nil {
			return err
		}
		if len(nodes) > MaxZipEntries {
			return uerr(413, "Klasörde çok fazla öğe var (en fazla 50.000)")
		}
		paths := map[int64]string{id: a.f.Name}
		var total int64
		for _, n := range nodes {
			pp, ok := paths[*n.f.ParentID]
			if !ok {
				continue
			}
			p := pp + "/" + n.f.Name
			paths[n.f.ID] = p
			if !n.f.IsDir {
				total += n.f.Size
			}
			job.entries = append(job.entries, zipEntry{path: p, dir: n.f.IsDir, blob: n.f.blob, kind: n.f.Kind, modTime: n.f.UpdatedAt})
		}
		if total > MaxZipBytes {
			return uerr(413, "Klasör zip olarak indirilemeyecek kadar büyük (en fazla 10 GB)")
		}
		job.entries = append([]zipEntry{{path: a.f.Name, dir: true, modTime: a.f.UpdatedAt}}, job.entries...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return job, nil
}

// Write arşivi w'ye yazar.
func (j *ZipJob) Write(ctx context.Context, w io.Writer) error {
	zw := zip.NewWriter(w)
	for _, e := range j.entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr := &zip.FileHeader{Name: e.path, Modified: time.Unix(e.modTime, 0)}
		if e.dir {
			hdr.Name += "/"
			hdr.SetMode(0o755 | os.ModeDir)
			if _, err := zw.CreateHeader(hdr); err != nil {
				return err
			}
			continue
		}
		hdr.SetMode(0o644)
		hdr.Method = zip.Deflate
		if e.kind == KindImage || e.kind == KindVideo || e.kind == KindAudio {
			hdr.Method = zip.Store // zaten sıkıştırılmış
		}
		zf, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		p, err := j.s.blobPath(e.blob)
		if err != nil {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue // içeriği kayıp dosya boş yazılır
		}
		_, err = io.Copy(zf, f)
		f.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}
