package backupops

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
)

const (
	firstSent  = "11111111111111111111111111111111"
	secondSent = "22222222222222222222222222222222"
)

// sentFolder is a folder in which the console could have put anything.
func sentFolder(t *testing.T) (dir string, console *account, put func(name, body string, age time.Duration)) {
	t.Helper()
	console = &account{uid: os.Geteuid(), gid: os.Getegid()}
	if os.Geteuid() == 0 {
		console = &account{uid: 12345, gid: 12345}
	}
	dir = filepath.Join(t.TempDir(), "incoming")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, console, func(name, body string, age time.Duration) {
		t.Helper()
		path := filepath.Join(dir, name)
		at := time.Now().Add(-age)
		if err := errors.Join(os.WriteFile(path, []byte(body), 0o600), os.Chown(path, console.uid, console.gid), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheNewestCompleteFileIsTaken(t *testing.T) {
	dir, console, put := sentFolder(t)
	if _, err := openSentFile(dir, console); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("an empty folder:", err)
	}
	put(secondSent+".part", "half", 0)
	put(secondSent+".json", `{"id":"x","name":"second.age","bytes":8}`, 0)
	var coming *OnItsWay
	if _, err := openSentFile(dir, console); !errors.As(err, &coming) || *coming != (OnItsWay{Here: 4, Bytes: 8}) {
		t.Fatal("a file on its way:", err)
	}
	put(firstSent+".age", "the older one", time.Hour)
	put(firstSent+".json", `{"name":"first.age"}`, time.Hour)
	put("33333333333333333333333333333333.age", "the newer one", time.Minute)
	put("another.age", "not from the console", 0)
	file, err := openSentFile(dir, console)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	older, err := OpenLockedFile(filepath.Join(dir, firstSent+".age"))
	if err != nil {
		t.Fatal(err)
	}
	defer older.Close()
	mark, err := file.Mark()
	again, againErr := file.Mark()
	other, otherErr := older.Mark()
	if err := errors.Join(err, againErr, otherErr); err != nil || mark != again || mark == other {
		t.Errorf("the marks are %s, %s and %s, %v", mark, again, other, err)
	}
	body, _ := io.ReadAll(file)
	if string(body) != "the newer one" || file.Name != "" || file.Older != 1 || file.Bytes != int64(len(body)) {
		t.Errorf("%q is taken: %+v", body, file)
	}
}

func TestAFileThatTheConsoleExchangedIsNotTaken(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("only for root"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(path string) error{
		"a link":        func(path string) error { return errors.Join(os.Remove(path), os.Symlink(secret, path)) },
		"another name":  func(path string) error { return os.Link(path, path+".too") },
		"a pipe":        func(path string) error { return errors.Join(os.Remove(path), syscall.Mkfifo(path, 0o600)) },
		"a folder":      func(path string) error { return errors.Join(os.Remove(path), os.Mkdir(path, 0o700)) },
		"somebody else": func(path string) error { return os.Chown(path, 54321, 54321) },
		"a hard link":   func(path string) error { return errors.Join(os.Remove(path), os.Link(secret, path)) },
	} {
		t.Run(name, func(t *testing.T) {
			if name == "somebody else" && os.Geteuid() != 0 {
				t.Skip("only root can give a file away")
			}
			dir, console, put := sentFolder(t)
			put(firstSent+".age", "a backup", 0)
			if err := change(filepath.Join(dir, firstSent+".age")); err != nil {
				t.Fatal(err)
			}
			file, err := openSentFile(dir, console)
			if err == nil {
				body, _ := io.ReadAll(file)
				t.Fatalf("%q was taken", body)
			}
			if !errors.Is(err, fs.ErrNotExist) {
				t.Error(err)
			}
		})
	}
	t.Run("the folder itself", func(t *testing.T) {
		dir, console, put := sentFolder(t)
		put(firstSent+".age", "a backup", 0)
		link := dir + ".link"
		if err := os.Symlink(dir, link); err != nil {
			t.Fatal(err)
		}
		if _, err := openSentFile(link, console); err == nil {
			t.Error("a linked folder is followed")
		}
	})
	t.Run("while it is read", func(t *testing.T) {
		dir, console, put := sentFolder(t)
		put(firstSent+".age", "a backup", 0)
		file, err := openSentFile(dir, console)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		path := filepath.Join(dir, firstSent+".age")
		if err := errors.Join(os.Remove(path), os.WriteFile(path, []byte("another"), 0o600)); err != nil {
			t.Fatal(err)
		}
		if body, _ := io.ReadAll(file); string(body) != "a backup" {
			t.Errorf("%q is read", body)
		}
	})
}

func TestANoteOfTheConsoleIsForeign(t *testing.T) {
	dir, console, put := sentFolder(t)
	put(firstSent+".age", "a backup", 0)
	for _, body := range []string{"", "[]", `{"name":7}`, `{"name":"` + strings.Repeat("a", 10<<10) + `"}`, `{"name":"` + strings.Repeat("a", 256) + `"}`} {
		put(firstSent+".json", body, 0)
		file, err := openSentFile(dir, console)
		if err != nil {
			t.Fatal(err)
		}
		if file.Name != "" {
			t.Errorf("%.20q gives the name %.20q", body, file.Name)
		}
		file.Close()
	}
	if err := errors.Join(os.Remove(filepath.Join(dir, firstSent+".json")), os.Symlink("/etc/hostname", filepath.Join(dir, firstSent+".json"))); err != nil {
		t.Fatal(err)
	}
	if file, err := openSentFile(dir, console); err != nil || file.Name != "" {
		t.Errorf("a linked note gives %+v, %v", file, err)
	}
}

func TestAFileThatRootNamesIsNoLinkAndNoPipe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.age")
	if err := errors.Join(os.WriteFile(path, []byte("a backup"), 0o600), os.Symlink(path, path+".link"), syscall.Mkfifo(path+".pipe", 0o600)); err != nil {
		t.Fatal(err)
	}
	file, err := OpenLockedFile(path)
	if err != nil || file.Name != "backup.age" || file.Bytes != 8 {
		t.Fatalf("%+v, %v", file, err)
	}
	file.Close()
	for _, other := range []string{path + ".link", path + ".pipe", dir} {
		if _, err := OpenLockedFile(other); !errors.Is(err, ErrNotFile) {
			t.Errorf("%s: %v", other, err)
		}
	}
	if _, err := OpenLockedFile(path + ".none"); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
}

func openFolder(t *testing.T, dir string) *EverythingFolder {
	t.Helper()
	folder, err := OpenEverything(dir)
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

func TestOneWindowHoldsTheFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup", "private", "everything")
	first := openFolder(t, dir)
	var other *OtherWindow
	if _, err := OpenEverything(dir); !errors.As(err, &other) || other.Process != os.Getpid() {
		t.Fatal("two windows at once:", err)
	}
	first.Close()
	openFolder(t, dir).Close()
	for path, want := range map[string]fs.FileMode{dir: 0o700, filepath.Dir(dir): 0o700, filepath.Dir(filepath.Dir(dir)): 0o755} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s has %v, %v", path, info.Mode(), err)
		}
	}
	if err := errors.Join(os.RemoveAll(dir), os.Symlink(t.TempDir(), dir)); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenEverything(dir); err == nil {
		t.Error("a linked folder is followed")
	}
}

func TestAnOrderIsWholeOrNotThere(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup", "private", "everything")
	folder := openFolder(t, dir)
	defer folder.Close()
	if order, err := folder.Order(); order != nil || err != nil {
		t.Fatal(order, err)
	}
	order := backupwork.Order{ID: firstSent, At: time.Now().UTC(), Backup: secondSent, Owner: &backupwork.Owner{Name: "admin", Hash: "a hash"}}
	if err := folder.WriteOrder(backupwork.Order{ID: "wrong"}); err == nil {
		t.Error("an order that the job refuses is written")
	}
	if err := folder.WriteOrder(order); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "order.json"))
	if err != nil || info.Mode() != 0o600 {
		t.Error(info.Mode(), err)
	}
	if err := folder.WriteOrder(order); !errors.Is(err, ErrOrdered) {
		t.Error("a second order takes the place of the first:", err)
	}
	if got, err := folder.Order(); err != nil || got.ID != order.ID || *got.Owner != *order.Owner {
		t.Errorf("%+v, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || entries[0].Name() != "order.json" || entries[1].Name() != windowName {
		t.Errorf("%v, %v", entries, err)
	}
	if err := folder.TakeBackOrder(); err != nil {
		t.Fatal(err)
	}
	if order, err := folder.Order(); order != nil || err != nil {
		t.Error(order, err)
	}
}

func TestFilesOfBeforeGoAndTheRecordOfTheJobStays(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup", "private", "everything")
	folder := openFolder(t, dir)
	defer folder.Close()
	if contents, err := folder.Files(); contents != nil || err != nil {
		t.Fatal(contents, err)
	}
	files, err := folder.NewFiles()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: firstSent, MadeAt: time.Now(), Tested: "passed",
		Files: []backupwork.File{{Name: "redis.rdb", Bytes: 1, SHA256: strings.Repeat("0", 64)}}})
	if err := errors.Join(files.WriteFile("contents.json", body, 0o600), files.Close(), os.WriteFile(filepath.Join(dir, noteName), []byte("{}"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if contents, err := folder.Files(); err != nil || contents.Backup != firstSent {
		t.Fatal(contents, err)
	}
	if files, err = folder.NewFiles(); err != nil {
		t.Fatal(err)
	}
	files.Close()
	if contents, err := folder.Files(); contents != nil || err != nil {
		t.Error("the files of before are still there:", contents, err)
	}
	if err := folder.RemoveFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, noteName)); err != nil {
		t.Error("the record of the job is gone:", err)
	}
}

func TestADiskWithRoomIsNotFull(t *testing.T) {
	dir := t.TempDir()
	if DiskFull(dir) || DiskFull(filepath.Join(dir, "none")) {
		t.Error("the disk is said to be full")
	}
	if left, err := os.ReadDir(dir); len(left) > 0 || err != nil {
		t.Errorf("the look leaves %v, %v", left, err)
	}
}

func TestOnlyAJobThatHasNotBegunWaitsForSettings(t *testing.T) {
	if _, err := os.Lstat(backupwork.Dir); os.Geteuid() != 0 || !errors.Is(err, fs.ErrNotExist) {
		t.Skip("needs root on a machine without Redgres")
	}
	t.Cleanup(func() { _ = os.RemoveAll(backupwork.Dir) })
	if err := os.MkdirAll(backupwork.PrivateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wrong := func() (config.Config, error) { return config.Config{}, errors.New("a setting is wrong") }
	if !WaitsForSettings(wrong) || WaitsForSettings(func() (config.Config, error) { return config.Config{}, nil }) {
		t.Error("the settings do not count")
	}
	private, err := os.Open(backupwork.PrivateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	if err := lockFile(private); err != nil {
		t.Fatal(err)
	}
	if WaitsForSettings(wrong) {
		t.Error("a job that works has read them already")
	}
}

func TestTheJobOnlyStaysWithWrongSettingsForAnOrder(t *testing.T) {
	if _, err := os.Lstat(backupwork.Dir); os.Geteuid() != 0 || !errors.Is(err, fs.ErrNotExist) {
		t.Skip("needs root on a machine without Redgres")
	}
	quick(t, bootWait)
	wrong, reads := errors.New("a setting is wrong"), 0
	run := func(settings func() (config.Config, error)) error {
		reads = 0
		return RunRestoreJob(t.Context(), func() (config.Config, error) { reads++; return settings() }, slog.New(slog.DiscardHandler))
	}
	if err := run(func() (config.Config, error) { return config.Config{}, wrong }); !errors.Is(err, wrong) || reads != 1 {
		t.Errorf("without an order it reads them %d times: %v", reads, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(backupwork.Dir) })
	if err := errors.Join(os.MkdirAll(backupwork.EverythingDir, 0o700), os.WriteFile(backupwork.OrderFile, []byte("{}"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := run(func() (config.Config, error) {
		switch reads {
		case 2:
			return config.Config{}, nil // here are no accounts for the job, so that does not help
		case 3:
			return config.Config{}, errors.Join(wrong, os.Remove(backupwork.OrderFile))
		}
		return config.Config{}, wrong
	}); !errors.Is(err, wrong) || reads != 3 {
		t.Errorf("with an order it reads them %d times: %v", reads, err)
	}
}
