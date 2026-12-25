package termui

import (
	"os"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// quietTerminal hides what is typed and passes on every letter at once. Signals and the
// output stay as they are, so that Ctrl+C works and other programs can write. Only Ctrl+Z
// is no signal: a shell puts its own settings back when a command stops, and after "fg" a
// password would be seen while it is typed.
func quietTerminal(fd int) (restore func(), err error) {
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, err
	}
	quiet := *before
	quiet.Lflag &^= unix.ECHO | unix.ICANON
	quiet.Cc[unix.VMIN], quiet.Cc[unix.VTIME], quiet.Cc[unix.VSUSP] = 1, 0, 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &quiet); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(fd, unix.TCSETSF, before) }, nil
}

func sizeOf(out *os.File) func() (cols, rows int) {
	fd := int(out.Fd())
	if !term.IsTerminal(fd) {
		return nil
	}
	return func() (int, int) {
		cols, rows, err := term.GetSize(fd)
		if err != nil {
			return 0, 0
		}
		return cols, rows
	}
}
