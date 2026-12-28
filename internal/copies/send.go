package copies

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	setsFolder = "sets"
	// recentLife is how long every copy stays, however many there are on one day. It
	// counts from the newest one.
	recentLife = 48 * time.Hour
)

// Test writes a small file, reads it, finds it in the list and deletes it. Whoever wants
// nothing to be deleted there needs no right to delete or to list.
func Test(ctx context.Context, store copystore.Store, sender string, deletes bool) (err error) {
	name := "redgres-" + sender + ".test"
	content := "Redgres has tested this place. This file can be deleted. " + rand.Text() + "\n"
	if err := store.Put(ctx, name, int64(len(content)), strings.NewReader(content)); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = store.Delete(ctx, name)
		}
	}()
	file, err := store.Open(ctx, name, 0)
	if err != nil {
		return err
	}
	got, err := io.ReadAll(io.LimitReader(file, int64(len(content))+1))
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if string(got) != content {
		return &copystore.Error{Code: copystore.StorageFailed, Detail: "other content"}
	}
	listed, err := store.List(ctx, func(one string) bool { return one == name })
	if err == nil && len(listed) != 1 {
		err = &copystore.Error{Code: copystore.StorageFailed, Detail: "not in the list"}
	}
	if err != nil && (deletes || copystore.CodeOf(err) != copystore.ListRefused) {
		return err
	}
	err = store.Delete(ctx, name)
	if !deletes && copystore.CodeOf(err) == copystore.DeleteRefused {
		return nil
	}
	return err
}

// push locks a backup and sends it while it is locked, so nothing of it lies on the disk
// a second time. sent is told how much has gone.
func push(ctx context.Context, store copystore.Store, name string, set *backupfile.Set, password string, sent func(int64)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = writer.CloseWithError(backupfile.Write(ctx, writer, password, set.Source))
	}()
	err := store.Put(ctx, name, set.Size, &wholeReader{from: reader, left: set.Size, sent: sent})
	_ = reader.CloseWithError(errors.New("nobody takes it any more"))
	cancel()
	<-ended
	return err
}

// wholeReader gives the last bytes only when nothing comes after them. Otherwise a file
// that is not the one that was promised would look complete at the place.
type wholeReader struct {
	from io.Reader
	left int64
	sent func(int64)
	done int64
}

func (r *wholeReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n, err := r.from.Read(p[:min(int64(len(p)), r.left)])
	r.left -= int64(n)
	if err == nil && r.left == 0 {
		var more int
		if more, err = io.ReadFull(r.from, make([]byte, 1)); more > 0 {
			err = backupfile.ErrDamaged
		}
	}
	if err == io.EOF && r.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && err != io.EOF {
		return 0, errors.Join(errSource, err)
	}
	r.done += int64(n)
	r.sent(r.done)
	return n, nil
}

// errSource says that the backup is what is wrong, not the place.
var errSource = errors.New("the backup could not be read")

// tooOld names the copies that go. Of the newest two days all stay, and before that the
// newest one of each day, for as many days with a copy as the owner chose. protected is
// never among them. One with a date after now comes from a wrong clock. It does not count,
// or a few of them would push out all the others.
func tooOld(names []string, days int, now time.Time, protected ...string) (out []string) {
	if days <= 0 {
		return nil
	}
	type dated struct {
		name string
		at   time.Time
	}
	var list []dated
	for _, name := range names {
		if known, ok := ReadName(name); ok && !known.MadeAt.After(now) {
			list = append(list, dated{name, known.MadeAt})
		}
	}
	slices.SortFunc(list, func(a, b dated) int { return cmp.Or(b.at.Compare(a.at), cmp.Compare(a.name, b.name)) })
	seen, day := 0, ""
	for _, one := range list {
		first := false
		if on := one.at.Format(time.DateOnly); on != day {
			day, first, seen = on, true, seen+1
		}
		if seen <= days && first || list[0].at.Sub(one.at) < recentLife || slices.Contains(protected, one.name) {
			continue
		}
		out = append(out, one.name)
	}
	return out
}

// Newest returns the ID of the newest complete backup in the catalog, or nothing. A date
// in the future comes from a wrong clock, and must not be the newest for ever. handedOver
// looks at the folder of each one, and passes over the one that is still being tested.
func Newest(catalog string, now time.Time, handedOver func(fs.FileInfo) error) (id string, err error) {
	entries, err := readDir(filepath.Join(catalog, setsFolder))
	if err != nil {
		return "", err
	}
	var at time.Time
	late := true
	for _, name := range entries {
		if !backupwork.ValidID(name) {
			continue
		}
		folder := filepath.Join(catalog, setsFolder, name)
		if info, err := os.Lstat(folder); err != nil || handedOver(info) != nil {
			continue
		}
		manifest, err := backupfile.ReadManifest(folder, name)
		if err != nil {
			continue
		}
		made, future := manifest.CompletedAt, manifest.CompletedAt.After(now)
		if id == "" || late && !future || late == future && made.After(at) {
			id, at, late = name, made, future
		}
	}
	return id, nil
}

// failureOf turns an error of a copy into what the record says, and whether the same can
// work in some minutes.
func failureOf(err error) (code, detail string, soon bool) {
	var place *copystore.Error
	switch {
	case errors.Is(err, errSource), errors.Is(err, errBackup):
		return backupwork.CopyBackup, "", false
	case errors.Is(err, errAhead):
		return backupwork.CopyAhead, "", false
	case errors.Is(err, context.Canceled):
		return backupwork.CopyInterrupted, "", true
	case errors.As(err, &place):
		return place.Code, place.Detail, place.Soon
	}
	return backupwork.CopyInternal, "", false
}

var (
	errBackup = errors.New("the backup on this server cannot be sent")
	errAhead  = errors.New("the date of the backup lies in the future")
)

// madeBy is who asked for a backup, or empty when its inventory does not say so.
func madeBy(folder string) backupwork.By {
	file, err := securefile.OpenRegular(filepath.Join(folder, backupwork.InventoryName), os.O_RDONLY, 0)
	if err != nil {
		return ""
	}
	defer file.Close()
	inventory, err := backupwork.ReadInventory(file)
	if err != nil {
		return ""
	}
	return inventory.By
}

// OpenSet opens a backup for the way. Of the folder of the console, root takes only what
// belongs to the console, so that no file of somebody else gets into a copy.
func OpenSet(catalog, id string, vaultKey func() ([]byte, error), allowed func(fs.FileInfo) error) (*backupfile.Set, error) {
	key, err := vaultKey()
	if err != nil {
		return nil, fmt.Errorf("%w: the key of the vault: %w", errBackup, err)
	}
	set, err := backupfile.OpenSet(filepath.Join(catalog, setsFolder, id), id, key, allowed)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errBackup, err)
	}
	return set, nil
}
