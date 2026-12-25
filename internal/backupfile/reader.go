package backupfile

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"

	"filippo.io/age"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// maxContents is what backupwork reads at most.
const maxContents = 4 << 20

// lockedStart is how every file begins that was locked with one password and a work
// factor of at most 18.
var lockedStart = regexp.MustCompile(`^age-encryption\.org/v1\n-> scrypt [A-Za-z0-9+/]{22} ([1-9]|1[0-8])\n`)

// Reader is a file that its password opened.
type Reader struct {
	contents backupwork.Contents
	raw      []byte // contents.json as it stands in the file
	plain    *io.SectionReader
}

// Open checks the password, the end of the file and its contents, and reads a few
// kilobytes for that. A change in the middle is found by Extract.
func Open(r io.ReaderAt, size int64, password string) (*Reader, error) {
	start := make([]byte, max(0, min(size, lockedHead)))
	if _, err := r.ReadAt(start, 0); err != nil && err != io.EOF {
		return nil, err
	}
	if !lockedStart.Match(start) {
		return nil, ErrNotBackup
	}
	if !ValidPassword(password) {
		return nil, ErrPassword
	}
	identity, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, err
	}
	identity.SetMaxWorkFactor(maxWorkFactor)
	plain, plainSize, err := age.DecryptReaderAt(r, size, unlocking{identity})
	switch {
	case errors.Is(err, age.ErrIncorrectIdentity):
		return nil, ErrPassword
	case err != nil: // its text can quote the file, so it goes no further
		return nil, ErrDamaged
	}
	opened := &Reader{plain: io.NewSectionReader(plain, 0, plainSize)}
	if err := opened.readContents(); err != nil {
		return nil, err
	}
	return opened, nil
}

func (r *Reader) readContents() error {
	// The first piece is read before, so that an error of tar is about what is in it.
	if _, err := r.plain.ReadAt(make([]byte, 1), 0); err != nil && err != io.EOF {
		return ErrDamaged
	}
	archive := tar.NewReader(r.plain)
	first, err := archive.Next()
	if err != nil || !isEntry(first, backupwork.ContentsName, first.Size) {
		return ErrNotBackup
	}
	if r.raw, err = io.ReadAll(io.LimitReader(archive, maxContents+1)); err != nil {
		return ErrDamaged
	}
	var form struct {
		Kind    string `json:"kind"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(r.raw, &form) == nil && form.Kind == backupwork.ContentsKind && form.Version > 1 {
		return ErrNewer
	}
	contents, err := backupwork.ReadContents(bytes.NewReader(r.raw))
	if err != nil {
		return ErrNotBackup
	}
	if n, err := tarSize(first.Size, *contents); err != nil || n != r.plain.Size() {
		return ErrDamaged
	}
	r.contents = *contents
	return nil
}

// Contents says what is in the file. It is as foreign as the rest.
func (r *Reader) Contents() backupwork.Contents { return r.contents }

// Extract reads the whole file once and puts what is in it into dir. contents.json
// comes last, so a folder that has it is complete. progress can be nil; it gets the
// bytes that are done, of all that the contents name together. When Extract fails, it
// removes what it made.
func (r *Reader) Extract(ctx context.Context, dir *os.Root, progress func(done int64)) (err error) {
	var made []string
	defer func() {
		if err != nil {
			for _, name := range made {
				err = errors.Join(err, dir.Remove(name))
			}
		}
	}()
	put := func(f backupwork.File, from io.Reader) error {
		file, err := dir.OpenFile(f.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		made = append(made, f.Name)
		sum := sha256.New()
		_, err = io.CopyBuffer(io.MultiWriter(file, sum), from, make([]byte, copyBytes))
		if err == nil && f.SHA256 != "" && !fits(sum, f) {
			err = ErrDamaged
		}
		if err == nil {
			err = file.Sync()
		}
		return errors.Join(err, file.Close())
	}

	if _, err := r.plain.Seek(0, io.SeekStart); err != nil {
		return err
	}
	archive := tar.NewReader(r.plain)
	if first, err := archive.Next(); err != nil || !isEntry(first, backupwork.ContentsName, int64(len(r.raw))) {
		return ErrDamaged
	}
	from := &body{contextReader: contextReader{ctx, archive}, progress: progress}
	for _, f := range r.contents.Files {
		if next, err := archive.Next(); err != nil || !isEntry(next, f.Name, f.Bytes) {
			return fmt.Errorf("%s: %w", f.Name, ErrDamaged)
		}
		if err := put(f, from); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	if _, err := archive.Next(); err != io.EOF {
		return ErrDamaged
	}
	if err := put(backupwork.File{Name: backupwork.ContentsName}, bytes.NewReader(r.raw)); err != nil {
		return err
	}
	return syncDir(dir)
}

// isEntry accepts a plain file in the form that Write gives it, and nothing that
// tar could make of a name or a size.
func isEntry(h *tar.Header, name string, size int64) bool {
	return h.Typeflag == tar.TypeReg && h.Format == tar.FormatGNU && h.Name == name && h.Size == size
}

// body reads the files in the archive. It keeps an error of the file apart from one
// of the disk that the copy goes to.
type body struct {
	contextReader
	done     int64
	progress func(int64)
}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.contextReader.Read(p)
	if err != nil && err != io.EOF && b.ctx.Err() == nil {
		err = ErrDamaged
	}
	if b.done += int64(n); n > 0 && b.progress != nil {
		b.progress(b.done)
	}
	return n, err
}

func syncDir(dir *os.Root) error {
	if runtime.GOOS == "windows" { // it cannot do that; production is Linux
		return nil
	}
	file, err := dir.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
