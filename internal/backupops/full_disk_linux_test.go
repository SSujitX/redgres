package backupops

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
)

// Something else has filled the disk to its last byte, and it keeps none back for root, as
// with XFS. Neither the record nor the status can be written before older backups made room.
func TestADiskWithoutAFreeByte(t *testing.T) {
	const size = 100 << 20
	for name, by := range map[string]backupwork.By{"by the timer": backupwork.ByTimer, "by hand, as the owner has read": backupwork.ByOwner} {
		t.Run(name, func(t *testing.T) {
			disk := newDisk(t, "400m")
			j, r := testJob(t, &fakeSource{need: space{set: 1 << 20}})
			r.catalogDir, r.scratchRoot, r.free = filepath.Join(disk, "backups"), filepath.Join(disk, "tmp"), diskFree
			// Not even the time of an automatic backup can be noted.
			j.runFile, j.schedule.stamp = filepath.Join(disk, "state", "backup.json"), filepath.Join(disk, "state", "none", "daily")
			if err := errors.Join(os.Mkdir(r.scratchRoot, 0o755), os.Mkdir(filepath.Dir(j.runFile), 0o755)); err != nil {
				t.Fatal(err)
			}
			for hour := 12; hour > 3; hour-- {
				placeSetBy(t, r, backupwork.ByTimer, hoursAgo(hour), true, "app")
			}
			before, spare := setNames(t, r), spareOf(t, r)
			for _, id := range spare[:3] {
				resizeSet(t, r, id, size)
				if err := os.WriteFile(filepath.Join(r.catalogDir, setsName, id, "app.dump"), make([]byte, size), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			fill(t, filepath.Join(disk, "something else"))
			if free, _, err := diskFree(disk); err != nil || free != 0 {
				t.Fatalf("%d bytes are free, %v", free, err)
			}
			if by == backupwork.ByOwner {
				writeRequest(t, j.requestFile, backupwork.BackupRequest{ID: askedID, At: time.Now(), Remove: spare})
			}
			if err := j.run(t.Context()); err != nil {
				t.Fatal(err)
			}
			// 256 MiB have to stay free, so all three go and no more.
			left := setNames(t, r)
			if len(left) != len(before)-3+1 || slices.ContainsFunc(spare[:3], func(id string) bool { return slices.Contains(left, id) }) {
				t.Errorf("%d backups before, %d after", len(before), len(left))
			}
			run, status := j.last(), loadStatus(t, r)
			if run.By != by || run.Failed != "" || run.EndedAt == nil || !slices.Contains(left, run.Backup) {
				t.Errorf("the record says %+v", run)
			}
			if status.LastBackup == nil || status.LastRun == nil || by == backupwork.ByTimer && status.LastRun.Outcome != backup.OutcomeSucceeded {
				t.Errorf("the status says %+v", status)
			}
		})
	}
}

// What is full is the disk with backup.json, and the backups lie on another one that lacks
// room as well. The owner said which ones may go, but not for nothing.
func TestAFullDiskBesideTheBackups(t *testing.T) {
	disk, other := newDisk(t, "300m"), newDisk(t, "1m")
	j, r := testJob(t, &fakeSource{need: space{set: 1 << 20}})
	r.catalogDir, r.free, j.runFile = filepath.Join(disk, "backups"), diskFree, filepath.Join(other, "backup.json")
	for hour := 6; hour > 0; hour-- {
		resizeSet(t, r, placeSetBy(t, r, backupwork.ByTimer, hoursAgo(hour), true, "app"), 100<<20)
	}
	if err := os.WriteFile(filepath.Join(disk, "something else"), make([]byte, 100<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	fill(t, filepath.Join(other, "something else"))
	before := setNames(t, r)
	writeRequest(t, j.requestFile, backupwork.BackupRequest{ID: askedID, At: time.Now(), Remove: spareOf(t, r)})
	if err := j.run(t.Context()); err == nil || !slices.Equal(setNames(t, r), before) {
		t.Errorf("%d backups before, %d after, %v", len(before), len(setNames(t, r)), err)
	}
}

// systemd gives the unit an empty folder that nobody can write to when it finds no room for a
// private one.
func TestAFullDiskWithoutAPrivateFolder(t *testing.T) {
	disk, empty := newDisk(t, "300m"), newDisk(t, "1m")
	j, r := testJob(t, &fakeSource{need: space{set: 1 << 20}})
	r.catalogDir, r.free, r.scratchRoot = filepath.Join(disk, "backups"), diskFree, empty
	resizeSet(t, r, placeSetBy(t, r, backupwork.ByTimer, hoursAgo(1), true, "app"), 1<<20)
	if err := syscall.Mount("", empty, "", syscall.MS_REMOUNT|syscall.MS_RDONLY, ""); err != nil {
		t.Fatal(err)
	}
	if err := j.run(t.Context()); failureCode(err) != backup.FailureStorage {
		t.Errorf("with room on the disk: %v", err)
	}
	fill(t, filepath.Join(disk, "something else"))
	if err := j.run(t.Context()); failureCode(err) != backup.FailureDiskFull {
		t.Errorf("without room: %v", err)
	}
	if run := j.last(); run.Failed != backup.FailureDiskFull || run.NeedBytes != 257<<20 || run.FreeBytes != 0 {
		t.Errorf("the record says %+v", run)
	}
}

func newDisk(t *testing.T, size string) string {
	t.Helper()
	disk := t.TempDir()
	if err := syscall.Mount("tmpfs", disk, "tmpfs", 0, "mode=0755,size="+size); err != nil {
		t.Skipf("needs the right to mount: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(disk, syscall.MNT_DETACH) })
	return disk
}

// fill writes until nothing fits any more.
func fill(t *testing.T, path string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for piece := 1 << 20; piece >= 1; {
		if _, err := file.Write(make([]byte, piece)); errors.Is(err, syscall.ENOSPC) {
			piece /= 2
		} else if err != nil {
			t.Fatal(err)
		}
	}
}
