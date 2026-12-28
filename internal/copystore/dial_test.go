package copystore

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnlyAddressesOfTheInternetWithoutLeave(t *testing.T) {
	t.Parallel()
	var none Options
	for _, ip := range []string{
		"127.0.0.1", "127.8.9.10", "::1", "0.0.0.0", "::", "::ffff:127.0.0.1", "10.0.0.5", "172.20.1.1", "192.168.1.1", "100.64.0.1", "fd00::1", "fe80::1%eth0",
		"169.254.169.254", "fd00:ec2::254", "100.100.100.200", "168.63.129.16", "169.254.170.2", // where clouds keep the keys of a server
		"64:ff9b::a9fe:a9fe", "2002:7f00:1::", // the same through a translation
		"224.0.0.1", "255.255.255.255", "ff02::1",
	} {
		if none.mayConnect(netip.MustParseAddr(ip)) {
			t.Errorf("%s was let through", ip)
		}
	}
	for _, ip := range []string{"1.1.1.1", "52.219.0.1", "2606:4700::1111", "64:ff9b::101:101", "2002:101:101::1", "172.32.0.1"} {
		if !none.mayConnect(netip.MustParseAddr(ip)) {
			t.Errorf("%s was refused", ip)
		}
	}
	own := Options{Allowed: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}}
	if !own.mayConnect(netip.MustParseAddr("10.0.0.5")) || own.mayConnect(netip.MustParseAddr("10.0.1.5")) || own.mayConnect(netip.MustParseAddr("127.0.0.1")) {
		t.Error("the list of root is not what counts")
	}
}

// A name that leads into the server is refused after it was looked up, so no name can
// hide the address.
func TestANameThatLeadsHereIsRefused(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	conn, err := Options{}.dial(context.Background(), "tcp", net.JoinHostPort("localhost", port))
	if err == nil {
		conn.Close()
		t.Fatal("connected to this server")
	}
	if got := connectionError(err); got.Code != AddressRefused || got.Soon {
		t.Fatalf("got %+v", got)
	}
}

// The public address of this server is no place outside of it. Both ends of such a
// connection have the same address, whatever it is.
func TestAConnectionThatEndsOnThisServer(t *testing.T) {
	t.Parallel()
	ends := func(here, there string) *endsConn {
		return &endsConn{here: net.TCPAddrFromAddrPort(netip.MustParseAddrPort(here)), there: net.TCPAddrFromAddrPort(netip.MustParseAddrPort(there))}
	}
	own := Options{Allowed: []netip.Prefix{netip.MustParsePrefix("203.0.113.5/32")}}
	for name, c := range map[string]struct {
		of   Options
		conn *endsConn
		here bool
	}{
		"its public address":            {Options{}, ends("203.0.113.5:40000", "203.0.113.5:443"), true},
		"the same in IPv6":              {Options{}, ends("[2001:db8::5]:40000", "[2001:db8::5]:22"), true},
		"written in two ways":           {Options{}, ends("203.0.113.5:40000", "[::ffff:203.0.113.5]:443"), true},
		"root allows it":                {own, ends("203.0.113.5:40000", "203.0.113.5:443"), false},
		"another server":                {Options{}, ends("203.0.113.5:40000", "203.0.113.6:443"), false},
		"another server, from a router": {Options{}, ends("10.0.0.5:40000", "203.0.113.5:443"), false},
	} {
		conn, err := c.of.outside(c.conn)
		if refused := err != nil && connectionError(err).Code == AddressRefused; refused != c.here || c.conn.closed != c.here || (conn == nil) != c.here {
			t.Errorf("%s: %v, closed %v", name, err, c.conn.closed)
		}
	}
}

type endsConn struct {
	net.Conn
	here, there net.Addr
	closed      bool
}

func (c *endsConn) LocalAddr() net.Addr  { return c.here }
func (c *endsConn) RemoteAddr() net.Addr { return c.there }
func (c *endsConn) Close() error         { c.closed = true; return nil }

func TestAllowedAddressesOfRoot(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "allowed")
	if list, err := ReadAllowed(path); err != nil || list != nil {
		t.Fatalf("without a file: %v, %v", list, err)
	}
	if err := os.WriteFile(path, []byte("# the storage beside this server\n10.0.0.5\n\n192.168.7.9/24 # office\nfd00::1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := ReadAllowed(path)
	if err != nil || len(list) != 3 || list[0].String() != "10.0.0.5/32" || list[1].String() != "192.168.7.0/24" || list[2].String() != "fd00::1/128" {
		t.Fatalf("%v, %v", list, err)
	}
	if err := os.WriteFile(path, []byte("10.0.0.5\nstorage.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if list, err := ReadAllowed(path); err == nil || list != nil {
		t.Fatalf("a name was taken: %v", list)
	}
}

// Whoever sends a large part over a slow line hears nothing meanwhile, and that is no
// reason to end the connection. When nothing moves at all, it ends.
func TestAConnectionEndsOnlyWhenNothingMoves(t *testing.T) {
	t.Parallel()
	here, there := net.Pipe()
	defer there.Close()
	const still = 200 * time.Millisecond
	conn := moving(here, still)
	defer conn.Close()
	ended := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 1))
		ended <- err
	}()
	go func() { // it takes what comes, slowly
		buffer := make([]byte, 1)
		for range 8 {
			time.Sleep(still / 4)
			if _, err := there.Read(buffer); err != nil {
				return
			}
		}
	}()
	begin := time.Now()
	if _, err := conn.Write(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		if _, err := conn.Write(make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case err := <-ended:
		if took := time.Since(begin); took < 2*still || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("ended after %s with %v", took, err)
		}
	case <-time.After(20 * still):
		t.Fatal("it waits for ever")
	}
}

func TestPlaces(t *testing.T) {
	t.Parallel()
	storage := Place{Kind: KindS3, Address: "https://S3.eu-central-1.amazonaws.com/", Bucket: "shop-backups", Folder: "/redgres/", KeyID: "AKIA1", Secret: "s/e+c", User: "left", HostKey: "left"}.Tidy()
	if storage.Invalid() != "" || storage.Address != "s3.eu-central-1.amazonaws.com" || storage.Folder != "redgres" || storage.User != "" || storage.HostKey != "" {
		t.Fatalf("%q in %+v", storage.Invalid(), storage)
	}
	server := Place{Kind: KindSFTP, Address: "u1234.your-storagebox.de:23", User: "u1234", SignIn: SignInKey, Folder: "/home/backups/", Secret: "typed before"}.Tidy()
	if server.Invalid() != "" || server.Folder != "/home/backups" || server.Secret != "" {
		t.Fatalf("%q in %+v", server.Invalid(), server)
	}
	for name, test := range map[string]struct {
		of     Place
		change func(*Place)
		want   string
	}{
		"no kind":                {storage, func(p *Place) { p.Kind = "ftp" }, "kind"},
		"not encrypted":          {storage, func(p *Place) { p.Address = "http://s3.example.com" }, "address"},
		"a path in the address":  {storage, func(p *Place) { p.Address = "s3.example.com/bucket" }, "address"},
		"somebody in it":         {storage, func(p *Place) { p.Address = "me@s3.example.com" }, "address"},
		"a line in the address":  {server, func(p *Place) { p.Address = "s3.example.com\nx" }, "address"},
		"a port that is none":    {server, func(p *Place) { p.Address = "example.com:99999" }, "address"},
		"no address":             {server, func(p *Place) { p.Address = "" }, "address"},
		"out of the bucket":      {storage, func(p *Place) { p.Folder = "../other" }, "folder"},
		"a folder with nothing":  {server, func(p *Place) { p.Folder = "a//b" }, "folder"},
		"no bucket":              {storage, func(p *Place) { p.Bucket = "" }, "bucket"},
		"a bucket with a slash":  {storage, func(p *Place) { p.Bucket = "a/b" }, "bucket"},
		"no key":                 {storage, func(p *Place) { p.KeyID = "" }, "key_id"},
		"a secret with a space":  {storage, func(p *Place) { p.Secret = "a b" }, "secret"},
		"no user":                {server, func(p *Place) { p.User = "" }, "user"},
		"no way to sign in":      {server, func(p *Place) { p.SignIn = "" }, "sign_in"},
		"no password":            {server, func(p *Place) { p.SignIn = SignInPassword }, "secret"},
		"a host key that is odd": {server, func(p *Place) { p.HostKey = "SHA256:abc" }, "host_key"},
		"a command in the key":   {server, func(p *Place) { p.HostKey = `command="x" ` + testHostKey(t) }, "host_key"},
	} {
		t.Run(name, func(t *testing.T) {
			p := test.of
			test.change(&p)
			if got := p.Tidy().Invalid(); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
	if other := storage; !storage.Same(other) {
		t.Fatal("the same place is another one")
	}
	for name, change := range map[string]func(*Place){
		"address": func(p *Place) { p.Address = "s3.example.com" }, "bucket": func(p *Place) { p.Bucket = "other" },
		"key": func(p *Place) { p.KeyID = "AKIA2" }, "host key": func(p *Place) { p.HostKey = "x" }, "user": func(p *Place) { p.User = "x" },
	} {
		other := storage
		if change(&other); storage.Same(other) {
			t.Errorf("another %s is the same place", name)
		}
	}
}

func testHostKey(t *testing.T) string {
	t.Helper()
	_, public, err := NewKey("test")
	if err != nil {
		t.Fatal(err)
	}
	return public
}

func TestRegions(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]string{
		"s3.eu-central-1.amazonaws.com":             "eu-central-1",
		"shop.s3.ap-south-1.amazonaws.com":          "ap-south-1",
		"s3.dualstack.eu-west-1.amazonaws.com":      "eu-west-1",
		"s3.amazonaws.com":                          "us-east-1",
		"s3.us-west-004.backblazeb2.com":            "us-west-004",
		"s3.eu-central-1.wasabisys.com":             "eu-central-1",
		"fsn1.your-objectstorage.com":               "fsn1",
		"shop.nbg1.your-objectstorage.com":          "nbg1",
		"0123456789abcdef.r2.cloudflarestorage.com": "auto",
		"minio.example.com":                         "us-east-1",
		"192.0.2.7":                                 "us-east-1",
	} {
		if got := regionOf(host); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
}
