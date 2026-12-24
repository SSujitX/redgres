package accessjob

import (
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/pgaccess"
)

func TestQuotedNames(t *testing.T) {
	for name, want := range map[string]string{
		"all":     `"all"`,
		"+admins": `"+admins"`,
		`a "b" #`: `"a ""b"" #"`,
	} {
		if got := quoted(name); got != want {
			t.Errorf("%q became %s", name, got)
		}
	}
}

func TestBlockStaysBetweenTheLinesOfTheOwner(t *testing.T) {
	const above, below = "host all all 127.0.0.1/32 scram-sha-256\n", "host app app 10.0.0.5/32 scram-sha-256\n"
	first := postgresBlock("db.example.com", []string{"10.0.0.0/8"}, []string{"postgres"})
	second := postgresBlock("db.example.com", []string{"192.0.2.0/24"}, []string{"postgres"})
	text, err := setBlock(above, first)
	if err != nil || text != above+first {
		t.Fatalf("got %q, %v", text, err)
	}
	text, err = setBlock(text+below, second)
	if err != nil || text != above+second+below {
		t.Fatalf("got %q, %v", text, err)
	}
	if host, sources := readBlock(second); host != "db.example.com" || strings.Join(sources, " ") != "192.0.2.0/24" {
		t.Errorf("read %q, %q", host, sources)
	}
	text, err = setBlock(text, "")
	if err != nil || text != above+below {
		t.Fatalf("got %q, %v", text, err)
	}
	// A last line without its end must not swallow the block.
	if text, err = setBlock("local all all peer", first); err != nil || text != "local all all peer\n"+first {
		t.Errorf("got %q, %v", text, err)
	}
}

func TestDamagedMarks(t *testing.T) {
	block := postgresBlock("db.example.com", []string{"10.0.0.0/8"}, nil)
	for _, text := range []string{
		blockBegin + "\n",
		blockEnd + "\n",
		blockEnd + "\n" + blockBegin + "\n",
		block + block,
		block + blockEnd + "\n",
		blockBegin + "\n" + block,
	} {
		if _, err := setBlock(text, ""); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

func TestPgBouncerSettings(t *testing.T) {
	open := setBouncer(freshINI, true, true)
	if is, err := bouncerOpen(open); err != nil || !is {
		t.Errorf("open: %v, %v", is, err)
	}
	if !strings.Contains(open, "listen_addr = *\nlisten_port = 6432\nauth_type = hba\nauth_hba_file = "+bouncerHBA+"\nauth_file") {
		t.Errorf("got %s", open)
	}
	if again := setBouncer(open, true, true); again != open {
		t.Error("opening twice changes the file")
	}
	closing := setBouncer(open, false, false)
	if is, err := bouncerOpen(closing); err != nil || is || strings.Count(closing, bouncerHBA) != 1 {
		t.Errorf("closing: %v, %v, %s", is, err, closing)
	}
	for _, from := range []string{open, closing} {
		if closed := setBouncer(from, false, true); closed != freshINI {
			t.Errorf("closed: %s", closed)
		}
	}
	if same := setBouncer(freshINI, false, false); same != freshINI {
		t.Errorf("closed already: %s", same)
	}
	for _, line := range []string{"listen_addr = 10.0.0.5", "LISTEN_ADDR=*", "auth_hba_file = /tmp/x", "%include /tmp/x"} {
		if _, err := bouncerOpen(freshINI + line + "\n"); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
}

// Whoever may create roles must not end the job by taking all the memory it may use.
func TestRulesStayBounded(t *testing.T) {
	roles := manyRoles()
	for name, rules := range map[string]string{
		"PostgreSQL":        postgresBlock("db.example.com", []string{home}, append(roles, roles...)),
		"PgBouncer":         bouncerRules([]string{home}, append(roles, roles...), nil, nil),
		"PgBouncer by name": bouncerRules(slices.Repeat([]string{home}, pgaccess.MaxSources), []string{"odd\nname"}, roles, nil),
	} {
		if len(rules) <= maxConfigBytes || len(rules) > 3*maxConfigBytes {
			t.Errorf("%s: %d bytes", name, len(rules))
		}
	}
}
