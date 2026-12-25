package backupwork

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	dumpFile  = regexp.MustCompile(`^postgres-[0-9]{4}\.dump$`)
	otherFile = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9.-]{0,63}$`)
	verifier  = regexp.MustCompile(`^SCRAM-SHA-256\$[0-9]{1,10}:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$`)

	databaseRights = []string{"CREATE", "CONNECT", "TEMPORARY"}
	defaultRights  = map[string][]string{
		"TABLES":        {"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER", "MAINTAIN"},
		"SEQUENCES":     {"USAGE", "SELECT", "UPDATE"},
		"FUNCTIONS":     {"EXECUTE"},
		"TYPES":         {"USAGE"},
		"SCHEMAS":       {"USAGE", "CREATE"},
		"LARGE OBJECTS": {"SELECT", "UPDATE"},
	}
)

// validFile accepts a plain name, never a path.
func validFile(name string) bool { return otherFile.MatchString(name) && !strings.Contains(name, "..") }

// FreeName makes the name for a copy ("from") or for the database from before
// ("before") of base: base_from_20261225, and _2, _3 while taken says so. It fits
// into what PostgreSQL keeps of a name.
func FreeName(base string, state State, day time.Time, taken func(string) bool) string {
	word := "before"
	if state == Copy {
		word = "from"
	}
	end := "_" + word + "_" + day.UTC().Format("20060102")
	for n := 1; ; n++ {
		tail := end
		if n > 1 {
			tail = fmt.Sprintf("%s_%d", end, n)
		}
		head := base
		for len(head)+len(tail) > MaxName {
			_, size := utf8.DecodeLastRuneInString(head)
			head = head[:len(head)-size]
		}
		if name := head + tail; !taken(name) {
			return name
		}
	}
}
