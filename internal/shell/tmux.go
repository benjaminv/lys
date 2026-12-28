package shell

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tmux returns the path of tmux: on PATH, else in Homebrew's or the
// system's places, which a service's PATH (launchd's /usr/bin:/bin:…)
// leaves out; "" for none.
func Tmux() string {
	if p, err := exec.LookPath("tmux"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux", "/usr/bin/tmux", "/home/linuxbrew/.linuxbrew/bin/tmux"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// TmuxLinked names a new tmux session linked to session's, for Lys to
// show one of its windows: session-lys, or session-lys-2 and on while
// another view of it holds that, of the sessions taken.
func TmuxLinked(session string, taken []string) string {
	name := session + "-lys"
	for n := 2; slices.Contains(taken, name); n++ {
		name = session + "-lys-" + strconv.Itoa(n)
	}
	return name
}

// TmuxSession is a session of a tmux server: View is its @lys_view
// option, the id of the session it is Lys's view of, set as Lys makes it.
type TmuxSession struct {
	Name, ID, Group, View string
	Attached              int
	Created               int64 // unix seconds
}

// TmuxSessions lists a tmux server's sessions, socket its -L or -S.
func TmuxSessions(bin string, socket []string) ([]TmuxSession, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Fields part by a mark no name holds; the name, the user's, is last.
	sep := TmuxSep()
	format := strings.Join([]string{"#{session_id}", "#{session_group}", "#{@lys_view}", "#{session_attached}", "#{session_created}", "#{session_name}"}, sep)
	// -u: a name of other than ASCII would read as _ without a UTF-8 locale.
	args := append(append([]string{"-u"}, socket...), "list-sessions", "-F", format)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return ParseTmuxSessions(string(out), sep), nil
}

// ParseTmuxSessions reads list-sessions' lines of TmuxSessions' format.
func ParseTmuxSessions(out, sep string) []TmuxSession {
	var ss []TmuxSession
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		f := strings.SplitN(line, sep, 6)
		if len(f) != 6 || f[5] == "" {
			continue
		}
		s := TmuxSession{ID: f[0], Group: f[1], View: f[2], Name: f[5]}
		s.Attached, _ = strconv.Atoi(f[3])
		s.Created, _ = strconv.ParseInt(f[4], 10, 64)
		ss = append(ss, s)
	}
	return ss
}

// FindTmuxSession returns the session named name.
func FindTmuxSession(ss []TmuxSession, name string) (TmuxSession, bool) {
	i := slices.IndexFunc(ss, func(s TmuxSession) bool { return s.Name == name })
	if i < 0 {
		return TmuxSession{}, false
	}
	return ss[i], true
}

// TmuxNames are the names of sessions.
func TmuxNames(ss []TmuxSession) []string {
	names := make([]string, len(ss))
	for i, s := range ss {
		names[i] = s.Name
	}
	return names
}

// TmuxSep is a separator of a format's fields that no field holds: tmux
// prints control characters escaped, and names, paths and titles may hold
// tabs.
func TmuxSep() string {
	return "\t|" + rand.Text()[:10] + "|\t"
}

// TmuxArg makes s an argument tmux takes as it is: one ending in ; ends a
// command, unless the ; is escaped.
func TmuxArg(s string) string {
	if strings.HasSuffix(s, ";") {
		return s[:len(s)-1] + `\;`
	}
	return s
}

// TmuxName makes name an argument tmux takes as a session's or window's
// new name, as it is: tmux expands formats in those, #S and the like.
func TmuxName(name string) string {
	return TmuxArg(strings.ReplaceAll(name, "#", "##"))
}

// TmuxMakeView makes a new session of tmux's linked to base's, its view,
// marked as Lys's view of it, by the first name of TmuxLinked's free, and
// returns the name. run runs tmux commands, ; separated; then gives those
// to run after, in the same run, on the view of that name. Another view
// made at the same moment may take the name this read as free: this takes
// the next.
//
// A session in no group gets one named after it as it is first linked to,
// and tmux takes an old group of that name, which outlives a rename of
// its sessions: linking to it would put base in a stranger's group, whose
// windows then replace base's. Base then takes a name no group has while
// the view is made, in the same run, so that no other command comes
// between; the view gets a name of its own first, so that the run cannot
// fail half way with base renamed, and its name after.
func TmuxMakeView(run func(args []string) ([]byte, error), sessions []TmuxSession, base TmuxSession, then func(view string) []string) (string, error) {
	taken := TmuxNames(sessions)
	// tmux stops at a failed command: without has-session, new-session -t
	// on a session gone since the list makes a new, empty group of the name.
	has := []string{"has-session", "-t", TmuxArg("=" + base.Name)}
	mark := func(view string) []string {
		return []string{";", "set-option", "-t", "=" + view + ":", "@lys_view", base.ID}
	}
	from := ""
	if base.Group == "" && slices.ContainsFunc(sessions, func(s TmuxSession) bool { return s.Group == base.Name }) {
		for range 20 {
			// Named as Lys 2.0.0 named views, which the sidebar knows.
			tmp := base.Name + "-lys-" + hex.EncodeToString([]byte(rand.Text()[:2]))
			if slices.Contains(taken, tmp) {
				continue
			}
			link := base.Name + "-lys-link-" + strings.ToLower(rand.Text()[:6])
			args := append(slices.Clone(has),
				";", "rename-session", "-t", TmuxArg("="+base.Name), "--", TmuxName(link),
				";", "new-session", "-d", "-t", TmuxArg("="+link), "-s", TmuxName(tmp),
				";", "rename-session", "-t", TmuxArg("="+link), "--", TmuxName(base.Name))
			out, err := run(append(args, mark(tmp)...))
			if err == nil {
				from = tmp
				taken = append(taken, tmp)
				break
			}
			run([]string{"rename-session", "-t", TmuxArg("=" + link), "--", TmuxName(base.Name)})
			if !strings.Contains(string(out), "duplicate session") {
				return "", errors.New(strings.TrimSpace(string(out)))
			}
			taken = append(taken, tmp)
		}
		if from == "" {
			return "", errors.New("no free name for a view of " + base.Name)
		}
	}
	for range 20 {
		view := TmuxLinked(base.Name, taken)
		var args []string
		if from != "" {
			args = []string{"rename-session", "-t", "=" + from, "--", TmuxName(view)}
		} else {
			args = append(slices.Clone(has), ";", "new-session", "-d", "-t", TmuxArg("="+base.Name), "-s", TmuxName(view))
			args = append(args, mark(view)...)
		}
		if rest := then(view); len(rest) > 0 {
			args = append(append(args, ";"), rest...)
		}
		out, err := run(args)
		if err == nil {
			return view, nil
		}
		if !strings.Contains(string(out), "duplicate session") {
			return "", errors.New(strings.TrimSpace(string(out)))
		}
		taken = append(taken, view)
	}
	return "", errors.New("no free name for a view of " + base.Name)
}

// TmuxBar is the status-style of a tmux status bar coloured c, #rrggbb,
// with white text; "" for anything else, which tmux is never given.
func TmuxBar(c string) string {
	if len(c) != 7 || c[0] != '#' {
		return ""
	}
	if _, err := hex.DecodeString(c[1:]); err != nil {
		return ""
	}
	return "bg=" + c + ",fg=#ffffff"
}
