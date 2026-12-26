//go:build !windows

package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"kero/internal/shell"
)

// tmuxAttach is `lys __tmux [-L server] [--bar #rrggbb] <session> <index>
// [pane]`, which a session kerod's tmux.show starts runs: it shows the
// window through a new session of tmux's linked to session's, its view,
// so that the window's other clients stay on theirs. --bar colours the
// view's status bar, the user's others keeping theirs.
func tmuxAttach(args []string) error {
	a, err := parseTmuxAttach(args)
	if err != nil {
		return err
	}
	bin := shell.Tmux()
	if bin == "" {
		return errors.New("tmux is not installed")
	}
	view, err := makeTmuxView(bin, a.socket, a.session)
	if err != nil {
		return err
	}
	return syscall.Exec(bin, tmuxAttachArgv(a, view), os.Environ())
}

// tmuxAttachArgs are lys __tmux's arguments.
type tmuxAttachArgs struct {
	socket               []string
	style                string
	session, index, pane string
}

func parseTmuxAttach(args []string) (tmuxAttachArgs, error) {
	var a tmuxAttachArgs
	if len(args) >= 2 && args[0] == "-L" {
		a.socket, args = args[:2], args[2:]
	}
	if len(args) >= 2 && args[0] == "--bar" {
		a.style, args = shell.TmuxBar(args[1]), args[2:]
	}
	if len(args) < 2 {
		return a, usageErr("lys __tmux [-L server] [--bar #rrggbb] <session> <index> [pane]")
	}
	a.session, a.index = args[0], args[1]
	if len(args) > 2 {
		a.pane = args[2]
	}
	return a, nil
}

// makeTmuxView makes the view of session, by the first name free: another
// view made at the same moment may take the one this read as free, and
// this takes the next.
func makeTmuxView(bin string, socket []string, session string) (string, error) {
	taken := shell.TmuxSessions(bin, socket)
	for range 20 {
		view := shell.TmuxLinked(session, taken)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		// tmux stops at a failed command: without has-session, new-session
		// -t on a session gone makes a new, empty group of the name.
		args := append(append([]string{"-u"}, socket...), "has-session", "-t", "="+session,
			";", "new-session", "-d", "-t", "="+session, "-s", view)
		out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		cancel()
		if err == nil {
			return view, nil
		}
		if !strings.Contains(string(out), "duplicate session") {
			return "", errors.New(strings.TrimSpace(string(out)))
		}
		taken = append(taken, view)
	}
	return "", errors.New("no free name for a view of " + session)
}

// tmuxAttachArgv is tmux's command line that attaches to view, a's window
// and pane selected, and its bar coloured.
func tmuxAttachArgv(a tmuxAttachArgs, view string) []string {
	argv := append([]string{"tmux"}, a.socket...)
	argv = append(argv, "attach-session", "-t", "="+view,
		";", "select-window", "-t", "="+view+":"+a.index)
	if a.pane != "" {
		argv = append(argv, ";", "select-pane", "-t", a.pane)
	}
	// Last, so that tmux stops at nothing that matters should it fail.
	if a.style != "" {
		argv = append(argv, ";", "set-option", "-t", "="+view+":", "status-style", a.style)
	}
	return argv
}
