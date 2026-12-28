package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupfile/backupfiletest"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/hostterm"
)

// otherPlace is a storage in the memory. Each opening of a file takes one of breaks: so
// many bytes come before the line breaks.
type otherPlace struct {
	files  map[string][]byte
	breaks []int
	opened []copystore.Place
	starts []int64
	refuse error // the next connection
	list   error // what the key says to a list
}

var errLine = &copystore.Error{Code: copystore.NoConnection}

func (p *otherPlace) open(_ context.Context, _ string, at copystore.Place, _ copystore.Options) (copystore.Store, error) {
	p.opened = append(p.opened, at)
	if err := p.refuse; err != nil {
		p.refuse = nil
		return nil, err
	}
	return p, nil
}

func (p *otherPlace) List(_ context.Context, ours func(string) bool) (out []copystore.File, _ error) {
	for name, content := range p.files {
		if ours(name) {
			out = append(out, copystore.File{Name: name, Size: int64(len(content))})
		}
	}
	return out, p.list
}

func (p *otherPlace) Size(_ context.Context, name string) (int64, error) {
	content, ok := p.files[name]
	if !ok {
		return 0, &copystore.Error{Code: copystore.NotThere}
	}
	return int64(len(content)), nil
}

func (p *otherPlace) Open(_ context.Context, name string, from int64) (io.ReadCloser, error) {
	p.starts = append(p.starts, from)
	content := p.files[name][from:]
	if len(p.breaks) == 0 {
		return io.NopCloser(bytes.NewReader(content)), nil
	}
	some := p.breaks[0]
	p.breaks = p.breaks[1:]
	return io.NopCloser(io.MultiReader(bytes.NewReader(content[:some]), failingReader{errLine})), nil
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func (*otherPlace) Put(context.Context, string, int64, io.Reader) error {
	return errors.New("not here")
}
func (*otherPlace) Delete(context.Context, string) error           { return errors.New("not here") }
func (*otherPlace) Clean(context.Context, func(string) bool) error { return nil }
func (*otherPlace) Close() error                                   { return nil }

// copiesTest is the command on a server with backups in catalog. typed is what the owner
// answers, one after the other.
type copiesTest struct {
	*testing.T
	copiesCommand
	place    *otherPlace
	home     string
	folder   string // of the backups
	untested string // the ID of one that is still being tested
	typed    []string
	out, say *bytes.Buffer
}

func newCopiesTest(t *testing.T, typed ...string) *copiesTest {
	t.Helper()
	base := t.TempDir()
	c := &copiesTest{T: t, place: &otherPlace{files: map[string][]byte{}}, home: filepath.Join(base, "home"), folder: filepath.Join(base, "backups"), typed: typed, out: &bytes.Buffer{}, say: &bytes.Buffer{}}
	dir := filepath.Join(base, "copies")
	for _, folder := range []string{dir, c.home, filepath.Join(c.folder, "sets")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	answer := func(question string) (string, error) {
		if len(c.typed) == 0 {
			return "", errors.New("nobody answers " + question)
		}
		next := c.typed[0]
		c.typed = c.typed[1:]
		return next, nil
	}
	c.copiesCommand = copiesCommand{
		dir: dir, record: filepath.Join(base, "copies.json"), passwords: hostterm.Passwords{Dir: dir}, database: filepath.Join(base, "redgres.db"),
		stop:    func(context.Context) (bool, error) { return false, nil },
		catalog: func() (string, error) { return c.folder, nil }, vaultKey: func() ([]byte, error) { return []byte("key"), nil }, allowed: func(fs.FileInfo) error { return nil },
		handedOver: func(info fs.FileInfo) error {
			if info.Name() == c.untested {
				return errors.New("it still belongs to root")
			}
			return nil
		},
		open: c.place.open, line: answer, secret: answer, pause: func(ctx context.Context, _ int) error { return ctx.Err() },
		out: c.out, say: c.say,
	}
	return c
}

func (c *copiesTest) in(name string) string { return filepath.Join(c.home, name) }

func (c *copiesTest) fails(err error, text string) {
	c.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		c.Errorf("err = %v, want %q", err, text)
	}
}

func (c *copiesTest) settings() {
	c.Helper()
	const settings = `{"version":1,"place":{"kind":"s3","address":"s3.example.com","bucket":"shop-backups","folder":"db1","key_id":"AKIA1","secret":"topsecret"},"file_password":"` + filePassword + `","keep_days":14}`
	if err := os.WriteFile(filepath.Join(c.dir, "settings.json"), []byte(settings), 0o600); err != nil {
		c.Fatal(err)
	}
}

func TestExportWritesTheFileOfADownload(t *testing.T) {
	c := newCopiesTest(t)
	c.fails(c.export(t.Context(), []string{c.in("x.age")}), "no backup on this server yet")
	older, newest := strings.Repeat("a", 32), strings.Repeat("b", 32)
	backupfiletest.MakeSet(t, c.folder, newest, madeAt, backupwork.ByTimer, true)
	backupfiletest.MakeSet(t, c.folder, older, madeAt.Add(-24*time.Hour), backupwork.ByOwner, false)

	path := c.in("backup.age")
	c.typed = []string{filePassword, filePassword}
	if err := c.export(t.Context(), []string{path}); err != nil {
		t.Fatal(err)
	}
	backupIn := func(raw []byte) string {
		t.Helper()
		reader, err := backupfile.Open(bytes.NewReader(raw), int64(len(raw)), filePassword)
		if err != nil {
			t.Fatal(err)
		}
		return reader.Contents().Backup
	}
	raw, err := os.ReadFile(path)
	if err != nil || backupIn(raw) != newest {
		t.Fatalf("not the newest one: %v", err)
	}
	if text := c.say.String(); !strings.Contains(text, "The backup of 25 Dec 2026, 14:05 UTC") || !strings.Contains(text, "Without its password nobody can open it") {
		t.Fatalf("%s", text)
	}

	// Into a pipe, one by its ID, with the password from a file.
	if err := os.WriteFile(c.in("password"), []byte(filePassword+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.export(t.Context(), []string{"--backup", older, "--password-file", c.in("password"), "-"}); err != nil {
		t.Fatal(err)
	}
	if backupIn(c.out.Bytes()) != older {
		t.Fatal("not the one that was named")
	}
	// The newest is still being tested, so the one before it is what there is.
	c.out.Reset()
	c.untested = newest
	if err := c.export(t.Context(), []string{"--password-file", c.in("password"), "-"}); err != nil || backupIn(c.out.Bytes()) != older {
		t.Fatalf("while the newest is tested: %v", err)
	}
	c.untested = ""

	c.typed = []string{filePassword, filePassword}
	c.fails(c.export(t.Context(), []string{path}), "exists already")
	c.typed = []string{"short"}
	c.fails(c.export(t.Context(), []string{c.in("2.age")}), "15 to 128")
	c.typed = []string{filePassword, filePassword + "!"}
	c.fails(c.export(t.Context(), []string{c.in("2.age")}), "not the same")
	c.fails(c.export(t.Context(), []string{"--backup", strings.Repeat("c", 32), c.in("2.age")}), "cannot be sent")
	for _, args := range [][]string{nil, {"a", "b"}, {"--backup", "../x", "a"}, {"--password", "x", "a"}} {
		c.fails(c.export(t.Context(), args), exportUsage)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := c.export(stopped, []string{"--password-file", c.in("password"), c.in("2.age")}); err == nil {
		t.Error("a stopped one succeeded")
	}
	if left, _ := filepath.Glob(c.in("2.age*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

const (
	copyOne = "redgres-db1-2026-12-26-024100-1f2e3d4c.age"
	copyTwo = "redgres-db1-2026-12-27-024100-1f2e3d4c.age"
	copyOld = "redgres-old-2025-01-01-000000-00000000.age"
)

func TestTheListOfTheCopies(t *testing.T) {
	c := newCopiesTest(t)
	if err := c.list(t.Context()); err != nil || !strings.Contains(c.out.String(), "No copies leave this server by themselves") {
		t.Fatalf("%v %s", err, c.out)
	}
	c.out.Reset()
	c.settings()
	if err := c.list(t.Context()); err != nil || !strings.Contains(c.out.String(), "There is no copy yet") {
		t.Fatalf("%v %s", err, c.out)
	}
	c.out.Reset()
	c.place.files = map[string][]byte{copyOne: make([]byte, 2048), copyTwo: make([]byte, 3<<20), "holiday.jpg": nil}
	record := `{"last":{"started_at":"2026-12-28T02:41:00Z","ended_at":"2026-12-28T02:42:00Z","failed":"no_room","again":"2026-12-28T02:47:00Z"},"good":{"made_at":"2026-12-27T02:41:00Z","bytes":3145728},"not_deleted":"delete_refused"}`
	if err := os.WriteFile(c.record, []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.list(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := `Copies go to the bucket shop-backups at s3.example.com, folder db1.
The last one, at 28 Dec 2026, 02:41 UTC, did not work: there is no room left at the other place
It is tried again at 28 Dec 2026, 02:47 UTC.
The last complete one is of 27 Dec 2026, 02:41 UTC, 3 MB.
Old ones could not be deleted there: the key may not delete there

2026-12-27 02:41 UTC        3 MB  ` + copyTwo + `
2026-12-26 02:41 UTC        2 KB  ` + copyOne + `

Bring one back with: sudo ` + installedBinary + ` backup fetch NAME
`
	if got := c.out.String(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	// The look of every half hour goes on with what was cut off, later than the record says.
	c.out.Reset()
	record = strings.Replace(record, "no_room", backupwork.CopyInterrupted, 1)
	if err := os.WriteFile(c.record, []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := c.list(t.Context()); err != nil || !strings.Contains(c.out.String(), "\nIt goes on by itself within half an hour.\n") || strings.Contains(c.out.String(), "It is tried again") {
		t.Fatalf("%v %s", err, c.out)
	}
	// Nobody could write an end when the server went down.
	for boot, want := range map[string]string{"this start": "One is under way since 28 Dec 2026, 02:41 UTC: 1 KB of 2 KB.\n", "another start": "did not work: the server or the service was stopped meanwhile\nIt goes on by itself within half an hour.\n"} {
		c.out.Reset()
		c.boot, record = "this start", `{"boot_id":"`+boot+`","last":{"started_at":"2026-12-28T02:41:00Z","sent":1024,"bytes":2048}}`
		if err := os.WriteFile(c.record, []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := c.list(t.Context()); err != nil || !strings.Contains(c.out.String(), want) {
			t.Fatalf("%v %s", err, c.out)
		}
	}
	c.place.refuse = &copystore.Error{Code: copystore.WrongRegion, Detail: "eu-west-1"}
	c.fails(c.list(t.Context()), "another region: eu-west-1")
}

func TestFetchGoesOnAfterABrokenLine(t *testing.T) {
	c := newCopiesTest(t)
	c.settings()
	content := bytes.Repeat([]byte("0123456789"), 5000)
	c.place.files = map[string][]byte{copyOne: []byte("the older one"), copyTwo: content}
	c.place.breaks = []int{1000, 0, 0, 20000}
	path := c.in("back.age")
	if err := c.fetch(t.Context(), []string{copyTwo, "--to", path}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
	if want := []int64{0, 1000, 1000, 1000, 21000}; !slices.Equal(c.place.starts, want) {
		t.Fatalf("it began at %v, want %v", c.place.starts, want)
	}
	if text := c.say.String(); !strings.Contains(text, "restore "+shellName(path, func(string) bool { return true })) {
		t.Fatalf("it does not say what comes next: %s", text)
	}
	c.fails(c.fetch(t.Context(), []string{copyTwo, "--to", path}), "exists already")

	// It gives up after some tries, and the next call goes on with what is there.
	c.place.breaks = append([]int{300}, make([]int, fetchTries+1)...)
	next := c.in("next.age")
	c.fails(c.fetch(t.Context(), []string{"--to", next, copyTwo}), "goes on from there")
	c.place.breaks, c.place.starts = nil, nil
	if err := c.fetch(t.Context(), []string{"--to", next, copyTwo}); err != nil || !slices.Equal(c.place.starts, []int64{0, 300}) {
		t.Fatalf("%v, began at %v", err, c.place.starts)
	}
	if got, err := os.ReadFile(next); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}

	// What came of another copy is no beginning of this one.
	third := c.in("third.age")
	if err := os.WriteFile(third+halfFile, []byte("half of another one"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.place.starts = nil
	if err := c.fetch(t.Context(), []string{"--to", third, copyTwo}); err != nil || !slices.Equal(c.place.starts, []int64{0, 0}) {
		t.Fatalf("%v, began at %v", err, c.place.starts)
	}
	if got, err := os.ReadFile(third); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("%d bytes, %v", len(got), err)
	}

	// Without a name it asks, with the newest one first.
	c.typed = []string{"2"}
	if err := c.fetch(t.Context(), []string{"--to", c.in("asked.age")}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(c.in("asked.age")); string(got) != "the older one" {
		t.Fatalf("%q", got)
	}
	c.typed = []string{"3"}
	c.fails(c.fetch(t.Context(), nil), "not one of the numbers")
	c.fails(c.fetch(t.Context(), []string{copyOld}), "is not there")
	c.fails(c.fetch(t.Context(), []string{"../etc/passwd"}), fetchUsage)
	c.fails(c.fetch(t.Context(), []string{copyOne, copyTwo}), fetchUsage)
	c.place.files = nil
	c.fails(c.fetch(t.Context(), nil), "no copy at this place")
}

// On a new server nobody has said where the copies are.
// A key that may only write and read is a good choice, and the test of the console takes it.
// Nobody can list with it, but whoever has the name of a copy gets it back.
func TestFetchWithAKeyThatMayNotList(t *testing.T) {
	c := newCopiesTest(t)
	c.settings()
	c.place.files, c.place.list = map[string][]byte{copyTwo: []byte("a copy")}, &copystore.Error{Code: copystore.ListRefused}
	const hint = "redgres backup fetch NAME"
	c.fails(c.list(t.Context()), hint)
	c.fails(c.fetch(t.Context(), []string{"--to", c.in("a.age")}), hint)
	c.fails(c.fetch(t.Context(), []string{copyOne, "--to", c.in("a.age")}), "the file is not there")
	if err := c.fetch(t.Context(), []string{copyTwo, "--to", c.in("a.age")}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(c.in("a.age")); err != nil || string(got) != "a copy" {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestFetchOnANewServer(t *testing.T) {
	c := newCopiesTest(t, "", " https://S3.example.com/", "shop-backups", "", "", "AKIA1", "topsecret")
	c.place.files = map[string][]byte{copyTwo: []byte("a copy")}
	if err := c.fetch(t.Context(), []string{"--to", c.in("s3.age")}); err != nil {
		t.Fatal(err)
	}
	if got := c.place.opened[0]; got.Kind != copystore.KindS3 || got.Address != "s3.example.com" || got.Bucket != "shop-backups" || got.KeyID != "AKIA1" || got.Secret != "topsecret" {
		t.Fatalf("%+v", got)
	}
	if left, _ := os.ReadDir(c.dir); len(left) != 0 {
		t.Fatalf("it kept something: %v", left)
	}

	_, hostKey, err := copystore.NewKey("")
	if err != nil {
		t.Fatal(err)
	}
	hostKey = strings.TrimSpace(hostKey)
	sftp := []string{"2", "backup.example.com:23", "u1", "copies"}
	c.place.refuse, c.place.opened = &copystore.Error{Code: copystore.HostKeyNew, Detail: hostKey}, nil
	c.typed = append(slices.Clone(sftp), "", "", "y") // no password, so with a key
	if err := c.fetch(t.Context(), []string{"--to", c.in("sftp.age")}); err != nil {
		t.Fatal(err)
	}
	if got := c.place.opened; len(got) != 2 || got[0].HostKey != "" || got[1].HostKey != hostKey || got[1].SignIn != copystore.SignInKey || len(got[1].PrivateKey) == 0 {
		t.Fatalf("%+v", got)
	}
	if text := c.say.String(); !strings.Contains(text, "ssh-ed25519 ") || !strings.Contains(text, copystore.Fingerprint(hostKey)) || !strings.Contains(text, "ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub\n") {
		t.Fatalf("%s", text)
	}

	c.place.refuse, c.place.opened = &copystore.Error{Code: copystore.HostKeyNew, Detail: hostKey}, nil
	c.typed = append(slices.Clone(sftp), "a password", "")
	c.fails(c.fetch(t.Context(), []string{"--to", c.in("no.age")}), "nothing was sent to it")
	if len(c.place.opened) != 1 || c.place.opened[0].SignIn != copystore.SignInPassword {
		t.Fatalf("%+v", c.place.opened)
	}
	c.typed = []string{"", "s3.example.com", "Not A Bucket", "", "", "x", "y"}
	c.fails(c.fetch(t.Context(), nil), "cannot be the name of the bucket")
	c.typed = []string{"3"}
	c.fails(c.fetch(t.Context(), nil), "not one of the numbers")
	c.typed = nil
	c.fails(c.fetch(t.Context(), nil), "nobody answers")
}

func TestThePasswordForTheCopies(t *testing.T) {
	c := newCopiesTest(t, consolePassword)
	hash := consoleHash(t)
	c.ownerHash = func(context.Context) (string, error) { return hash, nil }
	c.fails(c.newPassword(t.Context()), "no copies leave this server")
	if err := c.passwords.Set("the password of before", time.Now()); err != nil {
		t.Fatal(err)
	}
	c.typed = []string{"another password"}
	c.fails(c.newPassword(t.Context()), "not the password of the console")
	if err := c.passwords.Check("the password of before", time.Now()); err != nil {
		t.Fatal(err)
	}
	c.typed = []string{consolePassword}
	if err := c.newPassword(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.passwords.Check(consolePassword, time.Now()); err != nil {
		t.Fatal(err)
	}

	// create-owner --replace gives the new one along.
	const next = "the next password of the console"
	other := filepath.Join(t.TempDir(), "copy.db")
	for _, path := range []string{c.database, other, c.record} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(c.follow(true, other, next), c.follow(false, c.database, next)); err != nil || !strings.Contains(c.say.String(), newCopiesPassword) {
		t.Fatalf("%v %s", err, c.say)
	}
	if err := c.passwords.Check(consolePassword, time.Now()); err != nil {
		t.Fatalf("changed without a reason: %v", err)
	}
	if err := c.follow(true, c.database, next); err != nil {
		t.Fatal(err)
	}
	if err := c.passwords.Check(next, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.dir, "password.json"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.fails(c.follow(true, c.database, next), newCopiesPassword)
	if err := c.passwords.Remove(); err != nil {
		t.Fatal(err)
	}
	if err := c.follow(true, c.database, next); err != nil {
		t.Fatalf("without copies: %v", err)
	}
}

func TestRootTurnsTheCopiesOff(t *testing.T) {
	c := newCopiesTest(t)
	if err := c.off(t.Context()); err != nil || !strings.Contains(c.out.String(), "No copies leave this server.") {
		t.Fatalf("%v %s", err, c.out)
	}
	c.settings()
	for _, path := range []string{c.record, filepath.Join(c.dir, "sftp-key"), filepath.Join(c.dir, "allowed-addresses")} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.passwords.Set(consolePassword, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.stop = func(context.Context) (bool, error) { return true, errors.New("systemd says no") }
	c.fails(c.off(t.Context()), "systemctl stop redgres-copies.service")
	if _, err := copies.Load(c.dir); err != nil {
		t.Fatalf("half turned off: %v", err)
	}
	c.stop = func(context.Context) (bool, error) { return true, nil }
	if err := c.off(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(c.record); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
	left, err := os.ReadDir(c.dir)
	if err != nil || len(left) != 1 || left[0].Name() != "allowed-addresses" {
		t.Errorf("left: %v, %v", left, err)
	}
}

// Every code has its words here. The texts of the console are tested the same way.
func TestEveryTroubleOfAPlaceHasWords(t *testing.T) {
	code := regexp.MustCompile(`(?m)^\t(\w+)\s+= "([a-z_]+)"`)
	var codes []string
	for path, part := range map[string][2]string{
		"../../internal/copystore/copystore.go": {"AddressUnknown", "NotThere"},
		"../../internal/backupwork/copies.go":   {"CopyBackup", "CopyAllowed"},
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		inside := false
		for _, found := range code.FindAllStringSubmatch(string(raw), -1) {
			inside = inside || found[1] == part[0]
			if inside {
				codes = append(codes, found[2])
			}
			if found[1] == part[1] {
				break
			}
		}
	}
	if len(codes) != 25 {
		t.Fatalf("%d codes: %v", len(codes), codes)
	}
	for _, code := range codes {
		if code != copystore.HostKeyNew && troubles[code] == "" { // that one is a question
			t.Errorf("%s has no words", code)
		}
	}
	if text := troubleText("internal", ""); !strings.Contains(text, "journalctl") {
		t.Errorf("%s", text)
	}
}
