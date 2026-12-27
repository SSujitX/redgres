package carejob

import (
	"context"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

// The job looks by itself after an update of Redgres. When the owner asks for
// something meanwhile, that look ends early, and what it did not ask any more must
// not count as what the server is like.
func TestALookThatWasCutOffSaysNothing(t *testing.T) {
	s, _ := looked(t)
	s.sys.old = []string{"/system.slice/postgresql@18-main.service"}
	s.do(servercare.Request{Action: servercare.Check})
	good := s.lastState()
	if len(good.Services) == 0 || len(good.RestartNeeded) == 0 {
		t.Fatalf("the server of this test: %v %v", good.Services, good.RestartNeeded)
	}
	// As with a real program: one that is started with a context that has ended does not run.
	program := s.sys.program
	s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return program(ctx, out, line)
	}
	s.sys.files[currentDir+"/VERSION"] = "9.9.9\n"
	var once atomic.Bool
	s.pkgs.offer = func([]string) ([]servercare.Package, int64, error) {
		if once.CompareAndSwap(false, true) {
			s.ask(servercare.Request{Action: servercare.ExtensionOff, Extension: "citext", Database: shop})
			time.Sleep(200 * time.Millisecond) // the job looks for a request meanwhile
		}
		return nil, 0, errNotOffered
	}
	for range 2 {
		if err := s.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if now := s.lastState(); !slices.Equal(now.Services, good.Services) || !slices.Equal(now.RestartNeeded, good.RestartNeeded) {
			t.Errorf("services %v, restarts %v; before they were %v and %v", now.Services, now.RestartNeeded, good.Services, good.RestartNeeded)
		}
	}
	if !once.Load() {
		t.Error("no extension was asked about")
	}
}
