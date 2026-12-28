//go:build !windows

package daemon

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kero/internal/proto"
)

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
	// Claude's suggestion on a light background, then the same with the
	// cursor after it, as after text typed.
	light, lightGot := start("light", "\x1b[38;5;240mTry it\x1b[39m", "")
	grey, greyGot := start("grey", "\x1b[38;5;240mTry it\x1b[39m", "2;9")
	busy, busyGot := start("busy", "", "")
	copying, copyingGot := start("copying", "", "")
	tmux("copy-mode", "-t", copying)
	synced, syncedGot := start("synced", "", "")
	tmux("set-option", "-w", "-t", synced, "synchronize-panes", "on")
	// The text shows outside the box: no Enter.
	astray, astrayGot := start("astray", "", "3;1")
	odd, oddGot := start("odd", "", "")
	// The list says idle, the hook mark now says working.
	marked, markedGot := start("marked", "", "")
	tmux("set-option", "-p", "-t", marked, "@lys_agent_state", "working")
	// Too long for the pane: it would wrap.
	long, longGot := start("long", "", "")
	idle := func(p string) proto.TmuxWindow { return proto.TmuxWindow{Pane: p, Agent: "claude", Status: proto.Idle} }
	d := &Daemon{tmuxWindows: []proto.TmuxWindow{idle(empty), idle(typed), idle(colour), idle(light), idle(grey), idle(copying), idle(synced), idle(astray), idle(odd), idle(marked), idle(long),
		{Pane: busy, Agent: "claude", Status: proto.Working}}}
	rename := func(p, name string) {
		t.Helper()
		if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: p, Action: "rename", Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	// Busy first: a rename lists tmux again, which reads the fake box idle.
	rename(busy, "new name")
	for _, p := range []string{typed, colour, grey, copying, synced, astray, marked, light, empty} {
		rename(p, "new name")
	}
	rename(long, strings.Repeat("x", 60))
	rename(odd, "a #S; b;")
	read := func(f string) string { b, _ := os.ReadFile(f); return string(b) }
	waitTmux(t, func() bool { return read(emptyGot) != "" && read(lightGot) != "" && read(oddGot) != "" })
	if got := read(emptyGot); got != "/rename new name\n" {
		t.Errorf("empty: typed %q", got)
	}
	if got := read(lightGot); got != "/rename new name\n" {
		t.Errorf("light: typed %q", got)
	}
	if got := read(oddGot); got != "/rename a #S; b;\n" {
		t.Errorf("odd name: typed %q", got)
	}
	time.Sleep(time.Second)
	for _, f := range []string{typedGot, colourGot, greyGot, busyGot, copyingGot, syncedGot, astrayGot, markedGot, longGot} {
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
	// A tmux client of another server: no pane id, but a view.
	pn.mu.Lock()
	pn.info.Tmux = ""
	pn.tmux.at = time.Now()
	pn.mu.Unlock()
	d.renameClaudePanes(s.ID, "other tmux")
	time.Sleep(500 * time.Millisecond)
	pn.mu.Lock()
	pn.tmux.at = time.Time{}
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

// The plain path presses Enter only on the text as typed, in the box.
func TestRenameClaudePanesAstray(t *testing.T) {
	d := testDaemon(t)
	dir := t.TempDir()
	linkProgram(t, filepath.Join(dir, "claude"))
	got := filepath.Join(dir, "got.txt")
	s, err := d.create(proto.CreateParams{Project: "pr", Command: []string{filepath.Join(dir, "claude"), "-test.run=^TestPromptProcess$"},
		Env: []string{"LYS_TEST_PROMPT=" + got, "LYS_TEST_PROMPT_AT=3;1"}})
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
	pn.mu.Lock()
	pn.info.Agent, pn.info.Status = "claude", proto.Idle
	pn.mu.Unlock()
	d.renameClaudePanes(s.ID, "new name")
	waitTmux(t, func() bool {
		pn.mu.Lock()
		defer pn.mu.Unlock()
		return strings.Contains(pn.term.Text(), "/rename new name")
	})
	time.Sleep(time.Second)
	if b, _ := os.ReadFile(got); len(b) > 0 {
		t.Errorf("Enter pressed on text outside the box: %q", b)
	}
}
