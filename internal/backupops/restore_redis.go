package backupops

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/SSujitX/redgres/internal/config"
)

// redisRestorer exchanges the data of the Redis container of this server. cfg says how
// the administrator signs in.
type redisRestorer struct {
	cfg config.Config
}

var errNotBuilt = errors.New("not built yet")

// check says whether Redis can take this dump, without changing anything, and how many
// keys and how much memory it has.
func (r *redisRestorer) check(ctx context.Context, rdb *os.File) (keys, usedBytes int64, err error) {
	return 0, 0, errNotBuilt
}

// replace puts the dump in the place of the present data. With users, an ACL LIST from
// a backup, it replaces all users but default. keep is the name of the folder in /data
// that what was there goes to; empty removes it. When replace fails, the old data is back.
func (r *redisRestorer) replace(ctx context.Context, rdb *os.File, users io.Reader, keep string) (keys int64, err error) {
	return 0, errNotBuilt
}

// exchange makes the kept data the present one, and the present one the kept.
func (r *redisRestorer) exchange(ctx context.Context, keep string) (keys int64, err error) {
	return 0, errNotBuilt
}

// forget deletes kept data. Kept data that is not there is no error.
func (r *redisRestorer) forget(ctx context.Context, keep string) error { return errNotBuilt }

// sizeOf is what kept data takes on the disk.
func (r *redisRestorer) sizeOf(ctx context.Context, keep string) (bytes int64, err error) {
	return 0, errNotBuilt
}

// recover ends what a power cut or a kill left in the middle of replace or exchange:
// Redis runs again with the data from before. It changes nothing when nothing was open.
func (r *redisRestorer) recover(ctx context.Context) error { return errNotBuilt }
