package main

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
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
	same := func(st int64, m int64) bool { return had && st == size && (m == mod || m == 0 && mod == 0) }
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

// thumbRoom is the room for a thumbnail beside a path, in cells: the blank
// ones after it on its row, less one, and the rows under it blank from the
// path's last cell on, up to thumbRows; none on or over the cursor's row
// where the cursor is past the path's start, where the user types.
func thumbRoom(sp terminal.ScreenPath, g terminal.ScreenGrid) (cols, rows int) {
	cursorAt := func(row int) bool { return g.Cursor && g.CursorRow == row && g.CursorCol >= sp.Col0 }
	if sp.Room < 3 || cursorAt(sp.Row) {
		return 0, 0
	}
	rows = 1
	for rows < thumbRows && sp.Row+rows < len(g.Ends) && g.Ends[sp.Row+rows] <= sp.Col1 && !cursorAt(sp.Row+rows) {
		rows++
	}
	return sp.Room - 1, rows
}

// thumbPlace is where a thumbnail of a picture pw by ph shows beside a
// path, in DIPs relative to the terminal's view, or false where there is
// too little room.
func thumbPlace(sp terminal.ScreenPath, g terminal.ScreenGrid, pw, ph int) (ui.Rect, bool) {
	cols, rows := thumbRoom(sp, g)
	if rows == 0 || pw <= 0 || ph <= 0 {
		return ui.Rect{}, false
	}
	at := g.Cells(sp.Row, sp.Col0, sp.Col1)
	tall := float32(rows)*g.CellH - 4
	wide := tall * float32(pw) / float32(ph)
	// Within the blank cells, from half a cell after the path.
	if room := (float32(cols)-0.5)*g.CellW - 1; wide > room {
		wide, tall = room, room*float32(ph)/float32(pw)
	}
	if tall < g.CellH*0.6 || wide < 8 {
		return ui.Rect{}, false
	}
	return ui.Rect{X: at.X + at.W + g.CellW*0.5, Y: at.Y + 2, W: wide, H: tall}, true
}

// imageThumbs marks the paths of images a pane's terminal shows, and shows
// each one's thumbnail beside it where the cells after it are blank, over
// the terminal: a click opens the image in the viewer.
func (a *App) imageThumbs(c *ui.Context, pal *palette, s *proto.Session, p *proto.Pane, term *terminal.Terminal) {
	paths, g := term.ScreenPaths()
	if len(paths) == 0 || g.CellH <= 0 {
		return
	}
	h := a.hostOf(p.ID)
	sid, pid := s.ID, p.ID
	for _, sp := range paths {
		if !isImage(lineSuffix.ReplaceAllString(sp.Path, "")) {
			continue
		}
		// Only those with room for a thumbnail are read: a listing of
		// images has none between its names.
		if _, rows := thumbRoom(sp, g); rows == 0 {
			continue
		}
		th := a.thumbFor(h, p.ID, sp.Path)
		if th.none || th.path == "" || th.bm == nil {
			continue
		}
		pw, ph := th.bm.Size()
		r, ok := thumbPlace(sp, g, pw, ph)
		if !ok {
			continue
		}
		at := g.Cells(sp.Row, sp.Col0, sp.Col1)
		key := "thumb-" + itoa(sp.Row) + "-" + itoa(sp.Col0)
		ui.Box(c.Key(key+"-line")).Absolute().Left(at.X).Top(at.Y+at.H-1.5).Size(at.W, 1.5).PassThrough().
			Background(pal.accent.Alpha(0.75))
		path, name := th.path, pathBase(th.path)
		b := ui.ButtonBase(c.Key(key)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
			Radius(3).Border(1, pal.divider).Label(locales.ImageOpenThumb(name)).Tooltip(name)
		if b.Clicked() {
			a.defer_(func() { a.viewFile(sid, pid, path, a.viewerRel(sid, pid, path)) })
		}
		b.Children(func() {
			ui.Image(c, th.bm).Fill().Fit(ui.Cover).Radius(2)
		})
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
