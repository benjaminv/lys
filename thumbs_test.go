package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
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
	// Hints at the line's right end, two rows tall over the blank row
	// under it, moving no row.
	_, g := term.ScreenPaths()
	tb, _ := tt.Find("Terminal")
	at := func(r ui.Rect) ui.Rect { r.X, r.Y = r.X+tb.X, r.Y+tb.Y; return r }
	row0, next, right := at(g.Cells(0, 0, 1)), at(g.Cells(2, 0, 1)), at(g.Cells(0, g.Cols, g.Cols))
	if a1.Y < row0.Y || a1.Y+a1.H > next.Y || a1.H < row0.H || right.X-(a2.X+a2.W) > hintPad+0.5 || len(g.Gaps) != 0 {
		t.Errorf("shot.png's hint at %+v, tight.png's %+v, the line at %+v, next at %+v, right end %v, gaps %v", a1, a2, row0, next, right.X, g.Gaps)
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
	rects, h := flowCards([][2]float32{{288, 144}, {288, 144}, {285, 192}, {258, 190}}, 900, imgPad)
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
	term.Feed([]byte("\r\n\r\n\r\n\r\n\r\n\r\n\r\n\r\n\r\n> testing screenshot [Image #3]\r\n  ⎿  [Image #3]\r\n\r\n  Ran 1 shell command\r\n"))
	a.terms["a"] = &termEntry{term: term}
	a.marks = map[string]map[string]string{"a": {"[Image #3]": path}}
	tt := ui.NewTester(a.view, 1100, 640)
	tt.Frame()
	tt.Frame()
	if len(a.thumbs) != 1 {
		t.Fatalf("thumbnails asked for %d images, want 1: %v", len(a.thumbs), a.thumbs)
	}
	for _, th := range a.thumbs {
		th.busy, th.checked, th.path, th.bm = false, time.Now(), path, pic(2, 1)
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
		th.busy, th.checked, th.bm = false, time.Now(), pic(2, 1)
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

// Only the lowest images on a screen are read, thumbsShown of them: a
// listing of many reads those of the lowest lines, not all of them.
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
	most := thumbsShown
	if n := len(a.thumbs); n == 0 || n > most {
		t.Errorf("read %d images of %d lines, want at most %d", n, rows, most)
	}
}

// On the alternate screen a pane's program lays out its own screen: no
// cards; but tmux shows its panes there, which get them while a coding
// agent runs, not an editor or a pager.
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
	for _, c := range []struct{ tmux, agent string }{{"", ""}, {"board:3", ""}, {"board:3", "claude"}} {
		tmux := c.tmux
		s.Panes[0].Tmux, s.Panes[0].Agent = c.tmux, c.agent
		tt.Frame()
		tt.Frame()
		for _, th := range a.thumbs {
			th.busy, th.checked, th.path, th.bm = false, time.Now(), filepath.Join(dir, "shot.png"), pic(2, 1)
		}
		tt.Frame()
		tt.Frame()
		_, ok := tt.Find(locales.ImageOpenThumb("shot.png"))
		if ok != (tmux != "" && c.agent != "") {
			t.Errorf("tmux %q, agent %q: a card shows %v", tmux, c.agent, ok)
		}
	}
}

// Four images pasted one after another into Claude Code's input box, a
// blank line between, each get their placeholder and card, under tmux.
func TestFourPastesBind(t *testing.T) {
	a := testApp(t)
	s := &a.st.Sessions[0]
	s.Panes[0].Tmux, s.Panes[0].Agent = "board:3", "claude"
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
		th.busy, th.checked, th.bm = false, time.Now(), pic(2, 1)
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
	b.WriteString("  › [image] shot.png (1KB)\r\nlast line\r\n$ ")
	term.Feed([]byte(b.String()))
	tt.Frame()
	tt.Frame()
	for _, th := range a.thumbs {
		th.busy, th.checked, th.path, th.bm = false, time.Now(), filepath.Join(dir, "shot.png"), pic(2, 1)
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
		th.busy, th.checked, th.bm = false, time.Now(), pic(2, 1)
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
	s.Panes[0].Tmux, s.Panes[0].Agent = "board:3", "claude"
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
		th.busy, th.checked, th.bm, th.path = false, time.Now(), pic(2, 1), one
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
		rects, _ := flowCards([][2]float32{{w, h}, {w, h}, {w, h}}, width, imgPad)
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
	b.WriteString("top\r\n  › [image] old.png (1KB)\r\n")
	for i := range rows - 5 {
		b.WriteString("line " + itoa(i) + "\r\n")
	}
	b.WriteString("  › [image] new.png (1KB)\r\n$ ")
	term.Feed([]byte(b.String()))
	tt.Frame()
	tt.Frame()
	for k, th := range a.thumbs {
		n := "new.png"
		if strings.HasSuffix(k, "old.png") {
			n = "old.png"
		}
		th.busy, th.checked, th.path, th.bm = false, time.Now(), filepath.Join(dir, n), pic(1, 2)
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
	s.Panes[0].Tmux, s.Panes[0].Agent = "board:3", "claude"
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
		th.busy, th.checked, th.bm, th.path = false, time.Now(), pic(2, 1), shotPath
		if strings.HasSuffix(k, "paste-1.png") {
			th.path = pasted
		}
	}
	tt.Frame()
	tt.Frame()
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 {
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
	// Over the room's blank beside a card, no path shows, nor previews.
	c2, ok := tt.Find(locales.ImageOpenThumb("paste-1.png"))
	if !ok {
		t.Fatal("no preview")
	}
	tt.HoldModifiers(0)
	tt.Move(c2.X+c2.W+40, c2.Y+c2.H/2)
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
// line Claude Code prints sending it: a hint on the first, the sent image
// large under the second, and one card in the slider.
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
		th.busy, th.checked, th.bm, th.path = false, time.Now(), pic(2, 1), p
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "card-once-per-file")
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 2 {
		t.Errorf("rooms under %+v, want row 2 only", g.Gaps)
	}
	if n := len(a.cards["a"]); n != 1 {
		t.Errorf("%d cards", n)
	}
}

// cardsTerm is a pane's terminal in a tester h tall, its screen fed with
// text once shown, and every image read as a 60 by 30 picture.
func cardsTerm(t *testing.T, a *App, h int, text string) (*ui.Tester, *terminal.Terminal) {
	t.Helper()
	return cardsTermW(t, a, 1100, h, text)
}

// cardsTermW is cardsTerm in a tester w wide.
func cardsTermW(t *testing.T, a *App, w, h int, text string) (*ui.Tester, *terminal.Terminal) {
	t.Helper()
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, w, h)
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
		dir, link, _ := strings.Cut(k[strings.Index(k, "\x00")+1:], "\x00")
		if !filepath.IsAbs(link) && dir != "" {
			link = filepath.Join(dir, link)
		}
		th.busy, th.checked, th.bm, th.path = false, time.Now(), pic(2, 1), link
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
	// The sent path wraps onto row 3; its room goes under it.
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 3 {
		t.Errorf("rooms %+v, want under row 3 only", g.Gaps)
	}
	if len(a.cards["a"]) != 1 {
		t.Errorf("slider cards %+v, want one", a.cards["a"])
	}
}

// Two image lines in a middling pane both keep cards, at half size if
// need be, rather than the older going without.
func TestCardsTwoLinesMidPane(t *testing.T) {
	a := testApp(t)
	_, term := cardsTerm(t, a, 900, "\x1b[?25l  › [image] /p/a.png (1KB)\r\n\r\n  › [image] /p/b.png (1KB)\r\n\r\ndone")
	if _, g := term.ScreenPaths(); len(g.Gaps) != 2 {
		t.Errorf("rooms %+v, want both lines", g.Gaps)
	}
}

// fullLine is text run on to a row's last column but one, leaving no
// room for a hint.
func fullLine(cols int, text string) string {
	return text + " " + strings.Repeat("x", cols-len(text)-2)
}

// pics keeps the test pictures: screenshot-sized, as cards show them.
var pics = map[[2]int]*ui.Bitmap{}

// pic is a thumbnail of a picture w by h in shape, 1600 on its longer side.
func pic(w, h int) *ui.Bitmap {
	k := [2]int{w, h}
	if pics[k] == nil {
		f := 1600 / max(w, h)
		pics[k] = thumbBitmap(pngOf(w*f, h*f), nil)
	}
	return pics[k]
}

// groupScreen is a sent message of Claude Code's with a placeholder on each
// of lines, its block of repeats under it, and the input box below.
func groupScreen(lines ...string) string {
	var b strings.Builder
	b.WriteString("\x1b[?25l● done\r\n\r\n")
	for i, l := range lines {
		if i == 0 {
			b.WriteString("> " + l + "\r\n")
		} else {
			b.WriteString("  " + l + "\r\n")
		}
	}
	for _, m := range imageMark.FindAllString(strings.Join(lines, " "), -1) {
		b.WriteString("  ⎿  " + m + "\r\n")
	}
	b.WriteString("\r\n● Working on it\r\n\r\n──────\r\n> \r\n──────\r\n  auto mode on")
	return b.String()
}

// marksApp binds placeholders #1 up to #n to files of the test's folder.
func marksApp(t *testing.T, n int) (*App, []string) {
	a := testApp(t)
	dir := t.TempDir()
	a.st.Sessions[0].Panes[0].Dir = dir
	a.marks = map[string]map[string]string{"a": {}}
	var ps []string
	for i := 1; i <= n; i++ {
		p := filepath.Join(dir, "paste-"+itoa(i)+".png")
		if err := os.WriteFile(p, pngOf(8, 4), 0o600); err != nil {
			t.Fatal(err)
		}
		a.marks["a"]["[Image #"+itoa(i)+"]"] = p
		ps = append(ps, p)
	}
	return a, ps
}

// A sent message's images show large, side by side, in one room under its
// last line, at the several-image size, as Claude's app shows a prompt's;
// neither its lines nor the repeats get rooms of their own.
func TestGroupUnderMessage(t *testing.T) {
	a, _ := marksApp(t, 2)
	tt, term := cardsTerm(t, a, 1400, groupScreen("[Image #1] test again.", "[Image #2] no image rendered."))
	shot(t, tt, "group-two")
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 3 {
		t.Fatalf("rooms %+v, want one under row 3, the message's last line", g.Gaps)
	}
	// It moves with the block's first repeat as output scrolls.
	if gp := g.Gaps[0]; gp.Path != "[Image #1]" || gp.PathRow != 4 || gp.PathCol != 5 {
		t.Errorf("the room goes with %q at %d:%d, want the first repeat at 4:5", gp.Path, gp.PathRow, gp.PathCol)
	}
	c1, ok1 := tt.Find(locales.ImageOpenThumb("paste-1.png"))
	c2, ok2 := tt.Find(locales.ImageOpenThumb("paste-2.png"))
	if !ok1 || !ok2 {
		t.Fatal("a card is missing")
	}
	if c1.Y+c1.H != c2.Y+c2.H || c2.X <= c1.X || c1.W != c2.W || c1.W != 2*c1.H || c1.W > cardW {
		t.Errorf("cards %+v, %+v: want side by side, each within 288 × 192 in a 2:1 shape", c1, c2)
	}
	if len(a.cards["a"]) != 2 || a.cards["a"][0].path != filepath.Join(a.st.Sessions[0].Panes[0].Dir, "paste-1.png") {
		t.Errorf("slider cards %+v", a.cards["a"])
	}
}

// A message with one image shows it up to 384 tall.
func TestGroupOfOne(t *testing.T) {
	a, _ := marksApp(t, 1)
	a.thumbs = nil
	tt, _ := cardsTerm(t, a, 1400, groupScreen("look at this [Image #1]"))
	for _, th := range a.thumbs {
		th.bm = pic(1, 1)
	}
	tt.Frame()
	tt.Frame()
	c, ok := tt.Find(locales.ImageOpenThumb("paste-1.png"))
	if !ok || c.H != 384 || c.W != 384 {
		t.Errorf("the card %+v, %v: want 384 × 384 for a square picture", c, ok)
	}
}

// A placeholder not sent, in the input box, shows a small preview.
func TestUnsentPreview(t *testing.T) {
	a, _ := marksApp(t, 1)
	tt, term := cardsTerm(t, a, 1400, "\x1b[?25l● done\r\n\r\n──────\r\n> [Image #1] typing\r\n──────\r\n  auto mode on")
	c, ok := tt.Find(locales.ImageOpenThumb("paste-1.png"))
	_, g := term.ScreenPaths()
	if !ok || c.H != previewRows*g.CellH-2*previewPad {
		t.Errorf("the preview %+v, %v", c, ok)
	}
	if len(g.Gaps) != 1 || g.Gaps[0].Height != previewRows*g.CellH {
		t.Errorf("rooms %+v, want one of %d rows", g.Gaps, previewRows)
	}
}

// A path to a file a message shows, as Claude reading a pasted image, gets
// its hint; the message keeps its large card, and the slider one.
func TestHintBesideMessage(t *testing.T) {
	a, _ := marksApp(t, 1)
	tt, term := cardsTerm(t, a, 1400, "● Read(paste-1.png)\r\n\r\n"+groupScreen("see [Image #1]"))
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row == 0 || g.Gaps[0].Height < 100 {
		t.Errorf("rooms %+v, want the message's only", g.Gaps)
	}
	if c, ok := tt.Find(locales.ImageOpenThumb("paste-1.png")); !ok || c.H > 2*g.CellH {
		t.Errorf("the hint %+v, %v", c, ok)
	}
	if len(a.cards["a"]) != 1 {
		t.Errorf("slider cards %+v", a.cards["a"])
	}
}

// A group opens once each image is read or will not be, sized by those
// read; a preview opens once its file is found, empty until read.
func TestGroupWaitsPreviewOpensFound(t *testing.T) {
	a, ps := marksApp(t, 2)
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1100, 1400)
	tt.Frame()
	cols, _ := term.Size()
	term.Feed([]byte(fullLine(cols, "see shot.png") + "\r\n\r\n" + groupScreen("one [Image #1]", "two [Image #2]")))
	tt.Frame()
	tt.Frame()
	key := func(link string) *thumb { return a.thumbs[thumbKey(a.hostOf("a"), a.workDir("a"), link)] }
	one, two, shot := key(ps[0]), key(ps[1]), key("shot.png")
	if one == nil || two == nil || shot == nil {
		t.Fatalf("not read: %v", a.thumbs)
	}
	one.busy, one.bm, one.path = false, pic(2, 1), ps[0]
	shot.path = "/p/shot.png" // found, not read
	tt.Frame()
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 0 {
		t.Fatalf("rooms %+v, want the found preview's only while #2 is read", g.Gaps)
	}
	two.busy, two.bad, two.path = false, true, ps[1]
	tt.Frame()
	_, g = term.ScreenPaths()
	if len(g.Gaps) != 2 {
		t.Fatalf("rooms %+v, want the preview's and the message's", g.Gaps)
	}
	if c, ok := tt.Find(locales.ImageOpenThumb("paste-1.png")); !ok || c.W != 2*c.H || c.H <= cardH {
		t.Errorf("the one image read shows %+v, %v: want the one-image size", c, ok)
	}
	if len(a.cards["a"]) != 1 {
		t.Errorf("slider cards %+v, want the one read", a.cards["a"])
	}
}

// A block of repeats the pane's top cuts may show fewer images than the
// message has: the several-image size.
func TestGroupCutAtTop(t *testing.T) {
	a, _ := marksApp(t, 1)
	tt, term := cardsTerm(t, a, 1400, "\x1b[?25l  ⎿  [Image #1]\r\n\r\n● done\r\n")
	_, g := term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 0 {
		t.Fatalf("rooms %+v, want under the block", g.Gaps)
	}
	if c, ok := tt.Find(locales.ImageOpenThumb("paste-1.png")); !ok || c.H > cardH {
		t.Errorf("the card %+v, %v: want the several-image size", c, ok)
	}
}

// With more than half the pane can hold, previews keep their rooms and the
// messages' cards shrink together; none goes without while one fits.
func TestGroupsShrinkTogether(t *testing.T) {
	a, _ := marksApp(t, 3)
	screen := groupScreen("first [Image #1]") + "\r\n" + groupScreen("second [Image #2]") + "\r\n" + groupScreen("third [Image #3]")
	tt, term := cardsTerm(t, a, 900, screen)
	shot(t, tt, "groups-shrink")
	_, g := term.ScreenPaths()
	var hs []float32
	for i := 1; i <= 3; i++ {
		if c, ok := tt.Find(locales.ImageOpenThumb("paste-" + itoa(i) + ".png")); ok {
			hs = append(hs, c.H)
		}
	}
	// The top message's line may not move out of view: it goes without,
	// and shrinks neither of the others below what they fit at.
	if len(hs) != 2 {
		t.Fatalf("%d cards of 3 show; rooms %+v", len(hs), g.Gaps)
	}
	if _, ok := tt.Find(locales.ImageOpenThumb("paste-3.png")); !ok {
		t.Error("the newest message has no card")
	}
	for _, h := range hs {
		if h != hs[0] {
			t.Errorf("cards %v: want one scale", hs)
		}
	}
	if hs[0] >= 384 {
		t.Errorf("cards %v tall: want shrunk to fit", hs)
	}
}

// A paste into the input box, below a sent message with cards, as on
// Ben's screen: the placeholder binds and shows its preview at once.
func TestPasteBelowGroupShowsPreview(t *testing.T) {
	a, ps := marksApp(t, 3)
	delete(a.marks["a"], "[Image #3]")
	s := &a.st.Sessions[0]
	s.Panes[0].Tmux, s.Panes[0].Agent = "board:3", "claude"
	term, err := terminal.New(terminal.Options{Conn: idleConn{make(chan struct{})}, OpenLink: func(link string) bool { return a.openLink("a", link) }, ScreenMarks: imageMark})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	a.terms["a"] = &termEntry{term: term}
	tt := ui.NewTester(a.view, 1400, 1800)
	tt.Frame()
	_, rows := term.Size()
	sent := groupScreen("[Image #1] test again.", "[Image #2] no image rendered.")
	screen := func(input string) string {
		body := sent
		body = strings.Replace(body, "> \r\n", "> "+input+"\r\n", 1)
		return "\x1b[?1049h\x1b[H\x1b[2J\x1b[?25l" + strings.Repeat("\r\n", rows-16) + body + "\x1b[" + itoa(rows) + ";1HBOARD 3:kero"
	}
	term.Feed([]byte(screen("")))
	tt.Frame()
	tt.Frame()
	readAll(a)
	tt.Frame()
	a.notePaste("a", []string{ps[2]})
	tt.Frame()
	term.Feed([]byte(screen("[Image #3] typing")))
	tt.Frame()
	tt.Frame()
	if a.marks["a"]["[Image #3]"] != ps[2] {
		t.Fatalf("#3 bound to %q", a.marks["a"]["[Image #3]"])
	}
	readAll(a)
	tt.Frame()
	tt.Frame()
	shot(t, tt, "paste-below-group")
	c, ok := tt.Find(locales.ImageOpenThumb("paste-3.png"))
	_, g := term.ScreenPaths()
	if !ok || c.H > previewRows*g.CellH {
		t.Errorf("the input's preview %+v, %v; rooms %+v", c, ok, g.Gaps)
	}
	for _, n := range []string{"paste-1.png", "paste-2.png"} {
		if c, ok := tt.Find(locales.ImageOpenThumb(n)); !ok || c.H <= previewRows*g.CellH {
			t.Errorf("the message's card %s %+v, %v", n, c, ok)
		}
	}
}

// An image Claude sent shows large under its line, no wider than cardSent,
// as Claude's app shows it; several sent one after another show together,
// side by side, in one room under the last.
func TestSentImages(t *testing.T) {
	a := testApp(t)
	a.thumbs = nil
	tt, term := cardsTermW(t, a, 2200, 1400, "\x1b[?25l● Here it is\r\n\r\n  › [image] /p/wide.png (444.8KB)\r\n\r\ndone")
	for _, th := range a.thumbs {
		th.bm = pic(26, 10)
	}
	tt.Frame()
	tt.Frame()
	shot(t, tt, "sent-wide")
	_, g := term.ScreenPaths()
	c, ok := tt.Find(locales.ImageOpenThumb("wide.png"))
	if width := float32(g.Cols) * g.CellW; !ok || width <= cardSent || c.W != cardSent || math.Abs(float64(c.H-cardSent/2.6)) > 0.5 {
		t.Errorf("the sent card %+v, %v, in a pane %v wide: want %v wide at most", c, ok, width, cardSent)
	}
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 2 {
		t.Errorf("rooms %+v, want under row 2", g.Gaps)
	}

	b := testApp(t)
	tt, term = cardsTerm(t, b, 1400, "\x1b[?25l● Two shots\r\n\r\n  › [image] /p/a.png (1KB)\r\n  › [image] /p/b.png (1KB)\r\n\r\ndone")
	_, g = term.ScreenPaths()
	if len(g.Gaps) != 1 || g.Gaps[0].Row != 3 {
		t.Errorf("rooms %+v, want one under row 3", g.Gaps)
	}
	c1, ok1 := tt.Find(locales.ImageOpenThumb("a.png"))
	c2, ok2 := tt.Find(locales.ImageOpenThumb("b.png"))
	if !ok1 || !ok2 || c1.Y+c1.H != c2.Y+c2.H || c2.X <= c1.X || c1.W > cardW || c1.H > cardH {
		t.Errorf("cards %+v, %+v: want side by side, each within 288 × 192", c1, c2)
	}
}

// A path a program printed, as Claude reading an image, shows a hint at
// its line's right end, moving no row: two rows tall over a blank row, one
// over a row with text there or a room under its row, and a preview room
// where its own row has no blank there.
func TestHints(t *testing.T) {
	n := 0
	hint := func(text string) (ui.Rect, bool, terminal.ScreenGrid, *App) {
		n++
		a, _ := marksApp(t, 1)
		tt, term := cardsTerm(t, a, 1000, text)
		c, ok := tt.Find(locales.ImageOpenThumb("shot.png"))
		shot(t, tt, "hint-"+itoa(n))
		_, g := term.ScreenPaths()
		tb, _ := tt.Find("Terminal")
		c.X, c.Y = c.X-tb.X, c.Y-tb.Y
		return c, ok, g, a
	}
	c, ok, g, a := hint("\x1b[?25l● Read(/p/shot.png)\r\n  ⎿  Read image (1.2MB)\r\n\r\ndone")
	row := g.Cells(0, 0, g.Cols)
	if !ok || len(g.Gaps) != 0 || c.H != 2*g.CellH-2*hintPad || c.Y != row.Y+hintPad || row.X+row.W-(c.X+c.W) != hintPad {
		t.Errorf("the hint %+v, %v, rooms %+v: want %v tall at the right end of %+v", c, ok, g.Gaps, 2*g.CellH-2*hintPad, row)
	}
	if len(a.cards["a"]) != 1 {
		t.Errorf("slider cards %+v", a.cards["a"])
	}
	cols := g.Cols
	c, ok, g, _ = hint("\x1b[?25l● Read(/p/shot.png)\r\n" + fullLine(cols, "  ⎿  Read image") + "\r\n\r\ndone")
	if !ok || len(g.Gaps) != 0 || c.H != g.CellH-2*hintPad {
		t.Errorf("over a full row, the hint %+v, %v, rooms %+v: want one row tall", c, ok, g.Gaps)
	}
	c, ok, g, _ = hint("\x1b[?25l> [Image #1] and /p/shot.png\r\n\r\ndone")
	if !ok || len(g.Gaps) != 1 || c.H != g.CellH-2*hintPad {
		t.Errorf("over a room, the hint %+v, %v, rooms %+v: want one row tall", c, ok, g.Gaps)
	}
	c, ok, g, _ = hint("\x1b[?25l" + fullLine(cols, "● Read(/p/shot.png)") + "\r\n\r\ndone")
	if !ok || len(g.Gaps) != 1 || g.Gaps[0].Height != previewRows*g.CellH {
		t.Errorf("on a full row, the preview %+v, %v, rooms %+v: want a preview room", c, ok, g.Gaps)
	}
}

// A path being typed, on the cursor's line, shows nothing; once the line
// is done and the cursor leaves it, its hint shows.
func TestNoHintWhileTyping(t *testing.T) {
	a := testApp(t)
	tt, term := cardsTerm(t, a, 1000, "$ open /p/shot.png")
	if _, ok := tt.Find(locales.ImageOpenThumb("shot.png")); ok {
		t.Error("a hint on the line being typed")
	}
	if _, g := term.ScreenPaths(); len(g.Gaps) != 0 {
		t.Errorf("rooms %+v on the line being typed", g.Gaps)
	}
	term.Feed([]byte("\r\n$ "))
	tt.Frame()
	tt.Frame()
	readAll(a)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(locales.ImageOpenThumb("shot.png")); !ok {
		t.Error("no hint once the line is done")
	}
}

// Over thumbBudget, the thumbnails shown longest ago go, not those shown
// just now.
func TestPruneThumbsByBytes(t *testing.T) {
	a := testApp(t)
	a.thumbs = map[string]*thumb{}
	bm := pic(2, 1) // 1600 × 800, 5 MB
	n := thumbBudget/(4*1600*800) + 8
	for i := range n {
		a.thumbs["k"+itoa(i)] = &thumb{bm: bm, used: time.Now().Add(-time.Duration(n-i) * time.Second)}
	}
	a.thumbs["now"] = &thumb{bm: bm, used: time.Now()}
	a.pruneThumbs()
	total := 0
	for _, th := range a.thumbs {
		w, h := th.bm.Size()
		total += 4 * w * h
	}
	if total > thumbBudget || a.thumbs["now"] == nil || a.thumbs["k"+itoa(n-1)] == nil || a.thumbs["k0"] != nil {
		t.Errorf("%d bytes kept of %d, now kept %v, newest kept %v, oldest kept %v", total, thumbBudget, a.thumbs["now"] != nil, a.thumbs["k"+itoa(n-1)] != nil, a.thumbs["k0"] != nil)
	}
}

// The wheel over a card scrolls the pane under it, as over its text.
func TestWheelOverCard(t *testing.T) {
	a := testApp(t)
	var b strings.Builder
	for i := range 120 {
		b.WriteString("line " + itoa(i) + "\r\n")
	}
	b.WriteString("  › [image] /p/shot.png (1KB)\r\n\r\n$ ")
	tt, term := cardsTerm(t, a, 1000, b.String())
	c, ok := tt.Find(locales.ImageOpenThumb("shot.png"))
	if !ok {
		t.Fatal("no card")
	}
	row := func() int {
		ps, _ := term.ScreenPaths()
		for _, p := range ps {
			if p.Path == "/p/shot.png" {
				return p.Row
			}
		}
		return -1
	}
	before := row()
	tt.Wheel(c.X+c.W/2, c.Y+c.H/2, 0, -300)
	tt.Frame()
	tt.Frame()
	if after := row(); after == before {
		t.Errorf("the path stays on row %d after the wheel over its card", before)
	}
}

// Hints on lines one under another are one row tall each, not covering
// each other.
func TestHintsOneUnderAnother(t *testing.T) {
	a := testApp(t)
	tt, _ := cardsTerm(t, a, 1000, "\x1b[?25l/p/a.png\r\n/p/b.png\r\n/p/c.png\r\n\r\ndone")
	var rs []ui.Rect
	for _, n := range []string{"a.png", "b.png", "c.png"} {
		r, ok := tt.Find(locales.ImageOpenThumb(n))
		if !ok {
			t.Fatalf("no hint for %s", n)
		}
		rs = append(rs, r)
	}
	if rs[0].Y+rs[0].H > rs[1].Y || rs[1].Y+rs[1].H > rs[2].Y {
		t.Errorf("hints overlap: %+v", rs)
	}
}
