package process

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"time"
)

// Exif JPEG dosyasından okunan, Galeri'nin kullandığı alanlar.
type Exif struct {
	Orientation int        // 1–8; 0 = yok
	TakenAt     *time.Time // DateTimeOriginal (yoksa DateTime)
	HasGPS      bool
	Lat, Lon    float64
}

// Sınırlar: bozuk veya kötü niyetli dosyalarda okuma ve döngü sınırlı kalır.
const (
	maxJPEGScan    = 4 << 20 // EXIF ararken en fazla okunacak bayt
	maxSegments    = 200
	maxIFDEntries  = 1000
	maxIFDsVisited = 8
)

var errNoExif = errors.New("exif yok")

// ReadJPEGExif JPEG akışında APP1 "Exif" bölümünü bulup ayrıştırır. SOS'a
// (görüntü verisine) gelince durur. Hata durumunda boş Exif ve hata döner;
// hiçbir girdide panik yapmaz.
func ReadJPEGExif(r io.Reader) (Exif, error) {
	br := bufio.NewReader(io.LimitReader(r, maxJPEGScan))
	var soi [2]byte
	if _, err := io.ReadFull(br, soi[:]); err != nil || soi[0] != 0xFF || soi[1] != 0xD8 {
		return Exif{}, errors.New("JPEG değil")
	}
	for i := 0; i < maxSegments; i++ {
		b, err := br.ReadByte()
		if err != nil {
			return Exif{}, errNoExif
		}
		if b != 0xFF {
			return Exif{}, errors.New("bozuk JPEG işaretçisi")
		}
		m, err := br.ReadByte()
		for err == nil && m == 0xFF { // dolgu baytları
			m, err = br.ReadByte()
		}
		if err != nil {
			return Exif{}, errNoExif
		}
		switch {
		case m == 0xD8 || m == 0x01 || (m >= 0xD0 && m <= 0xD7):
			continue // uzunluksuz işaretçiler
		case m == 0xDA || m == 0xD9:
			return Exif{}, errNoExif
		}
		var lb [2]byte
		if _, err := io.ReadFull(br, lb[:]); err != nil {
			return Exif{}, errNoExif
		}
		n := int(binary.BigEndian.Uint16(lb[:]))
		if n < 2 {
			return Exif{}, errors.New("bozuk JPEG bölüm uzunluğu")
		}
		n -= 2
		if m == 0xE1 && n >= 6 {
			buf := make([]byte, n) // en fazla 65533 bayt
			if _, err := io.ReadFull(br, buf); err != nil {
				return Exif{}, errNoExif
			}
			if string(buf[:6]) == "Exif\x00\x00" {
				return ParseTIFF(buf[6:])
			}
			continue // XMP vb.
		}
		if _, err := br.Discard(n); err != nil {
			return Exif{}, errNoExif
		}
	}
	return Exif{}, errNoExif
}

// tiff sınır denetimli TIFF okuyucu.
type tiff struct {
	b  []byte
	bo binary.ByteOrder
}

func (t *tiff) u16(off int) (uint16, bool) {
	if off < 0 || off+2 > len(t.b) {
		return 0, false
	}
	return t.bo.Uint16(t.b[off:]), true
}

func (t *tiff) u32(off int) (uint32, bool) {
	if off < 0 || off+4 > len(t.b) {
		return 0, false
	}
	return t.bo.Uint32(t.b[off:]), true
}

type entry struct {
	tag, typ uint16
	count    uint32
	data     []byte // değerin baytları (sınır denetimli)
}

var typeSize = map[uint16]int{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8}

// ifd off konumundaki dizini okur; geçersiz girdiler atlanır.
func (t *tiff) ifd(off int) []entry {
	n, ok := t.u16(off)
	if !ok || int(n) > maxIFDEntries {
		return nil
	}
	var out []entry
	for i := 0; i < int(n); i++ {
		p := off + 2 + i*12
		if p+12 > len(t.b) {
			break
		}
		e := entry{tag: t.bo.Uint16(t.b[p:]), typ: t.bo.Uint16(t.b[p+2:]), count: t.bo.Uint32(t.b[p+4:])}
		sz, ok := typeSize[e.typ]
		if !ok || e.count == 0 || uint64(e.count) > uint64(len(t.b)) {
			continue
		}
		total := uint64(e.count) * uint64(sz)
		if total > uint64(len(t.b)) {
			continue
		}
		if total <= 4 {
			e.data = t.b[p+8 : p+8+int(total)]
		} else {
			vo := uint64(t.bo.Uint32(t.b[p+8:]))
			if vo+total > uint64(len(t.b)) {
				continue
			}
			e.data = t.b[vo : vo+total]
		}
		out = append(out, e)
	}
	return out
}

func (t *tiff) uint(e entry) (uint32, bool) {
	switch e.typ {
	case 3, 8:
		return uint32(t.bo.Uint16(e.data)), true
	case 4, 9:
		return t.bo.Uint32(e.data), true
	case 1, 7:
		return uint32(e.data[0]), true
	}
	return 0, false
}

func asciiVal(e entry) string {
	if e.typ != 2 && e.typ != 7 && e.typ != 1 {
		return ""
	}
	s := string(e.data)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// rationals üç RATIONAL'ı (derece, dakika, saniye) okur.
func (t *tiff) dms(e entry) (float64, bool) {
	if (e.typ != 5 && e.typ != 10) || e.count < 3 {
		return 0, false
	}
	var v [3]float64
	for i := 0; i < 3; i++ {
		num, den := t.bo.Uint32(e.data[i*8:]), t.bo.Uint32(e.data[i*8+4:])
		if e.typ == 10 {
			if int32(num) < 0 || int32(den) < 0 {
				return 0, false
			}
		}
		if den == 0 {
			if num == 0 {
				continue
			}
			return 0, false
		}
		v[i] = float64(num) / float64(den)
	}
	return v[0] + v[1]/60 + v[2]/3600, true
}

// ParseTIFF EXIF'in TIFF yapısını (bayt sırası II/MM) ayrıştırır.
func ParseTIFF(b []byte) (Exif, error) {
	var x Exif
	if len(b) < 8 {
		return x, errors.New("kısa TIFF başlığı")
	}
	t := &tiff{b: b}
	switch string(b[:2]) {
	case "II":
		t.bo = binary.LittleEndian
	case "MM":
		t.bo = binary.BigEndian
	default:
		return x, errors.New("geçersiz bayt sırası")
	}
	if m, _ := t.u16(2); m != 42 {
		return x, errors.New("geçersiz TIFF işareti")
	}
	off0, _ := t.u32(4)
	visited := map[uint32]bool{}
	read := func(off uint32) []entry {
		if visited[off] || len(visited) >= maxIFDsVisited || uint64(off) >= uint64(len(b)) {
			return nil
		}
		visited[off] = true
		return t.ifd(int(off))
	}
	var exifOff, gpsOff uint32
	var dateTime, dateOrig, offOrig, offTime string
	for _, e := range read(off0) {
		switch e.tag {
		case 0x0112:
			if v, ok := t.uint(e); ok && v >= 1 && v <= 8 {
				x.Orientation = int(v)
			}
		case 0x0132:
			dateTime = asciiVal(e)
		case 0x8769:
			exifOff, _ = t.uint(e)
		case 0x8825:
			gpsOff, _ = t.uint(e)
		}
	}
	if exifOff != 0 {
		for _, e := range read(exifOff) {
			switch e.tag {
			case 0x9003:
				dateOrig = asciiVal(e)
			case 0x9011:
				offOrig = asciiVal(e)
			case 0x9010:
				offTime = asciiVal(e)
			}
		}
	}
	if gpsOff != 0 {
		var latRef, lonRef string
		var lat, lon float64
		var hasLat, hasLon bool
		for _, e := range read(gpsOff) {
			switch e.tag {
			case 1:
				latRef = strings.ToUpper(asciiVal(e))
			case 2:
				lat, hasLat = t.dms(e)
			case 3:
				lonRef = strings.ToUpper(asciiVal(e))
			case 4:
				lon, hasLon = t.dms(e)
			}
		}
		if latRef == "S" {
			lat = -lat
		}
		if lonRef == "W" {
			lon = -lon
		}
		if hasLat && hasLon && (latRef == "N" || latRef == "S") && (lonRef == "E" || lonRef == "W") &&
			lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && !math.IsNaN(lat+lon) && !(lat == 0 && lon == 0) {
			x.HasGPS, x.Lat, x.Lon = true, lat, lon
		}
	}
	if tm, ok := parseExifTime(dateOrig, offOrig); ok {
		x.TakenAt = &tm
	} else if tm, ok := parseExifTime(dateTime, offTime); ok {
		x.TakenAt = &tm
	}
	return x, nil
}

// parseExifTime "2006:01:02 15:04:05" (+ isteğe bağlı "+03:00"). Saat dilimi
// yoksa sunucunun yerel saati varsayılır.
func parseExifTime(s, offset string) (time.Time, bool) {
	if len(s) < 19 {
		return time.Time{}, false
	}
	s = s[:19]
	loc := time.Local
	if len(offset) == 6 && (offset[0] == '+' || offset[0] == '-') {
		if o, err := time.Parse("-07:00", offset); err == nil {
			loc = o.Location()
		}
	}
	tm, err := time.ParseInLocation("2006:01:02 15:04:05", s, loc)
	if err != nil || tm.Year() < 1900 || tm.Year() > 2200 {
		return time.Time{}, false
	}
	return tm, true
}
