//go:build !windows

package daemon

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"kero/internal/detect"
	"kero/internal/shell"
)

// A pane whose program is a tmux client shows what tmux shows: the
// program, directory, title and screen of the tmux pane the client is
// on, which the client's own process tells nothing of. kerod asks the
// client's tmux server for them, beside the pane's tick, so that a
// session in tmux has its agent's status and directory as one run
// directly does.

// tmuxView is what the tmux server tells of the pane a client shows.
type tmuxView struct {
	at     time.Time
	pane   string // tmux's pane id, as %3
	title  string
	dir    string
	member int // a process of the pane's foreground job, 0 for its shell
	screen string
	// The client's terminal and tmux session, with how many clients show
	// that session, and how to reach its server: for tmux.show to change
	// the window the client shows.
	tty     string
	session string
	clients int
	bin     string
	socket  []string
}

// tmuxFresh is how long a view stands for the pane's status: past it, the
// client is taken as the program again.
const tmuxFresh = 5 * time.Second

// tmuxEvery is how often a client's server is asked while an app follows,
// tmuxIdleEvery while none does.
const (
	tmuxEvery     = 1500 * time.Millisecond
	tmuxIdleEvery = 15 * time.Second
)

// tmuxSocket returns the arguments that name the server a tmux client
// talks to (-L name or -S path), from the client's command line. A client
// started with TMUX_TMPDIR talks to a socket in a directory kerod cannot
// tell, as it does not have the client's environment: that client's
// server is not found, and the pane shows the client as its program.
func tmuxSocket(args []string) []string {
	var out []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-L" || a == "-S") && i+1 < len(args):
			out = append(out, a, args[i+1])
			i++
		case (a == "-c" || a == "-f" || a == "-T") && i+1 < len(args):
			// Options with an argument, which is not the command.
			i++
		case len(a) > 2 && (strings.HasPrefix(a, "-L") || strings.HasPrefix(a, "-S")):
			out = append(out, a[:2], a[2:])
		case !strings.HasPrefix(a, "-"):
			// The command, as attach or new-session: what follows is its.
			return out
		}
	}
	return out
}

// probeTmux asks the server of the tmux client clientPID, whose command
// line is args, what it shows.
func probeTmux(clientPID int, args []string) (tmuxView, bool) {
	if clientPID <= 0 {
		return tmuxView{}, false
	}
	bin := tmuxBinary(clientPID, args)
	if bin == "" {
		return tmuxView{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tmux := func(a ...string) (string, error) {
		out, err := tmuxCommand(ctx, bin, append(tmuxSocket(args), a...)...).Output()
		return string(out), err
	}
	out, err := tmux("list-clients", "-F", "#{client_pid}\t#{pane_id}\t#{pane_pid}\t#{client_tty}\t#{session_name}\t#{session_attached}\t#{pane_current_path}\t#{pane_title}")
	if err != nil {
		return tmuxView{}, false
	}
	want := strconv.Itoa(clientPID)
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 8)
		if len(f) < 8 || f[0] != want {
			continue
		}
		v := tmuxView{at: time.Now(), pane: f[1], tty: f[3], session: f[4], dir: f[6], title: f[7], bin: bin, socket: tmuxSocket(args)}
		v.clients, _ = strconv.Atoi(f[5])
		if pid, err := strconv.Atoi(f[2]); err == nil {
			v.member = foregroundOf(pid)
		}
		// Only an agent's screen tells its status (pane.look).
		if v.member != 0 {
			if _, agent, _ := nameProc(v.member); detect.Known(agent) {
				if screen, err := tmux("capture-pane", "-p", "-t", v.pane); err == nil {
					v.screen = screen
				}
			}
		}
		return v, true
	}
	return tmuxView{}, false
}

// tmuxBinary returns the tmux program of the client clientPID: its own
// executable where the system tells it, so that its server's version is
// asked; else tmux on kerod's PATH, or in Homebrew's and the system's
// places, which a service's PATH (launchd's /usr/bin:/bin:…) leaves out.
func tmuxBinary(clientPID int, args []string) string {
	if runtime.GOOS == "linux" {
		// A tmux upgraded since the client started reads "… (deleted)":
		// the new one is found as tmux.
		if exe, err := os.Readlink("/proc/" + strconv.Itoa(clientPID) + "/exe"); err == nil && liveExe(exe) {
			return exe
		}
	}
	if len(args) > 0 && strings.HasPrefix(args[0], "/") {
		if st, err := os.Stat(args[0]); err == nil && !st.IsDir() {
			return args[0]
		}
	}
	return shell.Tmux()
}

// liveExe reports whether a process's executable, as /proc tells it, is
// there still.
func liveExe(exe string) bool {
	return !strings.HasSuffix(exe, " (deleted)")
}

// foregroundOf returns a process of the foreground job of the terminal
// pid runs in, 0 while a shell is in front. A pane started with its
// program, as tmux new-window claude, has that program as pid, in front.
func foregroundOf(pid int) int {
	if pid <= 0 {
		return 0
	}
	pg := termGroup(pid)
	if pg <= 0 {
		return 0
	}
	if pg == pid && isShellName(procName(pid)) {
		return 0
	}
	if m, ok := groupMember(pg); ok {
		return m
	}
	return 0
}

// isShellName reports whether a process's name is a shell's: a login
// shell's starts with -.
func isShellName(name string) bool {
	switch strings.TrimPrefix(name, "-") {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "mksh", "yash", "tcsh", "csh", "nu", "elvish", "xonsh", "pwsh":
		return true
	}
	return false
}

// followTmux starts asking the server of the tmux client member, when it
// is due and no ask is under way; s.mu is held.
func (s *pane) followTmux(member int, now time.Time) {
	every := tmuxEvery
	if s.d != nil && s.d.tmuxFollowed.Load() == 0 {
		// No app shows what tmux shows: asked slowly, for lys wait, events
		// and ls.
		every = tmuxIdleEvery
	}
	if s.tmuxAsking || now.Sub(s.tmuxAsked) < every {
		return
	}
	s.tmuxAsking, s.tmuxAsked = true, now
	args := procArgs(member)
	go func() {
		v, ok := probeTmux(member, args)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.tmuxAsking = false
		if !ok {
			// No client now: a view made again under the same name, as a
			// restored pane's, is to be kept anew.
			s.tmuxKept = ""
			return
		}
		if v.session != s.tmuxKept {
			// A view Lys made to show a window: tmux deletes it once no
			// client shows it, set now that this one does (set before a
			// client attached, tmux would delete it at once). keepLinked
			// leaves a session that is no view alone.
			s.tmuxKept = v.session
			go keepLinked(v.bin, v.socket, v.session)
		}
		if v.screen != s.tmux.screen || v.title != s.tmux.title {
			// What the screen shows may have changed: look again.
			s.looked = false
		}
		s.tmux = v
		s.tmuxSeen = true
	}()
}

// tmuxShown returns the view of the tmux pane the client shows, while it
// is fresh; s.mu is held.
func (s *pane) tmuxShown(now time.Time) (tmuxView, bool) {
	if s.tmux.at.IsZero() {
		return tmuxView{}, false
	}
	// Asked slowly while no app follows, the view stands longer then; once
	// one comes, it ages from then, till the next ask: else the agent in
	// tmux would seem to end, and start again after.
	since, fresh := s.tmux.at, tmuxFresh
	if s.d != nil {
		followed := s.d.tmuxFollowed.Load()
		if followed == 0 {
			// One ask that fails, as on a busy machine, is not an end.
			fresh = 2*tmuxIdleEvery + tmuxFresh
		} else if t := time.UnixMilli(followed); t.After(since) {
			since = t
		}
	}
	if now.Sub(since) > fresh {
		return tmuxView{}, false
	}
	return s.tmux, true
}
