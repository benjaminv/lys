//go:build !windows

package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kero/internal/proto"
)

func TestTmuxSocket(t *testing.T) {
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"tmux", "attach"}, nil},
		{[]string{"tmux", "-L", "work", "new-session", "-A", "-s", "x", "-L", "no"}, []string{"-L", "work"}},
		{[]string{"tmux", "-u", "-Sfoo/sock", "attach"}, []string{"-S", "foo/sock"}},
		{[]string{"tmux", "-2", "-S", "/tmp/s", "-L", "b"}, []string{"-S", "/tmp/s", "-L", "b"}},
		{[]string{"tmux", "-f", "/home/x/.tmux.conf", "-L", "work", "attach"}, []string{"-L", "work"}},
	} {
		if got := tmuxSocket(c.args); !slices.Equal(got, c.want) {
			t.Errorf("tmuxSocket(%q) = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestPanePathPutsLysFirstAndDropsAppBundles(t *testing.T) {
	dir := t.TempDir()
	lys1 := filepath.Join(dir, "Lys.app", "Contents", "MacOS")
	other := filepath.Join(dir, "Other.app", "Contents", "MacOS")
	os.MkdirAll(lys1, 0o755)
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(lys1, "lys"), nil, 0o755)
	// As a Lys 1.x pane sets it: its bundle first. Another app's bundle,
	// with no lys or kero in it, stays.
	in := lys1 + ":" + other + ":/opt/homebrew/bin:/usr/bin:/lys/bin"
	if got, want := panePath(in, "/lys/bin"), "/lys/bin:"+other+":/opt/homebrew/bin:/usr/bin"; got != want {
		t.Errorf("panePath = %q, want %q", got, want)
	}
}

// Under launchd, kerod's PATH is the system's alone: Homebrew's tmux is
// still found.
func TestTmuxBinaryWithAServicePath(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	want := ""
	for _, p := range []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux", "/usr/bin/tmux"} {
		if _, err := os.Stat(p); err == nil {
			want = p
			break
		}
	}
	if want == "" {
		t.Skip("no tmux here")
	}
	if got := tmuxBinary(0, []string{"tmux"}); got == "" {
		t.Errorf("tmuxBinary found no tmux, want one such as %s", want)
	}
}

// A pane showing a window keeps the host's bar colour for a restore.
func TestTmuxCommandBar(t *testing.T) {
	d := &Daemon{exe: "lys"}
	cmd := strings.Join(d.tmuxCommand(proto.TmuxShowParams{Session: "Dc", Index: 2, Bar: "#3a8f47"}, false), " ")
	if !strings.Contains(cmd, "__tmux") || !strings.Contains(cmd, "--bar #3a8f47 Dc 2") {
		t.Errorf("command %q", cmd)
	}
	cmd = strings.Join(d.tmuxCommand(proto.TmuxShowParams{Session: "Dc", Index: 2, Bar: "x;y"}, false), " ")
	if strings.Contains(cmd, "--bar") {
		t.Errorf("a bar that is no colour: %q", cmd)
	}
}

// A view tmux.show started that is no client gives way; one that is, and
// any session of the user's, stay.
func TestIdleTmuxViews(t *testing.T) {
	view := []string{"lys", "__tmux", "Dc", "1"}
	old := time.Now().Add(-time.Minute).UnixMilli()
	attached := &pane{info: proto.Pane{ID: "b", Command: view}}
	attached.tmux.at = time.Now()
	d := &Daemon{sessions: []*session{
		{id: "idle", panes: []*pane{{info: proto.Pane{ID: "a", Command: view, Created: old}}}},
		{id: "new", panes: []*pane{{info: proto.Pane{ID: "f", Command: view, Created: time.Now().UnixMilli()}}}},
		{id: "shown", panes: []*pane{attached}},
		{id: "shell", panes: []*pane{{info: proto.Pane{ID: "c"}}}},
		{id: "mixed", panes: []*pane{{info: proto.Pane{ID: "d", Command: view}}, {info: proto.Pane{ID: "e"}}}},
	}}
	if got := d.idleTmuxViews(""); !slices.Equal(got, []string{"idle"}) {
		t.Errorf("idle views %q, want only idle", got)
	}
	// The app's own view gives way however new.
	if got := d.idleTmuxViews("new"); !slices.Equal(got, []string{"idle", "new"}) {
		t.Errorf("idle views %q, want idle and new", got)
	}
}

// While no app follows, a tmux client's server is asked slowly, and the
// view stands over one ask that fails; once an app comes, it ages from then.
func TestTmuxShownWhileNoAppFollows(t *testing.T) {
	d := &Daemon{}
	pn := &pane{d: d}
	now := time.Now()
	pn.tmux.at = now.Add(-tmuxIdleEvery)
	if _, ok := pn.tmuxShown(now); !ok {
		t.Error("the view went before the next slow ask")
	}
	if _, ok := pn.tmuxShown(now.Add(tmuxIdleEvery + time.Second)); !ok {
		t.Error("the view went after one slow ask that failed")
	}
	if _, ok := pn.tmuxShown(now.Add(tmuxIdleEvery + tmuxFresh + time.Second)); ok {
		t.Error("the view stands past two slow asks")
	}
	pn.tmuxAsked = now.Add(-tmuxEvery)
	pn.followTmux(0, now)
	if pn.tmuxAsking {
		t.Error("asked tmux at the app's pace while no app follows")
	}
	pn.tmuxAsked = now.Add(-tmuxIdleEvery)
	pn.mu.Lock()
	pn.followTmux(0, now)
	asked := pn.tmuxAsked.Equal(now)
	pn.mu.Unlock()
	if !asked {
		t.Error("never asked tmux while no app follows")
	}
	waitTmux(t, func() bool { pn.mu.Lock(); defer pn.mu.Unlock(); return !pn.tmuxAsking })
	d.tmuxFollowed.Store(now.UnixMilli())
	if _, ok := pn.tmuxShown(now.Add(time.Second)); !ok {
		t.Error("the view went as the app came")
	}
	if _, ok := pn.tmuxShown(now.Add(tmuxFresh + time.Second)); ok {
		t.Error("the view stands unasked after the app came")
	}
}

func TestLiveExe(t *testing.T) {
	if !liveExe("/usr/bin/tmux") || liveExe("/usr/bin/tmux (deleted)") {
		t.Error("liveExe")
	}
}

// A pane the user put a window in says so in its command, which a restore
// runs again: tmuxCommandSession still finds the session, and the pane is
// placed, no view on its own.
func TestTmuxCommandPlaced(t *testing.T) {
	d := &Daemon{exe: "lys"}
	cmd := d.tmuxCommand(proto.TmuxShowParams{Session: "Dc", Index: 2, Bar: "#3a8f47"}, true)
	if i := tmuxCommandSession(cmd); i == 0 || cmd[i] != "Dc" {
		t.Errorf("session at %d of %q", i, cmd)
	}
	p := proto.Pane{Command: cmd}
	if !p.TmuxView() || !p.TmuxPlaced() {
		t.Errorf("view %v placed %v: %q", p.TmuxView(), p.TmuxPlaced(), cmd)
	}
	p.Command = d.tmuxCommand(proto.TmuxShowParams{Session: "Dc", Index: 2}, false)
	if p.TmuxPlaced() {
		t.Errorf("a view on its own is placed: %q", p.Command)
	}
}
