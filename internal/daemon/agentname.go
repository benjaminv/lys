package daemon

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/plugins/terminal"

	"kero/internal/proto"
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

// renameFits reports whether "❯ typed" fits on one line of a terminal
// cols wide: a wrapped line reads as no box, which leaves the text there
// without its Enter. A character outside ASCII counts as two columns.
func renameFits(typed string, cols int) bool {
	w := 2
	for _, r := range typed {
		w++
		if r >= 0x80 {
			w++
		}
	}
	return w < cols
}

// cell is a place on a screen: its column and line, from 0. The line is
// one of the screen's text, scrollback included.
type cell struct{ x, y int }

// boxStart is the column of the first character in Claude's input box,
// after "❯ ".
const boxStart = 2

// noCell is the cursor of a screen that does not say where it is.
var noCell = cell{-1, -1}

// suggestionColours are what Claude draws its suggestion in on a light
// background, where dim text is hard to read: grey in true colour, grey in
// 256 colours (always so in tmux), and the ANSI theme's bright black, as
// Claude writes it and as a terminal's snapshot does.
var suggestionColours = []string{"38;2;95;95;95", "38;5;240", "90", "38;5;8"}

// claudePrompt returns what Claude's input box holds, from the screen as
// escape sequences with colours (a terminal's snapshot, tmux's
// capture-pane -e): its last ❯ line without the suggestion Claude draws in
// an empty box. That is dim, or on a light background all in one of
// suggestionColours; as Claude may colour typed text too, those count only
// with the cursor at the box's start. Typed text the cursor went back over
// has its first character in the default colour. ok is false when no box
// shows, closed by a rule under that one line.
func claudePrompt(vt string, cursor cell) (text string, ok bool) {
	lines := plainLines(vt)
	for i := len(lines) - 1; i >= 0; i-- {
		rest, found := strings.CutPrefix(lines[i].text, "❯")
		if !found {
			continue
		}
		for _, l := range lines[i+1:] {
			if l := strings.TrimSpace(l.text); l != "" {
				if !strings.HasPrefix(l, "─") {
					return "", false
				}
				if lines[i].suggestion && cursor == (cell{boxStart, i}) {
					return "", true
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
func claudePromptEmpty(vt string, cursor cell) bool {
	text, ok := claudePrompt(vt, cursor)
	return ok && text == ""
}

var cursorTo = regexp.MustCompile(`\x1b\[(\d+);(\d+)H`)

// snapshotCursor returns the cursor of a terminal's snapshot, which places
// it last, on the screen of rows lines that ends the snapshot's text.
func snapshotCursor(vt string, rows int) cell {
	all := cursorTo.FindAllStringSubmatch(vt, -1)
	if len(all) == 0 {
		return noCell
	}
	at := all[len(all)-1]
	y, _ := strconv.Atoi(at[1])
	x, _ := strconv.Atoi(at[2])
	return cell{x - 1, max(strings.Count(vt, "\n")+1-rows, 0) + y - 1}
}

// plainLine is a line of a screen without escape sequences or the text
// drawn dim. suggestion is whether what follows its first character is all
// in one of suggestionColours.
type plainLine struct {
	text       string
	suggestion bool
}

// plainLines returns the screen's lines without escape sequences or the
// text drawn dim (SGR 2, till 0 or 22).
func plainLines(vt string) []plainLine {
	var lines []plainLine
	var b strings.Builder
	var st textStyle
	// Of the line's characters after its first: in, and not in, one of
	// suggestionColours.
	grey, other := false, false
	end := func() {
		lines = append(lines, plainLine{b.String(), grey && !other})
		b.Reset()
		grey, other = false, false
	}
	for i := 0; i < len(vt); {
		c := vt[i]
		switch {
		case c == '\x1b' && i+1 < len(vt) && vt[i+1] == '[':
			j := i + 2
			for j < len(vt) && (vt[j] < 0x40 || vt[j] > 0x7e) {
				j++
			}
			// A private marker (<=>?) makes it no SGR: ESC[>4;2m is modifyOtherKeys.
			if p := vt[i+2 : j]; j < len(vt) && vt[j] == 'm' && (p == "" || p[0] < '<' || p[0] > '?') {
				st = st.sgr(p)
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
			end()
			i++
		case c < 0x20:
			i++
		default:
			j := i + 1
			for j < len(vt) && vt[j] >= 0x80 && vt[j] < 0xc0 {
				j++
			}
			if ch := vt[i:j]; b.Len() > 0 && ch != " " && ch != "\u00a0" {
				if !st.dim && slices.Contains(suggestionColours, st.colour) {
					grey = true
				} else {
					other = true
				}
			}
			if !st.dim {
				b.WriteString(vt[i:j])
			}
			i = j
		}
	}
	end()
	return lines
}

// textStyle is what plainLines keeps of the style text is drawn in: its
// colour as the SGR params that set it, "" for the default.
type textStyle struct {
	dim    bool
	colour string
}

// sgr returns the style after the SGR params: 2 sets dim, 0 and 22 clear
// it; 30 to 38 and 90 to 97 set the colour, 0 and 39 clear it. A colour's
// own numbers (38;5;n, 38;2;r;g;b, as 48 and 58) are no attributes; in the
// colon form they are one param.
func (s textStyle) sgr(params string) textStyle {
	if params == "" {
		return textStyle{}
	}
	ps := strings.Split(params, ";")
	for i := 0; i < len(ps); i++ {
		switch p := ps[i]; p {
		case "0":
			s = textStyle{}
		case "22":
			s.dim = false
		case "2":
			s.dim = true
		case "39":
			s.colour = ""
		case "38", "48", "58":
			from := i
			if i+1 < len(ps) {
				switch ps[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				}
			}
			if p == "38" {
				s.colour = strings.Join(ps[from:min(i+1, len(ps))], ";")
			}
		default:
			if n, _, _ := strings.Cut(p, ":"); n == "38" || len(p) == 2 && (p[0] == '3' || p[0] == '9') {
				s.colour = p
			}
		}
	}
	return s
}

// paneScreen returns what claudePrompt reads of a pane's terminal.
func paneScreen(t *terminal.Terminal) (vt string, cursor cell) {
	vt = string(t.Snapshot())
	_, rows := t.Size()
	return vt, snapshotCursor(vt, rows)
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
			pn.info.Tmux == "" && pn.tmux.at.IsZero() && renameFits(typed, pn.info.Cols) && claudePromptEmpty(paneScreen(pn.term))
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
			text, ok := claudePrompt(paneScreen(pn.term))
			same := pn.proc == proc && ok && text == typed && pn.info.Status == proto.Idle
			pn.mu.Unlock()
			if same {
				proc.Write([]byte("\r"))
			}
		}()
	}
}
