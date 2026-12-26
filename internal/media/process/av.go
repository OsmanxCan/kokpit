package process

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Zaman aşımları ve çıktı sınırları.
const (
	ProbeTimeout  = 15 * time.Second
	PosterTimeout = 30 * time.Second
	maxProbeOut   = 1 << 20
	maxPosterOut  = 8 << 20
)

// avFormats ffmpeg/ffprobe'un açmasına izin verilen demuxer'lar. Başka dosyalara
// veya adreslere başvurabilen biçimler (hls, concat, dash, tee, image2 desenleri
// ve metni görüntüye çeviren biçimler) bilerek listede yok.
const avFormats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,flv,asf,mpegts,mpeg,mpegvideo,ogg,mp3,aac,flac,wav,w64,aiff,amr,caf,ape,wv,h264,hevc,m4v"

// avInput girdiyi kısıtlayan ortak bayraklar: sadece yerel dosya protokolü ve
// izinli demuxer'lar. Yol mutlak bir blob yoludur; kullanıcı adı asla verilmez.
func avInput(path string) []string {
	return []string{"-protocol_whitelist", "file", "-format_whitelist", avFormats, "-i", "file:" + path}
}

// Probe ffprobe çıktısının kullanılan kısmı.
type Probe struct {
	Duration      float64 // saniye; 0 = bilinmiyor
	Width, Height int     // görüntü boyutu (döndürme uygulanmış); 0 = görüntü yok
	HasVideo      bool    // gerçek video akışı
	HasCover      bool    // ses dosyasında kapak resmi (attached_pic)
}

type probeJSON struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		CodecType   string            `json:"codec_type"`
		Width       int               `json:"width"`
		Height      int               `json:"height"`
		Duration    string            `json:"duration"`
		Tags        map[string]string `json:"tags"`
		Disposition map[string]int    `json:"disposition"`
		SideData    []struct {
			Rotation json.Number `json:"rotation"`
		} `json:"side_data_list"`
	} `json:"streams"`
}

func parseDur(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1e7 {
		return 0
	}
	return v
}

// ParseProbe `ffprobe -print_format json -show_format -show_streams` çıktısını yorumlar.
func ParseProbe(b []byte) (Probe, error) {
	var j probeJSON
	var p Probe
	if err := json.Unmarshal(b, &j); err != nil {
		return p, err
	}
	p.Duration = parseDur(j.Format.Duration)
	for _, s := range j.Streams {
		if s.CodecType != "video" {
			continue
		}
		if s.Disposition["attached_pic"] == 1 {
			p.HasCover = true
			continue
		}
		if p.HasVideo || s.Width <= 0 || s.Height <= 0 || s.Width > 100000 || s.Height > 100000 {
			continue
		}
		p.HasVideo = true
		p.Width, p.Height = s.Width, s.Height
		rot := 0.0
		if r, ok := s.Tags["rotate"]; ok {
			rot, _ = strconv.ParseFloat(r, 64)
		}
		for _, sd := range s.SideData {
			if v, err := sd.Rotation.Float64(); err == nil && v != 0 {
				rot = v
			}
		}
		if r := int(math.Abs(rot)) % 180; r == 90 {
			p.Width, p.Height = p.Height, p.Width
		}
		if p.Duration == 0 {
			p.Duration = parseDur(s.Duration)
		}
	}
	return p, nil
}

// capWriter en fazla max bayt tutar; aşılırsa hata verir (süreç durur).
type capWriter struct {
	buf bytes.Buffer
	max int
}

var errOutTooLarge = errors.New("çıktı çok büyük")

func (c *capWriter) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.max {
		return 0, errOutTooLarge
	}
	return c.buf.Write(p)
}

// run komutu kabuk olmadan, zaman aşımıyla çalıştırır; stdout'u sınırlı okur.
func run(ctx context.Context, timeout time.Duration, max int, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	out := &capWriter{max: max}
	errb := &capWriter{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = out, errb
	cmd.Stdin = nil // /dev/null
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.buf.String())
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("%s: %v %s", bin, err, msg)
	}
	return out.buf.Bytes(), nil
}

// RunProbe ffprobe ile süre ve boyutları okur.
func RunProbe(ctx context.Context, ffprobe, path string) (Probe, error) {
	args := append([]string{"-v", "error", "-print_format", "json", "-show_format", "-show_streams"}, avInput(path)...)
	out, err := run(ctx, ProbeTimeout, maxProbeOut, ffprobe, args...)
	if err != nil {
		return Probe{}, err
	}
	return ParseProbe(out)
}

// Poster ffmpeg ile at saniyesinden tek kare alır (≤480 px, JPEG). at < 0 ise
// arama yapılmaz (ses dosyalarının kapak resmi için).
func Poster(ctx context.Context, ffmpeg, path string, at float64) ([]byte, error) {
	args := []string{"-nostdin", "-hide_banner", "-v", "error", "-threads", "1"}
	if at > 0 {
		args = append(args, "-ss", strconv.FormatFloat(at, 'f', 3, 64))
	}
	args = append(args, avInput(path)...)
	args = append(args, "-map", "0:v:0", "-an", "-sn", "-dn", "-frames:v", "1",
		"-vf", fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", ThumbMax, ThumbMax),
		"-f", "image2pipe", "-c:v", "mjpeg", "-q:v", "4", "pipe:1")
	out, err := run(ctx, PosterTimeout, maxPosterOut, ffmpeg, args...)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("ffmpeg kare üretmedi")
	}
	cfg, err := decodeJPEGConfig(out)
	if err != nil {
		return nil, err
	}
	if cfg.Width > ThumbMax || cfg.Height > ThumbMax {
		// beklenmedik: Go tarafında küçült
		img, _, err := image.Decode(bytes.NewReader(out))
		if err != nil {
			return nil, err
		}
		return EncodeJPEG(Downscale(img, ThumbMax))
	}
	return out, nil
}

func decodeJPEGConfig(b []byte) (image.Config, error) {
	cfg, f, err := image.DecodeConfig(bytes.NewReader(b))
	if err == nil && f != "jpeg" {
		err = errors.New("poster JPEG değil")
	}
	return cfg, err
}
