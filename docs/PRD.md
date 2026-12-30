# Product requirements document

Status: Target specification
Audience: product, engineering, security, operations, testing
Product: Redgres Console

## 1. Problem

PostgreSQL and Redis administration currently live in two separate applications with different stacks, authentication models, interfaces, deployment methods, and operational documentation. Operators need one coherent console and one deployment/operations model without losing working behavior or weakening credential protection.

## 2. Goal

Build a self-hosted, open-source control plane that safely manages one PostgreSQL cluster and one Redis instance from a single browser application and can be installed, verified, backed up, updated, and rolled back on one Linux server.

## 3. Personas and critical journeys

### Owner/operator

- Signs in once and sees PostgreSQL, Redis, platform health, and recent audit activity.
- Creates a PostgreSQL project database and restricted login, then copies direct and pooled URLs.
- Creates a Redis project user with a safe preset and isolated key prefix, then copies its URL, at once or later.
- Rotates, disables, or deletes credentials with clear impact and confirmation.
- Diagnoses connectivity without exposing administrator secrets.
- Verifies backup freshness and follows an exact restore runbook.

### Application developer

- Receives only the project-specific URL needed by the application.
- Can choose direct PostgreSQL (`5432`) or pooled PostgreSQL (`6432`) correctly.
- Uses Redis over TLS (`6380`) with a scoped ACL user and prefix.
- Never receives Redgres, PostgreSQL admin, Redis admin, Cloudflare, or backup credentials.

## 4. Functional requirements

Requirement IDs are stable. Implementation and test evidence belongs in [TRACEABILITY.md](TRACEABILITY.md).

### Authentication and platform

| ID | Requirement | Acceptance criteria |
|---|---|---|
| AUTH-001 | Only root starts the making of the owner, with a link for the browser or on the command line. | The link works once, for 30 minutes, and only while there is no owner; the control state keeps only its hash. Owner, use of the link and audit event are one transaction. A wrong, used or old link and an existing owner get the same answer. Browser and CLI refuse an empty or weak password; only `create-owner --replace` overwrites an owner. |
| AUTH-002 | Passwords use Argon2id. | Parameters are versioned; verification uses constant-time comparison behavior supplied by the library; hashes, never passwords, are stored. |
| AUTH-003 | Sessions are server-side and opaque. | Browser cookie contains only a random token; SQLite contains only its hash; cookie is `HttpOnly`, `Secure` in production, `SameSite=Strict`, path `/`, and has idle and absolute expiry. |
| AUTH-004 | Mutations require CSRF and same-origin checks. | Missing/invalid CSRF or origin returns a stable 403 error; login is also origin-checked. |
| AUTH-005 | Login attempts are rate-limited. | Repeated failures per normalized username and client address (an IPv6 /64 is one address) produce 429 with `Retry-After`; successful login clears failures. A guess from everywhere slows sign-ins from new places only, and never a known place or root on the server. `CF-Connecting-IP` counts only from the tunnel or the named proxy. |
| AUTH-006 | Sensitive/destructive actions can require reauthentication. | PostgreSQL drop/truncate/row delete and Redis delete require typed target confirmation and fresh owner-password verification. |
| AUTH-007 | The owner decides what the console may change. | Every kind of data change starts off; allowing one needs the owner password; a server setting overrides the console; every switch is audited. |
| AUTH-008 | The owner can turn on a second step at sign-in. | A code of an authenticator app (RFC 6238) or one of ten recovery codes, each good once; the key is encrypted outside every backup; turning it off takes the password and a code; root can always turn it off, and a new password from root keeps it. |
| AUTH-009 | The owner sees who else signed in. | Overview shows the last sign-in with time, address and failures since; a session that another sign-in ended says so with time and address, only to its own browser. |
| AUTH-010 | Saved passwords ask again. | A route that shows or renews the password of something that exists needs the owner password within the last 30 minutes of the session; one dialog asks, and the request goes on; API keys are not affected. |
| PLAT-001 | Dashboard reports component health. | Redgres state DB, PostgreSQL direct admin path, PgBouncer, Redis, and optional tool links are represented independently; partial failure is visible. |
| PLAT-002 | Every mutation writes an audit event. | Actor, action, target, outcome, request ID, client IP, redacted metadata, and time are recorded; no secret detector finds credential material. |
| PLAT-003 | Operators can inspect paginated audit history. | Cursor pagination is stable and failure events are visible without raw internal errors. |
| PLAT-004 | Operators can search and navigate globally. | Authenticated bounded search groups PostgreSQL databases, Redis ACL users, navigation, and documentation with explicit service/type context; it works by keyboard and mobile sheet, excludes credentials/protected data, and never executes destructive actions directly. |
| PLAT-005 | The owner can run commands on the server without SSH. | Off until root turns it on, on the server itself; it opens with the owner password, asked for at every connect and checked by a root helper against a hash of its own that the web process cannot read or change; a new owner password reaches it, or the console says that it did not; HTTPS or loopback only; one shell, limited in time; a lost connection is resumed without losing work; opening and ending are audited, never what is typed or printed. |
| PLAT-006 | The owner can read every log of the server. | Redgres, PostgreSQL, PgBouncer, Redis, tunnel, certificates, backups, expert tools and the system each have their own view with level, time and text filters and a live mode; sources come from a fixed list; pages are bounded; known secret shapes are blanked. |
| PLAT-007 | The console documents itself. | Every page, task and server command is explained in the console, can be searched, copied, and inserted into the terminal without running; commands match the installed release. |
| PLAT-008 | Scripts can use the API with keys. | The owner makes a key with a name, a chosen list of capabilities (reading by default) and a required expiry, after entering the owner password; the key is shown once and stored as a hash; it works only over HTTPS or loopback and only in the `Authorization` header; routes are closed to keys unless opened on purpose; terminal, keys, owner password, change switches and domain are never open to them; every action of a key is audited under its name; deleting a key or changing the owner password ends it at once; the whole API is described in an OpenAPI document that a test compares with the routes. |
| PLAT-009 | Any AI assistant can work with the server through MCP. | An MCP server offers every action that keys may do as a tool of its own, marked as reading or destroying; a key sees only the tools it may use; each call passes the same checks as over HTTP; the console shows how to connect the common clients through the domain and through SSH. |
| PLAT-010 | Logs and records cannot fill the disk, and the owner decides how much is kept. | Server logs stay within the chosen space, checked every hour by a root job that the web process cannot make delete more than the smallest choice allows; the audit log is kept for the chosen time and never beyond 100,000 entries; container logs have a limit of their own; Settings shows what is used, Live stats what is free; a lower choice needs the owner password and is audited; API keys can only read ([ADR-018](decisions/ADR-018-space-for-logs-and-records.md)). |
| PLAT-011 | The owner sees how the server is doing, live. | Processor, memory, disk and network now and over the last hour, what PostgreSQL, Redis and the other services use of it, the busiest processes, and what the server is, on one page that renews itself; read without more rights; command lines of processes are never shown; API keys can read it. |
| PLAT-012 | The owner can update, clean up and restart the server from the console. | A root job does a fixed list of actions and nothing else; the console shows what will be installed or removed and which services go down before the owner password is asked; only what was shown happens; updates that restart a database are a choice of their own; the patch of Redis within its series is one of them, and when nobody knows whether Redis needs it, the console says so; databases, backups and settings are never removed; progress, result and output are visible; every action is audited; no API key can start one. |

### PostgreSQL

| ID | Requirement | Acceptance criteria |
|---|---|---|
| PG-001 | List manageable project databases. | The templates of the server, `postgres`, vault/state/admin databases, and configured protected databases are excluded from ordinary management lists. |
| PG-002 | Show database details. | Owner, size, collation/ctype, connection count, security status, and saved-credential status are available without revealing passwords. A database that is closed to the console has an unknown size and takes nothing else down. One that was made by hand is marked, with what does not work and the command that hands it over. |
| PG-003 | Create a project database and restricted login. | Identifiers are validated/quoted; role is `LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION`, has a configured connection limit, database ownership, and no PUBLIC CONNECT. Failure compensation removes only resources created by the operation. |
| PG-004 | Return direct and pooled URLs that work. | Every credential comes with `postgresql://` URLs for 5432 and 6432 with URL-encoded credentials and TLS parameters; they name an address that answers, and say whether it answers other computers or this server only; the owner can open PostgreSQL to chosen addresses and close it again ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)); credential-bearing response is `no-store`. |
| PG-005 | Preserve and reveal saved project passwords. | Existing Fernet records decrypt in Go; GET returns only masked metadata; explicit POST reveal returns `no-store` and is audited without the secret. |
| PG-006 | Rotate a project-owner password. | Protected/admin/superuser/non-login roles are rejected; new password is cryptographically random; PostgreSQL and the vault change together or not at all, and a failure says which; a saved password that PostgreSQL no longer takes is never shown; applications are warned that old credentials stop working. Nothing but the password changes, and a refusal says its true reason. |
| PG-007 | List schemas/tables and page through rows. | Only validated databases/schemas/tables are queried; pagination and bounded search avoid unbounded reads; values are encoded safely. Tables of another user are listed with their owner, and the page says how to repair them. |
| PG-008 | Delete selected rows safely. | Feature is off by default; target must be a manageable project database; server discovers and validates the real primary key; request is size-bounded and reauthenticated; result is audited. |
| PG-009 | Truncate project data safely. | Feature is off by default; explicit confirmation and reauthentication are required; all target tables are determined before mutation; partial failures are reported precisely. |
| PG-010 | Duplicate a database safely. | New database and unique restricted owner are required; source connections/impact are disclosed; source ownership and ACL fingerprint are checked before/after; no `REASSIGN OWNED` against shared roles; cleanup touches only created targets. |
| PG-011 | Drop a project database safely. | Protected databases cannot be dropped in any mode; feature is off by default; exact name + owner reauthentication required; target sessions exclude the current backend; optional role removal occurs only if ownership/dependencies prove safe. |
| PG-012 | Expose security overview. | Public CONNECT, owner privilege risks, missing vault entries, active connections, and rotation eligibility are shown without role hashes or passwords. |
| PG-013 | Edit and add rows. | Off until the owner allows it. Edits are reviewed as old and new values before one transaction saves them; a row that changed since it was read is refused; tables without a primary key work; generated columns are not editable; the audit holds names and counts, never values. |
| PG-014 | Empty one table. | Same switch, typed name, owner password and protections as PG-009, for one table; a table that others refer to is refused with a reason. |
| PG-015 | Add extensions of PostgreSQL from the console. | A page lists a fixed set of extensions with what each is for; installing shows what is downloaded, its progress, and never restarts PostgreSQL; turning on and off is per project database, asks for the owner password and is refused for protected databases and templates; the page says of every installed one whether it is the newest for this PostgreSQL, and updates it, on the word of the owner, in the databases that have an older version, each as a whole or not at all; an extension that PostgreSQL loads at its start is loaded only after a warning, with a restart that leads back when PostgreSQL does not start; nothing a project wrote runs with full rights; backup, restore, duplicate and the move to a new server keep the extensions; API keys can read, not change ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md)). |
| PG-016 | See what PostgreSQL does and stop it. | A page shows who keeps others waiting, transactions that were left open, queries that run for longer than a second, the connections of each database, the queries that took the most time and the largest tables. The owner can cancel a query or end a connection of a project, after a question, and only while it is still the same one; sessions of superusers, of the console, of backups, restores and replication are never ended. What stands in quotes in a query is not shown, and no text of a query is logged, audited or stored. It works while all connections are in use, and when one website holds so many locks that PostgreSQL has no room for more: it then shows who does. |
| PG-017 | Show and change the connection limit of a project user. | The page of a database shows how many connections its user holds and may hold; the owner sets 2 to 500 or no limit; audited; "all connections are in use" is told apart from a PostgreSQL that does not answer. |

### Redis

| ID | Requirement | Acceptance criteria |
|---|---|---|
| REDIS-001 | Show Redis status. | Connectivity, version, uptime, clients, used/max memory, ops/s, number of keys, and latency are shown; auth/permission/connectivity failures are distinct and secret-safe. |
| REDIS-002 | List and inspect ACL users. | ACL rules are parsed into status, prefix, explicit commands, inferred preset, and protected status; unreadable category-only rules are labeled custom/limited rather than misrepresented. |
| REDIS-003 | Create an isolated ACL user. | Username and prefix are validated; protected names rejected; password is random; `reset`, on/off, password, one key pattern, `resetchannels`, `-@all`, and explicit allowed commands are applied. |
| REDIS-004 | Support safe presets. | `app` (an application with cache, sessions, background jobs, messages and locks), `cache-read-write`, `read-only`, and queue-worker variants for Lists, Streams, and Sorted Sets have versioned explicit command lists and integration tests using representative workloads. With `app` the libraries in the table of [ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md) work inside one prefix, with the exceptions that stand there. |
| REDIS-005 | Support custom permissions safely. | Every command expands through a versioned allow-list, shown in groups with a sentence each; scripts, transactions and messages are on it, because Redis holds them inside the prefix; administrative, function/module, config, shutdown, flush, ACL, `KEYS`, and future unknown commands fail closed ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)). |
| REDIS-006 | Update permissions without rotating password. | Key scope and command grants change; existing password remains valid; protected users cannot be modified. Rules that somebody added by hand are named before they go away, and go only when the owner agrees. |
| REDIS-007 | Enable/disable and rotate. | State changes preserve permissions; disable ends the open connections of the user and rotate offers it; rotate invalidates the previous password immediately; the new password is saved in the vault, or the answer says that it is shown only this once; credential response is `no-store`. |
| REDIS-008 | Delete with guardrails. | Protected users cannot be deleted; exact username and owner reauthentication required; success/failure audited. |
| REDIS-009 | Browse keys and values. | Keys are grouped by prefix and read in bounded steps; every type shows its entries; binary values are labelled and not damaged; values never reach logs, audit or search. |
| REDIS-010 | Change keys and values. | Off until the owner allows it. Changes are reviewed first, need the owner password, keep expiry times, and are refused when the key changed since it was read; deletion lists the keys. |
| REDIS-011 | Show the connection of an ACL user again. | Create and rotate save the password encrypted in the vault, after Redis has it; a vault that is missing or does not answer stops neither. GET returns only the masked URL, whether a password is saved, and from where the URL works; explicit POST reveal returns `no-store` and is audited without the secret. A password that Redis no longer takes is never shown. Protected users are refused. A user without a saved password gets one with rotate; delete removes it ([ADR-023](decisions/ADR-023-saved-redis-passwords.md)). |
| REDIS-012 | Show what Redis refused a user. | The page of a user shows from `ACL LOG` the command, key or channel that was refused, how often and when; a command on the allow-list can be allowed in one step without a new password; of a key only the start of its name is shown, never a value. |
| REDIS-013 | Count and delete the keys of one user. | The number and the reckoned memory of the keys below its prefix are read in bounded time. Deleting all of them is off until the owner allows it, shows the number first, needs the typed prefix and the owner password, goes in bounded steps, and is audited with the number. |
| REDIS-014 | Reach Redis from a container of the same server. | Redis answers as `redgres-redis:6379` on an internal Docker network that the owner joins a container to; a server that is updated gets it without a restart of Redis; the page of a user shows the URL for programs and the one for containers; no port is opened to other computers ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)). |

### Operations

| ID | Requirement | Acceptance criteria |
|---|---|---|
| OPS-001 | Install on a fresh server. | Fresh mode validates a clean target, accepts only PostgreSQL/Redis selections supported by the current Redgres release, resolves exact pinned artifacts, creates users/directories, configures services, records versions/digests, and passes verification. The limits of PostgreSQL and PgBouncer are for 10 to 20 websites and follow the memory of the server; an update brings them to an older installation without a restart and without changing what the owner set ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)). |
| OPS-002 | Adopt existing database services. | Existing mode auto-detects PostgreSQL, Redis, and PgBouncer versions/capabilities, checks optional expected-version assertions, inventories and backs up first, preserves cluster/data/config unless an explicit step is approved, and passes non-destructive compatibility checks. |
| OPS-003 | Verify the complete platform. | Command checks services, bindings, DNS, certificates, TLS rejection/acceptance, auth boundaries, HTTP health, tunnel routes, and backup prerequisites without printing secrets. |
| OPS-004 | Produce recoverable backups. | PostgreSQL logical backup, atomic Redis persistence snapshot/AOF/ACL capture, consistent SQLite backup, configuration manifest, checksums, retention, and encrypted off-host copy are defined. Backups are automatic, by default every day at 02:30; the owner chooses the days, the time, how often on such a day (up to every hour) and for how many days they are kept, or turns them off, with the owner password (ADR-027, ADR-034). A failure of Redis or of the records of Redgres, or too little room for the restore test, never costs the backup of the databases; the backup says what it lacks and what nobody tested (ADR-034). |
| OPS-005 | Update and roll back application releases. | Releases are immutable; `current` symlink switch is atomic; health gate runs; rollback never reverses data/schema/credential changes automatically. |
| OPS-006 | Enforce a release-owned service compatibility policy. | The UI/installer exposes the supported choices and recommendations from [COMPATIBILITY.md](COMPATIBILITY.md); a fresh installation defaults to the newest tested final release ([ADR-026](decisions/ADR-026-newest-versions-by-default.md)); unsupported, prerelease, unparseable, or mismatched service versions fail before mutation; configuration cannot widen support; service major/series upgrades are never implicit. |
| OPS-007 | Adopt or provision PostgreSQL capabilities safely. | PostgreSQL and PgBouncer have independent existing/fresh modes; existing mode defaults to inventory-and-preserve; optional extension packages/preloads/per-database enablement use an explicit release-supported plan; unrequested databases and `template1` remain unchanged; required restart and schema mutation are previewed, backed up, approved, verified, and reported as specified in [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md). |
| OPS-008 | Provide a setup address for the console that closes itself. | After install, the console answers on port `8989` for the owner's address only. When the owner signs in over the domain, or confirms by hand that it works, the port closes for good and its firewall rule goes. Until then there is no time limit while only single addresses or small networks may open it; when everybody may, it closes after 30 minutes; a limit that the owner sets always counts. The console says there that the connection is not encrypted. pgAdmin and Redis Insight never receive a public listener (ADR-012, ADR-024). |
| OPS-009 | Connect a domain from the UI (Domain & Network wizard). | The owner enters hostnames and authorizes Cloudflare (minimal-scope OAuth app or per-zone token); the server creates the tunnel, proxied/DNS-only records, Let's Encrypt DB certificates (DNS-01, auto-renew), and the Access policy, verifies them live, and reports changes without guessing zones or touching other zones; non-Cloudflare domains get manual-record instructions. Afterwards the page shows until when the certificate is valid that the databases really use, says in words when a renewal or a copy failed, when Cloudflare refuses the token and when the console answers without the sign-in in front of it, and lets the owner get the certificate again and replace the token with the owner password. |
| OPS-010 | Send backups away from the server by itself. | The owner sets up one place on the page **Backup and restore**, a storage with S3 or a server with SFTP, tests it, and chooses a password for the copies and how long they stay. Each automatic backup then goes there as the same locked file as a download, without a second copy on the disk, and brings a lost server back. The secrets are for root alone; a taken-over web process can neither lead copies elsewhere nor end them. A failed copy never makes a backup count as failed. Overview says so when no copy is outside this server for 7 days ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)). |
| OPS-011 | Tell the owner when something is wrong. | The console checks a fixed list every minute: services, disks, memory, connections, Redis, backups and their copies, the certificate of the databases, updates and a restart that wait, refused sign-ins, and a sign-in from a new address. It writes once at the start, once a day while it lasts and once when it is over, by e-mail, Telegram, Discord, Slack, ntfy or to a web address, at most five at once, and calls an address of a watch service while it works. Each way has a test that says in words what is wrong. The mark in the top bar, Overview and `GET /api/v1/status` show the same findings. Secrets are in one file with mode 0600, in no backup; changes need the owner password ([ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md)). |

## 5. Non-functional requirements

| ID | Requirement | Target |
|---|---|---|
| NFR-001 | Availability | Single-node best effort; service restarts automatically. No false HA claim. |
| NFR-002 | Performance | UI API p95 under 500 ms for local control operations excluding long PostgreSQL clone/backup operations; list endpoints bounded and paginated. |
| NFR-003 | Capacity | One operator-oriented instance, up to 500 PostgreSQL project databases/roles and 5,000 Redis ACL users; validate with synthetic tests before claiming. |
| NFR-004 | Accessibility | WCAG 2.2 AA target for core workflows; complete keyboard operation, visible focus, labels, error announcements, reduced motion. |
| NFR-005 | Browser support | Current and previous major Chromium, Firefox, and Safari. |
| NFR-006 | Observability | Structured logs to journald, request IDs, redaction, service health, bounded retention of logs and audit (PLAT-010). |
| NFR-007 | Supply chain | Direct application/build dependencies start from the latest stable security-supported compatible releases, are exactly pinned in reproducible manifests/lockfiles, receive reviewed automated update proposals, and pass complete tests, SBOM/license checks, vulnerability scanning, and rollback/migration review before release. Floating `latest`, prereleases, and unreviewed automatic major upgrades are forbidden. |
| NFR-008 | Portability | Linux amd64/arm64 application builds; supported deployment is one server with Ubuntu, Debian or AlmaLinux in the versions of [ADR-021](decisions/ADR-021-systems-redgres-runs-on.md), each after its rehearsal; Ubuntu 24.04 LTS is the first. |
| NFR-009 | Maintainability | Modular monolith with dependency boundaries; no package may reach PostgreSQL/Redis except its adapter. |
| NFR-010 | Data durability | SQLite WAL mode plus consistent backups; PostgreSQL/Redis durability follows documented service configuration and tested recovery objectives. |
| NFR-011 | Service compatibility | Every claimed PostgreSQL/Redis combination has reproducible integration, install/adoption, backup, and restore evidence tied to exact artifacts. |
| NFR-012 | Responsive interface | Every core owner workflow functions from 320 CSS px through wide desktop and at 200% zoom without viewport-level horizontal scrolling; sidebar, icon-rail, drawer, search, tables, dialogs, and login follow [UI_DESIGN_SYSTEM.md](UI_DESIGN_SYSTEM.md). |

## 6. UX requirements

- The authenticated shell uses a responsive left sidebar/icon rail/mobile drawer, sticky topbar search, and top-right owner menu as specified in [UI_DESIGN_SYSTEM.md](UI_DESIGN_SYSTEM.md).
- Navigation: Overview, the trees PostgreSQL, Redis and Server, then API and MCP, Settings and Documentation ([UX.md](UX.md)). PostgreSQL and Redis use distinct service identity while sharing interaction patterns.
- The unauthenticated login route is responsive, reveals no dependency state, and never renders the authenticated shell.
- Credentials use a modal/ticket with copy actions, explicit “shown now” wording, no auto-copy, no browser persistence, and forced clearing.
- Dangerous actions use a dedicated danger surface, state exact blast radius, require typed target, and require reauthentication where specified.
- Long operations return an operation ID and progress state; HTTP requests must not remain open indefinitely.
- Status colors are never the only signal.
- Feature work reuses shared design tokens/shell primitives and passes the documented responsive, keyboard, zoom, and visual review gate.

## 7. Release gates

The migration release cannot replace legacy consoles until all are true:

1. Source baselines are pinned and parity matrix is complete.
2. Critical source defects listed in [SOURCE_SYSTEMS.md](SOURCE_SYSTEMS.md) are fixed or intentionally superseded with tests.
3. Vault compatibility passes fixture and copied-record tests without modifying source records.
4. The complete matrix in [COMPATIBILITY.md](COMPATIBILITY.md), TLS, permission, destructive-action, backup, and restore suites pass using exact recorded artifacts.
5. Existing-server install rehearsal succeeds on a clone/staging host.
6. Cloudflare Access, loopback bindings, DNS-only raw endpoints, certificates, and UFW rules are observed on the live host.
7. Legacy fallback remains available through the observation window.
8. Operator signs off on backup restore and rollback rehearsal.
