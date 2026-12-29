package proto

import (
	"slices"
	"testing"
)

func TestLayoutSplitRemove(t *testing.T) {
	var l *Layout
	l = l.Split("a", "b", "right", 0)
	l = l.Split("b", "c", "down", 0)
	l = l.Split("a", "d", "left", 0)
	if got := l.Panes(); !slices.Equal(got, []string{"d", "a", "b", "c"}) {
		t.Fatalf("panes %v", got)
	}
	if n := l.Neighbor("a", "right"); n != "b" && n != "c" {
		t.Errorf("right of a: %q", n)
	}
	if n := l.Neighbor("b", "down"); n != "c" {
		t.Errorf("below b: %q", n)
	}
	if n := l.Neighbor("d", "left"); n != "" {
		t.Errorf("left of d: %q", n)
	}
	l = l.Remove("b")
	if got := l.Panes(); !slices.Equal(got, []string{"d", "a", "c"}) {
		t.Fatalf("after removing b: %v", got)
	}
	l = l.Remove("d").Remove("c")
	if !l.Leaf() || l.Pane != "a" {
		t.Fatalf("last pane: %+v", l)
	}
	if l.Remove("a") != nil {
		t.Fatal("no pane left, a layout remains")
	}
}

func TestLead(t *testing.T) {
	panes := []Pane{{ID: "a", Status: Working}, {ID: "b", Status: Idle, Unread: true}, {ID: "c", Status: Waiting}}
	if i := Lead(panes, "a"); panes[i].ID != "c" {
		t.Fatalf("lead %s, want the one waiting", panes[i].ID)
	}
	panes[2].Status = Idle
	if i := Lead(panes, "a"); panes[i].ID != "b" {
		t.Fatalf("lead %s, want the unread one", panes[i].ID)
	}
}

func TestDisplayNameFollowsFocus(t *testing.T) {
	agent := Pane{ID: "a", Process: "claude", Agent: "claude", Title: "✳ Fix login", Status: Working}
	shell := Pane{ID: "b", Shell: "fish", Dir: "/src/web", Status: Idle}
	s := Session{Pane: agent, Panes: []Pane{agent, shell}, Lead: "a", Focus: "b"}
	if n := s.DisplayName(NameFocused); n != "Fix login" {
		t.Fatalf("name %q, want the agent's title over an idle shell", n)
	}
	s.Panes[1].Process, s.Panes[1].Title = "vim", "main.go"
	if n := s.DisplayName(NameFocused); n != "main.go" {
		t.Fatalf("name %q, want the focused program's title", n)
	}
	if n := s.DisplayName(NameLead); n != "Fix login" {
		t.Fatalf("name %q, want the lead's title", n)
	}
	s.Panes[0].Dir = "/src/api"
	if n := s.DisplayName(NameFolder); n != "api" {
		t.Fatalf("name %q, want the first pane's folder", n)
	}
	s.Focus = "a"
	if n := s.DisplayName(NameFocused); n != "Fix login" {
		t.Fatalf("name %q, want the agent's title", n)
	}
}

func TestLayoutMoveSwap(t *testing.T) {
	var l *Layout
	l = l.Split("a", "b", "right", 0).Split("b", "c", "down", 0) // a | (b / c)
	m := l.Move("c", "a", "left")                                // c | a | b
	if got := m.Panes(); !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Fatalf("move: %v", got)
	}
	if n := m.Neighbor("a", "left"); n != "c" {
		t.Errorf("left of a after the move: %q", n)
	}
	if got := l.Swap("a", "c").Panes(); !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("swap: %v", got)
	}
	if got := l.Panes(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("swap changed the original: %v", got)
	}
	if l.Move("a", "a", "up") != l {
		t.Error("a pane moved onto itself")
	}
}

// Beside a pane of the user's own, a tmux window shown names nothing; a
// session of tmux windows alone, and a chosen name, are as before.
func TestDisplayNameTmuxMixed(t *testing.T) {
	view := Pane{ID: "v", Command: []string{"lys", "__tmux", "CTO", "1"}, Process: "claude", Agent: "claude", Title: "✳ CTO on MBA", Dir: "/src", Status: Working}
	own := Pane{ID: "o", Shell: "zsh", Dir: "/src/daudo_demo", Status: Idle}
	s := Session{Pane: view, Panes: []Pane{view, own}, Lead: "v", Focus: "v"}
	if !s.TmuxMixed() {
		t.Fatal("not mixed")
	}
	for _, from := range []string{NameFocused, NameLead, NameFolder} {
		if n := s.DisplayName(from); n != "daudo_demo" {
			t.Errorf("%s: name %q, want the user's pane's", from, n)
		}
	}
	s.Focus = "o"
	s.Panes[1].Process, s.Panes[1].Title = "vim", "main.go"
	if n := s.DisplayName(NameFocused); n != "main.go" {
		t.Errorf("name %q, want the focused program's title", n)
	}
	// A tmux attach the user typed is a pane of theirs.
	s.Panes[1] = Pane{ID: "o", Command: []string{"zsh"}, Process: "tmux", Title: "work", Dir: "/src/daudo_demo"}
	if n := s.DisplayName(NameFocused); n != "work" {
		t.Errorf("name %q, want the typed tmux's title", n)
	}
	s.Name = "mine"
	if n := s.DisplayName(NameFocused); n != "mine" {
		t.Errorf("name %q, want the chosen one", n)
	}
	only := Session{Pane: view, Panes: []Pane{view}, Lead: "v", Focus: "v"}
	if only.TmuxMixed() {
		t.Error("tmux alone taken as mixed")
	}
	if n := only.DisplayName(NameFocused); n != "CTO on MBA" {
		t.Errorf("name %q, want the window's", n)
	}
}

// A tmux window beside a browser alone: the browser's page names it.
func TestDisplayNameTmuxBrowser(t *testing.T) {
	view := Pane{ID: "v", Command: []string{"lys", "__tmux", "CTO", "1"}, Process: "claude", Title: "✳ CTO"}
	web := Pane{ID: "w", URL: "https://example.com/x", Title: "Example"}
	s := Session{Pane: view, Panes: []Pane{view, web}, Lead: "v", Focus: "v"}
	if !web.Browser() {
		t.Skip("no browser pane by URL")
	}
	if n := s.DisplayName(NameFocused); n != "Example" {
		t.Errorf("name %q, want the page's", n)
	}
}
