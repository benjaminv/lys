//go:build !windows

package daemon

import (
	"crypto/rand"
	"os/exec"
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
	t.Cleanup(func() { exec.Command(bin, "-L", name, "kill-server").Run() })
	// A server without a session would exit at once.
	run("new-session", "-d", "-s", "lys-test-keep", "-x", "80", "-y", "24")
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
	waitFor(t, func() bool {
		out, _ := exec.Command(shell.Tmux(), append(hostTmux(), "list-clients", "-F", "#{client_name}")...).Output()
		return strings.Contains(string(out), name)
	})
	return name
}

func waitFor(t *testing.T, ok func() bool) {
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
	if err := d.tmuxSession(proto.TmuxSessionParams{Session: "A", Action: "rename", Name: "B"}); err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(tmux("list-sessions", "-F", "#{session_name}"))
	if !slices.Contains(names, "B") || !slices.Contains(names, "B-lys") || !slices.Contains(names, "B-lys-2") || slices.Contains(names, "A-lys") {
		t.Errorf("sessions after rename: %q", names)
	}
	if got := d.sessions[0].panes[0].info.Command[4]; got != "B" {
		t.Errorf("the pane's command shows %q", got)
	}
	// One more of 2.0.4's, left by a rename before this version.
	tmux("new-session", "-d", "-t", "=B", "-s", "A-lys")
	if err := d.tmuxSession(proto.TmuxSessionParams{Session: "B", Action: "kill"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(tmux("list-sessions", "-F", "#{session_name}")); !slices.Equal(got, []string{"lys-test-keep"}) {
		t.Errorf("sessions after kill: %q", got)
	}
}

// A name ending in ; is the name, not tmux's end of a command.
func TestTmuxWindowRenameTrailingSemicolon(t *testing.T) {
	tmux := tmuxServer(t)
	pane := tmux("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", "main")
	d := &Daemon{}
	if err := d.tmuxWindow(proto.TmuxWindowParams{Pane: pane, Action: "rename", Name: "foo;"}); err != nil {
		t.Fatal(err)
	}
	if got := tmux("display-message", "-p", "-t", pane, "#{window_name} #{@lys_named}"); got != "foo; 1" {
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
	waitFor(t, func() bool { return foregroundOf(pid) == pid })
	time.Sleep(200 * time.Millisecond)
	if pid, _ := strconv.Atoi(sh); foregroundOf(pid) != 0 {
		t.Errorf("a shell at its prompt has %d in front", foregroundOf(pid))
	}
}
