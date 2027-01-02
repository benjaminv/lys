package main

import (
	"bytes"
	"image"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
	thumbPixels  = 192      // a thumbnail's longer side, in pixels
	thumbBytes   = 16 << 20 // the largest file of this machine read for one
	thumbRemote  = 4 << 20  // of a host, whose reply shares its connection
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
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return ui.NewBitmap(dst)
}

// pruneThumbs forgets the thumbnails no pane showed for a minute, once
// there are many.
func (a *App) pruneThumbs() {
	if len(a.thumbs) < 200 {
		return
	}
	for k, th := range a.thumbs {
		if !th.busy && time.Since(th.used) > time.Minute {
			delete(a.thumbs, k)
		}
	}
}

// The cards of a line's images show in a row of their own under it, which
// the terminal makes room for (terminal.Gap): thumbSide DIPs square,
// thumbPad above and below, thumbGap apart.
const (
	thumbSide = 96
	thumbPad  = 6
	thumbGap  = 8
	thumbRow  = thumbSide + 2*thumbPad
)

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

// layoutCards places n cards side by side in a line's room under row, from
// the grid's left, as many as fit its width: in DIPs relative to the
// terminal's view, with g.Gaps.
func layoutCards(g terminal.ScreenGrid, row, n int, room float32) []ui.Rect {
	gap := g.Gap(row, room)
	var out []ui.Rect
	x, right := gap.X, gap.X+gap.W
	for range n {
		if x+thumbSide > right {
			break
		}
		out = append(out, ui.Rect{X: x, Y: gap.Y + (room-thumbSide)/2, W: thumbSide, H: thumbSide})
		x += thumbSide + thumbGap
	}
	return out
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
}

// imageThumbs marks the paths of images a pane's terminal shows, and the
// placeholders of images pasted into an agent there, and shows their
// cards in a row the terminal makes room for under each line: each
// placeholder once, at its first place, the lowest lines first, moving at most half
// the pane out of view. A click shows the image large over the window, and Command over
// a card shows it larger, as over a path.
func (a *App) imageThumbs(c *ui.Context, pal *palette, s *proto.Session, p *proto.Pane, term *terminal.Terminal, termBox ui.Rect) {
	paths, g := term.ScreenPaths()
	if len(paths) == 0 || g.CellH <= 0 {
		term.SetGaps(nil)
		return
	}
	a.bindMarks(p.ID, paths)
	// A program laying out its own screen gets no cards; tmux, which
	// shows its panes on the alternate screen too, does.
	if g.AltScreen && p.Tmux == "" {
		term.SetGaps(nil)
		return
	}
	h := a.hostOf(p.ID)
	sid, pid := s.ID, p.ID
	type image struct {
		sp   terminal.ScreenPath
		link string
		th   *thumb
	}
	slices.SortStableFunc(paths, func(x, y terminal.ScreenPath) int {
		if x.Row != y.Row {
			return x.Row - y.Row
		}
		return x.Col0 - y.Col0
	})
	lines := map[int][]image{}
	var ends []int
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
		if _, ok := lines[end]; !ok {
			ends = append(ends, end)
		}
		lines[end] = append(lines[end], image{sp: sp, link: link})
	}
	// From the lowest line up, while the line's first row stays in the
	// pane and the rows moved out of it take at most half of it: only
	// these lines' images are read. A line whose images are still read
	// counts as if shown, so that no more are read above it.
	slices.Sort(ends)
	// Rooms are whole rows, so that no row shows cut at the pane's top;
	// blank rows at the top go out of view freely.
	room := float32(math.Ceil(float64(thumbRow/g.CellH))) * g.CellH
	blankTop := 0
	for blankTop < len(g.Ends) && g.Ends[blankTop] == 0 {
		blankTop++
	}
	budget := float32(len(g.Ends))*g.CellH/2 + float32(blankTop)*g.CellH
	var gaps []terminal.Gap
	var placed []int
	for i := len(ends) - 1; i >= 0; i-- {
		end := lines[ends[i]]
		first := end[0].sp
		g.Gaps = append(gaps, terminal.Gap{Row: ends[i], Height: room, Path: first.Path, PathRow: first.EndRow})
		if g.Lift(0) > budget || g.Lift(first.Row) > float32(first.Row)*g.CellH {
			break
		}
		var shown []image
		waiting := false
		for _, im := range end {
			im.th = a.thumbFor(h, pid, im.link)
			switch {
			case im.th.bm != nil && im.th.path != "":
				shown = append(shown, im)
			case !im.th.none:
				waiting = true
			}
		}
		lines[ends[i]] = shown
		if len(shown) > 0 {
			gaps = g.Gaps
			placed = append(placed, ends[i])
		} else if waiting {
			gaps = g.Gaps
		}
	}
	// Claude Code repeats a placeholder under the message: one card, at
	// the first line given room; a line left with none gives its room up.
	slices.Reverse(placed)
	seen := map[string]bool{}
	ends = ends[:0]
	for _, end := range placed {
		kept := lines[end][:0]
		for _, im := range lines[end] {
			if im.sp.Mark && seen[im.sp.Path] {
				continue
			}
			seen[im.sp.Path] = im.sp.Mark
			kept = append(kept, im)
		}
		lines[end] = kept
		if len(kept) > 0 {
			ends = append(ends, end)
		}
	}
	gaps = slices.DeleteFunc(gaps, func(gp terminal.Gap) bool {
		return len(lines[gp.Row]) == 0
	})
	slices.Reverse(gaps)
	term.SetGaps(gaps)
	g.Gaps = gaps
	for _, end := range ends {
		imgs := lines[end]
		rects := layoutCards(g, end, len(imgs), gaps[0].Height)
		for i, im := range imgs[:len(rects)] {
			sp, r, th := im.sp, rects[i], im.th
			key := "thumb-" + itoa(sp.Row) + "-" + itoa(sp.Col0) + "-" + itoa(sp.EndRow)
			line := func(k string, row, col0, col1 int) {
				at := g.Cells(row, col0, col1)
				ui.Box(c.Key(key+k)).Absolute().Left(at.X).Top(at.Y+at.H-1.5).Size(at.W, 1.5).PassThrough().
					Background(pal.accent.Alpha(0.75))
			}
			line("-line", sp.Row, sp.Col0, sp.Col1)
			if sp.EndRow != sp.Row {
				line("-line2", sp.EndRow, sp.EndCol0, sp.EndCol1)
			}
			path, name := th.path, pathBase(th.path)
			b := ui.ButtonBase(c.Key(key)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
				Radius(6).Border(1, pal.divider).Clip().Label(locales.ImageOpenThumb(name)).Tooltip(name)
			if b.Clicked() {
				a.defer_(func() { a.openLightbox(sid, pid, path) })
			}
			if b.Hovered() && c.Modifiers()&ui.Cmd != 0 {
				a.imagePeek(pid, path, r, termBox)
			}
			b.Children(func() {
				ui.Image(c, th.bm).Fill().Fit(ui.Cover)
			})
		}
	}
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
