package carejob

import (
	"bytes"
	"regexp"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

// countEvery is how often the console hears how far an installation is, at most.
const countEvery = time.Second / 2

// progress counts the packages of an installation as the package manager names
// them, and tells the console how far it is (ADR-028, point 6). It reads every line
// before the output hides or shortens it.
//
// What a program says arrives in another goroutine than the one of the job. So the
// count and every writing of the record of the run stand behind one lock, and this
// side never touches the record of the job: it writes the copy that the job
// published last.
type progress struct {
	mu sync.Mutex

	line               *regexp.Regexp // what counts as one package; nil when nothing is counted
	base, count, limit int
	part               []byte // of a line that has not ended

	run   servercare.Run // as the job published it last
	last  time.Time      // when the record was written last
	later *time.Timer    // writes a count that came too soon after the one before
	every time.Duration
	write func(servercare.Run) error
}

func (p *progress) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(b)
	if p.line == nil {
		return n, nil
	}
	more := false
	for len(b) > 0 {
		end := bytes.IndexAny(b, "\r\n")
		part := b
		if end >= 0 {
			part = b[:end]
		}
		// The start of a line says what it is about.
		p.part = append(p.part, part[:min(len(part), maxLine-len(p.part))]...)
		if end < 0 {
			break
		}
		if p.count < p.limit && p.line.Match(p.part) {
			p.count, more = p.count+1, true
		}
		p.part = p.part[:0]
		b = b[end+1:]
	}
	if more {
		p.tell()
	}
	return n, nil
}

// tell writes the count for the console: not more often than every, and the last
// one always.
func (p *progress) tell() {
	wait := p.every - time.Since(p.last)
	if wait <= 0 {
		p.send()
		return
	}
	if p.later != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(wait, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		// The half can be over by now, and another one counted.
		if p.later == timer {
			p.later = nil
			p.send()
		}
	})
	p.later = timer
}

func (p *progress) send() {
	if p.line == nil || p.write == nil || p.run.ID == "" {
		return
	}
	p.run.Done, p.last = p.base+p.count, time.Now()
	// A count that cannot be written is no reason to stop an installation. The job
	// writes the record again at the end of each half, and says so when it cannot.
	_ = p.write(p.run)
}

// begin counts the lines of this shape from done on, and not more than limit of them.
func (p *progress) begin(line *regexp.Regexp, done, limit int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stop()
	p.line, p.base, p.count, p.limit, p.part = line, done, 0, limit, p.part[:0]
}

// end stops counting and says how far it came.
func (p *progress) end() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stop()
	p.line = nil
	return p.base + p.count
}

func (p *progress) stop() {
	if p.later != nil {
		p.later.Stop()
		p.later = nil
	}
}

// half counts one half of an installation, the download or the setting up. The
// function that it returns ends the half. When the half worked, every package of it
// counts: one that was on the disk already is not fetched, and so not named.
func (j *Job) half(line *regexp.Regexp, done, limit int) (end func(worked bool)) {
	j.counted.begin(line, done, limit)
	return func(worked bool) {
		j.run.Done = j.counted.end()
		if worked {
			j.run.Done = done + limit
		}
		if err := j.publish(); err != nil {
			j.log.Warn("the count could not be written", "error", err)
		}
	}
}
