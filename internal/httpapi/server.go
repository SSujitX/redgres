package httpapi

import (
	"context"
	"database/sql"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/toolgate"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type redisHealth interface {
	Ping(ctx context.Context) error
	Status(ctx context.Context) (redisadmin.Metrics, error)
	ListUsers(ctx context.Context) (redisadmin.UserList, error)
	GetUser(ctx context.Context, username string) (redisadmin.User, error)
	CreateUser(ctx context.Context, username, keyPattern, preset, queueKind string, commands []string) (redisadmin.CreateResult, error)
	UpdatePermissions(ctx context.Context, username, keyPattern, preset, queueKind string, commands []string) (redisadmin.UpdateResult, error)
	SetEnabled(ctx context.Context, username string, enabled bool) (redisadmin.UpdateResult, error)
	RotateUser(ctx context.Context, username string) (redisadmin.RotateResult, error)
	DeleteUser(ctx context.Context, username string) (persisted bool, err error)
	ACLPersistence(ctx context.Context) string
	Search(ctx context.Context, q string, limit int) (redisadmin.SearchResult, error)
	KeyGroups(ctx context.Context, prefix string) (redisadmin.KeyGroups, error)
	ListKeys(ctx context.Context, filter redisadmin.KeyFilter, cursor string, limit int) (redisadmin.KeyPage, error)
	ReadKey(ctx context.Context, name, cursor string) (redisadmin.KeyValue, error)
	EditKey(ctx context.Context, name, keyType string, changes []redisadmin.KeyChange) (redisadmin.KeyEdit, error)
	SetKeyExpiry(ctx context.Context, name string, seconds *int64) (keyType string, err error)
	DeleteKeys(ctx context.Context, names []string) (int64, error)
}

type Server struct {
	cfg                  config.Config
	cfgMu                sync.RWMutex
	db                   *sql.DB
	assets               fs.FS
	log                  *slog.Logger
	audit                audit.Store
	operations           operations.Store
	postgres             postgresadmin.Inventory
	redis                redisHealth
	cloudflare           cloudflare.Client
	bootstrapCloser      bootstrapCloser
	tools                *toolgate.Memory
	console              *toolgate.Origin
	lockouts             lockoutNotices
	domainActivity       domainActivity
	domainMutationMu     sync.Mutex
	domainMutationActive bool
	domainTimeouts       domainTimeouts
	oauth                oauthFlows
	terminalStreams      atomic.Int32
	terminalTimes        terminalTimes
	logs                 logsReader
	logsSlots            chan struct{}
	logsFailure          logsFailure
}

// bootstrapCloser is the optional first-run public listener (OPS-008).
type bootstrapCloser interface {
	Open() bool
	Close() error
	Shutdown(ctx context.Context) error
}

// SetBootstrapCloser wires the temporary bootstrap listener so domain confirm
// can close it. Nil means bootstrap is not configured.
func (s *Server) SetBootstrapCloser(c bootstrapCloser) {
	s.bootstrapCloser = c
}

func New(cfg config.Config, db *sql.DB, assets fs.FS, logger *slog.Logger, postgres postgresadmin.Inventory, redis redisHealth) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	if assets == nil {
		assets = nopFS{}
	}
	var ops operations.Store
	if db != nil {
		ops = operations.NewStore(db)
	}
	s := &Server{cfg: cfg, db: db, assets: assets, log: logger, audit: audit.Store{DB: db}, operations: ops, postgres: postgres, redis: redis, console: toolgate.NewOrigin(""), domainTimeouts: defaultDomainTimeouts, terminalTimes: defaultTerminalTimes}
	s.logs, s.logsSlots = hostlogs.Client{Socket: cfg.LogsSocket}, make(chan struct{}, maxLogsReads)
	s.tools = toolgate.NewMemory(func(console string) bool {
		live, err := auth.SessionActive(db, []byte(console), time.Now())
		return err == nil && live
	})
	s.refreshConsoleOrigin(context.Background())
	if db != nil {
		if err := (changes.Store{DB: db}).Ensure(); err != nil {
			logger.Error("changes.store", "error", err)
		}
	}
	return s
}

func (s *Server) ToolStore() *toolgate.Memory {
	return s.tools
}

func (s *Server) ConsoleOrigin() *toolgate.Origin {
	return s.console
}

func (s *Server) refreshConsoleOrigin(ctx context.Context) {
	if s.console == nil {
		s.console = toolgate.NewOrigin("")
	}
	extra := ""
	if ctx != nil {
		extra = s.configuredConsoleOrigin(ctx)
	}
	s.console.Set(toolgate.PreferredConsoleURL(s.liveConfig().BaseURL, extra))
}

func (s *Server) Handler() http.Handler {
	// Every PostgreSQL mutation must respect the durable duplicate locks.
	if service, ok := s.postgres.(*postgresadmin.Service); ok && service != nil && s.operations != nil {
		service.UseOperationLocks(s.operations)
	}
	r := chi.NewRouter()
	r.Use(middleware.CleanPath)
	r.Use(s.withRequestID)
	r.Use(s.securityHeaders)
	r.Use(s.limitBody)
	r.Use(s.recoverer)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
			return
		}
		s.serveStatic(w, r)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		s.writeError(w, r, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Method not allowed")
	})

	r.Get("/api/v1/healthz", s.handleHealthz)
	r.With(s.requireSession, s.requireCapability("platform.read")).Get("/api/v1/status", s.handleStatus)
	r.With(s.requireSession, s.requireCapability("platform.read")).Get("/api/v1/backup", s.handleBackup)
	r.With(s.requireSession, s.requireCapability("platform.read")).Get("/api/v1/settings/changes", s.handleChangeSwitches)
	r.With(s.requireSession, s.requireCapability("platform.settings"), s.requireMutation).Put("/api/v1/settings/changes/{name}", s.handleChangeSwitchSet)
	r.With(s.requireSession, s.requireCapability("platform.read")).Get("/api/v1/search", s.handleSearch)
	r.With(s.requireSession, s.requireCapability("platform.terminal")).Get("/api/v1/terminal", s.handleTerminal)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.terminal"), s.requireMutation).Post("/api/v1/terminal/open", s.handleTerminalOpen)
	r.With(s.requireSession, s.requireCapability("platform.terminal")).Get("/api/v1/terminal/stream", s.handleTerminalStream)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.terminal"), s.requireMutation).Post("/api/v1/terminal/end", s.handleTerminalEnd)
	r.With(s.requireSession, s.requireCapability("platform.read")).Get("/api/v1/operations/{id}", s.handleGetOperation)
	r.With(s.requireSession, s.requireCapability("platform.logs")).Get("/api/v1/logs", s.handleLogSources)
	r.With(s.requireLogsSession, s.requireCapability("platform.logs")).Get("/api/v1/logs/{source}", s.handleLogRead)
	r.With(s.requireSession, s.requireCapability("platform.network")).Get("/api/v1/domain", s.handleDomainGet)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/token", s.handleDomainTokenSet)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/apply", s.handleDomainApply)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/access-policy", s.handleDomainAccessPolicy)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/confirm-reachable", s.handleDomainConfirmReachable)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/oauth-client", s.handleDomainOAuthClient)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/oauth/start", s.handleDomainOAuthStart)
	r.With(s.longRequest).Get("/api/v1/domain/oauth/callback", s.handleDomainOAuthCallback)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/tls/issue", s.handleDomainTLSIssue)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/manual/verify", s.handleDomainManualVerify)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Post("/api/v1/domain/manual/confirm-access", s.handleDomainManualConfirmAccess)
	r.With(s.longRequest, s.requireSession, s.requireCapability("platform.network"), s.requireMutation, s.serializeDomainMutation).Delete("/api/v1/domain", s.handleDomainDisconnect)
	r.With(s.requireSession, s.requireCapability("platform.network"), s.requireMutation).Post("/api/v1/tools/{tool}/launch", s.handleToolLaunch)
	r.With(s.requireSession, s.requireCapability("platform.network"), s.requireMutation).Post("/api/v1/tools/pgadmin/credentials/reveal", s.handlePgAdminReveal)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/status", s.handleRedisStatus)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/presets", s.handleRedisPresets)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/commands", s.handleRedisCommands)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/users", s.handleRedisUsers)
	r.With(s.requireSession, s.requireCapability("redis.provision"), s.requireMutation).Post("/api/v1/redis/users", s.handleRedisUsersCreate)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/users/{username}", s.handleRedisUser)
	r.With(s.requireSession, s.requireCapability("redis.provision"), s.requireMutation).Patch("/api/v1/redis/users/{username}", s.handleRedisUserPatch)
	r.With(s.requireSession, s.requireCapability("redis.provision"), s.requireMutation).Post("/api/v1/redis/users/{username}/enable", s.handleRedisUserEnable)
	r.With(s.requireSession, s.requireCapability("redis.provision"), s.requireMutation).Post("/api/v1/redis/users/{username}/disable", s.handleRedisUserDisable)
	r.With(s.requireSession, s.requireCapability("redis.credentials"), s.requireMutation).Post("/api/v1/redis/users/{username}/credentials/rotate", s.handleRedisUserRotate)
	r.With(s.requireSession, s.requireCapability("redis.destructive"), s.requireMutation).Delete("/api/v1/redis/users/{username}", s.handleRedisUserDelete)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/keys/groups", s.handleRedisKeyGroups)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/keys", s.handleRedisKeys)
	r.With(s.requireSession, s.requireCapability("redis.read")).Get("/api/v1/redis/keys/value", s.handleRedisKeyValue)
	r.With(s.requireSession, s.requireCapability("redis.destructive"), s.requireMutation).Patch("/api/v1/redis/keys/value", s.handleRedisKeyEdit)
	r.With(s.requireSession, s.requireCapability("redis.destructive"), s.requireMutation).Patch("/api/v1/redis/keys/expiry", s.handleRedisKeyExpiry)
	r.With(s.requireSession, s.requireCapability("redis.destructive"), s.requireMutation).Delete("/api/v1/redis/keys", s.handleRedisKeysDelete)
	r.Post("/api/v1/auth/login", s.handleLogin)
	r.With(s.requireSession, s.requireMutation).Post("/api/v1/auth/logout", s.handleLogout)
	r.With(s.requireSession, s.requireMutation).Post("/api/v1/auth/password", s.handleOwnerChangePassword)
	r.With(s.requireSession).Get("/api/v1/session", s.handleSession)
	r.With(s.requireSession, s.requireCapability("audit.read")).Get("/api/v1/audit", s.handleAuditEvents)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/databases", s.handlePostgresDatabases)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.provision"), s.requireMutation).Post("/api/v1/postgres/databases", s.handlePostgresDatabasesCreate)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/databases/{db}/tables/{schema}/{table}/primary-key", s.handlePostgresPrimaryKey)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows", s.handlePostgresRows)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.destructive"), s.requireMutation).Delete("/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows", s.handlePostgresRowsDelete)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.destructive"), s.requireMutation).Post("/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows", s.handlePostgresRowInsert)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.destructive"), s.requireMutation).Patch("/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows", s.handlePostgresRowsUpdate)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/databases/{db}/tables/{schema}/{table}/row", s.handlePostgresRow)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.destructive"), s.requireMutation).Post("/api/v1/postgres/databases/{db}/tables/{schema}/{table}/truncate", s.handlePostgresTableTruncate)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/databases/{db}/tables", s.handlePostgresTables)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/databases/{db}/connection", s.handlePostgresConnection)
	r.With(s.requireSession, s.requireCapability("postgres.credentials"), s.requireMutation).Post("/api/v1/postgres/databases/{db}/connection/reveal", s.handlePostgresConnectionReveal)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.credentials"), s.requireMutation).Post("/api/v1/postgres/databases/{db}/credentials/rotate", s.handlePostgresCredentialsRotate)
	r.With(s.requireSession, s.requireCapability("postgres.provision"), s.requireMutation).Post("/api/v1/postgres/databases/{db}/duplicate", s.handlePostgresDatabasesDuplicate)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.destructive"), s.requireMutation).Post("/api/v1/postgres/databases/{db}/truncate", s.handlePostgresDatabaseTruncate)
	r.With(s.longRequest, s.requireSession, s.requireCapability("postgres.destructive"), s.requireMutation).Delete("/api/v1/postgres/databases/{db}", s.handlePostgresDatabaseDrop)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/databases/{db}", s.handlePostgresDatabase)
	r.With(s.requireSession, s.requireCapability("postgres.read")).Get("/api/v1/postgres/security", s.handlePostgresSecurity)
	return r
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.writeError(w, r, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Method not allowed")
		return
	}
	if !assetExists(s.assets, "index.html") {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "Frontend assets are unavailable")
		return
	}

	requestPath := strings.TrimPrefix(r.URL.Path, "/")
	serveName := "index.html"
	cacheControl := "no-store"
	if allowedStaticName(requestPath) && requestPath != "index.html" {
		if !assetExists(s.assets, requestPath) {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
			return
		}
		serveName = requestPath
		cacheControl = "public, max-age=31536000, immutable"
	}

	f, err := s.assets.Open(serveName)
	if err != nil {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
		return
	}
	reader, ok := f.(io.ReadSeeker)
	if !ok {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, serveName, info.ModTime(), reader)
}

func allowedStaticName(name string) bool {
	if name == "" || !fs.ValidPath(name) {
		return false
	}
	if name == "index.html" {
		return true
	}
	return strings.HasPrefix(name, "assets/") && !strings.HasSuffix(name, "/")
}

func assetExists(fsys fs.FS, name string) bool {
	f, err := fsys.Open(name)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

type nopFS struct{}

func (nopFS) Open(string) (fs.File, error) {
	return nil, fs.ErrNotExist
}
