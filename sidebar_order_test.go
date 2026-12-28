package main

import (
	"slices"
	"testing"

	"kero/internal/proto"
)

// tmuxView adds a session that shows a host's tmux window, and selects it.
func tmuxView(a *App, h *host, pane string) {
	cmd := []string{"lys", "__tmux"}
	p := proto.Pane{ID: "vp-" + pane, Tmux: pane, Command: cmd, Process: "tmux", Status: proto.Working, Progress: -1}
	s := proto.Session{ID: "v-" + pane, Pane: p, Panes: []proto.Pane{p}}
	a.st.Sessions = append(a.st.Sessions, s)
	a.own(h, s)
	a.selected = "v-" + pane
}

// shows records the tmux windows showTmux is asked for, by pane.
func shows(a *App) *[]string {
	var got []string
	a.tmuxShowFn = func(_ *host, w proto.TmuxWindow) { got = append(got, w.Pane) }
	return &got
}

// Next and Previous Session go through the tmux windows as the sidebar
// lists them, after the sessions.
func TestSelectOffsetTmux(t *testing.T) {
	a, h := tmuxTestApp(t)
	got := shows(a)
	a.selectOffset(1)
	if !slices.Equal(*got, []string{"%1"}) {
		t.Fatalf("from demo, next showed %q", *got)
	}
	tmuxView(a, h, "%1")
	a.selectOffset(1)
	if !slices.Equal(*got, []string{"%1", "%2"}) {
		t.Fatalf("from api, next showed %q", *got)
	}
	a.selectOffset(-1)
	if a.selected != "s1" {
		t.Errorf("from api, previous selected %q, want demo", a.selected)
	}
	// ⌘3 is the third row: web.
	tmuxView(a, h, "%1")
	a.selectNumber(2)
	if (*got)[len(*got)-1] != "%2" {
		t.Errorf("⌘3 showed %q", *got)
	}
	// A folded session's windows are no rows.
	a.prefs.Collapsed = map[string]bool{"tmux:" + h.name + ":work": true}
	*got = nil
	a.selected = "s1"
	a.selectOffset(1)
	if !slices.Equal(*got, []string{"%3"}) {
		t.Errorf("past folded work, next showed %q", *got)
	}
}

// Rename Session on a view renames the tmux window it shows; Close
// Session closes the view and shows the next row.
func TestRenameCloseShownTmux(t *testing.T) {
	a, h := tmuxTestApp(t)
	got := shows(a)
	tmuxView(a, h, "%2")
	a.run("session.rename", nil)
	if a.tmuxRenaming != tmuxKey(h, h.tmux[1]) || a.renameBuf != "web" || a.renaming != "" {
		t.Fatalf("renaming %q %q, session %q", a.tmuxRenaming, a.renameBuf, a.renaming)
	}
	a.tmuxRenaming = ""
	a.set.ConfirmClose = true
	a.closeSession(a.selected, true)
	if a.confirm != nil {
		t.Fatal("closing a view asks, as if it ended what runs in tmux")
	}
	if a.session("v-%2") != nil || !slices.Equal(*got, []string{"%3"}) {
		t.Errorf("view kept %v, shown %q", a.session("v-%2") != nil, *got)
	}
	// The last view, before only a lost host's windows: the row before
	// takes its place, not a window showTmux can't show.
	box := offlineBox(t, a)
	a.st.Sessions = slices.DeleteFunc(a.st.Sessions, func(s proto.Session) bool { return s.ID == "rs-box" })
	a.mergeState(box, proto.State{})
	tmuxView(a, h, "%3")
	*got = nil
	a.closeSession(a.selected, true)
	if !slices.Equal(*got, []string{"%2"}) {
		t.Errorf("shown %q, want web", *got)
	}
}

// The footer's jumps cycle one list, sessions and tmux windows in the
// sidebar's order, and unfold what hides the window gone to.
func TestJumpToTmux(t *testing.T) {
	a, h := tmuxTestApp(t)
	got := shows(a)
	a.st.Sessions[0].Status = proto.Waiting
	two := a.st.Sessions[0]
	two.ID, two.Panes = "s2", []proto.Pane{{ID: "c", Status: proto.Waiting, Progress: -1}}
	a.st.Sessions = append(a.st.Sessions, two)
	a.mergeState(h, a.st)
	h.tmux[0].Status, h.tmux[2].Status = proto.Waiting, proto.Waiting
	// A lost host's waiting window, which showTmux can't show, is passed.
	box := offlineBox(t, a)
	box.tmux[0].Status = proto.Waiting
	a.st.Sessions = slices.DeleteFunc(a.st.Sessions, func(s proto.Session) bool { return s.ID == "rs-box" })
	a.mergeState(box, proto.State{})
	a.prefs.Collapsed = map[string]bool{"tmux:" + h.name + ":board": true}
	a.prefs.TmuxHidden = map[string]bool{h.name + ":board": true}
	var visits []string
	for range 4 {
		if !a.jumpTo(footerWaiting, tmuxWaiting) {
			t.Fatal("nothing to jump to")
		}
		if len(*got) > 0 {
			p := (*got)[len(*got)-1]
			visits = append(visits, p)
			*got = nil
			tmuxView(a, h, p)
		} else {
			visits = append(visits, a.selected)
		}
	}
	if want := []string{"s2", "%1", "%3", "s1"}; !slices.Equal(visits, want) {
		t.Fatalf("visited %q, want %q", visits, want)
	}
	if a.prefs.Collapsed["tmux:"+h.name+":board"] || !a.prefs.Collapsed["tmuxhidden:"+h.name] {
		t.Errorf("board's window not unfolded: %v", a.prefs.Collapsed)
	}
}

// Go to Session lists the tmux windows too.
func TestPaletteTmux(t *testing.T) {
	a, _ := tmuxTestApp(t)
	got := shows(a)
	for _, it := range a.paletteItems() {
		if it.title == "cto" {
			it.run()
		}
	}
	if !slices.Equal(*got, []string{"%3"}) {
		t.Errorf("the palette's cto showed %q", *got)
	}
}

// offlineBox adds a host the app lost, with tmux windows, after this one.
func offlineBox(t *testing.T, a *App) *host {
	box := withHost(t, a, "box")
	box.conn = connConnecting
	box.tmux = []proto.TmuxWindow{{Session: "ops", Index: 1, Name: "deploy", Pane: "%1", Dir: "/srv"}, {Session: "ops", Index: 2, Name: "logs", Pane: "%2", Dir: "/srv"}}
	return box
}

// Next and Previous go past a lost host's tmux windows, which showTmux
// can't show, and round the ends.
func TestSelectOffsetOfflineHost(t *testing.T) {
	a, h := tmuxTestApp(t)
	got := shows(a)
	offlineBox(t, a)
	tmuxView(a, h, "%3") // cto, the last of this machine's
	a.selectOffset(1)
	// box's session row comes next, then its offline windows.
	if a.selected != "rs-box" {
		t.Fatalf("from cto, next selected %q, shown %q", a.selected, *got)
	}
	a.selectOffset(1)
	if a.selected != "s1" || len(*got) != 0 || a.pendingToast != "" {
		t.Errorf("past box's windows, next selected %q, shown %q, toast %q", a.selected, *got, a.pendingToast)
	}
	a.selectOffset(-1)
	if a.selected != "rs-box" {
		t.Errorf("previous from demo, round the start, selected %q", a.selected)
	}
	// ⌘ on a lost host's window does nothing; on the session shown, selects it.
	items := a.sideItems(true)
	a.selectNumber(len(items) - 1)
	if a.selected != "rs-box" || len(*got) != 0 {
		t.Errorf("⌘ on box's window: selected %q, shown %q", a.selected, *got)
	}
}

// Closing the last session, before a lost host's windows, selects the
// session before; killing a session of two windows shows neither.
func TestCloseBeforeOfflineAndKill(t *testing.T) {
	a, h := tmuxTestApp(t)
	got := shows(a)
	h.tmux = nil
	offlineBox(t, a)
	a.selected = "rs-box"
	a.endSession("rs-box", proto.CloseParams{ID: "rs-box"})
	if a.selected != "s1" || len(*got) != 0 {
		t.Fatalf("selected %q, shown %q", a.selected, *got)
	}
	b, h2 := tmuxTestApp(t)
	got = shows(b)
	tmuxView(b, h2, "%1") // work's api; work has web too
	b.tmuxSessionKilled(h2, "work", b.tmuxViewers(h2, h2.tmux[:2]))
	if !slices.Equal(*got, []string{"%3"}) {
		t.Errorf("after killing work, shown %q, want board's cto", *got)
	}
}

// Rename Session on a view still starting renames nothing.
func TestRenameStartingView(t *testing.T) {
	a, h := tmuxTestApp(t)
	tmuxView(a, h, "%9")
	a.run("session.rename", nil)
	if a.renaming != "" || a.tmuxRenaming != "" {
		t.Errorf("renaming %q, tmux %q", a.renaming, a.tmuxRenaming)
	}
}
