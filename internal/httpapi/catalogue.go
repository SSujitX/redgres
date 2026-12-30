package httpapi

import (
	"net/http"
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/servercare"
)

// effect is what a call does to the server.
type effect string

const (
	effectRead    effect = "read"
	effectAdd     effect = "add"
	effectChange  effect = "change"
	effectDestroy effect = "destroy"
)

// endpoint is one route of the API. The router, the OpenAPI document and the MCP
// tools are made from it, so they cannot disagree. The zero value is closed to
// API keys.
type endpoint struct {
	method, path string
	handler      http.HandlerFunc
	capabilities []string
	summary      string
	detail       string
	effect       effect

	action   string // of its audit event; every call that is no GET has one, also a refused one
	unlogged string // or why there is none

	keys    bool   // an API key with the capabilities may use it
	tool    string // name of the MCP tool
	console string // why no key may use it
	public  bool   // open without signing in

	secret  bool         // the answer holds a password
	stored  bool         // the answer holds text that others wrote
	change  changes.Name // the change switch that must be on
	long    bool         // may take longer than an ordinary request
	domain  bool         // one at a time with the other changes of the domain
	isUse   func(*http.Request) bool
	query   []queryParam
	body    reflect.Type
	answer  reflect.Type
	created int // status of success when it is not 200
}

type queryParam struct {
	name     string
	required bool
	schema   *jsonschema.Schema
}

func text(description string, enum ...any) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Description: description, Enum: enum}
}

func number(description string, low, high int) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "integer", Description: description, Minimum: jsonschema.Ptr(float64(low)), Maximum: jsonschema.Ptr(float64(high))}
}

func answers[T any]() reflect.Type { return reflect.TypeFor[T]() }

const (
	consoleSession  = "It belongs to the signed-in browser."
	consoleTwoStep  = "It protects the owner's own sign-in. A key needs no second step and cannot turn it."
	consoleSetup    = "It makes the owner of a new server, with a link that root made."
	consoleKeys     = "A key that could make keys could give itself more rights and a longer life."
	consoleSwitches = "The switches are the owner's second lock. A key works within them and cannot turn them."
	consoleAccess   = "It opens a port of this server to others. Only the owner decides that."
	consoleCare     = "It installs, removes or restarts something on this server. Only the owner decides that."
	consoleOutput   = "It is what programs printed that ran as root. Only the owner reads it."
	consoleStorage  = "A key that could shorten the logs and the audit log could hide what it did."
	consoleTerminal = "The terminal is a root shell. It opens only for the owner, who types the owner password for it."
	consoleDomain   = "The domain and its access rules are the door to this console. A mistake there locks the owner out."
	consoleBackups  = "A backup holds every password of this server. Only the owner takes one away or puts one back."
	consoleAlerts   = "It says who hears when something is wrong with this server, and holds the sign-ins for that. Only the owner sets it."
	consoleStop     = "It ends the work of a website in the middle. Only the owner decides that, in front of the page."
	consoleTools    = "It opens pgAdmin or Redis Insight in the owner's browser. They have no limits of their own."

	tablePathPrefix = "/api/v1/postgres/databases/{db}/tables/{schema}/{table}"
)

const (
	unloggedLook      = "It only looks. Nothing changes."
	unloggedPiece     = "One file has thousands of pieces. That it is sent and that it is opened stand in the log."
	unloggedSetupFile = "The server has no owner yet. The restore of the file and the new account stand in the log."
)

func (s *Server) endpoints() []endpoint {
	list := []endpoint{
		{method: "GET", path: "/api/v1/healthz", handler: s.handleHealthz, public: true, effect: effectRead,
			summary: "Check that Redgres answers", detail: "A program on the server itself can add service, and gets 503 when the console does not get into that one.",
			query: []queryParam{{"service", false, text("Only from the server itself", "postgres", "redis")}}},
		{method: "GET", path: "/api/v1/openapi.json", handler: s.handleOpenAPI, keys: true, effect: effectRead, capabilities: []string{"platform.read"},
			summary: "This description of the API"},

		{method: "GET", path: "/api/v1/status", handler: s.handleStatus, keys: true, tool: "redgres_status", effect: effectRead, capabilities: []string{"platform.read"}, isUse: notLive,
			summary: "Health of PostgreSQL, PgBouncer, Redis and Redgres, and what needs a look on this server", detail: "findings is what the owner is told about too, the most important first. level is serious for something that does not work or soon will not, look for the rest, and note for something that only happened. since is when it began. params holds the numbers of a finding, and the address of a sign-in only for a key with audit.read.", answer: answers[statusBody]()},
		{method: "GET", path: "/api/v1/backup", handler: s.handleBackup, keys: true, tool: "redgres_backup_status", effect: effectRead, capabilities: []string{"platform.read"},
			summary: "Last backup, restore test and copy on another machine", answer: answers[backupBody]()},
		{method: "GET", path: "/api/v1/settings/changes", handler: s.handleChangeSwitches, keys: true, tool: "redgres_change_switches", effect: effectRead, capabilities: []string{"platform.read"},
			summary: "Which kinds of data changes are allowed", detail: "Only the owner can turn a switch on, in the console under Settings.", answer: answers[changeSwitchesBody]()},
		{method: "GET", path: "/api/v1/storage", handler: s.handleStorage, keys: true, tool: "redgres_storage", effect: effectRead, capabilities: []string{"platform.read"},
			summary: "Free disk space, and the limits of the logs and the audit log", detail: "logs.used is null when the logs could not be measured. Only the owner can change the limits, in the console under Settings.", answer: answers[storageBody]()},
		{method: "GET", path: "/api/v1/server/stats", handler: s.handleServerStats, keys: true, tool: "redgres_server_stats", effect: effectRead, capabilities: []string{"platform.read"}, stored: true, isUse: notLive,
			summary: "Processor, memory, disks, network, services and the busiest processes of the server", detail: "Rates and percentages are averages of the last seconds. What could not be measured is null.", answer: answers[serverStatsBody]()},
		{method: "GET", path: "/api/v1/server/stats/history", handler: s.handleServerHistory, keys: true, effect: effectRead, capabilities: []string{"platform.read"}, isUse: notLive,
			summary: "The last hour of the server, one point every ten seconds", detail: "A missing point means that nothing was measured then.", answer: answers[serverHistoryBody]()},
		{method: "GET", path: "/api/v1/server/care", handler: s.handleServerCare, keys: true, tool: "redgres_server_care", effect: effectRead, capabilities: []string{"platform.read"}, stored: true, isUse: notLive,
			summary: "Updates, what can be cleaned up, and the last action on the server", detail: "state is what the last look found, and state.at says when that was; state.outdated means that it was done by another version of Redgres, so a new look can find more. In state.packages, image marks the container of Redis, which is no package of the system; state.redis_unknown means that Redis did not answer, so nobody knows whether it needs an update; state.redis_users_in_memory means that a restart would delete the users of Redis, so its update waits. In state.clean, wait_seconds says how long the memory still has to wait after it was freed. state.release.notes is what the installed release of Redgres and the newer ones say about themselves; the section upgrade is what the owner has to know before an upgrade. Only the owner can start an action, in the console under Server.", answer: answers[serverCareBody]()},
		{method: "GET", path: "/api/v1/operations/{id}", handler: s.handleGetOperation, keys: true, tool: "redgres_operation", effect: effectRead, capabilities: []string{"platform.read"},
			summary: "State of a task that runs in the background", detail: "Duplicating a database answers at once with the id of such a task. Ask again every few seconds until status is succeeded, failed or indeterminate.", answer: answers[operationGetBody]()},
		{method: "GET", path: "/api/v1/search", handler: s.handleSearch, keys: true, tool: "redgres_search", effect: effectRead, capabilities: []string{"platform.read", "postgres.read", "redis.read"},
			summary: "Find databases and Redis ACL users by name", answer: answers[searchResponse](),
			query: []queryParam{
				{"q", true, text("Part of a name, 1 to 128 characters")},
				{"limit", false, number("Results in each group. Default 20", 1, maxSearchLimit)},
			}},

		{method: "GET", path: "/api/v1/logs", handler: s.handleLogSources, keys: true, tool: "redgres_log_sources", effect: effectRead, capabilities: []string{"platform.logs"},
			summary: "The logs of this server that can be read", answer: answers[logSourcesBody]()},
		{method: "GET", path: "/api/v1/logs/{source}", handler: s.handleLogRead, keys: true, tool: "redgres_read_log", effect: effectRead, capabilities: []string{"platform.logs"}, stored: true,
			isUse:   func(r *http.Request) bool { return !r.URL.Query().Has("after") }, // an open page asks every two seconds
			summary: "Read one log, oldest line first", detail: "Without before or after it returns the newest lines. Send older as before to go back, and newest as after to get only new lines.", answer: answers[logPageBody](),
			query: []queryParam{
				{"limit", false, number("Lines. Default 200", 1, hostlogs.MaxLimit)},
				{"level", false, text("This level and worse", "error", "warning", "info", "debug")},
				{"q", false, text("Only lines with this text, at most 200 characters")},
				{"since", false, text("Only lines from this long ago until now", "15m", "1h", "24h", "7d")},
				{"before", false, text("Position from an earlier answer")},
				{"after", false, text("Position from an earlier answer")},
			}},
		{method: "GET", path: "/api/v1/audit", handler: s.handleAuditEvents, keys: true, tool: "redgres_audit_log", effect: effectRead, capabilities: []string{"audit.read"}, isUse: notLive,
			summary: "Who did what in Redgres, newest first", answer: answers[auditEventsBody](),
			query: []queryParam{
				{"limit", false, number("Events", 1, audit.MaxListLimit)},
				{"cursor", false, text("next_cursor from the answer before")},
			}},

		{method: "GET", path: "/api/v1/postgres/databases", handler: s.handlePostgresDatabases, keys: true, tool: "redgres_list_databases", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "List the project databases", detail: "Measuring hundreds of databases takes seconds.", answer: answers[postgresListBody](),
			query: []queryParam{{"wait", false, text("false: do not wait for every size. sizes_pending then says that some are missing. Default true", "true", "false")}}},
		{method: "POST", path: "/api/v1/postgres/databases", handler: s.handlePostgresDatabasesCreate, action: "postgres.database.create", keys: true, tool: "redgres_create_database", effect: effectAdd, secret: true, long: true, capabilities: []string{"postgres.provision"},
			summary: "Create a database with its own role", detail: "The answer holds the password of the role and the connection addresses. " + pooledNeeds, body: answers[postgresCreateRequest](), answer: answers[postgresRevealResponse](), created: http.StatusCreated},
		{method: "GET", path: "/api/v1/postgres/databases/{db}", handler: s.handlePostgresDatabase, keys: true, tool: "redgres_get_database", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "Size, owner and security of one database", detail: "managed is false when its user was made by hand. Then no password, copy, deletion or download is possible until the owner of the server hands the user over; the page of the database shows the command, when can_take_over is true. size_bytes is null for a database that the console may not open. connection_limit is null for a user without a limit.", answer: answers[postgresDetailsBody]()},
		{method: "DELETE", path: "/api/v1/postgres/databases/{db}", handler: s.handlePostgresDatabaseDrop, action: "postgres.database.drop", keys: true, tool: "redgres_drop_database", effect: effectDestroy, long: true, change: changes.Drop, capabilities: []string{"postgres.destructive"},
			summary: "Delete a database with all its data and its role", detail: "No key can bring it back. The owner can, for 30 days, on the page Backup and restore, when Redgres made the database. Redgres refuses without a backup from the last 24 hours that passed its restore test and was copied to another machine.", body: answers[postgresDropRequest](), answer: answers[postgresDropResponse]()},
		{method: "POST", path: "/api/v1/postgres/databases/{db}/duplicate", handler: s.handlePostgresDatabasesDuplicate, action: "postgres.database.duplicate", keys: true, tool: "redgres_duplicate_database", effect: effectAdd, capabilities: []string{"postgres.provision"},
			summary: "Copy a database under a new name with a new role", detail: "It runs in the background. Follow it with the id in the answer.", body: answers[postgresDuplicateRequest](), answer: answers[postgresDuplicateAcceptedBody](), created: http.StatusAccepted},
		{method: "POST", path: "/api/v1/postgres/databases/{db}/truncate", handler: s.handlePostgresDatabaseTruncate, action: "postgres.database.truncate", keys: true, tool: "redgres_empty_database", effect: effectDestroy, long: true, change: changes.Truncate, capabilities: []string{"postgres.destructive"},
			summary: "Delete all rows of all tables in a database", detail: "The tables stay. It cannot be undone.", body: answers[postgresTruncateRequest](), answer: answers[postgresTruncateResponse]()},
		{method: "GET", path: "/api/v1/postgres/databases/{db}/connection", handler: s.handlePostgresConnection, keys: true, tool: "redgres_database_connection", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "How to connect to a database, without its password", detail: pooledNeeds, answer: answers[postgresConnectionBody]()},
		{method: "POST", path: "/api/v1/postgres/databases/{db}/connection/reveal", handler: s.handlePostgresConnectionReveal, action: "postgres.credential.reveal", keys: true, tool: "redgres_reveal_database_password", effect: effectRead, secret: true, capabilities: []string{"postgres.credentials"},
			summary: "Show the password of a database", detail: "Only one that PostgreSQL still takes. Otherwise the answer is a conflict, and the database needs a new one. With unchecked, PostgreSQL could not be asked, and the password may be an old one. " + pooledNeeds, answer: answers[postgresRevealResponse]()},
		{method: "POST", path: "/api/v1/postgres/databases/{db}/credentials/rotate", handler: s.handlePostgresCredentialsRotate, action: "postgres.credential.rotate", keys: true, tool: "redgres_rotate_database_password", effect: effectChange, secret: true, long: true, capabilities: []string{"postgres.credentials"},
			summary: "Give a database a new password", detail: "The answer holds the new one. The old one stops working at once, so every program that uses it needs the new one. " + pooledNeeds, body: answers[postgresRotateRequest](), answer: answers[postgresRevealResponse]()},
		{method: "PUT", path: "/api/v1/postgres/databases/{db}/connection-limit", handler: s.handlePostgresConnectionLimit, action: "postgres.role.limit", keys: true, tool: "redgres_set_connection_limit", effect: effectChange, capabilities: []string{"postgres.provision"},
			summary: "Change how many connections the user of a database may hold", detail: "It counts for every database of that user. Connections that are open stay open.", body: answers[postgresConnectionLimitRequest](), answer: answers[postgresConnectionLimitResponse]()},
		{method: "GET", path: "/api/v1/postgres/databases/{db}/tables", handler: s.handlePostgresTables, keys: true, tool: "redgres_list_tables", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "List the tables of a database", detail: "readable is false for a table on which the user of the database has no rights, because it belongs to somebody else.", answer: answers[postgresTablesBody]()},
		{method: "GET", path: tablePathPrefix + "/primary-key", handler: s.handlePostgresPrimaryKey, keys: true, tool: "redgres_table_primary_key", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "The columns of a table's primary key", answer: answers[postgresPrimaryKeyBody]()},
		{method: "GET", path: tablePathPrefix + "/rows", handler: s.handlePostgresRows, keys: true, tool: "redgres_read_rows", effect: effectRead, stored: true, capabilities: []string{"postgres.read"},
			summary: "Read the rows of a table", detail: "Each row has a reference, listed in the field refs, that is needed to change or delete it. Long values are shortened, and the field cut lists them. Read the row alone to see more of them.", answer: answers[postgresRowsBody](),
			query: []queryParam{
				{"q", false, text("Only rows with this text, at most 128 characters")},
				{"column", false, text("Look for q in this column only")},
				{"sort", false, text("Sort by this column")},
				{"dir", false, text("Direction of the sort", "asc", "desc")},
				{"offset", false, &jsonschema.Schema{Type: "integer", Description: "Rows to skip", Minimum: jsonschema.Ptr(0.0)}},
				{"limit", false, number("Rows. Default 50", 1, 500)},
			}},
		{method: "GET", path: tablePathPrefix + "/row", handler: s.handlePostgresRow, keys: true, tool: "redgres_read_row", effect: effectRead, stored: true, capabilities: []string{"postgres.read"},
			summary: "Read one row with its long values", answer: answers[postgresRowBody](),
			query: []queryParam{{"ref", true, text("Reference from the answer that listed the rows")}}},
		{method: "POST", path: tablePathPrefix + "/rows", handler: s.handlePostgresRowInsert, action: "postgres.rows.insert", keys: true, tool: "redgres_insert_row", effect: effectAdd, long: true, change: changes.RowEdit, capabilities: []string{"postgres.destructive"},
			summary: "Add a row to a table", body: answers[postgresRowInsertRequest](), answer: answers[postgresRowInsertResponse](), created: http.StatusCreated},
		{method: "PATCH", path: tablePathPrefix + "/rows", handler: s.handlePostgresRowsUpdate, action: "postgres.rows.update", keys: true, tool: "redgres_update_rows", effect: effectChange, long: true, change: changes.RowEdit, capabilities: []string{"postgres.destructive"},
			summary: "Change values in rows of a table", detail: "The old values are not kept.", body: answers[postgresRowsUpdateRequest](), answer: answers[postgresRowsUpdateResponse]()},
		{method: "DELETE", path: tablePathPrefix + "/rows", handler: s.handlePostgresRowsDelete, action: "postgres.rows.delete", keys: true, tool: "redgres_delete_rows", effect: effectDestroy, long: true, change: changes.RowDelete, capabilities: []string{"postgres.destructive"},
			summary: "Delete rows of a table", detail: "It cannot be undone.", body: answers[postgresRowsDeleteRequest](), answer: answers[postgresRowsDeleteResponse]()},
		{method: "POST", path: tablePathPrefix + "/truncate", handler: s.handlePostgresTableTruncate, action: "postgres.table.truncate", keys: true, tool: "redgres_empty_table", effect: effectDestroy, long: true, change: changes.Truncate, capabilities: []string{"postgres.destructive"},
			summary: "Delete all rows of a table", detail: "The table stays. It cannot be undone.", body: answers[postgresTableTruncateRequest](), answer: answers[okResponse]()},
		{method: "GET", path: "/api/v1/postgres/status", handler: s.handlePostgresStatus, keys: true, tool: "redgres_postgres_status", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "Version, uptime and connections of PostgreSQL and PgBouncer", answer: answers[postgresStatusBody]()},
		{method: "GET", path: "/api/v1/postgres/security", handler: s.handlePostgresSecurity, keys: true, tool: "redgres_postgres_security", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "Open databases, missing passwords and current connections", answer: answers[postgresSecurityBody]()},
		{method: "GET", path: "/api/v1/postgres/access", handler: s.handlePostgresAccess, keys: true, tool: "redgres_postgres_access", effect: effectRead, capabilities: []string{"postgres.read"},
			summary: "Whether other computers may connect to PostgreSQL, and which", detail: "Only the owner can change it, in the console under Settings.", answer: answers[postgresAccessBody]()},
		{method: "GET", path: "/api/v1/postgres/extensions", handler: s.handlePostgresExtensions, keys: true, tool: "redgres_postgres_extensions", effect: effectRead, capabilities: []string{"postgres.read"}, stored: true, isUse: notLive,
			summary: "The extensions that PostgreSQL can get here, and the project databases each is on in", detail: "extensions is a fixed list. installed says that the files of an extension are on this server, and version which version PostgreSQL would turn on. databases of an extension are the project databases it is on in, each with the version it has there: that one can be older than version, because an update of the package does not change it. update is a newer package of it that waits in the updates of this server, or null. package is what an installation would bring, as the last look at the server found it (looked_at); why says what is in its way: sources means that the package sources of this server do not offer it, update that it needs the updates of this server first. preload names the library that PostgreSQL has to load at its start before the extension works, and loaded says whether it did. At the top, databases has every project database: known is false when it could not be asked, and others are extensions that somebody added there by hand. postgres is false when PostgreSQL did not answer; then nobody knows where an extension is on. available is false where the console cannot change anything, and reason says why. Only the owner can install an extension, turn it on, update it in a database or turn it off, in the console under PostgreSQL.", answer: answers[postgresExtensionsBody](),
			query: []queryParam{{"wait", false, text("false: do not wait until hundreds of databases have answered. pending then says that they are still being asked. Default true", "true", "false")}}},
		{method: "GET", path: "/api/v1/postgres/activity", handler: s.handlePostgresActivity, keys: true, tool: "redgres_postgres_activity", effect: effectRead, capabilities: []string{"postgres.read"}, stored: true, isUse: notLive,
			summary: "What makes PostgreSQL slow right now: long queries, who waits for whom, forgotten transactions and the connections in use", detail: "sessions has the queries that run for more than a second, the transactions in which nothing has run for more than a minute, every session that another one waits for, and the ones that hold many locks once half of the room for them is taken. All databases share that room (locks.percent), and when it is full every website gets errors. blocked_by are the process numbers (pid) that hold a session back; 0 is a prepared transaction that was never finished. who says what a session belongs to: project is a website, by_hand one whose user somebody made by hand, so Redgres has no rights on it, and all others are PostgreSQL, Redgres or an administrator. state is running, open (a transaction in which nothing runs), idle or unknown. waits is lock, disk, client, timer, internal or empty. query is the start of the query that runs or ran last, with every text in quotes left out; a key gets it only where who is project, in a database that the console manages. sees_all is false when PostgreSQL hides the sessions of other roles from Redgres. Only the owner can stop a query or a connection, in the console under PostgreSQL, Activity.", answer: answers[postgresActivityBody]()},
		{method: "GET", path: "/api/v1/postgres/activity/queries", handler: s.handlePostgresSlowQueries, keys: true, tool: "redgres_postgres_slow_queries", effect: effectRead, capabilities: []string{"postgres.read"}, stored: true, isUse: notLive,
			summary: "The queries of the project databases that took the most time together", detail: "state is on when PostgreSQL counts its queries. off means that it has not loaded pg_stat_statements, and hidden that it counts, but Redgres cannot read it yet; the owner turns it on in the console under PostgreSQL, Extensions. since is when the counters began. Times are milliseconds. A query stands for all with the same text and other values.", answer: answers[postgresSlowQueriesBody]()},
		{method: "GET", path: "/api/v1/postgres/activity/tables", handler: s.handlePostgresLargestTables, keys: true, tool: "redgres_postgres_largest_tables", effect: effectRead, long: true, capabilities: []string{"postgres.read"}, stored: true, isUse: notLive,
			summary: "The largest tables of all project databases", detail: "size_bytes includes index_bytes. A table with partitions counts as one. dead_rows were deleted or replaced and still take room; vacuum_late says that there are far more of them than PostgreSQL normally leaves. unknown lists databases that could not be measured, so a large table can be missing.", answer: answers[postgresLargestTablesBody]()},
		{method: "POST", path: "/api/v1/postgres/activity/cancel", handler: s.handlePostgresQueryCancel, action: "postgres.activity.cancel", console: consoleStop, effect: effectDestroy, capabilities: []string{"postgres.destructive"},
			summary: "Cancel a query of a project", detail: "Its connection stays. PostgreSQL takes back what its open transaction changed. Redgres refuses when the query has ended in the meantime.", body: answers[postgresActivityStopRequest](), answer: answers[postgresActivityStopResponse]()},
		{method: "POST", path: "/api/v1/postgres/activity/end", handler: s.handlePostgresConnectionEnd, action: "postgres.activity.end", console: consoleStop, effect: effectDestroy, capabilities: []string{"postgres.destructive"},
			summary: "End a connection of a project", detail: "PostgreSQL takes back what its open transaction changed. Redgres refuses when the connection does something else by now.", body: answers[postgresActivityStopRequest](), answer: answers[postgresActivityStopResponse]()},

		{method: "GET", path: "/api/v1/redis/status", handler: s.handleRedisStatus, keys: true, tool: "redgres_redis_status", effect: effectRead, capabilities: []string{"redis.read"},
			summary: "Version, memory and number of keys of Redis", answer: answers[redisStatusBody]()},
		{method: "GET", path: "/api/v1/redis/presets", handler: s.handleRedisPresets, keys: true, tool: "redgres_redis_presets", effect: effectRead, capabilities: []string{"redis.read"},
			summary: "The ready-made permissions for Redis ACL users", answer: answers[redisPresetsBody]()},
		{method: "GET", path: "/api/v1/redis/commands", handler: s.handleRedisCommands, keys: true, tool: "redgres_redis_commands", effect: effectRead, capabilities: []string{"redis.read"},
			summary: "The commands a Redis ACL user can be given", answer: answers[redisCommandsBody]()},
		{method: "GET", path: "/api/v1/redis/users", handler: s.handleRedisUsers, keys: true, tool: "redgres_list_redis_users", effect: effectRead, capabilities: []string{"redis.read"},
			summary: "List the Redis ACL users", detail: "They are sorted by name. While truncated is true, send next_cursor as cursor to get those that follow.", answer: answers[redisUsersListBody](),
			query: []queryParam{
				{"q", false, text("Only users with this in their name, at most 128 characters")},
				{"cursor", false, text("next_cursor from the answer before")},
				{"limit", false, number("Users. Default 500", 1, redisadmin.MaxUserPage)},
			}},
		{method: "POST", path: "/api/v1/redis/users", handler: s.handleRedisUsersCreate, action: "redis.user.create", keys: true, tool: "redgres_create_redis_user", effect: effectAdd, secret: true, capabilities: []string{"redis.provision"},
			summary: "Create a Redis ACL user", detail: "The answer holds the password. With one_time it was not saved, and cannot be shown again.", body: answers[redisCreateRequest](), answer: answers[redisUserCreateResponse](), created: http.StatusCreated},
		{method: "GET", path: "/api/v1/redis/users/{username}", handler: s.handleRedisUser, keys: true, tool: "redgres_get_redis_user", effect: effectRead, capabilities: []string{"redis.read"},
			summary: "Permissions of one Redis ACL user", answer: answers[redisUserBody]()},
		{method: "PATCH", path: "/api/v1/redis/users/{username}", handler: s.handleRedisUserPatch, action: "redis.user.update", keys: true, tool: "redgres_update_redis_user", effect: effectChange, capabilities: []string{"redis.provision"},
			summary: "Change what a Redis ACL user may do", detail: "The new permissions replace the old ones. When by_hand of the user names rules, send those that may go in drop_rules.", body: answers[redisPatchRequest](), answer: answers[redisUserEnableResponse]()},
		{method: "DELETE", path: "/api/v1/redis/users/{username}", handler: s.handleRedisUserDelete, action: "redis.user.delete", keys: true, tool: "redgres_delete_redis_user", effect: effectDestroy, capabilities: []string{"redis.destructive"},
			summary: "Delete a Redis ACL user", detail: "Programs that sign in with it stop working. The keys it wrote stay.", body: answers[redisDeleteRequest](), answer: answers[redisUserDeleteResponse]()},
		{method: "POST", path: "/api/v1/redis/users/{username}/enable", handler: s.handleRedisUserEnable, action: "redis.user.enable", keys: true, tool: "redgres_enable_redis_user", effect: effectChange, capabilities: []string{"redis.provision"},
			summary: "Let a Redis ACL user sign in again", answer: answers[redisUserEnableResponse]()},
		{method: "POST", path: "/api/v1/redis/users/{username}/disable", handler: s.handleRedisUserDisable, action: "redis.user.disable", keys: true, tool: "redgres_disable_redis_user", effect: effectChange, capabilities: []string{"redis.provision"},
			summary: "Stop a Redis ACL user from signing in", detail: "Its open connections end too.", answer: answers[redisUserEnableResponse]()},
		{method: "GET", path: "/api/v1/redis/users/{username}/connection", handler: s.handleRedisUserConnection, keys: true, tool: "redgres_redis_user_connection", effect: effectRead, capabilities: []string{"redis.read"},
			summary: "How to connect as a Redis ACL user, without its password", answer: answers[redisConnectionBody]()},
		{method: "POST", path: "/api/v1/redis/users/{username}/connection/reveal", handler: s.handleRedisUserReveal, action: "redis.user.reveal", keys: true, tool: "redgres_reveal_redis_user_password", effect: effectRead, secret: true, capabilities: []string{"redis.credentials"},
			summary: "Show the password of a Redis ACL user", detail: "Only one that Redgres saved and that still works. Otherwise the user needs a new one.", answer: answers[redisRevealResponse]()},
		{method: "POST", path: "/api/v1/redis/users/{username}/credentials/rotate", handler: s.handleRedisUserRotate, action: "redis.user.rotate", keys: true, tool: "redgres_rotate_redis_user_password", effect: effectChange, secret: true, capabilities: []string{"redis.credentials"},
			summary: "Give a Redis ACL user a new password", detail: "The old one stops working at once. The answer holds the new one. With one_time it was not saved, and cannot be shown again. Without a body, connections that are open stay open.", body: answers[redisRotateRequest](), answer: answers[redisUserRotateResponse]()},
		{method: "GET", path: "/api/v1/redis/users/{username}/refused", handler: s.handleRedisUserRefused, keys: true, tool: "redgres_redis_user_refused", effect: effectRead, stored: true, capabilities: []string{"redis.read"},
			summary: "What Redis refused a Redis ACL user lately", detail: "From the list that Redis keeps in its memory: at most 128 entries of all users, and none from before its last start.", answer: answers[redisRefusedBody]()},
		{method: "GET", path: "/api/v1/redis/users/{username}/keys", handler: s.handleRedisUserKeys, keys: true, tool: "redgres_redis_user_keys", effect: effectRead, capabilities: []string{"redis.read"},
			summary: "How many keys a Redis ACL user has, and the memory they take", answer: answers[redisUserKeysBody]()},
		{method: "POST", path: "/api/v1/redis/users/{username}/keys/clear", handler: s.handleRedisUserKeysClear, action: "redis.keys.clear", keys: true, tool: "redgres_clear_redis_user_keys", effect: effectDestroy, long: true, change: changes.RedisDelete, capabilities: []string{"redis.destructive"},
			summary: "Delete all keys below the prefix of a Redis ACL user", detail: "It cannot be undone. The user stays.", body: answers[redisClearRequest](), answer: answers[redisClearResponse]()},
		{method: "GET", path: "/api/v1/redis/keys/groups", handler: s.handleRedisKeyGroups, keys: true, tool: "redgres_redis_key_groups", effect: effectRead, stored: true, capabilities: []string{"redis.read"},
			summary: "Count the Redis keys by the parts of their names", answer: answers[redisKeyGroupsBody](),
			query: []queryParam{{"prefix", false, text("Only keys that begin with this, such as shop:")}}},
		{method: "GET", path: "/api/v1/redis/keys", handler: s.handleRedisKeys, keys: true, tool: "redgres_list_redis_keys", effect: effectRead, stored: true, capabilities: []string{"redis.read"},
			summary: "List Redis keys with type, expiry and size", detail: "Each key has an id that the other calls need. Send cursor again until it comes back empty.", answer: answers[redisKeysBody](),
			query: []queryParam{
				{"prefix", false, text("Only keys that begin with this")},
				{"q", false, text("Only keys with this text in their name")},
				{"type", false, text("Only keys of this type", redisadmin.TypeString, redisadmin.TypeHash, redisadmin.TypeList, redisadmin.TypeSet, redisadmin.TypeZSet, redisadmin.TypeStream)},
				{"cursor", false, text("cursor from the answer before")},
				{"limit", false, number("Keys. Default 50", 1, redisadmin.MaxKeyPage)},
			}},
		{method: "DELETE", path: "/api/v1/redis/keys", handler: s.handleRedisKeysDelete, action: "redis.keys.delete", keys: true, tool: "redgres_delete_redis_keys", effect: effectDestroy, change: changes.RedisDelete, capabilities: []string{"redis.destructive"},
			summary: "Delete Redis keys", detail: "It cannot be undone.", body: answers[redisKeysDeleteRequest](), answer: answers[redisKeysDeleteResponse]()},
		{method: "GET", path: "/api/v1/redis/keys/value", handler: s.handleRedisKeyValue, keys: true, tool: "redgres_read_redis_key", effect: effectRead, stored: true, capabilities: []string{"redis.read"},
			summary: "Read the value of a Redis key", detail: "text holds a string. The other types come as entries, at most 100 at a time.", answer: answers[redisKeyValueBody](),
			query: []queryParam{
				{"id", true, text("The id of the key from the list of keys")},
				{"cursor", false, text("cursor from the answer before")},
			}},
		{method: "PATCH", path: "/api/v1/redis/keys/value", handler: s.handleRedisKeyEdit, action: "redis.keys.update", keys: true, tool: "redgres_edit_redis_key", effect: effectChange, change: changes.RedisEdit, capabilities: []string{"redis.destructive"},
			summary: "Change the value of a Redis key", detail: "The old values are not kept.", body: answers[redisKeyEditRequest](), answer: answers[redisKeyEditResponse]()},
		{method: "PATCH", path: "/api/v1/redis/keys/expiry", handler: s.handleRedisKeyExpiry, action: "redis.keys.expire", keys: true, tool: "redgres_set_redis_key_expiry", effect: effectChange, change: changes.RedisEdit, capabilities: []string{"redis.destructive"},
			summary: "Set or remove the expiry of a Redis key", body: answers[redisKeyExpiryRequest](), answer: answers[redisKeyExpiryResponse]()},

		{method: "POST", path: "/api/v1/auth/login", handler: s.handleLogin, action: auth.SignInRefused, public: true, console: consoleSession, effect: effectChange,
			summary: "Sign in to the console"},
		{method: "POST", path: "/api/v1/auth/login/code", handler: s.handleLoginCode, action: auth.CodeRefused, public: true, console: consoleSession, effect: effectChange,
			summary: "Second step of the sign-in: a code of the app, or a recovery code"},
		{method: "POST", path: "/api/v1/auth/confirm", handler: s.handleConfirm, action: "owner.confirm", console: consoleSession, effect: effectChange, created: http.StatusNoContent,
			summary: "Type the owner password again, to see saved passwords for 30 minutes"},
		{method: "GET", path: "/api/v1/auth/two-step", handler: s.handleTwoStep, console: consoleTwoStep, effect: effectRead,
			summary: "Whether the sign-in asks for a code"},
		{method: "POST", path: "/api/v1/auth/two-step/start", handler: s.handleTwoStepStart, action: "owner.two_step.on", console: consoleTwoStep, effect: effectChange,
			summary: "Make the key for the authenticator app"},
		{method: "POST", path: "/api/v1/auth/two-step/on", handler: s.handleTwoStepOn, action: "owner.two_step.on", console: consoleTwoStep, effect: effectChange,
			summary: "Turn the second step on with a code of the app"},
		{method: "POST", path: "/api/v1/auth/two-step/off", handler: s.handleTwoStepOff, action: "owner.two_step.off", console: consoleTwoStep, effect: effectChange, created: http.StatusNoContent,
			summary: "Turn the second step off"},
		{method: "POST", path: "/api/v1/auth/two-step/recovery-codes", handler: s.handleRecoveryCodes, action: "owner.recovery_codes.new", console: consoleTwoStep, effect: effectChange,
			summary: "Make ten new recovery codes"},
		{method: "POST", path: "/api/v1/setup/check", handler: s.handleSetupCheck, unlogged: unloggedLook, public: true, console: consoleSetup, effect: effectChange, created: http.StatusNoContent,
			summary: "Check that a setup link still works"},
		{method: "POST", path: "/api/v1/setup", handler: s.handleSetup, action: "owner.create", public: true, console: consoleSetup, effect: effectChange,
			summary: "Create the owner with a setup link"},
		{method: "POST", path: "/api/v1/setup/file", handler: s.handleSetupFile, unlogged: unloggedSetupFile, public: true, console: consoleSetup, effect: effectChange,
			summary: "Begin to send a backup file to a new server"},
		{method: "PUT", path: "/api/v1/setup/file", handler: s.handleSetupFilePiece, unlogged: unloggedSetupFile, public: true, console: consoleSetup, effect: effectChange,
			summary: "Send one piece of the backup file"},
		{method: "GET", path: "/api/v1/setup/file", handler: s.handleSetupFileState, public: true, console: consoleSetup, effect: effectRead,
			summary: "How far the file and its restore are"},
		{method: "POST", path: "/api/v1/auth/logout", handler: s.handleLogout, action: "owner.logout", console: consoleSession, effect: effectChange,
			summary: "Sign out of the console"},
		{method: "POST", path: "/api/v1/auth/password", handler: s.handleOwnerChangePassword, action: "owner.password_change", console: "With the owner password a key would own the server.", effect: effectChange,
			summary: "Change the owner password"},
		{method: "GET", path: "/api/v1/session", handler: s.handleSession, console: consoleSession, effect: effectRead,
			summary: "The session of the console"},
		{method: "GET", path: "/api/v1/api-keys", handler: s.handleAPIKeys, console: consoleKeys, effect: effectRead, capabilities: []string{"platform.keys"},
			summary: "List the API keys"},
		{method: "POST", path: "/api/v1/api-keys", handler: s.handleAPIKeyCreate, action: "apikey.create", console: consoleKeys, effect: effectAdd, secret: true, capabilities: []string{"platform.keys"},
			summary: "Make an API key"},
		{method: "DELETE", path: "/api/v1/api-keys/{id}", handler: s.handleAPIKeyDelete, action: "apikey.delete", console: consoleKeys, effect: effectDestroy, capabilities: []string{"platform.keys"},
			summary: "Delete an API key"},
		{method: "PUT", path: "/api/v1/settings/changes/{name}", handler: s.handleChangeSwitchSet, action: "settings.change", console: consoleSwitches, effect: effectChange, capabilities: []string{"platform.settings"},
			summary: "Allow a kind of data change or stop it"},
		{method: "PUT", path: "/api/v1/postgres/access", handler: s.handlePostgresAccessSet, action: accessAction, console: consoleAccess, effect: effectChange, capabilities: []string{"platform.network"},
			summary: "Open PostgreSQL to other computers or close it"},
		{method: "PUT", path: "/api/v1/storage/logs", handler: s.handleStorageLogsSet, action: "settings.storage", console: consoleStorage, effect: effectChange, capabilities: []string{"platform.settings"},
			summary: "Set how much space the logs of the server may take"},
		{method: "PUT", path: "/api/v1/storage/audit", handler: s.handleStorageAuditSet, action: "settings.storage", console: consoleStorage, effect: effectChange, capabilities: []string{"platform.settings"},
			summary: "Set how long the audit log is kept"},
		{method: "GET", path: "/api/v1/server/care/output", handler: s.handleServerCareOutput, console: consoleOutput, effect: effectRead, capabilities: []string{"platform.settings"}, isUse: notLive,
			summary: "The end of what the last action on the server printed"},
		{method: "GET", path: "/api/v1/terminal", handler: s.handleTerminal, console: consoleTerminal, effect: effectRead, capabilities: []string{"platform.terminal"},
			summary: "Whether a terminal can be opened"},
		{method: "POST", path: "/api/v1/terminal/open", handler: s.handleTerminalOpen, action: "terminal.open", console: consoleTerminal, effect: effectChange, long: true, capabilities: []string{"platform.terminal"},
			summary: "Open the terminal"},
		{method: "GET", path: "/api/v1/terminal/stream", handler: s.handleTerminalStream, console: consoleTerminal, effect: effectChange, capabilities: []string{"platform.terminal"},
			summary: "Input and output of the terminal"},
		{method: "POST", path: "/api/v1/terminal/end", handler: s.handleTerminalEnd, action: "terminal.end", console: consoleTerminal, effect: effectChange, long: true, capabilities: []string{"platform.terminal"},
			summary: "End the terminal"},
		{method: "POST", path: "/api/v1/tools/{tool}/launch", handler: s.handleToolLaunch, action: "tools.launch", console: consoleTools, effect: effectChange, capabilities: []string{"platform.network"},
			summary: "Open pgAdmin or Redis Insight"},
		{method: "POST", path: "/api/v1/tools/pgadmin/credentials/reveal", handler: s.handlePgAdminReveal, action: "tools.pgadmin.reveal", console: consoleTools, effect: effectRead, secret: true, capabilities: []string{"platform.network"},
			summary: "Show the sign-in of pgAdmin"},
		{method: "GET", path: "/api/v1/domain", handler: s.handleDomainGet, console: consoleDomain, effect: effectRead, capabilities: []string{"platform.network"},
			summary: "State of the domain"},
		{method: "GET", path: "/api/v1/domain/health", handler: s.handleDomainHealth, console: consoleDomain, effect: effectRead, capabilities: []string{"platform.network"},
			summary: "What the domain shows right now: the certificate, the Cloudflare token and the door"},
		{method: "GET", path: "/api/v1/domain/oauth/callback", handler: s.handleDomainOAuthCallback, public: true, console: consoleDomain, effect: effectChange, long: true,
			summary: "Return from the Cloudflare sign-in"},
	}
	for _, care := range []struct {
		action  servercare.Action
		effect  effect
		summary string
	}{
		{servercare.Check, effectChange, "Look for updates and for what can be cleaned up"},
		{servercare.Update, effectChange, "Install the updates of the system and of Redis"},
		{servercare.Clean, effectDestroy, "Remove what nothing on the server needs any more"},
		{servercare.Restart, effectChange, "Restart one service"},
		{servercare.Reboot, effectChange, "Restart the server"},
		{servercare.Upgrade, effectChange, "Install the newest release of Redgres"},
		{servercare.ExtensionInstall, effectChange, "Install an extension of PostgreSQL"},
		{servercare.ExtensionOn, effectChange, "Turn an extension of PostgreSQL on in a project database"},
		{servercare.ExtensionOff, effectDestroy, "Turn an extension of PostgreSQL off in a project database"},
		{servercare.ExtensionLoad, effectChange, "Let PostgreSQL load an extension at its start, and restart PostgreSQL"},
		{servercare.ExtensionUpdate, effectChange, "Give an extension of PostgreSQL its installed version in project databases"},
	} {
		e := endpoint{method: "POST", path: "/api/v1/server/care/" + string(care.action), handler: s.handleServerCareAction(care.action), summary: care.summary,
			console: consoleCare, effect: care.effect, capabilities: []string{"platform.settings"}}
		if care.action == servercare.Check {
			e.unlogged = unloggedLook
		} else {
			e.action = careAction(servercare.Request{Action: care.action})
		}
		list = append(list, e)
	}
	list = append(list, endpoint{method: "GET", path: "/api/v1/backups", handler: s.handleBackups, summary: "The backups of this server, and what is being done with them",
		console: consoleBackups, effect: effectRead, capabilities: []string{"platform.settings"}, isUse: notLive})
	for _, one := range []struct {
		method, path, summary string
		effect                effect
		action                string
		handler               http.HandlerFunc
	}{
		{"POST", "/run", "Back up now", effectAdd, auditBackupRun, s.handleBackupRun},
		{"POST", "/stop", "End the backup or the restore under way", effectChange, auditBackupStop, s.handleBackupStop},
		{"PUT", "/schedule", "Choose when backups run by themselves, and for how long they stay", effectChange, auditBackupSchedule, s.handleBackupSchedule},
		{"PUT", "/copies", "Choose the place away from this server that gets a copy of every backup", effectChange, auditCopies, s.handleCopiesSave},
		{"POST", "/copies/key", "The public key for a server with SFTP", effectAdd, auditCopiesKey, s.handleCopiesKey},
		{"POST", "/copies/test", "Write, read and delete a small file at such a place", effectChange, auditCopiesTest, s.handleCopiesTest},
		{"POST", "/copies/send", "Send the newest backup there now", effectAdd, auditCopiesSend, s.handleCopiesSend},
		{"POST", "/copies/off", "Send no copies any more and forget the place", effectDestroy, auditCopies, s.handleCopiesOff},
		{"POST", "/restore", "Restore a database or Redis", effectChange, auditBackupRestore, s.handleBackupRestore},
		{"POST", "/kept/{id}/exchange", "Let what a restore left behind and the present one change places", effectChange, auditBackupExchange, s.handleKeptExchange},
		{"POST", "/kept/{id}/delete", "Delete what a restore left behind", effectDestroy, auditBackupForget, s.handleKeptDelete},
		{"POST", "/{id}/delete", "Delete a backup", effectDestroy, auditBackupDelete, s.handleBackupDelete},
		{"POST", "/{id}/download", "Ask for the file of a backup", effectChange, auditBackupDownload, s.handleBackupDownload},
		{"GET", "/download/{ticket}", "The file of a backup", effectRead, "", s.handleBackupDownloadFile},
		{"POST", "/file", "Begin to send a backup file", effectAdd, auditBackupFile, s.handleBackupFile},
		{"PUT", "/file/{id}", "Send one piece of a backup file", effectAdd, "", s.handleBackupFilePiece},
		{"DELETE", "/file/{id}", "Forget a backup file", effectDestroy, auditBackupUnsend, s.handleBackupFileForget},
		{"POST", "/file/{id}/open", "Unlock and check a backup file", effectAdd, auditBackupOpen, s.handleBackupFileOpen},
	} {
		e := endpoint{method: one.method, path: "/api/v1/backups" + one.path, handler: one.handler, summary: one.summary, action: one.action,
			console: consoleBackups, effect: one.effect, capabilities: []string{"platform.settings"}, long: one.path == "/{id}/download" || one.path == "/copies" || one.path == "/copies/test"}
		if one.method == http.MethodPut && one.path == "/file/{id}" {
			e.unlogged = unloggedPiece
		}
		list = append(list, e)
	}
	for _, one := range []struct {
		method, path, summary string
		effect                effect
		action                string
		handler               http.HandlerFunc
	}{
		{"GET", "", "Who is told when something is wrong with this server", effectRead, "", s.handleAlerts},
		{"PUT", "", "Name this server in the messages, and choose what they are about", effectChange, auditAlertsSettings, s.handleAlertsSet},
		{"POST", "/ways", "Add a way for the messages", effectAdd, auditAlertsAdd, s.handleAlertWayAdd},
		{"PUT", "/ways/{id}", "Change a way for the messages", effectChange, auditAlertsChange, s.handleAlertWaySet},
		{"DELETE", "/ways/{id}", "Remove a way for the messages", effectDestroy, auditAlertsRemove, s.handleAlertWayRemove},
		{"POST", "/ways/{id}/test", "Send a test message", effectChange, auditAlertsTest, s.handleAlertWayTest},
		{"PUT", "/life", "Set the watch service that hears that this server lives", effectChange, auditAlertsLife, s.handleAlertsLifeSet},
		{"POST", "/life/test", "Call the watch service now", effectChange, auditAlertsTest, s.handleAlertsLifeTest},
	} {
		e := endpoint{method: one.method, path: "/api/v1/alerts" + one.path, handler: one.handler, summary: one.summary, action: one.action,
			console: consoleAlerts, effect: one.effect, capabilities: []string{"platform.settings"}}
		if one.effect == effectAdd {
			e.created = http.StatusCreated
		}
		e.long = one.path == "/ways/{id}/test" // a mail server may take its time
		list = append(list, e)
	}
	for _, change := range []struct {
		method, path, summary, action string
		handler                       http.HandlerFunc
	}{
		{"DELETE", "/api/v1/domain", "Disconnect the domain", "domain.disconnect", s.handleDomainDisconnect},
		{"POST", "/api/v1/domain/token", "Save the Cloudflare API token", "domain.token.set", s.handleDomainTokenSet},
		{"POST", "/api/v1/domain/apply", "Set up the domain at Cloudflare", "domain.apply", s.handleDomainApply},
		{"POST", "/api/v1/domain/access-policy", "Set who may open the console", "domain.access.allow", s.handleDomainAccessPolicy},
		{"POST", "/api/v1/domain/confirm-reachable", "Confirm that the domain works", "domain.confirm_reachable", s.handleDomainConfirmReachable},
		{"POST", "/api/v1/domain/oauth-client", "Save the Cloudflare OAuth client", "domain.oauth.client", s.handleDomainOAuthClient},
		{"POST", "/api/v1/domain/oauth/start", "Start the Cloudflare sign-in", "domain.oauth.connect", s.handleDomainOAuthStart},
		{"POST", "/api/v1/domain/tls/issue", "Get certificates for the domain", "domain.tls.issue", s.handleDomainTLSIssue},
		{"POST", "/api/v1/domain/manual/verify", "Check a domain that was set up by hand", "domain.manual.verify", s.handleDomainManualVerify},
		{"POST", "/api/v1/domain/manual/confirm-access", "Confirm the access rules that were set by hand", "domain.manual.access", s.handleDomainManualConfirmAccess},
	} {
		list = append(list, endpoint{method: change.method, path: change.path, handler: change.handler, summary: change.summary, action: change.action,
			console: consoleDomain, effect: effectChange, long: true, domain: true, capabilities: []string{"platform.network"}})
	}
	return list
}

// chain puts the checks of an endpoint in front of its handler, in one order for
// all of them: who, then whether a browser was tricked, then whether the owner typed the
// password lately where one is shown, then the audit log, then the domain lock.
func (s *Server) chain(e endpoint) []func(http.Handler) http.Handler {
	var chain []func(http.Handler) http.Handler
	if e.long {
		chain = append(chain, s.longRequest)
	}
	if e.public {
		return chain
	}
	chain = append(chain, s.admit(e))
	if e.method != http.MethodGet {
		chain = append(chain, s.requireMutation)
	}
	// Something new gets a new password, which opens nothing that was there before.
	if e.secret && e.effect != effectAdd {
		chain = append(chain, s.requireProof)
	}
	if e.action != "" {
		chain = append(chain, s.recordFailures(e.action))
	}
	if e.domain {
		chain = append(chain, s.serializeDomainMutation)
	}
	return chain
}
