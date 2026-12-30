package localpeer

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	mine       = "0100007F:9C40 0100007F:18EC 01 00000000:00000000 00:00000000 00000000 998 0 41000 1 0 20 4 30 10 -1"
	mappedMine = "0000000000000000FFFF00000100007F:18EC 0000000000000000FFFF00000100007F:9C40 01 00000000:00000000 00:00000000 00000000 3999999999 0 43999999999 1 0 20 4 30 10 -1"
	none       = "00000000000000000000000000000000"
)

// waits and end are lines of the kernel for port 6380, with the account and the socket's number.
func waits(at, uid string) string {
	far := "00000000:0000"
	if len(at) == len(none) {
		far = none + ":0000"
	}
	return at + ":18EC " + far + " 0A 00000000:00000000 00:00000000 00000000 " + uid + " 0 40000 1 0 100 0 0 10 0"
}

func end(state, uid, inode string) string {
	return "0100007F:18EC 0100007F:9C40 " + state + " 00000000:00000000 00:00000000 00000000 " + uid + " 0 " + inode + " 1 0 20 4 30 10 -1"
}

func kernelSays(t *testing.T, v4, v6 []string) {
	t.Helper()
	dir, before := t.TempDir(), tables
	t.Cleanup(func() { tables = before })
	tables = nil
	for name, lines := range map[string][]string{"tcp": v4, "tcp6": v6} {
		text := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
		for _, line := range lines {
			text += "   7: " + line + "\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tables = []string{filepath.Join(dir, "tcp"), filepath.Join(dir, "tcp6")}
}

// Every way in which the kernel can list a connection to port 6380, and who gets the password.
func TestWhoHoldsTheOtherEnd(t *testing.T) {
	const thief, wait = "thief", "wait"
	for name, tc := range map[string]struct {
		v4, v6 []string
		want   string // empty is yes
	}{
		"the proxy of Docker":                       {v4: []string{waits("0100007F", "0"), mine, end("01", "0", "500")}},
		"Docker without its proxy keeps the port":   {v4: []string{waits("0100007F", "0"), mine}},
		"nobody listens and nobody has it":          {v4: []string{mine}, want: wait},
		"another account took it":                   {v4: []string{waits("0100007F", "3999999999"), mine, end("01", "3999999999", "500")}, want: thief},
		"it listens everywhere":                     {v4: []string{waits("00000000", "3999999999"), mine, end("01", "3999999999", "500")}, want: thief},
		"for both kinds of address":                 {v4: []string{mine}, v6: []string{waits(none, "3999999999"), mappedMine}, want: thief},
		"it has made room for Docker since":         {v4: []string{waits("0100007F", "0"), mine, end("01", "3999999999", "500")}, want: thief},
		"it listens and has not taken it":           {v4: []string{waits("0100007F", "3999999999"), mine, end("01", "0", "0")}, want: thief},
		"the same everywhere":                       {v4: []string{waits("00000000", "3999999999"), mine, end("03", "3999999999", "0")}, want: thief},
		"it listens and the kernel lists no end":    {v4: []string{waits("0100007F", "3999999999"), mine}, want: thief},
		"the same for both kinds of address":        {v4: []string{mine}, v6: []string{waits(none, "3999999999")}, want: thief},
		"Docker has not taken it yet":               {v4: []string{waits("0100007F", "0"), mine, end("01", "0", "0")}, want: wait},
		"nobody waits and nobody has taken it":      {v4: []string{mine, end("01", "0", "0")}, want: wait},
		"it is closed again":                        {v4: []string{mine, end("06", "0", "0")}, want: errClosed.Error()},
		"this end is gone":                          {v4: []string{waits("0100007F", "0")}, want: errClosed.Error()},
		"another account only listens for IPv6":     {v4: []string{waits("0100007F", "0"), mine, end("01", "0", "500")}, v6: []string{waits(none, "3999999999")}},
		"also while Docker has not taken it":        {v4: []string{waits("0100007F", "0"), mine, end("01", "0", "0")}, v6: []string{waits(none, "3999999999")}, want: wait},
		"another account at another address":        {v4: []string{waits("0100007F", "0"), waits("0200007F", "3999999999"), mine}},
		"another connection of this port is no end": {v4: []string{waits("0100007F", "0"), mine, strings.Replace(end("01", "3999999999", "500"), "9C40", "9C41", 1)}},
	} {
		t.Run(name, func(t *testing.T) {
			kernelSays(t, tc.v4, tc.v6)
			seen, err := look(netip.MustParseAddrPort("127.0.0.1:6380"), netip.MustParseAddrPort("127.0.0.1:40000"))
			if err != nil {
				t.Fatal(err)
			}
			where, err := seen.judge(func(uid uint32) bool { return uid == 0 })
			yes := where != unknown
			got := ""
			if other := (OtherAccount{}); errors.As(err, &other) {
				got = thief
				if other.Name != "3999999999" || other.Port != 6380 {
					t.Errorf("names %+v", other)
				}
			} else if err != nil {
				got = err.Error()
			} else if !yes {
				got = wait
			}
			if got != tc.want || yes != (tc.want == "") {
				t.Fatalf("got %q %v, want %q", got, yes, tc.want)
			}
		})
	}
}

// Without a table nobody can tell, and then nothing is sent.
func TestNobodyCanTell(t *testing.T) {
	before := tables
	t.Cleanup(func() { tables = before })
	tables = []string{filepath.Join(t.TempDir(), "tcp")}
	if _, err := look(netip.MustParseAddrPort("127.0.0.1:6380"), netip.MustParseAddrPort("127.0.0.1:40000")); err == nil {
		t.Fatal("no table is no answer")
	}
}
