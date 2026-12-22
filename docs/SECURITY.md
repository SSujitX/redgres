# Security architecture and threat model

## 1. Security objective

Redgres holds authority to create, modify, reveal, rotate, and destroy database access. Treat compromise of its owner session or administrator credentials as a high-impact control-plane incident. Cloudflare Access reduces exposure but does not eliminate application-level controls.

## 2. Trust boundaries

1. Internet ↔ Cloudflare edge.
2. Cloudflare Tunnel ↔ loopback Redgres origin.
3. Browser ↔ Redgres session/API.
4. Redgres process ↔ SQLite state.
5. Redgres process ↔ PostgreSQL administrative connection/vault.
6. Redgres process ↔ Redis ACL administrator connection.
7. Raw application clients ↔ public PostgreSQL/Redis TLS endpoints.
8. Host ↔ containers, filesystem secrets, backups, and off-host storage.

Cloudflare, the VPS provider, OS root, and backup administrator are privileged trust anchors. Document this honestly; Redgres cannot defend against a fully compromised root host.

## 3. Principal threats and controls

| Threat | Required controls |
|---|---|
| Credential theft from response/cache/history | POST-only reveal/issue, `no-store`, no-referrer, no URL secrets (exception: one-time `?ticket=` on the expert-tool hostname only; 60s, hashed at rest, not logged or audited), frontend memory clearing, Access + app auth |
| Session theft/fixation | 256-bit random opaque tokens, hash-at-rest, regenerate on login, idle+absolute expiry, Secure/HttpOnly/SameSite Strict, logout deletion |
| CSRF | Same-origin Origin/Referer validation plus per-session CSRF token for all mutations. Login and mutations accept `REDGRES_BASE_URL` and, when Domain apply has persisted a console hostname, `https://{console}`. That covers the bootstrap window when the file still has `:8989` but the owner is already on the tunneled hostname. `GET /api/v1/session` rotates the CSRF hash. The UI retries a mutation once after `403` `csrf_invalid` **CSRF token is invalid** by refreshing `/session` and sending the new header; **Origin check failed** is not retried. The shell CSRF copy may stay stale; the next mutation uses the same one-shot refresh. |
| Brute force | Argon2id (in-process serialized to one hash), generic login errors, fail-closed persistent username+effective-IP throttling (5 failures / 15m, exponential then 15m cap; failure reserved before hash), 20-failure/15m IP-wide spray lockout only for non-loopback identity, separate persistent reauth throttling, bounded attempt retention, Cloudflare Access/rate controls |
| SQL injection/identifier confusion | Parameterized values, `pgx.Identifier`/quoted identifiers, strict normalized identifiers, no arbitrary SQL endpoint |
| Redis privilege escalation | Dedicated ACL admin, protected users, one prefix, `-@all`, explicit command allow-list, no generic command API |
| Destructive operator mistake | Disabled-by-default features, protected targets, typed confirmation, fresh reauth, exact impact, audit, pre-action backup policy |
| Secret leakage in logs/audit/errors | Central redactor, structured allow-listed metadata, browser-safe typed errors, tests with canary secrets |
| Compromised dependency/build | Lockfiles, CI scans, SBOM, signed/checksummed releases, minimal production runtime |
| Tunnel bypass/UI direct exposure | Loopback bind, firewall verification, CI/config fail-closed, socket-listener verification |
| Raw database attack | TLS, SCRAM/ACL, least privilege, source firewall restrictions, patching, connection/rate monitoring |
| Backup theft or unusable backup | root-only local permissions, encryption off-host/in transit, checksums, retention, periodic isolated restore |
| Vault incompatibility/key loss | Immutable legacy secret backup, compatibility vectors, copied-record dry run, no in-place conversion during cutover |
| Cross-site scripting | React escaping, no unsafe HTML by default, self-only CSP, no external runtime script/font CDN |
| SSRF | No arbitrary connection tester/URL fetch endpoint; admin endpoints come only from trusted server config. Optional `REDGRES_PGADMIN_URL` / `REDGRES_REDISINSIGHT_URL` are operator-configured public hostnames returned on GET `/session` only; Load and GET `/status` never fetch, ping, proxy, or embed them. Opening uses `POST /api/v1/tools/{tool}/launch` (session + CSRF + `platform.network`). A loopback tool gate on the Tunnel origin ports reverse-proxies to the container after a one-time ticket; after that cookie the pgAdmin gate sets `X-Forwarded-User` from server config and strips client-supplied values. Deny never redirects to bootstrap `:8989`. Redgres does not proxy or iframe those tools on the console origin ([ADR-014](decisions/ADR-014-expert-tool-launch.md)). |

`rediss` administrator URLs that set go-redis `skip_verify` so TLS `InsecureSkipVerify` is true are rejected in every environment; the error names `REDGRES_REDIS_ADMIN_URL_FILE` and never includes the URL or password.

## 3.1 Legacy Fernet vault (PG-005 Partial)

`internal/secrets` decrypts committed Python `cryptography==49.0.0` fixtures with the sibling KDF (`database-console-vault-v1:` + secret, SHA-256, URL-safe Base64) and no Fernet TTL. Invalid, tampered, malformed, and wrong-key tokens fail as a single `ErrInvalidToken` and must not echo the key, token, or plaintext. The package does not read env, query PostgreSQL, or expose HTTP.

HTTP vault existence (same Partial): `GET /api/v1/postgres/databases/{db}` and `GET /api/v1/postgres/security` may query `public.project_credentials` for **role_name existence only** (`postgres.read`, not `postgres.credentials`). Ciphertext, `updated_at`, passwords, and `err.Error()` must not appear in HTTP, logs, or audit. Vault connect/query failure is 200 `not_available`/`vault_unavailable`, not 503. Copied production ciphertext (Gate 4) remains outstanding. POST reveal is a separate `postgres.credentials` + CSRF path. See [DATA_AND_SECRETS.md](DATA_AND_SECRETS.md) and [API.md](API.md).

Masked connection GET (PG-004/PG-005 Partial freeze): `GET /api/v1/postgres/databases/{db}/connection` is `postgres.read`, session required, no CSRF, not audited. Responses are `Cache-Control: no-store`. Masked URLs are omitted unless vault status is `present` and the matching public host/port keys are set. They never copy `REDGRES_POSTGRES_HOST` or admin `REDGRES_POSTGRES_PORT`. The GET does not decrypt, does not load the legacy vault secret file, and must not return `direct_url`, plaintext passwords, or sibling `has_saved_password`. Protected/missing names stay `404`. Vault failure stays 200 `not_available`.

POST connection reveal (PG-005 Partial freeze): `POST /api/v1/postgres/databases/{db}/connection/reveal` is session + `postgres.credentials` + CSRF. It SELECTs `encrypted_password` for the owner, decrypts with `internal/secrets` (no TTL), and returns a no-store credential payload (`one_time: false`). Audit action `postgres.credential.reveal` metadata is `database` and `owner` only. Missing vault row is `404`. Vault unavailable, missing/unreadable secret file, and invalid token are `503` (not sibling 404). Audit-fail after decrypt is 503 fail-closed and must not return the credential. AUTH-006 does not apply. `ensure_vault` DDL is forbidden. Canary password/token/secret must not appear in logs, audit, or error JSON. GET paths still do not decrypt.

POST database create (PG-003 Partial freeze): `POST /api/v1/postgres/databases` is session + `postgres.provision` + CSRF. AUTH-006 does not apply (no `owner_password`, no `POST /api/v1/auth/reauth`). Body is `{ database, owner }` only; the server generates the password (24-byte RawURLEncoding). Protected names are `403` `protected_resource` with **no DDL**. Request-time `ensure_vault` DDL is forbidden; fresh-host vault initialization belongs only to the root installer before application startup. Missing vault secret is `503` **before** DDL. Encrypt is `secrets.Encrypt` (Fernet inverse of Decrypt; no new module). Vault INSERT is parameterized; no upsert. Compensation drops only this operation’s role/database/vault row. Success audit `postgres.database.create` metadata is `database` and `owner` only. Audit-fail after success is 503 fail-closed and must not return the credential (cluster+vault remain; operator can Reveal). Canary password/token/ciphertext must not appear in logs, audit, or error JSON. `one_time` is JSON `false` because the password is vaulted; the response is still `no-store`.

POST credential rotate (PG-006 Partial freeze): `POST /api/v1/postgres/databases/{db}/credentials/rotate` is session + `postgres.credentials` + CSRF. AUTH-006 does not apply. Body is `{ confirmation }` only and must equal the path `{db}`; mismatch is `400` with no ALTER. Eligibility is the PG-012 formula re-read immediately before mutation (protected/missing/empty owner → `404`; superuser/non-login/`OwnerDenied` → `403`). Vault existence does not gate rotate. Missing vault key and vault unreachability are `503` **before** ALTER. Password is `postgresadmin.GeneratePassword()` then `secrets.Encrypt`. In-process per-owner TryLock; fail is `409` `operation_in_progress`. `ALTER ROLE … WITH PASSWORD … CONNECTION LIMIT 20` (quoted identifiers; string-literal password). Vault upsert is parameterized `ON CONFLICT (role_name) DO UPDATE`. Create INSERT stays without upsert. `ensure_vault` DDL is forbidden. If vault upsert fails after ALTER: `503` with copy that the PostgreSQL password was changed but the vault could not be saved; **do not** return the credential; the next rotate is recovery. Success audit `postgres.credential.rotate` metadata is `database` and `owner` only. Audit-fail after success is 503 fail-closed and must not return the credential. Canary password/token/ciphertext must not appear in logs, audit, or error JSON. `one_time` is JSON `false`; the response is still `no-store`. No SQLite storage of the project password.

POST database duplicate (PG-010 Partial freeze): `POST /api/v1/postgres/databases/{db}/duplicate` is session + `postgres.provision` + CSRF. AUTH-006 does not apply. HTTP always returns **202** after `InsertQueued` with no credential and never waits for TEMPLATE. Body is `{ database, owner }` only (new names); the worker generates the password. There is no feature flag. Protected new names are `403` with **no DDL**. Ineligible source is `404`/`403` with no TEMPLATE clone. Missing vault secret and vault unreachability are `503` **before enqueue**. An existing vault `role_name` for the new owner is `409` **before enqueue** (existence only, no decrypt). `CREATE DATABASE … TEMPLATE … OWNER …` uses quoted identifiers and is not run in a transaction. Source sessions are terminated (`pg_terminate_backend`, source `datname` only, exclude current backend) so TEMPLATE clone can proceed; this is disclosed in the UI, not `postgres.destructive`. Never `REASSIGN OWNED`, issue blanket `GRANT ALL`, or expand default privileges. Clone object transfer quotes catalog names with `pgx.Identifier.Sanitize` without the HTTP identifier allow-list; empty/NUL names fail closed and compensate. Protected/superuser-owned objects, objects with direct extension membership on their own catalog row (`pg_depend.deptype = 'e'`), and `SECURITY DEFINER` routines are skipped with their cloned ACLs unchanged. Subsidiary/internal extension objects without their own direct `deptype = 'e'` row are not proven skipped by local SQL characterization and remain a live PostgreSQL 17/18 evidence gap. Any old-owner membership needed for transfer is least-privilege and transaction-scoped, revoked before commit; usable pre-existing membership is preserved and non-inheriting pre-existing membership fails closed. Compensation drops the leftover clone first, then the vault row and created role only if that role owns zero databases; a vault-only row is left untouched. It never deletes another project vault or the source. Vault INSERT is parameterized; no upsert. Success audit `postgres.database.duplicate` metadata is `database`, `owner`, `source`, and `operation_id`. HTTP enqueue does not success-audit. Audit-fail after worker cluster+vault success keeps `succeeded` and does not compensate a complete clone. Canary password/token/ciphertext must not appear in logs, audit, or error JSON. The 202 body has no credential and is still `no-store`. This Partial is **202 after InsertQueued**; the worker writes the operations row and vault INSERT.

DELETE selected rows (PG-008 / AUTH-006 Partial freeze): `DELETE /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows` is session + `postgres.destructive` + CSRF + `REDGRES_FEATURE_POSTGRES_ROW_DELETE` (default off). Flag off is `403` `forbidden` **before** JSON decode, with **no** PostgreSQL and **no** audit. AUTH-006 is in-handler `Reauthenticate` on body `owner_password` (same as Redis ACL delete). There is no `POST /api/v1/auth/reauth`. Body is `{ table_confirmation, owner_password, primary_key_values }` only; `primary_key_column` is an unknown field. Server discovers a single-column primary key from parameterized `information_schema` (not client column, not `::regclass`, not `LIMIT 1`). Composite or missing PK is `400` with no `DELETE`. Values are parameterized `IN ($1…$n)`; identifiers quoted (`pgx.Identifier.Sanitize` / `QuoteCatalogIdentifier`). Protected/missing targets are `404` like GET rows, not `403` `protected_resource`. Backup freshness is **not** required (not DROP DATABASE). Success audit `postgres.rows.delete` metadata is `database`, `schema`, `table`, and `deleted` count; never PK values, SQL, or password. Audit-fail after DML is 503 fail-closed (rows stay deleted). Canary `owner_password` must not appear in logs, audit, or error JSON. This Partial is in-request **200**; it does not create an operations row. Gate 4 does not apply.

POST database truncate (PG-009 / AUTH-006 Partial freeze): `POST /api/v1/postgres/databases/{db}/truncate` is session + `postgres.destructive` + CSRF + `REDGRES_FEATURE_POSTGRES_TRUNCATE` (default off). Flag off is `403` `forbidden` **before** JSON decode, with **no** PostgreSQL and **no** audit. AUTH-006 is in-handler `Reauthenticate` on body `owner_password`. There is no `POST /api/v1/auth/reauth`. Body is `{ database_confirmation, owner_password }` only. Confirmation is the path `{db}`. Server lists BASE TABLEs with existing `listTablesSQL` then runs **one** quoted `TRUNCATE TABLE … RESTART IDENTITY` of that complete set (no `CASCADE`, no per-table loop). Truncated list (`>500`) is `409` with no SQL. Protected/missing targets are `404` like GET tables, not `403` `protected_resource`. Backup freshness is **not** an HTTP gate (table-set mutation, not DROP DATABASE). In-process TryLock on database name; serialize with PG-011 drop map (if drop holds the name, `409` **A drop is already in progress.**). Fail on the truncate map is `409` `operation_in_progress`. Success audit `postgres.database.truncate` metadata is `database`, `truncated` count, and `total_tables`; `failed` is `[]` on 200. Statement failure is `503` with no partial 200. Audit-fail after TRUNCATE is 503 fail-closed (tables stay truncated). Canary `owner_password` must not appear in logs, audit, or error JSON. This Partial is in-request **200**; it does not create an operations row. Gate 4 does not apply.

DELETE database (PG-011 / AUTH-006 Partial freeze): `DELETE /api/v1/postgres/databases/{db}` is session + `postgres.destructive` + CSRF + `REDGRES_FEATURE_POSTGRES_DROP` (default off; `envBool`). Flag off is `403` `forbidden` **before** JSON decode, copy **Drop is turned off.**, with **no** PostgreSQL and **no** audit. AUTH-006 is in-handler `Reauthenticate` on body `owner_password`. There is no `POST /api/v1/auth/reauth`. Body is `{ database_confirmation, owner_password }` only. Unknown fields include `backup_confirmed`, `drop_role`, `force`, `cascade`. Confirmation is the path `{db}`. Protected/missing targets are `404` like GET details / truncate, not create’s `403` `protected_resource`. Terminate with existing `terminateDatabaseSQL` (`pid <> pg_backend_pid()`), then quoted `DROP DATABASE` via `execSimple` (cannot run in a transaction). **Do not use `WITH (FORCE)`.** Do not reuse compensation `TerminateAndDropDatabase` (it swallows terminate errors). Optional `DROP ROLE IF EXISTS` only when the owner is not `OwnerDenied` and `OwnedDatabaseCount == 0` after DROP DATABASE; otherwise skip role and vault, omit `dropped_role`, still HTTP 200. DROP ROLE failure after DROP DATABASE is `503` **The database was dropped but the project role could not be removed.** Vault `DELETE` by `role_name` only if DROP ROLE succeeded. Backup freshness HTTP gate is implemented after AUTH-006 and before terminate/`DROP DATABASE`: jail-root `current.json` only; unset/unusable catalog is `503` **Backup catalog is not configured.** (never echo the path); `EvaluateDropGate` deny is `403` with the evaluator reason. An allowed manifest is not sufficient by itself: `VerifyPostgresDatabaseArtifact` must open and stream exactly one matching existing regular artifact under the jail, recheck file identity, and match actual size plus lowercase SHA-256. Missing, symlinked, replaced, non-regular, wrong-size, or wrong-hash bytes fail as the same secret-safe 503 with no destructive SQL and no verifier details in JSON or audit. No `backup_confirmed` body field, no checkbox-as-authorization. Live dump/copy/restore is not this slice; PG-011 and OPS-004 stay Partial. UI discloses **Recovery requires a valid external backup** / **Cannot be undone.** §6.7 Complete still requires live backup/restore evidence. In-process TryLock on database name (new map; not rotate/duplicate); serialize with truncate. Success audit `postgres.database.drop` metadata is `database`, `owner`, and `dropped_role` only when the role was dropped; failure metadata is `database` only. Audit-fail after DROP DATABASE is 503 fail-closed (database stays dropped). Canary `owner_password` must not appear in logs, audit, or error JSON. This Partial is in-request **200**; it does not create an operations row. Gate 4 does not apply (no decrypt). There is no `ENABLE_DESTRUCTIVE_ACTIONS`. `POST /api/v1/postgres/databases/{db}` stays `405`.

## 4. Authorization model

Migration release has one owner role. Authorization remains capability-based internally so future roles do not require rewriting handlers:

- `platform.read`
- `audit.read`
- `postgres.read`, `postgres.provision`, `postgres.credentials`, `postgres.destructive`
- `redis.read`, `redis.provision`, `redis.credentials`, `redis.destructive`

The owner receives all capabilities. HTTP handlers ask the authorization service; they do not assume “authenticated means allowed.” Cloudflare identity is not automatically mapped to a Redgres role in v1.

## 4.1 Owner password and bootstrap (implemented)

- Owner bootstrap is CLI-only: `redgres create-owner --username NAME [--sqlite-path PATH] [--replace]`. There is no HTTP bootstrap route. An existing owner is not overwritten unless `--replace` is set.
- Live `deploy/install.sh` runs `create-owner --generate --password-fifo` only when `/dev/tty` can be opened **and** `create-owner -h` lists `-password-fifo`. The binary can write the fifo without a TTY; the installer still skips owner creation when `{ : >/dev/tty; }` fails so the finish box does not swallow a password with nowhere safe to show it. Without the fifo flag the installer uses `--generate`, which still requires a controlling terminal. The generated password is captured through a root-owned `0600` named pipe when the flag exists and printed once in the finish box on a TTY (or a test TTY sink). It is never written to installer stdout when that stdout is not a TTY, and never to installer logs. Redis/Postgres passwords stay in `/etc/redgres` files and are not printed.
- Passwords are hashed with Argon2id (`golang.org/x/crypto/argon2` `IDKey`) using RFC 9106’s second option: time=3, memory=64 MiB, threads=4, 16-byte salt, 32-byte key. The stored value is the PHC string `$argon2id$v=19$m=65536,t=3,p=4$…` as UTF-8 bytes in `owners.password_hash`.
- v1 password policy (NIST SP 800-63B-4 / OWASP, no MFA): at least 15 Unicode code points; reject empty/all-whitespace and passwords equal to the normalized username; reject bodies longer than 1024 bytes; no composition rules. There is no `REDGRES_MIN_PASSWORD_LENGTH` setting.
- Session and CSRF tokens are 256-bit hex; SQLite stores SHA-256 only. Login deletes prior sessions for that owner.
- Effective client IP for lockout and audit is `RemoteAddr` host. When that host is loopback and `CF-Connecting-IP` is present as exactly one `net.ParseIP`-valid IP (trim space; reject empty, ports, commas, multiple values, non-IP), that header IP is used. Non-loopback `RemoteAddr` ignores a spoofed `CF-Connecting-IP`. `X-Forwarded-For`, `X-Real-IP`, and `True-Client-IP` are never trusted. Official Cloudflare origin identity is `CF-Connecting-IP` ([HTTP request headers](https://developers.cloudflare.com/fundamentals/reference/http-headers/); Tunnel origins see the cloudflared process address and must use `CF-Connecting-IP` for HTTP, [connectivity options](https://developers.cloudflare.com/cloudflare-one/networks/connectivity-options/)).
- Username+IP lockout uses the effective client IP. IP-wide spray lockout (20 failures / 15 minutes) applies only when the effective client IP is not loopback. If identity is still loopback (missing or invalid header), spray is skipped so one operator cannot 429 the whole console.
- A failure attempt is reserved in one SQLite transaction before Argon2id `Verify` / `VerifyUnknown`. If the reserved count would exceed the threshold, the handler returns `rate_limited` without hashing. Concurrent password hashing is serialized in-process to one Argon2id (single-owner console; SQLite `MaxOpenConns(1)`).
- Login failure is not reported as `401` unless its attempt insert and bounded retention complete. Any attempt-store read/write failure is `503`. Twenty failures across usernames from one non-loopback effective client IP in 15 minutes lock that IP for 15 minutes; invalid usernames count under a fixed placeholder and are never persisted raw. Attempt history is capped at 1,000 recent rows.
- AUTH-006 password checks use a separate persistent username + effective-client-IP stream in the same control-state table. Five recent reauth failures use the login exponential/capped lockout parameters, then return `429` + `Retry-After` without hashing. Reauth rows do not contribute to login/IP-spray counts. Missing-owner and wrong-password paths reserve a failure, then perform password-cost work, and return the same `403 reauth_required`; attempt persistence failure is `503`.
- Login and reauth success clear failures and record success in one SQLite transaction and fail closed if that transaction fails.
- Login success and logout fail closed if the audit insert fails.
- A sign-in lockout writes one `rate_limited` audit row per lockout (per IP, or per username+IP), not one per refused request.
- Audit retention: events older than 365 days are removed, and the newest 100,000 rows are kept. Rejected sign-ins are capped separately at 20,000 rows so a password-guessing run cannot push out real history. `redgres serve` prunes at start and every 24 hours.
- `create-owner --replace` updates the owner hash/name, revokes all owner sessions, and records the secret-safe `owner.replace` audit event in one SQLite transaction. Audit failure rolls back the owner and session changes.
- `create-owner --generate` requires a controlling terminal, generates the password (24 crypto/rand bytes → 32-char URL-safe), and stores it. Without `--password-fifo` it prints the password once to `/dev/tty`. With `--password-fifo PATH` (absolute named pipe, no symlink) it writes the password once to that pipe and does not print it to `/dev/tty` (the installer finish box is then responsible for the one TTY display). Never argv/stdout/log. If display or fifo write fails after persist it errors with `owner created but the generated password could not be displayed; rerun create-owner --generate --replace`. `--password-fifo` requires `--generate`.
- Cloudflare API, tunnel, OAuth, and app-side certbot DNS credentials stay in regular files under `/var/lib/redgres/secrets` (`0700` `redgres:redgres`; files `0600`). The root helper no-follow reads the strict Certbot token line and atomically refreshes `/var/lib/redgres-tls/certbot-dns.ini` (`root:root 0600`) for renewal; acknowledged Domain disconnect removes this snapshot. Tokens are never stored in SQLite, returned, logged, or audited. GET `/api/v1/domain` `activity` is allow-listed step labels/states plus stable TLS failure classes and an optional normalized rate-limit retry time—never raw errors. The root service uses fixed production defaults and never imports application-writable `redgres.env`; production rejects divergent helper paths. Root result, active-claim, and cleanup-ack files use root-created bounded/atomic operations. Root-only target/lineage manifests constrain service mutation and renewal. Certificate/key copies and configs roll back as one transaction when reload or served-leaf verification fails. Test-only overrides require direct helper invocation. Empty token/tunnel paths disable apply.
- `POST /api/v1/auth/password` (owner change-password) is session + origin + CSRF and credential-bearing (`Cache-Control: no-store, max-age=0`, `Pragma: no-cache`). It verifies the current password through the rate-limited AUTH-006 `Reauthenticate` stream, rejects `new == current` (`422` `same_as_current`), validates the new password against the v1 policy, then updates the hash, deletes every owner session, and records the secret-safe `owner.password_change` success audit in one SQLite transaction (an audit failure rolls the whole change back). Wrong current is `403` `reauth_required`, throttle is `429` + `Retry-After`, weak/long new is `422` with `fields.new_password`; failures are audited (`failure`/`rate_limited`, `username` only). The new password is never logged, audited, or returned.
- Redis user create fail-closes if the audit insert fails after `ACL SETUSER` succeeds; the one-time credential is not returned. Named-preset create (`cache-read-write`, `read-only`, `queue-worker`) and custom create (`preset: custom` plus `commands` ⊆ `AllowedCommands()`) use the same fail-closed path. Named-preset and custom allow-list PATCH fail-closes the same way after prefix/grant `ACL SETUSER` and does not return `user`; it uses `redis.provision`, not `redis.destructive`. Custom create and custom PATCH expand only through `AllowedCommands()` (the unique-sorted union of named-preset command sets). A deny-list is insufficient; unknown names, categories, `@all`, `acl`, `config`, `eval`, `flushall`, and ACL modifiers fail closed before Redis. Audit metadata is `username`, `preset` (actual/inferred), and `key_pattern` (plus `queue_kind` only when the actual preset is `queue-worker`) and never the command list. Enable/disable fail-closes the same way after `on`/`off` and do not return `user`. Rotate fail-closes the same way after `resetpass`/`>password` and does not return `credential`, `password`, or `user`. Redis ACL delete (REDIS-008 Partial) uses `redis.destructive` plus CSRF and in-handler AUTH-006 (`LookupOwnerByUsername` + `Verify` on the DELETE body `owner_password`). There is no `POST /api/v1/auth/reauth` and no short-lived reauth grant. Wrong password is `403` `reauth_required` with failure audit metadata `username` only and no Redis call. Delete fail-closes if the audit insert fails after `ACL DELUSER` succeeds (user already gone). Protected names never call `ACL DELUSER`. Request `owner_password` is never logged, audited, cached, or returned. No `REDGRES_FEATURE_REDIS_USER_DELETE` flag.
- GET `/api/v1/redis/presets` is a session + `redis.read` catalog of named command sets. GET `/api/v1/redis/commands` is a session + `redis.read` catalog of `AllowedCommands()`. Neither is a credential-bearing route: they do not return passwords, URLs, or tickets, do not call Redis, and do not write audit.

## 5. Protected resources

Minimum PostgreSQL deny set:

```text
postgres
template0
template1
database_console_vault
redgres (if a PostgreSQL control database is ever introduced)
```

Also deny configured maintenance/admin databases and any database whose owner is a protected role. Minimum protected PostgreSQL roles include `postgres`, `database_console`, `onelife_pg_admin`, PgBouncer auth roles, Redgres admin roles, and built-in `pg_*` roles.

Minimum Redis protected users include `default`, `admin`, legacy `redact_admin`, and the configured Redgres Redis administrator. Protection is case-normalized according to Redis username semantics used by the adapter.

Protection checks occur in use cases immediately before mutation and are tested even when feature flags are enabled.

## 6. Destructive-operation protocol

For drop/truncate/row delete/Redis user delete:

1. Feature/capability enabled.
2. Current authenticated session and valid CSRF/origin.
3. Resource re-read from the backend.
4. Protected-resource policy passes.
5. Exact target typed confirmation passes.
6. Fresh owner-password reauthentication passes (or a short-lived server-side reauth grant in a future ADR). Redis ACL delete, PostgreSQL row delete, PostgreSQL truncate, and PostgreSQL drop implement this as an in-handler password check on the mutation body, not a reauth endpoint.
7. Optional backup freshness requirement passes for database-level destruction (DROP DATABASE). Truncate is a table-set mutation and does **not** use this HTTP gate. ADR-011 freezes filesystem manifest schema v1 and a pure `EvaluateDropGate` (`internal/backup`): target-matched PostgreSQL artifact, `completed_at` ≤24h, off-host `completed` for this set with `copied_at` ≥ `completed_at`, isolated restore of this `backup_set_id` with `outcome=succeeded` and `completed_at` ≤30d. `EvaluateDropGate` fails closed when evaluation `Now` or restore `completed_at` is the zero time. Catalog jail is `REDGRES_BACKUP_CATALOG`; the only manifest is jail-root `current.json`; clients never supply a path; production jail is under `/var/lib/redgres`; reserved `?#%` / NUL are rejected without echoing the path. Unset catalog is `503` **Backup catalog is not configured.** HTTP DROP loads `current.json`, calls `EvaluateDropGate`, then streams and verifies the selected artifact's real bytes, size, SHA-256, and file identity after AUTH-006 and before terminate/`DROP DATABASE`. UI disclosure is not authorization; sibling client checkbox is forbidden as the sole guard. Live dump/copy/restore is installer-recovery. OPS-004 remains the Complete blocker.
8. Mutation executes with timeouts/target lock.
9. Success/failure and safe metadata are audited.
10. Response reports actual effect and any partial failure.

Never make browser confirmation the sole guard.

## 7. HTTP controls

- CSP: `default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'`.
- `X-Content-Type-Options: nosniff`.
- `Referrer-Policy: no-referrer`.
- `Permissions-Policy: accelerometer=(), autoplay=(), camera=(), display-capture=(), encrypted-media=(), fullscreen=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), midi=(), payment=(), picture-in-picture=(), screen-wake-lock=(), usb=(), xr-spatial-tracking=()`.
- `Cross-Origin-Opener-Policy: same-origin`.
- The origin does not set `Strict-Transport-Security`. Cloudflare owns HSTS so the application cannot emit a conflicting partial policy.
- `style-src 'self'` (no `unsafe-inline`) blocks React `style={{…}}` attributes. Use stylesheets/classes, or propose a reviewed CSP change.
- No wildcard CORS. Same-origin deployment normally needs no CORS middleware.
- Request bodies, timeouts, headers, and concurrent long operations are bounded.
- JSON request bodies that are decoded as JSON reject unknown fields and trailing JSON values. Empty-body and ignore-body routes stay as already frozen (PG-005 reveal; REDIS-007 rotate).
- Every API response is `Cache-Control: no-store`. Credential-bearing route success and error paths additionally use `max-age=0` and `Pragma: no-cache`.
- Health endpoint reveals no versions, hostnames, secrets, or internal errors to unauthenticated callers.

## 8. Service hardening

**This Partial:** the application systemd unit uses `User=redgres`, `Group=redgres`, `UMask=0077`, `NoNewPrivileges=true`, `PrivateTmp=true`, `ProtectSystem=strict`, `ProtectHome=true`, and `ReadWritePaths=/var/lib/redgres /etc/redgres` so confirm-reachable can rewrite `redgres.env`. Restricted address families and capability bounding remain outstanding. Validate each new directive against SQLite, DNS/TLS, and credential loading; do not copy hardening flags blindly.

Production SQLite state is confined to a verified real `/var/lib/redgres` directory (not a lexical prefix check alone). Paths containing `?`, `#`, `%`, or NUL are rejected without echoing the path. The control-state database is opened as a filesystem path, not a concatenated `file:` URI, so SQLite URI percent-decoding cannot retarget the file; WAL, foreign keys, and busy timeout are set with post-open `PRAGMA` statements. Ancestor and intermediate directory components are inspected with `Lstat` and rejected if they are symlinks or non-directories; directories are created and files are opened relative to an `os.Root` jail. Redgres rejects symlink and non-regular SQLite main/journal/WAL/SHM files, including a final-component file/dir/WAL symlink, and verifies the opened file identity across SQLite startup before accepting the database. PostgreSQL password/vault files and the Redis administrator URL file use the same ancestor-walk and final-component no-symlink file-identity pattern; production permission checks use the opened file metadata before contents are read.

Redis container runs without publishing plaintext 6379 publicly, uses a pinned image digest/version, a read-only root filesystem where compatible, dropped capabilities, resource limits, restart policy, and explicit persistent mounts. PostgreSQL/PgBouncer remain dedicated host services with least-readable TLS keys.

## 9. Secret scanning and tests

CI must scan repository history/diff for secrets and run canary tests that place recognizable fake credentials in adapter errors and verify absence from:

- structured logs;
- audit metadata;
- HTTP errors;
- request IDs/metrics;
- SQLite state;
- frontend storage/snapshots.

Audit writes are action-specific and fail closed: each known action has an explicit metadata-key allow-list, and recursive secret-like keys, credential URLs, nested/unsupported values, oversized metadata, unknown actions, or unknown keys are rejected before SQLite insert. Read APIs still never select raw metadata.

Security review is mandatory for auth, crypto, URL generation, destructive operations, Redis command sets, proxy/IP handling, install scripts, and backups.

## 10. Incident priorities

1. Contain public exposure or active account compromise.
2. Preserve evidence without logging additional secrets.
3. Rotate the exact secret class and all dependent credentials.
4. Verify service/configuration and review audit/host logs.
5. Restore/rebuild only from validated artifacts.
6. Document root cause and add a regression test/runbook change.

Specific procedures belong in [OPERATIONS.md](OPERATIONS.md); live commands must be validated against the actual host first.
