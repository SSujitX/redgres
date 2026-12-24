package logtidy

import (
	"errors"
	"io/fs"
	"os"

	"github.com/SSujitX/redgres/internal/hostsystem"
)

// rotationState is where logrotate notes what it did. It holds a lock on that file
// while it runs, and does not run while another does.
func rotationState(root string) string {
	if hostsystem.Read(root) == hostsystem.RHEL {
		return root + "/var/lib/logrotate/logrotate.status"
	}
	return root + "/var/lib/logrotate/status"
}

// lockRotation keeps logrotate from the logs until unlock is called. free is
// false when logrotate is at work now. Where it never ran there is no file, and
// nothing to wait for.
func lockRotation(root string) (unlock func(), free bool, err error) {
	path := rotationState(root)
	for range 3 {
		f, err := os.OpenFile(path, os.O_RDONLY|openSafely, 0)
		if errors.Is(err, fs.ErrNotExist) {
			return func() {}, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		unlock := func() { _ = f.Close() }
		if free, err := tryLock(f); err != nil || !free {
			unlock()
			return nil, false, err
		}
		// logrotate puts a new file in its place when it ends. A lock on the one
		// before stops nobody.
		if now, err := os.Lstat(path); err == nil && isFile(f, now) {
			return unlock, true, nil
		}
		unlock()
	}
	return nil, false, nil
}
