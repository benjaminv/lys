package daemon

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// hostTmux names the server whose windows State.Tmux lists: the default
// one, or for tests, the one named by $LYS_TMUX_SERVER (tmux -L).
func hostTmux() []string {
	if n := os.Getenv("LYS_TMUX_SERVER"); n != "" {
		return []string{"-L", n}
	}
	return nil
}

// tmuxCommand runs a tmux command of kerod's own. -u keeps tmux to UTF-8
// whatever kerod's locale: without one, as when the app is opened from
// Finder, tmux prints a format's tabs and non-ASCII characters as "_".
// A server it starts gets a UTF-8 locale too, for its windows' shells.
func tmuxCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, append([]string{"-u"}, args...)...)
	// The context kills tmux; a process it left holding the output would
	// otherwise keep the caller past it.
	cmd.WaitDelay = time.Second
	if os.Getenv("LANG") == "" && os.Getenv("LC_ALL") == "" && os.Getenv("LC_CTYPE") == "" {
		lang := "en_US.UTF-8"
		if runtime.GOOS == "linux" {
			lang = "C.UTF-8"
		}
		cmd.Env = append(os.Environ(), "LANG="+lang)
	}
	return cmd
}
