package postgresadmin

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStartOfQueryKeepsWhatItDoesAndNoText(t *testing.T) {
	for name, test := range map[string]struct {
		in, want string
		cut      bool
	}{
		"nothing":                 {"", "", false},
		"one line":                {"SELECT  *\n\tFROM orders\r\nWHERE id = 7 ", "SELECT * FROM orders WHERE id = 7", false},
		"a text":                  {"SELECT * FROM users WHERE mail = 'a@b.example' AND id = $1", "SELECT * FROM users WHERE mail = '…' AND id = $1", false},
		"a quote inside":          {"SELECT 'it''s geheim', 2", "SELECT '…', 2", false},
		"an empty text":           {"SELECT '', 'geheim'", "SELECT '…', '…'", false},
		"cut inside a text":       {"UPDATE t SET token = 'geheim", "UPDATE t SET token = '…'", true},
		"cut after a quote":       {"SELECT 'geheim''", "SELECT '…'", true},
		"escapes":                 {`SELECT E'it\'s geheim', 1`, "SELECT E'…', 1", false},
		"escapes in small":        {`SELECT e'\\', 'geheim'`, "SELECT e'…', '…'", false},
		"a name that ends with e": {`SELECT name'geheim' FROM t`, "SELECT name'…' FROM t", false},
		// With standard_conforming_strings off the first quote does not end the text.
		"a backslash at the end": {`SELECT 'geheim\' , 'geheim' FROM t`, "SELECT '…'", true},
		"other prefixes":         {"SELECT U&'geheim', B'01', X'AF', N'geheim'", "SELECT U&'…', B'…', X'…', N'…'", false},
		"dollars":                {"DO $$ BEGIN PERFORM 'geheim'; END $$ LANGUAGE plpgsql", "DO '…' LANGUAGE plpgsql", false},
		"dollars with a name":    {"SELECT $q$geheim $$ geheim$q$, 1", "SELECT '…', 1", false},
		"dollars without an end": {"SELECT $q$geheim", "SELECT '…'", true},
		"dollars in a name":      {"SELECT a$b$c, 'geheim', d$b$ FROM t", "SELECT a$b$c, '…', d$b$ FROM t", false},
		"places for values":      {"SELECT $1, $2, $13", "SELECT $1, $2, $13", false},
		"a number and a dollar":  {"SELECT 1 WHERE a = $1 AND b = 'geheim' AND c = $2", "SELECT 1 WHERE a = $1 AND b = '…' AND c = $2", false},
		"names in quotes":        {`SELECT "it's", "a""b'", 'geheim' FROM "Orders"`, `SELECT "it's", "a""b'", '…' FROM "Orders"`, false},
		"a name without an end":  {`SELECT 'geheim', "it's`, `SELECT '…', "it's`, false},
		"comments":               {"/* it's geheim /* inner */ geheim */ SELECT 1 -- it's geheim\n, 2", "SELECT 1 , 2", false},
		"a comment without end":  {"SELECT 1 /* geheim", "SELECT 1", false},
		"only a comment":         {"-- geheim", "", false},
		"a minus is no comment":  {"SELECT 3 - -1", "SELECT 3 - -1", false},
		"a division":             {"SELECT 4 / 2 * 3", "SELECT 4 / 2 * 3", false},
		"a password":             {"ALTER ROLE shop PASSWORD 'geheim' VALID UNTIL 'infinity'", "ALTER ROLE shop PASSWORD '…' VALID UNTIL '…'", false},
		"another encoding":       {"SELECT caf\xe9 FROM t WHERE a = '\xff'", "SELECT caf\uFFFD FROM t WHERE a = '…'", false},
		"control signs":          {"SELECT\x00\x1b[31m 1", "SELECT [31m 1", false},
	} {
		got, cut := startOfQuery([]byte(test.in))
		if got != test.want || cut != test.cut {
			t.Errorf("%s: got %q cut=%v, want %q cut=%v", name, got, cut, test.want, test.cut)
		}
		if strings.Contains(got, "geheim") {
			t.Errorf("%s: shows a text of the website: %q", name, got)
		}
	}
}

func TestStartOfQueryIsBounded(t *testing.T) {
	got, cut := startOfQuery([]byte("SELECT " + strings.Repeat("ä, ", 2000)))
	if !cut || utf8.RuneCountInString(got) > queryRunes || !strings.HasPrefix(got, "SELECT ä, ä,") {
		t.Errorf("cut=%v runes=%d", cut, utf8.RuneCountInString(got))
	}
	// What PostgreSQL was asked for is full, so there is more that nobody sees here.
	if _, cut := startOfQuery([]byte("SELECT 1 --" + strings.Repeat("x", queryBytes))); !cut {
		t.Error("a full answer is not marked as cut")
	}
}

// Every cut of every text: whatever PostgreSQL leaves of a query, no part of a value is
// shown.
func TestStartOfQueryAtEveryCut(t *testing.T) {
	for _, query := range []string{
		`SELECT "a'b", 'geheim', E'gehe\'im', $x$geheim$x$ /* ' */ FROM t WHERE a = 'geheim''geheim' -- '`,
		`INSERT INTO t VALUES (E'\\', 'geheim', $$geheim$$, U&'geheim', 'geheim\\', 'geheim')`,
	} {
		for end := range len(query) + 1 {
			if got, _ := startOfQuery([]byte(query[:end])); strings.Contains(got, "ehe") {
				t.Errorf("cut at %d: %q", end, got)
			}
		}
	}
}
