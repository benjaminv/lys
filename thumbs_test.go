package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"kero/locales"
)

// A picture decodes at most thumbPixels on its longer side.
func TestThumbBitmapIsSmall(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1000, 500)))
	bm := thumbBitmap(buf.Bytes(), nil)
	if bm == nil {
		t.Fatal("no thumbnail")
	}
	if w, h := bm.Size(); w != thumbPixels || h != thumbPixels/2 {
		t.Errorf("thumbnail is %d × %d, want %d × %d", w, h, thumbPixels, thumbPixels/2)
	}
	if thumbBitmap([]byte("not an image"), nil) != nil {
		t.Error("text made a thumbnail")
	}
}

// The path of an image a pane prints shows its thumbnail in the blank
// cells after it, which opens the image in the viewer; one with text
// right after it shows none, and a path of no image is left alone.
func TestImageThumbnailInPane(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	dir := t.TempDir()
	s.Panes[0].Dir = dir
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			img.Set(x, y, color.RGBA{uint8(3 * x), uint8(6 * y), 200, 255})
		}
	}
	png.Encode(&buf, img)
	for _, name := range []string{"shot.png", "tight.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Feed([]byte("saved shot.png\r\ntight.png:and more text\r\nmain.go\r\n"))
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()
	tt.Frame()
	if len(a.thumbs) != 2 {
		t.Fatalf("thumbnails asked for %d paths, want the 2 images: %v", len(a.thumbs), a.thumbs)
	}
	// What the goroutines find lands, as the window's update brings it.
	for k, th := range a.thumbs {
		path := filepath.Join(dir, "tight.png")
		if strings.HasSuffix(k, "shot.png") {
			path = filepath.Join(dir, "shot.png")
		}
		th.busy, th.checked, th.path = false, time.Now(), path
		th.bm = thumbBitmap(buf.Bytes(), nil)
	}
	tt.Frame()
	shot(t, tt, "thumbs")
	if _, ok := tt.Find(locales.ImageOpenThumb("shot.png")); !ok {
		t.Fatalf("no thumbnail after shot.png")
	}
	if _, ok := tt.Find(locales.ImageOpenThumb("tight.png")); ok {
		t.Errorf("a thumbnail covers the text after tight.png")
	}
	if err := tt.Click(locales.ImageOpenThumb("shot.png")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "thumbs-opened")
	v := a.viewOf(s)
	if v == nil || v.kind != sideFiles || v.file == nil || v.file.path != filepath.Join(dir, "shot.png") {
		t.Fatalf("the click opened %+v", v)
	}
}
