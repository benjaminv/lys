//go:build !windows

package daemon

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"kero/internal/proto"
	"kero/internal/shell"
)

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
		// The screen with its cursor, read in one run so that nothing is
		// drawn between the two.
		read := func() (vt string, cursor cell, err error) {
			out, err := run("capture-pane", "-p", "-e", "-t", pane, ";", "display-message", "-p", "-t", pane, "#{cursor_x} #{cursor_y}")
			out = strings.TrimSuffix(out, "\n")
			i := strings.LastIndexByte(out, '\n') + 1
			if _, err := fmt.Sscanf(out[i:], "%d %d", &cursor.x, &cursor.y); err != nil {
				cursor = noCell
			}
			return out[:i], cursor, err
		}
		sep := shell.TmuxSep()
		// Copy mode or a menu takes keys as tmux's, and synchronized panes
		// would send them to the window's other panes too.
		state, err := run("display-message", "-p", "-t", pane, "#{pane_in_mode}"+sep+"#{pane_synchronized}"+sep+"#{@lys_agent_state}"+sep+"#{pane_title}"+sep+"#{pane_width}")
		f := strings.Split(strings.TrimRight(state, "\n"), sep)
		if err != nil || len(f) != 5 || f[0] != "0" || f[1] == "1" {
			return
		}
		if cols, err := strconv.Atoi(f[4]); err != nil || !renameFits(typed, cols) {
			return
		}
		screen, err := run("capture-pane", "-p", "-t", pane)
		if err != nil || tmuxStatus(f[2], "claude", f[3], screen, true) != proto.Idle {
			return
		}
		if vt, cursor, err := read(); err != nil || !claudePromptEmpty(vt, cursor) {
			return
		}
		if _, err := run("send-keys", "-t", pane, "-l", "--", shell.TmuxArg(typed)); err != nil {
			return
		}
		time.Sleep(renameWait)
		// Enter only on the text as typed, in the box (renameClaudePanes).
		if vt, cursor, err := read(); err != nil {
			return
		} else if text, ok := claudePrompt(vt, cursor); !ok || text != typed {
			return
		}
		if mode, err := run("display-message", "-p", "-t", pane, "#{pane_in_mode}"); err != nil || strings.TrimSpace(mode) != "0" {
			return
		}
		run("send-keys", "-t", pane, "Enter")
	}()
}
