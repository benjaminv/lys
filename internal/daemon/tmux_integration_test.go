//go:build !windows

package daemon

import (
	"crypto/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kero/internal/proto"
	"kero/internal/shell"
)

// These tests drive the real code on a private tmux server, never the
// user's: tmux -L with a name of their own, killed after.

// tmuxServer starts a private tmux server for State.Tmux, and returns a
// function that runs tmux on it.
func tmuxServer(t *testing.T) func(args ...string) string {
	t.Helper()
	bin := shell.Tmux()
	if bin == "" {
		t.Skip("no tmux here")
	}
	name := "lys-test-" + strings.ToLower(rand.Text()[:8])
	t.Setenv("LYS_TMUX_SERVER", name)
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, append([]string{"-u", "-L", name, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// A server without a session would exit at once.
	run("new-session", "-d", "-s", "lys-test-keep", "-x", "80", "-y", "24")
	socket := run("display-message", "-p", "#{socket_path}")
	t.Cleanup(func() {
		exec.Command(bin, "-L", name, "kill-server").Run()
		os.Remove(socket)
	})
	return run
}

// tmuxClient attaches a control-mode client to session, which stays until
// the test ends, and returns its name, which tmux takes for its tty.
func tmuxClient(t *testing.T, session string) string {
	t.Helper()
	cmd := exec.Command(shell.Tmux(), append(hostTmux(), "-C", "attach-session", "-t", "="+session)...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	name := "client-" + strconv.Itoa(cmd.Process.Pid)
	waitTmux(t, func() bool {
		out, _ := exec.Command(shell.Tmux(), append(hostTmux(), "list-clients", "-F", "#{client_name}")...).Output()
		return strings.Contains(string(out), name)
	})
	return name
}

func waitTmux(t *testing.T, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func testSessionsOf(t *testing.T) []shell.TmuxSession {
	t.Helper()
	ss, err := shell.TmuxSessions(shell.Tmux(), hostTmux())
	if err != nil {
		t.Fatal(err)
	}
	return ss
}

func testView(t *testing.T, client string) tmuxView {
	t.Helper()
	out, err := exec.Command(shell.Tmux(), append(hostTmux(), "list-clients", "-F", "#{client_name}\t#{session_name}\t#{session_attached}")...).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if f[0] == client {
			v := tmuxView{tty: client, session: f[1], bin: shell.Tmux(), socket: hostTmux()}
			v.clients, _ = strconv.Atoi(f[2])
			return v
		}
	}
	t.Fatalf("no client %s", client)
	return tmuxView{}
}

// A session renamed keeps its group's name: a new session of the old name
// must not join that group when shown, or its windows go.
func TestTmuxShowNeverJoinsAnotherGroup(t *testing.T) {
	tmux := tmuxServer(t)
	tmux("new-session", "-d", "-s", "main")
	client := tmuxClient(t, "lys-test-keep")
	main := tmux("display-message", "-p", "-t", "=main:", "#{window_id}")
	if err := switchTmux(testView(t, client), proto.TmuxShowParams{Session: "main"}); err != nil {
		t.Fatal(err)
	}
	// The view goes once no client shows it; the group stays.
	tmux("switch-client", "-c", client, "-t", "=lys-test-keep")
	tmux("kill-session", "-t", "=main-lys")
	tmux("rename-session", "-t", "=main", "work")
	tmux("new-session", "-d", "-s", "main")
	fresh := tmux("display-message", "-p", "-t", "=main:", "#{window_id}")
	if fresh == main {
		t.Fatal("the new session has the old one's window")
	}
	if err := switchTmux(testView(t, client), proto.TmuxShowParams{Session: "main"}); err != nil {
		t.Fatal(err)
	}
	// A change in any session syncs its group.
	tmux("new-window", "-d", "-t", "=work:")
	if got := tmux("list-windows", "-t", "=main", "-F", "#{window_id}"); got != fresh {
		t.Errorf("main's windows = %q, want only %s", got, fresh)
	}
	if got := tmux("list-windows", "-t", "=work", "-F", "#{window_id}"); !strings.Contains(got, main) {
		t.Errorf("work's windows = %q, want %s among them", got, main)
	}
	ss := testSessionsOf(t)
	if base := viewBase("main-lys", ss); base != "main" {
		t.Errorf("main-lys is a view of %q, want main: %+v", base, ss)
	}
	if b, _ := shell.FindTmuxSession(ss, "main"); b.Name != "main" {
		t.Errorf("main lost its name: %+v", ss)
	}
	if got := tmux("display-message", "-p", "-c", client, "#{session_name}"); got != "main-lys" {
		t.Errorf("the client shows %q", got)
	}
}

// A second show on the client alone on a view changes window in place, by
// the pane's window.
func TestTmuxShowInPlace(t *testing.T) {
	tmux := tmuxServer(t)
	tmux("new-session", "-d", "-s", "main")
	second := tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "=main:")
	client := tmuxClient(t, "lys-test-keep")
	if err := switchTmux(testView(t, client), proto.TmuxShowParams{Session: "main", Index: 0}); err != nil {
		t.Fatal(err)
	}
	// An index gone stale: the pane tells the window.
	if err := switchTmux(testView(t, client), proto.TmuxShowParams{Session: "main", Index: 7, Pane: second}); err != nil {
		t.Fatal(err)
	}
	if got := tmux("display-message", "-p", "-c", client, "#{session_name} #{pane_id}"); got != "main-lys "+second {
		t.Errorf("the client shows %q", got)
	}
	if got := tmux("list-sessions", "-F", "#{session_name}"); strings.Contains(got, "main-lys-2") {
		t.Errorf("a second view: %q", got)
	}
}

// Renaming a session renames its views; killing it kills them, even those
// an older Lys made, which only their name tells.
func TestTmuxSessionRenameAndKill(t *testing.T) {
	tmux := tmuxServer(t)
	tmux("new-session", "-d", "-s", "A")
	client := tmuxClient(t, "lys-test-keep")
	if err := switchTmux(testView(t, client), proto.TmuxShowParams{Session: "A"}); err != nil {
		t.Fatal(err)
	}
	// As 2.0.4 made one: no mark.
	tmux("new-session", "-d", "-t", "=A", "-s", "A-lys-2")
	d := &Daemon{sessions: []*session{{id: "s", panes: []*pane{{info: proto.Pane{ID: "p", Command: []string{"lys", "__tmux", "--bar", "#000000", "A", "0"}}}}}}}
	if err := d.tmuxSession(proto.TmuxSessionParams{Session: "A", Action: "rename", Name: "B#S"}); err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(tmux("list-sessions", "-F", "#{session_name}"))
	// tmux expands formats in a new name: B#S stays B#S.
	if !slices.Contains(names, "B#S") || !slices.Contains(names, "B#S-lys") || !slices.Contains(names, "B#S-lys-2") || slices.Contains(names, "A-lys") {
		t.Errorf("sessions after rename: %q", names)
	}
	if got := d.sessions[0].panes[0].info.Command[4]; got != "B#S" {
		t.Errorf("the pane's command shows %q", got)
	}
	// One more of 2.0.4's, left by a rename before this version.
	tmux("new-session", "-d", "-t", "=B#S", "-s", "A-lys")
	// A session of the user's, grouped with it by hand, stays.
	tmux("new-session", "-d", "-t", "=B#S", "-s", "mine")
	if err := d.tmuxSession(proto.TmuxSessionParams{Session: "B#S", Action: "kill"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(tmux("list-sessions", "-F", "#{session_name}")); !slices.Equal(got, []string{"lys-test-keep", "mine"}) {
		t.Errorf("sessions after kill: %q", got)
	}
}

// A name ending in ; is the name, not tmux's end of a command.
func TestTmuxWindowRenameTrailingSemicolon(t *testing.T) {
	tmux := tmuxServer(t)
	pane := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "main")
	d := &Daemon{}
	if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: pane, Action: "rename", Name: "w#S;"}); err != nil {
		t.Fatal(err)
	}
	if got := tmux("display-message", "-p", "-t", pane, "#{window_name} #{@lys_named}"); got != "w#S; 1" {
		t.Errorf("window = %q", got)
	}
}

// A pane started with its program has it in front; a shell at its prompt
// has none.
func TestForegroundOfAPaneStartedWithItsProgram(t *testing.T) {
	tmux := tmuxServer(t)
	prog := tmux("new-session", "-d", "-P", "-F", "#{pane_pid}", "-s", "prog", "sleep 30")
	sh := tmux("new-session", "-d", "-P", "-F", "#{pane_pid}", "-s", "sh", "/bin/sh")
	pid, _ := strconv.Atoi(prog)
	waitTmux(t, func() bool { return foregroundOf(pid) == pid })
	time.Sleep(200 * time.Millisecond)
	if pid, _ := strconv.Atoi(sh); foregroundOf(pid) != 0 {
		t.Errorf("a shell at its prompt has %d in front", foregroundOf(pid))
	}
}

// The list tells agents and their status, by the hooks' mark or the
// screen, a script's agent by its script, and keeps the screens before a
// pane closed in between.
func TestListTmux(t *testing.T) {
	tmux := tmuxServer(t)
	dir := t.TempDir()
	// This test's program, named as agents are, sleeps (TestSleepProcess).
	linkProgram(t, filepath.Join(dir, "claude"))
	linkProgram(t, filepath.Join(dir, "node"))
	sleep := " -test.run=^TestSleepProcess$"
	agent := func(name, cmd string) string {
		return tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-e", "LYS_TEST_SLEEP=1", "-s", name, cmd)
	}
	marked := agent("marked", filepath.Join(dir, "claude")+sleep)
	plain := agent("plain", filepath.Join(dir, "claude")+sleep)
	script := agent("script", filepath.Join(dir, "node")+sleep+" "+filepath.Join(dir, "gemini.js"))
	shellPane := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "shell", "/bin/sh")
	tmux("set-option", "-p", "-t", marked, "@lys_agent_state", "waiting")
	tmux("set-option", "-p", "-t", shellPane, "@lys_agent_state", "waiting")
	var ws []proto.TmuxWindow
	byPane := map[string]proto.TmuxWindow{}
	waitTmux(t, func() bool {
		var ok bool
		ws, ok = listTmux(nil)
		clear(byPane)
		for _, w := range ws {
			byPane[w.Pane] = w
		}
		return ok && byPane[marked].Agent == "claude" && byPane[plain].Agent == "claude" && byPane[script].Agent == "gemini"
	})
	if w := byPane[marked]; w.Status != proto.Waiting || w.Window == "" || w.Server == "" {
		t.Errorf("marked = %+v", w)
	}
	if w := byPane[plain]; w.Status != proto.Idle {
		t.Errorf("plain = %+v, want idle from its screen", w)
	}
	if w := byPane[shellPane]; w.Agent != "" || w.Status != "" {
		t.Errorf("a shell's mark, its agent gone, stands: %+v", w)
	}
	// And it is cleared, so that no program run there later takes it up.
	if m := tmux("show-options", "-p", "-q", "-v", "-t", shellPane, "@lys_agent_state"); m != "" {
		t.Errorf("a shell's mark, its agent gone, stays set: %q", m)
	}
	// A wrapper that runs the agent without exec keeps the mark.
	wrapper := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "wrapper", "/bin/sh")
	tmux("send-keys", "-t", wrapper, "sh -c 'sleep 30; true'", "Enter")
	tmux("set-option", "-p", "-t", wrapper, "@lys_agent_state", "waiting")
	waitTmux(t, func() bool {
		ws, _ := listTmux(nil)
		for _, w := range ws {
			if w.Pane == wrapper {
				return w.Status == proto.Waiting
			}
		}
		return false
	})
	tmux("send-keys", "-t", shellPane, "echo lys-screen-test", "Enter")
	waitTmux(t, func() bool {
		return strings.Contains(captureScreens(t.Context(), shell.Tmux(), []string{shellPane})[shellPane], "lys-screen-test")
	})
	s := captureScreens(t.Context(), shell.Tmux(), []string{shellPane, "%999", plain})
	if _, ok := s[shellPane]; !ok || !strings.Contains(s[shellPane], "lys-screen-test") {
		t.Errorf("the screen before a closed pane is gone: %q", s)
	}
	if _, ok := s[plain]; ok {
		t.Errorf("a screen after a closed pane: %q", s)
	}

	// A server that does not answer keeps the last list; none running has
	// no windows.
	prev := []proto.TmuxWindow{{Session: "x"}}
	t.Setenv("LYS_TMUX_SERVER", "lys-test-none-"+strings.ToLower(rand.Text()[:8]))
	if got, ok := listTmux(prev); !ok || got != nil {
		t.Errorf("no server: %v %v", got, ok)
	}
}

// linkProgram makes this test's program reachable as to: a link keeps
// its name, as a symbolic one does not.
func linkProgram(t *testing.T, to string) {
	t.Helper()
	if err := os.Link(os.Args[0], to); err != nil {
		b, err := os.ReadFile(os.Args[0])
		if err != nil {
			t.Skip(err)
		}
		if err := os.WriteFile(to, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSleepProcess is a program for the tests above, which sleeps.
func TestSleepProcess(t *testing.T) {
	if os.Getenv("LYS_TEST_SLEEP") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

// Moving or placing a window takes no session off the window it shows.
func TestTmuxWindowMoveAndPlaceKeepWindows(t *testing.T) {
	tmux := tmuxServer(t)
	a := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "main")
	b := tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "=main:")
	c := tmux("new-window", "-d", "-P", "-F", "#{pane_id}", "-t", "=main:")
	tmux("new-session", "-d", "-t", "=main", "-s", "main-lys")
	tmux("select-window", "-t", b)
	tmux("select-window", "-t", "=main-lys:1")
	other := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "other")
	shows := func(s string) string { return tmux("display-message", "-p", "-t", "="+s+":", "#{pane_id}") }
	if shows("main") != a || shows("main-lys") != b {
		t.Fatalf("main shows %s, its view %s", shows("main"), shows("main-lys"))
	}
	d := &Daemon{}
	if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: b, Action: "place", Target: c}); err != nil {
		t.Fatal(err)
	}
	if shows("main") != a || shows("main-lys") != b {
		t.Errorf("after place: main shows %s, its view %s", shows("main"), shows("main-lys"))
	}
	bi, _ := strconv.Atoi(tmux("display-message", "-p", "-t", b, "#{window_index}"))
	if ci, _ := strconv.Atoi(tmux("display-message", "-p", "-t", c, "#{window_index}")); bi < ci {
		t.Errorf("placed at %d, before %d", bi, ci)
	}
	// The window main shows goes to other, which stays on its own.
	if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: a, Action: "move", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	if shows("main-lys") != b || shows("other") != other {
		t.Errorf("after move: main's view shows %s, other %s", shows("main-lys"), shows("other"))
	}
	if got := tmux("display-message", "-p", "-t", a, "#{session_name}"); got != "other" {
		t.Errorf("the window went to %s", got)
	}
	if got := tmux("list-windows", "-t", "=main", "-F", "#{pane_id}"); strings.Contains(got, a) {
		t.Errorf("main still has it: %q", got)
	}
}

// A list begun before one already published never replaces it, and an
// unchanged list still counts as the newest.
func TestRefreshTmuxOrder(t *testing.T) {
	tmux := tmuxServer(t)
	tmux("new-session", "-d", "-s", "main")
	newer := []proto.TmuxWindow{{Session: "newer"}}
	d := &Daemon{tmuxWindows: newer, tmuxSeq: 1, tmuxShown: 5}
	d.refreshTmux()
	if len(d.tmuxWindows) != 1 || d.tmuxWindows[0].Session != "newer" {
		t.Errorf("an older list replaced a newer one: %+v", d.tmuxWindows)
	}
	d.tmuxShown = 0
	d.refreshTmux()
	if d.tmuxShown == 0 || len(d.tmuxWindows) < 2 {
		t.Fatalf("not published: %d %+v", d.tmuxShown, d.tmuxWindows)
	}
	d.tmuxShown = 0
	d.refreshTmux()
	if d.tmuxShown != d.tmuxSeq {
		t.Errorf("an unchanged list is not the newest: shown %d, begun %d", d.tmuxShown, d.tmuxSeq)
	}
}

// A server that does not answer keeps the last list.
func TestListTmuxKeepsTheLastWhenTmuxHangs(t *testing.T) {
	if shell.Tmux() == "" {
		t.Skip("no tmux here")
	}
	// A folder of its own for the sockets: tmux may leave one there.
	tmp, err := os.MkdirTemp("", "lt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	t.Setenv("TMUX_TMPDIR", tmp)
	dir := filepath.Join(tmp, "tmux-"+strconv.Itoa(os.Getuid()))
	os.Mkdir(dir, 0o700)
	name := "hang"
	l, err := net.Listen("unix", filepath.Join(dir, name))
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	t.Setenv("LYS_TMUX_SERVER", name)
	prev := []proto.TmuxWindow{{Session: "x"}}
	if got, ok := listTmux(prev); ok || len(got) != 1 || got[0].Session != "x" {
		t.Errorf("a server that does not answer: %+v %v", got, ok)
	}
}

// A split from a pane showing tmux is tmux's, on the side asked; an
// unknown side is refused before tmux runs.
func TestTmuxWindowSplit(t *testing.T) {
	tmux := tmuxServer(t)
	pane := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "main", "-x", "80", "-y", "24")
	d := &Daemon{}
	if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: pane, Action: "split", Direction: "right"}); err != nil {
		t.Fatal(err)
	}
	if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: pane, Action: "split", Direction: "down"}); err != nil {
		t.Fatal(err)
	}
	if got := tmux("display-message", "-p", "-t", pane, "#{window_panes}"); got != "3" {
		t.Errorf("panes after two splits = %q, want 3", got)
	}
	if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: pane, Action: "split", Direction: "sideways"}); err == nil {
		t.Error("an unknown side was taken")
	}
}
