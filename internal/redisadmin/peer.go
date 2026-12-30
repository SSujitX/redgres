package redisadmin

import (
	"context"
	"errors"
	"net"

	"github.com/SSujitX/redgres/internal/localpeer"
	"github.com/redis/go-redis/v9"
)

// installedPort is where the installer has Docker publish Redis. A Redis at another port is
// one of the owner, and nobody knows as which account it runs.
var installedPort = "6380"

var checkServer = localpeer.CheckServer

// onlyRedis makes a client send nothing, and above all not the password, to a program of
// another account that took the port of Redis while Redis did not run. Docker runs as root.
// The client opens new connections whenever it needs one, so each is checked.
func onlyRedis(opts *redis.Options) {
	if _, port, err := net.SplitHostPort(opts.Addr); err != nil || port != installedPort || opts.TLSConfig != nil {
		return // with TLS the certificate says who it is
	}
	dial := redis.NewDialer(opts)
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if err := checkServer(ctx, conn); err != nil {
			_ = conn.Close()
			var other localpeer.OtherAccount
			if errors.As(err, &other) {
				return nil, otherProgram(other.Name)
			}
			return nil, err
		}
		return conn, nil
	}
}
