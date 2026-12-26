package process

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// ---- EXIF oluşturucu ----

type tag struct {
	id, typ uint16
	count   uint32
	data    []byte // ham değer baytları (bayt sırasına göre yazılmış)
}

type tb struct{ bo binary.ByteOrder }

func (b tb) short(v uint16) []byte { x := make([]byte, 2); b.bo.PutUint16(x, v); return x }
func (b tb) long(v uint32) []byte  { x := make([]byte, 4); b.bo.PutUint32(x, v); return x }
func (b tb) rats(v ...uint32) []byte {
	var out []byte
	for _, x := range v {
		out = append(out, b.long(x)...)
	}
	return out
}

// build IFD0 (+ isteğe bağlı Exif ve GPS IFD'leri) olan bir TIFF üretir.
func (b tb) build(ifd0 []tag, exif []tag, gps []tag) []byte {
	var buf []byte
	if b.bo == binary.LittleEndian {
		buf = append(buf, 'I', 'I')
	} else {
		buf = append(buf, 'M', 'M')
	}
	buf = append(buf, b.short(42)...)
	buf = append(buf, b.long(8)...)
	// yerleşim: IFD0, ExifIFD, GPSIFD, sonra veri alanı
	size := func(n int) int { return 2 + n*12 + 4 }
	n0 := len(ifd0)
	if exif != nil {
		n0++
	}
	if gps != nil {
		n0++
	}
	off0 := 8
	offE := off0 + size(n0)
	offG := offE
	if exif != nil {
		offG += size(len(exif))
	}
	dataOff := offG
	if gps != nil {
		dataOff += size(len(gps))
	}
	var data []byte
	writeIFD := func(tags []tag) []byte {
		out := b.short(uint16(len(tags)))
		for _, t := range tags {
			out = append(out, b.short(t.id)...)
			out = append(out, b.short(t.typ)...)
			out = append(out, b.long(t.count)...)
			if len(t.data) <= 4 {
				v := make([]byte, 4)
				copy(v, t.data)
				out = append(out, v...)
			} else {
				out = append(out, b.long(uint32(dataOff+len(data)))...)
				data = append(data, t.data...)
			}
		}
		return append(out, b.long(0)...)
	}
	all := append([]tag{}, ifd0...)
	if exif != nil {
		all = append(all, tag{0x8769, 4, 1, b.long(uint32(offE))})
	}
	if gps != nil {
		all = append(all, tag{0x8825, 4, 1, b.long(uint32(offG))})
	}
	buf = append(buf, writeIFD(all)...)
	if exif != nil {
		buf = append(buf, writeIFD(exif)...)
	}
	if gps != nil {
		buf = append(buf, writeIFD(gps)...)
	}
	return append(buf, data...)
}

func ascii(s string) tag { return tag{data: append([]byte(s), 0), typ: 2, count: uint32(len(s) + 1)} }

func withID(t tag, id uint16) tag { t.id = id; return t }

func sampleTIFF(bo binary.ByteOrder, orient uint16) []byte {
	b := tb{bo}
	return b.build(
		[]tag{{0x0112, 3, 1, b.short(orient)}, withID(ascii("2020:01:01 00:00:00"), 0x0132)},
		[]tag{withID(ascii("2024:07:15 13:45:30"), 0x9003), withID(ascii("+03:00"), 0x9011)},
		[]tag{
			withID(ascii("N"), 1), {2, 5, 3, b.rats(41, 1, 0, 1, 1800, 100)},
			withID(ascii("W"), 3), {4, 5, 3, b.rats(28, 1, 58, 1, 0, 1)},
		},
	)
}

// wrapJPEG TIFF'i APP1 bölümüne koyup gerçek bir JPEG'in başına ekler.
func wrapJPEG(t *testing.T, tiffData []byte, img image.Image) []byte {
	var j bytes.Buffer
	if img == nil {
		img = image.NewGray(image.Rect(0, 0, 8, 8))
	}
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	src := j.Bytes()
	payload := append([]byte("Exif\x00\x00"), tiffData...)
	seg := []byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	out := append([]byte{0xFF, 0xD8}, seg...)
	out = append(out, payload...)
	return append(out, src[2:]...)
}

func TestExifBothByteOrders(t *testing.T) {
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for o := uint16(1); o <= 8; o++ {
			x, err := ReadJPEGExif(bytes.NewReader(wrapJPEG(t, sampleTIFF(bo, o), nil)))
			if err != nil {
				t.Fatalf("%v o=%d: %v", bo, o, err)
			}
			if x.Orientation != int(o) {
				t.Fatalf("%v orientation %d != %d", bo, x.Orientation, o)
			}
			want := time.Date(2024, 7, 15, 13, 45, 30, 0, time.FixedZone("", 3*3600))
			if x.TakenAt == nil || !x.TakenAt.Equal(want) {
				t.Fatalf("%v taken %v", bo, x.TakenAt)
			}
			if !x.HasGPS || math.Abs(x.Lat-41.005) > 1e-9 || math.Abs(x.Lon-(-28.9666666667)) > 1e-6 {
				t.Fatalf("%v gps %+v", bo, x)
			}
		}
	}
}

func TestExifFallbacks(t *testing.T) {
	b := tb{binary.BigEndian}
	// sadece DateTime, GPS ref eksik → konum yok, saat yerel
	d := b.build([]tag{withID(ascii("2021:02:03 04:05:06"), 0x0132)}, nil,
		[]tag{{2, 5, 3, b.rats(41, 1, 0, 1, 0, 1)}, {4, 5, 3, b.rats(28, 1, 0, 1, 0, 1)}})
	x, err := ParseTIFF(d)
	if err != nil || x.HasGPS || x.TakenAt == nil || !x.TakenAt.Equal(time.Date(2021, 2, 3, 4, 5, 6, 0, time.Local)) || x.Orientation != 0 {
		t.Fatalf("%+v %v", x, err)
	}
	// geçersiz tarih, sıfır payda, aralık dışı yönlendirme
	d = b.build([]tag{{0x0112, 3, 1, b.short(9)}, withID(ascii("0000:00:00 00:00:00"), 0x0132)}, nil,
		[]tag{withID(ascii("S"), 1), {2, 5, 3, b.rats(41, 0, 0, 1, 0, 1)}, withID(ascii("E"), 3), {4, 5, 3, b.rats(28, 1, 0, 1, 0, 1)}})
	x, err = ParseTIFF(d)
	if err != nil || x.HasGPS || x.TakenAt != nil || x.Orientation != 0 {
		t.Fatalf("%+v %v", x, err)
	}
	// güney/doğu işaretleri
	d = b.build(nil, nil, []tag{withID(ascii("S"), 1), {2, 5, 3, b.rats(33, 1, 30, 1, 0, 1)}, withID(ascii("E"), 3), {4, 5, 3, b.rats(151, 1, 0, 1, 0, 1)}})
	if x, _ = ParseTIFF(d); !x.HasGPS || x.Lat != -33.5 || x.Lon != 151 {
		t.Fatalf("%+v", x)
	}
}

func TestExifMalformed(t *testing.T) {
	good := wrapJPEG(t, sampleTIFF(binary.LittleEndian, 6), nil)
	tiffGood := sampleTIFF(binary.BigEndian, 3)
	// her uzunlukta kesik girdi
	for i := 0; i < len(good); i++ {
		ReadJPEGExif(bytes.NewReader(good[:i]))
	}
	for i := 0; i < len(tiffGood); i++ {
		ParseTIFF(tiffGood[:i])
	}
	// rastgele bozulmalar
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		b := append([]byte{}, tiffGood...)
		for k := 0; k < 1+r.Intn(8); k++ {
			b[r.Intn(len(b))] = byte(r.Intn(256))
		}
		ParseTIFF(b)
		j := append([]byte{}, good...)
		j[r.Intn(len(j))] = byte(r.Intn(256))
		ReadJPEGExif(bytes.NewReader(j))
	}
	// tamamen çöp
	for i := 0; i < 2000; i++ {
		b := make([]byte, r.Intn(300))
		r.Read(b)
		ParseTIFF(b)
		ReadJPEGExif(bytes.NewReader(append([]byte{0xFF, 0xD8}, b...)))
	}
	// kendine işaret eden IFD ve dev sayaç
	b := tb{binary.LittleEndian}
	loop := []byte{'I', 'I', 42, 0, 8, 0, 0, 0}
	loop = append(loop, b.short(1)...)
	loop = append(loop, b.short(0x8769)...)
	loop = append(loop, b.short(4)...)
	loop = append(loop, b.long(1)...)
	loop = append(loop, b.long(8)...)
	loop = append(loop, b.long(0)...)
	if _, err := ParseTIFF(loop); err != nil {
		t.Fatal(err)
	}
	huge := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0xFF, 0xFF}
	ParseTIFF(huge)
	big := tb{binary.BigEndian}.build([]tag{{0x0132, 2, 0xFFFFFFFF, []byte{1, 2, 3, 4}}}, nil, nil)
	ParseTIFF(big)
	if _, err := ReadJPEGExif(bytes.NewReader([]byte("not a jpeg"))); err == nil {
		t.Fatal("expected error")
	}
	// EXIF'siz JPEG
	var j bytes.Buffer
	jpeg.Encode(&j, image.NewGray(image.Rect(0, 0, 4, 4)), nil)
	if _, err := ReadJPEGExif(bytes.NewReader(j.Bytes())); err == nil {
		t.Fatal("expected no exif")
	}
}

func TestFit(t *testing.T) {
	cases := [][4]int{{4000, 3000, 480, 360}, {3000, 4000, 360, 480}, {100, 50, 100, 50}, {10000, 1, 480, 1}, {480, 480, 480, 480}}
	for _, c := range cases {
		if w, h := fit(c[0], c[1], 480); w != c[2] || h != c[3] {
			t.Errorf("fit(%d,%d) = %d,%d", c[0], c[1], w, h)
		}
	}
}

func TestDownscaleAverages(t *testing.T) {
	// 960x480 yarı kırmızı yarı mavi → 480x240; renkler korunur
	src := image.NewRGBA(image.Rect(0, 0, 960, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 960; x++ {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 480 {
				c = color.RGBA{0, 0, 255, 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	d := Downscale(src, 480)
	if d.Bounds().Dx() != 480 || d.Bounds().Dy() != 240 {
		t.Fatal(d.Bounds())
	}
	if c := d.RGBAAt(10, 10); c.R < 250 || c.B > 5 {
		t.Fatalf("left %v", c)
	}
	if c := d.RGBAAt(470, 10); c.B < 250 || c.R > 5 {
		t.Fatalf("right %v", c)
	}
	// ince çizgiler ortalanır (2x2 dama tahtası → gri)
	ck := image.NewGray(image.Rect(0, 0, 960, 960))
	for y := 0; y < 960; y++ {
		for x := 0; x < 960; x++ {
			if (x+y)%2 == 0 {
				ck.SetGray(x, y, color.Gray{255})
			}
		}
	}
	if c := Downscale(ck, 480).RGBAAt(100, 100); c.R < 120 || c.R > 135 {
		t.Fatalf("checker %v", c)
	}
	// saydam → beyaz zemin
	tr := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	if c := Downscale(tr, 480).RGBAAt(5, 5); c.R != 255 || c.G != 255 || c.B != 255 {
		t.Fatalf("transparent %v", c)
	}
	// YCbCr ve genel yol aynı sonucu verir
	yc := image.NewYCbCr(image.Rect(0, 0, 1000, 600), image.YCbCrSubsampleRatio420)
	for i := range yc.Y {
		yc.Y[i] = uint8(i % 251)
	}
	for i := range yc.Cb {
		yc.Cb[i], yc.Cr[i] = uint8(i%200), uint8(i%180)
	}
	a := Downscale(yc, 480)
	b := Downscale(struct{ image.Image }{yc}, 480)
	for i := range a.Pix {
		if d := int(a.Pix[i]) - int(b.Pix[i]); d > 1 || d < -1 {
			t.Fatalf("fast path differs at %d: %d vs %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

func TestOrient(t *testing.T) {
	// 3x2 görüntü; sol üst kırmızı
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	src.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	red := func(img *image.RGBA) (int, int) {
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				if img.RGBAAt(x, y).R == 255 {
					return x, y
				}
			}
		}
		return -1, -1
	}
	want := map[int][4]int{ // w, h, x, y
		1: {3, 2, 0, 0}, 2: {3, 2, 2, 0}, 3: {3, 2, 2, 1}, 4: {3, 2, 0, 1},
		5: {2, 3, 0, 0}, 6: {2, 3, 1, 0}, 7: {2, 3, 1, 2}, 8: {2, 3, 0, 2},
	}
	for o, w := range want {
		d := Orient(src, o)
		x, y := red(d)
		if d.Bounds().Dx() != w[0] || d.Bounds().Dy() != w[1] || x != w[2] || y != w[3] {
			t.Errorf("orientation %d: %v red at %d,%d (want %v)", o, d.Bounds(), x, y, w)
		}
	}
}

func TestBombGuard(t *testing.T) {
	if err := CheckConfig(image.Config{Width: 10000, Height: 6000, ColorModel: color.RGBAModel}); err != ErrTooLarge {
		t.Fatal("60 MP accepted")
	}
	if err := CheckConfig(image.Config{Width: 6000, Height: 6000, ColorModel: color.NRGBA64Model}); err != ErrTooLarge {
		t.Fatal("36 MP 16-bit accepted")
	}
	if err := CheckConfig(image.Config{Width: 6000, Height: 5000, ColorModel: color.YCbCrModel}); err != nil {
		t.Fatal(err)
	}
	if err := CheckConfig(image.Config{}); err == nil {
		t.Fatal("zero size accepted")
	}
	// gerçek bir PNG başlığı 100000x100000 diyor: çözülmeden reddedilir
	var buf bytes.Buffer
	png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1)))
	b := buf.Bytes()
	binary.BigEndian.PutUint32(b[16:], 100000)
	binary.BigEndian.PutUint32(b[20:], 100000)
	// IHDR CRC'sini düzelt
	crc := crc32.ChecksumIEEE(b[12:29])
	binary.BigEndian.PutUint32(b[29:], crc)
	res, err := ProcessImage(bytes.NewReader(b))
	if err != ErrTooLarge || res.Width != 100000 || res.Thumb != nil {
		t.Fatalf("bomb: %v %+v", err, res.Width)
	}
}

func TestProcessImageFormats(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 1200; x++ {
			src.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 100, 255})
		}
	}
	// JPEG + EXIF yönlendirme 6 → dikey 800x1200, küçük resim 320x480
	data := wrapJPEG(t, sampleTIFF(binary.LittleEndian, 6), src)
	res, err := ProcessImage(bytes.NewReader(data))
	if err != nil || res.Width != 800 || res.Height != 1200 || res.Exif.TakenAt == nil {
		t.Fatalf("jpeg: %v %+v", err, res)
	}
	cfg, _ := jpeg.DecodeConfig(bytes.NewReader(res.Thumb))
	if cfg.Width != 320 || cfg.Height != 480 {
		t.Fatalf("thumb %dx%d", cfg.Width, cfg.Height)
	}
	var pb, gb bytes.Buffer
	png.Encode(&pb, src)
	pal := image.NewPaletted(image.Rect(0, 0, 300, 200), color.Palette{color.White, color.Black})
	gif.Encode(&gb, pal, nil)
	for name, d := range map[string][]byte{"png": pb.Bytes(), "gif": gb.Bytes()} {
		res, err := ProcessImage(bytes.NewReader(d))
		if err != nil || res.Thumb == nil || res.Width == 0 {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := ProcessImage(bytes.NewReader([]byte("garbage"))); err == nil {
		t.Fatal("garbage decoded")
	}
}

func TestParseProbe(t *testing.T) {
	j := `{"streams":[{"codec_type":"audio","duration":"5.0"},{"codec_type":"video","width":1920,"height":1080,"side_data_list":[{"rotation":-90}]}],"format":{"duration":"12.5"}}`
	p, err := ParseProbe([]byte(j))
	if err != nil || p.Duration != 12.5 || p.Width != 1080 || p.Height != 1920 || !p.HasVideo || p.HasCover {
		t.Fatalf("%+v %v", p, err)
	}
	j = `{"streams":[{"codec_type":"audio"},{"codec_type":"video","width":500,"height":500,"disposition":{"attached_pic":1}}],"format":{"duration":"N/A"}}`
	if p, _ = ParseProbe([]byte(j)); p.HasVideo || !p.HasCover || p.Duration != 0 || p.Width != 0 {
		t.Fatalf("%+v", p)
	}
	j = `{"streams":[{"codec_type":"video","width":640,"height":480,"duration":"3.2","tags":{"rotate":"180"}}],"format":{}}`
	if p, _ = ParseProbe([]byte(j)); p.Duration != 3.2 || p.Width != 640 {
		t.Fatalf("%+v", p)
	}
	for _, bad := range []string{"", "{", `{"format":{"duration":"-5"}}`, `{"format":{"duration":"1e309"}}`, `{"streams":[{"codec_type":"video","width":-1,"height":5}]}`} {
		p, _ := ParseProbe([]byte(bad))
		if p.Duration != 0 || p.HasVideo {
			t.Fatalf("%q → %+v", bad, p)
		}
	}
}

// ---- uçtan uca (gerçek ffmpeg varsa) ----

type memStore struct {
	mu        sync.Mutex
	paths     map[int64][2]string
	thumbs    map[int64][]byte
	meta      map[int64]Meta
	processed map[int64]bool
}

func newMem() *memStore {
	return &memStore{paths: map[int64][2]string{}, thumbs: map[int64][]byte{}, meta: map[int64]Meta{}, processed: map[int64]bool{}}
}

func (m *memStore) Blob(_ context.Context, id int64) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.paths[id]
	if !ok {
		return "", "", os.ErrNotExist
	}
	return p[0], p[1], nil
}
func (m *memStore) SaveThumb(_ context.Context, id int64, b []byte) error {
	m.mu.Lock()
	m.thumbs[id] = b
	m.mu.Unlock()
	return nil
}
func (m *memStore) SetMeta(_ context.Context, id int64, x Meta) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := m.meta[id]
	if x.TakenAt != nil {
		o.TakenAt = x.TakenAt
	}
	if x.Width != nil {
		o.Width, o.Height = x.Width, x.Height
	}
	if x.Duration != nil {
		o.Duration = x.Duration
	}
	if x.Lat != nil {
		o.Lat, o.Lon = x.Lat, x.Lon
	}
	m.meta[id] = o
	return nil
}
func (m *memStore) MarkProcessed(_ context.Context, id int64) error {
	m.mu.Lock()
	m.processed[id] = true
	m.mu.Unlock()
	return nil
}

func TestProcessorEndToEnd(t *testing.T) {
	dir := t.TempDir()
	st := newMem()
	p := New(st)
	p.Logf = t.Logf
	ctx := context.Background()

	// JPEG fotoğraf
	src := image.NewRGBA(image.Rect(0, 0, 640, 480))
	jp := filepath.Join(dir, "photo")
	os.WriteFile(jp, wrapJPEG(t, sampleTIFF(binary.BigEndian, 8), src), 0600)
	st.paths[1] = [2]string{jp, "image/jpeg"}
	// bozuk "JPEG"
	bad := filepath.Join(dir, "bad")
	os.WriteFile(bad, []byte("\xff\xd8garbage"), 0600)
	st.paths[2] = [2]string{bad, "image/jpeg"}
	// diğer tür
	st.paths[3] = [2]string{bad, "application/pdf"}

	p.Process(ctx, 1)
	p.Process(ctx, 2)
	p.Process(ctx, 3)
	p.Process(ctx, 99) // yok: sessizce geçer
	m := st.meta[1]
	if m.Width == nil || *m.Width != 480 || *m.Height != 640 || m.TakenAt == nil || m.Lat == nil || len(st.thumbs[1]) == 0 {
		t.Fatalf("photo meta %+v", m)
	}
	if !st.processed[1] || !st.processed[2] || !st.processed[3] || st.processed[99] || st.thumbs[2] != nil {
		t.Fatalf("processed %v", st.processed)
	}

	if p.FFmpeg == "" || p.FFprobe == "" {
		t.Skip("ffmpeg/ffprobe yok: video adımı atlandı")
	}
	vid := filepath.Join(dir, "vid")
	aud := filepath.Join(dir, "aud")
	for _, c := range [][]string{
		{"-f", "lavfi", "-i", "testsrc=duration=2:size=320x240:rate=10", "-pix_fmt", "yuv420p", "-f", "mp4", vid},
		{"-f", "lavfi", "-i", "sine=duration=1", "-f", "mp3", aud},
	} {
		if out, err := exec.Command(p.FFmpeg, append([]string{"-nostdin", "-v", "error", "-y"}, c...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v %s", err, out)
		}
	}
	st.paths[10] = [2]string{vid, "video/mp4"}
	st.paths[11] = [2]string{aud, "audio/mpeg"}
	// m3u8 çalma listesi video gibi gösterilse de açılmaz (SSRF/yerel dosya koruması)
	pl := filepath.Join(dir, "pl")
	os.WriteFile(pl, []byte("#EXTM3U\n#EXTINF:1,\nhttp://127.0.0.1:1/x.ts\n"), 0600)
	st.paths[12] = [2]string{pl, "video/mp4"}
	p.Process(ctx, 10)
	p.Process(ctx, 11)
	p.Process(ctx, 12)
	v := st.meta[10]
	if v.Duration == nil || math.Abs(*v.Duration-2) > 0.2 || v.Width == nil || *v.Width != 320 || *v.Height != 240 {
		t.Fatalf("video meta %+v", v)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(st.thumbs[10]))
	if err != nil || cfg.Width != 320 || cfg.Height != 240 {
		t.Fatalf("poster %v %+v", err, cfg)
	}
	a := st.meta[11]
	if a.Duration == nil || *a.Duration < 0.9 || a.Width != nil || st.thumbs[11] != nil {
		t.Fatalf("audio meta %+v thumb %d", a, len(st.thumbs[11]))
	}
	if st.thumbs[12] != nil || st.meta[12].Duration != nil || !st.processed[12] {
		t.Fatal("playlist was processed")
	}
	// ffmpeg yokken: sadece tür; kapak yok
	p2 := &Processor{St: st}
	delete(st.thumbs, 10)
	p2.Process(ctx, 10)
	if st.thumbs[10] != nil {
		t.Fatal("poster without ffmpeg")
	}
}

func FuzzExif(f *testing.F) {
	f.Add(sampleTIFF(binary.LittleEndian, 6))
	f.Add(sampleTIFF(binary.BigEndian, 3))
	f.Add(append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10}, []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00")...))
	f.Fuzz(func(t *testing.T, b []byte) {
		ParseTIFF(b)
		ReadJPEGExif(bytes.NewReader(b))
		ReadJPEGExif(bytes.NewReader(append([]byte{0xFF, 0xD8, 0xFF, 0xE1, byte((len(b) + 8) >> 8), byte(len(b) + 8), 'E', 'x', 'i', 'f', 0, 0}, b...)))
	})
}
