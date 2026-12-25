package termui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/termui/termtest"
)

func environment(values ...string) func(string) string {
	return func(name string) string {
		for _, value := range values {
			if text, found := strings.CutPrefix(value, name+"="); found {
				return text
			}
		}
		return ""
	}
}

var modern = environment("TERM=xterm-256color", "LANG=en_US.UTF-8")

func screenOf(t *testing.T, terminal *termtest.Terminal, env func(string) string) (*Screen, io.Writer) {
	t.Helper()
	typed, keys := io.Pipe()
	t.Cleanup(func() { _ = keys.Close() })
	return New(typed, terminal, terminal.Size, env), keys
}

func same(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("the screen shows\n%s\ninstead of\n%s", got, want)
	}
}

func fits(t *testing.T, terminal *termtest.Terminal) {
	t.Helper()
	if broken := terminal.Broken(); len(broken) > 0 {
		t.Errorf("too wide for the window: %q", broken)
	}
}

func show(s *Screen) {
	s.Title("Redgres restore", "Ubuntu 24.04")
	s.Fact("File", "redgres-db1-2026-12-25.age, 1.2 GB")
	s.Blank()
	s.Note(Good, "The password is right, and the file is complete.", "")
	s.Note(Warn, "geo cannot come back yet: it needs the extension postgis. The others are restored.", "")
	s.Note(Good, "Everything is back", "6m 40s")
	s.Copy("Add geo", "sudo /opt/redgres/current/redgres restore --only geo")
}

func TestAScreenOfEveryWidth(t *testing.T) {
	want := map[int]string{
		120: `
  Redgres restore                               Ubuntu 24.04

  File              redgres-db1-2026-12-25.age, 1.2 GB

  ✓ The password is right, and the file is complete.
  ! geo cannot come back yet: it needs the extension
    postgis. The others are restored.
  ✓ Everything is back                                6m 40s
  Add geo           sudo /opt/redgres/current/redgres restore --only geo
`,
		60: `
  Redgres restore                             Ubuntu 24.04

  File              redgres-db1-2026-12-25.age, 1.2 GB

  ✓ The password is right, and the file is complete.
  ! geo cannot come back yet: it needs the extension
    postgis. The others are restored.
  ✓ Everything is back                              6m 40s
  Add geo
  sudo /opt/redgres/current/redgres restore --only geo
`,
		40: `
  Redgres restore         Ubuntu 24.04

  File              redgres-db1-2026-12
                    -25.age, 1.2 GB

  ✓ The password is right, and the
    file is complete.
  ! geo cannot come back yet: it needs
    the extension postgis. The others
    are restored.
  ✓ Everything is back          6m 40s
  Add geo
  sudo /opt/redgres/current/redgres rest
ore --only geo
`,
	}
	want[80] = want[120]
	for cols, text := range want {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			terminal := termtest.New(cols, 24)
			s, _ := screenOf(t, terminal, modern)
			show(s)
			same(t, terminal.Text(), text)
			if cols >= 60 {
				fits(t, terminal)
			}
		})
	}
}

func TestAWindowThatIsMadeSmallerIsDrawnAgain(t *testing.T) {
	for _, cols := range []int{120, 60, 40} {
		terminal := termtest.New(80, 30)
		s, _ := screenOf(t, terminal, modern)
		show(s)
		steps := []Step{{Done, "Users", "14"}, {Works, "Databases", "5 of 12, storefront"}, {State: Waits, Name: "Redis"}}
		s.Draw(func() []string {
			return s.Steps(steps, 0, "", s.Hint("You can close this window. The restore goes on.", "3m 12s"))
		})
		terminal.Resize(cols, 30)
		s.Draw(func() []string {
			return s.Steps(steps, 1, "", s.Hint("You can close this window. The restore goes on.", "3m 13s"))
		})

		fresh := termtest.New(cols, 30)
		again, _ := screenOf(t, fresh, modern)
		show(again)
		again.Draw(func() []string {
			return again.Steps(steps, 1, "", again.Hint("You can close this window. The restore goes on.", "3m 13s"))
		})
		same(t, terminal.Text(), fresh.Text())
	}
}

func TestStepsAreDrawnInTheirPlace(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, _ := screenOf(t, terminal, modern)
	s.Title("Redgres restore", "")
	steps := []Step{{Works, "Users", ""}, {State: Waits, Name: "Databases"}, {State: Waits, Name: "Redis"}}
	s.Draw(func() []string { return s.Steps(steps, 0) })
	steps[0], steps[1] = Step{Done, "Users", "14"}, Step{Works, "Databases", "1 of 12, " + strings.Repeat("a", 80)}
	s.Draw(func() []string { return s.Steps(steps, 1) })
	same(t, terminal.Text(), `
  Redgres restore

  ✓ Users           14
  ⠙ Databases       1 of 12, aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa…
    Redis
`)
	s.Note(Good, "Everything is back", "1s")
	same(t, terminal.Text(), `
  Redgres restore

  ✓ Everything is back                                    1s
`)
	fits(t, terminal)
}

func TestALowWindowShowsTheStepThatWorks(t *testing.T) {
	terminal := termtest.New(80, 5)
	s, _ := screenOf(t, terminal, modern)
	steps := []Step{{Done, "Users", "14"}, {Works, "Databases", "5 of 12"}, {State: Waits, Name: "Redis"}}
	for frame := range 3 {
		s.Draw(func() []string { return s.Steps(steps, frame, "", s.Hint("You can close this window.", "1s")) })
	}
	same(t, terminal.Text(), "  ⠹ Databases       5 of 12\n")
	if terminal.All() != terminal.Text() {
		t.Error("lines left the window:", terminal.All())
	}
}

func TestAHintLosesItsLastSentencesFirst(t *testing.T) {
	for cols, want := range map[int]string{
		62: "  You can close this window. The restore goes on.         2s\n",
		44: "  You can close this window.            2s\n",
	} {
		terminal := termtest.New(cols, 10)
		s, _ := screenOf(t, terminal, modern)
		s.Draw(func() []string { return []string{s.Hint("You can close this window. The restore goes on.", "2s")} })
		same(t, terminal.Text(), want)
	}
}

func TestWideLettersKeepTheColumns(t *testing.T) {
	terminal := termtest.New(60, 24)
	s, _ := screenOf(t, terminal, modern)
	s.Fact("File", strings.Repeat("数据库", 9))
	s.Draw(func() []string {
		return s.Steps([]Step{{Works, "Databases", "1 of 2, " + strings.Repeat("数", 30)}}, 0)
	})
	same(t, terminal.Text(), `  File              数据库数据库数据库数据库数据库数据库数
                    据库数据库数据库
  ⠋ Databases       1 of 2, 数数数数数数数数数数数数数数…
`)
	fits(t, terminal)
}

func TestWhatAFileSaysCannotMoveTheCursor(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, _ := screenOf(t, terminal, modern)
	s.Fact("From", "db1\x1b[2J\r\n\u202egro\u2028.evil\x9b1A"+strings.Repeat("a", 5000))
	if raw := terminal.Raw(); strings.ContainsAny(raw, "\u202e\u2028\u009b\r") || strings.Contains(raw, "\x1b[2J") || strings.Count(raw, "a") > maxText {
		t.Errorf("the terminal got %q", raw)
	}
}

func TestWithoutUTF8AndWithoutColours(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, _ := screenOf(t, terminal, environment("TERM=xterm", "LANG=C", "NO_COLOR=1"))
	s.Note(Good, "The file is complete.", "")
	s.Fact("From", "dé1")
	s.Draw(func() []string { return s.Steps([]Step{{Works, "Databases", strings.Repeat("a", 60)}}, 0) })
	same(t, terminal.Text(), `  + The file is complete.
  From              d?1
  - Databases       aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa...
`)
	if strings.Contains(terminal.Raw(), "\x1b[3") {
		t.Error("NO_COLOR is not kept")
	}
	for _, env := range [][]string{{"TERM=linux", "LANG=en_US.UTF-8"}, {"TERM=xterm", "LANG=en_US.UTF-8", "LC_ALL=C"}, {"TERM=xterm"}} {
		if look := newLook(true, environment(env...)); look.letters {
			t.Errorf("%v is taken for a terminal that shows all letters", env)
		}
	}
	if look := newLook(true, environment("TERM=xterm", "LANG=C", "LC_CTYPE=de_DE.utf8")); !look.letters {
		t.Error("LC_CTYPE is not seen")
	}
}

func TestWithoutATerminalThereAreOnlyPlainLines(t *testing.T) {
	var out strings.Builder
	s := New(nil, &out, nil, modern)
	show(s)
	s.Draw(func() []string { return s.Steps([]Step{{Works, "Databases", "1 of 2"}}, 0) })
	s.Close()
	same(t, out.String(), `
  Redgres restore                               Ubuntu 24.04

  File              redgres-db1-2026-12-25.age, 1.2 GB

  + The password is right, and the file is complete.
  ! geo cannot come back yet: it needs the extension
    postgis. The others are restored.
  + Everything is back                                6m 40s
  Add geo           sudo /opt/redgres/current/redgres restore --only geo
`)
	if _, err := s.Secret(t.Context(), "Password", nil); !errors.Is(err, ErrGone) {
		t.Error("without a terminal a password was asked for:", err)
	}
	if _, err := s.Choose(t.Context(), "Restore", []Choice{{Text: "Restore now"}}, nil); !errors.Is(err, ErrNoChoice) {
		t.Error("without a terminal a choice was asked for:", err)
	}
}

func TestAFileIsNoTerminal(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if s := Open(file, file, modern); s.Live() || s.Types() || s.Asks() {
		t.Error("a file is taken for a terminal")
	}
}

func TestADumbTerminalCanOnlyTakeAPassword(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, keys := screenOf(t, terminal, environment("TERM=dumb", "LANG=en_US.UTF-8"))
	if s.Live() || s.Asks() || !s.Types() {
		t.Fatal("a dumb terminal can only take a password")
	}
	answer := make(chan string, 1)
	go func() {
		text, _ := s.Secret(t.Context(), "Password of the file", func() []string { return append(s.Lines("Enter alone ends it."), "") })
		answer <- text
	}()
	waitFor(t, terminal, "  Enter alone ends it.\n\n  Password of the file: ")
	fmt.Fprint(keys, "secret\n")
	if got := <-answer; got != "secret" || strings.Contains(terminal.Raw(), "secret") || strings.Contains(terminal.Raw(), "\x1b") {
		t.Errorf("got %q, and the terminal %q", got, terminal.Raw())
	}
}

func waitFor(t *testing.T, terminal *termtest.Terminal, text string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if strings.Contains(terminal.Text(), strings.TrimRight(text, " ")) {
			return
		}
	}
	t.Fatalf("%q does not come. The screen shows\n%s", text, terminal.Text())
}

func TestAPasswordIsNeverShown(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, keys := screenOf(t, terminal, modern)
	s.Title("Redgres restore", "")
	for typed, want := range map[string]string{
		"correct horse\r":     "correct horse",
		"wrongé\x7f\x7fg\n":   "wrongg"[:4] + "g",
		"wrong\x15right\r":    "right",
		"ab\x1b[Dc\x1b[3~d\r": "abcd",
		"tab\tx\r":            "tabx",
		"\r":                  "",
	} {
		answer := make(chan string, 1)
		go func() {
			text, err := s.Secret(t.Context(), "Password of the file", func() []string { return s.Said(Bad, "This password does not open the file.") })
			if err != nil {
				text = err.Error()
			}
			answer <- text
		}()
		waitFor(t, terminal, "✗ This password does not open the file.\n  Password of the file (what you type is not shown):")
		if !terminal.Cursor() {
			t.Error("the cursor cannot be seen at the question")
		}
		fmt.Fprint(keys, typed)
		if got := <-answer; got != want {
			t.Errorf("%q gives %q, not %q", typed, got, want)
		}
		same(t, terminal.Text(), "\n  Redgres restore\n")
		if raw := terminal.Raw(); want != "" && strings.Contains(raw, want) {
			t.Error("a password was shown")
		}
	}
	if terminal.Cursor() {
		t.Error("the cursor stays between the questions")
	}
	s.Close()
	if !terminal.Cursor() {
		t.Error("the cursor does not come back")
	}
}

func TestAChoiceWithTheKeys(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, keys := screenOf(t, terminal, modern)
	choices := []Choice{{Text: "Restore now"}, {"Cancel", "nothing is changed"}}
	for typed, want := range map[string]int{
		"\r": 0, "\x1b[B\r": 1, "\x1bOB\r": 1, "\x1b[B\x1b[A\r": 0, "\x1b[A\r": 1, "2": 1, "1": 0, "j\r": 1, "x9q\r": 0, "\x1b\r": 0,
	} {
		answer := make(chan int, 1)
		go func() {
			at, err := s.Choose(t.Context(), "Restore", choices, nil)
			if err != nil {
				at = -1
			}
			answer <- at
		}()
		waitFor(t, terminal, "  Restore\n  › Restore now\n    Cancel        nothing is changed")
		for _, part := range strings.SplitAfter(typed, "\x1b") {
			fmt.Fprint(keys, part)
			if strings.HasPrefix(typed, "\x1b\r") {
				time.Sleep(2 * escapeTime)
			}
		}
		if got := <-answer; got != want {
			t.Errorf("%q chooses %d, not %d", typed, got, want)
		}
		if text := terminal.Text(); strings.TrimSpace(text) != "" {
			t.Errorf("the question stays:\n%s", text)
		}
	}
}

func TestAQuestionFollowsTheWindow(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, keys := screenOf(t, terminal, modern)
	s.Title("Redgres restore", "Ubuntu 24.04")
	answer := make(chan string, 1)
	go func() {
		text, _ := s.Secret(t.Context(), "Password of the file", nil)
		answer <- text
	}()
	waitFor(t, terminal, "what you type is not shown")
	terminal.Resize(50, 24)
	waitFor(t, terminal, "\n  Redgres restore                   Ubuntu 24.04\n\n  Password of the file (not shown):")
	fmt.Fprint(keys, "a\r")
	if got := <-answer; got != "a" {
		t.Errorf("got %q", got)
	}
}

func TestAQuestionEndsWithItsContextAndWithItsTerminal(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, keys := screenOf(t, terminal, modern)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Secret(ctx, "Password", nil); !errors.Is(err, context.Canceled) {
		t.Error("a password is asked for after Ctrl+C:", err)
	}
	if _, err := s.Choose(ctx, "Restore", []Choice{{Text: "Restore now"}}, nil); !errors.Is(err, context.Canceled) {
		t.Error("a choice is asked for after Ctrl+C:", err)
	}
	_ = keys.(io.Closer).Close()
	if _, err := s.Secret(t.Context(), "Password", nil); !errors.Is(err, ErrGone) {
		t.Error("a closed window is taken for an answer:", err)
	}
}

func TestWhatWasTypedBeforeAQuestionIsNoAnswer(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, keys := screenOf(t, terminal, modern)
	fmt.Fprint(keys, "\r")
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := s.Choose(ctx, "Restore", []Choice{{Text: "Restore now"}}, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("an Enter from before began the restore:", err)
	}
}

func TestWhileShowsWorkUntilItEnds(t *testing.T) {
	terminal := termtest.New(80, 24)
	s, _ := screenOf(t, terminal, modern)
	failed := errors.New("it failed")
	err := s.While(func(frame int) []string { return s.Steps([]Step{{State: Works, Name: "Checking the file"}}, frame) }, func() error {
		waitFor(t, terminal, "⠙ Checking the file")
		return failed
	})
	if !errors.Is(err, failed) || strings.TrimSpace(terminal.Text()) != "" {
		t.Errorf("err %v, and the screen shows %q", err, terminal.Text())
	}
}
