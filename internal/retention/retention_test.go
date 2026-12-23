package retention

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLogLimitGoesThroughTheFile(t *testing.T) {
	dir := t.TempDir()
	if got := ReadLogLimit(dir); got != DefaultLogMB {
		t.Fatalf("without a file: %d", got)
	}
	for _, mb := range LogChoicesMB {
		if err := WriteLogLimit(dir, mb); err != nil {
			t.Fatal(err)
		}
		if got := ReadLogLimit(dir); got != mb {
			t.Fatalf("wrote %d, read %d", mb, got)
		}
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 {
		t.Fatalf("left behind: %v %v", left, err)
	}
}

func TestOnlyListedLimitsCount(t *testing.T) {
	for _, text := range []string{"", "0", "-1", "1", "255", "257", "1e9", "512MB", "99999999999999999999", "512\n512"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, LogLimitFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ReadLogLimit(dir); got != DefaultLogMB {
			t.Errorf("%q counts as %d", text, got)
		}
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, LogLimitFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := ReadLogLimit(dir); got != DefaultLogMB {
		t.Errorf("a directory counts as %d", got)
	}
}

func TestDefaultsAreChoices(t *testing.T) {
	if !slices.Contains(LogChoicesMB, DefaultLogMB) || !slices.Contains(AuditChoicesDays, DefaultAuditDays) {
		t.Fatal("a default is not among the choices")
	}
}
