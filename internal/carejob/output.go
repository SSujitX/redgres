package carejob

import (
	"bytes"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// The output may grow to twice what is kept of it.
	keptOutput = 256 << 10
	maxLine    = 1000
	// maxSaid is how much of what a program says is read by the job itself.
	maxSaid = 16 << 20
)

// output keeps the end of what the programs say. Nothing in it can move the cursor
// of a terminal, and known places of secrets are hidden: the address of a package
// server can hold a password.
type output struct {
	file OutputFile
	at   int64
	kept []byte
	line []byte
	long bool
}

func (o *output) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		end := bytes.IndexAny(p, "\r\n")
		part := p
		if end >= 0 {
			part = p[:end]
		}
		if room := 4*maxLine - len(o.line); len(part) > room {
			part, o.long = part[:room], true
		}
		o.line = append(o.line, part...)
		if end < 0 {
			break
		}
		// A line that ends without a line feed is progress: the next one is
		// written over it.
		if p[end] == '\n' {
			o.flush()
		} else if !(end+1 < len(p) && p[end+1] == '\n') {
			o.line, o.long = o.line[:0], false
		}
		p = p[end+1:]
	}
	// What cannot be written, for example because the disk is full, is no reason to
	// stop in the middle of an installation.
	return n, nil
}

func (o *output) flush() {
	line := clean(string(o.line))
	if o.long {
		line += " …"
	}
	o.line, o.long = o.line[:0], false
	if line == "" || o.file == nil {
		return
	}
	o.kept = append(append(o.kept, line...), '\n')
	if len(o.kept) > 2*keptOutput {
		cut := o.kept[len(o.kept)-keptOutput:]
		cut = cut[bytes.IndexByte(cut, '\n')+1:]
		o.kept = append(o.kept[:0], cut...)
		if _, err := o.file.WriteAt(o.kept, 0); err == nil {
			o.at = int64(len(o.kept))
			_ = o.file.Truncate(o.at)
		}
		return
	}
	n, _ := o.file.WriteAt([]byte(line+"\n"), o.at)
	o.at += int64(n)
}

func (o *output) Close() error {
	if o.file == nil {
		return nil
	}
	o.flush()
	err := o.file.Close()
	o.file = nil
	return err
}

var (
	escapes  = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[ -/]*[0-~])`)
	userinfo = regexp.MustCompile(`://[^/\s]*@`)
	query    = regexp.MustCompile(`(://[^\s?]*\?)\S+`)
	secret   = regexp.MustCompile(`(?i)\b(?:password|passphrase|requirepass|masterauth)\b|\bauth |(?:secret|token)\s*[=:]`)
)

func clean(line string) string {
	line = escapes.ReplaceAllString(line, "")
	line = strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case r == utf8.RuneError || !unicode.IsPrint(r):
			return -1
		}
		return r
	}, line)
	line = strings.TrimRight(line, " ")
	if secret.MatchString(line) {
		return "[hidden]"
	}
	line = userinfo.ReplaceAllString(line, "://[hidden]@")
	line = query.ReplaceAllString(line, "${1}[hidden]")
	if utf8.RuneCountInString(line) > maxLine {
		line = string([]rune(line)[:maxLine]) + " …"
	}
	return line
}

// said collects what the job reads itself.
type said struct {
	bytes.Buffer
	cut bool
}

func (s *said) Write(p []byte) (int, error) {
	if room := maxSaid - s.Len(); len(p) > room {
		s.cut = true
		s.Buffer.Write(p[:room])
		return len(p), nil
	}
	return s.Buffer.Write(p)
}
