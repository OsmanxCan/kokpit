package server

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func TestDesktopInputValidation(t *testing.T) {
	ok := desktopInput{Wallpaper: "aurora", Dock: []string{"chat", "files", "chat"}, Widgets: []string{"tasks"}}
	d, err := ok.build()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Dock) != 2 {
		t.Fatalf("tekrar eden öğe temizlenmedi: %v", d.Dock)
	}
	bad := []desktopInput{
		{Wallpaper: "../x"},
		{Wallpaper: strings.Repeat("a", 40)},
		{Dock: []string{"<script>"}},
		{Dock: make([]string, maxDockItems+1)},
		{Widgets: []string{"A"}},
	}
	for i, in := range bad {
		if _, err := in.build(); err == nil {
			t.Errorf("%d: geçersiz girdi kabul edildi: %+v", i, in)
		}
	}
	if d, err := (desktopInput{}).build(); err != nil || d.Dock == nil || d.Widgets == nil {
		t.Fatalf("boş girdi: %v %+v", err, d)
	}
}

func TestProcessWallpaper(t *testing.T) {
	if _, err := processWallpaper([]byte("<svg onload=alert(1)>")); err == nil {
		t.Fatal("svg kabul edildi")
	}
	img := image.NewRGBA(image.Rect(0, 0, 3000, 1000))
	var buf bytes.Buffer
	png.Encode(&buf, img)
	out, err := processWallpaper(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil || c.Width != wallpaperSize {
		t.Fatalf("küçültülmedi: %v %+v", err, c)
	}
	if _, ok := (&Server{}).wallpaperPath("../../etc/passwd"); ok {
		t.Fatal("yol doğrulanmadı")
	}
}
