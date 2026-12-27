package tlsops

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"testing"
	"time"
)

const day = 24 * time.Hour

func testCertificate(t *testing.T, notBefore, notAfter time.Time, names ...string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: notBefore, NotAfter: notAfter, DNSNames: names}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// listen answers one connection after the other.
func listen(t *testing.T, answer func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); answer(conn) }()
		}
	}()
	return ln.Addr().String()
}

func TestReadServedAsksLikeAClientOfPostgres(t *testing.T) {
	from, until := time.Now().Add(-10*day).UTC().Truncate(time.Second), time.Now().Add(80*day).UTC().Truncate(time.Second)
	cert := testCertificate(t, from, until, "DB.example.com", "rs.example.com")
	asked := make(chan []byte, 1)
	address := listen(t, func(conn net.Conn) {
		request := make([]byte, 8)
		if _, err := io.ReadFull(conn, request); err != nil {
			return
		}
		asked <- request
		conn.Write([]byte("S"))
		tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}}).Handshake()
	})
	served, err := ReadServed(t.Context(), address, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(<-asked); got != "\x00\x00\x00\x08\x04\xd2\x16\x2f" {
		t.Fatalf("request = %x", got)
	}
	if !served.NotAfter.Equal(until) || !served.NotBefore.Equal(from) {
		t.Fatalf("from %s until %s", served.NotBefore, served.NotAfter)
	}
	if !served.Covers("db.example.com") || !served.Covers("RS.example.com") || served.Covers("example.com") || served.Covers("") {
		t.Fatalf("names = %v", served.Names)
	}
}

func TestReadServedWithoutStartTLS(t *testing.T) {
	cert := testCertificate(t, time.Now(), time.Now().Add(day), "rs.example.com")
	address := listen(t, func(conn net.Conn) {
		tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}}).Handshake()
	})
	served, err := ReadServed(t.Context(), address, "")
	if err != nil || !served.Covers("rs.example.com") {
		t.Fatalf("%v %v", served, err)
	}
}

func TestReadServedRefusals(t *testing.T) {
	say := func(text string) string {
		return listen(t, func(conn net.Conn) {
			io.ReadFull(conn, make([]byte, 8))
			conn.Write([]byte(text))
		})
	}
	if _, err := ReadServed(t.Context(), say("N"), "postgres"); !errors.Is(err, ErrNoTLS) {
		t.Fatalf("no TLS: %v", err)
	}
	if _, err := ReadServed(t.Context(), say("HTTP/1.1 400"), "postgres"); err == nil || errors.Is(err, ErrNoTLS) {
		t.Fatalf("another protocol: %v", err)
	}
	if _, err := ReadServed(t.Context(), say("S and no TLS"), "postgres"); err == nil {
		t.Fatal("a broken handshake is no answer")
	}
	if _, err := ReadServed(t.Context(), say("S"), "smtp"); err == nil {
		t.Fatal("an unknown way to start is refused")
	}
	silent := listen(t, func(conn net.Conn) { io.Copy(io.Discard, conn) })
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := ReadServed(ctx, silent, "postgres"); err == nil || time.Since(began) > 3*time.Second {
		t.Fatalf("a silent port: %v after %s", err, time.Since(began))
	}
}

func TestEndsSoonIsAShareOfAShortLife(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		life, left time.Duration
		soon       bool
	}{
		{90 * day, 30 * day, false},
		{90 * day, 22 * day, false},
		{90 * day, 21 * day, true},
		{90 * day, -day, true},
		// certbot renews these when 21 and 15 days are left.
		{64 * day, 20 * day, false},
		{64 * day, 14 * day, true},
		{45 * day, 14 * day, false},
		{45 * day, 10 * day, true},
		// One of another authority, for a year.
		{365 * day, 22 * day, false},
		{365 * day, 21 * day, true},
	} {
		served := Served{NotBefore: now.Add(c.left - c.life), NotAfter: now.Add(c.left)}
		if served.EndsSoon(now) != c.soon {
			t.Errorf("life %s, left %s: soon = %v", c.life, c.left, !c.soon)
		}
	}
}
