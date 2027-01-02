package main

import (
	"bytes"
	"encoding/json"
	"fmt"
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

	"kero/internal/proto"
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
	// tight.png has no room for one: it is not even read.
	if len(a.thumbs) != 1 {
		t.Fatalf("thumbnails asked for %d paths, want shot.png's: %v", len(a.thumbs), a.thumbs)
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

// A thumbnail takes the rows under its path only while they are blank
// from the path's last cell on (it starts half a cell after the path);
// none shows with under three blank cells after the path, or on the row
// the cursor is on past the path, and rows under it stop at the cursor's.
func TestThumbRoom(t *testing.T) {
	g := terminal.ScreenGrid{CellW: 8, CellH: 16, Ends: []int{14, 14, 20, 0, 0}}
	sp := terminal.ScreenPath{Path: "shot.png", Row: 0, Col0: 6, Col1: 14, Room: 30}
	if cols, rows := thumbRoom(sp, g); cols != 29 || rows != 2 {
		t.Errorf("room %d cells, %d rows; want 29 and 2 (a row ending on the path's last cell is blank)", cols, rows)
	}
	g.Ends[1] = 15
	if _, rows := thumbRoom(sp, g); rows != 1 {
		t.Errorf("a character in the path's last column under it: %d rows, want 1", rows)
	}
	g.Ends[1] = 0
	g.Cursor, g.CursorRow, g.CursorCol = true, 1, 0
	if _, rows := thumbRoom(sp, g); rows != 2 {
		t.Errorf("the cursor left of the path under it: %d rows, want 2", rows)
	}
	g.CursorCol = 20
	if _, rows := thumbRoom(sp, g); rows != 1 {
		t.Errorf("the cursor under the thumbnail: %d rows, want 1", rows)
	}
	g.CursorRow = 0
	if _, rows := thumbRoom(sp, g); rows != 0 {
		t.Errorf("the cursor after the path on its row: %d rows, want none", rows)
	}
	g.Cursor = false
	sp.Room = 2
	if _, rows := thumbRoom(sp, g); rows != 0 {
		t.Errorf("two blank cells after the path: %d rows, want none", rows)
	}
	sp.Room = 6
	if r, ok := thumbPlace(sp, g, 1000, 500); !ok || r.X+r.W > float32(sp.Col1+sp.Room)*g.CellW {
		t.Errorf("a wide picture in 6 cells: %+v, %v; it must end within them", r, ok)
	}
}

// A file that did not change is not read again: by its time, and by its
// size from a kerod that sends no time.
func TestThumbUnchangedFile(t *testing.T) {
	a := testApp(t)
	h := withHost(t, a, "build")
	pane := a.st.Sessions[1].Panes[0]
	reads := 0
	cl, _ := projectClient(t, func(method string, raw json.RawMessage) (any, error) {
		switch method {
		case "fs.stat":
			return proto.FSStat{Path: "/srv/shot.png", Exists: true, Size: 10, Mod: 7}, nil
		case "fs.read":
			reads++
			return proto.FSRead{Data: []byte("0123456789")}, nil
		}
		return nil, fmt.Errorf("unexpected %s", method)
	})
	h.cl = cl
	// What an earlier read found.
	a.thumbs = map[string]*thumb{thumbKey(h, a.workDir(pane.ID), "shot.png"): {bm: thumbBitmap(pngOf(4, 4), nil), path: "/srv/shot.png", size: 10, mod: 7}}
	if th := a.thumbFor(h, pane.ID, "shot.png"); !th.busy {
		t.Fatal("the file is not looked at again")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && reads == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if reads != 0 {
		t.Errorf("read an unchanged file %d times", reads)
	}
}

func pngOf(w, h int) []byte {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)))
	return buf.Bytes()
}

// An image saying it is huge is not decoded.
func TestThumbRefusesHugeImage(t *testing.T) {
	var buf bytes.Buffer
	// A PNG header of 30000 by 30000 pixels, with no pixels.
	buf.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x75\x30\x00\x00\x75\x30\x08\x06\x00\x00\x00"))
	if !tooManyPixels(buf.Bytes()) {
		t.Error("a 30000 × 30000 PNG is taken")
	}
	if tooManyPixels(pngOf(100, 100)) {
		t.Error("a 100 × 100 PNG is refused")
	}
}
