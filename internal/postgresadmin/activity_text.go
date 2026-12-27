package postgresadmin

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// queryBytes is how much of the text of a query leaves PostgreSQL. By itself it
	// keeps 1024 bytes of a running one, but an administrator can set up to 1 MB, and
	// pg_stat_statements keeps them whole.
	queryBytes = 4096
	// queryRunes is how much of it the console answers.
	queryRunes = 600
	// blanked stands where a text in quotes stood.
	blanked = "'…'"
)

// startOfQuery is what the console shows of a query (ADR-035): one line, without
// comments and without any text in quotes. Such a text is a value of the website, and it
// can be a password, a token or a name. What the query does can be seen without it.
//
// It reads what may be cut off anywhere and comes from strangers, so every doubt blanks
// more and not less. raw does not have to be valid UTF-8: a database can have another
// encoding.
func startOfQuery(raw []byte) (text string, cut bool) {
	in := strings.ToValidUTF8(string(raw), "\uFFFD")
	cut = len(raw) >= queryBytes
	var out strings.Builder
	runes := 0
	space := false
	put := func(part string) bool {
		if space && out.Len() > 0 {
			part = " " + part
		}
		space = false
		if runes += utf8.RuneCountInString(part); runes > queryRunes {
			cut = true
			return false
		}
		out.WriteString(part)
		return true
	}
	for i := 0; i < len(in); {
		r, size := utf8.DecodeRuneInString(in[i:])
		rest := in[i:]
		switch {
		case unicode.IsSpace(r) || unicode.IsControl(r):
			space = true
			i += size
		case strings.HasPrefix(rest, "--"):
			end := strings.IndexAny(rest, "\r\n")
			if end < 0 {
				end = len(rest)
			}
			space = true
			i += end
		case strings.HasPrefix(rest, "/*"):
			space = true
			i += commentLength(rest)
		case r == '\'':
			length, sure := literalLength(rest, escapes(in[:i]))
			if !put(blanked) {
				return out.String(), true
			}
			if !sure {
				return out.String(), true
			}
			i += length
		case r == '$' && dollarTag(rest) != "" && !identifierEnds(in[:i]):
			tag := dollarTag(rest)
			if !put(blanked) {
				return out.String(), true
			}
			end := strings.Index(rest[len(tag):], tag)
			if end < 0 {
				return out.String(), true
			}
			i += 2*len(tag) + end
		case r == '"':
			// The name of a table or a column. A quote sign inside begins no text.
			length := quotedNameLength(rest)
			if !put(rest[:length]) {
				return out.String(), true
			}
			i += length
		default:
			if !put(string(r)) {
				return out.String(), true
			}
			i += size
		}
	}
	return out.String(), cut
}

// commentLength counts the comments inside a comment, as PostgreSQL does. One that is
// cut off goes to the end.
func commentLength(text string) int {
	depth := 0
	for i := 0; i < len(text)-1; {
		switch text[i : i+2] {
		case "/*":
			depth++
			i += 2
		case "*/":
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return len(text)
}

// literalLength is the length of the text in quotes that text begins with. It is not
// sure when the end is missing, or when a backslash stands before the quote that would
// end it: whether that one counts depends on a setting of the website, and a wrong guess
// would take the inside for the outside.
func literalLength(text string, escaped bool) (length int, sure bool) {
	for i := 1; i < len(text); i++ {
		switch text[i] {
		case '\\':
			if escaped {
				i++
			} else if i+1 < len(text) && text[i+1] == '\'' {
				return 0, false
			}
		case '\'':
			if i+1 < len(text) && text[i+1] == '\'' {
				i++
				continue
			}
			return i + 1, true
		}
	}
	return 0, false
}

func quotedNameLength(text string) int {
	for i := 1; i < len(text); i++ {
		if text[i] != '"' {
			continue
		}
		if i+1 < len(text) && text[i+1] == '"' {
			i++
			continue
		}
		return i + 1
	}
	return len(text)
}

// escapes says that the quote after before begins a text of the form E'...', in which a
// backslash always counts.
func escapes(before string) bool {
	if !strings.HasSuffix(before, "e") && !strings.HasSuffix(before, "E") {
		return false
	}
	return !identifierEnds(before[:len(before)-1])
}

// identifierEnds says that a name or a number ends here, so that what follows belongs to
// it: in a$b$c the dollar signs begin nothing.
func identifierEnds(before string) bool {
	r, _ := utf8.DecodeLastRuneInString(before)
	return before != "" && (r == '_' || r == '$' || r >= utf8.RuneSelf || unicode.IsLetter(r) || unicode.IsDigit(r))
}

// dollarTag is the sign $$ or $name$ that text begins with, or nothing. $1 is a value
// that stands elsewhere.
func dollarTag(text string) string {
	for i, r := range text[1:] {
		switch {
		case r == '$':
			return text[:i+2]
		case r == '_' || r >= utf8.RuneSelf || unicode.IsLetter(r):
		case unicode.IsDigit(r) && i > 0:
		default:
			return ""
		}
	}
	return ""
}
