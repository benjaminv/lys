package main

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"kero/internal/proto"
	"kero/internal/remote"
	"kero/internal/settings"
)

// gitHosts take git commands only, never a shell: no host of Lys's.
var gitHosts = map[string]bool{
	"github.com": true, "gitlab.com": true, "bitbucket.org": true,
	"ssh.dev.azure.com": true, "vs-ssh.visualstudio.com": true,
}

// sshHosts reads the aliases of an ssh config a shell can open on, as Lys
// 1.x listed them: each Host's names without a pattern, but those of git
// hosting, or of the user git.
func sshHosts(text string) []string {
	type block struct {
		names          []string
		hostName, user string
	}
	var blocks []*block
	var cur *block
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, _ := strings.Cut(strings.Join(strings.Fields(strings.Replace(line, "=", " ", 1)), " "), " ")
		switch strings.ToLower(key) {
		case "host":
			cur = &block{names: strings.Fields(val)}
			blocks = append(blocks, cur)
		case "match":
			cur = nil
		case "hostname":
			if cur != nil && cur.hostName == "" {
				cur.hostName = val
			}
		case "user":
			if cur != nil && cur.user == "" {
				cur.user = val
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, b := range blocks {
		for _, n := range b.names {
			target := strings.ToLower(b.hostName)
			if target == "" {
				target = strings.ToLower(n)
			}
			if strings.ContainsAny(n, "*?!") || b.user == "git" || gitHosts[target] || !remote.ValidName(n) || seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// sshConfig reads an ssh config file with the files its Include lines
// name in their places, as ssh does: a path relative to ~/.ssh, ~ for
// the home folder, and patterns. A file that can't be read is left out.
func sshConfig(home, path string, depth int) string {
	b, err := os.ReadFile(path)
	if err != nil || depth > 8 {
		return ""
	}
	var out strings.Builder
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(strings.Replace(strings.TrimSpace(line), "=", " ", 1))
		if len(f) < 2 || !strings.EqualFold(f[0], "include") {
			out.WriteString(line + "\n")
			continue
		}
		for _, p := range f[1:] {
			switch {
			case strings.HasPrefix(p, "~/"):
				p = filepath.Join(home, p[2:])
			case !filepath.IsAbs(p):
				p = filepath.Join(home, ".ssh", p)
			}
			matches, _ := filepath.Glob(p)
			for _, m := range matches {
				out.WriteString(sshConfig(home, m, depth+1) + "\n")
			}
		}
	}
	return out.String()
}

// addSSHHosts adds the hosts of ~/.ssh/config to the configuration once,
// as Lys 1.x showed them all, on demand: listed, and connected only once
// the user opens something on one, as some are work servers that lock out
// repeated logins. A name taken already is left as it is, and one removed
// after does not come back. It is done once a save succeeds.
//
// Those an earlier version imported, connecting at each launch, are
// checked once (sshCheck): see sshImported.
func (a *App) addSSHHosts() {
	if a.prefs.SSHHosts && a.prefs.SSHHostsOnDemand {
		return
	}
	home := proto.Home()
	names := sshHosts(sshConfig(home, filepath.Join(home, ".ssh", "config"), 0))
	s := a.set.Clone()
	if !a.prefs.SSHHosts {
		for _, n := range names {
			if s.Host(n) != nil {
				continue
			}
			h, err := settings.ParseHost(n + "=" + n)
			if err != nil {
				continue
			}
			h.OnDemand = true
			s.Hosts = append(s.Hosts, h)
		}
		if len(s.Hosts) != len(a.set.Hosts) {
			if settings.Save(s) != nil {
				return // again at the next launch
			}
			a.set, a.applied = s, s.Clone()
		}
	} else {
		a.sshCheck = map[string]bool{}
		for _, h := range a.set.Hosts {
			if a.sshImported(h, names) {
				a.sshCheck[h.Name] = true
			}
		}
	}
	a.prefs.SSHHosts = true
	if len(a.sshCheck) == 0 {
		a.prefs.SSHHostsOnDemand = true
	}
	a.savePrefs()
}

// sshImported reports whether a host looks as an earlier version imported
// it from ~/.ssh/config, connecting at each launch, and as the user never
// used it: named and addressed by an alias there, with no option set, and
// nothing of it in the app's memory (a fold, an order, a hidden tmux
// session) or a port forward. Such a host connects once more, at this
// launch: one that fails, or has no session, project or tmux window,
// becomes on demand (checkedSSHHost).
func (a *App) sshImported(h settings.Host, names []string) bool {
	if h.RemoteControl || h.Tmux || h.Color != "" || h.OnDemand || !slices.Contains(names, h.Name) {
		return false
	}
	if as, err := settings.ParseHost(h.Name + "=" + h.Name); err != nil || as.Addr != h.Addr {
		return false
	}
	for _, k := range []string{"host:", "other:", "empty:", "tmuxhidden:"} {
		if _, ok := a.prefs.Collapsed[k+h.Name]; ok {
			return false
		}
	}
	for k := range a.prefs.Collapsed {
		if strings.HasPrefix(k, "tmux:"+h.Name+":") {
			return false
		}
	}
	for k := range a.prefs.TmuxHidden {
		if strings.HasPrefix(k, h.Name+":") {
			return false
		}
	}
	if len(a.prefs.TmuxOrder[h.Name]) > 0 {
		return false
	}
	for _, f := range a.set.Forwards {
		if strings.EqualFold(f.Host, h.Name) {
			return false
		}
	}
	return true
}

// checkedSSHHost takes the one-off check of a host an earlier version
// imported: used, as it has a session, a project or a tmux window, it
// connects at launch as before; else it becomes on demand, and the app
// lets go of it.
func (a *App) checkedSSHHost(h *host, used bool) {
	if !a.sshCheck[h.name] {
		return
	}
	delete(a.sshCheck, h.name)
	if len(a.sshCheck) == 0 && !a.sshDeferred {
		a.prefs.SSHHostsOnDemand = true
		a.savePrefs()
	}
	if used {
		return
	}
	a.setOnDemand(h, true)
	a.idleHost(h)
}

// sshCheckLater leaves a checked host that failed for a reason that may
// pass, as asleep, idle for this launch, unsaved: a later launch, where it
// connects, checks it again.
func (a *App) sshCheckLater(h *host) {
	if !a.sshCheck[h.name] {
		return
	}
	delete(a.sshCheck, h.name)
	a.sshDeferred = true
	a.idleHost(h)
}

// idleHost lets go of a host the check left idle, keeping a row of it.
func (a *App) idleHost(h *host) {
	a.closeHost(h)
	h.conn, h.err, h.errKind, h.demoted = connIdle, "", nil, true
}

// sshCheckWait is how long the check waits after a host's first state for
// its tmux windows: kerod lists them only once an app follows, after the
// first state.
const sshCheckWait = 5 * time.Second

// sshCheckState takes a checked host's state: one with a session, a
// project or a tmux window is used; else, its first, the check decides a
// moment later (sshCheckSettle), once its tmux list came.
func (a *App) sshCheckState(h *host, st proto.State, hostFirst bool) {
	if !a.sshCheck[h.name] {
		return
	}
	if len(st.Sessions) > 0 || len(st.Projects) > 0 || len(st.Tmux) > 0 {
		a.checkedSSHHost(h, true)
		return
	}
	if hostFirst {
		gen := h.gen
		time.AfterFunc(sshCheckWait, func() { a.update(func() { a.sshCheckSettle(h, gen) }) })
	}
}

// sshCheckSettle decides the check of a host whose states showed nothing
// of the user's, on the connection gen, unless that one is gone.
func (a *App) sshCheckSettle(h *host, gen int) {
	if h.gen != gen || h.conn != connReady {
		return
	}
	a.checkedSSHHost(h, len(a.sessionsOf(h)) > 0 || len(a.projectsOf(h)) > 0 || len(h.tmux) > 0)
}

// setOnDemand sets whether a host connects only once used, in the
// configuration, and in the host the app keeps.
func (a *App) setOnDemand(h *host, on bool) {
	h.cfg.OnDemand = on
	s := a.applied.Clone()
	if cfg := s.Host(h.name); cfg != nil && cfg.OnDemand != on {
		cfg.OnDemand = on
		a.applySettings(s)
	}
}
