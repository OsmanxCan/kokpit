package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OsmanxCan/kokpit/internal/dbconn"
	"github.com/OsmanxCan/kokpit/internal/myfiles"
	"github.com/OsmanxCan/kokpit/internal/roles"
	"github.com/OsmanxCan/kokpit/internal/workspace"
)

// Çalışma alanı yokken Galeri ve Medya uçları 503 (yetki kontrolünden sonra).
func TestGalleryMediaNotReady(t *testing.T) {
	e := newTestEnv(t)
	e.setWorkspace(true)
	e.addUser("uye", roles.Member)
	tok := e.login("uye")
	for _, p := range []string{"/api/gallery/timeline", "/api/gallery/albums", "/api/gallery/albums/1", "/api/media/library", "/api/media/continue", "/api/media/playlists"} {
		if r := e.do("GET", p, tok, nil); r.Code != 503 {
			t.Errorf("%s → %d %s", p, r.Code, r.Body)
		}
	}
	if r := e.do("GET", "/api/gallery/settings", tok, nil); r.Code != 200 || !strings.Contains(string(r.Body), `"showLocation":false`) {
		t.Errorf("settings → %d %s", r.Code, r.Body)
	}
}

// galleryEnv gerçek veritabanına kurulmuş çalışma alanı + Dosyalarım servisi.
func galleryEnv(t *testing.T, envVar, engine string) (*testEnv, *myfiles.Service, func(string, string) error) {
	t.Helper()
	dsn := os.Getenv(envVar)
	if dsn == "" {
		t.Skipf("%s ayarlı değil", envVar)
	}
	u, _ := url.Parse(dsn)
	pw, _ := u.User.Password()
	port, _ := strconv.Atoi(u.Port())
	in := dbconn.Input{Name: "gallery http", Engine: engine, Host: u.Hostname(), Port: port, User: u.User.Username(), Password: pw,
		Database: strings.TrimPrefix(u.Path, "/"), TLS: "prefer"}
	p, _ := dbconn.Normalize(in)
	admin, err := dbconn.OpenDB(p, "")
	if err != nil {
		t.Fatal(err)
	}
	const name = "kp_gallery_http"
	drop := "DROP DATABASE IF EXISTS " + name
	if engine == "postgres" {
		drop += " WITH (FORCE)"
	}
	if _, err := admin.Exec(drop); err != nil {
		t.Fatal(err)
	}
	create := "CREATE DATABASE " + name
	if engine != "postgres" {
		create += " CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"
	}
	if _, err := admin.Exec(create); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(drop); admin.Close() })
	in.Database = name

	e := newTestEnv(t)
	m := workspace.New(e.s.DB.St, e.s.DB.Pools, e.s.set)
	m.SetUserDirectory(func() map[string]string { return nil }) // boş veritabanı: taşınacak veri yok
	c, err := e.s.DB.St.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Configure(true, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Setup(context.Background(), c.ID); err != nil {
		t.Fatal(err)
	}
	e.s.WS = m
	e.s.Files = myfiles.New(m, filepath.Join(e.dir, "dosyalar")) // filesRoutes bunu kullanır ve kurar
	e.h = e.s.Handler()
	fs := e.s.Files
	t.Cleanup(func() {
		// arka plandaki işleyici bitsin (veritabanı silinmeden önce)
		waitProcessed(t, m, 20*time.Second)
	})
	canRead := func(user, id string) error {
		n, _ := strconv.ParseInt(id, 10, 64)
		uid := user
		if x, ok := e.s.st.User(user); ok { // erişim kimlikle denetlenir
			uid = x.ID
		}
		return myfiles.CanRead(context.Background(), uid, n)
	}
	return e, fs, canRead
}

func waitProcessed(t *testing.T, m *workspace.Manager, max time.Duration) {
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		var n int
		m.Run(context.Background(), func(db *sql.DB, pg bool) error {
			return db.QueryRow("SELECT COUNT(*) FROM kokpit_files WHERE processed = FALSE AND is_dir = FALSE").Scan(&n)
		})
		if n == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("files not processed within %v", max)
}

// exifJPEG EXIF'li (yönlendirme 6, GPS, tarih) 640x480 JPEG.
func exifJPEG(t *testing.T) []byte {
	le := binary.LittleEndian
	var b []byte
	put16 := func(v uint16) { b = le.AppendUint16(b, v) }
	put32 := func(v uint32) { b = le.AppendUint32(b, v) }
	b = append(b, 'I', 'I')
	put16(42)
	put32(8)
	// IFD0 @8: 3 girdi → 8+2+36+4 = 50
	put16(3)
	put16(0x0112)
	put16(3)
	put32(1)
	put16(6)
	put16(0)
	put16(0x8769)
	put16(4)
	put32(1)
	put32(50)
	put16(0x8825)
	put16(4)
	put32(1)
	put32(68)
	put32(0)
	// Exif IFD @50: 1 girdi → 50+2+12+4 = 68; tarih @ 140
	put16(1)
	put16(0x9003)
	put16(2)
	put32(20)
	put32(140)
	put32(0)
	// GPS IFD @68: 4 girdi → 68+2+48+4 = 122; enlem @164, boylam @188
	put16(4)
	put16(1)
	put16(2)
	put32(2)
	b = append(b, 'N', 0, 0, 0)
	put16(2)
	put16(5)
	put32(3)
	put32(164)
	put16(3)
	put16(2)
	put32(2)
	b = append(b, 'E', 0, 0, 0)
	put16(4)
	put16(5)
	put32(3)
	put32(188)
	put32(0)
	for len(b) < 140 {
		b = append(b, 0)
	}
	b = append(b, []byte("2023:05:06 07:08:09\x00")...)
	b = append(b, 0, 0, 0, 0) // 160 → 164
	for _, v := range []uint32{39, 1, 55, 1, 0, 1, 32, 1, 51, 1, 0, 1} {
		put32(v)
	}
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for i := range img.Pix {
		img.Pix[i] = uint8(i)
	}
	img.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	var j bytes.Buffer
	jpeg.Encode(&j, img, nil)
	payload := append([]byte("Exif\x00\x00"), b...)
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	out = append(out, payload...)
	return append(out, j.Bytes()[2:]...)
}

// fakeMP4 "video/mp4" olarak koklanan ama oynatılamayan küçük dosya.
var fakeMP4 = []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")

func TestGalleryMediaHTTPMySQL(t *testing.T) { runGalleryMediaHTTP(t, "KOKPIT_TEST_MYSQL", "mariadb") }
func TestGalleryMediaHTTPPostgres(t *testing.T) {
	runGalleryMediaHTTP(t, "KOKPIT_TEST_PG", "postgres")
}

func runGalleryMediaHTTP(t *testing.T, envVar, engine string) {
	e, fs, canRead := galleryEnv(t, envVar, engine)
	ctx := context.Background()
	viewRole, err := e.s.Roles.Create(roles.Input{Name: "Galeri okuyucu", Apps: map[string]roles.Level{"gallery": roles.View, "media": roles.View, "files": roles.View}}, e.s.connExists)
	if err != nil {
		t.Fatal(err)
	}
	noneRole, _ := e.s.Roles.Create(roles.Input{Name: "Galerisiz", Apps: map[string]roles.Level{"contacts": roles.View}}, e.s.connExists)
	e.addUser("ali", roles.Member)
	e.addUser("ayse", roles.Member)
	e.addUser("okur", viewRole.ID)
	e.addUser("yok", noneRole.ID)
	e.addUser("yonetici", roles.Admin)
	ali, ayse, okur, yok, adm := e.login("ali"), e.login("ayse"), e.login("okur"), e.login("yok"), e.login("yonetici")

	// izinsiz: bütün uçlar 403
	for _, c := range []struct{ m, p string }{
		{"GET", "/api/gallery/timeline"}, {"GET", "/api/gallery/albums"}, {"POST", "/api/gallery/albums"}, {"GET", "/api/gallery/settings"},
		{"GET", "/api/media/library"}, {"PUT", "/api/media/progress/1"}, {"POST", "/api/media/playlists"},
	} {
		if r := e.do(c.m, c.p, yok, map[string]any{}); r.Code != 403 {
			t.Errorf("yok %s %s → %d", c.m, c.p, r.Code)
		}
	}

	// ali dosya yükler (Dosyalarım servisi; işleyici arka planda çalışır)
	aliA := myfiles.Actor{User: e.uid("ali"), Level: roles.Edit}
	photo, err := fs.Upload(ctx, aliA, nil, "foto.jpg", false, bytes.NewReader(exifJPEG(t)))
	if err != nil {
		t.Fatal(err)
	}
	vid, err := fs.Upload(ctx, aliA, nil, "film.mp4", false, bytes.NewReader(fakeMP4))
	if err != nil || vid.Kind != "video" {
		t.Fatalf("video upload: %+v %v", vid, err)
	}
	var realVid myfiles.File
	if ff, err := exec.LookPath("ffmpeg"); err == nil {
		out := filepath.Join(t.TempDir(), "v.mp4")
		if b, err := exec.Command(ff, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=2:size=320x240:rate=10", "-pix_fmt", "yuv420p", out).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v %s", err, b)
		}
		data, _ := os.ReadFile(out)
		if realVid, err = fs.Upload(ctx, aliA, nil, "gercek.mp4", false, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	waitProcessed(t, e.s.WS, 20*time.Second)
	pid, vidID := strconv.FormatInt(photo.ID, 10), strconv.FormatInt(vid.ID, 10)

	// ---- zaman çizelgesi ----
	type item struct {
		ID       int64    `json:"id"`
		TakenAt  int64    `json:"takenAt"`
		Width    *int     `json:"width"`
		Height   *int     `json:"height"`
		Duration *float64 `json:"duration"`
		Kind     string   `json:"kind"`
		HasThumb bool     `json:"hasThumb"`
		Owner    string   `json:"owner"`
		Location *struct {
			Lat, Lon float64
		} `json:"location"`
	}
	var tl struct {
		Items []item `json:"items"`
		Next  *int64 `json:"next"`
	}
	r := e.do("GET", "/api/gallery/timeline?source=mine", ali, nil)
	if r.Code != 200 || r.json(&tl) != nil {
		t.Fatalf("timeline %d %s", r.Code, r.Body)
	}
	var ph *item
	for i := range tl.Items {
		if tl.Items[i].ID == photo.ID {
			ph = &tl.Items[i]
		}
	}
	want := time.Date(2023, 5, 6, 7, 8, 9, 0, time.Local).Unix()
	if ph == nil || !ph.HasThumb || ph.Width == nil || *ph.Width != 480 || *ph.Height != 640 || ph.TakenAt != want || ph.Location != nil {
		t.Fatalf("photo item %+v (%s)", ph, r.Body)
	}
	if realVid.ID != 0 {
		r = e.do("GET", "/api/gallery/timeline?source=all&limit=1", ali, nil)
		r.json(&tl)
		if len(tl.Items) == 0 || tl.Next == nil {
			t.Fatalf("limit 1: %s", r.Body)
		}
		found := false
		for b := ""; ; {
			r = e.do("GET", "/api/gallery/timeline?limit=1"+b, ali, nil)
			tl.Next = nil
			r.json(&tl)
			for _, it := range tl.Items {
				if it.ID == realVid.ID {
					found = it.HasThumb && it.Width != nil && *it.Width == 320 && it.Duration != nil && *it.Duration > 1.5
				}
			}
			if tl.Next == nil {
				break
			}
			b = "&before=" + strconv.FormatInt(*tl.Next, 10)
		}
		if !found {
			t.Fatal("real video missing poster/meta in timeline")
		}
	}
	// konum: ayar açılınca sadece sahibine
	if r := e.do("PUT", "/api/gallery/settings", ali, map[string]any{"showLocation": true}); r.Code != 200 {
		t.Fatalf("settings %d", r.Code)
	}
	r = e.do("GET", "/api/gallery/timeline?source=mine", ali, nil)
	r.json(&tl)
	for _, it := range tl.Items {
		if it.ID == photo.ID && (it.Location == nil || it.Location.Lat < 39.9 || it.Location.Lat > 40 || it.Location.Lon < 32.8 || it.Location.Lon > 32.9) {
			t.Fatalf("location %s", r.Body)
		}
	}
	// başkaları (yönetici dahil) ali'nin fotoğrafını görmez
	for name, tok := range map[string]string{"ayse": ayse, "okur": okur, "yonetici": adm} {
		r = e.do("GET", "/api/gallery/timeline", tok, nil)
		if r.Code != 200 || strings.Contains(string(r.Body), `"id":`+pid+",") {
			t.Errorf("%s sees ali's photo: %d %s", name, r.Code, r.Body)
		}
	}

	// ---- albüm ve paylaşım ----
	if r := e.do("POST", "/api/gallery/albums", okur, map[string]any{"name": "x"}); r.Code != 403 {
		t.Fatalf("view create album %d", r.Code)
	}
	var al struct {
		ID int64 `json:"id"`
	}
	if r := e.do("POST", "/api/gallery/albums", ali, map[string]any{"name": "Tatil"}); r.Code != 200 || r.json(&al) != nil || al.ID == 0 {
		t.Fatalf("create album %d %s", r.Code, r.Body)
	}
	ap := "/api/gallery/albums/" + strconv.FormatInt(al.ID, 10)
	if r := e.do("POST", ap+"/items", ali, map[string]any{"fileIds": []int64{photo.ID, vid.ID}}); r.Code != 200 || !strings.Contains(string(r.Body), `"added":2`) {
		t.Fatalf("add items %d %s", r.Code, r.Body)
	}
	if r := e.do("POST", ap+"/items", ayse, map[string]any{"fileIds": []int64{photo.ID}}); r.Code != 404 {
		t.Fatalf("foreign add %d", r.Code)
	}
	if err := canRead("ayse", pid); err == nil {
		t.Fatal("ayse can read before share")
	}
	if r := e.do("PUT", ap+"/shares", ali, map[string]any{"usernames": []string{"yok"}}); r.Code != 400 {
		t.Fatalf("share to user without gallery %d", r.Code)
	}
	if r := e.do("PUT", ap+"/shares", ali, map[string]any{"usernames": []string{"ayse", "okur"}}); r.Code != 200 || !strings.Contains(string(r.Body), `"username":"ayse"`) {
		t.Fatalf("share %d %s", r.Code, r.Body)
	}
	// paylaşılan: albüm içeriği okunur, konum yok, albüm dışı dosya okunmaz
	if err := canRead("ayse", pid); err != nil {
		t.Fatalf("ayse cannot read album item: %v", err)
	}
	if err := canRead("okur", vidID); err != nil {
		t.Fatalf("okur cannot read album item: %v", err)
	}
	if realVid.ID != 0 {
		if err := canRead("ayse", strconv.FormatInt(realVid.ID, 10)); err == nil {
			t.Fatal("non-album file readable")
		}
	}
	r = e.do("GET", ap, okur, nil)
	if r.Code != 200 || strings.Contains(string(r.Body), "location") || strings.Contains(string(r.Body), `"shares"`) || !strings.Contains(string(r.Body), `"shared":true`) {
		t.Fatalf("shared album detail %d %s", r.Code, r.Body)
	}
	if r = e.do("GET", ap, ali, nil); !strings.Contains(string(r.Body), "location") || !strings.Contains(string(r.Body), `"shares":[`) {
		t.Fatalf("owner album detail %s", r.Body)
	}
	for _, c := range []struct {
		m, p string
		b    any
	}{{"PUT", ap, map[string]any{"name": "x"}}, {"DELETE", ap, nil}, {"PUT", ap + "/shares", map[string]any{"usernames": []string{}}}, {"DELETE", ap + "/items/" + pid, nil}} {
		if r := e.do(c.m, c.p, ayse, c.b); r.Code != 403 {
			t.Errorf("share viewer %s %s → %d", c.m, c.p, r.Code)
		}
	}
	// Dosyalarım uçları üzerinden: küçük resim ve içerik albüm paylaşımıyla okunur
	if r := e.do("GET", "/api/myfiles/"+pid+"/thumb", ayse, nil); r.Code != 200 || r.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("shared thumb %d %s", r.Code, r.Header.Get("Content-Type"))
	}
	if r := e.do("GET", "/api/myfiles/"+pid+"/content", okur, nil); r.Code != 200 {
		t.Errorf("shared content %d", r.Code)
	}
	if r := e.do("GET", "/api/myfiles/"+pid+"/thumb", yok, nil); r.Code != 403 && r.Code != 404 {
		t.Errorf("thumb without access %d", r.Code)
	}
	// bildirim
	var nl struct {
		Items []struct{ Kind, Link string } `json:"items"`
	}
	e.do("GET", "/api/notifications", ayse, nil).json(&nl)
	if len(nl.Items) != 1 || nl.Items[0].Kind != "album_shared" || nl.Items[0].Link != "/galeri?album="+strconv.FormatInt(al.ID, 10) {
		t.Fatalf("notification %+v", nl)
	}
	// paylaşım kaldırılınca erişim biter
	if r := e.do("PUT", ap+"/shares", ali, map[string]any{"usernames": []string{"okur"}}); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if err := canRead("ayse", pid); err == nil {
		t.Fatal("ayse still reads after unshare")
	}
	if r := e.do("GET", "/api/myfiles/"+pid+"/thumb", ayse, nil); r.Code != 404 {
		t.Fatalf("thumb after unshare %d", r.Code)
	}
	if r := e.do("GET", ap, ayse, nil); r.Code != 404 {
		t.Fatalf("unshared detail %d", r.Code)
	}
	if r := e.do("DELETE", ap+"/items/"+pid, ali, nil); r.Code != 200 {
		t.Fatalf("remove item %d", r.Code)
	}
	if err := canRead("okur", pid); err == nil {
		t.Fatal("removed item still readable")
	}

	// ---- medya ----
	if r := e.do("PUT", "/api/media/progress/"+vidID, ayse, map[string]any{"position": 30, "duration": 100}); r.Code != 404 {
		t.Fatalf("foreign progress %d", r.Code)
	}
	if r := e.do("PUT", "/api/media/progress/"+pid, ali, map[string]any{"position": 30, "duration": 100}); r.Code != 400 {
		t.Fatalf("image progress %d", r.Code)
	}
	if r := e.do("PUT", "/api/media/progress/"+vidID, ali, map[string]any{"position": 30, "duration": 100}); r.Code != 200 {
		t.Fatalf("progress %d %s", r.Code, r.Body)
	}
	// okur albüm paylaşımıyla videoyu okuyabiliyor: kendi konumunu kaydeder (view yeterli)
	if r := e.do("PUT", "/api/media/progress/"+vidID, okur, map[string]any{"position": 20, "duration": 100}); r.Code != 200 {
		t.Fatalf("album viewer progress %d %s", r.Code, r.Body)
	}
	r = e.do("GET", "/api/media/continue", ali, nil)
	if r.Code != 200 || !strings.Contains(string(r.Body), `"id":`+vidID) || !strings.Contains(string(r.Body), `"position":30`) {
		t.Fatalf("continue %d %s", r.Code, r.Body)
	}
	if r = e.do("GET", "/api/media/continue", okur, nil); !strings.Contains(string(r.Body), `"position":20`) {
		t.Fatalf("okur continue %s", r.Body)
	}
	r = e.do("GET", "/api/media/library?kind=video&source=mine", ali, nil)
	if r.Code != 200 || !strings.Contains(string(r.Body), `"name":"film.mp4"`) || strings.Contains(string(r.Body), "foto.jpg") {
		t.Fatalf("library %d %s", r.Code, r.Body)
	}
	if r = e.do("GET", "/api/media/library", ayse, nil); string(bytes.TrimSpace(r.Body)) != "[]" {
		t.Fatalf("ayse library %s", r.Body)
	}
	if r := e.do("POST", "/api/media/playlists", okur, map[string]any{"name": "x"}); r.Code != 403 {
		t.Fatalf("view playlist create %d", r.Code)
	}
	var pl struct {
		ID int64 `json:"id"`
	}
	if r := e.do("POST", "/api/media/playlists", ali, map[string]any{"name": "Liste"}); r.Code != 200 || r.json(&pl) != nil {
		t.Fatalf("playlist create %d %s", r.Code, r.Body)
	}
	pp := "/api/media/playlists/" + strconv.FormatInt(pl.ID, 10)
	if r := e.do("PUT", pp+"/items", ali, map[string]any{"fileIds": []int64{vid.ID}}); r.Code != 200 || !strings.Contains(string(r.Body), `"count":1`) {
		t.Fatalf("playlist items %d %s", r.Code, r.Body)
	}
	if r := e.do("PUT", pp+"/items", ali, map[string]any{"fileIds": []int64{photo.ID}}); r.Code != 400 {
		t.Fatalf("image into playlist %d", r.Code)
	}
	for _, c := range []struct{ m, p string }{{"GET", pp}, {"PUT", pp}, {"DELETE", pp}, {"PUT", pp + "/items"}} {
		if r := e.do(c.m, c.p, ayse, map[string]any{"name": "x", "fileIds": []int64{}}); r.Code != 404 {
			t.Errorf("foreign playlist %s %s → %d", c.m, c.p, r.Code)
		}
	}
	if r := e.do("DELETE", pp, ali, nil); r.Code != 200 {
		t.Fatalf("playlist delete %d", r.Code)
	}
	if r := e.do("DELETE", ap, ali, nil); r.Code != 200 {
		t.Fatalf("album delete %d", r.Code)
	}
	if err := canRead("okur", vidID); err == nil {
		t.Fatal("readable after album delete")
	}
}
