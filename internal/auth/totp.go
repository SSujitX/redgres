package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// The second step at sign-in is TOTP (RFC 6238) in the one form that every
// authenticator app knows: SHA-1, six digits, a new code every 30 seconds.
const (
	totpSecretBytes = 20 // as long as the hash, as RFC 4226 recommends
	totpPeriod      = 30
	totpDigits      = 6
	totpModulus     = 1_000_000
	totpTolerance   = 1 // steps before and after, for clocks that differ and codes typed late
	totpIssuer      = "Redgres"
)

var totpText = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret makes the key that the app on the phone and the server share.
func NewTOTPSecret() ([]byte, error) {
	secret := make([]byte, totpSecretBytes)
	_, err := rand.Read(secret)
	return secret, err
}

// TOTPText is the key as an app takes it when it is typed.
func TOTPText(secret []byte) string { return totpText.EncodeToString(secret) }

// TOTPAddress is what the QR code says. The name of the server tells two of them apart in the app.
func TOTPAddress(secret []byte, username, server string) string {
	account := username
	if server != "" {
		account += "@" + server
	}
	query := url.Values{"secret": {TOTPText(secret)}, "issuer": {totpIssuer}}
	return "otpauth://totp/" + url.PathEscape(totpIssuer+":"+account) + "?" + query.Encode()
}

func totpStep(now time.Time) int64 { return now.Unix() / totpPeriod }

func totpCode(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	number := binary.BigEndian.Uint32(sum[at:at+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, number%totpModulus)
}

// matchTOTP returns the step that a code belongs to. Steps up to used have had
// their code already, and a code opens once only.
func matchTOTP(secret []byte, code string, used int64, now time.Time) (int64, bool) {
	var found int64
	for step := totpStep(now) - totpTolerance; step <= totpStep(now)+totpTolerance; step++ {
		same := subtle.ConstantTimeCompare([]byte(totpCode(secret, step)), []byte(code)) == 1
		if same && step > used {
			found = step
		}
	}
	return found, found != 0
}

// plainCode takes away what people type or paste between the characters of a code.
func plainCode(code string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ' || r == '-' || r == '\u00a0' || r == '\t' || r == '\n' || r == '\r':
			return -1
		case 'A' <= r && r <= 'Z':
			return r + 'a' - 'A'
		}
		return r
	}, code)
}

func looksLikeTOTP(code string) bool {
	return len(code) == totpDigits && strings.Trim(code, "0123456789") == ""
}
