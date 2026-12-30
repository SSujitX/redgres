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

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/hostterm"
	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/pgaccess"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/retention"
	"github.com/SSujitX/redgres/internal/toolgate"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type redisHealth interface {
	Ping(ctx context.Context) error
	Status(ctx context.Context) (redisadmin.Metrics, error)
	Protected(username string) bool
	ListUsers(ctx context.Context, query redisadmin.UserQuery) (redisadmin.UserList, error)
	GetUser(ctx context.Context, username string) (redisadmin.User, error)
	CreateUser(ctx context.Context, username, keyPattern, preset, queueKind string, commands []string) (redisadmin.CreateResult, error)
	UpdatePermissions(ctx context.Context, username, keyPattern, preset, queueKind string, commands, agreed []string) (redisadmin.UpdateResult, error)
	SetEnabled(ctx context.Context, username string, enabled bool) (redisadmin.UpdateResult, error)
	RotateUser(ctx context.Context, username string, endConnections bool) (redisadmin.RotateResult, error)
	Refused(ctx context.Context, username string) ([]redisadmin.Refusal, error)
	UserKeys(ctx context.Context, username string) (redisadmin.UserKeys, error)
	ClearUserKeys(ctx context.Context, username, prefix string) (redisadmin.ClearedKeys, error)
	DeleteUser(ctx context.Context, username string) (persisted bool, err error)
	HasPassword(ctx context.Context, username, password string) (bool, error)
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
	packed               packedFiles
	log                  *slog.Logger
	audit                audit.Store
	operations           operations.Store
	postgres             postgresadmin.Inventory
	redis                redisHealth
	redisPasswords       sync.Mutex // a password in Redis and the same in the vault
	cloudflare           cloudflare.Client
	cloudflareAPI        string // another address in tests
	oauthRefresh         sync.Mutex
	domainWatch          domainWatch
	door                 *http.Client // asks the own public address
	bootstrapCloser      bootstrapCloser
	setupMu              sync.Mutex // the settings file, and whether the setup address closes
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
	terminalDir          string // of the root helper; only whether it exists can be seen
	logs                 logsReader
	logsSlots            chan struct{}
	logsFailure          logsFailure
	accessMu             sync.Mutex
	accessRequestFile    string
	accessResultFile     string
	accessTimes          accessTimes
	system               hostsystem.Family // of this server; the console shows its commands
	stats                statsSource
	statsFailure         logsFailure
	care                 careHost
	careTimes            careTimes
	careFailures         map[string]*logsFailure // one for every file, so that two do not take turns
	careMu               sync.Mutex
	careWake             chan struct{}
	extensions           extensionLooks
	backups              *backups
	alerts               *alerts
	retentionMu          sync.Mutex
	pruneNow             chan struct{}
	openAPI              object
	keyUse               keyLimiter
	keyFailures          countWindow
	keyAddresses         keyAddressBook
	keyNotices           lockoutNotices
	forwards             func(*http.Request) bool // see forwardsOthers
	signIns              signIns
	services             serviceLog
}

// bootstrapCloser is the optional first-run public listener (OPS-008).
type bootstrapCloser interface {
	Open() bool
	Close() error
	Shutdown(ctx context.Context) error
}

// SetBootstrapCloser wires the temporary bootstrap listener so domain confirm and
// a sign-in over the domain can close it. Nil means bootstrap is not configured.
// Call it before anything is served.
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
	s := &Server{cfg: cfg, db: db, assets: assets, log: logger, audit: audit.Store{DB: db}, operations: ops, postgres: postgres, redis: redis, console: toolgate.NewOrigin(""), domainTimeouts: defaultDomainTimeouts, terminalTimes: defaultTerminalTimes, terminalDir: hostterm.DefaultDir}
	s.logs, s.logsSlots = hostlogs.Client{Socket: cfg.LogsSocket}, make(chan struct{}, maxLogsReads)
	s.accessRequestFile, s.accessResultFile, s.accessTimes = pgaccess.RequestFile, pgaccess.ResultFile, defaultAccessTimes
	s.system = hostsystem.Read("")
	s.stats, s.care, s.careTimes, s.careWake = hoststats.New(), defaultCareHost(), defaultCareTimes, make(chan struct{}, 1)
	s.careFailures = map[string]*logsFailure{"state": {}, "run": {}, "output": {}, "request": {}}
	s.extensions = extensionLooks{slot: make(chan struct{}, 1), fresh: extensionsFresh, rest: extensionsRest}
	s.backups = newBackups()
	s.door = newDoorClient()
	s.alerts = s.newAlerts()
	s.pruneNow = make(chan struct{}, 1)
	s.forwards = s.forwardsOthers
	s.tools = toolgate.NewMemory(func(console string) bool {
		live, err := auth.SessionActive(db, []byte(console), time.Now())
		return err == nil && live
	})
	s.refreshConsoleOrigin(context.Background())
	if db != nil {
		if err := (changes.Store{DB: db}).Ensure(); err != nil {
			logger.Error("changes.store", "error", err)
		}
		if err := (apikeys.Store{DB: db}).Ensure(); err != nil {
			logger.Error("apikeys.store", "error", err)
		}
		if err := auth.EnsureSetupLink(db); err != nil {
			logger.Error("setup_link.store", "error", err)
		}
		if err := auth.EnsureSignIn(db); err != nil {
			logger.Error("sign_in.store", "error", err)
		}
		if err := (retention.Store{DB: db}).Ensure(); err != nil {
			logger.Error("retention.store", "error", err)
		}
		if err := ensureCareStore(db); err != nil {
			logger.Error("server_care.store", "error", err)
		}
		if err := ensureBackupStore(db); err != nil {
			logger.Error("backups.store", "error", err)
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
	r.Use(s.withVisitor)
	r.Use(s.securityHeaders)
	r.Use(s.limitBody)
	r.Use(s.recoverer)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		// An MCP client looks for a sign-in service under /.well-known/ and must
		// not get the page of the console.
		if isAPIPath(r.URL.Path) || strings.HasPrefix(r.URL.Path, "/.well-known/") {
			s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
			return
		}
		s.serveStatic(w, r)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		s.writeError(w, r, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "Method not allowed")
	})

	endpoints := s.endpoints()
	s.openAPI = openAPIDocument(endpoints)
	for _, e := range endpoints {
		r.With(s.chain(e)...).Method(e.method, e.path, e.handler)
	}
	r.With(s.longRequest, s.requireKey).Method(http.MethodPost, mcpPath, s.mcpHandler(r, endpoints))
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
	out := newFileWriter(w)
	if getsSmaller(serveName) {
		w.Header().Add("Vary", "Accept-Encoding") // on the plain answer as well, or a cache gives one for the other
		// The files of the development directory change while the server runs.
		if s.cfg.DevAssetDir == "" && takesGzip(r.Header) && wantsWholeFile(r.Header) {
			if file := s.packed.get(serveName, reader); file.data != nil {
				file.write(out, r)
				return
			}
		}
	}
	http.ServeContent(out, r, serveName, info.ModTime(), reader)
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
