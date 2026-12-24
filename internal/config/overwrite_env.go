package config

import "os"

// envFile is what overwriting needs of an *os.File.
type envFile interface {
	WriteAt(b []byte, off int64) (int, error)
	Truncate(size int64) error
	Sync() error
}

// overwriteEnv puts next in the place of old, without a new file: redgres can write the
// settings, but not the folder they are in. The file is never empty in between, and on a
// full disk the old settings come back.
func overwriteEnv(path string, old []byte, next string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return overwrite(f, old, []byte(next))
}

func overwrite(f envFile, old, next []byte) error {
	put := func(content []byte) error {
		if _, err := f.WriteAt(content, 0); err != nil {
			return err
		}
		if err := f.Truncate(int64(len(content))); err != nil {
			return err
		}
		return f.Sync()
	}
	err := put(next)
	if err != nil {
		_ = put(old)
	}
	return err
}
