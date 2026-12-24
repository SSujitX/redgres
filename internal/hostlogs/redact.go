package hostlogs

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// hidden stands where a secret was.
	hidden = "[hidden]"
	// maxDirectory is how far to look for the end of a directory name.
	maxDirectory = 5 << 10
	// maxHiding is how long one record may take. The longest one needs a tenth of it.
	maxHiding = time.Second
)

// A rule hides one family of secrets. It runs only when the text, in lower case,
// holds one of its words: most lines of a log hold none, and then hiding costs
// little more than reading.
type rule struct {
	words []string
	hide  func(text string, until time.Time) string
}

// each goes from match to match. hide says what stands instead of
// rest[at[0]:end]. One match costs at most one reading of the rest, but a
// stranger could make every match cost that much, so there is an end to it: after
// until the rest is hidden unread.
func each(re *regexp.Regexp, text string, until time.Time, hide func(rest string, at []int) (with string, end int)) string {
	var b strings.Builder
	for {
		at := re.FindStringSubmatchIndex(text)
		if at == nil {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:at[0]])
		if time.Now().After(until) {
			b.WriteString(hidden)
			return b.String()
		}
		with, end := hide(text, at)
		b.WriteString(with)
		text = text[end:]
	}
}

func replace(pattern, with string) func(string, time.Time) string {
	re := regexp.MustCompile(pattern)
	return func(text string, until time.Time) string {
		return each(re, text, until, func(rest string, at []int) (string, int) {
			return string(re.ExpandString(nil, with, rest, at)), at[1]
		})
	}
}

const (
	// quoted literals run to the end of the text when they are not closed. A
	// backslash always escapes here: where it does not, too much is hidden.
	sqlLiteral = `(?:[EeNnBbXx]|[Uu]&)?'(?:[^'\\]|\\.|'')*(?:'|\\?\z)`
	anyLiteral = `(?:"(?:[^"\\]|\\.)*(?:"|\\?\z)|` + sqlLiteral + `)`
	// bare is a value without quotes. A quote inside it ends it only where a
	// surrounding string ends or the next name of a JSON object begins.
	bare = `(?:[^\s",]|,[^\s"]|"[^\s,;:)}\]"])+`
	// sqlSpace is what SQL allows between two words. A comment with a star or a
	// dash in it is left to sqlComment: looking for its end would read the text
	// again for every comment that has none.
	sqlSpace = `(?:\s|/\*[^*]*\*/|--[^\n-]*\n)`
	sqlWord  = `(?:password|identified` + sqlSpace + `+by)`

	headerNames = `(?:proxy-)?authorization|(?:set-)?cookies?|x-api-key|x-auth-[a-z-]+|x-csrf-token|cf-access-(?:jwt-assertion|client-secret|token)`
)

// rules run in this order: those that need the most context come first.
var rules = []rule{
	{[]string{"private key"}, replace(`(?s)-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY( BLOCK)?-----.*?(?:-----END [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----|\z)`, hidden)},
	{[]string{"insert"}, hideInsert},
	{[]string{"set"}, hideSetColumns},
	// PostgreSQL writes the values of $1, $2 without their names.
	{[]string{"parameters: $1"}, replace(`(?is)(\bparameters: )\$1 = .*`, "${1}"+hidden)},
	{[]string{"key ("}, hideKeyDetail},
	{[]string{"password", "identified"}, hideSQLPassword},
	{[]string{"authorization", "cookie", "x-api-key", "x-auth-", "x-csrf-token", "cf-access-"}, replace(
		`(?i)(?:('(?:`+headerNames+`)\s*:\s*)[^'\n]*|("(?:`+headerNames+`)\s*:\s*)[^"\n]*|\b((?:`+headerNames+`)\\?["']?\s*[:=]\s*)(?:"(?:[^"\\\n]|\\.)*"?|'[^'\n]*'?|[^\n]*))`, "${1}${2}${3}"+hidden)},
	{[]string{"://"}, hideURLs},
	{[]string{"pass", "pwd", "secret", "token", "key", "credential", "psk"}, hideAssignments},
	{[]string{"redis-cli"}, replace(`(?i)(redis-cli\b[^\n]*?\s-a\s*)(?:`+anyLiteral+`|\S+)`, "${1}"+hidden)},
	{[]string{"requirepass", "masterauth", "auth-pass"}, replace(`(?i)((?:\b(?:requirepass|masterauth)|\bauth-pass["']?\s+["']?[^\s"']+)["']?\s+)(?:`+anyLiteral+`|\S+)`, "${1}"+hidden)},
	{[]string{"auth"}, replace(`((?i:"auth"|'auth')|\bAUTH)((?:\s+(?:"(?:[^"\\]|\\.)*(?:"|\z)|'(?:[^'\\]|\\.)*(?:'|\z)|[^\s"']+)){1,2})`, "${1} "+hidden)},
	{[]string{"#", "!"}, replace(`([#!])[0-9a-fA-F]{64}\b`, "${1}"+hidden)},
	{[]string{"scram-sha-"}, replace(`(?i)(SCRAM-SHA-\d+)\$[^\s'"]*`, "${1}$$"+hidden)},
	{[]string{"md5"}, replace(`(?i)\bmd5[0-9a-f]{32}\b`, hidden)},
	// JSON web tokens, and the tokens of a Cloudflare tunnel: base64 of `{"`.
	{[]string{"eyj"}, replace(`eyJ[A-Za-z0-9_+/=-]{13,}(?:\.[A-Za-z0-9_+/=-]*)*`, hidden)},
	{[]string{"bearer"}, replace(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`, "${1}"+hidden)},
	{[]string{"cf", "gh", "sk-", "glpat"}, replace(`\b(?:cf(?:ut|at|k)_[A-Za-z0-9_-]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|glpat-[\w-]{16,}|sk-[\w-]{20,})`, hidden)},
}

// hideSecrets replaces every known shape of a secret. It must work in time linear
// to the text, because strangers write into these logs. Go's regular expressions
// do not go back, and no rule should read the same text again for every match.
// A rule that does so all the same is stopped by maxHiding.
func hideSecrets(text string) string { return hideSecretsUntil(text, time.Now().Add(maxHiding)) }

func hideSecretsUntil(text string, until time.Time) string {
	// Asked before anything is cut away, because one word anywhere can tell it.
	acl := strings.ContainsAny(text, "><") && redisUser.MatchString(text)
	text = cutAtSQLComment(text)
	lower := strings.ToLower(text)
	for _, r := range rules {
		for _, word := range r.words {
			if strings.Contains(lower, word) {
				text = r.hide(text, until)
				break
			}
		}
	}
	if acl {
		text = redisRule(text, until)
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
		regexp.MustCompile(`(?i)((?:--|\bapi )?[\w.\-]*(?:pass|pwd|secret|token|key|credential|psk)[\w\-]*)` +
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

func hideAssignments(text string, until time.Time) string {
	return option.hide(assignment.hide(text, until), until)
}

// hide hides the value after every name of a secret.
func (n named) hide(text string, until time.Time) string {
	return each(n.name, text, until, func(rest string, at []int) (string, int) {
		both, name, sign := rest[at[0]:at[1]], rest[at[2]:at[3]], rest[at[4]:at[5]]
		after := rest[at[1]:]
		if !secretName(name) || (name == "PWD" && sudoDirectory(after)) {
			return both, at[1] // the value may itself start with a name: a=token=x
		}
		value := n.value.FindString(after)
		if value == "" || packageName(sign, value) {
			return both, at[1]
		}
		if strings.HasPrefix(value, "/*") {
			return both + hidden, len(rest) // a comment, and the value after it
		}
		return both + hidden, at[1] + len(value)
	})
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
func hideURLs(text string, until time.Time) string {
	return each(url, text, until, func(rest string, at []int) (string, int) {
		scheme, address, end := rest[at[0]:at[5]], rest[at[6]:at[7]], at[1]
		web := strings.HasPrefix(strings.ToLower(scheme), "http")
		area := address
		if web {
			if end := strings.IndexAny(address, "/?#"); end >= 0 {
				area = address[:end]
			}
		}
		host := strings.LastIndexByte(area, '@')
		if host < 0 {
			return rest[at[0]:end], end
		}
		user, _, secret := strings.Cut(address[:host], ":")
		switch {
		case secret:
			return scheme + user + ":" + hidden + address[host:], end
		case web:
			return scheme + hidden + address[host:], end
		}
		return rest[at[0]:end], end
	})
}

var (
	// Without a space only after another word: 'password': 'x' is not SQL.
	sqlPassword = regexp.MustCompile(`(?i)(?:[\s,(;](` + sqlWord + `)` + sqlSpace + `*|\b(` + sqlWord + `)` + sqlSpace + `+)` + anyLiteral)
	sqlDollar   = regexp.MustCompile(`(?i)\b` + sqlWord + sqlSpace + `+(\$(?:[a-z_\x80-\x{10FFFF}][\w\x80-\x{10FFFF}]*)?\$)`)
	// Whatever follows PASSWORD here was meant as one, also without quotes.
	sqlRoleBare = regexp.MustCompile(`(?i)(\b(?:alter|create)` + sqlSpace + `+(?:role|user|group)\b[^;]*?\bpassword` + sqlSpace + `+)([^\s'"$;\[][^\s;]*)`)
	// A comment where the password should follow. Nobody writes one, so all that
	// comes after it is hidden.
	sqlComment    = regexp.MustCompile(`(?i)(?:\b(?:password|identified(?:\s+by)?)\s*(/\*|--[^\n]*\n)|\b(?:alter|create)\s*(/\*|--[^\n]*\n)(?s:.*?)\bpassword\b)`)
	unfinishedURL = regexp.MustCompile(`://[^\s"<>]*\z`)
)

func hideSQLPassword(text string, until time.Time) string {
	// The space stands for the beginning of the text. ^ would match again after every match.
	text = strings.TrimPrefix(each(sqlPassword, " "+text, until, func(rest string, at []int) (string, int) {
		return rest[at[0]:max(at[3], at[5])] + " " + hidden, at[1]
	}), " ")
	text = each(sqlDollar, text, until, func(rest string, at []int) (string, int) {
		end := len(rest)
		if length := strings.Index(rest[at[3]:], rest[at[2]:at[3]]); length >= 0 {
			end = at[3] + length + at[3] - at[2]
		}
		return rest[at[0]:at[2]] + hidden, end
	})
	return each(sqlRoleBare, text, until, func(rest string, at []int) (string, int) {
		switch password := rest[at[4]:at[5]]; {
		case strings.EqualFold(password, "null"):
			return rest[at[0]:at[1]], at[1]
		case strings.HasPrefix(password, "/*"), strings.HasPrefix(password, "--"):
			return rest[at[2]:at[3]] + hidden, len(rest)
		}
		return rest[at[2]:at[3]] + hidden, at[1]
	})
}

// cutAtSQLComment runs before the rules, which would hide the word that leads to
// the comment.
func cutAtSQLComment(text string) string {
	at := sqlComment.FindStringSubmatchIndex(text)
	if at == nil {
		return text
	}
	kept := text[:max(at[2], at[4])]
	// The password of an address can hold these signs. Without the @ after it no rule would know it.
	if address := unfinishedURL.FindStringIndex(kept); address != nil {
		kept = kept[:address[0]+len("://")]
	}
	return kept + hidden
}

var insert = regexp.MustCompile(`(?i)\binsert\s*(?:into\s[^();]*)?\(([^)]*)\)\s*(?:values\b\s*)?`)

// hideInsert hides all that follows the columns of an INSERT when one of them
// holds secrets: which value belongs to which column takes a real parser.
func hideInsert(text string, until time.Time) string {
	return each(insert, text, until, func(rest string, at []int) (string, int) {
		if slices.ContainsFunc(strings.Split(rest[at[2]:at[3]], ","), secretName) {
			return rest[at[0]:at[1]] + hidden, len(rest)
		}
		return rest[at[0]:at[1]], at[1]
	})
}

var setColumns = regexp.MustCompile(`(?i)\bset\s*\(([^)]*)\)\s*=\s*`)

// hideSetColumns does the same for UPDATE users SET (email, password) = (...).
func hideSetColumns(text string, until time.Time) string {
	return each(setColumns, text, until, func(rest string, at []int) (string, int) {
		if slices.ContainsFunc(strings.Split(rest[at[2]:at[3]], ","), secretName) {
			return rest[at[0]:at[1]] + hidden, len(rest)
		}
		return rest[at[0]:at[1]], at[1]
	})
}

// PostgreSQL: DETAIL:  Key (email, api_token)=(a@b, 123) already exists.
var keyDetail = regexp.MustCompile(`(?i)(key \(([^\n]*?)\)=\()([^\n]*)`)

func hideKeyDetail(text string, until time.Time) string {
	return each(keyDetail, text, until, func(rest string, at []int) (string, int) {
		if !slices.ContainsFunc(strings.Split(rest[at[4]:at[5]], ","), secretName) {
			return rest[at[0]:at[1]], at[1]
		}
		with, values := rest[at[2]:at[3]]+hidden, rest[at[6]:at[7]]
		if end := strings.LastIndexByte(values, ')'); end >= 0 {
			with += values[end:]
		}
		return with, at[1]
	})
}

// Redis: >password, <password. These are ordinary characters elsewhere, so the
// text must look like an ACL rule.
var (
	redisUser = regexp.MustCompile(`(?i)setuser\b|(?:^|\s)user\s+\S+\s+(?:on|off|reset|nopass|sanitize-payload|skip-sanitize-payload|[>#])|\s[+-]@[a-z]|\sresetkeys\b|\snopass\b`)
	redisRule = replace(`(^|[\s"'])([><])(?:[^\s"']|["'][^\s,)\]])+`, "${1}${2}"+hidden)
)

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

// hideEndOfKey is for a key whose beginning was cut away.
var hideEndOfKey = replace(`(?:[A-Za-z0-9+/=]+\n)*-----END [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----`, hidden)

// Redact makes the output of a program harmless to show, with the rules of the
// logs. Private keys go as a whole; everything else is looked at line by line, so
// that a quote that nobody closed hides one line and not the rest.
func Redact(output string) string {
	until := time.Now().Add(maxHiding)
	output = hideEndOfKey(rules[0].hide(clean(output), until), until)
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		lines[i] = hideSecretsUntil(line, until)
	}
	return strings.Join(lines, "\n")
}
