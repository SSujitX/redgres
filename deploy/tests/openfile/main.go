// Openfile makes a small locked backup file with the code that makes every download and copy.
// The computers of open.py open it without Redgres.
//
// usage: go run ./deploy/tests/openfile FILE <PASSWORD-FILE
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: openfile FILE")
	}
	password, err := io.ReadAll(io.LimitReader(os.Stdin, 1024))
	if err != nil {
		return err
	}
	c := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: strings.Repeat("0123456789abcdef", 2),
		MadeAt: time.Now().UTC().Truncate(time.Second), Tested: "passed"}
	files := map[string][]byte{}
	// The sizes are those at which a block of tar or a piece of age ends, and a large one.
	for i, one := range []struct {
		database string
		bytes    int
	}{{"shop", 0}, {"büro", 511}, {"blog", 512}, {"forum", 64 << 10}, {"archive", 48<<20 + 1}} {
		body := make([]byte, one.bytes)
		_, _ = rand.NewChaCha8([32]byte{byte(i)}).Read(body)
		sum := sha256.Sum256(body)
		f := backupwork.File{Name: fmt.Sprintf("postgres-%04d.dump", i+1), Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), Database: one.database, Verified: true}
		c.Files, files[f.Name] = append(c.Files, f), body
	}
	readme := []byte(backupfile.Readme(c, "db1", nil, nil))
	sum := sha256.Sum256(readme)
	c.Files = append([]backupwork.File{{Name: backupwork.ReadmeName, Bytes: int64(len(readme)), SHA256: hex.EncodeToString(sum[:])}}, c.Files...)
	files[backupwork.ReadmeName] = readme

	out, err := os.OpenFile(os.Args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	err = backupfile.Write(context.Background(), out, strings.TrimSpace(string(password)), backupfile.Source{Contents: c, Open: func(name string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(files[name])), nil
	}})
	return errors.Join(err, out.Close())
}
