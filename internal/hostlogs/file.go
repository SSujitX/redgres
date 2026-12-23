package hostlogs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/logtidy"
)

const (
	blockSize = 64 << 10
	// headSize is how much of the start of a file identifies it.
	headSize = logtidy.HeadSize
	// maxPending is how far back the record is looked for that gives others
	// their time and level.
	maxPending = 200
	// abandoned is when an unfinished last line counts as finished.
	abandoned = 10 * time.Second
)

// errChanged means that the log was rotated while it was read.
var errChanged = errors.New("log file changed while it was read")

// part is one file of a log: the current one, or the .1 that rotation left.
//
// A position in it is the offset together with a hash of how the file begins.
// The inode would not do: Ubuntu rotates these logs by copying and truncating
// them, so what was read before is then found in another file at the same offset.
type part struct {
	path   string
	file   *os.File
	info   fs.FileInfo
	size   int64
	end    int64 // of the last record that is shown
	head   []byte
	blocks map[int64][]byte
	// origin is set when the file holds only the end of the log it was copied from.
	origin *logtidy.Origin
}

func openPart(path string) (*part, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return nil, err
	}
	p := &part{path: path, file: file, blocks: map[int64][]byte{}}
	p.info, err = file.Stat()
	if err == nil && !p.info.Mode().IsRegular() {
		err = errors.New("log is not a regular file")
	}
	if err == nil {
		p.size, p.end = p.info.Size(), p.info.Size()
		p.head = make([]byte, min(p.size, headSize))
		if _, short := io.ReadFull(io.NewSectionReader(file, 0, headSize), p.head); short != nil {
			err = errChanged
		}
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return p, nil
}

func (p *part) hash(offset int64) string { return hashHead(p.head, offset) }

func hashHead(head []byte, offset int64) string {
	sum := sha256.Sum256(head[:min(offset, int64(len(head)))])
	return hex.EncodeToString(sum[:8])
}

// locate returns where in the file a position leads, if it belongs to it or to
// the log it was copied from.
func (p *part) locate(offset int64, hash string) (int64, bool) {
	if min(offset, headSize) <= int64(len(p.head)) && p.hash(offset) == hash {
		return min(offset, p.size), true
	}
	if o := p.origin; o != nil && offset > o.Cut && hashHead(o.Head, offset) == hash {
		return min(offset-o.Cut, p.size), true
	}
	return 0, false
}

// copyOf reports that the file is a copy of a log that was not emptied yet.
func (p *part) copyOf(log *part) bool {
	if o := p.origin; o != nil {
		return bytes.HasPrefix(log.head, o.Head) && log.size >= o.Cut+p.size
	}
	return len(p.head) > 0 && log.size >= p.size && bytes.HasPrefix(log.head, p.head)
}

// same reports that the path still leads to the file as it was opened, though
// it may have grown.
func (p *part) same() bool {
	now, err := os.Lstat(p.path)
	if err != nil || !os.SameFile(now, p.info) || now.Size() < p.size {
		return false
	}
	head := make([]byte, len(p.head))
	_, err = io.ReadFull(io.NewSectionReader(p.file, 0, headSize), head)
	return err == nil && bytes.Equal(head, p.head)
}

// fileLog is a log in files, oldest first.
type fileLog struct {
	parts []*part
	form  format
	read  int64 // bytes, for the budget
	ctx   context.Context
}

// place is a position between two records.
type place struct {
	part int
	off  int64
}

func openLog(ctx context.Context, path string, form format, now time.Time) (*fileLog, error) {
	for try := 0; ; try++ {
		l, err := openLogOnce(ctx, path, form, now)
		if !errors.Is(err, errChanged) || try == 5 {
			return l, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func openLogOnce(ctx context.Context, path string, form format, now time.Time) (*fileLog, error) {
	l := &fileLog{form: form, ctx: ctx}
	current, err := openPart(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// The older file is an extra: without it the log starts later.
	older, err := openPart(path + ".1")
	if errors.Is(err, errChanged) {
		if current != nil {
			_ = current.file.Close()
		}
		return nil, err
	}
	if older != nil {
		if origin, ok := logtidy.ReadOrigin(older.file); ok {
			older.origin = &origin
		}
		l.parts = append(l.parts, older)
	}
	if current != nil {
		l.parts = append(l.parts, current)
		if !current.same() {
			l.close()
			return nil, errChanged
		}
	}
	if len(l.parts) == 0 {
		return nil, fs.ErrNotExist
	}
	if len(l.parts) == 2 && older.copyOf(current) {
		// Rotation has copied the file and not truncated it yet.
		_ = older.file.Close()
		l.parts = l.parts[1:]
	}
	if err := l.findEnd(now); err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

// findEnd leaves out what may still be in the middle of being written.
func (l *fileLog) findEnd(now time.Time) error {
	p := l.parts[len(l.parts)-1]
	if p.size == 0 {
		return nil
	}
	last, err := l.bytes(p, p.size-1, p.size)
	if err != nil {
		return err
	}
	age := now.Sub(p.info.ModTime())
	fresh := age > -time.Second && age < settle
	if last[0] != '\n' && age < abandoned {
		p.end, err = l.lineStart(p, p.end)
	}
	if err == nil && fresh && p.end > 0 {
		p.end, err = l.recordStart(p, p.end)
	}
	return err
}

func (l *fileLog) close() {
	for _, p := range l.parts {
		_ = p.file.Close()
	}
}

// intact reports whether everything that was read still belongs together.
func (l *fileLog) intact() bool {
	return l.parts[len(l.parts)-1].same()
}

func (l *fileLog) position(at place) string {
	for at.off == 0 && at.part > 0 { // the start of a file is the end of the older one
		at.part--
		at.off = l.parts[at.part].size
	}
	if at.off == 0 {
		return ""
	}
	return "f" + strconv.FormatInt(at.off, 16) + "." + l.parts[at.part].hash(at.off)
}

// parseFilePosition checks the form of a position.
func parseFilePosition(position string) (offset int64, hash string, ok bool) {
	rest, ok1 := strings.CutPrefix(position, "f")
	digits, hash, ok2 := strings.Cut(rest, ".")
	if !ok1 || !ok2 || !isHex(digits) || !isHex(hash) || len(hash) != 16 {
		return 0, "", false
	}
	offset, err := strconv.ParseInt(digits, 16, 64)
	return offset, hash, err == nil && offset > 0
}

// find returns the place of a position. It moves one inside a record to where
// the record starts: a reader that begins in the middle would show half a secret
// without seeing that it is one.
func (l *fileLog) find(offset int64, hash string) (place, bool, error) {
	for i := len(l.parts) - 1; i >= 0; i-- {
		p := l.parts[i]
		at, ok := p.locate(offset, hash)
		if !ok {
			continue
		}
		if at == p.size && (i < len(l.parts)-1 || p.end == p.size) {
			return place{i, at}, true, nil
		}
		// The start of the record that holds the byte before, unless that byte
		// ends a record.
		next, err := l.recordEnd(p, at-1, p.size)
		if err != nil {
			return place{}, false, err
		}
		if next == at {
			return place{i, at}, true, nil
		}
		at, err = l.recordStart(p, at)
		return place{i, at}, true, err
	}
	return place{}, false, nil
}

func (l *fileLog) block(p *part, index int64) ([]byte, error) {
	if b, ok := p.blocks[index]; ok {
		return b, nil
	}
	if l.ctx.Err() != nil {
		return nil, errBudget
	}
	b := make([]byte, min(blockSize, p.size-index*blockSize))
	if n, err := p.file.ReadAt(b, index*blockSize); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	} else if n < len(b) {
		return nil, errChanged
	}
	l.read += int64(len(b))
	if len(p.blocks) >= 4 {
		clear(p.blocks)
	}
	p.blocks[index] = b
	return b, nil
}

func (l *fileLog) bytes(p *part, from, to int64) ([]byte, error) {
	out := make([]byte, 0, to-from)
	for from < to {
		b, err := l.block(p, from/blockSize)
		if err != nil {
			return nil, err
		}
		b = b[from%blockSize : min(int64(len(b)), from%blockSize+to-from)]
		out = append(out, b...)
		from += int64(len(b))
	}
	return out, nil
}

// lineStart returns where the line begins that ends at end.
func (l *fileLog) lineStart(p *part, end int64) (int64, error) {
	for at := end - 1; at > 0; { // the byte at end-1 may be the end of this line
		index := (at - 1) / blockSize
		b, err := l.block(p, index)
		if err != nil {
			return 0, err
		}
		if i := bytes.LastIndexByte(b[:at-index*blockSize], '\n'); i >= 0 {
			return index*blockSize + int64(i) + 1, nil
		}
		at = index * blockSize
	}
	return 0, nil
}

// lineEnd returns where the line after start ends, its line end included.
func (l *fileLog) lineEnd(p *part, start, limit int64) (int64, error) {
	for at := start; at < limit; {
		index := at / blockSize
		b, err := l.block(p, index)
		if err != nil {
			return 0, err
		}
		if i := bytes.IndexByte(b[at-index*blockSize:], '\n'); i >= 0 {
			return min(at+int64(i)+1, limit), nil
		}
		at = index*blockSize + int64(len(b))
	}
	return limit, nil
}

func (l *fileLog) continues(p *part, at int64) (bool, error) {
	if l.form.continues == nil || at >= p.size {
		return false, nil
	}
	b, err := l.bytes(p, at, at+1)
	return err == nil && l.form.continues(b), err
}

func (l *fileLog) recordStart(p *part, end int64) (int64, error) {
	for {
		start, err := l.lineStart(p, end)
		if err != nil || start == 0 {
			return start, err
		}
		if more, err := l.continues(p, start); err != nil || !more {
			return start, err
		}
		end = start
	}
}

func (l *fileLog) recordEnd(p *part, start, limit int64) (int64, error) {
	for {
		end, err := l.lineEnd(p, start, limit)
		if err != nil || end >= limit {
			return end, err
		}
		if more, err := l.continues(p, end); err != nil || !more {
			return end, err
		}
		start = end
	}
}

// fileRecord is a record together with what later ones take from it.
type fileRecord struct {
	record
	timed, follows bool
	base           string // level that a record like DETAIL after it takes
}

func (l *fileLog) parse(index int, start, end int64) (fileRecord, error) {
	p := l.parts[index]
	raw, err := l.bytes(p, start, min(end, start+maxRecord))
	if err != nil {
		return fileRecord{}, err
	}
	text := l.form.parse(clean(strings.TrimRight(string(raw), "\r\n")))
	return fileRecord{
		record: record{id: l.position(place{index, end}), time: text.time, level: text.level, origin: text.origin, text: text.text,
			lines: 1 + bytes.Count(raw[:max(len(raw)-1, 0)], []byte("\n")), skip: strings.TrimSpace(text.text) == "",
			before: l.position(place{index, start}), after: l.position(place{index, end})},
		timed: !text.time.IsZero(), follows: text.follows, base: text.level,
	}, nil
}

// inherit gives a record the time and level it does not name itself.
func (r *fileRecord) inherit(from fileRecord) {
	if !r.timed {
		r.time = from.time
	}
	if r.follows {
		r.level = from.base
	}
	if r.follows || !r.timed {
		r.base = from.base
	}
}

// unknown stands in where nothing is left to inherit from.
func (l *fileLog) unknown(index int) fileRecord {
	return fileRecord{record: record{time: l.parts[index].info.ModTime()}, base: levelInfo}
}

type fileBack struct {
	log   *fileLog
	at    place
	ready []fileRecord // resolved, the newest last
}

func (s *fileBack) next(ctx context.Context) (record, error) {
	r, err := s.back(ctx)
	return r.record, err
}

func (s *fileBack) back(ctx context.Context) (fileRecord, error) {
	if ctx.Err() != nil || s.log.read > maxBytes {
		return fileRecord{}, errBudget
	}
	if len(s.ready) == 0 {
		if err := s.fill(); err != nil {
			return fileRecord{}, err
		}
	}
	if len(s.ready) == 0 {
		return fileRecord{}, io.EOF
	}
	r := s.ready[len(s.ready)-1]
	s.ready = s.ready[:len(s.ready)-1]
	return r, nil
}

// fill reads back to the next record that has its own time and level, and gives
// both to those that came after it.
func (s *fileBack) fill() error {
	var found []fileRecord // the newest first
	at := s.at
	for {
		for at.off == 0 && at.part > 0 {
			at.part--
			at.off = s.log.parts[at.part].size
		}
		if at.off == 0 || len(found) == maxPending {
			break
		}
		start, err := s.log.recordStart(s.log.parts[at.part], at.off)
		if err != nil {
			return err
		}
		r, err := s.log.parse(at.part, start, at.off)
		if err != nil {
			return err
		}
		at.off = start
		found = append(found, r)
		if r.timed && !r.follows {
			break
		}
	}
	s.at = at
	last := s.log.unknown(at.part)
	for i := len(found) - 1; i >= 0; i-- {
		found[i].inherit(last)
		last = found[i]
		s.ready = append(s.ready, found[i])
	}
	return nil
}

func (s *fileBack) close() {}

type fileForward struct {
	log  *fileLog
	at   place
	last *fileRecord
}

func (s *fileForward) next(ctx context.Context) (record, error) {
	if ctx.Err() != nil || s.log.read > maxBytes {
		return record{}, errBudget
	}
	for s.at.off >= s.log.parts[s.at.part].end {
		if s.at.part == len(s.log.parts)-1 {
			return record{}, io.EOF
		}
		s.at = place{part: s.at.part + 1}
	}
	if s.last == nil {
		before, err := (&fileBack{log: s.log, at: s.at}).back(ctx)
		if errors.Is(err, io.EOF) {
			before, err = s.log.unknown(s.at.part), nil
		}
		if err != nil {
			return record{}, err
		}
		s.last = &before
	}
	p := s.log.parts[s.at.part]
	end, err := s.log.recordEnd(p, s.at.off, p.end)
	if err != nil {
		return record{}, err
	}
	r, err := s.log.parse(s.at.part, s.at.off, end)
	if err != nil {
		return record{}, err
	}
	r.inherit(*s.last)
	s.last, s.at.off = &r, end
	return r.record, nil
}

func (s *fileForward) close() {}

func (h *Helper) readFile(ctx context.Context, path string, form format, q Query) (Page, error) {
	for try := 0; ; try++ {
		page, err := h.readFileOnce(ctx, path, form, q)
		if errors.Is(err, fs.ErrNotExist) {
			return emptyPage(q), nil
		}
		if !errors.Is(err, errChanged) || try == 5 {
			return page, err
		}
	}
}

func (h *Helper) readFileOnce(ctx context.Context, path string, form format, q Query) (Page, error) {
	now := h.now()
	l, err := openLog(ctx, path, form, now)
	if err != nil {
		return Page{}, err
	}
	defer l.close()

	at, start, forward := place{part: len(l.parts) - 1}, q.Before+q.After, q.After != ""
	at.off = l.parts[at.part].end
	if start != "" {
		offset, hash, ok := parseFilePosition(start)
		if !ok {
			return Page{}, ErrBadPosition
		}
		found, ok, err := l.find(offset, hash)
		if err != nil {
			return Page{}, err
		}
		if !ok { // its file is gone: go on at the oldest line that is left
			found, start = place{}, ""
		} else if found.off != offset {
			start = l.position(found)
		}
		at = found
	}
	var s stream = &fileBack{log: l, at: at}
	if forward {
		s = &fileForward{log: l, at: at}
	}
	page, err := collect(ctx, s, q, now, forward, start)
	if err == nil && !l.intact() {
		err = errChanged
	}
	return page, err
}
