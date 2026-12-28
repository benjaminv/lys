package daemon

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"kero/internal/proto"
)

const claudeBox = "─────\r\n❯ %s\r\n─────\r\n  ? for shortcuts\r\n"

func TestClaudePromptEmpty(t *testing.T) {
	for _, c := range []struct {
		name, screen string
		want         bool
	}{
		{"empty", fmt.Sprintf(claudeBox, ""), true},
		{"suggestion", fmt.Sprintf(claudeBox, "\x1b[2mTry \"fix lint errors\"\x1b[0m"), true},
		{"suggestion, 22", fmt.Sprintf(claudeBox, "\x1b[2;37mTry it\x1b[22m"), true},
		{"typed", fmt.Sprintf(claudeBox, "half a message"), false},
		{"typed after suggestion", fmt.Sprintf(claudeBox, "\x1b[2mTry\x1b[0m x"), false},
		{"an earlier message", "❯ done\r\n\r\nworking…\r\n", false},
		{"history above an empty box", "❯ done\r\n" + fmt.Sprintf(claudeBox, ""), true},
		{"two lines typed", "─────\r\n❯ one\r\n  two\r\n─────\r\n", false},
		{"no box", "$ \r\n", false},
		{"typed in true colour", fmt.Sprintf(claudeBox, "\x1b[38;2;177;185;249m/clear\x1b[39m"), false},
		{"typed in colour 2", fmt.Sprintf(claudeBox, "\x1b[38;5;2m/clear\x1b[0m"), false},
		{"typed on a background", fmt.Sprintf(claudeBox, "\x1b[48;2;2;2;2mx\x1b[0m"), false},
		{"typed green", fmt.Sprintf(claudeBox, "\x1b[32mx\x1b[0m"), false},
		{"dim in true colour", fmt.Sprintf(claudeBox, "\x1b[2;38;2;9;9;9mTry it\x1b[0m"), true},
		{"colon colour", fmt.Sprintf(claudeBox, "\x1b[38:2::1:2:3mx\x1b[0m"), false},
		{"a link under the box", fmt.Sprintf(claudeBox, "") + "\x1b]8;id=a;file:///x\x1b\\~/x\x1b]8;;\a\r\n", true},
		{"a link typed", fmt.Sprintf(claudeBox, "\x1b]8;;file:///x\x1b\\x\x1b]8;;\x1b\\"), false},
	} {
		if got := claudePromptEmpty(c.screen); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The terminal's own snapshot reads as the screen does.
func TestClaudePromptEmptySnapshot(t *testing.T) {
	done := make(chan struct{})
	term, err := terminal.New(terminal.Options{Conn: quiet{done}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { close(done); term.Close() }()
	term.Resize(40, 8)
	term.Feed([]byte("❯ earlier\r\n" + fmt.Sprintf(claudeBox, "\x1b[2mTry it\x1b[0m")))
	waitTmux(t, func() bool { return strings.Contains(term.Text(), "shortcuts") })
	if !claudePromptEmpty(string(term.Snapshot())) {
		t.Errorf("empty box not seen in %q", term.Snapshot())
	}
	for _, typed := range []string{"typed", "\x1b[38;2;177;185;249m/clear\x1b[39m", "\x1b[32m/compact\x1b[0m"} {
		term.Feed([]byte("\x1b[2J\x1b[H" + fmt.Sprintf(claudeBox, typed)))
		waitTmux(t, func() bool { return !strings.Contains(term.Text(), "Try it") })
		if claudePromptEmpty(string(term.Snapshot())) {
			t.Errorf("typed text taken as empty: %q", term.Snapshot())
		}
	}
}

func TestRenameTyped(t *testing.T) {
	if got := renameTyped(" a\nb\tc\x1b "); got != "/rename a b c" {
		t.Errorf("got %q", got)
	}
	if got := renameTyped(" \n"); got != "" {
		t.Errorf("got %q", got)
	}
}

// TestPromptProcess draws Claude's input box, with what LYS_TEST_PROMPT_TEXT
// holds in it, and writes the lines it reads to LYS_TEST_PROMPT.
func TestPromptProcess(t *testing.T) {
	out := os.Getenv("LYS_TEST_PROMPT")
	if out == "" {
		return
	}
	// The cursor in the box, after "❯ ", where the typed text shows; or
	// at LYS_TEST_PROMPT_AT.
	at := os.Getenv("LYS_TEST_PROMPT_AT")
	if at == "" {
		at = "2;3"
	}
	fmt.Printf("\x1b[2J\x1b[H"+claudeBox+"\x1b[%sH", os.Getenv("LYS_TEST_PROMPT_TEXT"), at)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		f, _ := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		fmt.Fprintln(f, in.Text())
		f.Close()
	}
	os.Exit(0)
}

// A tmux window renamed in Lys names the Claude conversation in it, only
// at an empty prompt, outside copy mode and synchronized panes, and
// presses Enter only on the text as typed.
func TestTmuxRenameTypesRename(t *testing.T) {
	tmux := tmuxServer(t)
	dir := t.TempDir()
	linkProgram(t, filepath.Join(dir, "claude"))
	start := func(name, text, at string) (pane, got string) {
		got = filepath.Join(dir, name+".txt")
		pane = tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-x", "60", "-y", "10",
			"-e", "LYS_TEST_PROMPT="+got, "-e", "LYS_TEST_PROMPT_TEXT="+text, "-e", "LYS_TEST_PROMPT_AT="+at,
			"-s", name, filepath.Join(dir, "claude")+" -test.run=^TestPromptProcess$")
		waitTmux(t, func() bool { return strings.Contains(tmux("capture-pane", "-p", "-t", pane), "shortcuts") })
		return pane, got
	}
	empty, emptyGot := start("empty", "\x1b[2mTry it\x1b[0m", "")
	typed, typedGot := start("typed", "half typed", "")
	colour, colourGot := start("colour", "\x1b[38;5;2m/clear\x1b[0m", "")
	busy, busyGot := start("busy", "", "")
	copying, copyingGot := start("copying", "", "")
	tmux("copy-mode", "-t", copying)
	synced, syncedGot := start("synced", "", "")
	tmux("set-option", "-w", "-t", synced, "synchronize-panes", "on")
	// The text shows outside the box: no Enter.
	astray, astrayGot := start("astray", "", "3;1")
	odd, oddGot := start("odd", "", "")
	idle := func(p string) proto.TmuxWindow { return proto.TmuxWindow{Pane: p, Agent: "claude", Status: proto.Idle} }
	d := &Daemon{tmuxWindows: []proto.TmuxWindow{idle(empty), idle(typed), idle(colour), idle(copying), idle(synced), idle(astray), idle(odd),
		{Pane: busy, Agent: "claude", Status: proto.Working}}}
	rename := func(p, name string) {
		t.Helper()
		if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: p, Action: "rename", Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	// Busy first: a rename lists tmux again, which reads the fake box idle.
	rename(busy, "new name")
	for _, p := range []string{typed, colour, copying, synced, astray, empty} {
		rename(p, "new name")
	}
	rename(odd, "a #S; b;")
	read := func(f string) string { b, _ := os.ReadFile(f); return string(b) }
	waitTmux(t, func() bool { return read(emptyGot) != "" && read(oddGot) != "" })
	if got := read(emptyGot); got != "/rename new name\n" {
		t.Errorf("empty: typed %q", got)
	}
	if got := read(oddGot); got != "/rename a #S; b;\n" {
		t.Errorf("odd name: typed %q", got)
	}
	time.Sleep(time.Second)
	for _, f := range []string{typedGot, colourGot, busyGot, copyingGot, syncedGot, astrayGot} {
		if b := read(f); b != "" {
			t.Errorf("%s got Enter: %q", filepath.Base(f), b)
		}
	}
	if !strings.Contains(tmux("capture-pane", "-p", "-t", astray), "/rename new name") {
		t.Error("astray: the text was not typed, so the Enter check was not reached")
	}
	if strings.Contains(tmux("capture-pane", "-p", "-t", typed), "/rename") {
		t.Error("typed: the text was typed into a box that held some")
	}
}

// A session renamed in Lys names the Claude conversation in its pane, only
// while Claude is idle at an empty prompt.
func TestRenameClaudePanes(t *testing.T) {
	d := testDaemon(t)
	dir := t.TempDir()
	linkProgram(t, filepath.Join(dir, "claude"))
	got := filepath.Join(dir, "got.txt")
	s, err := d.create(proto.CreateParams{Project: "pr", Command: []string{filepath.Join(dir, "claude"), "-test.run=^TestPromptProcess$"},
		Env: []string{"LYS_TEST_PROMPT=" + got, "LYS_TEST_PROMPT_TEXT=\x1b[2mTry it\x1b[0m"}})
	if err != nil {
		t.Fatal(err)
	}
	pn := d.panes[s.Panes[0].ID]
	t.Cleanup(pn.close)
	waitTmux(t, func() bool {
		pn.mu.Lock()
		defer pn.mu.Unlock()
		return strings.Contains(pn.term.Text(), "shortcuts")
	})
	set := func(st proto.Status) {
		pn.mu.Lock()
		pn.info.Agent, pn.info.Status = "claude", st
		pn.mu.Unlock()
	}
	set(proto.Working)
	d.renameClaudePanes(s.ID, "busy")
	// A pane that shows tmux: the keys would go to tmux.
	set(proto.Idle)
	pn.mu.Lock()
	pn.info.Tmux = "%1"
	pn.mu.Unlock()
	d.renameClaudePanes(s.ID, "tmux")
	time.Sleep(500 * time.Millisecond)
	pn.mu.Lock()
	pn.info.Tmux = ""
	text := pn.term.Text()
	pn.mu.Unlock()
	if strings.Contains(text, "/rename") {
		t.Fatalf("typed into a busy pane or one that shows tmux: %q", text)
	}
	d.renameClaudePanes(s.ID, "new name")
	waitTmux(t, func() bool {
		b, _ := os.ReadFile(got)
		return len(b) > 0
	})
	time.Sleep(500 * time.Millisecond)
	if b, _ := os.ReadFile(got); string(b) != "/rename new name\n" {
		t.Errorf("typed %q", b)
	}
}
