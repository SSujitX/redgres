package main

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/heldports"
	"github.com/SSujitX/redgres/internal/lastanswer"
	"github.com/SSujitX/redgres/internal/toolgate"
)

// startToolGates gives the servers of the gates that answer.
func startToolGates(cfg config.Config, store *toolgate.Memory, origin *toolgate.Origin, ports *heldports.Set, log *slog.Logger) []*lastanswer.Server {
	if store == nil {
		return nil
	}
	var gates []*lastanswer.Server
	startOne := func(tool, listen, upstream, remoteUser, secretFile, socket string) {
		if listen == "" || upstream == "" {
			return
		}
		gate, err := toolgate.NewGate(tool, upstream, store, cfg.CookieSecure, "")
		if err != nil {
			log.Error("tool gate skipped", slog.String("tool", tool))
			return
		}
		gate.UseOrigin(origin)
		gate.RemoteUser = strings.TrimSpace(strings.ToLower(remoteUser))
		gate.SecretFile = secretFile
		gate.UseSocket(socket)
		listener, err := toolgate.Listen(listen, ports.Listen)
		if err != nil {
			log.Error("tool gate stopped", slog.String("tool", tool))
			return
		}
		log.Info("tool gate listening", slog.String("tool", tool), slog.String("address", listen))
		server := toolgate.NewServer(gate)
		gates = append(gates, server)
		go func() {
			if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
				log.Error("tool gate stopped", slog.String("tool", tool))
			}
		}()
	}
	startOne(toolgate.ToolPgAdmin, cfg.ToolGatePgAdminListen, cfg.ToolGatePgAdminUpstream, cfg.PgAdminEmail, cfg.PgAdminGateSecretFile, "")
	startOne(toolgate.ToolRedisInsight, cfg.ToolGateRedisListen, cfg.ToolGateRedisUpstream, "", "", cfg.ToolGateRedisSocket)
	return gates
}
