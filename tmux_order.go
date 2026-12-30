package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"kero/internal/proto"
)

// A tmux window's row drags to another place among the host's windows,
// before or after the row it is let go on, or onto a session's heading,
// to that session's end: tmux moves it (tmux.window place, move). A
// session's heading drags among the host's sessions, an order the app
// keeps, as tmux keeps none.

// tmuxWinDrag is a tmux window dragged by its row.
type tmuxWinDrag struct {
	host    *host
	pane    string
	session string
}

// tmuxSesDrag is a tmux session dragged by its heading.
type tmuxSesDrag struct {
	host    *host
	session string
}

// tmuxMove is what of tmux is dragged, a window's pane or a session, and
// where it would go if let go: before or after the window of the pane, or
// the session, target ("" for nowhere new).
type tmuxMove struct {
	host    *host
	pane    string
	session string
	target  string
	before  bool
}

// tmuxGroupsOf splits a host's windows into their sessions, in the order
// the user gave them, those not in it after, in tmux's.
func (a *App) tmuxGroupsOf(h *host) [][]proto.TmuxWindow {
	var gs [][]proto.TmuxWindow
	for i := 0; i < len(h.tmux); {
		j := i
		for j < len(h.tmux) && h.tmux[j].Session == h.tmux[i].Session {
			j++
		}
		gs = append(gs, h.tmux[i:j])
		i = j
	}
	order := a.prefs.TmuxOrder[h.name]
	rank := func(s string) int {
		if i := slices.Index(order, s); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(gs, func(x, y []proto.TmuxWindow) int { return rank(x[0].Session) - rank(y[0].Session) })
	return gs
}

// moveTmuxSession puts a session before or after another in the host's
// order of sessions.
func (a *App) moveTmuxSession(h *host, session, target string, before bool) {
	// The order as kept, with the sessions not in it after, as shown: a
	// session absent from this list, as one whose host lists it again in
	// a moment, keeps its place.
	order := slices.Clone(a.prefs.TmuxOrder[h.name])
	for _, g := range a.tmuxGroupsOf(h) {
		if s := g[0].Session; !slices.Contains(order, s) {
			order = append(order, s)
		}
	}
	order = slices.DeleteFunc(order, func(s string) bool { return s == session })
	at := slices.Index(order, target)
	if at < 0 {
		return
	}
	if !before {
		at++
	}
	order = slices.Insert(order, at, session)
	if a.prefs.TmuxOrder == nil {
		a.prefs.TmuxOrder = map[string][]string{}
	}
	a.prefs.TmuxOrder[h.name] = order
	a.savePrefs()
}

// renameTmuxOrder keeps a renamed session's place in the host's order.
func (a *App) renameTmuxOrder(h *host, from, to string) {
	if i := slices.Index(a.prefs.TmuxOrder[h.name], from); i >= 0 {
		a.prefs.TmuxOrder[h.name][i] = to
		a.savePrefs()
	}
}

// forgetTmuxSession forgets what the sidebar kept of a host's tmux
// session, killed or long gone, so that a new one of its name starts
// afresh: its place, its fold, and whether it was hidden.
func (a *App) forgetTmuxSession(h string, session string) {
	if order := a.prefs.TmuxOrder[h]; slices.Contains(order, session) {
		a.prefs.TmuxOrder[h] = slices.DeleteFunc(slices.Clone(order), func(s string) bool { return s == session })
		if len(a.prefs.TmuxOrder[h]) == 0 {
			delete(a.prefs.TmuxOrder, h)
		}
	}
	delete(a.prefs.Collapsed, "tmux:"+h+":"+session)
	delete(a.prefs.TmuxHidden, h+":"+session)
	delete(a.tmuxGone, h+":"+session)
	a.savePrefs()
}

// renameTmuxSession carries what the sidebar kept of a renamed session to
// its new name.
func (a *App) renameTmuxSession(h *host, from, to string) {
	a.renameTmuxOrder(h, from, to)
	if a.prefs.TmuxHidden[h.name+":"+from] {
		delete(a.prefs.TmuxHidden, h.name+":"+from)
		a.prefs.TmuxHidden[h.name+":"+to] = true
	}
	if a.prefs.Collapsed[tmuxFoldKey(h.name, from)] {
		delete(a.prefs.Collapsed, tmuxFoldKey(h.name, from))
		a.prefs.Collapsed[tmuxFoldKey(h.name, to)] = true
	}
	a.savePrefs()
}

// tmuxFoldKey is the key of prefs.Collapsed that folds a tmux session.
func tmuxFoldKey(host, session string) string { return "tmux:" + host + ":" + session }

// tmuxGrace is how long a tmux session the sidebar kept something of may
// be absent from its host's list before that is forgotten: tmux-resurrect
// brings sessions back a moment after a reboot.
const tmuxGrace = 5 * time.Minute

// pruneTmuxPrefs forgets what the sidebar kept of a host's tmux sessions
// absent from its list for tmuxGrace. Only a list of a connected host,
// with windows, is taken for the truth: an older kerod's that failed is
// empty.
func (a *App) pruneTmuxPrefs(h *host, now time.Time) {
	if h.remote() && h.conn != connReady || len(h.tmux) == 0 {
		return
	}
	listed := map[string]bool{}
	for _, w := range h.tmux {
		listed[w.Session] = true
	}
	kept := map[string]bool{}
	for _, s := range a.prefs.TmuxOrder[h.name] {
		kept[s] = true
	}
	for k := range a.prefs.TmuxHidden {
		if s, ok := strings.CutPrefix(k, h.name+":"); ok {
			kept[s] = true
		}
	}
	for k := range a.prefs.Collapsed {
		if s, ok := strings.CutPrefix(k, "tmux:"+h.name+":"); ok {
			kept[s] = true
		}
	}
	if a.tmuxGone == nil {
		a.tmuxGone = map[string]time.Time{}
	}
	for s := range kept {
		k := h.name + ":" + s
		switch since, ok := a.tmuxGone[k]; {
		case listed[s]:
			delete(a.tmuxGone, k)
		case !ok:
			a.tmuxGone[k] = now
		case now.Sub(since) >= tmuxGrace:
			a.forgetTmuxSession(h.name, s)
		}
	}
}

// forgetHostPrefs forgets what the sidebar kept of a host removed: its
// folds, and its tmux sessions'. Only on a removal the user made, not a
// host missing from a configuration, which may be one being edited.
func (a *App) forgetHostPrefs(name string) {
	for k := range a.prefs.Collapsed {
		if h, ok := prefsHost(k); ok && strings.EqualFold(h, name) {
			delete(a.prefs.Collapsed, k)
		}
	}
	for k := range a.prefs.TmuxHidden {
		if h, _, _ := strings.Cut(k, ":"); strings.EqualFold(h, name) {
			delete(a.prefs.TmuxHidden, k)
		}
	}
	for h := range a.prefs.TmuxOrder {
		if strings.EqualFold(h, name) {
			delete(a.prefs.TmuxOrder, h)
		}
	}
	a.savePrefs()
}

// prefsHost is the host a key of prefs.Collapsed is of, if it is a host's:
// its heading's, its empty projects', its sessions of no project, its
// hidden tmux sessions', or one of its tmux sessions'. A host's name has
// no colon.
func prefsHost(k string) (string, bool) {
	for _, p := range []string{"host:", "empty:", "other:", "tmuxhidden:"} {
		if h, ok := strings.CutPrefix(k, p); ok {
			return h, true
		}
	}
	if rest, ok := strings.CutPrefix(k, "tmux:"); ok {
		h, _, ok := strings.Cut(rest, ":")
		return h, ok
	}
	return "", false
}

// renameHostPrefs carries what the sidebar kept of a host to its new name.
func (a *App) renameHostPrefs(from, to string) {
	if from == to {
		return
	}
	for k, v := range a.prefs.Collapsed {
		if h, ok := prefsHost(k); ok && h == from {
			delete(a.prefs.Collapsed, k)
			i := strings.Index(k, ":")
			a.prefs.Collapsed[k[:i+1]+to+k[i+1+len(from):]] = v
		}
	}
	for k, v := range a.prefs.TmuxHidden {
		if s, ok := strings.CutPrefix(k, from+":"); ok {
			delete(a.prefs.TmuxHidden, k)
			a.prefs.TmuxHidden[to+":"+s] = v
		}
	}
	if order, ok := a.prefs.TmuxOrder[from]; ok {
		delete(a.prefs.TmuxOrder, from)
		a.prefs.TmuxOrder[to] = order
	}
	a.savePrefs()
}

// placeTmuxWindow moves the window of pane before or after the window of
// target, following it on screen as tmux moves the client showing it.
func (a *App) placeTmuxWindow(h *host, pane, target string, before bool) {
	to, from := "", ""
	for _, w := range h.tmux {
		if w.Pane == target {
			to = w.Session
		}
		if w.Pane == pane {
			from = w.Session
		}
	}
	onScreen := a.tmuxFollowFor(h, pane, from != to)
	a.callOn(h, "tmux.window", proto.TmuxWindowParams{Pane: pane, Action: "place", Target: target, Before: before}, func(err error) {
		if err != nil {
			a.toast(err.Error())
			return
		}
		if onScreen != "" && to != "" {
			a.tmuxFollow, a.tmuxFollowAt = h.name+"\x00"+pane+"\x00"+to+"\x00"+onScreen, time.Now()
		}
	})
}

// moveTmuxWindow moves the window of pane to the end of a session.
func (a *App) moveTmuxWindow(h *host, pane, session string) {
	onScreen := a.tmuxFollowFor(h, pane, true)
	a.callOn(h, "tmux.window", proto.TmuxWindowParams{Pane: pane, Action: "move", Name: session}, func(err error) {
		if err != nil {
			a.toast(err.Error())
			return
		}
		// tmux moves the client that showed it to another window: it
		// follows the window.
		if onScreen != "" {
			a.tmuxFollow, a.tmuxFollowAt = h.name+"\x00"+pane+"\x00"+session+"\x00"+onScreen, time.Now()
		}
	})
}

// overHalf reports whether the pointer over e is in its top half, and
// whether it is over e at all.
func overHalf(e ui.Element) (top, in bool) {
	_, y, in := e.PointerPosition()
	return y < e.Bounds().H/2, in
}

// tmuxLine is the line that shows where a dragged window or session goes:
// at the top of e, or its bottom.
func tmuxLine(c *ui.Context, pal *palette, top bool) {
	l := ui.Box(c.Key("tmux-insertion")).Absolute().Left(4).Right(4).Height(2).Radius(1).PassThrough().Background(pal.accent)
	if top {
		l.Top(-2)
	} else {
		l.Bottom(-2)
	}
}

// tmuxFollowFor tells how the window of pane is followed once tmux moved
// it: "-" when it is shown on its own and looked at, the id of the pane of
// a project that shows it when away is true (it leaves its session, whose
// client moves on to another window), else "".
func (a *App) tmuxFollowFor(h *host, pane string, away bool) string {
	if s := a.session(a.selected); s != nil && a.hostOf(s.ID) == h && a.tmuxHidden(h, s) {
		if a.tmuxShown(h) == pane {
			return "-"
		}
		return ""
	}
	if pl := a.tmuxPlaces(h)[pane]; pl != nil && away {
		return pl.pane
	}
	return ""
}
