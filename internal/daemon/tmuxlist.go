//go:build !windows

package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"kero/internal/detect"
	"kero/internal/proto"
	"kero/internal/shell"
)

// The host's tmux windows go in the state, with the agent each runs and
// its status, so that the app lists the sessions in tmux beside kerod's:
// they outlive kerod, and the app opens one by attaching to it.

// tmuxListEvery is how often the windows are listed while an app follows
// the state.
const tmuxListEvery = 3 * time.Second

// tmuxListFields are a pane's fields in a line of list-panes, parted by
// a mark no field holds (shell.TmuxSep). The title, which may hold
// anything, is last.
var tmuxListFields = []string{
	"#{session_name}", "#{window_index}", "#{window_name}", "#{pane_id}", "#{pane_active}",
	"#{session_attached}", "#{pane_current_command}", "#{pane_current_path}", "#{@lys_agent_state}",
	"#{@lys_named}", "#{@lys_view}", "#{window_id}", "#{pane_pid}", "#{pid}-#{start_time}", "#{pane_title}",
}

// The fields' places in a line.
const (
	tfSession = iota
	tfIndex
	tfName
	tfPane
	tfActive
	tfAttached
	tfCommand
	tfDir
	tfMark
	tfNamed
	tfView
	tfWindow
	tfPID
	tfServer
	tfTitle
	tfCount
)

func (d *Daemon) tmuxLoop() {
	t := time.NewTicker(tmuxListEvery)
	defer t.Stop()
	var dropped time.Time
	for {
		select {
		case <-t.C:
		case <-d.tmuxNow:
			// The first app came: it has the list at once.
		}
		d.mu.Lock()
		following := len(d.subs) > 0
		d.mu.Unlock()
		if !following {
			continue
		}
		d.refreshTmux()
		// Views left without a client are few and wait a minute anyway:
		// looking for them twice a minute is enough.
		if time.Since(dropped) >= tmuxDropEvery {
			dropped = time.Now()
			dropStaleLinked()
		}
	}
}

// tmuxDropEvery is how often views no client shows are looked for.
const tmuxDropEvery = 30 * time.Second

// refreshTmux lists the windows anew and, should they have changed,
// publishes them. A list that failed keeps the last; a list begun before
// one already published is dropped, as older.
func (d *Daemon) refreshTmux() {
	d.mu.Lock()
	d.tmuxSeq++
	seq := d.tmuxSeq
	prev := d.tmuxWindows
	d.mu.Unlock()
	ws, ok := listTmux(prev)
	if !ok {
		return
	}
	d.mu.Lock()
	if seq < d.tmuxShown {
		d.mu.Unlock()
		return
	}
	// Even unchanged, this list is the newest: an older one still under
	// way must not replace it.
	d.tmuxShown = seq
	if slices.Equal(ws, d.tmuxWindows) {
		d.mu.Unlock()
		return
	}
	d.tmuxWindows = ws
	d.mu.Unlock()
	d.changed()
}

// listTmux lists the host server's windows, with their agents' status;
// none without a server or tmux. ok is false when tmux did not answer, as
// in time: prev, the last list, then stands.
func listTmux(prev []proto.TmuxWindow) (ws []proto.TmuxWindow, ok bool) {
	bin := tmuxBinary(0, nil)
	if bin == "" {
		return nil, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sep := shell.TmuxSep()
	out, err := tmuxCommand(ctx, bin, append(hostTmux(), "list-panes", "-a", "-F", strings.Join(tmuxListFields, sep))...).Output()
	if err != nil {
		var ee *exec.ExitError
		if ctx.Err() == nil && errors.As(err, &ee) && noTmuxServer(string(ee.Stderr)) {
			return nil, true
		}
		return prev, false
	}
	ws, panes := parseTmuxList(string(out), sep)
	resolveAgents(ws, panes)
	// The screens of the agents' panes, in one call, to tell their status.
	var agents []string
	for _, w := range ws {
		if detect.Known(w.Agent) && panes[w.Pane].mark == "" {
			agents = append(agents, w.Pane)
		}
	}
	screens := captureScreens(ctx, bin, agents)
	var stale []string
	for i := range ws {
		w := &ws[i]
		screen, seen := screens[w.Pane]
		mark := agentMark(*w, panes)
		if mark == "" && panes[w.Pane].mark != "" {
			// The agent ended without the hooks' last word, and the pane is
			// at its shell: the mark goes, so that no program run there
			// later takes it up.
			if len(stale) > 0 {
				stale = append(stale, ";")
			}
			stale = append(stale, "set-option", "-p", "-u", "-t", w.Pane, "@lys_agent_state")
		}
		w.Status = tmuxStatus(mark, w.Agent, w.Title, screen, seen)
	}
	if len(stale) > 0 {
		tmuxCommand(ctx, bin, append(hostTmux(), stale...)...).Run()
	}
	return ws, true
}

// captureScreens returns the screens of panes, in one call. tmux stops at
// a pane closed since the list, and fails: the screens before it stand,
// and the rest are taken as unseen.
func captureScreens(ctx context.Context, bin string, panes []string) map[string]string {
	if len(panes) == 0 {
		return map[string]string{}
	}
	mark := screenMark()
	var args []string
	for _, p := range panes {
		if len(args) > 0 {
			args = append(args, ";")
		}
		// tmux prints the pane's id itself: a format's % is strftime's.
		args = append(args, "display-message", "-p", "-t", p, mark+"#{pane_id}", ";", "capture-pane", "-p", "-t", p)
	}
	out, _ := tmuxCommand(ctx, bin, append(hostTmux(), args...)...).Output()
	return splitScreens(string(out), mark)
}

// noTmuxServer reports whether tmux's error says no server runs, which
// has no windows: not one that did not answer.
func noTmuxServer(stderr string) bool {
	return strings.Contains(stderr, "no server running") || strings.Contains(stderr, "error connecting to") ||
		strings.Contains(stderr, "No such file or directory")
}

// tmuxPane is what the list tells of a window's active pane besides the
// window: the hooks' mark of its agent's state, and its first process.
type tmuxPane struct {
	mark string
	pid  int
}

// agentMark is the hooks' mark of the window's agent. A mark outlives an
// agent that ended without the hooks' last word, as one that crashed: it
// stands only while a program other than the pane's shell is in front,
// which may be a wrapper script that runs the agent.
func agentMark(w proto.TmuxWindow, panes map[string]tmuxPane) string {
	p := panes[w.Pane]
	if p.mark == "" || w.Agent != "" {
		return p.mark
	}
	if foregroundOf(p.pid) == 0 {
		return ""
	}
	return p.mark
}

// runtimes run the scripts that are agents, as Gemini CLI's and pi's,
// which tmux names by the runtime.
var runtimes = map[string]bool{"node": true, "bun": true, "deno": true, "python": true, "python3": true}

// resolveAgents names the program of the windows whose process is a
// runtime by its script, as a pane run directly does, so that an agent
// that is a script is known.
func resolveAgents(ws []proto.TmuxWindow, panes map[string]tmuxPane) {
	for i := range ws {
		w := &ws[i]
		if w.Agent != "" || !runtimes[w.Process] {
			continue
		}
		if m := foregroundOf(panes[w.Pane].pid); m != 0 {
			proc, agent, _ := nameProc(m)
			w.Process, w.Agent = proc, agent
		}
	}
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
	sessions, err := shell.TmuxSessions(bin, hostTmux())
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var args []string
	for _, name := range staleLinked(sessions, time.Now()) {
		if args != nil {
			args = append(args, ";")
		}
		args = append(args, "kill-session", "-t", shell.TmuxArg("="+name))
	}
	if args != nil {
		tmuxCommand(ctx, bin, append(hostTmux(), args...)...).Run()
	}
}

// staleLinked returns the sessions to delete.
func staleLinked(sessions []shell.TmuxSession, now time.Time) []string {
	// The groups with a session other than Lys's views: killing the last of
	// a group would kill its windows.
	held := map[string]bool{}
	for _, s := range sessions {
		if s.Group != "" && !isLysView(s.Name, sessions) {
			held[s.Group] = true
		}
	}
	var names []string
	for _, s := range sessions {
		if s.Attached != 0 || !held[s.Group] || !isLysView(s.Name, sessions) {
			continue
		}
		if now.Sub(time.Unix(s.Created, 0)) > time.Minute {
			names = append(names, s.Name)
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
// what it tells of the panes. A window of grouped sessions shows once,
// under the session the user made rather than a view Lys or Kero made of
// it.
func parseTmuxList(out, sep string) ([]proto.TmuxWindow, map[string]tmuxPane) {
	var lines [][]string
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if f := strings.SplitN(line, sep, tfCount); len(f) == tfCount {
			lines = append(lines, f)
		}
	}
	linked := func(f []string) bool { return f[tfView] != "" || isLinkedSession(f[tfSession]) }
	ordered := append(slices.DeleteFunc(slices.Clone(lines), linked), slices.DeleteFunc(slices.Clone(lines), func(f []string) bool { return !linked(f) })...)
	var ws []proto.TmuxWindow
	panes := map[string]tmuxPane{}
	seen := map[string]bool{}
	// The panes of each window, by its id: a view's lines repeat them.
	count := map[string]int{}
	counted := map[string]bool{}
	for _, f := range ordered {
		if !counted[f[tfPane]] {
			counted[f[tfPane]] = true
			count[f[tfWindow]]++
		}
	}
	for _, f := range ordered {
		if f[tfActive] != "1" {
			continue
		}
		index, err := strconv.Atoi(f[tfIndex])
		if err != nil || seen[f[tfPane]] {
			continue
		}
		seen[f[tfPane]] = true
		proc := f[tfCommand]
		agent := detectAgent(proc, nil)
		if agent == "" && isVersion(proc) {
			// Claude Code's native build names its process by its version.
			agent, proc = "claude", "claude"
		}
		if agent != "" {
			proc = agent
		}
		pid, _ := strconv.Atoi(f[tfPID])
		panes[f[tfPane]] = tmuxPane{mark: f[tfMark], pid: pid}
		ws = append(ws, proto.TmuxWindow{
			Session: f[tfSession], Index: index, Name: f[tfName], Named: f[tfNamed] == "1" && f[tfName] != "", Pane: f[tfPane],
			Attached: f[tfAttached] != "0", Process: proc, Dir: f[tfDir], Agent: agent, Title: f[tfTitle],
			Panes: count[f[tfWindow]], Server: f[tfServer], Window: f[tfWindow],
		})
	}
	return ws, panes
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
