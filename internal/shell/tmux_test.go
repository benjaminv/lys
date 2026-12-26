package shell

import "testing"

func TestTmuxBar(t *testing.T) {
	for c, want := range map[string]string{
		"#3a8f47":          "bg=#3a8f47,fg=#ffffff",
		"":                 "",
		"3a8f47":           "",
		"#3a8f4":           "",
		"#zzzzzz":          "",
		"#3a8f47,fg=black": "",
	} {
		if got := TmuxBar(c); got != want {
			t.Errorf("TmuxBar(%q) = %q, want %q", c, got, want)
		}
	}
}

func TestTmuxLinked(t *testing.T) {
	for _, c := range []struct {
		taken []string
		want  string
	}{
		{nil, "board-lys"},
		{[]string{"board", "board-lys-ab12"}, "board-lys"},
		{[]string{"board", "board-lys"}, "board-lys-2"},
		{[]string{"board-lys", "board-lys-2"}, "board-lys-3"},
	} {
		if got := TmuxLinked("board", c.taken); got != c.want {
			t.Errorf("TmuxLinked(board, %q) = %q, want %q", c.taken, got, c.want)
		}
	}
}
