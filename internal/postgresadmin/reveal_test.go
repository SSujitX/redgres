package postgresadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5/pgconn"
)

type python49Fixtures struct {
	SessionSecret    string `json:"session_secret"`
	DerivedFernetKey string `json:"derived_fernet_key"`
	ASCII            struct {
		Plaintext string `json:"plaintext"`
		Token     string `json:"token"`
	} `json:"ascii"`
	TamperedCiphertext string `json:"tampered_ciphertext"`
}

func loadPython49(t *testing.T) python49Fixtures {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "secrets", "testdata", "python49.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx python49Fixtures
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.ASCII.Plaintext == "" || fx.ASCII.Token == "" || fx.SessionSecret == "" {
		t.Fatal("python49 fixture missing ASCII canary")
	}
	return fx
}

func revealCatalog(t *testing.T, fx python49Fixtures) *MemoryCatalog {
	t.Helper()
	return &MemoryCatalog{
		Rows: []CatalogRow{projectRow("project_a", "project_a_role")},
		Ciphertexts: map[string]string{
			"project_a_role": fx.ASCII.Token,
		},
	}
}

func revealService(t *testing.T, cat *MemoryCatalog, fx python49Fixtures) *Service {
	t.Helper()
	svc := NewService(cat, NewPolicy(config.Config{
		PostgresDatabase: "postgres",
		PostgresUser:     "redgres_console",
	}))
	svc.vaultKey = secrets.DeriveVaultKey(fx.SessionSecret)
	return svc
}

func TestServiceRevealDecryptsPython49ASCII(t *testing.T) {
	fx := loadPython49(t)
	cat := revealCatalog(t, fx)
	svc := revealService(t, cat, fx)
	got, err := svc.Reveal(context.Background(), "project_a")
	if err != nil {
		t.Fatal(err)
	}
	if got.Database != "project_a" || got.Owner != "project_a_role" {
		t.Fatalf("identity = %#v", got)
	}
	if got.Password != fx.ASCII.Plaintext {
		t.Fatalf("password mismatch")
	}
	if len(cat.EncryptedPasswordCalls) != 1 || cat.EncryptedPasswordCalls[0] != "project_a_role" {
		t.Fatalf("SELECT calls = %#v", cat.EncryptedPasswordCalls)
	}
}

func TestServiceRevealNeverShowsAnotherPassword(t *testing.T) {
	fx := loadPython49(t)
	for foreign, way := range map[bool]string{false: "Rotate the password", true: "Redgres has no rights on this user"} {
		cat := revealCatalog(t, fx)
		cat.Password, cat.Rows[0].OwnerForeign = "changed by hand", foreign
		got, err := revealService(t, cat, fx).Reveal(context.Background(), "project_a")
		var refused LoginRefused
		if !errors.As(err, &refused) || !strings.Contains(refused.Message, "no longer the one that PostgreSQL has") || !strings.Contains(refused.Message, way) {
			t.Fatalf("err = %v", err)
		}
		if got.Password != "" || strings.Contains(err.Error(), fx.ASCII.Plaintext) {
			t.Fatal("the old password is shown")
		}
	}
}

func TestServiceRevealNamesAnEndDate(t *testing.T) {
	fx := loadPython49(t)
	cat := revealCatalog(t, fx)
	cat.TryPasswordErr = errPasswordEnded
	_, err := revealService(t, cat, fx).Reveal(context.Background(), "project_a")
	var refused LoginRefused
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, "VALID UNTIL") || strings.Contains(refused.Message, "Rotate") {
		t.Fatalf("err = %v", err)
	}
}

// PostgreSQL may be full, or let everybody in without a password. Then the saved one is
// shown, and the answer says that nobody looked.
func TestServiceRevealSaysWhenItCouldNotCheck(t *testing.T) {
	fx := loadPython49(t)
	for given, want := range map[error]bool{nil: false, ErrUnavailable: true, Unavailable{Reason: ReasonTooManyConnections}: true} {
		cat := revealCatalog(t, fx)
		cat.TryPasswordErr = given
		got, err := revealService(t, cat, fx).Reveal(context.Background(), "project_a")
		if err != nil || got.Password != fx.ASCII.Plaintext || got.Unchecked != want {
			t.Fatalf("%v: unchecked = %v, err = %v", given, got.Unchecked, err)
		}
	}
}

// rotatingCatalog changes the password between the look into the vault and the sign-in.
type rotatingCatalog struct {
	*MemoryCatalog
	next []string
}

func (c *rotatingCatalog) TryPassword(ctx context.Context, login ProjectLogin) error {
	if len(c.next) > 0 {
		c.Ciphertexts[login.Role], c.Password, c.next = c.next[0], "new", c.next[1:]
	}
	return c.MemoryCatalog.TryPassword(ctx, login)
}

func TestServiceRevealDuringARotationShowsTheNewPassword(t *testing.T) {
	fx := loadPython49(t)
	key := secrets.DeriveVaultKey(fx.SessionSecret)
	token, err := secrets.Encrypt(key, []byte("new"))
	if err != nil {
		t.Fatal(err)
	}
	cat := &rotatingCatalog{MemoryCatalog: revealCatalog(t, fx), next: []string{token}}
	got, err := NewServiceWithVaultKey(cat, NewPolicy(config.Config{}), key).Reveal(context.Background(), "project_a")
	if err != nil || got.Password != "new" || got.Unchecked {
		t.Fatalf("err = %v, unchecked = %v", err, got.Unchecked)
	}
}

func TestPasswordAnswer(t *testing.T) {
	for _, test := range []struct {
		err  error
		want error
	}{
		{&pgconn.PgError{Code: "28P01", Routine: "auth_failed"}, errPasswordRefused},
		{fmt.Errorf("connect: %w", &pgconn.PgError{Code: "28P01"}), errPasswordRefused},
		{&pgconn.PgError{Code: "53300", Routine: roleLimitRoutine}, nil},
		{&pgconn.PgError{Code: "28000", Routine: roleLimitRoutine}, nil},
		{&pgconn.PgError{Code: "42501", Routine: databaseLimitRoutine}, nil},
		{errors.New("canary: server did not complete authentication"), ErrUnavailable},
	} {
		if got := passwordAnswer(test.err); got != test.want {
			t.Errorf("%v = %v", test.err, got)
		}
	}
	for _, code := range []string{"28000", "53300", "57P03"} {
		if got := passwordAnswer(&pgconn.PgError{Code: code, Routine: "ClientAuthentication"}); got == nil || got == errPasswordRefused {
			t.Errorf("%s = %v", code, got)
		}
	}
}

func TestServiceRevealMissingRowIsNotFoundWithoutDecrypt(t *testing.T) {
	fx := loadPython49(t)
	cat := &MemoryCatalog{
		Rows:        []CatalogRow{projectRow("project_a", "project_a_role")},
		Ciphertexts: map[string]string{},
	}
	svc := revealService(t, cat, fx)
	_, err := svc.Reveal(context.Background(), "project_a")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if len(cat.EncryptedPasswordCalls) != 1 {
		t.Fatalf("must SELECT before 404: %#v", cat.EncryptedPasswordCalls)
	}
}

func TestServiceRevealVaultUnavailableIsUnavailable(t *testing.T) {
	fx := loadPython49(t)
	cat := &MemoryCatalog{
		Rows:          []CatalogRow{projectRow("project_a", "project_a_role")},
		CiphertextErr: ErrVaultUnavailable,
	}
	svc := revealService(t, cat, fx)
	_, err := svc.Reveal(context.Background(), "project_a")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if errors.Is(err, ErrNotFound) {
		t.Fatal("vault unavailable must not be 404")
	}
}

// The saved password needs a connection of its own, and the reason why there is none has to reach the page.
func TestServiceRevealKeepsTheReason(t *testing.T) {
	fx := loadPython49(t)
	for _, want := range []Unavailable{
		{Reason: ReasonTooManyConnections, Message: serverFullMessage(100), Limit: 100},
		{Reason: ReasonStarting, Message: startingMessage},
		{Reason: ReasonPermissionDenied, Message: vaultClosedMessage},
	} {
		cat := revealCatalog(t, fx)
		cat.CiphertextErr = want
		if _, err := revealService(t, cat, fx).Reveal(context.Background(), "project_a"); err != want {
			t.Fatalf("err = %v, want %v", err, want)
		}
	}
}

func TestServiceRevealUnsetKeyIsUnavailable(t *testing.T) {
	fx := loadPython49(t)
	cat := revealCatalog(t, fx)
	svc := NewService(cat, NewPolicy(config.Config{}))
	_, err := svc.Reveal(context.Background(), "project_a")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if len(cat.EncryptedPasswordCalls) != 1 {
		t.Fatalf("must SELECT before key check: %#v", cat.EncryptedPasswordCalls)
	}
}

func TestServiceRevealInvalidTokenIsUnavailable(t *testing.T) {
	fx := loadPython49(t)
	cat := &MemoryCatalog{
		Rows: []CatalogRow{projectRow("project_a", "project_a_role")},
		Ciphertexts: map[string]string{
			"project_a_role": fx.TamperedCiphertext,
		},
	}
	svc := revealService(t, cat, fx)
	_, err := svc.Reveal(context.Background(), "project_a")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if err != nil && (strings.Contains(err.Error(), fx.ASCII.Plaintext) || strings.Contains(err.Error(), fx.TamperedCiphertext) || strings.Contains(err.Error(), fx.SessionSecret)) {
		t.Fatalf("leaked canary: %v", err)
	}
}

func TestServiceRevealCanaryAbsentFromErrors(t *testing.T) {
	fx := loadPython49(t)
	canary := "postgresql://canary-secret@10.0.0.1/db"
	cat := &MemoryCatalog{
		Rows:          []CatalogRow{projectRow("project_a", "project_a_role")},
		CiphertextErr: errors.New(canary),
	}
	svc := revealService(t, cat, fx)
	_, err := svc.Reveal(context.Background(), "project_a")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if err != nil && (strings.Contains(err.Error(), "canary-secret") || strings.Contains(err.Error(), canary) || strings.Contains(err.Error(), fx.ASCII.Token) || strings.Contains(err.Error(), fx.ASCII.Plaintext)) {
		t.Fatalf("leaked canary: %v", err)
	}
}

func TestServiceRevealEmptyOwnerIsNotFoundWithoutSelect(t *testing.T) {
	fx := loadPython49(t)
	cat := &MemoryCatalog{
		Rows: []CatalogRow{projectRow("project_a", "")},
		Ciphertexts: map[string]string{
			"": fx.ASCII.Token,
		},
	}
	svc := revealService(t, cat, fx)
	_, err := svc.Reveal(context.Background(), "project_a")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if len(cat.EncryptedPasswordCalls) != 0 {
		t.Fatalf("empty owner must not SELECT: %#v", cat.EncryptedPasswordCalls)
	}
}

func TestServiceRevealProtectedNeverSelects(t *testing.T) {
	fx := loadPython49(t)
	cat := &MemoryCatalog{
		Rows: []CatalogRow{
			projectRow("project_a", "project_a_role"),
			{Name: "postgres", Owner: "postgres", AllowConn: true},
		},
		Ciphertexts: map[string]string{
			"postgres":       fx.ASCII.Token,
			"project_a_role": fx.ASCII.Token,
		},
	}
	svc := revealService(t, cat, fx)
	for _, name := range []string{"postgres", "template0", "template1", "database_console_vault", "missing_db"} {
		_, err := svc.Reveal(context.Background(), name)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(cat.EncryptedPasswordCalls) != 0 {
		t.Fatalf("protected must not SELECT: %#v", cat.EncryptedPasswordCalls)
	}
}

func TestServiceConnectionDoesNotSelectCiphertext(t *testing.T) {
	fx := loadPython49(t)
	cat := revealCatalog(t, fx)
	cat.SavedRoles = []string{"project_a_role"}
	svc := revealService(t, cat, fx)
	got, err := svc.Connection(context.Background(), "project_a")
	if err != nil {
		t.Fatal(err)
	}
	if got.SavedCredential.Status != "present" {
		t.Fatalf("credential = %#v", got.SavedCredential)
	}
	if len(cat.EncryptedPasswordCalls) != 0 {
		t.Fatalf("GET connection must not SELECT ciphertext: %#v", cat.EncryptedPasswordCalls)
	}
}

func TestEncryptedPasswordSQLSelectsCiphertextOnly(t *testing.T) {
	blob := strings.ToLower(encryptedPasswordSQL)
	if blob != "select encrypted_password from public.project_credentials where role_name = $1" {
		t.Fatalf("sql = %s", encryptedPasswordSQL)
	}
	if strings.Contains(blob, "updated_at") {
		t.Fatal("must not select updated_at")
	}
	if strings.Contains(strings.ToLower(savedRoleNamesSQL), "encrypted_password") {
		t.Fatal("existence SQL must stay ciphertext-free")
	}
}

func TestPoolCatalogEncryptedPasswordNilPoolIsUnavailable(t *testing.T) {
	var c PoolCatalog
	_, err := c.EncryptedPassword(context.Background(), "project_a_role")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if errors.Is(err, ErrVaultUnavailable) {
		t.Fatal("reveal vault failure must be ErrUnavailable, not GET not_available")
	}
}
