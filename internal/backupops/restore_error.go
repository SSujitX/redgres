package backupops

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// restoreError is why a restore failed: a Failed code of package backupwork, and
// what the console says with it. detail is foreign text such as the name of an
// extension, need and free are bytes. err is for the journal and holds no secret.
type restoreError struct {
	code, detail string
	extensions   []string // all that are missing, of which detail is the first
	err          error
	need, free   int64
}

func (e *restoreError) Error() string { return e.err.Error() }
func (e *restoreError) Unwrap() error { return e.err }

func failed(code string, err error) error { return &restoreError{code: code, err: err} }

func failedf(code, format string, args ...any) error {
	return failed(code, fmt.Errorf(format, args...))
}

func noExtension(name string, err error) error { return noExtensions([]string{name}, err) }

// maxMissing is how much room the names of missing extensions get in a record. A file of
// somebody else can name very many, for each of its databases, and the job has to read its
// record again.
const maxMissing = 2 << 10

// noExtensions names all that a database needs and cannot have here, so that nobody
// installs one only to hear of the next.
func noExtensions(names []string, err error) error {
	if gone(err) {
		return err
	}
	var missing, quoted []string
	size := 0
	for _, name := range names {
		if name = plain(name); slices.Contains(missing, name) {
			continue
		}
		raw, _ := json.Marshal(name)
		if size += len(raw) + 1; size > maxMissing {
			break
		}
		missing, quoted = append(missing, name), append(quoted, fmt.Sprintf("%q", name))
	}
	word := "extension "
	if len(missing) > 1 {
		word = "extensions "
	}
	return &restoreError{code: backupwork.FailedExtension, detail: missing[0], extensions: missing, err: fmt.Errorf(word+"%s: %w", strings.Join(quoted, ", "), err)}
}

// What the journal says about an extension that cannot be made.
var (
	errNotInstalled = errors.New("not installed on this server")
	errNotAllowed   = errors.New("only a superuser can make it, and nobody said yes to it")
)
