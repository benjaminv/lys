package daemon

import (
	"context"
	"strings"
	"time"
	"unicode"

	"kero/internal/proto"
	"kero/internal/shell"
)

// A session or tmux window renamed in Lys names the Claude conversation in
// it too, with /rename, as Lys 1 did: only while Claude is idle at an
// empty prompt, as Enter on a permission prompt, a picker or a half-typed
// message would do something else. Else the name stays Lys's own.

// renameTyped is what is typed for name: one line, no control characters.
func renameTyped(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return ""
	}
	return "/rename " + name
}

// claudePromptEmpty reports whether the screen, as escape sequences with
// colours (a terminal's snapshot, tmux's capture-pane -e), shows Claude's
// input box empty: its last ❯ line holds nothing but the dim suggestion
// Claude draws in an empty box, and a rule closes the box under it.
func claudePromptEmpty(vt string) bool {
	lines := plainLines(vt)
	for i := len(lines) - 1; i >= 0; i-- {
		rest, ok := strings.CutPrefix(lines[i], "❯")
		if !ok {
			continue
		}
		if strings.TrimSpace(strings.ReplaceAll(rest, "\u00a0", " ")) != "" {
			return false
		}
		for _, l := range lines[i+1:] {
			if l = strings.TrimSpace(l); l != "" {
				return strings.HasPrefix(l, "─")
			}
		}
		return false
	}
	return false
}

// plainLines returns the screen's lines without escape sequences or the
// text drawn dim (SGR 2, till 0 or 22).
func plainLines(vt string) []string {
	var lines []string
	var b strings.Builder
	dim := false
	for i := 0; i < len(vt); {
		c := vt[i]
		switch {
		case c == '\x1b' && i+1 < len(vt) && vt[i+1] == '[':
			j := i + 2
			for j < len(vt) && (vt[j] < 0x40 || vt[j] > 0x7e) {
				j++
			}
			if j < len(vt) && vt[j] == 'm' {
				params := vt[i+2 : j]
				if params == "" {
					dim = false
				}
				for _, p := range strings.Split(params, ";") {
					switch p {
					case "0", "22":
						dim = false
					case "2":
						dim = true
					}
				}
			}
			i = j + 1
		case c == '\x1b' && i+1 < len(vt) && vt[i+1] == ']':
			// A link or a title: to BEL or ST.
			j := i + 2
			for j < len(vt) && vt[j] != '\a' && !(vt[j] == '\x1b' && j+1 < len(vt) && vt[j+1] == '\\') {
				j++
			}
			if j < len(vt) && vt[j] == '\x1b' {
				j++
			}
			i = j + 1
		case c == '\x1b':
			i += 2
		case c == '\n':
			lines = append(lines, b.String())
			b.Reset()
			i++
		case c < 0x20:
			i++
		default:
			j := i + 1
			for j < len(vt) && vt[j] >= 0x80 && vt[j] < 0xc0 {
				j++
			}
			if !dim {
				b.WriteString(vt[i:j])
			}
			i = j
		}
	}
	return append(lines, b.String())
}

// renameClaudePanes types /rename name into the session's idle Claude
// panes whose input box is empty.
func (d *Daemon) renameClaudePanes(id, name string) {
	typed := renameTyped(name)
	if typed == "" {
		return
	}
	d.mu.Lock()
	s := d.findSessionLocked(id)
	var panes []*pane
	if s != nil {
		panes = append(panes, s.panes...)
	}
	d.mu.Unlock()
	for _, pn := range panes {
		pn.mu.Lock()
		proc := pn.proc
		ok := proc != nil && pn.info.Agent == "claude" && pn.info.Status == proto.Idle && claudePromptEmpty(string(pn.term.Snapshot()))
		pn.mu.Unlock()
		if !ok {
			continue
		}
		go func() {
			if _, err := proc.Write([]byte(typed)); err != nil {
				return
			}
			// Claude takes a paste's Enter as a newline: it comes apart.
			time.Sleep(300 * time.Millisecond)
			proc.Write([]byte("\r"))
		}()
	}
}

// claudeIdleTmux reports whether the host's tmux list has Claude idle in
// the tmux pane.
func (d *Daemon) claudeIdleTmux(pane string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, w := range d.tmuxWindows {
		if w.Pane == pane {
			return w.Agent == "claude" && w.Status == proto.Idle
		}
	}
	return false
}

// renameClaudeTmux types /rename name into a tmux pane, Claude's, while
// its input box is empty.
func (d *Daemon) renameClaudeTmux(bin, pane, name string) {
	typed := renameTyped(name)
	if typed == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		tmux := append(hostTmux(), "display-message", "-p", "-t", pane, "#{pane_in_mode}")
		if out, err := tmuxCommand(ctx, bin, tmux...).Output(); err != nil || strings.TrimSpace(string(out)) != "0" {
			return
		}
		screen, err := tmuxCommand(ctx, bin, append(hostTmux(), "capture-pane", "-p", "-e", "-t", pane)...).Output()
		if err != nil || !claudePromptEmpty(string(screen)) {
			return
		}
		if tmuxCommand(ctx, bin, append(hostTmux(), "send-keys", "-t", pane, "-l", "--", shell.TmuxArg(typed))...).Run() != nil {
			return
		}
		time.Sleep(300 * time.Millisecond)
		tmuxCommand(ctx, bin, append(hostTmux(), "send-keys", "-t", pane, "Enter")...).Run()
	}()
}
