package redisadmin

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Metrics struct {
	Version          string `json:"version"`
	UptimeSeconds    int64  `json:"uptime_seconds"`
	ConnectedClients int64  `json:"connected_clients"`
	UsedMemoryBytes  int64  `json:"used_memory_bytes"`
	MaxMemoryBytes   int64  `json:"max_memory_bytes"`
	// MaxMemoryPolicy is what a full Redis does: noeviction refuses to store more,
	// every other one deletes keys. Empty when Redis does not say.
	MaxMemoryPolicy string `json:"max_memory_policy,omitempty"`
	// CannotSave says that the last attempt to write the data to the disk failed. Until
	// one works, Redis can refuse to store anything new.
	CannotSave bool    `json:"cannot_save"`
	OpsPerSec  int64   `json:"ops_per_sec"`
	DBSize     int64   `json:"db_size"`
	LatencyMS  float64 `json:"latency_ms"`
}

type Client interface {
	Ping(ctx context.Context) error
	Info(ctx context.Context) (string, error)
	DBSize(ctx context.Context) (int64, error)
	ACLList(ctx context.Context) ([]string, error)
	ACLSetUser(ctx context.Context, username string, rules ...string) error
	ACLDelUser(ctx context.Context, username string) (int64, error)
	ACLSave(ctx context.Context) error
	ACLFile(ctx context.Context) (string, error)
	// ACLLog is what Redis refused lately, the newest first.
	ACLLog(ctx context.Context) ([]ACLLogEntry, error)
	// KillUser ends the open connections of a user and says how many there were.
	KillUser(ctx context.Context, username string) (int64, error)
	// Databases are the numbers of the databases that hold keys.
	Databases(ctx context.Context) ([]int, error)
	// InDatabase is the same Redis with another database. close has to be called.
	InDatabase(number int) (keys KeyClient, close func())
	KeyClient
}

// ACL persistence modes reported by Service.ACLPersistence.
const (
	ACLPersistenceFile    = "file"
	ACLPersistenceMemory  = "memory"
	ACLPersistenceUnknown = "unknown"
)

const aclSaveTimeout = 2 * time.Second

type Service struct {
	client    Client
	adminUser string
}

// Persisted on every mutation result is false when Redis holds the change only
// in memory, so a Redis restart would silently undo it.
type CreateResult struct {
	User      User
	Password  string
	Persisted bool
}

type RotateResult struct {
	User      User
	Password  string
	Persisted bool
	Ended     *int64 // as in UpdateResult
}

type UpdateResult struct {
	User
	Persisted bool
	// Ended is how many open connections ended with it. It is nil when none had to, or
	// when Redis did not do it.
	Ended *int64
}

func NewService(client Client) *Service {
	return &Service{client: client}
}

func NewServiceAdmin(client Client, adminUser string) *Service {
	return &Service{client: client, adminUser: adminUser}
}

// ownNames are what the documents call the parts of Redgres that work with Redis. A new user
// of that name would look like one of them.
var ownNames = []string{"redis-admin", "redis-insight"}

// Protected says whether this user belongs to the server or to Redgres itself. That is known
// before Redis is asked.
func (s *Service) Protected(username string) bool {
	return s != nil && IsProtectedUsername(username, s.adminUser) || IsProtectedUsername(username, "")
}

func (s *Service) Ping(ctx context.Context) error {
	if s == nil || s.client == nil {
		return ErrNotConfigured
	}
	return s.ping(ctx)
}

// ping takes the answer of a Redis that cannot save its data for one: PING is refused then
// like a change, and everything that only reads still works. CannotSave of the Metrics says
// what is wrong.
func (s *Service) ping(ctx context.Context) error {
	if err := classifyRedisError(s.client.Ping(ctx)); err != nil && !errors.Is(err, ErrCannotSave) {
		return err
	}
	return nil
}

type SearchHit struct {
	Name string
}

type SearchResult struct {
	Hits      []SearchHit
	Truncated bool
}

func (s *Service) Search(ctx context.Context, q string, limit int) (SearchResult, error) {
	listed, err := s.ListUsers(ctx)
	if err != nil {
		return SearchResult{}, err
	}
	needle := strings.ToLower(q)
	out := SearchResult{Hits: make([]SearchHit, 0)}
	matched := 0
	for _, item := range listed.Users {
		if item.Protected {
			continue
		}
		if needle == "" || !strings.Contains(strings.ToLower(item.Username), needle) {
			continue
		}
		matched++
		if limit > 0 && len(out.Hits) >= limit {
			continue
		}
		out.Hits = append(out.Hits, SearchHit{Name: item.Username})
	}
	if listed.Truncated || (limit > 0 && matched > limit) {
		out.Truncated = true
	}
	return out, nil
}

func (s *Service) ListUsers(ctx context.Context) (UserList, error) {
	users, err := s.loadUsers(ctx)
	if err != nil {
		return UserList{Users: []User{}}, err
	}
	out := UserList{Users: users}
	if out.Users == nil {
		out.Users = []User{}
	}
	if len(out.Users) > maxACLUsers {
		out.Users = out.Users[:maxACLUsers]
		out.Truncated = true
	}
	return out, nil
}

func (s *Service) CreateUser(ctx context.Context, username, keyPattern, preset, queueKind string, commands []string) (CreateResult, error) {
	if err := ValidateUsername(username); err != nil {
		return CreateResult{}, err
	}
	if s.Protected(username) || slices.Contains(ownNames, username) {
		return CreateResult{}, ErrProtectedUser
	}
	pattern, err := NormalizePrefix(keyPattern)
	if err != nil {
		return CreateResult{}, err
	}
	resolved, cmds, err := resolveCreateGrants(preset, queueKind, commands)
	if err != nil {
		return CreateResult{}, err
	}
	if s == nil || s.client == nil {
		return CreateResult{}, ErrNotConfigured
	}
	lines, err := s.client.ACLList(ctx)
	if err != nil {
		return CreateResult{}, classifyRedisError(err)
	}
	if aclUsernameExists(lines, username) {
		return CreateResult{}, ErrConflict
	}
	password, err := GeneratePassword()
	if err != nil {
		return CreateResult{}, ErrUnavailable
	}
	rules := buildCreateACLRules(password, pattern, cmds)
	if err := s.client.ACLSetUser(ctx, username, rules...); err != nil {
		return CreateResult{}, notChanged(err)
	}
	return CreateResult{
		User: User{
			Username:     username,
			Enabled:      true,
			KeyPattern:   pattern,
			Preset:       resolved.preset,
			QueueKind:    resolved.queueKind,
			Protected:    false,
			RuleFidelity: RuleExact,
			Commands:     append([]string(nil), cmds...),
			Categories:   []string{},
			Channels:     channelsFor(pattern, cmds),
			ByHand:       []string{},
		},
		Password:  password,
		Persisted: s.persistACL(ctx),
	}, nil
}

// persistACL writes the live ACL to the server's ACL file. It uses its own
// bound because the mutation already happened: a caller that is out of time or
// gone must not turn a live change into one that vanishes on restart.
func (s *Service) persistACL(ctx context.Context) bool {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), aclSaveTimeout)
	defer cancel()
	return s.client.ACLSave(saveCtx) == nil
}

// ACLPersistence reports whether Redis is configured to keep ACL changes.
func (s *Service) ACLPersistence(ctx context.Context) string {
	if s == nil || s.client == nil {
		return ACLPersistenceUnknown
	}
	path, err := s.client.ACLFile(ctx)
	if err != nil {
		return ACLPersistenceUnknown
	}
	if path == "" {
		return ACLPersistenceMemory
	}
	return ACLPersistenceFile
}

func resolveCreateGrants(preset, queueKind string, commands []string) (inspectPreset, []string, error) {
	if preset == PresetCustom {
		if queueKind != "" {
			return inspectPreset{}, nil, ErrInvalidQueueKind
		}
		cmds, err := resolveCustomCommands(commands)
		if err != nil {
			return inspectPreset{}, nil, err
		}
		return inferPreset(cmds), cmds, nil
	}
	resolved, cmds, err := resolveNamedPreset(preset, queueKind)
	if err != nil {
		return inspectPreset{}, nil, err
	}
	if len(uniqueSorted(commands)) > 0 {
		return inspectPreset{}, nil, ErrInvalidCommands
	}
	return resolved, cmds, nil
}

func buildCreateACLRules(password, keyPattern string, commands []string) []string {
	rules := append([]string{"reset", "on", ">" + password, "~" + keyPattern}, channelRules(keyPattern, commands)...)
	rules = append(rules, "-@all")
	for _, cmd := range commands {
		rules = append(rules, "+"+strings.ToUpper(cmd))
	}
	return rules
}

func aclUsernameExists(lines []string, username string) bool {
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "user" && fields[1] == username {
			return true
		}
	}
	return false
}

func (s *Service) GetUser(ctx context.Context, username string) (User, error) {
	users, err := s.loadUsers(ctx)
	if err != nil {
		return User{}, err
	}
	for _, u := range users {
		if u.Username == username {
			return u, nil
		}
	}
	return User{}, ErrNotFound
}

// ByHandError names rules that somebody added to a user outside of Redgres and that nobody
// has agreed to lose.
type ByHandError struct{ Rules []string }

func (e *ByHandError) Error() string { return "rules added by hand would be lost" }

// UpdatePermissions replaces every rule of a user but its passwords. agreed names the rules
// that somebody added by hand and that may go; with any other one it changes nothing and
// returns a ByHandError.
func (s *Service) UpdatePermissions(ctx context.Context, username, keyPattern, preset, queueKind string, commands, agreed []string) (UpdateResult, error) {
	if s.Protected(username) {
		return UpdateResult{}, ErrProtectedUser
	}
	cmds, err := resolveUpdateGrants(preset, queueKind, commands)
	if err != nil {
		return UpdateResult{}, err
	}
	user, err := s.GetUser(ctx, username)
	if err != nil {
		return UpdateResult{}, err
	}
	pattern, err := NormalizePrefix(keyPattern)
	if err != nil {
		return UpdateResult{}, err
	}
	if lost := slices.DeleteFunc(slices.Clone(user.ByHand), func(rule string) bool { return slices.Contains(agreed, rule) }); len(lost) > 0 {
		return UpdateResult{}, &ByHandError{Rules: lost}
	}
	rules := buildUpdateACLRules(pattern, cmds)
	if err := s.client.ACLSetUser(ctx, username, rules...); err != nil {
		return UpdateResult{}, notChanged(err)
	}
	return s.afterUpdate(ctx, username)
}

func buildUpdateACLRules(keyPattern string, commands []string) []string {
	// clearselectors: a selector is an independent extra grant, so leaving one in
	// place would keep access the owner just removed.
	rules := append([]string{"clearselectors", "resetkeys", "~" + keyPattern}, channelRules(keyPattern, commands)...)
	rules = append(rules, "nocommands", "-@all")
	for _, cmd := range commands {
		rules = append(rules, "+"+strings.ToUpper(cmd))
	}
	return rules
}

func (s *Service) SetEnabled(ctx context.Context, username string, enabled bool) (UpdateResult, error) {
	if s.Protected(username) {
		return UpdateResult{}, ErrProtectedUser
	}
	if _, err := s.GetUser(ctx, username); err != nil {
		return UpdateResult{}, err
	}
	flag := "off"
	if enabled {
		flag = "on"
	}
	if err := s.client.ACLSetUser(ctx, username, flag); err != nil {
		return UpdateResult{}, notChanged(err)
	}
	var ended *int64
	if !enabled {
		ended = s.endConnections(ctx, username)
	}
	out, err := s.afterUpdate(ctx, username)
	out.Ended = ended
	return out, err
}

// endConnections comes after the change that keeps the user from signing in again: Redis
// leaves a connection that is open already alone. It is nil when Redis did not do it, and
// the change itself stands.
func (s *Service) endConnections(ctx context.Context, username string) *int64 {
	ended, err := s.client.KillUser(ctx, username)
	if err != nil {
		return nil
	}
	return &ended
}

func (s *Service) afterUpdate(ctx context.Context, username string) (UpdateResult, error) {
	persisted := s.persistACL(ctx)
	// Redis has made the change. A page that was closed meanwhile does not make it a failure.
	lookCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), aclSaveTimeout)
	defer cancel()
	user, err := s.GetUser(lookCtx, username)
	if err != nil {
		return UpdateResult{}, ErrOutcomeUnknown
	}
	return UpdateResult{User: user, Persisted: persisted}, nil
}

// RotateUser gives a user a new password. Programs that are connected already go on with
// the old one, unless endConnections is true.
func (s *Service) RotateUser(ctx context.Context, username string, endConnections bool) (RotateResult, error) {
	if s.Protected(username) {
		return RotateResult{}, ErrProtectedUser
	}
	user, err := s.GetUser(ctx, username)
	if err != nil {
		return RotateResult{}, err
	}
	password, err := GeneratePassword()
	if err != nil {
		return RotateResult{}, ErrUnavailable
	}
	err = s.client.ACLSetUser(ctx, username, "resetpass", ">"+password)
	if errors.Is(err, ErrOutcomeUnknown) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), aclSaveTimeout)
		defer cancel()
		if set, lookErr := s.HasPassword(ctx, username, password); lookErr != nil || !set {
			return RotateResult{}, ErrOutcomeUnknown // Redis may still do it
		}
	} else if err != nil {
		return RotateResult{}, classifyRedisError(err)
	}
	// Rotation changes nothing in User. Reading it back could fail after the old
	// password is already gone and would hide the only copy of the new one.
	out := RotateResult{User: user, Password: password}
	if endConnections {
		out.Ended = s.endConnections(ctx, username)
	}
	out.Persisted = s.persistACL(ctx)
	return out, nil
}

// HasPassword says whether Redis lets this user in with this password. Redis keeps the
// SHA-256 of each and lists it, so this needs no login. A saved password can be an old
// one: somebody may have changed it with redis-cli.
func (s *Service) HasPassword(ctx context.Context, username, password string) (bool, error) {
	if s == nil || s.client == nil {
		return false, ErrNotConfigured
	}
	lines, err := s.client.ACLList(ctx)
	if err != nil {
		return false, classifyRedisError(err)
	}
	sum := sha256.Sum256([]byte(password))
	want := []byte("#" + hex.EncodeToString(sum[:]))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "user" || fields[1] != username {
			continue
		}
		for _, field := range fields[2:] {
			if subtle.ConstantTimeCompare([]byte(field), want) == 1 {
				return true, nil
			}
		}
		return false, nil
	}
	return false, ErrNotFound
}

func (s *Service) DeleteUser(ctx context.Context, username string) (persisted bool, err error) {
	if s.Protected(username) {
		return false, ErrProtectedUser
	}
	if _, err := s.GetUser(ctx, username); err != nil {
		return false, err
	}
	n, err := s.client.ACLDelUser(ctx, username)
	if err != nil {
		return false, notChanged(err)
	}
	if n == 0 {
		return false, ErrNotFound
	}
	return s.persistACL(ctx), nil
}

func (s *Service) loadUsers(ctx context.Context) ([]User, error) {
	if s == nil || s.client == nil {
		return nil, ErrNotConfigured
	}
	lines, err := s.client.ACLList(ctx)
	if err != nil {
		return nil, classifyRedisError(err)
	}
	users := make([]User, 0, len(lines))
	for _, line := range lines {
		u, ok := parseACLLine(line)
		if !ok {
			continue
		}
		u.Protected = s.Protected(u.Username)
		users = append(users, u)
	}
	sort.Slice(users, func(i, j int) bool {
		return users[i].Username < users[j].Username
	})
	return users, nil
}

func (s *Service) Status(ctx context.Context) (Metrics, error) {
	if s == nil || s.client == nil {
		return Metrics{}, ErrNotConfigured
	}
	start := time.Now()
	if err := s.ping(ctx); err != nil {
		return Metrics{}, err
	}
	latencyMS := float64(time.Since(start).Microseconds()) / 1000.0
	info, err := s.client.Info(ctx)
	if err != nil {
		return Metrics{}, classifyRedisError(err)
	}
	metrics, err := metricsFromInfo(info)
	if err != nil {
		return Metrics{}, ErrUnavailable
	}
	n, err := s.client.DBSize(ctx)
	if err != nil {
		return Metrics{}, classifyRedisError(err)
	}
	metrics.DBSize = n
	metrics.LatencyMS = latencyMS
	return metrics, nil
}

// notChanged is classifyRedisError for a change. Without an answer nobody knows whether
// Redis made it.
func notChanged(err error) error {
	if errors.Is(err, ErrOutcomeUnknown) {
		return ErrOutcomeUnknown
	}
	return classifyRedisError(err)
}

// classifyRedisError tells what Redis answered from no answer at all.
func classifyRedisError(err error) error {
	if err == nil {
		return nil
	}
	var known Unavailable
	if errors.As(err, &known) {
		return known
	}
	if errors.Is(err, ErrNotConfigured) {
		return ErrNotConfigured
	}
	if errors.Is(err, ErrUnavailable) {
		return ErrUnavailable
	}
	upper := strings.ToUpper(err.Error())
	switch {
	case strings.Contains(upper, "NOAUTH") || strings.Contains(upper, "WRONGPASS"):
		return ErrAuthFailed
	case strings.Contains(upper, "NOPERM"):
		return ErrPermissionDenied
	case strings.HasPrefix(upper, "LOADING"):
		return ErrStarting
	case strings.HasPrefix(upper, "MISCONF"):
		return ErrCannotSave
	case strings.HasPrefix(upper, "BUSY "):
		return ErrBusy
	default:
		return ErrUnavailable
	}
}

func metricsFromInfo(info string) (Metrics, error) {
	fields := parseInfo(info)
	version := fields["redis_version"]
	if version == "" {
		return Metrics{}, ErrUnavailable
	}
	uptime, err := parseRequiredInt(fields, "uptime_in_seconds")
	if err != nil {
		return Metrics{}, err
	}
	clients, err := parseRequiredInt(fields, "connected_clients")
	if err != nil {
		return Metrics{}, err
	}
	used, err := parseRequiredInt(fields, "used_memory")
	if err != nil {
		return Metrics{}, err
	}
	maxMemory, err := parseRequiredInt(fields, "maxmemory")
	if err != nil {
		return Metrics{}, err
	}
	ops, err := parseRequiredInt(fields, "instantaneous_ops_per_sec")
	if err != nil {
		return Metrics{}, err
	}
	return Metrics{
		Version:          version,
		UptimeSeconds:    uptime,
		ConnectedClients: clients,
		UsedMemoryBytes:  used,
		MaxMemoryBytes:   maxMemory,
		MaxMemoryPolicy:  fields["maxmemory_policy"],
		CannotSave:       fields["rdb_last_bgsave_status"] == "err" || fields["aof_last_write_status"] == "err",
		OpsPerSec:        ops,
	}, nil
}

func parseInfo(info string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		out[k] = strings.TrimSpace(v)
	}
	return out
}

func parseRequiredInt(fields map[string]string, key string) (int64, error) {
	raw, ok := fields[key]
	if !ok || raw == "" {
		return 0, ErrUnavailable
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, ErrUnavailable
	}
	return n, nil
}
