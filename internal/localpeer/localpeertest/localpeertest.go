// Package localpeertest plays a program of another account of this server that took the port
// of a service. Only tests use it.
package localpeertest

import (
	"net"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Account is the one that the program runs as.
const Account = "nobody"

// As runs do as a program of that account opens and takes connections. Only root can.
func As(t testing.TB, do func()) {
	t.Helper()
	if err := as(number(t), do); err != nil {
		t.Fatal(err)
	}
}

func number(t testing.TB) int {
	t.Helper()
	account, err := user.Lookup(Account)
	if os.Geteuid() != 0 || err != nil {
		t.Skip("only root can be two accounts, on Linux")
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		t.Fatal(err)
	}
	return uid
}

func as(uid int, do func()) error {
	done := make(chan error)
	go func() {
		// The kernel gives a socket to the account that the thread has for files. The thread is
		// never unlocked, so no other goroutine gets this account.
		runtime.LockOSThread()
		err := setAccount(uid)
		if err == nil {
			do()
		}
		done <- err
	}()
	return <-done
}

// Taker has a port, takes every connection and counts what it is sent. It answers each
// message with Say.
type Taker struct {
	Addr string
	Say  []byte

	listener net.Listener
	gone     sync.WaitGroup
	callers  atomic.Int64
	bytes    atomic.Int64
}

// Take opens a port of this server as another account, until the test or Leave ends it.
func Take(t testing.TB, say string) *Taker {
	t.Helper()
	uid, l := number(t), &Taker{Say: []byte(say)}
	ready := make(chan error, 2)
	l.gone.Go(func() {
		ready <- as(uid, func() {
			var err error
			l.listener, err = net.Listen("tcp4", "127.0.0.1:0")
			ready <- err
			if err == nil {
				l.serve()
			}
		})
	})
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	l.Addr = l.listener.Addr().String()
	t.Cleanup(func() { l.Leave() })
	return l
}

func (l *Taker) serve() {
	for {
		conn, err := l.listener.Accept()
		if err != nil {
			return
		}
		l.callers.Add(1)
		l.gone.Go(func() {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			buffer := make([]byte, 4<<10)
			for {
				n, err := conn.Read(buffer)
				l.bytes.Add(int64(n))
				if err != nil {
					return
				}
				if _, err := conn.Write(l.Say); err != nil {
					return
				}
			}
		})
	}
}

// Leave gives the port back and says how many connections there were and what came.
func (l *Taker) Leave() (callers, bytes int64) {
	_ = l.listener.Close()
	l.gone.Wait()
	return l.callers.Load(), l.bytes.Load()
}
