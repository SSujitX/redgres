package copies

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupfile/backupfiletest"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/hostterm"
)

const (
	ownerPassword = "the password of the owner"
	filePassword  = "the password of the file"
)

// place is a storage in the memory. Its errors are asked for before anything happens.
type place struct {
	sync.Mutex
	files  map[string][]byte
	fail   map[string]error // by put, open, list, delete, clean and connect
	puts   int
	hold   chan struct{} // a put waits here
	held   chan struct{} // and says so
	opened copystore.Place
}

func newPlace() *place { return &place{files: map[string][]byte{}, fail: map[string]error{}} }

func (p *place) failing(what string) error {
	p.Lock()
	defer p.Unlock()
	return p.fail[what]
}

func (p *place) set(what string, err error) {
	p.Lock()
	defer p.Unlock()
	p.fail[what] = err
}

func (p *place) names() []string {
	p.Lock()
	defer p.Unlock()
	return slices.Sorted(maps.Keys(p.files))
}

func (p *place) Put(ctx context.Context, name string, size int64, from io.Reader) error {
	if IsCopy(name) {
		p.Lock()
		p.puts++
		hold, held := p.hold, p.held
		p.Unlock()
		if hold != nil {
			held <- struct{}{}
			select {
			case <-hold:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(from, data); err != nil {
		return err
	}
	if err := p.failing("put"); err != nil {
		return err
	}
	p.Lock()
	defer p.Unlock()
	p.files[name] = data
	return nil
}

func (p *place) List(_ context.Context, ours func(string) bool) (out []copystore.File, _ error) {
	for _, name := range p.names() {
		if ours(name) {
			out = append(out, copystore.File{Name: name, Size: int64(len(p.files[name])), At: time.Now()})
		}
	}
	return out, p.failing("list")
}

func (p *place) Size(_ context.Context, name string) (int64, error) {
	p.Lock()
	defer p.Unlock()
	return int64(len(p.files[name])), nil
}

func (p *place) Open(_ context.Context, name string, from int64) (io.ReadCloser, error) {
	p.Lock()
	defer p.Unlock()
	data, ok := p.files[name]
	if !ok {
		return nil, &copystore.Error{Code: copystore.NotThere}
	}
	return io.NopCloser(bytes.NewReader(data[from:])), p.fail["open"]
}

func (p *place) Delete(_ context.Context, name string) error {
	if err := p.failing("delete"); err != nil {
		return err
	}
	p.Lock()
	defer p.Unlock()
	delete(p.files, name)
	return nil
}

func (p *place) Clean(context.Context, func(string) bool) error { return p.failing("clean") }
func (p *place) Close() error                                   { return nil }

func setID(n byte) string { return strings.Repeat(string("0123456789abcdef"[n]), 32) }

type fixture struct {
	*testing.T
	*Server
	place   *place
	catalog string
	journal *bytes.Buffer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	f := &fixture{T: t, place: newPlace(), catalog: filepath.Join(base, "backups"), journal: &bytes.Buffer{}}
	var writing sync.Mutex
	f.Server = &Server{
		Dir: filepath.Join(base, "copies"), Record: filepath.Join(base, "copies.json"), Sender: "1f2e3d4c",
		Catalog: func() (string, error) { return f.catalog, nil }, VaultKey: func() ([]byte, error) { return []byte("key of the vault"), nil },
		Log:     slog.New(slog.NewTextHandler(lockedWriter{&writing, f.journal}, nil)),
		Check:   func(*net.UnixConn) error { return nil },
		Allowed: func(fs.FileInfo) error { return nil }, HandedOver: func(fs.FileInfo) error { return nil },
		open: func(_ context.Context, _ string, at copystore.Place, _ copystore.Options) (copystore.Store, error) {
			f.place.Lock()
			defer f.place.Unlock()
			f.place.opened = at
			return f.place, f.place.fail["connect"]
		},
		idleExit: time.Hour, pauses: []time.Duration{time.Hour}, now: time.Now, boot: "this start",
	}
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return f
}

type lockedWriter struct {
	*sync.Mutex
	w io.Writer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.Lock()
	defer w.Unlock()
	return w.w.Write(p)
}

// serve runs the helper on a socket and stops it at the end.
func (f *fixture) serve() (Client, func()) {
	f.Helper()
	if runtime.GOOS == "windows" && os.Getenv("REDGRES_NO_UNIX_SOCKETS") != "" {
		f.Skip("no sockets here")
	}
	dir, err := os.MkdirTemp("", "rc") // the path of a socket is short
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		f.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- f.Serve(ctx, listener) }()
	var once sync.Once
	end := func() {
		once.Do(func() {
			stop()
			select {
			case err := <-ended:
				if err != nil {
					f.Error(err)
				}
			case <-time.After(30 * time.Second):
				f.Error("the helper does not end")
			}
		})
	}
	f.Cleanup(end)
	return Client{path}, end
}

func (f *fixture) record() backupwork.Copies {
	f.Helper()
	record, err := ReadRecord(f.Record)
	if err != nil {
		f.Fatal(err)
	}
	return *record
}

// until waits for what the record says.
func (f *fixture) until(what string, ok func(backupwork.Copies) bool) backupwork.Copies {
	f.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		f.mu.Lock() // Windows puts no new record over one that is being read
		record, err := ReadRecord(f.Record)
		f.mu.Unlock()
		if err == nil && ok(*record) {
			return *record
		}
	}
	raw, _ := os.ReadFile(f.Record)
	f.Fatalf("not %s: %s", what, raw)
	return backupwork.Copies{}
}

// send asks for a copy. After a change of the settings the helper also looks for the newest
// backup by itself, so on a busy computer this one can be on its way by now, or there.
func send(client Client, id string) error {
	err := client.Send(ctx, Caller{}, id)
	if errors.Is(err, ErrRunning) || errors.Is(err, ErrThere) {
		return nil
	}
	return err
}

// sendAgain waits until the helper has put away the things of a copy that is there.
func sendAgain(client Client, id string) error {
	err := client.Send(ctx, Caller{}, id)
	for deadline := time.Now().Add(time.Minute); errors.Is(err, ErrRunning) && time.Now().Before(deadline); err = client.Send(ctx, Caller{}, id) {
		time.Sleep(10 * time.Millisecond)
	}
	return err
}

func there(id string) func(backupwork.Copies) bool {
	return func(c backupwork.Copies) bool { return c.Good != nil && c.Good.Backup == id }
}

func failedWith(code string) func(backupwork.Copies) bool {
	return func(c backupwork.Copies) bool { return c.Last != nil && c.Last.Failed == code }
}

func choice() Choice {
	return Choice{
		Place:        copystore.Place{Kind: copystore.KindS3, Address: "s3.example.com", Bucket: "shop-backups", KeyID: "AKIA1", Secret: "topsecret"},
		FilePassword: filePassword, KeepDays: 7,
	}
}

var ctx = context.Background()

func TestTheFirstCopyAndWhatIsInIt(t *testing.T) {
	f := newFixture(t)
	made := time.Date(2026, 12, 28, 2, 41, 0, 0, time.UTC)
	backupfiletest.MakeSet(t, f.catalog, setID(1), made.Add(-24*time.Hour), backupwork.ByTimer, true)
	backupfiletest.MakeSet(t, f.catalog, setID(2), made, backupwork.ByTimer, true)
	f.now = func() time.Time { return made.Add(time.Hour) }
	client, _ := f.serve()

	if err := client.Send(ctx, Caller{}, ""); !errors.Is(err, ErrOff) {
		t.Fatalf("before it is turned on: %v", err)
	}
	if err := client.Save(ctx, Caller{"owner", "192.0.2.1"}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	record := f.until("there", there(setID(2)))
	const name = "redgres-shop-1-2026-12-28-024100-1f2e3d4c.age"
	if record.Good.Name != name || record.Tested.Name != name || record.Good.Bytes != record.Good.Sent || record.Good.Failed != "" || !record.Good.MadeAt.Equal(made) {
		t.Fatalf("%+v", record.Good)
	}
	if names := f.place.names(); !slices.Equal(names, []string{name}) {
		t.Fatalf("%v", names)
	}
	data := f.place.files[name]
	if int64(len(data)) != record.Good.Bytes {
		t.Fatalf("%d bytes instead of %d", len(data), record.Good.Bytes)
	}
	file, err := backupfile.Open(bytes.NewReader(data), int64(len(data)), filePassword)
	if err != nil {
		t.Fatal(err)
	}
	var in []string
	for _, one := range file.Contents().Files {
		in = append(in, one.Name)
	}
	if want := []string{"inventory.json", "postgres-0001.dump", "redis.rdb", "redis-users.acl", "redgres.sqlite", "vault-key", "README.txt"}; !slices.Equal(in, want) || file.Contents().Tested != "passed" || !file.Contents().Files[1].Verified {
		t.Fatalf("%v, %+v", in, file.Contents())
	}

	if err := sendAgain(client, ""); !errors.Is(err, ErrThere) {
		t.Fatalf("once more: %v", err)
	}
	// Nobody but root reads the secrets, and nobody else sees them.
	for _, secret := range []string{"topsecret", filePassword, ownerPassword, "AKIA1"} {
		raw, _ := os.ReadFile(f.Record)
		if bytes.Contains(raw, []byte(secret)) || strings.Contains(f.journal.String(), secret) {
			t.Fatalf("%s is in the record or in the journal", secret)
		}
	}
	info, err := os.Stat(filepath.Join(f.Dir, settingsName))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("%v, %v", info.Mode(), err)
	}
}

// Whoever has taken over the console knows what it knows, but not the owner password.
func TestAChangeNeedsTheOwnerPassword(t *testing.T) {
	f := newFixture(t)
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, "short", choice()); !errors.Is(err, hostterm.ErrPassword) {
		t.Fatalf("a password that nobody can have: %v", err)
	}
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	other := choice()
	other.Place.Address = "s3.attacker.example"
	for what, err := range map[string]error{
		"another place": client.Save(ctx, Caller{}, "another long password", other),
		"off":           client.Off(ctx, Caller{}, "another long password"),
		"password":      client.ChangePassword(ctx, Caller{}, "another long password", "one more long password"),
	} {
		if !errors.Is(err, hostterm.ErrPassword) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if s, err := Load(f.Dir); err != nil || s.Place.Address != "s3.example.com" {
		t.Fatalf("%v, %v", s.Place.Address, err)
	}
	// The secret of before does not go to an address that somebody else has named.
	other.Place.Secret, other.Place.KeyID = "", ""
	var field ChoiceError
	if err := client.Test(ctx, other); !errors.As(err, &field) || field.Field != "secret" {
		t.Fatalf("the saved secret for another address: %v", err)
	}
	for range 2 { // five wrong ones in a row
		_ = client.Off(ctx, Caller{}, "another long password")
	}
	var locked hostterm.LockedError
	if err := client.Off(ctx, Caller{}, ownerPassword); !errors.As(err, &locked) || locked.Wait <= 0 {
		t.Fatalf("after many wrong ones: %v", err)
	}
	if err := (hostterm.Passwords{Dir: f.Dir}).Set(ownerPassword, time.Now()); err != nil { // root
		t.Fatal(err)
	}
	const next = "the next password of the owner"
	if err := client.ChangePassword(ctx, Caller{}, ownerPassword, next); err != nil {
		t.Fatal(err)
	}
	if err := client.Off(ctx, Caller{}, ownerPassword); !errors.Is(err, hostterm.ErrPassword) {
		t.Fatalf("the password of before: %v", err)
	}
	if err := client.Off(ctx, Caller{}, next); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(f.Dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("this is left: %v, %v", entries, err)
	}
	if _, err := os.Stat(f.Record); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the record is still there: %v", err)
	}
	for what, err := range map[string]error{"off": client.Off(ctx, Caller{}, next), "send": client.Send(ctx, Caller{}, ""), "password": client.ChangePassword(ctx, Caller{}, next, ownerPassword)} {
		if !errors.Is(err, ErrOff) {
			t.Errorf("%s when it is off: %v", what, err)
		}
	}
}

func TestAChangeOfTheSamePlace(t *testing.T) {
	f := newFixture(t)
	backupfiletest.MakeSet(t, f.catalog, setID(1), time.Now().Add(-time.Hour), backupwork.ByTimer, true)
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	f.until("there", there(setID(1)))
	same := choice()
	same.Place.KeyID, same.Place.Secret, same.FilePassword, same.KeepDays, same.AfterOwn = "", "", "", 30, true
	if err := client.Save(ctx, Caller{}, ownerPassword, same); err != nil {
		t.Fatal(err)
	}
	s, err := Load(f.Dir)
	if err != nil || s.Place.Secret != "topsecret" || s.Place.KeyID != "AKIA1" || s.FilePassword != filePassword || s.KeepDays != 30 || !s.AfterOwn {
		t.Fatalf("%+v, %v", s, err)
	}
	record := f.record()
	if record.KeepDays != 30 || !record.AfterOwn || record.Good == nil {
		t.Fatalf("%+v", record)
	}
	// Locked with another password, the same backup goes once more.
	same.FilePassword = "another password of the file"
	if err := client.Save(ctx, Caller{}, ownerPassword, same); err != nil {
		t.Fatal(err)
	}
	f.until("sent again", func(backupwork.Copies) bool { f.place.Lock(); defer f.place.Unlock(); return f.place.puts == 2 })
	same.FilePassword = "short"
	var field ChoiceError
	if err := client.Save(ctx, Caller{}, ownerPassword, same); !errors.As(err, &field) || field.Field != "file_password" {
		t.Fatal(err)
	}
}

func TestWhatIsWrongWithAPlaceIsSaid(t *testing.T) {
	f := newFixture(t)
	client, _ := f.serve()
	refused := func(code string) error { return &copystore.Error{Code: code, Detail: "x"} }
	for what, code := range map[string]string{
		"connect": copystore.AddressUnknown, "put": copystore.WriteRefused, "open": copystore.ReadRefused, "list": copystore.ListRefused, "delete": copystore.DeleteRefused,
	} {
		f.place.set(what, refused(code))
		var place *copystore.Error
		if err := client.Test(ctx, choice()); !errors.As(err, &place) || place.Code != code || place.Detail != "x" {
			t.Errorf("%s: %v", what, err)
		}
		if err := client.Save(ctx, Caller{}, ownerPassword, choice()); copystore.CodeOf(err) != code {
			t.Errorf("save with %s: %v", what, err)
		}
		f.place.set(what, nil)
	}
	if _, err := Load(f.Dir); !errors.Is(err, ErrOff) {
		t.Fatalf("a place that does not work was saved: %v", err)
	}
	// Who wants nothing to be deleted needs no right for it.
	keeps := choice()
	keeps.KeepDays = 0
	f.place.set("list", refused(copystore.ListRefused))
	f.place.set("delete", refused(copystore.DeleteRefused))
	if err := client.Test(ctx, keeps); err != nil {
		t.Fatal(err)
	}
	f.place.set("list", nil)
	f.place.set("delete", nil)
	if err := client.Test(ctx, choice()); err != nil || len(f.place.names()) != 0 {
		t.Fatalf("%v, %v", err, f.place.names())
	}
}

func TestTheKeyForSFTP(t *testing.T) {
	f := newFixture(t)
	client, _ := f.serve()
	key, err := client.Key(ctx)
	if err != nil || !strings.HasPrefix(key, "ssh-ed25519 ") {
		t.Fatalf("%q, %v", key, err)
	}
	if again, err := client.Key(ctx); err != nil || again != key {
		t.Fatalf("%q, %v", again, err)
	}
	sftp := choice()
	sftp.Place = copystore.Place{Kind: copystore.KindSFTP, Address: "backup.example.com", User: "backup", SignIn: copystore.SignInKey, HostKey: strings.TrimSuffix(key, " redgres")}
	if err := client.Save(ctx, Caller{}, ownerPassword, sftp); err != nil {
		t.Fatal(err)
	}
	f.place.Lock()
	private := f.place.opened.PrivateKey
	f.place.Unlock()
	if public, err := copystore.PublicKey(private, keyComment); err != nil || public != key {
		t.Fatalf("it signs in with another key: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(f.Dir, settingsName)); bytes.Contains(raw, []byte("PRIVATE")) {
		t.Fatal("the key stands in the settings, too")
	}
}

func TestAfterABackup(t *testing.T) {
	f := newFixture(t)
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	if err := client.Send(ctx, Caller{}, ""); !errors.Is(err, ErrNothing) {
		t.Fatalf("without a backup: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	backupfiletest.MakeSet(t, f.catalog, setID(1), now.Add(-3*time.Hour), backupwork.ByTimer, true)
	if err := send(client, setID(1)); err != nil {
		t.Fatal(err)
	}
	f.until("there", there(setID(1)))
	// One by hand stays here, unless the owner wants it or asks for it.
	backupfiletest.MakeSet(t, f.catalog, setID(2), now.Add(-2*time.Hour), backupwork.ByOwner, true)
	if err := send(client, setID(2)); err != nil {
		t.Fatal(err)
	}
	backupfiletest.MakeSet(t, f.catalog, setID(3), now.Add(-time.Hour), backupwork.ByTimer, false, "redis.rdb", "redis-users.acl")
	time.Sleep(200 * time.Millisecond)
	if err := send(client, setID(3)); err != nil {
		t.Fatal(err)
	}
	record := f.until("there", there(setID(3)))
	if f.place.puts != 2 || record.Tested.Name != nameFor(now.Add(-3*time.Hour)) {
		t.Fatalf("%d puts, tested %+v", f.place.puts, record.Tested)
	}
	data := f.place.files[record.Good.Name]
	file, err := backupfile.Open(bytes.NewReader(data), int64(len(data)), filePassword)
	if err != nil || file.Contents().Tested != "failed" || slices.ContainsFunc(file.Contents().Files, func(one backupwork.File) bool { return one.Name == "redis.rdb" }) {
		t.Fatalf("%v, %+v", err, file)
	}
	backupfiletest.MakeSet(t, f.catalog, setID(4), now, backupwork.ByOwner, true)
	if err := send(client, ""); err != nil {
		t.Fatal(err)
	}
	f.until("there", there(setID(4)))
	if err := client.Send(ctx, Caller{}, "../../etc"); err == nil {
		t.Fatal("a path was taken for a backup")
	}
}

// While a backup is tested, its folder still belongs to root and nobody can send it. The
// one before it goes.
func TestABackupThatIsStillTestedIsPassedOver(t *testing.T) {
	f := newFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	backupfiletest.MakeSet(t, f.catalog, setID(2), now, backupwork.ByOwner, true)
	f.HandedOver = func(info fs.FileInfo) error {
		if info.IsDir() && info.Name() == setID(2) {
			return errors.New("it belongs to root")
		}
		return nil
	}
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	if err := client.Send(ctx, Caller{}, ""); !errors.Is(err, ErrNothing) {
		t.Fatalf("with only that one: %v", err)
	}
	backupfiletest.MakeSet(t, f.catalog, setID(1), now.Add(-time.Hour), backupwork.ByTimer, true)
	if err := send(client, ""); err != nil {
		t.Fatal(err)
	}
	if record := f.until("there", there(setID(1))); record.Last.Failed != "" {
		t.Fatalf("%+v", record.Last)
	}
	// The same when a new place is saved, which asks for the newest later.
	other := choice()
	other.Place.Bucket = "other-backups"
	if err := client.Save(ctx, Caller{}, ownerPassword, other); err != nil {
		t.Fatal(err)
	}
	if record := f.until("there as well", func(c backupwork.Copies) bool { return c.Bucket == "other-backups" && there(setID(1))(c) }); record.Last.Failed != "" {
		t.Fatalf("%+v", record.Last)
	}
}

// Whoever sets up the copies while the first backup is made gets a copy of it, also when it
// is one by hand. The next one by hand stays here.
func TestTheFirstBackupGoesInAnyCase(t *testing.T) {
	f := newFixture(t)
	f.HandedOver = func(fs.FileInfo) error { return errors.New("it belongs to root") }
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	backupfiletest.MakeSet(t, f.catalog, setID(1), now.Add(-time.Hour), backupwork.ByOwner, true)
	if err := send(client, setID(1)); err != nil {
		t.Fatal(err)
	}
	f.until("there", there(setID(1)))
	backupfiletest.MakeSet(t, f.catalog, setID(2), now, backupwork.ByOwner, true)
	if err := send(client, setID(2)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if names := f.place.names(); len(names) != 1 {
		t.Fatalf("%v", names)
	}
}

func nameFor(at time.Time) string { return "redgres-shop-1-" + at.Format(nameTime) + "-1f2e3d4c.age" }

func TestACopyThatFails(t *testing.T) {
	f := newFixture(t)
	f.pauses = []time.Duration{100 * time.Millisecond, 100 * time.Millisecond}
	now := time.Now().UTC().Truncate(time.Second)
	backupfiletest.MakeSet(t, f.catalog, setID(1), now.Add(-3*time.Hour), backupwork.ByTimer, true)
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	good := f.until("there", there(setID(1))).Good

	// A line that is gone comes back: the same again, some times.
	f.place.set("put", &copystore.Error{Code: copystore.NoConnection, Soon: true})
	backupfiletest.MakeSet(t, f.catalog, setID(2), now.Add(-2*time.Hour), backupwork.ByTimer, true)
	if err := send(client, setID(2)); err != nil {
		t.Fatal(err)
	}
	record := f.until("tried three times", func(c backupwork.Copies) bool {
		return c.Last != nil && c.Last.Tries == 3 && c.Last.Failed == copystore.NoConnection
	})
	if record.Last.Again != nil || record.Good.Name != good.Name || record.Last.Backup != setID(2) {
		t.Fatalf("%+v", record.Last)
	}
	// A key that was deleted does not come back by itself.
	f.place.set("put", &copystore.Error{Code: copystore.KeyRefused})
	if err := send(client, ""); err != nil {
		t.Fatal(err)
	}
	if record = f.until("refused", failedWith(copystore.KeyRefused)); record.Last.Again != nil || record.Last.Tries != 1 {
		t.Fatalf("%+v", record.Last)
	}
	f.place.set("put", nil)
	// A backup that is damaged here is not the fault of the place.
	if err := os.WriteFile(filepath.Join(f.catalog, setsFolder, setID(2), "postgres-0001.dump"), bytes.Repeat([]byte{1}, 5000*(18+32)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := send(client, ""); err != nil {
		t.Fatal(err)
	}
	f.until("damaged", failedWith(backupwork.CopyBackup))
	if names := f.place.names(); len(names) != 1 {
		t.Fatalf("%v", names)
	}
}

func TestOnlyOneCopyAtATime(t *testing.T) {
	f := newFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	client, _ := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	f.place.hold, f.place.held = make(chan struct{}), make(chan struct{}, 9)
	for n := byte(1); n <= 4; n++ {
		backupfiletest.MakeSet(t, f.catalog, setID(n), now.Add(time.Duration(n)*time.Minute-time.Hour), backupwork.ByTimer, true)
		if err := send(client, setID(n)); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			<-f.place.held // it is on its way when the others come
			if err := client.Send(ctx, Caller{}, setID(1)); !errors.Is(err, ErrRunning) {
				t.Fatal(err)
			}
		}
	}
	close(f.place.hold)
	f.until("there", there(setID(4)))
	if f.place.puts != 2 {
		t.Fatalf("%d copies instead of the first and the newest", f.place.puts)
	}
}

func TestTurningOffEndsWhatIsOnItsWay(t *testing.T) {
	f := newFixture(t)
	backupfiletest.MakeSet(t, f.catalog, setID(1), time.Now().Add(-time.Hour), backupwork.ByTimer, true)
	f.place.hold, f.place.held = make(chan struct{}), make(chan struct{}, 9)
	client, end := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	<-f.place.held
	if err := client.Off(ctx, Caller{}, ownerPassword); err != nil {
		t.Fatal(err)
	}
	end()
	if _, err := os.Stat(f.Record); !errors.Is(err, fs.ErrNotExist) || len(f.place.names()) != 0 {
		t.Fatalf("%v, %v", err, f.place.names())
	}
}

// The helper was stopped, or the power went: the next start goes on.
func TestAfterAStop(t *testing.T) {
	f := newFixture(t)
	f.pauses = []time.Duration{50 * time.Millisecond}
	backupfiletest.MakeSet(t, f.catalog, setID(1), time.Now().Add(-time.Hour), backupwork.ByTimer, true)
	f.place.hold, f.place.held = make(chan struct{}), make(chan struct{}, 9)
	client, end := f.serve()
	if err := client.Save(ctx, Caller{}, ownerPassword, choice()); err != nil {
		t.Fatal(err)
	}
	<-f.place.held
	if now := f.record(); !now.Running("this start") || now.Running("another start") {
		t.Fatal("the record does not say that it is under way")
	}
	end()
	if record := f.record(); record.Last.Failed != backupwork.CopyInterrupted || record.Last.Again == nil {
		t.Fatalf("%+v", record.Last)
	}
	// Nobody could write an end of the last try. When the helper alone went down, the copy may
	// be what ends it, and the pauses count.
	f.pauses = []time.Duration{50 * time.Millisecond, time.Hour, 2 * time.Hour}
	record := f.record()
	record.Last.EndedAt, record.Last.Failed, record.Last.Again, record.Last.Tries = nil, "", nil, len(f.pauses)+1
	if err := writeJSON(f.Record, record, 0o644); err != nil {
		t.Fatal(err)
	}
	close(f.place.hold)
	next, _ := f.nextHelper()
	if last := next.record().Last; last.Failed != backupwork.CopyInterrupted || last.Again == nil || time.Until(*last.Again) < time.Hour {
		t.Fatalf("%+v", last)
	}
	// After a power cut it goes at once.
	record.BootID = "another start"
	if err := writeJSON(f.Record, record, 0o644); err != nil {
		t.Fatal(err)
	}
	next, _ = f.nextHelper()
	done := next.until("there", there(setID(1)))

	// Nothing is left to do, so nobody is asked. This one would not answer. The helper still
	// writes to its own record after the copy is there, so this is a file apart.
	nobody, apart := Client{filepath.Join(t.TempDir(), "s")}, filepath.Join(t.TempDir(), "copies.json")
	if err := writeJSON(apart, &done, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(Resume(ctx, apart, nobody), Resume(ctx, filepath.Join(t.TempDir(), "none.json"), nobody)); err != nil {
		t.Fatal(err)
	}
	for what, record := range map[string]string{"a damaged record is not told": "{", "the first copy to a place is forgotten": "{}"} {
		if err := os.WriteFile(apart, []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := Resume(ctx, apart, nobody); err == nil {
			t.Fatal(what)
		}
	}
}

func TestTheHelperGoesWhenThereIsNothingToDo(t *testing.T) {
	f := newFixture(t)
	f.idleExit = 100 * time.Millisecond
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(shortDir(t), "s"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- f.Serve(ctx, listener) }()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Minute):
		t.Fatal("it stays")
	}
}

func shortDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "rc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestOldCopiesGo(t *testing.T) {
	f := newFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	old := func(days int) string { return nameFor(now.AddDate(0, 0, -days)) }
	for days := 1; days <= 9; days++ {
		f.place.files[old(days)] = nil
	}
	foreign := []string{strings.Replace(old(9), "1f2e3d4c", "ffffffff", 1), strings.Replace(old(9), "shop-1", "shop-2", 1), "holiday.mov", "redgres-shop-1-2020-01-01.age"}
	for _, name := range foreign {
		f.place.files[name] = nil
	}
	backupfiletest.MakeSet(t, f.catalog, setID(1), now, backupwork.ByTimer, true)
	client, _ := f.serve()
	three := choice()
	three.KeepDays = 3
	if err := client.Save(ctx, Caller{}, ownerPassword, three); err != nil {
		t.Fatal(err)
	}
	want := slices.Sorted(slices.Values(append([]string{old(0), old(1), old(2)}, foreign...)))
	f.until("cleaned up", func(backupwork.Copies) bool { return slices.Equal(f.place.names(), want) })

	// What cannot be deleted stays, and the copy counts all the same.
	f.place.files[old(9)] = nil
	f.place.set("delete", &copystore.Error{Code: copystore.DeleteRefused})
	backupfiletest.MakeSet(t, f.catalog, setID(2), now.Add(time.Second), backupwork.ByTimer, true)
	if err := send(client, setID(2)); err != nil {
		t.Fatal(err)
	}
	record := f.until("told", func(c backupwork.Copies) bool { return c.NotDeleted == copystore.DeleteRefused })
	if record.Good.Backup != setID(2) || record.Last.Failed != "" {
		t.Fatalf("%+v", record)
	}
}

func TestWhichCopiesAreTooOld(t *testing.T) {
	at := func(day, hour int) string { return nameFor(time.Date(2026, 12, day, hour, 0, 0, 0, time.UTC)) }
	list := []string{at(28, 22), at(28, 12), at(28, 2), at(27, 22), at(27, 2), at(26, 23), at(26, 22), at(26, 2), at(25, 22), at(25, 2), at(24, 22)}
	now := time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		days      int
		protected string
		want      []string
	}{
		"nothing is deleted": {0, "", nil},
		// Two days are the last 48 hours, and of the third day the newest stays anyway.
		"one day":       {1, "", []string{at(26, 22), at(26, 2), at(25, 22), at(25, 2), at(24, 22)}},
		"four days":     {4, "", []string{at(26, 22), at(26, 2), at(25, 2), at(24, 22)}},
		"the last good": {1, at(24, 22), []string{at(26, 22), at(26, 2), at(25, 22), at(25, 2)}},
		"many days":     {30, "", []string{at(26, 22), at(26, 2), at(25, 2)}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tooOld(list, test.days, now, test.protected); !slices.Equal(got, test.want) {
				t.Fatalf("got  %v\nwant %v", got, test.want)
			}
		})
	}
	// Those from a wrong clock, or made up, take the place of none.
	future := []string{at(28, 2), at(27, 2), at(26, 2), at(25, 2)}
	for year := 2090; year < 2099; year++ {
		future = append(future, nameFor(time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)))
	}
	if got := tooOld(future, 3, now); !slices.Equal(got, []string{at(25, 2)}) {
		t.Fatal(got)
	}
}

func TestNames(t *testing.T) {
	set := &backupfile.Set{Server: "DB_1.Example.com", MadeAt: time.Date(2026, 12, 28, 2, 41, 7, 9, time.UTC)}
	name := nameOf(set, "1f2e3d4c")
	if name != "redgres-db-1-2026-12-28-024107-1f2e3d4c.age" {
		t.Fatal(name)
	}
	if known, ok := ReadName(name); !ok || known.Server != "db-1" || known.Sender != "1f2e3d4c" || !known.MadeAt.Equal(set.MadeAt.Truncate(time.Second)) {
		t.Fatalf("%+v", known)
	}
	for _, other := range []string{"", "redgres-db1-2026-12-28.age", name + ".part", "../" + name, "redgres-db1-2026-13-28-024107-1f2e3d4c.age"} {
		if IsCopy(other) {
			t.Errorf("%q is taken for a copy", other)
		}
	}
	file := filepath.Join(t.TempDir(), "machine-id")
	if err := os.WriteFile(file, []byte("0123456789abcdef0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, b := Sender(file), Sender(filepath.Join(t.TempDir(), "none")); len(a) != 8 || len(b) != 8 || a == b || strings.Contains("0123456789abcdef0123456789abcdef", a) {
		t.Fatalf("%q, %q", a, b)
	}
}
