package copies

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupfile/backupfiletest"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copystore"
)

// What goes, in which order, and what the console cannot reach with backups of its own making.

// turnedOn is a helper whose place has nothing yet. A copy waits in it until hold is closed.
func turnedOn(t *testing.T, change func(*Choice)) (*fixture, Client, func()) {
	t.Helper()
	f := newFixture(t)
	client, end := f.serve()
	c := choice()
	if change != nil {
		change(&c)
	}
	if err := client.Save(ctx, Caller{}, ownerPassword, c); err != nil {
		t.Fatal(err)
	}
	f.place.hold, f.place.held = make(chan struct{}), make(chan struct{}, 9)
	return f, client, end
}

func (f *fixture) backup(n byte, at time.Time, by backupwork.By) {
	backupfiletest.MakeSet(f.T, f.catalog, setID(n), at, by, true)
}

// send asks for one. ErrRunning says that the first look after Save found it already.
func (f *fixture) send(client Client, n byte) {
	f.Helper()
	if err := client.Send(ctx, Caller{}, setID(n)); err != nil && !errors.Is(err, ErrRunning) {
		f.Fatal(err)
	}
}

// next is a helper after the one of f, with the same files and the same place.
func (f *fixture) nextHelper() (*fixture, Client) {
	next := newFixture(f.T)
	next.Dir, next.Record, next.catalog, next.place, next.pauses = f.Dir, f.Record, f.catalog, f.place, f.pauses
	client, _ := next.serve()
	if err := Resume(ctx, f.Record, client); err != nil { // as the timer does
		f.Fatal(err)
	}
	return next, client
}

// The folders of the backups belong to the account of the console, so it can make some with
// any date. Root must not delete the real copies for them, nor write over one.
func TestForgedDatesTouchNoRealCopy(t *testing.T) {
	f := newFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	var real []string
	for days := 6; days >= 1; days-- {
		name := nameFor(now.AddDate(0, 0, -days))
		f.place.files[name], real = []byte("real"), append(real, name)
	}
	f.backup(1, now, backupwork.ByTimer)
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	f.until("there", there(setID(1)))
	real = append(real, nameFor(now))

	for n := byte(2); n <= 9; n++ {
		f.backup(n, now.AddDate(1, 0, int(n)), backupwork.ByTimer)
		f.send(client, n)
		f.until("refused", func(c backupwork.Copies) bool {
			return failedWith(backupwork.CopyAhead)(c) && c.Last.Backup == setID(n) && c.Good.Backup == setID(1) && c.Last.Again == nil
		})
	}
	// The second one has the name of the last copy, because that says no fractions of a second.
	for n, at := range []time.Time{now.AddDate(0, 0, -3), now.Add(time.Second / 2)} {
		f.backup(byte(10+n), at, backupwork.ByTimer)
		if err := client.Send(ctx, Caller{}, setID(byte(10+n))); !errors.Is(err, ErrThere) {
			t.Fatalf("one of %s: %v", at, err)
		}
	}
	if names := f.place.names(); !slices.Equal(names, real) || string(f.place.files[real[0]]) != "real" || string(f.place.files[nameFor(now.AddDate(0, 0, -3))]) != "real" {
		t.Fatalf("there is %v instead of %v", names, real)
	}
}

// Only what will be sent may take the place of what waits.
func TestABackupByHandLosesNoAutomaticOne(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	t.Run("that waits", func(t *testing.T) {
		f, client, _ := turnedOn(t, nil)
		for n, by := range []backupwork.By{backupwork.ByTimer, backupwork.ByTimer, backupwork.ByOwner} {
			f.backup(byte(n+1), now.Add(time.Duration(n-3)*time.Hour), by)
			f.send(client, byte(n+1))
			if n == 0 {
				<-f.place.held
			}
		}
		close(f.place.hold)
		f.until("there", there(setID(2)))
	})
	t.Run("that has to be tried again", func(t *testing.T) {
		f, client, _ := turnedOn(t, nil)
		f.pauses = []time.Duration{50 * time.Millisecond}
		f.backup(1, now.Add(-2*time.Hour), backupwork.ByTimer)
		f.send(client, 1)
		<-f.place.held
		f.backup(2, now.Add(-time.Hour), backupwork.ByOwner)
		f.send(client, 2)
		f.place.set("put", &copystore.Error{Code: copystore.NoConnection, Soon: true})
		close(f.place.hold)
		f.until("tried twice", func(c backupwork.Copies) bool { return c.Last != nil && c.Last.Tries == 2 && c.Last.Backup == setID(1) })
	})
}

// What waits is known to the helper alone, so the next one has to look for the newest.
func TestAfterAStopTheNewestGoes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	t.Run("in the middle of an older one", func(t *testing.T) {
		f, client, end := turnedOn(t, nil)
		f.pauses = []time.Duration{50 * time.Millisecond}
		for n := byte(1); n <= 2; n++ {
			f.backup(n, now.Add(time.Duration(n)*time.Hour-9*time.Hour), backupwork.ByTimer)
			f.send(client, n)
			if n == 1 {
				<-f.place.held
			}
		}
		f.backup(3, now.Add(-time.Hour), backupwork.ByOwner) // it stays here
		end()
		if last := f.record().Last; last.Failed != backupwork.CopyInterrupted || last.Again == nil {
			t.Fatalf("%+v", last)
		}
		close(f.place.hold)
		next, _ := f.nextHelper()
		if record := next.until("there", there(setID(2))); record.Last.Tries != 1 || len(f.place.names()) != 1 {
			t.Fatalf("%+v, %v", record.Last, f.place.names())
		}
	})
	// The older one is there, and the helper is stopped while it deletes what is too old.
	t.Run("just after an older one", func(t *testing.T) {
		f, client, end := turnedOn(t, nil)
		f.place.hold = nil
		listing := make(chan struct{})
		inner := f.Server.open
		f.Server.open = func(ctx context.Context, dir string, at copystore.Place, options copystore.Options) (copystore.Store, error) {
			store, err := inner(ctx, dir, at, options)
			return slowList{store, listing}, err
		}
		f.backup(1, now.Add(-3*time.Hour), backupwork.ByTimer)
		f.send(client, 1)
		<-listing
		f.backup(2, now.Add(-2*time.Hour), backupwork.ByTimer)
		f.send(client, 2)
		end()
		next, _ := f.nextHelper()
		next.until("there", there(setID(2)))
	})
}

// A copy that is on its way needs some seconds to end when the owner changes something. When the
// helper is stopped in between, what he asked for must not be forgotten.
func TestAStopJustAfterAChange(t *testing.T) {
	for name, change := range map[string]func(*Choice){
		"of the password": func(c *Choice) { c.FilePassword = "another password of the file" },
		"of the place":    func(c *Choice) { c.Place.Address, c.Place.Secret = "s3.example.org", "other" },
	} {
		t.Run(name, func(t *testing.T) {
			f, client, end := turnedOn(t, nil)
			f.pauses = []time.Duration{50 * time.Millisecond}
			f.place.hold = nil
			f.backup(1, time.Now().Add(-time.Hour), backupwork.ByTimer)
			f.send(client, 1)
			f.until("there", there(setID(1)))

			inner := f.Server.open
			on, ends := make(chan struct{}, 9), make(chan struct{})
			f.Server.open = func(ctx context.Context, dir string, at copystore.Place, options copystore.Options) (copystore.Store, error) {
				store, err := inner(ctx, dir, at, options)
				return slowEnd{store, on, ends}, err
			}
			between, last := choice(), choice()
			between.FilePassword = "a password in between"
			change(&last)
			for i, c := range []Choice{between, last} {
				if err := client.Save(ctx, Caller{}, ownerPassword, c); err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					<-on
				}
			}
			time.AfterFunc(100*time.Millisecond, func() { close(ends) })
			end()

			next, _ := f.nextHelper()
			record := next.until("there", func(c backupwork.Copies) bool {
				return c.Good != nil && c.Last != nil && c.Last.EndedAt != nil && c.Last.Failed == "" && c.Last.Again == nil
			})
			data := f.place.files[record.Good.Name]
			if _, err := backupfile.Open(bytes.NewReader(data), int64(len(data)), last.FilePassword); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// slowEnd takes no copy, and says so a while after nobody waits for it any more.
type slowEnd struct {
	copystore.Store
	on, ends chan struct{}
}

func (s slowEnd) Put(ctx context.Context, name string, size int64, from io.Reader) error {
	if !IsCopy(name) {
		return s.Store.Put(ctx, name, size, from)
	}
	s.on <- struct{}{}
	<-s.ends
	return ctx.Err()
}

// slowList says when somebody asks for the list, and answers when nobody waits any more.
type slowList struct {
	copystore.Store
	asked chan struct{}
}

func (s slowList) List(ctx context.Context, _ func(string) bool) ([]copystore.File, error) {
	s.asked <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

// With a new password, the copy that is there opens with the old one alone. So the newest
// backup goes again until it has arrived.
func TestANewPasswordOfTheCopiesIsNotForgotten(t *testing.T) {
	begin := func(t *testing.T) (*fixture, Client, func(), Choice) {
		f := newFixture(t)
		f.backup(1, time.Now().Add(-time.Hour), backupwork.ByTimer)
		client, end := f.serve()
		if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
			t.Fatal(err)
		}
		f.until("there", there(setID(1)))
		other := choice()
		other.FilePassword = "another password of the file"
		return f, client, end, other
	}
	sentTwice := func(f *fixture) {
		f.Helper()
		f.until("there with the new password", func(c backupwork.Copies) bool {
			f.place.Lock()
			defer f.place.Unlock()
			return f.place.puts >= 2 && c.Last.Failed == "" && c.Last.EndedAt != nil && c.Last.Relock
		})
	}
	broken := &copystore.Error{Code: copystore.NoConnection, Soon: true}
	// save tests the place first, so only a copy may fail.
	failing := func(f *fixture) {
		f.Server.open = func(ctx context.Context, _ string, _ copystore.Place, options copystore.Options) (copystore.Store, error) {
			if err := f.place.failing("copy"); err != nil && !options.Quick {
				return nil, err
			}
			return f.place, nil
		}
		f.place.set("copy", broken)
	}

	t.Run("the line breaks", func(t *testing.T) {
		f, client, _, other := begin(t)
		f.pauses = []time.Duration{300 * time.Millisecond}
		failing(f)
		if err := client.Save(ctx, Caller{}, ownerPassword, other); err != nil {
			t.Fatal(err)
		}
		f.until("failed", failedWith(copystore.NoConnection))
		f.place.set("copy", nil)
		sentTwice(f)
	})
	t.Run("the owner asks for it", func(t *testing.T) {
		f, client, _, other := begin(t)
		failing(f)
		if err := client.Save(ctx, Caller{}, ownerPassword, other); err != nil {
			t.Fatal(err)
		}
		f.until("failed", failedWith(copystore.NoConnection))
		f.place.set("copy", nil)
		if err := client.Send(ctx, Caller{}, ""); err != nil {
			t.Fatal(err)
		}
		sentTwice(f)
		err := client.Send(ctx, Caller{}, "")
		for deadline := time.Now().Add(time.Minute); errors.Is(err, ErrRunning) && time.Now().Before(deadline); err = client.Send(ctx, Caller{}, "") {
			time.Sleep(10 * time.Millisecond) // the copy is there, and the helper still puts its things away
		}
		if !errors.Is(err, ErrThere) {
			t.Fatalf("once more: %v", err)
		}
	})
	t.Run("something else is changed", func(t *testing.T) {
		f, client, _, other := begin(t)
		failing(f)
		if err := client.Save(ctx, Caller{}, ownerPassword, other); err != nil {
			t.Fatal(err)
		}
		f.until("failed", failedWith(copystore.NoConnection))
		f.place.set("copy", nil)
		other.KeepDays = 30
		if err := client.Save(ctx, Caller{}, ownerPassword, other); err != nil {
			t.Fatal(err)
		}
		sentTwice(f)
	})
	t.Run("the helper is stopped", func(t *testing.T) {
		f, client, end, other := begin(t)
		f.pauses = []time.Duration{50 * time.Millisecond}
		f.place.hold, f.place.held = make(chan struct{}), make(chan struct{}, 9)
		if err := client.Save(ctx, Caller{}, ownerPassword, other); err != nil {
			t.Fatal(err)
		}
		<-f.place.held
		end()
		f.place.puts = 1
		close(f.place.hold)
		next, _ := f.nextHelper()
		sentTwice(next)
	})
}

// The test of the place takes up to a minute, and the owner can turn the copies off
// meanwhile. They must not come back, and least of all without the hash of his password.
func TestTurningOffWhileAPlaceIsTested(t *testing.T) {
	f, client, _ := turnedOn(t, nil)
	inner := f.Server.open
	wait, in := make(chan struct{}), make(chan struct{}, 9)
	f.Server.open = func(ctx context.Context, dir string, at copystore.Place, options copystore.Options) (copystore.Store, error) {
		if options.Quick {
			in <- struct{}{}
			<-wait
		}
		return inner(ctx, dir, at, options)
	}
	saved := make(chan error, 1)
	go func() { saved <- client.Save(ctx, Caller{}, ownerPassword, choice()) }()
	<-in
	if err := client.Off(ctx, Caller{}, ownerPassword); err != nil {
		t.Fatal(err)
	}
	close(wait)
	if err := <-saved; !errors.Is(err, ErrOff) {
		t.Fatalf("the save says %v", err)
	}
	if _, err := Load(f.Dir); !errors.Is(err, ErrOff) {
		t.Fatalf("the settings are back: %v", err)
	}
}

// The copy needs no room on this server, so a full disk is the time when it counts most.
func TestAFullDiskHereStopsNoCopy(t *testing.T) {
	f, client, _ := turnedOn(t, nil)
	f.place.hold = nil
	f.mu.Lock()
	f.Record = filepath.Join(t.TempDir(), "gone", "copies.json") // no file can be made there
	f.mu.Unlock()
	f.backup(1, time.Now().Add(-time.Hour), backupwork.ByTimer)
	f.send(client, 1)
	for deadline := time.Now().Add(time.Minute); len(f.place.names()) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no copy was sent")
		}
	}
}

// With several backups a day the tested one is not the last that was sent. Both are named.
func TestTheRecordKeepsTheTestedCopy(t *testing.T) {
	f, client, _ := turnedOn(t, nil)
	f.place.hold = nil
	now := time.Now().UTC().Truncate(time.Second)
	f.backup(1, now.Add(-3*time.Hour), backupwork.ByTimer)
	f.send(client, 1)
	f.until("there", there(setID(1)))
	backupfiletest.MakeSet(t, f.catalog, setID(2), now.Add(-time.Hour), backupwork.ByTimer, false)
	f.send(client, 2)
	record := f.until("there", there(setID(2)))
	if record.Tested == nil || record.Tested.Backup != setID(1) || record.Tested.EndedAt == nil || record.Tested.Failed != "" {
		t.Fatalf("%+v", record.Tested)
	}
}

// When there is nothing left to send, the record names no next try.
func TestATryThatIsNotNeededAnyMore(t *testing.T) {
	f := newFixture(t)
	f.pauses = []time.Duration{200 * time.Millisecond}
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	f.place.set("put", &copystore.Error{Code: copystore.NoConnection, Soon: true})
	f.backup(1, time.Now().Add(-time.Hour), backupwork.ByTimer)
	f.send(client, 1)
	f.until("failed", failedWith(copystore.NoConnection))
	if err := os.RemoveAll(filepath.Join(f.catalog, setsFolder, setID(1))); err != nil {
		t.Fatal(err)
	}
	f.until("given up", func(c backupwork.Copies) bool { return c.Last.Again == nil })
}

// Whoever has the account of the console can ask all day long. Each line in the journal of
// the system has to stay short.
func TestTheJournalTakesNoLongNames(t *testing.T) {
	f := newFixture(t)
	client, _ := f.serve()
	if err := client.Send(ctx, Caller{Actor: strings.Repeat("x", 6000), Client: strings.Repeat("y", 6000)}, setID(1)); !errors.Is(err, ErrOff) {
		t.Fatal(err)
	}
	if n := f.journal.Len(); n == 0 || n > 600 {
		t.Fatalf("%d bytes for one request", n)
	}
	// So does what the other side says. The console can have it tested without a password.
	f.journal.Reset()
	f.place.set("put", &copystore.Error{Code: copystore.StorageFailed, Detail: strings.Repeat("z", 6000)})
	if err := client.Test(ctx, choice()); copystore.CodeOf(err) != copystore.StorageFailed {
		t.Fatal(err)
	}
	if n := f.journal.Len(); n == 0 || n > 1400 {
		t.Fatalf("%d bytes for one test", n)
	}
}
