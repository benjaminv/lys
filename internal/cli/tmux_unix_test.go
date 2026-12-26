//go:build !windows

package cli

import (
	"slices"
	"strings"
	"testing"
)

// --bar, after -L, colours the linked session's bar, last; one that is no
// colour is left out.
func TestTmuxAttachArgv(t *testing.T) {
	argv, err := tmuxAttachArgv([]string{"-L", "work", "--bar", "#3a8f47", "Dc", "2", "%5"}, []string{"Dc"})
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Join(argv, " ")
	if argv[1] != "-L" || argv[2] != "work" || !strings.Contains(line, "-s Dc-lys ; select-window -t =Dc-lys:2") {
		t.Errorf("argv %q", argv)
	}
	if !strings.HasSuffix(line, ": status-style bg=#3a8f47,fg=#ffffff") || !strings.Contains(line, "select-pane -t %5 ;") {
		t.Errorf("the bar is not set last: %q", line)
	}
	argv, err = tmuxAttachArgv([]string{"--bar", "red", "Dc", "2"}, nil)
	if err != nil || slices.Contains(argv, "status-style") {
		t.Errorf("a bar that is no colour: %q, %v", argv, err)
	}
	if _, err := tmuxAttachArgv([]string{"--bar", "#3a8f47", "Dc"}, nil); err == nil {
		t.Error("no window index, no error")
	}
}

// A second view of a session takes the next number.
func TestTmuxAttachSecondView(t *testing.T) {
	argv, _ := tmuxAttachArgv([]string{"Dc", "1"}, []string{"Dc", "Dc-lys", "Dc-lys-2"})
	if line := strings.Join(argv, " "); !strings.Contains(line, "-s Dc-lys-3 ;") {
		t.Errorf("argv %q", line)
	}
}
