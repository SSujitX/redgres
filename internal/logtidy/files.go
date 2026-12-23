package logtidy

import (
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// maxFiles bounds what a directory can make this program remember.
const maxFiles = 100_000

// file is one file of a log.
type file struct {
	name string
	log  string // the log it belongs to
	// number is that of an archive, or its day as -20261224, so that the older one
	// is always larger. It is 0 for the log itself and for what was left unfinished.
	number int
	gz     bool
	info   fs.FileInfo
	bytes  int64
}

type listing struct {
	logs, archives []file
	// blocked are names of archives that something else has taken.
	blocked map[string]bool
}

func ours(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && links(info) == 1
}

// stands reports that name leads to the file info describes, and that nothing
// else does. One lstat tells both for the same moment: two links could be one by
// the time a second call looks.
func stands(dir *os.Root, name string, info fs.FileInfo) bool {
	now, err := dir.Lstat(name)
	return err == nil && ours(now) && os.SameFile(now, info)
}

func (g group) list(ctx context.Context, dir *os.Root) (listing, error) {
	l := listing{blocked: map[string]bool{}}
	err := eachName(ctx, dir, func(name string) error {
		m := g.names.FindStringSubmatch(name)
		if m == nil {
			return nil
		}
		info, err := dir.Lstat(name)
		if err != nil {
			return unlessMissing(err)
		}
		if len(l.logs)+len(l.archives)+len(l.blocked) == maxFiles {
			return errors.New("too many files")
		}
		if !ours(info) {
			l.blocked[name] = true
			return nil
		}
		f := file{name: name, log: m[1], gz: m[3] != "", info: info, bytes: allocated(info)}
		number := m[2]
		if len(m) > 5 && m[5] != "" {
			number, f.gz = "-"+m[5], m[6] != ""
		}
		f.number, _ = strconv.Atoi(number)
		if name == f.log {
			l.logs = append(l.logs, f)
		} else {
			l.archives = append(l.archives, f)
		}
		return nil
	})
	return l, err
}

func (f file) tooBig(share int64) bool { return f.info.Size() > share && f.bytes > share }

// space is what the files take. Of a log it counts only the share it will keep.
func (l listing) space(share int64) (sum int64) {
	for _, f := range l.logs {
		sum += min(f.bytes, share)
	}
	for _, f := range l.archives {
		sum += f.bytes
	}
	return sum
}

// fits reports whether there is nothing to do.
func (l listing) fits(budget, share int64) bool {
	return l.space(share) <= budget &&
		!slices.ContainsFunc(l.logs, func(f file) bool { return f.tooBig(share) }) &&
		!slices.ContainsFunc(l.archives, func(f file) bool { return f.number == 0 })
}

func (t *tidier) files(ctx context.Context, g group, budget int64) error {
	dir, err := g.open(t.root)
	if err != nil {
		return unlessMissing(err)
	}
	defer dir.Close()
	share := budget / 8
	l, err := g.list(ctx, dir)
	if err != nil || l.fits(budget, share) {
		return err
	}
	unlock, free, err := lockRotation(t.root)
	if err != nil {
		return err
	}
	if !free {
		fmt.Fprintf(t.out, "left the %s alone, because logrotate is at work. The next run looks again\n", g.label)
		return nil
	}
	defer unlock()
	// It may have ended between the first look and the lock.
	if l, err = g.list(ctx, dir); err != nil {
		return err
	}
	// Before anything is copied, so that there is space for it.
	failed := t.prune(ctx, dir, &l, budget, share)
	for _, log := range l.logs {
		if !log.tooBig(share) {
			continue
		}
		if err := t.shorten(ctx, dir, l, log, share, budget); err != nil {
			failed = errors.Join(failed, fmt.Errorf("shorten %s: %w", log.name, err))
		}
	}
	if l, err = g.list(ctx, dir); err != nil {
		return errors.Join(failed, err)
	}
	return errors.Join(failed, t.prune(ctx, dir, &l, budget, share))
}

// prune removes what a killed run left, and then archives, the oldest first,
// until the budget holds.
func (t *tidier) prune(ctx context.Context, dir *os.Root, l *listing, budget, share int64) error {
	sum := l.space(share)
	slices.SortFunc(l.archives, func(a, b file) int {
		return cmp.Or(a.info.ModTime().Compare(b.info.ModTime()), b.number-a.number, cmp.Compare(a.name, b.name))
	})
	var failed error
	l.archives = slices.DeleteFunc(l.archives, func(f file) bool {
		if ctx.Err() != nil || (sum <= budget && f.number != 0) || !stands(dir, f.name, f.info) {
			return false
		}
		if err := dir.Remove(f.name); err != nil {
			failed = errors.Join(failed, err)
			return false
		}
		sum -= f.bytes
		fmt.Fprintf(t.out, "removed %s/%s (%s)\n", dir.Name(), f.name, size(f.bytes))
		return true
	})
	return errors.Join(failed, ctx.Err())
}

var errRotated = errors.New("something else rotated it at the same time")

// shorten moves the end of a log to its first archive and empties the log. The
// program that writes it has it open for appending and goes on at the start.
func (t *tidier) shorten(ctx context.Context, dir *os.Root, l listing, log file, share, budget int64) error {
	live, err := dir.OpenFile(log.name, os.O_RDWR|openSafely, 0)
	if err != nil {
		return err
	}
	defer live.Close()
	if !stands(dir, log.name, log.info) || !isFile(live, log.info) {
		return errors.New("is no longer the same file")
	}
	if err := shift(ctx, dir, l, log.name, budget); err != nil {
		return err
	}
	kept, was, err := moveEnd(ctx, dir, live, log, share)
	if errors.Is(err, syscall.ENOSPC) && was-share >= share {
		// The disk is full. What will not be kept makes the space for what will.
		if err := release(live, HeadSize, was-share); err != nil {
			return err
		}
		kept, was, err = moveEnd(ctx, dir, live, log, share)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(t.out, "shortened %s/%s from %s, the last %s are in %s.1\n", dir.Name(), log.name, size(was), size(kept), log.name)
	return nil
}

func isFile(f *os.File, info fs.FileInfo) bool {
	opened, err := f.Stat()
	return err == nil && os.SameFile(opened, info)
}

// moveEnd copies the last share bytes of a log and empties it. The log is only
// emptied when the copy stands in its place. It returns the size of the copy and
// the one the log had.
func moveEnd(ctx context.Context, dir *os.Root, live *os.File, log file, share int64) (kept, was int64, err error) {
	info, err := live.Stat()
	if err != nil {
		return 0, 0, err
	}
	was = info.Size()
	from, err := recordStart(ctx, live, was-share, was)
	if err != nil {
		return 0, was, err
	}
	head := make([]byte, HeadSize)
	if _, err := io.ReadFull(io.NewSectionReader(live, 0, HeadSize), head); err != nil {
		return 0, was, errRotated
	}

	first := log.name + ".1"
	c, err := newCopy(dir, log.name+unfinished)
	if err != nil {
		return 0, was, err
	}
	defer func() { err = errors.Join(err, c.discardUnlessDone()) }()
	at, err := copyRange(ctx, c.file, live, from, was)
	if err != nil {
		return 0, was, err
	}
	// Without this the console repeats lines, nothing worse, so it may fail
	// where the file system has no attributes.
	_ = writeOrigin(c.file, Origin{Head: head, Cut: from})
	if err := c.place(first, log.info, info.ModTime()); err != nil {
		return 0, was, err
	}

	// What was written meanwhile. Nothing stands between the read that finds the
	// end and the truncation; a line that falls in between is lost. A writer that
	// is faster than this copy loses what is beyond a second share.
	most, patience := was+share, time.Now().Add(time.Second)
	for {
		whole, err := endsLine(live, at)
		if err != nil {
			return 0, was, err
		}
		if !stands(dir, first, c.info) {
			return 0, was, errors.New("the copy was taken away")
		}
		next, err := copyRange(ctx, c.file, live, at, most)
		if err != nil {
			return 0, was, err
		}
		if next == at && (whole || at == most || time.Now().After(patience)) {
			if err := live.Truncate(0); err != nil {
				return 0, was, err
			}
			c.done = true
			return at - from, at, nil
		}
		if next == at { // in the middle of a line
			time.Sleep(5 * time.Millisecond)
		}
		at = next
	}
}

// endsLine reports whether a line ends at end. It fails when the file does not
// reach that far any more.
func endsLine(f *os.File, end int64) (bool, error) {
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, end-1); err != nil {
		if errors.Is(err, io.EOF) {
			err = errRotated
		}
		return false, err
	}
	return last[0] == '\n', nil
}

// recordStart returns where the first whole record from from on begins. A line
// that starts with a tab goes on with the one before it. Without its beginning
// nobody sees that the rest of it is a password, so it is left out as well.
func recordStart(ctx context.Context, f *os.File, from, end int64) (int64, error) {
	at := from - 1 // when this byte ends a line, the next one is whole
	r := bufio.NewReaderSize(io.NewSectionReader(f, at, end-at), 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		part, err := r.ReadSlice('\n')
		at += int64(len(part))
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			return end, nil
		case err != nil:
			return 0, err
		}
		if next, err := r.Peek(1); errors.Is(err, io.EOF) || (err == nil && next[0] != '\t') {
			return at, nil
		}
	}
}

// copyRange copies up to end or to the end of the file, and returns where it
// stopped.
func copyRange(ctx context.Context, to io.Writer, from *os.File, at, end int64) (int64, error) {
	buffer := make([]byte, 256<<10)
	for at < end {
		if err := ctx.Err(); err != nil {
			return at, err
		}
		n, err := from.ReadAt(buffer[:min(int64(len(buffer)), end-at)], at)
		if n > 0 {
			if _, err := to.Write(buffer[:n]); err != nil {
				return at, err
			}
			at += int64(n)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return at, err
		}
	}
	return at, nil
}

// newFile is an archive while it is made.
type newFile struct {
	dir  *os.Root
	name string // where it stands now
	file *os.File
	info fs.FileInfo
	done bool
}

func newCopy(dir *os.Root, name string) (*newFile, error) {
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return &newFile{dir: dir, name: name, file: f, info: info}, nil
}

// place gives the file the rights of like and moves it to a name that is free.
func (n *newFile) place(name string, like fs.FileInfo, changed time.Time) error {
	if err := n.file.Sync(); err != nil {
		return err
	}
	if err := dress(n.file, like, changed); err != nil {
		return err
	}
	if _, err := n.dir.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(errRotated, err)
	}
	if !stands(n.dir, n.name, n.info) {
		return errors.New("the copy was taken away")
	}
	if err := n.dir.Rename(n.name, name); err != nil {
		return err
	}
	n.name = name
	return nil
}

func (n *newFile) discardUnlessDone() error {
	err := n.file.Close()
	if n.done || !stands(n.dir, n.name, n.info) {
		return err
	}
	return errors.Join(err, n.dir.Remove(n.name))
}

// shift makes the first archive of a log free: every archive gets the next
// number, and the first one is compressed. Numbers that something else has taken
// are passed over, and the first gap ends it.
func shift(ctx context.Context, dir *os.Root, l listing, log string, budget int64) error {
	name := func(number int, end string) string { return log + "." + strconv.Itoa(number) + end }
	blocked := func(number int) bool { return l.blocked[name(number, "")] || l.blocked[name(number, ".gz")] }
	next := func(number int) int {
		for number++; blocked(number); number++ {
		}
		return number
	}
	if blocked(1) {
		return fmt.Errorf("%s is not a file of its own", name(1, ""))
	}
	archives := map[int][]file{}
	for _, f := range l.archives {
		if f.log == log && f.number > 0 {
			archives[f.number] = append(archives[f.number], f)
		}
	}
	var chain []int
	for number := 1; len(archives[number]) > 0; number = next(number) {
		chain = append(chain, number)
	}
	// logrotate moves the archives first and comes to the log itself in a moment.
	// Only for a while, because somebody may have deleted the first archive.
	if len(chain) == 0 && slices.ContainsFunc(archives[next(1)], justMoved) {
		return errRotated
	}
	for _, number := range slices.Backward(chain) {
		to := next(number)
		for _, f := range archives[number] {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !stands(dir, f.name, f.info) {
				return errRotated
			}
			end := ""
			if f.gz {
				end = ".gz"
			}
			// A file with a hole can be endless; the space it takes is not.
			if number == 1 && !f.gz && len(archives[1]) == 1 && f.info.Size() <= budget {
				err := compress(ctx, dir, f, name(to, ".gz"))
				if err == nil {
					continue
				}
				if ctx.Err() != nil || errors.Is(err, errRotated) {
					return err
				}
				// Most likely the disk is full. It stays as it is.
			}
			if err := dir.Rename(f.name, name(to, end)); err != nil {
				return err
			}
		}
	}
	return nil
}

func justMoved(f file) bool {
	age := time.Since(changed(f.info))
	return age >= 0 && age < time.Hour
}

func compress(ctx context.Context, dir *os.Root, f file, to string) (err error) {
	from, err := dir.OpenFile(f.name, os.O_RDONLY|openSafely, 0)
	if err != nil {
		return err
	}
	defer from.Close()
	if !isFile(from, f.info) {
		return errRotated
	}
	c, err := newCopy(dir, f.log+unfinished)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.discardUnlessDone()) }()
	z := gzip.NewWriter(c.file)
	z.ModTime = f.info.ModTime()
	if _, err := copyRange(ctx, z, from, 0, f.info.Size()); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := c.place(to, f.info, f.info.ModTime()); err != nil {
		return err
	}
	// logrotate may still be writing it. Then the end is missing in the copy.
	if now, err := from.Stat(); err != nil || now.Size() != f.info.Size() || !now.ModTime().Equal(f.info.ModTime()) {
		return errRotated
	}
	if !stands(dir, f.name, f.info) {
		return errRotated
	}
	if err := dir.Remove(f.name); err != nil {
		return err
	}
	c.done = true
	return nil
}
