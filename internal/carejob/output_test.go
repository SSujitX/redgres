package carejob

import (
	"fmt"
	"strings"
	"testing"
)

func TestOutput(t *testing.T) {
	m := &memory{}
	o := &output{file: m}
	for _, part := range []string{
		"Get:1 http://bob:hun", "ter2@mirror.example/ubuntu noble InRelease\n",
		"10%\r50%\r100%\n", "windows\r\n", "\x1b[31mred\x1b[0m \x1b]0;title\x07x\x07\xff\n", "\n\n",
		"GET https://x.example/a?key=abc&b=1 now\n", "requirepass hunter2\n", "tunnel token: abc\n", "end",
	} {
		if n, err := o.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatal(n, err)
		}
	}
	_ = o.Close()
	want := "Get:1 http://[hidden]@mirror.example/ubuntu noble InRelease\n100%\nwindows\nred x\nGET https://x.example/a?[hidden] now\n[hidden]\n[hidden]\nend\n"
	if string(m.body) != want {
		t.Errorf("%q", m.body)
	}
}

func TestOutputKeepsTheEnd(t *testing.T) {
	m := &memory{}
	o := &output{file: m}
	for i := range 20000 {
		fmt.Fprintf(o, "line %d %s\n", i, strings.Repeat("x", 80))
		if len(m.body) > 2*keptOutput {
			t.Fatalf("%d bytes", len(m.body))
		}
	}
	fmt.Fprintln(o, strings.Repeat("y", 10*maxLine))
	_ = o.Close()
	lines := strings.Split(strings.TrimSpace(string(m.body)), "\n")
	if len(m.body) < keptOutput || !strings.HasPrefix(lines[0], "line ") || !strings.HasPrefix(lines[len(lines)-2], "line 19999 ") {
		t.Errorf("%d bytes from %q", len(m.body), lines[0])
	}
	if last := lines[len(lines)-1]; len(last) > maxLine+10 {
		t.Errorf("a line of %d bytes", len(last))
	}
}

func TestSaidIsBounded(t *testing.T) {
	s := &said{}
	chunk := make([]byte, 1<<20)
	for range 20 {
		if n, err := s.Write(chunk); n != len(chunk) || err != nil {
			t.Fatal(n, err)
		}
	}
	if s.Len() != maxSaid || !s.cut {
		t.Error(s.Len(), s.cut)
	}
}
