package backupops

import (
	"errors"
	"syscall"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// progress keeps backupwork.BackupRunFile up to date while a backup is made. A nil
// one tells nobody.
type progress struct {
	path string
	run  backupwork.BackupRun
	logf func(format string, args ...any)
	lost bool // the file could not be written
	full bool // because the disk has no free byte
}

// at notes what the run does. done of total are databases.
func (p *progress) at(step backupwork.Step, done, total int) {
	if p == nil {
		return
	}
	p.run.Step, p.run.Done, p.run.Total = step, done, total
	p.save()
}

// complete notes that the backup is there, although its test is still to come.
func (p *progress) complete(id string) {
	if p == nil {
		return
	}
	p.run.Backup = id
	p.save()
}

// save does not end an automatic backup when the disk is full. When one began, the file
// tells that too, but then there is schedule.seen.
func (p *progress) save() {
	err := writeRecord(p.path, p.run)
	if err != nil && !p.lost {
		p.logf("the console cannot be told what this run does: %v", err)
	}
	p.lost, p.full = err != nil, errors.Is(err, syscall.ENOSPC)
}
