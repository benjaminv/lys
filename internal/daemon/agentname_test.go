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
		{"modifyOtherKeys before typed text", fmt.Sprintf(claudeBox, "\x1b[>4;2mtyped\x1b[0m"), false},
		{"modifyOtherKeys before an empty box", "\x1b[>4;2m" + fmt.Sprintf(claudeBox, ""), true},
		{"a link typed", fmt.Sprintf(claudeBox, "\x1b]8;;file:///x\x1b\\x\x1b]8;;\x1b\\"), false},
	} {
		// Wherever the cursor is: at the box's start, it takes no typed
		// text for a suggestion.
		start := cell{boxStart, strings.Count(c.screen[:max(strings.LastIndex(c.screen, "❯"), 0)], "\n")}
		for _, cursor := range []cell{noCell, start} {
			if got := claudePromptEmpty(c.screen, cursor); got != c.want {
				t.Errorf("%s, cursor %v: %v, want %v", c.name, cursor, got, c.want)
			}
		}
	}
}

// What Claude Code 2.1.358 draws after its ❯ on a light background, where
// a suggestion is grey, not dim: captured from tmux 3.4, or where named
// from Claude itself. The cursor's column is as captured.
func TestClaudePromptEmptyLight(t *testing.T) {
	for _, c := range []struct {
		name, box string
		x         int
		want      bool
	}{
		{"after a reply", "\x1b[38;5;240myes, push feature/remote-image-paste as a backup\x1b[39m", 2, true},
		{"at launch", "\x1b[38;5;240mTry \"fix lint errors\"\x1b[39m", 2, true},
		{"ANSI theme", "\x1b[90mTry \"fix lint errors\"\x1b[39m", 2, true},
		{"true colour, no tmux", "\x1b[38;2;95;95;95mTry \"how does <filepath> work?\"", 2, true},
		{"typed", "half typed", 12, false},
		{"typed, ctrl+a", "half typed", 2, false},
		{"command", "\x1b[38;5;63m/clear\x1b[39m", 8, false},
		{"command, ctrl+a", "/clear", 2, false},
		{"command, no tmux", "\x1b[38;2;76;76;238m/clear\x1b[39m", 8, false},
		{"command with a grey hint", "\x1b[38;5;63m/rename  \x1b[38;5;240m[name]\x1b[39m", 10, false},
		{"command with a grey hint, ctrl+a", "/rename\x1b[38;5;240m[name]\x1b[39m", 2, false},
		{"command with a hint, ANSI theme, ctrl+a", "/rename\x1b[90m[name]\x1b[39m", 2, false},
		{"ultrathink, ctrl+a", "u\x1b[38;5;130ml\x1b[38;5;94mt\x1b[38;5;29mr\x1b[38;5;26ma\x1b[38;5;62mt\x1b[38;5;127mh\x1b[38;5;160mi\x1b[38;5;130mn\x1b[38;5;94mk\x1b[39m", 2, false},
		{"pasted, ctrl+a", "[Pasted text #1 +30 lines]", 2, false},
		// Not seen of Claude: in doubt, the box holds text.
		{"grey, the cursor after it", "\x1b[38;5;240mTry it\x1b[39m", 8, false},
		{"grey, the cursor in it", "\x1b[38;5;240mTry it\x1b[39m", 3, false},
		{"another colour at the start", "\x1b[38;5;63m/clear\x1b[39m", 2, false},
		{"another grey", "\x1b[38;5;241mTry it\x1b[39m", 2, false},
		{"a grey background", "\x1b[48;5;240mTry it\x1b[49m", 2, false},
		{"grey, then the default", "\x1b[38;5;240mTry\x1b[39m it", 2, false},
		{"grey, then dim", "\x1b[38;5;240mTry\x1b[2m it\x1b[0m", 2, false},
	} {
		screen := "❯ earlier\n" + fmt.Sprintf(strings.ReplaceAll(claudeBox, "❯ ", "\x1b[39m❯\u00a0"), c.box)
		if got := claudePromptEmpty(screen, cell{c.x, 2}); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		// On another line, or not known, the cursor says nothing.
		for _, cursor := range []cell{{c.x, 0}, {c.x, 3}, noCell} {
			if claudePromptEmpty(screen, cursor) {
				t.Errorf("%s: empty with the cursor at %v", c.name, cursor)
			}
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
	if !claudePromptEmpty(paneScreen(term)) {
		t.Errorf("empty box not seen in %q", term.Snapshot())
	}
	for _, typed := range []string{"typed", "\x1b[38;2;177;185;249m/clear\x1b[39m", "\x1b[32m/compact\x1b[0m"} {
		term.Feed([]byte("\x1b[2J\x1b[H" + fmt.Sprintf(claudeBox, typed)))
		until(t, func() bool { return !strings.Contains(term.Text(), "Try it") })
		if claudePromptEmpty(paneScreen(term)) {
			t.Errorf("typed text taken as empty: %q", term.Snapshot())
		}
	}
	// The grey suggestion of a light background, by the cursor: on the
	// screen as it is, with lines scrolled out above it, with wrapped rows
	// above and on the screen, and on the alternate screen over scrollback.
	fresh := "\x1b[?1049l\x1b[2J\x1b[H"
	for i, above := range []string{
		fresh,
		fresh + strings.Repeat("❯ earlier\r\n", 30),
		fresh + strings.Repeat(strings.Repeat("w", 100)+"\r\n", 5) + strings.Repeat("v", 50) + "\r\n",
		fresh + strings.Repeat("❯ earlier\r\n", 30) + "\x1b[?1049h\x1b[2J\x1b[H",
	} {
		for _, grey := range []string{"\x1b[38;2;95;95;95m", "\x1b[38;5;240m", "\x1b[90m"} {
			for _, c := range []struct {
				move string
				want bool
			}{{"\x1b[3A\x1b[3G", true}, {"\x1b[3A\x1b[9G", false}, {"\x1b[2A\x1b[3G", false}} {
				mark := fmt.Sprintf("mark%d%x%x", i, grey, c.move)
				term.Feed([]byte(above + fmt.Sprintf(claudeBox, grey+"Try it\x1b[39m") + "\x1b]2;" + mark + "\a" + c.move))
				until(t, func() bool { return term.Title() == mark })
				if got := claudePromptEmpty(paneScreen(term)); got != c.want {
					t.Errorf("suggestion in %q, %d, cursor %q: %v, want %v: %q", grey, i, c.move, got, c.want, term.Snapshot())
				}
			}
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
