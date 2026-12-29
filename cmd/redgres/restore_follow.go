package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/termui"
)

var (
	// followPause lies between two pictures. Tests make it shorter.
	followPause = 100 * time.Millisecond
	// blockedAfter is how long the disk has to be full, or the settings wrong, and nothing
	// to move, before the command says so.
	blockedAfter = time.Minute
)

const (
	// So many pictures lie between two looks at the record.
	readEvery = 5
	lookEvery = 50 // whether the job is still there
	// mostStarts is how often the command starts a job that has ended without an end of
	// the restore, before it says so.
	mostStarts = 6
)

// errGoesOn says that nobody looks any more. The restore goes on.
var errGoesOn = errors.New("the restore goes on without this window")

// blocked is what keeps the job from going on.
type blocked int

const (
	byNothing blocked = iota
	byDisk
	bySettings
)

// The rows of the screen. They are in the order in which the job works.
const (
	rowPrepare = iota
	rowPasswords
	rowRedis
	rowUsers
	rowDatabases
	rowAccount
)

// progress knows how far the restore was seen to be.
type progress struct {
	shown     shownRestore
	at        int
	passwords bool // the step for them was seen
	removing  bool // it takes back what it has made
}

func (p *progress) see(run *backupwork.RestoreRun) {
	if run == nil {
		return
	}
	switch run.Step {
	case backupwork.StepPasswords:
		p.at, p.passwords = rowPasswords, true
	case backupwork.StepRedis:
		p.at = rowRedis // before the passwords, when Redis gets a newer series
	case backupwork.StepUsers:
		p.at = rowUsers
	case backupwork.StepDatabases:
		p.at = rowDatabases
	case backupwork.StepRecords, backupwork.StepAccount:
		p.at = rowAccount
	case backupwork.StepCleaning:
		// The last step of a restore that worked, and the first of one that is taken back.
		if p.at != rowAccount && p.passedDatabases(run) {
			p.at = rowAccount // the steps between were too fast to be seen
		}
		p.removing = p.at != rowAccount
	}
}

// passedDatabases reports whether the restore went on after the databases. It does not
// when none came back, except when root left them out.
func (p *progress) passedDatabases(run *backupwork.RestoreRun) bool {
	if len(run.Databases) < max(1, len(p.shown.Plan.Databases)) {
		return false
	}
	failed := func(one backupwork.Outcome) bool {
		return one.Failed != "" && one.Failed != backupwork.FailedNotStarted && !slices.Contains(p.shown.Skip, one.Name)
	}
	back := func(one backupwork.Outcome) bool { return one.Failed == "" }
	return slices.ContainsFunc(run.Databases, back) || !slices.ContainsFunc(run.Databases, failed)
}

func (p *progress) rows(run *backupwork.RestoreRun) []termui.Step {
	if p.removing {
		return []termui.Step{{State: termui.Works, Name: "Removing what was made"}}
	}
	last := "Records"
	if p.shown.Account != "" {
		last = "Your account"
	}
	rows := []termui.Step{{Name: "Preparing"}, {Name: "Saved passwords"}, {Name: "Redis"}, {Name: "Users"}, {Name: "Databases"}, {Name: last}}
	for i := range rows {
		switch {
		case i == p.at:
			rows[i].State = termui.Works
		case i < p.at && (i != rowPasswords || p.passwords || p.at > rowRedis):
			rows[i].State = termui.Done
		}
	}
	if run != nil {
		p.note(rows, run)
	}
	if rows[rowPrepare].State == termui.Done {
		rows[rowPrepare].Name = "Prepared"
	}
	if len(p.shown.Only) > 0 {
		rows = []termui.Step{rows[rowPrepare], rows[rowDatabases]}
	}
	return rows
}

func (p *progress) note(rows []termui.Step, run *backupwork.RestoreRun) {
	if keys := max(run.Keys, p.shown.Plan.RedisKeys); rows[rowRedis].State == termui.Done && keys > 0 {
		rows[rowRedis].Note = countText(keys, "key")
	}
	users, databases := &rows[rowUsers], &rows[rowDatabases]
	if users.State == termui.Done && p.shown.Plan.Users > 0 {
		users.Note = numberText(int64(p.shown.Plan.Users))
	}
	if users.State == termui.Works && run.Total > 0 {
		users.Note = ofText(run)
	}
	if databases.State == termui.Works && run.Total > 0 {
		databases.Note = ofText(run)
		if run.Name != "" {
			databases.Note += ", " + run.Name
		}
	}
	if databases.State == termui.Done {
		back := len(run.Databases) - len(namesOf(finallyAbsent(run.Databases)))
		databases.Note = numberText(int64(back))
		if back < len(run.Databases) {
			databases.Note += " of " + numberText(int64(len(run.Databases)))
		}
	}
}

// ofText is the one in work, of all.
func ofText(run *backupwork.RestoreRun) string {
	return numberText(int64(min(run.Done+1, run.Total))) + " of " + numberText(int64(run.Total))
}

// follow shows the restore until its end. Whatever happens here, the job goes on.
func (c *restoreCommand) follow(ctx context.Context, shown shownRestore) error {
	var run *backupwork.RestoreRun
	p := progress{shown: shown}
	began := time.Now()
	var told, starts int
	var before string // what the job was seen at
	waits := false    // for other work
	why := byNothing  // the job cannot go on
	free := time.Now()
	for frame := 0; ; frame++ {
		if frame%readEvery == 0 {
			if now, err := backupops.ReadEverythingRun(c.server.record); err == nil && now != nil && now.ID == shown.ID {
				run = now
				began = run.StartedAt
			}
			if run != nil && run.EndedAt != nil {
				c.screen.Draw(nil)
				if told > 0 {
					c.screen.Blank()
				}
				return c.end(ctx, run, shown)
			}
			p.see(run)
		}
		if frame%lookEvery == lookEvery-1 {
			waits = p.at == rowPrepare && c.server.otherWork()
			if at := seenAt(run); at != before {
				before, starts, free = at, 0, time.Now()
			}
			was := why
			switch {
			case c.server.full():
				why = byDisk
			case c.server.misset():
				why = bySettings
			default:
				free = time.Now()
			}
			if time.Since(free) < blockedAfter {
				why = byNothing
			}
			if why != byNothing && why != was && !c.screen.Live() {
				if told > 0 {
					c.screen.Blank()
				}
				text, then, command := c.blockedText(why, p.removing)
				c.screen.Note(termui.Warn, text, "")
				if then != "" {
					c.screen.Blank()
					c.screen.Text(then)
					c.screen.Copy("", command)
				}
				c.screen.Blank()
			}
			if !c.server.works(ctx) && ctx.Err() == nil {
				if starts++; starts > mostStarts {
					c.screen.Draw(nil)
					c.screen.Note(termui.Bad, "The restore does not go on by itself. The log says why:", "")
					c.screen.Copy("", restoreJournal)
					c.screen.Blank()
					c.screen.Text("The same command tries it again:")
					c.screen.Copy("", restoreAgain)
					c.screen.Blank()
					return errTold
				}
				_ = c.server.start(ctx)
			}
		}
		rows := p.rows(run)
		if c.screen.Live() {
			c.screen.Draw(func() []string { return c.picture(rows, frame, waits, why, p.removing, time.Since(began)) })
		} else {
			for told < len(rows) && rows[told].State == termui.Done && !p.removing {
				c.screen.Fact(rows[told].Name, orDone(rows[told].Note))
				told++
			}
		}
		select {
		case <-ctx.Done():
			c.screen.Draw(nil)
			first := "The restore goes on without this window. This shows it again:"
			if why != byNothing {
				text, then, command := c.blockedText(why, p.removing)
				c.screen.Note(termui.Warn, text, "")
				c.screen.Blank()
				first = "Make room first. Then this shows it again:"
				if why == bySettings {
					c.screen.Text(then)
					c.screen.Copy("", command)
					c.screen.Blank()
					first = "This shows the restore again:"
				}
			}
			c.goesOn(first)
			return errGoesOn
		case <-time.After(followPause):
		}
	}
}

func orDone(note string) string {
	if note == "" {
		return "done"
	}
	return note
}

func seenAt(run *backupwork.RestoreRun) string {
	if run == nil {
		return ""
	}
	return string(run.Step) + " " + ofText(run) + " " + run.Name
}

// blockedText says why the restore does not go on, and then what a command is for, if one
// helps.
func (c *restoreCommand) blockedText(why blocked, removing bool) (text, then, command string) {
	ends := c.stop || removing
	if why == bySettings {
		text = "The restore cannot go on because of the settings in " + installedSettings + ". It goes on by itself when they are right."
		if ends {
			text = "The restore cannot end because of the settings in " + installedSettings + ". When they are right, it ends by itself, and what it has made is removed."
		}
		return text, "The log says what is wrong:", restoreJournal
	}
	if ends {
		return "The disk of this server is full. When there is room, the restore ends by itself, and what it has made is removed.", "", ""
	}
	// On a full disk --stop cannot tell the job anything.
	return "The disk of this server is full. The restore goes on by itself when there is room.",
		"Make room first. Then this ends it and removes what it has made:", restoreAgain + " --stop"
}

func (c *restoreCommand) picture(rows []termui.Step, frame int, waits bool, why blocked, removing bool, took time.Duration) []string {
	hint := "You can close this window. The restore goes on."
	switch {
	case why != byNothing:
		hint = "You can close this window."
	case c.stop:
		hint = "The restore ends and removes what it has made."
	}
	below := []string{"", c.screen.Hint(hint, timeText(took))}
	if waits {
		below = append(append([]string{""}, c.screen.Said(termui.Warn, "Other work on this server has to end first, such as an installation or an update. Then the restore begins by itself.")...), below...)
	}
	if why != byNothing {
		text, then, command := c.blockedText(why, removing)
		said := append([]string{""}, c.screen.Said(termui.Warn, text)...)
		if then != "" {
			said = append(append(append(said, ""), c.screen.Lines(then)...), c.screen.Lines(command)...)
		}
		below = append(said, below...)
	}
	return c.screen.Steps(rows, frame, below...)
}

// goesOn names the commands for a restore that runs. first is the sentence before the one
// that shows it.
func (c *restoreCommand) goesOn(first string) {
	c.screen.Text(first)
	c.screen.Copy("", restoreAgain)
	c.screen.Blank()
	c.screen.Text("This ends it and removes what it has made:")
	c.screen.Copy("", restoreAgain+" --stop")
	c.screen.Blank()
}

/* ------------------------------------------------------------------ The end */

// end says how it went, and what is left to do.
func (c *restoreCommand) end(ctx context.Context, run *backupwork.RestoreRun, shown shownRestore) error {
	took := timeText(run.EndedAt.Sub(run.StartedAt))
	away := finallyAbsent(run.Databases)
	defer c.screen.Blank()
	if run.Failed != "" {
		return c.endBadly(ctx, run, shown, away, took)
	}
	names, missing := namesOf(away), []string{}
	for _, one := range run.Parts {
		missing = append(missing, partText(one))
	}
	left := leftCount(run)
	if left > 0 { // before the names, because a long list is cut at its end
		missing = append(missing, thingsText(left))
	}
	missing = append(missing, names...)
	switch {
	case len(shown.Only) == 0 && len(missing) == 0:
		c.screen.Note(termui.Good, "Everything is back", took)
	case len(shown.Only) == 0 && len(run.Parts) == 0 && left == 0 && !slices.ContainsFunc(away, func(g absent) bool { return g.failed != backupwork.FailedOutside }):
		c.screen.Note(termui.Good, "Everything in the file is back", took)
	case len(shown.Only) == 0:
		c.screen.Note(termui.Good, "Everything is back, except "+listText(missing), took)
	default:
		var back []string
		for _, one := range run.Databases {
			if one.Failed == "" {
				back = append(back, one.Name)
			}
		}
		if len(back) > 0 {
			c.screen.Note(termui.Good, listText(back)+(absent{names: back}).pick(" is", " are")+" back", took)
		}
	}
	c.screen.Blank()
	for _, one := range run.Parts {
		text := partText(one)
		c.screen.Note(termui.Warn, strings.ToUpper(text[:1])+text[1:]+" did not come along: "+whyPart(one)+".", "")
	}
	if len(run.Parts) > 0 {
		c.screen.Blank()
	}
	if len(shown.Only) == 0 {
		c.signIn(ctx, run, shown.Plan.PresentOwner)
		c.screen.Blank()
	}
	c.remarks(run)
	if len(away) > 0 {
		c.stayAway(ctx, shown.Plan, away, true)
		c.screen.Blank()
	}
	if slices.ContainsFunc(run.Databases, backupwork.Outcome.Waits) {
		c.screen.Text("The opened files stay here until " + dayText(run.EndedAt.Add(backupwork.EverythingLife)) + ".")
		c.screen.Blank()
	}
	if len(shown.Only) == 0 {
		c.screen.Fact("Still to do", "domain, access from other computers, API keys, second step,")
		c.screen.Fact("", "alerts, copies away from this server, times of the backups")
	}
	c.screen.Copy("Full log", restoreJournal)
	if slices.ContainsFunc(names, func(name string) bool { return !slices.Contains(shown.Skip, name) }) ||
		slices.ContainsFunc(run.Parts, func(one backupwork.Outcome) bool { return !announced(one) }) {
		return errTold
	}
	return nil
}

// remarks are about what came back in another way than it was.
func (c *restoreCommand) remarks(run *backupwork.RestoreRun) {
	var renewed, left []string
	count := leftCount(run)
	for _, one := range run.Databases {
		if one.Failed == "" && one.NewPassword {
			renewed = append(renewed, one.Name)
		}
	}
	for _, one := range run.LeftOut {
		text := leftText(one)
		if one.Database != "" {
			text += " in " + one.Database
		}
		left = append(left, text)
	}
	if len(renewed) > 0 {
		c.screen.Note(termui.Warn, namesText(renewed)+(absent{names: renewed}).pick(" has", " have")+" a new password. The console shows it, and your application needs it.", "")
	}
	if count > 0 {
		text := thingsText(count) + " were not restored: "
		if count == 1 {
			text = "One thing was not restored: "
		}
		if text += listOf(left, count, listMost) + "."; count > listMost {
			text += " The console names them all."
		}
		c.screen.Note(termui.Warn, text, "")
	}
	if len(renewed) > 0 || count > 0 {
		c.screen.Blank()
	}
}

// signIn shows the way into the console. present is the account that was here before.
func (c *restoreCommand) signIn(ctx context.Context, run *backupwork.RestoreRun, present string) {
	path, way, err := c.server.place()
	lost := partOf(run, backupwork.StepAccount)
	owned := lost == nil
	if err == nil && !owned {
		owned, err = c.server.owned(ctx)
	}
	link := ""
	// The link is as good as a password until the account exists.
	if err == nil && !owned && c.screen.Live() {
		link, err = c.server.link(ctx)
	}
	if err != nil || !owned && link == "" {
		c.screen.Text("This command shows the link that creates your account:")
		c.screen.Copy("", "sudo "+installedBinary+" setup-link")
		return
	}
	if way.forwardOnly {
		c.screen.Text("The console opens through SSH only. Run this on your own computer and leave it open:")
		c.screen.Copy("", way.forward)
		c.screen.Blank()
	}
	switch {
	case !owned:
		c.screen.Text("Create your account. The link works once, for the next 30 minutes:")
		c.screen.Copy("", link)
	case lost == nil:
		c.screen.Text("Sign in with the name and password of your old server:")
		c.screen.Copy("", way.origin)
	default:
		if lost.Failed == backupwork.FailedNotAllowed {
			present = lost.Detail
		}
		c.screen.Text("Sign in with the account " + strings.TrimSpace(present+" of this server") + ":")
		c.screen.Copy("", way.origin)
		c.screen.Blank()
		c.screen.Text("If you do not have its password, this command makes a new one:")
		c.screen.Copy("", newPasswordCommand(path))
	}
}

// stayAway says why databases are not here and which command brings them. was is true
// after a restore, and false when it is only asked for.
func (c *restoreCommand) stayAway(ctx context.Context, plan backupwork.Plan, groups []absent, was bool) {
	for _, g := range groups {
		text := " cannot come back yet: "
		if was {
			text = " did not come back: "
		} else if !g.canCome() {
			text = " cannot come back here: "
		}
		c.screen.Note(termui.Warn, namesText(g.names)+text+g.why()+".", "")
		if !g.canCome() {
			continue
		}
		label := "Add " + g.pick("it", "them")
		if c.installing(ctx, plan, g) {
			label = "Then add " + g.pick("it", "them")
		}
		c.screen.Copy(label, c.addCommand(g.names))
	}
}

// addCommand names the file again when what this command opened goes at its end. Without
// a name the newest one of the browser is taken, and all that is missing is added.
func (c *restoreCommand) addCommand(names []string) string {
	if c.opened && c.file == "" {
		return restoreAgain
	}
	return c.onlyCommand(c.sameFile(), names)
}

// sameFile is the word for the file in the next command. It is empty when that finds the
// file by itself: what is opened stays, or a browser sent it.
func (c *restoreCommand) sameFile() string {
	if !c.opened || c.file == "" {
		return ""
	}
	return shellName(c.file, c.screen.Shows)
}

// installing shows the one command for all missing extensions, and names those without a
// known package. Where the package lists did not answer it says that, and not that there is
// none. It reports whether something has to be installed first.
func (c *restoreCommand) installing(ctx context.Context, plan backupwork.Plan, g absent) bool {
	if len(g.extensions) == 0 {
		return false
	}
	command, unknown, unanswered := "", []string(nil), []string(nil)
	_ = c.while("Looking for the package", noNote, func() error {
		command, unknown, unanswered = c.server.install(ctx, g.extensions, majorOf(plan.Postgres.Here))
		return nil
	})
	if command != "" {
		label := "Install it"
		if len(g.extensions)-len(unknown)-len(unanswered) > 1 {
			label = "Install them"
		}
		c.screen.Copy(label, "sudo "+command)
	}
	if n := len(unknown); n > 0 {
		it := absent{names: unknown}.pick("it", "them")
		c.screen.Fact("By hand", listOf(unknown, n, n)+". Redgres knows no package for "+it+".")
	}
	if n := len(unanswered); n > 0 {
		still := absent{names: unanswered}.pick("it is", "they are")
		c.screen.Fact("Not known yet", listOf(unanswered, n, n)+". The package lists of this server did not answer. The next restore looks again if "+still+" still missing.")
	}
	return true
}

func (c *restoreCommand) endBadly(ctx context.Context, run *backupwork.RestoreRun, shown shownRestore, away []absent, took string) error {
	why := c.obstacle(run.Failed, run.Detail, run.NeedBytes, run.FreeBytes, shown.Plan).why()
	stopped := run.Failed == backupwork.FailedStopped
	none := noneBack(run, shown)
	switch {
	case stopped:
		c.screen.Note(termui.Bad, "The restore was stopped", took)
		away = nil
	case none:
		c.screen.Note(termui.Bad, "No database came back, so the restore stopped", took)
	default:
		c.screen.Note(termui.Bad, "The restore stopped", took)
		c.screen.Blank()
		c.screen.Text(why.text)
		for _, command := range why.commands {
			c.screen.Copy("", command)
		}
	}
	if !none { // what root left out has nothing to do with it
		away = slices.DeleteFunc(away, func(g absent) bool { return g.failed == backupwork.FailedNotStarted })
	}
	if len(away) > 0 {
		c.screen.Blank()
	}
	for _, g := range away {
		text := ": "
		if !none {
			text = " could not come back: "
		}
		c.screen.Note(termui.Warn, namesText(g.names)+text+g.why()+".", "")
		c.installing(ctx, shown.Plan, g)
	}
	c.screen.Blank()
	text, again := c.afterwards(run, shown, none)
	c.screen.Text(text)
	if again != "" {
		c.screen.Copy("", again)
	}
	c.screen.Blank()
	c.screen.Copy("Full log", restoreJournal)
	if stopped && c.stop {
		return nil
	}
	return errTold
}

// noneBack reports whether the restore ended because no database came back. The job ends
// it with the reason of one of them then, and each has one. Databases that were back and
// were taken away again, because of something else, have none.
func noneBack(run *backupwork.RestoreRun, shown shownRestore) bool {
	return len(run.Databases) >= len(shown.Plan.Databases) && slices.ContainsFunc(run.Databases, func(one backupwork.Outcome) bool {
		return one.Failed == run.Failed && one.Detail == run.Detail
	})
}

// afterwards says what is left on this server, and which command helps, if one does.
func (c *restoreCommand) afterwards(run *backupwork.RestoreRun, shown shownRestore, none bool) (text, command string) {
	later := len(shown.Only) > 0
	text = "What it had made was removed, and this server is empty again."
	if later {
		text = "What it had made was removed."
	}
	switch {
	case run.Failed == backupwork.FailedNotEmpty:
		return "Nothing was changed.", ""
	case run.Failed == backupwork.FailedNotAllowed && run.Detail != "":
		return "Nothing was changed. The same command shows that account and asks:", restoreAgain
	case none && !later && !slices.ContainsFunc(finallyAbsent(run.Databases), absent.canCome):
		// Nothing that changes here brings them back, but Redis, the users and the account can come.
		return text + " The same command can bring back the rest without " + absent{names: namesOf(finallyAbsent(run.Databases))}.pick("this database", "these databases") + ":", restoreAgain
	case !none && (run.Failed == backupwork.FailedDamaged || run.Failed == backupwork.FailedMajor):
		return text, "" // the same file ends the same way
	case run.Failed == backupwork.FailedMissing:
		file := ""
		if shown.File.Path != "" {
			file = shellName(shown.File.Path, c.screen.Shows)
		}
		return text + " This opens the file once more:", c.onlyCommand(file, shown.Only)
	case later:
		return text + " The same command tries it again:", c.onlyCommand("", shown.Only)
	}
	return text + " The same command starts it once more:", restoreAgain
}
