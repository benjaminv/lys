package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"kero/internal/actions"
	"kero/internal/proto"
	"kero/locales"

	"github.com/egoist/mygo/ui"
)

// The sidebar lists a host's tmux windows under its projects, a group a
// tmux session: they outlive kerod, and a click shows one in a session
// (kerod's tmux.show), which changes window as other rows are clicked.

// tmuxGroups shows the host's tmux sessions and their windows.
// The sessions the user hid fold under a line of their count.
func (a *App) tmuxGroups(c *ui.Context, pal *palette, h *host, gi, n *int) {
	// A row is selected only while the window is shown on its own: one a
	// pane of a project shows says where instead (tmuxPlaces).
	shown := ""
	if s := a.session(a.selected); s != nil && a.hostOf(s.ID) == h && a.tmuxHidden(h, s) {
		shown = a.tmuxShown(h)
	}
	// A window its host never lists in its new session, as one closed
	// meanwhile, is not followed later, when another click showed another.
	if a.tmuxFollow != "" && time.Since(a.tmuxFollowAt) > tmuxFollowFor {
		a.tmuxFollow = ""
	}
	if f, ok := strings.CutPrefix(a.tmuxFollow, h.name+"\x00"); ok {
		pane, rest, _ := strings.Cut(f, "\x00")
		to, into, _ := strings.Cut(rest, "\x00")
		for _, w := range h.tmux {
			// Once the list has it in its new session.
			if w.Pane == pane && w.Session == to {
				a.tmuxFollow = ""
				switch {
				case into != "" && into != "-":
					// In its pane, the user left where they are.
					a.defer_(func() { a.placeTmuxIn(h, pane, proto.TmuxShowParams{Into: into}, false) })
				case w.Pane != shown:
					// In the view on its own it was in, even where a pane
					// of a project shows it too.
					a.defer_(func() { a.showTmuxAlone(h, w) })
				}
				break
			}
		}
	}
	var hidden [][]proto.TmuxWindow
	groups := a.tmuxGroupsOf(h)
	many := len(groups) > 1
	if len(groups) > 0 {
		tmuxDivider(c, pal, h, *gi == 0)
	}
	for _, g := range groups {
		if a.prefs.TmuxHidden[h.name+":"+g[0].Session] {
			hidden = append(hidden, g)
		} else {
			a.tmuxGroup(c, pal, h, g, shown, many, *gi, n)
			*gi++
		}
	}
	if len(hidden) == 0 {
		return
	}
	key := "tmuxhidden:" + h.name
	open := a.prefs.Collapsed[key] // folded unless unfolded
	inset := float32(rowInset)
	if pal.dark {
		inset++
	}
	line := ui.Row(c.Key("hidden-"+h.name)).Height(24).Margin(14, 0, 2, 0).Padding(0, 6, 0, inset).Gap(6).AlignItems(ui.Center).Radius(6).
		Label(locales.SidebarHiddenTmux(len(hidden)))
	if line.Clicked() {
		a.toggleProject(key)
	}
	needs := 0
	if !open {
		inSessions := a.tmuxInSessions(h)
		for _, g := range hidden {
			for _, w := range g {
				if w.Status == proto.Waiting && !inSessions[w.Pane] {
					needs++
				}
			}
		}
	}
	line.Children(func() {
		ui.Text(c, locales.SidebarHiddenTmux(len(hidden))).FontSize(12).TextColor(pal.textFaint).SingleLine()
		chev := ui.Icon(c, chevronIcon).Size(10, 10).TextColor(pal.textFaint)
		chev.Rotate(chev.AnimateTo("turn", 90*b2f(open), ui.Snappy))
		// Folded, as a session's heading does.
		if !open && needs > 0 {
			ui.Spacer(c)
			ui.Text(c, locales.SidebarNeedsYou(needs)).FontSize(12).FontWeight(500).TextColor(pal.attention).SingleLine()
		}
	})
	*gi++
	if !open {
		return
	}
	for _, ws := range hidden {
		a.tmuxGroup(c, pal, h, ws, shown, many, *gi, n)
		*gi++
	}
}

// hideTmux hides or shows a tmux session in the sidebar.
func (a *App) hideTmux(h *host, session string, hide bool) {
	if a.prefs.TmuxHidden == nil {
		a.prefs.TmuxHidden = map[string]bool{}
	}
	if hide {
		a.prefs.TmuxHidden[h.name+":"+session] = true
	} else {
		delete(a.prefs.TmuxHidden, h.name+":"+session)
	}
	a.savePrefs()
}

// tmuxShown returns the tmux pane the selected session shows, if it is
// the host's.
func (a *App) tmuxShown(h *host) string {
	s := a.session(a.selected)
	if s == nil || a.hostOf(s.ID) != h {
		return ""
	}
	if p := s.FocusPane(); p != nil {
		return p.Tmux
	}
	return ""
}

// many tells that the host has other sessions, to drag this one among.
func (a *App) tmuxGroup(c *ui.Context, pal *palette, h *host, ws []proto.TmuxWindow, shown string, many bool, gi int, n *int) {
	session := ws[0].Session
	key := "tmux:" + h.name + ":" + session
	top := float32(18)
	if gi == 0 {
		top = 2
	}
	inset := float32(rowInset)
	if pal.dark {
		inset++
	}
	// The group takes a session dragged to before or after it, its
	// heading a window dragged to the session's end.
	grp := ui.Column(c.Key("tmuxgrp-" + key)).Shrink(0)
	if d, over := ui.DragOver[tmuxSesDrag](grp); over && d.host == h && d.session != session {
		if top, in := overHalf(grp); in {
			a.tmuxMv.target, a.tmuxMv.before = session, top
		}
	}
	if d, ok := ui.Drop[tmuxSesDrag](grp); ok && d.host == h && d.session != session && a.tmuxMvShown.target == session {
		from, before := d.session, a.tmuxMvShown.before
		a.defer_(func() { a.moveTmuxSession(h, from, session, before) })
	}
	moving := a.tmuxMv.host == h && a.tmuxMv.session == session
	grp.Opacity(grp.Animate("moving", 1-0.6*b2f(moving), 120*time.Millisecond))
	grp.Children(func() {
		a.tmuxGroupBody(c, pal, h, ws, shown, many, top, inset, key, n)
		if m := a.tmuxMvShown; m.host == h && m.session != "" && m.target == session {
			tmuxLine(c, pal, m.before)
		}
	})
}

func (a *App) tmuxGroupBody(c *ui.Context, pal *palette, h *host, ws []proto.TmuxWindow, shown string, many bool, top, inset float32, key string, n *int) {
	session := ws[0].Session
	places := a.tmuxPlaces(h)
	collapsed := a.prefs.Collapsed[key]
	hdr := ui.Row(c.Key("tmux-"+key)).Height(28).Margin(top, 0, 3, 0).Padding(0, 6, 0, inset).Gap(6).AlignItems(ui.Center).Radius(6)
	hovered := hdr.Hovered() && a.tmuxMv.session == "" && a.tmuxMv.pane == ""
	sesKey := h.name + ":" + session
	renaming := a.tmuxRenamingSes == sesKey
	// Dragged, the heading takes its session to another place among the
	// host's; a window dragged onto it goes to the session's end.
	if a.tmuxMv.host == h && a.tmuxMv.session == session {
		a.tmuxMvSeen = true
	}
	if !renaming && many {
		hdr.Drag(tmuxSesDrag{h, session})
		if hdr.Dragging() {
			a.tmuxMv.host, a.tmuxMv.session, a.tmuxMv.pane = h, session, ""
			a.tmuxMvSeen = true
			floating(hdr.Background(pal.popover), pal)
		} else if a.tmuxMv.host == h && a.tmuxMv.session == session {
			a.defer_(func() {
				if a.tmuxMv.host == h && a.tmuxMv.session == session {
					a.tmuxMv = tmuxMove{}
				}
			})
		}
	}
	if d, over := ui.DragOver[tmuxWinDrag](hdr); over && d.host == h && d.session != session {
		hdr.Background(pal.accent.Alpha(0.14))
	}
	if d, ok := ui.Drop[tmuxWinDrag](hdr); ok && d.host == h && d.session != session {
		pane := d.pane
		a.defer_(func() { a.moveTmuxWindow(h, pane, session) })
	}
	if hdr.Clicked() && !renaming {
		a.toggleProject(key)
	}
	if hdr.DoubleClicked() {
		a.tmuxRenamingSes, a.renameBuf, a.renameFrames = sesKey, session, 0
	}
	hiddenNow := a.prefs.TmuxHidden[sesKey]
	hdr.ContextMenu(func(m *ui.Menu) {
		if m.Item(locales.TmuxNewWindow()).Chosen() {
			a.newTmuxWindowIn(h, ws[0])
		}
		if m.Item(locales.TmuxNewClaude()).Chosen() {
			a.newClaudeIn(h, ws[0])
		}
		if m.Item(locales.SessionRename()).Chosen() {
			a.tmuxRenamingSes, a.renameBuf, a.renameFrames = sesKey, session, 0
		}
		if hiddenNow {
			if m.Item(locales.TmuxShowSession()).Chosen() {
				a.hideTmux(h, session, false)
			}
		} else if m.Item(locales.TmuxHideSession()).Chosen() {
			a.hideTmux(h, session, true)
		}
		m.Separator()
		if m.Item(locales.TmuxKillSessionMenu()).Chosen() {
			a.confirm = &confirmation{
				open:    true,
				title:   locales.TmuxKillSessionTitle(session),
				detail:  locales.TmuxKillSessionDetail(len(ws)),
				action:  locales.TmuxKillSession(),
				destroy: true,
				run: func() {
					viewers := a.tmuxViewers(h, ws)
					a.callOn(h, "tmux.session", proto.TmuxSessionParams{Session: session, Action: "kill"}, func(err error) {
						if err != nil {
							a.toast(err.Error())
							return
						}
						a.tmuxSessionKilled(h, session, viewers)
					})
				},
			}
		}
	})
	needs := 0
	for _, w := range ws {
		if w.Status == proto.Waiting {
			needs++
		}
	}
	hdr.Children(func() {
		if renaming {
			in := ui.TextInputBase(c.Key("rename"), &a.renameBuf).Grow(1).MinWidth(0).FontSize(12.5).FontWeight(600).AutoFocus().Label(locales.TmuxRenameSession())
			switch {
			case in.Shortcut(0, ui.KeyEscape):
				a.tmuxRenamingSes = ""
				a.focusTerminal()
			case in.Submitted() || !in.Focused() && !in.Pressed() && in.Valid() && a.renameStarted(c):
				a.tmuxRenamingSes = ""
				if nm := strings.TrimSpace(a.renameBuf); nm != "" && nm != session {
					a.callOn(h, "tmux.session", proto.TmuxSessionParams{Session: session, Action: "rename", Name: nm}, func(err error) {
						if err != nil {
							a.toast(err.Error())
							return
						}
						// As kerod named it.
						a.renameTmuxSession(h, session, tmuxSafeName(nm))
					})
				}
				a.focusTerminal()
			}
			return
		}
		ui.Text(c, session).FontSize(12.5).FontWeight(600).TextColor(pal.textMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if a.set.SidebarCount {
			ui.Textf(c, "%d", len(ws)).FontSize(12.5).TextColor(pal.textFaint).FontFeatures("tnum")
		}
		// As a project's: shown on hover, and while folded.
		chev := ui.Icon(c, chevronIcon).Size(11, 11).TextColor(pal.textFaint)
		turn := chev.AnimateTo("turn", 90*(1-b2f(collapsed)), ui.Snappy)
		chev.Rotate(turn).Opacity(chev.Animate("shown", b2f(hovered || collapsed), 120*time.Millisecond))
		ui.Spacer(c)
		if needs > 0 {
			ui.Text(c, locales.SidebarNeedsYou(needs)).FontSize(12.5).FontWeight(500).TextColor(pal.attention).SingleLine()
		}
	})
	// Folded, the session hides all its windows, the one shown too.
	if collapsed {
		return
	}
	for _, w := range ws {
		place := places[w.Pane]
		if w.Pane == shown {
			place = &tmuxPlace{onScreen: true}
		}
		a.tmuxRow(c, pal, h, w, w.Pane == shown, place, n)
	}
}

// tmuxViewers are the sessions of the host that show one of the windows.
func (a *App) tmuxViewers(h *host, ws []proto.TmuxWindow) []string {
	panes := map[string]bool{}
	for _, w := range ws {
		panes[w.Pane] = true
	}
	var viewers []string
	for i := range a.st.Sessions {
		s := &a.st.Sessions[i]
		if a.hostOf(s.ID) != h || !tmuxViewer(s) {
			continue
		}
		for _, p := range s.Panes {
			if panes[p.Tmux] {
				viewers = append(viewers, s.ID)
				break
			}
		}
	}
	return viewers
}

// tmuxSessionKilled follows a tmux session killed in Lys: what the
// sidebar kept of it is forgotten, and the sessions that showed its
// windows end with it, not as shells left in a project.
func (a *App) tmuxSessionKilled(h *host, session string, viewers []string) {
	a.forgetTmuxSession(h.name, session)
	// Its windows are gone, before the host's next list says so: none of
	// them takes the place of a view that closes.
	a.tmuxKilled = tmuxSessionRef{h, session}
	defer func() { a.tmuxKilled = tmuxSessionRef{} }()
	for _, id := range viewers {
		a.endSession(id, proto.CloseParams{ID: id})
	}
}

func (a *App) tmuxRow(c *ui.Context, pal *palette, h *host, w proto.TmuxWindow, selected bool, place *tmuxPlace, n *int) {
	// Numbered as sessions are, for ⌘1–9 (sideItems).
	*n++
	index := *n
	detailed := a.set.SidebarRows != "compact"
	height := float32(rowH)
	if detailed {
		height = rowH2
	}
	row := ui.Row(c.Key("tmux-"+h.name+w.Pane)).Height(height).Padding(0, 10, 0, rowInset).Gap(10).AlignItems(ui.Center).Radius(8).Margin(0, 0, 1, 0)
	hovered := row.Hovered()
	if pal.dark {
		row.Border(1, ui.Transparent)
	}
	bg := ui.Transparent
	switch {
	case selected:
		bg = pal.rowSelected
		chosen(row, pal)
	case hovered:
		bg = pal.rowHover
	}
	row.Background(row.AnimateColor("bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
	if h.remote() && h.conn != connReady {
		row.Opacity(0.55)
	}
	// Its key, made once a row, and only when asked for.
	var key string
	keyOf := func() string {
		if key == "" {
			key = tmuxKey(h, w)
		}
		return key
	}
	renaming := a.tmuxRenaming != "" && a.tmuxRenaming == keyOf()
	if a.tmuxMv.host == h && a.tmuxMv.pane == w.Pane {
		a.tmuxMvSeen = true
	}
	// Dragged, the row takes its window before or after another; the row
	// it is over shows where by a line.
	if !renaming {
		row.Drag(tmuxWinDrag{h, w.Pane, w.Session})
		if row.Dragging() {
			a.tmuxMv.host, a.tmuxMv.pane, a.tmuxMv.session = h, w.Pane, ""
			a.tmuxMvSeen = true
			floating(row.Background(pal.popover), pal)
		} else if a.tmuxMv.host == h && a.tmuxMv.pane == w.Pane {
			pane := w.Pane
			a.defer_(func() {
				if a.tmuxMv.host == h && a.tmuxMv.pane == pane {
					a.tmuxMv = tmuxMove{}
				}
			})
		}
	}
	if d, over := ui.DragOver[tmuxWinDrag](row); over && d.host == h && d.pane != w.Pane {
		if top, in := overHalf(row); in {
			a.tmuxMv.target, a.tmuxMv.before = w.Pane, top
		}
	}
	if d, ok := ui.Drop[tmuxWinDrag](row); ok && d.host == h && d.pane != w.Pane && a.tmuxMvShown.target == w.Pane {
		pane, target, before := d.pane, w.Pane, a.tmuxMvShown.before
		a.defer_(func() { a.placeTmuxWindow(h, pane, target, before) })
	}
	if row.Clicked() && !selected && !renaming {
		a.showTmux(h, w)
	}
	if row.DoubleClicked() {
		a.tmuxRenaming, a.renameBuf, a.renameFrames = keyOf(), tmuxName(w), 0
	}
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item(locales.SessionRename()).Chosen() {
			a.tmuxRenaming, a.renameBuf, a.renameFrames = keyOf(), tmuxName(w), 0
		}
		if m.Item(locales.TmuxNewWindow()).Chosen() {
			a.newTmuxWindowIn(h, w)
		}
		if m.Item(locales.TmuxNewClaude()).Chosen() {
			a.newClaudeIn(h, w)
		}
		var others []string
		for _, o := range h.tmux {
			if o.Session != w.Session && !slices.Contains(others, o.Session) {
				others = append(others, o.Session)
			}
		}
		if len(others) > 0 {
			m.Submenu(locales.TmuxMoveTo(), func(m *ui.Menu) {
				for _, o := range others {
					if m.Item(o).Chosen() {
						a.moveTmuxWindow(h, w.Pane, o)
					}
				}
			})
		}
		m.Separator()
		if m.Item(locales.TmuxCloseWindow()).Chosen() {
			what := w.Process
			if what == "" {
				what = "tmux"
			}
			detail := locales.TmuxCloseWindowDetail(what)
			if w.Panes > 1 {
				detail = locales.TmuxCloseWindowPanes(w.Panes)
			}
			windows := 0
			for _, o := range h.tmux {
				if o.Session == w.Session {
					windows++
				}
			}
			if windows == 1 {
				detail += " " + locales.TmuxCloseLastWindow(w.Session)
			}
			a.confirm = &confirmation{
				open:    true,
				title:   locales.TmuxKillWindowTitle(tmuxName(w)),
				detail:  detail,
				action:  locales.TmuxKillWindow(),
				destroy: true,
				run:     func() { a.callOn(h, "tmux.window", proto.TmuxWindowParams{Pane: w.Pane, Action: "close"}, nil) },
			}
		}
	})
	where := w.Session + ":" + itoa(w.Index)
	pointerTooltip(c, row, "tip-tmux-"+h.name+w.Pane, where+" · "+h.shortDir(w.Dir))
	pane := proto.Pane{Process: w.Process, Agent: w.Agent}
	row.Children(func() {
		if m := a.tmuxMvShown; m.host == h && m.pane != "" && m.target == w.Pane {
			tmuxLine(c, pal, m.before)
		}
		size := float32(14)
		if detailed {
			size = 16
		}
		ui.Icon(c, programIcon(&pane)).Size(size, size).TextColor(programColor(pal, &pane)).Shrink(0)
		name := func() {
			if renaming {
				in := ui.TextInputBase(c.Key("rename"), &a.renameBuf).Grow(1).MinWidth(0).FontSize(13.5).AutoFocus().Label(locales.TmuxRenameWindow())
				switch {
				case in.Shortcut(0, ui.KeyEscape):
					a.tmuxRenaming = ""
					a.focusTerminal()
				case in.Submitted() || !in.Focused() && !in.Pressed() && in.Valid() && a.renameStarted(c):
					a.tmuxRenaming = ""
					if n := strings.TrimSpace(a.renameBuf); n != "" && n != tmuxName(w) {
						a.callOn(h, "tmux.window", proto.TmuxWindowParams{Pane: w.Pane, Action: "rename", Name: n}, nil)
					}
					a.focusTerminal()
				}
				return
			}
			ui.Text(c, tmuxName(w)).FontSize(13.5).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).TextColor(pal.text)
		}
		status := func() {
			if c.Modifiers() == ui.Cmd && index <= 9 {
				ui.Text(c, actions.Glyphs(fmt.Sprintf("CmdOrCtrl+%d", index))).FontSize(12).TextColor(pal.textMuted).FontFeatures("tnum").SingleLine().Shrink(0)
				return
			}
			ui.Box(c.Key("trailing")).Size(20, 20).Shrink(0).Center().Children(func() {
				if w.Status != "" {
					statusIcon(c, pal, w.Status, a.tmuxUnread[keyOf()], 15)
				}
			})
		}
		if detailed {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					name()
					ui.Spacer(c)
					status()
				})
				if place != nil {
					ui.Text(c, place.label()).FontSize(12).TextColor(pal.accent).SingleLine().Ellipsis("…").MinWidth(0)
				} else {
					ui.Text(c, dirName(h.shortDir(w.Dir))).FontSize(12).TextColor(pal.textFaint).SingleLine().Ellipsis("…").MinWidth(0)
				}
			})
			return
		}
		name()
		if place != nil {
			ui.Text(c, place.label()).FontSize(12).TextColor(pal.accent).SingleLine().Ellipsis("…").Shrink(3).MinWidth(24).MaxWidth(110)
		}
		ui.Spacer(c)
		status()
	})
}

// showTmux shows a tmux window in a session of its host: the selected
// one if it shows the host's tmux, else one a click started, else a new
// one (kerod's tmux.show).
func (a *App) showTmux(h *host, w proto.TmuxWindow) {
	// Shown in a pane of a project already: there, no second copy.
	if pl := a.tmuxPlaces(h)[w.Pane]; pl != nil {
		a.goToPane(pl.session, pl.pane)
		return
	}
	a.showTmuxAlone(h, w)
}

// showTmuxAlone shows w on its own, wherever else it is shown.
func (a *App) showTmuxAlone(h *host, w proto.TmuxWindow) {
	cl := h.cl
	if h.remote() && h.conn != connReady {
		a.toast(locales.ToastTmuxHostOffline(h.label()))
		return
	}
	// Tests take what would be sent, past what the app checks itself.
	if a.tmuxShowFn != nil {
		a.tmuxShowFn(h, w)
		return
	}
	// One at a time: a host slow to answer, as one asleep, takes the
	// window clicked last once it does, never one session a click.
	// A call of a connection since lost never answers.
	if h.tmuxShowing && h.tmuxGen == h.gen {
		h.tmuxNext = &w
		if time.Since(h.tmuxSince) > tmuxSlow {
			a.toast(locales.ToastTmuxHostSlow(h.label()))
		}
		return
	}
	if cl == nil {
		return
	}
	h.tmuxShowing, h.tmuxSince, h.tmuxNext, h.tmuxGen = true, time.Now(), nil, h.gen
	gen := h.gen
	time.AfterFunc(tmuxSlow, func() {
		a.update(func() {
			if h.tmuxShowing && h.gen == gen && time.Since(h.tmuxSince) >= tmuxSlow {
				a.toast(locales.ToastTmuxHostSlow(h.label()))
			}
		})
	})
	p := a.tmuxShowParams(h, w)
	go func() {
		var s proto.Session
		err := cl.Call("tmux.show", p, &s)
		a.update(func() { a.tmuxShowDone(h, gen, w, s, err) })
	}()
}

// tmuxShowDone takes kerod's answer to tmux.show of w, sent on the
// connection gen, and shows the window clicked meanwhile.
func (a *App) tmuxShowDone(h *host, gen int, w proto.TmuxWindow, s proto.Session, err error) {
	// An old connection's answer: the window clicked since is the new
	// connection's to show, and the session it tells of may be gone.
	if h.gen != gen {
		return
	}
	h.tmuxShowing = false
	next := h.tmuxNext
	h.tmuxNext = nil
	if err != nil {
		a.toast(err.Error())
		return
	}
	a.addPending(h, s)
	a.selectSession(s.ID)
	// Where the window is now: it may have moved, or gone.
	if next != nil && next.Pane != w.Pane {
		for _, now := range h.tmux {
			if now.Pane == next.Pane {
				a.showTmux(h, now)
				break
			}
		}
	}
}

// tmuxFollowFor is how long a window moved is followed to its new session.
const tmuxFollowFor = 10 * time.Second

// tmuxSlow is how long a host may take to show a window before the user
// hears it is not answering.
const tmuxSlow = 5 * time.Second

// tmuxChip marks a pane that shows a tmux window, with the window: what
// runs in it outlives Lys, in tmux.
func (a *App) tmuxChip(c *ui.Context, pal *palette, h *host, pane string) {
	label := "tmux"
	for _, w := range h.tmux {
		if w.Pane == pane {
			label += " · " + w.Session + ":" + itoa(w.Index)
		}
	}
	ui.Row(c.Key("tmux-chip")).Height(20).Padding(0, 7).Radius(5).AlignItems(ui.Center).Shrink(1).MinWidth(0).
		Background(pal.textFaint.Alpha(0.14)).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal.textMuted).SingleLine().Ellipsis("…").MinWidth(0)
	})
}

// tmuxMode reports whether a host's new sessions run in tmux: its sidebar
// lists its tmux windows, and the sessions that show them stay out of its
// projects.
func (a *App) tmuxMode(h *host) bool {
	if h.remote() {
		return h.cfg.Tmux
	}
	return a.set.TmuxSessions
}

// tmuxHidden reports whether a session only shows the host's tmux
// windows, which the sidebar's tmux groups list: it stays out of the
// projects, whether or not the host is in tmux mode. One that tmux
// no longer runs in, as when the window it showed is gone, stays in
// view, to be closed. Its panes tell, not the host's list, which a
// list that failed leaves empty.
func (a *App) tmuxHidden(h *host, s *proto.Session) bool {
	if !tmuxViewer(s) {
		return false
	}
	for _, p := range s.Panes {
		// One still starting, as on a host slow to attach, is no
		// terminal of the user's either. One whose client ended shows,
		// with what it said.
		if p.Tmux != "" || p.Process == "tmux" || p.Status != proto.Exited && p.Status != proto.Failed {
			return true
		}
	}
	return false
}

// tmuxViewer reports whether a session only shows tmux windows for the
// sidebar (kerod's tmux.show starts it): one with a pane of its own too
// stays in its project.
func tmuxViewer(s *proto.Session) bool {
	for i := range s.Panes {
		if !s.Panes[i].TmuxView() || s.Panes[i].TmuxPlaced() {
			return false
		}
	}
	return len(s.Panes) > 0
}

// newTmuxWindow makes a window in the host's tmux for a new session p
// would start: in the tmux session of its project, in its directory.
func (a *App) newTmuxWindow(h *host, p proto.CreateParams) {
	name := proto.DirName(p.Dir)
	if pr := a.project(p.Project); pr != nil {
		name = pr.Name
		if p.Dir == "" {
			p.Dir = pr.Dir
		}
	}
	if name == "" || name == "." || name == "/" {
		name = "lys"
	}
	tp := proto.TmuxNewParams{Session: name, Dir: p.Dir, Project: p.Project}
	if s := a.session(a.selected); s != nil && a.hostOf(s.ID) == h {
		// Shown on its own only: a pane of a project stays as it is.
		if tmuxViewer(s) {
			tp.Viewer = s.ID
		}
		// Shown a tmux window, the new one goes in its tmux session, the
		// one the user looks at.
		if shown := a.tmuxShown(h); shown != "" {
			for _, w := range h.tmux {
				if w.Pane == shown {
					tp.Session = w.Session
				}
			}
		}
	}
	a.callTmuxNew(h, tp)
}

// newTmuxWindowIn makes a window in a tmux window's session, in its
// directory, and shows it.
func (a *App) newTmuxWindowIn(h *host, w proto.TmuxWindow) {
	tp := proto.TmuxNewParams{Session: w.Session, Dir: w.Dir}
	if s := a.session(a.selected); s != nil && a.hostOf(s.ID) == h && tmuxViewer(s) {
		tp.Project, tp.Viewer = s.Project, s.ID
	}
	a.callTmuxNew(h, tp)
}

// tmuxSafeName is a name as kerod gives it to a tmux session
// (tmuxSessionName there): tmux gives . and : meanings of their own.
func tmuxSafeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '.' || r == ':' || r < ' ' {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" {
		return "lys"
	}
	return name
}

// newClaudeIn starts Claude Code in a new window of w's tmux session, in
// w's folder: typed into its shell, which stays after Claude.
func (a *App) newClaudeIn(h *host, w proto.TmuxWindow) {
	tp := proto.TmuxNewParams{Session: w.Session, Dir: w.Dir, Run: "claude"}
	if s := a.session(a.selected); s != nil && a.hostOf(s.ID) == h && tmuxViewer(s) {
		tp.Project, tp.Viewer = s.Project, s.ID
	}
	a.callTmuxNew(h, tp)
}

// callTmuxNew asks the host's kerod for a tmux window, and shows the
// session that shows it.
func (a *App) callTmuxNew(h *host, tp proto.TmuxNewParams) {
	cl := h.cl
	if cl == nil {
		return
	}
	go func() {
		var s proto.Session
		err := cl.Call("tmux.new", tp, &s)
		a.update(func() {
			if err != nil {
				a.toast(err.Error())
				return
			}
			a.addPending(h, s)
			a.selectSession(s.ID)
		})
	}()
}

// dirName is a folder's last name: ~ for the home folder itself, / for
// the root.
func dirName(d string) string {
	t := strings.TrimRight(d, "/\\")
	if t == "" {
		return d
	}
	if i := strings.LastIndexAny(t, "/\\"); i >= 0 && i < len(t)-1 {
		return t[i+1:]
	}
	return t
}

// tmuxName is a window's name in the sidebar: the title its agent sets,
// without the mark of its state (✳, or a spinner's frame); else, as a
// shell's title is the host's name, the window's name.
func tmuxName(w proto.TmuxWindow) string {
	t := strings.TrimLeftFunc(w.Title, func(r rune) bool {
		return r == '✳' || r >= 0x2800 && r <= 0x28FF || unicode.IsSpace(r)
	})
	if w.Agent != "" && t != "" && !(w.Named && w.Name != "") {
		return t
	}
	if w.Name != "" {
		return w.Name
	}
	return w.Session
}

// tmuxWindowName is the name the sidebar gives the tmux window a pane
// shows, "" for a pane showing none or one not listed.
func (h *host) tmuxWindowName(p *proto.Pane) string {
	if h == nil || p == nil || p.Tmux == "" {
		return ""
	}
	for _, w := range h.tmux {
		if w.Pane == p.Tmux {
			return tmuxName(w)
		}
	}
	return ""
}

// sessionName is the name a session shows: beside panes of its own, a
// tmux window names it while the user is in it, as a focused program
// does.
func (a *App) sessionName(s *proto.Session) string {
	// An unnamed session is named by its focused pane: the tmux window it
	// shows, typed or dropped, follows what the pane shows.
	if s.Name == "" && (a.set.SessionName == "" || a.set.SessionName == proto.NameFocused) {
		if n := a.hostOf(s.ID).tmuxWindowName(s.FocusPane()); n != "" {
			return n
		}
	}
	return s.DisplayName(a.set.SessionName)
}

// tmuxPlace is where a pane of a project shows a tmux window.
type tmuxPlace struct {
	session, pane, project string
	onScreen               bool // shown on its own, and looked at
}

func (p *tmuxPlace) label() string {
	if p.onScreen {
		return locales.TmuxOnScreen()
	}
	return locales.TmuxShownIn(p.project)
}

// tmuxPlaces are the tmux windows (by their tmux pane) that panes of the
// host's projects show, by the user's drag, split or typed tmux: a view
// on its own, which the tmux row itself stands for, is none.
func (a *App) tmuxPlaces(h *host) map[string]*tmuxPlace {
	places := map[string]*tmuxPlace{}
	for i := range a.st.Sessions {
		s := &a.st.Sessions[i]
		if a.hostOf(s.ID) != h || a.tmuxHidden(h, s) {
			continue
		}
		name := ""
		if pr := a.project(s.Project); pr != nil {
			name = pr.Name
		}
		for _, p := range s.Panes {
			if p.Tmux == "" {
				continue
			}
			// The selected session's, of several.
			if old := places[p.Tmux]; old == nil || s.ID == a.selected {
				places[p.Tmux] = &tmuxPlace{session: s.ID, pane: p.ID, project: name}
			}
		}
	}
	return places
}

// tmuxDivider heads a host's tmux sessions, apart from its projects.
func tmuxDivider(c *ui.Context, pal *palette, h *host, first bool) {
	top := float32(16)
	if first {
		top = 2
	}
	inset := float32(rowInset)
	if pal.dark {
		inset++
	}
	ui.Row(c.Key("tmux-divider-"+h.name)).Height(18).Margin(top, 0, 0, 0).Padding(0, 6, 0, inset).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "tmux").FontSize(11).FontWeight(600).TextColor(pal.textFaint).SingleLine().Shrink(0)
		ui.Box(c).Height(1).Grow(1).Background(pal.textFaint.Alpha(0.25))
	})
}

// tmuxAddress is the tmux window a pane shows, as "session:index", ""
// for none or one not listed.
func (h *host) tmuxAddress(p *proto.Pane) string {
	if h == nil || p == nil || p.Tmux == "" {
		return ""
	}
	for _, w := range h.tmux {
		if w.Pane == p.Tmux {
			return w.Session + ":" + itoa(w.Index)
		}
	}
	return ""
}

// tmuxShowParams asks kerod to show w on its own: in the view on its own
// the user looks at, never in a pane of a project, which a click leaves
// as it is.
func (a *App) tmuxShowParams(h *host, w proto.TmuxWindow) proto.TmuxShowParams {
	p := proto.TmuxShowParams{Session: w.Session, Index: w.Index, Pane: w.Pane, Name: tmuxName(w), Dir: w.Dir, Bar: tmuxBar(h)}
	if s := a.session(a.selected); s != nil && a.hostOf(s.ID) == h && tmuxViewer(s) {
		p.Viewer, p.Project = s.ID, s.Project
	}
	return p
}

// placeTmux shows the window of tmux pane in a pane, as p asks: a new
// session of a project, a new pane beside another, or in place of the
// window a pane shows. The user is put in it.
func (a *App) placeTmux(h *host, pane string, p proto.TmuxShowParams) {
	a.placeTmuxIn(h, pane, p, true)
}

// placeTmuxIn is placeTmux; go tells whether the user is put in the pane.
func (a *App) placeTmuxIn(h *host, pane string, p proto.TmuxShowParams, go_ bool) {
	var w proto.TmuxWindow
	found := false
	for _, x := range h.tmux {
		if x.Pane == pane {
			w, found = x, true
		}
	}
	if !found {
		return
	}
	if h.remote() && h.conn != connReady {
		a.toast(locales.HostNotConnected(h.label()))
		return
	}
	p.Session, p.Index, p.Pane, p.Name, p.Dir, p.Bar = w.Session, w.Index, w.Pane, tmuxName(w), w.Dir, tmuxBar(h)
	if a.tmuxPlaceFn != nil {
		a.tmuxPlaceFn(h, p)
		return
	}
	cl, gen := h.cl, h.gen
	if cl == nil {
		return
	}
	go func() {
		var ns proto.Session
		err := cl.Call("tmux.show", p, &ns)
		a.update(func() {
			if h.gen != gen {
				return
			}
			if err != nil {
				a.toast(err.Error())
				return
			}
			a.replaceSession(h, ns)
			if !tmuxPlacedAsAsked(p, ns) {
				// A lysd before drops took it for a click.
				a.toast(locales.TmuxDropNeedsUpdate(h.label()))
			}
			if !go_ {
				return
			}
			a.selectSession(ns.ID)
			if a.focus == nil {
				a.focus = map[string]string{}
			}
			focus := ns.Focus
			if p.Into != "" {
				focus = p.Into
			}
			if focus != "" {
				a.focus[ns.ID] = focus
				a.ensureTerm(focus)
				a.focusPane(focus)
			}
		})
	}()
}

// goToPane selects a session and puts the user in its pane.
func (a *App) goToPane(sid, pid string) {
	a.defer_(func() {
		if s := a.session(sid); s != nil && s.PaneByID(pid) != nil {
			a.setFocus(s, pid)
			a.selectSession(sid)
			a.focusPane(pid)
		}
	})
}

// tmuxPlacedAsAsked reports whether lysd's answer to a drop is what a lysd
// that knows drops gives: a pane the user put the window in.
func tmuxPlacedAsAsked(p proto.TmuxShowParams, ns proto.Session) bool {
	switch {
	case p.Into != "":
		return ns.PaneByID(p.Into) != nil
	case p.Split != "":
		pn := ns.PaneByID(ns.CreatedPane)
		return pn != nil && pn.TmuxPlaced()
	case p.New:
		return len(ns.Panes) == 1 && ns.Panes[0].TmuxPlaced()
	}
	return true
}

// tmuxAddrChip marks a row whose pane shows a tmux window, by where it is
// in tmux ("tmux cto:1"); nothing for "".
func tmuxAddrChip(c *ui.Context, pal *palette, addr string) {
	if addr == "" {
		return
	}
	ui.Row(c.Key("tmux-chip")).Height(16).Padding(0, 5).Radius(4).AlignItems(ui.Center).Shrink(3).MinWidth(24).MaxWidth(120).
		Background(pal.accent.Alpha(0.12)).Children(func() {
		ui.Text(c, "tmux "+addr).FontSize(11).FontWeight(500).TextColor(pal.accent).SingleLine().Ellipsis("…").MinWidth(0)
	})
}

// tmuxSplit reports whether the tmux window a pane shows is split into
// panes.
func (h *host) tmuxSplit(p *proto.Pane) bool {
	if h == nil || p == nil || p.Tmux == "" {
		return false
	}
	for _, w := range h.tmux {
		if w.Pane == p.Tmux || w.Window == p.Tmux || w.Session+":"+itoa(w.Index) == p.Tmux {
			return w.Panes > 1
		}
	}
	return false
}
