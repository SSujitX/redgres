package postgresadmin

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
)

// PasswordVerifier is what PostgreSQL keeps of a password (SCRAM-SHA-256). A
// statement gets this and never the password: PostgreSQL writes statements into its
// log when they fail, and pg_stat_statements keeps the text of every CREATE ROLE and
// ALTER ROLE. PostgreSQL recognizes a verifier and stores it as it is.
//
// The password has to be plain ASCII, as the ones that Redgres makes are: any other
// would first have to be brought into the form of RFC 4013.
func PasswordVerifier(password string) (string, error) {
	const rounds = 4096 // what PostgreSQL itself uses
	salt := make([]byte, 16)
	_, _ = rand.Read(salt) // never fails
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	sign := func(key []byte, text string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(text))
		return mac.Sum(nil)
	}
	stored := sha256.Sum256(sign(salted, "Client Key"))
	encode := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, encode(salt), encode(stored[:]), encode(sign(salted, "Server Key"))), nil
}
