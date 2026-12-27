package backupfile

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	backupset "github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

const (
	id       = "0123456789abcdef0123456789abcdef"
	password = "correct horse battery"
)

var made = time.Date(2026, 12, 25, 2, 31, 7, 123456789, time.UTC)

type memory map[string][]byte

func (m memory) open(name string) (io.ReadCloser, error) {
	body, ok := m[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(body)), nil
}

// backup makes contents that fit files with these sizes.
func backup(sizes ...int) (backupwork.Contents, memory) {
	c := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: id, MadeAt: made, Tested: "passed"}
	m := memory{}
	for i, size := range sizes {
		body := bytes.Repeat([]byte{byte('a' + i)}, size)
		sum := sha256.Sum256(body)
		f := backupwork.File{Name: "postgres-000" + string(rune('1'+i)) + ".dump", Bytes: int64(size), SHA256: hex.EncodeToString(sum[:]), Database: "shop" + string(rune('1'+i)), Verified: true}
		c.Files, m[f.Name] = append(c.Files, f), body
	}
	return c, m
}

func locked(t *testing.T, c backupwork.Contents, m memory) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := Write(t.Context(), &out, password, Source{Contents: c, Open: m.open}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// quick locks any plain text with a work factor that costs no time.
func quick(t *testing.T, plain []byte) []byte {
	t.Helper()
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		t.Fatal(err)
	}
	recipient.SetWorkFactor(10)
	return sealed(t, plain, recipient)
}

func sealed(t *testing.T, plain []byte, recipient age.Recipient) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := age.Encrypt(&out, recipient)
	if err == nil {
		_, err = w.Write(plain)
	}
	if err = errors.Join(err, w.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

type entry struct {
	*tar.Header
	body []byte
}

func archive(t *testing.T, c any, entries ...entry) []byte {
	t.Helper()
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, e := range append([]entry{{header(backupwork.ContentsName, int64(len(raw)), made), raw}}, entries...) {
		if err = errors.Join(err, w.WriteHeader(e.Header)); err == nil {
			_, err = w.Write(e.body)
		}
	}
	if err = errors.Join(err, w.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func entries(c backupwork.Contents, m memory) (list []entry) {
	for _, f := range c.Files {
		list = append(list, entry{header(f.Name, f.Bytes, made), m[f.Name]})
	}
	return list
}

func openFile(file []byte) (*Reader, error) {
	return Open(bytes.NewReader(file), int64(len(file)), password)
}

func folder(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func names(t *testing.T, root *os.Root) (list []string) {
	t.Helper()
	found, err := os.ReadDir(root.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range found {
		list = append(list, e.Name())
	}
	return list
}

func TestABackupComesBackAsItWas(t *testing.T) {
	c, m := backup(3, 0, 200_000, 512)
	file := locked(t, c, m)
	r, err := openFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Contents(); !got.MadeAt.Equal(c.MadeAt) || !slices.Equal(got.Files, c.Files) {
		t.Errorf("%+v", got)
	}
	for range 2 { // a second pass does not begin where the first one ended
		root, last := folder(t), int64(-1)
		if err := r.Extract(t.Context(), root, func(done int64) {
			if done < last {
				t.Errorf("progress went from %d to %d", last, done)
			}
			last = done
		}); err != nil {
			t.Fatal(err)
		}
		if last != 3+200_000+512 {
			t.Errorf("progress ended at %d", last)
		}
		for name, body := range m {
			if got, err := os.ReadFile(filepath.Join(root.Name(), name)); err != nil || !bytes.Equal(got, body) {
				t.Errorf("%s: %d bytes, %v", name, len(got), err)
			}
			if info, _ := root.Stat(name); runtime.GOOS != "windows" && info.Mode() != 0o600 {
				t.Errorf("%s has mode %v", name, info.Mode())
			}
		}
		raw, err := root.Open(backupwork.ContentsName)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := backupwork.ReadContents(raw); err != nil || !slices.Equal(again.Files, c.Files) {
			t.Errorf("contents.json: %+v, %v", again, err)
		}
		raw.Close()
	}
}

func TestTheSizeIsKnownBefore(t *testing.T) {
	raw, err := encode(func() backupwork.Contents { c, _ := backup(1); return c }())
	if err != nil {
		t.Fatal(err)
	}
	// Three blocks for the ends and heads, and the contents: this much is left of the
	// first piece.
	rest := piece - int(4*block+blocks(int64(len(raw))))
	for _, sizes := range [][]int{{1}, {511}, {512}, {513}, {rest}, {rest + 1}, {rest + piece}, {0, 70_000, 1, 0, 131_072}} {
		c, m := backup(sizes...)
		want, err := Size(c)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(locked(t, c, m)); int64(got) != want {
			t.Errorf("%v: %d bytes instead of %d", sizes, got, want)
		}
	}
}

func TestABigFileHasAHeadOfOneBlock(t *testing.T) {
	c, _ := backup(1)
	c.Files[0].Name = strings.Repeat("n", 64)
	c.Files[0].Bytes = 9 << 30
	var head bytes.Buffer
	if err := tar.NewWriter(&head).WriteHeader(header(c.Files[0].Name, c.Files[0].Bytes, made)); err != nil || head.Len() != block {
		t.Fatalf("%d bytes, %v", head.Len(), err)
	}
	if n, err := Size(c); err != nil || n < 9<<30 {
		t.Errorf("%d, %v", n, err)
	}
	c.Files = append(slices.Clone(c.Files), c.Files[0], c.Files[0])
	c.Files[1].Name, c.Files[1].Bytes = "a", 1<<62
	c.Files[2].Name, c.Files[2].Bytes = "b", 1<<62
	if n, err := Size(c); err == nil {
		t.Errorf("a size beyond all numbers became %d", n)
	}
}

func TestWhatDoesNotFitItsContentsNeverBecomesAFile(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for what, test := range map[string]struct {
		change func(*backupwork.Contents, memory)
		ctx    context.Context
		want   error
	}{
		"shorter": {func(_ *backupwork.Contents, m memory) { m["postgres-0002.dump"] = m["postgres-0002.dump"][1:] }, t.Context(), ErrDamaged},
		"longer":  {func(_ *backupwork.Contents, m memory) { m["postgres-0002.dump"] = append(m["postgres-0002.dump"], 'x') }, t.Context(), ErrDamaged},
		"changed": {func(_ *backupwork.Contents, m memory) { m["postgres-0002.dump"][7] ^= 1 }, t.Context(), ErrDamaged},
		"missing": {func(_ *backupwork.Contents, m memory) { delete(m, "postgres-0002.dump") }, t.Context(), os.ErrNotExist},
		"stopped": {func(*backupwork.Contents, memory) {}, cancelled, context.Canceled},
	} {
		c, m := backup(100_000, 100)
		test.change(&c, m)
		var out bytes.Buffer
		if err := Write(test.ctx, &out, password, Source{Contents: c, Open: m.open}); !errors.Is(err, test.want) {
			t.Errorf("%s: %v", what, err)
		}
		if _, err := openFile(out.Bytes()); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: what was sent opened: %v", what, err)
		}
	}
	c, m := backup(1)
	c.Files[0].Name = "../evil"
	var out bytes.Buffer
	if err := Write(t.Context(), &out, password, Source{Contents: c, Open: m.open}); err == nil || out.Len() > 0 {
		t.Errorf("a path was taken as a name: %v, %d bytes", err, out.Len())
	}
	if err := Write(t.Context(), &out, "too short", Source{Contents: c, Open: m.open}); !errors.Is(err, ErrPassword) || out.Len() > 0 {
		t.Errorf("a short password was taken: %v, %d bytes", err, out.Len())
	}
}

func TestAnotherPasswordAndOtherFilesAreToldApart(t *testing.T) {
	c, m := backup(10)
	good := quick(t, archive(t, c, entries(c, m)...))
	if _, err := openFile(good); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{"", "short", "correct horse batterY", password + " "} {
		if _, err := Open(bytes.NewReader(good), int64(len(good)), wrong); err != ErrPassword {
			t.Errorf("%q: %v", wrong, err)
		}
	}
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	newer := c
	newer.Version = 2
	for what, test := range map[string]struct {
		file []byte
		want error
	}{
		"nothing":                {nil, ErrNotBackup},
		"a picture":              {append([]byte("\x89PNG\r\n"), make([]byte, 5000)...), ErrNotBackup},
		"a start alone":          {good[:40], ErrNotBackup},
		"locked with a key":      {sealed(t, archive(t, c, entries(c, m)...), key.Recipient()), ErrNotBackup},
		"too much work":          {bytes.Replace(good, []byte(" 10\n"), []byte(" 19\n"), 1), ErrNotBackup},
		"no tar":                 {quick(t, []byte("my diary")), ErrNotBackup},
		"another tar":            {quick(t, archive(t, map[string]string{"a": "b"})), ErrNotBackup},
		"a newer Redgres":        {quick(t, archive(t, newer)), ErrNewer},
		"a newer one, much more": {quick(t, archive(t, map[string]any{"kind": backupwork.ContentsKind, "version": 3, "files": "elsewhere"})), ErrNewer},
	} {
		if _, err := openFile(test.file); err != test.want {
			t.Errorf("%s: %v instead of %v", what, err, test.want)
		}
	}
}

func TestAChangedOrCutFileIsRefused(t *testing.T) {
	c, m := backup(150_000, 700)
	good := quick(t, archive(t, c, entries(c, m)...))
	refused := func(what string, at int, file []byte) {
		r, err := openFile(file)
		if err == nil {
			root := folder(t)
			err = r.Extract(t.Context(), root, nil)
			if left := names(t, root); len(left) > 0 {
				t.Errorf("%s at %d left %v", what, at, left)
			}
		}
		if err == nil {
			t.Errorf("%s at %d was not noticed", what, at)
		} else if !errors.Is(err, ErrDamaged) && at > lockedHead {
			t.Errorf("%s at %d: %v", what, at, err)
		}
	}
	for at := 0; at < len(good); at += 997 {
		changed := slices.Clone(good)
		changed[at] ^= 1
		refused("a change", at, changed)
		refused("a cut", at, good[:at])
	}
	refused("a cut", len(good)-1, good[:len(good)-1])
	refused("more", len(good), append(slices.Clone(good), 0))
}

func TestTheFileHoldsExactlyWhatItNames(t *testing.T) {
	c, m := backup(700, 700, 700)
	e := entries(c, m)
	other := func(change func(*entry)) entry {
		head := *e[1].Header
		changed := entry{&head, slices.Clone(e[1].body)}
		change(&changed)
		return changed
	}
	for what, list := range map[string][]entry{
		"a file is missing":     {e[0], e[1]},
		"one too many":          {e[0], e[1], e[2], {header("extra", 1, made), []byte("x")}},
		"another order":         {e[0], e[2], e[1]},
		"one twice":             {e[0], e[1], e[1]},
		"another name":          {e[0], other(func(x *entry) { x.Name = "postgres-0009.dump" }), e[2]},
		"a path":                {e[0], other(func(x *entry) { x.Name = "../postgres-0002.dump" }), e[2]},
		"another size":          {e[0], other(func(x *entry) { x.Size, x.body = 701, append(x.body, 0) }), e[2]},
		"another content":       {e[0], other(func(x *entry) { x.body[0]++ }), e[2]},
		"a link":                {e[0], other(func(x *entry) { x.Typeflag, x.Linkname, x.Size, x.body = tar.TypeSymlink, "/etc/shadow", 0, nil }), e[2]},
		"a folder":              {e[0], other(func(x *entry) { x.Typeflag, x.Size, x.body = tar.TypeDir, 0, nil }), e[2]},
		"another kind of a tar": {e[0], other(func(x *entry) { x.Format, x.PAXRecords = tar.FormatPAX, map[string]string{"X.y": "z"} }), e[2]},
	} {
		r, err := openFile(quick(t, archive(t, c, list...)))
		root := folder(t)
		if err == nil {
			err = r.Extract(t.Context(), root, nil)
		}
		if !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", what, err)
		}
		if left := names(t, root); len(left) > 0 {
			t.Errorf("%s left %v", what, left)
		}
	}
}

func TestExtractRemovesOnlyWhatItMade(t *testing.T) {
	c, m := backup(100, 300_000, 100)
	r, err := openFile(quick(t, archive(t, c, entries(c, m)...)))
	if err != nil {
		t.Fatal(err)
	}
	root := folder(t)
	if err := os.WriteFile(filepath.Join(root.Name(), "postgres-0003.dump"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Extract(t.Context(), root, nil); !errors.Is(err, os.ErrExist) {
		t.Error(err)
	}
	if left := names(t, root); !slices.Equal(left, []string{"postgres-0003.dump"}) {
		t.Errorf("left %v", left)
	}
	if got, _ := os.ReadFile(filepath.Join(root.Name(), "postgres-0003.dump")); string(got) != "mine" {
		t.Errorf("the file that was there holds %q", got)
	}

	ctx, cancel := context.WithCancel(t.Context())
	root = folder(t)
	if err := r.Extract(ctx, root, func(done int64) {
		if done > 100 {
			cancel()
		}
	}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if left := names(t, root); len(left) > 0 {
		t.Errorf("stopped and left %v", left)
	}
}

func TestValidPassword(t *testing.T) {
	for password, want := range map[string]bool{
		"":                           false,
		"fourteen chars":             false,
		"fifteen chars !":            true,
		"~~~ !\"$%&/()=?{}[]\\ ~":    true,
		" fifteen chars!!":           false,
		"fifteen chars!! ":           false,
		"fifteen chars \u00fc!":      false,
		"fifteen\tcharacters":        false,
		"fifteen chars!!\n":          false,
		"fifteen\x7fcharacters":      false,
		strings.Repeat("a", 128):     true,
		strings.Repeat("a", 129):     false,
		"fifteen\u00a0characters !!": false,
	} {
		if ValidPassword(password) != want {
			t.Errorf("%q: %v", password, !want)
		}
	}
}

func TestReadmeNamesWhatIsThere(t *testing.T) {
	c, _ := backup(1, 2)
	c.Files[1].Database = "a\nb"
	c.Files = append(c.Files, backupwork.File{Name: "redis.rdb"})
	text := Readme(c, "atlanta", nil, nil)
	for _, want := range []string{"Server:   atlanta\n", "2026-12-25 02:31 UTC", "\n  age -d -o backup.tar FILE\n  tar -xf backup.tar\n",
		"postgres-0001.dump  the database \"shop1\"\n", `the database "a\nb"`, "  redis.rdb           all keys", " NEW_DATABASE postgres-0001.dump\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not in\n%s", want, text)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if len(line) > 100 || strings.Contains(line, "vault-key") {
			t.Errorf("line %q", line)
		}
	}
	c.Files = c.Files[2:]
	if text := Readme(c, "atlanta", nil, nil); strings.Contains(text, "pg_restore") {
		t.Error("it explains dumps that are not there")
	}
}

// Whoever has nothing but the file must not find out late that a part is not in it.
func TestReadmeSaysWhatIsNotThere(t *testing.T) {
	c, _ := backup(1, 2)
	if text := Readme(c, "atlanta", nil, nil); strings.Contains(text, "NOT TESTED") {
		t.Errorf("a whole backup:\n%s", text)
	}
	without := []backupset.Gap{{Part: backupset.PartRedis, Reason: backupset.FailureRedisUnavailable}, {Part: backupset.PartRecords, Reason: backupset.FailureDiskFull}, {Part: "later"}}
	untested := []backupset.Gap{{Part: backupset.PartDatabase, Name: "shop1", Reason: backupset.UntestedNoRoom},
		{Part: backupset.PartRedis, Reason: backupset.UntestedNoMemory}, {Part: backupset.PartDatabases, Reason: backupset.UntestedOnceADay}, {Part: backupset.PartDatabase, Name: "x", Reason: "later"}}
	text := Readme(c, "atlanta", without, untested)
	for _, want := range []string{"WHAT IS NOT IN IT, OR NOT TESTED\n\n",
		"  Without Redis: it did not run or did not answer\n",
		"  Without the records of Redgres, its accounts and its audit log: there was not enough room\n",
		"  The database \"shop1\": not tested, there was not enough room for the test\n",
		"  Redis: not tested, there was not enough memory for the test\n",
		"  The databases: not tested, one backup of each day is\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not in\n%s", want, text)
		}
	}
	if strings.Contains(text, "later") || strings.Contains(text, `"x"`) {
		t.Errorf("words that nobody knows:\n%s", text)
	}
}
