package roothelper

import (
	"bufio"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadRequest(t *testing.T) {
	t.Parallel()
	type request struct {
		Op string `json:"op"`
	}
	long := `{"op":"` + strings.Repeat("x", 6000) + `"}`
	for name, test := range map[string]struct {
		line string
		op   string
		ok   bool
	}{
		"one line":            {`{"op":"status"}` + "\n", "status", true},
		"longer than a chunk": {long + "\n", strings.Repeat("x", 6000), true},
		"unknown field":       {`{"op":"status","path":"/etc/shadow"}` + "\n", "", false},
		"two values":          {`{"op":"a"} {"op":"b"}` + "\n", "", false},
		"no end of line":      {`{"op":"status"}`, "", false},
		"not JSON":            {"status\n", "", false},
		"over the limit":      {`{"op":"` + strings.Repeat("x", maxLine) + `"}` + "\n", "", false},
		"endless":             {strings.Repeat("x", 10*maxLine), "", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got request
			err := ReadRequest(bufio.NewReader(strings.NewReader(test.line)), &got)
			if (err == nil) != test.ok {
				t.Fatalf("err = %v, want ok %v", err, test.ok)
			}
			if test.ok && got.Op != test.op {
				t.Fatalf("op = %q", got.Op)
			}
		})
	}
}

func TestReadRequestLeavesTheRest(t *testing.T) {
	t.Parallel()
	r := bufio.NewReader(strings.NewReader("{\"op\":\"attach\"}\nrest"))
	var got struct {
		Op string `json:"op"`
	}
	if err := ReadRequest(r, &got); err != nil {
		t.Fatal(err)
	}
	rest, _ := r.ReadString(0)
	if rest != "rest" {
		t.Fatalf("rest = %q", rest)
	}
}

func TestDialWithoutHelper(t *testing.T) {
	t.Parallel()
	_, err := Dial(context.Background(), filepath.Join(t.TempDir(), "none.sock"))
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}
