package main

import (
	"testing"
	"time"

	"kero/internal/proto"
)

// A tmux window whose agent finishes while the user looks elsewhere is
// unread, and counted, until they show it; one that needs them counts too.
func TestTmuxUnread(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.set.NotifyDone, a.set.NotifyWaiting = false, false
	set := func(st ...proto.Status) {
		for i := range h.tmux {
			h.tmux[i].Status, h.tmux[i].Agent = st[i], "claude"
		}
	}
	set(proto.Working, proto.Working, proto.Idle)
	a.notifyTmux(true)
	set(proto.Idle, proto.Waiting, proto.Idle)
	if w, u := a.notifyTmux(false); w != 1 || u != 1 {
		t.Fatalf("waiting %d, unread %d: want 1 and 1", w, u)
	}
	if !a.tmuxUnread[tmuxKey(h, h.tmux[0])] {
		t.Fatal("api, finished unseen, is not unread")
	}
	// Shown in the focused window, it is read.
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "v", Name: "api", Pane: proto.Pane{ID: "vp", Tmux: "%1", Command: []string{"lys", "__tmux"}, Progress: -1}, Panes: []proto.Pane{{ID: "vp", Tmux: "%1", Command: []string{"lys", "__tmux"}, Progress: -1}}})
	a.mergeState(h, a.st)
	a.selected, a.active, a.focused = "v", true, true
	a.readTmux()
	if a.tmuxUnread[tmuxKey(h, h.tmux[0])] {
		t.Fatal("api, shown, is still unread")
	}
	// One that finishes while shown never is.
	set(proto.Working, proto.Waiting, proto.Idle)
	a.notifyTmux(false)
	set(proto.Idle, proto.Waiting, proto.Idle)
	if _, u := a.notifyTmux(false); u != 0 {
		t.Fatalf("unread %d after finishing while shown", u)
	}
	// A window gone is forgotten.
	h.tmux = h.tmux[1:]
	a.notifyTmux(false)
	if _, ok := a.tmuxStatuses["||%1"]; ok || len(a.tmuxStatuses) != 2 {
		t.Fatalf("statuses %v", a.tmuxStatuses)
	}
}

// A window shown in a session of the user's, where they attached tmux by
// hand, is that session's to tell of: counted once.
func TestTmuxInSessionCountsOnce(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.set.NotifyDone, a.set.NotifyWaiting = false, false
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "own", Name: "shell", Pane: proto.Pane{ID: "op", Tmux: "%2", Progress: -1}, Panes: []proto.Pane{{ID: "op", Tmux: "%2", Progress: -1}}})
	a.mergeState(h, a.st)
	h.tmux[1].Status = proto.Waiting
	if w, _ := a.notifyTmux(true); w != 0 {
		t.Errorf("waiting %d: the session counts web already", w)
	}
}

// A lost host keeps its windows' unread marks, and a list that failed
// forgets none.
func TestTmuxUnreadKept(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.set.NotifyDone, a.set.NotifyWaiting = false, false
	h.tmux[0].Status = proto.Working
	a.notifyTmux(true)
	h.tmux[0].Status = proto.Idle
	a.notifyTmux(false)
	k := tmuxKey(h, h.tmux[0])
	if !a.tmuxUnread[k] {
		t.Fatal("api is not unread")
	}
	ws := h.tmux
	h.tmux = nil
	a.notifyTmux(false)
	if !a.tmuxUnread[k] {
		t.Fatal("an empty list forgot api's mark")
	}
	h.tmux = ws
	box := &host{name: "box"}
	a.hosts = append(a.hosts, box)
	a.tmuxUnread["box||%9"], a.tmuxStatuses["box||%9"] = true, proto.Idle
	a.notifyTmux(false)
	if !a.tmuxUnread["box||%9"] {
		t.Fatal("box, not connected, lost its mark")
	}
	a.hosts = a.hosts[:len(a.hosts)-1]
	a.notifyTmux(false)
	if _, ok := a.tmuxStatuses["box||%9"]; ok {
		t.Fatal("box, removed, is remembered")
	}
}

// A host back from a lost connection marks what finished meanwhile
// unread, quietly, and notifies again after. It is connected a moment
// before its own state comes: another host's state in that moment finds
// its list from before, which makes it no readier.
func TestTmuxReconnectQuiet(t *testing.T) {
	a, _ := tmuxTestApp(t)
	a.set.NotifyDone, a.set.BounceDock = true, false
	var told []string
	a.tmuxNotice = func(title string) { told = append(told, title) }
	box := &host{name: "box", conn: connReady, tmux: []proto.TmuxWindow{{Session: "s", Index: 1, Pane: "%1", Status: proto.Working, Agent: "claude"}}}
	a.hosts = append(a.hosts, box)
	a.notifyTmux(true)
	a.tmuxStateCame(box)
	// Lost: the app forgets that box told it anything.
	box.conn = connConnecting
	delete(a.tmuxReady, "box")
	a.notifyTmux(false)
	// Connected again, before box's state: another host's state comes.
	box.conn = connReady
	a.notifyTmux(false)
	if a.tmuxReady["box"] {
		t.Fatal("box is ready before its own state came")
	}
	// Box's state: its agent finished meanwhile.
	box.tmux[0].Status = proto.Idle
	a.notifyTmux(false)
	a.tmuxStateCame(box)
	if !a.tmuxUnread["box||%1"] || !a.tmuxReady["box"] || len(told) != 0 {
		t.Fatalf("unread %v, ready %v, told %q", a.tmuxUnread, a.tmuxReady, told)
	}
	// Connected, a finish notifies.
	box.tmux[0].Status = proto.Working
	a.notifyTmux(false)
	box.tmux[0].Status = proto.Idle
	a.notifyTmux(false)
	if len(told) != 1 {
		t.Fatalf("told %q, want one", told)
	}
}

// The footer counts tmux's agents, and not the view that shows one of
// them, as the Dock's badge does.
func TestFooterCountsTmux(t *testing.T) {
	a, h := tmuxTestApp(t)
	cmd := []string{"lys", "__tmux", "work", "1"}
	view := proto.Pane{ID: "vp", Command: cmd, Tmux: "%1", Process: "tmux", Status: proto.Working, Progress: -1}
	a.st.Sessions = append(a.st.Sessions, proto.Session{ID: "v", Pane: view, Panes: []proto.Pane{view}})
	a.mergeState(h, a.st)
	h.tmux[0].Status, h.tmux[2].Status, h.tmux[1].Status = proto.Working, proto.Working, proto.Idle
	a.tmuxUnread = map[string]bool{tmuxKey(h, h.tmux[1]): true}
	_, working, done := a.footerCounts()
	if working != 2 {
		t.Errorf("working %d, want api and cto", working)
	}
	if done != 1 {
		t.Errorf("done %d, want web", done)
	}
}

// A window whose agent ended, two lists running, forgets its state: the
// next agent in it, once idle, has not finished anything. One blank list
// forgets nothing, so a finish after it is still told.
func TestTmuxAgentGoneForgotten(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.set.NotifyDone, a.set.BounceDock = true, false
	var told []string
	a.tmuxNotice = func(title string) { told = append(told, title) }
	h.tmux[0].Status, h.tmux[0].Agent = proto.Working, "claude"
	a.notifyTmux(true)
	a.tmuxStateCame(h)
	h.tmux[0].Status, h.tmux[0].Agent = "", ""
	a.notifyTmux(false)
	a.notifyTmux(false)
	h.tmux[0].Status, h.tmux[0].Agent = proto.Idle, "claude"
	a.notifyTmux(false)
	if len(told) != 0 || a.tmuxUnread[tmuxKey(h, h.tmux[0])] {
		t.Fatalf("a new agent, idle, told %q, unread %v", told, a.tmuxUnread)
	}
	// Working, one blank poll, then idle: done.
	h.tmux[0].Status = proto.Working
	a.notifyTmux(false)
	h.tmux[0].Status, h.tmux[0].Agent = "", ""
	a.notifyTmux(false)
	h.tmux[0].Status, h.tmux[0].Agent = proto.Idle, "claude"
	a.notifyTmux(false)
	if len(told) != 1 {
		t.Errorf("after one blank poll, told %q", told)
	}
}

// A new tmux server starts its panes at %0 again: its windows take none
// of the old server's marks, which go.
func TestTmuxNewServerNoMarks(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.set.NotifyDone = false
	for i := range h.tmux {
		h.tmux[i].Server = "100-1"
	}
	h.tmux[0].Status, h.tmux[0].Agent = proto.Working, "claude"
	a.notifyTmux(true)
	h.tmux[0].Status = proto.Idle
	a.notifyTmux(false)
	old := tmuxKey(h, h.tmux[0])
	if !a.tmuxUnread[old] {
		t.Fatal("api is not unread")
	}
	h.tmux = []proto.TmuxWindow{{Session: "work", Index: 1, Name: "api", Pane: "%1", Server: "200-2", Status: proto.Idle, Agent: "claude"}}
	if _, u := a.notifyTmux(false); u != 0 || a.tmuxUnread[old] {
		t.Fatalf("unread %d, marks %v", u, a.tmuxUnread)
	}
}

// With no window, as in tests, a finish tells nothing: no notification,
// no Dock, which would hang.
func TestTmuxNotifyNoWindow(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.set.NotifyDone, a.set.BounceDock = true, true
	h.tmux[0].Status, h.tmux[0].Agent = proto.Working, "claude"
	a.notifyTmux(true)
	a.tmuxStateCame(h)
	h.tmux[0].Status = proto.Failed
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.notifyTmux(false)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("notifyTmux hangs with no window")
	}
}

// One blank list keeps a window's counts, so the Dock and the footer hold.
func TestTmuxBlankKeepsCounts(t *testing.T) {
	a, h := tmuxTestApp(t)
	a.set.NotifyDone, a.set.NotifyWaiting = false, false
	h.tmux[0].Status, h.tmux[0].Agent = proto.Waiting, "claude"
	if w, _ := a.notifyTmux(true); w != 1 {
		t.Fatalf("waiting %d", w)
	}
	h.tmux[0].Status, h.tmux[0].Agent = "", ""
	if w, _ := a.notifyTmux(false); w != 1 {
		t.Errorf("one blank list: waiting %d", w)
	}
	if w, _ := a.notifyTmux(false); w != 0 {
		t.Errorf("two blank lists: waiting %d", w)
	}
}
