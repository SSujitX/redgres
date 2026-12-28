package localpeer

import (
	"net/netip"
	"strings"
	"testing"
)

// Lines as Linux prints them.
const table4 = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:2256 00000000:0000 0A 00000000:00000000 00:00000000 00000000   998        0 31415 1 0000000000000000 100 0 0 10 0
   1: 0100007F:2256 0100007F:9C40 01 00000000:00000000 00:00000000 00000000   998        0 31416 1 0000000000000000 20 4 30 10 -1
   2: 0100007F:9C40 0100007F:2256 01 00000000:00000000 00:00000000 00000000 61840        0 31417 1 0000000000000000 20 4 30 10 -1
   3: 0100007F:9C41 0100007F:2256 01 00000000:00000000 00:00000000 00000000    33        0 31418 1 0000000000000000 20 4 30 10 -1
   4: 0100007F:9C42 0100007F:2256 06 00000000:00000000 03:00000F2B 00000000     0        0 0 3 0000000000000000
   6: 0100007F:9C46 0100007F:2256 05 00000000:00000000 00:00000000 00000000     0        0 0 1 0000000000000000 20 4 30 10 -1
   5: 0100007F:9C43 0100007F:0050 01 00000000:00000000 00:00000000 00000000  1000        0 31419 1 0000000000000000 20 4 30 10 -1
`

const table6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0000000000000000FFFF00000100007F:9C44 0000000000000000FFFF00000100007F:2256 01 00000000:00000000 00:00000000 00000000  1001        0 41417 1 0000000000000000 20 4 30 10 -1
   1: 00000000000000000000000001000000:9C45 00000000000000000000000001000000:2256 01 00000000:00000000 00:00000000 00000000  1002        0 41418 1 0000000000000000 20 4 30 10 -1
`

func TestFind(t *testing.T) {
	for name, tc := range map[string]struct {
		table, peer, here string
		uid               uint32
		ok                bool
	}{
		"the connector":              {table4, "127.0.0.1:40000", "127.0.0.1:8790", 61840, true},
		"a website":                  {table4, "127.0.0.1:40001", "127.0.0.1:8790", 33, true},
		"already closed":             {table4, "127.0.0.1:40002", "127.0.0.1:8790", 0, false},
		"closed after the request":   {table4, "127.0.0.1:40006", "127.0.0.1:8790", 0, false},
		"a connection to elsewhere":  {table4, "127.0.0.1:40003", "127.0.0.1:8790", 0, false},
		"nobody":                     {table4, "127.0.0.1:40009", "127.0.0.1:8790", 0, false},
		"IPv4 in a socket for both":  {table6, "127.0.0.1:40004", "127.0.0.1:8790", 1001, true},
		"IPv6":                       {table6, "[::1]:40005", "[::1]:8790", 1002, true},
		"IPv4 the way Go can say it": {table4, "[::ffff:127.0.0.1]:40001", "[::ffff:127.0.0.1]:8790", 33, true},
		"who listens":                {table4, "127.0.0.1:8790", "0.0.0.0:0", 998, true},
		"no table":                   {"broken\n1 2 3 4 5 6 7 8 9 10\n", "127.0.0.1:40001", "127.0.0.1:8790", 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			uid, ok := find(strings.NewReader(tc.table), netip.MustParseAddrPort(tc.peer), netip.MustParseAddrPort(tc.here))
			if uid != tc.uid || ok != tc.ok {
				t.Fatalf("got %d %v, want %d %v", uid, ok, tc.uid, tc.ok)
			}
		})
	}
}

func TestAccountOfAnotherComputer(t *testing.T) {
	if _, ok := Account(netip.MustParseAddrPort("198.51.100.7:40000"), netip.MustParseAddrPort("203.0.113.5:8989")); ok {
		t.Fatal("a program of another computer has no account here")
	}
}
