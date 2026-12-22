# Changelog

All notable changes to Redgres will be documented here. The project intends to follow Semantic Versioning after its first public release.

## Unreleased

### Upgrade notes

- Redis on servers installed with 1.2.3 or earlier keeps its ACL users in memory only: a Redis restart deletes them. After updating, run the `redis-acl-persist` command that the update prints. Redis restarts for a few seconds.
- `uninstall.sh` now deletes only the PostgreSQL cluster, PgBouncer, and Redis that Redgres created. `--purge-all-databases` is the explicit way to delete everything.
- TLS issuance answers `202` and continues in the background; read the result from `GET /api/v1/domain`.

### Added

- Pages have their own address, so reload, bookmarks, and Back work.
- `install.sh --release-tarball` installs a local release. A failed install prints the command that continues it. Updates can be retried, and `--repair` reinstalls the running version.
- The console is always reachable through an SSH port forward, also after the domain was disconnected.

### Fixed

- Redis: every ACL change is saved to disk, and rules left by hand-written selectors are cleared. The console warns when Redis cannot save them.
- PostgreSQL: duplicating a database keeps sequence ownership; a clone interrupted by a restart is never reported as finished without proof; other changes to the same database wait for it; large integer keys are exact; extension tables are not truncated.
- Domain: connecting with Cloudflare OAuth works from a normal browser; a failed apply removes what it created; existing DNS records and Access apps are never replaced without confirmation; port 8989 is really closed; a disconnect can be finished with a new token.
- Sessions: an expired session returns to the sign-in form and clears shown passwords; signing out also ends access to pgAdmin and Redis Insight, including open connections; a sign-in lockout ends without a reload.
- Long operations are no longer cut off by the server's write timeout.
- Installer: command failures that were hidden now stop the install; passwords are filtered from logs with Ubuntu's default `awk`; the first-run port is limited to the operator's address by the listener as well as the firewall; another Cloudflare tunnel on the server keeps running.
- The audit log is bounded to one year and 100,000 rows.

### Release process

- GitHub Actions are pinned to commits, and a release is published only after the Go, web, and installer tests pass.

## 1.2.3 and earlier

Release notes are on GitHub. Early foundation work:

### Fixed

- Databases details ignore a slower prior selection; long identifiers wrap; details announce loading and show the full security flag set.
- Table-list connections pin `search_path` (including `pg_temp`) at startup, re-validate the database name in the adapter, and fetch at most 501 catalog rows.

### Added

- Wave 0 compiling foundation: `github.com/SSujitX/redgres` on Go 1.27.0, Chi v5.3.2, `modernc.org/sqlite` v1.57.0, fail-closed Core configuration, checksummed SQLite migrations, `/api/v1/healthz`, embedded React 19.2.8 boot document, and a SHA-pinned CI skeleton.
- Owner auth (AUTH-001–005, login/logout audit): CLI `create-owner`, Argon2id PHC hashes (`golang.org/x/crypto` v0.55.0), hashed sessions/CSRF, origin+CSRF mutations, username+IP lockout, and `/api/v1` login/logout/session.
- Browser login and authenticated shell chrome (tokens.css). Login never calls `/api/v1/healthz`. Navigation search is client-side only. Redis pages remain “Not connected” placeholders.
- PostgreSQL read-only inventory (PG-001/002): `GET /api/v1/postgres/databases` and `/{db}` via `pgx/v5` `v5.10.0`, plus a Databases ledger/details view. Protected names/owners 404 like missing databases. Vault status is `not_available`. No mutations.
- PostgreSQL table list API (PG-007 partial): `GET /api/v1/postgres/databases/{db}/tables` lists `BASE TABLE` schema/name pairs (cap 500). No row browse or quoting of those names.
- Databases inspector table list (PG-007 partial): schema/name pairs, empty/503/truncated, and stale-selection isolation.
- PostgreSQL row browse API (PG-007 partial): `GET .../tables/{schema}/{table}/rows` with offset/limit and bounded `q`. No DELETE.
- Databases inspector row browse (PG-007 partial): activate a table to load a bounded row grid, submit `q`, and page Previous/Next. No DELETE.
- Initial product, architecture, security, migration, deployment, backup, testing, operations, and open-source specifications.
- Agent instructions, architecture decision records, contribution templates, and requirements traceability skeleton.
