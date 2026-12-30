package toolgate

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// The container of Redis Insight owns the folder of its socket, and can put a link there.
func TestSocketOfAToolLeadsToNoOther(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	private, link := filepath.Join(dir, "p.sock"), filepath.Join(dir, "h.sock")
	listener, err := net.Listen("unix", private)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	conn, err := dialSocket(context.Background(), private)
	if err != nil {
		t.Fatalf("the socket itself: %v", err)
	}
	_ = conn.Close()
	if conn, err := dialSocket(context.Background(), link); err == nil {
		_ = conn.Close()
		t.Error("a link was followed")
	}
}
