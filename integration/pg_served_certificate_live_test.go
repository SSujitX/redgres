package integration

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/tlsops"
)

// TestLiveServedCertificate asks a real PostgreSQL for the certificate that it shows, as
// the page Domain & Network does. The servers of the matrix have none, so there it proves
// that "does not encrypt" is told apart from "does not answer", and that the question
// leaves the server in peace. With REDGRES_TEST_TLS_POSTGRES_PORT it reads a real one.
func TestLiveServedCertificate(t *testing.T) {
	clearInheritedRedgresEnv(t)
	host, port, _, ok := livePostgresEnv(t)
	if !ok {
		t.Skip("REDGRES_TEST_POSTGRES_* not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tlsPort := strings.TrimSpace(os.Getenv("REDGRES_TEST_TLS_POSTGRES_PORT"))
	if tlsPort != port {
		for range 3 {
			if _, err := tlsops.ReadServed(ctx, net.JoinHostPort(host, port), "postgres"); !errors.Is(err, tlsops.ErrNoTLS) {
				t.Fatalf("a PostgreSQL without TLS: %v, want ErrNoTLS", err)
			}
		}
	}
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := silent.Addr().String()
	silent.Close()
	if _, err := tlsops.ReadServed(ctx, closed, "postgres"); err == nil || errors.Is(err, tlsops.ErrNoTLS) {
		t.Fatalf("a closed port: %v, want another error than ErrNoTLS", err)
	}
	if tlsPort == "" {
		return
	}
	served, err := tlsops.ReadServed(ctx, net.JoinHostPort("127.0.0.1", tlsPort), "postgres")
	if err != nil {
		t.Fatalf("a PostgreSQL with TLS: %v", err)
	}
	if !slices.Contains(served.Names, "localhost") || !served.NotAfter.After(time.Now()) || served.NotBefore.After(time.Now()) {
		t.Fatalf("its certificate was read as %+v", served)
	}
}
