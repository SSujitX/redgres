package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/termui"
)

const (
	restoreUsage = "usage: redgres restore [FILE] [--only NAME] [--yes] | redgres restore --stop"

	passwordTries = 3
	// diskReserve stays free on the disk, as in the console: a full one would stop
	// PostgreSQL.
	diskReserve = 1 << 30
	// roomEvery is after how many bytes the room is looked at again.
	roomEvery = 4 << 20
)

// restoreCommand is `redgres restore` (ADR-025, points 20 to 24). It opens a backup
// that was taken away, shows what is in it and asks. The restore job does the work, so
// the terminal can be closed.
type restoreCommand struct {
	restoreOptions
	server restoreServer
	screen *termui.Screen
	// answers are the passwords when nobody can type, one on each line.
	answers *bufio.Reader

	folder *backupops.EverythingFolder // nil when this command does not hold it
	// opened says that the opened files are from this command and nobody ordered yet.
	opened bool
}

type restoreOptions struct {
	file      string
	only      []string
	yes, stop bool
}

// shownRestore is what the command keeps for the next window.
type shownRestore struct {
	ID      string          `json:"id"` // of the order
	Plan    backupwork.Plan `json:"plan"`
	Only    []string        `json:"only,omitempty"`
	Skip    []string        `json:"skip,omitempty"`
	Account string          `json:"account,omitempty"` // that comes along
}

var (
	// errTold says that the screen has the reason already.
	errTold = errors.New("not everything came back")
	// errCancelled is an answer.
	errCancelled = errors.New("the owner chose to change nothing")
	errNoRoom    = errors.New("the disk is almost full")
)

func parseRestore(args []string) (o restoreOptions, err error) {
	flags := flag.NewFlagSet("restore", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&o.yes, "yes", false, "")
	flags.BoolVar(&o.stop, "stop", false, "")
	flags.Func("only", "", func(name string) error {
		if !backupwork.ValidName(name) {
			return errors.New("not the name of a database")
		}
		if !slices.Contains(o.only, name) {
			o.only = append(o.only, name)
		}
		return nil
	})
	// Options can stand before the file and behind it.
	for {
		if flags.Parse(args) != nil {
			return o, errors.New(restoreUsage)
		}
		if flags.NArg() == 0 {
			break
		}
		if o.file != "" || flags.Arg(0) == "" {
			return o, errors.New(restoreUsage)
		}
		o.file, args = flags.Arg(0), flags.Args()[1:]
	}
	if o.stop && (o.file != "" || o.yes || len(o.only) > 0) {
		return o, errors.New(restoreUsage)
	}
	return o, nil
}

// runRestore returns the exit code.
func runRestore(args []string) int {
	options, err := parseRestore(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "redgres restore needs root: put sudo in front")
		return 1
	}
	// A closed window ends the command as Ctrl+C does. A pipe that nobody reads would
	// kill it, and leave the opened files behind.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE)
	defer stop()
	screen := termui.Open(os.Stdin, os.Stdout, os.Getenv)
	defer screen.Close()
	c := restoreCommand{restoreOptions: options, server: thisServer(), screen: screen, answers: bufio.NewReader(io.LimitReader(os.Stdin, 2*maxPasswordLine))}
	return c.run(ctx)
}

func (c *restoreCommand) run(ctx context.Context) int {
	c.screen.Title("Redgres restore", c.server.title)
	err := c.restore(ctx)
	defer c.letGo()
	if c.opened {
		if err := c.folder.RemoveFiles(); err != nil {
			c.screen.Note(termui.Bad, "The opened files could not be removed. This command does it:", "")
			c.screen.Copy("", "sudo rm -r "+backupwork.FilesDir)
		}
	}
	var no *refused
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errTold):
		return 1
	case errors.Is(err, errGoesOn):
		return 130
	case errors.Is(err, errCancelled), errors.Is(err, context.Canceled), errors.Is(err, termui.ErrGone):
		c.screen.Text("Nothing was changed.")
		c.screen.Blank()
		return 130
	case errors.As(err, &no):
		c.refuse(no)
	default:
		c.screen.Note(termui.Bad, "This did not work: "+err.Error(), "")
	}
	c.screen.Blank()
	return 1
}

func (c *restoreCommand) refuse(no *refused) {
	c.screen.Note(termui.Bad, no.text, "")
	for _, command := range no.commands {
		c.screen.Blank()
		c.screen.Copy("", command)
	}
}

func (c *restoreCommand) letGo() {
	if c.folder != nil {
		c.folder.Close()
		c.folder = nil
	}
}

// restore finds out what is asked for: to show the one that runs or that is just over,
// to go on with the files of one, or to begin with a new file.
func (c *restoreCommand) restore(ctx context.Context) error {
	if err := c.server.ready(); err != nil {
		return err
	}
	folder, err := backupops.OpenEverything(c.server.folder)
	if errors.Is(err, backupops.ErrOtherWindow) {
		return &refused{text: "This command is open in another window already. Go on there, or press Ctrl+C in it first."}
	}
	if err != nil {
		return err
	}
	c.folder = folder
	last, err := backupops.ReadEverythingRun(c.server.record)
	if err != nil {
		return err
	}
	order, err := folder.Order()
	if err != nil {
		return err
	}
	var running string
	switch {
	case order != nil:
		running = order.ID
	case last != nil && last.EndedAt == nil:
		running = last.ID
	}
	if c.stop {
		if running == "" {
			return &refused{text: "No restore is running here."}
		}
		if err := folder.StopOrder(running); err != nil {
			return err
		}
	}
	var shown shownRestore
	if folder.Kept(&shown) != nil {
		shown = shownRestore{} // it only says less then
	}
	if running != "" {
		if shown.ID != running {
			shown = shownRestore{ID: running}
		}
		c.letGo()
		c.introduce(shown)
		_ = c.server.start(ctx) // nothing happens when it works
		return c.follow(ctx, shown)
	}

	contents, err := folder.Files()
	if err != nil {
		contents = nil // they are made anew
	}
	recent := last != nil && time.Since(*last.EndedAt) < backupwork.EverythingLife
	if recent && shown.ID != last.ID {
		shown = shownRestore{ID: last.ID}
	}
	if c.file == "" && len(c.only) > 0 {
		if contents == nil {
			return &refused{"The opened files are not here any more. Name the file once more:", []string{restoreAgain + " FILE" + strings.TrimPrefix(c.onlyCommand(c.only), restoreAgain)}}
		}
		return c.bring(ctx, last)
	}
	var file *backupops.LockedFile
	var missing error
	if c.file != "" {
		file, missing = backupops.OpenLockedFile(c.file)
	} else {
		file, missing = c.server.incoming()
	}
	if file != nil {
		defer file.Close()
	}
	// A file that came since then is what the owner wants to bring back.
	if c.file == "" && recent && (file == nil || file.At.Before(last.StartedAt)) {
		if last.Failed == "" {
			c.letGo()
			c.introduce(shown)
			return c.end(ctx, last, shown)
		}
		if contents != nil {
			c.screen.Text("The last restore stopped, and nothing of it is left on this server. This starts it once more, from the same file.")
			c.screen.Blank()
			return c.bring(ctx, last)
		}
	}
	if missing != nil {
		return c.noFile(missing)
	}
	if err := c.open(ctx, file); err != nil {
		return err
	}
	return c.bring(ctx, last)
}

// introduce says which restore this is.
func (c *restoreCommand) introduce(shown shownRestore) {
	if !shown.Plan.MadeAt.IsZero() {
		c.facts(shown.Plan, len(shown.Only) > 0)
		c.screen.Blank()
	}
}

func (c *restoreCommand) noFile(err error) error {
	var coming *backupops.OnItsWay
	switch {
	case errors.As(err, &coming):
		here := ""
		if coming.Bytes > 0 {
			here = ": " + sizeText(coming.Here) + " of " + sizeText(coming.Bytes) + " are here"
		}
		return &refused{text: "The file is still on its way" + here + ". Run this command again when the browser says that it is complete."}
	case errors.Is(err, fs.ErrNotExist) && c.file != "":
		return &refused{text: "There is no file " + c.file + "."}
	case errors.Is(err, fs.ErrNotExist):
		return &refused{"There is no backup file here. Choose it in the browser, or name it:", []string{restoreAgain + " FILE"}}
	case errors.Is(err, backupops.ErrNotFile):
		return &refused{text: cmp.Or(c.file, "What the browser sent") + " is not a plain file. A link or a folder cannot be restored."}
	}
	return err
}

/* ------------------------------------------------------------ Open the file */

// while shows one line with a sign that turns until work has ended.
func (c *restoreCommand) while(name string, note func() string, work func() error) error {
	return c.screen.While(func(frame int) []string {
		return c.screen.Steps([]termui.Step{{State: termui.Works, Name: name, Note: note()}}, frame)
	}, work)
}

func noNote() string { return "" }

// canDecide refuses early where nobody can answer the question at the end.
func (c *restoreCommand) canDecide() error {
	if c.yes || c.screen.Asks() {
		return nil
	}
	return &refused{text: "There is no terminal here to choose in. With --yes the command does what it shows, without a question."}
}

// secret asks for a password, or takes the next line of standard input.
func (c *restoreCommand) secret(ctx context.Context, name string, said func() []string) (string, error) {
	if c.screen.Types() {
		return c.screen.Secret(ctx, name, said)
	}
	line, err := c.answers.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// open checks the password and unlocks the file into the folder of root.
func (c *restoreCommand) open(ctx context.Context, file *backupops.LockedFile) error {
	if err := c.canDecide(); err != nil {
		return err
	}
	c.screen.Fact("File", cmp.Or(file.Name, "from your browser")+", "+sizeText(file.Bytes))
	if file.Older > 0 {
		c.screen.Fact("", "the newest of "+numberText(int64(file.Older)+1)+" that are here")
	}
	c.screen.Blank()
	reader, err := c.unlock(ctx, file)
	if err != nil {
		return err
	}
	var need int64
	for _, f := range reader.Contents().Files {
		need += f.Bytes
	}
	free, err := c.folder.Room()
	if err != nil {
		return err
	}
	if free < need+diskReserve {
		return obstacle{failed: backupwork.FailedNoSpace, need: need + diskReserve, free: free}.why()
	}
	c.opened = true
	files, err := c.folder.NewFiles()
	if err != nil {
		return err
	}
	defer files.Close()

	var done atomic.Int64
	err = c.while("Checking the file", func() string { return fmt.Sprintf("%d%%", done.Load()*100/max(need, 1)) }, func() error {
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		next := int64(roomEvery)
		err := reader.Extract(ctx, files, func(n int64) {
			done.Store(n)
			if n < next {
				return
			}
			next = n + roomEvery
			if free, err := c.folder.Room(); err == nil && free < diskReserve {
				cancel(errNoRoom)
			}
		})
		if err != nil && ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return err
	})
	switch {
	case errors.Is(err, errNoRoom), errors.Is(err, syscall.ENOSPC):
		return obstacle{failed: backupwork.FailedNoSpace}.why() // something else took it meanwhile
	case errors.Is(err, backupfile.ErrDamaged):
		return &refused{text: "The file is damaged. Send it again."}
	case err != nil:
		return err
	}
	c.screen.Note(termui.Good, "The password is right, and the file is complete.", "")
	c.screen.Blank()
	return nil
}

func (c *restoreCommand) unlock(ctx context.Context, file *backupops.LockedFile) (*backupfile.Reader, error) {
	// What is no backup is said before somebody looks for its password.
	_, err := backupfile.Open(file, file.Bytes, "")
	var said func() []string
	for try := 1; errors.Is(err, backupfile.ErrPassword); try++ {
		if try > passwordTries || try > 1 && !c.screen.Types() {
			return nil, &refused{text: "This password does not open the file."}
		}
		password, askErr := c.secret(ctx, "Password of the file", said)
		if askErr != nil {
			return nil, askErr
		}
		if password == "" && !c.screen.Types() {
			return nil, &refused{text: "There is no terminal to type the password of the file in. It can come as the first line of standard input."}
		}
		var reader *backupfile.Reader
		err = c.while("Opening the file", noNote, func() (err error) {
			reader, err = backupfile.Open(file, file.Bytes, password)
			return err
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			return reader, nil
		}
		said = func() []string { return c.screen.Said(termui.Bad, "This password does not open the file.") }
	}
	switch {
	case errors.Is(err, backupfile.ErrNotBackup):
		err = &refused{text: "This is not a backup file of Redgres."}
	case errors.Is(err, backupfile.ErrDamaged):
		err = &refused{text: "The file is cut off, or it was changed on its way. Send it again."}
	case errors.Is(err, backupfile.ErrNewer):
		err = obstacle{failed: backupwork.FailedNewerRedgres}.why()
	}
	return nil, err
}

/* -------------------------------------------------------- Show it, and ask */

// bring shows what the opened files would do here, and orders it.
func (c *restoreCommand) bring(ctx context.Context, last *backupwork.RestoreRun) error {
	if err := c.canDecide(); err != nil {
		return err
	}
	var plan *backupwork.Plan
	err := c.while("Looking at this server", noNote, func() (err error) {
		plan, err = c.server.plan(ctx)
		return err
	})
	if err != nil {
		return err
	}
	if plan.Refused != "" {
		return c.obstacle(plan.Refused, plan.Detail, plan.NeedBytes, plan.FreeBytes, *plan).why()
	}
	order := backupwork.Order{Backup: plan.Backup}
	if plan.Restored || len(c.only) > 0 {
		if order.Only, err = c.later(ctx, plan); err != nil {
			return err
		}
	}
	c.facts(*plan, len(order.Only) > 0)
	c.screen.Blank()
	c.warn(*plan, order.Only)
	if err := c.extensions(ctx, plan, &order); err != nil {
		return err
	}
	if len(order.Only) == 0 {
		if err := c.account(ctx, plan, &order); err != nil {
			return err
		}
	}
	if err := c.decide(ctx, plan, last, &order); err != nil {
		return err
	}
	return c.begin(ctx, plan, order)
}

func (c *restoreCommand) obstacle(failed, detail string, need, free int64, plan backupwork.Plan) obstacle {
	return obstacle{failed: failed, detail: detail, need: need, free: free, redgres: plan.Redgres, major: plan.Postgres, update: c.server.update}
}

// later finds the databases that can be added to what came back from the same file. It
// takes nothing that stands in the way for granted: root named them.
func (c *restoreCommand) later(ctx context.Context, plan *backupwork.Plan) (names []string, err error) {
	if !plan.Restored {
		return nil, &refused{"This file was not restored here yet, and single databases are added after that. This restores all of it:", []string{restoreAgain}}
	}
	if len(c.only) == 0 {
		var missing []backupwork.PlannedDatabase
		for _, d := range plan.Databases {
			if d.Failed == "" {
				names = append(names, d.Name)
			} else if d.Failed != backupwork.FailedName {
				missing = append(missing, d)
			}
		}
		switch {
		case len(names) > 0:
			c.screen.Text("This file was restored here already. This adds what is missing.")
			c.screen.Blank()
			return names, nil
		case len(missing) == 0:
			return nil, &refused{text: "Everything in this file is on this server already."}
		}
		c.stayAway(ctx, *plan, plannedAbsent(missing), false)
		return nil, errTold
	}
	var no []backupwork.PlannedDatabase
	for _, name := range c.only {
		i := slices.IndexFunc(plan.Databases, func(d backupwork.PlannedDatabase) bool { return d.Name == name })
		if i < 0 {
			return nil, &refused{text: "The file has no database " + name + "."}
		}
		if plan.Databases[i].Failed != "" {
			no = append(no, plan.Databases[i])
		}
	}
	if len(no) > 0 {
		c.stayAway(ctx, *plan, plannedAbsent(no), false)
		return nil, errTold
	}
	return c.only, nil
}

// facts are the lines that somebody decides by.
func (c *restoreCommand) facts(plan backupwork.Plan, later bool) {
	from := dayText(plan.MadeAt)
	if plan.Host != "" {
		from = plan.Host + ", " + from
	}
	c.screen.Fact("From", from)
	if later {
		return
	}
	redis := "an empty Redis"
	if plan.RedisKeys > 0 {
		redis = "Redis with " + countText(plan.RedisKeys, "key")
	}
	if plan.RedisUsers > 0 {
		redis += " and " + countText(int64(plan.RedisUsers), "user")
	}
	c.screen.Fact("Contains", countText(int64(len(plan.Databases)), "database")+", "+countText(int64(plan.Users), "user")+", "+redis)
	c.screen.Fact("PostgreSQL", plan.Postgres.File+" in the file, "+plan.Postgres.Here+" here")
	change := ""
	if plan.RedisChanges {
		change = ", is changed to 8.8"
	}
	c.screen.Fact("Redis", plan.Redis.File+" in the file, "+plan.Redis.Here+" here"+change)
	c.screen.Fact("Room", roomText(plan.NeedBytes, plan.FreeBytes))
}

// warn names what does not come back, and what nobody has tried.
func (c *restoreCommand) warn(plan backupwork.Plan, only []string) {
	if len(only) > 0 {
		for _, d := range plan.Databases {
			if slices.Contains(only, d.Name) {
				c.screen.Fact("Database", d.Name+", "+sizeText(d.Bytes))
			}
		}
		c.screen.Fact("Room", roomText(plan.NeedBytes, plan.FreeBytes))
		c.screen.Blank()
		return
	}
	groups := plannedAbsent(plan.Databases)
	for i, g := range groups {
		text := listText(g.names) + " cannot come back here: " + g.why() + "."
		if g.canCome() {
			text = listText(g.names) + " cannot come back yet: " + g.why() + ". You can add " + g.pick("it", "them") + " later."
		}
		if i == len(groups)-1 && len(namesOf(groups)) < len(plan.Databases) {
			text += " All others are restored."
		}
		c.screen.Note(termui.Warn, text, "")
	}
	var untested []string
	for _, d := range plan.Databases {
		if d.Untested && d.Failed == "" {
			untested = append(untested, d.Name)
		}
	}
	switch {
	case plan.Tested == "not_tested":
		c.screen.Note(termui.Warn, "The old server did not test whether this backup can be restored.", "")
	case len(untested) > 0:
		c.screen.Note(termui.Warn, "The restore test on the old server failed for "+listText(untested)+". It is tried here all the same.", "")
	}
	if len(groups) > 0 || plan.Tested == "not_tested" || len(untested) > 0 {
		c.screen.Blank()
	}
}

// extensions asks about each one that only a superuser can make.
func (c *restoreCommand) extensions(ctx context.Context, plan *backupwork.Plan, order *backupwork.Order) error {
	users := map[string][]string{}
	var names []string
	for _, d := range plan.Databases {
		if d.Failed != "" || len(order.Only) > 0 && !slices.Contains(order.Only, d.Name) {
			continue
		}
		for _, name := range d.Approve {
			if users[name] == nil {
				names = append(names, name)
			}
			users[name] = append(users[name], d.Name)
		}
	}
	all, err := c.allExtensions(ctx, names, users)
	if err != nil {
		return err
	}
	left := map[string]bool{}
	for i, name := range names {
		at := 0
		if !all {
			need := listText(users[name]) + " " + (absent{names: users[name]}).pick("needs", "need") + " the extension " + name + ". Its code can do anything on this server. Use it only when you know it."
			at, err = c.screen.Choose(ctx, name, []termui.Choice{{Text: "Use it"}, {Text: "Leave it out", Note: "and " + listText(users[name]) + " too"}}, func() (said []string) {
				if i > 0 {
					said = []string{""}
				}
				return append(append(said, c.screen.Said(termui.Warn, need)...), "")
			})
			if err != nil {
				return err
			}
		}
		if at == 0 {
			order.Extensions = append(order.Extensions, name)
			c.screen.Fact("Extension", name+" is used, for "+listText(users[name]))
			continue
		}
		for _, database := range users[name] {
			left[database] = true
		}
		c.screen.Fact("Left out", listText(users[name])+", because of "+name)
	}
	if len(names) > 0 {
		c.screen.Blank()
	}
	if len(order.Only) > 0 {
		if order.Only = slices.DeleteFunc(slices.Clone(order.Only), func(name string) bool { return left[name] }); len(order.Only) == 0 {
			return errCancelled
		}
		return nil
	}
	for _, d := range plan.Databases {
		if d.Failed != "" || left[d.Name] {
			order.Skip = append(order.Skip, d.Name)
		}
	}
	return nil
}

// allExtensions shows them together and asks once, because one after the other is a long
// way when there are several.
func (c *restoreCommand) allExtensions(ctx context.Context, names []string, users map[string][]string) (bool, error) {
	need := "The databases need extensions whose code can do anything on this server."
	switch {
	case len(names) == 0:
		return false, nil
	case c.yes:
		c.screen.Note(termui.Warn, need, "")
		return true, nil
	case len(names) == 1:
		return false, nil
	}
	at, err := c.screen.Choose(ctx, "Extensions", []termui.Choice{{Text: "Use all of them"}, {Text: "Ask for each one"}}, func() []string {
		lines := append(c.screen.Said(termui.Warn, need+" Use only those that you know:"), "")
		for _, name := range names {
			lines = append(lines, c.screen.Said(termui.Plain, name+", for "+listText(users[name]))...)
		}
		return append(lines, "")
	})
	return at == 0, err
}

// account finds out whether the account of the old server comes along: whoever knows
// its password is its owner.
func (c *restoreCommand) account(ctx context.Context, plan *backupwork.Plan, order *backupwork.Order) error {
	otherwise := "a new one, with a link at the end"
	enter := "Enter alone makes a new account at the end."
	if plan.PresentOwner != "" {
		otherwise = plan.PresentOwner + " of this server stays"
		enter = "Enter alone keeps the account " + plan.PresentOwner + " of this server."
	}
	if plan.OldOwner == "" {
		c.screen.Fact("Your account", otherwise)
		c.screen.Blank()
		return nil
	}
	owner, err := c.server.oldOwner(ctx)
	if err != nil {
		return err
	}
	explain := func() []string {
		return append(c.screen.Lines("Your account "+plan.OldOwner+" comes along when you type its password. "+enter), "")
	}
	said := explain
	fits := false
	for try := 1; owner != nil && !fits && try <= passwordTries; try++ {
		password, err := c.secret(ctx, "Password of "+plan.OldOwner+" on the old server", said)
		if err != nil {
			return err
		}
		if password == "" {
			break
		}
		err = c.while("Checking the password", noNote, func() error { return auth.Verify(owner.Hash, password) })
		debug.FreeOSMemory() // each try takes 64 MiB and more
		if err != nil && !errors.Is(err, auth.ErrMismatchedHash) {
			return err
		}
		fits = err == nil
		if !fits && !c.screen.Types() {
			return &refused{text: "The second line of standard input is not the password of " + plan.OldOwner + " on the old server."}
		}
		said = func() []string {
			return append(c.screen.Said(termui.Bad, "This is not the password of "+plan.OldOwner+"."), explain()...)
		}
		if !fits && try == passwordTries {
			c.screen.Note(termui.Warn, "The password of "+plan.OldOwner+" did not fit.", "")
		}
	}
	if !fits {
		c.screen.Fact("Your account", otherwise)
		c.screen.Blank()
		return nil
	}
	order.Owner, order.ReplaceOwner = owner, plan.PresentOwner
	c.screen.Fact("Your account", plan.OldOwner+" comes along, with its password")
	if plan.PresentOwner != "" {
		c.screen.Note(termui.Warn, "It takes the place of the account "+plan.PresentOwner+" of this server.", "")
	}
	c.screen.Blank()
	return nil
}

// decide asks the last question.
func (c *restoreCommand) decide(ctx context.Context, plan *backupwork.Plan, last *backupwork.RestoreRun, order *backupwork.Order) error {
	// When no database came back the last time, one of them can be what is wrong.
	var again []string
	if last != nil && last.Failed != "" && last.Backup == plan.Backup && len(order.Only) == 0 {
		for _, one := range last.Databases {
			if one.Failed != "" && !slices.Contains(order.Skip, one.Name) {
				again = append(again, one.Name)
			}
		}
	}
	if c.yes {
		return nil
	}
	choices := []termui.Choice{{Text: "Restore now"}}
	if len(again) > 0 {
		choices = append(choices, termui.Choice{Text: "Restore without " + listText(again), Note: "it failed the last time"})
	}
	choices = append(choices, termui.Choice{Text: "Cancel", Note: "nothing is changed"})
	at, err := c.screen.Choose(ctx, "Restore", choices, nil)
	switch {
	case err != nil:
		return err
	case at == len(choices)-1:
		return errCancelled
	case at == 1:
		order.Skip = append(order.Skip, again...)
	}
	return nil
}

// begin hands the opened files to the job.
func (c *restoreCommand) begin(ctx context.Context, plan *backupwork.Plan, order backupwork.Order) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var id [16]byte
	_, _ = rand.Read(id[:]) // never fails
	order.ID, order.At = hex.EncodeToString(id[:]), time.Now().UTC()
	shown := shownRestore{ID: order.ID, Plan: *plan, Only: order.Only, Skip: order.Skip}
	if order.Owner != nil {
		shown.Account = order.Owner.Name
	}
	if err := c.folder.Keep(shown); err != nil {
		return err
	}
	if err := c.folder.WriteOrder(order); err != nil {
		return err
	}
	// From here on the files belong to the job, and only it ends the restore.
	ours := c.opened
	c.opened = false
	if err := c.server.start(context.WithoutCancel(ctx)); err != nil && !c.server.works(context.WithoutCancel(ctx)) {
		if err := c.folder.TakeBackOrder(); err != nil {
			return err
		}
		c.opened = ours
		return &refused{"The restore could not be started: " + err.Error() + ". Nothing was changed.", []string{restoreJournal}}
	}
	c.letGo()
	return c.follow(ctx, shown)
}
