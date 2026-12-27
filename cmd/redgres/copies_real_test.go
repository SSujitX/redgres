package main

import (
	"bytes"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupfile/backupfiletest"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copies"
	"github.com/SSujitX/redgres/internal/copystore"
	"github.com/SSujitX/redgres/internal/copystore/copystoretest"
)

// A new server that knows nothing brings a copy back from a real place, over a line that
// breaks. scripts/copies-check.sh starts the places.
func TestFetchFromRealPlaces(t *testing.T) {
	storage, server := copystoretest.RealS3(t), copystoretest.RealSFTP(t)
	options := copystore.Options{Allowed: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}}
	bring := func(t *testing.T, place copystore.Place, answers func(address string) []string) {
		c := newCopiesTest(t)
		c.open, c.pause = copies.OpenPlace, waitBetween
		old := t.TempDir()
		id := strings.Repeat("a", 32)
		backupfiletest.MakeSet(t, old, id, time.Now(), backupwork.ByTimer, true)
		backupfiletest.Grow(t, old, id, 40<<20)
		set, err := copies.OpenSet(old, id, c.vaultKey, c.allowed)
		if err != nil {
			t.Fatal(err)
		}
		defer set.Close()
		var file bytes.Buffer
		if err := backupfile.Write(t.Context(), &file, filePassword, set.Source); err != nil {
			t.Fatal(err)
		}
		store, err := c.open(t.Context(), c.dir, place, options)
		if err == nil {
			err = store.Put(t.Context(), copyTwo, int64(file.Len()), bytes.NewReader(file.Bytes()))
			_ = store.Close()
		}
		if err != nil {
			t.Fatal(err)
		}

		line := copystoretest.NewLine(t, place.Address)
		c.typed = answers(line.Address)
		ask := c.line
		c.line = func(question string) (string, error) {
			if strings.HasPrefix(question, "Press Enter") { // the owner adds the key over there
				_, rest, _ := strings.Cut(c.say.String(), "\n\nssh-")
				key, _, _ := strings.Cut(rest, "\n")
				if err := os.WriteFile(server.Keys, []byte("ssh-"+key+"\n"), 0o644); err != nil {
					return "", err
				}
			}
			answer, err := ask(question)
			if strings.HasPrefix(question, "Is it the right one") {
				line.BreakAfter(25<<20, false)
			}
			return answer, err
		}
		if place.Kind == copystore.KindS3 {
			line.BreakAfter(25<<20, false)
		}
		path := c.in("back.age")
		if err := c.fetch(t.Context(), []string{"--to", path}); err != nil {
			t.Fatalf("%v\n%s", err, c.say)
		}
		if line.Breaks() != 1 || !strings.Contains(c.say.String(), "and goes on") {
			t.Fatalf("the line broke %d times\n%s", line.Breaks(), c.say)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, file.Bytes()) {
			t.Fatalf("%d of %d bytes, %v", len(got), file.Len(), err)
		}
	}
	t.Run("s3", func(t *testing.T) {
		place := copystore.Place{Kind: copystore.KindS3, Address: storage.Address, Bucket: "helper-check", Folder: "fetched", Region: storage.Region, KeyID: storage.KeyID, Secret: storage.Secret}
		bring(t, place, func(address string) []string {
			return []string{"1", "https://" + address, place.Bucket, place.Folder, place.Region, place.KeyID, place.Secret}
		})
	})
	t.Run("sftp", func(t *testing.T) {
		place := copystore.Place{Kind: copystore.KindSFTP, Address: server.Address, User: server.User, Folder: "fetched", SignIn: copystore.SignInPassword, Secret: server.Password}
		_, err := copies.OpenPlace(t.Context(), t.TempDir(), place, options)
		var known *copystore.Error
		if !errors.As(err, &known) || known.Code != copystore.HostKeyNew {
			t.Fatalf("the key of the server: %v", err)
		}
		place.HostKey = known.Detail
		bring(t, place, func(address string) []string {
			return []string{"2", "sftp://" + address, place.User, place.Folder, "", "", "y"}
		})
	})
}
