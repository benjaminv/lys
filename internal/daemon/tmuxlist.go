//go:build !windows

package daemon

import (
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"
	"time"

	"kero/internal/detect"
	"kero/internal/proto"
)

// The host's tmux windows go in the state, with the agent each runs and
// its status, so that the app lists the sessions in tmux beside kerod's:
// they outlive kerod, and the app opens one by attaching to it.

// tmuxListEvery is how often the windows are listed while an app follows
// the state.
const tmuxListEvery = 3 * time.Second

// tmuxListFormat is a line a pane: tabs never appear in session names or
// agents' titles, and the title, which may hold anything, is last.
const tmuxListFormat = "#{session_name}\t#{window_index}\t#{window_name}\t#{pane_id}\t#{pane_active}\t" +
	"#{session_attached}\t#{pane_current_command}\t#{pane_current_path}\t#{@lys_agent_state}\t#{automatic-rename}\t#{pane_title}"

func (d *Daemon) tmuxLoop() {
	t := time.NewTicker(tmuxListEvery)
	defer t.Stop()
	for range t.C {
		d.mu.Lock()
		following := len(d.subs) > 0
		d.mu.Unlock()
		if !following {
			continue
		}
		ws := listTmux()
		dropStaleLinked()
		d.mu.Lock()
		if !slices.Equal(ws, d.tmuxWindows) {
			d.tmuxWindows = ws
			d.mu.Unlock()
			d.changed()
			continue
		}
		d.mu.Unlock()
	}
}

// listTmux lists the default server's windows, with their agents' status;
// none without a server or tmux.
func listTmux() []proto.TmuxWindow {
	bin := tmuxBinary(0, nil)
	if bin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := tmuxCommand(ctx, bin, append(hostTmux(), "list-panes", "-a", "-F", tmuxListFormat)...).Output()
	if err != nil {
		return nil
	}
	ws, marks := parseTmuxList(string(out))
	// The screens of the agents' panes, in one call, to tell their status.
	mark := screenMark()
	var args []string
	for _, w := range ws {
		if detect.Known(w.Agent) && marks[w.Pane] == "" {
			if len(args) > 0 {
				args = append(args, ";")
			}
			// tmux prints the pane's id itself: a format's % is strftime's.
			args = append(args, "display-message", "-p", "-t", w.Pane, mark+"#{pane_id}", ";", "capture-pane", "-p", "-t", w.Pane)
		}
	}
	screens := map[string]string{}
	if len(args) > 0 {
		if out, err := tmuxCommand(ctx, bin, append(hostTmux(), args...)...).Output(); err == nil {
			screens = splitScreens(string(out), mark)
		}
	}
	for i := range ws {
		w := &ws[i]
		screen, seen := screens[w.Pane]
		w.Status = tmuxStatus(marks[w.Pane], w.Agent, w.Title, screen, seen)
	}
	return ws
}

// tmuxStatus is a window's status: the mark of the Claude Code hooks Set
// Up tmux installs, which tells what the screen may not, as a question
// asked while the window is away; else what its agent's screen shows.
func tmuxStatus(mark, agent, title, screen string, seen bool) proto.Status {
	switch mark {
	case "waiting":
		return proto.Waiting
	case "error":
		return proto.Failed
	case "working":
		return proto.Working
	case "idle":
		return proto.Idle
	}
	if !seen {
		return ""
	}
	switch detect.Detect(agent, detect.Input{Screen: screen, Title: title}).State {
	case detect.Working:
		return proto.Working
	case detect.Blocked:
		return proto.Waiting
	}
	return proto.Idle
}

// dropStaleLinked deletes the sessions Lys linked to show a window
// (name-lys-ab12) that no client shows: left by a client that died before
// kerod saw it, or brought back by tmux-resurrect after a restart, without
// a client. One made in the last minute may wait for its client yet. One
// whose group has no session but Lys's, its original gone, holds the
// windows, and stays.
func dropStaleLinked() {
	bin := tmuxBinary(0, nil)
	if bin == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := tmuxCommand(ctx, bin, append(hostTmux(), "list-sessions", "-F", "#{session_name}\t#{session_attached}\t#{session_created}\t#{session_group}")...).Output()
	if err != nil {
		return
	}
	for _, name := range staleLinked(string(out), time.Now()) {
		tmuxCommand(ctx, bin, append(hostTmux(), "kill-session", "-t", "="+name)...).Run()
	}
}

// staleLinked returns the sessions of list-sessions' lines to delete.
func staleLinked(out string, now time.Time) []string {
	var lines [][]string
	groups := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			continue
		}
		lines = append(lines, f)
		groups[f[0]] = f[3]
	}
	// The groups with a session other than Lys's views: killing the last of
	// a group would kill its windows.
	held := map[string]bool{}
	for _, f := range lines {
		if !isLysView(f[0], groups) && f[3] != "" {
			held[f[3]] = true
		}
	}
	var names []string
	for _, f := range lines {
		if f[1] != "0" || !isLysView(f[0], groups) || !held[f[3]] {
			continue
		}
		if created, err := strconv.ParseInt(f[2], 10, 64); err == nil && now.Sub(time.Unix(created, 0)) > time.Minute {
			names = append(names, f[0])
		}
	}
	return names
}

// screenMark returns what starts the line that names the pane whose
// screen follows: printable, as tmux 3.4 prints a control character as
// \036, and new each run, so that no screen can show it.
func screenMark() string {
	return "lys-screen-" + rand.Text() + " "
}

// splitScreens returns the screens of a run of capture-pane, each after
// a line of mark and its pane.
func splitScreens(out, mark string) map[string]string {
	screens := map[string]string{}
	pane := ""
	var b strings.Builder
	flush := func() {
		if pane != "" {
			screens[pane] = b.String()
		}
		b.Reset()
	}
	for _, line := range strings.SplitAfter(out, "\n") {
		if p, ok := strings.CutPrefix(line, mark); ok {
			flush()
			pane = strings.TrimSpace(p)
			continue
		}
		b.WriteString(line)
	}
	flush()
	return screens
}

// parseTmuxList returns a window a line of list-panes' active panes, and
// the hooks' marks of the panes. A window of grouped sessions shows once,
// under the session the user made rather than a link Lys or Kero made to
// it.
func parseTmuxList(out string) ([]proto.TmuxWindow, map[string]string) {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	linked := func(l string) bool {
		name, _, _ := strings.Cut(l, "\t")
		return isLinkedSession(name)
	}
	ordered := append(slices.DeleteFunc(slices.Clone(lines), linked), slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return !linked(l) })...)
	var ws []proto.TmuxWindow
	marks := map[string]string{}
	seen := map[string]bool{}
	// The panes of each window, as session:index, of the sessions made
	// first: a linked session's lines repeat them.
	panes := map[string]int{}
	counted := map[string]bool{}
	for _, line := range ordered {
		f := strings.SplitN(line, "\t", 11)
		if len(f) == 11 && !counted[f[3]] {
			counted[f[3]] = true
			panes[f[0]+":"+f[1]]++
		}
	}
	for _, line := range ordered {
		f := strings.SplitN(line, "\t", 11)
		if len(f) < 11 || f[4] != "1" {
			continue
		}
		index, err := strconv.Atoi(f[1])
		if err != nil || seen[f[3]] {
			continue
		}
		seen[f[3]] = true
		proc := f[6]
		// A name tmux did not give: automatic-rename turned off by a
		// rename, and not the program's own name, as with it off for all.
		named := f[9] == "0" && f[2] != "" && f[2] != proc && !isVersion(f[2])
		agent := detectAgent(proc, nil)
		if agent == "" && isVersion(proc) {
			// Claude Code's native build names its process by its version.
			agent, proc = "claude", "claude"
		}
		if agent != "" {
			proc = agent
		}
		if f[8] != "" {
			marks[f[3]] = f[8]
		}
		ws = append(ws, proto.TmuxWindow{
			Session: f[0], Index: index, Name: f[2], Named: named && f[2] != agent, Pane: f[3], Attached: f[5] != "0",
			Process: proc, Dir: f[7], Agent: agent, Title: f[10], Panes: panes[f[0]+":"+f[1]],
		})
	}
	return ws, marks
}

// isLinkedSession reports whether a session is one Lys or Kero linked to
// a user's (name-lys, name-lys-2, name-kero-ab12; before 2.0.1
// name-lys-ab12), to show one of its windows.
func isLinkedSession(name string) bool {
	if _, ok := lysLinkSuffix(name); ok {
		return true
	}
	if i := strings.LastIndex(name, "-kero-"); i > 0 {
		rest := name[i+len("-kero-"):]
		return len(rest) == 4 && strings.Trim(rest, "0123456789abcdef") == ""
	}
	return false
}

// lysLinkSuffix is the part of a session Lys linked that follows the
// name of the session it shows: -lys, -lys-2 and on, or -lys-ab12.
func lysLinkSuffix(name string) (string, bool) {
	if strings.HasSuffix(name, "-lys") && len(name) > len("-lys") {
		return "-lys", true
	}
	i := strings.LastIndex(name, "-lys-")
	if i <= 0 {
		return "", false
	}
	rest := name[i+len("-lys-"):]
	number := rest != "" && rest[0] != '0' && strings.Trim(rest, "0123456789") == ""
	old := len(rest) == 4 && strings.Trim(rest, "0123456789abcdef") == ""
	if number || old {
		return name[i:], true
	}
	return "", false
}

// isVersion reports whether a name is a version, as 2.1.50.
func isVersion(name string) bool {
	parts := strings.Split(name, ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}
