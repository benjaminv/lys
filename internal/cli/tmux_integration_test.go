//go:build !windows

package cli

import (
	"crypto/rand"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"

	"kero/internal/shell"
)

// Views made at the same moment each get a name of their own, all in the
// session's group and marked as its views; a session of the old name of a
// renamed one never joins that one's group. On a private tmux server.
func TestMakeTmuxView(t *testing.T) {
	bin := shell.Tmux()
	if bin == "" {
		t.Skip("no tmux here")
	}
	socket := []string{"-L", "lys-test-" + strings.ToLower(rand.Text()[:8])}
	tmux := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, append(append([]string{"-u", "-f", "/dev/null"}, socket...), args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tmux("new-session", "-d", "-s", "main")
	path := tmux("display-message", "-p", "#{socket_path}")
	t.Cleanup(func() {
		exec.Command(bin, append(socket, "kill-server")...).Run()
		os.Remove(path)
	})
	tmux("new-session", "-d", "-t", "=main", "-s", "old")
	tmux("rename-session", "-t", "=main", "work")
	tmux("kill-session", "-t", "=old")
	tmux("new-session", "-d", "-s", "main")
	id := tmux("display-message", "-p", "-t", "=main:", "#{session_id}")

	var wg sync.WaitGroup
	views := make([]string, 6)
	errs := make([]error, 6)
	for i := range views {
		wg.Go(func() { views[i], errs[i] = makeTmuxView(bin, socket, "main") })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(views)
	if len(slices.Compact(slices.Clone(views))) != 6 {
		t.Errorf("views %q share a name", views)
	}
	ss, err := shell.TmuxSessions(bin, socket)
	if err != nil {
		t.Fatal(err)
	}
	base, _ := shell.FindTmuxSession(ss, "main")
	work, _ := shell.FindTmuxSession(ss, "work")
	if base.Group == "" || base.Group == work.Group {
		t.Fatalf("main's group %q, work's %q", base.Group, work.Group)
	}
	for _, v := range views {
		s, _ := shell.FindTmuxSession(ss, v)
		if s.Group != base.Group || s.View != id {
			t.Errorf("view %+v, want in group %q marked %s", s, base.Group, id)
		}
	}
}

// tmux expands formats in a new session's name: a view of x#S is x#S-lys.
func TestMakeTmuxViewOfANameWithHash(t *testing.T) {
	bin := shell.Tmux()
	if bin == "" {
		t.Skip("no tmux here")
	}
	socket := []string{"-L", "lys-test-" + strings.ToLower(rand.Text()[:8])}
	tmux := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, append(append([]string{"-u", "-f", "/dev/null"}, socket...), args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %q: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	tmux("new-session", "-d", "-s", "x##S")
	path := tmux("display-message", "-p", "#{socket_path}")
	t.Cleanup(func() {
		exec.Command(bin, append(socket, "kill-server")...).Run()
		os.Remove(path)
	})
	// An old group of its name: the view is made through a rename and back.
	tmux("new-session", "-d", "-t", "=x#S", "-s", "tmpv")
	tmux("rename-session", "-t", "=x#S", "y")
	tmux("kill-session", "-t", "=tmpv")
	tmux("new-session", "-d", "-s", "x##S")
	if view, err := makeTmuxView(bin, socket, "x#S"); err != nil || view != "x#S-lys" {
		t.Fatalf("view %q, %v", view, err)
	}
	names := strings.Fields(tmux("list-sessions", "-F", "#{session_name}"))
	if !slices.Contains(names, "x#S") || !slices.Contains(names, "x#S-lys") {
		t.Errorf("sessions %q", names)
	}
}
