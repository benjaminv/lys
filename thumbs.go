package main

import (
	"bytes"
	"encoding/json"
	"image"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"kero/internal/proto"
	"kero/locales"
)

// thumb is the thumbnail of an image a path printed in a pane names, which
// shows beside the path: its file, found and read again every few seconds
// while a pane shows the path with room for it, decoded small once it
// changed.
type thumb struct {
	path    string // the file, on its host; "" until found
	bm      *ui.Bitmap
	size    int64
	mod     int64 // Unix nanoseconds; 0 from an older kerod
	none    bool  // no such image, or one that doesn't decode
	busy    bool
	checked time.Time
	used    time.Time
}

const (
	thumbPixels  = 1600     // a thumbnail's longer side, in pixels: a card's, at 2x
	thumbBytes   = 16 << 20 // the largest file of this machine read for one
	thumbRemote  = 16 << 20 // of a host, whose reply shares its connection
	thumbRecheck = 3 * time.Second
	thumbLoads   = 3        // files read for thumbnails at once
	maxPixels    = 64 << 20 // the most pixels an image decodes with
)

// thumbSlots bounds the files read and decoded for thumbnails at once.
var thumbSlots = make(chan struct{}, thumbLoads)

// thumbKey keys a path printed in a pane: as its host, from the directory
// the pane's program runs in, finds it.
func thumbKey(h *host, dir, link string) string { return h.name + "\x00" + dir + "\x00" + link }

// thumbFor is the thumbnail of the image a path printed in a pane names,
// found and read on a goroutine as it first shows and every few seconds.
func (a *App) thumbFor(h *host, paneID, link string) *thumb {
	dir := a.workDir(paneID)
	key := thumbKey(h, dir, link)
	if a.thumbs == nil {
		a.thumbs = map[string]*thumb{}
	}
	th := a.thumbs[key]
	if th == nil {
		a.pruneThumbs()
		th = &thumb{}
		a.thumbs[key] = th
	}
	now := time.Now()
	th.used = now
	if th.busy || now.Sub(th.checked) < thumbRecheck {
		return th
	}
	cl := h.cl
	if h.remote() && cl == nil {
		th.checked = now // asked again when it connects
		return th
	}
	th.busy = true
	had, size, mod := th.bm != nil, th.size, th.mod
	// same tells a file that did not change: by its time, else (from an
	// older kerod) by its size.
	same := func(st int64, m int64) bool { return had && st == size && m == mod }
	// done lands what the goroutine found; failed tells that it could not
	// ask, which keeps what the thumbnail showed.
	done := func(path string, st, m int64, bm *ui.Bitmap, none, failed bool) {
		a.update(func() {
			th.busy, th.checked = false, time.Now()
			switch {
			case failed:
			case none:
				th.none, th.bm, th.path = true, nil, ""
			default:
				th.none, th.path, th.size, th.mod = false, path, st, m
				if bm != nil {
					th.bm = bm
				}
			}
		})
	}
	if !h.remote() {
		path := expandHome(lineSuffix.ReplaceAllString(link, ""))
		if !filepath.IsAbs(path) && dir != "" {
			path = filepath.Join(dir, path)
		}
		go func() {
			fi, err := os.Stat(path)
			if err != nil || fi.IsDir() || fi.Size() > thumbBytes {
				done("", 0, 0, nil, true, false)
				return
			}
			m := fi.ModTime().UnixNano()
			if same(fi.Size(), m) {
				done(path, size, mod, nil, false, false)
				return
			}
			thumbSlots <- struct{}{}
			data, err := os.ReadFile(path)
			bm := thumbBitmap(data, err)
			<-thumbSlots
			done(path, fi.Size(), m, bm, bm == nil, false)
		}()
		return th
	}
	path := lineSuffix.ReplaceAllString(link, "")
	go func() {
		var st proto.FSStat
		if err := cl.Call("fs.stat", proto.FSStatParams{Path: path, Base: dir}, &st); err != nil {
			done("", 0, 0, nil, false, true)
			return
		}
		if !st.Exists || st.Dir || st.Size > thumbRemote {
			done("", 0, 0, nil, true, false)
			return
		}
		if same(st.Size, st.Mod) {
			done(st.Path, size, mod, nil, false, false)
			return
		}
		thumbSlots <- struct{}{}
		var r proto.FSRead
		err := cl.Call("fs.read", proto.FSReadParams{Path: st.Path, Max: thumbRemote}, &r)
		<-thumbSlots
		if err != nil {
			done("", 0, 0, nil, false, true)
			return
		}
		bm := thumbBitmap(r.Data, nil)
		done(st.Path, st.Size, st.Mod, bm, bm == nil, false)
	}()
	return th
}

// tooManyPixels reports whether an image says it is larger than maxPixels,
// which decoding would take gigabytes for.
func tooManyPixels(data []byte) bool {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	return err != nil || int64(cfg.Width)*int64(cfg.Height) > maxPixels
}

// thumbBitmap decodes an image small, or nil.
func thumbBitmap(data []byte, err error) *ui.Bitmap {
	if err != nil || len(data) == 0 || tooManyPixels(data) {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil
	}
	if s := float64(thumbPixels) / float64(max(w, h)); s < 1 {
		w, h = max(1, int(float64(w)*s)), max(1, int(float64(h)*s))
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return ui.NewBitmap(dst)
}

// pruneThumbs forgets the thumbnails no pane showed for a minute, once
// there are many.
func (a *App) pruneThumbs() {
	if len(a.thumbs) < 32 {
		return
	}
	for k, th := range a.thumbs {
		if !th.busy && time.Since(th.used) > time.Minute {
			delete(a.thumbs, k)
		}
	}
}

// The cards of a line's images show in a room of their own under it, which
// the terminal makes (terminal.Gap), sized as Claude's apps show a
// message's images: one image up to cardOne DIPs tall, several each within
// cardW by cardH, side by side and wrapping, each in its own shape; up to
// three narrow to sit in one row of a narrow pane. A wide
// picture shows centred in a card at least cardMinH tall, or half its
// width when narrower. All scale down
// together, by cardScales, for what shows to fit in half the pane.
const (
	cardOne    = 384
	cardW      = 288
	cardH      = 192
	cardMinH   = 144
	cardNarrow = 120 // the least a card of several narrows to, to sit beside the others
	imgGap     = 8
	imgPad     = 8
	cardAspect = 4.0 / 3 // a picture's shape while it is read
)

var cardScales = []float32{1, 0.75, 0.5, 0.375}

// cardSize is the card of a picture of aspect (width over height), one of
// n on its line, at scale s, in a room width wide.
func cardSize(aspect float32, n int, s, width float32) (w, h float32) {
	maxW, maxH := width, cardOne*s
	if n > 1 {
		// Up to three side by side in a narrow pane, as long as each
		// stays cardNarrow wide.
		k := float32(min(n, 3))
		maxW, maxH = min(cardW*s, width, max((width-imgGap*(k-1))/k, cardNarrow)), cardH*s
	}
	if aspect <= 0 {
		aspect = cardAspect
	}
	w = min(maxW, max(aspect*maxH, 64*s))
	h = min(max(w/aspect, min(cardMinH*s, maxW/2)), maxH)
	return w, h
}

// flowCards places cards of sizes from the left of a room width wide,
// side by side and wrapping, each at the bottom of its row: their
// rectangles from the room's top left, and the height they take with
// imgPad above and below.
func flowCards(sizes [][2]float32, width float32) ([]ui.Rect, float32) {
	out := make([]ui.Rect, len(sizes))
	y := float32(imgPad)
	for i := 0; i < len(sizes); {
		j, x, rowH := i, float32(0), float32(0)
		for j < len(sizes) && (j == i || x+sizes[j][0] <= width+0.5) {
			out[j] = ui.Rect{X: x, W: sizes[j][0], H: sizes[j][1]}
			x += sizes[j][0] + imgGap
			rowH = max(rowH, sizes[j][1])
			j++
		}
		for k := i; k < j; k++ {
			out[k].Y = y + rowH - out[k].H
		}
		y += rowH + imgGap
		i = j
	}
	return out, y - imgGap + imgPad
}

// wholeRows rounds a height up to whole rows of cellH, so that no row shows
// cut at the pane's top.
func wholeRows(h, cellH float32) float32 {
	return float32(math.Ceil(float64(h/cellH-0.001))) * cellH
}

// mayShow reports whether a picture's card shows: once read, so that rows
// move once, by its own shape, and never for a path that is no image.
func mayShow(th *thumb) bool {
	return th != nil && th.bm != nil
}

// aspectOf is a thumbnail's width over its height, or 0.
func aspectOf(th *thumb) float32 {
	if th == nil || th.bm == nil {
		return 0
	}
	w, h := th.bm.Size()
	if w <= 0 || h <= 0 {
		return 0
	}
	return float32(w) / float32(h)
}

// lineEnd is the last row of the line that row is on: the rows after it
// go on with it while the one before reaches about the grid's width, as a
// line a program wraps does, up to 8 more, never onto a rule or a box's
// edge.
func lineEnd(g terminal.ScreenGrid, row int) int {
	slack := max(12, g.Cols/8)
	rule := func(r int) bool { return r < len(g.Rules) && g.Rules[r] }
	end := row
	for end+1 < len(g.Ends) && end-row < 8 {
		if g.Ends[end] < g.Cols-slack || g.Ends[end+1] == 0 || rule(end) || rule(end+1) {
			break
		}
		end++
	}
	return end
}

// imageMark matches the placeholder Claude Code shows for an image pasted
// into it, in place of the path Lys typed.
var imageMark = regexp.MustCompile(`\[Image #\d+\]`)

// pastedImages are images Lys pasted into a pane, as paths on its host,
// in order, for the placeholders an agent shows next (imageMark): seen
// counts each placeholder the pane showed as they were pasted, as a new
// conversation may number one as an old one still shown did.
type pastedImages struct {
	paths []string
	seen  map[string]int
	at    time.Time
}

// markable reports whether Claude Code takes a pasted file as an image,
// which it shows a placeholder for.
func markable(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// notePaste keeps the images pasted into a pane, of the paths typed there,
// to learn the placeholders an agent shows for them.
func (a *App) notePaste(id string, paths []string) {
	var imgs []string
	for _, p := range paths {
		if markable(p) {
			imgs = append(imgs, p)
		}
	}
	if len(imgs) == 0 {
		return
	}
	if a.pasted == nil {
		a.pasted = map[string]*pastedImages{}
	}
	// Pasted again before the last showed its placeholders: they queue.
	if pi := a.pasted[id]; pi != nil && time.Since(pi.at) <= markWait {
		pi.paths, pi.at = append(pi.paths, imgs...), time.Now()
		return
	}
	e := a.terms[id]
	if e == nil || e.term == nil {
		return
	}
	sps, _ := e.term.ScreenPaths()
	a.pasted[id] = &pastedImages{paths: imgs, seen: markCounts(sps), at: time.Now()}
}

// markWait is how long pasted images wait for their placeholders.
const markWait = 15 * time.Second

// markCounts counts the placeholders shown.
func markCounts(sps []terminal.ScreenPath) map[string]int {
	n := map[string]int{}
	for _, sp := range sps {
		if sp.Mark {
			n[sp.Path]++
		}
	}
	return n
}

// markNumber is the number of a placeholder, as 12 of "[Image #12]".
func markNumber(m string) int {
	n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(m, "[Image #"), "]"))
	return n
}

// bindMarks gives the images last pasted into a pane the placeholders that
// showed since, shown more often than as they were pasted, the highest
// numbers in order: an agent numbers them as they come. A placeholder
// numbered as one bound before starts a conversation anew: those from it
// on are forgotten.
func (a *App) bindMarks(id string, sps []terminal.ScreenPath) {
	pi := a.pasted[id]
	if pi == nil {
		return
	}
	if time.Since(pi.at) > markWait {
		delete(a.pasted, id)
		return
	}
	var fresh []string
	for m, n := range markCounts(sps) {
		if n > pi.seen[m] {
			fresh = append(fresh, m)
		}
	}
	if len(fresh) < len(pi.paths) {
		return
	}
	slices.SortFunc(fresh, func(x, y string) int { return markNumber(x) - markNumber(y) })
	fresh = fresh[len(fresh)-len(pi.paths):]
	if a.marks == nil {
		a.marks = map[string]map[string]string{}
	}
	if a.marks[id] == nil {
		a.marks[id] = map[string]string{}
	}
	from := markNumber(fresh[0])
	for m := range a.marks[id] {
		if markNumber(m) >= from {
			delete(a.marks[id], m)
		}
	}
	for i, m := range fresh {
		a.marks[id][m] = pi.paths[i]
	}
	delete(a.pasted, id)
	a.saveMarks(id)
}

// marksPath keeps the images of placeholders between runs, so that those
// shown still show their cards after the app starts again.
func marksPath() string { return filepath.Join(proto.Dir(), "image-marks.json") }

// savedMarks are a pane's placeholders' images, as saved, and when.
type savedMarks struct {
	At    time.Time         `json:"at"`
	Marks map[string]string `json:"marks"`
}

// marksKept is how long a pane's saved placeholders are kept.
const marksKept = 30 * 24 * time.Hour

// loadMarks reads the placeholders' images saved.
func (a *App) loadMarks() {
	b, err := os.ReadFile(marksPath())
	if err != nil {
		return
	}
	var saved map[string]savedMarks
	if json.Unmarshal(b, &saved) != nil {
		return
	}
	a.marks, a.marksAt = map[string]map[string]string{}, map[string]time.Time{}
	for id, sm := range saved {
		if time.Since(sm.At) < marksKept && len(sm.Marks) > 0 {
			a.marks[id], a.marksAt[id] = sm.Marks, sm.At
		}
	}
}

// saveMarks writes the placeholders' images, a pane's as of now; one
// that fails is forgotten at the next start.
func (a *App) saveMarks(id string) {
	if a.marksAt == nil {
		a.marksAt = map[string]time.Time{}
	}
	a.marksAt[id] = time.Now()
	saved := map[string]savedMarks{}
	for pid, ms := range a.marks {
		if at := a.marksAt[pid]; len(ms) > 0 && time.Since(at) < marksKept {
			saved[pid] = savedMarks{At: at, Marks: maps.Clone(ms)}
		}
	}
	marksSeq++
	seq := marksSeq
	go func() {
		b, err := json.Marshal(saved)
		if err != nil || os.MkdirAll(proto.Dir(), 0o700) != nil {
			return
		}
		marksMu.Lock()
		defer marksMu.Unlock()
		if seq < marksWrote {
			return // a later save wrote first
		}
		marksWrote = seq
		tmp := marksPath() + ".tmp"
		if os.WriteFile(tmp, b, 0o600) == nil {
			os.Rename(tmp, marksPath())
		}
	}()
}

// marksMu keeps writes of the saved placeholders in turn, the latest
// last: marksSeq numbers saves (main thread), marksWrote the last written.
var (
	marksMu    sync.Mutex
	marksSeq   int
	marksWrote int
)

// imageThumbs marks the paths of images a pane's terminal shows, and the
// placeholders of images pasted into an agent there, and shows their
// cards in a room the terminal makes under each line: each file once, at
// its first line, the lowest lines first, moving at most half the
// pane out of view. A click shows the image large over the window, with
// the pane's other cards a step away, and Command over a card shows it
// larger, as over a path.
func (a *App) imageThumbs(c *ui.Context, pal *palette, s *proto.Session, p *proto.Pane, term *terminal.Terminal, termBox ui.Rect) {
	paths, g := term.ScreenPaths()
	if len(paths) == 0 || g.CellH <= 0 {
		term.SetGaps(nil)
		delete(a.cards, p.ID)
		return
	}
	a.bindMarks(p.ID, paths)
	// A program laying out its own screen gets no cards; tmux, which
	// shows its panes on the alternate screen too, does.
	h := a.hostOf(p.ID)
	// Nor a tmux window split into panes: a room spans them all.
	if g.AltScreen && p.Tmux == "" || h.tmuxSplit(p) {
		term.SetGaps(nil)
		delete(a.cards, p.ID)
		return
	}
	sid, pid, dir := s.ID, p.ID, a.workDir(p.ID)
	// tmux keeps its status line at the bottom.
	if p.Tmux != "" {
		g.Footer = 1
	}
	type image struct {
		sp   terminal.ScreenPath
		link string
		file string // the file, once found, else link
		th   *thumb
	}
	slices.SortStableFunc(paths, func(x, y terminal.ScreenPath) int {
		if x.Row != y.Row {
			return x.Row - y.Row
		}
		return x.Col0 - y.Col0
	})
	// Claude Code labels a link under the mouse with its text, in the row
	// above: that is no path of its own.
	paths = slices.DeleteFunc(slices.Clone(paths), func(sp terminal.ScreenPath) bool {
		return !sp.Mark && slices.ContainsFunc(paths, func(o terminal.ScreenPath) bool {
			return o.Row == sp.EndRow+1 && o.Path == sp.Path && !o.Mark && o.Col0 >= sp.Col0-1 && o.Col0 <= sp.Col0+1
		})
	})
	all := map[int][]image{}
	var ends []int
	occurs := map[string][]int{} // the lines each file shows on
	for _, sp := range paths {
		link := sp.Path
		if sp.Mark {
			if link = a.marks[pid][sp.Path]; link == "" {
				continue
			}
		}
		if !isImage(lineSuffix.ReplaceAllString(link, "")) {
			continue
		}
		end := lineEnd(g, sp.EndRow)
		if _, ok := all[end]; !ok {
			ends = append(ends, end)
		}
		im := image{sp: sp, link: link, file: link}
		// A file named two ways, relative and absolute, is one.
		if th := a.thumbs[thumbKey(h, dir, link)]; th != nil && th.path != "" {
			im.file = th.path
		}
		all[end] = append(all[end], im)
		if !slices.Contains(occurs[im.file], end) {
			occurs[im.file] = append(occurs[im.file], end)
		}
	}
	slices.Sort(ends)
	// A file shows once, as Claude Code repeats a placeholder under the
	// message, or prints a path again: one card, on the line at (assigned
	// to).
	at := map[string]int{}
	for m, ls := range occurs {
		at[m] = slices.Min(ls)
	}
	linesOf := func() map[int][]image {
		out := map[int][]image{}
		for end, imgs := range all {
			for _, im := range imgs {
				if at[im.file] != end || slices.ContainsFunc(out[end], func(o image) bool { return o.file == im.file }) {
					continue
				}
				out[end] = append(out[end], im)
			}
		}
		return out
	}
	lines := linesOf()
	blankTop := 0
	for blankTop < len(g.Ends) && g.Ends[blankTop] == 0 {
		blankTop++
	}
	// The rows moved out of view take at most half the pane; blank rows at
	// the top go freely.
	budget := float32(len(g.Ends))*g.CellH/2 + float32(blankTop)*g.CellH
	type room struct {
		n     int // pictures on the line read
		shown []image
	}
	// The pictures of the lowest lines that may get room are read, so that
	// a card shows once read, in its own shape; a long listing reads only
	// what fits.
	_, least := cardSize(0, 1, cardScales[len(cardScales)-1], float32(g.Cols)*g.CellW)
	for i, n := len(ends)-1, int(budget/wholeRows(least+2*imgPad, g.CellH))+1; i >= 0 && n > 0; i, n = i-1, n-1 {
		for _, im := range all[ends[i]] {
			a.thumbFor(h, pid, im.link)
		}
	}
	// plan gives rooms from the lowest line up, at scale sc, while the
	// line's first row stays in the pane and the rows moved out of it fit
	// the budget: cut is the line that did not fit, or -1.
	plan := func(sc float32) (gaps []terminal.Gap, rooms map[int]room, cut int) {
		rooms, cut = map[int]room{}, -1
		g.Gaps = nil
		for i := len(ends) - 1; i >= 0; i-- {
			end := ends[i]
			imgs := lines[end]
			var sizes [][2]float32
			n := 0
			for _, im := range imgs {
				if mayShow(a.thumbs[thumbKey(h, dir, im.link)]) {
					n++
				}
			}
			for _, im := range imgs {
				if th := a.thumbs[thumbKey(h, dir, im.link)]; mayShow(th) {
					w, ht := cardSize(aspectOf(th), n, sc, float32(g.Cols)*g.CellW)
					sizes = append(sizes, [2]float32{w, ht})
				}
			}
			if n == 0 {
				continue
			}
			_, ht := flowCards(sizes, float32(g.Cols)*g.CellW)
			first := imgs[0].sp
			g.Gaps = append(gaps, terminal.Gap{Row: end, Height: wholeRows(ht, g.CellH), Path: first.Path, PathRow: first.EndRow, PathCol: first.Col0})
			if g.Lift(0) > budget || g.Lift(first.Row) > float32(first.Row)*g.CellH {
				cut = end
				break
			}
			gaps = g.Gaps
			r := room{n: n}
			for _, im := range imgs {
				im.th = a.thumbs[thumbKey(h, dir, im.link)]
				if mayShow(im.th) && im.th.path != "" {
					r.shown = append(r.shown, im)
				}
			}
			rooms[end] = r
		}
		return gaps, rooms, cut
	}
	// layout gives rooms at scale sc: a file whose line gets none goes to
	// a later line that does.
	first := maps.Clone(at)
	layout := func(sc float32) ([]terminal.Gap, map[int]room) {
		at = maps.Clone(first)
		lines = linesOf()
		if _, _, cut := plan(sc); cut >= 0 {
			moved := false
			for m, ls := range occurs {
				if at[m] <= cut {
					for _, l := range ls {
						if l > cut {
							at[m], moved = l, true
							break
						}
					}
				}
			}
			if moved {
				lines = linesOf()
			}
		}
		gaps, rooms, _ := plan(sc)
		return gaps, rooms
	}
	// Cards stay large: every line that may get room at the largest scale
	// down to three quarters that gives it; else the newest two, down to
	// half; else the newest; smaller only for a pane too short for one.
	fits := map[float32]int{}
	for _, k := range cardScales {
		_, got := layout(k)
		fits[k] = len(got)
	}
	most := fits[cardScales[len(cardScales)-1]]
	sc := cardScales[len(cardScales)-1]
	pick := func(ok func(k float32) bool) bool {
		for _, k := range cardScales {
			if ok(k) {
				sc = k
				return true
			}
		}
		return false
	}
	_ = pick(func(k float32) bool { return k >= 0.75 && fits[k] >= most }) ||
		pick(func(k float32) bool { return k >= 0.5 && fits[k] >= min(2, most) }) ||
		pick(func(k float32) bool { return fits[k] >= 1 })
	gaps, rooms := layout(sc)
	slices.Reverse(gaps)
	term.SetGapsAbove(gaps, g.Footer)
	g.Gaps = gaps
	var shownPaths []cardRef
	for _, gp := range gaps {
		r := rooms[gp.Row]
		if len(r.shown) == 0 {
			continue
		}
		width := float32(g.Cols) * g.CellW
		sizes := make([][2]float32, len(r.shown))
		for i, im := range r.shown {
			w, ht := cardSize(aspectOf(im.th), r.n, sc, width)
			sizes[i] = [2]float32{w, ht}
		}
		rects, ht := flowCards(sizes, width)
		box := g.Gap(gp.Row, gp.Height)
		dy := (gp.Height - ht) / 2
		for i, im := range r.shown {
			sp, th := im.sp, im.th
			rc := ui.Rect{X: box.X + rects[i].X, Y: box.Y + dy + rects[i].Y, W: rects[i].W, H: rects[i].H}
			key := "thumb-" + im.file
			line := func(k string, row, col0, col1 int) {
				at := g.Cells(row, col0, col1)
				ui.Box(c.Key(key+k)).Absolute().Left(at.X).Top(at.Y+at.H-1.5).Size(at.W, 1.5).PassThrough().
					Background(pal.accent.Alpha(0.75))
			}
			line("-line", sp.Row, sp.Col0, sp.Col1)
			if sp.EndRow != sp.Row {
				line("-line2", sp.EndRow, sp.EndCol0, sp.EndCol1)
			}
			path, name, idx := th.path, pathBase(th.path), len(shownPaths)
			shownPaths = append(shownPaths, cardRef{path: path, bm: th.bm})
			b := ui.ButtonBase(c.Key(key)).Absolute().Left(rc.X).Top(rc.Y).Size(rc.W, rc.H).
				Radius(8).Border(1, pal.divider).Background(pal.chip).Clip().Label(locales.ImageOpenThumb(name)).Tooltip(name)
			if b.Clicked() {
				a.defer_(func() { a.openLightbox(sid, pid, path, idx) })
			}
			if b.Hovered() && c.Modifiers()&ui.Cmd != 0 {
				a.imagePeek(pid, path, rc, termBox)
			}
			b.Children(func() {
				ui.Image(c, th.bm).Fill().Fit(ui.Contain)
			})
		}
	}
	if a.cards == nil {
		a.cards = map[string][]cardRef{}
	}
	a.cards[pid] = shownPaths
}

// cardRef is a card a pane shows: its image's file on the pane's host, and
// its thumbnail.
type cardRef struct {
	path string
	bm   *ui.Bitmap
}

// viewerRel is how the viewer's header names a file of a pane's host:
// from the Files' root when in it.
func (a *App) viewerRel(sid, pid, path string) string {
	s := a.session(sid)
	if s == nil {
		return path
	}
	slash := func(p string) string {
		if a.hostOf(pid).windows() {
			return strings.ReplaceAll(p, `\`, "/")
		}
		return p
	}
	if _, root := a.filesRoot(s); root != "" {
		root = strings.TrimSuffix(slash(root), "/") + "/"
		if rel, ok := strings.CutPrefix(slash(path), root); ok {
			return rel
		}
	}
	return path
}
