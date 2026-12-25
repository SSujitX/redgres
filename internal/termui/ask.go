package termui

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

const (
	maxSecret = 4 << 10
	// escapeTime is how long the rest of an arrow key may take. A lone Escape has none.
	escapeTime = 50 * time.Millisecond
)

// keyboard reads what is typed, letter by letter and without showing it. Ctrl+C is still
// a signal.
type keyboard struct {
	bytes chan byte
	quiet func() // gives the terminal its settings back
}

// openKeyboard returns nil when in is no terminal.
func openKeyboard(in *os.File) *keyboard {
	if in == nil || !term.IsTerminal(int(in.Fd())) {
		return nil
	}
	quiet, err := quietTerminal(int(in.Fd()))
	if err != nil {
		return nil
	}
	return newKeyboard(in, quiet)
}

func newKeyboard(in io.Reader, quiet func()) *keyboard {
	k := &keyboard{bytes: make(chan byte, 1<<10), quiet: quiet}
	go func() {
		defer close(k.bytes)
		var typed [64]byte
		for {
			n, err := in.Read(typed[:])
			for _, b := range typed[:n] {
				k.bytes <- b
			}
			if err != nil {
				return
			}
		}
	}()
	return k
}

func (k *keyboard) close() { k.quiet() }

// forget drops what was typed before a question. It is no answer to it.
func (k *keyboard) forget() {
	for {
		select {
		case _, open := <-k.bytes:
			if !open {
				return
			}
		default:
			return
		}
	}
}

// next returns the next byte. In between it calls idle, for a window that changes.
func (k *keyboard) next(ctx context.Context, idle func()) (byte, error) {
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case b, open := <-k.bytes:
			if !open {
				return 0, ErrGone
			}
			return b, nil
		case <-time.After(2 * frameTime):
			idle()
		}
	}
}

// escape reads what follows an Escape, such as "[A" of an arrow key.
func (k *keyboard) escape() string {
	var rest []byte
	for {
		select {
		case b, open := <-k.bytes:
			if !open {
				return string(rest)
			}
			// A letter or a tilde ends it. "[" and "O" only begin it.
			if rest = append(rest, b); len(rest) > 1 && (b >= '@' && b <= '~') || len(rest) > 16 {
				return string(rest)
			}
		case <-time.After(escapeTime):
			return string(rest)
		}
	}
}

// Secret asks for a password and does not show it. said makes the lines above the
// question, such as why it comes again, and can be nil.
func (s *Screen) Secret(ctx context.Context, name string, said func() []string) (string, error) {
	if s.keys == nil {
		return "", ErrGone
	}
	s.keys.forget()
	question := func() {
		if !s.Live() {
			s.print(margin + s.clean(name) + ": ")
			return
		}
		text := margin + s.Bold + s.cut(s.clean(name), s.cols-len(margin)-3) + s.Off
		for _, hint := range []string{" (what you type is not shown)", " (not shown)"} {
			if len(margin)+cells(name)+cells(hint)+3 < s.cols {
				text += s.Dim + hint + s.Off
				break
			}
		}
		s.print("\r" + text + ": " + clearBelow + unhide)
	}
	if s.Live() {
		s.Draw(said)
	} else if said != nil {
		s.print(strings.Join(append(said(), ""), "\n"))
	}
	question()
	defer func() {
		if s.Live() {
			s.print(hide + "\r" + clearBelow)
			s.Draw(nil)
		} else {
			s.print("\n")
		}
	}()
	var typed []byte
	defer func() { clear(typed) }()
	for {
		b, err := s.keys.next(ctx, func() {
			if s.Live() && s.changed() {
				s.Draw(said)
				question()
			}
		})
		if err != nil {
			return "", err
		}
		switch {
		case b == '\r' || b == '\n':
			return string(typed), nil
		case b == 0x7f || b == '\b':
			_, size := utf8.DecodeLastRune(typed)
			typed = typed[:len(typed)-size]
		case b == 0x15: // Ctrl+U
			typed = typed[:0]
		case b == 0x1b:
			s.keys.escape()
		case b < ' ':
		case len(typed) < maxSecret:
			typed = append(typed, b)
		}
	}
}

// Choice is one line of a question.
type Choice struct{ Text, Note string }

// ErrNoChoice says that nobody can choose here.
var ErrNoChoice = errors.New("nothing can be chosen here")

// Choose asks for one of several lines with the arrow keys, a number or Enter. The first
// one is chosen at the start. said is as for Secret.
func (s *Screen) Choose(ctx context.Context, name string, choices []Choice, said func() []string) (int, error) {
	if !s.Asks() {
		return 0, ErrNoChoice
	}
	s.keys.forget()
	at, wide := 0, 0
	for _, choice := range choices {
		wide = max(wide, cells(choice.Text))
	}
	lines := func() []string {
		var lines []string
		if said != nil {
			lines = said()
		}
		lines = append(lines, margin+s.Bold+s.cut(s.clean(name), s.room())+s.Off)
		for i, choice := range choices {
			line := margin + margin
			if i == at {
				line = margin + s.Accent + s.point + " " + s.Bold
			}
			text := s.cut(s.clean(choice.Text), s.cols-6)
			line += text + s.Off
			if note := s.cut(s.clean(choice.Note), s.cols-9-wide); note != "" {
				line += strings.Repeat(" ", wide-cells(text)+3) + s.Dim + note + s.Off
			}
			lines = append(lines, line)
		}
		return lines
	}
	draw := func() { s.Draw(lines) }
	defer s.Draw(nil)
	for {
		draw()
		b, err := s.keys.next(ctx, draw)
		if err != nil {
			return 0, err
		}
		switch {
		case b == '\r' || b == '\n':
			return at, nil
		case b > '0' && int(b-'0') <= len(choices):
			return int(b - '1'), nil
		case b == 'k':
			at = (at + len(choices) - 1) % len(choices)
		case b == 'j':
			at = (at + 1) % len(choices)
		case b == 0x1b:
			switch s.keys.escape() {
			case "[A", "OA":
				at = (at + len(choices) - 1) % len(choices)
			case "[B", "OB":
				at = (at + 1) % len(choices)
			}
		}
	}
}
