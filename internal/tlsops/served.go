package tlsops

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"
)

// ErrNoTLS means that the server answered and does not encrypt.
var ErrNoTLS = errors.New("the server does not offer TLS")

// servedTimeout bounds one look at a port of this server.
const servedTimeout = 5 * time.Second

// Served is the certificate that a port really shows, which is not always the one that
// lies on the disk.
type Served struct {
	NotBefore time.Time
	NotAfter  time.Time
	Names     []string
}

// ReadServed asks a port for its certificate. startTLS is "postgres" for PostgreSQL and
// PgBouncer, which begin without TLS, and "" for a port that speaks TLS at once. It
// checks no signature: what is wrong with the certificate is for the caller to say, and
// nothing is sent that would need a trusted other side.
func ReadServed(ctx context.Context, address, startTLS string) (Served, error) {
	if startTLS != "" && startTLS != "postgres" {
		return Served{}, fmt.Errorf("unknown way to start TLS: %q", startTLS)
	}
	ctx, cancel := context.WithTimeout(ctx, servedTimeout)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", address)
	if err != nil {
		return Served{}, err
	}
	defer conn.Close()
	// The handshake heeds the context by itself, the question before it does not.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if startTLS == "postgres" {
		if err := askPostgresForTLS(conn); err != nil {
			return Served{}, err
		}
	}
	client := tls.Client(conn, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	if err := client.HandshakeContext(ctx); err != nil {
		return Served{}, err
	}
	leaf := client.ConnectionState().PeerCertificates[0] // a server without one fails the handshake
	names := make([]string, 0, len(leaf.DNSNames))
	for _, name := range leaf.DNSNames {
		names = append(names, strings.ToLower(name))
	}
	return Served{NotBefore: leaf.NotBefore.UTC(), NotAfter: leaf.NotAfter.UTC(), Names: names}, nil
}

// askPostgresForTLS sends the SSLRequest of the PostgreSQL protocol, a message of eight
// bytes. The answer is one byte.
func askPostgresForTLS(conn net.Conn) error {
	if _, err := conn.Write([]byte{0, 0, 0, 8, 0x04, 0xd2, 0x16, 0x2f}); err != nil {
		return err
	}
	answer := make([]byte, 1)
	if _, err := io.ReadFull(conn, answer); err != nil {
		return err
	}
	switch answer[0] {
	case 'S':
		return nil
	case 'N':
		return ErrNoTLS
	}
	return errors.New("the port does not speak the PostgreSQL protocol")
}

// Covers reports whether the certificate is made for the name.
func (s Served) Covers(name string) bool {
	return name != "" && slices.Contains(s.Names, strings.ToLower(name))
}

// EndsSoon reports whether the certificate should have been renewed long ago. certbot
// renews when a third of the lifetime is left, older ones at 30 days. The limit is 21
// days for a certificate of 90 days, and as much less for one that is made for less:
// Let's Encrypt goes down to 64 days in February 2027 and to 45 a year later.
func (s Served) EndsSoon(now time.Time) bool {
	life := s.NotAfter.Sub(s.NotBefore)
	return s.NotAfter.Sub(now) <= min(life, 90*24*time.Hour)*21/90
}
