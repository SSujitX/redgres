package copies

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/roothelper"
)

const (
	mostCalls = 16
	// handshake is how long a caller may take to say what it wants.
	handshake = 10 * time.Second
	// recordStep is how often the record says how much has gone.
	recordStep = 2 * time.Second
	// clockStep is how far ahead the date of a backup may be, because the clock was set back a
	// little meanwhile.
	clockStep = 5 * time.Minute
)

// again is how long the helper waits before it tries a whole copy once more. The parts of
// one have been tried several times by then.
var again = []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// Server is the helper. It sends one copy at a time.
type Server struct {
	// Dir has the settings and Record says what became of the copies.
	Dir, Record string
	// Catalog is the folder of the backups, and VaultKey the key that a copy needs.
	Catalog  func() (string, error)
	VaultKey func() ([]byte, error)
	// Sender marks the copies of this server.
	Sender string
	// Log goes to the journal. Nothing secret is written to it.
	Log *slog.Logger
	// Check looks at who calls, Allowed at each file of a backup, and HandedOver at its
	// folder. Tests replace them.
	Check      func(*net.UnixConn) error
	Allowed    func(fs.FileInfo) error
	HandedOver func(fs.FileInfo) error
	// Options are for tests: the addresses that root allows come from Dir.
	Options copystore.Options

	open     func(ctx context.Context, dir string, place copystore.Place, options copystore.Options) (copystore.Store, error)
	idleExit time.Duration
	pauses   []time.Duration
	now      func() time.Time
	boot     string

	choosing sync.Mutex // one change of the settings or the password at a time
	calls    chan struct{}
	wake     chan struct{}

	mu     sync.Mutex
	state  *backupwork.Copies // what the record says; nil without copies
	next   *job
	sentID string // the backup that is on its way
	stop   context.CancelFunc
	turn   int // counts the settings, so that a copy for older ones says nothing any more
	busy   int
	idle   time.Time
}

// job is a backup that has to be sent.
type job struct {
	backup string // empty for the newest
	asked  bool   // by the owner, for this one
	force  bool   // also when it is there already: it is locked with another password now
	newer  bool   // or an automatic one that was made since: the helper was stopped meanwhile
	at     time.Time
	tries  int
}

// NewServer is the helper of the installed Redgres.
func NewServer(log *slog.Logger) *Server {
	boot, _ := hoststats.Boot()
	return &Server{
		Dir: DefaultDir, Record: backupwork.CopiesFile, Catalog: InstalledCatalog, VaultKey: InstalledVaultKey, Sender: Sender(machineID), Log: log,
		Check: roothelper.CheckCaller, Allowed: OfTheConsole, HandedOver: HandedOver,
		open: OpenPlace, idleExit: time.Minute, pauses: again, now: time.Now, boot: boot,
	}
}

func (h *Server) passwords() hostterm.Passwords { return hostterm.Passwords{Dir: h.Dir} }

// Serve answers until ctx ends, or until there has been nothing to do for a while: systemd
// starts the helper again with the next connection.
func (h *Server) Serve(ctx context.Context, listener *net.UnixListener) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	h.calls, h.wake, h.idle = make(chan struct{}, mostCalls), make(chan struct{}, 1), h.now()
	h.resume()

	var tasks sync.WaitGroup
	tasks.Go(func() { h.sending(ctx) })
	tasks.Go(func() {
		defer listener.Close()
		tick := time.NewTicker(max(h.idleExit/20, 10*time.Millisecond))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if h.done() {
					stop()
				}
			}
		}
	})

	var failed error
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() == nil {
				failed = err
				stop()
			}
			break
		}
		select {
		case h.calls <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		h.count(1)
		tasks.Go(func() {
			defer func() { <-h.calls; h.count(-1) }()
			defer conn.Close()
			// Ends the calls that wait, when the helper is stopped.
			defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now().Add(time.Second)) })()
			h.handle(ctx, conn)
		})
	}
	tasks.Wait()
	return failed
}

func (h *Server) count(calls int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.busy += calls
	h.idle = h.now()
}

// done reports whether the helper can go: nobody calls, and nothing is on its way or
// waits to be tried again.
func (h *Server) done() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.busy == 0 && h.next == nil && h.sentID == "" && h.now().Sub(h.idle) >= h.idleExit
}

// resume reads the record of before. What was under way then was ended by a stop of the
// helper or of the server.
func (h *Server) resume() {
	settings, err := Load(h.Dir)
	if errors.Is(err, ErrOff) {
		if err := remove(h.Record); err != nil {
			h.Log.Error("the record of the copies stays", slog.String("error", err.Error()))
		}
		return
	}
	if err != nil {
		h.Log.Error("copies", slog.String("error", err.Error()))
		return
	}
	state := described(settings)
	if before, err := ReadRecord(h.Record); err == nil {
		state.Last, state.Good, state.Tested, state.NotDeleted, state.BootID = before.Last, before.Good, before.Tested, before.NotDeleted, before.BootID
	} else if !errors.Is(err, fs.ErrNotExist) {
		h.Log.Error("the record of the copies cannot be read", slog.String("error", err.Error()))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state = &state
	last := state.Last
	if last == nil { // nothing has gone to this place yet, and perhaps the owner had just chosen it
		h.next = &job{at: h.now()}
		return
	}
	if last.EndedAt == nil {
		last.Tries = min(last.Tries, len(h.pauses)) // also the last try goes once more: the place did not refuse it
		if state.BootID != h.boot {
			last.Tries = 1 // the server went down, which says nothing against the place or the backup
		}
		h.failed(last, backupwork.CopyInterrupted, "", true)
		h.write()
	}
	if last.Again != nil {
		h.next = &job{backup: last.Backup, asked: true, force: relocks(last), newer: true, at: *last.Again, tries: last.Tries}
	}
}

// relocks reports whether a copy with a new password is still to come. Until it is there, only
// one that opens with the password of before is at the place.
func relocks(last *backupwork.SentCopy) bool {
	return last != nil && last.Relock && (last.EndedAt == nil || last.Failed != "" || last.Again != nil)
}

// described is a record without anything that happened yet.
func described(s Settings) backupwork.Copies {
	return backupwork.Copies{
		Kind: s.Place.Kind, Address: s.Place.Address, Folder: s.Place.Folder, Region: s.Place.Region, Bucket: s.Place.Bucket,
		User: s.Place.User, SignIn: s.Place.SignIn, HostKey: s.Place.HostKey, KeepDays: s.KeepDays, AfterOwn: s.AfterOwn, Since: s.Since,
	}
}

func (h *Server) handle(ctx context.Context, conn *net.UnixConn) {
	if err := h.Check(conn); err != nil {
		h.Log.Warn("caller refused", slog.String("error", err.Error()))
		return
	}
	_ = conn.SetDeadline(time.Now().Add(handshake))
	var req request
	if err := roothelper.ReadRequest(bufio.NewReader(conn), &req); err != nil {
		_ = roothelper.WriteLine(conn, answer{Refused: refusedRequest})
		return
	}
	_ = conn.SetDeadline(time.Now().Add(callTime))
	ctx, cancel := context.WithTimeout(ctx, callTime)
	defer cancel()
	reply, err := h.answer(ctx, req)
	if err != nil {
		known := false
		if reply, known = refusal(err); !known {
			h.Log.Error("copies", slog.String("op", req.Op), reason(err))
		}
		h.note(req, "refused", slog.String("reason", reply.Refused), slog.String("code", reply.Code))
	}
	_ = roothelper.WriteLine(conn, reply)
}

func (h *Server) answer(ctx context.Context, req request) (answer, error) {
	switch req.Op {
	case opKey:
		h.choosing.Lock()
		defer h.choosing.Unlock()
		_, public, err := Key(h.Dir)
		return answer{Key: public}, err
	case opTest:
		if req.Choice == nil {
			return answer{Refused: refusedRequest}, nil
		}
		settings, err := h.complete(*req.Choice, false)
		if err != nil {
			return answer{}, err
		}
		return answer{}, h.test(ctx, settings)
	case opSave:
		if req.Choice == nil {
			return answer{Refused: refusedRequest}, nil
		}
		return answer{}, h.save(ctx, req)
	case opOff:
		return answer{}, h.off(req)
	case opSend:
		if req.Backup != "" && !backupwork.ValidID(req.Backup) {
			return answer{Refused: refusedRequest}, nil
		}
		return answer{}, h.queue(req.Backup)
	case opWake:
		return answer{}, nil
	case opPassword:
		return answer{}, h.changePassword(req)
	}
	return answer{Refused: refusedRequest}, nil
}

// complete checks what the owner typed. Of the settings before, an empty secret is taken
// over, but only for the same place: with another address it would go to somebody else.
func (h *Server) complete(choice Choice, whole bool) (Settings, error) {
	h.choosing.Lock()
	defer h.choosing.Unlock()
	before, err := Load(h.Dir)
	if err != nil && !errors.Is(err, ErrOff) {
		h.Log.Error("copies", slog.String("error", err.Error())) // they are chosen anew
	}
	s := Settings{Version: 1, Place: choice.Place.Tidy(), FilePassword: choice.FilePassword, KeepDays: choice.KeepDays, AfterOwn: choice.AfterOwn, Since: h.now().UTC()}
	if err == nil {
		if s.Place.KeyID == "" && s.Place.Secret == "" {
			s.Place.KeyID = before.Place.KeyID
		}
		if s.Place.Secret == "" && s.Place.Same(before.Place) {
			s.Place.Secret = before.Place.Secret
		}
		if s.FilePassword == "" {
			s.FilePassword = before.FilePassword
		}
	}
	if field := s.Place.Invalid(); field != "" {
		return s, ChoiceError{field}
	}
	if s.KeepDays < 0 || s.KeepDays > backupwork.MaxCopyDays {
		return s, ChoiceError{"keep_days"}
	}
	if whole && !backupfile.ValidPassword(s.FilePassword) {
		return s, ChoiceError{"file_password"}
	}
	if s.Place.Kind == copystore.KindSFTP && s.Place.SignIn == copystore.SignInKey {
		if s.Place.PrivateKey, _, err = Key(h.Dir); err != nil {
			return s, err
		}
	}
	return s, nil
}

func (h *Server) test(ctx context.Context, s Settings) error {
	ctx, cancel := context.WithTimeout(ctx, tryTime)
	defer cancel()
	options := h.Options
	options.Quick = true
	store, err := h.open(ctx, h.Dir, s.Place, options)
	if err == nil {
		err = errors.Join(Test(ctx, store, h.Sender, s.KeepDays > 0), ignored(store.Close()))
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &copystore.Error{Code: copystore.NoConnection}
	}
	if err != nil {
		h.Log.Info("a place for copies did not pass its test", reason(err))
	}
	return err
}

// ignored is for the end of a connection that has done its work.
func ignored(error) error { return nil }

// save checks the owner password against a hash that only root can read. The console can
// rewrite its own, and must not be able to lead the copies of the owner elsewhere. The
// first time there is no hash yet: then nothing is taken away from anybody.
func (h *Server) save(ctx context.Context, req request) error {
	first, err := h.checkPassword(req.Password)
	if err != nil {
		return err
	}
	settings, err := h.complete(*req.Choice, true)
	if err != nil {
		return err
	}
	if err := h.test(ctx, settings); err != nil {
		return err
	}
	h.choosing.Lock()
	defer h.choosing.Unlock()
	if first {
		if _, err := h.passwords().On(); !errors.Is(err, hostterm.ErrOff) {
			return errors.Join(errors.New("somebody else was as quick"), err)
		}
		if err := h.passwords().Set(req.Password, h.now()); err != nil {
			return err
		}
	} else if _, err := h.passwords().On(); err != nil {
		return err // they were turned off while the place was tested, and must stay off
	}
	before, _ := Load(h.Dir)
	if err := save(h.Dir, settings); err != nil {
		return err
	}
	h.note(req, "saved", slog.String("kind", settings.Place.Kind), slog.String("address", settings.Place.Address))

	h.mu.Lock()
	defer h.mu.Unlock()
	state, force := described(settings), before.FilePassword != settings.FilePassword
	if h.state != nil && samePlace(*h.state, state) {
		force = force || relocks(h.state.Last) || h.next != nil && h.next.force
		state.Good, state.Tested = h.state.Good, h.state.Tested
		if h.state.Last != nil {
			// The copy from before may need some seconds to end. Until the next one has begun, this
			// tells the helper after a stop that one is still to come.
			last := *h.state.Last
			if last.Relock = force; last.EndedAt != nil {
				at := h.now().UTC()
				last.Again = &at
			}
			state.Last = &last
		}
	}
	h.state = &state
	h.replaceJob(&job{asked: true, force: force, at: h.now()})
	return h.write()
}

func samePlace(a, b backupwork.Copies) bool {
	return a.Kind == b.Kind && a.Address == b.Address && a.Bucket == b.Bucket && a.Folder == b.Folder && a.User == b.User
}

// checkPassword reports whether this is the first password, which only save may set.
func (h *Server) checkPassword(password string) (first bool, err error) {
	h.choosing.Lock()
	defer h.choosing.Unlock()
	err = h.passwords().Check(password, h.now())
	if errors.Is(err, hostterm.ErrOff) {
		if auth.ValidatePassword(password, "") != nil {
			return false, hostterm.PasswordError{}
		}
		return true, nil
	}
	return false, err
}

func (h *Server) off(req request) error {
	if _, err := Load(h.Dir); errors.Is(err, ErrOff) {
		return ErrOff
	}
	if _, err := h.checkPassword(req.Password); err != nil {
		return err
	}
	h.choosing.Lock()
	defer h.choosing.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state = nil
	h.replaceJob(nil)
	err := Forget(h.Dir, h.Record)
	h.note(req, "turned off")
	return err
}

// Forget removes the settings with all their secrets, and the record. The addresses that
// root allows stay.
func Forget(dir, record string) error {
	return errors.Join(remove(filepath.Join(dir, settingsName)), remove(filepath.Join(dir, keyName)), hostterm.Passwords{Dir: dir}.Remove(), remove(record))
}

// changePassword follows a change in the console. The caller has to know the current one.
func (h *Server) changePassword(req request) error {
	if auth.ValidatePassword(req.NewPassword, "") != nil {
		return errors.New("the new password cannot be one")
	}
	h.choosing.Lock()
	defer h.choosing.Unlock()
	err := h.passwords().Change(req.Password, req.NewPassword, h.now())
	if err == nil {
		h.note(req, "password changed")
	}
	return err
}

// queue takes a backup in. Only the newest that waits counts: with less time between two
// backups than a copy takes, the ones in between are left out.
func (h *Server) queue(backup string) error {
	settings, err := Load(h.Dir)
	if err != nil {
		return err
	}
	wanted := &job{backup: backup, at: h.now()}
	catalog, err := h.Catalog()
	if backup == "" {
		if err != nil {
			return err
		}
		if wanted.backup, err = Newest(catalog, h.now(), h.HandedOver); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if wanted.backup == "" {
			return ErrNothing
		}
		wanted.asked = true
	}
	// One that cannot be opened is taken in all the same, and send writes down what is wrong.
	var set *backupfile.Set
	if err == nil {
		if set, err = h.pick(catalog, *wanted, settings.AfterOwn); err == nil {
			defer set.Close()
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == nil {
		return ErrOff
	}
	if h.sentID == wanted.backup {
		return ErrRunning
	}
	if last := h.state.Last; relocks(last) && last.Backup == wanted.backup {
		wanted.force = true
	}
	// What does not go must not take the place of the one that waits.
	if set != nil {
		if goes, there := h.goes(*wanted, set, settings.AfterOwn); there {
			return ErrThere
		} else if !goes {
			return nil
		}
	} else if good := h.state.Good; good != nil && good.Backup == wanted.backup && !wanted.force {
		return ErrThere
	}
	h.next = wanted
	h.poke()
	return nil
}

// goes reports whether a backup has to be sent, and there that nothing newer than what is at
// the place would come of it. The console can write backups with any date. One that is not
// newer than the last copy would take the name of an old one, or its day. The name has only
// the seconds, so they count alone. mu is held.
func (h *Server) goes(one job, set *backupfile.Set, afterOwn bool) (goes, there bool) {
	last, good := h.state.Last, h.state.Good
	// When the owner chose the place there was no backup, or the only one was still being
	// tested. So the first one goes in any case, also one by hand.
	if !one.asked && set.By == backupwork.ByOwner && !afterOwn && (last != nil || good != nil) {
		return false, false
	}
	there = !one.force && good != nil && (good.Backup == set.ID || set.MadeAt.Unix() <= good.MadeAt.Unix() && !h.ahead(good.MadeAt))
	return !there, there
}

// ahead reports whether a date lies in the future, so that the clock was wrong when it was
// written, or somebody has made it up.
func (h *Server) ahead(at time.Time) bool { return at.After(h.now().Add(clockStep)) }

// replaceJob ends the copy that is on its way. mu is held.
func (h *Server) replaceJob(next *job) {
	h.turn++
	h.next = next
	if h.stop != nil {
		h.stop()
	}
	h.poke()
}

func (h *Server) poke() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// sending sends what is in next, one after the other, until ctx ends.
func (h *Server) sending(ctx context.Context) {
	for ctx.Err() == nil {
		h.mu.Lock()
		var timer *time.Timer
		var due <-chan time.Time
		if h.next != nil {
			timer = time.NewTimer(max(0, h.next.at.Sub(h.now())))
			due = timer.C
		}
		h.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-h.wake:
		case <-due:
			h.sendNext(ctx)
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

func (h *Server) sendNext(ctx context.Context) {
	h.mu.Lock()
	if h.next == nil || h.state == nil {
		h.next = nil
		h.mu.Unlock()
		return
	}
	one, turn := *h.next, h.turn
	own, cancel := context.WithCancel(ctx)
	defer cancel()
	h.next, h.stop, h.sentID = nil, cancel, "?" // until its ID is known
	h.mu.Unlock()

	err := h.send(own, one, turn)

	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop, h.sentID, h.idle = nil, "", h.now()
	if turn != h.turn {
		return
	}
	last := h.state.Last
	switch ends := ctx.Err() != nil; {
	case last == nil:
	case err != nil && last.EndedAt == nil:
		code, detail, soon := failureOf(err)
		h.Log.Warn("a copy did not work", slog.String("backup", last.Backup), slog.String("code", code), reason(err))
		if ends { // that is no fault of the place, and what waits is forgotten with this helper
			soon, last.Tries = true, 1
		}
		h.failed(last, code, detail, soon && (ends || h.next == nil))
		if last.Again != nil && !ends {
			h.next = &job{backup: last.Backup, asked: true, force: relocks(last), at: *last.Again, tries: last.Tries}
		}
	case last.EndedAt == nil: // a change of the settings has ended it, and now there is nothing to send
		h.state.Last = nil
	case ends && h.next != nil: // the next helper looks for the newest
		at := h.now().UTC()
		last.Again, last.Relock = &at, h.next.force
	case h.next == nil:
		last.Again = nil // there is nothing left to try
	}
	if err := h.write(); err != nil {
		h.Log.Error("the record of the copies cannot be written", slog.String("error", err.Error()))
	}
}

// failed ends a copy in the record. mu is held.
func (h *Server) failed(last *backupwork.SentCopy, code, detail string, soon bool) {
	now := h.now().UTC()
	last.EndedAt, last.Failed, last.Detail, last.Again, last.Before = &now, code, detail, nil, ""
	if soon && last.Tries >= 1 && last.Tries <= len(h.pauses) {
		at := now.Add(h.pauses[last.Tries-1])
		last.Again = &at
	}
}

// send brings one backup to the place and then deletes the copies that are too old.
func (h *Server) send(ctx context.Context, one job, turn int) error {
	begin := func(last backupwork.SentCopy) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		if turn != h.turn {
			return context.Canceled
		}
		last.StartedAt, last.Tries, last.Before, last.Relock = h.now().UTC(), one.tries+1, h.state.Failing(), one.force
		h.state.Last, h.sentID = &last, last.Backup
		if err := h.write(); err != nil { // a full disk here is no reason to keep the backup here
			h.Log.Error("the record of the copies cannot be written", slog.String("error", err.Error()))
		}
		return nil
	}
	settings, err := Load(h.Dir)
	if err != nil {
		return errors.Join(begin(backupwork.SentCopy{Backup: one.backup}), err)
	}
	catalog, err := h.Catalog()
	if err != nil {
		return errors.Join(begin(backupwork.SentCopy{Backup: one.backup}), errBackup, err)
	}
	set, err := h.pick(catalog, one, settings.AfterOwn)
	if errors.Is(err, ErrNothing) {
		return nil // the first one goes as soon as it is made
	}
	if err != nil {
		return errors.Join(begin(backupwork.SentCopy{Backup: one.backup}), err)
	}
	defer set.Close()
	if set.ID != one.backup {
		one.tries = 0 // those were of another one
	}
	h.mu.Lock()
	goes := turn == h.turn
	if goes {
		goes, _ = h.goes(one, set, settings.AfterOwn)
	}
	h.mu.Unlock()
	if !goes {
		return nil
	}
	last := backupwork.SentCopy{Backup: set.ID, MadeAt: set.MadeAt, Name: nameOf(set, h.Sender), Bytes: set.Size}
	if err := begin(last); err != nil {
		return err
	}
	if h.ahead(set.MadeAt) {
		return errAhead
	}
	store, err := h.open(ctx, h.Dir, settings.Place, h.Options)
	if err != nil {
		return err
	}
	defer store.Close()
	mine := func(name string) bool {
		known, ok := ReadName(name)
		return ok && known.Sender == h.Sender && known.Server == backupfile.ServerInName(set.Server)
	}
	// Parts of a copy that was cut off cost money and are not seen. A key that may not
	// look for them sends all the same.
	if err := store.Clean(ctx, mine); err != nil {
		h.Log.Info("what earlier copies left could not be cleaned up", reason(err))
	}
	if err := push(ctx, store, last.Name, set, settings.FilePassword, h.progress(turn)); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	h.arrived(turn, set.Passed)
	if settings.KeepDays == 0 {
		return nil
	}
	err = h.prune(ctx, store, settings.KeepDays, mine)
	if err != nil {
		h.Log.Warn("old copies could not be deleted", reason(err))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if turn == h.turn {
		h.state.NotDeleted = ""
		if err != nil {
			h.state.NotDeleted, _, _ = failureOf(err)
		}
	}
	return nil
}

// pick opens the backup, or the newest one when none is named. In place of one that is gone,
// or after a stop of the helper, that is the newest of those that go by themselves.
func (h *Server) pick(catalog string, one job, afterOwn bool) (*backupfile.Set, error) {
	id, looks := one.backup, h.HandedOver
	if id != "" {
		folder := filepath.Join(catalog, setsFolder)
		if _, err := os.Lstat(filepath.Join(folder, id)); errors.Is(err, fs.ErrNotExist) || one.newer {
			id = ""
			looks = func(info fs.FileInfo) error {
				if info.Name() != one.backup && !afterOwn && madeBy(filepath.Join(folder, info.Name())) == backupwork.ByOwner {
					return errors.New("it stays here")
				}
				return h.HandedOver(info)
			}
		}
	}
	if id == "" {
		var err error
		if id, err = Newest(catalog, h.now(), looks); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, errors.Join(errBackup, err)
		}
		if id == "" {
			return nil, ErrNothing
		}
	}
	return OpenSet(catalog, id, h.VaultKey, h.Allowed)
}

func (h *Server) progress(turn int) func(int64) {
	var written time.Time
	return func(sent int64) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if turn != h.turn || h.state.Last == nil {
			return
		}
		h.state.Last.Sent = sent
		if now := h.now(); now.Sub(written) >= recordStep {
			written = now
			_ = h.write() // the next one can work, and the end is told in any case
		}
	}
}

// arrived notes that the copy is complete.
func (h *Server) arrived(turn int, passed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if turn != h.turn {
		return
	}
	now := h.now().UTC()
	last := h.state.Last
	last.EndedAt, last.Sent, last.Before = &now, last.Bytes, ""
	good := *last
	h.state.Good = &good
	if passed {
		h.state.Tested = &good
	}
	h.Log.Info("a copy is complete", slog.String("backup", last.Backup), slog.String("name", last.Name), slog.Int64("bytes", last.Bytes))
	if err := h.write(); err != nil {
		h.Log.Error("the record of the copies cannot be written", slog.String("error", err.Error()))
	}
}

func (h *Server) prune(ctx context.Context, store copystore.Store, days int, mine func(string) bool) error {
	files, err := store.List(ctx, mine)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name)
	}
	h.mu.Lock()
	var protected []string
	if h.state != nil {
		for _, one := range []*backupwork.SentCopy{h.state.Good, h.state.Tested} {
			if one != nil {
				protected = append(protected, one.Name)
			}
		}
	}
	h.mu.Unlock()
	for _, name := range tooOld(names, days, h.now().Add(clockStep), protected...) {
		if err := store.Delete(ctx, name); err != nil {
			return err
		}
		h.Log.Info("an old copy was deleted", slog.String("name", name))
	}
	return nil
}

// write puts the state on the disk. mu is held.
func (h *Server) write() error {
	if h.state == nil {
		return remove(h.Record)
	}
	h.state.BootID = h.boot
	return writeJSON(h.Record, h.state, 0o644)
}

// reason is an error for the journal. The other side can have written most of it, and as much
// as it likes.
func reason(err error) slog.Attr {
	text := err.Error()
	return slog.String("error", strings.ToValidUTF8(text[:min(len(text), 500)], ""))
}

func (h *Server) note(req request, what string, more ...any) {
	if req.Op == opKey || req.Op == opWake {
		return
	}
	h.Log.Info("copies: "+what, append([]any{slog.String("op", req.Op), slog.String("actor", roothelper.Short(req.Actor)), slog.String("client", roothelper.Short(req.Client))}, more...)...)
}
