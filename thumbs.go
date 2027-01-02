package main

import (
	"bytes"
	"cmp"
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
	none    bool  // no such file, or too large
	bad     bool  // a file found that doesn't decode
	busy    bool
	checked time.Time
	used    time.Time
}

const (
	thumbPixels  = 2 * cardSent // a thumbnail's longer side, in pixels: the widest card's, at 2x
	thumbBytes   = 16 << 20     // the largest file of this machine read for one
	thumbRemote  = 16 << 20     // of a host, whose reply shares its connection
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
	// found lands a file found, before it is read: a preview's room opens
	// as it is found.
	found := func(path string) {
		a.update(func() {
			if th.path == "" {
				th.path, th.none = path, false
			}
		})
	}
	// done lands what the goroutine found; failed tells that it could not
	// ask, which keeps what the thumbnail showed. A file read that gives
	// no picture is bad.
	done := func(path string, st, m int64, bm *ui.Bitmap, none, failed bool) {
		a.update(func() {
			th.busy, th.checked = false, time.Now()
			switch {
			case failed:
			case none:
				th.none, th.bad, th.bm, th.path = true, false, nil, ""
			default:
				th.none, th.path, th.size, th.mod = false, path, st, m
				if bm != nil {
					th.bm, th.bad = bm, false
				} else if th.bm == nil {
					th.bad = true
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
			found(path)
			thumbSlots <- struct{}{}
			data, err := os.ReadFile(path)
			bm := thumbBitmap(data, err)
			<-thumbSlots
			done(path, fi.Size(), m, bm, false, false)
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
		found(st.Path)
		thumbSlots <- struct{}{}
		var r proto.FSRead
		err := cl.Call("fs.read", proto.FSReadParams{Path: st.Path, Max: thumbRemote}, &r)
		<-thumbSlots
		if err != nil {
			done("", 0, 0, nil, false, true)
			return
		}
		done(st.Path, st.Size, st.Mod, thumbBitmap(r.Data, nil), false, false)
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

// thumbBudget is the most the thumbnails' pixels keep, in bytes.
const thumbBudget = 256 << 20

// pruneThumbs forgets the thumbnails no pane showed for a minute, once
// there are many, and over thumbBudget, those shown longest ago but not
// just now.
func (a *App) pruneThumbs() {
	size := func(th *thumb) int {
		if th.bm == nil {
			return 0
		}
		w, h := th.bm.Size()
		return 4 * w * h
	}
	total := 0
	for _, th := range a.thumbs {
		total += size(th)
	}
	if len(a.thumbs) < 32 && total <= thumbBudget {
		return
	}
	for k, th := range a.thumbs {
		if !th.busy && time.Since(th.used) > time.Minute {
			total -= size(th)
			delete(a.thumbs, k)
		}
	}
	if total <= thumbBudget {
		return
	}
	keys := slices.Collect(maps.Keys(a.thumbs))
	slices.SortFunc(keys, func(x, y string) int { return a.thumbs[x].used.Compare(a.thumbs[y].used) })
	for _, k := range keys {
		th := a.thumbs[k]
		if total <= thumbBudget || time.Since(th.used) < 2*time.Second {
			break
		}
		if !th.busy {
			total -= size(th)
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
	// What a program printed, as an image Claude read, and a placeholder
	// not sent yet, shows as a small preview, as Claude's app shows those:
	// in a room of previewRows rows, previewPad above and below.
	previewRows = 3
	previewPad  = 4
	previewWide = 2.4
	// An image Claude sent shows large, as a prompt's, one at most cardSent
	// wide.
	cardSent = 576
	// An image Claude read shows as a hint at the right end of its path's
	// line, over blank cells, as Claude's app shows one at a tool's line:
	// hintRows tall where the row under it is blank there too, else one.
	hintRows   = 2
	hintPad    = 2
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
// pad above and below.
func flowCards(sizes [][2]float32, width, pad float32) ([]ui.Rect, float32) {
	out := make([]ui.Rect, len(sizes))
	y := pad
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
	return out, y - imgGap + pad
}

// wholeRows rounds a height up to whole rows of cellH, so that no row shows
// cut at the pane's top.
func wholeRows(h, cellH float32) float32 {
	return float32(math.Ceil(float64(h/cellH-0.001))) * cellH
}

// decoded reports whether a picture was read; failed, whether it will not
// be: no such file, or one that doesn't decode; pending, neither yet.
func decoded(th *thumb) bool { return th != nil && th.bm != nil }
func failed(th *thumb) bool  { return th != nil && th.bm == nil && (th.none || th.bad) }

// previewSize is the preview of a picture in a row h tall: in its own
// shape, from three quarters to previewWide times as wide as tall, never
// larger than the picture; 4:3 until read.
func previewSize(th *thumb, h float32) (float32, float32) {
	a := aspectOf(th)
	if a <= 0 {
		a = cardAspect
	}
	w := min(max(a*h, h*0.75), h*previewWide)
	if th != nil && th.bm != nil {
		if pw, ph := th.bm.Size(); pw > 0 && ph > 0 && float32(pw) < w && float32(ph) < h {
			w, h = max(float32(pw), 12), max(float32(ph), 12)
		}
	}
	return w, h
}

// cardFor is the card of a thumbnail, as cardSize, but no larger than the
// picture: a small one is not enlarged.
func cardFor(th *thumb, n int, s, width float32) (float32, float32) {
	w, h := cardSize(aspectOf(th), n, s, width)
	if th != nil && th.bm != nil {
		if pw, ph := th.bm.Size(); pw > 0 && ph > 0 && float32(pw) < w && float32(ph) < h {
			w, h = max(float32(pw), 32), max(float32(ph), 24)
		}
	}
	return w, h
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
	h := a.hostOf(p.ID)
	// A program laying out its own screen gets no cards; tmux, which
	// shows its panes on the alternate screen too, does while a coding
	// agent runs in it, not an editor or a pager, but not in a window
	// split into panes, which a room would span.
	if g.AltScreen && (p.Tmux == "" || p.Agent == "") || h.tmuxSplit(p) {
		term.SetGaps(nil)
		delete(a.cards, p.ID)
		return
	}
	sid, pid, dir := s.ID, p.ID, a.workDir(p.ID)
	// tmux keeps its status line at the bottom.
	if p.Tmux != "" {
		g.Footer = 1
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
	// The pictures shown: placeholders bound to their images, and paths
	// of images; each with its file, once found.
	var imgs []picture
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
		im := picture{sp: sp, link: link, file: link, th: a.thumbs[thumbKey(h, dir, link)]}
		// A file named two ways, relative and absolute, is one.
		if im.th != nil && im.th.path != "" {
			im.file = im.th.path
		}
		imgs = append(imgs, im)
	}
	first := map[string]terminal.ScreenPath{} // each file's first path or placeholder
	for _, im := range imgs {
		if _, ok := first[im.file]; !ok {
			first[im.file] = im.sp
		}
	}
	firstRow := 0
	for firstRow < len(g.Ends) && g.Ends[firstRow] == 0 {
		firstRow++
	}
	// A sent message: Claude Code repeats its placeholders in a block of
	// "⎿ [Image #N]" lines under it. Its images show large, together, under
	// the message's last line, sized by their count, as Claude's app shows
	// a prompt's.
	var groups []*msgGroup
	grouped := map[string]bool{}
	repeats := map[int]bool{} // rows repeating a placeholder, bound or not
	for _, sp := range paths {
		if sp.Mark && sp.Lead == "⎿" {
			repeats[sp.Row] = true
		}
	}
	// next tells a row that goes on a block ending at bottom.
	next := func(row, bottom int) bool {
		for r := bottom + 1; r < row; r++ {
			if !repeats[r] {
				return false
			}
		}
		return true
	}
	for k := 0; k < len(imgs); {
		if !imgs[k].sp.Mark || imgs[k].sp.Lead != "⎿" {
			k++
			continue
		}
		gr := &msgGroup{top: imgs[k].sp.Row, bottom: imgs[k].sp.Row}
		for ; k < len(imgs) && imgs[k].sp.Mark && imgs[k].sp.Lead == "⎿" && next(imgs[k].sp.Row, gr.bottom); k++ {
			gr.bottom = imgs[k].sp.Row
			if !slices.ContainsFunc(gr.imgs, func(o picture) bool { return o.file == imgs[k].file }) {
				gr.imgs = append(gr.imgs, imgs[k])
			}
		}
		// Under the message's last line, the last one with text above the
		// block; under the block when that is out of view.
		gr.row = gr.top - 1
		for gr.row >= 0 && g.Ends[gr.row] == 0 {
			gr.row--
		}
		if gr.row < 0 {
			gr.row = gr.bottom
		}
		// A block cut by the pane's top may show fewer of its images.
		gr.cut = gr.top <= firstRow
		for _, im := range gr.imgs {
			grouped[im.file] = true
		}
		groups = append(groups, gr)
	}
	// An image Claude sent: Claude Code shows "[image] <path>" lines, one
	// after another for several, shown large under the last.
	sent := func(im picture) bool { return !im.sp.Mark && strings.HasSuffix(im.sp.Lead, "[image]") }
	for k := 0; k < len(imgs); {
		if !sent(imgs[k]) {
			k++
			continue
		}
		gr := &msgGroup{top: imgs[k].sp.Row, bottom: imgs[k].sp.EndRow, sent: true}
		for ; k < len(imgs) && sent(imgs[k]) && imgs[k].sp.Row <= gr.bottom+1; k++ {
			gr.bottom = max(gr.bottom, imgs[k].sp.EndRow)
			if !slices.ContainsFunc(gr.imgs, func(o picture) bool { return o.file == imgs[k].file }) {
				gr.imgs = append(gr.imgs, imgs[k])
			}
		}
		gr.row = gr.bottom
		gr.cut = gr.top <= firstRow
		for _, im := range gr.imgs {
			grouped[im.file] = true
		}
		groups = append(groups, gr)
	}
	slices.SortFunc(groups, func(x, y *msgGroup) int { return x.top - y.top })
	width := float32(g.Cols) * g.CellW
	// A path a program printed shows as a hint at its line's right end,
	// each file once, at its first line, where the last row's cells it
	// may take are blank; decided before it is read, so that no row moves
	// when it is. Where they are not, it shows as a preview.
	hintH := hintRows*g.CellH - 2*hintPad
	hintCols := int(math.Ceil(float64((hintH*previewWide + hintPad) / g.CellW)))
	hinted := map[int][]picture{}
	hintSeen := map[string]bool{}
	var unhinted []picture
	for _, im := range imgs {
		if im.sp.Mark || sent(im) || hintSeen[im.file] {
			continue
		}
		// A path being typed, on the cursor's line, shows nothing until
		// it is done, or its hint would sit where the next characters go.
		if g.Cursor && g.CursorRow >= im.sp.Row && g.CursorRow <= lineEnd(g, im.sp.EndRow) {
			continue
		}
		hintSeen[im.file] = true
		hinted[im.sp.EndRow] = append(hinted[im.sp.EndRow], im)
	}
	for row, ims := range hinted {
		if g.Ends[row]+1 > g.Cols-len(ims)*hintCols {
			unhinted = append(unhinted, ims...)
			delete(hinted, row)
		}
	}
	// What else shows, a path a program printed, a placeholder not sent,
	// shows as a small preview, each file once, under its first line; none
	// for a file a message's group shows.
	previews := map[int][]picture{}
	seen := map[string]bool{}
	for _, im := range imgs {
		if grouped[im.file] || seen[im.file] || !im.sp.Mark && !slices.ContainsFunc(unhinted, func(o picture) bool { return o.sp == im.sp }) {
			continue
		}
		seen[im.file] = true
		end := lineEnd(g, im.sp.EndRow)
		previews[end] = append(previews[end], im)
	}
	// The lowest files are read, as many as may show.
	var order []picture
	for _, gr := range groups {
		for _, im := range gr.imgs {
			im.sp.Row = gr.row
			order = append(order, im)
		}
	}
	for _, ims := range previews {
		order = append(order, ims...)
	}
	for _, ims := range hinted {
		order = append(order, ims...)
	}
	slices.SortStableFunc(order, func(x, y picture) int { return y.sp.Row - x.sp.Row })
	read := map[string]bool{}
	for _, im := range order {
		if len(read) >= thumbsShown {
			break
		}
		if !read[im.link] {
			read[im.link] = true
			a.thumbFor(h, pid, im.link)
		}
	}
	th := func(im picture) *thumb { return a.thumbs[thumbKey(h, dir, im.link)] }
	rowH := previewRows*g.CellH - 2*previewPad
	// A line's previews: those of files found, or the room would open for
	// what is no image; one whose file reads as no picture keeps its room
	// empty, rather than rows moving again.
	shownPreviews := func(ims []picture) []picture {
		var out []picture
		for _, im := range ims {
			if t := th(im); t != nil && t.path != "" {
				im.th = t
				out = append(out, im)
			}
		}
		return out
	}
	previewRoom := func(ims []picture) (float32, []ui.Rect) {
		sizes := make([][2]float32, len(ims))
		for i, im := range ims {
			w, _ := previewSize(im.th, rowH)
			sizes[i] = [2]float32{w, rowH}
		}
		rects, _ := flowCards(sizes, width, previewPad)
		rows := 1
		for _, r := range rects {
			rows = max(rows, int((r.Y-previewPad)/(rowH+imgGap))+1)
		}
		return float32(rows*previewRows) * g.CellH, rects
	}
	// A group opens once each of its images is read or will not be, in one
	// move, sized by those read.
	shownGroup := func(gr *msgGroup) ([]picture, bool) {
		var out []picture
		for _, im := range gr.imgs {
			t := th(im)
			if !decoded(t) && !failed(t) {
				return nil, false
			}
			if decoded(t) && t.path != "" {
				im.th = t
				out = append(out, im)
			}
		}
		return out, len(out) > 0
	}
	groupRoom := func(ims []picture, cut, sentImgs bool, sc float32) (float32, []ui.Rect) {
		n := len(ims)
		if cut {
			n = max(n, 2)
		}
		cw := width
		if sentImgs && n == 1 {
			cw = min(width, cardSent*sc)
		}
		sizes := make([][2]float32, len(ims))
		for i, im := range ims {
			w, ht := cardFor(im.th, n, sc, cw)
			sizes[i] = [2]float32{w, ht}
		}
		rects, ht := flowCards(sizes, width, imgPad)
		return wholeRows(ht, g.CellH), rects
	}
	// The rooms moved out of view take at most half the pane; blank rows
	// at the top go freely. A line's first row stays in view.
	budget := float32(len(g.Ends))*g.CellH/2 + float32(firstRow)*g.CellH
	// A room moves with its line while output scrolls (terminal.Gap):
	// the path or placeholder it goes with.
	type room struct {
		row, first int
		height     float32
		grp, prv   []picture
		cut, sent  bool
		at         terminal.ScreenPath
	}
	fits := func(rooms map[int]*room) bool {
		g.Gaps = nil
		for _, r := range rooms {
			g.Gaps = append(g.Gaps, terminal.Gap{Row: r.row, Height: r.height, Path: r.at.Path, PathRow: r.at.EndRow, PathCol: r.at.Col0})
		}
		slices.SortFunc(g.Gaps, func(x, y terminal.Gap) int { return x.Row - y.Row })
		if g.Lift(0) > budget {
			return false
		}
		for _, r := range rooms {
			if g.Lift(r.first) > float32(r.first)*g.CellH {
				return false
			}
		}
		return true
	}
	add := func(rooms map[int]*room, row, first int, ht float32, grp, prv []picture, cut, sentImgs bool, at terminal.ScreenPath) bool {
		r := rooms[row]
		had := r
		if r == nil {
			r = &room{row: row, first: first, at: at}
			rooms[row] = r
		} else {
			cp := *r
			r = &cp
			rooms[row] = r
		}
		r.first = min(r.first, first)
		r.height += ht
		r.grp, r.prv, r.cut, r.sent = append(slices.Clone(r.grp), grp...), append(slices.Clone(r.prv), prv...), r.cut || cut, r.sent || sentImgs
		if fits(rooms) {
			return true
		}
		if had == nil {
			delete(rooms, row)
		} else {
			rooms[row] = had
		}
		return false
	}
	// First the previews, from the lowest line up; a line that does not
	// fit goes without.
	rooms := map[int]*room{}
	var lines []int
	for end := range previews {
		lines = append(lines, end)
	}
	slices.Sort(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		ims := shownPreviews(previews[lines[i]])
		if len(ims) == 0 {
			continue
		}
		ht, _ := previewRoom(ims)
		add(rooms, lines[i], ims[0].sp.Row, ht, nil, ims, false, false, ims[0].sp)
	}
	// Then the messages' images, all at one scale, the largest at which
	// they all fit; at the least, one that does not shows as previews, or
	// goes without.
	var ready []*msgGroup
	for _, gr := range groups {
		if ims, ok := shownGroup(gr); ok {
			gr.shown = ims
			ready = append(ready, gr)
		}
	}
	slices.SortFunc(ready, func(x, y *msgGroup) int { return y.row - x.row })
	// Those that fit at the least scale, from the lowest up, then the
	// largest scale at which the same fit: one that never fits, as one at
	// the pane's top, shrinks none of the others.
	sc := cardScales[len(cardScales)-1]
	least := maps.Clone(rooms)
	var fit []*msgGroup
	for _, gr := range ready {
		ht, _ := groupRoom(gr.shown, gr.cut, gr.sent, sc)
		if add(least, gr.row, gr.row, ht, gr.shown, nil, gr.cut, gr.sent, gr.imgs[0].sp) {
			fit = append(fit, gr)
		}
	}
	for _, k := range cardScales {
		try := maps.Clone(rooms)
		all := true
		for _, gr := range fit {
			ht, _ := groupRoom(gr.shown, gr.cut, gr.sent, k)
			if !add(try, gr.row, gr.row, ht, gr.shown, nil, gr.cut, gr.sent, gr.imgs[0].sp) {
				all = false
				break
			}
		}
		if all {
			rooms, sc = try, k
			break
		}
	}
	// One that does not fit shows as previews, where it fits.
	for _, gr := range ready {
		if slices.Contains(fit, gr) {
			continue
		}
		for i := range gr.shown {
			gr.shown[i].sp.Row = gr.row
		}
		pht, _ := previewRoom(gr.shown)
		add(rooms, gr.row, gr.row, pht, nil, gr.shown, false, false, gr.imgs[0].sp)
	}
	fits(rooms)
	gaps := g.Gaps
	term.SetGapsAbove(gaps, g.Footer)
	// The cards, in each room the group's above its previews.
	type card struct {
		im            picture
		rc            ui.Rect
		preview, hint bool
		row           int
	}
	var cards []card
	for _, gp := range gaps {
		r := rooms[gp.Row]
		box := g.Gap(gp.Row, gp.Height)
		y := box.Y
		if len(r.grp) > 0 {
			ht, rects := groupRoom(r.grp, r.cut, r.sent, sc)
			for i, im := range r.grp {
				rc := rects[i]
				cards = append(cards, card{im: im, rc: ui.Rect{X: box.X + rc.X, Y: y + rc.Y, W: rc.W, H: rc.H}, row: gp.Row})
			}
			y += ht
		}
		if len(r.prv) > 0 {
			_, rects := previewRoom(r.prv)
			for i, im := range r.prv {
				rc := rects[i]
				w, ht := previewSize(im.th, rowH)
				cards = append(cards, card{im: im, rc: ui.Rect{X: box.X + rc.X, Y: y + rc.Y + (rowH-ht)/2, W: w, H: ht}, preview: true, row: gp.Row})
			}
		}
	}
	// The hints, right-aligned on their rows, moving with them; one hides
	// with its row out of view, and is one row tall over a room opening
	// under its row or a row under it not blank there.
	for row, ims := range hinted {
		var shown []picture
		for _, im := range ims {
			if t := th(im); decoded(t) && t.path != "" {
				im.th = t
				shown = append(shown, im)
			}
		}
		if len(shown) == 0 {
			continue
		}
		at := g.Cells(row, 0, g.Cols)
		if at.Y < g.Y-0.5 {
			continue
		}
		rows := hintRows
		below := row + 1
		if below >= len(g.Ends)-g.Footer || g.Ends[below]+1 > g.Cols-len(ims)*hintCols || len(hinted[below]) > 0 || slices.ContainsFunc(gaps, func(gp terminal.Gap) bool { return gp.Row == row }) {
			rows = 1
		}
		ht := float32(rows)*g.CellH - 2*hintPad
		x := at.X + at.W - hintPad
		for i := len(shown) - 1; i >= 0; i-- {
			w, hh := previewSize(shown[i].th, ht)
			x -= w
			cards = append(cards, card{im: shown[i], rc: ui.Rect{X: x, Y: at.Y + hintPad + (ht-hh)/2, W: w, H: hh}, hint: true, row: row})
			x -= imgGap / 2
		}
	}
	// The slider steps through them in screen order.
	slices.SortStableFunc(cards, func(x, y card) int {
		if x.rc.Y != y.rc.Y {
			return cmp.Compare(x.rc.Y, y.rc.Y)
		}
		return cmp.Compare(x.rc.X, y.rc.X)
	})
	var shownPaths []cardRef
	inSlider := map[string]bool{}
	for _, cd := range cards {
		im, t, rc := cd.im, cd.im.th, cd.rc
		key := "thumb-" + itoa(cd.row) + "-" + im.file
		// The path or placeholder the card is of, underlined.
		sp := first[im.file]
		if cd.hint {
			sp = im.sp
			key = "hint-" + itoa(cd.row) + "-" + im.file
		}
		if sp.Path != "" {
			line := func(k string, row, col0, col1 int) {
				at := g.Cells(row, col0, col1)
				ui.Box(c.Key(key+k)).Absolute().Left(at.X).Top(at.Y+at.H-1.5).Size(at.W, 1.5).PassThrough().
					Background(pal.accent.Alpha(0.75))
			}
			line("-line", sp.Row, sp.Col0, sp.Col1)
			if sp.EndRow != sp.Row {
				line("-line2", sp.EndRow, sp.EndCol0, sp.EndCol1)
			}
		}
		path, name := t.path, pathBase(t.path)
		idx := slices.IndexFunc(shownPaths, func(r cardRef) bool { return r.path == path })
		if t.bm != nil && !inSlider[path] {
			inSlider[path] = true
			idx = len(shownPaths)
			shownPaths = append(shownPaths, cardRef{path: path, bm: t.bm})
		}
		radius := float32(8)
		if cd.preview || cd.hint {
			radius = 4
		}
		b := ui.ButtonBase(c.Key(key)).Absolute().Left(rc.X).Top(rc.Y).Size(rc.W, rc.H).
			Radius(radius).Border(1, pal.divider).Background(pal.chip).Clip().Label(locales.ImageOpenThumb(name)).Tooltip(name)
		// The wheel over a card scrolls the pane under it.
		b.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind != ui.InputScroll {
				return false
			}
			ev.X, ev.Y = ev.X+rc.X, ev.Y+rc.Y
			return term.Scroll(ev)
		})
		if b.Clicked() && idx >= 0 {
			a.defer_(func() { a.openLightbox(sid, pid, path, idx) })
		}
		if b.Hovered() && c.Modifiers()&ui.Cmd != 0 && t.bm != nil {
			a.imagePeek(pid, path, rc, termBox)
		}
		if t.bm != nil {
			b.Children(func() {
				ui.Image(c, t.bm).Fill().Fit(ui.Contain)
			})
		}
	}
	if a.cards == nil {
		a.cards = map[string][]cardRef{}
	}
	a.cards[pid] = shownPaths
}

// picture is an image a pane's screen names: the path or placeholder, the
// image's link as the pane's program names it, its file once found, and
// its thumbnail.
type picture struct {
	sp   terminal.ScreenPath
	link string
	file string
	th   *thumb
}

// msgGroup is a sent message's images: the rows of its block of repeated
// placeholders, the row its room goes under, and those read to show; cut
// tells a block the pane's top cuts.
type msgGroup struct {
	top, bottom, row int
	imgs, shown      []picture
	cut, sent        bool
}

// thumbsShown is how many of the lowest images on a screen are read.
const thumbsShown = 24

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
