package copies

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/securefile"
)

// ReadRecord reads what the helper has written. Without copies it is fs.ErrNotExist.
func ReadRecord(path string) (*backupwork.Copies, error) {
	raw, err := securefile.ReadRegularInfo(path, nil)
	if err != nil {
		return nil, err
	}
	var record backupwork.Copies
	if err := json.Unmarshal(raw, &record); err != nil {
		return nil, errors.New("the record of the copies is damaged")
	}
	return &record, nil
}

// Resume wakes the helper when the record says that a copy was cut off or is to be tried
// again, or that none has gone to the place yet. The timer of the backups asks for it every
// half hour.
func Resume(ctx context.Context, path string, helper Client) error {
	record, err := ReadRecord(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if last := record.Last; last != nil && last.EndedAt != nil && last.Again == nil {
		return nil
	}
	return helper.Wake(ctx)
}

// readDir names what is in a folder.
func readDir(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, entry := range entries {
		if entry.IsDir() {
			out = append(out, entry.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}
