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

// renameWait is the time between the text and its Enter: Claude takes an
// Enter that comes with the text as a paste's newline.
const renameWait = 300 * time.Millisecond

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

// claudePrompt returns what Claude's input box holds, from the screen as
// escape sequences with colours (a terminal's snapshot, tmux's
// capture-pane -e): its last ❯ line without the dim suggestion Claude
// draws in an empty box. ok is false when no box shows, closed by a rule
// under that one line.
func claudePrompt(vt string) (text string, ok bool) {
	lines := plainLines(vt)
	for i := len(lines) - 1; i >= 0; i-- {
		rest, found := strings.CutPrefix(lines[i], "❯")
		if !found {
			continue
		}
		for _, l := range lines[i+1:] {
			if l = strings.TrimSpace(l); l != "" {
				if !strings.HasPrefix(l, "─") {
					return "", false
				}
				return strings.TrimSpace(strings.ReplaceAll(rest, "\u00a0", " ")), true
			}
		}
		return "", false
	}
	return "", false
}

// claudePromptEmpty reports whether the screen shows Claude's input box
// empty.
func claudePromptEmpty(vt string) bool {
	text, ok := claudePrompt(vt)
	return ok && text == ""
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
				dim = sgrDim(vt[i+2:j], dim)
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

// sgrDim returns whether text is dim after the SGR params: 2 sets it, 0 and
// 22 clear it. A colour's own numbers (38;5;n, 38;2;r;g;b, as 48 and 58)
// are no attributes; in the colon form they are one param.
func sgrDim(params string, dim bool) bool {
	if params == "" {
		return false
	}
	ps := strings.Split(params, ";")
	for i := 0; i < len(ps); i++ {
		switch p := ps[i]; p {
		case "0", "22":
			dim = false
		case "2":
			dim = true
		case "38", "48", "58":
			if i+1 < len(ps) {
				switch ps[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				}
			}
		}
	}
	return dim
}

// renameClaudePanes types /rename name into the session's panes where
// Claude is idle with its input box empty. A pane that shows tmux is left
// to the tmux window's rename: its keys go to tmux.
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
		ok := proc != nil && pn.term != nil && pn.info.Agent == "claude" && pn.info.Status == proto.Idle &&
			pn.info.Tmux == "" && pn.tmux.at.IsZero() && claudePromptEmpty(string(pn.term.Snapshot()))
		pn.mu.Unlock()
		if !ok {
			continue
		}
		go func() {
			if _, err := proc.Write([]byte(typed)); err != nil {
				return
			}
			time.Sleep(renameWait)
			// Enter only on the text as typed, in the box: else something
			// came up meanwhile, as a permission prompt, or the user typed.
			pn.mu.Lock()
			text, ok := claudePrompt(string(pn.term.Snapshot()))
			same := pn.proc == proc && ok && text == typed && pn.info.Status == proto.Idle
			pn.mu.Unlock()
			if same {
				proc.Write([]byte("\r"))
			}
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
// Claude is idle with its input box empty, as it reads now: the list may
// be seconds old.
func (d *Daemon) renameClaudeTmux(bin, pane, name string) {
	typed := renameTyped(name)
	if typed == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		run := func(args ...string) (string, error) {
			out, err := tmuxCommand(ctx, bin, append(hostTmux(), args...)...).Output()
			return string(out), err
		}
		sep := shell.TmuxSep()
		// Copy mode or a menu takes keys as tmux's, and synchronized panes
		// would send them to the window's other panes too.
		state, err := run("display-message", "-p", "-t", pane, "#{pane_in_mode}"+sep+"#{pane_synchronized}"+sep+"#{@lys_agent_state}"+sep+"#{pane_title}")
		f := strings.Split(strings.TrimRight(state, "\n"), sep)
		if err != nil || len(f) != 4 || f[0] != "0" || f[1] == "1" {
			return
		}
		screen, err := run("capture-pane", "-p", "-t", pane)
		if err != nil || tmuxStatus(f[2], "claude", f[3], screen, true) != proto.Idle {
			return
		}
		if vt, err := run("capture-pane", "-p", "-e", "-t", pane); err != nil || !claudePromptEmpty(vt) {
			return
		}
		if _, err := run("send-keys", "-t", pane, "-l", "--", shell.TmuxArg(typed)); err != nil {
			return
		}
		time.Sleep(renameWait)
		// Enter only on the text as typed, in the box (renameClaudePanes).
		if vt, err := run("capture-pane", "-p", "-e", "-t", pane); err != nil {
			return
		} else if text, ok := claudePrompt(vt); !ok || text != typed {
			return
		}
		if mode, err := run("display-message", "-p", "-t", pane, "#{pane_in_mode}"); err != nil || strings.TrimSpace(mode) != "0" {
			return
		}
		run("send-keys", "-t", pane, "Enter")
	}()
}
