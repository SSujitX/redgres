package auth

import (
	"encoding/base32"
	"net/url"
	"testing"
	"time"
)

// The key of the tables in RFC 4226 and RFC 6238.
var rfcSecret = []byte("12345678901234567890")

// RFC 6238, appendix B, the rows for SHA-1. The table has eight digits, and six
// digits are the last six of them.
func TestTOTPVectorsOfRFC6238(t *testing.T) {
	for at, eight := range map[int64]string{
		59:          "94287082",
		1111111109:  "07081804",
		1111111111:  "14050471",
		1234567890:  "89005924",
		2000000000:  "69279037",
		20000000000: "65353130",
	} {
		if got, want := totpCode(rfcSecret, totpStep(time.Unix(at, 0))), eight[2:]; got != want {
			t.Errorf("at %d: got %s, want %s", at, got, want)
		}
	}
}

// RFC 4226, appendix D: the same with a counter in place of the time.
func TestTOTPVectorsOfRFC4226(t *testing.T) {
	for step, want := range []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"} {
		if got := totpCode(rfcSecret, int64(step)); got != want {
			t.Errorf("counter %d: got %s, want %s", step, got, want)
		}
	}
}

func TestTOTPToleranceAndOnce(t *testing.T) {
	now := time.Unix(1_800_000_010, 0)
	step := totpStep(now)
	for off, want := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
		if got, ok := matchTOTP(rfcSecret, totpCode(rfcSecret, step+off), 0, now); ok != want || ok && got != step+off {
			t.Errorf("a code %d steps away: %v %v, want %v", off, got, ok, want)
		}
	}
	// The code that was used, and every one before it, open nothing any more.
	for off, want := range map[int64]bool{-1: false, 0: false, 1: true} {
		if _, ok := matchTOTP(rfcSecret, totpCode(rfcSecret, step+off), step, now); ok != want {
			t.Errorf("after the code of now was used, the one %d steps away: %v, want %v", off, ok, want)
		}
	}
	if _, ok := matchTOTP(rfcSecret, "", 0, now); ok {
		t.Error("an empty code opens")
	}
}

func TestTOTPAddress(t *testing.T) {
	address, err := url.Parse(TOTPAddress(rfcSecret, "sam one", "console.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if address.Scheme != "otpauth" || address.Host != "totp" || address.Path != "/Redgres:sam one@console.example.com" {
		t.Errorf("got %s", address)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(address.Query().Get("secret"))
	if err != nil || string(secret) != string(rfcSecret) || address.Query().Get("issuer") != "Redgres" {
		t.Errorf("got %s (%v)", address.RawQuery, err)
	}
}

func TestPlainCode(t *testing.T) {
	for typed, want := range map[string]string{" 123 456 ": "123456", "ABCD-efgh": "abcdefgh", "12\u00a03456": "123456"} {
		if got := plainCode(typed); got != want {
			t.Errorf("%q: got %q, want %q", typed, got, want)
		}
	}
	for code, want := range map[string]bool{"123456": true, "12345": false, "12345a": false, "": false, "1234567": false} {
		if looksLikeTOTP(code) != want {
			t.Errorf("%q: want %v", code, want)
		}
	}
}
