// Package termui draws in a terminal as the installer does (deploy/lib/ui.sh): the same
// signs, colours and columns, one calm screen and no log. Without a terminal the same
// words are plain lines.
package termui

import (
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

const (
	// labels is how wide the first column is, and lineWidth the most that a line of
	// text takes behind the margin, as in ui.sh.
	labels    = 18
	lineWidth = 58
	margin    = "  "
	narrowest = 40

	// maxText bounds a text that somebody else wrote. A sentence with the names of 20
	// databases fits.
	maxText = 2000
)

// Look is what differs between terminals.
type Look struct {
	Bold, Dim, Off            string
	Accent, Good, Bad, Warn   string
	point, ok, no, more, dots string
	spin                      []string
	letters                   bool // the terminal shows more than ASCII
}

// newLook reads the environment of the caller. Colours go with NO_COLOR, bold and dim
// stay, as in ui.sh.
func newLook(live bool, env func(string) string) Look {
	look := Look{point: ">", ok: "+", no: "x", more: "!", dots: "...", spin: []string{"-", `\`, "|", "/"}, letters: !live}
	if !live {
		return look
	}
	look.Bold, look.Dim, look.Off = "\033[1m", "\033[2m", "\033[0m"
	if env("NO_COLOR") == "" {
		look.Accent, look.Good, look.Bad, look.Warn = "\033[36m", "\033[32m", "\033[31m", "\033[33m"
	}
	locale := env("LC_ALL")
	for _, name := range []string{"LC_CTYPE", "LANG"} {
		if locale == "" {
			locale = env(name)
		}
	}
	locale = strings.ToLower(locale)
	if (strings.HasSuffix(locale, "utf-8") || strings.HasSuffix(locale, "utf8")) && env("TERM") != "linux" {
		look.letters = true
		look.point, look.ok, look.no, look.dots = "›", "✓", "✗", "…"
		look.spin = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	}
	return look
}

// clean makes a text fit for the terminal of root. It can come from a file that
// somebody else made: nothing in it moves the cursor or turns the direction of a line.
func (l Look) clean(text string) string {
	runes := []rune(strings.Map(func(r rune) rune {
		switch {
		case !unicode.IsPrint(r):
			return ' '
		case r > '~' && !l.letters:
			return '?'
		}
		return r
	}, strings.ToValidUTF8(text, "?")))
	return string(runes[:min(len(runes), maxText)])
}

// cells is how many columns a text takes. A letter of China or Japan takes two, an
// accent that stands on another letter none.
func cells(text string) (n int) {
	for _, r := range text {
		n += runeCells(r)
	}
	return n
}

func runeCells(r rune) int {
	if r < 0x300 {
		return 1
	}
	if unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

// split cuts a text where its first room columns end.
func split(text string, room int) (head, tail string) {
	n := 0
	for i, r := range text {
		if n += runeCells(r); n > room {
			return text[:i], text[i:]
		}
	}
	return text, ""
}

// cut shortens a text that is too long for its place and says so.
func (l Look) cut(text string, room int) string {
	if cells(text) <= room {
		return text
	}
	if room <= cells(l.dots) {
		head, _ := split(text, max(0, room))
		return head
	}
	head, _ := split(text, room-cells(l.dots))
	return head + l.dots
}

// wrap breaks a text between words, and a word that is longer than a line where the
// line ends.
func wrap(text string, room int) (lines []string) {
	room = max(room, 2)
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && cells(line)+1+cells(word) > room {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " " + word
			continue
		}
		for cells(word) > room {
			var head string
			head, word = split(word, room)
			lines = append(lines, head)
		}
		line = word
	}
	return append(lines, line)
}

func pad(text string, room int) string {
	return text + strings.Repeat(" ", max(0, room-cells(text)))
}
