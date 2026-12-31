package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/bootstrap"
	"github.com/SSujitX/redgres/internal/buildinfo"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/heldports"
	"github.com/SSujitX/redgres/internal/httpapi"
	"github.com/SSujitX/redgres/internal/lastanswer"
	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/web"
	"github.com/SSujitX/redgres/migrations"
)

// usage is what `redgres help` prints. The installer looks in it for what a release can do (deploy/lib/helper_units.sh,
// deploy/lib/backup_units.sh, deploy/lib/port_units.sh), so a name stays as it is.
const usage = "usage: redgres [serve | setup-link | create-owner | two-step off | two-step status | backup run | backup due | backup status | backup export FILE | backup copies | backup copies password | backup copies off | backup fetch | backup restore-job | restore [FILE] | restore --stop | terminal on | terminal off | terminal status | logs serve | logs tidy | care run | access apply | access close | version] [flags]\n" +
	"serve answers on the ports that systemd opened for it (LISTEN_FDS), and opens the others itself"

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "create-owner" {
		if err := createOwner(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "two-step" {
		if err := runTwoStep(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "setup-link" {
		if err := setupLink(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "backup" {
		if err := runBackup(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "restore" {
		os.Exit(runRestore(args[1:]))
	}
	if len(args) > 0 && args[0] == "terminal" {
		if err := runTerminal(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "logs" {
		if err := runLogs(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "care" {
		if err := runCare(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "access" {
		if err := runAccess(args[1:]); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && (args[0] == "version" || args[0] == "--version" || args[0] == "-V") {
		os.Stdout.WriteString(buildinfo.Version + "\n")
		return
	}
	if len(args) > 0 && (args[0] == "serve" || args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		if args[0] != "serve" {
			os.Stderr.WriteString(usage + "\n")
			os.Exit(2)
		}
		args = args[1:]
	}
	if err := run(args); err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
}

// refuseServeAsRoot keeps a console that somebody starts by hand as root out of
// files that the service can exchange, and from being a web server with all rights.
func refuseServeAsRoot(statePath string) error {
	controlled, err := serviceControls(statePath)
	if controlled {
		return errors.New("redgres serve does not run as root on this server. Start the service: systemctl start redgres")
	}
	return err
}

// setupListener is the listener for the setup address, with who may use it and for how
// long (ADR-024). It is not started.
func setupListener(cfg config.Config, handler http.Handler) (*bootstrap.Listener, error) {
	sources, err := cfg.BootstrapSources()
	if err != nil {
		return nil, err
	}
	limit := cfg.BootstrapLimit()
	listener := bootstrap.New(handler, cfg.BootstrapAddress, limit)
	listener.SetSQLitePath(cfg.SQLitePath)
	listener.Restrict(sources)
	if limit == 0 {
		listener.NoLimit()
	}
	return listener, nil
}

// repairTime is far more than the check needs, and less than an upgrade waits for the start.
const repairTime = 10 * time.Second

// repairRecords mends what a version up to 1.3.0 can have left. Other damage stops nothing
// here: the console is where the owner finds a backup.
func repairRecords(db *sql.DB, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), repairTime)
	defer cancel()
	repaired, err := database.RepairIndexes(ctx, db)
	if ctx.Err() != nil {
		log.Warn("the check of the records of Redgres took too long and was left out")
	} else if err != nil {
		log.Error("the records of Redgres are damaged, and backups of them can fail", "error", err)
	} else if repaired {
		log.Warn("the indexes of the records of Redgres were wrong and are built again")
	}
}

// gateTime is how long the end of the console waits for the answer of pgAdmin or Redis Insight.
// Everybody else waits for the next console meanwhile, and a query there can take minutes.
const gateTime = 3 * time.Second

// ender is a server that answers what it has taken and then ends, or gives up with ctx.
type ender interface{ Shutdown(context.Context) error }

// within ends an ender after limit at the latest.
type within struct {
	ender
	limit time.Duration
}

func (w within) Shutdown(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, w.limit)
	defer cancel()
	return w.ender.Shutdown(ctx)
}

// endServers ends all of them at the same time. What the others could not finish is cut off
// and is no error of the console.
func endServers(ctx context.Context, console ender, others []ender) error {
	ended := make(chan struct{}, len(others))
	for _, other := range others {
		go func() { _ = other.Shutdown(ctx); ended <- struct{}{} }()
	}
	err := console.Shutdown(ctx)
	for range others {
		select {
		case <-ended:
		case <-ctx.Done():
			return err
		}
	}
	return err
}

func run(args []string) error {
	cfg, err := config.Load(args)
	if err != nil {
		return err
	}
	if cfg.Production() {
		if err := refuseServeAsRoot(cfg.SQLitePath); err != nil {
			return err
		}
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}))
	ports := heldports.Take()
	defer ports.Close()
	db, err := database.Open(cfg.SQLitePath)
	if err != nil {
		return err
	}
	defer db.Close()
	repairRecords(db, log)
	if err := database.Migrate(db, migrations.FS); err != nil {
		return err
	}
	assets, closeAssets, err := web.Open(cfg.DevAssetDir)
	if err != nil {
		return err
	}
	defer closeAssets()

	pg, closePG, err := postgresadmin.Open(context.Background(), cfg)
	if err != nil {
		return err
	}
	defer closePG()

	rd, closeRD, err := redisadmin.Open(cfg)
	if err != nil {
		return err
	}
	defer closeRD()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go pollQueuedDuplicates(ctx, &duplicateWorker{store: operations.NewStore(db), audit: audit.Store{DB: db}, pg: pg, log: log})

	api := httpapi.New(cfg, db, assets, log, pg, rd)
	handler := api.Handler()
	api.WriteLogLimit()
	go api.KeepAuditLogShort(ctx)
	go api.KeepAccessAudited(ctx)
	go api.KeepServerHistory(ctx)
	go api.WatchServerCare(ctx)
	go api.WatchDomain(ctx)
	told := make(chan struct{})
	go func() { api.WatchAlerts(ctx); close(told) }()
	watched := make(chan struct{})
	go func() { api.WatchBackups(ctx); close(watched) }()
	var others []ender // beside the console
	for _, gate := range startToolGates(cfg, api.ToolStore(), api.ConsoleOrigin(), ports, log) {
		others = append(others, within{gate, gateTime})
	}

	srv := lastanswer.New(&http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ConnContext:       api.ConnContext,
	})

	if cfg.BootstrapAddress != "" && !bootstrap.MarkerPresent(cfg.SQLitePath) {
		bootstrapLn, err := setupListener(cfg, handler)
		if err != nil {
			return err
		}
		limit := bootstrapLn.Limit()
		if bootstrapLn.OpenToAll() {
			log.Warn("bootstrap accepts any source address until it closes; only the host firewall limits it (set REDGRES_BOOTSTRAP_ALLOW_FROM)", slog.String("closes_after", limit.String()))
		}
		defer bootstrapLn.Close()
		bootstrapLn.ListenWith(ports.Listen)
		// Every sign-in reads it, so it is set before anything answers.
		api.SetBootstrapCloser(bootstrapLn)
		if err := bootstrapLn.Start(); err != nil {
			return err
		}
		others = append(others, bootstrapLn)
		if limit == 0 {
			log.Info("the setup address stays open until the console is used over its domain", slog.String("address", bootstrapLn.Addr()))
		} else {
			log.Info("bootstrap listening", slog.String("address", bootstrapLn.Addr()), slog.Duration("ttl", limit))
		}
	} else if cfg.BootstrapAddress != "" {
		log.Info("bootstrap skipped (already closed)")
	} else if finished, err := api.FinishSetupClose(ctx); err != nil {
		log.Error("the closing of the setup address could not be finished", slog.String("error", "its state could not be written"))
	} else if finished {
		log.Info("the closing of the setup address is finished; the firewall rule goes now")
	}

	listener, err := ports.Listen("tcp", cfg.Address)
	if err != nil {
		return err
	}
	ports.Close()
	if own := ports.Own(); len(own) > 0 && cfg.Production() {
		log.Warn("root does not hold these ports, so another account of this server can take them while the console does not run (docs/OPERATIONS.md, \"The ports of the console\")", slog.Any("addresses", own))
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", slog.String("address", cfg.Address))
		errCh <- srv.Serve(listener)
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := endServers(shutdownCtx, srv, others)
		<-watched // it removes a backup file that is half opened
		select {
		case <-told: // it writes down who was told what
		case <-shutdownCtx.Done():
		}
		if err != nil {
			return err
		}
		log.Info("shutdown complete")
		return nil
	}
}

const (
	// reconcileInterval spaces the retries of duplicates whose outcome is still unknown.
	reconcileInterval = 30 * time.Second
	// answerInterval is how often the worker asks for PostgreSQL before its first Reconcile.
	answerInterval = 3 * time.Second
	answerTimeout  = 5 * time.Second
)

// duplicateWorker settles what an earlier console left unfinished before it makes a new
// copy. It asks PostgreSQL first: without an answer nothing can be settled, and an outage
// must not use up the time after which Reconcile gives a copy up. Until then the locks of
// that copy stay in the control state and keep every other change away from its databases.
// It also finishes a database whose creation was cut short.
type duplicateWorker struct {
	store operations.Store
	audit audit.Store
	pg    *postgresadmin.Service
	log   *slog.Logger

	settled bool // Reconcile has worked once
	looked  time.Time
	// Of each trouble the log gets one line, until it is over.
	recoveryFails, workFails, finishFails bool
}

func (w *duplicateWorker) tick(ctx context.Context, now time.Time) {
	pause := reconcileInterval
	if !w.settled {
		pause = answerInterval
	}
	if now.Sub(w.looked) >= pause {
		w.looked = now
		if w.postgresAnswers(ctx) {
			err := w.store.Reconcile(ctx, postgresadmin.NewDuplicateProbe(w.pg), postgresadmin.NewDuplicateCompensator(w.pg), now.UTC())
			w.note(ctx, &w.recoveryFails, err, "duplicate recovery did not finish")
			w.settled = w.settled || err == nil
			err = w.pg.FinishCreates(ctx, w.finished)
			w.note(ctx, &w.finishFails, err, "the look for databases that are half made did not finish")
		}
	}
	if w.settled {
		err := postgresadmin.RunQueuedDuplicates(ctx, w.store, w.pg)
		w.note(ctx, &w.workFails, err, "duplicate worker did not finish")
	}
}

func (w *duplicateWorker) finished(made postgresadmin.ProjectDatabase) {
	w.log.Info("a database that was half made is finished", slog.String("database", made.Database), slog.String("owner", made.Owner))
	if err := w.audit.Record("redgres", "postgres.database.create", made.Database, "success", "", "", map[string]any{"database": made.Database, "owner": made.Owner}); err != nil {
		w.log.Error("the audit log has no event of a database that was finished")
	}
}

func (w *duplicateWorker) postgresAnswers(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	err := w.pg.Ping(ctx)
	return err == nil || errors.Is(err, postgresadmin.ErrNotConfigured)
}

func (w *duplicateWorker) note(ctx context.Context, fails *bool, err error, text string) {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	if err != nil && !*fails {
		w.log.Error(text)
	}
	*fails = err != nil
}

// pollQueuedDuplicates is the only duplicate worker. Reconcile runs on the same
// goroutine, so every row it finds running or compensating is really orphaned.
func pollQueuedDuplicates(ctx context.Context, worker *duplicateWorker) {
	worker.tick(ctx, time.Now())
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			worker.tick(ctx, time.Now())
		}
	}
}

func parseLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
