package hostlogs

import (
	"regexp"
	"slices"
	"strings"
)

const (
	// hidden stands where a secret was.
	hidden = "[hidden]"
	// maxDirectory is how far to look for the end of a directory name.
	maxDirectory = 5 << 10
)

// A rule hides one family of secrets. It runs only when the text, in lower case,
// holds one of its words: most lines of a log hold none, and then hiding costs
// little more than reading.
type rule struct {
	words []string
	hide  func(string) string
}

func replace(pattern, with string) func(string) string {
	re := regexp.MustCompile(pattern)
	return func(text string) string { return re.ReplaceAllString(text, with) }
}

const (
	// quoted literals run to the end of the text when they are not closed. A
	// backslash always escapes here: where it does not, too much is hidden.
	sqlLiteral = `(?:[EeNnBbXx]|[Uu]&)?'(?:[^'\\]|\\.|'')*(?:'|\\?\z)`
	anyLiteral = `(?:"(?:[^"\\]|\\.)*(?:"|\\?\z)|` + sqlLiteral + `)`
	// bare is a value without quotes. A quote inside it ends it only where a
	// surrounding string ends or the next name of a JSON object begins.
	bare = `(?:[^\s",]|,[^\s"]|"[^\s,;:)}\]"])+`
	// sqlSpace is what SQL allows between two words.
	sqlSpace = `(?:\s|/\*(?s:.*?)\*/|--[^\n]*\n)`

	headerNames = `(?:proxy-)?authorization|(?:set-)?cookies?|x-api-key|x-auth-[a-z-]+|x-csrf-token|cf-access-(?:jwt-assertion|client-secret|token)`
)

// rules run in this order: those that need the most context come first.
var rules = []rule{
	{[]string{"private key"}, replace(`(?s)-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY( BLOCK)?-----.*?(?:-----END [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----|\z)`, hidden)},
	{[]string{"insert"}, hideInsert},
	{[]string{"key ("}, hideKeyDetail},
	{[]string{"password", "identified"}, hideSQLPassword},
	{[]string{"authorization", "cookie", "x-api-key", "x-auth-", "x-csrf-token", "cf-access-"}, replace(
		`(?i)(?:('(?:`+headerNames+`)\s*:\s*)[^'\n]*|("(?:`+headerNames+`)\s*:\s*)[^"\n]*|\b((?:`+headerNames+`)\\?["']?\s*[:=]\s*)(?:"(?:[^"\\\n]|\\.)*"?|'[^'\n]*'?|[^\n]*))`, "${1}${2}${3}"+hidden)},
	{[]string{"://"}, hideURLs},
	{[]string{"pass", "pwd", "secret", "token", "key", "credential", "psk"}, hideAssignments},
	{[]string{"redis-cli"}, replace(`(?i)(redis-cli\b[^\n]*?\s-a\s*)(?:`+anyLiteral+`|\S+)`, "${1}"+hidden)},
	{[]string{"requirepass", "masterauth", "auth-pass"}, replace(`(?i)((?:\b(?:requirepass|masterauth)|\bauth-pass["']?\s+["']?[^\s"']+)["']?\s+)(?:`+anyLiteral+`|\S+)`, "${1}"+hidden)},
	{[]string{"auth"}, replace(`((?i:"auth"|'auth')|\bAUTH)((?:\s+(?:"(?:[^"\\]|\\.)*(?:"|\z)|'(?:[^'\\]|\\.)*(?:'|\z)|[^\s"']+)){1,2})`, "${1} "+hidden)},
	{[]string{">", "<", "#"}, hideRedisRules},
	{[]string{"scram-sha-"}, replace(`(?i)(SCRAM-SHA-\d+)\$[^\s'"]*`, "${1}$$"+hidden)},
	{[]string{"md5"}, replace(`(?i)\bmd5[0-9a-f]{32}\b`, hidden)},
	// JSON web tokens, and the tokens of a Cloudflare tunnel: base64 of `{"`.
	{[]string{"eyj"}, replace(`eyJ[A-Za-z0-9_+/=-]{13,}(?:\.[A-Za-z0-9_+/=-]*)*`, hidden)},
	{[]string{"bearer"}, replace(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`, "${1}"+hidden)},
	{[]string{"cf", "gh", "sk-", "glpat"}, replace(`\b(?:cf(?:ut|at|k)_[A-Za-z0-9_-]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|glpat-[\w-]{16,}|sk-[\w-]{20,})`, hidden)},
}

// hideSecrets replaces every known shape of a secret. It must work in time linear
// to the text, because strangers write into these logs. Go's regular expressions
// do not go back, and no rule may read the same text again for every match.
func hideSecrets(text string) string {
	lower := strings.ToLower(text)
	for _, r := range rules {
		for _, word := range r.words {
			if strings.Contains(lower, word) {
				text = r.hide(text)
				break
			}
		}
	}
	return hideKeyLines(text)
}

// secretName tells whether a setting, field or column of this name holds a
// secret. Where a secret lies or how it is stored is not one.
func secretName(name string) bool {
	lower := strings.ToLower(name)
	joined := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, lower)
	for _, end := range []string{"file", "path", "dir", "encryption", "type", "ttl", "count", "length", "tokens", "hook"} {
		if strings.HasSuffix(joined, end) {
			return false
		}
	}
	for _, word := range []string{"password", "passwd", "passphrase", "passcode", "secret", "token", "credential",
		"apikey", "accesskey", "privatekey", "authkey", "signingkey", "encryptionkey", "masterkey", "requirepass"} {
		if strings.Contains(joined, word) {
			return true
		}
	}
	for _, part := range strings.FieldsFunc(lower, func(r rune) bool { return r < 'a' || r > 'z' }) {
		switch part {
		case "pass", "pwd", "pw", "psk", "pgpass":
			return true
		}
	}
	return false
}

// A named finds NAME SIGN VALUE in two steps. Reading a value only after its name
// turned out to be a secret keeps the time linear: key=key=key=... is one long
// value at every name.
type named struct {
	name  *regexp.Regexp // name and sign
	value *regexp.Regexp // at the start of what follows
}

var (
	assignment = named{
		regexp.MustCompile(`(?i)((?:--)?[\w.\-]*(?:pass|pwd|secret|token|key|credential|psk)[\w\-]*)` +
			`(\\*["'\x60]?\s*(?:=>|:=|=|:|\bto\b)\s*)`),
		regexp.MustCompile(`(?i)^(?:\\"(?s:.*?)(?:\\"|\z)|` + anyLiteral + `|[\[{(][^\n]*|` + bare + `)`),
	}
	// --password value
	option = named{
		regexp.MustCompile(`(?i)(--[\w\-]*(?:pass|pwd|secret|token|key)[\w\-]*)(\s+)`),
		regexp.MustCompile(`(?i)^(?:` + anyLiteral + `|[^\s-]\S*)`),
	}
)

// sudoDirectory tells whether the value of a PWD is the directory that sudo was
// called in: PWD=/root ; USER=root ; COMMAND=...
func sudoDirectory(text string) bool {
	directory, next, found := strings.Cut(text[:min(len(text), maxDirectory)], ";")
	if !found || !strings.HasPrefix(directory, "/") || !strings.HasSuffix(directory, " ") {
		return false
	}
	name, _, found := strings.Cut(next[:min(len(next), len(" COMMAND="))], "=")
	return found && slices.Contains([]string{" USER", " GROUP", " ROOT", " TSID", " ENV", " COMMAND"}, name)
}

func hideAssignments(text string) string {
	return option.hide(assignment.hide(text))
}

// hide hides the value after every name of a secret.
func (n named) hide(text string) string {
	var b strings.Builder
	done := 0
	for done < len(text) {
		at := n.name.FindStringSubmatchIndex(text[done:])
		if at == nil {
			break
		}
		name, sign := text[done+at[2]:done+at[3]], text[done+at[4]:done+at[5]]
		b.WriteString(text[done : done+at[1]])
		done += at[1]
		if !secretName(name) || (name == "PWD" && sudoDirectory(text[done:])) {
			continue // the value may itself start with a name: a=token=x
		}
		value := n.value.FindString(text[done:])
		if value == "" || packageName(sign, value) {
			continue
		}
		b.WriteString(hidden)
		done += len(value)
	}
	b.WriteString(text[done:])
	return b.String()
}

// packageName recognises passwd:amd64, which is a package and no password.
func packageName(sign, value string) bool {
	switch strings.TrimRight(value, ",)") {
	case "amd64", "arm64", "all", "any", "i386":
		return sign == ":"
	}
	return false
}

var url = regexp.MustCompile(`(?i)\b(https?|[a-z][a-z0-9+.\-]*)(://)([^\s"<>]*)`)

// hideURLs hides what stands before the @ of a URL. A password there can hold
// any character when nobody encoded it, so only the last @ counts. A web
// address has more of them in its path and can carry a token as the user.
func hideURLs(text string) string {
	return url.ReplaceAllStringFunc(text, func(match string) string {
		parts := url.FindStringSubmatch(match)
		scheme, rest := parts[1], parts[3]
		web := strings.HasPrefix(strings.ToLower(scheme), "http")
		area := rest
		if web {
			if end := strings.IndexAny(rest, "/?#"); end >= 0 {
				area = rest[:end]
			}
		}
		at := strings.LastIndexByte(area, '@')
		if at < 0 {
			return match
		}
		user, _, secret := strings.Cut(rest[:at], ":")
		if !secret && !web {
			return match
		}
		if !secret {
			return scheme + parts[2] + hidden + rest[at:]
		}
		return scheme + parts[2] + user + ":" + hidden + rest[at:]
	})
}

var (
	// Without a space only after another word: 'password': 'x' is not SQL.
	sqlPassword = regexp.MustCompile(`(?i)((?:^|[\s,(;])(?:password|identified` + sqlSpace + `+by)|(?:\bpassword|\bidentified` + sqlSpace + `+by)` + sqlSpace + `+)` + sqlSpace + `*` + anyLiteral)
	sqlDollar   = regexp.MustCompile(`(?i)(?:\bpassword|\bidentified` + sqlSpace + `+by)` + sqlSpace + `+(\$(?:[a-z_\x80-\x{10FFFF}][\w\x80-\x{10FFFF}]*)?\$)`)
	// Whatever follows PASSWORD here was meant as one, also without quotes.
	sqlRoleBare = regexp.MustCompile(`(?i)(\b(?:alter|create)` + sqlSpace + `+(?:role|user|group)\b[^;]*?\bpassword` + sqlSpace + `+)([^\s'"$;\[][^\s;]*)`)
)

func hideSQLPassword(text string) string {
	text = sqlPassword.ReplaceAllStringFunc(text, func(match string) string {
		return strings.TrimRight(sqlPassword.FindStringSubmatch(match)[1], " \t\n") + " " + hidden
	})
	var b strings.Builder
	for {
		at := sqlDollar.FindStringSubmatchIndex(text)
		if at == nil {
			break
		}
		tag := text[at[2]:at[3]]
		b.WriteString(text[:at[2]])
		b.WriteString(hidden)
		_, after, closed := strings.Cut(text[at[3]:], tag)
		if !closed {
			after = ""
		}
		text = after
	}
	b.WriteString(text)
	return sqlRoleBare.ReplaceAllStringFunc(b.String(), func(match string) string {
		parts := sqlRoleBare.FindStringSubmatch(match)
		if strings.EqualFold(parts[2], "null") {
			return match
		}
		return parts[1] + hidden
	})
}

var insert = regexp.MustCompile(`(?is)(\binsert\s+into\s+[^\s(]+\s*\(([^)]*)\)[^;]*?\bvalues\s*)(\(.*)$`)

// hideInsert hides all values of an INSERT that names a column with secrets:
// which value belongs to which column takes a real parser.
func hideInsert(text string) string {
	at := insert.FindStringSubmatchIndex(text)
	if at == nil {
		return text
	}
	for _, column := range strings.Split(text[at[4]:at[5]], ",") {
		if secretName(column) {
			return text[:at[6]] + hidden
		}
	}
	return text
}

// PostgreSQL: DETAIL:  Key (email, api_token)=(a@b, 123) already exists.
var keyDetail = regexp.MustCompile(`(?i)(key \(([^\n]*?)\)=\()([^\n]*)`)

func hideKeyDetail(text string) string {
	return keyDetail.ReplaceAllStringFunc(text, func(match string) string {
		parts := keyDetail.FindStringSubmatch(match)
		for _, column := range strings.Split(parts[2], ",") {
			if secretName(column) {
				if end := strings.LastIndexByte(parts[3], ')'); end >= 0 {
					return parts[1] + hidden + parts[3][end:]
				}
				return parts[1] + hidden
			}
		}
		return match
	})
}

var (
	redisHash = regexp.MustCompile(`([#!])[0-9a-fA-F]{64}\b`)
	redisUser = regexp.MustCompile(`(?i)setuser\b|(?:^|\s)user\s+\S+\s+(?:on|off|reset|nopass|sanitize-payload|skip-sanitize-payload|[>#])|\s[+-]@[a-z]|\sresetkeys\b|\snopass\b`)
	redisRule = regexp.MustCompile(`(^|[\s"'])([><])(?:[^\s"']|["'][^\s,)\]])+`)
)

// hideRedisRules hides >password, <password and #hash. The first two are
// ordinary characters elsewhere, so the text must look like an ACL rule.
func hideRedisRules(text string) string {
	text = redisHash.ReplaceAllString(text, "${1}"+hidden)
	if redisUser.MatchString(text) {
		text = redisRule.ReplaceAllString(text, "${1}${2}"+hidden)
	}
	return text
}

// hideKeyLines hides lines that are nothing but base64, as in the middle of a
// key that a program printed line by line.
func hideKeyLines(text string) string {
	if len(text) < 60 {
		return text
	}
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		if looksLikeKeyLine(strings.TrimSpace(line)) {
			lines[i], changed = hidden, true
		}
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "\n")
}

func looksLikeKeyLine(line string) bool {
	if len(line) < 60 {
		return false
	}
	var upper, lower, digit bool
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= '0' && c <= '9':
			digit = true
		case c != '+' && c != '/' && c != '=' && c != '-' && c != '_':
			return false
		}
	}
	return upper && lower && digit
}
