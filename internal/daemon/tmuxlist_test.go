//go:build !windows

package daemon

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"kero/internal/proto"
	"kero/internal/shell"
)

// tmuxLine is a line of list-panes: the fields before the title as Lys
// 2.0.4 read them, then the window's id, and the title.
func tmuxLine(sep, view, window string, f ...string) string {
	title := f[len(f)-1]
	f = append(f[:len(f)-1:len(f)-1], view, window, "100", "1-2", title)
	return strings.Join(f, sep) + "\n"
}

func TestParseTmuxList(t *testing.T) {
	sep := shell.TmuxSep()
	l := func(window string, f ...string) string { return tmuxLine(sep, "", window, f...) }
	out := l("@1", "work", "1", "zsh", "%1", "1", "1", "2.1.50", "/w", "waiting", "", "✳ Fix login") + // automatic-rename off: no mark
		l("@1", "work", "1", "zsh", "%2", "0", "1", "zsh", "/w", "", "", "") + // not the window's active pane
		l("@1", "work-lys-ab12", "1", "zsh", "%1", "1", "1", "2.1.50", "/w", "waiting", "", "✳ Fix login") + // a link: once
		tmuxLine(sep, "$0", "@1", "renamed", "1", "zsh", "%1", "1", "1", "2.1.50", "/w", "waiting", "", "✳ Fix login") + // a view by its mark: once
		l("@2", "web", "2", "vim", "%5", "1", "0", "vim", "/si\tte", "", "", "vim\ttitle") + // tabs in a path and a title
		l("@3", "api", "1", "Review", "%7", "1", "0", "2.1.50", "/api", "working", "1", "✳ Build") + // renamed in Lys
		l("@4", "docs", "1", "claude", "%8", "1", "0", "2.1.50", "/docs", "idle", "", "✳ Docs") +
		l("@5", "sh", "1", "zsh", "%9", "1", "0", "zsh", "/", "waiting", "", "") // the agent gone, its mark left
	ws, panes := parseTmuxList(out, sep)
	marks := map[string]string{}
	for _, w := range ws {
		marks[w.Pane] = agentMark(w, panes)
	}
	if len(ws) != 5 || marks["%9"] != "" {
		t.Fatalf("windows = %+v", ws)
	}
	ws = ws[:4]
	if ws[1].Dir != "/si\tte" || ws[1].Title != "vim\ttitle" || ws[0].Window != "@1" || ws[0].Server != "1-2" {
		t.Errorf("web = %+v", ws[1])
	}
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
	if got := staleLinked(testSessions(out), now); len(got) != 2 || got[0] != "work-lys-ab12" || got[1] != "new-lys" {
		t.Errorf("staleLinked = %q", got)
	}
}

// testSessions reads lines of name, attached, created, group and, if
// any, the view mark.
func testSessions(out string) []shell.TmuxSession {
	var ss []shell.TmuxSession
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		s := shell.TmuxSession{Name: f[0], Group: f[3], ID: "$" + strconv.Itoa(i)}
		s.Attached, _ = strconv.Atoi(f[1])
		s.Created, _ = strconv.ParseInt(f[2], 10, 64)
		if len(f) > 4 {
			s.View = f[4]
		}
		ss = append(ss, s)
	}
	return ss
}

// A view is known by its mark, whatever its name.
func TestStaleLinkedByMark(t *testing.T) {
	now := time.Unix(10000, 0)
	out := "work\t1\t100\tg\n" + // $0
		"renamed\t0\t100\tg\t$0\n" + // a view, by its mark: goes
		"other-lys\t0\t100\tg\n" // named as a view but no view of other's: stays
	if got := staleLinked(testSessions(out), now); len(got) != 1 || got[0] != "renamed" {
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
	var ss []shell.TmuxSession
	for n, g := range groups {
		ss = append(ss, shell.TmuxSession{Name: n, Group: g})
	}
	ss = append(ss, shell.TmuxSession{Name: "marked", Group: "cto", View: "$1"})
	for name, want := range map[string]bool{
		"board-lys": true, "board-lys-2": true, "board-lys-ab12": true, "marked": true,
		"notes-lys": false, "web-lys": false, "x-lys": false, "board": false,
	} {
		if got := isLysView(name, ss); got != want {
			t.Errorf("isLysView(%q) = %v", name, got)
		}
	}
}
