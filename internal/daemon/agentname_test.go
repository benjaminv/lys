package daemon

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

const claudeBox = "─────\r\n❯ %s\r\n─────\r\n  ? for shortcuts\r\n"

func TestClaudePromptEmpty(t *testing.T) {
	for _, c := range []struct {
		name, screen string
		want         bool
	}{
		{"empty", fmt.Sprintf(claudeBox, ""), true},
		{"suggestion", fmt.Sprintf(claudeBox, "\x1b[2mTry \"fix lint errors\"\x1b[0m"), true},
		{"suggestion, 22", fmt.Sprintf(claudeBox, "\x1b[2;37mTry it\x1b[22m"), true},
		{"typed", fmt.Sprintf(claudeBox, "half a message"), false},
		{"typed after suggestion", fmt.Sprintf(claudeBox, "\x1b[2mTry\x1b[0m x"), false},
		{"an earlier message", "❯ done\r\n\r\nworking…\r\n", false},
		{"history above an empty box", "❯ done\r\n" + fmt.Sprintf(claudeBox, ""), true},
		{"two lines typed", "─────\r\n❯ one\r\n  two\r\n─────\r\n", false},
		{"no box", "$ \r\n", false},
		{"typed in true colour", fmt.Sprintf(claudeBox, "\x1b[38;2;177;185;249m/clear\x1b[39m"), false},
		{"typed in colour 2", fmt.Sprintf(claudeBox, "\x1b[38;5;2m/clear\x1b[0m"), false},
		{"typed on a background", fmt.Sprintf(claudeBox, "\x1b[48;2;2;2;2mx\x1b[0m"), false},
		{"typed green", fmt.Sprintf(claudeBox, "\x1b[32mx\x1b[0m"), false},
		{"dim in true colour", fmt.Sprintf(claudeBox, "\x1b[2;38;2;9;9;9mTry it\x1b[0m"), true},
		{"colon colour", fmt.Sprintf(claudeBox, "\x1b[38:2::1:2:3mx\x1b[0m"), false},
		{"a link under the box", fmt.Sprintf(claudeBox, "") + "\x1b]8;id=a;file:///x\x1b\\~/x\x1b]8;;\a\r\n", true},
		{"a link typed", fmt.Sprintf(claudeBox, "\x1b]8;;file:///x\x1b\\x\x1b]8;;\x1b\\"), false},
	} {
		if got := claudePromptEmpty(c.screen); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The terminal's own snapshot reads as the screen does.
func TestClaudePromptEmptySnapshot(t *testing.T) {
	done := make(chan struct{})
	term, err := terminal.New(terminal.Options{Conn: quiet{done}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { close(done); term.Close() }()
	term.Resize(40, 8)
	term.Feed([]byte("❯ earlier\r\n" + fmt.Sprintf(claudeBox, "\x1b[2mTry it\x1b[0m")))
	until(t, func() bool { return strings.Contains(term.Text(), "shortcuts") })
	if !claudePromptEmpty(string(term.Snapshot())) {
		t.Errorf("empty box not seen in %q", term.Snapshot())
	}
	for _, typed := range []string{"typed", "\x1b[38;2;177;185;249m/clear\x1b[39m", "\x1b[32m/compact\x1b[0m"} {
		term.Feed([]byte("\x1b[2J\x1b[H" + fmt.Sprintf(claudeBox, typed)))
		until(t, func() bool { return !strings.Contains(term.Text(), "Try it") })
		if claudePromptEmpty(string(term.Snapshot())) {
			t.Errorf("typed text taken as empty: %q", term.Snapshot())
		}
	}
}

func TestRenameFits(t *testing.T) {
	if !renameFits("/rename ab", 13) || renameFits("/rename ab", 12) || renameFits("/rename é", 12) {
		t.Error("wrong fit")
	}
}

func TestRenameTyped(t *testing.T) {
	if got := renameTyped(" a\nb\tc\x1b "); got != "/rename a b c" {
		t.Errorf("got %q", got)
	}
	if got := renameTyped(" \n"); got != "" {
		t.Errorf("got %q", got)
	}
}

func until(t *testing.T, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}
