package backupops

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
)

func TestARecordIsForEverybodyToRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	var got backupwork.BackupRun
	if err := readRecord(path, &got); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("without a record: %v", err)
	}
	for _, step := range []backupwork.Step{backupwork.StepPreparing, backupwork.StepDatabases} {
		if err := writeRecord(path, backupwork.BackupRun{ID: "a", Step: step}); err != nil {
			t.Fatal(err)
		}
	}
	if err := readRecord(path, &got); err != nil || got.Step != backupwork.StepDatabases {
		t.Fatalf("record = %+v, %v", got, err)
	}
	if left, _ := os.ReadDir(filepath.Dir(path)); len(left) != 1 {
		t.Errorf("files beside the record: %v", left)
	}
	requireLinux(t)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %v, %v", info.Mode(), err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := readRecord(path, &got); err == nil {
		t.Error("a record that everybody can write was believed")
	}
}
