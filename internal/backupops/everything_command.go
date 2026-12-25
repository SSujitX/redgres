package backupops

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/securefile"
)

// What `redgres restore` does with the folder of a restore of everything, and how it
// takes a file into its hands. The job is in everything_job.go.

var (
	// ErrOrdered says that a restore is under way.
	ErrOrdered = errors.New("a restore was ordered already")
	// ErrNotFile is for a link, a folder, a pipe, or a file that belongs to somebody
	// who may not send one.
	ErrNotFile = errors.New("this is not a file that can be restored")
)

// OtherWindow says that the command is open elsewhere as well. It has not ordered
// anything yet: from then on it holds the folder no more.
type OtherWindow struct{ Process int } // 0 when that is not known

func (e *OtherWindow) Error() string { return "another window is at this command" }

// EverythingFolder is backupwork.EverythingDir, held by one command at a time.
type EverythingFolder struct {
	root *os.Root
	held *os.File
}

// OpenEverything makes the folder when it is missing. dir is backupwork.EverythingDir,
// or another folder in tests.
func OpenEverything(dir string) (_ *EverythingFolder, err error) {
	if err := ensurePrivateDir(filepath.Dir(dir)); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0o700); err == nil {
		err = os.Chmod(dir, 0o700) // the umask can have made it narrower
		if err != nil {
			return nil, err
		}
	} else if !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	if err := ownFolder(dir); err != nil {
		return nil, err
	}
	f := &EverythingFolder{}
	defer func() {
		if err != nil {
			f.Close()
		}
	}()
	if f.root, err = os.OpenRoot(dir); err != nil {
		return nil, err
	}
	if f.held, err = f.root.Open("."); err != nil {
		return nil, err
	}
	if err = lockFile(f.held); errors.Is(err, errLocked) {
		said, _ := f.root.ReadFile(windowName)
		process, _ := strconv.Atoi(strings.TrimSpace(string(said)))
		return nil, &OtherWindow{Process: process}
	}
	if err == nil {
		err = f.root.WriteFile(windowName, fmt.Appendln(nil, os.Getpid()), 0o600)
	}
	return f, err
}

// Close lets go of the folder.
func (f *EverythingFolder) Close() {
	if f.held != nil {
		_ = f.held.Close()
	}
	if f.root != nil {
		_ = f.root.Close()
	}
}

// Order is the one that the job works on, or nil.
func (f *EverythingFolder) Order() (*backupwork.Order, error) {
	file, err := f.root.OpenFile(filepath.Base(backupwork.OrderFile), os.O_RDONLY|openNoFollow, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return backupwork.ReadOrder(file)
}

// WriteOrder hands the opened files over to the job. The order is on the disk with all
// that is in it before it has its name.
func (f *EverythingFolder) WriteOrder(order backupwork.Order) error {
	if err := order.Validate(); err != nil {
		return err
	}
	name := filepath.Base(backupwork.OrderFile)
	return writeJSON(f.root, name, order, 0o600, nil, func(string) error {
		if _, err := f.root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			return errors.Join(ErrOrdered, err)
		}
		return nil
	})
}

// TakeBackOrder is for an order that nobody can begin.
func (f *EverythingFolder) TakeBackOrder() error {
	return removeRecord(filepath.Join(f.root.Name(), filepath.Base(backupwork.OrderFile)))
}

// StopOrder asks the job to end the order with this ID and to take back what it made.
func (f *EverythingFolder) StopOrder(id string) error {
	name := filepath.Base(backupwork.StopOrderFile)
	if err := f.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return f.root.WriteFile(name, []byte(id+"\n"), 0o600)
}

const (
	shownName  = "shown.json" // what the command keeps for the next window
	windowName = "window"     // the process of the one that holds the folder
)

// Keep writes down what the command wants to show again. No secret may be in it.
func (f *EverythingFolder) Keep(shown any) error {
	return writeJSON(f.root, shownName, shown, 0o600, nil, nil)
}

func (f *EverythingFolder) Kept(shown any) error {
	return readRecord(filepath.Join(f.root.Name(), shownName), shown)
}

// NewFiles makes the folder for the opened files. What an earlier command left goes.
func (f *EverythingFolder) NewFiles() (*os.Root, error) {
	name := filepath.Base(backupwork.FilesDir)
	if err := f.root.RemoveAll(name); err != nil {
		return nil, err
	}
	if err := f.root.Mkdir(name, 0o700); err != nil {
		return nil, err
	}
	return securefile.OpenDirIn(f.root, name)
}

func (f *EverythingFolder) RemoveFiles() error {
	return f.root.RemoveAll(filepath.Base(backupwork.FilesDir))
}

// Files says what is in the opened files, or returns nil when there are none that are
// complete.
func (f *EverythingFolder) Files() (*backupwork.Contents, error) {
	file, err := f.root.Open(filepath.Base(backupwork.FilesDir) + "/" + backupwork.ContentsName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return backupwork.ReadContents(file)
}

// Room is how many bytes can still be written there.
func (f *EverythingFolder) Room() (int64, error) {
	free, _, err := diskFree(f.root.Name())
	return free, err
}

// DiskFull reports whether the job has no room to write down how far it is. It cannot go
// on then. dir is backupwork.EverythingDir. Only a try tells: an ext4 refuses even root
// while it still counts free blocks.
func DiskFull(dir string) bool {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	size := int64(1)
	if info, err := root.Lstat(noteName); err == nil {
		size = min(max(size, info.Size()), backupwork.MaxRecord)
	}
	name := tempPrefix + randomID()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = file.Write(make([]byte, size))
		err = errors.Join(err, file.Close())
		_ = root.Remove(name)
	}
	return errors.Is(err, syscall.ENOSPC)
}

// WaitsForSettings reports whether the job cannot begin before somebody has corrected the
// settings. One that has begun holds its folder, and does not read them any more.
func WaitsForSettings(settings func() (config.Config, error)) bool {
	if _, err := settings(); err == nil {
		return false
	}
	begun, err := isLocked(backupwork.PrivateDir)
	return err == nil && !begun
}

// ReadEverythingRun returns the last restore of everything, or nil when the job has done
// something else since, or nothing at all. path is backupwork.RestoreRunFile.
func ReadEverythingRun(path string) (*backupwork.RestoreRun, error) {
	var run backupwork.RestoreRun
	if err := readIfThere(path, &run); err != nil || run.What != backupwork.WhatEverything {
		return nil, err
	}
	return &run, nil
}

// OtherWork reports whether an installation or an update holds the server. The job waits
// for its end.
func OtherWork() bool {
	for _, path := range []string{careLock, releaseLock} {
		if held, _ := isLocked(path); held {
			return true
		}
	}
	return false
}

/* ------------------------------------------------------------ Locked files */

// LockedFile is a backup that was taken away and came here, still locked. Everything is
// read through the one handle, so nobody can put another file in its place meanwhile.
type LockedFile struct {
	*os.File
	Name  string // foreign text when a browser sent it
	Bytes int64
	At    time.Time
	// Older is how many complete files lie beside it that are older.
	Older int
}

// OpenLockedFile opens a file that root named.
func OpenLockedFile(path string) (*LockedFile, error) {
	// Without this a pipe would hold the command, and a link could be exchanged.
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		if info, statErr := os.Lstat(path); statErr == nil && !info.Mode().IsRegular() {
			err = ErrNotFile
		}
		return nil, err
	}
	return lockedFile(file, filepath.Base(path), nil)
}

// Mark tells one file from all others without its password: the head of each has a salt of
// its own.
func (f *LockedFile) Mark() (string, error) {
	head := make([]byte, 1<<10)
	n, err := f.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	sum := sha256.Sum256(head[:n])
	return hex.EncodeToString(sum[:]), nil
}

func lockedFile(file *os.File, name string, allowed func(fs.FileInfo) bool) (*LockedFile, error) {
	info, err := file.Stat()
	if err == nil && (!info.Mode().IsRegular() || allowed != nil && !allowed(info)) {
		err = ErrNotFile
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &LockedFile{File: file, Name: name, Bytes: info.Size(), At: info.ModTime()}, nil
}

// OnItsWay says that a file is still being sent.
type OnItsWay struct{ Here, Bytes int64 }

func (e *OnItsWay) Error() string {
	return fmt.Sprintf("%d of %d bytes of the file are here", e.Here, e.Bytes)
}

var sentName = regexp.MustCompile(`^([0-9a-f]{32})\.(age|part)$`)

const (
	maxSent     = 1000 // the console keeps one, and could be made to keep more
	maxSentNote = 4 << 10
	maxFileName = 255
)

// OpenSentFile opens the newest file that came whole through a browser. dir belongs to
// the account of the console, which can put anything there. Without a file the error is
// fs.ErrNotExist or an *OnItsWay.
func OpenSentFile(dir string) (*LockedFile, error) {
	console, err := lookupAccount(appOSUser)
	if err != nil {
		return nil, err
	}
	return openSentFile(dir, console)
}

func openSentFile(dir string, console *account) (*LockedFile, error) {
	root, err := securefile.OpenDir(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	list, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	entries, err := list.ReadDir(maxSent)
	_ = list.Close()
	if err != nil && err != io.EOF {
		return nil, err
	}
	mine := func(info fs.FileInfo) bool {
		owner := ownerOf(info)
		return info.Mode().IsRegular() && linksOf(info) == 1 && (owner == console.uid || owner == os.Geteuid())
	}
	var id string
	var coming *OnItsWay
	var newest fs.FileInfo
	older := -1
	for _, entry := range entries {
		m := sentName.FindStringSubmatch(entry.Name())
		if m == nil {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if err != nil || !mine(info) {
			continue
		}
		if m[2] == "part" {
			coming = &OnItsWay{Here: info.Size(), Bytes: readSentNote(root, m[1]).Bytes}
			continue
		}
		older++
		if newest == nil || info.ModTime().After(newest.ModTime()) {
			id, newest = m[1], info
		}
	}
	if newest == nil && coming != nil {
		return nil, coming
	}
	if newest == nil {
		return nil, fs.ErrNotExist
	}
	file, err := root.OpenFile(id+".age", os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return nil, err
	}
	locked, err := lockedFile(file, readSentNote(root, id).Name, func(info fs.FileInfo) bool { return mine(info) && os.SameFile(info, newest) })
	if err != nil {
		return nil, err
	}
	locked.Older = older
	return locked, nil
}

type sentNote struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// readSentNote returns what the console says about a file, or nothing.
func readSentNote(root *os.Root, id string) (note sentNote) {
	file, err := root.OpenFile(id+".json", os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return note
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return note
	}
	if json.NewDecoder(io.LimitReader(file, maxSentNote)).Decode(&note) != nil || len(note.Name) > maxFileName {
		return sentNote{}
	}
	return note
}
