package process

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // GIF çözücü (ilk kare)
	"image/jpeg"
	_ "image/png" // PNG çözücü
	"io"
)

// Sınırlar.
const (
	ThumbMax       = 480      // küçük resmin uzun kenarı en fazla
	JPEGQuality    = 80       //
	MaxPixels      = 50 << 20 // ~50 MP üstü çözülmez (sıkıştırma bombası koruması)
	maxDecodeBytes = 256 << 20
)

// ErrTooLarge görüntü çözülmeyecek kadar büyük.
var ErrTooLarge = errors.New("görüntü çok büyük")

// CheckConfig DecodeConfig sonucunu bomba koruması için denetler.
func CheckConfig(cfg image.Config) error {
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return errors.New("geçersiz görüntü boyutu")
	}
	px := int64(cfg.Width) * int64(cfg.Height)
	if px > MaxPixels {
		return ErrTooLarge
	}
	bpp := int64(4)
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model:
		bpp = 8
	case color.Gray16Model:
		bpp = 2
	}
	if px*bpp > maxDecodeBytes {
		return ErrTooLarge
	}
	return nil
}

// ImageResult görüntü işleme sonucu (boyutlar yönlendirme uygulanmış haliyle).
type ImageResult struct {
	Width, Height int
	Thumb         []byte // JPEG; çözülemediyse nil
	Exif          Exif
}

// ProcessImage r'deki JPEG/PNG/GIF'i okur: EXIF (JPEG), boyutlar, yönlendirmesi
// düzeltilmiş ≤480 px JPEG küçük resim. r baştan iki kez okunur (ReadSeeker).
func ProcessImage(r io.ReadSeeker) (ImageResult, error) {
	var res ImageResult
	if x, err := ReadJPEGExif(r); err == nil {
		res.Exif = x
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return res, err
	}
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return res, err
	}
	res.Width, res.Height = cfg.Width, cfg.Height
	if res.Exif.Orientation >= 5 {
		res.Width, res.Height = cfg.Height, cfg.Width
	}
	if err := CheckConfig(cfg); err != nil {
		return res, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return res, err
	}
	img, _, err := image.Decode(r)
	if err != nil {
		return res, err
	}
	t := Orient(Downscale(img, ThumbMax), res.Exif.Orientation)
	res.Thumb, err = EncodeJPEG(t)
	return res, err
}

// EncodeJPEG kalite 80 ile kodlar.
func EncodeJPEG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: JPEGQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// fit uzun kenarı max olacak şekilde hedef boyut (büyütmez).
func fit(w, h, max int) (int, int) {
	if w <= max && h <= max {
		return w, h
	}
	if w >= h {
		nh := int((int64(h)*int64(max) + int64(w)/2) / int64(w))
		return max, clampMin1(nh)
	}
	nw := int((int64(w)*int64(max) + int64(h)/2) / int64(h))
	return clampMin1(nw), max
}

func clampMin1(v int) int {
	if v < 1 {
		return 1
	}
	return v
}

// rowReader kaynak satırını önceden çarpılmış (premultiplied) 16 bit RGBA
// değerleri olarak dst'ye (4*w uint32) yazar. Sık türler için hızlı yollar.
func rowReader(img image.Image) func(y int, dst []uint32) {
	b := img.Bounds()
	w := b.Dx()
	switch m := img.(type) {
	case *image.YCbCr:
		return func(y int, dst []uint32) {
			sy := b.Min.Y + y
			for x := 0; x < w; x++ {
				sx := b.Min.X + x
				yi, ci := m.YOffset(sx, sy), m.COffset(sx, sy)
				r, g, bl := color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = uint32(r)*0x101, uint32(g)*0x101, uint32(bl)*0x101, 0xffff
			}
		}
	case *image.RGBA:
		return func(y int, dst []uint32) {
			p := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := 0; x < w; x++ {
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = uint32(p[4*x])*0x101, uint32(p[4*x+1])*0x101, uint32(p[4*x+2])*0x101, uint32(p[4*x+3])*0x101
			}
		}
	case *image.NRGBA:
		return func(y int, dst []uint32) {
			p := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := 0; x < w; x++ {
				a := uint32(p[4*x+3]) * 0x101
				dst[4*x] = uint32(p[4*x]) * 0x101 * a / 0xffff
				dst[4*x+1] = uint32(p[4*x+1]) * 0x101 * a / 0xffff
				dst[4*x+2] = uint32(p[4*x+2]) * 0x101 * a / 0xffff
				dst[4*x+3] = a
			}
		}
	case *image.Gray:
		return func(y int, dst []uint32) {
			p := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := 0; x < w; x++ {
				v := uint32(p[x]) * 0x101
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = v, v, v, 0xffff
			}
		}
	case *image.Paletted:
		pal := make([][4]uint32, len(m.Palette))
		for i, c := range m.Palette {
			r, g, bl, a := c.RGBA()
			pal[i] = [4]uint32{r, g, bl, a}
		}
		return func(y int, dst []uint32) {
			p := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := 0; x < w; x++ {
				var c [4]uint32
				if int(p[x]) < len(pal) {
					c = pal[p[x]]
				}
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = c[0], c[1], c[2], c[3]
			}
		}
	}
	return func(y int, dst []uint32) {
		for x := 0; x < w; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = r, g, bl, a
		}
	}
}

// Downscale uzun kenarı en fazla max olacak şekilde alan ortalamasıyla (kutu
// süzgeci) küçültür; saydam pikseller beyaz zemine oturtulur. Büyütmez.
func Downscale(img image.Image, max int) *image.RGBA {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := fit(sw, sh, max)
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if sw == 0 || sh == 0 {
		return out
	}
	read := rowReader(img)
	row := make([]uint32, 4*sw)
	acc := make([]uint64, 4*dw)
	cnt := make([]uint64, dw)
	// her kaynak sütunun hedef sütunu
	colMap := make([]int, sw)
	for x := range colMap {
		colMap[x] = x * dw / sw
	}
	flush := func(dy int) {
		for dx := 0; dx < dw; dx++ {
			n := cnt[dx]
			if n == 0 {
				n = 1
			}
			r, g, bl, a := acc[4*dx]/n, acc[4*dx+1]/n, acc[4*dx+2]/n, acc[4*dx+3]/n
			// beyaz zemin: c + (1-a)*beyaz
			inv := 0xffff - a
			r, g, bl = r+inv, g+inv, bl+inv
			o := out.PixOffset(dx, dy)
			out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = uint8(min(r, 0xffff)>>8), uint8(min(g, 0xffff)>>8), uint8(min(bl, 0xffff)>>8), 0xff
			acc[4*dx], acc[4*dx+1], acc[4*dx+2], acc[4*dx+3], cnt[dx] = 0, 0, 0, 0, 0
		}
	}
	cur := 0
	for y := 0; y < sh; y++ {
		dy := y * dh / sh
		if dy != cur {
			flush(cur)
			cur = dy
		}
		read(y, row)
		for x := 0; x < sw; x++ {
			dx := colMap[x]
			acc[4*dx] += uint64(row[4*x])
			acc[4*dx+1] += uint64(row[4*x+1])
			acc[4*dx+2] += uint64(row[4*x+2])
			acc[4*dx+3] += uint64(row[4*x+3])
			cnt[dx]++
		}
	}
	flush(cur)
	return out
}

// Orient EXIF yönlendirmesini (1–8) uygular.
func Orient(src *image.RGBA, o int) *image.RGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2: // yatay ayna
				nx, ny = w-1-x, y
			case 3: // 180°
				nx, ny = w-1-x, h-1-y
			case 4: // dikey ayna
				nx, ny = x, h-1-y
			case 5: // transpoz
				nx, ny = y, x
			case 6: // saat yönünde 90°
				nx, ny = h-1-y, x
			case 7: // transvers
				nx, ny = h-1-y, w-1-x
			case 8: // saat yönünün tersine 90°
				nx, ny = y, w-1-x
			}
			si, di := src.PixOffset(x, y), dst.PixOffset(nx, ny)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}
