package main

import (
	"bytes"
	"image"
	"os"
	pathpkg "path"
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
// while a pane shows the path, decoded small once it changed.
type thumb struct {
	path    string // the file, on its host; "" until found
	bm      *ui.Bitmap
	size    int64
	mod     time.Time // a local file's
	none    bool      // no such image, or one that doesn't decode
	busy    bool
	checked time.Time
	used    time.Time
}

const (
	thumbPixels  = 192      // a thumbnail's longer side, in pixels
	thumbBytes   = 16 << 20 // the largest file read for one
	thumbRecheck = 3 * time.Second
	thumbRows    = 3 // the most rows a thumbnail takes
)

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
	th.busy = true
	had, size, mod := th.bm != nil, th.size, th.mod
	done := func(path string, st int64, m time.Time, bm *ui.Bitmap, none bool) {
		a.update(func() {
			th.busy, th.checked = false, time.Now()
			if none {
				th.none, th.bm, th.path = true, nil, ""
				return
			}
			th.none, th.path, th.size, th.mod = false, path, st, m
			if bm != nil {
				th.bm = bm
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
				done("", 0, time.Time{}, nil, true)
				return
			}
			if had && fi.Size() == size && fi.ModTime().Equal(mod) {
				done(path, size, mod, nil, false)
				return
			}
			data, err := os.ReadFile(path)
			bm := thumbBitmap(data, err)
			done(path, fi.Size(), fi.ModTime(), bm, bm == nil)
		}()
		return th
	}
	cl := h.cl
	if cl == nil {
		th.busy = false
		return th
	}
	path := lineSuffix.ReplaceAllString(link, "")
	go func() {
		var st proto.FSStat
		if err := cl.Call("fs.stat", proto.FSStatParams{Path: path, Base: dir}, &st); err != nil || !st.Exists || st.Dir || st.Size > thumbBytes {
			done("", 0, time.Time{}, nil, true)
			return
		}
		// A host says no modification time: a file that kept its size is
		// taken as the same.
		if had && st.Size == size {
			done(st.Path, size, time.Time{}, nil, false)
			return
		}
		var r proto.FSRead
		err := cl.Call("fs.read", proto.FSReadParams{Path: st.Path, Max: thumbBytes}, &r)
		bm := thumbBitmap(r.Data, err)
		done(st.Path, st.Size, time.Time{}, bm, bm == nil)
	}()
	return th
}

// thumbBitmap decodes an image small, or nil.
func thumbBitmap(data []byte, err error) *ui.Bitmap {
	if err != nil || len(data) == 0 {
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
		th := a.thumbFor(h, p.ID, sp.Path)
		if th.none || th.path == "" {
			continue
		}
		at := g.Cells(sp.Row, sp.Col0, sp.Col1)
		key := "thumb-" + itoa(sp.Row) + "-" + itoa(sp.Col0)
		ui.Box(c.Key(key+"-line")).Absolute().Left(at.X).Top(at.Y+at.H-1.5).Size(at.W, 1.5).PassThrough().
			Background(pal.accent.Alpha(0.75))
		if th.bm == nil {
			continue
		}
		// As many rows as are blank from the cell after the path, up to
		// thumbRows, and as wide as the blank cells after it.
		rows := 1
		for rows < thumbRows && sp.Row+rows < len(g.Ends) && g.Ends[sp.Row+rows] <= sp.Col1+1 {
			rows++
		}
		pw, ph := th.bm.Size()
		tall := float32(rows)*g.CellH - 4
		wide := tall * float32(pw) / float32(ph)
		if room := float32(sp.Room-1)*g.CellW - 2; wide > room {
			wide, tall = room, room*float32(ph)/float32(pw)
		}
		if tall < g.CellH*0.6 || wide < 8 {
			continue
		}
		path, name := th.path, pathpkg.Base(filepath.ToSlash(th.path))
		b := ui.ButtonBase(c.Key(key)).Absolute().Left(at.X+at.W+g.CellW*0.5).Top(at.Y+2).Size(wide, tall).
			Radius(3).Border(1, pal.divider).Label(locales.ImageOpenThumb(name)).Tooltip(name)
		if b.Clicked() {
			a.defer_(func() { a.viewFile(sid, pid, path, a.viewerRel(sid, path)) })
		}
		b.Children(func() {
			ui.Image(c, th.bm).Fill().Fit(ui.Cover).Radius(2)
		})
	}
}

// viewerRel is how the viewer's header names a file: from the Files'
// root when in it.
func (a *App) viewerRel(sid, path string) string {
	s := a.session(sid)
	if s == nil {
		return path
	}
	if _, root := a.filesRoot(s); root != "" {
		root = strings.TrimSuffix(filepath.ToSlash(root), "/") + "/"
		if rel, ok := strings.CutPrefix(filepath.ToSlash(path), root); ok {
			return rel
		}
	}
	return path
}
