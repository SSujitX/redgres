# HTTP API contract

`GET /api/v1/openapi.json` describes every route with its fields and its answer. It is made from the table in `internal/httpapi/catalogue.go`, like the router and the MCP tools. This file says what a schema cannot: checks and their order, limits, refusals and what is recorded.

## Conventions

- Prefix: `/api/v1`.
- JSON only for API requests/responses.
- Session cookie: opaque HttpOnly cookie; browser sends `X-CSRF-Token` on mutations.
- A route takes the session of the owner, which has every capability, or an API key, which has only those it was made with ([API keys](#api-keys-adr-017)). A route that is *console only* takes no key. Where this file says that a route requires a session, a key with the capability does as well, unless the route is console only.
- Every JSON answer includes `request_id`, except the OpenAPI document.
- `X-Request-ID` is a server-generated 128-bit value (32 lowercase hex characters) echoed as `request_id`. An inbound `X-Request-ID` is not trusted or copied (log-injection defense; intentional divergence from the Redis source).
- All `/api/v1/*` responses set `Cache-Control: no-store`. Credential-bearing routes (including login/session CSRF responses and every project credential issue/reveal/rotate route) strengthen this to `Cache-Control: no-store, max-age=0` plus `Pragma: no-cache` on success and error paths.
- Body limit: 64 KiB by default; lower endpoint limits are allowed.
- Request bodies that are decoded as JSON reject unknown fields and trailing JSON values. Empty-body and ignore-body routes stay as already frozen: they do not decode a password, and extra JSON is ignored (PG-005 and REDIS-011 reveal). Do not force those routes through `decodeJSON`. The body of a Redis rotation is optional; when there is one, it is decoded.
- List endpoints use cursor pagination where records can grow; row browsing uses bounded offset/keyset semantics documented per endpoint.
- Credentials never appear in GET responses.

Success envelope may contain resource-specific keys. Error shape is stable:

```json
{
  "error": {
    "code": "validation_error",
    "message": "Safe operator-facing message",
    "fields": {}
  },
  "request_id": "..."
}
```

`fields` is present only for field-level validation errors.

Core error codes: `unauthorized`, `forbidden`, `csrf_invalid`, `rate_limited`, `validation_error`, `protected_resource`, `conflict`, `not_found`, `method_not_allowed`, `reauth_required`, `password_needed`, `code_wrong`, `sign_in_expired`, `dependency_unavailable`, `outcome_unknown`, `operation_in_progress`, `insecure_transport`, `console_only`, `setup_link_invalid`, `internal`. `insecure_transport` and `console_only` concern API keys, `setup_link_invalid` the link that creates the account. `outcome_unknown` is a `503` for a change of PostgreSQL rows whose answer was lost: it may have been saved, so load the data again instead of repeating the request.

## Authentication/platform endpoints

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/setup/check` | Say whether a setup link still works; no session |
| POST | `/api/v1/setup` | Create the owner with a setup link and issue session + CSRF; no session |
| POST | `/api/v1/auth/login` | Authenticate owner and issue session + CSRF, or ask for the code of the second step |
| POST | `/api/v1/auth/login/code` | Second step of the sign-in; issue session + CSRF |
| POST | `/api/v1/auth/confirm` | Owner password again, to see saved passwords for 30 minutes |
| GET | `/api/v1/auth/two-step` | Whether the second step is on |
| POST | `/api/v1/auth/two-step/start` | Make a secret for the app; the second step is not on yet |
| POST | `/api/v1/auth/two-step/on` | Turn the second step on, with a code of the app |
| POST | `/api/v1/auth/two-step/off` | Turn it off |
| POST | `/api/v1/auth/two-step/recovery-codes` | New recovery codes; the ones before end |
| POST | `/api/v1/auth/logout` | Delete session |
| POST | `/api/v1/auth/password` | Change owner password (verify current, invalidate all sessions) |
| GET | `/api/v1/session` | Return owner identity, rotated CSRF, enabled capabilities/tool links |
| GET | `/api/v1/healthz` | Liveness/state DB health, no auth secrets; on the server itself also whether the console gets into one service |
| GET | `/api/v1/status` | Which services answer, and what needs the owner (`platform.read`) |
| GET | `/api/v1/backup` | Last backup run, last backup, last restore test, off-host copy, and whether a backup is overdue (`platform.read`) |
| GET | `/api/v1/search?q=&limit=` | Authenticated bounded search over manageable resource metadata/navigation; no secrets or destructive execution |
| GET | `/api/v1/audit?cursor=&limit=` | Paginated redacted audit history |
| GET | `/api/v1/operations/{id}` | Long-operation state/result summary (`platform.read`; ADR-010; no CSRF) |
| POST | `/api/v1/tools/{tool}/launch` | Mint a one-time expert-tool launch URL (`pgadmin` or `redisinsight`; `platform.network` + CSRF; ADR-014) |
| POST | `/api/v1/tools/pgadmin/credentials/reveal` | Reveal saved pgAdmin email/password (`platform.network` + CSRF; `no-store`) |

Session cookie name: `redgres_session` (opaque 64-hex token, `Path=/`, `HttpOnly`, `SameSite=Strict`, `Secure` from `REDGRES_COOKIE_SECURE`, and always when the browser came with `https`). Mutations send `X-CSRF-Token`.

**POST `/api/v1/setup/check`** and **POST `/api/v1/setup`** belong to the page `/setup`, where the owner of a new server creates the account ([ADR-022](decisions/ADR-022-one-command-install.md)). Root makes the link `ORIGIN/setup#TOKEN` with `redgres setup-link` ([CONFIGURATION.md](CONFIGURATION.md#owner-bootstrap-cli)). The token is 32 random bytes as base64url without padding, 43 characters. It works once, for 30 minutes, and only while there is no owner.

Both routes need no session, and like the login a matching `Origin` or `Referer` and no CSRF header. Both answer with `Cache-Control: no-store, max-age=0` and `Pragma: no-cache`. A request with any `Authorization: Bearer` header is refused with `403` `console_only`, whether the key is good or not. Unknown fields and trailing JSON are refused with `400`.

| | `/setup/check` | `/setup` |
|---|---|---|
| Body | `{"token":"…"}`, at most 1 KiB | `{"token":"…","username":"admin","password":"…"}`, at most 8 KiB |
| Success | `204`, nothing changes | `200`, the cookie and JSON of a login |
| A link that is wrong, used, replaced or too old, or there is an owner | `403` `setup_link_invalid` | the same |
| The username or the password is not allowed | | `422` `validation_error` with `fields.username` = `invalid`, or `fields.password` = `too_weak` or `too_long`. The link still works |
| Too many attempts | `429` `rate_limited` with `Retry-After` | the same |
| The control state cannot be read or written | `503` `dependency_unavailable` | the same, and no owner was made |

The message of `setup_link_invalid` is always `This link does not work. It was used already or is too old.` It never says which of these it was. The rules for username and password are those of `create-owner`. Attempts are counted for each effective client IP in a stream of its own, with the lockout of the login, so they never lock a later sign-in. A link that works clears them.

**POST `/api/v1/auth/login`** requires a matching `Origin` or `Referer` (no CSRF header). Body: `{"username":"admin","password":"…"}`. Unknown fields are rejected. Success `200`:

```json
{"owner":{"username":"admin"},"csrf_token":"<64 hex>","request_id":"<32 hex>"}
```

With the second step on ([below](#second-step)), the right password answers `200` `{"step":"code","request_id":"…"}` instead: no session, no user name, and a cookie `redgres_sign_in` for the next request.

Generic failure is `401` `unauthorized` with message `Invalid username or password.` Effective client IP for lockout and audit is `RemoteAddr` host; when that host is loopback and `CF-Connecting-IP` is exactly one `net.ParseIP`-valid IP (trim space; reject empty, ports, commas, multiple values, non-IP), and the connection comes from the tunnel, from the account in `REDGRES_PROXY_ACCOUNT`, or from root after a domain setup by hand, that header IP is used. Non-loopback `RemoteAddr` ignores `CF-Connecting-IP`, and so does a connection of any other program on the server; its attempts count for its account, from whatever address of `127.0.0.0/8` it comes. An IPv6 address counts as its /64. After 50 failures in 15 minutes from addresses where the owner did not sign in during the last 90 days, further attempts from such addresses are looked at one every two seconds. Five may wait for that, one of each IPv4 address or IPv6 /48; everybody else gets `429` with `Retry-After: 11` and `Somebody is trying many passwords here, so a new place has to wait. Try again later.` Who hangs up while waiting gives the place back, and the attempt stays counted. Failures of programs on the server are counted apart from those of the internet, so a crowd there does not hold a sign-in through SSH. `X-Forwarded-For`, `X-Real-IP`, and `True-Client-IP` are never trusted. Five recent failures for one normalized username + effective client IP use the existing exponential lockout (15-minute cap). A failure attempt is reserved in one SQLite transaction before Argon2id `Verify` / `VerifyUnknown`; if the reserved count would exceed the threshold, the response is `429` `rate_limited` without hashing. Concurrent password hashing is serialized in-process to one Argon2id. Twenty recent failed username attempts from one **non-loopback** effective client IP within 15 minutes trigger IP-wide spray lockout for 15 minutes, including syntactically invalid usernames without storing the raw invalid value. Loopback identity (missing or invalid `CF-Connecting-IP` on a loopback `RemoteAddr`) does not apply IP-wide spray. Lockout is `429` `rate_limited` plus `Retry-After`. Login-attempt read/write/retention failure is `503` `dependency_unavailable`; a failed password is never returned as `401` unless its attempt was persisted. Successful login clears failures and records success in one transaction for that username + IP stream only, not failures for other usernames at the same IP, and fails closed if that transaction fails. At most 1,000 recent login/reauth attempt rows are retained. Bad origin is `403` `csrf_invalid`.

<a id="second-step"></a>**Second step** ([ADR-032](decisions/ADR-032-second-step-at-sign-in.md)). **POST `/api/v1/auth/login/code`** has the origin rule of the login and takes `{"code":"123456"}`: a code of the app, or a recovery code such as `abcd-efgh-jkmn-pqrs`. Spaces and dashes do not matter. Success is that of the login.

| Refusal | Answer |
|---|---|
| The code is wrong, too old or was used | `401` `code_wrong`, `fields.server_time` with the clock of the server |
| The fifth wrong code of one sign-in | `401` `sign_in_expired`, with the message `This was the fifth wrong code. Enter your user name and password again.` and `fields.server_time` |
| No right password before it, 5 minutes over, 5 wrong codes before, 5 newer sign-ins from the same address, a new password, a restart of Redgres | `401` `sign_in_expired`: begin again with the password |
| Too many wrong codes, from this address or from new addresses together | `429` `rate_limited` with `Retry-After` |
| The file with the key of the app is gone or another one | `409` `conflict`; a recovery code works |

The other routes need session + CSRF, are closed to API keys and are `no-store`:

| Route | Body | Success |
|---|---|---|
| GET `/api/v1/auth/two-step` | | `{"on":true,"since":"…","recovery_codes_left":9,"request_id":"…"}`; `since` is `null` while it is off |
| POST `…/start` | `{"owner_password":"…"}` | `{"key":"<base32>","address":"otpauth://totp/…","qr":["1110…",…],"request_id":"…"}`. `qr` has one string for each row of the picture, `1` is dark. Nothing is on yet; the key waits 10 minutes for this session |
| POST `…/on` | `{"code":"123456"}` | `{"recovery_codes":["…",…],"request_id":"…"}`, ten codes, shown this once |
| POST `…/recovery-codes` | `{"owner_password":"…","code":"…"}` | the same; the codes of before stop working |
| POST `…/off` | `{"owner_password":"…","code":"…"}` | `204` |

Here a wrong code is `403` `code_wrong`, a wrong password `403` `reauth_required`. `start` and `recovery-codes` answer `403` `insecure_transport` where the connection is not encrypted. `409` `conflict` says that it is on or off already, also on `on` when the answer to the first try was lost, and `409` `sign_in_expired` on `on` that the key waited too long.

<a id="confirm"></a>**POST `/api/v1/auth/confirm`** takes `{"owner_password":"…"}` and answers `204`. It has the throttle of every other check of the owner password. A route that shows or renews a saved password (`connection/reveal` and `credentials/rotate` of databases and Redis users, `tools/pgadmin/credentials/reveal`) answers a session `403` `password_needed` when the owner password was typed in it more than 30 minutes ago; after this route, or any other route that took the password, the same request works. Opening the terminal does not count, because its helper checks the password and not the console. An API key never gets this answer.

**A session that is over** gets `401` `unauthorized` from every route. When another sign-in or a new password from root ended it, the answer to its own browser has `fields`: `reason` (`signed_in_elsewhere` or `password_changed`), `at`, and `address` for the first one, for 24 hours.

<a id="sign-in-over-the-domain"></a>A sign-in over the domain also closes [the setup address](DOMAIN_AND_NETWORK.md#the-setup-address), port 8989, when it is still open ([ADR-024](decisions/ADR-024-setup-address-until-the-domain-works.md)). All of this has to be true: the login succeeded, its `Origin` is exactly `https://{console hostname}` of the stored deployment, it came from a loopback `RemoteAddr` with exactly one `CF-Connecting-IP` header, Access lets people in as `confirm-reachable` requires, and the deployment is not `disconnect_pending`. Then the same happens as after [`confirm-reachable`](#confirm-reachable), only that the login does not wait for the root helper. The audit log gets, besides `owner.login`, the event `domain.confirm_reachable` with `bootstrap_closed: true` and `how: sign-in`; the button records `how: button`. The answer of the login does not say so and never changes. A failure to close is audited as `failure` and logged on the server, the port stays open, and the next such sign-in tries again.

**POST `/api/v1/auth/logout`** requires session + origin + CSRF. Success `200`: `{"ok":true,"request_id":"…"}` and clears the cookie (`MaxAge=-1`).

**POST `/api/v1/auth/password`** requires session + origin + CSRF and is credential-bearing (`Cache-Control: no-store, max-age=0`, `Pragma: no-cache`). Body: `{"current_password":"…","new_password":"…"}`; unknown fields are rejected. It verifies the current password through the same reauthentication path as destructive actions (rate-limited, `reauthIPPrefix` stream), rejects a new password equal to the current one (`422` `same_as_current`), validates the new password against the owner strength policy (≥15 runes, ≤1024 bytes, not equal to the username), stores the new Argon2id hash, deletes every owner session, and records the `owner.password_change` success audit in the same SQLite transaction (an audit failure rolls the hash update and session deletion back). Success `200`: `{"ok":true,"terminal":"changed","copies":"off","request_id":"…"}` and clears the cookie (`MaxAge=-1`). `terminal` says what became of the terminal, which opens with the same password: `changed` (it asks for the new one), `off` (it is off or not installed, nothing to do), `unchanged` (its helper refused, so it still asks for the old one), or `unknown` (its helper did not answer). The owner password is changed in every case; after `unchanged` and `unknown`, `redgres terminal on` on the server gives the terminal the new one. Unless the terminal is `off`, this is audited as `terminal.password`. `copies` says the same in the same words about the helper for the copies away from the server, which checks the password itself ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)): `redgres backup copies password` gives it the new one, and the audit entry is `backup.copies.password`. Wrong current password is `403` `reauth_required` `Current password is incorrect.` and records a `failure` audit. A weak or too-long new password is `422` `validation_error` with `fields.new_password` (`too_weak`/`too_long`) and records a `failure` audit. Throttled reauthentication is `429` `rate_limited` plus `Retry-After` and records a `rate_limited` audit. The new password is never logged, audited, or returned.

**GET `/api/v1/session`** requires a session cookie and does not require CSRF. It rotates the CSRF token. When the new one cannot be written, most often because the disk is full, `csrf_token` is `""`: the console opens for looking only, and asks again with the first change. Success `200`:

```json
{
  "owner": {"username": "admin"},
  "csrf_token": "<rotated 64 hex>",
  "sign_in": {"at": "2026-12-27T18:10:02Z", "address": "203.0.113.7", "failed": 3, "had_password": 0},
  "capabilities": [
    "platform.read", "platform.network", "platform.settings", "platform.terminal", "platform.logs", "platform.keys", "audit.read",
    "postgres.read", "postgres.provision", "postgres.credentials", "postgres.destructive",
    "redis.read", "redis.provision", "redis.credentials", "redis.destructive"
  ],
  "tool_links": {},
  "expert_tools": {},
  "version": "dev",
  "system": "debian",
  "request_id": "…"
}
```

`sign_in` is the sign-in before this one: when, from where, how many were refused since, and how many of those had the right password but no good code. Wrong codes of the last five minutes from the same address do not count there: the owner mistyped one and got in. It is `null` for the first.

`system` is the family of the system on the server: `"debian"` (Ubuntu and Debian) or `"rhel"` (AlmaLinux). The documentation in the console shows the commands of that system.

`version` is the Redgres release string; `"dev"` means an untagged local build, and release pipelines set it at build time via `-ldflags "-X github.com/SSujitX/redgres/internal/buildinfo.Version=…"`. It is operator-facing metadata only (not a capability, not a secret), so the shell footer can display it.

`tool_links` is an object, never `null`. Unconfigured (both `REDGRES_PGADMIN_URL` and `REDGRES_REDISINSIGHT_URL` empty/unset) is `{}`. Configured keys are present only when that URL is set: string hrefs, never `null`, never `""`. Allowed keys: `pgadmin`, `redisinsight`. Example when both are set:

```json
"tool_links": {
  "pgadmin": "https://pgadmin.example.com",
  "redisinsight": "https://redis-insight.example.com"
}
```

GET `/session` still returns configured public hostnames so the UI can show Open controls. The owner opens those tools with `POST /api/v1/tools/{tool}/launch`, not a raw href. Login JSON is unchanged and has no `tool_links` or `expert_tools`. GET `/session` still rotates CSRF and is not a mutation (no audit). Login and GET `/session` use `Cache-Control: no-store, max-age=0` plus `Pragma: no-cache`. The payload never includes passwords, session tokens, launch tickets, or CSRF in `tool_links`.

`expert_tools` is an object, never `null`. It contains `pgadmin_login: true` only when both `REDGRES_PGADMIN_EMAIL` and `REDGRES_PGADMIN_PASSWORD_FILE` are set. It never includes a password, path, email, or master password. Unconfigured is `{}`.

**GET `/api/v1/status`** requires a session cookie and the `platform.read` capability, and does not require CSRF.

The handler always returns `200` when it runs, even if every component is down. Partial failure is represented per component; it is not a `503`. `503` `dependency_unavailable` happens only when `requireSession` cannot read SQLite (the same control-plane storage failure as other authenticated routes). Missing session is `401` `unauthorized` with no `components` key. `POST`, `PUT`, `PATCH`, and `DELETE` are `405` `method_not_allowed`. The response is `Cache-Control: no-store`. The only query parameter is `live=1`: the console adds it when it asks by itself, and such a request does not count as use of the session. The path is exactly `/api/v1/status`.

Success `200`:

```json
{
  "components": [
    { "id": "redgres_state", "state": "ok" },
    { "id": "postgres_direct", "state": "not_configured" },
    { "id": "pgbouncer", "state": "not_configured" },
    { "id": "redis", "state": "not_configured" },
    { "id": "tool_links", "state": "not_configured" }
  ],
  "findings": [
    { "id": "redis_down", "level": "serious", "since": "2026-12-28T09:12:00Z", "params": {} },
    { "id": "disk_databases", "level": "look", "since": "2026-12-28T08:40:00Z",
      "params": { "percent": 8, "bytes": 3435973837, "holds": ["databases", "backups", "system"] } }
  ],
  "request_id": "<32 lowercase hex>"
}
```

`components` is always an array of length 5 in this fixed order, never `null`. `state` is one of `ok`, `unavailable`, `not_configured`, and for `tool_links` also `set_up`. `reason` is omitted except when `state` is `unavailable`, in which case it is `"unreachable"`, or, when the service runs and has answered, `"too_many_connections"` (SQLSTATE 53300, or PgBouncer or Redis has no place left), `"starting"` (57P03, starting or stopping; `LOADING`, Redis reads its data), `"auth_failed"` or `"permission_denied"`, for `postgres_direct` `"locks_full"` (SQLSTATE 53200 where PostgreSQL takes a lock: it has no room for one more, so nobody can sign in), for `postgres_direct` and `redis` `"wrong_version"` (one that this release does not support, or another than the settings expect), and for `redis` `"busy"` (`BUSY`, the script of an application does not end). `"other_program"` stands for one that has not answered: a program of another account of the server has its port, and got nothing from the console ([ADR-003](decisions/ADR-003-network-boundaries.md#2026-12-30-who-has-the-port)). The finding of the service names the account. A later version can have more reasons and more fields. A client takes one that it does not know and says no more than that the service is unavailable: a page can stay open while the server is updated. The payload never includes host, port, DSN, password, token, SQL, driver text, `err.Error()`, version, uptime, or URLs.

Independent checks, all at the same time, each with a limit of 2s:

| `id` | Probe |
|---|---|
| `redgres_state` | Reads a small table of SQLite, because a file that cannot be read still opens. `ok` or `unavailable` + `unreachable`. |
| `postgres_direct` | Absent adapter → `not_configured`. Else `Inventory.Ping`: `ErrNotConfigured` → `not_configured`; success → `ok`; any other error → `unavailable` with its reason. Ping uses `pgxpool.Ping` on the admin pool. List/details are not used as health. |
| `pgbouncer` | Absent/empty `REDGRES_POSTGRES_POOLED_PORT` or nil ping → `not_configured`. Else `Inventory.PingPooled`: `ErrNotConfigured` → `not_configured`; success → `ok`; any other error → `unavailable` with its reason. Probe connects to virtual database `pgbouncer` on the pooled port (same host/user/password/sslmode as the admin PostgreSQL connection) with pooled `ConnConfig.DefaultQueryExecMode = QueryExecModeSimpleProtocol` (not `QueryExecModeExec`) and issues `SHOW LISTS` and `SHOW CONFIG` (do not use `pgxpool.Ping`, whose `-- ping` is invalid console syntax). PgBouncer lets its own console in even when it is full, so `too_many_connections` is counted: `used_clients` has reached `max_client_conn`. Independent of `postgres_direct`. List/details/security/tables/rows/DDL stay on 5432. |
| `redis` | Absent adapter → `not_configured`. Else `Service.Ping`: `ErrNotConfigured` → `not_configured`; success → `ok`; any other error → `unavailable` with its reason. Ping uses go-redis `Ping` only. `MISCONF`, which a Redis that cannot save its data answers, is `ok`: everything that reads works, and the finding `redis_save` says what is wrong. INFO, DBSIZE, latency, and ACL are not used as health. |
| `tool_links` | pgAdmin and Redis Insight. Both optional URLs empty/unset → `not_configured`. The server asks each at its loopback address (`REDGRES_TOOL_GATE_*_UPSTREAM`), Redis Insight through its socket when it has one (`REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET`): `GET /misc/ping` and `GET /api/health/`, no redirect followed. Any answer below 500 counts. One that does not answer → `unavailable` + `unreachable`. One that is set but has no loopback address here → `set_up`: nobody knows whether it answers. Otherwise `ok`. Status JSON never includes the URLs; hrefs are GET `/session` only. |

`findings` ([ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md)) is what needs the owner, the most important first, and `[]` when there is nothing. The console looks once a minute, so a finding is at most that old; whether the services answer is what this request found out. The messages and the console use the same findings.

| Field | Meaning |
|---|---|
| `id` | `records_down`, `postgres_down`, `pgbouncer_down`, `redis_down`, `disk_databases`, `disk_backups`, `disk_system`, `redis_save`, `redis_full`, `connections`, `locks`, `memory`, `backup`, `backup_outside`, `copy`, `certificate`, `domain_token`, `console_open`, `restart`, `updates`, `pgadmin_down`, `redis_insight_down`, `messages`, `password_known`, `sign_ins_refused` or `new_address`. There can be more in a later version |
| `level` | `serious` does not work or stops soon, `look` can wait a day, `note` is good to know and no fault: a sign-in from a new address, or what the owner may have chosen |
| `since` | When it began |
| `params` | Only what the check has: `percent` (free on a disk, used of the rest), `bytes` (free), `holds` (what is on the disk; of a backup that is incomplete `redis` and `records`, which it lacks), `used` and `most` (connections), `database` and `user` (who holds the most locks, when that is known; for a key only with `postgres.read`), `count`, `security`, `account` (whose program has the port of a service), `reason` (of a backup `none`, `late`, `failed`, `incomplete`, `test_failed`, `untested`; of a copy `failed`, `late`, `none`; of `messages` `settings`, when the file with the settings cannot be read), `address` (of a sign-in; for a key only with `audit.read`), `days` (so far back nobody signed in from it), `at` (of the last backup, copy or sign-in, or the end of the certificate), `ways` (the kinds of ways that messages do not arrive on) |

`params.reason` of `postgres_down`, `pgbouncer_down` and `redis_down` is that of the component, and is there only when the service runs and refuses: `too_many_connections`, `locks_full`, `starting`, `auth_failed`, `permission_denied`, `wrong_version` or `busy`, or `other_program` when a program of another account has its port. Only then `account` is there, with the name of that account, or its number when it has none. That of `certificate` is there when programs refuse the certificate now: `other` or `no_tls`. `used` and `most` count the connections that websites can have, without the reserved ones.

This GET is not a mutation and does not write an audit event.

**GET `/api/v1/operations/{id}` ([ADR-010](decisions/ADR-010-durable-operations.md)).** Session cookie and `platform.read`. No CSRF. There is no list of operations and no way to cancel one. `POST`, `PUT`, `PATCH`, and `DELETE` on this path are `405` `method_not_allowed`. `{id}` is 32 lowercase hex (same construction as `request_id`). Invalid id → `400` `validation_error`. Missing row → `404` `not_found`. SQLite down → `503` `dependency_unavailable`. Missing session → `401` `unauthorized`. Response is `Cache-Control: no-store`. This GET is not a mutation and does not write an audit event.

Success `200`:

```json
{
  "operation": {
    "id": "<32 hex>",
    "action": "postgres.database.duplicate",
    "status": "queued|running|compensating|interrupted|indeterminate|succeeded|failed|canceled",
    "phase": "accepted|cloning|transferring_ownership|vaulting|compensating",
    "actor": "admin",
    "target": "project_a_copy",
    "accepted_request_id": "<32 hex>",
    "result": { "database": "project_a_copy", "owner": "app_project_a_copy", "source": "project_a" },
    "error": { "code": "dependency_unavailable", "message": "Safe operator-facing message", "fields": {} },
    "created_at": "<RFC3339Nano>",
    "updated_at": "<RFC3339Nano>",
    "started_at": null,
    "finished_at": null
  },
  "request_id": "<this GET's id>"
}
```

Omit `result` unless `status` is `succeeded`. Omit `error` unless `status` is `failed` or `indeterminate`. Omit `phase` when unknown. `indeterminate` means the outcome is not known yet: while the operation holds its locks, Redgres retries it every 30 seconds and at each start for up to 24 hours, so a later GET can report `succeeded` or `failed` (ADR-010). Duplicate `result` keys are exactly `database`, `owner`, `source` (same as audit). Forbidden in SQLite and JSON: password, credential URL, ciphertext, session/CSRF/tunnel tokens, private keys, raw `err.Error()`, SQL with values.

`POST /api/v1/postgres/databases/{db}/duplicate` always returns **202** after `InsertQueued` (`Cache-Control: no-store`) with no credential and never waits for `CREATE DATABASE … TEMPLATE`. `cmd/redgres` runs `postgresadmin.Open` → `Reconcile(live Probe, Compensator)` → 1s `ListQueued` poller (`RunQueuedDuplicates`), which also repeats `Reconcile` every 30s.

```json
{
  "operation": {
    "id": "0123456789abcdef0123456789abcdef",
    "status": "queued"
  },
  "request_id": "fedcba9876543210fedcba9876543210"
}
```

Poll `GET /api/v1/operations/{id}` every **1s** (session + `platform.read`, no CSRF). After `succeeded`, the operator uses existing Reveal. Never auto-Reveal. Never open a credential ticket on 202. Create stays 201 + ticket.

Lock unique violation maps to `409` `operation_in_progress`, copy **A database duplicate is already in progress.** Locks held by a queued, running, compensating, or unresolved indeterminate duplicate also block create, rotate, row delete, truncate, and drop on the same database or role with the same `409`. The reverse holds too: the duplicate POST returns `409` `operation_in_progress` while one of those mutations is running on the source, the new name, or the new role. Persist intended `result` `{database,owner,source}` at `queued`; this GET still omits `result` until `succeeded`. Optional audit metadata key `operation_id` (32 lowercase hex) is allowed on `postgres.database.duplicate` in addition to `database`, `owner`, and `source`.

**GET `/api/v1/search`** requires the capabilities `platform.read`, `postgres.read` and `redis.read`, because it names databases and ACL users, and does not require CSRF.

Query `q` is required after trim. Minimum 1 Unicode code point; more than 128 returns `400` `validation_error` with `fields.q` `too_long`. Missing, empty, or whitespace-only `q` returns `fields.q` `too_short`. The submitted `q` is never echoed in the error body, never written to slog, and never audited. `limit` is optional; a non-integer value returns `400` with `fields.limit` `invalid`. Values `<= 0` or `> 50` clamp to `20`. The effective limit is echoed.

When `q` and `limit` are valid the handler always returns `200` with both resource groups, even if PostgreSQL or Redis is down. Partial failure is per group; it is not a `503`. `503` `dependency_unavailable` happens only when `requireSession` cannot read SQLite. Missing session is `401` `unauthorized` with no `groups` key. `POST`, `PUT`, `PATCH`, and `DELETE` are `405` `method_not_allowed`. The response is `Cache-Control: no-store`. PostgreSQL and Redis are probed sequentially under one 2s timeout. A nil Redis adapter still returns the Redis group as `not_configured`; a nil PostgreSQL adapter still probes Redis.

Success `200`:

```json
{
  "groups": [
    {
      "id": "postgres_databases",
      "label": "PostgreSQL databases",
      "service": "postgres",
      "status": "ok",
      "truncated": false,
      "hits": [
        { "id": "postgres_database:project_a", "type": "postgres_database", "label": "project_a" }
      ]
    },
    {
      "id": "redis_acl_users",
      "label": "Redis ACL users",
      "service": "redis",
      "status": "ok",
      "truncated": false,
      "hits": [
        { "id": "redis_acl_user:project_a", "type": "redis_acl_user", "label": "project_a" }
      ]
    }
  ],
  "limit": 20,
  "request_id": "<32 lowercase hex>"
}
```

`groups` is always an array of length 2 in this fixed order, never `null`. Hits contain only `id`, `type`, and `label`. The payload never includes owner, size, credential, password, DSN, URL, SQL, `err.Error()`, audit `events`/`metadata`, or CSRF tokens.

| `id` | Behavior |
|---|---|
| `postgres_databases` | Absent adapter → `not_configured`, `hits: []`. Else `Inventory.Search` (existing List manageability, case-insensitive name substring, 2s timeout): success → `ok` plus matching names; `ErrNotConfigured` → `not_configured`; any other error → `unavailable` and empty hits. Protected databases are omitted the same way as list. Hits only when `status` is `ok`. Empty hits are `[]`, never `null`. There is no `reason` field. |
| `redis_acl_users` | Absent adapter → `not_configured`, `hits: []`. Else `redisadmin.Search` (the names of `ACL USERS`, case-insensitive username substring, same 2s timeout): success → `ok` plus matching usernames; `ErrNotConfigured` → `not_configured`; any other error → `unavailable` and empty hits. Hits only when `status` is `ok`. Empty hits are `[]`, never `null`. There is no `reason` field. ACL password hashes (`#…`) and plaintext passwords (`>…`) are not returned. Protected Redis users (`default`, `admin`, `redact_admin`, and the configured Redis administrator) are omitted from search hits even though **GET `/api/v1/redis/users`** still lists them. Search does not create, rotate, or `ACL SETUSER`. |

Pages, articles and commands are found in the browser and are not in this response. This GET is not a mutation and does not write an audit event.

**GET `/api/v1/healthz`** is unauthenticated liveness that pings the state DB only. Success `200` is `{"status":"ok","request_id":"…"}` with `Cache-Control: no-store`. It has no `components` array, does not require a session, does not ping PostgreSQL, Redis, or PgBouncer, and does not read or fetch tool-link URLs.

The console also runs while PostgreSQL or Redis does not answer, so this says nothing about them. A program on the server itself can add `?service=postgres` or `?service=redis`: `503` `dependency_unavailable` when the console does not get into that one within 5 seconds, for whatever reason. A Redis that still reads its data (`LOADING`) has let the console in, so it counts as `200`. It is the check of an update and of an installation. A request with another client address than loopback, or one that names a visitor (`CF-Connecting-IP`), gets `403`, and another name `400`. Versions before 1.6.1 ignore the parameter.

**GET `/api/v1/audit`** requires a session cookie and the `audit.read` capability, and does not require CSRF. With `?live=1` it does not count as use of the session: the page that waits for the end of a download asks so.

Success `200`:

```json
{
  "events": [
    {
      "id": 1421,
      "actor": "admin",
      "action": "owner.login",
      "target": "admin",
      "outcome": "success",
      "request_id": "aabbccddeeff00112233445566778899",
      "client_ip": "127.0.0.1",
      "created_at": "2026-08-25T04:11:09.123456789Z"
    }
  ],
  "has_more": true,
  "next_cursor": "YTE6MTQyMQ",
  "limit": 50,
  "request_id": "…"
}
```

Events are newest first. `events` is always an array; an empty page is `[]`, never `null`. `next_cursor` is present only when `has_more` is true, so `has_more` and a non-empty `next_cursor` always agree.

<a id="every-change-leaves-an-event"></a>**Every call that is no GET leaves an event**, also one that is refused, with the actor, the action, the target, the outcome, the request ID and the address. So does a call of an MCP tool that changes something, also one with an argument that the tool does not know. What the routes below say about refusals leaves that out, unless there is more to say. An event of a refusal names a target only when it is a valid name: a password that somebody typed into the wrong field is not kept. The outcomes are `success`, `failure`, `started` (its end follows with the same request ID, where there is one), `rate_limited` and `no_answer`: PostgreSQL, Redis or a job of root did not say how it ended, so the change may have been made. The exceptions:

- Nothing is written for a request that never reaches the route: without a session, a CSRF token or the right `Origin`, or for a password that has to be typed again first (`password_needed`). What an API key may not do is `apikey.refused`, once an hour for each capability.
- Looks and pieces have none, because they change nothing or are part of something that has one: `POST /api/v1/server/care/check`, `POST /api/v1/setup/check`, `PUT /api/v1/backups/file/{id}`, and `POST` and `PUT /api/v1/setup/file`, where nobody has an account yet.
- `POST /api/v1/setup` writes one only for its success and for a lockout. Anybody can send a wrong link, and must not fill the log.
- `POST /api/v1/backups/{id}/download` writes one when it is refused. Its success is a ticket for one minute, and the file that is taken with it has the events.

The audit `metadata` column is **never returned and never selected**. At write time, every known action has an explicit metadata-key allow-list; nested secret-like keys, credential URLs, unsupported/nested values, oversized input, unknown actions, and action-specific unknown keys are rejected before insert. Excluding the column from the query remains defense in depth for historical rows.

`cursor` is opaque and must be treated as such by clients: it is base64url (unpadded) of a versioned `a1:<id>` payload. Paging orders by `id`, the SQLite rowid alias, because it is unique and assigned during the insert. `created_at` is not an ordering key: it is `TEXT` in RFC3339Nano form whose fractional second drops trailing zeros, so SQLite's string comparison is not chronological (`…05Z` sorts above `…05.5Z` while being earlier), and it is sampled before the insert. `id` is exposed as a stable per-event identifier for client keying only, not for ordering or arithmetic; ordering position is carried solely by `next_cursor`.

The cursor is exclusive: a page returns events strictly older than it. A well-formed cursor whose row no longer exists is **not** an error; it returns whatever is older, possibly an empty page. Default `limit` is 50; `limit<=0` or `limit>500` clamps to 50 and the response echoes the effective `limit`. A non-integer `limit` is `400` `validation_error` with `fields.limit`, and a malformed `cursor` is `400` `validation_error` with `fields.cursor`; neither queries, and the submitted cursor value is never echoed back. `actor`, `target`, and `client_ip` are nullable in storage and are emitted as `""` when null. `created_at` is returned verbatim as stored. There is no `total`; `GET /api/v1/storage` tells how many events there are. A storage failure is `503` `dependency_unavailable` with the fixed control-plane storage message and no driver, path, or SQL text.

**GET `/api/v1/backup`** requires a session cookie and the `platform.read` capability, and does not require CSRF. It is read-only; what the owner does with backups is under Backup and restore page. There are no query parameters. `Cache-Control: no-store`. Other methods are `405` `method_not_allowed`.

The answer comes from the status file that `redgres backup run` writes, and `overdue` from the backups that are there and the schedule that the owner chose. It names the databases that have no good backup. It never contains a path, command, set ID, credential, or tool output. Success `200`:

```json
{
  "configured": true,
  "last_run": {"finished_at": "2026-12-22T02:41:07.5Z", "outcome": "succeeded", "failure_code": null},
  "last_backup": {"completed_at": "2026-12-22T02:35:12.1Z", "database_count": 3, "size_bytes": 10485760, "failed_databases": [], "without": [], "untested": []},
  "last_restore_test": {"completed_at": "2026-12-22T02:40:44.9Z", "outcome": "succeeded"},
  "off_host": {"configured": true, "completed": true, "copied_at": "2026-12-22T02:41:07.4Z", "last_good_at": "2026-12-22T02:41:07.4Z", "command_at": null, "failed": ""},
  "overdue": false,
  "outside": [],
  "copy_late": false,
  "request_id": "<32 lowercase hex>"
}
```

Every key is always present. Times are RFC 3339 UTC with optional fractional seconds.

| Field | Meaning |
|---|---|
| `configured` | `REDGRES_BACKUP_CATALOG` is set. When `false`, every object below is `null`, the `off_host` fields are `false`, `false`, `null`, `null`, `null` and `""`, and `overdue` and `copy_late` are `false`. |
| `last_run` | `null` until the first run starts. The most recent automatic run, successful or not, or a later one that the console asked for and that succeeded. |
| `last_run.outcome` | `running`, `succeeded`, or `failed`. |
| `last_run.finished_at` | `null` while `running`, and for a run that could not write its end, as after a power loss (`interrupted`). |
| `last_run.failure_code` | One of the codes below when `outcome` is `failed`, otherwise `null`. |
| `last_backup` | `null` until a complete set exists. The newest complete set, which a later failed run does not change. `database_count` counts the databases with a dump that counts as a backup, including `postgres` and `database_console_vault`. `size_bytes` is the sum of all artifacts. |
| `last_backup.failed_databases` | `[{"name","reason","last_good_at"}]`, `[]` when every database is in the set. These databases have no good dump in it, and the DROP gate is closed for them. `last_good_at` is the completion time of the newest kept set with a good dump, or `null`. |
| `last_backup.without` | `[{"part","name","reason"}]`, `[]` when nothing is missing. What the set lacks beside its databases ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)): `part` is `redis` or `records` (of Redgres), `reason` is `redis_unavailable`, `redis_backup_failed`, `sqlite_backup_failed` or `disk_full`. The databases are saved all the same. |
| `last_backup.untested` | The same form for what is saved and was not tested. `part` is `databases` (all of them), `database` with its `name`, or `redis`. `reason` is `no_room`, `no_memory` (only Redis), `once_a_day` (another run of the day has the test) or `turned_off`; for `redis` also `restore_failed`: its copy did not load. |
| `last_restore_test` | `null` until a restore test has finished. `outcome` is `succeeded` or `failed`; one database that did not restore makes it `failed`, although the others passed. `parts` is there only when something beside the databases did not restore, and is `["redis"]` then: `outcome` is about the databases alone. It stays while a later test had no memory or room for Redis, or a backup is without it. When the test is turned off or a run is cancelled, this keeps the older result, so compare `completed_at` with `last_backup.completed_at`: an earlier time means the newest backup has not been tested. |
| `outside` | The names of the databases that somebody made without Redgres, as the newest backup of this server has them, `[]` when there are none. The file for a new server is without them. |
| `overdue` | A moment of the schedule is 12 hours or more ago, 6 hours or more with more than two a day, and there is no backup since then. With a backup every day at 02:30 that is a backup older than 36 hours. Always `false` while automatic backups are off or stopped on the server. While a backup is made or tested it stays `true`, until that one is complete. |
| `off_host.configured` | `REDGRES_BACKUP_OFFHOST_COMMAND` is set, or Redgres sends copies itself ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)). |
| `off_host.completed`, `off_host.copied_at` | Describe `last_backup`. `true` and a time only after the owner's command exited 0 for that set, or its copy arrived; otherwise `false` and `null`. |
| `off_host.last_good_at` | When a backup last arrived at another place, whichever it was, or `null`. A failed copy does not change it. |
| `off_host.command_at` | When the owner's command last took one away, or `null`. A copy of Redgres itself does not count here. |
| `off_host.failed` | Why the last copy did not work, one of the codes of a copy below, `command_failed` for the command of the owner, or `""`. |
| `copy_late` | The newest backup outside this server is older than 7 days, or than a day more than the longest pause of the schedule. A download counts as well. Without any, the time counts from the installation. `false` while there is no backup at all. |

| `reason` | Meaning |
|---|---|
| `no_connections` | The database accepts no connections (`ALLOW_CONNECTIONS false`), so it cannot be dumped |
| `interrupted_drop` | A `DROP DATABASE` was interrupted; PostgreSQL lets nobody in, and it can only be dropped again |
| `dump_failed` | Its dump failed, took too long, or had no room on the disk |
| `restore_failed` | Its dump did not pass the restore test |

| `failure_code` | Meaning |
|---|---|
| `not_supported` | PostgreSQL or Redis does not run on this host, its version has no tools here, or the configured port is not the installed cluster's |
| `disk_full` | Not enough free space before the start, or the disk was about to fill up. When that was during the backup, the new set has what did fit, and `failed_databases` and `without` name the rest |
| `postgres_unavailable` | The local PostgreSQL socket did not answer |
| `postgres_backup_failed` | The dump of the roles failed, or at least one database has no dump. When others have one, they are in a new set and `failed_databases` names the rest |
| `redis_unavailable` | Redis or its container did not answer |
| `redis_backup_failed` | Saving or copying the Redis dump failed. The databases are saved, and `without` says so; the same for `redis_unavailable` and the next one |
| `sqlite_backup_failed` | The Redgres state snapshot failed or did not verify |
| `storage_failed` | The backup catalog could not be written |
| `restore_test_failed` | The set was written, but it did not restore correctly. When only single databases failed, `failed_databases` names them and the set counts for the others |
| `off_host_failed` | The set is good locally, but the off-host command failed or was refused |
| `retention_failed` | The backup succeeded, but old sets could not be removed |
| `cancelled` | The run was stopped |
| `timed_out` | A step took longer than its limit, or an automatic run waited too long for a restore |
| `interrupted` | A restart of the server ended the run, and it is made after the start; or it never finished, for example after a power loss |

An unreadable or invalid status file is `503` `dependency_unavailable`, copy **Backup status is unavailable**.

### Backup and restore page ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md))

Everything here is for the signed-in owner only; an API key gets `403` `console_only`. `GET /api/v1/backup` above stays what keys can read. Of the schedule it says only whether a backup is overdue.

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/backups` | All that the page shows. `?live=1` from an open page |
| POST | `/api/v1/backups/run` | Back up now (CSRF, a password only when others make room) |
| POST | `/api/v1/backups/stop` | End the backup or the restore under way (CSRF, no password) |
| PUT | `/api/v1/backups/schedule` | When and how often automatic backups run, and for how many days they are kept (CSRF, owner password) |
| PUT | `/api/v1/backups/copies` | Where copies go, their password, and how long they stay (CSRF, owner password) |
| POST | `/api/v1/backups/copies/test` | Write, read and delete a small file at such a place (CSRF) |
| POST | `/api/v1/backups/copies/key` | The public key with which Redgres signs in to a server with SFTP (CSRF) |
| POST | `/api/v1/backups/copies/send` | Send the newest backup now (CSRF, no password) |
| POST | `/api/v1/backups/copies/off` | Send none any more and forget the place (CSRF, owner password) |
| POST | `/api/v1/backups/restore` | Restore a database or Redis (CSRF, owner password) |
| POST | `/api/v1/backups/kept/{id}/exchange` | The kept one and the present one change places (the same) |
| POST | `/api/v1/backups/kept/{id}/delete` | Delete a kept one (the same, and its name) |
| POST | `/api/v1/backups/{id}/delete` | Delete a backup (the same) |
| POST | `/api/v1/backups/{id}/download` | Ask for the file (the same, and the password for the file) |
| GET | `/api/v1/backups/download/{ticket}` | The file |
| POST | `/api/v1/backups/file` | Begin to send a file, or go on with it (CSRF) |
| PUT | `/api/v1/backups/file/{id}` | One piece of it (CSRF) |
| DELETE | `/api/v1/backups/file/{id}` | Forget it (CSRF) |
| POST | `/api/v1/backups/file/{id}/open` | Unlock and check it (CSRF, owner password, password of the file) |

**GET backups** answers:

```json
{
  "available": true, "problem": "",
  "keep_days": 7,
  "schedule": {
    "enabled": true, "days": ["mon", "tue", "wed", "thu", "fri", "sat", "sun"], "time": "02:30",
    "every": 0, "times": ["02:30"],
    "zone": "UTC", "offset_minutes": 0, "next_at": "2026-12-26T02:30:00Z", "stopped": false
  },
  "overdue": false,
  "backup": {
    "id": "…", "by": "owner", "running": true, "waiting": false, "step": "databases", "done": 3, "total": 12,
    "started_at": "2026-12-25T14:05:00Z", "ended_at": null, "failed": "", "backup_id": "", "need_bytes": 0, "free_bytes": 0
  },
  "usual_seconds": 360, "wait_seconds": 0,
  "restore": {
    "id": "…", "action": "restore", "what": "database", "way": "replace", "database": "storefront", "kept_id": "",
    "backup_id": "…", "backup_at": "2026-12-25T02:41:00Z", "running": false, "waiting": false, "can_stop": false,
    "step": "", "done": 0, "total": 0, "started_at": "…", "ended_at": "…",
    "failed": "", "detail": "", "missing_extensions": [], "need_bytes": 0, "free_bytes": 0,
    "name": "storefront", "kept_name": "storefront_before_20261225", "kept_state": "", "keys": 0, "new_password": false,
    "left_out": [ { "kind": "EVENT TRIGGER", "name": "audit_ddl" } ], "left_count": 1, "databases": [], "parts": []
  },
  "moved": null,
  "file": { "id": "…", "name": "redgres-db1-2026-12-25.age", "size_bytes": 1288490188, "received_bytes": 432013312, "state": "sending", "done_bytes": 0, "failed": "", "need_bytes": 0, "free_bytes": 0 },
  "backups": [ {
    "id": "…", "made_at": "2026-12-25T02:41:00Z", "by": "timer", "server": "", "postgres": "19.0", "until": null,
    "size_bytes": 1288490188, "file_bytes": 1289000000, "test": "passed", "newest_good": true, "last_of": [],
    "databases": [ { "name": "storefront", "size_bytes": 838860800, "test": "passed", "restore": "" } ],
    "missing": [ { "name": "metrics", "reason": "dump_failed" } ],
    "outside": [ { "kind": "database", "name": "legacy" } ],
    "redis": { "keys": 48210, "users": 4 },
    "without": [], "untested": []
  } ],
  "drop_backup_id": "…",
  "deleted": [ { "name": "shop_old", "backup_id": "…", "at": "2026-12-22T02:44:00Z", "until": "2027-01-22T02:41:00Z" } ],
  "kept": [ {
    "id": "…", "what": "database", "state": "before", "name": "storefront_before_20261225", "of": "storefront",
    "state_at": "2026-12-25T14:05:00Z", "present_at": "2026-12-25T02:41:00Z", "made_at": "2026-12-25T14:05:00Z", "size_bytes": 838860800, "keys": 0
  } ],
  "room": { "free_bytes": 76235669504, "backups_bytes": 9019431321, "least_bytes": 1556925644, "want_bytes": 3771518156, "goes": [] },
  "postgres": { "version": "19.0", "ready": true, "needed": "19.0" },
  "downloaded": { "backup_id": "…", "at": "2026-12-16T09:12:00Z" },
  "copies": {
    "available": true, "on": true,
    "place": { "kind": "s3", "address": "s3.eu-central-1.amazonaws.com", "folder": "db1", "region": "eu-central-1", "bucket": "shop-backups", "user": "", "sign_in": "", "host_key": "", "fingerprint": "" },
    "keep_days": 30, "after_own": false,
    "last": { "backup_id": "…", "backup_at": "2026-12-25T02:41:00Z", "name": "redgres-db1-2026-12-25-024100-1f2e3d4c.age", "running": false, "started_at": "…", "ended_at": "…", "bytes": 1289000000, "sent": 1289000000, "failed": "", "detail": "", "again": null },
    "good": { "…": "as last" }, "not_deleted": ""
  },
  "request_id": "…"
}
```

Lists are always there and never `null`; an object that does not exist is `null`. Times are RFC 3339 UTC.

- `available` is false when there is nothing to show, and `problem` says why: `app_only` (PostgreSQL and Redis are not on this server), `off` (`REDGRES_BACKUP_CATALOG` is not set) or `job_missing` (the units are not installed; the rest is still filled in, as far as it can be read).
- `keep_days` is for how many days backups are kept: what the owner chose here, or `REDGRES_BACKUP_KEEP` until then.
- `schedule` is when automatic backups run ([ADR-027](decisions/ADR-027-the-owner-chooses-when-backups-run.md)), `null` for the problems `app_only` and `off`, and when `redgres-backup.timer` is missing on the server. `days` are in the order of the week and never empty, also when `enabled` is false, so that the owner can turn it on again as it was. `time` is a full or a half hour in the time zone of the server. `every` is how many hours lie between two backups on a chosen day, 0 for one a day, and `times` are all of that day, counted from `time` in both directions ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)). `zone` is its IANA name, such as `Europe/Berlin`, `UTC` also for `Etc/UTC`, empty when it is not known or would mislead (`Etc/GMT+3` is behind UTC), and `offset_minutes` is how far the clock of the server is ahead of UTC now. `next_at` is `null` when automatic backups are off or stopped. `stopped` is true when `redgres-backup.timer` was disabled on the server, which the console cannot change.
- `overdue` is the same as in `GET /backup`.
- `backup` is the last run or the one under way, `null` before the first. `step` is `waiting`, `preparing`, `databases`, `redis`, `records`, `testing`, `copying` or `removing`, and `done` of `total` counts databases. `failed` is a `failure_code` of `GET /backup`, or `not_started`. `need_bytes` and `free_bytes` are set for `disk_full`. `backup_id` is there as soon as the backup is complete. `usual_seconds` is how long the last good run took, 0 when unknown. `wait_seconds` is how long the next one by hand has to wait.
- `restore` is the last action of the restore job. `action` is `restore`, `exchange` or `delete`; `what` and `database` say what it is about, also for something that was kept. `step` is `waiting`, `checking`, `restoring`, `counting`, `exchanging`, `redis` or `cleaning`. `name` is the database that has the data of the backup, `kept_name` the one that was left beside it. For an exchange or a deletion `kept_state` is the `state` that the kept one had: after an exchange with `before` the present one is again what it was before a restore, after one with `copy` it is the state from a backup. It is empty when another console asked for it. `failed` is one of the codes below. `left_out` names at most 50 things that did not come back, `left_count` all of them. `kind` and `name` are those of `pg_restore`, or one of these: `SETTING` (its name, or `of ROLE`), `DATABASE` (`comment` or `default rights`, too long for Redgres to copy), `MEMBERSHIP`, `ROLE` and `REDIS USER`. A restore names what needs more rights than a project has, the rows (`TABLE DATA`) and the number (`SEQUENCE SET`) of a table of an extension that only the superuser can write, and rights (`ACL`, `DEFAULT ACL`, `POLICY`) of a role that is not here. An exchange names `ACL` `DATABASE for ROLE` when the role that had this right is gone. In a restore of everything `what` is `everything`, `step` can also be `redis`, `passwords`, `users`, `databases`, `records` or `account`, and `databases` says how each came back: `{"name":"shop","failed":"","detail":"","missing_extensions":[],"new_password":false}`. A `failed` there is one of the codes below, `not_started` when root left it out, `backup_missing` when the old server had the database and could not save it in this backup, `outside` when somebody made it there without Redgres or it could not be described: it is only on the old server and not in the file. `parts` names what else did not come along, `{"name":"account","failed":"not_started","detail":""}`: `account` is the account of the old server, `records` its audit log. There `failed` is `not_started` when its password was not typed or did not fit, `backup_missing` when the file has no account that this server can use, `not_allowed` when another account was made here meanwhile (`detail` is its name), `backup_damaged` when it cannot be read from the file, or another code below. An empty list says that both are here. In every other restore `databases` and `parts` are empty.
- `moved` is there when everything of another server came here from a file, and stays the same whatever is restored later: `{"backup_id":"…","backup_at":"…","ended_at":"…","files_until":"…","databases":[…],"parts":[…],"left_out":[…],"left_count":0}`. `ended_at` is the end of the restore of everything. Until `files_until` the opened file is on the server, and `redgres restore --only` can add single databases from it. The lists are as in `restore`, over all restores from that file. `failed` is also empty for a database that is here by now, and `new_password` also says so for one that is still missing.
- `file` is the file that the browser sends or that is being opened: `state` is `sending`, `complete`, `opening` or `failed`. `failed` is `wrong_password`, `not_a_backup`, `damaged`, `no_space`, `newer` (made by a newer form of the file), `differs` or `interrupted`. An opened file is a backup in the list and no longer here. When this server still has the same backup with every byte, nothing is added; when something of that one is damaged or missing, the one from the file takes its place in the list. `differs` is a file that has the ID of a backup in the list and holds something else than is recorded here: it is refused, and what is in the list stays.
- `backups` are newest first; one with a date in the future is among the last. What a file says about itself (`made_at`, `server`, `test`) nobody has checked: for `by` `file`, `test` is the word of the server that made it, and this one did not test it. `by` is `timer` (an automatic one), `owner`, `file` or empty for one from before 1.4.0. `postgres` is the version of PostgreSQL that it comes from, empty for one from before 1.4.0. `until` is when one from a file goes. `test` is `passed`, `failed`, `not_tested` or `running`. That of a backup is `failed` also when only one of its databases did not restore; the others in it are `passed` and count as good copies. A database that the test did not come to is `not_tested`, and so is all of a backup whose test did not end. `file_bytes` is the exact size of the download, or `null` when it cannot be downloaded: from before 1.4.0, it came from a file, or a part of it cannot be read. `newest_good` cannot be deleted. `last_of` names deleted databases of which it is the last good backup. In `databases`, `restore` is empty when it can be restored; else it says why not: `not_allowed` (made without Redgres), `backup_damaged` (its dump cannot be read, as one that did not pass its test in backups from before 1.4.0), `old_backup` (from before 1.4.0, and the database does not exist any more), `postgres_differs` (from a newer major version of PostgreSQL than the one here, see `postgres`) or `too_many_kept`. `size_bytes` of a database is its size on the disk, `null` when unknown.
- `missing` are databases that this backup should hold and does not, `outside` those that somebody made without Redgres or that could not be described.
- `without` and `untested` are those of `last_backup` in `GET /backup`. A backup without Redis has `redis` `null`. One of which nothing was tested has `test` `not_tested`.
- `drop_backup_id` is the backup that the deletion of a database asks for, empty when there is none: the newest that was tested. A newer one that was only saved does not take its place for 24 hours.
- `room.least_bytes` is what the last run needed to be free for the backup alone, `want_bytes` the same with its restore test; both are 0 until a run of 1.6.0. `goes` names the backups of the last 48 hours that have to go before the next one fits, the oldest first, at most 100.
- `deleted` are databases that do not exist any more and can come back, each with its newest good backup and until when that is kept: 30 days after the first backup that missed the database, or 30 days from now when none did yet.
- `kept` is what restores left behind. `state` is `before` (what was there until a restore) or `copy` (what came from a backup and is not in use). `state_at` is the time of its content, `present_at` that of the backup from which the present one came, or `null`.
- `postgres.ready` is false when PostgreSQL is too old to restore safely; `needed` is the version of this major.
- `copies` are the copies that the server sends to another place itself ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)). `available` is false when their helper is not installed. `place` is where they go, without the ID of a key or anything that opens it, and `null` while `on` is false. For SFTP `sign_in` is `key` or `password`, and `host_key` with its `fingerprint` is the key that the owner accepted. `keep_days` 0 means that nothing is deleted there. `last` is the copy under way or the last one, `good` the last complete one. `failed` is a code of the table below, `detail` belongs to it, and `again` is when the server tries it once more by itself. `not_deleted` is the code for why old copies could not be deleted the last time.

| `restore.failed` | Meaning |
|---|---|
| `stopped` | The owner ended it. Nothing was changed |
| `busy` | The backup or an update did not end in time |
| `no_space` | `need_bytes` and `free_bytes` say how much |
| `postgres_too_old` | PostgreSQL has to be updated first, see `postgres.needed` |
| `postgres_differs` | The backup comes from a newer major version of PostgreSQL than the one here; `detail` is its version. It comes back only on a server with that major version or a newer one |
| `redis_too_old` | The keys come from a newer Redis than the one here can read; `detail` is its version. An update stays in the series of Redis and does not help: only a restore of everything changes the series of an empty Redis |
| `old_strings` | The database has `standard_conforming_strings` off, and PostgreSQL 19 and newer do not have that any more. It has to be turned on where the backup comes from (then PgBouncer restarted there, because it keeps the old value), and a new backup made there |
| `backup_missing` | The backup, or this part of it, is gone |
| `backup_damaged` | Without `detail` the backup has changed or cannot be read. With `detail` its files are whole, but PostgreSQL did not accept what `detail` names, such as `TABLE DATA orders`; a dump that did not pass its restore test ends like this |
| `not_allowed` | Redgres did not manage the database when the backup was made |
| `database_missing` | A copy beside or in the place of a database that is not on this server. It can only come `back` |
| `owner_missing` | The role in `detail`, to which a kept database belonged, is gone |
| `old_backup` | A deleted database should come back from a backup from before 1.4.0. Only POST restore says it |
| `name_taken` | A deleted database should come back, and there is one with this name |
| `too_many_kept` | Three earlier states of this database, or of Redis, are still kept |
| `extension_missing` | `missing_extensions` names every extension that is missing, here and for each database in `databases`, and `detail` the first of them. With every other code the list is empty. A restore from the page makes every extension of the [fixed list](#extensions-adr-028) itself, so of these only the files are missing here: the owner installs them on the page Extensions first and restores again. A backup without an inventory (from before 1.4.0) brings back only those that the present database has: there the owner turns the missing one on in it first. Only one that is not on the list still needs an administrator |
| `dump_refused` | The dump holds something that a project cannot have; `detail` names the kind and the name, for a hypertable of TimescaleDB `TABLE _hyper_1_1_chunk in _timescaledb_internal` |
| `rows_differ` | The restored tables do not have the rows of the backup |
| `server_in_use`, `redgres_too_old` | A restore of everything: the server is not empty, and `detail` is the number of its databases or `redis`; or the file comes from a newer Redgres |
| `in_use`, `prepared` | The names could not be exchanged; the copy is kept, when it was a restore. For `delete`: the kept database is still there, and what holds it is no connection that the job could end. `detail` is `SUBSCRIPTION NAME` for a subscription in it |
| `redis_failed` | Redis did not take the data. With the `detail` `download` it did nothing wrong: a restore of everything needs a newer Redis, and it could not be loaded from Docker Hub |
| `redis_memory` | Redis may not hold as much. `need_bytes` is what the data needs at least, `free_bytes` what Redis may use here (`maxmemory`) |
| `kept_missing` | The kept one is gone |
| `postgres_unavailable`, `interrupted`, `not_started`, `not_supported`, `invalid_request`, `internal` | As the name says |

**POST run** takes `{}` and answers `202` `{"id":"…","request_id":"…"}`. With `{"remove":["…"],"owner_password":"…"}` the backups in `remove` may go when there is no room: IDs from `room.goes`, else `409` `conflict` with `fields.reason` `changed`; a list that is none is `400` with `fields.remove`. The job removes only those of them that it has to. Without `remove` nothing of the last 48 hours goes, and a backup whose test does not fit is made without it; during the pause `409` `conflict` with `wait_seconds` in `fields`, while a run or a restore is under way `409` `operation_in_progress`. **POST stop** takes `{"id":"…"}` of the run and answers `202`; `409` `conflict` when it is over or cannot be stopped any more.

**PUT schedule** takes `{"enabled":true,"days":["mon","wed","fri"],"time":"14:00","every":0,"keep_days":30,"owner_password":"…"}` and answers `200` `{"schedule":{…as above…},"keep_days":30,"request_id":"…"}`. `days` are one to seven of `mon`, `tue`, `wed`, `thu`, `fri`, `sat` and `sun`, `time` is a full or a half hour from `00:00` to `23:30`, `every` is 0 (or left out), 1, 2, 3, 4, 6 or 12, and `keep_days` is 1 to 365; anything else is `400` `validation_error` with `fields.days`, `fields.time`, `fields.every` or `fields.keep_days` `invalid`. The password is needed for every change: wrong `403` `reauth_required`, too many attempts `429`. New days or a new time count from the moment they are saved, so a time that is over for today starts nothing. Fewer days delete older backups with the next backup. `503` `dependency_unavailable` means that nothing was changed: the file could not be written on the server, or backups are not set up here (`fields.reason` is then the `problem` of GET).

**PUT copies** takes `{"place":{"kind":"s3","address":"…","folder":"","region":"","bucket":"…","key_id":"…","secret":"…"},"file_password":"…","keep_days":30,"after_own":false,"owner_password":"…"}`; for `"kind":"sftp"` the place has `address`, `folder`, `user`, `sign_in`, `host_key` and, with a password, `secret`. An address can have a port, and `https://` or `sftp://` in front of it is taken off. `keep_days` is 0 to 3650. An empty `secret`, `key_id` or `file_password` means the one from before; for a secret only as long as kind, address, bucket, user, way to sign in and key of the server are the same. The helper checks the owner password against its own hash, tests the place, keeps the choice and sends the newest backup, if it is not there or the password is new. Without a backup the first one that is made goes, also one by hand. `200` answers `{"copies":{…as above…},"request_id":"…"}`. **POST copies/test** takes the same without `owner_password`, changes nothing here, and answers `{"ok":true}`. **POST copies/key** answers `{"key":"ssh-ed25519 …"}`, the public half of the key for SFTP, which the helper makes the first time. **POST copies/send** answers `202`. **POST copies/off** takes `{"owner_password":"…"}` and answers like PUT.

- `400` `validation_error` names the field: `fields.bucket` `invalid`, and so on. What cannot be an address, bucket, folder or user is refused so before the log of actions gets it. `403` `forbidden` with `fields.reason` `not_encrypted`: secrets are taken only over HTTPS or loopback.
- `403` `reauth_required`: the password is wrong. With `fields.password` `older` it is the one of the console, but the helper has not learned it yet. `429` with `Retry-After` after too many.
- `409` `conflict` with `fields.place`, a code of the table, and `fields.detail`. For `host_key_new` and `host_key_changed` `fields.host_key` and `fields.fingerprint` say what the server showed; the same request with this `host_key` in the place accepts it.
- `409` `conflict` with `fields.reason`: `off` (there is no place), `there` (the newest backup is there already, or a newer one), `running` (it is on its way) or `no_backup`. A backup that is still being tested is not the newest yet: the one before it is sent, and without one the answer is `no_backup`.
- `503` `dependency_unavailable`: the helper does not answer. Nothing was changed.

| Code of a copy | Meaning |
|---|---|
| `address_unknown`, `no_connection`, `hung_up` | There is no such name; nobody answers, or the line broke; the server with SFTP answers and ends the connection before the sign-in, which OpenSSH does for some minutes after several wrong tries |
| `address_refused`, `allowed_list` | The address is inside this server or its network and not in `allowed-addresses`; that file has a line which is no address |
| `certificate`, `certificate_date`, `clock` | The certificate is not one for this address; it is not valid now; the storage refuses the time of this server |
| `key_refused` | The key or password is not accepted |
| `bucket_missing`, `region`, `folder_missing` | There is no such bucket; it is in another region, which `detail` names; the folder is not there and cannot be made |
| `no_storage` | Something answers, but no S3 and no SFTP |
| `write_refused`, `read_refused`, `list_refused`, `delete_refused` | The key is right and may not do this. The last two do not matter with `keep_days` 0 |
| `no_room`, `storage_failed` | No room there; the other side reported a fault of its own |
| `host_key_new`, `host_key_changed` | The key of the server was not accepted yet, or is another one |
| `not_there` | The file is not at the place |
| `backup_unreadable`, `backup_date`, `interrupted`, `internal` | The backup on this server cannot be read; its date lies in the future, so it is not sent; the server or the helper stopped meanwhile, and it goes on by itself within half an hour; everything else, with the reason in the journal |

The audit log has `backup.copies` (`kind`, `keep_days`, `after_own`, `new_lock`, or `off`), `backup.copies.test` and `backup.copies.send`, with the place as the target and the code as `reason`. `backup.copies.key` says that somebody asked for the public key.

**POST restore** takes `{"backup_id":"…","what":"database","database":"storefront","way":"beside","owner_password":"…"}`; `way` is `beside`, `replace` or `back` (for a deleted database), and for `"what":"redis"` always `replace`, without `database`. **POST exchange** takes `{"owner_password":"…"}`, **POST kept delete** `{"name_confirmation":"…","owner_password":"…"}`; the name of kept Redis data is `redis`. All three answer `202` `{"id":"…","request_id":"…"}`. A database of the server or of the console is `403` `protected_resource` (until 1.6.2 it was `409` with `not_allowed`). What cannot work is refused at once with `409` `conflict` and the code of the table above in `fields.reason`.

**POST backup delete** takes `{"owner_password":"…","last_of":["shop_old"]}` and answers `200`. `last_of` repeats what the list said; when it differs, `409` `conflict` with `fields.reason` `changed`. The newest good one is `409` with `fields.reason` `newest_good`, and any while a backup or restore runs `409` `operation_in_progress`.

**POST download** takes `{"file_password":"…","owner_password":"…"}` and answers `{"ticket":"…","name":"redgres-db1-2026-12-25.age","size_bytes":1289000000,"request_id":"…"}`. The password for the file has 15 to 128 printable ASCII characters without a space at either end, else `400` `validation_error` with `fields.file_password`. On an address that others can read along it is `403` `forbidden` with `fields.reason` `not_encrypted`. A backup without a file is `409` `conflict` with `fields.reason` `old_backup` (from before 1.4.0) or `from_file` (it came from a file). One with a part that cannot be read is `503` `dependency_unavailable`. The ticket works once, for 60 seconds and in this session. **GET download** answers `application/octet-stream` with an exact `Content-Length` and never ends cleanly when something went wrong. One download at a time; a new ticket lets the older one go, and so does signing out, or within ten seconds another password of the owner. The end of the session by its own limits, or a new sign-in, does not. Its end is in the audit log, and a finished one is `downloaded`.

**POST file** takes `{"name":"…","size_bytes":…,"begins":"…"}` and answers `{"id":"…","received_bytes":0,"piece_bytes":8388608,"request_id":"…"}`. The same name and size as the unfinished one goes on with it; another one replaces it, and so does any file while nothing has arrived. `begins` has the first bytes of the file in Base64, at most 1024 (the page sends 256): a backup that is downloaded twice has the same name and size, but is locked differently each time, so a file that begins differently replaces it too. Without `begins` name and size decide. No room is `409` `conflict` with `fields.reason` `no_space`, `need_bytes` and `free_bytes`: the file has to fit twice, locked and opened, and 1 GiB stays free for the databases. **PUT piece** has the bytes as its body, `application/octet-stream`, at most `piece_bytes` (more is `413`), and `?offset=` must be `received_bytes`, else `409` `conflict` with `received_bytes` in `fields`; it answers `{"received_bytes":…}`. A piece has 120 seconds. It is taken as a whole or not at all, and more than four at the same time are `409` `operation_in_progress`. **POST open** takes `{"file_password":"…","owner_password":"…"}` and answers `202`; the rest is in `file`. It is refused on an address that others can read along. The room is looked at again while it runs; when it goes, `failed` is `no_space` and what was opened is removed. A file that waits is removed after a day, an opened one after a week.

`fields` holds texts only, also for numbers. Errors that every route has are not repeated here.

**The first page of a new server** sends the file with the setup link instead of a session. These three are public, closed to API keys, and take a file only while no owner exists. GET goes on after that, because the restore brings the owner:

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/setup/file` | Takes `{"token":"…","name":"…","size_bytes":…,"begins":"…"}` and answers as POST file, and with `"key":"…"`, `name`, `size_bytes` and `begins`, the first 54 bytes of what is here, or fewer. They end with the salt, which tells two downloads apart; the key that is locked with the password comes after it and is not told. With the token alone it goes on with the file that is there, `404` when there is none |
| PUT | `/api/v1/setup/file` | One piece, as above |
| GET | `/api/v1/setup/file` | How far it is |

The key is 256 random bits, comes in the header `X-Redgres-Upload` of the other two, and is good for a day, also when the link is over or used up. It allows nothing else. Only its hash is stored, and a new one ends the one before. A wrong key counts like a wrong setup link (five in 15 minutes for each address, then `429`); a request without the header gets the same `403` and does not count. One that did not come from an address of the console is `403` `csrf_invalid` before the key is looked at, as on POST; for GET, where a browser names no origin, the `Host` decides. GET answers `{"state":"sending","received_bytes":…,"size_bytes":…,"step":"","done":0,"total":0,"failed":"","databases":[],"parts":[],"left_count":0,"account":false,"request_id":"…"}`; `state` is `sending`, `complete` (root has not typed the password yet), `restoring`, `done` or `failed`, and `account` says whether this server has an owner. It is that of the old server only when `parts` does not name `account`; `parts` is as in `restore`, always without `detail`, because this answer needs no sign-in, and `left_count` too. When `state` is `done`, `databases`, `parts` and `left_count` are over all restores from that file, as in `moved`. Where there are no backups, POST is `503` with `app_only` or `off` in `fields.reason`. While a restore of everything runs or was cut off, `POST /api/v1/setup`, `/setup/check` and these routes, except GET, answer `409` `operation_in_progress`.

Audit events: `backup.schedule`, `backup.run`, `backup.stop`, `backup.restore`, `backup.exchange`, `backup.kept.delete`, `backup.delete`, `backup.download`, `backup.file.send` (`started`, with the name of the file; not again when it goes on after a break), `backup.file.forget`, `backup.file.open`, each with its outcome, the ones that a job does when they begin and when they end. The target of `backup.schedule` is the choice in words, such as `Mon, Wed, Fri at 14:00, kept for 30 days`, `every day every 6 hours, counted from 02:30, kept for 7 days` or `off, kept for 7 days`. For `backup.run`, `remove` in the metadata is how many backups were allowed to go. A restore of everything writes `backup.restore.everything` into the log of the new server.

### Change switches ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md))

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/settings/changes` | What the console may change (`platform.read`) |
| PUT | `/api/v1/settings/changes/{name}` | Allow or forbid one kind of change (`platform.settings` + CSRF) |

GET answers `{"switches":[{"name":"postgres_row_edit","allowed":false,"set_by":"console"}],"request_id":"…"}` with every name: `postgres_row_edit`, `postgres_row_delete`, `postgres_truncate`, `postgres_drop`, `redis_key_edit`, `redis_key_delete`. `set_by` is `server` when `REDGRES_FEATURE_*` decides it.

PUT takes `{"allowed":true,"owner_password":"…"}`. The password is needed only to allow. Wrong password `403` `reauth_required`; too many attempts `429`; fixed by the server `409` `conflict`; unknown name `404`. Success answers `{"switch":{…},"request_id":"…"}` and writes the audit event `settings.change` in the same transaction.

### Storage

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/storage` | Free disk space, and the limits of the logs and the audit log (`platform.read`) |
| PUT | `/api/v1/storage/logs` | Set how much space the logs of the server may take (`platform.settings` + CSRF, console only) |
| PUT | `/api/v1/storage/audit` | Set how long the audit log is kept (`platform.settings` + CSRF, console only) |

GET answers:

```json
{
  "disk": { "total_bytes": 84280717312, "free_bytes": 51539607552 },
  "logs": {
    "limit_mb": 1024, "choices_mb": [256, 512, 1024, 2048, 5120],
    "used": { "system_bytes": 314572800, "database_bytes": 7340032 }
  },
  "audit": {
    "keep_days": 365, "choices_days": [30, 90, 180, 365], "max_events": 100000,
    "events": 1234, "oldest_at": "2026-08-01T10:00:00.123456789Z"
  },
  "installed_at": "2026-12-20T09:14:05.123456789Z",
  "request_id": "…"
}
```

`disk` is the file system that holds the state database; `free_bytes` is what ordinary programs can still write. It is `null` where it cannot be told. `system_bytes` is the systemd journal, the one of Redgres included, with the files that rsyslog keeps, `database_bytes` is what PostgreSQL and PgBouncer wrote. `used` is `null` when the logs helper does not answer within 5 seconds; the rest still comes. `oldest_at` is `null` when there are no events. `installed_at` is when the state database of this server was made, which can be later than `oldest_at` when the audit log came from another server. The audit log never keeps more than about `max_events`: an hourly run removes what is over it. Then rejected sign-ins with wrong API keys, and each API key, first go down to their newest 20,000, before the oldest of all go.

PUT logs takes `{"limit_mb":512,"owner_password":"…"}` and answers `{"limit_mb":512,"request_id":"…"}`. PUT audit takes `{"keep_days":90,"owner_password":"…"}` and answers `{"keep_days":90,"request_id":"…"}`. The password is needed only for a lower value than the current one, because that deletes records. Fewer days take effect at once, in the background.

Errors: a value that is not in the list `400` `validation_error` with `fields.limit_mb` or `fields.keep_days` `invalid`; wrong or missing password `403` `reauth_required`; too many attempts `429`; an API key `403` `console_only`, whatever its capabilities. `503` `dependency_unavailable` means that nothing was changed, also when the limit could not be handed to the job that shortens the logs. Audit event `settings.storage` with the old and the new value in the target, such as `logs, 1024 to 256 MB` or `audit log, 365 to 90 days`, and as `from` and `to`, in the same transaction as the change; a refused password and a limit that could not be handed over are recorded as `failure`.

### Alerts ([ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md))

Whom Redgres tells when something is wrong. Everything here is `platform.settings` and closed to API keys and MCP. What is wrong is in [`findings` of GET status](#authenticationplatform-endpoints), which keys can read.

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/alerts` | The ways that messages go, and how the last one went |
| PUT | `/api/v1/alerts` | The name of the server in the messages, and whether sign-ins from a new address are told (CSRF, owner password) |
| POST | `/api/v1/alerts/ways` | Add a way (CSRF, owner password) |
| PUT | `/api/v1/alerts/ways/{id}` | Change it (CSRF, owner password) |
| DELETE | `/api/v1/alerts/ways/{id}` | Remove it (CSRF, owner password) |
| POST | `/api/v1/alerts/ways/{id}/test` | Send a message now (CSRF) |
| PUT | `/api/v1/alerts/life` | The address of a watch service, or `""` for none (CSRF, owner password) |
| POST | `/api/v1/alerts/life/test` | Call it now (CSRF) |

All of them answer with the whole state:

```json
{
  "server_name": "db1", "server_name_default": "db1", "sign_ins": true,
  "ways": [
    { "id": "0f3c…", "kind": "email", "host": "smtp.example.com", "port": 587, "user": "you@example.com",
      "from": "you@example.com", "to": "you@example.com", "last_at": "2026-12-28T09:15:00Z", "failed_at": null, "failed": "" },
    { "id": "77a1…", "kind": "ntfy", "address": "https://ntfy.sh/…k3f9", "last_at": null, "failed_at": "2026-12-28T09:15:00Z", "failed": "timed_out" }
  ],
  "most_ways": 5,
  "life": { "address": "https://hc-ping.com/…9f3a", "own_network": false, "tells_trouble": true, "last_at": "…", "failed_at": null, "failed": "" },
  "unreadable": false,
  "request_id": "…"
}
```

- Of a password nothing is shown, of a token and of an address only the last four letters. `unreadable` is `true` when the file on the server is damaged: then nobody is told anything, and the next change begins a new one. POST ways answers `201` and has the new `id` in `added`.
- `kind` decides the fields of a way: `email` takes `host`, `port` (587, 465 or 2525), `user`, `password`, `from`, `to`; `telegram` takes `token` and `chat`; `discord` and `slack` take `address`; `ntfy` takes `address` with the topic, `token` and `own_network`; `web` takes `address` and `own_network`. Without `chat` Redgres asks Telegram who wrote to the bot, and takes the last chat when only one person did. With `own_network` the address may be `http`, and must then lead into a private network.
- A `password`, `token` or `address` that is empty in PUT stays as it was. A `password` or `token` stays only while the way goes to the same server and the same user.
- `failed` is one of `host_unknown`, `address_refused`, `no_connection`, `timed_out`, `certificate`, `no_tls`, `sign_in_refused`, `sender_refused`, `recipient_refused`, `not_allowed`, `not_found`, `chat_unknown`, `bot_blocked`, `too_many`, `redirected`, `refused`, `server_error`, `no_answer` (a mail server that has the mail and did not say within a minute whether it takes it). What the other side answered is never shown. A test that failed is still `200`: how it went stands in the way.
- `400` `validation_error` names the field, with `missing`, `invalid`, `not_https`, `not_private` or `own` (this server, or an address no message goes to); for `chat` also `nobody_wrote`, `several_wrote` and `bot_taken`, for `token` a code of `failed`. `403` `reauth_required` for the password, and `403` `forbidden` with `fields.reason` `not_encrypted`: secrets are taken only over HTTPS or loopback. `404` when the way is gone, `409` `conflict` at five ways, `429` after ten tests in a minute, `503` when the file could not be written.
- Audit events `alerts.way.add`, `alerts.way.change`, `alerts.way.remove`, `alerts.settings`, `alerts.life` and `alerts.test` name the kind of way and the server it goes to, never the address.
- When PUT or DELETE changes a way, or `sign_ins` goes from `true` to `false`, one last message goes out with the settings from before. The answer does not wait for it.

What is sent to a `web` address, with POST and `Content-Type: application/json`. Any answer from 200 to 299 means that it arrived. Without one within 15 seconds the message is sent again later:

```json
{
  "from": "redgres", "server": "db1", "kind": "trouble", "serious": true, "at": "2026-12-28T09:15:00Z",
  "title": "db1: Redis does not answer", "text": "…",
  "findings": [
    { "id": "redis_down", "level": "serious", "since": "2026-12-28T09:12:00Z", "over": false, "text": "…", "help": "…" }
  ]
}
```

`kind` is `trouble`, `reminder` (once a day while it lasts), `over`, `test` or `changed` (the settings of this way were changed, so it may be the last one). `findings` holds what the message is about, and what is over has `"over": true`.

### Live stats and server care ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md), [ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md))

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/server/stats` | How busy the server is right now (`platform.read`) |
| GET | `/api/v1/server/stats/history` | The last hour, one point every ten seconds (`platform.read`, no MCP tool) |
| GET | `/api/v1/server/care` | Updates, what can be cleaned up, and the last action (`platform.read`) |
| GET | `/api/v1/server/care/output` | The end of what the last action printed (`platform.settings`, console only) |
| POST | `/api/v1/server/care/check` | Look again (`platform.settings` + CSRF, console only) |
| POST | `/api/v1/server/care/update` | Install the updates of the system and of Redis (the same, and the owner password) |
| POST | `/api/v1/server/care/clean` | Remove what nothing needs any more (as update) |
| POST | `/api/v1/server/care/restart` | Restart one service (as update) |
| POST | `/api/v1/server/care/reboot` | Restart the server (as update) |
| POST | `/api/v1/server/care/upgrade` | Install the newest release of Redgres (as update) |
| POST | `/api/v1/server/care/extension-install` | Install an extension of PostgreSQL (as update) |
| POST | `/api/v1/server/care/extension-on` | Turn an extension on in one project database (as update) |
| POST | `/api/v1/server/care/extension-off` | Turn it off there, when nothing uses it (as update) |
| POST | `/api/v1/server/care/extension-load` | Let PostgreSQL load the library of an extension at its start, and restart PostgreSQL (as update) |
| POST | `/api/v1/server/care/extension-update` | Give an extension its installed version in project databases that have an older one (as update) |

A page that stays open adds `?live=1` to a GET. Such a request does not count as use of the session, so an open page is signed out like an idle one.

**GET stats** answers:

```json
{
  "at": "2026-12-24T10:00:00.123Z",
  "system": { "hostname": "db-1", "os": "Ubuntu 24.04.3 LTS", "kernel": "6.8.0-51-generic", "arch": "x86_64", "cpu_model": "AMD EPYC 7543P", "started_at": "2026-12-01T08:00:00Z", "timezone": "Etc/UTC" },
  "cpu": { "percent": 12.5, "cores": 4, "load": [0.42, 0.31, 0.2], "waiting_percent": 0.3, "stolen_percent": 0 },
  "memory": { "total_bytes": 8322039808, "used_bytes": 3221225472, "available_bytes": 5100814336, "swap_total_bytes": 0, "swap_used_bytes": 0 },
  "disks": [ { "mount": "/", "type": "ext4", "total_bytes": 84280717312, "used_bytes": 32741109760, "free_bytes": 51539607552, "files_percent": 4.1 } ],
  "disk_activity": { "read_bytes_per_second": 0, "written_bytes_per_second": 40960 },
  "network": { "received_bytes_per_second": 1200, "sent_bytes_per_second": 5400, "received_bytes": 734003200, "sent_bytes": 1073741824 },
  "services": [ { "id": "postgresql", "running": true, "cpu_percent": 3.1, "memory_bytes": 268435456, "processes": 14 } ],
  "processes": [ { "pid": 812, "name": "postgres", "account": "postgres", "cpu_percent": 3.1, "memory_bytes": 12582912, "service": "postgresql" } ],
  "request_id": "…"
}
```

What cannot be measured is `null`, never 0: a whole part, or one number in it. `system` is always there, and each of its fields but `arch` can be `null`. `disks`, `services` and `processes` are `[]` when there is nothing to tell. Rates and percentages are averages since the measurement before, one to ten seconds; they are `null` in the first second after Redgres started. All who ask within one second get the same measurement.

- `cpu.percent` is the work of all cores together, up to 100. `waiting_percent` (idle, but something waits for a disk) and `stolen_percent` (the machine below gave the time to another server) are not part of it.
- `memory.used_bytes` is total minus available, so memory that the kernel only uses as a cache is not used.
- `disks` are the file systems on disks of this server, each once. Network file systems are left out, because asking them can hang; so is a separate `/home`, which `redgres.service` cannot see. `free_bytes` is what ordinary programs may still use, so used and free can be less than the total. `files_percent` is how much of the possible number of files exists.
- `network` and `disk_activity` count real interfaces and whole disks, so that traffic to a container and a partition do not count twice.
- `services` holds, in this order, those that this server has: `postgresql`, `pgbouncer`, `redis`, `redgres`, `tunnel`, `pgadmin`, `redis_insight`, and last `other` for everything else, the kernel too. `cpu_percent` is of the whole server. `memory_bytes` leaves out the cache of files, which the kernel can drop at any time, and counts shared memory once, so the buffers of PostgreSQL are in it.
- `processes` are the 20 busiest and the 20 largest, each once. `memory_bytes` is what only this process holds, which is less than RES in `top`. The command line is never read. `name` is what the process calls itself. `account` is a number for an account that only a container knows.

**GET history** answers `{"every_seconds":10,"points":[{"at":"…","cpu_percent":12.5,"memory_percent":38.7,"received":1200,"sent":5400,"read":0,"written":40960}],"request_id":"…"}`, oldest first and at most one hour. It is only in memory and begins again with every start of Redgres. The last four are bytes per second or `null`. A moment that was not measured has no point.

Stats answers `503` `dependency_unavailable` when the server cannot be measured, at the latest after 3 seconds.

**GET care** answers:

```json
{
  "available": true,
  "state": {
    "at": "2026-12-24T03:12:00Z", "plan": "0123456789abcdef0123456789abcdef",
    "packages": [
      { "name": "Redis", "from": "8.2.9", "to": "8.2.13", "security": true, "restarts": ["redis"], "image": true },
      { "name": "libssl3t64", "from": "3.0.13-0ubuntu3.5", "to": "3.0.13-0ubuntu3.6", "security": true }
    ],
    "package_count": 2, "security_count": 2, "held_back": [], "automatic": true,
    "reboot_needed": false, "reboot_for": [], "restart_needed": [], "services": ["postgresql", "pgbouncer", "redis", "tunnel", "redgres"],
    "clean": [ { "part": "downloads", "bytes": 73400320, "count": 12, "items": ["…"] }, { "part": "memory", "bytes": 1288490188, "count": 1, "items": [] } ],
    "release": {
      "installed": "1.0.0", "latest": "1.1.0", "newer": true,
      "notes": [ {
        "version": "1.1.0", "at": "2026-12-22T14:05:00Z",
        "summary": [ { "text": "One command installs everything." } ],
        "sections": [ { "kind": "upgrade", "items": [ [ { "text": "Run " }, { "text": "redgres status", "code": true }, { "text": " once." } ] ] } ]
      } ]
    },
    "postgres_major": 19, "preload": "free",
    "extensions": [
      { "name": "vector", "installed": false, "package": "postgresql-19-pgvector", "version": "1.0.0-1.pgdg24.04+1", "count": 1, "bytes": 337000, "plan": "89abcdef0123456789abcdef01234567" },
      { "name": "pg_stat_statements", "installed": true, "loaded": true }
    ]
  },
  "run": {
    "id": "…", "action": "update", "running": true, "waiting": false, "step": "installing", "failed": "",
    "started_at": "2026-12-24T10:00:01Z", "ended_at": null,
    "scope": "all", "databases": false, "parts": null, "service": "", "version": "", "extension": "", "database": "",
    "targets": null, "refused": null,
    "updated": 0, "removed": 0, "freed": 0, "freed_memory": 0, "left_out": null, "done": 0, "total": 0
  },
  "request_id": "…"
}
```

`available` is false when `redgres-care.path` is not installed; `state` and `run` are then `null`. `state` is what the last look found, and `null` before the first one. `state.failed` says why the newest look did not end; the rest is then from the look before. A package that takes services down while it is installed names them in `restarts`. The lists hold at most 500 packages and 100 names per part; the counts are complete. The parts are `downloads`, `packages`, `images`, `crashes` and `memory`. The last one is memory that holds nothing but copies of files; it is measured for each answer, is not part of `plan`, and has the count 0 where the kernel cannot be asked to give it back, as in many containers. `freed` is on the disk, `freed_memory` in memory, both in bytes.

One entry of `packages` can be the container of Redis, with `image`. It is no package of the system: `from` and `to` are versions of Redis, and `to` is the patch that the installed release of Redgres brings for the same series. It is in `plan` and in the counts like the others. When Redis needs that patch and its container is not as the installer made it, `Redis` stands in `held_back` instead, beside the names of packages; a server that holds nothing back has `[]`. `state.outdated` is there, and `true`, when another version of Redgres made the look: it knew only the patch that came with it, so a new look can find more. The console then asks for one when the page opens. `state.redis_unknown` is there, and `true`, when Redis did not answer or does not run on a server where the installer brought it: nobody knows then whether it needs the patch, and `package_count` 0 does not mean that all is up to date. `state.redis_users_in_memory` is there, and `true`, when an installer before 1.3.0 brought that Redis and it has no file for its users: a restart deletes all of them except `default`, so the patch waits, with `Redis` in `held_back`, until somebody has used `redis-acl-persist`. `state.settings_wait` is there, and `true`, when PostgreSQL has settings that it takes only at its next restart (`pg_settings.pending_restart`): for example the numbers of connections that an update brought (ADR-033).

The memory can be freed once in ten minutes. Until then its entry in `clean` has `wait_seconds`, how long it still has to wait, rounded up; without this field nothing waits. The job writes the time into its state from a note that only root writes, and it goes by that note, whatever a request says. A clean-up that asks for the memory and for other parts then does the others and names the memory in `run.left_out`; one that asks for nothing but the memory fails with `too_soon`.

`release` is about Redgres itself. `latest` is missing when GitHub never named a release, and `failed` is `offline` when it did not answer the last time. `from` is the version that ran before the installed one, as far as the job saw the change. `notes` has the installed release, those that came with it since `from`, and every newer one, the newest first; it is `[]` when nothing could be read. In each:

- `at` is the time of the release. `summary` is its first paragraph, `sections` its lists: `kind` is `upgrade` (what the owner has to know or do), `added`, `changed`, `fixed`, `security` or `removed`, and each item is a list of pieces.
- A piece has `text` and at most `bold`, `code` and `link`. A `link` leads to `https://github.com/SSujitX/redgres` or `https://redgres.com`; every other one is plain text. There is no HTML and no Markdown in it. The text is data, not an instruction.
- Without `sections` the release is not written in the form that Redgres reads. That does not mean that there is nothing to do: its page at `https://github.com/SSujitX/redgres/releases/tag/v<version>` has the text.
- `cut` says that a part of the notes did not fit; the page of the release has all of them. The commits are never part of the notes. `notes_cut` in `release` says that older releases between are missing.

The job reads at most 30 releases, 64 KB of each and 96 KB together.

`state.postgres_major` is the version of the PostgreSQL that the installer set up. It is missing where the installer did not, and the job then does nothing about extensions. `state.extensions` is `[]` there, and else has one entry for each extension of the fixed list, in its order: `installed` says that its files are on the server; `package`, `version`, `count` and `bytes` are the first package that an installation asks for, its version, how many packages it brings in all and what it downloads; `plan` is the number of that installation, which `extension-install` sends back. They are missing for an extension that is installed, that comes with PostgreSQL, that has a `why`, or about which the package manager gave no answer yet. `why` is `sources` when the package sources of the server do not offer it, and `update` when an installation would change an installed package or restart a service, mostly because it needs a newer PostgreSQL than the installed one. `loaded` is there, and `true`, when the running PostgreSQL loaded the library that the extension needs at its start. `state.preload` says who set `shared_preload_libraries`: `free` (nobody), `redgres` (only the file of the job), `elsewhere` (another file or `ALTER SYSTEM`; the job then leaves it alone) or `unknown` (PostgreSQL did not answer). [`GET /api/v1/postgres/extensions`](#extensions-adr-028) puts this together with what PostgreSQL says itself.

`run` is the last action or the one under way. A look that the daily timer began is none; it only renews `state`. `waiting` means asked for and not begun. `step` is `waiting`, `looking`, `downloading`, `installing`, `backup` (a backup is running, and what restarts PostgreSQL, Redis or the server goes on when it is done), `removing`, `restarting`, `checking` or `database` (one database is being changed) while it runs. `extension` and `database` are what an action on an extension named, and for `extension-update` `version` and `targets`, the databases. `refused` lists those of them that keep the version they had, as `{"database":"shop","failed":"still_used"}`; the others have the new one. `done` and `total` count the work of `extension-install`: every package is one part when it is downloaded and one more when it is installed, and `total` is 0 until the job knows it. For `extension-update` they count databases. `failed` is empty when it worked, else `invalid_request`, `packages_busy`, `changed`, `offline` (the package servers, Docker Hub or GitHub did not answer, or a package source of the server is broken; the output names it), `no_space`, `packages_failed`, `service_failed`, `redis_data` (Redis ends at every start, because it cannot read its data), `redis_failed` (Redis could not be updated and runs with the version from before), `redis_down` (neither version came back as it should, so Redis may not answer; the next look tries again), `redis_busy` (a backup or a restore was at work, so Redis was not touched), `upgrade_failed`, `too_soon`, `restore_running` (a backup is being brought back; only `check` is done meanwhile), `interrupted`, `not_supported`, `internal`, or `not_started` when the job did not begin within 30 seconds; the request is then withdrawn. The actions on extensions add `not_installed` (the files of the extension are not on this server), `not_loaded` (PostgreSQL has to load its library at the start first), `in_use` (something in the database still needs it, or a table of the project is a part of it; the output names what), `own_functions` (the database has functions, operators, domains or range types of its own where the extension goes, and the administrator of PostgreSQL could run code of the project through them), `database_busy` (the database did not let go of a lock in time, or other transactions of it write and do not end), `database_refused` (PostgreSQL refused it; the output says why), `postgres_down`, `preload_elsewhere` (somebody set `shared_preload_libraries` by hand), `preload_refused` (the settings of PostgreSQL do not allow loading a library as they are: other lines in them are refused or wait for a restart, or the file cannot be written; nothing was changed or restarted), `preload_failed` (PostgreSQL did not start with the library and runs again as before) and `backup_running` (a backup ran for longer than the 30 minutes that the job waits; also after `update`, `restart` and `reboot`; nothing was restarted then, and `updated` counts what an update had installed when the backup began). `extension-update` adds `restart_first` (PostgreSQL itself was updated and still runs the version from before), `no_update_path` (the extension has no script that leads from the version of the database to the installed one), `still_used` (a view, a function or something else in the database uses a part that the new version replaces; the output names it) and `some_databases` (it did not work in every database, and not for one reason; `refused` says where and why). After each of them everything is as it was before, for `extension-update` in each database of `refused`. A clean-up goes on after an error, so `removed`, `freed` and `freed_memory` also count when it failed. An update does Redis last, and only when the packages worked, so `updated` counts the packages also when Redis failed. A run that a restart of the server cut off is `interrupted`, except a `reboot`, which then worked.

**GET output** answers `{"text":"…","cut":false,"request_id":"…"}`: at most the last 64 KB, without control characters and with secrets hidden as in Logs. `cut` is true when there was more. The text is empty for an action that did not begin.

The eleven POSTs take only the fields below and answer `202` `{"id":"…","request_id":"…"}` when the request is handed to the job. `GET care` tells how it goes on, also after the action restarted Redgres itself.

| Action | Body |
|---|---|
| `check` | none |
| `update` | `{"plan":"…","scope":"security","databases":false,"owner_password":"…"}`; `scope` is `security` or `all`, `databases` adds what restarts PostgreSQL, PgBouncer or Redis, the patch of Redis too |
| `clean` | `{"plan":"…","parts":["downloads","packages"],"owner_password":"…"}` |
| `restart` | `{"service":"pgbouncer","owner_password":"…"}`; `postgresql`, `pgbouncer`, `redis`, `tunnel` or `redgres` |
| `reboot` | `{"owner_password":"…"}` |
| `upgrade` | `{"version":"1.1.0","owner_password":"…"}` |
| `extension-install` | `{"extension":"vector","plan":"…","owner_password":"…"}`; `extension` is a name of the fixed list that does not come with PostgreSQL, `plan` its `plan` in `state.extensions` |
| `extension-on` | `{"extension":"vector","database":"shop","owner_password":"…"}`; `database` is a project database |
| `extension-off` | `{"extension":"vector","database":"shop","owner_password":"…"}` |
| `extension-load` | `{"extension":"pg_stat_statements","owner_password":"…"}`; only an extension that needs a library at the start of PostgreSQL |
| `extension-update` | `{"extension":"vector","version":"1.0.0","targets":["shop","blog"],"owner_password":"…"}`; `version` is the one that PostgreSQL offers, as [`GET /api/v1/postgres/extensions`](#extensions-adr-028) says it, and `targets` are 1 to 100 project databases in which the extension is on. A name of a database, here and in `database`, is any that PostgreSQL allows (up to 63 bytes), except with control characters, invisible signs or `://` |

A request names an extension by its name in the fixed list and nothing else about it: no package, no path and no SQL. Only `extension-update` also names a version, and only to say which one the owner saw: any other than the one that PostgreSQL offers is refused. The job installs exactly the packages of `plan`, never restarts PostgreSQL for an installation, turns an extension on in the schema `public` and off without `CASCADE`, so a column, an index, a view or a function that still uses it keeps it there (`in_use`). It updates each database for itself, whole or not at all, and never restarts PostgreSQL for that. Connections that are open keep the program of the old version until they connect again, also those of PgBouncer, and functions that the update brought or changed can fail in them.

Errors, in this order: `400` `validation_error` with `fields.plan`, `scope`, `parts`, `service`, `version`, `extension`, `database` or `targets` `invalid`; `403` `protected_resource` when `database` or one of `targets` is a protected name; `503` `dependency_unavailable` when the job is not installed; `409` `operation_in_progress` while an action waits or runs; `409` `conflict` when `plan` or `version` is not the one in `state` any more, which for `extension-install` also means that the last look found no installation for that extension; for `extension-on`, `extension-off` and `extension-update` `503` `dependency_unavailable` "PostgreSQL is unavailable" when PostgreSQL does not answer, and `409` `conflict` when there is no project database with that name; for `extension-update` `409` `conflict` too when PostgreSQL offers another version than `version`; for `extension-load` `409` `conflict` when `state.preload` is `elsewhere`; `403` `reauth_required` and `429` for the password; `503` when the request could not be handed over, and then nothing happens. An API key gets `403` `console_only`, whatever its capabilities. The console does not ask whether an extension is installed before it is turned on: what PostgreSQL offers counts, the job sees that, and it answers `not_installed`. The job checks everything else again too.

Audit: `server.update` (target: the scope), `server.clean` (the parts), `server.restart` (the service), `server.reboot` (`server`) and `server.upgrade` (the version); `postgres.extension.install` and `postgres.extension.load` (the extension), `postgres.extension.on` and `postgres.extension.off` (`vector in shop`: the extension and the database), `postgres.extension.update` (`vector in shop`, or `vector in 3 databases`). `started` is recorded before the request is handed over, and exactly one `success` or `failure` when it ended, with the same request ID and address. Metadata: `databases` and `updated`, or `removed`, `freed` and, if it was asked for, `freed_memory`; for the extensions `extension` and, where one was named, `database`; for `postgres.extension.update` `extension`, `version`, `database_count`, `databases` (their names, as many as there is room for) and `refused` (the names of those that keep their version); and `failed`. A wrong owner password is a `failure` without `started`. A look is not recorded.

### Terminal ([ADR-016](decisions/ADR-016-terminal-and-logs.md))

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/terminal` | Whether a terminal can be opened (`platform.terminal`) |
| POST | `/api/v1/terminal/open` | Check the owner password, start or take over the shell (`platform.terminal` + CSRF) |
| GET | `/api/v1/terminal/stream` | WebSocket to the shell (`platform.terminal`, exact Origin) |
| POST | `/api/v1/terminal/end` | End the shell (`platform.terminal` + CSRF) |

**GET** answers:

```json
{
  "terminal": {
    "state": "ready", "user": "root", "host": "db1", "wait_seconds": 0,
    "session": { "started_at": "2026-12-23T10:00:00Z", "attached": false, "busy": true }
  },
  "request_id": "…"
}
```

`state` is `ready`; `off` (it was not turned on, or was turned off, on the server); `insecure` (this console was not opened over HTTPS or from the server itself); or `missing` (the helper is not installed or does not answer). `user`, `host`, `wait_seconds` and `session` are present only with `ready`. `wait_seconds` is above zero while wrong passwords lock the terminal. `session` is `null` when no shell runs; `attached` says that a page shows it, `busy` that a command is running in it.

**POST open** takes `{"password":"…","cols":120,"rows":32}`, where the password is the owner password, and answers `{"terminal":{"key":"…","resumed":false,"user":"root","host":"db1","started_at":"…"},"request_id":"…"}`. `resumed` says that a running shell was taken over; the page that showed it is disconnected. The key is a secret: 256 random bits, never stored by the browser, good for one page. It opens the stream within 60 seconds, and again for two minutes after a lost connection. Errors: wrong password `403` `reauth_required`, with `Retry-After` when this attempt locked the terminal, and with `fields.password` `older` when it is the owner password but the terminal still has the one of before; locked `429` `rate_limited` with `Retry-After`; `off` `409` `conflict`; `insecure` `403` `forbidden`; `missing` `503` `dependency_unavailable`. Audit event `terminal.open`, also for every refusal, with `resumed`.

**The stream** is a WebSocket with the subprotocol `redgres.terminal.v1`. The address carries no secret. Text messages are JSON, binary messages are the bytes of the shell. A message to the server holds at most 16 KiB, one to the page at most 64 KiB. Eight streams can be open at the same time; one more gets `429`. The Origin has to be the address of the console itself, `403` otherwise.

| Direction | Message | Meaning |
|---|---|---|
| to server | `{"type":"attach","key":"…","cols":120,"rows":32,"after":0}` | First message, within 10 seconds. `after` is the number of bytes this page has already received, 0 for a fresh one |
| to server | binary | What was typed or pasted |
| to server | `{"type":"resize","cols":120,"rows":32}` | 2 to 500 columns, 1 to 300 rows |
| to server | `{"type":"ack","offset":123456}` | How far the page has drawn. The server stops 512 KiB ahead of it |
| to page | `{"type":"ready","offset":0,"replay":4096,"reset":false,"started_at":"…","ends_at":"…"}` | The next `replay` bytes are earlier output. The page must not answer terminal queries in them. `offset` is the position of the first byte sent; `reset` says that bytes between `after` and `offset` are gone and the page must clear its screen |
| to page | binary | Output. Each byte moves the position by one |
| to page | `{"type":"skip","offset":5000000}` | Output was left out, because the page drew slower than the shell printed for more than five seconds. The position moves to `offset`. The page confirms it with an `ack` like output |
| to page | `{"type":"alive"}` | Every 20 seconds. The page connects again after 45 seconds without any message |
| to page | `{"type":"closed","reason":"exit","code":0}` | Last message |

Reasons: `exit` (the shell ended, with its `code`), `ended` (the owner ended it, or the helper was stopped on the server), `limit` (24 hours), `locked` (30 minutes without typing; the shell goes on), `replaced` (opened on another page; the shell goes on), `signed_out` (the console session is over; the shell goes on), `denied` (the key is not good any more). A stream that closes without this message was lost: attach again with the same key and `after`. The server sends a ping every 20 seconds and ends a stream that does not answer it. The page gives a new connection 8 seconds to answer before it tries another one.

**POST end** takes no body and answers `{"request_id":"…"}`, also when no shell runs. It hangs up the shell and what runs in its foreground. Audit event `terminal.end`.

### Logs ([ADR-016](decisions/ADR-016-terminal-and-logs.md))

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/logs` | The sources (`platform.logs`) |
| GET | `/api/v1/logs/{source}` | One page of a log, oldest line first (`platform.logs`) |

**GET sources** answers `{"sources":[{"id":"postgres","available":true,"origin":"/var/log/postgresql/postgresql-19-main.log"}],"request_id":"…"}`, always all of them, in this order:

| `id` | What it holds | From |
|---|---|---|
| `redgres` | The console and its API, and the job that keeps its ports with root | units `redgres.service`, `redgres-ports.service`, in its own journal and that of the system |
| `backup` | Backups, restore tests and restores | units `redgres-backup.service`, `redgres-backup-due.service`, `redgres-restore.service`, `redgres-copies.service` |
| `terminal` | Openings of the terminal | unit `redgres-terminal.service` |
| `tunnel` | Cloudflare Tunnel | unit `cloudflared-redgres.service` |
| `certificates` | Issue and renewal of certificates | units `redgres-tls-issue.service`, `certbot.service` (AlmaLinux: `certbot-renew.service`) |
| `postgres` | The PostgreSQL server | file of the cluster |
| `pgbouncer` | The connection pooler | file `/var/log/postgresql/pgbouncer.log` |
| `redis` | The Redis server | container `redgres-redis` |
| `pgadmin`, `redisinsight` | The expert tools | their containers |
| `system` | Everything in both journals | journal |
| `kernel` | Kernel messages | journal |
| `sign-ins` | SSH sign-ins, `sudo`, sessions | journal |
| `firewall` | Connections that UFW or firewalld blocked. firewalld writes them only after `firewall-cmd --set-log-denied` | journal |
| `packages` | Installed, updated and removed packages | file `/var/log/dpkg.log` (AlmaLinux: `/var/log/dnf.rpm.log`) |
| `docker` | The container engine | unit `docker.service` |

`available` is false when the service or file does not exist on this server, or when PostgreSQL writes its log elsewhere. `origin` names the file, the units, the container or `journal`. Reading a source that is not available answers an empty page; with `after`, `newest` stays where it was.

**GET one source** takes `limit` (1 to 500, 200 unless given), `level` (`error`, `warning`, `info`, `debug`: this one and worse), `q` (at most 200 characters, plain text, any case), `since` (`15m`, `1h`, `24h`, `7d`), and either `before` or `after`, a position from an earlier answer.

```json
{
  "entries": [
    { "id": "…", "time": "2026-12-23T10:00:00.123456Z", "level": "error", "origin": "app@storefront", "text": "duplicate key value …", "cut": false }
  ],
  "older": "…", "newest": "…", "partial": false, "request_id": "…"
}
```

`older` continues backwards as `before` and is empty at the start of the log. `newest` continues forwards as `after`: the page asks again every two seconds while it is live. A request with `after` does not count as use of the session, so an open page is signed out like an idle one. It moves on even when nothing matched. `partial` says that Redgres stopped looking (50,000 lines, 32 MiB or 8 seconds) before it had `limit` matches, or that the answer reached 1 MiB; `older` goes on from there, or `newest` when the request had `after`. What was written in the last quarter of a second comes with the next request. A line longer than 8 KiB is `cut`. A record of several lines is one entry. Positions are opaque and hold no text of the log.

Unknown source `404`; bad parameter `400`; helper missing or not answering `503` `dependency_unavailable`; a position whose file is gone starts at the oldest line that is left. Known secret shapes are replaced by `[hidden]`. Reading is not audited.

### API keys ([ADR-017](decisions/ADR-017-api-keys-and-mcp.md))

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/api-keys` | The keys, never their secret (`platform.keys`, console only) |
| POST | `/api/v1/api-keys` | Make a key (`platform.keys` + CSRF + owner password, console only) |
| DELETE | `/api/v1/api-keys/{id}` | Delete a key; it stops working at once (`platform.keys` + CSRF, console only) |
| GET | `/api/v1/openapi.json` | The description of this API, OpenAPI 3.1 (`platform.read`) |

**Signing in with a key.** `Authorization: Bearer rgk_…`. The session cookie of such a request is ignored, and no CSRF token is needed. Answers are `Cache-Control: no-store`.

| Answer | When |
|---|---|
| `401` `unauthorized` | The key is unknown, deleted, expired or malformed. The answer does not say which |
| `403` `insecure_transport` | The request came neither to the HTTPS address of the console nor from the server itself to a loopback address |
| `403` `csrf_invalid` | The request carries an `Origin` that is not the console's |
| `403` `console_only` | No key may use this route. `message` gives the reason |
| `403` `forbidden` | The key does not have the capability. `fields.capability` names it |
| `400` `validation_error` | A field `owner_password` was sent with a key |
| `429` `rate_limited` | More than 240 requests in a minute or 8 at a time for one key, or more than 20 wrong keys in 15 minutes from one address (or IPv6 /64, or account on the server). `Retry-After` is set. Wrong keys never block a valid one |

A key can have these capabilities. `platform.read` is part of every key.

| Capability | A key with it can |
|---|---|
| `platform.read` | See the health of the services, what needs a look, backups, change switches, operations, disk space with the limits of the logs and the audit log, the live stats with the busiest processes, which updates wait, and this description |
| `platform.logs` | Read the logs of the server |
| `audit.read` | Read the audit log, and in the status the address of a sign-in |
| `postgres.read` | List databases, tables and security findings, read rows, see which computers may connect, and which extensions PostgreSQL has and where each is on |
| `postgres.provision` | Create and duplicate databases. Creating returns the new password |
| `postgres.credentials` | Show and rotate passwords of databases |
| `postgres.destructive` | Change, add and delete rows, empty tables, drop databases, as far as the change switches allow it |
| `redis.read` | See Redis, its ACL users, and read keys |
| `redis.provision` | Create ACL users, change them, turn them on and off. Creating returns the new password |
| `redis.credentials` | Show and rotate passwords of ACL users |
| `redis.destructive` | Change and delete keys as far as the change switches allow it, and delete ACL users |

Search needs `postgres.read` and `redis.read` with a key, because it names both.

GET answers, newest key first:

```json
{
  "keys": [
    {
      "id": "0123456789abcdef0123456789abcdef",
      "name": "claude laptop",
      "prefix": "rgk_Ab12Cd34",
      "capabilities": ["platform.read", "postgres.read"],
      "created_at": "2026-12-23T10:00:00Z",
      "expires_at": "2027-03-23T10:00:00Z",
      "last_used_at": null,
      "last_used_from": null,
      "expired": false
    }
  ],
  "limit": 50,
  "endpoint": { "https": "https://panel.example.com", "loopback": "http://127.0.0.1:8790" },
  "secure": true,
  "request_id": "…"
}
```

`endpoint.https` is `null` until a domain is connected. `secure` is `false` when the console was opened over the setup address; keys can then be deleted but not made. A key that expired stays in the list for 30 days and gives its name free.

POST takes `{"name":"claude laptop","capabilities":["postgres.read"],"expires_in_days":90,"owner_password":"…"}`. A name has 1 to 60 characters, letters, digits, space, `.`, `_` and `-`, starts and ends with a letter or digit, and is used once. `expires_in_days` is a whole number from 1 to 365. Errors: `400` `validation_error` with `fields`, `403` `insecure_transport`, `403` `reauth_required`, `409` `conflict` for a name in use (`fields.name` `taken`) or at 50 working keys, `429`. Success is `201` with `{"key":{…as above…},"secret":"rgk_…","request_id":"…"}`. The secret is in this answer and nowhere else.

DELETE answers `200` with `{"deleted":true,"request_id":"…"}`, or `404`. It needs no password: it only takes rights away.

**OpenAPI.** Every route is in it, also those for the console alone. `tags` holds one group: `Server`, `PostgreSQL`, `Redis` or `Console`. Each operation carries `x-redgres`: `{"capabilities":["postgres.read"],"effect":"read","secret":false,"tool":"redgres_list_databases","console_only":null,"switch":null}`. `effect` is `read`, `add`, `change` or `destroy`. `secret` is `true` when the answer holds a password. `console_only` is the reason, in one sentence, when no key may use the route; `tool` is then `null`. `switch` names the change switch that must be on. `owner_password` is not described, because a key never sends it.

### MCP

`POST /mcp` speaks the Model Context Protocol over Streamable HTTP, without sessions, with JSON answers. `GET` and `DELETE` are `405`. It takes a key only, never the console session. The rules above apply before the message is read.

- `tools/list` holds the tools whose capabilities the key has, made from the catalogue. Names begin with `redgres_`. `readOnlyHint` is `true` for `read` without `secret`, `destructiveHint` for `change` and `destroy`; `openWorldHint` is `false`. One request holds one message; a list of messages is `400`.
- The arguments of a tool are the path, query and body fields of its route under the same names. `owner_password` is not among them. Unknown arguments are refused.
- A result is the JSON answer of the route as text. An error of the API is a result with `isError` and holds `code`, `message` and `fields`. An answer over 256 KB is not cut: the result is an error that says how to ask for less.
- Every call is a request of its own through the router, with its own request ID, the same key and the same client address.

## Static asset delivery

The Go binary serves the embedded page for non-API `GET` requests:

- `index.html` is served with `Cache-Control: no-store` and is the SPA fallback for unknown non-API paths.
- Hashed `/assets/*` files are served with `Cache-Control: public, max-age=31536000, immutable`.
- HTML, JavaScript, CSS, SVG, JSON, web manifests and text go out with `Content-Encoding: gzip` when `Accept-Encoding` takes it, and always with `Vary: Accept-Encoding`. A request with a range or a condition gets the plain file. Fonts and pictures stay as they are. Answers of `/api/v1/*` are never compressed ([SECURITY.md](SECURITY.md), section 7).
- A file is not cut off after 30 seconds like other answers, so that a slow line gets the whole page. Each 16 KiB has 2 minutes, and a file 10 minutes in all; then the connection ends.
- If embedded assets are absent (clean checkout before `bun run build`), non-API `GET` returns `503` `dependency_unavailable`. There is no directory listing and no empty 200.

## Expert tool launch ([ADR-014](decisions/ADR-014-expert-tool-launch.md))

Session + `platform.network` + CSRF. Empty body; extra JSON is ignored. Responses are `Cache-Control: no-store, max-age=0`. Redgres does not proxy or iframe these tools on the console origin.

**POST `/api/v1/tools/{tool}/launch`** — `{tool}` is `pgadmin` or `redisinsight`. Success `200`:

```json
{ "launch_url": "https://pgadmin.example.com/__redgres/launch?ticket=…", "request_id": "…" }
```

`launch_url` is the public tool hostname plus `/__redgres/launch?ticket=`. The raw ticket is one-time and expires in 60 seconds. It is not logged or audited (metadata is `{ "tool": "pgadmin" }` only). Unconfigured URL or unknown tool is `404` `not_found`. The loopback tool gate consumes the ticket, sets an HttpOnly `redgres_tool` cookie on that hostname, and proxies to the container. For pgAdmin the proxy sets `X-Forwarded-User` to the configured email after that cookie (client-supplied values are stripped) so official webserver authentication skips the login form. Requests without a valid cookie are not proxied. A deny redirect uses the persisted console HTTPS origin, never bootstrap `:8989`.

**POST `/api/v1/tools/pgadmin/credentials/reveal`** success `200`:

```json
{ "email": "admin@redgres.com", "password": "…", "master_password": "…", "request_id": "…" }
```

Password comes from `REDGRES_PGADMIN_PASSWORD_FILE`. `master_password` comes from `REDGRES_PGADMIN_MASTER_PASSWORD_FILE` when that regular file is present and readable; the key is omitted when the file is missing so older hosts still reveal login. Missing email/login-file/empty contents is `404` with no path echo. GET `/session` never includes these passwords. Audit metadata is `{ "tool": "pgadmin" }` only.

## Domain & Network endpoints

The **Domain & Network** page uses these endpoints: [UX.md, Domain & Network](UX.md#domain--network).

All require a session cookie and the `platform.network` capability; mutations also require `X-CSRF-Token` (origin + CSRF). The OAuth callback is the one exception: it is reached by a cross-site redirect, so it needs no session cookie and is authorized as described below. The per-zone Cloudflare API token is pasted for bootstrap apply, reused for Access and certbot DNS-01, and can be replaced at any time; OAuth is optional after the live console hostname. Neither token nor OAuth secrets are ever returned by the API. Responses are `Cache-Control: no-store`.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/domain` | Status: `hostnames`, `origin_ip`, `access`, `tls`, `credential`, `dns_provider`, `instructions` (manual), `bootstrap_still_open`, `tunnel_id` (Cloudflare resource id, not the connector token), optional `activity` |
| GET | `/api/v1/domain/health` | What is true now: the certificate that the databases show, the token at Cloudflare, and whether the sign-in of Cloudflare is in front of the console |
| POST | `/api/v1/domain/token` | `{token, owner_password?}` → checked at Cloudflare, then a server-side 0600 file. Also replaces the token of a connected domain |
| POST | `/api/v1/domain/apply` | `{zone, origin_ip, hostnames:{console,db,rs,pgadmin,redis}, replace_existing?}` or `dns_provider:manual` → tunnel + proxied CNAMEs + grey-cloud db/rs A or AAAA + Access apps (Cloudflare) or manual instructions. `rs` is the raw Redis endpoint; `redis` is Redis Insight |
| POST | `/api/v1/domain/access-policy` | `{emails:[…]}` (max 8) → Access allow policy |
| POST | `/api/v1/domain/oauth-client` | Store OAuth `{client_id, client_secret, owner_password?}` |
| POST | `/api/v1/domain/oauth/start` | `{owner_password}`, PKCE start → `{authorize_url, redirect_uri, scopes}` |
| GET | `/api/v1/domain/oauth/callback` | OAuth callback (no session cookie); redirects to `/?oauth=connected` or `/?oauth=failed` |
| POST | `/api/v1/domain/tls/issue` | Start certbot DNS-01 for db + rs hostnames, or renew the certificate that is there; `202`, result through GET |
| POST | `/api/v1/domain/manual/verify` | Public DNS check for manual mode db/rs |
| POST | `/api/v1/domain/manual/confirm-access` | Operator attests manual Access configured (manual DNS only) |
| POST | `/api/v1/domain/confirm-reachable` | Close the setup address by hand; waits for the root UFW helper |
| DELETE | `/api/v1/domain` | Delete persisted resources; revoke OAuth if present |

<a id="domain-health"></a>**GET `/api/v1/domain/health`** asks others and so can take some seconds, at most 20. `404` `not_found` without a domain. An answer is good for a minute; whoever asks meanwhile gets the same one. The console asks for itself once a day as well, and every hour while somebody did not answer or something is wrong.

```json
{
  "checked_at": "2027-01-10T08:00:00Z",
  "certificate": {
    "state": "ending",
    "service": "postgres",
    "not_after": "2027-01-24T09:12:00Z",
    "problem": { "what": "renewal", "code": "dns", "at": "2027-01-09T02:00:00Z" }
  },
  "token": { "state": "lacks_right", "right": "Zone, DNS, Edit" },
  "door": { "state": "closed" },
  "request_id": "…"
}
```

A part that does not apply is absent.

| Field | Meaning |
|---|---|
| `certificate.state` | What PostgreSQL and PgBouncer show for the name of `db`, the worse of the two: `valid`; `ending`, less than 21 of 90 parts of its time are left; `old`, a newer one is on the server; `expired`; `other`, it is made for another name; `no_tls`; `no_answer` |
| `certificate.service` | Which one it is about, `postgres` or `pgbouncer` |
| `certificate.not_after`, `renewed_until` | The end of the one that is shown, and of the newer one that is not |
| `certificate.problem` | What the root job could not do last. `what` is `renewal`, `copy` (into one of the services) or `trial` (with a new token). `code` is one of the codes of `issue_tls` below, for `copy` it is `files`, `pgbouncer` or `postgres`. `retry_after` only with `rate_limited` |
| `token.state` | `works`, `refused`, `wrong_zone` (it does not reach the domain), `lacks_right` with `right`, `none`, `unknown` (Cloudflare did not answer) |
| `door.state` | Who answers a stranger at the address of the console: `closed`, Cloudflare Access asks who it is; `open`, Redgres itself; `no_answer`, nobody, or only something on the way (5xx, 429, a check of Cloudflare against robots); `unknown`, something else, such as the sign-in of another provider |

`open` is a statement about this moment, from this server. A rule of Access that lets in everybody **after** a sign-in at Cloudflare still answers `closed`.

**POST `/api/v1/domain/token`** body `{"token":"…"}`, and `owner_password` once a domain is connected (`403` `reauth_required`, `429` after too many attempts). Cloudflare is asked before anything is stored. Without a domain it has to know the token and show it a zone. With one the token has to reach the same zone and account and to have the rights for its records, tunnel and application; for the right to write, one of the records is written as it is. What Cloudflare refuses is `400` with `fields.token` `refused`, `wrong_zone` or `lacks_right`, and the old token stays. When Cloudflare does not answer it is `503`, and the old token stays as well. Then the token is stored, an OAuth grant is revoked and removed, and with a connected domain the root job takes the token over and tries a renewal at the test server of Let's Encrypt, which changes no certificate and does not count for its limits. That answers `202` `{"ok":true,"status":"in_progress"}` and is followed through GET `/api/v1/domain`: `activity.operation` is `token`, with the step `try_renewal`. A failed trial does not take the token back; it stays in `certificate.problem` until a trial or a renewal works. While the root job works on something else the request waits for it; when nobody takes it within 5 minutes the step fails, and the hourly look of the root job takes the token over and tries it. When that works the step reads `done`. Otherwise `200` `{"ok":true}`. `409` for a domain that was set up by hand.

**POST `/api/v1/domain/apply`** body (Cloudflare):

```json
{
  "zone": "example.com",
  "origin_ip": "203.0.113.10",
  "hostnames": {
    "console": "console.example.com",
    "db": "db.example.com",
    "rs": "rs.example.com",
    "pgadmin": "pgadmin.example.com",
    "redis": "redis.example.com"
  },
  "replace_existing": false
}
```

Defaults: `console.<zone>`, `db.<zone>`, `rs.<zone>` (raw Redis), `pgadmin.<zone>`, `redis.<zone>` (Redis Insight). Hostnames must be distinct and inside the zone (`400`). Creates proxied CNAMEs for console, pgadmin and redis, DNS-only **A or AAAA** (one record type per origin IP) for db/rs, and one deny-by-default Access app per proxied hostname.

A read-only preflight runs before any change. If an A, AAAA, CNAME or NS record, or an Access app, that Redgres did not create already uses a requested hostname, the call returns `409`:

```json
{"error":{"code":"conflict","message":"Existing Cloudflare resources use these hostnames","fields":{"hostnames.console":"exists"}},"request_id":"…"}
```

Field keys are `hostnames.<console|db|rs|pgadmin|redisinsight>`. With `"replace_existing": true` those records and apps are deleted just before their replacement is created. Redgres does not keep them: right before each delete the server log (`journalctl --namespace=+redgres -u redgres`, event `domain.replaced`, same `request_id`) gets the kind, id and name, and for a DNS record also type, content, proxied and TTL (`1` is automatic), so the owner can restore it by hand in Cloudflare. Other record types (TXT, MX, …) are never touched. An Access app that also protects a hostname outside this request is never deleted: the call stays `409` with `An existing Access application also protects other hostnames; change it in Cloudflare first`. Redgres marks what it creates (DNS record comment `Managed by Redgres (tunnel <id>)`, Access app name `Redgres: <hostname>`). A marked record, or a CNAME to a `redgres-*` tunnel, is replaced without asking when that tunnel is disconnected; so is a CNAME to a tunnel that no longer exists in the account. Records of another Redgres whose tunnel is still connected count as conflicts.

The work continues when the browser disconnects. After a failure Redgres removes what it created on a separate time budget; if something could not be removed, the error message says that Cloudflare resources may remain, the ids are in the server log (`domain.leftovers`), and the failure audit carries `leftover_count`.

Apply durably saves the deployment before dispatching the hostnames-only TLS request, so a queue failure remains retryable through GET/TLS issue/disconnect. Success includes `hostnames`, `origin_ip`, `tls`, `access: deny_by_default`, `bootstrap_still_open: true`.

GET `/api/v1/domain` may include `activity` while a Domain mutation is running and after it finishes (cleared on successful disconnect):

```json
{
  "operation": "apply",
  "in_progress": true,
  "steps": [
    { "id": "discover_zone", "label": "Looking up the zone", "state": "done" },
    { "id": "create_tunnel", "label": "Creating the tunnel", "state": "running" },
    { "id": "issue_tls", "label": "Issuing certificates", "state": "failed", "failure_code": "rate_limited", "retry_after": "2026-08-31T10:43:35Z" }
  ]
}
```

`operation`, `id`, `label`, and `state` are allow-listed (`pending` / `running` / `done` / `failed`). A failed `issue_tls` or `try_renewal` step may also contain allow-listed `failure_code` (`rate_limited`, `busy`, `dns`, `credentials`, or `dependency`, and for a certificate that a service did not take `copy_files`, `copy_pgbouncer` or `copy_postgres`) and an RFC 3339 UTC `retry_after` only for `rate_limited`. Activity never includes tokens, emails, hostnames, zone names, request IDs, or raw Cloudflare/certbot errors. Unconfigured GET still returns `activity` when apply is in flight. This is a compact safe operation log, not journald or an automated reachability probe.

Apply, TLS issue, and disconnect reserve a durable secret-safe audit event with outcome `started` before external mutation. Terminal `success` or `failure` events use the same request ID; if the initial audit insert fails, mutation does not start. Operator diagnostics remain in `journalctl --namespace=+redgres -u redgres`, `journalctl -u redgres-tls-issue.service`, and `/var/log/letsencrypt/letsencrypt.log`; raw server diagnostics are never copied into API activity.

Domain mutations are serialized in-process. A second mutation while one is active, including an asynchronous TLS issue and including disconnect, returns `409 operation_in_progress`. While a disconnect is pending only disconnect and `POST /domain/token` are accepted, so a revoked token can be replaced. Disconnect may supersede a TLS request that only the root helper is still working on, and waits for acknowledged privileged credential cleanup before deleting the durable deployment.

Manual mode: `"dns_provider":"manual"` with the same hostname map returns `{instructions:[…]}` without Cloudflare mutations.

**POST `/api/v1/domain/oauth-client`** and **POST `/api/v1/domain/oauth/start`** take `owner_password`, as a new token does: the first one once a domain is connected, the second one always, because it needs a connected domain (`403` `reauth_required`, `429` after too many attempts). Start answers `409` for a domain that was set up by hand.

**POST `/api/v1/domain/oauth/start`** returns `{authorize_url, redirect_uri, scopes}`. Callback redirect URI: `https://{console_hostname}/api/v1/domain/oauth/callback`. Start also sets the `redgres_oauth` cookie (random, `HttpOnly`, `SameSite=Lax`, `Secure` like the session cookie, path limited to the callback, 10 minutes). The callback requires that cookie, the state, PKCE, and that the session that started the flow is still valid; the `SameSite=Strict` session cookie is not sent on this redirect and is not required. A flow is single-use and is consumed before the token exchange; a new start replaces the previous flow. Before the authorization is stored, Cloudflare is asked the same as about a new token: whether it reaches the same zone and account and has the rights. When it does not, or Cloudflare does not answer, the token or authorization of before stays, and the server log says which it was (`domain.oauth.connect` with `state` and `right`). Success redirects to `/?oauth=connected`; every failure, including a Cloudflare `error` reply, redirects to `/?oauth=failed` without detail. On success the API token file is removed and `credential` becomes `oauth`; storing an API token again revokes and removes the OAuth grant.

**POST `/api/v1/domain/tls/issue`** validates synchronously (existing `4xx`/`503` codes, including `429`), queues the work and returns `202` `{"ok":true,"status":"in_progress","tls":{…},"request_id":"…"}`. The issue then runs up to 5 minutes independently of the request. Poll GET `/api/v1/domain`: `activity.operation` is `tls`, step `issue_tls` ends `done` or `failed` with `failure_code`/`retry_after`, and `tls` has the endpoint states. GET derives the same state from the helper's files, so it stays correct after an application restart or when the helper finishes after the 5 minutes; a request nobody answered for 15 minutes is reported as failed, and the next domain mutation removes it from the queue instead of answering `409`. The certbot DNS credentials are rewritten from the stored API token when there is one. The privileged helper snapshots that credential into root-only renewal state, then scans canonical and suffixed lineages for an existing matching certificate with at least seven days remaining; an expiring suffixed exact-set lineage is renewed by its own Certbot name. It validates the cert/key pair, atomically updates selected targets, rolls all copies/config back on reload failure, and verifies the served leaf. A host-bound future rate-limit retry time rejects without queuing (`429 rate_limited`) and survives disconnect/reapply. Full-stack success is `tls:{db:"issued",rs:"certificate_prepared"}`; app-only/no-PostgreSQL-target success reports both as `certificate_prepared` and never implies TLS was applied. Redis itself gets no TLS. GET activity carries only the safe failure class/retry time.

When the certificate for these names was issued already, the same call renews it now and brings it to PostgreSQL and PgBouncer again. It asks Cloudflare for nothing first, so a certificate that only has to be copied arrives also while the token does not work. With time left certbot renews nothing; then the root job repeats a trial with a new token that failed, and the step ends as that trial does. A renewal that fails changes no state of `tls`: the certificate of before stays in use. The audit entry carries `renewed: true`.

**POST `/api/v1/domain/manual/verify`** asks the DNS servers of this server for `db` and `rs` and answers `200` `{"results":{"db.example.com":"ok"}}`: `ok`, it points to the origin IP; `missing`, there is no such record; `mismatch`, it points somewhere else; `unknown`, the DNS servers did not answer, which says nothing about the record.

**POST `/api/v1/domain/manual/confirm-access`** operator attests Access was configured manually (manual DNS mode only). Success `{ok:true, access:"allow"}`.

<a id="confirm-reachable"></a>**POST `/api/v1/domain/confirm-reachable`** body `{}`. Closes the setup address by hand, where no [sign-in over the domain](#sign-in-over-the-domain) has closed it. The owner attests that the console hostname works through Tunnel + Access; **does not probe reachability automatically**. Requires Cloudflare Access allow policy **or** manual Access confirmation (`POST /manual/confirm-access`). Schedules graceful shutdown of port 8989 when open. Success `200`:

```json
{
  "ok": true,
  "bootstrap_still_open": false,
  "bootstrap_closed": true,
  "bootstrap_ufw_removed": false,
  "bootstrap_ufw_attempted": false,
  "request_id": "…"
}
```

`bootstrap_closed` is `true` when this call scheduled the close of an open listener. A [time limit](CONFIGURATION.md#core), where there is one, closes it at once and drops its connections. The handler also writes `bootstrap.closed` next to SQLite (so a systemd restart does not reopen `:8989`) and rewrites `/etc/redgres/redgres.env` to empty `REDGRES_BOOTSTRAP_ADDRESS`, `REDGRES_COOKIE_SECURE=true`, and `https://{console_hostname}` `REDGRES_BASE_URL`. The app never changes the firewall itself: writing `bootstrap-ufw-remove.requested` starts the root path unit. When `REDGRES_BOOTSTRAP_UFW_REMOVE_CMD` is set, `bootstrap_ufw_attempted` is `true` and the call waits up to 8 seconds; `bootstrap_ufw_removed` is `true` only when the helper removed the request file and left no `bootstrap-ufw-remove.failed`. No Access allow yet → `409` `conflict`. No deployment → `404`. The UI requires typing the exact hostname before calling this endpoint.

**POST `/api/v1/domain/access-policy`** body `{"emails":["owner@example.com"]}`. Creates an Access **allow** policy on the wizard’s Access app (exact email selectors; trimmed/lowercased; deduped; max 8), verifies the policy via API reflection, then persists the policy id. Success `200`:

```json
{
  "ok": true,
  "access": "allow",
  "bootstrap_still_open": true,
  "request_id": "…"
}
```

Emails are never returned. Empty/invalid email → `400` `validation_error`. No deployment → `404`. Policy already set → `409` `conflict`. If any app fails or the result cannot be saved, the allow policy is removed again from every app; if that fails, the error message says that a policy may remain active. The failure is audited.

**DELETE `/api/v1/domain`** success `200` `{"ok":true,"request_id":"…"}`. No deployment → `404` `not_found`. A durable `disconnect_pending` record keeps partial failures retryable. The handler deletes Access policy/app, DNS records, and tunnel, queues root credential cleanup, waits for a fresh `cleanup.result` acknowledgement, then clears the deployment and app credentials. When no root helper takes the request within 10 seconds (it is not installed or not running, and is not busy with an earlier request), the request is withdrawn and the disconnect finishes. If the helper's own copy `/var/lib/redgres-tls/certbot-dns.ini` could still exist then, the response and the success audit carry `"root_copy_removed": false`, and the server log names the file to delete (`domain.disconnect.root_copy_unconfirmed`); revoking the Cloudflare API token makes the copy useless too. The field is absent otherwise. Resources already missing at Cloudflare count as deleted, transient failures are retried, and the work continues when the browser disconnects. A rejected token is `403`: replace it and retry. Disconnect removes the root DNS-token snapshot but preserves the Certbot lineage, renewal configuration, and unexpired host-bound cooldown for safe reconnect/reuse. Full uninstall owns destructive lineage removal.

Missing/invalid token or tunnel-token file config → `400` `validation_error`. Cloudflare auth failure → `403` `forbidden`. An account that has no Zero Trust yet → `409` `conflict` before anything is created. A zone that the token does not see → `404`, and one that does not use the name servers of Cloudflare yet → `409` with the name servers to enter. Every message says what to do. Cloudflare not-found → `404` `not_found`. An existing **healthy** or connected tunnel already named `redgres-{console hostname}` → `409` `conflict` (`Another server is still connected to this domain. Disconnect the domain there, or turn that server off, then try again.`). Apply replaces leftover tunnels with that name when Cloudflare reports `inactive` or `down` and no connections. Other Cloudflare failures → `503` `dependency_unavailable`. No response contains the token, the tunnel token, or a raw Cloudflare error body. Cloudflare API status/code may be logged without the error body.

## PostgreSQL endpoints

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/postgres/databases` | Manageable databases only |
| POST | `/api/v1/postgres/databases` | Create database/role; vaulted credentials (`one_time: false`); `no-store`; `postgres.provision` + CSRF |
| GET | `/api/v1/postgres/databases/{db}` | Details/security metadata, with whether a password is saved: `present`/`missing`/`not_available` |
| GET | `/api/v1/postgres/databases/{db}/connection` | Masked URLs and saved status only |
| POST | `/api/v1/postgres/databases/{db}/connection/reveal` | Saved password + URLs; `no-store`; `postgres.credentials` + CSRF |
| POST | `/api/v1/postgres/databases/{db}/credentials/rotate` | Rotate; typed confirmation; vaulted credentials (`one_time: false`); `no-store`; `postgres.credentials` + CSRF |
| POST | `/api/v1/postgres/databases/{db}/duplicate` | Duplicate enqueue; always 202 `{operation.id, operation.status: queued}`; no credential; SQLite locks; `no-store`; `postgres.provision` + CSRF |
| DELETE | `/api/v1/postgres/databases/{db}` | Drop database; typed confirmation + owner reauth (`postgres.destructive` + CSRF + switch `postgres_drop`) |
| PUT | `/api/v1/postgres/databases/{db}/connection-limit` | How many connections the user of the database may hold, 2 to 500 or `null` for no limit; `postgres.provision` + CSRF |
| GET | `/api/v1/postgres/databases/{db}/tables` | Names of the tables with owner, estimated rows and size (at most 500), also those that belong to somebody else |
| GET | `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows` | Bounded rows, search and sort (offset/limit; `q` max 128) |
| GET | `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/row` | One row in full by `ref` (`postgres.read`) |
| POST | `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows` | Add a row (`postgres.destructive` + CSRF + switch `postgres_row_edit`; no password) |
| PATCH | `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows` | Change up to 100 rows (`postgres.destructive` + CSRF + switch `postgres_row_edit` + owner reauth) |
| GET | `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/primary-key` | PK column names (`postgres.read`) |
| DELETE | `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows` | Selected rows by `refs` or primary key values; typed table confirmation + owner reauth (`postgres.destructive` + CSRF + switch `postgres_row_delete`) |
| POST | `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/truncate` | Empty one table; typed table confirmation + owner reauth (`postgres.destructive` + CSRF + switch `postgres_truncate`) |
| POST | `/api/v1/postgres/databases/{db}/truncate` | Truncate all listed BASE TABLEs; typed database confirmation + owner reauth (`postgres.destructive` + CSRF + switch `postgres_truncate`) |
| GET | `/api/v1/postgres/status` | Version, uptime and connections of PostgreSQL and PgBouncer (`postgres.read`) |
| GET | `/api/v1/postgres/security` | Cluster security overview |
| GET | `/api/v1/postgres/access` | Whether other computers may connect to PostgreSQL, and which (`postgres.read`) |
| PUT | `/api/v1/postgres/access` | Open it to chosen addresses or close it (`platform.network`, owner password, console only) |
| GET | `/api/v1/postgres/extensions` | The extensions that PostgreSQL can get here, and the project databases each is on in (`postgres.read`) |
| GET | `/api/v1/postgres/activity` | What runs, waits or was forgotten right now, and the connections in use (`postgres.read`) |
| GET | `/api/v1/postgres/activity/queries` | The queries that took the most time (`postgres.read`) |
| GET | `/api/v1/postgres/activity/tables` | The largest tables of all project databases (`postgres.read`) |
| POST | `/api/v1/postgres/activity/cancel`, `/end` | Cancel a query or end a connection of a project (`postgres.destructive` + CSRF, console only) |

Database/role names in URL segments are decoded then validated. Transport validation never replaces PostgreSQL identifier quoting.

**GET `/api/v1/postgres/status`** needs `postgres.read` and no CSRF. Like `GET /api/v1/redis/status` it always answers `200` when it runs, with `Cache-Control: no-store`, and writes no audit event. PostgreSQL and PgBouncer are asked side by side with 2 seconds for both, and each can fail alone:

```json
{
  "state": "ok",
  "metrics": {
    "version": "19.0",
    "uptime_seconds": 1674,
    "connections": 3,
    "max_connections": 100,
    "latency_ms": 0.298,
    "cache_hit_percent": 96.84
  },
  "pooled": {
    "state": "ok",
    "metrics": {
      "version": "1.26.2",
      "pool_mode": "transaction",
      "clients": 0,
      "max_clients": 200,
      "server_connections": 0,
      "waiting_clients": 0,
      "queries_per_second": 0,
      "latency_ms": 0.152
    }
  },
  "request_id": "<32 lowercase hex>"
}
```

- `state` is `ok`, `not_configured` or `unavailable`; only `unavailable` has a `reason`, one of those of [GET status](#authenticationplatform-endpoints), and only `ok` has `metrics`. With `too_many_connections`, there is also `limit`: `max_client_conn` for PgBouncer, and for PostgreSQL the largest number of connections that Redgres has seen it allow, when it has seen one. An answer that cannot be read in full is `unavailable`, never a zero.
- `connections` counts every session that takes one of `max_connections`, the ones of Redgres and of `postgres` too. `cache_hit_percent` is over all databases since the statistics were reset, and missing when nothing was read yet.
- The number of databases and their sizes are not here, because adding up the files can take longer than a question about the state may. `GET /api/v1/postgres/databases` has them.
- `pooled` comes from `SHOW VERSION`, `SHOW CONFIG`, `SHOW POOLS` and `SHOW STATS`. The console of PgBouncer itself is not counted. `clients` includes `waiting_clients`; `queries_per_second` is the average of the last period of its statistics (`stats_period`, one minute).
- `latency_ms` is the time of one empty question on a connection that is already open.

List and table list are unpaginated and hard-capped at 500 (`truncated: true` if more rows exist); the search finds databases beyond that too. PostgreSQL looks at every file of a database for its size, so with 500 databases the sizes take a second or more, and everything else a few milliseconds. An API key gets the list when all are there. The console does not wait, and a key with `?wait=false` neither: then it answers after a quarter of a second at most, and `sizes_pending: true` says that sizes are still being measured: some are missing (`size` empty, `size_bytes` `null`) or are the ones of the look before. Ask again after a second. One look answers the requests of ten times the time it took, so with few databases every answer is measured anew. Details include owner, size, `collation`, `ctype`, `locale_provider` (the letter of PostgreSQL: `c` libc, `i` ICU, `b` builtin) and `locale`, connection count, and security flags. Details `saved_credential` is a vault **existence** result for the database owner (`present` / `missing` / `not_available` with reason `vault_unavailable`). Ciphertext is never selected or returned. `vault_not_implemented` is not used. Table list returns `{schema,name,owner,readable,estimated_rows,size_bytes}` for the ordinary and partitioned tables of the catalog outside `pg_catalog` and `information_schema`, also those of another user ([more](#reading-and-changing-rows-adr-015)). Schema/table names on the table list are result columns. Row browse quotes schema, table, and column names with `pgx.Identifier` and parameterizes values. Query `q` is optional (no minimum); more than 128 Unicode code points returns `400` `validation_error` with `fields.q` and does not query. `q` is plain text and is searched in every column except `bytea`. Default `limit` is 50; `limit<=0` or `limit>500` clamps to 50; `offset<0` clamps to 0; non-integer `limit`/`offset` is `400`. Response is `{columns,column_details,rows,refs,cut,total,total_exact,offset,limit,request_id}`. A missing or non-`BASE TABLE` schema/table, `pg_catalog`/`information_schema`, or a table with no columns is `404` `not_found` (same message as a missing database). An existing table with columns and zero matching rows is `200` with `rows: []` and `total: 0`. Cell values use JSON-safe encoding: `null`, booleans and finite numbers as such, `bytea` as `\x` hex text, `timestamp with time zone` as RFC 3339 in UTC, `timestamp without time zone` in the same shape without a `Z`, `json`/`jsonb` as their exact text. Integers outside ±(2^53−1), `-0`, `NaN`, `Infinity` and `-Infinity` are strings. Dates outside the years 1 to 9999 and every other type (`numeric`, `uuid`, `date`, `time`, `interval`, enums, arrays, network types, …) are PostgreSQL's own text. A shown key can be sent back unchanged to row delete and matches exactly that value. Without `sort`, rows are ordered by the first column that has a default ordering; equal values follow the place of the row. Reads are bounded at 20 seconds and wait at most 3 seconds for a lock; connecting has its own 5 second bound. Encode/connect/query failure is `503` `dependency_unavailable` and never a healthy empty page. Protected names, protected owners, templates of a superuser, and `datallowconn=false` are omitted from the list and return the same `404` `not_found` as a missing database (not `protected_resource`); table list and rows do not open a per-database connection for those names. A project database that its owner marked as a template stays in the list and can be used like any other: the mark must not hide it. Invalid identifiers return `400` `validation_error` without querying. `GET /api/v1/healthz` does not ping PostgreSQL.

**GET `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/primary-key` (PG-008).** Session cookie and `postgres.read` (not `postgres.destructive`). No CSRF. No feature flag.

Other methods on this path are `405` `method_not_allowed`. Path identifiers use existing `decodePathIdentifier` (db, schema, table). Invalid name → `400` `validation_error`, no catalog. Manageability matches GET rows: protected, superuser-owned template, `datallowconn=false`, missing database, missing/non-`BASE TABLE`/`pg_catalog`/`information_schema` → `404` `not_found` (same operator copy as GET rows), no leak. Nil adapter → `503` `dependency_unavailable`. Responses are `Cache-Control: no-store`. This GET is not a mutation and does not write an audit event. Do not reopen GET `/rows`.

Server discovers the primary key from `information_schema` (parameterized; not `schema.table::regclass`). Confirm `BASE TABLE` first (existing `confirmBaseTableSQL`). Join `table_constraints` to `key_column_usage` on `constraint_catalog`, `constraint_schema`, `constraint_name`, `table_schema`, and `table_name`; filter `constraint_type = 'PRIMARY KEY'` and `table_schema = $1` and `table_name = $2`; `ORDER BY kcu.ordinal_position`. Official PostgreSQL 17: [table_constraints](https://www.postgresql.org/docs/17/infoschema-table-constraints.html), [key_column_usage](https://www.postgresql.org/docs/17/infoschema-key-column-usage.html). Official PostgreSQL 18: [table_constraints](https://www.postgresql.org/docs/18/infoschema-table-constraints.html), [key_column_usage](https://www.postgresql.org/docs/18/infoschema-key-column-usage.html). Official PostgreSQL 19: [table_constraints](https://www.postgresql.org/docs/19/infoschema-table-constraints.html), [key_column_usage](https://www.postgresql.org/docs/19/infoschema-key-column-usage.html). Catalog column names use `QuoteCatalogIdentifier` (empty/NUL fail closed). HTTP path names stay `ValidateIdentifier`.

Success `200`:

```json
{ "primary_key": ["id"], "request_id": "<32 lowercase hex>" }
```

`primary_key` is never `null`. No primary key → `[]`. Composite → every column in ordinal order. Missing table is `404`, not `200` with `[]`.

**DELETE `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows` (PG-008 / AUTH-006).** This describes the form with `primary_key_values`; `refs` is described under [Reading and changing rows](#reading-and-changing-rows-adr-015). Session cookie, `postgres.destructive` (not `postgres.read`, not `postgres.provision`, not `postgres.credentials`), and CSRF (`requireMutation`).

PUT on `/rows` stays `405` `method_not_allowed`; POST and PATCH are described under [Reading and changing rows](#reading-and-changing-rows-adr-015). There is no `POST /api/v1/auth/reauth` and no short-lived reauth grant (that needs a future ADR). Handler timeout is **75s**. It shares the in-process database lock with other row deletes and a rotation; drop, truncate, create, and duplicate on that database exclude it (`409` `operation_in_progress`). No `202`: the answer comes in the request. It reads the locks of queued operations and writes none. Responses are `Cache-Control: no-store`. The switch is `postgres_row_delete`: `REDGRES_FEATURE_POSTGRES_ROW_DELETE` decides it when set, otherwise the owner does in the console (default off). There is no `ENABLE_DESTRUCTIVE_ACTIONS` and no `REDGRES_FEATURE_POSTGRES_DELETE`.

`DisallowUnknownFields` applies. Unknown fields (including `primary_key_column`, `password`, `confirmation`, `database_confirmation`) → `400` `validation_error` (`Unknown field`), no PostgreSQL.

Body only:

```json
{
  "table_confirmation": "orders",
  "owner_password": "<owner password>",
  "primary_key_values": ["1", "2"]
}
```

`table_confirmation` is the path `{table}`. `owner_password` is the Redgres owner password (AUTH-006). `primary_key_values` are scalars (JSON string, number, or bool). Each is passed to PostgreSQL as its exact text and parsed with the key column's type; numbers are never converted to floating point. Reject `null`, object, and array elements.

**Check order:**

1. Middleware: session, `postgres.destructive`, CSRF.
2. Flag unset or false → `403` `forbidden`, copy **Row delete is turned off.**, **no JSON decode**, no PostgreSQL. Invalid flag value fails `config.Load` (names the env var; never echoes the value).
3. Path `decodePathIdentifier` for `{db}`, `{schema}`, `{table}`. Invalid → `400`, no catalog.
4. JSON decode. Invalid JSON / unknown field → `400`, no PostgreSQL.
5. `table_confirmation` **exact** match to path `{table}`. Mismatch or empty → `400` `validation_error` with `fields.table_confirmation`, copy **Type the exact table name to confirm deletion**, no PostgreSQL. Do not also require the database name.
6. `primary_key_values` length 1–500; every element a JSON string, number, or bool. Empty, `>500`, `null` elements, objects, arrays → `400` `validation_error` with `fields.primary_key_values`, copy **Select between 1 and 500 primary key values.**, no PostgreSQL.
7. AUTH-006: `auth.Reauthenticate` looks up the owner, then atomically reserves a reauth failure for the effective client IP before `Verify` / `VerifyUnknown` on `owner_password`. If the reserved count would exceed the threshold, it returns `rate_limited` without hashing. Wrong password and missing owner both perform password-cost work (after a successful reserve), persist that reserved failure, and return the same `403` `reauth_required`, **Owner password is incorrect**, with failure audit `postgres.rows.delete` metadata `database` + `schema` + `table` only and **no SQL**. Five recent failures use the same exponential lockout parameters as login but do not contribute to login or IP-spray counts; the next attempt returns `429` `rate_limited`, **Too many wrong passwords. Try again later.**, plus `Retry-After`. Success clears reauth failures and records success in one transaction. SQLite lookup or attempt-persistence failure → `503` `dependency_unavailable`. Never log, audit, or return `owner_password`.
8. `Service.DeleteRows`: manageability like GET rows (protected, superuser-owned template, `datallowconn=false`, missing DB, missing/non-`BASE TABLE` → `404` `not_found`, same operator copy; failure audit allowed; **no DML**). Confirm BASE TABLE. Discover PK with the GET primary-key SQL. Width ≠ 1 (none or composite) → `400` `validation_error` with `fields.primary_key`, copy **This table does not have a single-column primary key.**, no `DELETE`. A key of a composite type is the same `400` with the copy **The primary key of this table is a composite type, so rows cannot be deleted by its value. No rows were deleted.**: PostgreSQL cannot read such a value on its own. Deleting by `refs`, which the console uses, works for these tables. Quoted `DELETE FROM {schema}.{table} WHERE {pk} IN ($1…$n)` (`pgx.Identifier{schema,table}.Sanitize()`; PK column `QuoteCatalogIdentifier`; values parameterized only). Return `RowsAffected`. A table owned by an extension → `403` `protected_resource`. A value that does not fit the key type → `400` `validation_error` with `fields.primary_key_values`, copy **A primary key value does not match the column type. No rows were deleted.** A foreign key that still references a row → `409` `conflict`, copy **Other rows reference the selected rows. No rows were deleted.** Rows another session holds for more than 3 seconds → `409` `conflict`, copy **Another session is using these rows. No rows were deleted. Try again.**
9. Success audit then **200**. Audit-fail after DML → `503` `dependency_unavailable` (rows stay deleted; same fail-closed family as Redis DELETE).

Success `200`:

```json
{ "deleted": 2, "request_id": "<32 lowercase hex>" }
```

`deleted` is PostgreSQL `RowsAffected` for that statement (may be less than requested if some keys are absent). No PK values, SQL, password, or URLs.

**Audit:** `postgres.rows.delete`. Success metadata: `database`, `schema`, `table`, `deleted` (count). Failure metadata (reauth wrong password and post-reauth 404/400 PK/503): `database`, `schema`, `table` only. Never PK values, SQL, password, URLs.

What the page does with this answer: [UX.md, Tables and rows](UX.md#tables-and-rows).

**POST `/api/v1/postgres/databases/{db}/truncate` (PG-009 / AUTH-006).** Session cookie, `postgres.destructive` (not `postgres.read`, not `postgres.provision`, not `postgres.credentials`), and CSRF (`requireMutation`).

Other methods on `/truncate` are `405` `method_not_allowed`. Path `{db}` uses existing `decodePathIdentifier`. Invalid name → `400` `validation_error`, no catalog. There is no `POST /api/v1/auth/reauth` and no short-lived reauth grant. Handler timeout is **75s**; the wait for table locks is at most 10s, because every other session queues behind it. The in-process lock on the database name is exclusive and shared by all PostgreSQL mutations: `409` **The database is already being deleted.** while a drop holds it, `409` `operation_in_progress`, copy **The tables are already being emptied.** for a second truncate. No `202`: the answer comes in the request. It reads the locks of queued operations and writes none. Responses are `Cache-Control: no-store`. Feature flag is **`REDGRES_FEATURE_POSTGRES_TRUNCATE`** only (default unset = off), parsed with `envBool` (same rules as row delete). There is no `ENABLE_DESTRUCTIVE_ACTIONS`. Official PostgreSQL 17, 18 and 19 `TRUNCATE`: [17](https://www.postgresql.org/docs/17/sql-truncate.html), [18](https://www.postgresql.org/docs/18/sql-truncate.html), [19](https://www.postgresql.org/docs/19/sql-truncate.html). Backup freshness is **not** an HTTP gate (table-set mutation, not DROP DATABASE). `docs/OPERATIONS.md` remains the operator runbook. The change signs in with the saved password of the project role, so it needs a vault record that decrypts (Gate 4 for copied records).

Body **only**:

```json
{
  "database_confirmation": "project_a",
  "owner_password": "<owner password>"
}
```

`database_confirmation` is the path `{db}`. Do not require a typed table list. `DisallowUnknownFields`. Unknown fields (including `confirmation`, `table_confirmation`, `password`, `tables`, `cascade`) → `400` `validation_error` (`Unknown field`), no PostgreSQL.

**Check order:**

1. Middleware: session, `postgres.destructive`, CSRF.
2. Flag unset or false → `403` `forbidden`, copy **Emptying tables is turned off.**, **no JSON decode**, no PostgreSQL. Invalid flag value fails `config.Load` (names the env var; never echoes the value).
3. Path `decodePathIdentifier` `{db}`. Invalid → `400`, no catalog.
4. JSON decode.
5. `database_confirmation` **exact** match to path `{db}`. Mismatch or empty → `400` `validation_error` with `fields.database_confirmation`, copy **Type the exact database name to confirm**, no PostgreSQL.
6. AUTH-006: `auth.Reauthenticate` uses the separate persistent reauth throttle defined by the row-delete contract above. Wrong password and missing owner return the same `403` `reauth_required`, persist a reauth failure, and write failure audit `postgres.database.truncate` with metadata **`database` only** and **no SQL**. Five recent failures cause subsequent attempts to return `429` `rate_limited` plus `Retry-After`; SQLite lookup or attempt-persistence failure returns `503` `dependency_unavailable`. Never log, audit, or return `owner_password`.
7. TryLock. Then `Service.Truncate`.
8. Success audit then **200**. Audit-fail after `TRUNCATE` → `503` `dependency_unavailable` (tables stay truncated; same fail-closed family as Redis DELETE / PG-008).

**Manageability:** same as GET tables: protected names (`postgres`, `template0`, `template1`, `database_console_vault`, configured admin/state databases, deny-list, protected owners), superuser-owned template, `datallowconn=false`, missing database → `404` `not_found` (same operator copy as details), **not** `403` `protected_resource`. Failure audit allowed after reauth; **no `TRUNCATE`**. Nil adapter → `503`.

**Table list before any `TRUNCATE`:** reuse existing `listTablesSQL`. Its column `extension` marks tables that are direct extension members (`pg_depend.deptype = 'e'`, for example PostGIS `spatial_ref_sys`). Those stay browsable but are left out of `TRUNCATE` and its counts:

```sql
SELECT table_schema, table_name, {is extension member}
FROM information_schema.tables t
WHERE table_type = 'BASE TABLE'
  AND table_schema NOT IN ('pg_catalog', 'information_schema')
ORDER BY table_schema, table_name
LIMIT 501
```

Catalog names use `QuoteCatalogIdentifier` / `pgx.Identifier{schema,table}.Sanitize()`; empty/NUL **fail closed** (entire request, no `TRUNCATE`). HTTP `{db}` stays `ValidateIdentifier`. Connect through existing `connectTarget`.

If `len > 500` (GET-tables truncated): **no `TRUNCATE`**. HTTP **`409` `conflict`**, copy **This database has more tables than Redgres can list, so it cannot empty them all at once.** Failure audit `database` only.

Zero tables: still require AUTH-006; then **200** with `truncated: 0`, `failed: []`, `total_tables: 0`.

**SQL (frozen):** one statement naming every listed `{schema}.{table}`:

```sql
TRUNCATE TABLE {quoted schema.table, ...} RESTART IDENTITY
```

No `CASCADE` (RESTRICT default). No `ONLY` (required: `TRUNCATE ONLY` on a partitioned parent always errors on PostgreSQL 17, 18 and 19 — [17 partitioning](https://www.postgresql.org/docs/17/ddl-partitioning.html), [18 partitioning](https://www.postgresql.org/docs/18/ddl-partitioning.html) §5.12.2.3, [19 partitioning](https://www.postgresql.org/docs/19/ddl-partitioning.html) §5.13.2.3; omitting `ONLY` includes descendants). No `CONTINUE IDENTITY`. No per-table loop. Identifiers only (table names are not query parameters). pgx **v5.10.0**. `failed` is `[]` on HTTP 200. A foreign key from a table outside the list → `409` `conflict`, copy **Another table that Redgres does not truncate references these tables. No rows were removed.** Lock wait over 10s or deadlock → `409` `conflict`, copy **The tables are in use. No rows were removed. Try again.** Any other statement failure after listing → `503` `dependency_unavailable` (“PostgreSQL is unavailable”), failure audit `database` only, no 200 with a partial count. `information_schema.tables` has no `enforced` column; do not filter it. Foreign partitions are `FOREIGN`, so they are omitted from the BASE TABLE list, but omitting `ONLY` can still truncate them as descendants of a named parent; FDW failure is whole-statement `503`.

Success `200`:

```json
{
  "truncated": 12,
  "failed": [],
  "total_tables": 12,
  "request_id": "<32 lowercase hex>"
}
```

`failed` is never `null`. `truncated` is the **count of truncated tables**, not the GET-list cap flag. No SQL, password, URLs, `err.Error()`, or table contents.

**Audit:** `postgres.database.truncate`. Success metadata: `database`, `truncated` (count), `total_tables`. Failure metadata (wrong password, 404, truncated-list, 503, lock): `database` only. Never passwords, SQL, URLs, table contents, raw errors.

Dialog and result in the interface: [UX.md, Empty and delete](UX.md#empty-and-delete).

**DELETE `/api/v1/postgres/databases/{db}` (PG-011 / AUTH-006).** Session cookie, `postgres.destructive` (not `postgres.read`, not `postgres.provision`, not `postgres.credentials`), and CSRF (`requireMutation`).

`POST /api/v1/postgres/databases/{db}` (no suffix) stays `405`. Collection DELETE stays `405`. There is no `POST …/{db}/drop`. PUT/PATCH on item `{db}` stay `405`. Path `{db}` uses existing `decodePathIdentifier`. Invalid name → `400` `validation_error`, no catalog. There is no `POST /api/v1/auth/reauth` and no short-lived reauth grant. Handler timeout is **50s** up to the start of `DROP DATABASE`, of which artifact hashing may use 45s. From there nothing cancels the work: `DROP DATABASE` runs on its own connection, and Redgres never sends PostgreSQL a cancel request for it, because an interrupted drop leaves an unusable database. The request waits at most 28s for it, and the role/vault cleanup gets 10s. When the 28s are over the answer is `503` `dependency_unavailable`, copy **PostgreSQL is still deleting this database and will finish on its own. It cannot be stopped any more. Refresh the list in a few minutes.** The locks stay held until the statement really ends (or 1h), then the role/vault cleanup runs. The in-process lock on the database name and on its owner role is exclusive: `409` **The tables are already being emptied.** while a truncate holds it, `409` `operation_in_progress`, copy **The database is already being deleted.** for a second drop. No `202`: the answer comes in the request. It reads the locks of queued operations and writes none. Responses are `Cache-Control: no-store`. Feature flag is **`REDGRES_FEATURE_POSTGRES_DROP`** only (default unset = off), parsed with `envBool` (same rules as row delete / truncate). There is no `ENABLE_DESTRUCTIVE_ACTIONS`. Official PostgreSQL 17, 18 and 19 `DROP DATABASE` is the same command, including `WITH (FORCE)` and “cannot be executed inside a transaction block” ([17](https://www.postgresql.org/docs/17/sql-dropdatabase.html), [18](https://www.postgresql.org/docs/18/sql-dropdatabase.html), [19](https://www.postgresql.org/docs/19/sql-dropdatabase.html)). **Do not use `WITH (FORCE)`.** The backup gate stands after AUTH-006 and before terminate/`DROP DATABASE`: load jail-root `current.json` only (no client path). Unset or unusable `REDGRES_BACKUP_CATALOG` → `503` `dependency_unavailable`, copy **Redgres found no usable backup. The database was not deleted.** (never echo the path). `EvaluateDropGate` deny → `403` `forbidden` with the evaluator reason (`Backup manifest is invalid.` / `Backup is older than 24 hours.` / `Backup cluster identity does not match.` / `Backup has no matching PostgreSQL artifact.` / `Off-host copy is incomplete.` / `Restore evidence is missing or stale.`). After evaluation allows, `VerifyPostgresDatabaseArtifact` streams the one matching artifact from the catalog jail and verifies actual size and SHA-256; missing, non-regular, symlinked, replaced, wrong-size, or wrong-hash artifacts return the same secret-safe `503` before destructive SQL. Hashing that exceeds its bound returns `503`, copy **The backup could not be verified in time. The database was not deleted.** Flag-off remains `403` **Deleting databases is turned off.** before JSON decode. The interface says that a drop needs a verified backup copied off the server; that text does **not** authorize the drop. No `backup_confirmed` body field. A confirmation alone opens nothing: `have_file` counts only for a backup that this server has sent completely (see below). The vault row is deleted without decrypting it.

Body **only**:

```json
{
  "database_confirmation": "project_a",
  "owner_password": "<owner password>",
  "have_file": true
}
```

`have_file` can be left out. It is how the owner confirms having the downloaded file of the newest backup ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md)). A copy at another place, by Redgres itself or by the owner's command, is not needed then; every other condition stays. It counts when a download of exactly the backup in `current.json` was finished from the page Backup and restore and that file holds this database; the server keeps and checks that itself. An API key cannot say it: `400` `validation_error` with `fields.have_file` `not_with_key`.

`database_confirmation` is the path `{db}`. `DisallowUnknownFields`. Unknown fields (including `confirmation`, `backup_confirmed`, `drop_role`, `force`, `cascade`, `password`) → `400` `validation_error` (`Unknown field`), no PostgreSQL.

**Check order:**

1. Middleware: session, `postgres.destructive`, CSRF.
2. Flag unset or false → `403` `forbidden`, copy **Deleting databases is turned off.**, **no JSON decode**, no PostgreSQL. Invalid flag value fails `config.Load` (names the env var; never echoes the value).
3. Path `decodePathIdentifier` `{db}`. Invalid → `400`, no catalog.
4. JSON decode.
5. `database_confirmation` **exact** match to path `{db}`. Mismatch or empty → `400` `validation_error` with `fields.database_confirmation`, copy **Type the exact database name to confirm**, no PostgreSQL.
6. AUTH-006: `auth.Reauthenticate` uses the separate persistent reauth throttle defined by the row-delete contract above. Wrong password and missing owner return the same `403` `reauth_required`, persist a reauth failure, and write failure audit `postgres.database.drop` with metadata **`database` only** and **no SQL**. Five recent failures cause subsequent attempts to return `429` `rate_limited` plus `Retry-After`; SQLite lookup or attempt-persistence failure returns `503` `dependency_unavailable`. Never log, audit, or return `owner_password`.
7. `Service.DropAfterValidation` acquires the per-database drop lock and reads current target policy. Protected, missing, superuser-owned template, `datallowconn=false`, protected-owner, or denied targets collapse to `404` before backup-catalog or artifact I/O. A database owned by a PostgreSQL superuser returns `403` `protected_resource`, as it does for rotate and duplicate.
8. Backup gate under that held lock and after AUTH-006: empty/unset `cfg.BackupCatalogDir` → `503` `dependency_unavailable`, copy **Redgres found no usable backup. The database was not deleted.** (never echo the path; no DROP SQL). Load jail-root `current.json` only (`backup.LoadCurrent` / `ParseManifest`; no client path). Missing/unreadable catalog → same 503. Live identity is `Catalog.SystemIdentifier` (`SELECT system_identifier FROM pg_control_system()`, bigint decimal string). `EvaluateDropGate` with `time.Now().UTC()` and path `{db}`. Deny → `403` `forbidden` with the evaluator reason exactly. When the backup has the database and nobody tried to restore it ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)), the reason is **Restore evidence is missing or stale.** with `fields` `reason` `not_tested` and `why` `no_room`, `once_a_day` or `turned_off`. Otherwise only **Off-host copy is incomplete.** says how to go on and has `fields`: `backup_id` is the newest backup, and `reason` is `not_downloaded` (it has to be downloaded on the page Backup and restore first), `no_download` (it cannot be downloaded, as one from before 1.4.0, so a new one has to be made first) or `confirm_file` (it was downloaded, and `have_file` is missing). A key gets the same reasons and the sentence that only the owner can confirm a download. On allow, `backup.VerifyPostgresDatabaseArtifact` requires exactly one matching artifact and verifies its existing regular-file bytes, identity, size, and lowercase SHA-256 under the same jail. Verification failure is the same secret-safe 503 and failure audit metadata remains `database` only. Parse/identity/Evaluate/verification failures that are not evaluator deny reasons never echo paths, hashes, content, database canaries, or `err.Error()`.
9. Re-read current target policy under the held lock immediately before terminate/`DROP DATABASE`; a target that changed during artifact streaming collapses to `404` with no destructive SQL. Then `Service.DropAfterValidation` terminates and drops.
10. Success audit then **200**. Audit-fail after `DROP DATABASE` → `503` `dependency_unavailable` (database stays dropped; same fail-closed family as truncate / Redis DELETE).

**Manageability:** same as GET details / truncate: protected names (`postgres`, `template0`, `template1`, `database_console_vault`, configured admin/state databases, deny-list, protected owners), superuser-owned template, `datallowconn=false`, missing database → `404` `not_found` (same operator copy as details), **not** `403` `protected_resource`. Failure audit allowed after reauth; **no terminate, no DROP**. Nil adapter → `503`. Admin pool stays on the administrative database (existing `execSimple` / `c.pool`, **not** `connectTarget` to `{db}`). Policy already denies `cfg.PostgresDatabase` and `cfg.PostgresUser`.

**SQL (frozen):** reuse existing `TerminateSessions` / `terminateDatabaseSQL` (fail closed; **do not** reuse compensation `TerminateAndDropDatabase`, which swallows terminate errors):

```sql
SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid() AND backend_type = 'client backend'
```

Then quoted **`DROP DATABASE {name}`** via `QuoteIdentifier` / `pgx.Identifier.Sanitize()` (HTTP names stay `ValidateIdentifier`; empty/NUL **fail closed**). Cannot run inside a transaction. PostgreSQL's answer that the database does not exist counts as dropped: an earlier drop finished meanwhile. No `WITH (FORCE)`. No `CASCADE`. No `DROP DATABASE IF EXISTS` on the operator path (compensation keeps `IF EXISTS`). Terminate or DROP failure → `503` `dependency_unavailable` (“PostgreSQL is unavailable”), failure audit `database` only, no `err.Error()`.

**Optional DROP ROLE + vault (server-side only; no client `drop_role`):** after DROP DATABASE succeeds:

1. If `OwnerDenied(owner)`: **skip** role and vault. HTTP **200**, omit `dropped_role`.
2. `OwnedDatabaseCount(owner)` using existing `SELECT COUNT(*)::int FROM pg_database WHERE pg_catalog.pg_get_userbyid(datdba) = $1`. If error or count ≠ 0: **skip** role and vault. HTTP **200**, omit `dropped_role`.
3. If count == 0: quoted `DROP ROLE IF EXISTS`. On failure → **`503`**, copy **The database was deleted, but its user could not be removed.** Do not swallow. Database stays dropped.
4. Delete vault row **only if DROP ROLE succeeded** (`DELETE FROM public.project_credentials WHERE role_name = $1`). Never delete the vault row if the role is kept. Vault delete failure after DROP ROLE → **`503`**, copy **The database and its user were deleted, but the saved password could not be removed.** No decrypt. No `ensure_vault`.

Leftovers of a skipped, failed, or interrupted cleanup (role, vault row) are removed by the next create that uses the same role name; see the create contract.

Success `200`:

```json
{
  "dropped": "project_a",
  "dropped_role": "app_project_a",
  "request_id": "<32 lowercase hex>"
}
```

`dropped_role` is **omitted** (not `null`) if the role was not dropped. No SQL, password, URLs, `err.Error()`.

**Audit:** `postgres.database.drop`. Success metadata: `database`, `owner`, and `dropped_role` only when the role was dropped. Failure metadata: `database` only. When the database was dropped but its role or vault row was not, the answer is still `503`, and the audit row is `success` without `dropped_role`, because the data is gone. A drop that outlives the request writes `started` with the answer and the real `success` or `failure` with the same request ID when it ends; if Redgres is restarted in between, only `started` remains and the database list shows what happened. Never passwords, SQL, URLs, ciphertext, raw errors.

Dialog and result in the interface: [UX.md, Empty and delete](UX.md#empty-and-delete).

**PostgreSQL access from other computers ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)).** `GET /api/v1/postgres/access` needs `postgres.read`:

```json
{
  "access": {
    "available": true, "open": false, "applying": false, "asked": "", "failed": "",
    "closed_because": "", "not_renewed_since": "", "address": "", "suggested_address": "203.0.113.7", "sources": [],
    "direct_port": "5432", "pooled_port": "6432", "firewall": "on",
    "certificate": "self_signed", "your_address": "198.51.100.4"
  },
  "request_id": "..."
}
```

| Field | Meaning |
|---|---|
| `available` | Redgres installed this cluster and its root job is there. When false, the owner opens and closes it by hand |
| `open` | Whether something listens for other computers, on either port. True until both are closed, also after a closing that failed halfway, and for a cluster that Redgres does not manage |
| `applying` | The job owes an answer to the last request. `open`, `address` and `sources` say what is in force until then |
| `asked` | What the last request wanted, `open` or `close`, also while it is applied. Empty when there was none |
| `failed` | Why the last request was not carried out: `not_managed`, `invalid_request`, `too_late`, `postgres_failed`, `pgbouncer_failed`, `firewall_failed`, `too_many_roles`, `internal`, or `no_answer` when the job said nothing for four minutes. After `asked` `open` the state from before is back. After `close` nothing opens again; `open` says whether it is closed all the same |
| `closed_because` | Why Redgres closed access by itself: `too_many_roles` or `not_managed`. It could no longer renew the rules that keep powerful roles out. Empty when it did not. `asked` is `close` then, and `failed` says what went wrong with this closing. The next opening clears it |
| `not_renewed_since` | When those rules were renewed last, once that is more than two hours and a quarter ago while access is open. Empty otherwise |
| `address` | What the URLs name while it is open: the host name of the database with a certificate, otherwise the address the owner confirmed |
| `suggested_address` | What to offer the owner: that host name, the address given for the domain, or that of the setup address. Can be empty |
| `firewall` | Whether the firewall of the server (UFW, on AlmaLinux firewalld) backs the list of addresses: `on`, `off`, or `none` when it is not installed. Without it other addresses reach the ports and are turned away by PostgreSQL and PgBouncer alone. Empty when it did not answer |
| `certificate` | `trusted` once PostgreSQL shows the certificate of the domain, otherwise `self_signed` |
| `your_address` | Where this request came from. Empty for the server itself |

`PUT /api/v1/postgres/access` takes `{"open": true, "address": "203.0.113.7", "sources": ["198.51.100.4", "10.0.0.0/8"], "owner_password": "..."}` or `{"open": false}`. `sources` are 1 to 32 IP addresses or networks; every address is `0.0.0.0/0` and `::/0`. A network shorter than `/8` (IPv6: `/16`) lets in so many that the console and the audit log call it every address too. The answers list the widest networks first and single addresses last. Opening, and changing who may connect, needs the owner password; closing does not. It answers `202` with `access.applying` true, because PostgreSQL and PgBouncer restart. Ask the GET again until `applying` is false. No API key can call it.

| Status | Code | When |
|---|---|---|
| 400 | `validation_error` | `open` missing; `address` not a host name or an IP address that others can use (loopback, link-local, multicast and broadcast addresses and `localhost.localdomain` are none); `sources` empty, too many or not addresses. `fields` names the field |
| 403 | `reauth_required` | The owner password is wrong |
| 409 | `conflict` | `available` is false |
| 409 | `operation_in_progress` | The change before is still being made. That holds for at most four minutes, and not when its request file cannot be read or is dated in the future: closing must stay possible |
| 503 | `dependency_unavailable` | The state cannot be read or the request not be written. Nothing was changed |

Audit: `postgres.access`. The target says what was asked for: `closed`, `open to 10.0.0.0/8 and 2 more` (the widest network first), or `open to every address`. The metadata holds `address` and `sources`. A request is recorded as `started` and then once as `success` or `failure`, whenever the job answers, also after a restart of Redgres. When four minutes are over, or another request took its place, and nobody knows how it ended, `no_answer` stands in between. A wrong owner password is a `failure` without `started`. When Redgres closes access by itself, the actor is `redgres`, the target `closed by Redgres itself`, the metadata holds `reason`, and the request ID is the one of the request that this ends.

**GET `/api/v1/postgres/security`** requires a session cookie and the `postgres.read` capability, and does not require CSRF. There are no query parameters. The path is exact. Other methods are `405` `method_not_allowed`. Missing session is `401` `unauthorized` with no `summary`, `databases`, `connections`, `saved_credential`, or `truncated` keys. Nil adapter or catalog/query failure is `503` `dependency_unavailable` (same operator copy as other PostgreSQL GETs) and is never a `200` with empty arrays. Responses are `Cache-Control: no-store`. This GET is not a mutation and does not write an audit event. Responses never include passwords, URLs, hashes, role OIDs, raw `datacl`, SQL, `err.Error()`, `connection_limit`, `size`, `size_bytes`, `has_saved_password`, `can_rotate`, or URL templates. `summary.missing_password_count` is present only when the vault existence query succeeded (see below).

This cluster view is a documented delta from `GET /api/v1/postgres/databases`: it lists **all** databases except the templates of the server, including `postgres` and `database_console_vault`, so PUBLIC CONNECT on protected targets is visible. Templates of a superuser and protected templates are omitted; one that a project owner marked as a template is listed. `protected` is `true` when the row is not `policy.Manageable` (same policy as list/details, including configured deny-lists and the admin database/role). List/details still omit those names (`404`).

**Vault existence (PG-005/PG-012).** Capability stays `postgres.read` (not `postgres.credentials`). No decrypt, `REDGRES_LEGACY_VAULT_SECRET_FILE`, `ensure_vault` DDL, URL templates, or `internal/secrets` on the request path. SQL is `SELECT role_name FROM public.project_credentials WHERE role_name = ANY($1)` (or parameterized `IN` of unique owners, capped by the existing 500-database list) after `connectTarget` to `database_console_vault`. The query must not mention `encrypted_password` or `updated_at`.

GET `/api/v1/postgres/databases/{db}` `saved_credential` is always present on 200:

| `status` | `reason` | Meaning |
|---|---|---|
| `present` | `""` | Vault query succeeded; owner is in the returned `role_name` set |
| `missing` | `""` | Vault query succeeded; owner is not in the set |
| `not_available` | `vault_unavailable` | Vault DB missing, table missing, CONNECT/query denied, or timeout. **200 still**, not 503 |

Never `vault_not_implemented`. Never ciphertext, `updated_at`, role lists, or passwords.

GET `/api/v1/postgres/security` cluster `saved_credential` is vault-query health, not a password:

| `status` | `reason` | Meaning |
|---|---|---|
| `ok` | `""` | Existence query succeeded |
| `not_available` | `vault_unavailable` | Same failure class; **200** with existing `databases`/`connections` |

Catalog List or connection-group failure remains **503**. `summary.missing_password_count` is a JSON number (including `0`) only when cluster status is `ok`; **omit** the key when `vault_unavailable`. Count is **pre-cap**, over the same `databases` array already returned, without `protected` rows: nobody saves a password for `postgres` or `database_console_vault` here. Missing means the row’s `owner` is not in the returned role_name set.

The list includes `database_console_vault`, and there is no `has_saved_password` field.

How the states are worded: [UX.md, Words for states](UX.md#words-for-states).

**GET `/api/v1/postgres/databases/{db}/connection` (PG-004/PG-005).** Session cookie and `postgres.read` (not `postgres.credentials`). No CSRF. No query parameters. Other methods on `/connection` (no `/reveal`) are `405` `method_not_allowed`. This GET is not a mutation, does not decrypt, and does not write an audit event. Responses are `Cache-Control: no-store`.

Capability and manageability match details: invalid identifier is `400` `validation_error` with no catalog/vault call; protected, superuser-owned template, `datallowconn=false`, and missing names are `404` `not_found` (same operator copy as details); nil adapter or catalog lookup failure is `503` `dependency_unavailable` (“PostgreSQL is unavailable”). Vault connect/query failure is **200** with `saved_credential.status` `not_available` and `reason` `vault_unavailable`, not 503. Missing session is `401` `unauthorized` with no `database`, `owner`, `saved_credential`, or `masked_*` keys.

`saved_credential` is the same existence result as details (`present` / `missing` / `not_available`). SQL stays `SELECT role_name FROM public.project_credentials WHERE role_name = ANY($1)` after `connectTarget` to `database_console_vault`. No `encrypted_password`, `updated_at`, decrypt, `internal/secrets`, or `REDGRES_LEGACY_VAULT_SECRET_FILE`.

Always on **200:** `database`, `owner`, `saved_credential` `{status, reason}`, `request_id`.

With `saved_credential.status` `present` the answer also has `masked_direct_url`, `masked_pooled_url` with [`pooled_unsafe_for`](#pooled-unsafe-for) (both only with PgBouncer) and `reach`; otherwise these keys are **omitted**. The mask token `********` appears only inside a URL. Project URLs hardcode `sslmode=require` and do not copy `REDGRES_POSTGRES_SSLMODE`. No `sslrootcert` query parameter.

<a id="connection-addresses"></a>**What a URL names** ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)), the first that applies:

1. `REDGRES_POSTGRES_PUBLIC_HOST` with `REDGRES_POSTGRES_DIRECT_PORT` (or, without it, `REDGRES_POSTGRES_PORT`) and `REDGRES_POSTGRES_POOLED_PORT`.
2. While PostgreSQL is open to other computers: the host name of the database once its certificate is in place, otherwise the address that the owner confirmed.
3. `REDGRES_POSTGRES_HOST` and `REDGRES_POSTGRES_PORT`, where Redgres itself reaches PostgreSQL. On an installed server that is `127.0.0.1`.

`reach` is `server` when the host is a loopback address, so that the URL works for programs on this server only, and `network` otherwise. The administrator's user and password are never part of a URL.

URL shape: `postgresql://{enc_owner}:********@{JoinHostPort(host,port)}/{enc_database}?sslmode=require`. Percent-encode **owner** and **database** so the only unescaped bytes are RFC 3986 unreserved (`ALPHA / DIGIT / "-" / "." / "_" / "~"`). Space → `%20` (not `+`). Do not use `url.QueryEscape`. Do not use `url.PathEscape` (it leaves `:` unescaped; `app/user:name` must become `app%2Fuser%3Aname`). Host uses `net.JoinHostPort` (IPv6 brackets). The password slot is the literal eight asterisks. The builder takes no password argument on this GET path.

**200 present:**

```json
{
  "database": "project_a",
  "owner": "project_a_role",
  "saved_credential": { "status": "present", "reason": "" },
  "masked_direct_url": "postgresql://project_a_role:********@db.example.com:5432/project_a?sslmode=require",
  "masked_pooled_url": "postgresql://project_a_role:********@db.example.com:6432/project_a?sslmode=require",
  "pooled_unsafe_for": ["php_pdo", "go_lib_pq", "python_pg8000"],
  "reach": "network",
  "request_id": "<opaque>"
}
```

**200 missing / not_available:** no URL and no `reach`; `saved_credential` as on details.

How the URLs are shown and copied: [UX.md, Connection URLs](UX.md#connection-urls).

**POST `/api/v1/postgres/databases/{db}/connection/reveal` (PG-005).** Session cookie, `postgres.credentials` (not `postgres.read`), and CSRF (`requireMutation`). Other methods on `/reveal` are `405` `method_not_allowed`. POST `/connection` (no `/reveal`) stays `405`. There is no feature flag. There is no `POST /api/v1/auth/reauth` and no typed username confirmation (AUTH-006 does not apply). Empty body: do not decode a password; extra JSON is ignored and is never treated as `owner_password`. Path validation matches GET connection (`decodePathIdentifier`). Responses are `Cache-Control: no-store`.

**Check order:**

1. Middleware: session, `postgres.credentials`, CSRF.
2. Path database parse. Invalid → `400` `validation_error`, no catalog, no vault, raw param not echoed.
3. `Service.Reveal`: manageability matches GET connection (protected/superuser-owned template/`datallowconn=false`/missing → `404` `not_found`, same operator copy as details; nil adapter → `503` `dependency_unavailable`). Empty owner → `404` `not_found`. Then SELECT ciphertext for that owner. Missing vault row → `404` `not_found`, **no decrypt**. Vault DB/table/CONNECT/timeout → `503` `dependency_unavailable` (no `ensure_vault` DDL; this is not GET’s 200 `not_available`). Secret file unset/unreadable/empty, or derived key missing → `503`. Invalid/wrong-key/tampered token or empty plaintext after decrypt → `503` `dependency_unavailable`. Operator copy is “PostgreSQL is unavailable”, or the reason when PostgreSQL gave one (**When PostgreSQL refuses**, below); never echo path, env var value, secret, token, ciphertext, or plaintext. Never `err.Error()`.
4. **Does it still work?** Redgres signs in to the database as the owner with this password, over its own direct connection, and closes at once. The console may not read `pg_authid`, so nothing else can tell.
   - PostgreSQL takes it → go on. A limit of connections, a missing CONNECT right or a role that may not sign in counts as taken as well, because PostgreSQL looks at them after the password.
   - PostgreSQL refuses it (`28P01`) → the vault is read again, because a rotation may just have ended. The same row again → `409` `conflict`, no password, copy **The password that Redgres saved for {owner} is no longer the one that PostgreSQL has, so it is not shown. Rotate the password to get one that works.** For a user that was made by hand the end is **Redgres has no rights on this user, so it cannot set a new one.** PostgreSQL gives the same answer to a role past its `VALID UNTIL`, which a new password does not change. Then the copy is **PostgreSQL refuses every password of {owner}, because the date that was set as its end (VALID UNTIL) has passed. A new password does not change the date, so set another one in psql.**
   - Nobody can tell, because PostgreSQL is full, `pg_hba.conf` refuses the console or lets everybody in without a password → the password is shown with `credential.unchecked: true`.
5. Success audit `postgres.credential.reveal` with metadata `database` and `owner` only (never password, URL, token, ciphertext). Then `200`. Audit insert fail after decrypt → `503`, **do not** return the credential (fail-closed), and name the storage of the console, not PostgreSQL.

**Config:** `REDGRES_LEGACY_VAULT_SECRET_FILE` is an optional path on `config.Config`. It is **not** part of `PostgresConfigured` / `postgresAnySet`. When set, fail-closed file rules match `REDGRES_POSTGRES_PASSWORD_FILE` (`TrimRight` `\r\n`; production rejects group/world-readable source files; empty rejected; errors name `REDGRES_LEGACY_VAULT_SECRET_FILE` and never echo contents). The only group-readable exception is systemd's exact `root:root 0440` runtime credential at `$CREDENTIALS_DIRECTORY/legacy-vault-secret` under `/run/credentials`; ordinary `0440`/`0640` files remain rejected. `postgresadmin.Open` reads the file when PostgreSQL is configured and the path is non-empty, calls `secrets.DeriveVaultKey`, wipes the raw secret, and stores **only the derived Fernet key** on the service (not on `httpapi.Server`). Unset file → Open succeeds; Reveal `503`. Production `serve` starts without the vault secret file.

**SQL:** `SELECT encrypted_password FROM public.project_credentials WHERE role_name = $1` after `connectTarget` to `database_console_vault`. No `updated_at`. No `ensure_vault`. Decrypt with existing `secrets.Decrypt` (no TTL, no new Go module, no Encrypt API). GET `/connection`, details, and security still use existence-only `SavedRoleNames` and must not select ciphertext.

**URLs:** percent-encoded like the masked ones, with `sslmode=require`; what they name is under [connection addresses](#connection-addresses). No Redis `urls.primary`.

Success `200`:

```json
{
  "resource": { "type": "postgres_database", "name": "project_a" },
  "credential": {
    "username": "project_a_role",
    "password": "<plaintext>",
    "one_time": false,
    "urls": {
      "direct": "postgresql://project_a_role:<enc>@db.example.com:5432/project_a?sslmode=require",
      "pooled": "postgresql://project_a_role:<enc>@db.example.com:6432/project_a?sslmode=require",
      "pooled_unsafe_for": ["php_pdo", "go_lib_pq", "python_pg8000"],
      "reach": "network"
    }
  },
  "request_id": "<32 lowercase hex>"
}
```

Always on 200: `resource`, `credential.username` (= owner), `credential.password`, `credential.one_time` JSON `false`, `request_id`. `credential.unchecked` is there only as `true` (step 4). `urls` holds `direct`, `pooled` with `pooled_unsafe_for` (both only with PgBouncer) and `reach`.

<a id="pooled-unsafe-for"></a>**`pooled_unsafe_for`** stands beside every pooled URL (GET connection, reveal, rotate, create). It names the drivers that, as they are, lose rows or mix up answers behind PgBouncer, often without an error ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)). The words stay the same; a new one can come.

| Word | Programs | What they need at the pooled address |
|---|---|---|
| `php_pdo` | PHP with PDO, so Laravel too, when PHP is older than 8.4 or its libpq older than 17 | `PDO::ATTR_EMULATE_PREPARES` on; in Laravel `PDO::PGSQL_ATTR_DISABLE_PREPARES` (`Pdo\Pgsql::ATTR_DISABLE_PREPARES` from PHP 8.5 on) |
| `go_lib_pq` | Go with `lib/pq`, such as Gitea | `binary_parameters=yes` in the URL |
| `python_pg8000` | Python with `pg8000` | There is no setting. It needs the direct URL |

A program whose settings nobody can change gets the direct URL. The descriptions of the MCP tools say the same.

Reveal in the interface: [UX.md, Reveal and rotate](UX.md#reveal-and-rotate) and [Credential tickets](UX.md#credential-tickets).

**POST `/api/v1/postgres/databases/{db}/credentials/rotate` (PG-006).** Session cookie, `postgres.credentials` (not `postgres.read`, not `postgres.provision`, not `postgres.destructive`), and CSRF (`requireMutation`).

GET/PUT/PATCH/DELETE on this path are `405` `method_not_allowed`. There is no `POST /api/v1/postgres/databases/{db}/rotate` alias. `POST /api/v1/postgres/databases/{db}` (no suffix) stays `405`. There is no feature flag. There is no `POST /api/v1/auth/reauth` and no `owner_password` (AUTH-006 does not apply). Handler timeout is **45s**. Responses are `Cache-Control: no-store`. Path validation matches GET connection (`decodePathIdentifier`).

**Body** (`DisallowUnknownFields`). Only:

```json
{ "confirmation": "project_a" }
```

`confirmation` must equal the decoded path `{db}` exactly. Mismatch or empty → `400` `validation_error` with `fields.confirmation`, copy **Type the database name exactly to confirm rotation**. No catalog, no ALTER. Unknown fields (`password`, `owner_password`, `role_password`) → `400` `validation_error` (`Unknown field`), no ALTER. Client password is never accepted.

**Check order:**

1. Middleware: session, `postgres.credentials`, CSRF.
2. JSON decode. Invalid JSON / unknown field → `400`, no ALTER.
3. Confirmation match. Mismatch/empty → `400` as above.
4. Nil adapter / PostgreSQL not configured → `503` `dependency_unavailable`. Failure audit if names are valid.
5. Catalog lookup (re-read immediately before mutation). Protected, superuser-owned template, `datallowconn=false`, missing name, or empty owner → `404` `not_found` (same operator copy as details/reveal). Superuser owner, non-login owner, `OwnerDenied`, or `pg_*` on a looked-up database → `403` `protected_resource`, message **This PostgreSQL name is protected**. Eligibility is the PG-012 formula: owner ≠ `""` && `policy.Manageable` && `rolcanlogin` && `!rolsuper`. Vault `present` / `missing` / `not_available` does **not** gate rotate (upsert INSERT is allowed when the row is missing). A user that was made by hand → `409` `conflict`, copy **The user {owner} was made by hand, and Redgres has no rights on it. The page of the database shows the command that hands it over.**
6. Missing/unreadable vault key (`Open` stored none) → **503 before ALTER**.
7. Generate password with existing `postgresadmin.GeneratePassword()` (24-byte `crypto/rand` + `RawURLEncoding`). Encrypt in memory with `secrets.Encrypt`.
8. In-process **per-owner TryLock**. Fail → `409` `operation_in_progress`, copy **A password rotation is already in progress for this role.** No second ALTER. The lock is request-scoped process memory (no SQLite `operations` row). A drop, truncate, create, or duplicate on the same database or role also returns `409` `operation_in_progress`.
9. A role past its `VALID UNTIL` → `409` `conflict` with the copy of reveal, and nothing is changed: PostgreSQL would refuse the new password as well. Then **one transaction in `database_console_vault`**: the parameterized vault upsert, then `ALTER ROLE {owner} WITH PASSWORD {literal}` (`QuoteIdentifier` + existing `quoteStringLiteral`). A role belongs to the whole server, so both can be changed from there, and both change or neither does, whatever stops the console or PostgreSQL in between ([ADR-004](decisions/ADR-004-fernet-vault-compatibility.md#addition-of-2026-12-30-one-transaction-and-a-check)). `ALTER ROLE` changes the password and nothing else: up to 1.5.1 it also set the connection limit back to 20. Do not `ensure_vault`.
10. Any failure of that transaction → **503** `dependency_unavailable`, copy **PostgreSQL did not save a new password, so nothing was changed. Try again.**, or the reason when PostgreSQL gave one. When the answer to `COMMIT` was lost, Redgres asks `pg_xact_status` for up to 10 seconds. If that brings nothing either → **503** `outcome_unknown`, copy **PostgreSQL did not answer in time, so the password may have been changed. Reveal it to see the one that works.**, and the audit outcome `no_answer`. **Do not return the credential.** Up to 1.6.2 the two steps were apart, and a console that stopped between them left the old password in the vault.
11. Success audit then **200**. Audit-fail after cluster+vault success → **503** fail-closed, **do not** return the credential, copy **The password was changed. The new password is saved, but not shown, because Redgres could not write its audit log. Most often the disk is full: make room, then use Reveal.**

```sql
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (role_name)
DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()
```

```sql
ALTER ROLE {owner} WITH PASSWORD {literal}
```

Create INSERT stays **without** `ON CONFLICT`. **No `ensure_vault` DDL.** Never `CREATE DATABASE database_console_vault`. Identifiers via `QuoteIdentifier`. Password is interpolated only after PostgreSQL string-literal quoting (wrap in `'…'`, `'` → `''`). Never concatenate unquoted identifiers or password. Never `err.Error()`. Never echo password, token, ciphertext, SQL, or env contents.

**Audit:** success `postgres.credential.rotate` with metadata `database` and `owner` only.

Success **200** (not 201; same envelope as create/reveal; `one_time` JSON **false** because the password is vaulted):

```json
{
  "resource": { "type": "postgres_database", "name": "project_a" },
  "credential": {
    "username": "app_project_a",
    "password": "<plaintext>",
    "one_time": false,
    "urls": {
      "direct": "postgresql://app_project_a:<enc>@db.example.com:5432/project_a?sslmode=require",
      "pooled": "postgresql://app_project_a:<enc>@db.example.com:6432/project_a?sslmode=require",
      "pooled_unsafe_for": ["php_pdo", "go_lib_pq", "python_pg8000"],
      "reach": "network"
    }
  },
  "request_id": "<32 lowercase hex>"
}
```

Always on 200: `resource`, `credential.username` (= owner), `credential.password`, `credential.one_time` JSON `false`, `request_id`. `urls` as on reveal. No `warning` field (the warning is UI). No Redis `urls.primary`.

Rotate in the interface: [UX.md, Reveal and rotate](UX.md#reveal-and-rotate).

**PUT `/api/v1/postgres/databases/{db}/connection-limit` (PG-017).** Session cookie, `postgres.provision` and CSRF (`requireMutation`). No owner password, as for create and rotate. Body `{"connection_limit": 40}`, or `null` for no limit; a missing field is `400`, so that nobody removes a limit by mistake. A number has to be from 2 to 500, else `400` with `fields.connection_limit`: Redgres itself signs in as the user to show rows, so one connection has to be left for the application. It changes the limit of the **user** (`ALTER ROLE {owner} CONNECTION LIMIT {n}`, `-1` for none), so it counts for every database of that user. Open connections stay. Refusals and locks are those of rotate. `200` answers `{"database":"shop","owner":"app_shop","connection_limit":40,"request_id":"…"}`. Audit: `postgres.role.limit` with `database`, `owner` and `limit` (a number or `none`).

`GET /api/v1/postgres/databases/{db}` has `connection_limit` (`null` for none) and `owner_connections`, the client connections that the user holds now over all its databases. It also has `managed` as in the list, and `can_take_over`: the user was made by hand, and neither it nor a role it belongs to has a right of an administrator, so the one `GRANT` that the page shows is enough for Redgres to manage it.

**When PostgreSQL refuses.** An error of the connection keeps its reason on every route of PostgreSQL: `503` `dependency_unavailable` with **All 100 connections of PostgreSQL are in use. Stop a program that holds too many, then try again.** (or that those of the user or of the database are), **PostgreSQL is starting or stopping. Try again in a moment.**, **This database is closed to Redgres.** where only that database refuses, or that PostgreSQL refused the password or the rights of Redgres. Only when nobody answers it is **PostgreSQL is unavailable**.

**POST `/api/v1/postgres/databases/{db}/duplicate` (PG-010).** Session cookie, `postgres.provision` (not `postgres.read`, not `postgres.credentials`, not `postgres.destructive`), and CSRF (`requireMutation`).

GET/PUT/PATCH/DELETE on this path are `405` `method_not_allowed`. `POST /api/v1/postgres/databases/{db}` (no suffix) stays `405`. There is no feature flag. There is no `POST /api/v1/auth/reauth` and no `owner_password` (AUTH-006 does not apply). Handler timeout is **20s** for validate + `InsertQueued` only. Worker bound is `operations.MaxRuntime` (15m). Responses are `Cache-Control: no-store`. Path `{db}` is the **source** (`decodePathIdentifier`). The answer is **202 after InsertQueued**. It never waits for `CREATE DATABASE … TEMPLATE` and never returns a credential. `GET /api/v1/operations/{id}` is the poll contract. After `succeeded`, the operator uses existing Reveal. `cmd/redgres` wires Open → Reconcile(live Probe, Compensator) → 1s `ListQueued` poller.

**Body** (`DisallowUnknownFields`). Only:

```json
{ "database": "project_a_copy", "owner": "app_project_a_copy" }
```

`database` is the **new** name. `owner` is the **new** unique project role. No client password. No `create_owner_role`. No `confirmation`. Unknown fields (`new_owner_password`, `create_owner_role`, `password`, `confirmation`, `owner_password`) → `400` `validation_error` (`Unknown field`), no DDL.

**Check order:**

1. Middleware: session, `postgres.provision`, CSRF.
2. Path `{db}` decode. Invalid identifier → `400` `validation_error`, no catalog.
3. JSON decode. Invalid JSON / unknown field → `400`, no DDL.
4. Validate new `database` and `owner` with existing `ValidateIdentifier`. Invalid → `400` with `fields.database` and/or `fields.owner`. Copy: **Invalid database name** / **Invalid role name.**
5. Source equals new `database` → `400` `validation_error` with `fields.database`, copy **The copy must use a new database name.** No catalog mutation.
6. Protected **new** names (`Policy.NewDatabaseDenied` / `NewOwnerDenied`, also in capitals) → `403` `protected_resource`, **This PostgreSQL name is protected**, no DDL.
7. Nil adapter / PostgreSQL not configured → `503` `dependency_unavailable`. Failure audit if names are valid.
8. Missing/unreadable vault key (`Open` stored none) → **503 before any DDL**.
9. `Service.Duplicate`: source lookup like details. Protected, superuser-owned template, `datallowconn=false`, missing name, or empty owner → `404` `not_found` (same operator copy as details). Source owner superuser, non-login, or `OwnerDenied` → `403` `protected_resource`. New owner equals source owner → `400` `validation_error` with `fields.owner`, copy **Choose a different project user than the source database owner.** New database or role already exists → `409` `conflict` with the same fields/messages as create. Existing vault `role_name` for the new owner (existence only, **no decrypt**) → `409` `conflict` with `fields.owner` **before enqueue**. Vault unreachability (`SavedRoleNames` error / connect to `database_console_vault`; **no ciphertext**; **no `ensure_vault`**) → **503 before enqueue**.
10. SQLite `operation_locks` in the same `InsertQueued` transaction: `postgres.database/<source>`, `postgres.database/<new>`, `postgres.role/<new_owner>`. Unique violation → `409` `operation_in_progress`, copy **A database duplicate is already in progress.** No second TEMPLATE clone. HTTP does not wait for DDL. `writePostgresError` must not reuse the rotate 409 sentence for this error. `Service.EnqueueDuplicate` inserts them under the same in-process mutex every other mutation takes, so neither side can start between the other's check and its lock.
11. Snapshot source `pg_get_userbyid(datdba)` and `COALESCE(datacl::text, '')`.
12. `CREATE ROLE`, `COMMENT ON ROLE … IS 'redgres duplicate <operation id>'` and the encrypted parameterized vault **INSERT** (create SQL; **no** `ON CONFLICT`; **no** `ensure_vault`) in one transaction in the vault, using the same role SQL as create (`GeneratePassword`, `CONNECTION LIMIT 20`, `QuoteIdentifier` + `quoteStringLiteral`). `GRANT {owner} TO {admin} WITH INHERIT TRUE, SET TRUE` when `cfg.PostgresUser` is not `postgres` and is not the new role.
13. `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid() AND backend_type = 'client backend'` — **source `datname` only**, parameterized.
14. `CREATE DATABASE {new} TEMPLATE {source} OWNER {new_owner} CONNECTION LIMIT 0` (quoted identifiers; simple-protocol `Exec`; **not** inside a transaction). Official PostgreSQL 17, 18 and 19: `CREATE DATABASE` cannot be executed inside a transaction block; no other sessions may be connected to the template database while it is copied ([CREATE DATABASE](https://www.postgresql.org/docs/17/sql-createdatabase.html), [18](https://www.postgresql.org/docs/18/sql-createdatabase.html), [19](https://www.postgresql.org/docs/19/sql-createdatabase.html)). When a program comes back between steps 13 and 14, or a session stays that the console may not end (a backup, psql or pgAdmin as administrator, a user made by hand), PostgreSQL refuses (SQLSTATE 55006): the new role is removed, and the operation fails with **The original is still in use, so nothing was copied. An application came back, a backup is running, or somebody has it open in psql or pgAdmin. End that, then try again.**
15. `REVOKE CONNECT ON DATABASE {new} FROM PUBLIC`, `GRANT CONNECT ON DATABASE {new} TO {new_owner}` and `ALTER DATABASE {new} CONNECTION LIMIT -1` in one transaction, on the **new** database only. Until then nobody but a superuser gets in, whatever stops the console, as with a new database.
16. Assert source fingerprint unchanged. Mismatch → compensate (clone + new role + vault row only) then `503` `dependency_unavailable`, copy **The source database ownership or CONNECT ACL changed during duplicate. The clone was rolled back.** Never drop or terminate the source as cleanup.
17. Phase `transferring_ownership`. Per-object `ALTER … OWNER TO` on the **clone only**. Never `REASSIGN OWNED` (official PostgreSQL: that command also reassigns **shared** objects including databases and tablespaces — [REASSIGN OWNED](https://www.postgresql.org/docs/17/sql-reassign-owned.html)). Never `SET ROLE` to the old owner. Skip protected / `OwnerDenied` / `pg_*` / **superuser** current owners, objects whose own catalog row has direct extension membership (`pg_depend.deptype = 'e'`), and `SECURITY DEFINER` routines; objects matched by those predicates retain their cloned owner and ACL (`SECURITY DEFINER` executes as its owner: [17](https://www.postgresql.org/docs/17/sql-alterfunction.html), [18](https://www.postgresql.org/docs/18/sql-alterfunction.html)). The current SQL does **not** prove that subsidiary/internal extension objects lacking their own direct `deptype = 'e'` row are skipped; that behavior requires live PostgreSQL 17/18 evidence. Sequences linked to a column (serial, identity) and indexes are not altered on their own: they follow `ALTER TABLE … OWNER`, and PostgreSQL rejects changing a linked sequence. Schemas, tables, partitions, views, materialized views, foreign tables, unlinked sequences, types, domains, routines, aggregates, collations, conversions, operators, statistics objects, text search configurations and dictionaries, publications, and large objects are transferred. Extensions themselves (PostgreSQL has no `ALTER EXTENSION … OWNER`), default privileges, foreign servers, user mappings, event triggers, and operator classes keep the source owner; while such a copy exists, PostgreSQL refuses to drop the source's role. Do not issue blanket `GRANT ALL` or `ALTER DEFAULT PRIVILEGES`: transferred objects obtain the new owner through PostgreSQL ownership semantics ([17](https://www.postgresql.org/docs/17/ddl-priv.html), [18](https://www.postgresql.org/docs/18/ddl-priv.html)), while objects actually skipped by the predicates and source default ACLs are preserved. If an unowned old role must be inherited to execute `ALTER … OWNER`, use PostgreSQL 17/18 `pg_has_role(..., 'MEMBER'|'USAGE')` ([17](https://www.postgresql.org/docs/17/functions-info.html), [18](https://www.postgresql.org/docs/18/functions-info.html)), grant only temporary `INHERIT TRUE, SET FALSE` membership inside the clone-transfer transaction, and revoke it before commit. PostgreSQL refuses that for an owner that was made by hand: the copy is removed, and the operation fails with `conflict` and **A part of this database belongs to the user {role}, on which Redgres has no rights, so nothing was copied. The documentation has the command for that: Give everything in a database to its user.** Otherwise preserve usable pre-existing membership and fail closed rather than rewrite non-inheriting membership. Catalog schema/relation/type/routine names are quoted with `pgx.Identifier.Sanitize` **without** the HTTP `ValidateIdentifier` allow-list; empty and NUL fail closed (compensate clone/role/vault). Do not `continue` past an unquotable catalog name. HTTP path/body names stay on `ValidateIdentifier` + `QuoteIdentifier`. Catalog-derived `pg_get_function_identity_arguments` may be interpolated; user input must not.
18. Assert source fingerprint again (same mismatch handling as step 16).
19. Phase `vaulting`, stored as the last step, so it proves that everything before it finished. The name is from before 1.6.3, when the vault row was written here.
20. HTTP returns **202** after enqueue, with the audit event `postgres.database.duplicate` `started`. Its end, `success`, `failure` or `no_answer`, is written in the same SQLite transaction that ends the operation.

```sql
SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid() AND backend_type = 'client backend'
```

```sql
CREATE DATABASE {new} TEMPLATE {source} OWNER {new_owner} CONNECTION LIMIT 0
```

```sql
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at)
VALUES ($1, $2, now())
```

Create INSERT stays **without** `ON CONFLICT`. Rotate upsert is unchanged. Identifiers via `QuoteIdentifier`. Never concatenate unquoted identifiers or password. Never `err.Error()`. Never echo password, token, ciphertext, SQL, or env contents.

**Compensation:** only what this operation provably created. The role must carry this operation's comment, which then also proves the vault row; the clone must be owned by that role. Drop the leftover **clone** first (never the source), then the vault row, then the role if it owns **zero** databases. Same-named objects of another origin and a vault-only row are left untouched. A failure before `CREATE ROLE` ends as `failed` without compensation. Reuse create’s terminate+`DROP DATABASE IF EXISTS` **on the clone name only**. **Never** drop, alter, or `pg_terminate_backend` the source as cleanup.

**Audit:** `postgres.database.duplicate` with metadata `database` (new name), `owner` (new role), `source` (path `{db}`), and `operation_id` (32 lowercase hex). `started` is written together with the operation, so that none is without it, and exactly one end with the same request ID, actor and address. `no_answer` stands for `indeterminate`; `success` or `failure` can still follow. Up to 1.6.2 only a success was written.

Success **202** (no credential; poll GET `/api/v1/operations/{id}`):

```json
{
  "operation": {
    "id": "0123456789abcdef0123456789abcdef",
    "status": "queued"
  },
  "request_id": "fedcba9876543210fedcba9876543210"
}
```

Always on 202: `operation.id` (32 lowercase hex from `operations.NewID()`), `operation.status` `queued`, `request_id`. Never `credential`, `password`, or URL fields. Persist intended `result` `{database,owner,source}` at `queued`; GET omits `result` until `succeeded`. After `succeeded`, the operator uses existing Reveal.

Progress and result in the interface: [UX.md, Duplicate](UX.md#duplicate).

**POST `/api/v1/postgres/databases` (PG-003).** Session cookie, `postgres.provision` (not `postgres.read`, not `postgres.credentials`, not `postgres.destructive`), and CSRF (`requireMutation`).

PUT/PATCH/DELETE on the collection are `405` `method_not_allowed`. POST `/api/v1/postgres/databases/{db}` (no suffix) stays `405`. There is no feature flag. There is no `POST /api/v1/auth/reauth` and no `owner_password` (AUTH-006 does not apply). Handler timeout is **45s**. Compensation always uses its own **detached** 30s bound. Responses are `Cache-Control: no-store`.

**Body** (`DisallowUnknownFields`). Only:

```json
{ "database": "project_a", "owner": "app_project_a" }
```

No client password. No `create_role`. No `role_password`. Unknown fields (`role_password`, `create_role`, `password`) → `400` `validation_error` (`Unknown field`), no DDL.

**Check order:**

1. Middleware: session, `postgres.provision`, CSRF.
2. JSON decode. Invalid JSON / unknown field → `400`, no DDL.
3. Validate `database` and `owner` with existing `ValidateIdentifier` (`^[A-Za-z_][A-Za-z0-9_]*$`, max 63). Invalid → `400` `validation_error` with `fields.database` and/or `fields.owner`. Copy: **Invalid database name** / **Invalid role name.** Raw values not echoed.
4. Protected database or role (`Policy.NewDatabaseDenied` / `NewOwnerDenied`, including `pg_*` prefix, admin DB/user, `database_console_vault`, templates as database names; also in capitals, because PostgreSQL reads `Postgres` without quotes as `postgres`) → `403` `protected_resource`, message **This PostgreSQL name is protected**, no DDL.
5. Nil adapter / PostgreSQL not configured → `503` `dependency_unavailable`. Failure audit if names are valid.
6. Missing/unreadable vault key (`Open` stored none) → **503 before any DDL**.
7. `Service.Create`: lock database and role name (`409` `operation_in_progress`); existence checks; `secrets.Encrypt`; `CREATE ROLE`, `COMMENT ON ROLE … IS 'redgres create <id>'` and the parameterized vault INSERT in one transaction in the vault; `GRANT` SET if needed; `CREATE DATABASE`; revoke/grant CONNECT; success audit; **201**. So a role of Redgres never exists without its saved password, whatever stops the console, and no other project gets into a database that is half made.
8. Any failure after `CREATE ROLE` → compensate, then typed error. Never `err.Error()`. Operator copy for dependency failure is the “PostgreSQL is unavailable” family; never echo password, token, ciphertext, SQL, or env contents.

**Role/database SQL** (no PgBouncer role). Identifiers via `QuoteIdentifier` (`pgx.Identifier.Sanitize`). Password is interpolated only after PostgreSQL string-literal quoting (wrap in `'…'`, `'` → `''`). Never concatenate unquoted identifiers or password. `CREATE DATABASE` is not run inside a transaction (PostgreSQL forbids it); use `Acquire` + `Exec` (simple protocol if the extended protocol cannot run this DDL).

```sql
CREATE ROLE {owner} LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION CONNECTION LIMIT 20 PASSWORD {literal}
```

Then `CREATE DATABASE {db} OWNER {owner} CONNECTION LIMIT 0`, and in one transaction `REVOKE CONNECT ON DATABASE {db} FROM PUBLIC`, `GRANT CONNECT ON DATABASE {db} TO {owner}`, `ALTER DATABASE {db} CONNECTION LIMIT -1`. PostgreSQL lets every role into a new database, and the limit keeps them out until that is taken away. When the console was killed in between, the next one does the transaction as soon as PostgreSQL answers, and every 30 seconds after that (`Service.FinishCreates`): for a database with the limit 0, whose rights nobody has touched and whose owner has the comment of a creation and no other database. So one that you make by hand for such a user, closed until it is filled, stays closed. It writes the same audit event, with the actor `redgres`. Until then the database is in the list and can be deleted. An older version, after going back in that moment, lists and deletes it as well, but does not open it. Run the three statements by hand then, in this order: the last one alone would let every project in. The connection limit of the role is the constant **20**. Do not add `REDGRES_POSTGRES_CONNECTION_LIMIT`.

`GRANT {owner} TO {admin} WITH INHERIT TRUE, SET TRUE` only when `cfg.PostgresUser` is not `postgres` and is not the new role. On GRANT failure after `CREATE ROLE`, drop that role.

Password: 24-byte `crypto/rand` then `base64.RawURLEncoding` (`postgresadmin.GeneratePassword`).

**Encrypt / vault.** `secrets.Encrypt` is the Fernet inverse of `Decrypt` (no TTL). **No request-time `ensure_vault` DDL.** The root fresh installer initializes the vault before application startup; this endpoint never creates `database_console_vault`. Missing vault DB/table/CONNECT → **503**, and nothing was created.

```sql
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at)
VALUES ($1, $2, now())
```

No `ON CONFLICT` (that is rotate). Unique violation → **409**.

**Compensation** (only resources this call created):

1. The role must carry this call's comment; otherwise nothing is removed.
2. If the database exists **and** that role owns it: `pg_terminate_backend` for its client sessions; `DROP DATABASE IF EXISTS` quoted name.
3. If the role owns **0** databases and is not `OwnerDenied`: `DELETE FROM public.project_credentials WHERE role_name = $1`, then `DROP ROLE IF EXISTS`.
4. Never drop pre-existing databases/roles. Never drop `postgres` / templates / vault DB.

A lost reply is not guessed at: for transactions Redgres asks `pg_xact_status`, and for `CREATE`/`DROP DATABASE` it waits until the server process is done and inspects the result.

**409 `conflict`:** existing database → message **A PostgreSQL database with this name already exists**, `fields.database`. Existing role → **A PostgreSQL role with this name already exists**, `fields.owner`. No DDL. Exception: a leftover of an interrupted drop or create is removed first and the create continues. A role counts as leftover only if Redgres manages it (its comment or a vault row), it is an ordinary login role without databases, sessions, or memberships other than the administrator's, and PostgreSQL accepts `DROP ROLE` (it refuses while the role owns or has privileges on anything). A vault row without a role is leftover as well.

**Audit:** success `postgres.database.create` with metadata `database` and `owner` only. Audit-fail after success → **503** and **do not** return the credential. Cluster and vault stay; the copy is that of rotate, with **The database was made.** in front.

Success **201** (same envelope as reveal; `one_time` JSON **false** because the password is vaulted):

```json
{
  "resource": { "type": "postgres_database", "name": "project_a" },
  "credential": {
    "username": "app_project_a",
    "password": "<plaintext>",
    "one_time": false,
    "urls": {
      "direct": "postgresql://app_project_a:<enc>@db.example.com:5432/project_a?sslmode=require",
      "pooled": "postgresql://app_project_a:<enc>@db.example.com:6432/project_a?sslmode=require",
      "pooled_unsafe_for": ["php_pdo", "go_lib_pq", "python_pg8000"],
      "reach": "network"
    }
  },
  "request_id": "<32 lowercase hex>"
}
```

Always on 201: `resource`, `credential.username` (= owner), `credential.password`, `credential.one_time` JSON `false`, `request_id`. `urls` as on reveal. No Redis `urls.primary`. No extra `database` object (UI refreshes GET list).

The form and what follows it: [UX.md, Create](UX.md#create).

Database rows reuse existing catalog facts (`datname`, owner, `public_can_connect`, owner superuser/login/createdb/createrole/replication, `active_connections` from the existing `pg_stat_activity` count). Sort by database name ascending. Connection groups follow database-app `get_security_overview` at `1c3e8e2`: the sessions of clients without the asking one, grouped by `datname`, `usename`, `client_addr`, `application_name`, `state`. `database` is `datname` or `"(none)"`; `user` is `usename` or `"(unknown)"`; `client` is the address, `"local"` for a session through the socket of this server, or `"(hidden)"`; `application` is `application_name` or `"—"`; `state` is `state` or `"unknown"`; `count` is the group size. No query text. PostgreSQL hides the kind, the state and the address of a session from a role without rights on its user. Such a session counts too, because only clients have a user next to a database.

`databases` and `connections` are arrays, never `null`. Each list is hard-capped at 500. `truncated` is a single flag: `true` if **either** the database list or the connection-group list exceeds 500. Summary counts are **before** those caps: `database_count` counts the databases listed here; `public_connect_count` is how many of those have `public_can_connect` and are not `protected`; `active_connection_count` is the sum of group `count`s; `connection_group_count` is the number of groups. The returned arrays are the first 500 of each sorted list.

Success `200`:

```json
{
  "summary": {
    "database_count": 2,
    "public_connect_count": 1,
    "active_connection_count": 3,
    "connection_group_count": 2,
    "missing_password_count": 1
  },
  "saved_credential": { "status": "ok", "reason": "" },
  "databases": [
    {
      "name": "postgres",
      "owner": "postgres",
      "protected": true,
      "public_can_connect": false,
      "owner_is_superuser": true,
      "owner_can_login": true,
      "owner_createdb": true,
      "owner_createrole": true,
      "owner_replication": true,
      "active_connections": 1,
      "rotation_eligible": false
    }
  ],
  "connections": [
    {
      "database": "postgres",
      "user": "postgres",
      "client": "local",
      "application": "redgres",
      "state": "idle",
      "count": 1
    }
  ],
  "truncated": false,
  "request_id": "<32 hex>"
}
```

When cluster `saved_credential.status` is `not_available`, `reason` is `vault_unavailable`, `missing_password_count` is omitted, and `databases`/`connections` remain present.

**GET `/api/v1/postgres/security` rotation eligibility (PG-012).** Path, capability, CSRF, audit, and `Cache-Control: no-store` are unchanged. Vault `present`/`missing`/`not_available` does not change eligibility. `owner_createdb` / `owner_createrole` / `owner_replication` do not change it. The service derives it from the other fields of the `databases[]` row.

Every `databases[]` object always includes `rotation_eligible` as a JSON boolean (never omit, never `null`):

```text
rotation_eligible =
  owner != "" &&
  !protected &&
  owner_can_login &&
  !owner_is_superuser
```

`protected` remains `!policy.Manageable(...)` (deny-listed databases/roles, admin database/user, `pg_*` owners, `datallowconn=false`; the templates of the server are omitted from this list). Empty owner is `false`. A manageable project owner that can log in and is not a superuser is `true` (example `project_a` / `project_a_role`: `"rotation_eligible": true`). The `postgres` example above is `false`.

Still forbidden on this GET: passwords, URLs, hashes, role OIDs, raw `datacl`, SQL, `err.Error()`, `connection_limit`, `size`, `size_bytes`, `has_saved_password`, URL templates. No summary count of eligible databases. The details GET has no `rotation_eligible` field.

The page that shows this answer: [UX.md, Security overview](UX.md#security-overview).

### Reading and changing rows ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md))

`GET /api/v1/postgres/databases` items also carry `size`, `size_bytes`, `connection_count` and `managed`. PostgreSQL tells the size of a database only to who may connect to it (or has `pg_read_all_stats`): for any other one `size` is empty and `size_bytes` is `null`, and the rest of the list is as always. `managed` is `false` when Redgres may not act as the owner and change it (`pg_has_role` with `USAGE`, `SET` and `MEMBER WITH ADMIN OPTION`), which is so for every user that was made by hand; rotate, duplicate, drop and the connection limit are then `409` `conflict`. Items of `GET …/{db}/tables` come from `pg_catalog`, so tables on which the console has no rights are there too. `owner` names who owns the table, and `readable` is `false` when the user of the database may not read it; its rows are then `409` `conflict`. Tables that an extension keeps to itself are left out. The items also carry `estimated_rows` (the estimate of the last `ANALYZE`; before the first one, what PostgreSQL counted since; `null` when it has neither; at most 9007199254740991, whatever the statistics say) and `size_bytes` (with indexes; a partitioned table is the sum of its partitions). While another session holds a lock on a table, both are `null` for that table and for those that come after it in the answer of PostgreSQL. The estimate can be wrong: the owner of a table can write its statistics since PostgreSQL 18, a table that was analyzed and emptied in the same transaction keeps its old number, and a partitioned table without partitions has none.

**GET `…/tables/{schema}/{table}/rows`** also takes `sort` (a column name), `dir` (`asc` or `desc`) and `column` (search only there). `q` is plain text and matches anywhere in the text form of a column; `%` and `_` have no special meaning. NULL comes last in both directions. The answer adds:

- `column_details`: `[{"name","type","nullable","has_default","primary_key","editable","sortable"}]`, in column order. Generated columns and `GENERATED ALWAYS` identities are not editable. `type` is PostgreSQL's own spelling. A type that PostgreSQL does not bring along has its schema in front, except in `public`.
- `refs`: one opaque row version for each row. It holds only while the row, its table and its database stay as they are; do not build or change one.
- `cut`: for each row the names of the columns whose value was cut at 2,000 characters. A page of more than 5,000 cells cuts earlier, never below 100 characters, so that the answer stays bounded.
- `total_exact`: `false` when `total` is an estimate, which happens for tables over 1,000,000 rows without a search.

`json` and `jsonb` cells are their exact text. `timestamp without time zone` has no `Z`. Every cell that is not in `cut` can be sent back as text and means the same value.

An unknown or unsortable `sort`, an unknown or `bytea` `column` and another `dir` are `400` with that field. A table another session has locked is `409` `conflict`, copy **Another session has locked this table. Try again.** A read that takes too long is `503`, copy **This table is too big for that. Search or sort by one column that has an index.**

**GET `…/tables/{schema}/{table}/row?ref=…`** answers one row in full: `{"column_details":[…],"row":{…},"ref":"…","cut":[…],"request_id":"…"}`. A value over 256 KiB is cut and listed; in a table with more than 64 columns the limit is 16 MiB divided by the columns. A row that changed or is gone is `409` `conflict`; a malformed `ref` is `400`.

**POST `…/tables/{schema}/{table}/rows`** adds a row (`postgres_row_edit`): `{"values":{"email":"a@b.c","note":null}}`. A value is text or `null`; a column that is left out gets its default, and `{"values":{}}` is a row of defaults. Success `201` `{"inserted":1,…}`. No password, because nothing is overwritten.

**PATCH `…/tables/{schema}/{table}/rows`** changes up to 100 rows (`postgres_row_edit`): `{"owner_password":"…","changes":[{"ref":"…","set":{"email":"a@b.c"}}]}`. One transaction. Success `200` `{"updated":2,…}`. No changes, too many, an empty `set`, a malformed `ref` or a row named twice is `400` with `fields.changes`.

**DELETE `…/tables/{schema}/{table}/rows`** takes `refs` (1 to 500, each once) instead of `primary_key_values`; exactly one of the two. With `refs`, one row that changed or is gone refuses the whole request.

**POST `…/tables/{schema}/{table}/truncate`** empties one table (`postgres_truncate`): `{"table_confirmation":"…","owner_password":"…"}`. It restarts the sequences the table owns. Success `200` `{"ok":true,…}`. A table that another one references is `409` `conflict`, and so is a table that other tables inherit from, because emptying it would empty those as well. Partitions belong to their table and are emptied with it.

**Project role.** Rows are read and changed, and tables emptied, signed in as the role that owns the database, with its saved password. A row the role may not see is not shown. When the role cannot be used, reading and changing are `409` `conflict` with one of:

- **Redgres opens tables as {role} and has no saved password for that role. Rotate the password to save a new one.** For a role that was made by hand it is the sentence about that instead, because Redgres cannot rotate it.
- **The saved password of {role} no longer works. Rotate the password to save a new one.**
- **PostgreSQL does not let {role} sign in to this database from Redgres.**
- **All connections that {role} may hold are in use. Allow more on the page of the database, or try again in a moment.** When all connections of the server are in use, the answer is `503` with that reason instead.

A table the role has no right to read or change is `409` too: **The role of this database may not read this table.** (or **may not change**, **may not delete from**). So is a change while the database or its role has `default_transaction_read_only`: **This database or its role is set to read only. Nothing was saved.** Listing tables does not need the role.

Refusals of a change:

- `409` `conflict` **A row changed or was deleted since you loaded it. Nothing was saved. Discard your changes to see the rows as they are now.** (a delete says **No rows were deleted. Refresh the rows and select them again.**). PostgreSQL keeps no reliable trace of which of the two happened.
- `409` `conflict` when another session holds the rows for more than 3 seconds, when the change runs for more than 60 seconds, or when a trigger holds it back.
- `400` `validation_error` with a sentence that names the column and `fields` such as `{"0.email":"unique"}` (index of the change, column; an inserted row has index 0). Reasons: `invalid`, `required`, `unique`, `foreign_key`, `check`, `too_long`, `not_editable`. A rule on several columns lists each of them. An unknown column is `not_editable`. When PostgreSQL names no column, for example for an error raised by a trigger, `fields` is missing.
- `403` `forbidden` while the switch is off, before the body is read. `403` `protected_resource` for a table an extension owns.
- `503` `outcome_unknown` when the connection was lost while PostgreSQL finished the change and it did not say within 10 seconds how that ended: **PostgreSQL did not answer in time. The change may have been saved. Load the rows again before you repeat it.** (a delete says **The rows may have been deleted.**, a truncate of one table or of a database **The rows may have been removed.**). The audit outcome is `no_answer`. `503` `dependency_unavailable` without such a sentence means that nothing was saved.
- `503` `dependency_unavailable` **The change was saved, but the audit log could not be written.**

The 64 KiB body limit applies, so a longer value can be read here but not saved.

Audit metadata: `database`, `schema` and `table`; on success also `updated` or `inserted` and `columns` (the names, shortened after 500 characters), or `deleted`. Never a value, a `ref` or a key.

### Extensions ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md))

**GET `/api/v1/postgres/extensions`** needs a session or a key with `postgres.read`, and no CSRF. It has the MCP tool `redgres_postgres_extensions`. It only reads: an extension is installed, turned on, turned off, updated in a database or loaded at the start with [the five actions of the root job](#live-stats-and-server-care-adr-020-adr-028), which only the owner can ask for. It always answers `200` with what is known, also when the job or PostgreSQL is away, with `Cache-Control: no-store`, and writes no audit event. A page that stays open adds `?live=1`.

```json
{
  "available": true,
  "reason": "",
  "major": 19,
  "looked_at": "2026-12-27T03:12:00Z",
  "preload": "free",
  "postgres": true,
  "extensions": [
    {
      "name": "vector", "group": "search", "bundled": false,
      "installed": false, "version": "", "update": null,
      "package": { "name": "postgresql-19-pgvector", "version": "1.0.0-1.pgdg24.04+1", "count": 1, "bytes": 337000, "plan": "89abcdef0123456789abcdef01234567" },
      "why": "", "preload": "", "loaded": false, "databases": []
    },
    {
      "name": "pg_trgm", "group": "search", "bundled": true,
      "installed": true, "version": "1.6", "update": null, "package": null,
      "why": "", "preload": "", "loaded": false, "databases": [ { "name": "shop", "version": "1.5" } ]
    }
  ],
  "databases": [ { "name": "shop", "known": true, "others": ["pageinspect"] } ],
  "databases_cut": false,
  "request_id": "…"
}
```

| Field | Meaning |
|---|---|
| `available` | False where nothing can be changed from the console. Everything can still be read |
| `reason` | Why not: `job_missing` when the root job is not installed here (`redgres-care.path`), `not_managed` when the job found no PostgreSQL that the installer set up. Empty otherwise |
| `major` | The version of that PostgreSQL, as the last look found it. 0 when no look said it |
| `looked_at` | When the job last looked at the server. `null` before the first look, and while the only look is one of a release of Redgres from before there were extensions in the console: it says nothing about PostgreSQL. `POST /api/v1/server/care/check` asks for a look |
| `preload` | Who set `shared_preload_libraries`, by the last look: `free`, `redgres`, `elsewhere` or `unknown`, as `state.preload` of `GET /api/v1/server/care`. Empty when no look said it. With `elsewhere` the job changes nothing there, and `extension-load` is refused |
| `postgres` | Whether PostgreSQL answered this request. When false, `databases` is `[]`, no entry names a database, and `installed` is what the last look found |
| `extensions` | The fixed list of `internal/pgextensions`, always all of it and in its order |
| `extensions[].name` | What PostgreSQL calls it, as in `CREATE EXTENSION`. The actions take this name |
| `extensions[].group` | Where it stands on the page: `search`, `places`, `types`, `speed` or `tools` |
| `extensions[].bundled` | It comes with PostgreSQL itself, so there is nothing to install |
| `extensions[].installed` | PostgreSQL offers it now, whoever put its files there |
| `extensions[].version` | The version that PostgreSQL would turn on now. A database where it is on already can have an older one: see `databases`. Empty when it is not installed or PostgreSQL did not answer |
| `extensions[].update` | A newer package of it that the updates of this server bring, by the last look, and not one that was only built anew: `{"version":"1.4.6-1.pgdg24.04+1","held":false}`. `held` says that somebody holds the package back, or that it could come only when others go; `version` is then empty. `null` when the newest one that the package sources offer is installed, when the extension is not installed, and when it is bundled: that one comes with PostgreSQL |
| `extensions[].package` | What an installation would bring, by the last look: the first package it asks for and its version, `count` packages in all, `bytes` to download (0 when the package manager does not say), and `plan`, which `extension-install` sends back. `null` when it is installed, when it is bundled, when `why` is set, and when no look found out |
| `extensions[].why` | Why it cannot be installed from here: `sources` (the package sources of this server do not offer it, or not everything it needs; the job turns no source on) or `update` (installing it would also change packages that are here or restart a service, mostly because it needs a newer PostgreSQL; Updates and clean-up brings that). Empty otherwise |
| `extensions[].preload` | The library that PostgreSQL has to load at its start before the extension works. Empty for most |
| `extensions[].loaded` | The running PostgreSQL loaded that library, by the last look |
| `extensions[].databases` | The project databases where it is on now, sorted by name. Only databases that are `known` |
| `extensions[].databases[].version` | The version it has in that database (`pg_extension.extversion`). An update of the package does not change it: it stays until `extension-update` brings the version of `extensions[].version`, or somebody runs `ALTER EXTENSION … UPDATE` there |
| `databases` | Every project database, sorted by name: the ones of `GET /api/v1/postgres/databases`. The databases of the server (`postgres`, the templates, the vault) and every other protected one are never asked and never named |
| `databases[].known` | False when the database did not answer within 1.5 seconds, or when its name holds something that no request can: a control character, an invisible sign or `://`. The answer then says nothing about its extensions |
| `databases[].others` | Extensions that are on there and not on the list, sorted, without `plpgsql`. Somebody added them by hand, and the console never changes them |
| `databases_cut` | There are more than 500 project databases. Only the first 500 by name were asked and are named |
| `pending` | Only for the console and with `?wait=false`, and only when true: the databases are still being asked. The answer comes after 0.3 seconds at most and has what the look before found, or, with `postgres` false, nothing yet. Ask again after a second |

PostgreSQL is asked for what it offers (`pg_available_extensions`) over the connection of the administrator, and each project database for its `pg_extension` over a connection of its own, four at a time, each for at most 1.5 seconds and all together for at most 12. Nothing but these two catalogue reads runs there, and no name of an extension or of a database is part of a statement. One such look also answers the requests of the next 2 seconds, or of five times the time it took when that is longer, unless the root job began or ended something in between; so a change that the console made shows at once, and one made by hand a moment later.

### Activity ([ADR-035](decisions/ADR-035-what-postgresql-does-now.md))

What PostgreSQL does right now, what takes the most time and room, and the two ways to stop something. The three reads need a session or a key with `postgres.read` and no CSRF, have the MCP tools `redgres_postgres_activity`, `redgres_postgres_slow_queries` and `redgres_postgres_largest_tables`, answer with `Cache-Control: no-store` and write no audit event. The two actions are for the console only.

**GET `/api/v1/postgres/activity`** has every query that runs for longer than a second, every transaction in which nothing has run for longer than a minute, every session that keeps another one waiting, and the ones that hold many locks once half of the room for them is taken. A page that stays open adds `?live=1`.

```json
{
  "at": "2026-12-28T10:30:10Z",
  "sees_all": true,
  "connections": {
    "used": 34, "max": 100, "kept": 3,
    "databases": [ { "database": "shop", "used": 21, "running": 2, "open": 1, "project": true } ]
  },
  "locks": { "percent": 12 },
  "sessions": [
    {
      "id": "4242-1766916600000000-1766917039000000-1766917810000000", "pid": 4242, "who": "project",
      "database": "shop", "user": "shop_app", "program": "psql", "client": "10.20.0.7",
      "state": "open", "seconds": 742, "transaction_seconds": 771, "waits": "",
      "blocked_by": [], "blocks": true, "locks": 0,
      "query": "UPDATE products SET label = '…' WHERE id = 1207", "cut": false, "may_end": true
    }
  ],
  "more": false,
  "request_id": "…"
}
```

| Field | Meaning |
|---|---|
| `sees_all` | False when PostgreSQL hides the sessions of the roles that `redgres_admin` is no member of. It has not been given `pg_read_all_stats` then |
| `connections` | `used` counts the connections of programs. Of `max`, `kept` are for Redgres and for root. `databases` has the ones of each database: all, those that run a query, and those with an open transaction in which nothing runs. `project` says that the console manages it |
| `locks` | `percent` is how much is taken of the room that PostgreSQL has for the locks of all databases together |
| `sessions` | At most 200: those that keep others waiting, then from half of that room on those that hold more than `max_locks_per_transaction`, then what runs for longer than a second or was left open. `more` says that there are more |
| `sessions[].id` | Names this connection, its transaction and its query: the process ID, then when each began, in microseconds, and 0 without a transaction. It is also 0 where `locks` is not 0, because such a lock can outlive the transaction. The two actions take it |
| `sessions[].who` | `project`, or what it is instead: `redgres` (the console itself), `administrator`, `vacuum`, `restore` (a backup or a restore), `replication`, `system`, `by_hand` (a program whose user was made by hand, so `redgres_admin` has no rights on it) or `other` |
| `sessions[].database`, `sessions[].user` | The names. `?` is one that was made after the last look, while PostgreSQL has no room for the locks that a look at the names needs. `who` is `other` then |
| `sessions[].client` | An address, or `local` |
| `sessions[].state` | `running`, `open` (a transaction in which nothing runs), `idle` or `unknown` |
| `sessions[].seconds` | For how long that has been so. `transaction_seconds` is for how long its transaction has been open, `null` without one |
| `sessions[].waits` | `lock` (another session), `disk`, `client` (its program does not take the answer), `timer` (`pg_sleep`), `internal`, or empty |
| `sessions[].blocked_by` | The process IDs it waits for. 0 is a prepared transaction that nobody finished |
| `sessions[].locks` | How many locks it holds, while half of the room or more is taken and these are more than `max_locks_per_transaction`, for which PostgreSQL makes room with each connection. Otherwise 0 |
| `sessions[].query` | The start of the query that runs, or of the last one, in one line of at most 600 characters. Everything in quotes is `'…'`, and comments are left out. `cut` says that it goes on. A request with a key gets it only where `who` is `project` and the console manages the database, and an empty text elsewhere |
| `sessions[].may_end` | It belongs to a project, so the owner can stop it |

**GET `/api/v1/postgres/activity/queries`** has the 20 kinds of query of the project databases that took the most time since the counters of `pg_stat_statements` began.

```json
{
  "state": "on", "since": "2026-12-21T04:12:55Z", "sees_all": true,
  "queries": [
    { "database": "shop", "user": "shop_app", "calls": 88214, "mean_ms": 18.7, "total_ms": 1649601.8, "share_percent": 5.9, "rows": 882140, "query": "SELECT * FROM products WHERE name ILIKE $1", "cut": false }
  ],
  "request_id": "…"
}
```

`state` is `on`, `off` (PostgreSQL has not loaded `pg_stat_statements`; the page **Extensions** does that, with a restart) or `hidden` (it counts, and `redgres_admin` has no way to read it yet). `share_percent` is the part of the time of all queries of the projects.

**GET `/api/v1/postgres/activity/tables`** has the 20 largest tables of all project databases. It takes up to 12 seconds.

```json
{
  "at": "2026-12-28T10:30:11Z",
  "tables": [
    { "database": "shop", "schema": "public", "name": "orders", "size_bytes": 2254857830, "index_bytes": 966367641, "estimated_rows": 9120334, "dead_rows": 1204, "vacuum_late": false }
  ],
  "unknown": [], "more": false, "request_id": "…"
}
```

`size_bytes` holds the indexes and what PostgreSQL keeps of long values. The partitions of a table count for it. `estimated_rows` is `null` when nobody counted. `dead_rows` were deleted or replaced and still take room; `vacuum_late` says that there are at least 10,000 of them and more than twice as many as PostgreSQL normally leaves. `unknown` names the databases that could not be measured: they did not answer in time, are closed to Redgres, or have as many connections as somebody allowed them. `more` says that a larger table can be in a database that was not asked: the look goes from the largest database to the smaller ones, ends when no smaller one can hold a larger table, and asks 100 at most.

**POST `/api/v1/postgres/activity/cancel`** cancels a query and leaves its connection. **POST `/api/v1/postgres/activity/end`** ends a connection with everything it does. With both, PostgreSQL undoes what the open transaction has changed. Both need `postgres.destructive` and CSRF, take `{"id": "…"}` from the list, and no owner password. The answer is `{"stopped": true, "request_id": "…"}`. `stopped` is false when it was still there after three seconds; PostgreSQL was asked all the same.

| Answer | When |
|---|---|
| `400 validation_error` | The ID has another form |
| `403 protected_resource` | The session does not belong to a project, or its user was made by hand |
| `409 conflict` | With `cancel`: the query is over, or none runs. With `end`: the connection is over, or it does something else now: neither its transaction nor its query is the one of the ID, others do not wait for it, and it does not hold many locks. The message says which. Nothing was stopped |
| `503 dependency_unavailable` | PostgreSQL did not answer. When all its connections are in use, the message says so, and `fields.reason` is `too_many_connections`. It is `locks_full` when PostgreSQL has no room for locks and the console no connection from before. That is so for the three reads, too |

Each of the two is an audit event, also when it was refused: the database, the user, for how many seconds, and whether it stopped. The text of the query is in none.

## Redis endpoints

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/redis/status` | Health/performance summary |
| GET | `/api/v1/redis/users` | ACL user list |
| GET | `/api/v1/redis/users/{username}` | One ACL user |
| POST | `/api/v1/redis/users` | Create isolated named-preset or custom allow-list user (`cache-read-write` default); saves the password; `no-store` |
| PATCH | `/api/v1/redis/users/{username}` | Named-preset or custom allow-list prefix/grants; password unchanged; rules added by hand go only when the request names them |
| POST | `/api/v1/redis/users/{username}/enable` | Enable |
| POST | `/api/v1/redis/users/{username}/disable` | Disable, and end the open connections |
| GET | `/api/v1/redis/users/{username}/refused` | What Redis refused this user lately |
| GET | `/api/v1/redis/users/{username}/keys` | How many keys lie below its prefix, and their memory |
| POST | `/api/v1/redis/users/{username}/keys/clear` | Delete all of them; switch `redis_key_delete`, the prefix + owner password |
| GET | `/api/v1/redis/users/{username}/connection` | Masked URL and whether the password is saved; `redis.read` |
| POST | `/api/v1/redis/users/{username}/connection/reveal` | Saved password + URL; `no-store`; `redis.credentials` + CSRF |
| POST | `/api/v1/redis/users/{username}/credentials/rotate` | New password, saved; can end the open connections; `no-store`; `redis.credentials` + CSRF |
| DELETE | `/api/v1/redis/users/{username}` | Exact confirmation + owner password |
| GET | `/api/v1/redis/presets` | Versioned named presets/commands for UI/docs; does not ask Redis |
| GET | `/api/v1/redis/commands` | The allow-list, sorted and in groups; does not ask Redis |
| GET | `/api/v1/redis/keys/groups` | Keys counted by the next part of their name |
| GET | `/api/v1/redis/keys` | Keys with type, expiry and size, in pages |
| GET | `/api/v1/redis/keys/value` | One key and its value, in pages |
| PATCH | `/api/v1/redis/keys/value` | Reviewed changes to one value; switch `redis_key_edit` + owner password |
| PATCH | `/api/v1/redis/keys/expiry` | Set or remove an expiry; switch `redis_key_edit` + owner password |
| DELETE | `/api/v1/redis/keys` | Delete up to 500 keys; switch `redis_key_delete` + owner password |

There is no generic Redis command endpoint.

**ACL persistence.** `ACL SETUSER` and `ACL DELUSER` change only the running server, so after every successful create, PATCH, enable, disable, rotate, and delete the adapter runs `ACL SAVE` with its own bound of 10 seconds, even if the caller disconnected. After a start of Redis with 5,000 users the first one needs 2 seconds of a processor, and Redis answers nobody meanwhile. So a changed user is read again before it, also with 10 seconds: a slow save is no error of the change. Each of those success bodies carries `"acl_persisted": true|false`, and the success audit metadata carries `persisted`. `false` is not an error: the change is live, but a Redis restart undoes it (normally because Redis runs without `aclfile`). `GET /api/v1/redis/status` reports the setting as `acl_persistence`: `file`, `memory`, or `unknown` (the `aclfile` setting could not be read). The file path is never returned.

**GET `/api/v1/redis/status`** requires a session cookie and the `redis.read` capability, and does not require CSRF.

The handler always returns `200` when it runs, even if Redis is down. Redis failure is represented as `state` `unavailable`; it is not a `503`. `503` `dependency_unavailable` happens only when `requireSession` cannot read SQLite. Missing session is `401` `unauthorized` with no `state`, `metrics`, or `reason` keys. `POST`, `PUT`, `PATCH`, and `DELETE` are `405` `method_not_allowed`. The response is `Cache-Control: no-store`. There are no query parameters; the path is exactly `/api/v1/redis/status`. The Status probe uses a 2s timeout (same bound as `platform.Collect`).

Success `200` when Redis is reachable:

```json
{
  "state": "ok",
  "metrics": {
    "version": "8.12.2",
    "uptime_seconds": 123,
    "connected_clients": 4,
    "used_memory_bytes": 1048576,
    "max_memory_bytes": 0,
    "max_memory_policy": "noeviction",
    "cannot_save": false,
    "ops_per_sec": 12,
    "db_size": 50,
    "latency_ms": 1.25
  },
  "acl_persistence": "file",
  "request_id": "<32 lowercase hex>"
}
```

| `state` | Keys |
|---|---|
| `not_configured` | `state`, `request_id` only (nil adapter or `ErrNotConfigured`) |
| `unavailable` | `state`, `reason`, `request_id`. No `metrics`. |
| `ok` | `state`, `metrics` (`max_memory_policy` only when Redis names one, the other nine keys always), `acl_persistence`, `request_id`. No `reason`. |

`reason` is present only when `state` is `unavailable`, and is exactly `unreachable`, `too_many_connections` (`ERR max number of clients`), `starting` (`LOADING`), `busy` (`BUSY`), `auth_failed`, `permission_denied`, or `wrong_version`. Metrics mapping: `version` ← `redis_version`; `uptime_seconds` ← `uptime_in_seconds`; `connected_clients` ← `connected_clients`; `used_memory_bytes` ← `used_memory`; `max_memory_bytes` ← `maxmemory` (`0` means unlimited and is still present); `max_memory_policy` ← `maxmemory_policy`, what a full Redis does: `noeviction` refuses to store more, every other one deletes keys; `cannot_save` is `true` when the last snapshot or the last write of the append-only file failed; `ops_per_sec` ← `instantaneous_ops_per_sec`; `db_size` ← `DBSIZE` of the URL-selected database; `latency_ms` ← Ping wall-clock RTT as float64 microseconds/1000 (not the Redis `LATENCY` command). Ping OK but `INFO` or `DBSIZE` failing is `unavailable` with no metrics; missing or unparseable required INFO keys are `unreachable` with no zero-filled `version`. Redis errors are classified on tokens `NOAUTH`, `WRONGPASS`, and `NOPERM`; responses never include `err.Error()`. The payload never includes host, port, DSN, password, token, URL, or `skip_verify`. This GET is not a mutation and does not write an audit event.

In GET `/api/v1/status`, Redis is Ping-only, with the same `reason`, and no version/uptime/metrics.

**GET `/api/v1/redis/users`** and **GET `/api/v1/redis/users/{username}`** require a session cookie and the `redis.read` capability, and do not require CSRF. Paths are exact. The detail waits 2 seconds for Redis, and the list 10, because after a start Redis takes 1 to 3 seconds to write out thousands of users for the first time. Responses are `Cache-Control: no-store`. These GETs are not mutations and do not write an audit event. `PUT`, `PATCH`, and `DELETE` on `/api/v1/redis/users` are `405` `method_not_allowed`. `POST` and `PUT` on `/api/v1/redis/users/{username}` are `405` `method_not_allowed`. `PATCH` on `/api/v1/redis/users/{username}` is the named-preset or custom allow-list permissions update. `DELETE` on `/api/v1/redis/users/{username}` is ACL delete (below). Missing session is `401` `unauthorized` with no `state`, `users`, `user`, `reason`, or `credential` keys. The list reads all names with `ACL USERS`, and then the rules of its page: with one `ACL GETUSER` each, 100 of them at once, or with `ACL LIST` when the page has more than a twentieth of all users, because Redis is then faster with everybody at once. The detail and every action read one `ACL GETUSER`. `ACL LIST` with 5,000 users is 11 MB, and Redis answers nobody while it writes that. Besides the large pages, only **GET `…/{username}/keys`**, the backup and an administrator who may not use the other two commands need it. Below, "reads the user" means `ACL GETUSER`.

The list takes three optional parameters and has all users, on as many pages as needed:

- `q` finds a part of the name, upper and lower case alike. More than 128 Unicode code points are `400` `validation_error` with `fields.q`.
- `limit` is 1 to 500. Everything else, and no `limit`, means 500, so a program from before the pages gets the first 500 as it always did. A value that is no number is `400` with `fields.limit`.
- `cursor` is `next_cursor` of the page before. It is opaque and holds the last name of that page, so users who come or go meanwhile move no page. A malformed one is `400` with `fields.cursor`.

The handlers always return `200` when they run against a configured or unconfigured adapter, even if Redis is down, except for missing users (`404`) and invalid usernames (`400`). Redis failure is `state` `unavailable`; it is not a `503`. `503` `dependency_unavailable` happens only when `requireSession` cannot read SQLite. Responses never include `err.Error()`, host, URL, `acl_rule`, password, passwords, hash, raw ACL line, or `nopass` as a credential.

List `state` keys:

| `state` | Keys |
|---|---|
| `not_configured` | `state`, `users` (empty array), `request_id` (nil adapter or `ErrNotConfigured`) |
| `unavailable` | `state`, `reason`, `request_id`. No `users`. |
| `ok` | `state`, `users` (never null), `total`, `truncated`, `request_id`, and `next_cursor` exactly when `truncated` is `true`. No `reason`. |

Detail `state` keys:

| `state` | Keys |
|---|---|
| `not_configured` | `state`, `request_id` only. No `user`. |
| `unavailable` | `state`, `reason`, `request_id`. No `user`. |
| `ok` | `state`, `user`, `request_id`. No `reason`. |

`reason` is present only when `state` is `unavailable`, and is one of those of GET `/api/v1/redis/status`: `NOAUTH`/`WRONGPASS` → `auth_failed`, `NOPERM` → `permission_denied`, `LOADING` → `starting`, `BUSY` → `busy`, no free connection → `too_many_connections`, another version than expected → `wrong_version`, else `unreachable`.

Success list `200`:

```json
{
  "state": "ok",
  "users": [
    {
      "username": "project_a",
      "enabled": true,
      "key_pattern": "project_a:*",
      "preset": "cache-read-write",
      "protected": false,
      "rule_fidelity": "exact"
    }
  ],
  "total": 1,
  "truncated": false,
  "request_id": "<32 lowercase hex>"
}
```

List rows are summaries: `username`, `enabled`, `key_pattern`, `preset`, optional `queue_kind` only when `preset` is `queue-worker`, `protected`, `rule_fidelity`. `commands` and `categories` are omitted. Users are sorted by `username` ascending. `total` counts the users on all pages, with `q` the ones it found; `truncated: true` means that more follow. Protected users (`default`, `admin`, `redact_admin`, and the admin URL username compared with `EqualFold`) are listed.

Success detail `200`:

```json
{
  "state": "ok",
  "user": {
    "username": "project_a",
    "enabled": true,
    "key_pattern": "project_a:*",
    "preset": "cache-read-write",
    "protected": false,
    "rule_fidelity": "exact",
    "commands": ["echo", "get", "ping"],
    "categories": [],
    "channels": [],
    "by_hand": []
  },
  "request_id": "<32 lowercase hex>"
}
```

Detail includes `commands`, `categories`, `channels` and `by_hand` (empty arrays when none). `channels` are the patterns it may send to and listen on. `by_hand` are the rules, as Redis writes them, that Redgres would not have made: a command that is not on the allow-list, a second key pattern, a category, a selector, another channel. `queue_kind` is omitted unless `preset` is `queue-worker`. `preset` is `app` | `cache-read-write` | `read-only` | `queue-worker` | `custom`. `rule_fidelity` is `exact` | `limited`. Category-only or otherwise unmodelable rules are labeled `custom` / `limited` rather than inferred as a named preset. Protected users are visible (`200`, `protected: true`), not `404`. A missing username is `404` `not_found` with message `Not found` (same as a missing PostgreSQL database). Username path segments are `PathUnescape`d then validated: 1–64 Unicode code points, `[A-Za-z0-9_-]` only; empty, `/`, `..`, and controls are rejected. Lookup against parsed ACL names is exact and case-sensitive. Invalid usernames return `400` `validation_error` without echoing the raw parameter and without querying Redis.

**POST `/api/v1/redis/users`** requires a session cookie, the `redis.provision` capability, and CSRF (`requireMutation`). The probe uses a 2s timeout. `DisallowUnknownFields` applies. The body may contain `username`, `key_pattern`, optional `preset`, optional `queue_kind`, and optional `commands`. Missing or empty `preset` is `cache-read-write` (existing `{username,key_pattern}` still `201`). `queue_kind` must be `lists`, `streams`, or `sorted-sets` when `preset` is `queue-worker`, and is forbidden otherwise (`400` `validation_error` with `fields.queue_kind`). Named presets (`app`, `cache-read-write`, `read-only`, `queue-worker`, including defaulted empty `preset`) omit `commands` or send `[]`; a non-empty `commands` array on a named/defaulted preset is `400` with `fields.commands` before Redis. Custom bodies are `{ "username", "key_pattern", "preset": "custom", "commands": ["echo", "get", "ping"] }` with no `queue_kind`. Empty or omitted `commands` on `custom` is `400` with `fields.commands` (not `fields.preset`). `queue_kind` on `custom` is `400` with `fields.queue_kind`. Custom command validation matches PATCH: lowercase/trim/unique-sort; a name, or a name and one part of it such as `client|setname`; ⊆ `AllowedCommands()`, the allow-list of [ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md). `@…`, `+`, `-`, `~`, `>`, spaces, `reset`, `flushall`, `keys`, `acl`, `config`, `client|kill`, and unknown names are `400` `fields.commands` before Redis. Raw `commands` length above `maxACLCommands` (256) is rejected before unique-sort; after unique-sort the count must be at least 1 and at most 256. Any other `preset` is `400` with `fields.preset`. `categories`, `enabled`, and `password` remain unknown fields (`400`). The server always creates the user `on`. Valid named presets are `app`, `cache-read-write`, `read-only`, and `queue-worker`.

Create username validation is `^[a-z0-9][a-z0-9_-]{2,47}$` (3–48 lowercase). Inspect GET usernames stay 1–64 `[A-Za-z0-9_-]`. `key_pattern` is normalized as redis-ui `NormalizePrefix`: trim `:*` / `:`; reject whitespace, controls, and wildcards `*?[]`; 2–80 characters; `^[a-z0-9][a-z0-9_:-]{0,78}[a-z0-9]$` or `^[a-z0-9]{2}$`; applied as `prefix:*`. Protected names (`default`, `admin`, `redact_admin`, and the configured Redis administrator compared with `EqualFold`) return `403` `protected_resource`, and so do `redis-admin` and `redis-insight` for a new user: the documents call parts of Redgres so. The name is checked before the prefix and the commands. The password is 192-bit URL-safe (`crypto/rand` + `base64.RawURLEncoding`, 24 bytes → 32 characters) and is never client-supplied.

The adapter reads the user to detect an exact username match (`409` `conflict` because `ACL SETUSER` upserts), then one go-redis `ACLSetUser` with `reset`, `on`, `>password`, one `~prefix:*`, `resetchannels`, `-@all`, and `+CMD` (uppercase) for the resolved command set (named inspect set, or custom through `AllowedCommands()`). When one of these commands names a channel, `&prefix:*` and the known patterns below it follow (ADR-029, point 7). There is no `+@all` and no `nocommands` (PATCH-only). It does not call `ACLGenPass`, generic `Do`, or `CLIENT KILL`. Create is `CreateUser(ctx, username, keyPattern, preset, queueKind string, commands []string)`; empty `preset` means `cache-read-write`. Named/empty-preset create does not use `resolveUpdateGrants` (that rejects empty `preset`). `preset` `custom` uses `resolveCustomCommands` with empty `queueKind`. If a custom command set equals a named inspect set, `user.preset` may be that named preset (`inferPreset`); the handler does not force `preset: custom`. The password is generated in the service and is never taken from the POST body.

Success `201` when `SETUSER` succeeded:

```json
{
  "resource": { "type": "redis_user", "name": "project_a" },
  "user": { "username": "project_a", "enabled": true, "key_pattern": "project_a:*", "preset": "cache-read-write", "protected": false, "rule_fidelity": "exact" },
  "credential": { "username": "project_a", "password": "<plaintext>", "one_time": false, "urls": { "primary": "redis://project_a:<plaintext>@127.0.0.1:6380/0", "reach": "server" } },
  "acl_persisted": true,
  "request_id": "<32 hex>"
}
```

`credential.urls` holds `primary` and `reach`, and `containers` where Redis is on the Docker network `redgres`: the URL for containers of this server that are on a network with Redis, that one or [one of their website alone](OPERATIONS.md#redis-for-containers), `redis://…@redgres-redis:6379/0`. With `REDGRES_REDIS_PUBLIC_HOST` and `REDGRES_REDIS_PUBLIC_PORT` it is `rediss://` + URL-encoded userinfo + `host:port` + `/0`. Without them it names the scheme, host and port of the administrator URL, where Redgres itself reaches Redis, and never its user or password. `reach` is `server` for a loopback host and `network` otherwise. Responses are `Cache-Control: no-store`. Errors never include `err.Error()`, passwords, URLs, or hashes. Create `user` is a summary: `commands` are omitted. `user.queue_kind` is present only when `preset` is `queue-worker`.

<a id="saving-the-redis-password"></a>**Saving the password** ([ADR-023](decisions/ADR-023-saved-redis-passwords.md)). After `SETUSER`, create and rotate write the password into the vault, encrypted like the passwords of project roles: `INSERT INTO public.redis_credentials (username, encrypted_password, updated_at) … ON CONFLICT (username) DO UPDATE`. It takes 5 seconds at most and goes on when the caller disconnected. A vault from 1.3 has no such table; the first password makes it. `one_time` is `false` when the vault has the password. It is `true` when it could not be saved, because there is no vault or key, as in an installation of the application alone, or because the vault did not answer. That is not an error: the user exists or has the new password, and this answer is the only one that shows it.

| Status | Code | When |
|---|---|---|
| 401 | `unauthorized` | Missing session. No `credential`, `user`, or `state`. |
| 403 | `csrf_invalid` | Origin or CSRF failure. |
| 400 | `validation_error` | Unknown field, invalid JSON, or `fields.username` / `fields.key_pattern` / `fields.preset` / `fields.queue_kind` / `fields.commands` (raw illegal values are not echoed). |
| 403 | `protected_resource` | Reserved or configured administrator username. Redis is not asked. |
| 409 | `conflict` | Redis has a user of exactly this name. |
| 503 | `dependency_unavailable` | Nil adapter, `ErrNotConfigured`, Redis failure, public-URL build failure, or audit insert fail after SETUSER. No `reason` key. Never Redis `ERR` / `err.Error()` / `>password`. |
| 503 | `outcome_unknown` | The answer of Redis got lost: **Redis did not answer in time. The change may have been made. Load the users again before you repeat it.** Audit outcome `no_answer`. |

The action is `redis.user.create`; target is the username; metadata is `username`, `preset` (the actual/inferred preset), and `key_pattern`, plus `queue_kind` only when the actual preset is `queue-worker`. Passwords, URLs, CSRF values, `>` modifiers, and the command list are never audited. If `SETUSER` succeeds but the audit insert fails, the handler returns `503` and does not return the credential. The copy is **The user was made. The new password is saved, but not shown, because Redgres could not write its audit log. Most often the disk is full: make room, then use Reveal.** When the vault did not take the password either, it is **neither saved nor shown**, and the end is **then use Rotate.** If `SETUSER` fails, a failure audit is written and the client receives typed `503` `dependency_unavailable` only — never Redis `ERR` text, `err.Error()`, or a `>password` modifier.

**PATCH `/api/v1/redis/users/{username}`** requires a session cookie, the `redis.provision` capability, and CSRF (`requireMutation`). It is not `redis.destructive` and does not require owner reauthentication. Username path validation matches GET inspect (`parseRedisUsernameParam`: 1–64 `[A-Za-z0-9_-]`), not the create regex. Invalid usernames return `400` `validation_error` without querying Redis and without echoing the raw parameter. The probe uses a 2s timeout. `DisallowUnknownFields` applies. The body always requires `key_pattern` (`NormalizePrefix`) and `preset`. Named presets are `app` | `cache-read-write` | `read-only` | `queue-worker`; `queue_kind` is required iff `preset` is `queue-worker` and forbidden otherwise. Named bodies omit `commands` or send an empty array; a non-empty `commands` array on a named preset is `400` with `fields.commands`. Custom bodies are `{ "key_pattern", "preset": "custom", "commands": ["echo", "get", "ping"] }` with no `queue_kind`. Empty or omitted `commands` on `custom` is `400` with `fields.commands`. Every custom command is lowercased, trimmed, and unique-sorted; it must be in `AllowedCommands()`, as on create. Everything else is `400` `fields.commands` before Redis. Raw `commands` length above `maxACLCommands` (256) is rejected before unique-sort; after unique-sort the count must be at least 1 and at most 256. Omitted, empty, or any other `preset` is `400` with `fields.preset`; empty `preset` does not default to `cache-read-write`. `categories`, `username`, `enabled`, and `password` remain unknown fields (`400`). `PUT` on this path and `PATCH` on the collection are `405`.

**Rules added by hand.** When `by_hand` of the user is not empty, the request names in `drop_rules` those that may go. One that is missing there is `409` `conflict` with `fields.drop_rules` `required`; the message names it, and nothing was changed.

The service is `UpdatePermissions(ctx, username, keyPattern, preset, queueKind string, commands, agreed []string)`. Empty `preset` does not default. Named presets require empty `commands` (`ErrInvalidCommands` otherwise). `preset` `custom` requires empty `queueKind` and resolves grants only through `AllowedCommands()` (`ErrInvalidCommands` / `ErrInvalidQueueKind` / `ErrInvalidPreset`). Protected names return `403` `protected_resource` without SETUSER. A missing user returns `404` `not_found` with message `Not found` without SETUSER. The adapter reads the user (`GetUser`), then issues one `ACLSetUser` with `clearselectors` (a leftover selector would keep access the owner just removed), `resetkeys`, one `~prefix:*`, `resetchannels`, the channels as on create, `nocommands`, `-@all`, and `+CMD` (uppercase) for the resolved command set. It does not send `reset`, `resetpass`, `>…`, `on`, or `off`, and does not call `ACLGenPass`, generic `Do`, or `CLIENT KILL`. There is no `+@all`. Enabled state and password hashes remain unchanged. `custom` / `limited` / disabled users may be PATCHed to a named preset or to a custom allow-list subset. If a custom command set equals a named inspect set, inspect `preset` may be that named preset; the handler does not force `preset: custom`. The same body still calls SETUSER and still returns `200`.

Success `200` when SETUSER and the success audit both succeed:

```json
{
  "user": { "username": "project_a", "enabled": true, "key_pattern": "project_b:*", "preset": "read-only", "protected": false, "rule_fidelity": "exact", "commands": ["..."], "categories": [], "channels": [], "by_hand": [] },
  "acl_persisted": true,
  "request_id": "<32 hex>"
}
```

`user` is inspect detail (same fields as GET detail / enable). There is no `state`, `credential`, `reason`, or password key. `user.queue_kind` is present only when `preset` is `queue-worker`. Responses are `Cache-Control: no-store`. Errors never include `err.Error()`, Redis `ERR` text, `>password`, passwords, URLs, or hashes.

| Status | Code | When |
|---|---|---|
| 401 | `unauthorized` | Missing session. No `user`. |
| 403 | `csrf_invalid` | Origin or CSRF failure. |
| 400 | `validation_error` | Invalid username path (no Redis, raw param not echoed), unknown field, invalid JSON, or `fields.key_pattern` / `fields.preset` / `fields.queue_kind` / `fields.commands`. |
| 403 | `protected_resource` | Reserved or configured administrator. No SETUSER. Failure audit. |
| 404 | `not_found` | Redis has no user of this name. Message `Not found`. No SETUSER. Failure audit. |
| 409 | `conflict` | Rules added by hand that `drop_rules` does not name. No SETUSER. Failure audit. |
| 503 | `dependency_unavailable` | Nil adapter, `ErrNotConfigured`, Redis failure, or audit insert fail after SETUSER. No `reason` key. Never Redis `ERR` / `err.Error()` / `>password`. |
| 503 | `outcome_unknown` | The answer of Redis got lost: **Redis did not answer in time. The change may have been made. Load the users again before you repeat it.** Audit outcome `no_answer`. |

The action is `redis.user.update`; target is the username; metadata is `username`, `preset`, and `key_pattern`, plus `queue_kind` only when the actual preset is `queue-worker`. Passwords, URLs, CSRF values, `>` modifiers, and the command list are never audited. If SETUSER succeeds but the audit insert fails, the handler returns `503` and does not return `user`.

**POST `/api/v1/redis/users/{username}/enable`** and **POST `/api/v1/redis/users/{username}/disable`** require a session cookie, the `redis.provision` capability, and CSRF (`requireMutation`). They are not `redis.destructive`. Username path validation matches GET inspect (`parseRedisUsernameParam`). There is no JSON body. `GET`, `PUT`, `PATCH`, and `DELETE` on these two paths are `405` `method_not_allowed`. `POST /api/v1/redis/users/{username}` (no suffix) stays `405`.

The adapter reads the user (`GetUser`), then issues one `ACLSetUser` with only `on` or `off`. It does not send `reset`, `resetpass`, `resetkeys`, `resetchannels`, `nocommands`, `-@all`, `~…`, or `>…`. Protected names return `403` without SETUSER. A missing user returns `404` without SETUSER. `custom` / `limited` users may be toggled. Already-on enable and already-off disable still call SETUSER and still return `200`.

Disable then sends `CLIENT KILL USER`, because Redis checks a user only when a connection begins. `connections_ended` in its answer is how many ended. It is missing when Redis did not do it; the user is off all the same.

Success `200` is inspect detail (same `user` fields as GET detail) plus `request_id`. No `state`, `credential`, `reason`, or password keys. `Cache-Control: no-store`.

| Status | Code | When |
|---|---|---|
| 401 | `unauthorized` | Missing session. No `user`. |
| 403 | `csrf_invalid` | Origin or CSRF failure. |
| 400 | `validation_error` | Invalid username path. No Redis. Raw param not echoed. |
| 403 | `protected_resource` | Reserved or configured administrator. No SETUSER. Failure audit. |
| 404 | `not_found` | Redis has no user of this name. Message `Not found`. No SETUSER. Failure audit. |
| 503 | `dependency_unavailable` | Nil adapter, `ErrNotConfigured`, Redis failure, or audit insert fail after SETUSER. No `reason` key. Never Redis `ERR` / `err.Error()` / `>password`. |
| 503 | `outcome_unknown` | The answer of Redis got lost: **Redis did not answer in time. The change may have been made. Load the users again before you repeat it.** Audit outcome `no_answer`. |

Actions are `redis.user.enable` / `redis.user.disable`; target is the username; metadata is `username` and `persisted`, for disable also `connections_ended`. If SETUSER succeeds but the audit insert fails, the handler returns `503` and does not return `user`.

**GET `/api/v1/redis/users/{username}/refused` (REDIS-012).** Session cookie and `redis.read`. It reads the user and `ACL LOG`, and writes no audit event.

```json
{
  "refused": [
    { "reason": "command", "command": "subscribe", "printable": true, "in_script": false, "count": 12, "first_at": "…", "last_at": "…", "can_allow": true },
    { "reason": "key", "command": "get", "name_start": "session:…", "printable": true, "in_script": false, "count": 3, "first_at": "…", "last_at": "…", "can_allow": false }
  ],
  "request_id": "<32 lowercase hex>"
}
```

At most 20, the latest first, with everything that is alike as one. `reason` is `command`, `key`, `channel`, or `auth` for a sign-in with a wrong password or while the user was off. `can_allow` is `true` for a command of the allow-list. What the present rules allow is left out, and so is `client|setinfo`, with which a library tells its own name at every connection and does not wait for a yes. `name_start` is the name of the key or channel up to its first colon and 40 characters at most, never the whole of a longer one, because the rest can be a session token. Redis keeps at most 128 entries of all users together, and none from before its last start. `below_prefix` is `true`, and otherwise missing, for a name that begins with the prefix of the user and was refused all the same: for `psubscribe` that is a pattern that does not stand in the rules of the user, which Redis compares letter by letter. Without the right to `ACL LOG` the answer is `403` `forbidden`. When a name in the log is so long that the answer of Redis is larger than 16 MB, it is `409` `conflict`, and the message names the command that empties the log.

**GET `/api/v1/redis/users/{username}/keys` (REDIS-013).** Session cookie and `redis.read`. It goes through the names of all databases with `SCAN`, for 2 seconds or 2,000,000 names at most, and asks for the size of up to 2,000 of the keys it found.

```json
{ "prefix": "project_a:", "keys": 1204, "bytes": 3565158, "complete": true, "databases": [0, 1], "others": ["project_a_admin"], "request_id": "<32 lowercase hex>" }
```

`bytes` is reckoned from the sample. `complete` is `false` when there was no time to see every key; there can be more then. `databases` hold such keys. `others` are users whose prefix covers some of them too. A user whose keys do not lie below one prefix is `409` `conflict`, a protected one `403` `protected_resource`.

**POST `/api/v1/redis/users/{username}/keys/clear` (REDIS-013).** Session cookie, `redis.destructive`, CSRF, and the switch `redis_key_delete`. Body: `{"prefix_confirmation":"project_a:","owner_password":"…"}`. It deletes every key below the prefix in all databases with `UNLINK`, 500 at a time, for 60 seconds at most, and goes on when the browser is gone.

Answer `200`: `{"deleted":1204,"complete":true,"request_id":"…"}`. `complete` is `false` when the time ended first: the same call goes on. The switch that is off is `403` `forbidden`, a wrong password `403` `reauth_required`, a prefix that is not that of the user `409` `conflict` with `fields.prefix_confirmation`, and nothing was deleted then. When Redis stops answering in between, it is `503`, and the message says how many are gone. The action is `redis.keys.clear`; target is the username. It is recorded as `started` before the first key goes, with `username`, and at the end with `username`, `key_pattern`, `deleted` and `complete`. When the start cannot be recorded, nothing is deleted and the answer is `503`.

**POST `/api/v1/redis/users/{username}/credentials/rotate`** requires a session cookie, the `redis.credentials` capability, and CSRF (`requireMutation`). It is not `redis.destructive` and does not require owner reauthentication. Username path validation matches GET inspect (`parseRedisUsernameParam`: 1–64 `[A-Za-z0-9_-]`), not the create regex. The body is optional: `{"end_connections":true}` also ends the connections that this user has open, which otherwise go on with the old password until they close. `connections_ended` in the answer is how many; it is missing when none were to end or when Redis did not do it. Any other field is `400`; nobody supplies the password. `GET`, `PUT`, `PATCH`, and `DELETE` on this path are `405` `method_not_allowed`. There is no `POST /api/v1/redis/users/{username}/rotate` alias. `POST /api/v1/redis/users/{username}` (no suffix) stays `405`. The probe uses a 2s timeout. Responses are `Cache-Control: no-store`.

The service generates the password with `GeneratePassword()` (24 bytes, `base64.RawURLEncoding`, 32 characters — same as create) and does not accept a client password. The adapter reads the user (`GetUser`) first because `ACL SETUSER` upserts (that read is also the returned `user`, so a failed read-back cannot hide the new password), then issues one `ACLSetUser` with only `resetpass` and `>password`. It does not send `reset`, `resetkeys`, `resetchannels`, `nocommands`, `-@all`, `on`/`off`, or `~…`, and does not call `ACLGenPass`, or generic `Do`. `CLIENT KILL USER` follows only with `end_connections`. Protected names return `403` `protected_resource` without SETUSER. A missing user returns `404` `not_found` with message `Not found` without SETUSER. `custom` / `limited` / disabled users may be rotated.

Success `200` when SETUSER and the success audit both succeed:

```json
{
  "resource": { "type": "redis_user", "name": "project_a" },
  "user": { "username": "project_a", "enabled": true, "key_pattern": "project_a:*", "preset": "cache-read-write", "protected": false, "rule_fidelity": "exact", "commands": ["echo", "get", "ping"], "categories": [], "channels": [], "by_hand": [] },
  "credential": { "username": "project_a", "password": "<plaintext>", "one_time": false, "urls": { "primary": "redis://project_a:<plaintext>@127.0.0.1:6380/0", "reach": "server" } },
  "acl_persisted": true,
  "request_id": "<32 hex>"
}
```

`user` is inspect detail (same fields as GET detail / enable). There is no `state` key. The password is [saved](#saving-the-redis-password) in place of the one before, and `one_time` says whether that worked, as on create. `credential.urls` holds `primary`, `reach` and, as on create, `containers`. With `REDGRES_REDIS_PUBLIC_HOST` and `REDGRES_REDIS_PUBLIC_PORT` it is `rediss://` + URL-encoded userinfo + `host:port` + `/0`. Without them it names the scheme, host and port of the administrator URL, where Redgres itself reaches Redis, and never its user or password. `reach` is `server` for a loopback host and `network` otherwise. Errors never include `err.Error()`, Redis `ERR` text, `>password`, passwords, URLs, or hashes. There is no `reason` key.

| Status | Code | When |
|---|---|---|
| 401 | `unauthorized` | Missing session. No `credential`, `user`, or `state`. |
| 403 | `csrf_invalid` | Origin or CSRF failure. |
| 400 | `validation_error` | Invalid username path. No Redis. Raw param not echoed. |
| 403 | `protected_resource` | Reserved or configured administrator. No SETUSER. Failure audit. |
| 404 | `not_found` | Redis has no user of this name. Message `Not found`. No SETUSER. Failure audit. |
| 503 | `dependency_unavailable` | Nil adapter, `ErrNotConfigured`, Redis failure, public-URL build failure, or audit insert fail after SETUSER. No `reason` key. Never Redis `ERR` / `err.Error()` / `>password`. |
| 503 | `outcome_unknown` | The answer to SETUSER was lost, and the user in Redis does not have the new password or did not answer either. Redis may still set it. Audit outcome `no_answer`. |

The action is `redis.user.rotate`; target is the username; metadata is `username` and `persisted`, and `connections_ended` when it ended some. Passwords, URLs, and CSRF values are never audited. If SETUSER succeeds but the audit insert fails, the handler returns `503` and does not return `credential`, `password`, or `user`; the copy is that of create, with **The password was changed.** in front. Rotation invalidates the previous password immediately. When the answer of Redis to SETUSER is lost, the service looks for the hash of the new password with `ACL GETUSER` for up to 10 seconds more, and goes on when it is there. If the response is lost, reveal shows the new password; when it was not saved, rotate again.

**GET `/api/v1/redis/users/{username}/connection` (REDIS-011).** Session cookie and `redis.read` (not `redis.credentials`). No CSRF. No query parameters. Other methods on `/connection` (no `/reveal`) are `405` `method_not_allowed`. The username is checked as on GET inspect. It decrypts nothing and writes no audit event. Responses are `Cache-Control: no-store`.

```json
{
  "username": "project_a",
  "saved_credential": { "status": "present", "reason": "" },
  "masked_url": "redis://project_a:********@127.0.0.1:6380/0",
  "masked_containers_url": "redis://project_a:********@redgres-redis:6379/0",
  "reach": "server",
  "request_id": "<32 lowercase hex>"
}
```

| `saved_credential.status` | `reason` | Meaning |
|---|---|---|
| `present` | `""` | The vault has a password for this user. Whether Redis still takes it is checked by reveal, not here |
| `missing` | `""` | The vault has none, or is one from 1.3 without the table |
| `not_available` | `vault_unavailable` | The vault did not answer |
| `not_available` | `not_configured` | There is no vault: no PostgreSQL is set up, or the key of the vault is missing. No password is ever saved there |

`masked_url` and `reach` do not depend on that. They name the same place as `credential.urls` of create, and are **omitted** only when the address of Redis is not known. `masked_containers_url` is `credential.urls.containers` with stars for the password; it is omitted where Redis is not on the network `redgres` (`REDGRES_REDIS_CONTAINER_ADDRESS`).

Unlike the list and the details, this route has no `state`: Redis that is not set up or does not answer is `503` `dependency_unavailable`. An invalid username is `400`, a protected user `403` `protected_resource`, an unknown one `404` `not_found`.

**POST `/api/v1/redis/users/{username}/connection/reveal` (REDIS-011).** Session cookie, `redis.credentials` (not `redis.read`), and CSRF (`requireMutation`). Other methods on `/reveal` are `405` `method_not_allowed`. A body is ignored. No owner password is asked (AUTH-006 does not apply). Responses are `Cache-Control: no-store`.

**Check order:**

1. Middleware: session, `redis.credentials`, CSRF.
2. Path username parse. Invalid → `400` `validation_error`, no Redis, no vault.
3. A protected user → `403` `protected_resource`, no Redis. The user is read: an unknown one → `404` `not_found`, **Not found**; no Redis → `503` `dependency_unavailable`.
4. The vault. No row for this user → `404` `not_found`, **Redgres has no password for this user that works. Rotate makes a new one**. No vault, no key, no answer, or a row that cannot be decrypted → `503` `dependency_unavailable`, **The saved passwords are unavailable**.
5. The user is read again: the SHA-256 of the saved password is compared with the hashes of this user. None fits → the same `404` as in step 4. So a password that somebody changed with `redis-cli`, or that came back with an old backup, is never shown. A user that is turned off still has its password.
6. Audit `redis.user.reveal` with metadata `username`. When it cannot be written → `503`, and the password is **not** returned. Then `200`.

Success `200`:

```json
{
  "resource": { "type": "redis_user", "name": "project_a" },
  "credential": {
    "username": "project_a",
    "password": "<plaintext>",
    "one_time": false,
    "urls": { "primary": "redis://project_a:<plaintext>@127.0.0.1:6380/0", "reach": "server" }
  },
  "request_id": "<32 lowercase hex>"
}
```

`urls` as on create. MCP tools: `redgres_redis_user_connection` and `redgres_reveal_redis_user_password`. In the interface: [UX.md, Connection URL](UX.md#connection-url).

**GET `/api/v1/redis/presets`** requires a session cookie and the `redis.read` capability, and does not require CSRF. There is no Redis call and no audit event. The handler returns `200` even when the Redis adapter is nil or not configured. Other methods are `405` `method_not_allowed`. Missing session is `401` `unauthorized` with no `presets` or `state` keys. This GET is not a credential-bearing route.

The catalog is the six named create grant sets in this order: `app`, `cache-read-write`, `read-only`, then `queue-worker` `lists`, `streams`, and `sorted-sets`. `commands` are unique-sorted lowercase and byte-equal to the create `+CMD` grant set. There is no `custom` entry and no `state` or `reason`. `presets` is an array, never `null`. `queue_kind` is omitted except on `queue-worker` rows.

Success `200`:

```json
{
  "presets": [
    { "preset": "app", "commands": ["..."] },
    { "preset": "cache-read-write", "commands": ["..."] },
    { "preset": "read-only", "commands": ["..."] },
    { "preset": "queue-worker", "queue_kind": "lists", "commands": ["..."] },
    { "preset": "queue-worker", "queue_kind": "streams", "commands": ["..."] },
    { "preset": "queue-worker", "queue_kind": "sorted-sets", "commands": ["..."] }
  ],
  "request_id": "<32 lowercase hex>"
}
```

**GET `/api/v1/redis/commands`** requires a session cookie and the `redis.read` capability, and does not require CSRF. There is no Redis call and no audit event. The handler returns `200` even when the Redis adapter is nil or not configured. Other methods are `405` `method_not_allowed`. Missing session is `401` `unauthorized` with no `commands` or `state` keys. This GET is not a credential-bearing route.

`commands` is the unique-sorted lowercase allow-list and is byte-equal to `AllowedCommands()` and to the preset `app`. `groups` holds the same commands in parts that belong together: `connection`, `server`, `keys`, `strings`, `bits`, `hashes`, `lists`, `sets`, `sorted-sets`, `streams`, `transactions`, `scripts`, `messages`. The arrays are never `null`. There is no `state`, `reason`, or `preset` key.

Success `200`:

```json
{
  "commands": ["append", "bitcount", "bitpos"],
  "groups": [{ "id": "connection", "commands": ["ping", "echo"] }],
  "request_id": "<32 lowercase hex>"
}
```

**DELETE `/api/v1/redis/users/{username}` (REDIS-008 / AUTH-006).** Session cookie, `redis.destructive` capability, and CSRF (`requireMutation`). It is not `redis.provision` or `redis.credentials`. Username path validation matches GET inspect (`parseRedisUsernameParam`: 1–64 `[A-Za-z0-9_-]`). Invalid usernames return `400` `validation_error` without querying Redis and without echoing the raw parameter. The probe uses a 2s timeout (`redisUsersTimeout`). Responses are `Cache-Control: no-store`. There is no `REDGRES_FEATURE_REDIS_USER_DELETE` flag. There is no `POST /api/v1/auth/reauth` and no short-lived reauth grant (that needs a future ADR). Collection `DELETE /api/v1/redis/users` stays `405`. Item `POST` and `PUT` (no suffix) stay `405`. Enable/disable/rotate suffixes are unchanged.

`DisallowUnknownFields` applies. Unknown fields (including `password`, `username`, `reason`) return `400` `validation_error` with message `Unknown field`.

Body:

```json
{ "username_confirmation": "project_a", "owner_password": "<owner password>" }
```

**Check order:**

1. Middleware: session, capability, CSRF.
2. Path username parse.
3. JSON decode.
4. `username_confirmation` **exact** match to the parsed path username. Mismatch or empty → `400` `validation_error` with `fields.username_confirmation`, message `Type the exact Redis username to confirm deletion`, no Redis.
5. AUTH-006: the separate persistent username + effective-client-IP reauth throttle atomically reserves a failure before `Verify` / `VerifyUnknown`. Wrong password and missing owner both perform password-cost work (after a successful reserve), persist a reauth failure, and return the same `403` `reauth_required`, message `Owner password is incorrect`, with failure audit action `redis.user.delete` metadata `username` only (never `reason: reauth`, never the password) and **no Redis**. Five recent failures cause subsequent attempts to return `429` `rate_limited` plus `Retry-After` without hashing; SQLite lookup or attempt-persistence failure returns `503` `dependency_unavailable`. Reauth rows are separate from login and IP-spray counts.
6. `Service.DeleteUser`: protected (`default`, `admin`, `redact_admin`, configured admin `EqualFold`) → `403` `protected_resource`, message `This Redis user is protected`, failure audit, **no** `ACL DELUSER`. Then `GetUser`; missing → `404` `not_found`, message `Not found`, failure audit, no DELUSER. Then one `ACLDelUser` (go-redis `ACLDelUser(ctx, username) *IntCmd` → `(int64, error)`). `n == 0` → `404` `Not found`, failure audit. Redis/adapter errors → `503` `dependency_unavailable` (same operator copy as other Redis mutations), or `outcome_unknown` as in the tables above when the answer got lost, never `err.Error()`, never `owner_password`.
7. The saved password of the user is deleted from the vault (`DELETE FROM public.redis_credentials WHERE username = $1`), with 5 seconds at most. When that fails, the log says so and the answer stays the same; reveal never shows what is left, because Redis no longer knows the user, or a new one of that name has another password.
8. Success audit (`redis.user.delete`, metadata `username` and `persisted`) then `200`. Audit insert fail after DELUSER → `503` `dependency_unavailable` (user already gone; same fail-closed pattern as create/rotate).

Redis commands on this path: `ACL GETUSER` (existence) + `ACL DELUSER` + `ACL SAVE`. No `ACL SETUSER`, `CLIENT KILL`, `KEYS`, `DEL`, `FLUSH*`, generic `Do`. Official Redis `ACL DELUSER` deletes the user, terminates that user’s connections, cannot remove `default`, and returns the count deleted. Keys are not deleted.

Success `200`:

```json
{ "acl_persisted": true, "request_id": "<32 lowercase hex>" }
```

No `ok`, `user`, `state`, `credential`, `reason`.

Delete in the interface: [UX.md, Redis ACL users](UX.md#enable-disable-rotate-delete).

### Keys and values ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md))

The keys of the logical database that the administrative URL names. A key is addressed by `id`, the unpadded base64url form of its raw name, because names can hold any bytes. `name` is for reading. `printable` is `false` when the bytes are not valid UTF-8 or hold control characters (values may hold line feeds and tabs). The text is then a quoted, escaped form such as `"\xff\x00"`, which is not the value and must not be edited or sent back. Capability `redis.read` for GET, `redis.destructive` + CSRF for changes.

**GET `/api/v1/redis/keys/groups?prefix=`** groups the keys below a prefix at the next `:`: `{"prefix":"","groups":[{"prefix":"storefront:","printable":true,"count":812,"deeper":true}],"single":3,"scanned":20000,"db_size":58213,"complete":false,…}`. `single` counts the keys without a further `:`. It reads at most 20,000 keys or 2 seconds; `complete` is `false` when keys were left out. At most 200 groups, largest first; further groups also make `complete` `false`. `scanned` is counted in steps of 1,000 and never exceeds `db_size`. A group that is not `printable` cannot be opened by its prefix.

**GET `/api/v1/redis/keys?prefix=&q=&type=&cursor=&limit=`** lists keys. `prefix` and `q` are plain text of at most 1,024 bytes; `q` is found anywhere in the name and upper and lower case differ. `type` is one of `string`, `hash`, `list`, `set`, `zset`, `stream`; `limit` 1 to 200, default 50. Answer: `{"keys":[{"id","name","printable","type","ttl_ms","size_bytes","length","preview"}],"cursor":"…",…}`. `ttl_ms` is `null` without an expiry. `length` is the number of entries, or bytes for a string. `preview` is the start of a string (120 characters), else `null`. An empty `cursor` means that everything was read. The keys come in the order of their names when the database has at most 20,000 keys, their names together are at most 4 MiB and Redis lists them within 2 seconds. Otherwise they come in the order in which Redis finds them, and a page can hold fewer keys than `limit`, or none, because one request also reads at most 20,000 keys or 2 seconds.

A listing keeps the order it started with, so a cursor in the order of names stays in it when the database grows past 20,000 keys. When it grows so far that the names can no longer be sorted, that cursor is `400` **Invalid cursor** and the listing starts again. A cursor also belongs to its `prefix`, `q` and `type`; any other use, and a cursor of an earlier release, is the same `400`.

A cursor holds no names. In the order of names it holds hashes of the last 50 names of the page, made with a random secret of the running process, and two numbers: how many names were passed and how many were left. The next page starts behind the last of those names that still exists. When none is left, or Redgres was restarted in between, the numbers decide, so a listing always moves on, even past keys that are replaced all the time. A key that exists the whole time can then appear twice, or be left out when many keys in front of it came or went in the same moment. In all other cases no lasting key is left out. A key can also appear twice when Redis resizes its key table in between, so join pages by `id`.
Module types and unknown types are listed with their type name, `length` 0 and no value. When the names of a single step of the scan are more than 16 MB, this request and `groups` are `409` `conflict` **Some of these keys have names too long to list. Redgres takes in at most 16 MB of names at once. Search for a prefix that leaves them out.**

**GET `/api/v1/redis/keys/value?id=&cursor=`** answers `{"key":{…as above},"text":"…","cut":false,"printable":true,"entries":[{"field","value","cut","printable"}],"cursor":"…",…}`. `text` is set for a string (at most 256 KiB, else `cut` is `true`) and `null` for the other types; the outer `cut` and `printable` describe `text`, while `key.printable` describes the name. `entries` is set for the other types and `[]` for a string, at most 100 at a time and fewer when they are large: `field` is the hash field, list index, sorted-set member or stream ID, and is `null` for a set; `value` is the value, the score, the member, or the stream fields as JSON text. An entry value is cut at 8 KiB. Redgres takes in at most 16 MB and 400,000 items for one request to Redis; a field and its value are two items. The page ends before an entry that is larger, and the next page is `409` `conflict` **The next entry of this key is too large: over 16 MB, or about 200,000 fields. Redgres does not load it.** The exact limit follows from the items: an entry of a stream with 199,998 fields is still read. A page also ends early when its entries hold a lot of data or very many fields. `printable` of an entry covers both `field` and `value`. A key that does not exist is `404` **This key no longer exists.**

**PATCH `/api/v1/redis/keys/value`** (`redis_key_edit`): `{"id":"…","type":"hash","owner_password":"…","changes":[{"op":"set","field":"…","value":"…","expected":"…"},{"op":"remove","field":"…"}]}`, at most 100. `type` is the type that was read; a key that has another type now is the same `409` as a changed value. `expected` is the value that was read; it is compared inside `WATCH`/`MULTI`, and any difference refuses everything with `409` **This key changed since you loaded it. Nothing was saved. Discard your changes to see it as it is now.** For a string `field` is left out. Without `expected`, `set` adds a new hash field or sorted-set member and is refused when it exists; `remove` then only checks that the entry exists, which is the way to remove a value that is cut or not printable. A field may appear once per request. Strings and lists take `set` and need `expected`; hashes and sorted sets `set` and `remove`; sets `set` (add) and `remove` with the member in `field`; streams `remove`. Scores are decimal numbers or `inf`/`-inf`; `nan` is refused. Expiry times of the key and of hash fields are kept; a hash field with less than a second left counts as changed. Answer `{"changed":2,"exists":true,…}`; `exists` is `false` when the last entry was removed, because Redis then deletes the key. The request is limited to 64 KiB including `expected`, so a string of more than about 30 KB cannot be saved here (`400` **Request body is too large**).

**PATCH `/api/v1/redis/keys/expiry`** (`redis_key_edit`): `{"id":"…","owner_password":"…","ttl_seconds":3600}`, 1 second to 100 years; `null` removes the expiry. Answer `{"ttl_ms":3600000,…}`. A key that is gone is the same `409`.

**DELETE `/api/v1/redis/keys`** (`redis_key_delete`): `{"ids":["…"],"owner_password":"…"}`, 1 to 500. Answer `{"deleted":3,…}`; keys that were already gone are not counted.

**Refusals.** A switch that is off is `403` `forbidden` before the body is read: **Changing Redis keys is turned off.** or **Deleting Redis keys is turned off.** A wrong password is `403` `reauth_required`. When Redis denies a command or key to the administrative user, the answer is `403` `forbidden` **Redis does not allow this for the administrative user of Redgres.** When Redis refuses a write, for example because it is full, it is `503` **Redis refused the change. Nothing was saved.** When the answer to a write is lost, it is `503` **Redis did not answer in time. Load the key again to see whether the change was saved.** Everything else, and a server without Redis, is `503` **Redis is unavailable**.

Values are project data and can be secrets. They are `no-store`, never logged, never audited and never part of search. The audit target is the first part of the name (`storefront:*`), and only when it looks like the name of a group: 1 to 16 letters of one case, `_` or `-`, starting with a letter. Anything else is recorded as `*`. A deletion over several groups has the target `*`. Metadata is `type`, `set` and `removed` for an edit, `type` for an expiry, `requested` and `deleted` for a deletion.

## Credential payload

Credential-bearing response shape:

```json
{
  "resource": { "type": "redis_user", "name": "project_a" },
  "credential": {
    "username": "project_a",
    "password": "shown-only-in-this-response",
    "urls": { "primary": "redis://project_a:...@127.0.0.1:6380/0", "reach": "server" },
    "one_time": false
  },
  "request_id": "..."
}
```

`one_time` is `false` when the password lies encrypted in the vault and a reveal route can show it again. That is always so for PostgreSQL. For Redis it is `true` when the password [could not be saved](#saving-the-redis-password). The response receives no-store handling either way.

## Audit actions

Every action there is. The metadata keys each may carry are in `internal/audit/audit.go`; anything else is refused.

```text
owner.create, owner.login, owner.login.code, owner.logout, owner.password_change, owner.replace
owner.confirm, owner.two_step.on, owner.two_step.off, owner.recovery_codes.new
apikey.create, apikey.delete, apikey.use, apikey.many_addresses, apikey.refused
settings.change, settings.storage
alerts.way.add, alerts.way.change, alerts.way.remove, alerts.settings, alerts.life, alerts.test
postgres.database.create, postgres.database.duplicate, postgres.database.drop
postgres.database.truncate, postgres.table.truncate
postgres.rows.insert, postgres.rows.update, postgres.rows.delete
postgres.credential.reveal, postgres.credential.rotate, postgres.role.limit
postgres.access
postgres.extension.install, postgres.extension.on, postgres.extension.off, postgres.extension.load
postgres.extension.update
postgres.activity.cancel, postgres.activity.end
redis.user.create, redis.user.update, redis.user.enable, redis.user.disable
redis.user.reveal, redis.user.rotate, redis.user.delete
redis.keys.update, redis.keys.expire, redis.keys.delete, redis.keys.clear
backup.run, backup.schedule, backup.stop, backup.delete, backup.download
backup.restore, backup.restore.everything, backup.exchange, backup.kept.delete
backup.file.send, backup.file.forget, backup.file.open
backup.copies, backup.copies.key, backup.copies.test, backup.copies.send, backup.copies.password
domain.token.set, domain.oauth.client, domain.oauth.connect
domain.apply, domain.access.allow, domain.tls.issue, domain.confirm_reachable, domain.disconnect
domain.manual.apply, domain.manual.verify, domain.manual.access
tools.launch, tools.pgadmin.reveal
terminal.open, terminal.end, terminal.password
server.update, server.clean, server.restart, server.reboot, server.upgrade
```

Audit metadata may include names, preset, prefix, counts, operation ID, and safe failure category. It must not include passwords, full URLs, ciphertext, session/CSRF values, token files, raw database errors, SQL text containing values, or Authorization/Cookie headers.
