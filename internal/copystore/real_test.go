package copystore

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/copystore/copystoretest"
)

// The same as with the servers of the other tests, against real ones: scripts/copies-check.sh
// starts them.

// realOptions allow the addresses of the check, which are not of the internet.
func realOptions() Options {
	return Options{Allowed: []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}, PartBytes: 5 << 20,
		pause: func(ctx context.Context, _ int) error {
			time.Sleep(50 * time.Millisecond)
			return ctx.Err()
		}}
}

func fails(t *testing.T, what, code string, err error) {
	t.Helper()
	if CodeOf(err) != code {
		t.Errorf("%s: %v instead of %s", what, err, code)
	}
}

// uploads are those that nobody has ended.
func uploads(t *testing.T, store *s3Store) (keys []string) {
	t.Helper()
	var page struct {
		Uploads []struct {
			Key string `xml:"Key"`
		} `xml:"Upload"`
	}
	if err := store.answer(context.Background(), ask{method: http.MethodGet, query: map[string]string{"uploads": ""}}, &page); err != nil {
		t.Fatal(err)
	}
	for _, one := range page.Uploads {
		keys = append(keys, one.Key)
	}
	return keys
}

func TestARealStorage(t *testing.T) {
	real, ctx := copystoretest.RealS3(t), context.Background()
	place := Place{Kind: KindS3, Address: real.Address, Bucket: "client-check", Folder: "everything", Region: real.Region, KeyID: real.KeyID, Secret: real.Secret}
	store := openPlace(t, place, realOptions()).(*s3Store)
	everyStore(t, store, 5<<20)

	list := func(place Place, options Options) error {
		_, err := openPlace(t, place, options).List(ctx, isAge)
		return err
	}
	for _, wrong := range []time.Duration{-time.Hour, time.Hour} {
		options := realOptions()
		options.now = func() time.Time { return time.Now().Add(wrong) }
		fails(t, "a clock that is wrong by "+wrong.String(), ClockWrong, list(place, options))
	}
	stranger := realOptions()
	stranger.roots = x509.NewCertPool()
	stranger.Quick = true
	fails(t, "a certificate that nobody trusts", Certificate, list(place, stranger))
	change := func(change func(*Place)) Place { other := place; change(&other); return other }
	fails(t, "a bucket that is not there", BucketMissing, list(change(func(p *Place) { p.Bucket = "no-such-bucket" }), realOptions()))
	fails(t, "a wrong secret", KeyRefused, list(change(func(p *Place) { p.Secret = "not-the-secret" }), realOptions()))
	fails(t, "an unknown key", KeyRefused, list(change(func(p *Place) { p.KeyID = "nobody" }), realOptions()))
	fails(t, "another region", WrongRegion, list(change(func(p *Place) { p.Region = "us-west-1" }), realOptions()))

	// A key that may do everything but delete.
	writer := openPlace(t, change(func(p *Place) { p.KeyID, p.Secret, p.Folder = real.WriterID, real.WriterSecret, "kept" }), realOptions())
	data := anything(11 << 20)
	if err := writer.Put(ctx, "for-ever.age", int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatalf("a key that may not delete does not write: %v", err)
	}
	if files, err := writer.List(ctx, isAge); err != nil || len(files) != 1 {
		t.Fatalf("%v, %v", files, err)
	}
	fails(t, "deleting without the right to", DeleteRefused, writer.Delete(ctx, "for-ever.age"))

	// A line that breaks in the middle of the second part, and then one that stays broken.
	line := copystoretest.NewLine(t, real.Address)
	broken := openPlace(t, change(func(p *Place) { p.Address, p.Folder = line.Address, "broken" }), realOptions())
	line.BreakAfter(7<<20, false)
	if err := broken.Put(ctx, "once.age", int64(len(data)), bytes.NewReader(data)); err != nil || line.Breaks() != 1 {
		t.Fatalf("a line that breaks once: %v, %d", err, line.Breaks())
	}
	if files, err := broken.List(ctx, isAge); err != nil || len(files) != 1 || files[0].Size != int64(len(data)) {
		t.Fatalf("%v, %v", files, err)
	}
	line.BreakAfter(7<<20, true)
	fails(t, "a line that stays broken", NoConnection, broken.Put(ctx, "twice.age", int64(len(data)), bytes.NewReader(data)))
	line.Mend()
	if left := uploads(t, store); len(left) != 1 {
		t.Fatalf("the part that arrived: %v", left)
	}
	if err := broken.Clean(ctx, isAge); err != nil || len(uploads(t, store)) != 0 {
		t.Fatalf("%v, left: %v", err, uploads(t, store))
	}
	if files, err := broken.List(ctx, isAge); err != nil || len(files) != 1 {
		t.Fatalf("%v, %v", files, err)
	}
}

func TestARealSFTPServer(t *testing.T) {
	real, ctx := copystoretest.RealSFTP(t), context.Background()
	place := Place{Kind: KindSFTP, Address: real.Address, User: real.User, SignIn: SignInPassword, Secret: real.Password, Folder: "everything/of-the-check"}
	_, err := Open(ctx, place, realOptions())
	var known *Error
	if !errors.As(err, &known) || known.Code != HostKeyNew {
		t.Fatalf("got %v", err)
	}
	place.HostKey = known.Detail
	everyStore(t, openPlace(t, place, realOptions()), 3_000_000)

	change := func(change func(*Place)) Place { other := place; change(&other); return other }
	_, err = Open(ctx, change(func(p *Place) { p.Secret = "not the password" }), realOptions())
	fails(t, "a wrong password", KeyRefused, err)
	_, err = Open(ctx, change(func(p *Place) { p.HostKey = testHostKey(t) }), realOptions())
	fails(t, "another key than the accepted one", HostKeyChanged, err)
	closed := openPlace(t, change(func(p *Place) { p.Folder = real.ReadOnly }), realOptions())
	fails(t, "a folder of somebody else", WriteRefused, closed.Put(ctx, "a.age", 1, strings.NewReader("a")))

	private, public, err := NewKey("check")
	if err != nil {
		t.Fatal(err)
	}
	key := change(func(p *Place) { p.SignIn, p.Secret, p.PrivateKey, p.Folder = SignInKey, "", private, "with-a-key" })
	_, err = Open(ctx, key, realOptions())
	fails(t, "a key that the server does not know", KeyRefused, err)
	if err := os.WriteFile(real.Keys, []byte(public+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := openPlace(t, key, realOptions())
	data := anything(11 << 20)
	if err := store.Put(ctx, "one.age", int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}

	line := copystoretest.NewLine(t, real.Address)
	key.Address = line.Address
	broken := openPlace(t, key, realOptions())
	line.BreakAfter(7<<20, false)
	fails(t, "a line that breaks", NoConnection, broken.Put(ctx, "two.age", int64(len(data)), bytes.NewReader(data)))
	if files, err := store.List(ctx, func(string) bool { return true }); err != nil || len(files) != 2 {
		t.Fatalf("a whole file and a half one: %v, %v", files, err)
	}
	if files, err := store.List(ctx, isAge); err != nil || len(files) != 1 {
		t.Fatalf("the half one has the name of a whole one: %v, %v", files, err)
	}
	if err := store.Clean(ctx, isAge); err != nil {
		t.Fatal(err)
	}
	if files, err := store.List(ctx, func(string) bool { return true }); err != nil || len(files) != 1 {
		t.Fatalf("%v, %v", files, err)
	}
}
