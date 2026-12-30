package accessjob

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	blockBegin = "# BEGIN redgres-access: written by Redgres, do not change"
	blockEnd   = "# END redgres-access"
	blockHost  = "# host "

	letIn = "scram-sha-256"
)

// Databases that hold no project. Nobody opens them from another computer.
var ownDatabases = []string{"postgres", "template1", "database_console_vault"}

// Names that lead to one of them only in PgBouncer: its console, and where it asks for the
// passwords of its clients (deploy/lib/limits.sh).
var bouncerDatabases = []string{"pgbouncer", "redgres-lookup"}

// Roles that are refused even when the cluster does not list them.
var ownRoles = []string{"postgres", "redgres_admin"}

// postgresBlock is what pg_hba.conf gets while the server is open. The first
// line that fits decides, so those that refuse come first. "all" does not mean
// replication, so no line lets that in.
func postgresBlock(host string, sources, roles []string) string {
	var b strings.Builder
	b.WriteString(blockBegin + "\n" + blockHost + host + "\n")
	refuse(&b, roles, ownDatabases, postgresName)
	for _, source := range append(slices.Clone(sources), "samehost") {
		fmt.Fprintf(&b, "hostssl all all %s %s\n", source, letIn)
	}
	b.WriteString(blockEnd + "\n")
	return b.String()
}

// bouncerRules is the HBA file of PgBouncer while the server is open. PgBouncer
// does not know "samehost", so the addresses of the server are written out.
func bouncerRules(sources, roles, others []string, own []netip.Addr) string {
	var b strings.Builder
	b.WriteString("# Written by Redgres while other computers may connect, do not change.\n")
	for _, from := range []string{"local all,replication all", "host all,replication all 127.0.0.0/8", "host all,replication all ::1/128"} {
		b.WriteString(from + " " + letIn + "\n")
	}
	// PgBouncer skips a line that it does not understand, which would let the role in.
	// So when a name cannot stand in the file, only the others are let in, by name.
	// Those made after this wait for the next run.
	named := slices.DeleteFunc(slices.Clone(roles), oddName)
	users := []string{"all"}
	if len(named) < len(roles) {
		users = nil
		for _, name := range slices.DeleteFunc(slices.Clone(others), oddName) {
			users = append(users, quoted(name))
		}
	}
	refuse(&b, named, slices.Concat(ownDatabases, bouncerDatabases), quoted)
	if users == nil {
		return b.String()
	}
	sources = slices.Clone(sources)
	for _, addr := range own {
		sources = append(sources, netip.PrefixFrom(addr, addr.BitLen()).String())
	}
	list := strings.Join(users, ",")
	for _, source := range sources {
		if b.Len() > maxConfigBytes {
			break // write refuses it
		}
		fmt.Fprintf(&b, "hostssl all %s %s %s\n", list, source, letIn)
	}
	return b.String()
}

func refuse(b *strings.Builder, roles, databases []string, written func(role string) string) {
	for _, role := range roles {
		if b.Len() > maxConfigBytes {
			return // write refuses it
		}
		fmt.Fprintf(b, "host all %s all reject\n", written(role))
	}
	for _, database := range databases {
		fmt.Fprintf(b, "host %s all all reject\n", quoted(database))
	}
}

// quoted takes the special meaning from names such as all or +admins.
func quoted(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// oddName finds what an HBA file cannot hold, such as a line break, or the record of
// a change, which is JSON.
func oddName(name string) bool {
	return strings.ContainsFunc(name, unicode.IsControl) || !utf8.ValidString(name)
}

// postgresName is quoted, or a pattern that fits this one name. PostgreSQL takes a
// name that starts with a slash as a pattern, also in quotes. It compares byte by
// byte, because it does not know the encoding before it knows the database.
func postgresName(role string) string {
	if !strings.HasPrefix(role, "/") && !oddName(role) {
		return quoted(role)
	}
	var b strings.Builder
	for _, c := range []byte(role) {
		if c == '_' || '0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\u%04x`, c)
		}
	}
	return "/^" + b.String() + "$"
}

// cutBlock splits pg_hba.conf around the block of Redgres. Without a block all
// of the file is before it.
func cutBlock(text string) (before, block, after string, err error) {
	begin, end := lineIndex(text, blockBegin), lineIndex(text, blockEnd)
	switch {
	case begin < 0 && end < 0:
		return text, "", "", nil
	case begin < 0 || end < begin:
		return "", "", "", errors.New("the marks around the lines of Redgres in pg_hba.conf are damaged")
	}
	end += len(blockEnd)
	if end < len(text) {
		end++
	}
	before, block, after = text[:begin], text[begin:end], text[end:]
	if lineIndex(after, blockBegin) >= 0 || lineIndex(after, blockEnd) >= 0 || strings.Count(block, blockBegin) != 1 {
		return "", "", "", errors.New("pg_hba.conf has the lines of Redgres twice")
	}
	return before, block, after, nil
}

// setBlock puts the block where it was, or at the end. Every other line stays.
func setBlock(text, block string) (string, error) {
	before, old, after, err := cutBlock(text)
	if err != nil {
		return "", err
	}
	if old == "" && block != "" && before != "" && !strings.HasSuffix(before, "\n") {
		before += "\n"
	}
	return before + block + after, nil
}

// lineIndex finds a line that says exactly this.
func lineIndex(text, line string) int {
	at := 0
	for rest := range strings.Lines(text) {
		if strings.TrimSuffix(rest, "\n") == line {
			return at
		}
		at += len(rest)
	}
	return -1
}

// readBlock returns what the block was written for.
func readBlock(block string) (host string, sources []string) {
	for line := range strings.Lines(block) {
		line = strings.TrimSuffix(line, "\n")
		if name, ok := strings.CutPrefix(line, blockHost); ok {
			host = name
		}
		source, ok := strings.CutPrefix(line, "hostssl all all ")
		if source, ok2 := strings.CutSuffix(source, " "+letIn); ok && ok2 && source != "samehost" {
			sources = append(sources, source)
		}
	}
	host, err1 := pgaccess.NormalizeHost(host)
	sources, err2 := pgaccess.NormalizeSources(sources)
	if err1 != nil || err2 != nil {
		return "", nil
	}
	return host, sources
}

const (
	listenClosed = "listen_addresses = '127.0.0.1'\n"
	listenOpen   = "listen_addresses = '*'\n"
)

// bouncerLines are the lines of pgbouncer.ini that open and close it: where it
// listens, and by which rules it lets in. Without rules they are the ones that the
// installer writes.
func bouncerLines(open, rules bool) []string {
	lines := []string{"listen_addr = 127.0.0.1", "auth_type = scram-sha-256"}
	if open {
		lines[0] = "listen_addr = *"
	}
	if rules {
		lines = append(lines[:1], "auth_type = hba", "auth_hba_file = "+bouncerHBA)
	}
	return lines
}

// bouncerOpen reads pgbouncer.ini. An error says that somebody else set who may
// connect.
func bouncerOpen(ini string) (bool, error) {
	var found []string
	for line := range strings.Lines(ini) {
		line = strings.TrimSpace(line)
		key, _, _ := strings.Cut(line, "=")
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "listen_addr", "auth_type", "auth_hba_file":
			found = append(found, line)
		}
		if strings.HasPrefix(line, "%include") {
			return false, errors.New("pgbouncer.ini includes another file")
		}
	}
	switch {
	case slices.Equal(found, bouncerLines(true, true)):
		return true, nil
	// With rules it was closing and did not restart.
	case slices.Equal(found, bouncerLines(false, false)), slices.Equal(found, bouncerLines(false, true)):
		return false, nil
	}
	return false, errors.New("listen_addr, auth_type or auth_hba_file in pgbouncer.ini is not what Redgres wrote")
}

// setBouncer changes only the lines of bouncerLines, in the file as it is now:
// the paths of the certificate in it change over time. Without rules it changes
// where PgBouncer listens and nothing else.
func setBouncer(ini string, open, rules bool) string {
	lines := bouncerLines(open, open)
	var b strings.Builder
	for line := range strings.Lines(ini) {
		key, _, _ := strings.Cut(line, "=")
		switch key = strings.TrimSpace(key); {
		case key == "listen_addr":
			line = lines[0] + "\n"
		case key == "auth_type" && rules:
			line = strings.Join(lines[1:], "\n") + "\n"
		case key == "auth_hba_file" && rules:
			continue
		}
		b.WriteString(line)
	}
	return b.String()
}
