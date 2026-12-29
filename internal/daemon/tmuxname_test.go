package daemon

import (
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
