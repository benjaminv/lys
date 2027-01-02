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
	term.Feed([]byte("saved shot.png and tight.png\r\n\r\nnext\r\nbusy.png\r\nright under\r\n"))
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()
	tt.Frame()
	// busy.png has text right under it: it is not even read.
	if len(a.thumbs) != 2 {
		t.Fatalf("thumbnails asked for %d paths, want shot.png's and tight.png's: %v", len(a.thumbs), a.thumbs)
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
	a1, ok1 := tt.Find(locales.ImageOpenThumb("shot.png"))
	a2, ok2 := tt.Find(locales.ImageOpenThumb("tight.png"))
	if !ok1 || !ok2 {
		t.Fatalf("thumbnails shown: shot.png %v, tight.png %v", ok1, ok2)
	}
	if a1.Y != a2.Y || a2.X <= a1.X+a1.W-1 {
		t.Errorf("the two are not side by side in one row: %+v, %+v", a1, a2)
	}
	if err := tt.Click(locales.ImageOpenThumb("shot.png")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "thumbs-opened")
	if a.lightbox == nil || a.lightbox.fv.path != filepath.Join(dir, "shot.png") || a.lightbox.fv.pane != "a" {
		t.Fatalf("the click showed %+v", a.lightbox)
	}
	// Its picture lands, as loadFile's update brings it; Open in Viewer
	// opens it in the viewer, and closes it.
	a.lightbox.fv.img, a.lightbox.fv.fetched = testPicture(t, 80, 40), time.Now()
	tt.Frame()
	shot(t, tt, "lightbox")
	if _, ok := tt.Find(locales.ImageFit()); !ok {
		if _, ok := tt.Find(locales.ImageActualSize()); !ok {
			t.Fatal("no zoom buttons in the large view")
		}
	}
	if err := tt.Click(locales.ImageOpenInViewer()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	v := a.viewOf(s)
	if a.lightbox != nil || v == nil || v.kind != sideFiles || v.file == nil || v.file.path != filepath.Join(dir, "shot.png") {
		t.Fatalf("Open in Viewer: lightbox %+v, viewer %+v", a.lightbox, v)
	}
}

// Thumbnails go in the rows under their line that are blank from where
// the first starts on, up to thumbRows, never on the cursor's row at or
// past that; side by side, as many as fit the row.
func TestThumbRows(t *testing.T) {
	g := terminal.ScreenGrid{CellW: 8, CellH: 16, Cols: 40, Ends: []int{30, 0, 0, 0, 5, 0}}
	if n := blankRows(g, 1, 6); n != 3 {
		t.Errorf("rows 1 to 3 blank: %d, want 3", n)
	}
	g.Ends[2] = 7
	if n := blankRows(g, 1, 6); n != 1 {
		t.Errorf("row 2 has text from col 6: %d, want 1", n)
	}
	g.Ends[2] = 6
	if n := blankRows(g, 1, 6); n != 3 {
		t.Errorf("row 2 ends before col 6: %d, want 3", n)
	}
	if n := blankRows(g, 4, 2); n != 0 {
		t.Errorf("text right under: %d, want 0", n)
	}
	g.Cursor, g.CursorRow, g.CursorCol = true, 2, 8
	if n := blankRows(g, 1, 6); n != 1 {
		t.Errorf("the cursor on row 2 past col 6: %d, want 1", n)
	}
	g.CursorCol = 2
	if n := blankRows(g, 1, 6); n != 3 {
		t.Errorf("the cursor on row 2 before col 6: %d, want 3", n)
	}
	// Same-size squares two rows tall side by side, as many as fit from
	// col 6 of 40.
	rects := layoutThumbs(g, 1, 6, 2, 20)
	if len(rects) != 8 {
		t.Fatalf("%d fit, want 8", len(rects))
	}
	if r := rects[0]; r.X != 6*8 || r.Y != 16+2 || r.W != 28 || r.H != 28 {
		t.Errorf("the first is %+v, want 48,18 and 28 square", r)
	}
	if rects[1].X != rects[0].X+28+4 || rects[1].Y != rects[0].Y {
		t.Errorf("the second is %+v", rects[1])
	}
	if last := rects[len(rects)-1]; last.X+last.W > 40*8-4 {
		t.Errorf("the last ends past the row: %+v", last)
	}
}

// The images Lys pastes into a pane get the placeholders an agent shows
// for them next, by number, not those it showed before; a new
// conversation's numbering, with an old one's placeholder still shown,
// binds anew and forgets the old from there on.
func TestBindMarks(t *testing.T) {
	a := testApp(t)
	mark := func(m string) terminal.ScreenPath { return terminal.ScreenPath{Path: m, Mark: true} }
	a.pasted = map[string]*pastedImages{"a": {paths: []string{"/p/1.png", "/p/2.png"}, seen: map[string]int{"[Image #9]": 1}, at: time.Now()}}
	a.bindMarks("a", []terminal.ScreenPath{mark("[Image #9]"), mark("[Image #10]")})
	if a.pasted["a"] == nil {
		t.Fatal("bound two images to one new placeholder")
	}
	a.bindMarks("a", []terminal.ScreenPath{mark("[Image #9]"), mark("[Image #11]"), mark("[Image #10]"), mark("[Image #11]")})
	if got := a.marks["a"]; got["[Image #10]"] != "/p/1.png" || got["[Image #11]"] != "/p/2.png" || got["[Image #9]"] != "" {
		t.Errorf("marks %v", got)
	}
	if a.pasted["a"] != nil {
		t.Error("the paste is still waiting")
	}
	// A new conversation: #10 still shown once, pasted as #10 again.
	a.pasted["a"] = &pastedImages{paths: []string{"/p/new.png"}, seen: map[string]int{"[Image #10]": 1, "[Image #11]": 1}, at: time.Now()}
	a.bindMarks("a", []terminal.ScreenPath{mark("[Image #10]"), mark("[Image #11]"), mark("[Image #10]")})
	if got := a.marks["a"]; got["[Image #10]"] != "/p/new.png" || got["[Image #11]"] != "" {
		t.Errorf("after the new #10: %v", got)
	}
	a.pasted["a"] = &pastedImages{paths: []string{"/p/3.png"}, at: time.Now().Add(-time.Minute)}
	a.bindMarks("a", []terminal.ScreenPath{mark("[Image #12]")})
	if a.marks["a"]["[Image #12]"] != "" || a.pasted["a"] != nil {
		t.Error("an old paste bound a placeholder")
	}
	// A BMP gets no placeholder from Claude Code: it waits for none.
	if markable("/p/a.bmp") || !markable("/p/A.JPG") {
		t.Error("markable is wrong about .bmp or .JPG")
	}
	// Pastes before the first placeholder shows queue.
	a.terms["a"] = &termEntry{}
	a.pasted["a"] = &pastedImages{paths: []string{"/p/x.png"}, at: time.Now()}
	a.notePaste("a", []string{"/p/y.png", "/p/z.bmp"})
	if got := a.pasted["a"].paths; len(got) != 2 || got[1] != "/p/y.png" {
		t.Errorf("queued %v, want x.png then y.png", got)
	}
	a.dropTerm("a")
	if a.pasted["a"] != nil || a.marks["a"] != nil {
		t.Error("a dropped pane keeps its pastes and placeholders")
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

// A placeholder Claude Code shows for a pasted image gets the image's
// thumbnail under it, as it shows on the line of the message sent, over
// the blank cells of the lines under that.
func TestMarkThumbnailInPane(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "paste-1.png")
	if err := os.WriteFile(path, pngOf(60, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Feed([]byte("> testing screenshot [Image #3]\r\n  L  [Image #3]\r\n\r\n  Ran 1 shell command\r\n"))
	a.terms["a"] = &termEntry{term: term}
	a.marks = map[string]map[string]string{"a": {"[Image #3]": path}}
	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()
	tt.Frame()
	if len(a.thumbs) != 1 {
		t.Fatalf("thumbnails asked for %d images, want 1: %v", len(a.thumbs), a.thumbs)
	}
	for _, th := range a.thumbs {
		th.busy, th.checked, th.path, th.bm = false, time.Now(), path, thumbBitmap(pngOf(60, 30), nil)
	}
	tt.Frame()
	shot(t, tt, "mark-thumb")
	r, ok := tt.Find(locales.ImageOpenThumb("paste-1.png"))
	if !ok {
		t.Fatal("no thumbnail for the placeholder")
	}
	if r.H < 30 {
		t.Errorf("the thumbnail is %v tall, want the three blank rows under the message", r.H)
	}
}
