// Package process Dosyalarım'a yüklenen fotoğraf, video ve ses dosyalarından
// küçük resim (≤480 px JPEG) ve bilgi (çekim tarihi, boyutlar, süre, konum) üretir.
//
//   - Görüntüler: JPEG/PNG/GIF standart kütüphaneyle çözülür; JPEG'de küçük bir EXIF
//     ayrıştırıcıyla çekim tarihi, yönlendirme ve GPS okunur. 50 MP üstü çözülmez.
//   - Video/ses: ffprobe varsa süre ve boyutlar, ffmpeg varsa %10'daki kareden kapak
//     (sesde gömülü kapak resmi). Kabuk kullanılmaz, zaman aşımı vardır; girdi
//     sadece yerel dosya protokolü ve izinli biçimlerle açılır.
package process

import (
	"context"
	"log"
	"os"
	"os/exec"
	"strings"
)

// Meta dosyaya yazılacak bilgiler (nil = bilinmiyor).
type Meta struct {
	TakenAt       *int64
	Width, Height *int
	Duration      *float64
	Lat, Lon      *float64
}

// Store Dosyalarım'ın işleyiciye açtığı kancalar.
type Store interface {
	Blob(ctx context.Context, id int64) (path, mime string, err error)
	SaveThumb(ctx context.Context, id int64, jpeg []byte) error
	SetMeta(ctx context.Context, id int64, m Meta) error
	MarkProcessed(ctx context.Context, id int64) error
}

// Processor işleyici. FFmpeg/FFprobe boşsa ilgili adım atlanır.
type Processor struct {
	St      Store
	FFmpeg  string
	FFprobe string
	Logf    func(format string, args ...any)
}

// New araçları PATH'te arar (yoksa video/ses için sadece tür bilgisi kalır).
func New(st Store) *Processor {
	p := &Processor{St: st, Logf: log.Printf}
	p.FFmpeg, _ = exec.LookPath("ffmpeg")
	p.FFprobe, _ = exec.LookPath("ffprobe")
	return p
}

func (p *Processor) logf(f string, a ...any) {
	if p.Logf != nil {
		p.Logf(f, a...)
	}
}

func i64(v int64) *int64      { return &v }
func iptr(v int) *int         { return &v }
func fptr(v float64) *float64 { return &v }

// Process tek dosyayı işler. Hata olsa da dosya "işlendi" işaretlenir ki
// bozuk bir dosya her açılışta tekrar denenmesin. Dosya silinmişse (Blob
// hatası) hiçbir şey yapılmaz.
func (p *Processor) Process(ctx context.Context, id int64) {
	path, mime, err := p.St.Blob(ctx, id)
	if err != nil {
		return
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	switch {
	case mime == "image/jpeg" || mime == "image/png" || mime == "image/gif":
		p.image(ctx, id, path)
	case strings.HasPrefix(mime, "video/"):
		p.av(ctx, id, path, true)
	case strings.HasPrefix(mime, "audio/"):
		p.av(ctx, id, path, false)
	}
	if err := p.St.MarkProcessed(ctx, id); err != nil && ctx.Err() == nil {
		p.logf("medya işleme: %d işlendi işaretlenemedi: %v", id, err)
	}
}

func (p *Processor) image(ctx context.Context, id int64, path string) {
	f, err := os.Open(path)
	if err != nil {
		p.logf("medya işleme: %d açılamadı: %v", id, err)
		return
	}
	res, err := ProcessImage(f)
	f.Close()
	var m Meta
	if res.Width > 0 && res.Height > 0 {
		m.Width, m.Height = iptr(res.Width), iptr(res.Height)
	}
	if res.Exif.TakenAt != nil {
		m.TakenAt = i64(res.Exif.TakenAt.Unix())
	}
	if res.Exif.HasGPS {
		m.Lat, m.Lon = fptr(res.Exif.Lat), fptr(res.Exif.Lon)
	}
	if m != (Meta{}) {
		if err := p.St.SetMeta(ctx, id, m); err != nil {
			p.logf("medya işleme: %d bilgi yazılamadı: %v", id, err)
		}
	}
	if err != nil {
		p.logf("medya işleme: %d küçük resim üretilemedi: %v", id, err)
		return
	}
	if len(res.Thumb) > 0 {
		if err := p.St.SaveThumb(ctx, id, res.Thumb); err != nil {
			p.logf("medya işleme: %d küçük resim kaydedilemedi: %v", id, err)
		}
	}
}

func (p *Processor) av(ctx context.Context, id int64, path string, video bool) {
	var pr Probe
	if p.FFprobe != "" {
		var err error
		if pr, err = RunProbe(ctx, p.FFprobe, path); err != nil {
			p.logf("medya işleme: %d ffprobe: %v", id, err)
		} else {
			var m Meta
			if pr.Duration > 0 {
				m.Duration = fptr(pr.Duration)
			}
			if video && pr.HasVideo {
				m.Width, m.Height = iptr(pr.Width), iptr(pr.Height)
			}
			if m != (Meta{}) {
				if err := p.St.SetMeta(ctx, id, m); err != nil {
					p.logf("medya işleme: %d bilgi yazılamadı: %v", id, err)
				}
			}
		}
	}
	if p.FFmpeg == "" {
		return
	}
	var jpg []byte
	var err error
	switch {
	case pr.HasVideo:
		at := pr.Duration * 0.1
		jpg, err = Poster(ctx, p.FFmpeg, path, at)
		if (err != nil || len(jpg) == 0) && at > 0 && ctx.Err() == nil {
			jpg, err = Poster(ctx, p.FFmpeg, path, 0)
		}
	case pr.HasCover:
		jpg, err = Poster(ctx, p.FFmpeg, path, -1)
	case p.FFprobe == "" && video:
		jpg, err = Poster(ctx, p.FFmpeg, path, 0) // süre bilinmiyor: ilk kare
	default:
		return
	}
	if err != nil {
		p.logf("medya işleme: %d kapak üretilemedi: %v", id, err)
		return
	}
	if err := p.St.SaveThumb(ctx, id, jpg); err != nil {
		p.logf("medya işleme: %d kapak kaydedilemedi: %v", id, err)
	}
}
