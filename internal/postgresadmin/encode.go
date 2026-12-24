package postgresadmin

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
)

// encodeCell turns PostgreSQL's own text of a value into a JSON value. The text
// is what makes a cell safe to send back: whatever is not a plain JSON number,
// boolean or RFC 3339 time stays as PostgreSQL wrote it.
func encodeCell(kind uint32, text string) any {
	switch kind {
	case pgtype.BoolOID:
		return text == "true"
	case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID:
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return encodeInteger(n)
		}
	case pgtype.Float4OID, pgtype.Float8OID:
		switch text {
		case "NaN", "Infinity", "-Infinity", "-0":
			return text // no JSON number, or one a browser turns into 0
		}
		return json.Number(text)
	case pgtype.ByteaOID:
		return `\x` + text
	case pgtype.TimestampOID:
		return isoTimestamp(text, "")
	case pgtype.TimestamptzOID:
		return isoTimestamp(text, "Z")
	}
	return text
}

var plainTimestamp = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(\.\d+)?$`)

// isoTimestamp writes ordinary timestamps in the RFC 3339 shape. PostgreSQL's
// text of a time zone value was taken in UTC and carries no offset, so one is
// added. Infinity, years before Christ and years after 9999 have no such shape.
func isoTimestamp(text, zone string) string {
	if plainTimestamp.MatchString(text) {
		return strings.Replace(text, " ", "T", 1) + zone
	}
	if zone == "" || !strings.Contains(text, ":") {
		return text
	}
	if day, ok := strings.CutSuffix(text, " BC"); ok {
		return day + "+00 BC"
	}
	return text + "+00"
}

// maxSafeInteger is the largest integer a JavaScript number holds exactly.
const maxSafeInteger = 1<<53 - 1

// encodeInteger returns a string outside the JavaScript safe range, because a
// browser would silently round the number and later address another row.
func encodeInteger(v int64) any {
	if v > maxSafeInteger || v < -maxSafeInteger {
		return strconv.FormatInt(v, 10)
	}
	return v
}

// cutCharacters returns at most limit characters and whether text had more.
func cutCharacters(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	count := 0
	for i := range text {
		if count == limit {
			return text[:i], true
		}
		count++
	}
	return text, false
}

// cutBytes returns at most limit bytes and never half a character.
func cutBytes(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}
