package auth

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

var stepDay = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func byTest() ByOwner { return ByOwner{Actor: "admin", ClientIP: "203.0.113.7", How: "console"} }

// twoStepOn turns the second step on at stepDay.
func twoStepOn(t *testing.T) (step TwoStep, owner Owner, secret []byte, recovery []string) {
	t.Helper()
	db := testDB(t)
	owner = mustOwner(t, db)
	step = TwoStep{DB: db, KeyFile: filepath.Join(t.TempDir(), "secrets", "two-step.key")}
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	recovery, err = step.TurnOn(owner, secret, codeAt(secret, stepDay), byTest(), stepDay)
	if err != nil {
		t.Fatal(err)
	}
	return step, owner, secret, recovery
}

func codeAt(secret []byte, at time.Time) string { return totpCode(secret, totpStep(at)) }

func auditedAs(t *testing.T, db *sql.DB, action, outcome string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action = ? AND outcome = ?`, action, outcome).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTwoStepNeedsACodeOfTheAppToTurnOn(t *testing.T) {
	db := testDB(t)
	owner := mustOwner(t, db)
	step := TwoStep{DB: db, KeyFile: filepath.Join(t.TempDir(), "two-step.key")}
	secret, _ := NewTOTPSecret()
	for name, code := range map[string]string{"wrong": "000000", "of another time": codeAt(secret, stepDay.Add(5*time.Minute)), "empty": ""} {
		if _, err := step.TurnOn(owner, secret, code, byTest(), stepDay); !errors.Is(err, ErrCodeWrong) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if status, err := step.Status(); err != nil || status.On {
		t.Fatalf("on without a good code: %+v %v", status, err)
	}
	if _, err := os.Stat(step.KeyFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a key file without need: %v", err)
	}
	if _, err := step.Use("123456", true, stepDay); !errors.Is(err, ErrTwoStepOff) {
		t.Fatalf("use while off: %v", err)
	}
	if _, err := step.NewRecoveryCodes(byTest()); !errors.Is(err, ErrTwoStepOff) {
		t.Fatalf("recovery codes while off: %v", err)
	}
}

func TestTwoStepCodes(t *testing.T) {
	step, owner, secret, recovery := twoStepOn(t)
	if status, err := step.Status(); err != nil || !status.On || status.RecoveryLeft != RecoveryCodes || !status.Since.Equal(stepDay) {
		t.Fatalf("status %+v %v", status, err)
	}
	if _, err := step.TurnOn(owner, secret, codeAt(secret, stepDay), byTest(), stepDay); !errors.Is(err, ErrTwoStepOn) {
		t.Fatalf("turned on twice: %v", err)
	}
	// The code that turned it on opens nothing any more.
	if _, err := step.Use(codeAt(secret, stepDay), true, stepDay); !errors.Is(err, ErrCodeWrong) {
		t.Fatalf("the first code again: %v", err)
	}
	later := stepDay.Add(time.Hour)
	code := codeAt(secret, later)
	if byRecovery, err := step.Use(" "+code[:3]+" "+code[3:]+"\n", true, later); err != nil || byRecovery {
		t.Fatalf("a good code: %v %v", byRecovery, err)
	}
	if _, err := step.Use(code, true, later); !errors.Is(err, ErrCodeWrong) {
		t.Fatalf("the same code again: %v", err)
	}

	shape := regexp.MustCompile(`^[a-km-np-z2-9]{4}(-[a-km-np-z2-9]{4}){3}$`)
	if len(recovery) != RecoveryCodes || !shape.MatchString(recovery[0]) || slices.Contains(recovery[1:], recovery[0]) {
		t.Fatalf("recovery codes %q", recovery)
	}
	if byRecovery, err := step.Use(strings.ToUpper(recovery[3]), true, later); err != nil || !byRecovery {
		t.Fatalf("recovery code: %v %v", byRecovery, err)
	}
	if _, err := step.Use(recovery[3], true, later); !errors.Is(err, ErrCodeWrong) {
		t.Fatalf("the same recovery code again: %v", err)
	}
	if status, _ := step.Status(); status.RecoveryLeft != RecoveryCodes-1 {
		t.Fatalf("left %d", status.RecoveryLeft)
	}
	fresh, err := step.NewRecoveryCodes(byTest())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := step.Use(recovery[0], true, later); !errors.Is(err, ErrCodeWrong) {
		t.Fatalf("a recovery code of before: %v", err)
	}
	if _, err := step.Use(fresh[0], true, later); err != nil {
		t.Fatalf("a new recovery code: %v", err)
	}
	if was, err := step.TurnOff(byTest()); err != nil || !was {
		t.Fatalf("off: %v %v", was, err)
	}
	if was, err := step.TurnOff(byTest()); err != nil || was {
		t.Fatalf("off twice: %v %v", was, err)
	}
	if rowsOf(t, step.DB, "recovery_codes") != 0 {
		t.Fatal("recovery codes outlive the second step")
	}
	for action, want := range map[string]int{"owner.two_step.on": 1, "owner.two_step.off": 1, "owner.recovery_codes.new": 1} {
		if got := auditedAs(t, step.DB, action, "success"); got != want {
			t.Errorf("%s audited %d times, want %d", action, got, want)
		}
	}
}

// The control state is in every backup, and the audit log is read by API keys.
func TestTwoStepLeavesNoSecretInTheControlState(t *testing.T) {
	step, _, secret, recovery := twoStepOn(t)
	if _, err := step.DB.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	var path string
	if err := step.DB.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(step.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{"the key of the app": TOTPText(secret), "its bytes": string(secret), "the file key": strings.TrimSpace(string(key))}
	for _, code := range recovery {
		secrets["recovery code "+code] = code
		secrets["plain "+code] = strings.ReplaceAll(code, "-", "")
	}
	for what, secret := range secrets {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("%s is in the control state", what)
		}
	}
}

func TestTwoStepWithoutItsKeyFile(t *testing.T) {
	for name, damage := range map[string]func(string) error{
		"gone":         os.Remove,
		"torn":         func(path string) error { return os.WriteFile(path, []byte("abc"), 0o600) },
		"of elsewhere": func(path string) error { _, err := (TwoStep{KeyFile: path}).newKey(); return err },
	} {
		t.Run(name, func(t *testing.T) {
			step, owner, secret, recovery := twoStepOn(t)
			if err := damage(step.KeyFile); err != nil {
				t.Fatal(err)
			}
			later := stepDay.Add(time.Hour)
			if _, err := step.Use(codeAt(secret, later), true, later); !errors.Is(err, ErrTwoStepKey) {
				t.Fatalf("a code of the app: %v", err)
			}
			// It never opens by itself, and a recovery code still works.
			if _, err := step.Use(recovery[0], true, later); err != nil {
				t.Fatalf("a recovery code: %v", err)
			}
			if _, err := step.TurnOff(byTest()); err != nil {
				t.Fatal(err)
			}
			if _, err := step.TurnOn(owner, secret, codeAt(secret, later), byTest(), later); err != nil {
				t.Fatalf("on again: %v", err)
			}
			later = later.Add(time.Minute)
			if _, err := step.Use(codeAt(secret, later), true, later); err != nil {
				t.Fatalf("a code after that: %v", err)
			}
		})
	}
}

// Whoever has the password can change the address with every guess. The owner at a place
// that is known does not wait for that.
func TestWrongCodesOfEverybodyMakeStrangersWait(t *testing.T) {
	step, _, secret, _ := twoStepOn(t)
	now := stepDay.Add(time.Hour)
	for i := range freeWrongCodes {
		if _, err := step.Use("000000", false, now); !errors.Is(err, ErrCodeWrong) {
			t.Fatalf("wrong code %d: %v", i+1, err)
		}
	}
	if _, err := step.Use(codeAt(secret, now), false, now); RateLimitRemaining(err) != time.Second {
		t.Fatalf("after %d wrong codes: %v", freeWrongCodes, err)
	}
	// What was not looked at does not count.
	for range 5 {
		if _, err := step.Use("000000", false, now); RateLimitRemaining(err) != time.Second {
			t.Fatalf("while it waits: %v", err)
		}
	}
	for _, want := range []time.Duration{2, 4, 8, 16, 32, 64, 128, 256, 512, 900, 900} {
		now = now.Add(maxCodePause)
		if _, err := step.Use("000000", false, now); !errors.Is(err, ErrCodeWrong) {
			t.Fatalf("after the pause: %v", err)
		}
		if _, err := step.Use("000000", false, now); RateLimitRemaining(err) != want*time.Second {
			t.Fatalf("want %d seconds: %v", want, err)
		}
	}
	if _, err := step.Use(codeAt(secret, now), true, now); err != nil {
		t.Fatalf("the owner at a known place: %v", err)
	}
	if _, err := step.Use("000000", false, now); !errors.Is(err, ErrCodeWrong) {
		t.Fatalf("a good code clears the count: %v", err)
	}
}

// Strangers who had the old password do not keep the owner waiting with the new one.
func TestANewPasswordOfRootClearsTheWrongCodes(t *testing.T) {
	step, _, secret, _ := twoStepOn(t)
	now := stepDay
	for range 2 * freeWrongCodes {
		now = now.Add(maxCodePause)
		if _, err := step.Use("000000", false, now); !errors.Is(err, ErrCodeWrong) {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Minute)
	if _, err := step.Use(codeAt(secret, now), false, now); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("nobody waits after %d wrong codes: %v", 2*freeWrongCodes, err)
	}
	if _, err := CreateOrReplaceOwner(step.DB, "", "another-good-password", true); err != nil {
		t.Fatal(err)
	}
	if _, err := step.Use(codeAt(secret, now), false, now); err != nil {
		t.Fatalf("the owner still waits: %v", err)
	}
}

// Two requests at once, as from a double click: one wins, and its key opens what is kept.
func TestTurnedOnTwiceAtOnce(t *testing.T) {
	for range 5 {
		db := testDB(t)
		owner := mustOwner(t, db)
		step := TwoStep{DB: db, KeyFile: filepath.Join(t.TempDir(), "secrets", "two-step.key")}
		secret, err := NewTOTPSecret()
		if err != nil {
			t.Fatal(err)
		}
		results := make(chan error, 4)
		for range cap(results) {
			go func() {
				_, err := step.TurnOn(owner, secret, codeAt(secret, stepDay), byTest(), stepDay)
				results <- err
			}()
		}
		good := 0
		for range cap(results) {
			if err := <-results; err == nil {
				good++
			} else if !errors.Is(err, ErrTwoStepOn) {
				t.Fatal(err)
			}
		}
		if good != 1 {
			t.Fatalf("turned on %d times", good)
		}
		later := stepDay.Add(time.Minute)
		if _, err := step.Use(codeAt(secret, later), true, later); err != nil {
			t.Fatalf("the code of the app: %v", err)
		}
	}
}

// The clock of the server ran a day ahead during the wrong codes and was set right.
func TestCodePauseWithAClockSetBack(t *testing.T) {
	step, _, secret, _ := twoStepOn(t)
	ahead := stepDay.Add(24 * time.Hour)
	for range freeWrongCodes {
		if _, err := step.Use("000000", true, ahead); !errors.Is(err, ErrCodeWrong) {
			t.Fatal(err)
		}
	}
	now := stepDay.Add(time.Minute)
	if _, err := step.Use(codeAt(secret, now), false, now); RateLimitRemaining(err) != time.Second {
		t.Fatalf("a pause of %v, want a second", RateLimitRemaining(err))
	}
	now = now.Add(2 * time.Second)
	if _, err := step.Use(codeAt(secret, now), false, now); err != nil {
		t.Fatalf("the pause does not end: %v", err)
	}
}

func TestANewPasswordKeepsTheSecondStep(t *testing.T) {
	step, owner, secret, _ := twoStepOn(t)
	if _, err := CreateOrReplaceOwner(step.DB, "", "another-good-password", true); err != nil {
		t.Fatal(err)
	}
	if status, err := step.Status(); err != nil || !status.On {
		t.Fatalf("after create-owner --replace: %+v %v", status, err)
	}
	later := stepDay.Add(time.Hour)
	if _, err := step.Use(codeAt(secret, later), true, later); err != nil {
		t.Fatal(err)
	}
	// The key stays with the old server, so the account that comes from there has none.
	hash, err := HashOwnerPassword(owner.Username, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if err := BringOwner(step.DB, RestoredOwner{Username: "admin", PasswordHash: hash, Replaces: "admin", RequestID: "restore-1"}); err != nil {
		t.Fatal(err)
	}
	if status, err := step.Status(); err != nil || status.On || rowsOf(t, step.DB, "recovery_codes") != 0 {
		t.Fatalf("after a restore of everything: %+v %v", status, err)
	}
}

// 1.5.1 refuses a control state with a migration it does not know, and a rollback must work.
func TestSignInTablesAreNoMigration(t *testing.T) {
	step, _, _, _ := twoStepOn(t)
	var newest int
	if err := step.DB.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&newest); err != nil || newest != 4 {
		t.Fatalf("newest migration %d %v: a release without it cannot open this control state", newest, err)
	}
	if err := EnsureSignIn(step.DB); err != nil {
		t.Fatalf("a second time: %v", err)
	}
	if status, _ := step.Status(); !status.On {
		t.Fatal("the next start turned the second step off")
	}
}

func TestTheAuditLogSaysWhoTurnedItOn(t *testing.T) {
	step, _, _, _ := twoStepOn(t)
	var actor, address, about string
	if err := step.DB.QueryRow(`SELECT actor, client_ip, metadata FROM audit_events WHERE action = 'owner.two_step.on'`).Scan(&actor, &address, &about); err != nil {
		t.Fatal(err)
	}
	if actor != "admin" || address != "203.0.113.7" || about != `{"how":"console"}` {
		t.Fatalf("%s %s %s", actor, address, about)
	}
}
