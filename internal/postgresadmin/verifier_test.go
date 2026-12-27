package postgresadmin

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

const verifierPattern = `SCRAM-SHA-256\$4096:[A-Za-z0-9+/]{22}==\$[A-Za-z0-9+/]{43}=:[A-Za-z0-9+/]{43}=`

// The proof that a client sends has to lead to the stored key (RFC 5802), so the
// verifier lets this password in and no other.
func TestPasswordVerifier(t *testing.T) {
	const password = "Aa0_-Zz9redgres"
	first, err1 := PasswordVerifier(password)
	second, err2 := PasswordVerifier(password)
	if err1 != nil || err2 != nil || first == second || !regexp.MustCompile("^"+verifierPattern+"$").MatchString(first) {
		t.Fatalf("%s and %s: %v %v", first, second, err1, err2)
	}
	fits := func(password string) bool {
		_, rest, _ := strings.Cut(first, ":")
		salt, keys, _ := strings.Cut(rest, "$")
		stored, server, _ := strings.Cut(keys, ":")
		raw, err := base64.StdEncoding.DecodeString(salt)
		if err != nil {
			t.Fatal(err)
		}
		salted, err := pbkdf2.Key(sha256.New, password, raw, 4096, sha256.Size)
		if err != nil {
			t.Fatal(err)
		}
		of := func(text string) []byte {
			mac := hmac.New(sha256.New, salted)
			mac.Write([]byte(text))
			return mac.Sum(nil)
		}
		client := sha256.Sum256(of("Client Key"))
		return base64.StdEncoding.EncodeToString(client[:]) == stored && base64.StdEncoding.EncodeToString(of("Server Key")) == server
	}
	if !fits(password) || fits(password+" ") {
		t.Errorf("the verifier fits the password: %t, another one: %t", fits(password), fits(password+" "))
	}
}
