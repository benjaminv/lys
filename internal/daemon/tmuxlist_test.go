//go:build !windows

package daemon

import (
	"strings"
	"testing"
	"time"

	"kero/internal/proto"
)

func TestParseTmuxList(t *testing.T) {
	out := "work\t1\tclaude\t%1\t1\t1\t2.1.50\t/w\twaiting\t1\t✳ Fix login\n" +
		"work\t1\tclaude\t%2\t0\t1\tzsh\t/w\t\t1\t\n" + // not the window's active pane
		"work-lys-ab12\t1\tclaude\t%1\t1\t1\t2.1.50\t/w\twaiting\t1\t✳ Fix login\n" + // a link: once
		"web\t2\tvim\t%5\t1\t0\tvim\t/site\t\t0\tvim title\n" + // automatic-rename off for all
		"api\t1\tReview\t%7\t1\t0\t2.1.50\t/api\tworking\t0\t✳ Build\n" + // renamed
		"docs\t1\tclaude\t%8\t1\t0\t2.1.50\t/docs\tidle\t0\t✳ Docs\n"
	ws, marks := parseTmuxList(out)
	if len(ws) != 4 || marks["%7"] != "working" || marks["%8"] != "idle" {
		t.Fatalf("windows = %+v", ws)
	}
	if w := ws[0]; w.Session != "work" || w.Agent != "claude" || w.Process != "claude" || !w.Attached || w.Title != "✳ Fix login" || w.Panes != 2 {
		t.Errorf("first = %+v", w)
	}
	if w := ws[1]; w.Session != "web" || w.Index != 2 || w.Agent != "" || w.Process != "vim" || w.Attached {
		t.Errorf("second = %+v", w)
	}
	if ws[0].Named || ws[1].Named || !ws[2].Named || ws[3].Named {
		t.Errorf("named = %v %v %v %v, want only api's", ws[0].Named, ws[1].Named, ws[2].Named, ws[3].Named)
	}
	if marks["%1"] != "waiting" {
		t.Errorf("marks = %v", marks)
	}
}

func TestSplitScreens(t *testing.T) {
	mark := screenMark()
	if mark == screenMark() {
		t.Errorf("the mark is the same each run: %q", mark)
	}
	if strings.ContainsFunc(mark, func(r rune) bool { return r < ' ' || r > '~' }) {
		t.Errorf("tmux 3.4 escapes the mark's control characters: %q", mark)
	}
	out := mark + "%1\nline a\nline b\n" + mark + "%2\nother\n"
	s := splitScreens(out, mark)
	if s["%1"] != "line a\nline b\n" || s["%2"] != "other\n" {
		t.Errorf("screens = %q", s)
	}
}

func TestIsLinkedSession(t *testing.T) {
	for name, want := range map[string]bool{"cto-lys-ab12": true, "cto-kero-0507": true, "cto": false, "my-lys-app": false, "a-lys-xyz1": false,
		"cto-lys": true, "cto-lys-2": true, "cto-lys-12": true, "cto-lys-02": false, "-lys": false} {
		if isLinkedSession(name) != want {
			t.Errorf("isLinkedSession(%q) = %v", name, !want)
		}
	}
}

func TestIsLinkedTo(t *testing.T) {
	for _, c := range []struct {
		name, session string
		want          bool
	}{
		{"work-lys-ab12", "work", true},
		{"work-kero-0f3a", "work", true},
		{"work-lys-ab12", "wor", false},
		{"my-work-lys-ab12", "work", false},
		{"work", "work", false},
		{"work-lys", "work", true},
		{"work-lys-2", "work", true},
		{"work-lys", "wor", false},
		{"work-lys-2", "work-lys", false},
	} {
		if got := isLinkedTo(c.name, c.session); got != c.want {
			t.Errorf("isLinkedTo(%q, %q) = %v", c.name, c.session, got)
		}
	}
}

// zsh takes =work for the path of a program named work.
func TestShellQuoteLeadingEquals(t *testing.T) {
	if got := shellQuote("zsh", "=work"); got != "'=work'" {
		t.Errorf("shellQuote(=work) = %s", got)
	}
	if got := shellQuote("zsh", "a=b"); got != "a=b" {
		t.Errorf("shellQuote(a=b) = %s", got)
	}
}

func TestTmuxReattach(t *testing.T) {
	got := tmuxReattach("/new/lys", []string{"/old/lys", "__tmux", "work", "3"})
	if len(got) != 4 || got[0] != "/new/lys" || got[3] != "3" {
		t.Errorf("tmuxReattach = %q", got)
	}
	if tmuxReattach("/new/lys", []string{"npm", "run", "dev"}) != nil {
		t.Error("tmuxReattach reruns another command")
	}
}

func TestTmuxStatusTakesTheMark(t *testing.T) {
	for mark, want := range map[string]proto.Status{"waiting": proto.Waiting, "error": proto.Failed, "working": proto.Working, "idle": proto.Idle, "": ""} {
		if got := tmuxStatus(mark, "claude", "", "", false); got != want {
			t.Errorf("tmuxStatus(%q) = %q, want %q", mark, got, want)
		}
	}
}

func TestStaleLinked(t *testing.T) {
	now := time.Unix(10000, 0)
	out := "work\t0\t100\twork\n" + // the user's: stays
		"work-lys-ab12\t0\t100\twork\n" + // no client, old: goes
		"work-lys-cd34\t1\t100\twork\n" + // shown: stays
		"work-lys-ef56\t0\t9990\twork\n" + // new, its client may come: stays
		"work-kero-ab12\t0\t100\twork\n" + // Kero's: stays
		"gone-lys-1234\t0\t100\tgone\n" + // its group's original gone: they
		"gone-lys-5678\t0\t100\tgone\n" + // hold its windows, and stay
		"solo-lys-9abc\t0\t100\t\n" + // in no group: stays
		"new-lys\t0\t100\tnew\n" + // as 2.0.1 names it, old: goes
		"new\t1\t100\tnew\n" +
		"mine-lys\t0\t100\tmine\n" + // a session of the user's, grouped by hand
		"other\t1\t100\tmine\n" // with another: stays
	if got := staleLinked(out, now); len(got) != 2 || got[0] != "work-lys-ab12" || got[1] != "new-lys" {
		t.Errorf("staleLinked = %q", got)
	}
}

func TestTmuxSessionName(t *testing.T) {
	for in, want := range map[string]string{"kero": "kero", "lys.sh": "lys-sh", "a:b": "a-b", " ": "lys"} {
		if got := tmuxSessionName(in); got != want {
			t.Errorf("tmuxSessionName(%q) = %q", in, got)
		}
	}
}

// Only a session in the group of the one it is named after is a view: a
// session of the user's named as one is never deleted for it.
func TestIsLysView(t *testing.T) {
	groups := map[string]string{
		"board": "cto", "board-lys": "cto", "board-lys-2": "cto", "board-lys-ab12": "cto",
		"notes-lys": "", "notes": "", "web-lys": "web-lys", "x-lys": "x",
	}
	for name, want := range map[string]bool{
		"board-lys": true, "board-lys-2": true, "board-lys-ab12": true,
		"notes-lys": false, "web-lys": false, "x-lys": false, "board": false,
	} {
		if got := isLysView(name, groups); got != want {
			t.Errorf("isLysView(%q) = %v", name, got)
		}
	}
}
