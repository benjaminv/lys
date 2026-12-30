package daemon

import (
	"encoding/json"
	"testing"

	"kero/internal/proto"
)

// The name tmux.show gave a session goes while a pane of the user's own
// is beside the window, and comes back with the window alone; a chosen
// name stays throughout.
func TestSessionInfoTmuxName(t *testing.T) {
	view := &pane{info: proto.Pane{ID: "v", Command: []string{"lys", "__tmux", "CTO", "1"}}}
	own := &pane{info: proto.Pane{ID: "o", Shell: "zsh", Dir: "/src/daudo_demo"}}
	s := &session{id: "s", name: "CTO on MBA", tmuxName: "CTO on MBA", panes: []*pane{view}}
	d := &Daemon{}
	if n := d.sessionInfo(s).Name; n != "CTO on MBA" {
		t.Errorf("window alone: %q", n)
	}
	s.panes = append(s.panes, own)
	if n := d.sessionInfo(s).Name; n != "" {
		t.Errorf("beside the user's pane: %q, want none", n)
	}
	s.name = "mine"
	if n := d.sessionInfo(s).Name; n != "mine" {
		t.Errorf("chosen: %q", n)
	}
	s.name, s.panes = "CTO on MBA", s.panes[:1]
	if n := d.sessionInfo(s).Name; n != "CTO on MBA" {
		t.Errorf("the user's pane closed: %q", n)
	}
}

// Mixed, the session shows no name of the window's, yet a lookup by it
// still finds the session. Renamed by the user, even to the window's
// name, the name is theirs and shows.
func TestTmuxNameHiddenAndChosen(t *testing.T) {
	d := testDaemon(t)
	view := &pane{info: proto.Pane{ID: "v", Command: []string{"lys", "__tmux", "CTO", "1"}}}
	own := &pane{info: proto.Pane{ID: "o", Shell: "zsh"}}
	s := &session{id: "s1", name: "CTO on MBA", tmuxName: "CTO on MBA", panes: []*pane{view, own}}
	d.mu.Lock()
	d.sessions = append(d.sessions, s)
	found := d.findSessionLocked("CTO on MBA")
	d.mu.Unlock()
	if found != s {
		t.Error("not found by the window's name")
	}
	if n := s.shownName(); n != "" {
		t.Errorf("shown %q", n)
	}
	raw, _ := json.Marshal(proto.RenameParams{ID: "s1", Name: "CTO on MBA", By: "x"})
	if _, err := d.call(nil, "rename", raw); err != nil {
		t.Fatal(err)
	}
	if n := d.sessionInfo(s).Name; n != "CTO on MBA" || s.tmuxName != "" {
		t.Errorf("chosen name %q, tmux name %q", n, s.tmuxName)
	}
}

// A name shown wins over a window's name hidden in another session.
func TestTmuxNameLookupPrefersShown(t *testing.T) {
	d := testDaemon(t)
	view := &pane{info: proto.Pane{ID: "v", Command: []string{"lys", "__tmux", "board", "1"}}}
	own := &pane{info: proto.Pane{ID: "o", Shell: "bash"}}
	mixed := &session{id: "s1", name: "cto", tmuxName: "cto", panes: []*pane{view, own}}
	named := &session{id: "s2", name: "cto", panes: []*pane{{info: proto.Pane{ID: "n", Shell: "bash"}}}}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sessions = []*session{mixed, named}
	if found := d.findSessionLocked("cto"); found != named {
		t.Errorf("found %v, want the session showing the name", found)
	}
	d.sessions = []*session{mixed}
	if found := d.findSessionLocked("cto"); found != mixed {
		t.Errorf("found %v, want the window's session", found)
	}
}
