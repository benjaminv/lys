//go:build !windows

package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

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
	a.window = tmuxPaneWindow(bin, a.socket, a.pane)
	view, err := makeTmuxView(bin, a.socket, a.session)
	if err != nil {
		if a.shell {
			// The pane is the user's: it stays, with a shell.
			os.Stderr.WriteString(err.Error() + "\n")
			return execShell(bin, a)
		}
		return err
	}
	if !a.shell {
		return syscall.Exec(bin, tmuxAttachArgv(a, view), os.Environ())
	}
	// tmux in front, in its own process group, as a shell would run it:
	// lysd sees the client by its group. A shell takes the pane after.
	argv := tmuxAttachArgv(a, view)
	cmd := exec.Command(bin, argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: 0}
	signal.Ignore(syscall.SIGTTOU, syscall.SIGTTIN, syscall.SIGTSTP, syscall.SIGINT, syscall.SIGQUIT)
	cmd.Run()
	// The terminal back, from the background group tmux leaves it to.
	unix.IoctlSetPointerInt(0, unix.TIOCSPGRP, syscall.Getpgrp())
	signal.Reset(syscall.SIGTTOU, syscall.SIGTTIN, syscall.SIGTSTP, syscall.SIGINT, syscall.SIGQUIT)
	return execShell(bin, a)
}

// execShell runs the user's shell in the folder of the tmux pane a shows,
// else where the pane started.
func execShell(bin string, a tmuxAttachArgs) error {
	if a.pane != "" {
		if out, err := runTmux(bin, a.socket, []string{"display-message", "-p", "-t", a.pane, "#{pane_current_path}"}); err == nil {
			if dir := strings.TrimSpace(string(out)); dir != "" {
				os.Chdir(dir)
			}
		}
	}
	sh := shell.Login()
	if dir, err := os.Getwd(); err == nil {
		os.Setenv("PWD", dir)
	}
	return syscall.Exec(sh, []string{"-" + filepath.Base(sh)}, os.Environ())
}

// tmuxAttachArgs are lys __tmux's arguments.
type tmuxAttachArgs struct {
	socket               []string
	style                string
	shell                bool // a shell takes the pane once tmux ends
	session, index, pane string
	window               string // the pane's window's id, when known
}

func parseTmuxAttach(args []string) (tmuxAttachArgs, error) {
	var a tmuxAttachArgs
	if len(args) >= 2 && args[0] == "-L" {
		a.socket, args = args[:2], args[2:]
	}
	if len(args) >= 2 && args[0] == "--bar" {
		a.style, args = shell.TmuxBar(args[1]), args[2:]
	}
	if len(args) >= 1 && args[0] == "--shell" {
		a.shell, args = true, args[1:]
	}
	if len(args) < 2 {
		return a, usageErr("lys __tmux [-L server] [--bar #rrggbb] [--shell] <session> <index> [pane]")
	}
	a.session, a.index = args[0], args[1]
	if len(args) > 2 {
		a.pane = args[2]
	}
	return a, nil
}

// makeTmuxView makes the view of session.
func makeTmuxView(bin string, socket []string, session string) (string, error) {
	sessions, err := shell.TmuxSessions(bin, socket)
	if err != nil {
		return "", errors.New("tmux: no session " + session)
	}
	base, ok := shell.FindTmuxSession(sessions, session)
	if !ok {
		return "", errors.New("tmux: no session " + session)
	}
	run := func(args []string) ([]byte, error) { return runTmux(bin, socket, args) }
	return shell.TmuxMakeView(run, sessions, base, func(string) []string { return nil })
}

func runTmux(bin string, socket, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(append([]string{"-u"}, socket...), args...)...)
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}

// tmuxPaneWindow returns the id (@n) of the window of pane, "" when it
// cannot tell: an index read a while ago may name another window now.
func tmuxPaneWindow(bin string, socket []string, pane string) string {
	if pane == "" {
		return ""
	}
	out, err := runTmux(bin, socket, []string{"display-message", "-p", "-t", pane, "#{window_id}"})
	if id := strings.TrimSpace(string(out)); err == nil && strings.HasPrefix(id, "@") {
		return id
	}
	return ""
}

// tmuxAttachArgv is tmux's command line that attaches to view, a's window
// and pane selected, and its bar coloured.
func tmuxAttachArgv(a tmuxAttachArgs, view string) []string {
	argv := append([]string{"tmux"}, a.socket...)
	window := a.index
	if a.window != "" {
		window = a.window
	}
	argv = append(argv, "attach-session", "-t", "="+view,
		";", "select-window", "-t", "="+view+":"+window)
	if a.pane != "" {
		argv = append(argv, ";", "select-pane", "-t", a.pane)
	}
	// Last, so that tmux stops at nothing that matters should it fail.
	if a.style != "" {
		argv = append(argv, ";", "set-option", "-t", "="+view+":", "status-style", a.style)
	}
	return argv
}
