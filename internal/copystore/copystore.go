// Package copystore keeps files at a place away from this server (ADR-030): a storage
// that speaks S3, or a server with SFTP. It knows nothing of what is in the files.
//
// What the other side says is foreign. Of its answers only a fixed code comes out of
// this package, and a detail that has passed a check.
package copystore

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

// Why something at the place did not work. The console has a sentence for each.
const (
	AddressUnknown  = "address_unknown"  // no such name
	AddressRefused  = "address_refused"  // inside this server or its network
	NoConnection    = "no_connection"    // nobody answers, or the line broke
	HungUp          = "hung_up"          // it answered and ended the call before anybody signed in
	Certificate     = "certificate"      // of another name, or from nobody that this server trusts
	CertificateDate = "certificate_date" // not valid now, or the clock here is wrong
	ClockWrong      = "clock"
	KeyRefused      = "key_refused" // the key or the password
	WrongRegion     = "region"      // the detail is the right one, when it is known
	BucketMissing   = "bucket_missing"
	FolderMissing   = "folder_missing"
	NotAStorage     = "no_storage" // something answers there, but no S3 and no SFTP
	WriteRefused    = "write_refused"
	ReadRefused     = "read_refused"
	ListRefused     = "list_refused"
	DeleteRefused   = "delete_refused"
	NoRoom          = "no_room"
	HostKeyNew      = "host_key_new" // nobody has said yet that it is the right one
	HostKeyChanged  = "host_key_changed"
	StorageFailed   = "storage_failed" // everything else
	NotThere        = "not_there"      // the file
)

// Error is one of the codes above. What stands behind it is for the journal of root.
type Error struct {
	Code   string
	Detail string
	// Soon says that the same can work in some minutes.
	Soon bool
	err  error
}

func (e *Error) Error() string {
	text := e.Code
	if e.Detail != "" {
		text += " (" + e.Detail + ")"
	}
	if e.err != nil {
		text += ": " + e.err.Error()
	}
	return text
}

func (e *Error) Unwrap() error { return e.err }

// CodeOf is the code of an error of this package, or empty.
func CodeOf(err error) string {
	var known *Error
	if errors.As(err, &known) {
		return known.Code
	}
	return ""
}

// File is one that lies at the place. Its name has no folder in it.
type File struct {
	Name string
	Size int64
	At   time.Time
}

// Store is one place. Nothing in it is used by two at the same time.
type Store interface {
	// Put sends exactly size bytes. The file is there under its name only when all of
	// it is.
	Put(ctx context.Context, name string, size int64, from io.Reader) error
	// List names the files of the folder whose name ours accepts.
	List(ctx context.Context, ours func(name string) bool) ([]File, error)
	// Size is that of one file, also for a key that may not list.
	Size(ctx context.Context, name string) (int64, error)
	// Open reads a file from an offset on.
	Open(ctx context.Context, name string, from int64) (io.ReadCloser, error)
	Delete(ctx context.Context, name string) error
	// Clean removes what an earlier Put left behind when it was cut off.
	Clean(ctx context.Context, ours func(name string) bool) error
	Close() error
}

const (
	KindS3   = "s3"
	KindSFTP = "sftp"

	SignInKey      = "key"
	SignInPassword = "password"
)

// Place is where the files go, with what opens it. Secret never leaves the server that
// it was typed on, except to the place itself.
type Place struct {
	Kind string `json:"kind"`
	// Address is the host, with a port when it is not the usual one.
	Address string `json:"address"`
	// Folder is where the files go in the bucket or on the server. It can be empty.
	Folder string `json:"folder,omitempty"`

	// S3
	Region string `json:"region,omitempty"`
	Bucket string `json:"bucket,omitempty"`
	KeyID  string `json:"key_id,omitempty"`

	// SFTP
	User   string `json:"user,omitempty"`
	SignIn string `json:"sign_in,omitempty"`
	// HostKey is the key of the server as the owner has accepted it, in the form of an
	// authorized_keys file.
	HostKey string `json:"host_key,omitempty"`

	// Secret is the secret key of S3 or the password of SFTP.
	Secret string `json:"secret,omitempty"`
	// PrivateKey signs in with SFTP. It has a file of its own.
	PrivateKey []byte `json:"-"`
}

var (
	hostText   = regexp.MustCompile(`^(?i)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	regionText = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	bucketText = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,61}[A-Za-z0-9]$`)
	folderText = regexp.MustCompile(`^[A-Za-z0-9._/@=+-]{1,200}$`)
	userText   = regexp.MustCompile(`^[A-Za-z0-9._@+-]{1,64}$`)
)

// Tidy brings what somebody typed or copied from a page of the provider into the one
// form that is kept.
func (p Place) Tidy() Place {
	p.Address = strings.TrimSuffix(strings.TrimSpace(p.Address), "/")
	switch p.Kind {
	case KindS3:
		p.Address = strings.TrimPrefix(p.Address, "https://")
		p.User, p.SignIn, p.HostKey = "", "", ""
		p.Folder = strings.Trim(strings.TrimSpace(p.Folder), "/")
	case KindSFTP:
		p.Address = strings.TrimPrefix(p.Address, "sftp://")
		p.Region, p.Bucket, p.KeyID = "", "", ""
		p.Folder = strings.TrimSpace(p.Folder)
		if p.Folder != "/" {
			p.Folder = strings.TrimSuffix(p.Folder, "/")
		}
		p.HostKey = strings.TrimSpace(p.HostKey)
		if p.SignIn == SignInKey {
			p.Secret = ""
		}
	}
	p.Address = strings.ToLower(p.Address)
	p.Region, p.Bucket, p.KeyID, p.User = strings.TrimSpace(p.Region), strings.TrimSpace(p.Bucket), strings.TrimSpace(p.KeyID), strings.TrimSpace(p.User)
	return p
}

// Invalid names the field that cannot be right, or nothing. The place has been tidied.
func (p Place) Invalid() string {
	if p.Kind != KindS3 && p.Kind != KindSFTP {
		return "kind"
	}
	if _, _, err := splitAddress(p.Address, "443"); err != nil {
		return "address"
	}
	if p.Folder != "" && (!folderText.MatchString(p.Folder) || !plainFolder(p.Folder)) {
		return "folder"
	}
	if p.Kind == KindS3 {
		switch {
		case !bucketText.MatchString(p.Bucket) || strings.Contains(p.Bucket, ".."):
			return "bucket"
		case p.Region != "" && !regionText.MatchString(p.Region):
			return "region"
		case !typeable(p.KeyID, 256):
			return "key_id"
		case !typeable(p.Secret, 1024):
			return "secret"
		}
		return ""
	}
	switch {
	case !userText.MatchString(p.User):
		return "user"
	case p.SignIn != SignInKey && p.SignIn != SignInPassword:
		return "sign_in"
	case p.SignIn == SignInPassword && (p.Secret == "" || len(p.Secret) > 1024 || strings.ContainsAny(p.Secret, "\x00\r\n")):
		return "secret"
	}
	if p.HostKey != "" {
		if _, err := parseHostKey(p.HostKey); err != nil {
			return "host_key"
		}
	}
	return ""
}

// Same reports whether both are the same door, whatever opens it. Only then may a
// secret that is kept be used for the other: it must not go to a place that somebody
// else has named.
func (p Place) Same(other Place) bool {
	return p.Kind == other.Kind && p.Address == other.Address && p.Bucket == other.Bucket &&
		p.KeyID == other.KeyID && p.User == other.User && p.SignIn == other.SignIn && p.HostKey == other.HostKey
}

func typeable(text string, most int) bool {
	return text != "" && len(text) <= most && !strings.ContainsFunc(text, func(r rune) bool { return r <= ' ' || r > '~' })
}

func plainFolder(folder string) bool {
	for i, part := range strings.Split(folder, "/") {
		if part == "." || part == ".." || part == "" && i > 0 && folder != "/" {
			return false
		}
	}
	return true
}

// Options are the same for every place.
type Options struct {
	// Allowed are addresses inside this server or its network that root has allowed.
	Allowed []netip.Prefix
	// PartBytes is how much goes at once to S3; tests make it small.
	PartBytes int64
	// Quick tries everything once, for somebody who waits for the answer.
	Quick bool
	// pause waits between two tries, now is the clock, and roots are the ones of the
	// system unless a test brings its own.
	pause func(ctx context.Context, try int) error
	now   func() time.Time
	roots *x509.CertPool
}

func (o Options) tries() int {
	if o.Quick {
		return 1
	}
	return usualTries
}

func (o Options) filled() Options {
	if o.PartBytes == 0 {
		o.PartBytes = partBytes
	}
	if o.pause == nil {
		o.pause = pauseBefore
	}
	if o.now == nil {
		o.now = time.Now
	}
	return o
}

// Open gets ready to use a place. With SFTP it signs in.
func Open(ctx context.Context, p Place, options Options) (Store, error) {
	options = options.filled()
	if p.Kind == KindSFTP {
		return openSFTP(ctx, p, options)
	}
	return newS3(p, options)
}

// pauseBefore gives a storage that is busy, or a line that is gone, longer each time.
func pauseBefore(ctx context.Context, try int) error {
	timer := time.NewTimer(time.Second << min(try, 5))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
