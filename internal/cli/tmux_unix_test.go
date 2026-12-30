//go:build !windows

package cli

import (
	"slices"
	"strings"
	"testing"
)

// --bar, after -L, colours the view's bar, last; one that is no colour is
// left out.
func TestTmuxAttachArgv(t *testing.T) {
	a, err := parseTmuxAttach([]string{"-L", "work", "--bar", "#3a8f47", "Dc", "2", "%5"})
	if err != nil {
		t.Fatal(err)
	}
	argv := tmuxAttachArgv(a, "Dc-lys")
	line := strings.Join(argv, " ")
	if argv[1] != "-L" || argv[2] != "work" || !strings.Contains(line, "attach-session -t =Dc-lys ; select-window -t =Dc-lys:2") {
		t.Errorf("argv %q", argv)
	}
	if !strings.HasSuffix(line, ": status-style bg=#3a8f47,fg=#ffffff") || !strings.Contains(line, "select-pane -t %5 ;") {
		t.Errorf("the bar is not set last: %q", line)
	}
	a, err = parseTmuxAttach([]string{"--bar", "red", "Dc", "2"})
	if err != nil || slices.Contains(tmuxAttachArgv(a, "Dc-lys"), "status-style") {
		t.Errorf("a bar that is no colour: %+v, %v", a, err)
	}
	if _, err := parseTmuxAttach([]string{"--bar", "#3a8f47", "Dc"}); err == nil {
		t.Error("no window index, no error")
	}
	a, err = parseTmuxAttach([]string{"-L", "work", "--bar", "#3a8f47", "--placed", "Dc", "2", "%5"})
	if err != nil || !a.placed || a.session != "Dc" || a.index != "2" || a.pane != "%5" {
		t.Errorf("--placed: %+v, %v", a, err)
	}
}
