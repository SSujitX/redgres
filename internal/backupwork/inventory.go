package backupwork

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
)

const (
	InventoryKind = "redgres.inventory"
	ContentsKind  = "redgres.backup-file"

	// MaxFiles is how many files a downloaded backup can have.
	MaxFiles = 1100

	maxInventory = 32 << 20
	maxContents  = 4 << 20
	// maxText bounds each text in an inventory, maxParts all settings or all rights
	// of one database together.
	maxText  = 1024
	maxParts = 64 << 10
	// maxList bounds each list, and maxValues all names and values together: an element
	// of three bytes takes a hundred times as much in memory.
	maxList   = 10000
	maxValues = 1 << 20
)

// Inventory is what a server has to know to bring back what is in a backup. It
// holds the databases that belong to Redgres and names the others.
type Inventory struct {
	Kind    string    `json:"kind"`
	Version int       `json:"version"` // 1
	MadeAt  time.Time `json:"made_at"`
	By      By        `json:"by"`

	Server     string `json:"server"`     // host name
	System     string `json:"system"`     // such as Debian GNU/Linux 13
	Redgres    string `json:"redgres"`    // version
	PostgreSQL int    `json:"postgresql"` // server_version_num
	Redis      string `json:"redis"`      // version, such as 8.2.9
	// VaultKey is a fingerprint of the key that Vault is encrypted with.
	VaultKey string `json:"vault_key"`

	Databases []Database  `json:"databases"`
	Roles     []Role      `json:"roles"`
	Vault     []Saved     `json:"vault"`
	RedisData RedisData   `json:"redis_data"`
	Outside   []Outside   `json:"outside"` // what is not in here, and why
	Missing   []Forgotten `json:"missing"` // databases without a dump in this backup

	// Without names the parts beside the databases that are not in this backup, Untested
	// what its restore test left out. Both came with 1.6, and older versions pass over them.
	Without  []backup.Gap `json:"without,omitempty"`
	Untested []backup.Gap `json:"untested,omitempty"`
}

// Database is a project database as it was.
type Database struct {
	Name     string `json:"name"`
	File     string `json:"file"` // of the dump, in the backup
	Owner    string `json:"owner"`
	Bytes    int64  `json:"bytes"` // on the disk, not of the dump
	Encoding string `json:"encoding"`
	Provider string `json:"provider"` // libc, icu or builtin
	Collate  string `json:"collate"`
	Ctype    string `json:"ctype"`
	Locale   string `json:"locale,omitempty"`    // of icu and builtin
	ICURules string `json:"icu_rules,omitempty"` // of icu
	// ConnectionLimit is -1 without one.
	ConnectionLimit int        `json:"connection_limit"`
	Template        bool       `json:"template,omitempty"`
	Comment         string     `json:"comment,omitempty"`
	Settings        []Settings `json:"settings"`
	Grants          []Grant    `json:"grants"`
	// Defaults are the rights that new objects of the owner get.
	Defaults   []DefaultGrant `json:"defaults"`
	Extensions []Extension    `json:"extensions"`
	// Tables maps a quoted name, schema and table, to its rows, counted to 100,000 at
	// most as in the restore test.
	Tables map[string]int64 `json:"tables"`
}

// Settings are what ALTER DATABASE and ALTER ROLE IN DATABASE set.
type Settings struct {
	Role   string   `json:"role,omitempty"` // empty for all
	Values []string `json:"values"`         // name=value, as PostgreSQL keeps it
}

type Grant struct {
	To        string `json:"to"` // empty for everybody
	Right     string `json:"right"`
	Grantable bool   `json:"grantable,omitempty"`
}

type DefaultGrant struct {
	Schema string  `json:"schema,omitempty"` // empty for all
	On     string  `json:"on"`               // TABLES, SEQUENCES, FUNCTIONS, TYPES, SCHEMAS or LARGE OBJECTS
	Grants []Grant `json:"grants"`
}

type Extension struct {
	Name    string `json:"name"`
	Schema  string `json:"schema"`
	Version string `json:"version"`
	// Trusted is what the old server said. The new one decides for itself.
	Trusted bool `json:"trusted"`
	// Grants are rights on its objects that differ from what it comes with.
	Grants []ObjectGrant `json:"grants,omitempty"`
}

type ObjectGrant struct {
	Kind string `json:"kind"` // FOREIGN DATA WRAPPER, FUNCTION, TABLE, SEQUENCE, TYPE, SCHEMA, LANGUAGE
	Name string `json:"name"` // quoted, with schema and arguments where it has some
	Grant
}

// Role is a login or group that redgres_admin belongs to. It has no other
// attributes: one that has more is Outside.
type Role struct {
	Name            string    `json:"name"`
	Login           bool      `json:"login"`
	Inherit         bool      `json:"inherit"`
	ConnectionLimit int       `json:"connection_limit"`
	Verifier        string    `json:"verifier,omitempty"` // SCRAM-SHA-256
	ValidUntil      time.Time `json:"valid_until,omitzero"`
	Comment         string    `json:"comment,omitempty"`
	Settings        []string  `json:"settings,omitempty"`
	MemberOf        []Member  `json:"member_of,omitempty"` // only of roles in this inventory
}

type Member struct {
	Role    string `json:"role"`
	Inherit bool   `json:"inherit"`
	Set     bool   `json:"set"`
}

// Saved is one row of the vault, still encrypted.
type Saved struct {
	Kind     string `json:"kind"` // what the vault calls it: a PostgreSQL role or a Redis user
	Name     string `json:"name"`
	Password string `json:"sealed"`
}

type RedisData struct {
	Keys      int64 `json:"keys"`
	Users     int   `json:"users"`      // without default
	UsedBytes int64 `json:"used_bytes"` // in memory
}

// Outside is a database or a role that somebody made without Redgres.
type Outside struct {
	Kind string `json:"kind"` // database or role
	Name string `json:"name"`
}

type Forgotten struct {
	Name   string `json:"name"`
	Reason string `json:"reason"` // a Reason constant of package backup
}

// Contents is the first entry of a downloaded file. It names all others, in
// their order, so that nothing can be missing without being noticed.
type Contents struct {
	Kind    string    `json:"kind"`
	Version int       `json:"version"` // 1
	Backup  string    `json:"backup"`  // ID
	MadeAt  time.Time `json:"made_at"` // when the backup was complete
	Tested  string    `json:"tested"`  // passed, failed or not_tested
	Files   []File    `json:"files"`
}

type File struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
	// Database is the name of the database when the file is its dump.
	Database string `json:"database,omitempty"`
	// Verified is false for a dump that did not pass its restore test.
	Verified bool `json:"verified,omitempty"`
}

var ErrInventory = errors.New("this is not what lies in a backup of Redgres")

// ReadInventory reads and checks an inventory.
func ReadInventory(r io.Reader) (*Inventory, error) {
	var in Inventory
	if err := decode(r, maxInventory, &in); err != nil {
		return nil, err
	}
	if in.Kind != InventoryKind || in.Version != 1 {
		return nil, ErrInventory
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	return &in, nil
}

// ReadContents reads and checks the first entry of a file.
func ReadContents(r io.Reader) (*Contents, error) {
	var c Contents
	if err := decode(r, maxContents, &c); err != nil {
		return nil, err
	}
	if c.Kind != ContentsKind || c.Version != 1 || !ValidID(c.Backup) || !ValidTime(c.MadeAt) || len(c.Files) == 0 || len(c.Files) > MaxFiles {
		return nil, ErrInventory
	}
	seen := map[string]bool{ContentsName: true}
	for _, f := range c.Files {
		if !validFile(f.Name) || seen[f.Name] || f.Bytes < 0 || !sha256Hex.MatchString(f.SHA256) || f.Database != "" && !ValidName(f.Database) {
			return nil, ErrInventory
		}
		seen[f.Name] = true
	}
	return &c, nil
}

// MadeBy reads from an inventory only who asked for the backup. That stands near its
// beginning, and all of it can be many megabytes. Anything unexpected is ByUnknown.
func MadeBy(r io.Reader) By {
	dec := json.NewDecoder(io.LimitReader(r, 4<<10))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return ByUnknown
	}
	for {
		name, err := dec.Token()
		if err != nil || !dec.More() {
			return ByUnknown
		}
		value, err := dec.Token()
		if _, inner := value.(json.Delim); err != nil || inner {
			return ByUnknown
		}
		if name == "by" {
			if by := By(fmt.Sprint(value)); by == ByTimer || by == ByOwner {
				return by
			}
			return ByUnknown
		}
	}
}

// LeftOut reads from an inventory only what the restore test left out or found broken.
func LeftOut(r io.Reader) ([]backup.Gap, error) {
	var said struct {
		Untested []backup.Gap `json:"untested"`
	}
	if err := decode(r, maxInventory, &said); err != nil {
		return nil, err
	}
	return said.Untested, nil
}

func decode(r io.Reader, limit int64, dest any) error {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > limit || !bounded(raw) || json.Unmarshal(raw, dest) != nil {
		return ErrInventory
	}
	return nil
}

// bounded counts what is in raw before anything is made of it.
func bounded(raw []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var around []int // elements so far, for each list and object that is open
	for values := 0; values <= maxValues; {
		token, err := dec.Token()
		if err != nil {
			return err == io.EOF
		}
		if token == json.Delim(']') || token == json.Delim('}') {
			around = around[:len(around)-1]
			continue
		}
		values++
		if n := len(around); n > 0 && around[n-1] >= 0 {
			if around[n-1]++; around[n-1] > maxList {
				return false
			}
		}
		switch token {
		case json.Delim('['):
			around = append(around, 0)
		case json.Delim('{'):
			around = append(around, -1) // its names and values are not a list
		}
	}
	return false
}

func (in *Inventory) check() error {
	names := map[string]bool{}
	roles := map[string]bool{}
	for _, role := range in.Roles {
		if !ValidName(role.Name) || roles[role.Name] || len(role.Verifier) > maxText || role.Verifier != "" && !verifier.MatchString(role.Verifier) ||
			len(role.Comment) > maxParts || size(role.Settings) > maxParts {
			return ErrInventory
		}
		roles[role.Name] = true
	}
	for _, role := range in.Roles {
		for _, member := range role.MemberOf {
			if !roles[member.Role] || member.Role == role.Name {
				return ErrInventory
			}
		}
	}
	for _, db := range in.Databases {
		settings := 0
		for _, s := range db.Settings {
			if s.Role != "" && !ValidName(s.Role) {
				return ErrInventory
			}
			settings += size(s.Values)
		}
		if !ValidName(db.Name) || names[db.Name] || !roles[db.Owner] || db.Bytes < 0 || !dumpFile.MatchString(db.File) || db.ConnectionLimit < -1 ||
			!slices.Contains([]string{"libc", "icu", "builtin"}, db.Provider) ||
			size([]string{db.Encoding, db.Collate, db.Ctype, db.Locale}) > maxText || len(db.ICURules)+len(db.Comment)+settings > maxParts ||
			!grants(db.Grants, databaseRights) {
			return ErrInventory
		}
		names[db.Name] = true
		for _, d := range db.Defaults {
			rights, ok := defaultRights[d.On]
			if !ok || d.Schema != "" && !ValidName(d.Schema) || !grants(d.Grants, rights) {
				return ErrInventory
			}
		}
		for _, e := range db.Extensions {
			if !ValidName(e.Name) || !ValidName(e.Schema) || e.Version == "" || len(e.Version) > maxText || len(e.Grants) > maxList {
				return ErrInventory
			}
		}
	}
	for _, saved := range in.Vault {
		if saved.Name == "" || len(saved.Name) > maxText || len(saved.Kind) > maxText || len(saved.Password) > 16<<10 {
			return ErrInventory
		}
	}
	return nil
}

func size(texts []string) (n int) {
	for _, text := range texts {
		n += len(text)
	}
	return n
}

func grants(list []Grant, rights []string) bool {
	if len(list) > maxList {
		return false
	}
	for _, g := range list {
		if g.To != "" && !ValidName(g.To) || !slices.Contains(rights, g.Right) {
			return false
		}
	}
	return true
}

// Gaps are Without and Untested without what cannot be true: nobody checks an inventory
// for them when it is read, because no job goes by them.
func (in *Inventory) Gaps() (without, untested []backup.Gap) {
	for _, one := range in.Without {
		if one.IsWithout() && !slices.ContainsFunc(without, func(g backup.Gap) bool { return g.Part == one.Part }) {
			without = append(without, one)
		}
	}
	for _, one := range in.Untested {
		if one.IsUntested() && (one.Name == "" || ValidName(one.Name)) {
			untested = append(untested, one)
		}
	}
	return without, untested
}
