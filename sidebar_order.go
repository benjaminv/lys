package main

import (
	"kero/internal/proto"
)

// The session keys (Next and Previous Session, ⌘1–9, Rename and Close
// Session, the footer's jumps, Go to Session) go to what the sidebar
// lists: sessions, and the tmux windows under each host's projects.

// tmuxSessionRef names a host's tmux session.
type tmuxSessionRef struct {
	h       *host
	session string
}

// sideItem is a row of the sidebar's: a session, or a host's tmux window.
type sideItem struct {
	id string // the session's; "" for a tmux window
	h  *host  // the tmux window's host
	w  proto.TmuxWindow
}

// sideItems returns the sessions and tmux windows in the sidebar's order:
// each host's sessions, by project, then its tmux windows. shown leaves
// out those folded away, as the sidebar does, but for the session
// selected, which a folded project keeps in view.
func (a *App) sideItems(shown bool) []sideItem {
	var out []sideItem
	headed := len(a.hosts) > 1
	for _, h := range a.hosts {
		for _, g := range a.hostGroups(h) {
			for _, s := range g.sessions {
				if !shown || !a.collapsed(g) || s.ID == a.selected {
					out = append(out, sideItem{id: s.ID})
				}
			}
		}
		if shown && (headed && a.prefs.Collapsed[hostFoldKey(h)] || !h.remote() && !h.loaded) {
			continue
		}
		// The hidden sessions list after the others, under their line.
		var hidden []sideItem
		for _, g := range a.tmuxGroupsOf(h) {
			session := g[0].Session
			isHidden := a.prefs.TmuxHidden[h.name+":"+session]
			if shown && (a.prefs.Collapsed["tmux:"+h.name+":"+session] || isHidden && !a.prefs.Collapsed["tmuxhidden:"+h.name]) {
				continue
			}
			for _, w := range g {
				if isHidden {
					hidden = append(hidden, sideItem{h: h, w: w})
				} else {
					out = append(out, sideItem{h: h, w: w})
				}
			}
		}
		out = append(out, hidden...)
	}
	return out
}

// sideIndex is the index in items of what the user looks at: the session
// selected, or the tmux window its view shows; -1 for neither.
func (a *App) sideIndex(items []sideItem) int {
	s := a.session(a.selected)
	if s == nil {
		return -1
	}
	h, pane := a.hostOf(s.ID), ""
	if a.tmuxHidden(h, s) {
		pane = a.tmuxShown(h)
	}
	for i, it := range items {
		if it.id != "" && it.id == s.ID || it.id == "" && pane != "" && it.h == h && it.w.Pane == pane {
			return i
		}
	}
	return -1
}

// shownTmux returns the tmux window the session selected shows, if it is
// a view of one.
func (a *App) shownTmux() (*host, proto.TmuxWindow, bool) {
	s := a.session(a.selected)
	if s == nil {
		return nil, proto.TmuxWindow{}, false
	}
	h := a.hostOf(s.ID)
	if !a.tmuxHidden(h, s) {
		return nil, proto.TmuxWindow{}, false
	}
	pane := a.tmuxShown(h)
	for _, w := range h.tmux {
		if pane != "" && w.Pane == pane {
			return h, w, true
		}
	}
	return nil, proto.TmuxWindow{}, false
}

// openItem shows a session, or a tmux window.
func (a *App) openItem(it sideItem) {
	if it.id != "" {
		a.selectSession(it.id)
		return
	}
	a.showTmux(it.h, it.w)
}

// reachable reports whether a row can be shown now: a session, or a tmux
// window of a host the app reaches, this machine's too, whose lysd may be
// down. showTmux shows nothing of another, and the selection would stay.
func (it sideItem) reachable() bool {
	return it.id != "" || it.h.cl != nil && (!it.h.remote() || it.h.conn == connReady)
}

// selectOffset goes d rows down the sidebar, or up, round its ends, past
// the tmux windows of hosts the app does not reach.
func (a *App) selectOffset(d int) {
	items := a.sideItems(true)
	if len(items) == 0 {
		return
	}
	cur := a.sideIndex(items)
	step := 1
	if d < 0 {
		step = -1
	}
	start := cur
	if cur < 0 {
		// Nothing shown: from the first row on.
		start, step = -1, 1
	}
	for k := 1; k <= len(items); k++ {
		j := ((start+step*k)%len(items) + len(items)) % len(items)
		if j == cur {
			break
		}
		if items[j].reachable() {
			a.openItem(items[j])
			return
		}
	}
	// Only itself: a session takes the keyboard again, as selecting it does.
	if cur >= 0 && items[cur].id != "" {
		a.selectSession(items[cur].id)
	}
}

// selectNumber goes to the sidebar's nth row shown, from 0, as ⌘1–9: a
// session even when shown, which gives its terminal the keyboard; a tmux
// window unless shown, or of a host the app does not reach.
func (a *App) selectNumber(n int) {
	items := a.sideItems(true)
	if n >= len(items) {
		return
	}
	switch it := items[n]; {
	case it.id != "":
		a.selectSession(it.id)
	case n == a.sideIndex(items):
		// Shown already: its terminal takes the keyboard, as a session's.
		a.focusTerminal()
	case it.reachable():
		a.openItem(it)
	}
}

// successor is the row that takes the place of the one at i, as its
// session closes: the next that can be shown, else the nearest before.
func (a *App) successor(items []sideItem, i int, closing string) *sideItem {
	ok := func(it sideItem) bool {
		if it.id != "" {
			return it.id != closing
		}
		return it.reachable() && !(it.h == a.tmuxKilled.h && it.w.Session == a.tmuxKilled.session)
	}
	// What closes is not listed, as a view of a window folded away: the
	// first row that can be shown.
	if i < 0 {
		for j := range items {
			if ok(items[j]) {
				return &items[j]
			}
		}
		return nil
	}
	for j := i + 1; j < len(items); j++ {
		if ok(items[j]) {
			return &items[j]
		}
	}
	for j := i - 1; j >= 0; j-- {
		if ok(items[j]) {
			return &items[j]
		}
	}
	return nil
}

// jumpTo goes to the next session that want takes, or tmux window that
// tmux takes, after what is shown, in the sidebar's order, unfolding what
// hides it, and reports whether there was one. Either may be nil.
func (a *App) jumpTo(want func(*proto.Session) bool, tmux func(w proto.TmuxWindow, unread bool) bool) bool {
	items := a.sideItems(false)
	cur := a.sideIndex(items)
	inSessions := map[*host]map[string]bool{}
	for k := 1; k <= len(items); k++ {
		j := (cur + k + len(items)) % len(items)
		if j == cur {
			continue
		}
		it := items[j]
		if it.id != "" {
			if s := a.session(it.id); s != nil && it.id != a.selected && want != nil && want(s) {
				delete(a.prefs.Collapsed, a.groupKey(s))
				delete(a.prefs.Collapsed, hostFoldKey(a.hostOf(s.ID)))
				a.selectSession(it.id)
				return true
			}
			continue
		}
		h, w := it.h, it.w
		// As the footer counts them: of the hosts the app reaches, with an
		// agent, not shown in a session of the user's.
		if tmux == nil || w.Status == "" || h.remote() && h.conn != connReady {
			continue
		}
		in, ok := inSessions[h]
		if !ok {
			in = a.tmuxInSessions(h)
			inSessions[h] = in
		}
		if in[w.Pane] || !tmux(w, a.tmuxUnread[tmuxKey(h, w)]) {
			continue
		}
		a.revealTmux(h, w)
		a.showTmux(h, w)
		return true
	}
	return false
}

// revealTmux unfolds what hides a tmux window's row: its session, the
// line of hidden sessions it is under, and its host's heading.
func (a *App) revealTmux(h *host, w proto.TmuxWindow) {
	if a.prefs.Collapsed == nil {
		a.prefs.Collapsed = map[string]bool{}
	}
	delete(a.prefs.Collapsed, "tmux:"+h.name+":"+w.Session)
	delete(a.prefs.Collapsed, hostFoldKey(h))
	if a.prefs.TmuxHidden[h.name+":"+w.Session] {
		// That line is folded unless unfolded.
		a.prefs.Collapsed["tmuxhidden:"+h.name] = true
	}
	a.savePrefs()
}

// renameShown starts renaming what the user looks at: a tmux window its
// view shows, else the session.
func (a *App) renameShown() {
	if h, w, ok := a.shownTmux(); ok {
		a.revealTmux(h, w)
		a.renaming, a.renamingProject = "", ""
		a.tmuxRenaming, a.renameBuf, a.renameFrames = tmuxKey(h, w), tmuxName(w), 0
		return
	}
	// A view still starting shows no window yet: it has no name of the
	// user's to edit.
	if s := a.session(a.selected); s != nil && a.tmuxHidden(a.hostOf(s.ID), s) {
		return
	}
	a.startRename(a.selected)
}
