package copystore

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	// half is the end of the name of a file that is not complete yet.
	half = ".part"
	// atOnce pieces of 32 KiB are on the way together. One after the other, a server
	// far away would take a day for what the line can do in an hour.
	atOnce = 64
)

type sftpStore struct {
	conn   *ssh.Client
	files  *sftp.Client
	folder string
	stop   func() bool // ends the watch over the context
	// writing is there while a file is half at the place. It is closed when that is over.
	writing atomic.Pointer[chan struct{}]
}

func parseHostKey(text string) (ssh.PublicKey, error) {
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil || len(options) > 0 || len(strings.TrimSpace(string(rest))) > 0 {
		return nil, errors.New("this is not the key of a server")
	}
	return key, nil
}

// Fingerprint is the short form of a key that people compare, such as SHA256:abc.
func Fingerprint(hostKey string) string {
	key, err := parseHostKey(hostKey)
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}

// NewKey makes a key pair for SFTP. The public half is one line for the
// authorized_keys file of the other server.
func NewKey(comment string) (private []byte, public string, err error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	block, err := ssh.MarshalPrivateKey(key, comment)
	if err != nil {
		return nil, "", err
	}
	private = pem.EncodeToMemory(block)
	public, err = PublicKey(private, comment)
	return private, public, err
}

// PublicKey is the public half of a key that NewKey made.
func PublicKey(private []byte, comment string) (string, error) {
	key, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return "", errors.New("the key for SFTP cannot be read")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey()))) + " " + comment, nil
}

// The kinds of keys that a server can show, the best one first. Without this list the
// library would also take the old ones with SHA-1.
var hostKeyKinds = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}

// kindsOf is what a server that has this key can be asked for. A server has several
// keys, and would otherwise show another one than the one that was accepted.
func kindsOf(key ssh.PublicKey) []string {
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{key.Type()}
}

// checkHostKey accepts the one key of the place. Nothing secret has been sent before.
func checkHostKey(p Place) (ssh.HostKeyCallback, []string, error) {
	if p.HostKey == "" {
		return func(_ string, _ net.Addr, key ssh.PublicKey) error {
			return &Error{Code: HostKeyNew, Detail: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))}
		}, hostKeyKinds, nil
	}
	known, err := parseHostKey(p.HostKey)
	if err != nil {
		return nil, nil, err
	}
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if string(key.Marshal()) != string(known.Marshal()) {
			return &Error{Code: HostKeyChanged, Detail: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))}
		}
		return nil
	}, kindsOf(known), nil
}

func openSFTP(ctx context.Context, p Place, options Options) (_ *sftpStore, err error) {
	host, port, err := splitAddress(p.Address, "22")
	if err != nil {
		return nil, &Error{Code: AddressUnknown, err: err}
	}
	check, kinds, err := checkHostKey(p)
	if err != nil {
		return nil, &Error{Code: HostKeyChanged, err: err}
	}
	config := &ssh.ClientConfig{User: p.User, HostKeyCallback: check, HostKeyAlgorithms: kinds, ClientVersion: "SSH-2.0-Redgres"}
	if p.SignIn == SignInKey {
		key, err := ssh.ParsePrivateKey(p.PrivateKey)
		if err != nil {
			return nil, &Error{Code: KeyRefused, err: errors.New("the key for SFTP cannot be read")}
		}
		config.Auth = []ssh.AuthMethod{ssh.PublicKeys(key)}
	} else {
		config.Auth = []ssh.AuthMethod{ssh.Password(p.Secret), ssh.KeyboardInteractive(func(_, _ string, questions []string, shown []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for i := range questions {
				if shown[i] { // it does not ask for a password
					return nil, errors.New("the server asks for more than a password")
				}
				answers[i] = p.Secret
			}
			return answers, nil
		})}
	}
	conn, err := options.dial(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, connectionError(err)
	}
	s := &sftpStore{folder: cmp.Or(p.Folder, ".")}
	// The libraries know no context. Without the connection they end at once. Before that, Put
	// has a moment to take away what is half there: nobody may come to this place again.
	stop := context.AfterFunc(ctx, func() {
		if over := s.writing.Load(); over != nil {
			select {
			case <-*over:
			case <-time.After(stopTime):
			}
		}
		_ = conn.Close()
	})
	defer func() {
		if err != nil {
			stop()
			_ = conn.Close()
		}
	}()
	shaken, channels, requests, err := ssh.NewClientConn(conn, net.JoinHostPort(host, port), config)
	if err != nil {
		return nil, handshakeError(ctx, err)
	}
	client := ssh.NewClient(shaken, channels, requests)
	files, err := sftp.NewClient(client, sftp.UseConcurrentWrites(true), sftp.MaxConcurrentRequestsPerFile(atOnce))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{Code: NotAStorage, err: err}
	}
	s.conn, s.files, s.stop = client, files, stop
	return s, nil
}

func handshakeError(ctx context.Context, err error) error {
	var known *Error
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &known):
		return known
	case strings.Contains(err.Error(), "unable to authenticate"): // it has no type
		return &Error{Code: KeyRefused, err: err}
	case strings.Contains(err.Error(), "no common algorithm"), strings.Contains(err.Error(), "overflow reading version string"):
		return &Error{Code: NotAStorage, err: err}
	}
	// OpenSSH does that from 9.8 on, for some minutes after several wrong tries.
	var line net.Error
	if errors.Is(err, io.EOF) || errors.As(err, &line) && !line.Timeout() {
		return &Error{Code: HungUp, Soon: true, err: err}
	}
	return connectionError(err)
}

// problem turns what the server says into a code. refused is the one for a right that is
// missing, and missing the one for something that is not there.
func (s *sftpStore) problem(ctx context.Context, err error, refused, missing string) error {
	var known *Error
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return errors.Join(ctx.Err(), err)
	case errors.As(err, &known):
		return known
	case errors.Is(err, fs.ErrPermission):
		return &Error{Code: refused, err: err}
	case errors.Is(err, fs.ErrNotExist):
		return &Error{Code: missing, err: err}
	case errors.Is(err, sftp.ErrSSHFxConnectionLost), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed), errors.Is(err, os.ErrDeadlineExceeded):
		return &Error{Code: NoConnection, Soon: true, err: err}
	}
	var status *sftp.StatusError
	if errors.As(err, &status) {
		return &Error{Code: StorageFailed, Soon: true, err: err}
	}
	var line *net.OpError
	return &Error{Code: NoConnection, Soon: errors.As(err, &line), err: err}
}

func (s *sftpStore) at(name string) string { return path.Join(s.folder, name) }

// ensureFolder makes the folder when it is missing. A server that shows only one folder
// often lets nobody make another.
func (s *sftpStore) ensureFolder(ctx context.Context) error {
	info, err := s.files.Stat(s.folder)
	if err == nil && !info.IsDir() {
		return &Error{Code: FolderMissing, err: errors.New("a file has the name of the folder")}
	}
	if errors.Is(err, fs.ErrNotExist) {
		if s.files.MkdirAll(s.folder) != nil {
			return &Error{Code: FolderMissing, err: err}
		}
		return nil
	}
	return s.problem(ctx, err, FolderMissing, FolderMissing)
}

func (s *sftpStore) free() (bytes uint64, known bool) {
	stat, err := s.files.StatVFS(s.folder)
	if err != nil || stat.Frsize == 0 {
		return 0, false
	}
	return stat.Bavail * stat.Frsize, true
}

// Put writes under another name, so that a file with the right name is a whole one.
func (s *sftpStore) Put(ctx context.Context, name string, size int64, from io.Reader) (err error) {
	if err := s.ensureFolder(ctx); err != nil {
		return err
	}
	if free, known := s.free(); known && free < uint64(size) {
		return &Error{Code: NoRoom, err: fmt.Errorf("%d bytes free", free)}
	}
	over := make(chan struct{})
	s.writing.Store(&over)
	defer func() { s.writing.Store(nil); close(over) }()
	if ctx.Err() != nil { // the connection may be closed already
		return ctx.Err()
	}
	partial := s.at(name + half)
	file, err := s.files.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return s.problem(ctx, err, WriteRefused, FolderMissing)
	}
	defer func() {
		if err != nil {
			_ = s.files.Remove(partial)
		}
	}()
	exact := &exactReader{ctx: ctx, from: from, left: size}
	sent, err := file.ReadFromWithConcurrency(exact, atOnce)
	if short := exact.err.Load(); short != nil {
		_ = file.Close()
		return *short
	}
	if err == nil {
		if err = file.Sync(); err != nil && unknownWish(err) {
			err = nil // not every server can say that it is on its disk
		}
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		if free, known := s.free(); known && free < atOnce*32<<10 {
			return &Error{Code: NoRoom, err: err}
		}
		return s.problem(ctx, err, WriteRefused, FolderMissing)
	}
	info, err := s.files.Stat(partial)
	if err != nil {
		return s.problem(ctx, err, ReadRefused, WriteRefused)
	}
	if sent != size || info.Size() != size {
		return &Error{Code: StorageFailed, Soon: true, err: fmt.Errorf("%d bytes arrived instead of %d", info.Size(), size)}
	}
	return s.problem(ctx, s.rename(partial, s.at(name)), WriteRefused, WriteRefused)
}

func unknownWish(err error) bool {
	var status *sftp.StatusError
	return errors.Is(err, sftp.ErrSSHFxOpUnsupported) || errors.As(err, &status) && status.FxCode() == sftp.ErrSSHFxOpUnsupported
}

// rename takes the place of a file of before, which a plain rename of SFTP does not.
func (s *sftpStore) rename(from, to string) error {
	if _, ok := s.files.HasExtension("posix-rename@openssh.com"); ok {
		return s.files.PosixRename(from, to)
	}
	if err := s.files.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return s.files.Rename(from, to)
}

// exactReader gives exactly as many bytes as were promised. err is what was wrong with
// the source, apart from what was wrong with the server. The library reads in a
// goroutine that can still be there when the server has said no.
type exactReader struct {
	ctx  context.Context
	from io.Reader
	left int64
	err  atomic.Pointer[error]
}

func (r *exactReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n, err := r.from.Read(p[:min(int64(len(p)), r.left)])
	r.left -= int64(n)
	if err == nil && r.left > 0 {
		err = r.ctx.Err()
	}
	if err != nil && r.left > 0 {
		err = fmt.Errorf("what is sent ended too early: %w", err)
		r.err.Store(&err)
		return n, err
	}
	return n, nil
}

func (s *sftpStore) List(ctx context.Context, ours func(string) bool) (out []File, err error) {
	entries, err := s.files.ReadDirContext(ctx, s.folder)
	if err != nil {
		return nil, s.problem(ctx, err, ListRefused, FolderMissing)
	}
	for _, entry := range entries {
		if entry.Mode().IsRegular() && ours(entry.Name()) {
			out = append(out, File{entry.Name(), entry.Size(), entry.ModTime()})
		}
	}
	return out, nil
}

func (s *sftpStore) Size(ctx context.Context, name string) (int64, error) {
	info, err := s.files.Stat(s.at(name))
	if err != nil {
		return 0, s.problem(ctx, err, ReadRefused, NotThere)
	}
	return info.Size(), nil
}

func (s *sftpStore) Open(ctx context.Context, name string, from int64) (io.ReadCloser, error) {
	file, err := s.files.Open(s.at(name))
	if err == nil && from > 0 {
		_, err = file.Seek(from, io.SeekStart)
	}
	if err != nil {
		return nil, s.problem(ctx, err, ReadRefused, NotThere)
	}
	return &sftpReader{file, s, ctx}, nil
}

type sftpReader struct {
	*sftp.File
	store *sftpStore
	ctx   context.Context
}

func (r *sftpReader) Read(p []byte) (int, error) {
	n, err := r.File.Read(p)
	if err != nil && err != io.EOF {
		err = r.store.problem(r.ctx, err, ReadRefused, NotThere)
	}
	return n, err
}

func (s *sftpStore) Delete(ctx context.Context, name string) error {
	err := s.files.Remove(s.at(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return s.problem(ctx, err, DeleteRefused, NotThere)
}

func (s *sftpStore) Clean(ctx context.Context, ours func(string) bool) error {
	left, err := s.List(ctx, func(name string) bool {
		whole, isHalf := strings.CutSuffix(name, half)
		return isHalf && ours(whole)
	})
	if CodeOf(err) == FolderMissing {
		return nil // the first Put makes it
	}
	for _, one := range left {
		err = errors.Join(err, s.Delete(ctx, one.Name))
	}
	return err
}

func (s *sftpStore) Close() error {
	s.stop()
	return errors.Join(s.files.Close(), s.conn.Close())
}
