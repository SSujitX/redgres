package hostlogs

import (
	"strings"
	"testing"
	"time"
)

// Every line holds the canary where the secret is. It must be gone, and what
// stands around it must stay.
const canary = "Tr0ub4dor&3xYz"

func TestHideSecretsEveryShape(t *testing.T) {
	t.Parallel()
	b64 := "QmFzZTY0Q2FuYXJ5VmFsdWUxMjM0NTY3ODkw"
	for _, test := range []struct{ name, text, secret, keep string }{
		{"sql", `ALTER ROLE app PASSWORD '` + canary + `' VALID UNTIL 'infinity'`, canary, "VALID UNTIL 'infinity'"},
		{"sql encrypted", `CREATE USER app WITH ENCRYPTED PASSWORD '` + canary + `';`, canary, "CREATE USER app"},
		{"sql lower case", `alter user app password '` + canary + `'`, canary, "alter user app"},
		{"sql no space", `ALTER ROLE app PASSWORD'` + canary + `' LOGIN`, canary, "LOGIN"},
		{"sql two quotes", `ALTER ROLE app PASSWORD 'it''s` + canary + `' LOGIN`, canary, "LOGIN"},
		{"sql escape string", `ALTER ROLE app PASSWORD E'a\'b` + canary + `' LOGIN`, canary, "LOGIN"},
		{"sql unicode string", `ALTER ROLE app PASSWORD U&'\0441` + canary + `' LOGIN`, canary, "LOGIN"},
		{"sql dollar", `ALTER ROLE app PASSWORD $$` + canary + `$$ LOGIN`, canary, "LOGIN"},
		{"sql dollar tag", `ALTER ROLE app PASSWORD $x$a$$` + canary + `$x$ LOGIN`, canary, "LOGIN"},
		{"sql dollar open", `ALTER ROLE app PASSWORD $x$` + canary, canary, "ALTER ROLE app"},
		{"sql line end", "ALTER ROLE app\nPASSWORD\n  '" + canary + "'\nLOGIN", canary, "\nLOGIN"},
		{"sql comment", `ALTER ROLE app PASSWORD /* new */ '` + canary + `' LOGIN`, canary, "ALTER ROLE app PASSWORD"},
		{"sql comment with a star", `ALTER ROLE app PASSWORD /* a*b */ '` + canary + `' LOGIN`, canary, "ALTER ROLE app PASSWORD"},
		{"sql comment in a comment", `ALTER ROLE app PASSWORD /* a /* b */ c */ '` + canary + `' LOGIN`, canary, "ALTER ROLE app PASSWORD"},
		{"sql comment before dollars", `ALTER ROLE app PASSWORD /* a*b */ $$` + canary + `$$`, canary, "ALTER ROLE app PASSWORD"},
		{"sql comment line", "ALTER ROLE app PASSWORD -- new\n'" + canary + "' LOGIN", canary, "ALTER ROLE app PASSWORD"},
		{"sql comment line with a dash", "ALTER ROLE app PASSWORD -- a-b\n'" + canary + "' LOGIN", canary, "ALTER ROLE app PASSWORD"},
		{"sql comment, no quotes", `ALTER ROLE app PASSWORD /* a*b */ ` + canary, canary, "ALTER ROLE app PASSWORD"},
		{"sql comment earlier, no quotes", `ALTER /* a*b */ ROLE app PASSWORD ` + canary, canary, "ALTER "},
		{"sql path, no quotes", `ALTER ROLE app PASSWORD /` + canary, canary, "ALTER ROLE app PASSWORD"},
		{"mysql comment", `CREATE USER app IDENTIFIED /* a*b */ BY '` + canary + `'`, canary, "CREATE USER app IDENTIFIED"},
		{"mysql comment with a star after by", `CREATE USER app IDENTIFIED BY /* a*b */ '` + canary + `'`, canary, "CREATE USER app IDENTIFIED BY"},
		{"mysql comment line with a dash after by", "CREATE USER app IDENTIFIED BY -- a-b\n \"" + canary + `"`, canary, "CREATE USER app IDENTIFIED BY"},
		{"mysql comment of stars", `IDENTIFIED BY/***/'` + canary, canary, "IDENTIFIED BY"},
		{"comment after a password", `PWD=password/***/ '` + canary + `'`, canary, "PWD="},
		{"comment after an option", `--token password/***/ '` + canary + `'`, canary, "--token"},
		{"comment after a header word", `Bearer PASSWORD/***/'` + canary + `'`, canary, "Bearer"},
		{"comment after requirepass", "requirepass password---\n" + canary, canary, "requirepass"},
		{"address with a comment sign", `postgres://app:` + canary + `-password/*zz@db.example/app`, canary, "postgres://"},
		{"address with two of its signs", `postgres://app:` + canary + `://password/*zz@db.example/app`, canary, "postgres://"},
		{"address with a comment sign, password later", `postgres://app:` + canary + `-create/*zz@db.example/app wrong password`, canary, "postgres://"},
		{"acl before a comment", `on >` + canary + ` PASS=/* password /* setuser`, canary, "on >"},
		{"acl before a cut", `on >` + canary + ` PASS=/* setuser`, canary, "on >"},
		{"sql without quotes", `ALTER ROLE app WITH PASSWORD ` + canary + ` LOGIN`, canary, "LOGIN"},
		{"sql not closed", `ALTER ROLE app PASSWORD '` + canary, canary, "ALTER ROLE app"},
		{"mysql", `CREATE USER app IDENTIFIED BY '` + canary + `'`, canary, "CREATE USER app"},
		{"foreign server", `CREATE USER MAPPING FOR a SERVER b OPTIONS (user 'c', password '` + canary + `')`, canary, "user 'c'"},
		{"insert", `INSERT INTO users (email, password) VALUES ('a@b.c', '` + canary + `')`, canary, "INSERT INTO users (email, password)"},
		{"insert after another", `INSERT INTO a (x) VALUES (1); INSERT INTO users (id, password) VALUES (1, '` + canary + `')`, canary, "INSERT INTO a (x) VALUES (1); INSERT INTO users (id, password) VALUES"},
		{"insert into a quoted name", `INSERT INTO "my users" (password) VALUES ('` + canary + `')`, canary, `INTO "my users" (password)`},
		{"insert with select", `INSERT INTO users (password) SELECT '` + canary + `'`, canary, "INSERT INTO users (password)"},
		{"merge", `MERGE INTO users u USING a ON a.i = u.i WHEN NOT MATCHED THEN INSERT (i, password) VALUES (1, '` + canary + `')`, canary, "THEN INSERT (i, password) VALUES"},
		{"update", `UPDATE users SET password = '` + canary + `' WHERE id = 7`, canary, "WHERE id = 7"},
		{"update of columns", `UPDATE users SET (email, password) = ('a@b.c', '` + canary + `') WHERE id = 7`, canary, "UPDATE users SET (email, password) = "},
		{"parameters", "execute S_1: UPDATE users SET a = $1\nDETAIL:  Parameters: $1 = '" + canary + `', $2 = '7'`, canary, "Parameters: "},
		{"api key in words", `rejected api key: ` + canary + ` from`, canary, "from"},
		{"key detail", `DETAIL: Key (id, api_token)=(7, ` + canary + `) already exists.`, canary, "already exists."},
		{"key detail cut", `DETAIL: Key (id, api_token)=(7, ` + canary, canary, "DETAIL: Key (id, api_token)=("},
		{"text", `login failed password=` + canary + ` user=app`, canary, "user=app"},
		{"text colon", `passwd: ` + canary, canary, "passwd: "},
		{"env", `PGPASSWORD=` + canary + ` psql -h db`, canary, "psql -h db"},
		{"env pwd", `PWD=/` + canary + ` run`, canary, " run"},
		{"name in value", `a=token=` + canary + ` run`, canary, "a=token="},
		{"key before", `key=password=` + canary + ` run`, canary, " run"},
		{"env short", `DB_PASS=` + canary + ` run`, canary, " run"},
		{"quoted", `connect password="a b ` + canary + `" host=db`, canary, "host=db"},
		{"conninfo", `host=db password='a\'b ` + canary + `' port=5432`, canary, "port=5432"},
		{"comma in value", `password=a,` + canary + ` next`, canary, "next"},
		{"quote in value", `password=a"` + canary + ` next`, canary, "next"},
		{"camel case", `clientSecret: "` + canary + `", id: 4`, canary, "id: 4"},
		{"api key", `api_key=` + canary, canary, "api_key="},
		{"access key", `aws-secret-access-key = ` + canary, canary, "="},
		{"json", `{"user":"app","password":"` + canary + `","port":1}`, canary, `"port":1}`},
		{"json escaped", `{"line":"{\"token\":\"` + canary + `\",\"n\":1}"}`, canary, `\"n\":1`},
		{"json array", `{"n":1,"token_x":2,"token":["a b","` + canary + `"]}`, canary, `"n":1`},
		{"python", `{'password': '` + canary + `', 'port': 1}`, canary, `'port': 1`},
		{"python bytes", `{b'password':b'` + canary + `','port': 1}`, canary, `'port': 1`},
		{"query", `GET /x?token=` + canary + ` HTTP/1.1`, canary, "HTTP/1.1"},
		{"option", `run --password ` + canary + ` --verbose`, canary, "--verbose"},
		{"option equals", `run --auth-token=` + canary + ` --verbose`, canary, "--verbose"},
		{"url", `postgres://app:` + canary + `@db:5432/shop`, canary, "@db:5432/shop"},
		{"url with at", `postgres://app:x@` + canary + `@db/shop`, canary, "@db/shop"},
		{"url with slash", `redis://:a/` + canary + `@db:6379/0`, canary, "@db:6379/0"},
		{"url web", `https://app:` + canary + `@example.com/a?b=c@d`, canary, "@example.com/a?b=c@d"},
		{"url token user", `https://` + canary + `@example.com/a`, canary, "@example.com/a"},
		{"header", `Authorization: Basic ` + canary, canary, "Authorization: "},
		{"header json", `{"Authorization":"Bearer ` + canary + `","n":1}`, canary, `"n":1`},
		{"header curl", `curl -H 'Authorization: Bearer ` + canary + `' https://a.b`, canary, "https://a.b"},
		{"cookie", `Cookie: a=b; redgres_session=` + canary + "\nHost: a", canary, "Host: a"},
		{"set cookie", `Set-Cookie: sid=` + canary + `; Path=/`, canary, "Set-Cookie: "},
		{"bearer", `sent bearer ` + b64 + ` to a`, b64, " to a"},
		{"scram", `rolpassword SCRAM-SHA-256$4096:` + b64 + `$` + b64 + `:` + b64 + ` end`, b64, " end"},
		{"md5", `md5` + strings.Repeat("0a", 16) + ` end`, strings.Repeat("0a", 16), " end"},
		{"jwt", `got eyJhbGciOiJIUzI1NiJ9.` + b64 + `.` + b64 + ` end`, b64, " end"},
		{"tunnel", `cloudflared run eyJhIjoi` + b64 + ` end`, b64, " end"},
		{"cloudflare token", `using cfut_` + b64 + ` end`, b64, " end"},
		{"private key", "a -----BEGIN RSA PRIVATE KEY-----\n" + b64 + "\n-----END RSA PRIVATE KEY----- end", b64, " end"},
		{"private key open", "a -----BEGIN PRIVATE KEY-----\n" + b64, b64, "a "},
		{"private key line", b64 + b64, b64, ""},
		{"requirepass", `CONFIG SET requirepass ` + canary, canary, "CONFIG SET requirepass"},
		{"requirepass quoted", `"config" "set" "requirepass" "` + canary + `"`, canary, `"config" "set"`},
		{"masterauth", `masterauth ` + canary, canary, "masterauth"},
		{"sentinel", `sentinel auth-pass main ` + canary, canary, "main"},
		{"acl", `ACL SETUSER app on >` + canary + ` ~app:* +@all`, canary, "~app:* +@all"},
		{"acl quoted", `"ACL" "SETUSER" "app" "on" ">` + canary + `" "+@all"`, canary, `"+@all"`},
		{"acl file", `user app on >` + canary + ` ~* +@all`, canary, "+@all"},
		{"acl remove", `ACL SETUSER app <` + canary, canary, "app"},
		{"acl hash", `user app on #` + strings.Repeat("0a", 32) + ` ~*`, strings.Repeat("0a", 32), "~*"},
		{"auth", `"AUTH" "app" "` + canary + `"`, canary, "AUTH"},
		{"auth inline", `AUTH app ` + canary, canary, "AUTH"},
		{"redis-cli", `redis-cli -h db -a ` + canary + ` ping`, canary, "ping"},
	} {
		got := hideSecrets(test.text)
		if strings.Contains(got, test.secret) || !strings.Contains(got, hidden) {
			t.Errorf("%s: secret left in %q", test.name, got)
		}
		if !strings.Contains(got, test.keep) {
			t.Errorf("%s: %q is gone from %q", test.name, test.keep, got)
		}
		if again := hideSecrets(got); strings.Contains(again, test.secret) {
			t.Errorf("%s: not stable: %q", test.name, again)
		}
		// When the time is up the rest is hidden, not shown.
		if late := hideSecretsUntil(test.text, time.Time{}); strings.Contains(late, test.secret) {
			t.Errorf("%s: secret left without time: %q", test.name, late)
		}
	}
}

// A cut in the text must not turn a hidden secret into half a visible one.
func TestHideSecretsWhenTheRecordEnds(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		`ALTER ROLE app PASSWORD '` + canary + `' LOGIN`, `ALTER ROLE app PASSWORD $q$` + canary + `$q$`,
		`password="` + canary + `" x`, `{"password":"` + canary + `"}`, `Cookie: a=` + canary,
		`requirepass "` + canary + `"`, `ACL SETUSER a on >` + canary + ` +@all`,
	} {
		at := strings.Index(text, canary)
		for end := at + 4; end <= len(text); end++ {
			if got := hideSecrets(text[:end]); strings.Contains(got, canary[:4]) {
				t.Errorf("cut at %d: %q", end, got)
			}
		}
	}
}

func TestHideSecretsLeavesTheRest(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		`password authentication failed for user "app"`,
		`Connection matched file "/etc/postgresql/18/main/pg_hba.conf" line 128: "host all all 127.0.0.1/32 scram-sha-256"`,
		`Failed password for root from 203.0.113.7 port 22 ssh2`,
		`Accepted publickey for root from 203.0.113.7 port 22 ssh2: ED25519 SHA256:abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG`,
		`parameter "password_encryption" changed to "scram-sha-256"`,
		`password_encryption = scram-sha-256`,
		`REDGRES_PGADMIN_PASSWORD_FILE=/var/lib/redgres/secrets/pgadmin.pass`,
		`duplicate key value violates unique constraint "users_pkey"`,
		`Key (email)=(a@b.c) already exists.`,
		`INSERT INTO orders (id, total) VALUES (1, 2)`,
		`UPDATE orders SET (id, total) = (1, 2)`,
		`sort key: total`,
		`insert or update on table "a" violates foreign key constraint "b"`,
		`SELECT count(*) FROM a -- all of them`,
		`/* nightly */ ALTER TABLE a ADD COLUMN b int`,
		`SELECT * FROM a WHERE b >5 AND c <7`,
		`Listening at: http://127.0.0.1:8790/path@x`,
		`postgres://app@db/shop`,
		`Registered tunnel connection connIndex=0 ip=198.51.100.7 protocol=quic`,
		`[UFW BLOCK] IN=eth0 OUT= SRC=203.0.113.7 DST=198.51.100.7 PROTO=TCP SPT=5 DPT=23`,
		`status installed passwd:amd64 1:4.13+dfsg1-4ubuntu3.2`,
		`upgrade libsecret-1-0:amd64 0.21.4-1build3 0.21.4-1build4`,
		`root : TTY=pts/0 ; PWD=/var/lib/my keys ; USER=root ; COMMAND=/usr/bin/id`,
		`ALTER ROLE app PASSWORD NULL`,
		`6b83f9c3211ed4aaf196d96d182e4e60e3e2896f0fc8aeccc54b5597e551c6b4`,
	} {
		if got := hideSecrets(text); got != text {
			t.Errorf("changed %q to %q", text, got)
		}
	}
}

// Hiding must stay linear: a log line is written by whoever can connect.
func TestHideSecretsIsLinear(t *testing.T) {
	for _, part := range []string{"password", "password=", "password '", "a://b:", "a://b:c@", "$a$", "PASSWORD $a$ ", "key (a", "insert into a (", "eyJ", "'", `\"`, "AUTH ", "/*", "alter role password ", "user a >", "-----BEGIN PRIVATE KEY-----", "Cookie:", "redis-cli -a", "token to ",
		"key=", "key:", "key to ", "pass=key=", "a=token=", `key="`, `key=\"`, "key='", "key=[", "--key ", `--key "`, `--key '\`,
		"--key=", "x-key: ", "PWD=/a ", "PWD=/a ; ", "PWD=/a ; USER=",
		"password /* password 'a' ", "password -- password 'a' ", "identified /* identified by 'a' ", "password /* password $$a$$ ",
		"alter /* alter role r password x ", "password /**/ password /* 'a' ", "password -- a\npassword -- 'a' ", "insert into a (x) ", "insert (a) values (1) "} {
		// The text in one piece may take as long as in four pieces, not four times as long.
		// Seconds say nothing: they depend on the machine and on the race detector. A
		// machine that is busy with something else gets ten tries.
		took := func(size, times int) time.Duration {
			text := strings.Repeat(part, size/len(part))
			start := time.Now()
			for range times {
				hideSecretsUntil(text, start.Add(time.Hour)) // without the limit that would hide a slow rule from this test
			}
			return time.Since(start)
		}
		for try := 1; ; try++ {
			pieces, whole := took(maxRecord/4, 4), took(maxRecord, 1)
			if whole < 100*time.Millisecond || whole < 2*pieces {
				break
			}
			if try == 10 {
				t.Errorf("%q repeated over %d KiB took %v, in four pieces %v", part, maxRecord>>10, whole, pieces)
				break
			}
		}
	}
}

func TestRedactOutput(t *testing.T) {
	in := "Setting up postgresql-17 (17.7-1) ...\r\n\x1b[31mE: password=hunter22\x1b[0m\nsays 'it is not closed password\nFetched 12 kB\n"
	got := Redact(in)
	if strings.Contains(got, "hunter22") || strings.ContainsAny(got, "\x1b\r") {
		t.Fatalf("%q", got)
	}
	lines := strings.Split(got, "\n")
	if len(lines) != 5 || lines[0] != "Setting up postgresql-17 (17.7-1) ..." || lines[3] != "Fetched 12 kB" || lines[4] != "" {
		t.Fatalf("%q", lines)
	}
	const body = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7VJTUt9Us8cKj\nabc=\n-----END PRIVATE KEY-----"
	for in, want := range map[string]string{
		"a\n-----BEGIN PRIVATE KEY-----\n" + body + "\nb": "a\n" + hidden + "\nb",
		body + "\nb": hidden + "\nb",
		"a\n-----BEGIN PRIVATE KEY-----\nabc=\nb": "a\n" + hidden,
	} {
		if got := Redact(in); got != want {
			t.Errorf("%q becomes %q, want %q", in, got, want)
		}
	}
	if Redact("") != "" {
		t.Fatal("nothing became something")
	}
	// 64 KB of what is hard for the rules must not hold up an answer.
	start := time.Now()
	Redact(strings.Repeat("a=", 32<<10))
	Redact(strings.Repeat("password=x\n", 6000))
	if took := time.Since(start); took > 4*maxHiding {
		t.Fatalf("took %v", took)
	}
}
