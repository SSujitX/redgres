// Package termtest is a terminal for tests. It understands what termui writes, and
// nothing else, and shows the text that somebody would see.
package termtest

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// Terminal keeps what is on the screen. Lines that left it at the top are in Gone.
type Terminal struct {
	mu         sync.Mutex
	cols, rows int
	row, col   int
	screen     [][]rune
	gone       []string
	rest       []byte
	raw        strings.Builder
	broken     []string
	hidden     bool
}

func New(cols, rows int) *Terminal {
	t := &Terminal{cols: cols, rows: rows}
	t.screen = make([][]rune, rows)
	return t
}

func (t *Terminal) Size() (cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cols, t.rows
}

// Resize makes the window wider or narrower. What is on it is broken anew, as most
// terminals do.
func (t *Terminal) Resize(cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	old, broken := t.screen[:t.row+1], t.broken
	t.cols, t.rows, t.row, t.col, t.screen = cols, rows, 0, 0, make([][]rune, rows)
	for i, line := range old {
		if i > 0 {
			t.put('\n')
		}
		for _, r := range visible(line) {
			t.put(r)
		}
	}
	t.broken = broken
}

// Text is what somebody sees, without the empty end.
func (t *Terminal) Text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var lines []string
	for _, line := range t.screen {
		lines = append(lines, strings.TrimRight(visible(line), " "))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

// All is Text with the lines before it that left the window.
func (t *Terminal) All() string {
	text := t.Text()
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.Join(append(t.gone[:len(t.gone):len(t.gone)], text), "\n")
}

// Raw is every byte that came.
func (t *Terminal) Raw() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.raw.String()
}

// Broken are the lines that did not fit into the window.
func (t *Terminal) Broken() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.broken
}

// Cursor reports whether the cursor can be seen.
func (t *Terminal) Cursor() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.hidden
}

func (t *Terminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.raw.Write(p)
	t.rest = append(t.rest, p...)
	for len(t.rest) > 0 {
		if t.rest[0] == 0x1b {
			end := 2
			for end < len(t.rest) && (t.rest[end] < '@' || t.rest[end] > '~') {
				end++
			}
			if end >= len(t.rest) {
				break
			}
			t.command(string(t.rest[1:end]), t.rest[end])
			t.rest = t.rest[end+1:]
			continue
		}
		if !utf8.FullRune(t.rest) {
			break
		}
		r, size := utf8.DecodeRune(t.rest)
		t.rest = t.rest[size:]
		t.put(r)
	}
	return len(p), nil
}

func (t *Terminal) command(args string, name byte) {
	number, _ := strconv.Atoi(strings.TrimPrefix(args, "["))
	switch {
	case name == 'm':
	case args == "[?25" && (name == 'l' || name == 'h'):
		t.hidden = name == 'l'
	case name == 'A':
		t.row = max(0, t.row-max(number, 1))
	case name == 'K' && args == "[":
		t.screen[t.row] = t.screen[t.row][:min(t.col, len(t.screen[t.row]))]
	case name == 'H' && args == "[":
		t.row, t.col = 0, 0
	case name == 'J' && args == "[":
		t.screen[t.row] = t.screen[t.row][:min(t.col, len(t.screen[t.row]))]
		clear(t.screen[t.row+1:])
	case name == 'J' && args == "[2":
		clear(t.screen)
	default:
		panic(fmt.Sprintf("termtest: %q%c is not known", args, name))
	}
}

func (t *Terminal) put(r rune) {
	switch r {
	case '\n':
		t.row++
		t.col = 0
		if t.row == t.rows {
			t.gone = append(t.gone, strings.TrimRight(visible(t.screen[0]), " "))
			t.screen = append(t.screen[1:], nil)
			t.row--
		}
		return
	case '\r':
		t.col = 0
		return
	}
	if r < ' ' || r == 0x7f {
		panic(fmt.Sprintf("termtest: %U reached the terminal", r))
	}
	wide := 1
	if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
		return
	}
	if kind := width.LookupRune(r).Kind(); kind == width.EastAsianWide || kind == width.EastAsianFullwidth {
		wide = 2
	}
	if t.col+wide > t.cols {
		t.broken = append(t.broken, visible(t.screen[t.row]))
		t.put('\n')
	}
	line := t.screen[t.row]
	for len(line) < t.col+wide {
		line = append(line, ' ')
	}
	line[t.col] = r
	if wide == 2 {
		line[t.col+1] = 0
	}
	t.screen[t.row] = line
	t.col += wide
}

// visible leaves out the second half of a wide letter.
func visible(line []rune) string { return strings.ReplaceAll(string(line), "\x00", "") }
