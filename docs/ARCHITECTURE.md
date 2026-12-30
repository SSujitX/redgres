# Architecture

How Redgres is built. What each route does is in [API.md](API.md), what must stay safe in [SECURITY.md](SECURITY.md), what is accepted in [TRACEABILITY.md](TRACEABILITY.md).

## 1. System context

```text
Browser of the owner
  │ HTTPS + Cloudflare Access
  ▼
Cloudflare edge ── Tunnel ──► 127.0.0.1:8790 redgres serve (account redgres)
                                 ├── SQLite control state   /var/lib/redgres/redgres.db
                                 ├── PostgreSQL             127.0.0.1:5432, PgBouncer 6432 observed
                                 ├── Redis                  127.0.0.1:6380
                                 └── root jobs and helpers  Unix sockets and request files

Programs of the projects ── TLS, only from allowed addresses ──► PostgreSQL 5432, PgBouncer 6432
```

Until the domain works, `internal/bootstrap` also serves the console on port 8989, unencrypted and for the owner's address only ([the setup address](DOMAIN_AND_NETWORK.md#the-setup-address)).

Root holds the ports of the console, the doors of the two tools and port 8989 with it, so that no other account of the server can take them while the console restarts ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)). systemd opens them and passes them to `redgres serve`. `internal/heldports` uses a passed socket only for an address of the settings, and opens the address itself when there is none, as in development.

The tunnel carries the console and the expert tools only. PostgreSQL stays closed to other computers until the owner opens it ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)); Redis stays inside the server, for its programs and for the containers that the owner joins to its network ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)).

## 2. Parts

- One Go binary, `redgres`, serves `/api/v1/*`, `POST /mcp` and the embedded React files. The same binary, started by systemd as root, is each root job and helper.
- The console starts also while PostgreSQL, PgBouncer or Redis does not answer, and asks them nothing at the start. Each new connection checks the version it has reached (`internal/postgresadmin/adapter.go`, `internal/redisadmin/adapter.go`), and what needs one that is down answers `503` or `unavailable`, never an empty list. Only settings that cannot work end the start.
- One SQLite database holds the state of the console, never a credential of a project.
- PostgreSQL and PgBouncer run on the host, Redis in Docker with its data on the host. [COMPATIBILITY.md](COMPATIBILITY.md) says which versions and systems.
- pgAdmin and Redis Insight are optional and isolated. `internal/toolgate` makes one-time launch tickets and runs a loopback proxy for each tool; nothing of them is served on the address of the console ([ADR-014](decisions/ADR-014-expert-tool-launch.md)).

How the two older consoles and this one run side by side during a move is in [MIGRATION.md](MIGRATION.md).

## 3. Modular monolith

```text
HTTP transport (one catalogue of routes; the console signs in with a session, a script or assistant with an API key)
  ├── POST /mcp ──────────► tool call ► one request through this same transport with the same key
  ├── auth endpoints ─────► auth service ─────► control-state repository (SQLite)
  ├── audit endpoints ────► audit service ────► control-state repository (SQLite)
  ├── status endpoint ────► platform.Collect ──► SQLite ping + postgresadmin.Ping + redisadmin.Ping
  ├── redis status endpoint ► redisadmin.Status ──► Ping RTT + INFO sections + DBSIZE
  ├── redis users endpoints ► redisadmin.ListUsers/GetUser/CreateUser/UpdatePermissions/SetEnabled/RotateUser/DeleteUser ──► ACL USERS + ACL GETUSER + ACL SETUSER + ACL DELUSER + ACL SAVE
  │                              └──────────────► postgresadmin, for the saved password (vault; section 9)
  ├── redis keys endpoints ► redisadmin.KeyGroups/ListKeys/ReadKey ──► SCAN + pipelined reads; EditKey/SetKeyExpiry/DeleteKeys ──► WATCH + MULTI/EXEC
  ├── redis refused, user keys ► redisadmin.Refused ──► ACL LOG; UserKeys ──► SCAN + MEMORY USAGE of a sample; ClearUserKeys ──► SCAN + UNLINK
  ├── redis presets endpoint ► redisadmin.NamedPresets (static catalog; no Redis)
  ├── redis commands endpoint ► redisadmin.AllowedCommands (static allow-list; no Redis)
  ├── search endpoint ────► platform.ResourceGroups ► postgresadmin.Search names + redisadmin.Search names
  ├── operations GET ─────► operations.Store (ADR-010; session + `platform.read`)
  ├── terminal endpoints ─► hostterm.Client ──► unix socket ──► root helper `redgres terminal serve` ► login shell on a pseudo-terminal
  ├── logs endpoints ─────► hostlogs.Client ──► unix socket ──► root helper `redgres logs serve` ► journalctl, docker logs, files
  ├── live stats endpoint ► hoststats ──► /proc, /sys, control groups
  ├── server care, database access and storage endpoints ► request files ──► systemd path units ──► root jobs
  ├── domain endpoints ───► cloudflare (API of Cloudflare) + tlsops ──► request file ──► root certificate helper
  ├── tool endpoints ─────► toolgate (one-time ticket, loopback proxy)
  ├── postgres endpoints ─► postgres use cases ► PostgreSQL adapter (pgxpool)
  │                              └──────────────► vault adapter (PostgreSQL/Fernet)
  └── redis endpoints ────► redis use cases ───► Redis ACL adapter (go-redis)
```

Dependency direction is inward: transport depends on use cases; use cases depend on interfaces; infrastructure adapters implement interfaces. `postgresadmin` and `redisadmin` do not import each other. The saved password of a Redis user needs both, so the transport asks one after the other (`internal/httpapi/redis_connection_routes.go`). Cross-system dashboard aggregation belongs in a platform/status service.

`internal/hostlogs` holds both sides of the logs page ([ADR-016](decisions/ADR-016-terminal-and-logs.md)). `redgres.service` may not read the logs of the server, so it asks a root helper over `/run/redgres-logs.sock`: one line of JSON with the ID of a source, one line back. `redgres-logs.socket` starts one sandboxed `redgres-logs@.service` per request; no root process waits between requests. The helper checks the caller and the request again, takes every path, unit and container from its own list, reads at most 50,000 lines, 32 MiB or 8 seconds, brings all formats to one (time, level, origin, text), hides secrets in the whole record and only then filters and cuts it. Positions are the cursor of the journal, the time of a container line, or the offset in a file with a hash of how that file begins; the hash finds the place again after `logrotate` copied and truncated the file.

`internal/retention` holds the owner's choices of how much is kept ([ADR-018](decisions/ADR-018-space-for-logs-and-records.md)): a table in the state database, and a file with one number for the root side. `redgres-logs-tidy.timer`, and `redgres-logs-tidy.path` when that number changes, start `redgres logs tidy` (`internal/logtidy`), which brings the journal of the system, the logs of PostgreSQL and PgBouncer and the copies of `rsyslog` below their shares. The list of those files is the one from which `internal/hostlogs` adds up what the logs take.

`internal/servercare` is what the console and root say to each other about updates, clean-up, restarts ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)) and extensions of PostgreSQL ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md)): the request that the console writes, the state that the last look found, the record of the last action, and the check of a request that both sides call. `redgres-care.path`, `redgres-care.timer` and the start of the server run `redgres care run` (`internal/carejob`). It answers one request after the other and then ends; the path unit starts it again for as long as there is a request (`PathExists=`), so none is missed that arrives while it works or ends, and a look that nobody asked for gives way to a request. The job removes the request first; when it is gone by then, the console has given up on it and nothing is done. The record of an action is on the disk before anything is changed. A record without an end belongs to a run that was cut off, except for a restart of the server, which has worked when the server has started since. The package manager stands behind the interface `packages`, `apt.go` for Ubuntu and Debian and `dnf.go` for AlmaLinux; everything that touches the server stands behind `System`, so the tests drive every action on a server in memory. Redis is a container that no package manager knows. It stands behind the interface `RedisImage`, which `internal/backupops` carries out, because that package already stops Redis, makes its container again and holds the lock against backups and restores. The job puts the patch of Redis into the same list as the packages, marked as an image, so no package manager ever gets it, and asks Redis before the package servers: the question also brings Redis back after a patch that was cut off. The job never guesses what the package manager would do, it asks: for all updates; again for PostgreSQL, PgBouncer and Redis with the packages of that service held at their version, which shows what cannot go without them; and with exactly the chosen versions before the download, after it, and after every wait for another program. `apt` is asked with `apt-get -s`. `dnf` prints for people only, so `dnf.py`, which is part of the program and runs with the Python of `dnf`, asks its library and answers in JSON. To install or remove, it takes the lock of `rpm` before it reads anything, compares the transaction with the list the owner saw, checks that every package is signed, and carries out that same transaction in one process, so nothing can come between.

`internal/postgresadmin/activity*.go` is the page **Activity** ([ADR-035](decisions/ADR-035-what-postgresql-does-now.md)). It has a connection of its own that is opened at the start and kept, so it also works when the websites have taken all others, and remembers the process IDs of the sessions that the console opens as the role of a project, so that they are not taken for those of a website. `activity_text.go` takes everything in quotes out of a query before it goes anywhere.

`internal/pgextensions` is the fixed list of extensions that the console offers ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md)): name, group, packages on both families of systems, and whether PostgreSQL has to load it at its start. The page, the job of server care and the restore read the same list, so a request names an extension and never a package. The job does the work in `extension*.go` of `internal/carejob`: the packages through the interface `packages` above, everything else through `postgresHost`, which runs `psql` as the account `postgres` over the socket with constant scripts, names as variables, and settings that win over those of the database. Whether an extension is trusted or can be moved, and whether a script leads from the version of a database to the installed one, it asks PostgreSQL itself. Where each one is on, the page reads through `internal/postgresadmin/extensions.go`.

`internal/backupwork` is the same between the console and the root jobs for backups and restores (`internal/backupops`): the requests, the records of the jobs, the inventory of a backup, and when automatic backups run ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md), [ADR-027](decisions/ADR-027-the-owner-chooses-when-backups-run.md)). `Schedule` is a small file that the console writes. Both sides read it with the same code, so the page and the job agree on when the next backup is, whether one is due and whether one is overdue. `redgres-backup.timer` asks every half hour with `redgres backup due`, which starts `redgres-backup.service` when the answer is yes.

`internal/copies` holds both sides of the copies away from the server ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)): the helper of root behind `/run/redgres-copies.sock`, and the client with which the console and the backup job ask it. `internal/copystore` keeps files at one place, a storage with S3 or a server with SFTP, and knows nothing of what is in them; what the other side says leaves it only as a fixed code. The helper makes the file with `internal/backupfile`, as a download is made, and hands it over while it is made. The backup job asks for a copy at one place, at the end of `backUp` in `internal/backupops/job.go`, after it let go of the lock. What became of a copy stands in `/var/lib/redgres-backup/copies.json`, whose words are in `internal/backupwork`.

`internal/pgaccess` is what the console and root agree on for access from other computers ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)): the request that the console writes, the result that says what is in force, and the check of both. `redgres-access.path` starts `redgres access apply` when the request changes, and `redgres-access.timer` every hour. `internal/httpapi/connection_urls.go` reads the same result to decide what a connection URL names, so a URL never promises more than the server does.

`internal/hoststats` measures the server for the live stats ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)). It runs in the web process with its rights, starts no program and opens no socket: it reads `/proc`, `/sys` and the control groups, and asks `statfs` for the size of local file systems. A program of Redgres is known by its systemd unit, and a container by the directories that the installer gave it (`/proc/<pid>/mountinfo`), because the Docker socket would be root. One goroutine measures at a time, every ten seconds for the history and for a page when the last measurement is older than a second; all who ask meanwhile share it, so an open page costs the same as ten. Every read has a limit. The points of the last hour are in memory only.

`internal/httpapi/server_care.go` is the console side of the root job of the same ADR. A request replaces `/var/lib/redgres/server-care.request` in one step. The one-row table `server_care_request` remembers it with who asked and from where, in the same transaction as the `started` event. An action that release 1.5.1 does not know is held there as `check`, with its own name in `as`: that release could not end it after a rollback, and would begin nothing else. `WatchServerCare` follows it until it ended and writes the end in one transaction too, so an action that restarts Redgres or the server gets exactly one end in the audit log. How an action stands is not stored: it follows from the request, from `run.json` of the job, from the start of the server, and from whether `redgres-care.service` still has a process.

`internal/watch` is the fixed list of checks that say when the server needs the owner, and what is told when ([ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md)). It asks nothing itself: `internal/httpapi/alerts.go` hands it each fact as a function, and one goroutine lets it look once a minute. Its findings go to `GET /api/v1/status`, from there to the mark in the top bar and to Overview, and through `internal/notify` to the owner. `internal/notify` speaks the languages of the six ways and of the watch services, decides which addresses may be called, and lets nothing of an answer out but a code. The sentences stand twice, in `internal/watch/words.go` and in `web/src/features/alerts/findings.ts`, and `internal/watch/testdata/sentences.json` holds both to each other.

`internal/hostterm` holds both sides of the terminal. The web process forwards bytes between the WebSocket of the page and `/run/redgres-terminal.sock`; it starts no shell and cannot check the password itself. The helper runs as `redgres-terminal.service`, starts on the first connection and ends when nobody uses it. It checks the user ID of the caller, compares the password with the Argon2id hash in `/var/lib/redgres-terminal`, counts wrong ones, holds the one shell with the last part of its output, and hands that output to a page that comes back. `internal/roothelper` is what both helpers share: the socket that systemd passes, the check of the caller, and the limits on a request.

`internal/httpapi/catalogue.go` lists every route once: method, path, handler, capabilities, whether an API key may use it, its parameters, body and answer. The router, the OpenAPI document (`openapi.go`) and the MCP tools (`mcp.go`) are made from this list ([ADR-017](decisions/ADR-017-api-keys-and-mcp.md)). A new route is closed to keys until its entry says `keys: true`, and `TestKeysOpenTheseRoutesOnly` compares the running router with a list written by hand. A handler asks `actorFrom` who acts and `reauthenticate` for the owner password; both know keys, so a handler never looks at the way of signing in itself. `internal/apikeys` stores the keys.

`internal/termui` draws the screen of a command that root runs on the server, in the look of the installer (`deploy/lib/ui.sh`): lines that stay, a picture that changes in place, a choice with the arrow keys, a password that is not shown. Ctrl+Z does nothing there, because a shell shows what is typed again after a command was stopped. Without a terminal it writes plain lines and asks nothing. `cmd/redgres/restore*.go` uses it for `redgres restore` ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md)): that command opens the file, shows what would happen and writes the order; `redgres-restore.service` does the work.

`internal/hostsystem` says which of the seven systems this is ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)) and holds what differs: names of units, folders, log files, commands. The rest of the program asks it and never tests for a system itself. In the scripts, `deploy/lib/platform.sh` and `deploy/lib/platform_rhel.sh` do the same.

`internal/platform` collects what several services say. `Collect` probes the control state, PostgreSQL, PgBouncer and Redis through functions that the HTTP layer passes in, so it imports neither adapter: without an adapter a part is `not_configured`, with an answer `ok`, otherwise `unavailable`. It only pings; the numbers of a service come from the page of that service. `ResourceGroups` does the same for the search.

## 4. Backend stack

- Go: `go 1.27.5` in `go.mod`, which CI and release read too. This version is required because `govulncheck` finds six flaws in the standard library of 1.27.4 that this code reaches.
- Router: `github.com/go-chi/chi/v5` `v5.5.0`. WebSocket of the terminal: `github.com/coder/websocket` `v1.8.17`.
- MCP server: `github.com/modelcontextprotocol/go-sdk` `v1.9.1` (Apache-2.0, older parts MIT; the official SDK) and `github.com/google/jsonschema-go` `v0.4.3` (MIT), [ADR-017](decisions/ADR-017-api-keys-and-mcp.md). Only the stateless Streamable HTTP server is used. They bring `segmentio/encoding`, `segmentio/asm`, `yosida95/uritemplate/v3`, `golang.org/x/oauth2` and `golang.org/x/time` into the binary; no OAuth code runs, because no client and no token check of the SDK is used.
- PostgreSQL: `github.com/jackc/pgx/v5` `v5.10.0` (`pgxpool`, MIT), only in `internal/postgresadmin` (section 7).
- Redis: `github.com/redis/go-redis/v9` `v9.22.0` (BSD-2-Clause), only in `internal/redisadmin` (section 8). `SetLogger` runs once from `init`, so that a late dial of a pool cannot race with it.
- SQLite: `modernc.org/sqlite` `v1.57.0`, without cgo.
- Linux: `golang.org/x/sys` `v0.51.0`, among others for the sealed memory file in which a SQLite copy is checked.
- Passwords: `golang.org/x/crypto` `v0.62.0` (`argon2.IDKey`), and `golang.org/x/term` `v0.49.0` to type one.
- The screen of `redgres restore`: `golang.org/x/text` `v0.45.0` (BSD-3-Clause), only in `internal/termui`, for how many columns a letter takes. `pgx` brings the same module into the binary.
- The file of a downloaded backup: `filippo.io/age` `v1.4.0` (BSD-3-Clause), only in `internal/backupfile` ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md)). It brings `filippo.io/hpke` `v0.4.0` (BSD-3-Clause) into the binary, for a kind of key that Redgres does not use. Files are locked with a password alone (scrypt).
- Fernet: `internal/secrets` is a small package on the standard library. `github.com/fernet/fernet-go` is not used: it has no tagged stable version and does not say why a token fails. The format is in [DATA_AND_SECRETS.md](DATA_AND_SECRETS.md#legacy-fernet-compatibility).
- Logging: standard `log/slog`, structured to journald with redaction, in a journal of its own (`LogNamespace=redgres`).

There is no ORM. The administrative SQL depends on catalog queries, quoted identifiers, statements outside a transaction and explicit privileges; direct SQL that somebody can review is clearer.

Which versions of PostgreSQL, Redis and PgBouncer are supported is in [COMPATIBILITY.md](COMPATIBILITY.md), [ADR-008](decisions/ADR-008-service-version-policy.md) and [ADR-026](decisions/ADR-026-newest-versions-by-default.md); the release owns that list and no setting widens it. Installing PostgreSQL, extensions, preload and restart are separate and belong to the installer ([POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md), [ADR-009](decisions/ADR-009-postgres-adoption-and-extensions.md)). The console offers the extensions of its own fixed list and the one library among them that needs a restart ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md)); it takes no name of a package and never becomes a package manager.

## 5. Frontend stack

- React `19.2.8` in TypeScript. `@xterm/xterm` `6.0.0` is loaded with the terminal page only.
- Bun **1.5.0** (`packageManager` in `web/package.json`) is the only tool: it installs what `web/bun.lock` names, checks the types and the rules, formats, runs the tests, bundles the page and serves it for development ([ADR-037](decisions/ADR-037-bun-for-the-page.md)). Playwright and jsdom are the only tools from npm. Nothing of it is on the server.
- No router, query library, style framework or component library: `web/src/route.ts` maps the paths, `web/src/nav.ts` the menu.
- `web/scripts/build.ts` writes to `internal/web/dist/app`, and `//go:embed all:dist` takes it into the binary; `dist/.gitkeep` lets the code compile without a build. `web/scripts/build.test.ts` checks what the policy `script-src 'self'; style-src 'self'; font-src 'self'` asks of the page: nothing inline, and fonts in files of their own. Files with a hash in their name are made; those of `web/public` keep their name and are copied.
- The page is for Chrome and Edge 111, Firefox 114 and Safari 16.4, or newer (`cssTarget` in `web/scripts/build.ts`). TypeScript takes no newer syntax than ES2022.
- Shared application shell and semantic tokens follow [UI_DESIGN_SYSTEM.md](UI_DESIGN_SYSTEM.md); feature folders do not define independent navigation, palettes, or breakpoints.
- Small local state only; no credential in global stores, URL, localStorage, sessionStorage, IndexedDB, analytics, or error reporting.
- The asset source is selected by `internal/config` (`REDGRES_DEV_ASSET_DIR`) and passed to `internal/web`, which reads no environment. The development filesystem source is rejected in production. Two independent bounds apply to it: the `httpapi` allow-list restricts served *names* to `index.html` and `assets/*` through `fs.ValidPath`, and `os.Root` restricts resolved *targets* to the directory so a symlink or junction inside it cannot escape.

Each folder in `web/src/features` is one part of the console, such as `postgres`, `redis`, `server`, `logs`, `terminal`, `api` or `docs`.

### Application dependency version policy

- At the initial implementation baseline and each planned dependency refresh, resolve every direct dependency/tool to the newest stable, security-supported release compatible with the complete stack and supported platforms.
- “Latest” is resolved during a reviewed change and then pinned. Production/CI never follows floating package ranges, unpinned tool downloads, container `latest` tags, prereleases, or nightly builds.
- Go modules/checksums, `bun.lock`, the version of Bun, linters/generators, container images/digests, and deployment tools are reproducible inputs. Bun is only for building and testing.
- Automated dependency tooling may open small grouped update pull requests, but does not merge automatically. Major updates and security-sensitive runtime changes receive explicit review, release-note/migration analysis, complete tests, vulnerability/license checks, and rollback consideration.
- If the newest upstream release is incompatible or unproven, Redgres pins the newest tested safe release and records the reason/upgrade issue. Being newest never outranks correctness, security, or recoverability.
- PostgreSQL, Redis, and PgBouncer version choices remain governed by [COMPATIBILITY.md](COMPATIBILITY.md); PostgreSQL/PgBouncer lifecycle and optional capability changes additionally follow [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md).

## 6. Control-plane state

SQLite contains:

- the owner with an Argon2id hash, hashed session and CSRF tokens, and at most 1,000 recent attempts to sign in, to type a code, to confirm with the password or to use a setup link;
- the second step at sign-in ([ADR-032](decisions/ADR-032-second-step-at-sign-in.md)): its key as a Fernet token, hashes of the recovery codes, from where the owner signed in, and when a session last had the password;
- before there is an owner, the hash and the end of one setup link ([ADR-022](decisions/ADR-022-one-command-install.md));
- audit events without secrets;
- operations and their locks ([ADR-010](decisions/ADR-010-durable-operations.md)); only copying a database is one;
- API keys as hashes ([ADR-017](decisions/ADR-017-api-keys-and-mcp.md)), the change switches ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md)), how much is kept ([ADR-018](decisions/ADR-018-space-for-logs-and-records.md)), the request to the server care that runs ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md));
- the domain and tunnel that Redgres set up, without tokens;
- which migrations ran.

The tables of `migrations/` are made in order; tables that came later are made by their package when they are missing.

SQLite must not contain PostgreSQL project passwords, Redis project passwords, complete credential URLs, Cloudflare tokens, private keys, or Redis administrator URLs.

Use WAL mode, foreign keys, busy timeout, bounded connection count, schema migrations, and the SQLite backup API for consistent backups. At each start, before the migrations and for at most ten seconds, `database.RepairIndexes` checks the file and builds the indexes again when only these are wrong, as version 1.3.0 can have left them; other damage is logged and nothing is changed. `database.CaptureSQLiteSnapshot` is the narrow online-capture seam: it owns an identity-pinned operation directory and target under a verified private root, copies from an already-open `*sql.DB`, verifies the driver's reopened destination before the first step, and binds an independent integrity check to matching before/after size and SHA-256 passes. `database.VerifySQLiteSnapshotRestore` is the matching isolated verification seam and accepts snapshots no larger than 512 MiB. On Linux it copies the pinned bytes into a write/grow/shrink/seal-protected `memfd`, verifies the complete seal set, re-hashes the frozen descriptor, and binds the driver's source reopen through `/proc/self/fd`; it restores into a fresh connection-owned `:memory:` destination, keeps the driver restore inside that connection's `Raw` lifetime, checks integrity plus foreign keys and a bounded exact embedded migration set, returns non-secret control-table counts, and discards the destination. Non-Linux restore verification is development-only. Publication, retention, and the restore test belong to `internal/backup` (`redgres backup run`, at the times that the owner chose; [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md)). The off-host copy stays with the owner.

Failed login/reauth responses depend on durable attempt persistence and fail with control-state `503` when it is unavailable. A failure attempt is reserved in one SQLite transaction before Argon2id verify; success clears failures and records success in one transaction. Concurrent Argon2id hashing is serialized in-process to one. Effective client IP for lockout and audit is `RemoteAddr` host, or `CF-Connecting-IP` when that host is loopback, the header is exactly one valid IP and the connection belongs to an account that may name visitors: `internal/localpeer` reads the account from `/proc/net/tcp`, `internal/httpapi/client_address.go` asks it once for each connection. `X-Forwarded-For` is never trusted. With the second step on, the right password gives no session: `internal/httpapi/sign_in_routes.go` keeps the sign-in in memory until the code. `internal/auth` has the codes (`totp.go`), what is stored of them (`two_step.go`) and what is counted (`security.go`). Owner replacement updates the owner, revokes owner sessions, and writes `owner.replace` audit in one SQLite transaction.

## 7. PostgreSQL adapter

Use at least two connection profiles:

- Administrative direct profile: direct PostgreSQL 5432, never PgBouncer, because create/drop database, role management, session termination, catalog inspection, and some transactions are incompatible with transaction pooling.
- Pooled-observation profile: optional health verification of PgBouncer 6432; Redgres does not route its own administrative DDL through PgBouncer.

The direct pool tries every connection before it lends it, because a restart of PostgreSQL ends those that it keeps. The first request after a restart so gets an answer, and no statement is ever sent a second time. On loopback this takes about a tenth of a millisecond.

Use cases own policy; adapter owns SQL mechanics. Protected target validation must run immediately before mutations, not only when the UI renders.

Copying a database takes long, so it is the one durable operation ([ADR-010](decisions/ADR-010-durable-operations.md)): the request stores it with its locks and answers `202`, and one worker in the process does the work within `operations.MaxRuntime` (15 minutes). `Reconcile` runs at the start and every 30 seconds and settles what no worker is doing any more; `CREATE DATABASE` is never repeated. Every other change runs inside its request. A new database that a killed console left closed is finished at the same moments (`FinishCreates`).

`postgresadmin.Service` keeps one lock registry for databases and roles (`locks.go`). Create, rotate, row changes, truncate and drop register there and look at `operation_locks` under the same mutex; `EnqueueDuplicate` writes its durable locks under it, so a change and a copy exclude each other in both directions. This relies on the single instance of ADR-005.

A drop holds the lock of its target from the check of the backup to the end of `DROP DATABASE`, reads the target again right before it, and never uses `WITH (FORCE)`. The backup rule is in [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md), the exact SQL and the order of the checks of each change in [API.md](API.md#postgresql-endpoints).

## 8. Redis adapter

Redgres connects using a dedicated ACL administrator loaded from a root-readable credential file. The browser never receives it. Adapter methods expose narrowly scoped behavior rather than a generic command API.

Keys and values ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md)) are read with `SCAN`, `HSCAN`, `SSCAN`, `ZRANGE`, `LRANGE`, `XRANGE`, `GETRANGE`, `TYPE`, `PTTL`, `MEMORY USAGE` and the length commands, never with `KEYS`. A request reads at most 20,000 keys or 2 seconds and is pipelined. `SCAN` may return more names than a page holds: the step is then repeated in a smaller size, and only when the smallest step is still too large does the cursor carry hashes of the names already shown. Cursors hold no names.

An edit runs in `WATCH`/`MULTI`/`EXEC`: the type and every expected value are compared after `WATCH`, and a key that changed, ran out or is gone refuses everything. Entries are set before others are removed, because Redis deletes a key with its last entry and would create it again without its expiry. Strings use `SET … KEEPTTL XX`, hash fields with an expiry `HSETEX … FXX KEEPTTL`. The client sends a transaction in one go, so the adapter first runs a read-only one: were only `MULTI` denied, Redis would run the commands after it one by one. Changes are not repeated after a lost answer. All commands exist in both supported series, 8.2 and 8.8.

Preset command sets are versioned in code and tested against every supported Redis series; `commands.go` holds the allow-list in its groups, and [ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md) says why each part is on it or not. Externally managed ACL users with unsupported patterns/categories are read-only or require an explicit adoption workflow; Redgres must not rewrite an ACL it cannot faithfully understand.

## 9. Credential lifecycle

### PostgreSQL

A new password is made in memory, given to the role, and stored encrypted in the vault. The vault is a database of the same PostgreSQL and a role belongs to the whole server, so both happen in one transaction on a connection to the vault ([ADR-004](decisions/ADR-004-fernet-vault-compatibility.md#addition-of-2026-12-30-one-transaction-and-a-check)). Whatever stops it, both are the old ones or both are the new ones:

- Create and duplicate: the role, its mark and its saved password come together, before the database. A repair drops only what carries the mark of this operation, never the source.
- Rotate: a rotation that fails has changed nothing. Only when PostgreSQL never tells whether the transaction ended does the answer say that it is not known.

How project data is reached:

- Project data is touched only as the project role (`internal/postgresadmin/project_login.go`): reading rows, every change of a row and every truncate decrypt the saved password of the database owner and open a short-lived direct connection as that role. PostgreSQL runs casts, triggers, defaults, checks, row policies and index expressions of the project with the rights of the session, and an administrator session would hand the project those rights. `SET ROLE` is not used, because code can undo it. Such a session starts with only `pg_catalog` in its search path, so that the questions Redgres asks about a table cannot find an operator of the project; statements that touch rows run with the search path of the role and spell out the operators of `pg_catalog` in their own conditions. Deleting by key compares with the operator of the primary key's index. Time limits, the two idle limits and `local_preload_libraries` are startup parameters and win over defaults of the role or the database; the administrative connection also overrides `role`, `quote_all_identifiers`, `search_path` and `default_transaction_read_only`. One message of the server may hold at most 65 MiB. Notices are off; project code can turn them on again, and a session that sends more than 1 MiB of notices and errors, counting every text field of each, is closed. When a request ends in the middle of a statement, the administrative connection ends the session on the server, because project code can ignore a cancellation. PostgreSQL allows that to a superuser and to a member of the role, which the administrator is for every role Redgres created; a refusal is logged once as `postgres.project_session_left`. Lists of tables, sizes and primary keys read only the system catalog and stay on the administrative connection.
- Row edit, row insert, row delete by version and one-table truncate ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md)): in-request, one transaction, `lock_timeout` 3s and `statement_timeout` 60s. A row is addressed by the OIDs of its database and table, the file that holds the table, `ctid` and `xmin`. The statement names only the table of the path, so a version reaches that table, its partitions and its children, and nothing else. The file is part of it because `CLUSTER` and `VACUUM FULL` move rows and leave `xmin` as it was. Values are untyped parameters that PostgreSQL gives the type of their column. On a refusal the adapter asks the catalog which columns the constraint covers and returns only names (`internal/postgresadmin/row_refusal.go`).
- Row reading: PostgreSQL renders every value as text and cuts it in SQL; fixed `DateStyle`, `IntervalStyle`, `extra_float_digits` and `bytea_output` keep project settings from changing that text. The session time zone is left alone, because column defaults use it.

### Redis

Generated credential → `ACL SETUSER` → `ACL SAVE` → encrypted row in the vault → return with no-store ([ADR-023](decisions/ADR-023-saved-redis-passwords.md)). Redis itself keeps the SHA-256 hash of the password in the ACL file. Redis comes first, so a vault that is missing or does not answer within 5 seconds stops nothing: the answer then says `one_time: true`, and the password is shown this once. Reveal compares the saved password with the hashes of `ACL LIST` (`redisadmin.HasPassword`) before it returns it, so a row that is out of date is never shown. Delete removes the row after the user. A failed `ACL SAVE` is reported as `acl_persisted: false`, because the change is live but would not survive a Redis restart. The connection URL names the public host and port when both are set, otherwise the place where Redgres reaches Redis; it never holds the administrator's name or password. Rotation is irreversible for the old password. If the response is lost, reveal shows the new one; if it was not saved, rotate again. If `SETUSER` succeeds but the audit insert fails, the credential is not returned.

## 10. Configuration

Variables name every setting, and files hold every secret. All of them, and what stops the start, are in [CONFIGURATION.md](CONFIGURATION.md).

## 11. Failure model

- PostgreSQL unavailable: Redis management and audit remain available; PostgreSQL card reports degraded. The saved passwords of Redis users cannot be shown, and a new one is shown once.
- Redis unavailable: PostgreSQL management and audit remain available; Redis card reports degraded.
- SQLite unavailable: authentication, mutations, and audit-dependent actions fail closed; health reports failure.
- Cloudflare unavailable: loopback services remain healthy but remote browser access is unavailable; raw DB services are independent.
- PgBouncer unavailable: direct PostgreSQL remains separately testable; pooled URL health is degraded.

No component status should collapse independent failures into a single generic “offline.”
