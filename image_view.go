package main

import (
	"math"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"kero/locales"
)

// maxImage bounds the images the viewer shows, as kerod's fs.read does.
const maxImage = 32 << 20

// isImage reports whether the viewer shows a file as its picture.
func isImage(p string) bool { return peekable[strings.ToLower(path.Ext(p))] }

// zoomSteps are the scales the zoom buttons go through.
var zoomSteps = []float32{0.1, 0.25, 0.33, 0.5, 0.67, 0.75, 1, 1.25, 1.5, 2, 3, 4, 6, 8, 12, 16}

const minZoom, maxZoom = 0.05, 16

// imagePad is the room around the picture in the viewer.
const imagePad = 12

// fitScale is the scale at which the picture fits the room, up to its own
// size: a small icon is not blown up.
func fitScale(bm *ui.Bitmap, room ui.Rect) float32 {
	pw, ph := bm.Size()
	w, h := room.W-2*imagePad, room.H-2*imagePad
	if pw == 0 || ph == 0 || w <= 0 || h <= 0 {
		return 1
	}
	return min(1, w/float32(pw), h/float32(ph))
}

// scale is the scale the picture shows at.
func (fv *fileView) scale() float32 {
	if fv.zoom > 0 {
		return fv.zoom
	}
	return fitScale(fv.img, fv.box)
}

// zoomTo scales the picture to z, keeping the point (x, y) of the content,
// in DIPs, where it is in the viewer.
func (fv *fileView) zoomTo(z, x, y float32) {
	from := fv.scale()
	z = min(max(z, minZoom), maxZoom)
	if from <= 0 || z == from {
		fv.zoom = z
		return
	}
	k := z / from
	fv.scroll.X = max(0, x*k-(x-fv.scroll.X))
	fv.scroll.Y = max(0, y*k-(y-fv.scroll.Y))
	fv.zoom = z
}

// stepZoom is the next of zoomSteps from the scale, up or down.
func stepZoom(from float32, up bool) float32 {
	if up {
		for _, z := range zoomSteps {
			if z > from*1.01 {
				return z
			}
		}
		return maxZoom
	}
	for i := len(zoomSteps) - 1; i >= 0; i-- {
		if zoomSteps[i] < from*0.99 {
			return zoomSteps[i]
		}
	}
	return minZoom
}

// zoomButtons are the header's: out, the scale (which fits the picture,
// or shows it at its own size while it fits), and in.
func (a *App) zoomButtons(c *ui.Context, pal *palette, fv *fileView) {
	mid := func() (float32, float32) { return fv.scroll.X + fv.box.W/2, fv.scroll.Y + fv.box.H/2 }
	minus := fv.scale() <= minZoom
	iconButton(c, "zoom-out", minusIcon, locales.ImageZoomOut(), pal, func() {
		if !minus {
			x, y := mid()
			fv.zoomTo(stepZoom(fv.scale(), false), x, y)
		}
	})
	label, tip := itoa(int(math.Round(float64(fv.scale()*100))))+"%", locales.ImageActualSize()
	if fv.zoom > 0 {
		tip = locales.ImageFit()
	}
	b := ui.ButtonBase(c.Key("zoom-fit")).Height(26).Padding(0, 6, 0, 6).Radius(6).Center().TextColor(pal.textMuted).Label(tip).Tooltip(tip)
	if b.Pressed() {
		b.Background(pal.rowHover.Alpha(0.12))
	} else if b.Hovered() {
		b.Background(pal.rowHover)
		b.TextColor(pal.text)
	}
	if b.Clicked() {
		if fv.zoom > 0 {
			fv.zoom, fv.scroll.X, fv.scroll.Y = 0, 0, 0
		} else {
			x, y := mid()
			fv.zoomTo(1, x, y)
		}
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(12.5).FontFeatures("tnum").SingleLine().MinWidth(38).TextAlign(ui.Center)
	})
	iconButton(c, "zoom-in", plusIcon, locales.ImageZoomIn(), pal, func() {
		x, y := mid()
		fv.zoomTo(stepZoom(fv.scale(), true), x, y)
	})
}

// imageViewer shows the picture of an image file: fitted to the viewer,
// or at a scale the zoom buttons, a pinch or Command with the wheel set,
// which scrolls both ways.
func (a *App) imageViewer(c *ui.Context, pal *palette, fv *fileView) {
	pw, ph := fv.img.Size()
	s := fv.scale()
	w, h := max(float32(pw)*s, 1), max(float32(ph)*s, 1)
	// Larger than the viewer, the picture drags around in it.
	pannable := fv.box.W > 0 && (w+2*imagePad > fv.box.W+0.5 || h+2*imagePad > fv.box.H+0.5)
	if !pannable {
		fv.panning = false
	}
	pan := ui.Box(c.Key("img-pan-" + fv.path)).Grow(1).FillWidth().MinHeight(0)
	switch {
	case fv.panning:
		pan.Cursor(ui.CursorGrabbing)
	case pannable:
		pan.Cursor(ui.CursorGrab)
	}
	box := fv.box
	pan.Children(func() { a.imageCanvas(c, fv, w, h, pannable) })
	// The room first known, or changed, redraws at the scale it fits.
	if fv.box != box {
		c.Invalidate()
	} else if fv.box.W == 0 {
		c.After(0)
	}
}

// imageCanvas is the picture, w by h, in the viewer's scroll container,
// which pinches and Command with the wheel zoom, and which drags around
// while pannable.
func (a *App) imageCanvas(c *ui.Context, fv *fileView, w, h float32, pannable bool) {
	box := ui.ScrollBoth(c.Key("img-" + fv.path)).Fill().TrackScroll(&fv.scroll)
	if r := box.LayoutBounds(); r.W > 0 && r.H > 0 && r != fv.box {
		// The room first known, or changed: the picture's size at the scale
		// that room gives, in this frame, not at its own size for one.
		fv.box = r
		pw, ph := fv.img.Size()
		w, h = max(float32(pw)*fv.scale(), 1), max(float32(ph)*fv.scale(), 1)
	}
	// The pointer in the viewer, from the canvas's place as laid out, which
	// the scrolling of a drag moves only in the next frame.
	laid := [2]float32{fv.scroll.X, fv.scroll.Y}
	inView := func(ev ui.InputEvent) [2]float32 { return [2]float32{ev.X - laid[0], ev.Y - laid[1]} }
	box.Children(func() {
		ui.Column(c.Key("canvas")).MinWidth(fv.box.W).MinHeight(fv.box.H).Shrink(0).Center().Padding(imagePad, imagePad, imagePad, imagePad).
			HandleInput(func(ev ui.InputEvent) bool {
				switch {
				case ev.Kind == ui.InputPointerDown && ev.Button == 0 && pannable:
					fv.panning, fv.panAt = true, inView(ev)
				case ev.Kind == ui.InputPointerMove && fv.panning:
					at := inView(ev)
					fv.scroll.X = min(max(0, fv.scroll.X-(at[0]-fv.panAt[0])), max(0, w+2*imagePad-fv.box.W))
					fv.scroll.Y = min(max(0, fv.scroll.Y-(at[1]-fv.panAt[1])), max(0, h+2*imagePad-fv.box.H))
					fv.panAt = at
				case ev.Kind == ui.InputPointerUp && fv.panning:
					fv.panning = false
				case ev.Kind == ui.InputZoom && ev.Scale > 0:
					fv.zoomTo(fv.scale()*ev.Scale, ev.X, ev.Y)
				case ev.Kind == ui.InputScroll && ev.Mods&ui.Cmd != 0 && ev.DY != 0 && !ev.Momentum:
					k := float32(1.25)
					if ev.Precise {
						k = float32(math.Pow(1.01, math.Abs(float64(ev.DY))))
					}
					if ev.DY > 0 {
						k = 1 / k
					}
					fv.zoomTo(fv.scale()*k, ev.X, ev.Y)
				default:
					return false
				}
				c.Invalidate()
				return true
			}).
			Children(func() {
				if fv.box.W == 0 {
					return // laid out once first, to know the room
				}
				ui.Image(c, fv.img).Size(w, h).Shrink(0).Fit(ui.Contain)
			})
	})
}

// lightbox is an image opened from a card in a pane, shown large over the
// window, as Claude's apps show one: with the viewer's zoom and drag, a
// button to open it in the viewer, and the pane's other cards a step away,
// by the arrows, the arrow keys or the strip of them along the bottom.
type lightbox struct {
	sid, pane string
	items     []cardRef
	fvs       []*fileView // read as shown, the one shown and those beside it kept
	at        int
	moved     bool // the strip scrolls to the one shown
	open      bool
}

// openLightbox shows a file of a pane's host large over the window, among
// the cards the pane shows, as its card at (when it is that file).
func (a *App) openLightbox(sid, pid, path string, at int) {
	a.closePeek()
	items := slices.Clone(a.cards[pid])
	if at < 0 || at >= len(items) || items[at].path != path {
		at = slices.IndexFunc(items, func(r cardRef) bool { return r.path == path })
	}
	if at < 0 {
		items, at = []cardRef{{path: path}}, 0
	}
	a.lightbox = &lightbox{sid: sid, pane: pid, items: items, fvs: make([]*fileView, len(items)), at: at, moved: true, open: true}
}

// shown is the file the lightbox shows.
func (lb *lightbox) shown() *fileView {
	if lb.fvs[lb.at] == nil {
		p := lb.items[lb.at].path
		lb.fvs[lb.at] = &fileView{pane: lb.pane, path: p, rel: pathBase(p)}
	}
	return lb.fvs[lb.at]
}

// show goes to the card at i, forgetting the pictures read of those not
// beside it.
func (lb *lightbox) show(i int) {
	if i < 0 || i >= len(lb.items) {
		return
	}
	lb.at, lb.moved = i, true
	for j := range lb.fvs {
		if j < i-1 || j > i+1 {
			lb.fvs[j] = nil
		}
	}
}

// lightboxView is the large image over the window, while open: Escape or
// a click beside it closes it.
func (a *App) lightboxView(c *ui.Context, pal *palette) {
	lb := a.lightbox
	if lb == nil {
		return
	}
	fv := lb.shown()
	h := a.hostOf(fv.pane)
	if !fv.busy && fv.fetched.IsZero() && h.cl != nil {
		a.loadFile(h.cl, fv, "")
	}
	many := len(lb.items) > 1
	toViewer := false
	ui.DialogBase(c.Key("lightbox"), &lb.open, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.overlay)
		floating(panel.WidthPercent(88).HeightPercent(88).Radius(14).Background(pal.popover).Clip(), pal).Label(fv.rel)
		if many {
			c.OnWindowShortcut(0, ui.KeyLeft, func() { lb.show(lb.at - 1) })
			c.OnWindowShortcut(0, ui.KeyRight, func() { lb.show(lb.at + 1) })
		}
		ui.Row(c.Key("lb-hdr")).Height(headerH).Shrink(0).AlignItems(ui.Center).Padding(0, 10, 0, 16).Gap(8).Children(func() {
			ui.Icon(c, fileIcon).Size(14, 14).TextColor(pal.textFaint).Shrink(0)
			ui.Text(c, fv.rel).FontSize(14).FontWeight(600).TextColor(pal.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).Tooltip(fv.path)
			if fv.img != nil {
				pw, ph := fv.img.Size()
				ui.Text(c, itoa(pw)+" × "+itoa(ph)).FontSize(12.5).FontFeatures("tnum").TextColor(pal.textFaint).SingleLine().Ellipsis("…").Shrink(4).MinWidth(0)
			}
			if many {
				ui.Text(c, locales.ImageCount(itoa(lb.at+1), itoa(len(lb.items)))).FontSize(12.5).FontFeatures("tnum").TextColor(pal.textMuted).SingleLine().Shrink(0)
			}
			ui.Box(c).Grow(1)
			if fv.img != nil {
				a.zoomButtons(c, pal, fv)
				iconButton(c, "lb-viewer", sidebarRightIcon, locales.ImageOpenInViewer(), pal, func() { toViewer = true })
			}
			iconButton(c, "lb-close", closeIcon, locales.CommonClose(), pal, func() { lb.open = false })
		})
		ui.Column(c.Key("lb-body")).Grow(1).MinHeight(0).Children(func() {
			switch {
			case fv.gone:
				a.sideMessage(c, pal, locales.FilesGone(), fv.path)
			case fv.large:
				a.sideMessage(c, pal, locales.ChangesTooLarge(), "")
			case fv.img != nil:
				a.imageViewer(c, pal, fv)
			case fv.binary:
				a.sideMessage(c, pal, locales.ChangesBinary(), "")
			case fv.err != "":
				a.sideMessage(c, pal, locales.FilesCantReadFile(), fv.err)
			case h.cl == nil && !fv.busy:
				a.sideMessage(c, pal, locales.HostNotConnected(h.name), "")
			default:
				ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c) })
			}
			if many {
				a.lightboxArrow(c, pal, "lb-prev", chevronLeftIcon, locales.ImagePrevious(), lb.at > 0, true, func() { lb.show(lb.at - 1) })
				a.lightboxArrow(c, pal, "lb-next", chevronIcon, locales.ImageNext(), lb.at < len(lb.items)-1, false, func() { lb.show(lb.at + 1) })
			}
		})
		if many {
			a.lightboxStrip(c, pal, lb)
		}
	})
	if toViewer {
		lb.open = false
		sid, pid, path := lb.sid, fv.pane, fv.path
		a.defer_(func() { a.viewFile(sid, pid, path, a.viewerRel(sid, pid, path)) })
	}
	if !lb.open {
		a.lightbox = nil
		a.focusTerminal()
	}
}

// lightboxArrow is the round button at the left or right of the picture
// that goes to the card before or after, hidden at the first or last.
func (a *App) lightboxArrow(c *ui.Context, pal *palette, key string, icon *ui.SVG, label string, on, left bool, fn func()) {
	if !on {
		return
	}
	b := ui.ButtonBase(c.Key(key)).Absolute().TopPercent(50).Size(36, 36).Radius(18).Center().
		Background(pal.popover).Border(1, pal.divider).TextColor(pal.textMuted).Label(label).Tooltip(label)
	if left {
		b.Left(14)
	} else {
		b.Right(14)
	}
	b.Translate(0, -18)
	if b.Hovered() {
		b.TextColor(pal.text)
	}
	if b.Clicked() {
		fn()
	}
	b.Children(func() { ui.Icon(c, icon).Size(16, 16) })
}

// lightboxStrip is the row of the cards along the lightbox's bottom, the
// one shown marked: a click shows one.
func (a *App) lightboxStrip(c *ui.Context, pal *palette, lb *lightbox) {
	const side = 52
	// Centred while it fits, scrolling sideways once it does not.
	ui.Row(c.Key("lb-strip-box")).Height(side + 20).Shrink(0).Justify(ui.Center).Children(func() {
		ui.ScrollHorizontal(c.Key("lb-strip")).Height(side + 20).Shrink(1).MinWidth(0).Children(func() {
			ui.Row(c.Key("lb-strip-row")).Height(side+20).Padding(10, 16, 10, 16).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				for i, it := range lb.items {
					w := float32(side)
					if it.bm != nil {
						if pw, ph := it.bm.Size(); pw > 0 && ph > 0 {
							w = min(max(side*float32(pw)/float32(ph), side*0.6), side*2)
						}
					}
					name := pathBase(it.path)
					b := ui.ButtonBase(c.Key("lb-strip-"+itoa(i))).Size(w, side).Shrink(0).Radius(6).Clip().Background(pal.chip).
						Label(locales.ImageShow(name)).Tooltip(name)
					if i == lb.at {
						b.Border(2, pal.accent)
					} else {
						b.Border(1, pal.divider).Opacity(0.7)
						if b.Hovered() {
							b.Opacity(1)
						}
					}
					if b.Clicked() {
						lb.show(i)
					}
					b.Children(func() {
						if it.bm != nil {
							ui.Image(c, it.bm).Fill().Fit(ui.Cover)
						}
					})
				}
			})
		})
	})
}
