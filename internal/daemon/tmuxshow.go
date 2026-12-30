//go:build !windows

package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"kero/internal/proto"
	"kero/internal/shell"
)

// tmuxShow shows a tmux window in a session (proto.TmuxShowParams), as
// Lys 1.x does: through a session of tmux's linked to the window's (a
// group, name-lys-ab12), whose window is the client's own, so that the
// user's other clients of the window's session stay on theirs.
func (d *Daemon) tmuxShow(p proto.TmuxShowParams) (proto.Session, error) {
	if p.Session == "" {
		return proto.Session{}, errors.New("tmux.show: which tmux session?")
	}
	name := p.Name
	if name == "" {
		name = p.Session
	}
	if p.Split != "" {
		// A pane of its own beside the one dropped on: the window's folder
		// is where its split would start.
		if tmuxBinary(0, nil) == "" {
			return proto.Session{}, errors.New("tmux is not installed")
		}
		return d.split(proto.CreateParams{Split: p.Split, Direction: p.Direction, Command: d.tmuxCommand(p, true), Dir: p.Dir})
	}
	if p.Into != "" {
		sess, pn, v, ok := d.tmuxPane(p.Into)
		if !ok {
			return proto.Session{}, fmt.Errorf("tmux.show: pane %s shows no tmux window", p.Into)
		}
		if err := switchTmux(v, p); err != nil {
			return proto.Session{}, err
		}
		pn.mu.Lock()
		if pn.info.TmuxView() {
			pn.info.Command = d.tmuxCommand(p, pn.info.TmuxPlaced())
		}
		pn.mu.Unlock()
		d.tmuxRename(sess.ID, "", name)
		d.save()
		d.mu.Lock()
		if s := d.findSessionLocked(sess.ID); s != nil {
			sess = d.sessionInfo(s)
		}
		d.mu.Unlock()
		return sess, nil
	}
	if p.New {
		p.Viewer = ""
	} else if sess, pn, v, ok := d.tmuxViewer(p.Viewer); ok {
		if err := switchTmux(v, p); err != nil {
			return proto.Session{}, err
		}
		d.tmuxRename(sess.ID, "", name)
		// A restore shows the window shown last.
		pn.mu.Lock()
		if pn.info.TmuxView() {
			pn.info.Command = d.tmuxCommand(p, pn.info.TmuxPlaced())
		}
		pn.mu.Unlock()
		d.save()
		return sess, nil
	}
	if tmuxBinary(0, nil) == "" {
		return proto.Session{}, errors.New("tmux is not installed")
	}
	// A view that never became a client, as on a host too slow or asleep
	// to attach yet, or whose client failed or left, gives way to this
	// one: clicks then never stack up sessions.
	for _, id := range d.idleTmuxViews(p.Viewer) {
		if err := d.removeSession(id); err != nil {
			log.Printf("tmux.show: closing view %s: %v", id, err)
		}
	}
	// lys __tmux names the linked session anew each run, as a restored
	// session runs its command again.
	// The sidebar lists the window in its tmux group, not in a project:
	// a project made for its folder would show empty after.
	project := p.Project
	if project == "" {
		d.mu.Lock()
		if len(d.projects) > 0 {
			project = d.projects[0].ID
		}
		d.mu.Unlock()
	}
	if p.New {
		// The user's, unnamed: its name follows the window its pane shows,
		// and the shell it leaves after a detach.
		return d.create(proto.CreateParams{Project: project, Dir: p.Dir, Command: d.tmuxCommand(p, true)})
	}
	s, err := d.create(proto.CreateParams{Project: project, Name: name, Dir: p.Dir, Command: d.tmuxCommand(p, false)})
	if err != nil {
		return proto.Session{}, err
	}
	d.tmuxRename(s.ID, name, name)
	return s, nil
}

// idleTmuxViews are the sessions tmux.show started (every pane lys
// __tmux) that are no client of State.Tmux's server now: viewer, the one
// the app shows, whatever its age; another once it had time to become one
// or ended, so that one just made, or restored, keeps its name.
func (d *Daemon) idleTmuxViews(viewer string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	var ids []string
	for _, s := range d.sessions {
		view := len(s.panes) > 0
		for _, pn := range s.panes {
			pn.mu.Lock()
			_, client := pn.tmuxShown(now)
			cmd := pn.info.Command
			young := now.Sub(time.UnixMilli(pn.info.Created)) < tmuxViewGrace && pn.info.Status != proto.Exited
			pn.mu.Unlock()
			if client || len(cmd) < 2 || cmd[1] != "__tmux" || (&proto.Pane{Command: cmd}).TmuxPlaced() || young && s.id != viewer {
				view = false
				break
			}
		}
		if view {
			ids = append(ids, s.id)
		}
	}
	return ids
}

// tmuxViewGrace is how long a new view has to become a client of tmux.
const tmuxViewGrace = 20 * time.Second

// tmuxCommand is the command of a pane that shows p's window.
// placed: a pane the user put the window in, which the shell it runs in
// takes over once its client detaches, as after any command.
func (d *Daemon) tmuxCommand(p proto.TmuxShowParams, placed bool) []string {
	cmd := append([]string{d.exe, "__tmux"}, hostTmux()...)
	if shell.TmuxBar(p.Bar) != "" {
		cmd = append(cmd, "--bar", p.Bar)
	}
	if placed {
		cmd = append(cmd, "--placed")
	}
	cmd = append(cmd, p.Session, strconv.Itoa(p.Index))
	if p.Pane != "" {
		cmd = append(cmd, p.Pane)
	}
	return cmd
}

// tmuxRename names a session showing a tmux window after it: as given,
// when from is not "", else only while the session has the name tmux.show
// gave it, so that a name the user chose stays.
func (d *Daemon) tmuxRename(id, from, name string) {
	d.mu.Lock()
	s := d.findSessionLocked(id)
	if s == nil || from == "" && (s.tmuxName == "" || s.name != s.tmuxName) {
		d.mu.Unlock()
		return
	}
	s.name, s.tmuxName = name, name
	d.mu.Unlock()
	d.changed()
	d.save()
}

// tmuxNew makes a window in a tmux session of the host, the session too
// if there is none, and shows it (proto.TmuxNewParams).
func (d *Daemon) tmuxNew(p proto.TmuxNewParams) (proto.Session, error) {
	bin := tmuxBinary(0, nil)
	if bin == "" {
		return proto.Session{}, errors.New("tmux is not installed")
	}
	session := tmuxSessionName(p.Session)
	dir := expandHome(p.Dir)
	if dir == "" {
		dir = proto.Home()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	tmux := func(a ...string) (string, error) {
		out, err := tmuxCommand(ctx, bin, append(hostTmux(), a...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	const format = "#{window_index}\t#{pane_id}"
	var out string
	var err error
	if _, has := tmux("has-session", "-t", shell.TmuxArg("="+session)); has == nil {
		out, err = tmux("new-window", "-d", "-P", "-F", format, "-t", "="+session+":", "-c", shell.TmuxArg(dir))
	} else {
		out, err = tmux("new-session", "-d", "-P", "-F", format, "-s", shell.TmuxName(session), "-c", shell.TmuxArg(dir))
	}
	if err != nil {
		return proto.Session{}, fmt.Errorf("tmux: %s", out)
	}
	index, pane, _ := strings.Cut(out, "\t")
	i, err := strconv.Atoi(index)
	if err != nil {
		return proto.Session{}, fmt.Errorf("tmux: %s", out)
	}
	if run := strings.TrimSpace(p.Run); run != "" {
		if out, err := tmux("send-keys", "-t", pane, "-l", "--", shell.TmuxArg(run), ";", "send-keys", "-t", pane, "Enter"); err != nil {
			return proto.Session{}, fmt.Errorf("tmux: %s", out)
		}
	}
	return d.tmuxShow(proto.TmuxShowParams{Session: session, Index: i, Pane: pane, Name: session, Dir: dir, Project: p.Project, Viewer: p.Viewer})
}

// tmuxWindow renames or closes the window of a pane of State.Tmux's
// server (proto.TmuxWindowParams).
func (d *Daemon) tmuxWindow(p proto.TmuxWindowParams) error {
	if !strings.HasPrefix(p.Pane, "%") {
		return fmt.Errorf("tmux.window: %q is no tmux pane", p.Pane)
	}
	bin := tmuxBinary(0, nil)
	if bin == "" {
		return errors.New("tmux is not installed")
	}
	var args []string
	switch p.Action {
	case "rename":
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return errors.New("tmux.window: no name")
		}
		// A name such as -x is no option. The mark tells the list the
		// name was given here, to show over the agent's title.
		args = []string{"rename-window", "-t", p.Pane, "--", shell.TmuxName(name), ";", "set-option", "-w", "-t", p.Pane, "@lys_named", "1"}
	case "close":
		args = []string{"kill-window", "-t", p.Pane}
	case "move":
		to := strings.TrimSpace(p.Name)
		if to == "" {
			return errors.New("tmux.window: no session to move to")
		}
		// To the end of the session, at the next free index. -d: no
		// session changes window for it (keepWindows).
		args = []string{"move-window", "-d", "-s", p.Pane, "-t", shell.TmuxArg("=" + to + ":")}
	case "place":
		if !strings.HasPrefix(p.Target, "%") || p.Target == p.Pane {
			return fmt.Errorf("tmux.window: %q is no other tmux pane", p.Target)
		}
		// move-window takes windows, not panes: their ids, which stay as
		// the indexes around them shift.
		src, err := tmuxWindowOf(bin, hostTmux(), p.Pane)
		if err != nil {
			return err
		}
		dst, err := tmuxWindowOf(bin, hostTmux(), p.Target)
		if err != nil {
			return err
		}
		if src == dst {
			return nil
		}
		side := "-a"
		if p.Before {
			side = "-b"
		}
		args = []string{"move-window", "-d", side, "-s", src, "-t", dst}
	case "split":
		// In tmux, as ctrl+b % or " does: every client of the window sees it.
		args = []string{"split-window", "-t", p.Pane, "-c", "#{pane_current_path}"}
		switch p.Direction {
		case "", "right":
			args = append(args, "-h")
		case "left":
			args = append(args, "-h", "-b")
		case "down":
			args = append(args, "-v")
		case "up":
			args = append(args, "-v", "-b")
		default:
			return fmt.Errorf("tmux.window: no direction %q", p.Direction)
		}
	default:
		return fmt.Errorf("tmux.window: no action %q (rename, close, move, place, split)", p.Action)
	}
	if p.Action == "move" || p.Action == "place" {
		before := tmuxCurrentWindows(bin)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if out, err := tmuxCommand(ctx, bin, append(hostTmux(), args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("tmux: %s", strings.TrimSpace(string(out)))
		}
		keepWindows(bin, before)
		d.refreshTmux()
		return nil
	}
	// As the list saw it before the rename, which lists again.
	idle := p.Action == "rename" && d.claudeIdleTmux(p.Pane)
	if err := d.runTmux(bin, args); err != nil {
		return err
	}
	if idle {
		d.renameClaudeTmux(bin, p.Pane, p.Name)
	}
	return nil
}

// tmuxCurrentWindows returns the window (@n) each session of State.Tmux's
// server shows.
func tmuxCurrentWindows(bin string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sep := shell.TmuxSep()
	out, err := tmuxCommand(ctx, bin, append(hostTmux(), "list-sessions", "-F", "#{window_id}"+sep+"#{session_name}")...).Output()
	if err != nil {
		return nil
	}
	cur := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if w, s, ok := strings.Cut(line, sep); ok {
			cur[s] = w
		}
	}
	return cur
}

// keepWindows has each session that shows another window than before, as
// one whose window moved shows the next, show that one again where it
// still has it: a move takes no client or view off its window.
func keepWindows(bin string, before map[string]string) {
	if len(before) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sep := shell.TmuxSep()
	out, err := tmuxCommand(ctx, bin, append(hostTmux(), "list-windows", "-a", "-F", "#{window_id}"+sep+"#{session_name}")...).Output()
	if err != nil {
		return
	}
	has := map[string]bool{}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		has[line] = true
	}
	var args []string
	for s, w := range tmuxCurrentWindows(bin) {
		if was := before[s]; was != "" && was != w && has[was+sep+s] {
			if args != nil {
				args = append(args, ";")
			}
			args = append(args, "select-window", "-t", shell.TmuxArg("="+s+":"+was))
		}
	}
	if args != nil {
		tmuxCommand(ctx, bin, append(hostTmux(), args...)...).Run()
	}
}

// tmuxRun runs a tmux command on State.Tmux's server, and returns what it
// printed.
func (d *Daemon) tmuxRun(bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := tmuxCommand(ctx, bin, append(hostTmux(), args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// runTmux runs a tmux command on State.Tmux's server, then lists its
// windows anew, for the sidebar to show the change at once.
func (d *Daemon) runTmux(bin string, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if out, err := tmuxCommand(ctx, bin, append(hostTmux(), args...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("tmux: %s", strings.TrimSpace(string(out)))
	}
	d.refreshTmux()
	return nil
}

// tmuxSession renames or kills a tmux session of State.Tmux's server
// (proto.TmuxSessionParams).
func (d *Daemon) tmuxSession(p proto.TmuxSessionParams) error {
	bin := tmuxBinary(0, nil)
	if bin == "" {
		return errors.New("tmux is not installed")
	}
	if strings.TrimSpace(p.Session) == "" {
		return errors.New("tmux.session: no session")
	}
	sessions, err := shell.TmuxSessions(bin, hostTmux())
	if err != nil {
		return fmt.Errorf("tmux: %v", err)
	}
	base, ok := shell.FindTmuxSession(sessions, p.Session)
	if !ok {
		return fmt.Errorf("tmux: no session %s", p.Session)
	}
	switch p.Action {
	case "rename":
		name := tmuxSessionName(p.Name)
		if strings.TrimSpace(p.Name) == "" {
			return errors.New("tmux.session: no name")
		}
		if out, err := d.tmuxRun(bin, "rename-session", "-t", shell.TmuxArg("="+p.Session), "--", shell.TmuxName(name)); err != nil {
			return fmt.Errorf("tmux: %s", out)
		}
		d.tmuxRenamed(p.Session, name)
		// Its views take the new name too, as the app knows them by it: each
		// in a call of its own, as tmux stops at the first that fails.
		taken := shell.TmuxNames(sessions)
		for _, v := range viewsOf(base, sessions) {
			to := shell.TmuxLinked(name, taken)
			taken = append(taken, to)
			d.tmuxRun(bin, "rename-session", "-t", shell.TmuxArg("="+v), "--", shell.TmuxName(to))
		}
		d.refreshTmux()
		return nil
	case "kill":
		if out, err := d.tmuxRun(bin, "kill-session", "-t", shell.TmuxArg("="+p.Session)); err != nil {
			return fmt.Errorf("tmux: %s", out)
		}
		// The views Lys shows its windows in hold them too: they go with
		// it, each in a call of its own, so that one gone since the list
		// keeps none of the others.
		for _, v := range groupViews(base, sessions) {
			d.tmuxRun(bin, "kill-session", "-t", shell.TmuxArg("="+v))
		}
		d.refreshTmux()
		return nil
	}
	return fmt.Errorf("tmux.session: no action %q (rename, kill)", p.Action)
}

// viewsOf returns the views Lys made of base: marked with its id, or made
// before 2.0.5, named after it in its group.
func viewsOf(base shell.TmuxSession, sessions []shell.TmuxSession) []string {
	var names []string
	for _, s := range sessions {
		if s.Name != base.Name && base.Group != "" && s.Group == base.Group && viewBase(s.Name, sessions) == base.Name {
			names = append(names, s.Name)
		}
	}
	return names
}

// groupViews returns the views Lys made in base's group that no other
// session of the user's shows: with base gone, they would hold its
// windows. A view made before 2.0.5 is known by its name only: one named
// after a session no longer there, as base before a rename, is taken too.
func groupViews(base shell.TmuxSession, sessions []shell.TmuxSession) []string {
	if base.Group == "" {
		return nil
	}
	var names []string
	for _, s := range sessions {
		if s.Name == base.Name || s.Group != base.Group {
			continue
		}
		if b := viewBase(s.Name, sessions); b != "" {
			if b == base.Name {
				names = append(names, s.Name)
			}
			continue
		}
		if s.View != "" {
			// Its session gone: it shows base's windows now.
			names = append(names, s.Name)
			continue
		}
		if suffix, ok := lysLinkSuffix(s.Name); ok {
			if _, there := shell.FindTmuxSession(sessions, strings.TrimSuffix(s.Name, suffix)); !there {
				names = append(names, s.Name)
			}
		} else if isLinkedSession(s.Name) {
			// Kero's, name-kero-ab12.
			names = append(names, s.Name)
		}
	}
	return names
}

// tmuxRenamed has the sessions that show a window of the tmux session
// from show it as to, its new name, when they run again, as on a restore.
func (d *Daemon) tmuxRenamed(from, to string) {
	d.mu.Lock()
	changed := false
	for _, s := range d.sessions {
		for _, pn := range s.panes {
			pn.mu.Lock()
			if i := tmuxCommandSession(pn.info.Command); i > 0 && pn.info.Command[i] == from {
				pn.info.Command = slices.Clone(pn.info.Command)
				pn.info.Command[i] = to
				changed = true
			}
			pn.mu.Unlock()
		}
	}
	d.mu.Unlock()
	if changed {
		d.save()
	}
}

// tmuxCommandSession returns where the tmux session is in the command of
// a pane tmux.show started (lys __tmux [-L x] [--bar c] session index
// [pane]), 0 for another command.
func tmuxCommandSession(cmd []string) int {
	if len(cmd) < 2 || cmd[1] != "__tmux" {
		return 0
	}
	i := 2
	if i+1 < len(cmd) && cmd[i] == "-L" {
		i += 2
	}
	if i+1 < len(cmd) && cmd[i] == "--bar" {
		i += 2
	}
	if i+1 < len(cmd) && cmd[i] == "--placed" {
		i++
	}
	if i+1 >= len(cmd) {
		return 0
	}
	return i
}

// tmuxSessionName makes a name tmux takes for a session: it gives . and :
// meanings of their own.
func tmuxSessionName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '.' || r == ':' || r < ' ' {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" {
		return "lys"
	}
	return name
}

// tmuxPane is the pane id and the client of State.Tmux's server it runs.
func (d *Daemon) tmuxPane(id string) (proto.Session, *pane, tmuxView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	pn := d.findPaneLocked(id)
	if pn == nil {
		return proto.Session{}, nil, tmuxView{}, false
	}
	pn.mu.Lock()
	v, ok := pn.tmuxShown(time.Now())
	pn.mu.Unlock()
	if !ok || !slices.Equal(v.socket, hostTmux()) || v.tty == "" {
		return proto.Session{}, nil, tmuxView{}, false
	}
	return d.sessionInfo(d.sessionOfLocked(pn)), pn, v, true
}

// tmuxViewer returns a view of windows on their own (a session whose
// panes all show tmux, none placed) and what its client shows: viewer's,
// whatever started its client; else the first one tmux.show started.
// A client in a session of the user's is left where it is.
func (d *Daemon) tmuxViewer(viewer string) (proto.Session, *pane, tmuxView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	var found *session
	var foundPane *pane
	var view tmuxView
	for _, s := range d.sessions {
		for _, pn := range s.panes {
			pn.mu.Lock()
			v, ok := pn.tmuxShown(now)
			ours := pn.info.TmuxView() && !pn.info.TmuxPlaced()
			pn.mu.Unlock()
			// Only the clients of State.Tmux's server.
			if !ok || !slices.Equal(v.socket, hostTmux()) || v.tty == "" {
				continue
			}
			// The viewer's own, while it is a view of windows on their own:
			// a pane of the user's beside it stays as it is.
			if s.id == viewer && onlyViews(s) {
				return d.sessionInfo(s), pn, v, true
			}
			// Else a view of the window on its own: never a tmux pane
			// beside the user's own, which a click leaves where it is.
			if found == nil && ours && onlyViews(s) {
				found, foundPane, view = s, pn, v
			}
		}
	}
	if found == nil {
		return proto.Session{}, nil, tmuxView{}, false
	}
	return d.sessionInfo(found), foundPane, view, true
}

// switchTmux changes the window the client of v shows to p's. A client
// alone on a view of the window's session changes window in place;
// another moves to a new view, which tmux deletes once no client shows it.
func switchTmux(v tmuxView, p proto.TmuxShowParams) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sessions, err := shell.TmuxSessions(v.bin, v.socket)
	if err != nil {
		return fmt.Errorf("tmux: %v", err)
	}
	base, ok := shell.FindTmuxSession(sessions, p.Session)
	if !ok {
		return fmt.Errorf("tmux: no session %s", p.Session)
	}
	// The window by its id, which stays as indexes around it shift; by its
	// index, read a while ago, only when its pane is not known.
	window := strconv.Itoa(p.Index)
	if p.Pane != "" {
		if id, err := tmuxWindowOf(v.bin, v.socket, p.Pane); err == nil {
			window = id
		}
	}
	// Selecting a pane changes its window's, never a session's window. The
	// bar's colour is last, so that tmux stops at nothing that matters
	// should it fail.
	rest := func(target string) []string {
		var args []string
		if p.Pane != "" {
			args = append(args, ";", "select-pane", "-t", p.Pane)
		}
		if style := shell.TmuxBar(p.Bar); style != "" {
			args = append(args, ";", "set-option", "-t", "="+target+":", "status-style", style)
		}
		return args
	}
	run := func(args []string) ([]byte, error) {
		return tmuxCommand(ctx, v.bin, append(slices.Clone(v.socket), args...)...).CombinedOutput()
	}
	if v.clients == 1 && viewBase(v.session, sessions) == base.Name {
		// The client alone on a view of the session: in place.
		args := []string{"has-session", "-t", shell.TmuxArg("=" + p.Session), ";", "select-window", "-t", "=" + v.session + ":" + window}
		if out, err := run(append(args, rest(v.session)...)); err != nil {
			return errors.New(strings.TrimSpace(string(out)))
		}
		return nil
	}
	_, err = shell.TmuxMakeView(run, sessions, base, func(target string) []string {
		args := []string{"select-window", "-t", "=" + target + ":" + window, ";", "switch-client", "-c", v.tty, "-t", "=" + target}
		return append(args, rest(target)...)
	})
	return err
}

// tmuxWindowOf returns the id (@n) of the window of a tmux pane.
func tmuxWindowOf(bin string, socket []string, pane string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := tmuxCommand(ctx, bin, append(slices.Clone(socket), "display-message", "-p", "-t", pane, "#{window_id}")...).Output()
	id := strings.TrimSpace(string(out))
	if err != nil || !strings.HasPrefix(id, "@") {
		return "", fmt.Errorf("tmux: no window of pane %s", pane)
	}
	return id, nil
}

// isLysView reports whether a session is a view Lys made: marked as one
// (@lys_view, since 2.0.5); or, made before, named as one and in the group
// of the session it is named after. A session of the user's that only
// ends as a view's name would, as notes-lys, is none, and never deleted
// for having no client.
func isLysView(name string, sessions []shell.TmuxSession) bool {
	s, ok := shell.FindTmuxSession(sessions, name)
	if !ok || s.Group == "" {
		return false
	}
	if s.View != "" {
		return true
	}
	suffix, ok := lysLinkSuffix(name)
	if !ok {
		return false
	}
	b, ok := shell.FindTmuxSession(sessions, strings.TrimSuffix(name, suffix))
	return ok && b.Group == s.Group
}

// viewBase returns the session a view Lys made shows, "" for a session
// that is no view: by the view's mark, else by its name.
func viewBase(name string, sessions []shell.TmuxSession) string {
	s, ok := shell.FindTmuxSession(sessions, name)
	if !ok || !isLysView(name, sessions) {
		return ""
	}
	if s.View != "" {
		for _, b := range sessions {
			if b.ID == s.View && b.Group == s.Group && b.View == "" {
				return b.Name
			}
		}
		return ""
	}
	suffix, _ := lysLinkSuffix(name)
	return strings.TrimSuffix(name, suffix)
}

// keepLinked has tmux delete a view once no client shows it. keep-group
// (tmux 3.4, CHANGES) keeps it while it is the last of its group. Older
// tmux gets nothing: on would delete a view left the last of its group,
// as when its session was killed elsewhere, with the windows it holds;
// dropStaleLinked deletes the others, a while later.
func keepLinked(bin string, socket []string, linked string) {
	sessions, err := shell.TmuxSessions(bin, socket)
	if err != nil || !isLysView(linked, sessions) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tmuxCommand(ctx, bin, append(slices.Clone(socket), "set-option", "-t", "="+linked+":", "destroy-unattached", "keep-group")...).Run()
}
