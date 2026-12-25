package termui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// ErrGone says that nobody can answer: there is no terminal, or it was closed.
var ErrGone = errors.New("there is no terminal to ask in")

const (
	frameTime = 100 * time.Millisecond

	clearLine  = "\033[K"
	clearBelow = "\033[J"
	clearAll   = "\033[H\033[2J"
	hide       = "\033[?25l"
	unhide     = "\033[?25h"
)

// Mark stands before a line and says what it is about.
type Mark int

const (
	Good Mark = iota
	Bad
	Warn
	Plain // no sign, only the place of one
)

// Screen shows lines that stay and, below them, some that are drawn again whenever they
// change. A window that gets another width breaks lines that are there already, so then
// everything is drawn once more.
type Screen struct {
	Look
	out  io.Writer
	ask  *os.File                // for questions, when out is no terminal
	size func() (cols, rows int) // nil without a terminal
	keys *keyboard               // nil when nobody can type

	cols, rows int
	stale      bool // the window has changed since everything was drawn
	kept       []func() string
	drawn      []string
}

// Open finds out what can be shown and whether somebody can answer. The caller closes
// it, whatever happens.
func Open(in, out *os.File, env func(string) string) *Screen {
	size := sizeOf(out)
	s := open(out, size, openKeyboard(in), env)
	if s.keys != nil && size == nil {
		// In a file nobody would see the question that waits for an answer.
		s.ask, _ = os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	}
	return s
}

// New is Open for something that is no file of the system, as in a test. size is nil when
// out is no terminal, and typed when nobody can type.
func New(typed io.Reader, out io.Writer, size func() (cols, rows int), env func(string) string) *Screen {
	var keys *keyboard
	if typed != nil {
		keys = newKeyboard(typed, func() {})
	}
	return open(out, size, keys, env)
}

func open(out io.Writer, size func() (cols, rows int), keys *keyboard, env func(string) string) *Screen {
	s := &Screen{out: out, size: size, keys: keys, cols: 80, rows: 24}
	// Such a terminal has no cursor that can be moved.
	if env("TERM") == "dumb" {
		s.size = nil
	}
	s.Look = newLook(s.Live(), env)
	if s.Live() {
		s.measure()
		s.print(hide)
	}
	return s
}

// Close gives the terminal back.
func (s *Screen) Close() {
	if s.keys != nil {
		s.keys.close()
	}
	if s.Live() {
		s.print(unhide)
	}
	if s.ask != nil {
		_ = s.ask.Close()
	}
}

// Live reports whether something can be drawn again here. Otherwise all lines are plain.
func (s *Screen) Live() bool { return s.size != nil }

// Asks reports whether somebody can choose here.
func (s *Screen) Asks() bool { return s.Live() && s.keys != nil }

// Types reports whether somebody can type here.
func (s *Screen) Types() bool { return s.keys != nil }

// Shows reports whether each letter of a text can be seen here as it is.
func (s *Screen) Shows(text string) bool { return s.clean(text) == text }

func (s *Screen) print(text string) { _, _ = io.WriteString(s.out, text) }

// line prints a part of a question where nothing can be drawn again.
func (s *Screen) line(text string) {
	if s.ask != nil {
		_, _ = s.ask.WriteString(text)
		return
	}
	s.print(text)
}

func (s *Screen) measure() {
	cols, rows := s.size()
	if cols < 1 || rows < 1 {
		cols, rows = 80, 24
	}
	s.cols, s.rows = max(cols, narrowest), rows
}

// changed reports whether what is on the screen has to be drawn once more.
func (s *Screen) changed() bool {
	cols, rows := s.cols, s.rows
	s.measure()
	s.stale = s.stale || s.cols != cols || s.rows < rows && s.rows <= len(s.drawn)
	return s.stale
}

// room is how much of a line a text can use.
func (s *Screen) room() int { return min(s.cols-2*len(margin), lineWidth) }

/* ------------------------------------------------------------ Lines that stay */

func (s *Screen) keep(block func() string) {
	s.Draw(nil)
	s.kept = append(s.kept, block)
	s.print(block())
}

func (s *Screen) Blank() { s.keep(func() string { return "\n" }) }

// Title is the first line of a screen, with a note at its right end.
func (s *Screen) Title(text, note string) {
	text, note = s.clean(text), s.clean(note)
	s.keep(func() string {
		note := s.cut(note, s.room()-cells(text)-2)
		return "\n" + margin + s.Bold + pad(text, s.room()-cells(note)) + s.Off + s.Dim + note + s.Off + "\n\n"
	})
}

// Text is a paragraph.
func (s *Screen) Text(text string) {
	text = s.clean(text)
	s.keep(func() string { return margin + strings.Join(wrap(text, s.room()), "\n"+margin) + "\n" })
}

// Fact is a value with its name before it. It is never cut, because it can be what
// somebody decides by.
func (s *Screen) Fact(name, value string) {
	name, value = s.clean(name), s.clean(value)
	s.keep(func() string {
		lines := wrap(value, s.cols-labels-len(margin)-1)
		return margin + s.Dim + pad(s.cut(name, labels-1), labels) + s.Off +
			strings.Join(lines, "\n"+margin+strings.Repeat(" ", labels)) + "\n"
	})
}

// Note is a paragraph with a mark. With a time it is the end of something, and bold.
func (s *Screen) Note(mark Mark, text, time string) {
	text = s.clean(text)
	s.keep(func() string {
		room := s.room() - 2
		if time != "" {
			room -= cells(time) + 2
		}
		var out strings.Builder
		for i, line := range wrap(text, room) {
			lead, end := "  ", ""
			if i == 0 {
				lead = s.mark(mark) + " "
				if time != "" {
					end = strings.Repeat(" ", room-cells(line)+2) + s.Dim + time + s.Off
				}
			}
			if time != "" {
				line = s.Bold + line + s.Off
			}
			out.WriteString(margin + lead + line + end + "\n")
		}
		return out.String()
	})
}

func (s *Screen) mark(mark Mark) string {
	switch mark {
	case Good:
		return s.Good + s.ok + s.Off
	case Bad:
		return s.Bad + s.no + s.Off
	case Plain:
		return " "
	}
	return s.Warn + s.more + s.Off
}

// Copy is a command or an address. It is never broken by hand, so that it can be copied:
// where it does not fit beside its name it gets a line of its own. The caller has seen to
// it that nothing foreign is in it that is not quoted.
func (s *Screen) Copy(name, text string) {
	name = s.clean(name)
	s.keep(func() string {
		switch {
		case name == "":
			return margin + s.Bold + text + s.Off + "\n"
		case len(margin)+labels+cells(text) >= s.cols:
			return margin + s.Dim + name + s.Off + "\n" + margin + text + "\n"
		}
		return margin + s.Dim + pad(name, labels) + s.Off + text + "\n"
	})
}

/* -------------------------------------------------- Lines that are drawn again */

// Draw puts lines in the place of those that it drew before, and nil takes them away.
// Without a terminal it does nothing. It writes from the first line that changed, all at
// once, so nothing flickers.
func (s *Screen) Draw(make func() []string) {
	if !s.Live() {
		return
	}
	var out strings.Builder
	if s.changed() {
		out.WriteString(clearAll)
		for _, block := range s.kept {
			out.WriteString(block())
		}
		s.drawn, s.stale = nil, false
	}
	var lines []string
	if make != nil {
		lines = make()
	}
	// What has left the window at its top cannot be drawn again.
	if most := max(1, s.rows-1); len(lines) > most {
		lines = lines[len(lines)-most:]
	}
	same := 0
	for same < min(len(lines), len(s.drawn)) && lines[same] == s.drawn[same] {
		same++
	}
	if up := len(s.drawn) - same; up > 0 {
		fmt.Fprintf(&out, "\033[%dA", up)
		if len(lines) < len(s.drawn) {
			out.WriteString("\r" + clearBelow)
		}
	}
	for _, line := range lines[same:] {
		out.WriteString("\r" + line + clearLine + "\n")
	}
	s.drawn = lines
	if out.Len() > 0 {
		s.print(out.String())
	}
}

// State is how far a step is.
type State int

const (
	Waits State = iota
	Works
	Done
)

// Step is one line of something that takes a while.
type Step struct {
	State State
	Name  string
	Note  string
}

// Steps makes the lines for Draw. frame turns the sign of the one that works. In a window
// that is too low for all, only that one is there.
func (s *Screen) Steps(steps []Step, frame int, below ...string) []string {
	if s.rows < len(steps)+len(below)+2 {
		for _, step := range steps {
			if step.State == Works {
				steps = []Step{step}
				break
			}
		}
		steps, below = steps[:min(len(steps), 1)], nil
	}
	var lines []string
	for _, step := range steps {
		name := s.cut(s.clean(step.Name), s.room()-2)
		note := ""
		if left := s.room() - labels; left > 3 && step.Note != "" && cells(name)+2 < labels {
			note = strings.Repeat(" ", labels-2-cells(name)) + s.cut(s.clean(step.Note), left)
		}
		line := margin
		switch step.State {
		case Waits:
			line += margin + s.Dim + name + note + s.Off
		case Works:
			line += s.Accent + s.spin[frame%len(s.spin)] + s.Off + " " + s.Bold + name + s.Off + s.Dim + note + s.Off
		case Done:
			line += s.mark(Good) + " " + name + note
		}
		lines = append(lines, line)
	}
	return append(lines, below...)
}

// Hint makes a line for Draw of a dim text and a note at its right end. In a
// narrow window the text loses its last sentences first.
func (s *Screen) Hint(text, note string) string {
	text, space := s.clean(text), s.room()-cells(note)-2
	for cells(text) > space {
		end := strings.LastIndex(text, ". ")
		if end < 0 {
			break
		}
		text = text[:end+1]
	}
	text = s.cut(text, space)
	return margin + s.Dim + pad(text, s.room()-cells(note)) + note + s.Off
}

// Lines makes lines for Draw of a paragraph.
func (s *Screen) Lines(text string) (lines []string) {
	for _, line := range wrap(s.clean(text), s.room()) {
		lines = append(lines, margin+line)
	}
	return lines
}

// Said makes lines for Draw of a paragraph with a mark.
func (s *Screen) Said(mark Mark, text string) (lines []string) {
	for i, line := range wrap(s.clean(text), s.room()-2) {
		if i == 0 {
			lines = append(lines, margin+s.mark(mark)+" "+line)
		} else {
			lines = append(lines, margin+"  "+line)
		}
	}
	return lines
}

// While draws until work has ended. work runs beside it and never draws.
func (s *Screen) While(lines func(frame int) []string, work func() error) error {
	ended := make(chan error, 1)
	go func() { ended <- work() }()
	tick := time.NewTicker(frameTime)
	defer tick.Stop()
	for frame := 0; ; frame++ {
		s.Draw(func() []string { return lines(frame) })
		select {
		case err := <-ended:
			s.Draw(nil)
			return err
		case <-tick.C:
		}
	}
}
