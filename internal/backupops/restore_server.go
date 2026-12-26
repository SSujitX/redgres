package backupops

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// adminRole is the role of the console. A database is a project when this role
	// belongs to its owner. The name is not taken from the settings, which the
	// account of the console can change.
	adminRole = "redgres_admin"

	// loopback is where PostgreSQL asks everybody for a password.
	loopback = "127.0.0.1"
	pgBounce = "6432"

	sessionName   = "redgres-restore"
	statementTime = 10 * time.Second // how long a statement waits for a lock
)

// server is the PostgreSQL cluster of this install. The job signs in as its superuser
// over the socket, and only where no code of a project can run: a dump is restored by
// a login without rights, and the vault is written as the role of the console.
type server struct {
	source *postgresSource // the port, the programs and their environment
	admin  *pgx.Conn       // in the database postgres
	major  int

	adminPassword string // the file with the password of adminRole
}

// openServer finds the cluster of this install and refuses one whose programs are too
// old to be given a dump.
func openServer(ctx context.Context, source *postgresSource, adminPassword string) (*server, error) {
	if err := source.checkPort(ctx); err != nil {
		return nil, failed(backupwork.FailedPostgres, err)
	}
	s := &server{source: source, adminPassword: adminPassword}
	var err error
	if s.admin, err = s.connect(ctx, source.adminDB); err != nil {
		return nil, failed(backupwork.FailedPostgres, err)
	}
	var version int
	if err := s.admin.QueryRow(ctx, `SELECT current_setting('server_version_num')::int`).Scan(&version); err != nil {
		s.close()
		return nil, failed(backupwork.FailedPostgres, err)
	}
	s.major = version / 10000
	source.bin = source.family.PostgresBin(strconv.Itoa(s.major))
	return s, nil
}

func (s *server) close() { _ = s.admin.Close(context.Background()) }

// lost reports whether PostgreSQL went away before an error came. It ends all of its
// sessions then, and that of the job stays closed also when PostgreSQL is back at once.
func (s *server) lost(ctx context.Context, why error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if gone(why) {
		return why
	}
	if err := s.admin.Ping(ctx); err != nil {
		return failedf(backupwork.FailedPostgres, "PostgreSQL went away: %w", withoutText(err))
	}
	return nil
}

var programVersion = regexp.MustCompile(`^pg_restore \(PostgreSQL\) (\d+)\.(\d+)`)

// safeEnough checks the server and the program that will read the dump. They come from
// two packages.
func (s *server) safeEnough(ctx context.Context) error {
	var version int
	if err := s.admin.QueryRow(ctx, `SELECT current_setting('server_version_num')::int`).Scan(&version); err != nil {
		return failed(backupwork.FailedPostgres, err)
	}
	var said bytes.Buffer
	if err := s.source.tool("pg_restore", nil, &said, "--version").run(ctx); err != nil {
		return failed(backupwork.FailedUnsupported, err)
	}
	least := backupwork.SafePostgres[s.major]
	program := 0
	if m := programVersion.FindStringSubmatch(said.String()); m != nil {
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		program = major*10000 + minor
	}
	if least == 0 || version < least || program < least {
		return failedf(backupwork.FailedOldServer, "PostgreSQL %d with pg_restore %d is older than %d", version, program, least)
	}
	return nil
}

// reads refuses what comes from a newer PostgreSQL. A view or a function in it can be
// written in a way that this one does not know, and would be missing or stop the restore.
func (s *server) reads(from string) error {
	major, _ := strconv.Atoi(leadingDigits.FindString(from))
	if major <= s.major {
		return nil
	}
	return &restoreError{code: backupwork.FailedMajor, detail: plain(from), err: fmt.Errorf("the backup is from PostgreSQL %q, and this one is %d", from, s.major)}
}

var leadingDigits = regexp.MustCompile(`^\d+`)

// sessionDefaults win over what the owner of a database set for it. The verifier of a
// password must not get into the log of PostgreSQL.
func sessionDefaults() map[string]string {
	params := map[string]string{
		"application_name": sessionName, "search_path": "pg_catalog", "client_encoding": "UTF8",
		"standard_conforming_strings": "on", "datestyle": "ISO", "client_min_messages": "error",
		"log_statement": "none", "log_min_error_statement": "panic", "log_min_duration_statement": "-1", "log_min_duration_sample": "-1",
	}
	for _, option := range strings.Split(sessionOptions, "-c ") {
		if name, value, ok := strings.Cut(strings.TrimSpace(option), "="); ok {
			params[name] = value
		}
	}
	params["lock_timeout"] = strconv.FormatInt(statementTime.Milliseconds(), 10)
	return params
}

// connect opens a session of the superuser in a database.
func (s *server) connect(ctx context.Context, database string) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig("host=" + postgresSocketDir + " port=" + s.source.port + " user=" + postgresOSUser + " sslmode=disable connect_timeout=10")
	if err != nil {
		return nil, err
	}
	config.Database = database
	config.RuntimeParams = sessionDefaults()
	config.DialFunc = func(ctx context.Context, _, path string) (net.Conn, error) { return dialAs(ctx, s.source.as, path) }
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("sign in to PostgreSQL over its socket: %w", withoutText(err))
	}
	return conn, nil
}

// in runs do in a session of the superuser in another database.
func (s *server) in(ctx context.Context, database string, do func(*pgx.Conn) error) error {
	conn, err := s.connect(ctx, database)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	return do(conn)
}

// asAdminRole signs in as the role of the console. That role owns the vault and can put
// a trigger on its tables, which a statement of the superuser would run.
func (s *server) asAdminRole(ctx context.Context, database string, do func(*pgx.Conn) error) error {
	password, err := readOwn(s.adminPassword)
	if err != nil {
		return fmt.Errorf("password of %s: %w", adminRole, err)
	}
	conn, err := s.overNetwork(ctx, "prefer", adminRole, strings.TrimRight(string(password), "\r\n"), database)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	return do(conn)
}

func (s *server) overNetwork(ctx context.Context, tls, user, password, database string) (*pgx.Conn, error) {
	config, err := pgx.ParseConfig("host=" + loopback + " port=" + s.source.port + " sslmode=" + tls + " connect_timeout=10")
	if err != nil {
		return nil, err
	}
	config.User, config.Password, config.Database = user, password, database
	// The attempt without TLS that follows one with it has a copy of its own.
	for _, other := range config.Fallbacks {
		if other.TLSConfig != nil {
			other.TLSConfig.ServerName = loopback
		}
	}
	config.RuntimeParams = map[string]string{"application_name": sessionName, "search_path": "pg_catalog"}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("sign in to PostgreSQL as %s: %w", user, withoutText(err))
	}
	return conn, nil
}

// asksForPassword makes sure that a sign-in with a wrong password is refused where the
// sandbox gets out. A cluster that was set up by hand may trust everybody there, and
// then the login of a restore could become the superuser.
func (s *server) asksForPassword(ctx context.Context, user, database string) error {
	conn, err := s.overNetwork(ctx, "disable", user, rand.Text(), database) // as pg_restore does it
	if err == nil {
		_ = conn.Close(ctx)
	}
	switch {
	case hasCode(err, "28P01"):
		return nil
	case err == nil, errors.As(err, new(*sqlError)) && !gone(err):
		return failedf(backupwork.FailedUnsupported, "PostgreSQL does not ask for a password on %s as Redgres sets it up (pg_hba.conf): %v", loopback, err)
	}
	return failed(backupwork.FailedPostgres, err)
}

// do runs statements one after the other, each on its own.
func do(ctx context.Context, conn *pgx.Conn, statements ...string) error {
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return withoutText(err)
		}
		done()
	}
	return nil
}

// together runs statements in one transaction, as the role as when that is set. A role
// that is set this way has only its own rights. PostgreSQL runs no code of a project
// for the statements that are used with it, so nothing can take the role back.
func together(ctx context.Context, conn *pgx.Conn, as string, statements ...string) error {
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if as != "" {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+ident(as)); err != nil {
				return err
			}
		}
		for _, statement := range statements {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return withoutText(err)
	}
	done()
	return nil
}

// done is called after each change that the job makes. Tests end the process there.
var done = func() {}

// withoutText keeps the number of an error of PostgreSQL. Its text can quote rows.
func withoutText(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return &sqlError{code: pg.Code}
	}
	return err
}

type sqlError struct{ code string }

func (e *sqlError) Error() string { return "PostgreSQL refused it (SQLSTATE " + e.code + ")" }

func hasCode(err error, codes ...string) bool {
	found := ""
	var own *sqlError
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &own):
		found = own.code
	case errors.As(err, &pg):
		found = pg.Code
	}
	for _, code := range codes {
		if found == code {
			return true
		}
	}
	return false
}

func ident(name string) string { return pgx.Identifier{name}.Sanitize() }

// literal needs standard_conforming_strings, which every session of the job sets.
func literal(text string) string { return "'" + strings.ReplaceAll(text, "'", "''") + "'" }

// verifierOf is what PostgreSQL keeps of a password, so that the password itself is
// never sent.
func verifierOf(password string) (string, error) {
	const rounds = 4096
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // never fails
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	sign := func(key []byte, text string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(text))
		return mac.Sum(nil)
	}
	stored := sha256.Sum256(sign(salted, "Client Key"))
	encode := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, encode(salt), encode(stored[:]), encode(sign(salted, "Server Key"))), nil
}

// newNumber is an OID for a database that the job makes. PostgreSQL would choose one
// itself, but then a power cut could come before the job knows it, and it drops
// nothing whose number it did not write down.
func newNumber() uint32 {
	raw := make([]byte, 4)
	_, _ = rand.Read(raw) // never fails
	return 1<<30 | binary.BigEndian.Uint32(raw)>>2
}

// readOwn reads a small file of root.
func readOwn(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRequest {
		return nil, fmt.Errorf("%s is not a small regular file", filepath.Base(path))
	}
	raw := make([]byte, info.Size())
	n, err := file.ReadAt(raw, 0)
	if n < len(raw) {
		return nil, err
	}
	return raw, nil
}

// bouncer is the PgBouncer of this install.
type bouncer struct {
	as     *account
	socket string
}

// findBouncer reads what the installer recorded. It is nil when there is none.
func findBouncer(record string, family hostsystem.Family) (*bouncer, error) {
	raw, err := readOwn(record)
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for line := range strings.Lines(string(raw)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		found[key] = value
	}
	if found["pgbouncer"] != "1" {
		return nil, nil
	}
	name := found["pgbouncer_user"]
	if name != postgresOSUser && name != "pgbouncer" {
		return nil, errors.New("the installer recorded no account for PgBouncer")
	}
	as, err := lookupAccount(name)
	if err != nil {
		return nil, err
	}
	dir := postgresSocketDir
	if family == hostsystem.RHEL {
		dir = "/run/pgbouncer" // where its package lets it write
	}
	return &bouncer{as: as, socket: dir}, nil
}

// console sends commands to the console of PgBouncer, which lets in the account that it
// runs as over its socket. The answer is the rows of the last one.
func (b *bouncer) console(ctx context.Context, commands ...string) (rows []map[string]string, err error) {
	config, err := pgconn.ParseConfig("host=" + b.socket + " port=" + pgBounce + " user=pgbouncer dbname=pgbouncer sslmode=disable connect_timeout=5")
	if err != nil {
		return nil, err
	}
	config.RuntimeParams = map[string]string{"application_name": sessionName}
	config.DialFunc = func(ctx context.Context, _, path string) (net.Conn, error) { return dialAs(ctx, b.as, path) }
	conn, err := pgconn.ConnectConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	for _, command := range commands {
		results, err := conn.Exec(ctx, command).ReadAll()
		if err != nil {
			return nil, err
		}
		done()
		rows = nil
		for _, result := range results {
			for _, values := range result.Rows {
				row := map[string]string{}
				for i, field := range result.FieldDescriptions {
					row[field.Name] = string(values[i])
				}
				rows = append(rows, row)
			}
		}
	}
	return rows, nil
}

var plainName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// poolName is how a command of PgBouncer has to name a database. It takes 63 bytes for
// it, quotes included, so a longer name that needs quotes cannot be paused.
func poolName(database string) string {
	if quoted := ident(database); len(quoted) <= backupwork.MaxName || !plainName.MatchString(database) {
		return quoted
	}
	return database
}

const pauseTime = 5 * time.Second

// pause lets transactions end and holds back what comes after them. When a long one is
// still open after some seconds, the pause stays in force all the same.
//
// Without the first command PgBouncer counts connections that were just being opened as
// failed sign-ins, and lets everybody wait for 15 seconds after the pause.
func (b *bouncer) pause(ctx context.Context, database string) error {
	if _, err := b.console(ctx, "SET server_login_retry = 0"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, pauseTime)
	defer cancel()
	_, err := b.console(ctx, "PAUSE "+poolName(database))
	if err != nil && ctx.Err() != nil {
		return nil
	}
	return err
}

// dropClients ends the connections of the applications to PgBouncer. A driver that
// remembers the numbers of types would otherwise use those of the other database, and
// fail until it is started again.
func (b *bouncer) dropClients(ctx context.Context, database string) error {
	clients, err := b.console(ctx, "SHOW CLIENTS")
	if err != nil {
		return err
	}
	for _, client := range clients {
		if client["database"] == database {
			// It may have left by itself.
			_, _ = b.console(ctx, "KILL_CLIENT "+client["id"])
		}
	}
	return nil
}

// resume opens the pool. PgBouncer complains about a database that is not paused, or
// that it never heard of, and one that does not run holds nobody back.
func (b *bouncer) resume(ctx context.Context, database string) error {
	_, err := b.console(ctx, "RESUME "+poolName(database))
	var away *pgconn.ConnectError
	if errors.As(err, &away) {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return nil
		}
		return err
	}
	if errors.As(err, new(*pgconn.PgError)) {
		return nil
	}
	return err
}

// settle puts the settings of the file back.
func (b *bouncer) settle(ctx context.Context) error {
	_, err := b.console(ctx, "RELOAD")
	return err
}
