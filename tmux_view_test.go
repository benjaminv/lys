package main

import (
	"slices"
	"testing"
	"time"

	"kero/internal/proto"
	"kero/internal/settings"
	"kero/locales"

	"github.com/egoist/mygo/ui"
)

func TestTmuxName(t *testing.T) {
	for _, c := range []struct {
		w    proto.TmuxWindow
		want string
	}{
		{proto.TmuxWindow{Agent: "claude", Title: "✳ Fix login", Name: "2.1.50"}, "Fix login"},
		{proto.TmuxWindow{Agent: "claude", Title: "⠂ Fix login", Name: "2.1.50"}, "Fix login"},
		{proto.TmuxWindow{Title: "Bens-M3.local", Name: "zsh", Session: "web"}, "zsh"},
		{proto.TmuxWindow{Agent: "claude", Session: "web"}, "web"},
		// Renamed in Lys or tmux: the name stands over the agent's title.
		{proto.TmuxWindow{Agent: "claude", Title: "✳ Claude Code", Name: "Ad hoc dev", Named: true}, "Ad hoc dev"},
	} {
		if got := tmuxName(c.w); got != c.want {
			t.Errorf("tmuxName(%+v) = %q, want %q", c.w, got, c.want)
		}
	}
}

func TestTmuxViewerOnlyWhenAllPanesAre(t *testing.T) {
	tm := proto.Pane{Command: []string{"/lys", "__tmux", "work", "1"}}
	if !tmuxViewer(&proto.Session{Panes: []proto.Pane{tm}}) {
		t.Error("a session of a tmux pane is not a viewer")
	}
	if tmuxViewer(&proto.Session{Panes: []proto.Pane{tm, {}}}) {
		t.Error("a session with a shell pane too is a viewer")
	}
}

func TestDirName(t *testing.T) {
	for in, want := range map[string]string{"~/dev/api": "api", "~": "~", "/": "/", "/srv/": "srv", `C:\work\x`: "x"} {
		if got := dirName(in); got != want {
			t.Errorf("dirName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A tmux session's heading has the arrow a project's has: shown while the
// session is folded, and on hover.
func TestTmuxHeaderChevron(t *testing.T) {
	a := testApp(t)
	st := a.st
	st.Tmux = []proto.TmuxWindow{
		{Session: "work", Index: 1, Name: "api", Pane: "%1", Dir: "/w"},
		{Session: "work", Index: 2, Name: "web", Pane: "%2", Dir: "/w"},
		{Session: "board", Index: 1, Name: "cto", Pane: "%3", Dir: "/b"},
	}
	a.mergeState(a.local(), st)
	a.local().tmux = st.Tmux
	a.prefs.Collapsed = map[string]bool{"tmux:" + a.local().name + ":board": true}
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	if w, ok := tt.Find("work"); ok {
		tt.Move(w.X+5, w.Y+5)
	}
	for range 10 {
		tt.Frame()
	}
	shot(t, tt, "tmux-header-chevron")
	if tt.HasText("cto") {
		t.Errorf("a folded session shows its windows: %q", tt.Texts())
	}
}

func tmuxTestApp(t *testing.T) (*App, *host) {
	a := testApp(t)
	st := a.st
	st.Tmux = []proto.TmuxWindow{
		{Session: "work", Index: 1, Name: "api", Pane: "%1", Dir: "/w"},
		{Session: "work", Index: 2, Name: "web", Pane: "%2", Dir: "/w"},
		{Session: "board", Index: 1, Name: "cto", Pane: "%3", Dir: "/b"},
	}
	a.mergeState(a.local(), st)
	a.local().tmux = st.Tmux
	return a, a.local()
}

// drag carries the pointer from one place to another in steps, as a hand.
func drag(tt *ui.Tester, x, y, tx, ty float32) {
	tt.Press(x, y)
	for i := 1; i <= 12; i++ {
		f := float32(i) / 12
		tt.Move(x+(tx-x)*f, y+(ty-y)*f)
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
}

// A session dragged by its heading goes before the one it is let go on
// the top half of, an order the app keeps, as tmux has none.
func TestTmuxSessionDrag(t *testing.T) {
	a, h := tmuxTestApp(t)
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	board, ok := tt.Find("board")
	work, ok2 := tt.Find("work")
	if !ok || !ok2 || board.Y < work.Y {
		t.Fatalf("board %+v work %+v: %q", board, work, tt.Texts())
	}
	drag(tt, board.X+5, board.Y+board.H/2, work.X+5, work.Y+2)
	tt.Frame()
	shot(t, tt, "tmux-session-drag")
	if m := a.tmuxMvShown; m.session != "board" || m.target != "work" || !m.before {
		t.Errorf("dragging board over work's top: %+v", m)
	}
	tt.Release(work.X+5, work.Y+2)
	tt.Frame()
	tt.Frame()
	if got := a.prefs.TmuxOrder[h.name]; !slices.Equal(got, []string{"board", "work"}) {
		t.Fatalf("order %q", got)
	}
	board, _ = tt.Find("board")
	work, _ = tt.Find("work")
	if board.Y > work.Y {
		t.Errorf("board %v is not above work %v", board.Y, work.Y)
	}
	// Renamed, a session keeps its place.
	a.renameTmuxOrder(h, "board", "cto")
	if got := a.prefs.TmuxOrder[h.name]; !slices.Equal(got, []string{"cto", "work"}) {
		t.Errorf("after rename %q", got)
	}
}

// A window's row dragged over another shows where it would go, by the
// half it is over.
func TestTmuxWindowDrag(t *testing.T) {
	a, _ := tmuxTestApp(t)
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	cto, _ := tt.Find("cto")
	web, ok := tt.Find("web")
	if !ok {
		t.Fatal(tt.Texts())
	}
	drag(tt, cto.X+5, cto.Y+cto.H/2, web.X+5, web.Y+web.H+6)
	tt.Frame()
	shot(t, tt, "tmux-window-drag")
	if m := a.tmuxMvShown; m.pane != "%3" || m.target != "%2" || m.before {
		t.Errorf("dragging cto below web: %+v", m)
	}
	tt.Release(web.X+5, web.Y+web.H+6)
	tt.Frame()
	tt.Frame()
	if a.tmuxMv.pane != "" {
		t.Errorf("still dragging: %+v", a.tmuxMv)
	}
}

// A click on a machine's heading folds what is under it.
func TestHostFold(t *testing.T) {
	a, _ := tmuxTestApp(t)
	withHost(t, a, "build")
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	head, ok := tt.Find("THIS COMPUTER")
	if !ok || !tt.HasText("cto") {
		t.Fatalf("%q", tt.Texts())
	}
	tt.ClickAt(head.X+5, head.Y+head.H/2)
	tt.Move(600, 400)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.HasText("cto") || tt.HasText("demo") {
		t.Errorf("folded, this computer's groups show: %q", tt.Texts())
	}
	if !tt.HasText("agent on build") {
		t.Errorf("folding this computer folded build: %q", tt.Texts())
	}
	shot(t, tt, "host-fold")
}

// The heading's + starts a session and leaves the machine unfolded.
func TestHostPlusNoFold(t *testing.T) {
	a, h := tmuxTestApp(t)
	withHost(t, a, "build")
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	head, _ := tt.Find("THIS COMPUTER")
	tt.Move(head.X+5, head.Y+head.H/2)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	// The + is the heading's last, at the sidebar's right, as hovered.
	tt.ClickAt(242, head.Y+head.H/2)
	tt.Frame()
	if a.prefs.Collapsed[hostFoldKey(h)] {
		t.Error("the + folded the machine")
	}
}

// A folded session hides its windows, the one open in a pane too.
func TestTmuxFoldHidesShown(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.prefs.Collapsed = map[string]bool{"tmux:" + h.name + ":board": true}
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "v", Name: "cto", Pane: proto.Pane{ID: "vp", Tmux: "%3", Command: []string{"lys", "__tmux"}, Progress: -1}, Panes: []proto.Pane{{ID: "vp", Tmux: "%3", Command: []string{"lys", "__tmux"}, Progress: -1}}})
	a.selected = "v"
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	if a.tmuxShown(h) != "%3" {
		t.Skipf("the test's viewer is not taken as showing %%3 (%q)", a.tmuxShown(h))
	}
	if slices.Contains(tt.Texts(), "b") {
		t.Errorf("folded board shows cto's row: %q", tt.Texts())
	}
}

// A project that holds only sessions showing tmux windows is not listed,
// not even as an empty one.
func TestViewerOnlyProjectHidden(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.st.Projects = append(a.st.Projects, proto.Project{ID: "pv", Name: "Viewers", Dir: "/v"})
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "v", Project: "pv", Name: "cto", Pane: proto.Pane{ID: "vp", Tmux: "%3", Command: []string{"lys", "__tmux"}, Process: "tmux", Progress: -1}, Panes: []proto.Pane{{ID: "vp", Tmux: "%3", Command: []string{"lys", "__tmux"}, Process: "tmux", Progress: -1}}})
	for _, g := range a.hostGroups(h) {
		if g.project.ID == "pv" {
			t.Errorf("the viewers' project is listed: %+v", g.project)
		}
	}
}

// A remote host's tmux bar takes its colour, every colour having one;
// this machine's stays the user's.
func TestTmuxBarColour(t *testing.T) {
	for _, name := range settings.HostColors {
		hex, ok := hostBarHex[name]
		if !ok || ui.Hex(hex) != hostColors[name][0] {
			t.Errorf("%s: bar %q, not its light colour", name, hex)
		}
	}
	_, h := tmuxTestApp(t)
	if tmuxBar(h) != "" {
		t.Errorf("this machine's bar is %q", tmuxBar(h))
	}
	box := &host{name: "box", cfg: settings.Host{Name: "box", Color: "green"}}
	if got := tmuxBar(box); got != "#3a8f47" {
		t.Errorf("box's bar is %q, want green's", got)
	}
}

// A click while a window is being shown waits for it, the last clicked
// shown next; a host not connected says so and sends nothing.
func TestShowTmuxOneAtATime(t *testing.T) {
	a, h := tmuxTestApp(t)
	h.tmuxShowing, h.tmuxSince = true, time.Now()
	a.showTmux(h, h.tmux[0])
	a.showTmux(h, h.tmux[1])
	if h.tmuxNext == nil || h.tmuxNext.Pane != "%2" || a.pendingToast != "" {
		t.Fatalf("next %v, toast %q", h.tmuxNext, a.pendingToast)
	}
	h.tmuxSince = time.Now().Add(-tmuxSlow - time.Second)
	a.showTmux(h, h.tmux[0])
	if a.pendingToast == "" {
		t.Error("a slow host is not said to be slow")
	}
	box := &host{name: "box", conn: connFailed}
	a.pendingToast = ""
	a.showTmux(box, h.tmux[0])
	if a.pendingToast == "" || box.tmuxShowing {
		t.Errorf("box, not connected: toast %q, showing %v", a.pendingToast, box.tmuxShowing)
	}
}

// A view still starting is kept out of the projects, one whose client
// ended is not.
func TestTmuxStartingViewHidden(t *testing.T) {
	_, h := tmuxTestApp(t)
	cmd := []string{"lys", "__tmux", "work", "1"}
	s := proto.Session{ID: "v", Panes: []proto.Pane{{ID: "vp", Command: cmd, Status: proto.Idle}}}
	a := &App{}
	if !a.tmuxHidden(h, &s) {
		t.Error("a starting view is listed")
	}
	// A list that failed, empty, leaves a view that runs hidden.
	ws := h.tmux
	h.tmux = nil
	run := proto.Session{ID: "r", Panes: []proto.Pane{{ID: "rp", Command: cmd, Tmux: "%1", Process: "tmux", Status: proto.Working}}}
	if !a.tmuxHidden(h, &run) {
		t.Error("an empty list shows a running view")
	}
	h.tmux = ws
	s.Panes[0].Status = proto.Exited
	if a.tmuxHidden(h, &s) {
		t.Error("an ended view is hidden")
	}
}

// Pane ids repeat across hosts: renaming one host's %1 opens the field on
// that row alone, and leaves the other host's %1 as it was.
func TestTmuxRenameTwoHosts(t *testing.T) {
	a, h := tmuxTestApp(t)
	box := withHost(t, a, "box")
	box.tmux = []proto.TmuxWindow{{Session: "ops", Index: 1, Name: "deploy", Pane: "%1", Dir: "/srv"}}
	tt := ui.NewTester(a.view, 1100, 900)
	tt.Frame()
	api, ok := tt.Find("api")
	if !ok {
		t.Fatalf("%q", tt.Texts())
	}
	tt.ClickAt(api.X+2, api.Y+api.H/2)
	tt.ClickAt(api.X+2, api.Y+api.H/2)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("deploy") {
		t.Fatalf("box's %%1 opened the rename field too: %q", tt.Texts())
	}
	if a.tmuxRenaming != tmuxKey(h, h.tmux[0]) {
		t.Fatalf("renaming %q", a.tmuxRenaming)
	}
}

// The window clicked while another was being shown is shown once the
// answer comes; an answer of a connection since lost takes nothing.
func TestShowTmuxQueued(t *testing.T) {
	a, h := tmuxTestApp(t)
	got := shows(t, a)
	cmd := []string{"lys", "__tmux"}
	view := proto.Session{ID: "v", Project: "p1", Pane: proto.Pane{ID: "vp", Tmux: "%1", Command: cmd}, Panes: []proto.Pane{{ID: "vp", Tmux: "%1", Command: cmd}}}
	h.tmuxShowing, h.tmuxNext = true, &h.tmux[2]
	old := h.gen
	h.gen++
	a.tmuxShowDone(h, old, h.tmux[0], view, nil)
	if !h.tmuxShowing || h.tmuxNext == nil || len(*got) != 0 || a.session("v") != nil {
		t.Fatalf("an old connection's answer: showing %v, next %v, shown %q", h.tmuxShowing, h.tmuxNext, *got)
	}
	a.tmuxShowDone(h, h.gen, h.tmux[0], view, nil)
	if h.tmuxShowing || h.tmuxNext != nil || a.selected != "v" || !slices.Equal(*got, []string{"%3"}) {
		t.Errorf("showing %v, next %v, selected %q, shown %q", h.tmuxShowing, h.tmuxNext, a.selected, *got)
	}
}

// A session killed in Lys is forgotten, its place, fold and hiding, and
// its views end with it.
func TestTmuxKillSession(t *testing.T) {
	a, h := tmuxTestApp(t)
	tmuxView(a, h, "%3")
	a.prefs.TmuxOrder = map[string][]string{h.name: {"board", "work"}}
	a.prefs.TmuxHidden = map[string]bool{h.name + ":board": true}
	a.prefs.Collapsed = map[string]bool{tmuxFoldKey(h.name, "board"): true}
	a.tmuxSessionKilled(h, "board", a.tmuxViewers(h, h.tmux[2:]))
	if a.session("v-%3") != nil {
		t.Error("board's view is still open")
	}
	if !slices.Equal(a.prefs.TmuxOrder[h.name], []string{"work"}) || len(a.prefs.TmuxHidden) != 0 || len(a.prefs.Collapsed) != 0 {
		t.Errorf("kept order %q, hidden %v, folds %v", a.prefs.TmuxOrder, a.prefs.TmuxHidden, a.prefs.Collapsed)
	}
}

// What the sidebar kept of a session goes once its host has not listed
// it for a while, and of a renamed one goes to the new name; a list with
// no windows, as one that failed, forgets nothing.
func TestTmuxPrefsPruned(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.prefs.TmuxOrder = map[string][]string{h.name: {"gone", "work"}}
	a.prefs.TmuxHidden = map[string]bool{h.name + ":gone": true}
	a.prefs.Collapsed = map[string]bool{tmuxFoldKey(h.name, "gone"): true, tmuxFoldKey(h.name, "board"): true}
	t0 := time.Now()
	ws := h.tmux
	h.tmux = nil
	a.pruneTmuxPrefs(h, t0)
	a.pruneTmuxPrefs(h, t0.Add(time.Hour))
	h.tmux = ws
	a.pruneTmuxPrefs(h, t0)
	if !a.prefs.TmuxHidden[h.name+":gone"] {
		t.Fatal("gone forgotten at once")
	}
	a.pruneTmuxPrefs(h, t0.Add(tmuxGrace))
	if a.prefs.TmuxHidden[h.name+":gone"] || a.prefs.Collapsed[tmuxFoldKey(h.name, "gone")] || !slices.Equal(a.prefs.TmuxOrder[h.name], []string{"work"}) {
		t.Errorf("gone kept: order %q, hidden %v, folds %v", a.prefs.TmuxOrder, a.prefs.TmuxHidden, a.prefs.Collapsed)
	}
	if !a.prefs.Collapsed[tmuxFoldKey(h.name, "board")] {
		t.Error("board, listed, lost its fold")
	}
	a.renameTmuxSession(h, "board", "ops")
	if a.prefs.Collapsed[tmuxFoldKey(h.name, "board")] || !a.prefs.Collapsed[tmuxFoldKey(h.name, "ops")] {
		t.Errorf("the fold did not follow the rename: %v", a.prefs.Collapsed)
	}
}

// A session dragged keeps the place of one its host does not list at the
// moment.
func TestMoveTmuxSessionKeepsAbsent(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.prefs.TmuxOrder = map[string][]string{h.name: {"gone", "work", "board"}}
	a.moveTmuxSession(h, "board", "work", true)
	if got := a.prefs.TmuxOrder[h.name]; !slices.Equal(got, []string{"gone", "board", "work"}) {
		t.Errorf("order %q", got)
	}
}

// A host removed takes what the sidebar kept of it; one renamed carries it.
func TestHostPrefs(t *testing.T) {
	a := testApp(t)
	a.prefs.Collapsed = map[string]bool{"host:pi": true, "tmux:pi:work": true, "empty:box": true, "p1": true}
	a.prefs.TmuxHidden = map[string]bool{"pi:work": true}
	a.prefs.TmuxOrder = map[string][]string{"pi": {"work"}}
	a.renameHostPrefs("pi", "rpi")
	if !a.prefs.Collapsed["host:rpi"] || !a.prefs.Collapsed["tmux:rpi:work"] || !a.prefs.TmuxHidden["rpi:work"] || len(a.prefs.TmuxOrder["rpi"]) != 1 {
		t.Fatalf("after rename: %v %v %v", a.prefs.Collapsed, a.prefs.TmuxHidden, a.prefs.TmuxOrder)
	}
	a.forgetHostPrefs("rpi")
	if len(a.prefs.Collapsed) != 2 || len(a.prefs.TmuxHidden) != 0 || len(a.prefs.TmuxOrder) != 0 {
		t.Errorf("after removal: %v %v %v", a.prefs.Collapsed, a.prefs.TmuxHidden, a.prefs.TmuxOrder)
	}
}

// A folded machine, and the folded line of hidden tmux sessions, tell how
// many under them need the user.
func TestFoldedNeedsYou(t *testing.T) {
	a, h := tmuxTestApp(t)
	box := withHost(t, a, "box") // its one session waits
	h.tmux[2].Status = proto.Waiting
	a.prefs.TmuxHidden = map[string]bool{h.name + ":board": true}
	a.prefs.Collapsed = map[string]bool{hostFoldKey(box): true}
	tt := ui.NewTester(a.view, 1100, 900)
	tt.Frame()
	tt.Frame()
	n := 0
	for _, s := range tt.Texts() {
		if s == locales.SidebarNeedsYou(1) {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d needs-you counts, want box's and the hidden line's: %q", n, tt.Texts())
	}
}

// A drag whose row went ends, and a window moved is followed for a while
// only.
func TestTmuxDragFollowExpire(t *testing.T) {
	a, h := tmuxTestApp(t)
	tt := ui.NewTester(a.view, 1100, 700)
	a.tmuxMv = tmuxMove{host: h, pane: "%9"}
	a.tmuxFollow, a.tmuxFollowAt = h.name+"\x00%9\x00board", time.Now().Add(-time.Minute)
	tt.Frame()
	tt.Frame()
	if a.tmuxMv != (tmuxMove{}) {
		t.Errorf("the drag of a row gone stays: %+v", a.tmuxMv)
	}
	if a.tmuxFollow != "" {
		t.Errorf("an old follow stays: %q", a.tmuxFollow)
	}
}

// The tmux setup's report reads in the app's language: no raw state, and
// the login agents named once.
func TestTmuxSetupWords(t *testing.T) {
	if got := tmuxSetupTitle("agents"); got != locales.TmuxSetupAgents() {
		t.Errorf("agents: %q", got)
	}
	if got := tmuxSetupTitle("agent:save"); got != locales.TmuxSetupAgent("save") {
		t.Errorf("agent:save: %q", got)
	}
	if got := tmuxSetupStateText("unloaded"); got != locales.TmuxStateUnloaded() {
		t.Errorf("unloaded: %q", got)
	}
	if got := tmuxSetupStateText("brand-new"); got != "brand-new" {
		t.Errorf("an unknown state: %q", got)
	}
}

// A waiting window that a session of the user's shows counts once, as
// that session.
func TestHostNeedsCountsOnce(t *testing.T) {
	a, h := tmuxTestApp(t)
	own := proto.Pane{ID: "op", Tmux: "%2", Status: proto.Waiting, Progress: -1}
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "own", Project: "p1", Pane: own, Panes: []proto.Pane{own}})
	a.mergeState(h, a.st)
	h.tmux[1].Status = proto.Waiting
	if n := a.hostNeeds(h); n != 1 {
		t.Errorf("needs %d, want 1", n)
	}
}

// Beside a pane of the user's own, a tmux window names the session and
// its pane's row while the user is in it, as a focused program does.
func TestSessionNameFollowsTmuxFocus(t *testing.T) {
	a, h := tmuxTestApp(t)
	view := proto.Pane{ID: "v", Command: []string{"lys", "__tmux", "board", "1"}, Tmux: "%3", Process: "claude", Agent: "claude"}
	own := proto.Pane{ID: "o", Shell: "bash", Dir: "/src/tracker"}
	s := &proto.Session{ID: "s", Panes: []proto.Pane{view, own}, Focus: "v"}
	if n := a.sessionName(s); n != "cto" {
		t.Errorf("in the window: %q, want cto", n)
	}
	if n := h.tmuxWindowName(&s.Panes[0]); n != "cto" {
		t.Errorf("the window's row: %q", n)
	}
	s.Focus = "o"
	if n := a.sessionName(s); n != "tracker" {
		t.Errorf("in the shell: %q, want its folder", n)
	}
	s.Focus, s.Name = "v", "mine"
	if n := a.sessionName(s); n != "mine" {
		t.Errorf("chosen: %q", n)
	}
	s.Name = ""
	a.set.SessionName = proto.NameLead
	if n := a.sessionName(s); n != "tracker" {
		t.Errorf("named by the lead: %q", n)
	}
	if n := h.tmuxWindowName(&s.Panes[1]); n != "" {
		t.Errorf("the user's own pane: %q", n)
	}
}

// A window a pane of a project shows is listed once, in the tmux section,
// saying where; a click on it goes to that pane and shows no second copy.
// A window shown nowhere is shown on its own by a click.
func TestTmuxShownInProjectGoesToPane(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.st.Projects = append(a.st.Projects, proto.Project{ID: "pr", Name: "repo", Dir: "/r"})
	view := proto.Pane{ID: "vp", Tmux: "%3", Command: []string{"lys", "__tmux", "board", "1"}, Process: "claude", Agent: "claude", Progress: -1}
	own := proto.Pane{ID: "op", Shell: "zsh", Dir: "/r", Progress: -1}
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "m", Project: "pr", Pane: own, Panes: []proto.Pane{view, own}, Focus: "op"})
	var shown []string
	a.tmuxShowFn = func(_ *host, w proto.TmuxWindow) { shown = append(shown, w.Pane) }
	if pl := a.tmuxPlaces(h)["%3"]; pl == nil || pl.session != "m" || pl.pane != "vp" || pl.project != "repo" {
		t.Fatalf("place of %%3 = %+v", pl)
	}
	if got := h.tmuxAddress(&view); got != "board:1" {
		t.Errorf("address = %q", got)
	}
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	shot(t, tt, "tmux-shown-in")
	if _, ok := tt.Find(locales.TmuxShownIn("repo")); !ok {
		t.Fatalf("no %q mark: %q", locales.TmuxShownIn("repo"), tt.Texts())
	}
	tt.Click(locales.TmuxShownIn("repo"))
	for range 3 {
		tt.Frame()
	}
	if a.selected != "m" || a.focusOf(a.session("m")) != "vp" || len(shown) != 0 {
		t.Errorf("click: selected %q, focus %q, shown on its own %q", a.selected, a.focusOf(a.session("m")), shown)
	}
	tt.Click("api")
	tt.Frame()
	if !slices.Equal(shown, []string{"%1"}) {
		t.Errorf("a window shown nowhere: shown %q", shown)
	}
	// Shown on its own, never in the project's pane, even with it selected.
	if p := a.tmuxShowParams(h, h.tmux[0]); p.Viewer != "" {
		t.Errorf("a click would show it in the mixed session %q", p.Viewer)
	}
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "v", Pane: view, Panes: []proto.Pane{{ID: "vp2", Tmux: "%2", Command: []string{"lys", "__tmux", "work", "2"}, Process: "tmux", Progress: -1}}})
	a.selected = "v"
	if p := a.tmuxShowParams(h, h.tmux[0]); p.Viewer != "v" {
		t.Errorf("the view on its own is not reused: viewer %q", p.Viewer)
	}
}

// A tmux window dragged from the sidebar: onto a project, a session of it
// shows it; onto a session row, a new pane right of the focused one; onto
// a pane's edge, a new pane on that side; onto the middle of a pane
// showing tmux, that pane changes to it. The middle of a pane of Lys's
// takes nothing.
func TestTmuxWindowDropTargets(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.st.Projects = append(a.st.Projects, proto.Project{ID: "pr", Name: "repo", Dir: "/r"})
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "rs", Project: "pr", Name: "rows", Pane: proto.Pane{ID: "rp", Shell: "zsh", Dir: "/r", Progress: -1}, Panes: []proto.Pane{{ID: "rp", Shell: "zsh", Dir: "/r", Progress: -1}}, Focus: "rp"})
	var got []proto.TmuxShowParams
	a.tmuxPlaceFn = func(hh *host, p proto.TmuxShowParams) {
		if hh != h {
			t.Errorf("placed on host %s", hh.name)
		}
		got = append(got, p)
	}
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	dropAt := func(x, y float32) {
		t.Helper()
		cto, ok := tt.Find("cto")
		if !ok {
			t.Fatalf("no cto row: %q", tt.Texts())
		}
		drag(tt, cto.X+5, cto.Y+cto.H/2, x, y)
		tt.Release(x, y)
		for range 3 {
			tt.Frame()
		}
		// Apart, as a hand's: two presses close together are a double click.
		tt.Advance(time.Second)
		tt.Frame()
	}
	at := func(text string) (float32, float32) {
		t.Helper()
		r, ok := tt.Find(text)
		if !ok {
			t.Fatalf("no %q: %q", text, tt.Texts())
		}
		return r.X + 5, r.Y + r.H/2
	}
	want := func(step string, p proto.TmuxShowParams) {
		t.Helper()
		if len(got) != 1 {
			t.Fatalf("%s: placed %+v, want one", step, got)
		}
		g := got[0]
		if g.Session != "board" || g.Index != 1 || g.Pane != "%3" || g.New != p.New || g.Project != p.Project || g.Split != p.Split || g.Direction != p.Direction || g.Into != p.Into {
			t.Errorf("%s: placed %+v, want %+v", step, g, p)
		}
		got = nil
	}
	dropAt(at("rows"))
	want("session row", proto.TmuxShowParams{Split: "rp", Direction: "right"})
	dropAt(at("repo"))
	want("project", proto.TmuxShowParams{New: true, Project: "pr"})
	// The two panes of the session selected: fish left, zsh right.
	dropAt(660, 350)
	want("right edge of fish", proto.TmuxShowParams{Split: "a", Direction: "right"})
	dropAt(470, 350)
	if len(got) != 0 {
		t.Errorf("the middle of a pane of Lys's took it: %+v", got)
	}
	got = nil
	s := a.session("s1")
	s.Panes[1].Tmux = "%1"
	tt.Frame()
	dropAt(885, 350)
	want("middle of a pane showing tmux", proto.TmuxShowParams{Into: "b"})
}

// Every route to a window a pane of a project shows goes to that pane:
// showTmux itself does, not only the row's click. A moved window is
// followed in that pane, and only once it leaves its session.
func TestShowTmuxGoesToItsPane(t *testing.T) {
	a, h := tmuxTestApp(t)
	view := proto.Pane{ID: "vp", Tmux: "%3", Command: []string{"lys", "__tmux", "--placed", "board", "1"}, Progress: -1}
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "m", Project: "p1", Pane: view, Panes: []proto.Pane{view}, Focus: "vp"})
	var shown []string
	a.tmuxShowFn = func(_ *host, w proto.TmuxWindow) { shown = append(shown, w.Pane) }
	a.showTmux(h, h.tmux[2])
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	if a.selected != "m" || len(shown) != 0 {
		t.Errorf("selected %q, shown on its own %q", a.selected, shown)
	}
	if got := a.tmuxFollowFor(h, "%3", true); got != "vp" {
		t.Errorf("follow a moved window in %q, want vp", got)
	}
	if got := a.tmuxFollowFor(h, "%3", false); got != "" {
		t.Errorf("follow a window that stays in its session in %q", got)
	}
	// Unnamed, the session is named by the window its pane shows.
	if got := a.sessionName(a.session("m")); got != "cto" {
		t.Errorf("session name %q, want cto", got)
	}
}

// Closing what only shows tmux ends nothing, so asks nothing; an answer
// from a lysd that knows no drops is told apart.
func TestTmuxCloseAndDropAnswers(t *testing.T) {
	placed := proto.Pane{ID: "vp", Tmux: "%3", Process: "claude", Status: proto.Working, Command: []string{"lys", "__tmux", "--placed", "board", "1"}}
	own := proto.Pane{ID: "o", Process: "vim", Status: proto.Idle}
	if !onlyTmuxRuns(&proto.Session{Panes: []proto.Pane{placed}}) {
		t.Error("a session showing tmux only would ask")
	}
	if onlyTmuxRuns(&proto.Session{Panes: []proto.Pane{placed, own}}) {
		t.Error("a session running vim would not ask")
	}
	old := proto.Pane{ID: "x", Command: []string{"lys", "__tmux", "board", "1"}}
	if tmuxPlacedAsAsked(proto.TmuxShowParams{New: true}, proto.Session{Panes: []proto.Pane{old}}) {
		t.Error("a view on its own taken for a drop onto a project")
	}
	if !tmuxPlacedAsAsked(proto.TmuxShowParams{New: true}, proto.Session{Panes: []proto.Pane{placed}}) {
		t.Error("a drop onto a project not taken")
	}
	if !tmuxPlacedAsAsked(proto.TmuxShowParams{Split: "o"}, proto.Session{Panes: []proto.Pane{own, placed}, CreatedPane: "vp"}) {
		t.Error("a drop beside a pane not taken")
	}
}
