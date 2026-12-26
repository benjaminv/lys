package shell

import (
	"context"
	"encoding/hex"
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

// TmuxSessions are the names of a tmux server's sessions, socket its -L
// or -S; none when it cannot tell.
func TmuxSessions(bin string, socket []string) []string {
	var names []string
	for name := range TmuxGroups(bin, socket) {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// TmuxGroups are a tmux server's sessions, each with its group ("" for
// none); none when it cannot tell.
func TmuxGroups(bin string, socket []string) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// -u: a name of other than ASCII would read as _ without a UTF-8 locale.
	args := append(append([]string{"-u"}, socket...), "list-sessions", "-F", "#{session_name}\t#{session_group}")
	out, err := exec.CommandContext(ctx, bin, args...).Output()
	if err != nil {
		return nil
	}
	groups := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		name, group, _ := strings.Cut(line, "\t")
		if name != "" {
			groups[name] = group
		}
	}
	return groups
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
