package main

import (
	"math"
	"path"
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
	box := ui.ScrollBoth(c.Key("img-" + fv.path)).Grow(1).FillWidth().MinHeight(0).TrackScroll(&fv.scroll)
	if r := box.LayoutBounds(); r.W > 0 && r.H > 0 {
		fv.box = r
	}
	pw, ph := fv.img.Size()
	s := fv.scale()
	w, h := max(float32(pw)*s, 1), max(float32(ph)*s, 1)
	box.Children(func() {
		ui.Column(c.Key("canvas")).MinWidth(fv.box.W).MinHeight(fv.box.H).Shrink(0).Center().Padding(imagePad, imagePad, imagePad, imagePad).
			HandleInput(func(ev ui.InputEvent) bool {
				switch {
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
	if fv.box.W == 0 {
		c.After(0)
	}
}
