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
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2*thumbPixels, thumbPixels)))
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

// The paths of images a pane prints show their cards side by side in a
// row of their own under the line, from the pane's left, with text right
// under the line or not; a click shows the image large.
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
	if len(a.thumbs) != 3 {
		t.Fatalf("thumbnails asked for %d paths, want 3: %v", len(a.thumbs), a.thumbs)
	}
	// What the goroutines find lands, as the window's update brings it:
	// there is no busy.png.
	for k, th := range a.thumbs {
		if strings.HasSuffix(k, "busy.png") {
			th.busy, th.checked, th.none = false, time.Now(), true
			continue
		}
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
	if a1.Y != a2.Y || a2.X <= a1.X+a1.W-1 || a1.H != a2.H || a1.W < 1.9*a1.H {
		t.Errorf("the two are not cards in their shape side by side in one row: %+v, %+v", a1, a2)
	}
	// Under the line, from the pane's left, with "next" right under them.
	_, g := term.ScreenPaths()
	tb, _ := tt.Find("Terminal")
	at := func(r ui.Rect) ui.Rect { r.X, r.Y = r.X+tb.X, r.Y+tb.Y; return r }
	row0, next := at(g.Cells(0, 0, 1)), at(g.Cells(2, 0, 1))
	if a1.Y-row0.Y < row0.H || next.Y < a1.Y+a1.H || a1.X-row0.X > 2 {
		t.Errorf("shot.png's card at %+v, the line at %+v, next at %+v", a1, row0, next)
	}
	if err := tt.Click(locales.ImageOpenThumb("shot.png")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "thumbs-opened")
	lb := a.lightbox
	if lb == nil || lb.shown().path != filepath.Join(dir, "shot.png") || lb.pane != "a" || len(lb.items) != 2 {
		t.Fatalf("the click showed %+v", lb)
	}
	// The pane's other card is a step away: the arrow, the arrow keys and
	// the strip go through them.
	if _, ok := tt.Find(locales.ImagePrevious()); ok {
		t.Error("a previous arrow on the first card")
	}
	if err := tt.Click(locales.ImageNext()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lb.at != 1 || lb.shown().path != filepath.Join(dir, "tight.png") {
		t.Fatalf("next showed %d, %s", lb.at, lb.shown().path)
	}
	if _, ok := tt.Find(locales.ImageNext()); ok {
		t.Error("a next arrow on the last card")
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if lb.at != 0 {
		t.Fatalf("the left arrow key showed %d", lb.at)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if lb.at != 1 {
		t.Fatalf("the right arrow key showed %d", lb.at)
	}
	if err := tt.Click(locales.ImageShow("shot.png")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if lb.at != 0 {
		t.Fatalf("the strip's first showed %d", lb.at)
	}
	// Its picture lands, as loadFile's update brings it; Open in Viewer
	// opens it in the viewer, and closes it.
	lb.shown().img, lb.shown().fetched = testPicture(t, 80, 40), time.Now()
	tt.Frame()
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

// A line a program wraps ends on its last row: those after it go on while
// the one before reaches about the grid's width. Cards go side by side
// from the grid's left, as many as fit.
func TestLineEndAndCards(t *testing.T) {
	g := terminal.ScreenGrid{CellW: 8, CellH: 16, Cols: 100, Ends: []int{95, 100, 40, 0, 20, 30, 99}}
	for _, c := range []struct{ row, end int }{{0, 2}, {1, 2}, {2, 2}, {4, 4}, {6, 6}} {
		if got := lineEnd(g, c.row); got != c.end {
			t.Errorf("the line of row %d ends on %d, want %d", c.row, got, c.end)
		}
	}
	// Never onto a rule or a box's edge, as under a line typed in Claude
	// Code's input box; and at most 8 rows on.
	g.Ends, g.Rules = []int{100, 95, 100, 14}, []bool{false, false, true, false}
	if got := lineEnd(g, 1); got != 1 {
		t.Errorf("a full line over a rule ends on %d, want 1", got)
	}
	g.Rules = nil
	g.Ends = make([]int, 20)
	for i := range g.Ends {
		g.Ends[i] = 100
	}
	if got := lineEnd(g, 0); got != 8 {
		t.Errorf("20 full rows join to %d, want 8", got)
	}
}

// Cards are sized as Claude's apps show a message's images: one up to
// cardOne tall, several each within cardW by cardH, in their own shape, a
// wide one centred in a card at least cardMinH tall; side by side,
// wrapping, each at the bottom of its row.
func TestCardSizes(t *testing.T) {
	for _, c := range []struct {
		aspect float32
		n      int
		s, w   float32
		cw, ch float32
	}{
		{1.25, 1, 1, 800, 480, 384},
		{1.25, 2, 1, 800, 240, 192},
		{3.4, 3, 1, 800, 784.0 / 3, 784.0 / 6},
		{1.25, 2, 1, 500, 240, 192},
		{1.25, 4, 1, 300, 120, 96},
		{1, 1, 1, 200, 200, 200},
		{1.25, 1, 0.5, 800, 240, 192},
		{0, 2, 1, 800, 256, 192},
	} {
		if w, h := cardSize(c.aspect, c.n, c.s, c.w); w != c.cw || h != c.ch {
			t.Errorf("cardSize(%v, %d, %v, %v) = %v × %v, want %v × %v", c.aspect, c.n, c.s, c.w, w, h, c.cw, c.ch)
		}
	}
	rects, h := flowCards([][2]float32{{288, 144}, {288, 144}, {285, 192}, {258, 190}}, 900)
	if rects[0].Y != imgPad+192-144 || rects[2].Y != imgPad || rects[1].X != 288+imgGap || rects[2].X != 2*(288+imgGap) {
		t.Errorf("the first row is %+v", rects[:3])
	}
	if r := rects[3]; r.X != 0 || r.Y != imgPad+192+imgGap {
		t.Errorf("the fourth, wrapped, is %+v", r)
	}
	if h != imgPad+192+imgGap+190+imgPad {
		t.Errorf("the cards take %v", h)
	}
	if wholeRows(100, 16) != 112 || wholeRows(96, 16) != 96 {
		t.Errorf("whole rows of 100 and 96: %v, %v", wholeRows(100, 16), wholeRows(96, 16))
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
	a.marks = map[string]map[string]string{"a": {"[Image #1]": "/p/x.png"}}
	a.dropTerm("a")
	if a.pasted["a"] != nil || a.marks["a"] == nil {
		t.Error("a dropped pane keeps its pastes, or forgets its placeholders, which show again as it attaches")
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
// card under the line of the message sent, once: not again under the
// line Claude Code repeats it on.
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
	term.Feed([]byte("\r\n\r\n\r\n\r\n\r\n\r\n\r\n\r\n\r\n> testing screenshot [Image #3]\r\n  L  [Image #3]\r\n\r\n  Ran 1 shell command\r\n"))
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
	_, g := term.ScreenPaths()
	tb, _ := tt.Find("Terminal")
	at := func(r ui.Rect) ui.Rect { r.X, r.Y = r.X+tb.X, r.Y+tb.Y; return r }
	msg, repeat := at(g.Cells(9, 0, 1)), at(g.Cells(10, 0, 1))
	if r.H < 50 || r.W < 1.9*r.H || r.Y < msg.Y+msg.H || repeat.Y < r.Y+r.H {
		t.Errorf("the card at %+v, the message at %+v, Claude's line at %+v", r, msg, repeat)
	}
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 9 {
		t.Errorf("room made under %v, want row 9 only", g.Gaps)
	}
}

// On a full screen, as Claude Code keeps it: a pasted image's card shows
// under the line being typed in the input box, whose bottom edge and the
// status line under it stay where they are, the rows above going up; a
// line wrapped over rows gets its cards after its last row.
func TestCardsFullScreenFlows(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	one, two := filepath.Join(dir, "paste-1.png"), filepath.Join(dir, "paste-2.png")
	for _, p := range []string{one, two} {
		if err := os.WriteFile(p, pngOf(60, 30), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	a.marks = map[string]map[string]string{"a": {"[Image #1]": one, "[Image #2]": two}}
	tt := ui.NewTester(a.view, 1100, 1400)
	tt.Frame()
	cols, rows := term.Size()
	wrap := "  see [Image #1] " + strings.Repeat("word ", (cols-20)/5)
	body := strings.Repeat("\r\n", rows-8) + wrap + "\r\n    and the rest of it\r\n  after\r\n\r\n" +
		strings.Repeat("-", cols) + "\r\n> compare [Image #2]\r\n" + strings.Repeat("-", cols) + "\r\n  auto mode on"
	term.Feed([]byte("\x1b[?25l" + body))
	tt.Frame()
	tt.Frame()
	for k, th := range a.thumbs {
		th.busy, th.checked, th.bm = false, time.Now(), thumbBitmap(pngOf(60, 30), nil)
		th.path = one
		if strings.HasSuffix(k, "paste-2.png") {
			th.path = two
		}
	}
	_, g0 := term.ScreenPaths()
	tt.Frame()
	tt.Frame()
	shot(t, tt, "cards-full")
	_, g := term.ScreenPaths()
	tb, _ := tt.Find("Terminal")
	at := func(r ui.Rect) ui.Rect { r.X, r.Y = r.X+tb.X, r.Y+tb.Y; return r }
	input, edge, status := rows-3, rows-2, rows-1
	c2, ok := tt.Find(locales.ImageOpenThumb("paste-2.png"))
	if !ok {
		t.Fatal("no card for the image in the input box")
	}
	if e := at(g.Cells(edge, 0, 1)); e.Y != at(g0.Cells(edge, 0, 1)).Y || at(g.Cells(status, 0, 1)).Y != at(g0.Cells(status, 0, 1)).Y {
		t.Error("the input box's edge or the status line moved")
	} else if in := at(g.Cells(input, 0, 1)); c2.Y < in.Y+in.H || c2.Y+c2.H > e.Y {
		t.Errorf("the input's card at %+v, not between the input line %+v and the edge %+v", c2, in, e)
	}
	c1, ok := tt.Find(locales.ImageOpenThumb("paste-1.png"))
	if !ok {
		t.Fatal("no card for the wrapped line's image")
	}
	w := rows - 8
	if last, after := at(g.Cells(w+1, 0, 1)), at(g.Cells(w+2, 0, 1)); c1.Y < last.Y+last.H || after.Y < c1.Y+c1.H {
		t.Errorf("the wrapped line's card at %+v, want between its last row %+v and the next %+v", c1, last, after)
	}
}

// Only the images of the lines that get room are read: a listing of many
// on a full screen reads those of the lowest lines, not all of them.
func TestCardsReadOnlyWhatFits(t *testing.T) {
	a := testApp(t)
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()
	_, rows := term.Size()
	var b strings.Builder
	for i := range rows + 40 {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString("pic-" + itoa(i) + ".png")
	}
	term.Feed([]byte(b.String()))
	tt.Frame()
	tt.Frame()
	// Half the pane holds rows*CellH/2 over the least room; none is read
	// yet, so each counts as shown.
	_, g := term.ScreenPaths()
	sc := cardScales[len(cardScales)-1]
	_, ch := cardSize(0, 1, sc, float32(g.Cols)*g.CellW)
	most := int(float32(rows)*g.CellH/2/wholeRows(ch+2*imgPad, g.CellH)) + 1
	if n := len(a.thumbs); n == 0 || n > most {
		t.Errorf("read %d images of %d lines, want at most %d", n, rows, most)
	}
}

// On the alternate screen a pane's program lays out its own screen: no
// cards; but tmux shows its panes there, which get them.
func TestCardsAltScreenOnlyUnderTmux(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	dir := t.TempDir()
	s.Panes[0].Dir = dir
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), pngOf(60, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Feed([]byte("\x1b[?1049hsaved shot.png\r\nnext\r\n"))
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 640)
	for _, tmux := range []string{"", "board:3"} {
		s.Panes[0].Tmux = tmux
		tt.Frame()
		tt.Frame()
		for _, th := range a.thumbs {
			th.busy, th.checked, th.path, th.bm = false, time.Now(), filepath.Join(dir, "shot.png"), thumbBitmap(pngOf(60, 30), nil)
		}
		tt.Frame()
		tt.Frame()
		_, ok := tt.Find(locales.ImageOpenThumb("shot.png"))
		if ok != (tmux != "") {
			t.Errorf("tmux %q: a card shows %v", tmux, ok)
		}
	}
}

// Four images pasted one after another into Claude Code's input box, a
// blank line between, each get their placeholder and card, under tmux.
func TestFourPastesBind(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	s.Panes[0].Tmux = "board:3"
	dir := t.TempDir()
	var ps []string
	for i := range 4 {
		p := filepath.Join(dir, "paste-"+itoa(i)+".png")
		if err := os.WriteFile(p, pngOf(60, 30), 0o600); err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 1400)
	tt.Frame()
	cols, rows := term.Size()
	rule := strings.Repeat("─", cols)
	screen := func(marks []string) string {
		in := "> " + strings.Join(marks, "\r\n\r\n  ")
		n := 1 + 2*max(len(marks)-1, 0)
		return "\x1b[?1049h\x1b[H\x1b[2J\x1b[?25l" + strings.Repeat("\r\n", rows-n-4) + rule + "\r\n" + in + "\r\n" + rule + "\r\n  auto mode on"
	}
	var marks []string
	for i, p := range ps {
		a.notePaste("a", []string{p})
		tt.Frame()
		marks = append(marks, "[Image #"+itoa(97+i)+"]")
		term.Feed([]byte(screen(marks)))
		tt.Frame()
		tt.Frame()
	}
	for i, p := range ps {
		if got := a.marks["a"]["[Image #"+itoa(97+i)+"]"]; got != p {
			t.Errorf("#%d bound to %q, want %q (marks %v)", 97+i, got, p, a.marks["a"])
		}
	}
	for k, th := range a.thumbs {
		th.busy, th.checked, th.bm = false, time.Now(), thumbBitmap(pngOf(60, 30), nil)
		for _, p := range ps {
			if strings.HasSuffix(k, p) {
				th.path = p
			}
		}
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "four-pastes")
	shown := 0
	for _, p := range ps {
		if _, ok := tt.Find(locales.ImageOpenThumb(filepath.Base(p))); ok {
			shown++
		}
	}
	// The blank rows at the top go out of view freely: all four show.
	if shown != 4 {
		t.Errorf("%d of 4 cards show, want 4", shown)
	}
}

// On a screen full of text the rows moved out of view for a card row are
// gone whole, the rows under it where they were.
func TestCardsFullTextScreen(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	dir := t.TempDir()
	s.Panes[0].Dir = dir
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), pngOf(60, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()
	_, rows := term.Size()
	var b strings.Builder
	for i := range rows - 3 {
		b.WriteString("line " + itoa(i) + " of the output\r\n")
	}
	b.WriteString("saved shot.png\r\nlast line\r\n$ ")
	term.Feed([]byte(b.String()))
	tt.Frame()
	tt.Frame()
	for _, th := range a.thumbs {
		th.busy, th.checked, th.path, th.bm = false, time.Now(), filepath.Join(dir, "shot.png"), thumbBitmap(pngOf(60, 30), nil)
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "cards-full-text")
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || int(g.Gaps[0].Height)%int(g.CellH) != 0 {
		t.Errorf("gaps %+v, want one of whole %v rows", g.Gaps, g.CellH)
	}
	if _, ok := tt.Find(locales.ImageOpenThumb("shot.png")); !ok {
		t.Error("no card")
	}
}

// Two sent messages with an image each, and the "⎿" lines Claude Code
// repeats them on: where two rooms fit, both messages get their card, and
// the repeats none.
func TestMarksCardOncePerImage(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	one, two := filepath.Join(dir, "paste-1.png"), filepath.Join(dir, "paste-2.png")
	for _, p := range []string{one, two} {
		if err := os.WriteFile(p, pngOf(60, 30), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	a.marks = map[string]map[string]string{"a": {"[Image #1]": one, "[Image #2]": two}}
	tt := ui.NewTester(a.view, 1100, 1400)
	tt.Frame()
	_, rows := term.Size()
	var b strings.Builder
	for i := range rows - 10 {
		b.WriteString("output " + itoa(i) + "\r\n")
	}
	b.WriteString("> one [Image #1]\r\n  L  [Image #1]\r\n\r\n> two [Image #2]\r\n  L  [Image #2]\r\n\r\n  Done.\r\n\r\n> \r\n  auto mode on")
	term.Feed([]byte("\x1b[?25l" + b.String()))
	tt.Frame()
	tt.Frame()
	for k, th := range a.thumbs {
		th.busy, th.checked, th.bm = false, time.Now(), thumbBitmap(pngOf(60, 30), nil)
		th.path = one
		if strings.HasSuffix(k, "paste-2.png") {
			th.path = two
		}
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "marks-once")
	for _, n := range []string{"paste-1.png", "paste-2.png"} {
		if _, ok := tt.Find(locales.ImageOpenThumb(n)); !ok {
			t.Errorf("no card for %s", n)
		}
	}
	_, g := term.ScreenPaths()
	msg1, msg2 := rows-10, rows-7
	if len(g.Gaps) != 2 || g.Gaps[0].Row != msg1 || g.Gaps[1].Row != msg2 {
		t.Errorf("rooms under %+v, want rows %d and %d, the messages", g.Gaps, msg1, msg2)
	}
}

// In a tmux pane, its status line on the bottom row stays, and the rows
// under a room go down into the blank rows above it: a pasted image's
// card shows right after /clear, at the top.
func TestCardsTmuxFooter(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	s.Panes[0].Tmux = "board:3"
	dir := t.TempDir()
	one := filepath.Join(dir, "paste-1.png")
	if err := os.WriteFile(one, pngOf(60, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	a.marks = map[string]map[string]string{"a": {"[Image #1]": one}}
	tt := ui.NewTester(a.view, 1100, 900)
	tt.Frame()
	cols, rows := term.Size()
	rule := strings.Repeat("─", cols)
	term.Feed([]byte("\x1b[?1049h\x1b[H\x1b[2J\x1b[?25l" + rule + "\r\n> see [Image #1]\r\n" + rule + "\r\n  auto mode on" +
		"\x1b[" + itoa(rows) + ";1HBOARD 1:cto 2:reviewer 3:builder*"))
	tt.Frame()
	tt.Frame()
	_, g0 := term.ScreenPaths()
	for _, th := range a.thumbs {
		th.busy, th.checked, th.bm, th.path = false, time.Now(), thumbBitmap(pngOf(60, 30), nil), one
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "tmux-footer")
	if _, ok := tt.Find(locales.ImageOpenThumb("paste-1.png")); !ok {
		t.Fatal("no card at the top of a tmux pane")
	}
	_, g := term.ScreenPaths()
	if g.Footer != 1 || len(g.Gaps) != 1 || g.Gaps[0].Row != 1 {
		t.Fatalf("footer %d, gaps %+v", g.Footer, g.Gaps)
	}
	// Where rows are without rooms: the grid's top, a row down each.
	at := func(row int) float32 { return g.Y + float32(row)*g.CellH }
	if g.Cells(1, 0, 1).Y != at(1) {
		t.Error("the input line moved")
	}
	if g.Cells(rows-1, 0, 1).Y != at(rows-1) || g0.Cells(rows-1, 0, 1).Y != at(rows-1) {
		t.Error("tmux's status line moved")
	}
	if y := g.Cells(2, 0, 1).Y; y != at(2)+g.Gaps[0].Height {
		t.Errorf("the box edge at %v, want %v, under the room", y, at(2)+g.Gaps[0].Height)
	}
}

// Three cards sit in one row of a narrow pane whatever its width, as
// float rounding could wrap the third.
func TestThreeCardsInARow(t *testing.T) {
	// From 57 columns three keep cardNarrow wide.
	for cols := 57; cols <= 140; cols++ {
		width := float32(cols) * 6.6
		w, h := cardSize(1.5, 3, 1, width)
		rects, _ := flowCards([][2]float32{{w, h}, {w, h}, {w, h}}, width)
		if rects[2].Y != rects[0].Y {
			t.Errorf("%d columns: the third card wraps", cols)
		}
	}
	// A very tall picture's card keeps some width.
	if w, _ := cardSize(0.05, 1, 1, 800); w < 64 {
		t.Errorf("a tall picture's card is %v wide", w)
	}
}

// Stepping keeps the pictures read of the one shown and those beside it
// only.
func TestLightboxStepForgets(t *testing.T) {
	lb := &lightbox{items: make([]cardRef, 5), fvs: make([]*fileView, 5)}
	for i := range lb.fvs {
		lb.fvs[i] = &fileView{}
	}
	lb.show(3)
	for i, fv := range lb.fvs {
		if kept := i >= 2 && i <= 4; (fv != nil) != kept {
			t.Errorf("after showing 3, picture %d kept %v", i, fv != nil)
		}
	}
	lb.show(7)
	if lb.at != 3 {
		t.Errorf("showing past the end moved to %d", lb.at)
	}
}

// A line at the pane's top that no room fits, as an old message's image,
// does not shrink the newest: it shows at its full size. With no path
// shown the pane's cards are forgotten.
func TestCardsTopLineDoesNotShrink(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	dir := t.TempDir()
	s.Panes[0].Dir = dir
	for _, n := range []string{"old.png", "new.png"} {
		if err := os.WriteFile(filepath.Join(dir, n), pngOf(30, 60), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 900)
	tt.Frame()
	_, rows := term.Size()
	var b strings.Builder
	b.WriteString("top\r\nsaw old.png\r\n")
	for i := range rows - 5 {
		b.WriteString("line " + itoa(i) + "\r\n")
	}
	b.WriteString("saved new.png\r\n$ ")
	term.Feed([]byte(b.String()))
	tt.Frame()
	tt.Frame()
	for k, th := range a.thumbs {
		n := "new.png"
		if strings.HasSuffix(k, "old.png") {
			n = "old.png"
		}
		th.busy, th.checked, th.path, th.bm = false, time.Now(), filepath.Join(dir, n), thumbBitmap(pngOf(30, 60), nil)
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "cards-top-line")
	r, ok := tt.Find(locales.ImageOpenThumb("new.png"))
	if !ok {
		t.Fatal("no card for the newest image")
	}
	if r.H != cardOne {
		t.Errorf("the newest card is %v tall, want %v", r.H, cardOne)
	}
	if _, ok := tt.Find(locales.ImageOpenThumb("old.png")); ok {
		t.Error("a card for the line at the top")
	}
	if len(a.cards["a"]) != 1 {
		t.Errorf("cards listed %+v", a.cards["a"])
	}
	term.Feed([]byte("\x1b[H\x1b[2J$ "))
	tt.Frame()
	tt.Frame()
	if _, ok := a.cards["a"]; ok {
		t.Error("cards kept with no path shown")
	}
}

// Command over a path with its card under it, in a tmux pane whose program
// takes every mouse move, as Claude Code does: the path previews, as does
// a pasted image's placeholder.
func TestCmdHoverWithCards(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	s.Panes[0].Tmux = "board:3"
	dir := t.TempDir()
	s.Panes[0].Dir = dir
	shotPath, pasted := filepath.Join(dir, "shot.png"), filepath.Join(dir, "paste-1.png")
	for _, p := range []string{shotPath, pasted} {
		if err := os.WriteFile(p, pngOf(60, 30), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	a.marks = map[string]map[string]string{"a": {"[Image #5]": pasted}}
	tt := ui.NewTester(a.view, 1100, 900)
	tt.Frame()
	_, rows := term.Size()
	term.Feed([]byte("\x1b[?1049h\x1b[H\x1b[2J\x1b[?25l\x1b[?1003h\x1b[?1006h" + "saved shot.png\r\n\r\n> see [Image #5]\r\n\r\ndone" +
		"\x1b[" + itoa(rows) + ";1HBOARD 1:cto"))
	tt.Frame()
	tt.Frame()
	for k, th := range a.thumbs {
		th.busy, th.checked, th.bm, th.path = false, time.Now(), thumbBitmap(pngOf(60, 30), nil), shotPath
		if strings.HasSuffix(k, "paste-1.png") {
			th.path = pasted
		}
	}
	tt.Frame()
	tt.Frame()
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 2 {
		t.Fatalf("gaps %+v", g.Gaps)
	}
	tb, _ := tt.Find("Terminal")
	hover := func(row, col int) {
		r := g.Cells(row, col, col+1)
		tt.HoldModifiers(0)
		tt.Move(tb.X+r.X+r.W/2, tb.Y+r.Y+r.H/2)
		tt.HoldModifiers(ui.Cmd)
		tt.Frame()
	}
	hover(0, 8)
	if link, isPath, _ := term.HoveredLink(); link != "shot.png" || !isPath {
		t.Errorf("Command over the path hovers %q, %v", link, isPath)
	}
	if a.peek.path != shotPath {
		t.Errorf("Command over the path previews %q, want %q", a.peek.path, shotPath)
	}
	hover(2, 9)
	if a.peek.path != pasted {
		t.Errorf("Command over the placeholder previews %q, want %q", a.peek.path, pasted)
	}
	// Over the card, Command previews it and a click opens it large.
	c1, ok := tt.Find(locales.ImageOpenThumb("shot.png"))
	if !ok {
		t.Fatal("no card")
	}
	tt.HoldModifiers(0)
	tt.Move(c1.X+c1.W/2, c1.Y+c1.H/2)
	tt.HoldModifiers(ui.Cmd)
	tt.Frame()
	if a.peek.path != shotPath {
		t.Errorf("Command over the card previews %q", a.peek.path)
	}
	// Over the room's blank beside the card, no path shows, nor previews.
	tt.HoldModifiers(0)
	tt.Move(c1.X+c1.W+40, c1.Y+c1.H/2)
	tt.Frame()
	tt.HoldModifiers(ui.Cmd)
	tt.Frame()
	if link, _, _ := term.HoveredLink(); link != "" || a.peek.path != "" {
		t.Errorf("Command over a card's room hovers %q, previews %q", link, a.peek.path)
	}
	tt.HoldModifiers(0)
	tt.Frame()
	tt.ClickAt(c1.X+c1.W/2, c1.Y+c1.H/2)
	tt.Frame()
	tt.Frame()
	if a.lightbox == nil {
		t.Error("a click on the card did not open it")
	}
}

// A file whose path shows on two lines, as a message naming it and the
// line Claude Code prints for it, gets one card, under the first.
func TestCardOncePerFile(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	a.st.Sessions[0].Panes[0].Dir = dir
	if err := os.Mkdir(filepath.Join(dir, "shots"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "shots", "real.png")
	if err := os.WriteFile(p, pngOf(60, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 900)
	tt.Frame()
	term.Feed([]byte("* Your screen: shots/real.png\r\n\r\n  > [image] shots/real.png (211.7KB)\r\n\r\ndone\r\n"))
	tt.Frame()
	tt.Frame()
	for _, th := range a.thumbs {
		th.busy, th.checked, th.bm, th.path = false, time.Now(), thumbBitmap(pngOf(60, 30), nil), p
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "card-once-per-file")
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 0 {
		t.Errorf("rooms under %+v, want row 0 only", g.Gaps)
	}
	if n := len(a.cards["a"]); n != 1 {
		t.Errorf("%d cards", n)
	}
}

// cardsTerm is a pane's terminal in a tester h tall, its screen fed with
// text once shown, and every image read as a 60 by 30 picture.
func cardsTerm(t *testing.T, a *App, h int, text string) (*ui.Tester, *terminal.Terminal) {
	t.Helper()
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, h)
	tt.Frame()
	term.Feed([]byte(text))
	tt.Frame()
	tt.Frame()
	readAll(a)
	tt.Frame()
	tt.Frame()
	return tt, term
}

// readAll lands every thumbnail asked for as a 60 by 30 picture of the file.
func readAll(a *App) {
	for k, th := range a.thumbs {
		_, link, _ := strings.Cut(k[strings.Index(k, "\x00")+1:], "\x00")
		th.busy, th.checked, th.bm, th.path = false, time.Now(), thumbBitmap(pngOf(60, 30), nil), link
	}
}

// Claude Code labels the link under the mouse with its text in the row
// above: the label is no path of its own, and the card stays.
func TestCardsIgnoreHoverLabel(t *testing.T) {
	a := testApp(t)
	tt, term := cardsTerm(t, a, 1000, "\x1b[?25lsaved it\r\n\r\n  > [image] /p/real.png (211.7KB)\r\n\r\ndone")
	_, g0 := term.ScreenPaths()
	if len(g0.Gaps) != 1 || g0.Gaps[0].Row != 2 {
		t.Fatalf("rooms %+v, want under row 2", g0.Gaps)
	}
	// The label: from the path's column, a cell of padding each side.
	term.Feed([]byte("\x1b[2;12H\x1b[7m /p/real.png \x1b[0m"))
	tt.Frame()
	tt.Frame()
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 2 || g.Gaps[0].Height != g0.Gaps[0].Height {
		t.Errorf("with the label, rooms %+v, want %+v", g.Gaps, g0.Gaps)
	}
}

// A path that names no image gets no room: rows never move for it.
func TestCardsNoRoomUntilRead(t *testing.T) {
	a := testApp(t)
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 900)
	tt.Frame()
	term.Feed([]byte("see missing.png here\r\n"))
	for range 3 {
		tt.Frame()
		if _, g := term.ScreenPaths(); len(g.Gaps) != 0 {
			t.Fatalf("room %+v before the image is read", g.Gaps)
		}
	}
	for _, th := range a.thumbs {
		th.busy, th.checked, th.none = false, time.Now(), true
	}
	tt.Frame()
	if _, g := term.ScreenPaths(); len(g.Gaps) != 0 {
		t.Errorf("room %+v for no image", g.Gaps)
	}
}

// In a short pane the newest line's card stays at least three quarters
// of its size, older lines going without, rather than all going small.
func TestCardsStayLargeInShortPane(t *testing.T) {
	a := testApp(t)
	_, term := cardsTerm(t, a, 640, "\x1b[?25lone /p/a.png\r\n\r\ntwo /p/b.png\r\n\r\nthree /p/c.png\r\n\r\ndone")
	_, g := term.ScreenPaths()
	if len(g.Gaps) == 0 {
		t.Fatal("no room")
	}
	last := g.Gaps[len(g.Gaps)-1]
	w := float32(g.Cols) * g.CellW
	_, want := cardSize(2, 1, 0.75, w)
	if last.Path != "/p/c.png" || last.Height < want {
		t.Errorf("newest room %+v, want /p/c.png at least %v tall", last, want)
	}
}

// A tmux window split into panes gets no cards: a room spans them all.
func TestCardsNoneInSplitTmux(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	s.Panes[0].Tmux = "%7"
	h := a.hostOf(s.Panes[0].ID)
	h.tmux = []proto.TmuxWindow{{Session: "board", Index: 3, Pane: "%7", Panes: 2}}
	_, term := cardsTerm(t, a, 900, "see /p/a.png\r\n")
	if _, g := term.ScreenPaths(); len(g.Gaps) != 0 {
		t.Errorf("rooms %+v in a split tmux window", g.Gaps)
	}
	h.tmux[0].Panes = 1
	if a.hostOf(s.Panes[0].ID).tmuxSplit(&s.Panes[0]) {
		t.Error("tmuxSplit wrong for one pane")
	}
}

// The placeholders' images are saved, and show again after a start.
func TestMarksSaved(t *testing.T) {
	a := testApp(t)
	a.marks = map[string]map[string]string{"a": {"[Image #3]": "/p/x.png"}}
	a.saveMarks("a")
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(marksPath()); err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	b := &App{}
	b.loadMarks()
	if got := b.marks["a"]["[Image #3]"]; got != "/p/x.png" {
		t.Errorf("loaded %q, want /p/x.png", got)
	}
}

// A file named relative on one line and absolute on another gets one card.
func TestCardOncePerFileTwoWays(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	a.st.Sessions[0].Panes[0].Dir = dir
	p := filepath.Join(dir, "real.png")
	if err := os.WriteFile(p, pngOf(60, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	tt, term := cardsTerm(t, a, 1400, "\x1b[?25lsee real.png\r\n\r\n  > [image] "+p+"\r\n\r\ndone")
	for k, th := range a.thumbs {
		th.path = p
		_ = k
	}
	tt.Frame()
	tt.Frame()
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 0 {
		t.Errorf("rooms %+v, want under row 0 only", g.Gaps)
	}
}

// Two image lines in a middling pane both keep cards, at half size if
// need be, rather than the older going without.
func TestCardsTwoLinesMidPane(t *testing.T) {
	a := testApp(t)
	_, term := cardsTerm(t, a, 900, "\x1b[?25lone /p/a.png\r\n\r\ntwo /p/b.png\r\n\r\ndone")
	if _, g := term.ScreenPaths(); len(g.Gaps) != 2 {
		t.Errorf("rooms %+v, want both lines", g.Gaps)
	}
}
