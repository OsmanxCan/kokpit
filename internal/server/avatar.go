package server

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
)

const (
	avatarMaxBytes  = 2 << 20 // yüklenen dosya en fazla 2 MB
	avatarMaxSide   = 8000    // kaynak resmin bir kenarı en fazla
	avatarMaxPixels = 12_000_000
	avatarSize      = 256 // kaydedilen resmin en uzun kenarı en fazla
)

var errAvatarFormat = errors.New("Sadece PNG veya JPEG resim yüklenebilir")

// processAvatar yüklenen resmi doğrular, küçültür ve meta verisiz PNG olarak yeniden kodlar.
// Sadece PNG ve JPEG çözülür (image.Decode kaydı kullanılmaz); boyut, çözmeden önce
// DecodeConfig ile kontrol edilir (sıkıştırma bombası koruması).
func processAvatar(b []byte) ([]byte, error) {
	if len(b) == 0 || len(b) > avatarMaxBytes {
		return nil, errors.New("Resim en fazla 2 MB olabilir")
	}
	var decodeCfg func([]byte) (image.Config, error)
	var decode func([]byte) (image.Image, error)
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		decodeCfg = func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		decodeCfg = func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
	default:
		return nil, errAvatarFormat
	}
	cfg, err := decodeCfg(b)
	if err != nil {
		return nil, errAvatarFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > avatarMaxSide || cfg.Height > avatarMaxSide ||
		cfg.Width*cfg.Height > avatarMaxPixels {
		return nil, errors.New("Resim çok büyük (en fazla 8000×8000 piksel ve 12 megapiksel)")
	}
	img, err := decode(b)
	if err != nil {
		return nil, errors.New("Resim okunamadı: " + err.Error())
	}
	out := resizeBox(img, avatarSize)
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// resizeBox resmi en uzun kenarı max olacak şekilde alan ortalamasıyla (box filtre) küçültür.
// Küçük resimler büyütülmez, sadece RGBA'ya kopyalanır.
func resizeBox(src image.Image, max int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := sw, sh
	if sw > max || sh > max {
		if sw >= sh {
			dw, dh = max, sh*max/sw
		} else {
			dw, dh = sw*max/sh, max
		}
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	at, fast := src.(image.RGBA64Image)
	for y := 0; y < dh; y++ {
		y0, y1 := sb.Min.Y+y*sh/dh, sb.Min.Y+(y+1)*sh/dh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < dw; x++ {
			x0, x1 := sb.Min.X+x*sw/dw, sb.Min.X+(x+1)*sw/dw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, b, a, n uint64
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					var cr, cg, cb, ca uint32
					if fast {
						c := at.RGBA64At(xx, yy)
						cr, cg, cb, ca = uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
					} else {
						cr, cg, cb, ca = src.At(xx, yy).RGBA()
					}
					r += uint64(cr)
					g += uint64(cg)
					b += uint64(cb)
					a += uint64(ca)
					n++
				}
			}
			i := dst.PixOffset(x, y)
			// değerler alfa ile çarpılmış (premultiplied) 16 bit; RGBA de çarpılmış 8 bit tutar
			dst.Pix[i+0] = uint8(r / n >> 8)
			dst.Pix[i+1] = uint8(g / n >> 8)
			dst.Pix[i+2] = uint8(b / n >> 8)
			dst.Pix[i+3] = uint8(a / n >> 8)
		}
	}
	return dst
}
