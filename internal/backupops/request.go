package backupops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/securefile"
)

const (
	maxRequest = 4 << 10
	// clockStep is how far the clock may have been set back since the console wrote
	// a request.
	clockStep = 5 * time.Second
	stopPoll  = time.Second
)

// errStuck says that a request could not be removed. Nothing may be done for it:
// systemd would start the job for the same one again and again.
var errStuck = errors.New("the request could not be removed")

// readFromConsole reads a small file from a folder where the account of the console
// can put anything. The folder itself may belong to root, so it does not tell which
// account that is.
func readFromConsole(path string, console *account) ([]byte, error) {
	// A link could point at any file of root. A pipe would hold the job.
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	owner := ownerOf(info)
	switch {
	case !info.Mode().IsRegular():
		return nil, errors.New("it is not a regular file")
	case owner != os.Geteuid() && (console == nil || owner != console.uid):
		return nil, errors.New("it belongs to another account")
	case linksOf(info) != 1:
		return nil, errors.New("it has another name too")
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxRequest+1))
	if err == nil && len(raw) > maxRequest {
		err = errors.New("it is too large")
	}
	return raw, err
}

// takeRequest reads what the console asks for into a request and removes it, before
// anything is done for it. Without a request the error is fs.ErrNotExist, also when
// it is gone by the time of the removal: then the console has given up on it.
func takeRequest(path string, console *account, request any) error {
	raw, err := readFromConsole(path, console)
	if errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, removeErr := securefile.Discard(path); errors.Is(removeErr, fs.ErrNotExist) {
		return removeErr
	} else if removeErr != nil {
		return fmt.Errorf("%w: %w", errStuck, removeErr)
	}
	if err != nil {
		return fmt.Errorf("the request cannot be used: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(request) != nil {
		// The reason of the decoder would repeat what is in the request.
		return errors.New("the request cannot be read")
	}
	if _, more := dec.Token(); !errors.Is(more, io.EOF) {
		return errors.New("something follows the request")
	}
	return nil
}

// inTime refuses a request that was left behind, so that nothing begins when nobody
// expects it any more.
func inTime(at, now time.Time) error {
	switch {
	case now.Sub(at) > backupwork.RequestLife:
		return errors.New("the request is too old")
	case at.After(now.Add(clockStep)):
		return errors.New("the request is from the future")
	}
	return nil
}

// stopAsked reports whether the console wants to end the run with this ID. Another
// job may be the one that is meant, so the file stays while it could be.
func stopAsked(path string, console *account, id string) bool {
	raw, err := readFromConsole(path, console)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	asked := strings.TrimSpace(string(raw))
	if err == nil && asked != id && backupwork.ValidID(asked) {
		if info, err := os.Lstat(path); err != nil || time.Since(info.ModTime()) < backupwork.RequestLife {
			return false
		}
	}
	_, _ = securefile.Discard(path)
	return err == nil && asked == id
}

// watchStop calls stop once when the console wants to end the run, and ends with ctx.
func watchStop(ctx context.Context, path string, console *account, id string, stop func()) {
	tick := time.NewTicker(stopPoll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if stopAsked(path, console, id) {
				stop()
				return
			}
		}
	}
}
