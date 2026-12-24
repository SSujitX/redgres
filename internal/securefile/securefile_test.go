package securefile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenRegularRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("canary"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	file, err := OpenRegular(link, os.O_RDONLY, 0)
	if file != nil {
		_ = file.Close()
	}
	if !errors.Is(err, ErrNotRegular) {
		t.Fatalf("err = %v, want ErrNotRegular", err)
	}
}

func TestOpenRegularRejectsTrunc(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state")
	const canary = "do-not-truncate"
	if err := os.WriteFile(path, []byte(canary), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := OpenRegular(path, os.O_RDWR|os.O_TRUNC, 0)
	if file != nil {
		_ = file.Close()
	}
	if err == nil {
		t.Fatal("expected O_TRUNC rejection")
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(raw) != canary {
		t.Fatalf("file truncated: %q", raw)
	}
}

func TestOpenRegularRejectsIntermediateDirectorySymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	jail := filepath.Join(root, "jail")
	if err := os.Mkdir(jail, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(jail, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	file, err := OpenRegular(filepath.Join(link, "sub", "state"), os.O_CREATE|os.O_RDWR, 0o600)
	if file != nil {
		_ = file.Close()
	}
	if err == nil {
		t.Fatal("expected intermediate directory symlink rejection")
	}
	entries, readErr := os.ReadDir(outside)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("outside directory was touched: %v", entries)
	}
}

func TestOpenRegularUnderRejectsEscape(t *testing.T) {
	jail := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(jail, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	file, err := OpenRegularUnder(jail, filepath.Join(link, "sub", "state"), os.O_CREATE|os.O_RDWR, 0o600)
	if file != nil {
		_ = file.Close()
	}
	if err == nil {
		t.Fatal("expected jail escape rejection")
	}
	entries, readErr := os.ReadDir(outside)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("outside directory was touched: %v", entries)
	}
}

func TestEnsureRealDirRejectsIntermediateSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	jail := filepath.Join(root, "jail")
	if err := os.Mkdir(jail, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(jail, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := EnsureRealDir(filepath.Join(link, "sub"), 0o700); err == nil {
		t.Fatal("expected intermediate directory symlink rejection")
	}
	entries, readErr := os.ReadDir(outside)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("outside directory was touched: %v", entries)
	}
}

func TestVerifyRegularPathRejectsReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := OpenRegular(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if err := os.Rename(path, filepath.Join(dir, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyRegularPath(path, file); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("err = %v, want ErrNotRegular", err)
	}
}

func TestOpenDirWalksOnlyRealDirectories(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(base, "real", "inner")
	if err := os.MkdirAll(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenDir(inner + string(filepath.Separator))
	if err != nil {
		t.Fatalf("real directory: %v", err)
	}
	opened, err1 := dir.Stat(".")
	want, err2 := os.Stat(inner)
	if err := errors.Join(err1, err2, dir.Close()); err != nil || !os.SameFile(opened, want) {
		t.Fatalf("opened another directory (%v)", err)
	}
	if top, err := OpenDir(filepath.VolumeName(base) + string(filepath.Separator)); err != nil {
		t.Fatalf("top directory: %v", err)
	} else {
		_ = top.Close()
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"relative", file, filepath.Join(base, "missing"), filepath.Join(file, "below")} {
		if dir, err := OpenDir(path); err == nil {
			_ = dir.Close()
			t.Errorf("%s was opened", path)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "real"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, path := range []string{link, filepath.Join(link, "inner")} {
		if dir, err := OpenDir(path); err == nil {
			_ = dir.Close()
			t.Errorf("%s was opened through a symlink", path)
		}
	}
}

func TestDiscard(t *testing.T) {
	dir := t.TempDir()
	path, outside := filepath.Join(dir, "x.request"), filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(outside, []byte("stays"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, plant := range map[string]func() error{
		"file":              func() error { return os.WriteFile(path, nil, 0o600) },
		"empty directory":   func() error { return os.Mkdir(path, 0o700) },
		"link to itself":    func() error { return os.Symlink(path, path) },
		"link to a file":    func() error { return os.Symlink(outside, path) },
		"link to elsewhere": func() error { return os.Symlink(filepath.Dir(outside), path) },
	} {
		if err := plant(); err != nil {
			t.Logf("%s: %v", name, err) // Windows needs a right for links
			continue
		}
		if kept, err := Discard(path); kept != "" || err != nil {
			t.Errorf("%s: %q, %v", name, kept, err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: still there, %v", name, err)
		}
	}
	if body, err := os.ReadFile(outside); err != nil || string(body) != "stays" {
		t.Errorf("a link was followed: %q, %v", body, err)
	}
	if kept, err := Discard(path); kept != "" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("nothing there: %q, %v", kept, err)
	}

	// Twice, because the second one must not meet the first.
	for range 2 {
		if err := os.MkdirAll(filepath.Join(path, "a", "b"), 0o700); err != nil {
			t.Fatal(err)
		}
		kept, err := Discard(path)
		if err != nil || filepath.Dir(kept) != dir {
			t.Fatalf("full directory: %q, %v", kept, err)
		}
		if _, err := os.Lstat(filepath.Join(kept, "a", "b")); err != nil {
			t.Error(err)
		}
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("still there, %v", err)
		}
	}
}

func TestChmodRegular(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state-wal")
	if err := ChmodRegular(path, 0o600); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ChmodRegular(filepath.Join(dir, "folder"), 0o600); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("folder: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for _, before := range []fs.FileMode{0o644, 0o600, 0o400, 0o777} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, before); err != nil {
			t.Fatal(err)
		}
		if err := ChmodRegular(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%v became %v (%v)", before, info.Mode().Perm(), err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := ChmodRegular(path, 0o600); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("link: %v", err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("the file behind the link was changed: %v %v", info, err)
	}
}
