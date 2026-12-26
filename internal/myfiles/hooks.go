package myfiles

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Processor bir dosyanın içeriği oluşturulduktan veya değiştikten sonra çağrılır
// (küçük resim, EXIF, süre; Galeri/Medya). Arka planda, en fazla 2 eşzamanlı işçiyle
// çalışır. İşlemci işi bitince (başarısız olsa da) MarkProcessed çağırmalıdır.
// Sadece image, video ve audio türündeki dosyalar için çağrılır; diğerleri
// processed=true olarak kaydedilir.
type Processor func(ctx context.Context, fileID int64)

// ReadHook sahiplik ve paylaşım dışında ek okuma erişimi (albüm paylaşımı gibi).
type ReadHook func(ctx context.Context, user string, fileID int64) bool

// Meta işlemcinin bulduğu üst veri; nil alanlar değişmez.
type Meta struct {
	TakenAt  *int64
	Width    *int
	Height   *int
	Duration *float64
	Lat      *float64
	Lon      *float64
}

var (
	procMu    sync.RWMutex
	processor Processor
	hooks     []ReadHook
	def       atomic.Pointer[Service]
)

// SetProcessor işlemciyi ayarlar (nil = kapalı).
func SetProcessor(fn Processor) {
	procMu.Lock()
	processor = fn
	procMu.Unlock()
}

func getProcessor() Processor {
	procMu.RLock()
	defer procMu.RUnlock()
	return processor
}

// RegisterReadHook ek okuma erişimi kancası ekler. Kanca veritabanı bağlantısı
// tutulmadan çağrılır; sadece canlı (silinmemiş) dosyalar için sorulur.
func RegisterReadHook(fn ReadHook) {
	procMu.Lock()
	hooks = append(hooks, fn)
	procMu.Unlock()
}

func (s *Service) readHook(ctx context.Context, user string, id int64) bool {
	procMu.RLock()
	list := append([]ReadHook(nil), hooks...)
	procMu.RUnlock()
	for _, h := range list {
		if h(ctx, user, id) {
			return true
		}
	}
	return false
}

// Install servisi paket düzeyindeki kancaların (Blob, SaveThumb, SetMeta,
// MarkProcessed, CanRead) kullanacağı servis yapar.
func (s *Service) Install() { def.Store(s) }

// Default kurulu servis (yoksa nil).
func Default() *Service { return def.Load() }

func installed() (*Service, error) {
	s := def.Load()
	if s == nil {
		return nil, workspace.ErrNotReady
	}
	return s, nil
}

// Blob dosyanın blob yolunu ve MIME türünü döner (erişim denetimi yapmaz: işlemci için).
func Blob(ctx context.Context, fileID int64) (string, string, error) {
	s, err := installed()
	if err != nil {
		return "", "", err
	}
	return s.Blob(ctx, fileID)
}

// Blob bkz. paket düzeyindeki Blob.
func (s *Service) Blob(ctx context.Context, fileID int64) (string, string, error) {
	var f File
	err := s.run(ctx, func(db *sql.DB, pg bool) error {
		var err error
		f, err = getRow(ctx, db, pg, fileID)
		return err
	})
	if err != nil {
		return "", "", err
	}
	if f.IsDir || f.blob == "" {
		return "", "", ErrNotFound
	}
	p, err := s.blobPath(f.blob)
	return p, f.Mime, err
}

// SaveThumb dosyanın küçük resmini (JPEG) kaydeder; eskisi silinir.
func SaveThumb(ctx context.Context, fileID int64, jpeg []byte) error {
	s, err := installed()
	if err != nil {
		return err
	}
	return s.SaveThumb(ctx, fileID, jpeg)
}

// SaveThumb bkz. paket düzeyindeki SaveThumb.
func (s *Service) SaveThumb(ctx context.Context, fileID int64, jpeg []byte) error {
	if len(jpeg) == 0 || len(jpeg) > MaxThumbBytes {
		return uerr(400, "Geçersiz küçük resim")
	}
	name, f, err := s.createBlob()
	if err != nil {
		return err
	}
	_, err = f.Write(jpeg)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		s.removeBlob(name)
		return err
	}
	var old string
	err = s.tx(ctx, func(tx *sql.Tx, pg bool) error {
		f, err := getRow(ctx, tx, pg, fileID)
		if err != nil {
			return err
		}
		old = f.thumb
		_, err = tx.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET thumb = ? WHERE id = ?"), name, fileID)
		return err
	})
	if err != nil {
		s.removeBlob(name)
		return err
	}
	if old != "" {
		s.removeBlob(old)
	}
	return nil
}

// SetMeta işlemcinin bulduğu üst veriyi yazar (nil alanlar değişmez).
func SetMeta(ctx context.Context, fileID int64, m Meta) error {
	s, err := installed()
	if err != nil {
		return err
	}
	return s.SetMeta(ctx, fileID, m)
}

// SetMeta bkz. paket düzeyindeki SetMeta.
func (s *Service) SetMeta(ctx context.Context, fileID int64, m Meta) error {
	sets := ""
	var args []any
	add := func(col string, v any) {
		if sets != "" {
			sets += ", "
		}
		sets += col + " = ?"
		args = append(args, v)
	}
	if m.TakenAt != nil {
		add("taken_at", *m.TakenAt)
	}
	if m.Width != nil {
		add("width", *m.Width)
	}
	if m.Height != nil {
		add("height", *m.Height)
	}
	if m.Duration != nil {
		add("duration", *m.Duration)
	}
	if m.Lat != nil && m.Lon != nil {
		add("gps_lat", *m.Lat)
		add("gps_lon", *m.Lon)
	}
	if sets == "" {
		return nil
	}
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		res, err := db.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET "+sets+" WHERE id = ?"), append(args, fileID)...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var x int
			if db.QueryRowContext(ctx, q(pg, "SELECT 1 FROM kokpit_files WHERE id = ?"), fileID).Scan(&x) != nil {
				return ErrNotFound
			}
		}
		return nil
	})
}

// MarkProcessed dosyayı işlenmiş olarak işaretler.
func MarkProcessed(ctx context.Context, fileID int64) error {
	s, err := installed()
	if err != nil {
		return err
	}
	return s.MarkProcessed(ctx, fileID)
}

// MarkProcessed bkz. paket düzeyindeki MarkProcessed.
func (s *Service) MarkProcessed(ctx context.Context, fileID int64) error {
	return s.run(ctx, func(db *sql.DB, pg bool) error {
		_, err := db.ExecContext(ctx, q(pg, "UPDATE kokpit_files SET processed = TRUE WHERE id = ?"), fileID)
		return err
	})
}

// CanRead kullanıcı dosyayı okuyabiliyor mu (sahip, paylaşım veya okuma kancası;
// silinmiş dosyalar okunamaz)? Okuyamıyorsa ErrNotFound (404).
func CanRead(ctx context.Context, user string, fileID int64) error {
	s, err := installed()
	if err != nil {
		return err
	}
	return s.CanRead(ctx, user, fileID)
}

// CanRead bkz. paket düzeyindeki CanRead.
func (s *Service) CanRead(ctx context.Context, user string, fileID int64) error {
	a, err := s.readAccess(ctx, user, fileID)
	if err != nil {
		return err
	}
	if a.f.DeletedAt != nil {
		return ErrNotFound
	}
	return nil
}

// ---- işçi havuzu ----

const workers = 2

func (s *Service) startWorkers() {
	s.workOnce.Do(func() {
		s.work = make(chan int64, 1024)
		for i := 0; i < workers; i++ {
			go s.worker()
		}
	})
}

func (s *Service) worker() {
	for id := range s.work {
		s.runJob(id)
	}
}

// runJob tek bir işi çalıştırır ve sayaçtan düşer.
func (s *Service) runJob(id int64) {
	defer s.jobs.Add(-1)
	defer s.inflight.Delete(id)
	p := getProcessor()
	if p == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("dosya işleme #%d: %v", id, r)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	p(ctx, id)
}

// Drain kuyruktaki ve işlenmekte olan bütün işler bitene kadar bekler (ctx bitince
// hatayla döner). Kapanışta ve testlerde işlemciyi kaldırmadan önce kullanılır:
// arka planda hâlâ çalışan bir işlemci kalmaz.
func (s *Service) Drain(ctx context.Context) error {
	t := time.NewTicker(5 * time.Millisecond)
	defer t.Stop()
	for s.jobs.Load() > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// enqueue dosyayı işleme kuyruğuna ekler (kuyruk doluysa atlanır; arka plan
// taraması processed=false dosyaları sonra yakalar).
func (s *Service) enqueue(id int64) {
	if getProcessor() == nil {
		return
	}
	s.startWorkers()
	if _, busy := s.inflight.LoadOrStore(id, true); busy {
		return
	}
	s.jobs.Add(1)
	select {
	case s.work <- id:
	default:
		s.jobs.Add(-1)
		s.inflight.Delete(id)
	}
}

// enqueueWait kuyrukta yer açılana kadar bekler (arka plan taraması için).
func (s *Service) enqueueWait(ctx context.Context, id int64) error {
	s.startWorkers()
	if _, busy := s.inflight.LoadOrStore(id, true); busy {
		return nil
	}
	s.jobs.Add(1)
	select {
	case s.work <- id:
		return nil
	case <-ctx.Done():
		s.jobs.Add(-1)
		s.inflight.Delete(id)
		return ctx.Err()
	}
}

// enqueueUnprocessed öğe ve (klasörse) altındaki işlenmemiş dosyaları kuyruğa ekler.
func (s *Service) enqueueUnprocessed(ctx context.Context, id int64) {
	if getProcessor() == nil {
		return
	}
	var ids []int64
	s.run(ctx, func(db *sql.DB, pg bool) error {
		f, err := getRow(ctx, db, pg, id)
		if err != nil {
			return err
		}
		nodes := []node{{f: f}}
		if f.IsDir {
			sub, err := subtree(ctx, db, pg, id, "")
			if err != nil {
				return err
			}
			nodes = append(nodes, sub...)
		}
		for _, n := range nodes {
			if !n.f.IsDir && !n.f.processed {
				ids = append(ids, n.f.ID)
			}
		}
		return nil
	})
	for _, id := range ids {
		s.enqueue(id)
	}
}

// Backfill processed=false olan canlı dosyaları düşük öncelikle (partiler halinde,
// kuyruk boşaldıkça) işleme kuyruğuna ekler. Eklenen sayıyı döner.
func (s *Service) Backfill(ctx context.Context) (int, error) {
	if getProcessor() == nil {
		return 0, nil
	}
	var last int64
	count := 0
	for {
		var ids []int64
		err := s.run(ctx, func(db *sql.DB, pg bool) error {
			ids = ids[:0]
			rows, err := db.QueryContext(ctx, q(pg, "SELECT id FROM kokpit_files WHERE processed = FALSE AND is_dir = FALSE AND deleted_at IS NULL AND id > ? ORDER BY id LIMIT 100"), last)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					return err
				}
				ids = append(ids, id)
			}
			return rows.Err()
		})
		if err != nil || len(ids) == 0 {
			return count, err
		}
		for _, id := range ids {
			if err := s.enqueueWait(ctx, id); err != nil {
				return count, err
			}
			count++
			last = id
		}
	}
}

// ---- arka plan işleri ----

// RunJobs çalışma alanı hazır olunca işlenmemiş dosyaları tarar; saatte bir 30
// günden eski çöpleri ve süresi dolmuş yüklemeleri temizler. ctx bitene kadar çalışır.
func (s *Service) RunJobs(ctx context.Context) {
	ready := false
	for {
		if err := s.run(ctx, func(db *sql.DB, pg bool) error { return db.PingContext(ctx) }); err == nil {
			if !ready {
				ready = true
				go s.backfillOnce(ctx)
			}
			s.housekeeping(ctx)
		}
		wait := time.Hour
		if !ready {
			wait = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if ready {
			go s.backfillOnce(ctx)
		}
	}
}

var backfilling atomic.Bool

// backfillOnce aynı anda tek tarama çalıştırır.
func (s *Service) backfillOnce(ctx context.Context) {
	if !backfilling.CompareAndSwap(false, true) {
		return
	}
	defer backfilling.Store(false)
	if n, err := s.Backfill(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("dosyalar: işlenmemiş dosya taraması: %v", err)
	} else if n > 0 {
		log.Printf("dosyalar: %d işlenmemiş dosya kuyruğa eklendi", n)
	}
}

func (s *Service) housekeeping(ctx context.Context) {
	if n, freed, err := s.PurgeTrash(ctx, s.now().Add(-TrashTTL).Unix()); err != nil {
		log.Printf("dosyalar: çöp kutusu temizliği: %v", err)
	} else if n > 0 {
		log.Printf("dosyalar: çöp kutusundan %d öğe kalıcı silindi (%d bayt)", n, freed)
	}
	if n, err := s.CleanupUploads(ctx); err != nil {
		log.Printf("dosyalar: yükleme temizliği: %v", err)
	} else if n > 0 {
		log.Printf("dosyalar: süresi dolmuş %d yükleme silindi", n)
	}
}

// StartJobs RunJobs'u arka planda başlatır.
func (s *Service) StartJobs() { go s.RunJobs(context.Background()) }
