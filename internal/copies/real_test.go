package copies

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupfile/backupfiletest"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/copystore/copystoretest"
)

// These send to real servers, which scripts/copies-check.sh starts, over a line that
// breaks when the test wants it. The backups are three parts of a storage large.

const (
	big    = 40 << 20
	middle = 25 << 20
)

func (f *fixture) bigSet(n byte, at time.Time) string {
	f.Helper()
	backupfiletest.MakeSet(f.T, f.catalog, setID(n), at, backupwork.ByTimer, true)
	backupfiletest.Grow(f.T, f.catalog, setID(n), big)
	return setID(n)
}

// broken waits until the line has broken so often.
func (f *fixture) broken(line *copystoretest.Line, times int) {
	f.Helper()
	for deadline := time.Now().Add(time.Minute); line.Breaks() < times; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.Fatalf("the line broke %d times", line.Breaks())
		}
	}
}

// follower is the helper that systemd starts after this one.
func (f *fixture) follower() *fixture {
	next := newFixture(f.T)
	next.Dir, next.Record, next.catalog, next.open = f.Dir, f.Record, f.catalog, f.open
	return next
}

// bringsBack loads the only file of a place, apart from those of beside, as somebody with
// a new server does, and compares what is in it with the backup.
func (f *fixture) bringsBack(place copystore.Place, set string, beside ...string) {
	f.Helper()
	if place.SignIn == copystore.SignInKey {
		private, _, err := Key(f.Dir)
		if err != nil {
			f.Fatal(err)
		}
		place.PrivateKey = private
	}
	store, err := f.open(ctx, f.Dir, place, copystore.Options{})
	if err != nil {
		f.Fatal(err)
	}
	defer store.Close()
	var files []copystore.File
	for range 100 { // old ones go after the new one has arrived
		if files, err = store.List(ctx, func(name string) bool { return !slices.Contains(beside, name) }); err != nil || len(files) == 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || len(files) != 1 || !IsCopy(files[0].Name) {
		f.Fatalf("there is more or less than the copy: %v, %v", files, err)
	}
	from, err := store.Open(ctx, files[0].Name, 0)
	if err != nil {
		f.Fatal(err)
	}
	defer from.Close()
	back, err := os.Create(filepath.Join(f.TempDir(), "back.age"))
	if err != nil {
		f.Fatal(err)
	}
	defer back.Close()
	if n, err := io.Copy(back, from); err != nil || n != files[0].Size {
		f.Fatalf("%d of %d bytes, %v", n, files[0].Size, err)
	}
	file, err := backupfile.Open(back, files[0].Size, filePassword)
	if err != nil {
		f.Fatal(err)
	}
	dir, err := os.OpenRoot(f.TempDir())
	if err != nil {
		f.Fatal(err)
	}
	defer dir.Close()
	if err := file.Extract(ctx, dir, nil); err != nil {
		f.Fatal(err)
	}
	for _, name := range []string{"postgres-0001.dump", "redis.rdb", "redis-users.acl", "redgres.sqlite", "inventory.json"} {
		want, err := os.ReadFile(filepath.Join(f.catalog, "sets", set, name))
		got, readErr := dir.ReadFile(name)
		if err = errors.Join(err, readErr); err != nil || !slices.Equal(got, want) {
			f.Fatalf("%s: %d of %d bytes, %v", name, len(got), len(want), err)
		}
	}
}

func placeError(t *testing.T, what, code string, err error) string {
	t.Helper()
	if copystore.CodeOf(err) != code {
		t.Fatalf("%s: %v instead of %s", what, err, code)
	}
	var known *copystore.Error
	errors.As(err, &known)
	return known.Detail
}

// allow is what root writes when a place is in the own network.
func (f *fixture) allow() {
	f.Helper()
	if err := os.WriteFile(filepath.Join(f.Dir, allowedName), []byte("# the check\n127.0.0.0/8\n"), 0o600); err != nil {
		f.Fatal(err)
	}
}

func TestCopiesToARealStorage(t *testing.T) {
	storage := copystoretest.RealS3(t)
	f, line := newFixture(t), copystoretest.NewLine(t, storage.Address)
	f.open = OpenPlace
	f.pauses = []time.Duration{100 * time.Millisecond}
	client, end := f.serve()
	want := Choice{FilePassword: filePassword, KeepDays: 1, Place: copystore.Place{Kind: copystore.KindS3, Address: line.Address, Bucket: "helper-check",
		Folder: "db1", Region: storage.Region, KeyID: storage.KeyID, Secret: storage.Secret}}
	placeError(t, "an address of this computer", copystore.AddressRefused, client.Test(ctx, want))
	f.allow()
	wrong := want
	wrong.Place.Secret = "not-the-secret"
	placeError(t, "a wrong secret", copystore.KeyRefused, client.Test(ctx, wrong))

	// The line breaks in the second part, which goes once more.
	now := time.Now().UTC().Truncate(time.Second)
	first := f.bigSet(1, now.Add(-5*24*time.Hour))
	line.BreakAfter(middle, false)
	if err := client.Save(ctx, Caller{}, ownerPassword, want); err != nil {
		t.Fatal(err)
	}
	if record := f.until("there", there(first)); record.Good.StartedAt != record.Last.StartedAt || line.Breaks() != 1 {
		t.Fatalf("the line broke %d times, %+v", line.Breaks(), record.Last)
	}
	f.bringsBack(want.Place, first)

	// Now the helper is stopped on the way. The next one takes away what came of it, and
	// the copy of the day that nobody wants any more.
	second := f.bigSet(2, now)
	line.BreakAfter(middle, true)
	if err := client.Send(ctx, Caller{}, second); err != nil {
		t.Fatal(err)
	}
	f.broken(line, 2)
	end()
	if record := f.record(); record.Last.Failed != backupwork.CopyInterrupted || record.Last.Backup != second || record.Good.Backup != first {
		t.Fatalf("%+v, %+v", record.Last, record.Good)
	}
	line.Mend()
	next := f.follower()
	again, _ := next.serve()
	if err := Resume(ctx, f.Record, again); err != nil {
		t.Fatal(err)
	}
	next.until("there", there(second))
	next.bringsBack(want.Place, second)

	// A key that may not delete is right only when nothing is to be deleted.
	kept := want
	kept.Place.Folder, kept.Place.KeyID, kept.Place.Secret = "db2", storage.WriterID, storage.WriterSecret
	placeError(t, "a key that may not delete", copystore.DeleteRefused, again.Test(ctx, kept))
	kept.KeepDays = 0
	if err := again.Save(ctx, Caller{}, ownerPassword, kept); err != nil {
		t.Fatal(err)
	}
	next.until("there with the other key", func(c backupwork.Copies) bool { return c.Folder == "db2" && there(second)(c) })
	next.bringsBack(kept.Place, second, "redgres-"+next.Sender+".test")
}

func TestCopiesToARealSFTPServer(t *testing.T) {
	server := copystoretest.RealSFTP(t)
	f, line := newFixture(t), copystoretest.NewLine(t, server.Address)
	f.open = OpenPlace
	f.pauses = []time.Duration{100 * time.Millisecond, 100 * time.Millisecond, 100 * time.Millisecond}
	f.allow()
	client, _ := f.serve()
	key, err := client.Key(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := Choice{FilePassword: filePassword, KeepDays: 1, Place: copystore.Place{Kind: copystore.KindSFTP, Address: line.Address, Folder: "helper/db-1", User: server.User, SignIn: copystore.SignInKey}}
	want.Place.HostKey = placeError(t, "a server that nobody has accepted", copystore.HostKeyNew, client.Test(ctx, want))
	placeError(t, "a key that the server does not know", copystore.KeyRefused, client.Test(ctx, want))
	if err := os.WriteFile(server.Keys, []byte(key+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	first := f.bigSet(1, now.Add(-5*24*time.Hour))
	if err := client.Save(ctx, Caller{}, ownerPassword, want); err != nil {
		t.Fatal(err)
	}
	f.until("there", there(first))

	// The line stays broken for a while.
	second := f.bigSet(2, now)
	line.BreakAfter(middle, true)
	if err := client.Send(ctx, Caller{}, second); err != nil {
		t.Fatal(err)
	}
	if record := f.until("failed", failedWith(copystore.NoConnection)); record.Good.Backup != first || record.Last.Again == nil {
		t.Fatalf("%+v, %+v", record.Last, record.Good)
	}
	line.Mend()
	f.until("there", there(second))
	f.bringsBack(want.Place, second)
}
