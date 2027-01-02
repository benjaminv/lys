package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"kero/locales"
)

// testPicture is a PNG of w by h pixels, decoded.
func testPicture(t *testing.T, w, h int) *ui.Bitmap {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(255 * x / w), uint8(255 * y / h), 160, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	bm, err := ui.DecodeBitmap(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return bm
}

func TestIsImage(t *testing.T) {
	for p, want := range map[string]bool{"/a/shot.PNG": true, "b.jpeg": true, "c.webp": true, "d.go": false, "e.svg": false, "png": false} {
		if got := isImage(p); got != want {
			t.Errorf("isImage(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestStepZoom(t *testing.T) {
	for _, c := range []struct {
		from float32
		up   bool
		want float32
	}{{1, true, 1.25}, {1, false, 0.75}, {0.6, true, 0.67}, {0.6, false, 0.5}, {16, true, maxZoom}, {0.1, false, minZoom}} {
		if got := stepZoom(c.from, c.up); got != c.want {
			t.Errorf("stepZoom(%v, %v) = %v, want %v", c.from, c.up, got, c.want)
		}
	}
}

// An image of Files shows fitted to the viewer, never blown up past its
// own size; its buttons zoom it in steps, show it at its own size and fit
// it again; a pinch zooms it.
func TestImageViewerZooms(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	tt := ui.NewTester(a.view, 1280, 720)
	tt.Frame()
	fv := &fileView{pane: s.Panes[0].ID, path: "/tmp/shot.png", rel: "shot.png", fetched: time.Now(), img: testPicture(t, 4000, 2000)}
	a.openView(s, sideFiles, fv)
	for range 3 {
		tt.Frame()
	}
	if fv.box.W <= 0 || fv.box.W >= 4000 {
		t.Fatalf("the viewer's room is %+v", fv.box)
	}
	fit := fv.scale()
	shot(t, tt, "image-viewer-fit")
	if fit >= 1 || fit <= 0 {
		t.Fatalf("a large picture fits at %v", fit)
	}
	if err := tt.Click(locales.ImageActualSize()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if fv.zoom != 1 {
		t.Fatalf("Actual Size zoomed to %v", fv.zoom)
	}
	// Larger than the viewer, it drags around.
	tt.Frame()
	x0, y0 := fv.box.X+fv.box.W/2, fv.box.Y+fv.box.H/2
	sx, sy := fv.scroll.X, fv.scroll.Y
	tt.Press(x0, y0)
	tt.Move(x0+100, y0+40)
	tt.Release(x0+100, y0+40)
	tt.Frame()
	if math.Abs(float64(fv.scroll.X-(sx-100))) > 0.01 || math.Abs(float64(fv.scroll.Y-(sy-40))) > 0.01 {
		t.Fatalf("a drag of 100,40 scrolled from %v,%v to %v,%v", sx, sy, fv.scroll.X, fv.scroll.Y)
	}
	tt.Advance(time.Second)
	if err := tt.Click(locales.ImageZoomIn()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	shot(t, tt, "image-viewer-125")
	if fv.zoom != 1.25 {
		t.Fatalf("Zoom In from 100%% went to %v", fv.zoom)
	}
	tt.Advance(time.Second)
	if err := tt.Click(locales.ImageZoomOut()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if fv.zoom != 1 {
		t.Fatalf("Zoom Out from 125%% went to %v", fv.zoom)
	}
	tt.Advance(time.Second)
	if err := tt.Click(locales.ImageFit()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if fv.zoom != 0 || fv.scale() != fit {
		t.Fatalf("Fit left zoom %v, scale %v; want 0 and %v", fv.zoom, fv.scale(), fit)
	}
	x, y := fv.box.X+fv.box.W/2, fv.box.Y+fv.box.H/2
	tt.Pinch(x, y, 2)
	tt.Frame()
	if got := fv.zoom; got < fit*1.99 || got > fit*2.01 {
		t.Fatalf("a pinch zoomed to %v, want %v", got, fit*2)
	}

	// A small one shows at its own size.
	small := &fileView{pane: s.Panes[0].ID, path: "/tmp/icon.png", rel: "icon.png", fetched: time.Now(), img: testPicture(t, 16, 16)}
	a.openView(s, sideFiles, small)
	for range 3 {
		tt.Frame()
	}
	if small.scale() != 1 {
		t.Fatalf("a 16 px icon fits at %v, want 1", small.scale())
	}
}

// Zooming keeps the point under the pointer where it is in the viewer.
func TestZoomToKeepsThePoint(t *testing.T) {
	fv := &fileView{img: testPicture(t, 1000, 1000), zoom: 1}
	fv.scroll.X, fv.scroll.Y = 100, 50
	// The point 300 DIPs into the content, 200 into the viewer: 600
	// into it at twice the scale, so scrolled 400.
	fv.zoomTo(2, 300, 250)
	if fv.zoom != 2 || fv.scroll.X != 400 || fv.scroll.Y != 300 {
		t.Errorf("zoom %v, scroll %v,%v; want 2 and 400,300", fv.zoom, fv.scroll.X, fv.scroll.Y)
	}
	fv.zoomTo(100, 0, 0)
	if fv.zoom != maxZoom {
		t.Errorf("zoomed past the most to %v", fv.zoom)
	}
}

// A picture larger than the large view opens fitted, with no frame asked
// for by input: not at its own size until the pointer moves.
func TestLightboxOpensFitted(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	tt := ui.NewTester(a.view, 1100, 800)
	tt.Frame()
	a.openLightbox(s.ID, "a", "/p/big.png", 0)
	lb := a.lightbox
	lb.shown().img, lb.shown().fetched = testPicture(t, 3000, 2000), time.Now()
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	if tt.HasText("100%") {
		t.Errorf("the header says 100%% for a picture larger than the view: %v", tt.Texts())
	}
	if z := lb.shown().scale(); z >= 1 {
		t.Errorf("shown at %v, want fitted below 1", z)
	}
}
