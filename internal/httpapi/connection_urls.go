package httpapi

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"strings"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/pgaccess"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

// reach says from where a connection URL works.
type reach string

const (
	reachServer  reach = "server"  // from programs on this server only
	reachNetwork reach = "network" // from other computers too
)

func reachOf(host string) reach {
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if strings.EqualFold(host, "localhost") || err == nil && addr.Unmap().IsLoopback() {
		return reachServer
	}
	return reachNetwork
}

// postgresPlace is where programs find PostgreSQL. pooled is empty without
// PgBouncer.
type postgresPlace struct {
	host, direct, pooled string
	reach                reach
}

// pooledUnsafeFor are the drivers that lose rows or mix up answers behind PgBouncer as they
// are, often without an error (ADR-033). Programs read these words, so they stay.
var pooledUnsafeFor = []string{"php_pdo", "go_lib_pq", "python_pg8000"}

// pooledNeeds tells an assistant what to do about them.
const pooledNeeds = "pooled_unsafe_for names the drivers that lose rows or mix up answers at the pooled address without one more setting, often without an error. " +
	"php_pdo is PHP with PDO: turn on PDO::ATTR_EMULATE_PREPARES, or in Laravel PDO::PGSQL_ATTR_DISABLE_PREPARES (Pdo\\Pgsql::ATTR_DISABLE_PREPARES from PHP 8.5 on). " +
	"go_lib_pq is Go with lib/pq, such as Gitea: put binary_parameters=yes into the URL. python_pg8000 has no such setting. " +
	"Give the direct address to a program whose settings you cannot change."

// postgresPlace names an address that answers: the one from redgres.env, the one
// that is open to other computers, or the one Redgres uses itself.
func (s *Server) postgresPlace(ctx context.Context) postgresPlace {
	cfg := s.liveConfig()
	place := postgresPlace{host: cfg.PostgresHost, direct: cfg.PostgresPort, pooled: cfg.PostgresPooledPort}
	if cfg.PostgresPublicHost != "" {
		place.host, place.reach = cfg.PostgresPublicHost, reachNetwork
		if cfg.PostgresDirectPort != "" {
			place.direct = cfg.PostgresDirectPort
		}
		return place
	}
	if state, err := pgaccess.ReadResult(s.accessResultFile); err != nil {
		s.log.Error("postgres access state", slog.String("error", err.Error()))
	} else if state.Open {
		place.host, place.reach = s.openAddress(ctx, state), reachNetwork
		return place
	}
	if place.host == "" || strings.HasPrefix(place.host, "/") { // a socket directory is no address for a program
		place.host = "127.0.0.1"
	}
	place.reach = reachOf(place.host)
	return place
}

// openAddress is the host name of the database once PostgreSQL shows the
// certificate for it, otherwise the address that the owner confirmed.
func (s *Server) openAddress(ctx context.Context, state pgaccess.Result) string {
	if name := s.databaseHostname(ctx); name != "" {
		return name
	}
	return state.Host
}

func (s *Server) databaseHostname(ctx context.Context) string {
	dep, err := domainStore{s.db}.Get(ctx)
	if err != nil || dep.DisconnectPending || dep.DBHostname == "" || s.domainTLSMap(dep)["db"] != "issued" {
		return ""
	}
	return dep.DBHostname
}

func (p postgresPlace) urls(owner, password, database string) *postgresRevealURLs {
	direct, err := postgresadmin.ProjectConnectionURL(p.host, p.direct, owner, password, database)
	if err != nil {
		return nil
	}
	urls := &postgresRevealURLs{Direct: direct, Reach: p.reach}
	if p.pooled != "" {
		urls.Pooled, _ = postgresadmin.ProjectConnectionURL(p.host, p.pooled, owner, password, database)
		urls.PooledUnsafeFor = pooledUnsafeFor
	}
	return urls
}

// redisPlace is where programs find Redis, and from where that works.
func (s *Server) redisPlace() (place config.RedisPlace, from reach, ok bool) {
	cfg := s.liveConfig()
	place = config.RedisPlace{TLS: true, Host: cfg.RedisPublicHost, Port: cfg.RedisPublicPort}
	if place.Host != "" && place.Port != "" {
		return place, reachNetwork, true
	}
	place, err := cfg.RedisPlace()
	if err != nil {
		s.log.Error("redis address", slog.String("error", err.Error()))
		return place, "", false
	}
	return place, reachOf(place.Host), true
}

func (s *Server) redisURLs(username, password string) *redisCreateURLs {
	place, from, ok := s.redisPlace()
	if !ok {
		return nil
	}
	urls := &redisCreateURLs{
		Primary: redisadmin.ProjectConnectionURL(place.TLS, net.JoinHostPort(place.Host, place.Port), username, password),
		Reach:   from,
	}
	if address := s.liveConfig().RedisContainerAddress; address != "" {
		urls.Containers = redisadmin.ProjectConnectionURL(false, address, username, password)
	}
	return urls
}
