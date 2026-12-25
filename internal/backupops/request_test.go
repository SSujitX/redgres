package backupops

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
)

func writeRequest(t *testing.T, path string, request any) {
	t.Helper()
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestARequestIsTakenOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.request")
	want := backupwork.BackupRequest{ID: randomID(), At: time.Now().UTC().Round(0)}
	writeRequest(t, path, want)
	var got backupwork.BackupRequest
	if err := takeRequest(path, nil, &got); err != nil || got.ID != want.ID || !got.At.Equal(want.At) {
		t.Fatalf("request = %+v, %v", got, err)
	}
	if err := takeRequest(path, nil, &got); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the second time = %v", err)
	}
}

func TestRequestsThatAreNotOnesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.request")
	good := `{"id":"` + randomID() + `","at":"2026-12-25T10:00:00Z"}`
	for what, body := range map[string]string{
		"nothing": "", "text": "now", "another field": `{"id":"x","at":"2026-12-25T10:00:00Z","path":"/etc/shadow"}`,
		"two": good + good, "too large": good + strings.Repeat(" ", maxRequest),
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		err := takeRequest(path, nil, &backupwork.BackupRequest{})
		if err == nil || errors.Is(err, errStuck) || errors.Is(err, fs.ErrNotExist) || strings.Contains(err.Error(), "shadow") {
			t.Errorf("%s = %v", what, err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stays: %v", what, err)
		}
	}
	now := time.Now()
	for at, ok := range map[time.Time]bool{
		now: true, now.Add(-time.Minute): true, now.Add(3 * time.Second): true,
		now.Add(-backupwork.RequestLife - time.Second): false, now.Add(time.Minute): false, {}: false,
	} {
		if err := inTime(at, now); (err == nil) != ok {
			t.Errorf("a request from %s = %v", at, err)
		}
	}
}

func TestStopEndsOnlyTheRunThatIsMeant(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.stop")
	id, other := randomID(), randomID()
	put := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	there := func() bool { _, err := os.Lstat(path); return err == nil }
	if stopAsked(path, nil, id) {
		t.Error("nobody asked")
	}
	put(id + "\n")
	if !stopAsked(path, nil, id) || there() {
		t.Error("its own ID did not count, or stays")
	}
	put(other)
	if stopAsked(path, nil, id) || !there() {
		t.Error("the stop for the other job was taken")
	}
	old := time.Now().Add(-backupwork.RequestLife - time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if stopAsked(path, nil, id) || there() {
		t.Error("an old stop for nobody stays")
	}
	put("../../etc")
	if stopAsked(path, nil, id) || there() {
		t.Error("what is no ID stays")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	put(id)
	watchStop(ctx, path, nil, id, cancel)
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Errorf("the watch ended with %v", ctx.Err())
	}
}
