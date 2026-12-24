package redisadmin

import (
	"crypto/rand"
	"encoding/base64"
	"net/url"
	"strings"
)

const passwordBytes = 24

func GeneratePassword() (string, error) {
	buf := make([]byte, passwordBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// MaskedProjectConnectionURL is the same address with stars for the password.
func MaskedProjectConnectionURL(tls bool, hostport, username string) string {
	return strings.Replace(ProjectConnectionURL(tls, hostport, username, "x"), ":x@", ":********@", 1)
}

// ProjectConnectionURL is what a program needs to connect as a Redis ACL user.
func ProjectConnectionURL(tls bool, hostport, username, password string) string {
	u := url.URL{Scheme: "redis", User: url.UserPassword(username, password), Host: hostport, Path: "/0"}
	if tls {
		u.Scheme = "rediss"
	}
	return u.String()
}
