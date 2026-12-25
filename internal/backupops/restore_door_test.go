package backupops

import (
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func firstMessage(version uint32, pairs ...string) string {
	body := strings.Join(pairs, "\x00") + "\x00\x00"
	message := binary.BigEndian.AppendUint32(nil, uint32(len(body)+8))
	return string(binary.BigEndian.AppendUint32(message, version)) + body
}

func TestDoorLetsOnlyOneLoginIntoOneDatabase(t *testing.T) {
	const three = 3 << 16
	d := &door{user: "redgres_restore_0a1b2c3d", database: "redgres_restore_0a1b2c3d"}
	for name, tc := range map[string]struct {
		message string
		ok      bool
	}{
		"the login of the restore":       {firstMessage(three, "user", d.user, "database", d.database, "options", "-c role=none"), true},
		"another login":                  {firstMessage(three, "user", "postgres", "database", d.database), false},
		"another database":               {firstMessage(three, "user", d.user, "database", "postgres"), false},
		"no database, which is the name": {firstMessage(three, "user", d.user), false},
		"a name that is given twice":     {firstMessage(three, "user", d.user, "database", d.database, "database", "postgres"), false},
		"a replication":                  {firstMessage(three, "user", d.user, "database", d.database, "replication", "database"), false},
		"a request to cancel":            {firstMessage(1234<<16|5678, "user", d.user, "database", d.database), false},
		"TLS":                            {"\x00\x00\x00\x08\x04\xd2\x16\x2f", false},
		"too long":                       {"\x7f\x00\x00\x00\x00\x03\x00\x00", false},
		"cut off":                        {firstMessage(three, "user", d.user, "database", d.database)[:30], false},
	} {
		got, err := d.startup(strings.NewReader(tc.message))
		if (err == nil) != tc.ok || tc.ok && string(got) != tc.message {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestClosedDoorEndsWhatPassesThroughIt(t *testing.T) {
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() { // sends back what comes
		conn, err := server.Accept()
		if err == nil {
			_, _ = io.Copy(conn, conn)
		}
	}()
	d, err := openDoor(filepath.Join(t.TempDir(), "door"), server.Addr().String(), "a", "b")
	if err != nil {
		t.Skipf("no socket files here: %v", err)
	}
	conn, err := net.Dial("unix", d.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	message := firstMessage(3<<16, "user", "a", "database", "b")
	if _, err := io.WriteString(conn, message+"hello"); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(message)+5)
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != message+"hello" {
		t.Fatalf("got %q, %v", got, err)
	}
	d.close()
	if n, err := conn.Read(got); err == nil {
		t.Fatalf("read %d bytes through a closed door", n)
	}
}
