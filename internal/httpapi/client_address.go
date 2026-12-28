package httpapi

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os/user"
	"strconv"
	"sync"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/localpeer"
)

type (
	ctxPeer    struct{}
	ctxVisitor struct{}
)

// peerAccount says which account of this server the other end of a connection belongs to.
type peerAccount func() (uid uint32, ok bool)

// ConnContext is for the http.Server. It lets a request ask who holds the other end of its
// connection, when that is a program on this server. The kernel is asked once for each
// connection, and only when it matters.
func (s *Server) ConnContext(ctx context.Context, conn net.Conn) context.Context {
	far, err1 := netip.ParseAddrPort(conn.RemoteAddr().String())
	near, err2 := netip.ParseAddrPort(conn.LocalAddr().String())
	if err1 != nil || err2 != nil {
		return ctx
	}
	return context.WithValue(ctx, ctxPeer{}, peerAccount(sync.OnceValues(func() (uint32, bool) {
		return localpeer.Account(far, near)
	})))
}

func accountOfPeer(r *http.Request) (uint32, bool) {
	if ask, ok := r.Context().Value(ctxPeer{}).(peerAccount); ok {
		return ask()
	}
	return 0, false
}

// visitor is where a request comes from.
type visitor struct {
	// ip is what the audit log says.
	ip func() string
	// counted is what the brake on guessing counts for: the address, of IPv6 its /64, or for a
	// program on this server its account. A website here can then not lock out the owner who
	// comes through SSH.
	counted func() string
	// root is a program of root on this server that speaks for itself, such as SSH.
	root func() bool
}

// withVisitor puts the visitor into the context, so that every part of the request means the same one.
func (s *Server) withVisitor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A tool call of an assistant is a request inside a request, and has the visitor of the outer one.
		if _, inside := r.Context().Value(ctxVisitor{}).(*visitor); !inside {
			v := s.visitorOf(r)
			// Who may name a visitor can be a question for the control state, which has one
			// connection. Asked for the first time inside a transaction, it would wait for itself.
			if namesVisitor(r) {
				v.ip()
			}
			r = r.WithContext(context.WithValue(r.Context(), ctxVisitor{}, v))
		}
		next.ServeHTTP(w, r)
	})
}

const visitorHeader = "CF-Connecting-IP"

func namesVisitor(r *http.Request) bool { return len(r.Header.Values(visitorHeader)) > 0 }

func (s *Server) visitorOf(r *http.Request) *visitor {
	v := &visitor{ip: sync.OnceValue(func() string {
		cf := ""
		if values := r.Header.Values(visitorHeader); len(values) == 1 && s.forwards(r) {
			cf = values[0]
		}
		return auth.EffectiveClientIP(r.RemoteAddr, cf)
	})}
	v.counted = func() string {
		if !auth.IsLoopbackIP(v.ip()) {
			return auth.AddressOwner(v.ip())
		}
		// All of 127.0.0.0/8 is this server, and a program chooses freely from where it calls.
		if uid, ok := accountOfPeer(r); ok {
			return "127.0.0.1 account " + strconv.FormatUint(uint64(uid), 10)
		}
		return "127.0.0.1"
	}
	v.root = func() bool {
		if namesVisitor(r) || !auth.IsLoopbackIP(v.ip()) {
			return false
		}
		uid, ok := accountOfPeer(r)
		return ok && uid == 0
	}
	return v
}

func visitorFrom(r *http.Request) *visitor {
	if v, ok := r.Context().Value(ctxVisitor{}).(*visitor); ok {
		return v
	}
	alone := func() string { return auth.EffectiveClientIP(r.RemoteAddr, "") }
	return &visitor{ip: alone, counted: func() string { return auth.AddressOwner(alone()) }, root: func() bool { return false }}
}

func requestClientIP(r *http.Request) string { return visitorFrom(r).ip() }

// forwardsOthers reports whether the program that sent the request speaks for a visitor and
// names the address of that one truthfully. Every program on this server can send the header
// CF-Connecting-IP, so what counts is the account the program runs as: that of the tunnel
// that Redgres set up, or the one that the settings name for a proxy of the owner. A tunnel
// that the owner set up by hand runs as root, as `cloudflared service install` makes it.
func (s *Server) forwardsOthers(r *http.Request) bool {
	uid, ok := accountOfPeer(r)
	if !ok {
		return false
	}
	if connector, runs := localpeer.Connector(); runs && uid == connector {
		return true
	}
	if own, known := accountNumber(s.cfg.ProxyAccount); known && uid == own {
		return true
	}
	if uid != 0 {
		return false
	}
	dep, err := (domainStore{s.db}).Get(r.Context())
	return err == nil && dep.DNSProvider == "manual"
}

// accountNumber takes the name of an account or its number.
func accountNumber(account string) (uint32, bool) {
	if account == "" {
		return 0, false
	}
	if known, err := user.Lookup(account); err == nil {
		account = known.Uid
	}
	uid, err := strconv.ParseUint(account, 10, 32)
	return uint32(uid), err == nil
}
