package server

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/OsmanxCan/kokpit/internal/store"
)

// Kullanıcının kendi duvar kağıdı (1.1). Resim yeniden kodlanır (meta veri, EXIF konumu
// ve gömülü içerik atılır), en uzun kenarı 2560 piksele küçültülür ve sadece sahibine sunulur.
const (
	wallpaperMaxBytes  = 12 << 20
	wallpaperMaxSide   = 12000
	wallpaperMaxPixels = 50_000_000
	wallpaperSize      = 2560
	wallpaperID        = "ozel"
)

var userIDRe = regexp.MustCompile(`^u_[0-9a-f]{20}$`)

func (s *Server) wallpaperDir() string { return filepath.Join(s.cfg.DataDir, "duvar-kagitlari") }

func (s *Server) wallpaperPath(id string) (string, bool) {
	if s.cfg == nil || !userIDRe.MatchString(id) {
		return "", false
	}
	return filepath.Join(s.wallpaperDir(), id+".jpg"), true
}

func processWallpaper(b []byte) ([]byte, error) {
	if len(b) == 0 || len(b) > wallpaperMaxBytes {
		return nil, errors.New("Resim en fazla 12 MB olabilir")
	}
	var cfgFn func(io.Reader) (image.Config, error)
	var dec func(io.Reader) (image.Image, error)
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		cfgFn, dec = png.DecodeConfig, png.Decode
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		cfgFn, dec = jpeg.DecodeConfig, jpeg.Decode
	default:
		return nil, errAvatarFormat
	}
	cfg, err := cfgFn(bytes.NewReader(b))
	if err != nil {
		return nil, errAvatarFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > wallpaperMaxSide || cfg.Height > wallpaperMaxSide ||
		cfg.Width*cfg.Height > wallpaperMaxPixels {
		return nil, errors.New("Resim çok büyük (en fazla 12000×12000 piksel ve 50 megapiksel)")
	}
	img, err := dec(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("Resim okunamadı: " + err.Error())
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resizeBox(img, wallpaperSize), &jpeg.Options{Quality: 86}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) handleMeWallpaperUpload(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	u, _ := s.st.User(si.Username)
	path, ok := s.wallpaperPath(u.ID)
	if !ok {
		writeErr(w, 400, "Duvar kağıdı kaydedilemiyor")
		return
	}
	limit := int64(wallpaperMaxBytes + 64<<10)
	if r.ContentLength > limit {
		writeErr(w, http.StatusRequestEntityTooLarge, "Resim en fazla 12 MB olabilir")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, 400, "Geçersiz yükleme")
		return
	}
	var data []byte
	for {
		part, err := mr.NextPart()
		if err != nil {
			writeErr(w, 400, "Yüklemede 'file' alanı yok veya dosya 12 MB'dan büyük")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		if data, err = io.ReadAll(io.LimitReader(part, wallpaperMaxBytes+1)); err != nil {
			writeErr(w, 400, "Yükleme yarıda kaldı")
			return
		}
		break
	}
	out, err := processWallpaper(data)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := os.MkdirAll(s.wallpaperDir(), 0o700); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		writeErr(w, 500, err.Error())
		return
	}
	nu, err := s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error {
		d := store.Desktop{}
		if u.Desktop != nil {
			d = *u.Desktop
		}
		d.Wallpaper, d.Custom = wallpaperID, time.Now().UnixMilli()
		u.Desktop = &d
		return nil
	})
	if err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, nu.Desktop)
}

func (s *Server) handleMeWallpaperDelete(w http.ResponseWriter, r *http.Request) {
	si := sess(r)
	u, _ := s.st.User(si.Username)
	if p, ok := s.wallpaperPath(u.ID); ok {
		os.Remove(p)
	}
	nu, err := s.st.ModifyUser(si.Username, func(u *store.User, _ []store.User) error {
		if u.Desktop != nil {
			d := *u.Desktop
			if d.Wallpaper == wallpaperID {
				d.Wallpaper = ""
			}
			d.Custom = 0
			u.Desktop = &d
		}
		return nil
	})
	if err != nil {
		userErr(w, err)
		return
	}
	writeJSON(w, nu.Desktop)
}

func (s *Server) handleMeWallpaper(w http.ResponseWriter, r *http.Request) {
	u, _ := s.st.User(sess(r).Username)
	p, ok := s.wallpaperPath(u.ID)
	if !ok || u.Desktop == nil || u.Desktop.Custom == 0 {
		writeErr(w, 404, "Duvar kağıdı yok")
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		writeErr(w, 404, "Duvar kağıdı yok")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=604800") // adres ?v=<zaman> ile değişir
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Write(b)
}
