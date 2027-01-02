package main

import (
	"bytes"
	"image"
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
	thumbRows    = 3        // the most rows a thumbnail takes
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

// blankRows is how many rows from row are blank from col on, up to
// thumbRows, for thumbnails: none on the cursor's row at or past col,
// where the user types.
func blankRows(g terminal.ScreenGrid, row, col int) int {
	n := 0
	for n < thumbRows {
		r := row + n
		if r >= len(g.Ends) || g.Ends[r] > col || g.Cursor && g.CursorRow == r && g.CursorCol >= col {
			break
		}
		n++
	}
	return n
}

// layoutThumbs places n thumbnails, same-size squares as tall as rows
// rows, side by side from the cell at col of row, as many as fit the
// grid's width: in DIPs relative to the terminal's view.
func layoutThumbs(g terminal.ScreenGrid, row, col, rows, n int) []ui.Rect {
	var out []ui.Rect
	box := g.Cells(row, col, g.Cols)
	side := float32(rows)*g.CellH - 4
	x, right := box.X, box.X+box.W-g.CellW/2
	for range n {
		if x+side > right || side < 8 {
			break
		}
		out = append(out, ui.Rect{X: x, Y: box.Y + 2, W: side, H: side})
		x += side + g.CellW/2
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
// thumbnails side by side in the rows under each line they end on, where
// those are blank, over the terminal: a click shows the image large over
// the window, and Command over it shows it larger, as over a path.
func (a *App) imageThumbs(c *ui.Context, pal *palette, s *proto.Session, p *proto.Pane, term *terminal.Terminal, termBox ui.Rect) {
	paths, g := term.ScreenPaths()
	if len(paths) == 0 || g.CellH <= 0 {
		return
	}
	a.bindMarks(p.ID, paths)
	h := a.hostOf(p.ID)
	sid, pid := s.ID, p.ID
	// The images of each line, by the row they end on.
	type image struct {
		sp   terminal.ScreenPath
		link string
	}
	lines := map[int][]image{}
	var order []int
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
		if _, ok := lines[sp.EndRow]; !ok {
			order = append(order, sp.EndRow)
		}
		lines[sp.EndRow] = append(lines[sp.EndRow], image{sp, link})
	}
	for _, row := range order {
		imgs := lines[row]
		slices.SortFunc(imgs, func(x, y image) int { return x.sp.EndCol0 - y.sp.EndCol0 })
		col := imgs[0].sp.EndCol0
		// Only those with room under their line are read: nothing shows
		// over text.
		rows := blankRows(g, row+1, col)
		if rows == 0 {
			continue
		}
		var shown []image
		var ths []*thumb
		for _, im := range imgs {
			th := a.thumbFor(h, pid, im.link)
			if th.none || th.path == "" || th.bm == nil {
				continue
			}
			shown, ths = append(shown, im), append(ths, th)
		}
		rects := layoutThumbs(g, row+1, col, rows, len(shown))
		for i, im := range shown[:len(rects)] {
			sp, r, th := im.sp, rects[i], ths[i]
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
				Radius(3).Border(1, pal.divider).Label(locales.ImageOpenThumb(name)).Tooltip(name)
			if b.Clicked() {
				a.defer_(func() { a.openLightbox(sid, pid, path) })
			}
			if b.Hovered() && c.Modifiers()&ui.Cmd != 0 {
				a.imagePeek(pid, path, r, termBox)
			}
			b.Children(func() {
				ui.Image(c, th.bm).Fill().Fit(ui.Cover).Radius(2)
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
