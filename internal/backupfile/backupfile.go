// Package backupfile is the file that takes a backup away and brings it back
// (ADR-025, point 8): a tar inside the format of age, locked with a password. It
// can be opened without Redgres.
//
// The first entry names all others with their sizes and checksums. The password
// proves who locked the file, not that what is in it is harmless.
package backupfile

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"filippo.io/age"

	"github.com/SSujitX/redgres/internal/backupwork"
)

var (
	// ErrPassword says that the password does not open the file, or cannot be one.
	ErrPassword = errors.New("this password does not open the file")
	// ErrNotBackup is for a file that Redgres did not make.
	ErrNotBackup = errors.New("this is not a backup file of Redgres")
	// ErrDamaged is for a file that was changed or cut, and for a backup on the
	// disk that does not fit its contents.
	ErrDamaged = errors.New("the backup is damaged or not complete")
	// ErrNewer is for a file from a Redgres that writes it in another way.
	ErrNewer = errors.New("this file was made by a newer Redgres")
)

const (
	// workFactor makes each guess of the password cost 128 MiB and a good part of a
	// second. A file may ask for twice that and no more.
	workFactor    = 17
	maxWorkFactor = 18

	// What age adds: a head, always this long for one password and a work factor of
	// two digits, and a tag behind each piece. An empty file has one piece too.
	lockedHead = 166
	piece      = 64 << 10
	pieceTag   = 16

	block     = 512 // of tar
	mostBytes = 1 << 60
	copyBytes = 1 << 20
)

// Source is what goes into a file: the contents, and how to open each file they
// name.
type Source struct {
	Contents backupwork.Contents
	Open     func(name string) (io.ReadCloser, error)
}

// ValidPassword accepts what is the same bytes on every keyboard and in every
// terminal: 15 to 128 printable ASCII characters, no space at either end.
func ValidPassword(password string) bool {
	return len(password) >= 15 && len(password) <= 128 && strings.TrimSpace(password) == password &&
		!strings.ContainsFunc(password, func(r rune) bool { return r < ' ' || r > '~' })
}

// Size is the exact size of the locked file.
func Size(c backupwork.Contents) (int64, error) {
	raw, err := encode(c)
	if err != nil {
		return 0, err
	}
	n, err := tarSize(int64(len(raw)), c)
	if err != nil {
		return 0, err
	}
	return lockedHead + n + pieceTag*((n+piece-1)/piece), nil
}

// Write locks the contents and then every file in their order. After an error w
// has got something that nobody can take for a complete file, because the last
// piece is missing, which proves the end.
func Write(ctx context.Context, w io.Writer, password string, s Source) error {
	if !ValidPassword(password) {
		return ErrPassword
	}
	raw, err := encode(s.Contents)
	if err != nil {
		return err
	}
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return err
	}
	recipient.SetWorkFactor(workFactor)
	sealed, err := age.Encrypt(w, locking{recipient})
	if err != nil {
		return err
	}
	archive := tar.NewWriter(sealed)
	if err := archive.WriteHeader(header(backupwork.ContentsName, int64(len(raw)), s.Contents.MadeAt)); err != nil {
		return err
	}
	if _, err := archive.Write(raw); err != nil {
		return err
	}
	for _, f := range s.Contents.Files {
		if err := s.add(ctx, archive, f); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	// Only here. Closed after an error, half a backup would be a whole file.
	if err := archive.Close(); err != nil {
		return err
	}
	return sealed.Close()
}

func (s Source) add(ctx context.Context, archive *tar.Writer, f backupwork.File) error {
	file, err := s.Open(f.Name)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := archive.WriteHeader(header(f.Name, f.Bytes, s.Contents.MadeAt)); err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.CopyBuffer(archive, io.TeeReader(contextReader{ctx, file}, sum), make([]byte, copyBytes))
	switch {
	case errors.Is(err, tar.ErrWriteTooLong):
		return ErrDamaged
	case err != nil:
		return err
	case n != f.Bytes || !fits(sum, f):
		return ErrDamaged
	}
	return nil
}

// encode refuses contents that could not be read back.
func encode(c backupwork.Contents) ([]byte, error) {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	_, err = backupwork.ReadContents(bytes.NewReader(raw))
	return raw, err
}

// header is always one block long: the names are short, and the GNU form has room
// for every size.
func header(name string, size int64, at time.Time) *tar.Header {
	return &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o600, ModTime: at.Truncate(time.Second), Format: tar.FormatGNU}
}

func tarSize(contents int64, c backupwork.Contents) (int64, error) {
	total := block + blocks(contents) + 2*block // two empty blocks are the end
	for _, f := range c.Files {
		if f.Bytes > mostBytes-total {
			return 0, errors.New("the backup is too big for one file")
		}
		total += block + blocks(f.Bytes)
	}
	return total, nil
}

func blocks(n int64) int64 { return (n + block - 1) / block * block }

func fits(sum hash.Hash, f backupwork.File) bool { return hex.EncodeToString(sum.Sum(nil)) == f.SHA256 }

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// oneKey lets one password be worked on at a time, and gives the memory for it back
// before the long part begins. A small server has no room for several of them.
var oneKey sync.Mutex

type locking struct{ *age.ScryptRecipient }

func (l locking) WrapWithLabels(key []byte) ([]*age.Stanza, []string, error) {
	oneKey.Lock()
	defer oneKey.Unlock()
	defer debug.FreeOSMemory()
	return l.ScryptRecipient.WrapWithLabels(key)
}

type unlocking struct{ *age.ScryptIdentity }

func (u unlocking) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	oneKey.Lock()
	defer oneKey.Unlock()
	defer debug.FreeOSMemory()
	return u.ScryptIdentity.Unwrap(stanzas)
}
