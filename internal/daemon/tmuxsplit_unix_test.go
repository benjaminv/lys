//go:build !windows

package daemon

import (
	"path/filepath"
	"testing"

	"kero/internal/proto"
)

// A pane split from a tmux window starts in the window's folder, not the
// one its view started in, and the session, out of the sidebar's projects
// till then, goes to that folder's project; a later split leaves it there.
func TestSplitFromTmuxView(t *testing.T) {
	d := testDaemon(t)
	started, now := t.TempDir(), t.TempDir()
	view := &pane{sid: "s1", info: proto.Pane{ID: "v", Command: []string{"lys", "__tmux", "board", "1"},
		Dir: started, ProcessDir: now, Tmux: "%3", Process: "claude", Cols: 80, Rows: 24}}
	s := &session{id: "s1", project: "pr", name: "cto", tmuxName: "cto", panes: []*pane{view}, focus: "v"}
	d.panes["v"], d.sessions = view, []*session{s}

	first, err := d.split(proto.CreateParams{Split: "v"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.removePane(first.CreatedPane)
	if p := first.PaneByID(first.CreatedPane); p == nil || p.Dir != now {
		t.Fatalf("split pane %+v, want dir %s", p, now)
	}
	d.mu.Lock()
	project := s.project
	var dir string
	for _, pr := range d.projects {
		if pr.ID == project {
			dir = pr.Dir
		}
	}
	d.mu.Unlock()
	if project == "pr" || filepath.Base(dir) != filepath.Base(now) {
		t.Errorf("project %s at %q, want the window's folder", project, dir)
	}

	d.mu.Lock()
	s.project = "pr"
	d.mu.Unlock()
	second, err := d.split(proto.CreateParams{Split: "v"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.removePane(second.CreatedPane)
	d.mu.Lock()
	project = s.project
	d.mu.Unlock()
	if project != "pr" {
		t.Errorf("a second split moved the session to %s", project)
	}
}

// A window dropped beside a pane is a pane of the user's: its command
// says so, the session stays in its project, and a pane split from it
// moves nothing, unlike one split from a view of the window on its own.
func TestTmuxShowSplitPlaced(t *testing.T) {
	if tmuxBinary(0, nil) == "" {
		t.Skip("no tmux here")
	}
	d := testDaemon(t)
	d.exe = "/usr/bin/true"
	dir := t.TempDir()
	own := &pane{sid: "s1", info: proto.Pane{ID: "o", Dir: dir, Cols: 80, Rows: 24}}
	s := &session{id: "s1", project: "pr", name: "work", panes: []*pane{own}, focus: "o"}
	d.panes["o"], d.sessions = own, []*session{s}

	got, err := d.tmuxShow(proto.TmuxShowParams{Session: "board", Index: 1, Pane: "%3", Dir: dir, Split: "o", Direction: "right"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.removePane(got.CreatedPane)
	p := got.PaneByID(got.CreatedPane)
	if p == nil || !p.TmuxPlaced() || tmuxCommandSession(p.Command) == 0 {
		t.Fatalf("dropped pane %+v, want one placed", p)
	}
	d.mu.Lock()
	moved, alone := s.project != "pr", onlyViews(s)
	d.mu.Unlock()
	if moved || alone {
		t.Errorf("project moved %v, a view on its own %v", moved, alone)
	}
}
