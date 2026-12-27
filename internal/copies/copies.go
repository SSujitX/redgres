// Package copies sends backups away from this server (ADR-030). A helper that runs as
// root keeps the place and its secrets, and alone reads them. The console and the backup
// job ask it over a socket, and read from the record what became of a copy.
package copies

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/copystore"
)

const (
	// DefaultDir belongs to root alone, also its name: /etc/redgres can be read by the
	// console, but not written.
	DefaultDir = "/etc/redgres/copies"
	// DefaultSocket is where systemd listens for the helper.
	DefaultSocket = "/run/redgres-copies.sock"
	// AllowedFile is written by root, by hand: addresses inside this server or its network
	// that may be a place for copies, one in a line.
	AllowedFile = DefaultDir + "/" + allowedName

	settingsName = "settings.json"
	keyName      = "sftp-key"
	allowedName  = "allowed-addresses"

	// keyComment is what the other server shows beside the key.
	keyComment = "redgres"
)

// ErrOff means that there is no place for copies.
var ErrOff = errors.New("no copies leave this server")

// Settings is all that the owner has chosen.
type Settings struct {
	Version int             `json:"version"` // 1
	Place   copystore.Place `json:"place"`
	// FilePassword locks every copy.
	FilePassword string `json:"file_password"`
	// KeepDays is how many days with a copy stay at the place, or 0 for all.
	KeepDays int `json:"keep_days"`
	// AfterOwn sends the backups that the owner asked for, too.
	AfterOwn bool      `json:"after_own"`
	Since    time.Time `json:"since"`
}

// Load reads the settings in dir, with the key for SFTP. Without any it is ErrOff.
func Load(dir string) (Settings, error) {
	var s Settings
	raw, err := os.ReadFile(filepath.Join(dir, settingsName))
	if errors.Is(err, fs.ErrNotExist) {
		return s, ErrOff
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil || s.Version != 1 || s.Place.Invalid() != "" || !backupfile.ValidPassword(s.FilePassword) || s.KeepDays < 0 {
		return Settings{}, errors.New("the settings of the copies are damaged")
	}
	if s.Place.Kind == copystore.KindSFTP && s.Place.SignIn == copystore.SignInKey {
		s.Place.PrivateKey, err = os.ReadFile(filepath.Join(dir, keyName))
	}
	return s, err
}

// Key returns the key for SFTP in dir and its public half. Without one it makes it.
func Key(dir string) (private []byte, public string, err error) {
	private, err = os.ReadFile(filepath.Join(dir, keyName))
	if errors.Is(err, fs.ErrNotExist) {
		if private, public, err = copystore.NewKey(keyComment); err != nil {
			return nil, "", err
		}
		return private, public, replace(filepath.Join(dir, keyName), private, 0o600)
	}
	if err != nil {
		return nil, "", err
	}
	public, err = copystore.PublicKey(private, keyComment)
	return private, public, err
}

func save(dir string, s Settings) error {
	return writeJSON(filepath.Join(dir, settingsName), s, 0o600)
}

func writeJSON(path string, value any, mode fs.FileMode) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return replace(path, append(raw, '\n'), mode)
}

// replace writes a file as a whole, and it is on the disk before it has its name.
func replace(path string, content []byte, mode fs.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(content)
	if err == nil && mode != 0o600 {
		err = temp.Chmod(mode)
	}
	if err = errors.Join(err, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Sender tells the copies of this server from those of another one that uses the same
// place: only its own are ever deleted. It is a part of a hash, because the ID of a
// machine is not for others to see.
func Sender(machineFile string) string {
	id, err := os.ReadFile(machineFile)
	if err != nil || len(strings.TrimSpace(string(id))) == 0 {
		name, _ := os.Hostname()
		id = []byte(name)
	}
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(string(id))))
	mac.Write([]byte("redgres copies"))
	return hex.EncodeToString(mac.Sum(nil)[:4])
}

const nameTime = "2006-01-02-150405"

var copyName = regexp.MustCompile(`^redgres-([a-z0-9-]{1,40})-([0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{6})-([0-9a-f]{8})\.age$`)

// Named is what the name of a copy says.
type Named struct {
	Server, Sender string
	MadeAt         time.Time
}

// ReadName takes the name of a copy apart, such as
// redgres-db1-2026-12-28-024100-1f2e3d4c.age.
func ReadName(name string) (Named, bool) {
	parts := copyName.FindStringSubmatch(name)
	if parts == nil {
		return Named{}, false
	}
	at, err := time.Parse(nameTime, parts[2])
	return Named{parts[1], parts[3], at}, err == nil
}

// IsCopy reports whether Redgres has given a file its name.
func IsCopy(name string) bool {
	_, ok := ReadName(name)
	return ok
}

func nameOf(set *backupfile.Set, sender string) string {
	return "redgres-" + backupfile.ServerInName(set.Server) + "-" + set.MadeAt.Format(nameTime) + "-" + sender + ".age"
}

// OpenPlace connects to a place under the rules of this server. dir has the addresses
// that root allows.
func OpenPlace(ctx context.Context, dir string, place copystore.Place, options copystore.Options) (copystore.Store, error) {
	allowed, err := copystore.ReadAllowed(filepath.Join(dir, allowedName))
	if err != nil {
		return nil, &copystore.Error{Code: backupwork.CopyAllowed, Detail: err.Error()}
	}
	options.Allowed = append(allowed, options.Allowed...)
	return copystore.Open(ctx, place, options)
}
