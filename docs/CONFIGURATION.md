# Configuration reference

Core keys, the PostgreSQL administrative connection keys, the optional legacy vault secret file, the Redis URL-file / plaintext-override / optional public host-port / expected-series keys, and the optional expert tool-link hrefs listed as implemented below are loaded by `internal/config`. Remaining feature-gate and URL-generation keys remain target. Production startup that fails when vault rows exist and the vault secret file is missing remains outstanding. Machine-checked reference generation from the config struct is still outstanding.

## Core

Status: implemented in `internal/config`.

| Variable | Required in production | Example | Rule |
|---|---:|---|---|
| `REDGRES_ENVIRONMENT` | Yes | `production` | `development` or `production`; controls fail-closed validation, not authorization |
| `REDGRES_ADDRESS` | Yes | `127.0.0.1:8790` | Production must be loopback unless an ADR approves a trusted private bind |
| `REDGRES_BOOTSTRAP_ADDRESS` | No | `0.0.0.0:8989` | Optional first-run bootstrap listener (PRD OPS-008, ADR-012). Empty disables it (fail-closed). May bind a non-loopback address (the ADR-012 exception, source-restricted by `REDGRES_BOOTSTRAP_ALLOW_FROM` and the firewall rather than the bind). Must be a distinct `host:port` from `REDGRES_ADDRESS`; validation errors never echo the value. After confirm-reachable (or TTL persist), `bootstrap.closed` next to SQLite skips this listener even if the env value is still set; confirm rewrites the env file to empty. |
| `REDGRES_BOOTSTRAP_TTL` | No | `30m` | Bootstrap hard-cap auto-close; must be positive. The listener closes itself after this duration even if setup is abandoned. TTL also writes `bootstrap.closed` so a later systemd restart does not reopen `:8989`. The finish report prints the closing time and the SSH way back in. Process SIGTERM does not persist close (crash/restart during setup can reopen until TTL or confirm). |
| `REDGRES_BOOTSTRAP_ALLOW_FROM` | No | `203.0.113.10` | Comma-separated IPs or CIDRs allowed to reach the bootstrap listener. Redgres checks the TCP peer address itself, so it works without a firewall; loopback is always allowed; empty allows every source and logs a warning. New installs write the operator IP here and to the UFW rule. The installer takes one IP: this variable from its own environment, else the SSH client address (`SSH_CONNECTION` / `SSH_CLIENT`, also recovered after `sudo`, or `who -m`), else it asks on a terminal. If the IP stays unknown the value is empty and the finish report says who can reach the port. To change it, edit `/etc/redgres/redgres.env`, run `systemctl restart redgres`, and allow the address in UFW if UFW is on. |
| `REDGRES_CLOUDFLARE_TOKEN_FILE` | No | `/var/lib/redgres/secrets/cloudflare-api-token` | Optional path where the per-zone Cloudflare API token is stored (server-side secret, PRD OPS-009). Empty disables the Domain & Network wizard. The value is a path, never the token itself; production must be under `/var/lib/redgres`. Live install/upgrade writes this path; the file is created later when the owner pastes a token. |
| `REDGRES_TUNNEL_TOKEN_FILE` | No | `/var/lib/redgres/secrets/cloudflared-tunnel-token` | Path where apply stores the one-time cloudflared connector token (`0600`, never returned). Must match `LoadCredential=` in `deploy/systemd/cloudflared-redgres.service`. Production path must be under `/var/lib/redgres`. Live install/upgrade writes this path. See [CLOUDFLARED.md](CLOUDFLARED.md). |
| `REDGRES_CLOUDFLARE_OAUTH_CLIENT_FILE` | No | `/var/lib/redgres/secrets/cloudflare-oauth-client.json` | OAuth app `{client_id, client_secret}` pasted by operator (`0600`). Live install/upgrade writes this path. |
| `REDGRES_CLOUDFLARE_OAUTH_TOKEN_FILE` | No | `/var/lib/redgres/secrets/cloudflare-oauth-token.json` | Steady-state OAuth `{access_token, refresh_token, expires_at}` (`0600`, never returned). Live install/upgrade writes this path. |
| `REDGRES_CLOUDFLARE_OAUTH_AUTH_URL` | No | `https://dash.cloudflare.com/oauth2/auth` | OAuth authorization endpoint override. |
| `REDGRES_CLOUDFLARE_OAUTH_TOKEN_URL` | No | `https://dash.cloudflare.com/oauth2/token` | OAuth token endpoint override. |
| `REDGRES_CLOUDFLARE_OAUTH_REVOKE_URL` | No | `https://dash.cloudflare.com/oauth2/revoke` | OAuth revoke endpoint override. |
| `REDGRES_CERTBOT_BIN` | No | `certbot` | Development/direct-issuer override only. The production root helper uses the fixed executable from its sanitized system path. |
| `REDGRES_CERTBOT_DNS_TOKEN_FILE` | No | `/var/lib/redgres/secrets/certbot-dns.ini` | certbot-dns-cloudflare credentials file (never returned). This path is installer-owned and fixed in production so the unprivileged app and root helper cannot diverge. |
| `REDGRES_TLS_ISSUE_REQUEST_FILE` | No | `/var/lib/redgres/tls-issue.request` | Hostnames-only request file for `redgres-tls-issue.path`. This path is installer-owned and fixed in production. Only the full-stack installer sets this and the result file, because only it installs the root helper. On an app-only host both stay unset, and the app-only scripts and updates remove the values an older version wrote. |
| `REDGRES_TLS_ISSUE_RESULT_FILE` | No | `/var/lib/redgres-tls/issue.result` | Atomic helper result/cooldown in the root-owned systemd state directory: `issued` + covered hostnames, or `failed` + an allow-listed reason and optional RFC 3339 retry time. The app can read but cannot replace/delete it. Sibling root files are `active.request`, `cleanup.result`, and the `0600` renewal credential snapshot. |
| `REDGRES_TLS_CERT_DIR` | No | `/etc/ssl/redgres` | Root-helper staging directory; not an application production override. A root-owned `/etc/redgres/tls-targets` manifest limits service updates to the cluster and PgBouncer instance explicitly created by the full-stack installer. |
| `REDGRES_BOOTSTRAP_UFW_REMOVE_CMD` | No | `/usr/libexec/redgres/bootstrap-ufw-remove.sh` | Helper that removes every UFW rule for port 8989 and proves none remain. Only root can run it: confirm-reachable writes `/var/lib/redgres/bootstrap-ufw-remove.requested`, a systemd path unit starts the helper, and Redgres waits for the file to disappear. On failure the file becomes `bootstrap-ufw-remove.failed`. |
| `REDGRES_BASE_URL` | Yes | `https://console.onelifeltd.xyz` | Exact **browser page origin** for cookie/origin checks; production must be `https` except during the ADR-012 bootstrap window (`REDGRES_BOOTSTRAP_ADDRESS` set), when `http` is allowed so the operator can open `:8989`. This is not the listen address. |
| `REDGRES_SQLITE_PATH` | Yes | `/var/lib/redgres/redgres.db` | Must not contain `?`, `#`, `%`, or NUL. Production path must be a file beneath a verified real `/var/lib/redgres` directory (not a lexical prefix check alone); development keeps relative and temporary paths |
| `REDGRES_SESSION_TTL` | No | `12h` | Idle expiry; minimum 5m, maximum 24h |
| `REDGRES_ABSOLUTE_SESSION_TTL` | No | `24h` | Must be >= idle expiry and at most 168h |
| `REDGRES_COOKIE_SECURE` | Yes | `true` | Must be true in production except during the ADR-012 bootstrap window (`REDGRES_BOOTSTRAP_ADDRESS` set), when `false` is allowed for HTTP `:8989`. Confirm-reachable rewrites the env file to `true` and an `https` `REDGRES_BASE_URL`. |
| `REDGRES_LOG_LEVEL` | No | `info` | `debug`, `info`, `warn`, or `error`. Never enables secret/body logging |
| `REDGRES_DEV_ASSET_DIR` | No (rejected) | `./internal/web/dist/app` | Development only; must be an existing directory; rejected in production; must not contain `?`, `#`, or NUL. Empty selects the embedded assets |
| `REDGRES_TERMINAL_SOCKET` | No | `/run/redgres-terminal.sock` | Socket of the root helper behind the terminal ([ADR-016](decisions/ADR-016-terminal-and-logs.md)). Must be an absolute path. The default is the path in `deploy/systemd/redgres-terminal.socket`; change it only where the helper runs without systemd, with `redgres terminal serve --socket PATH`. This setting does not turn the terminal on: only `redgres terminal on`, run as root on the server, does. |
| `REDGRES_LOGS_SOCKET` | No | `/run/redgres-logs.sock` | Socket of the root helper that reads the logs of this server ([ADR-016](decisions/ADR-016-terminal-and-logs.md)). Must be an absolute path. The default is the path in `deploy/systemd/redgres-logs.socket`; change it only where the helper runs without systemd, with `redgres logs serve --socket PATH`. Without a helper the logs page says that it is not available. |
| (no variable) | | | Live stats and server care ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)) have no settings. The stats always run, every ten seconds, and keep one hour in memory. Server care is there when `redgres-care.path` is installed; its files are fixed in `internal/servercare`. |
| `REDGRES_BACKUP_CATALOG` | No | `/var/lib/redgres/backups` | Optional catalog jail directory. Must not contain `?`, `#`, `%`, or NUL (never echo the path). Production must be `/var/lib/redgres` or a path under it. Empty is allowed at Load. The only catalog file is jail-root `current.json`. HTTP DROP loads that file and evaluates the backup gate. `redgres backup run` writes sets, `current.json`, and `status.json` there. Empty turns backups and HTTP DROP off. |
| `REDGRES_BACKUP_KEEP` | No | `7` | Number of newest backup sets to keep, 1–365. The current set, the newest set that passed its restore test and, for each database, the newest set with a good dump of it are kept in addition. |
| `REDGRES_BACKUP_RESTORE_TEST` | No | `true` | Restore every new set into throwaway copies. `false` saves time, memory and disk, but then sets carry no restore evidence and HTTP DROP stays closed. |
| `REDGRES_BACKUP_OFFHOST_COMMAND` | No | `/etc/redgres-offhost/copy` | Absolute path of an owner-supplied executable that copies a set off this host. It runs as root with the set directory as its only argument; exit 0 means copied. It must be in `/etc/redgres-offhost`, owned by root with mode 0700, below directories that only root can write. No arguments, no shell. Empty means no off-host copy. See [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md) section 5. |

## PostgreSQL

Status: administrative connection + protected lists implemented for inventory. Optional pooled-observation port implemented for GET `/api/v1/status` PgBouncer Ping. Optional public URL host and direct port implemented for masked and revealed project URLs. Optional legacy vault secret file implemented for POST reveal.

| Variable | Status | Purpose |
|---|---|---|
| `REDGRES_POSTGRES_HOST` / `PORT` / `DATABASE` / `USER` | Implemented | Direct administrative connection components. Never a full admin DSN on the CLI. Redgres also signs in here as the role of a project to show and change its rows, so `pg_hba.conf` must accept those roles with a password from the address of Redgres. The PostgreSQL packages of Debian and Ubuntu allow this from the same machine by default. |
| `REDGRES_POSTGRES_PASSWORD_FILE` | Implemented | Only password source. Symlinks and non-regular files are rejected. Production also rejects missing, empty, or group/world-readable files. |
| `REDGRES_POSTGRES_SSLMODE` | Implemented | Development default `prefer`. Production requires `require`, `verify-ca`, or `verify-full`. |
| `REDGRES_POSTGRES_SSLROOTCERT` | Implemented | Trusted CA path when verifying |
| `REDGRES_POSTGRES_EXPECTED_MAJOR` | Implemented | Optional identity assertion (`17` or `18`); detected `server_version_num` remains authoritative |
| `REDGRES_POSTGRES_PROTECTED_DATABASES` | Implemented | Additional comma-separated deny set (plus hard-coded `postgres`, `template0`, `template1`, `database_console_vault`, and the admin catalog database) |
| `REDGRES_POSTGRES_PROTECTED_ROLES` | Implemented | Additional owner deny set (plus hard-coded admin/builtin roles and `pg_*`) |
| `REDGRES_POSTGRES_PUBLIC_HOST` | Implemented | Optional host for project `postgresql://` URLs, for a cluster that Redgres did not install or that sits behind another address. It overrides what the console knows about the address ([API.md](API.md#connection-addresses)) and opens nothing by itself. No whitespace, `@`, `/`, or URI scheme. Without it, URLs name where PostgreSQL answers now ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)). Does not mark PostgreSQL configured. |
| `REDGRES_POSTGRES_DIRECT_PORT` | Implemented | Optional TCP port (1–65535) of the direct URL together with `REDGRES_POSTGRES_PUBLIC_HOST`. Default: `REDGRES_POSTGRES_PORT`. Does not mark PostgreSQL configured. |
| `REDGRES_POSTGRES_POOLED_PORT` | Implemented | Optional TCP port (1–65535) with two consumers: (1) PgBouncer console observation on GET `/api/v1/status` (admin host/user/password/TLS; virtual database `pgbouncer`); (2) the port of the **pooled** project URL. No silent `6432`. Live `fresh` PgBouncer writes `6432` only after the installer has configured and health-checked loopback listen. Production `serve` does not require it. Set only when the administrative PostgreSQL connection is otherwise configured (same fail-closed partial-key rule as other `REDGRES_POSTGRES_*` keys). Observation never uses the public URL host. The admin role must be in PgBouncer `admin_users` or `stats_users`. Never a second password file, `pgbouncer_auth`, or `userlist.txt` for the application (the installer may write PgBouncer's own `auth_file` for `auth_user` only). There is no `REDGRES_POSTGRES_PUBLIC_POOLED_PORT`. |
| `REDGRES_LEGACY_VAULT_SECRET_FILE` | Implemented | Optional path to the exact legacy KDF secret (`SESSION_SECRET` bytes). File path only. Not part of `PostgresConfigured` / `postgresAnySet`. Fresh install generates the root-owned source once at `/etc/redgres/secrets/legacy-vault-secret`, preserves it on rerun, and records root-only managed-key metadata that the service cannot forge. A managed source always reaches the app through a read-only systemd credential, regardless of app-writable `redgres.env`; the source path is never written there. The installed unit forces production mode and explicitly clears any unmarked vault env value. A legacy upgrade requires the explicit root-only adoption procedure below; it never trusts service-writable selection. When set in a trusted runtime and PostgreSQL is configured, `postgresadmin.Open` applies fail-closed regular-file/no-symlink checks (`TrimRight` `\r\n`; empty rejected). Production accepts owner-only files, plus only systemd's exact root-owned `0440` `legacy-vault-secret` under the active `/run/credentials/...` directory; other group/world access is rejected. Errors name this env var and never echo contents. Open stores the derived Fernet key on the service and wipes the raw secret. Unset → Open succeeds; POST reveal and POST create return `503`. Does not mark PostgreSQL configured. PG-003 create does not add `REDGRES_POSTGRES_CONNECTION_LIMIT` (role limit is constant 20). |

Development may start without PostgreSQL; list/details then return `503` `dependency_unavailable` and do not fabricate an empty healthy cluster. Production `serve` fails closed if the administrative connection is incomplete or the password file is unusable. Production `serve` does not require `REDGRES_POSTGRES_POOLED_PORT`, `REDGRES_POSTGRES_PUBLIC_HOST`, `REDGRES_POSTGRES_DIRECT_PORT`, or `REDGRES_LEGACY_VAULT_SECRET_FILE`. Connecting **to** the `postgres` catalog database is required; listing or detailing that database is forbidden. Without a pooled port there is no pooled URL.

### One-time legacy vault adoption

Use this only when an older working installation already has `REDGRES_LEGACY_VAULT_SECRET_FILE` and no `/etc/redgres/secrets/legacy-vault-secret.managed` marker. The old file is commonly `redgres:redgres 0600`, so it is not itself eligible to become root authority. Replace the first example path with that exact existing source; do not rotate or substitute different bytes:

```bash
legacy_vault_source='/absolute/path/currently-set-in-redgres.env'
sudo systemctl stop redgres
sudo test -f "${legacy_vault_source}"
sudo test ! -L "${legacy_vault_source}"
sudo test -d /etc/redgres
sudo test ! -L /etc/redgres
sudo install -d -o root -g redgres -m 0750 /etc/redgres /etc/redgres/secrets
sudo install -o root -g root -m 0600 "${legacy_vault_source}" /etc/redgres/secrets/legacy-vault-secret.staged
sudo install -o root -g root -m 0600 /dev/null /etc/redgres/secrets/legacy-vault-secret.adopt
printf '%s\n' '/etc/redgres/secrets/legacy-vault-secret.staged' | sudo tee /etc/redgres/secrets/legacy-vault-secret.adopt >/dev/null
sudo chown root:root /etc/redgres/secrets/legacy-vault-secret.adopt
sudo chmod 0600 /etc/redgres/secrets/legacy-vault-secret.adopt
```

Then rerun `upgrade.sh`. The installer validates and descriptor-pins the root-owned manifest and staged source without printing either content, separately pins the configured owner-only legacy source, and requires both files to contain identical bytes. It copies the staged bytes to the canonical root source, creates the managed marker, and removes the one-time manifest. It aborts before its own service-quiesce transaction when the manifest is missing, unsafe, differs from the configured source, or collides with different canonical bytes; because the procedure stopped the service first, run `sudo systemctl start redgres` if the upgrade exits before restoring it. After the upgraded UI passes Create → Reveal → Drop, remove only the staging copy with `sudo rm -f /etc/redgres/secrets/legacy-vault-secret.staged`; never remove the canonical source or marker.

These are application connection settings, not authority to install PostgreSQL or change extensions. Installer-only lifecycle values such as `POSTGRES_MODE`, `POSTGRES_MAJOR`, `PGBOUNCER_MODE`, `POSTGRES_EXTENSION_POLICY`, and `POSTGRES_EXTENSION_PLAN_FILE` live in the protected install configuration and are validated under [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md). The main installer dry-run now syntax-validates exactly those five keys from a trusted, descriptor-pinned file: one `KEY=VALUE` per line, optional empty lines and `#` comments, no duplicate or unknown keys, no `export` syntax, maximum 64 KiB. Values are inert bytes and are never sourced, evaluated, interpolated, exported, or printed. This Partial parser does not yet apply config values, define precedence over CLI selections, or perform the per-key domain validation required before mutation. The application environment never accepts package names, repositories, arbitrary extension SQL or preload libraries.

Never accept a full admin DSN on the CLI. If a DSN file is supported, parse/redact it and give it the same protection as a password.

## Redis

Status: administrator URL file + plaintext override implemented for Ping health, GET `/api/v1/redis/status` metrics, ACL inspect, and POST `/api/v1/redis/users` create. `skip_verify` is rejected. Optional public host/port are implemented for generated project URLs. Expected series is implemented as an identity guard.

| Variable | Status | Purpose |
|---|---|---|
| `REDGRES_REDIS_ADMIN_URL_FILE` | Implemented | Path to a regular, non-symlink file containing one `redis://` or `rediss://` admin URL. File path only; a raw URL as the env value is rejected. No `REDGRES_REDIS_ADMIN_URL` fallback. Production `serve` fails closed if the file is missing, empty, unreadable, group/world-readable, replaced while opening, or not regular. Development may start without Redis; GET `/status` and GET `/api/v1/redis/status` then report `not_configured`. `skip_verify=true` / `1` (go-redis `ParseURL` `InsecureSkipVerify` on `rediss`) is rejected in every environment as `REDGRES_REDIS_ADMIN_URL_FILE: invalid value`; the error never echoes the URL or password. |
| `REDGRES_REDIS_ALLOW_PLAINTEXT` | Implemented | Default false. `redis://` to non-loopback requires true. Loopback `redis://` is allowed without it. `rediss://` is always accepted. |
| `REDGRES_REDIS_PUBLIC_HOST` | Implemented | Optional host for the `rediss://` URLs of Redis ACL users, together with the next key. Without both, URLs name where Redgres itself reaches Redis. No whitespace, `@`, `/`, or URI scheme. |
| `REDGRES_REDIS_PUBLIC_PORT` | Implemented | Optional TCP port (1–65535) for the same URLs. No silent default. |
| `REDGRES_REDIS_EXPECTED_SERIES` | Implemented | Optional identity assertion (`8.2` or `8.8`); detected `INFO server` `redis_version` remains authoritative. Empty is allowed. Any other value fails `Load` and names this env var (never echoes the value). Setting it without `REDGRES_REDIS_ADMIN_URL_FILE` fails closed (same partial-key pattern as `REDGRES_POSTGRES_EXPECTED_MAJOR`). It cannot widen the release-owned matrix in [COMPATIBILITY.md](COMPATIBILITY.md). |

Plain `redis://` to non-loopback is rejected unless the explicit private-path override is true. Public generated URLs use `rediss://`. Validation errors name the environment variable and never echo the URL, userinfo, or host from the secret file.

Supported service versions are defined by the Redgres release and [COMPATIBILITY.md](COMPATIBILITY.md), not by environment configuration. Expected-version settings detect connection to the wrong server; they cannot make an unsupported version supported. PostgreSQL is detected with `SHOW server_version_num`, Redis from `INFO server`, and PgBouncer with `SHOW VERSION`, followed by required capability checks.

## UI/tool links

Status: optional pgAdmin and RedisInsight public hostnames implemented for GET `/api/v1/session` and GET `/api/v1/status` presence. Opening uses POST launch + a loopback tool gate ([ADR-014](decisions/ADR-014-expert-tool-launch.md)). Redgres never fetches, pings, proxies, or iframes these URLs at Load or on GET `/status`, and never proxies them on the console origin.

| Variable | Status | Purpose |
|---|---|---|
| `REDGRES_PGADMIN_URL` | Implemented | Optional absolute public hostname for the expert pgAdmin tool. Empty/unset is valid. Production `serve` does not require it. Independent of `REDGRES_REDISINSIGHT_URL`. Full-stack Domain apply writes `https://pgadmin.{zone}` into the env file and the running process. |
| `REDGRES_REDISINSIGHT_URL` | Implemented | Optional absolute public hostname for RedisInsight. Empty/unset is valid. Production `serve` does not require it. Independent of `REDGRES_PGADMIN_URL`. Full-stack Domain apply writes `https://redis.{zone}` into the env file and the running process. |
| `REDGRES_PGADMIN_EMAIL` | Implemented | Optional pgAdmin login email for `POST /api/v1/tools/pgadmin/credentials/reveal`. Empty/unset is valid and yields `404`. |
| `REDGRES_PGADMIN_PASSWORD_FILE` | Implemented | Optional path to the pgAdmin login password file. Production path must be under `/var/lib/redgres`. Reveal opens a regular file only (no symlink), caps the read at 4 KiB, and returns `404` with no path echo if the file is missing, empty, oversized, or not regular. Never returned on GET `/session`. |
| `REDGRES_PGADMIN_MASTER_PASSWORD_FILE` | Implemented | Optional path to the generated pgAdmin master-password / `MASTER_PASSWORD_HOOK` key. Production path must be under `/var/lib/redgres`. Reveal includes `master_password` only when this regular file is present and readable; missing file omits the key and still returns login. Never returned on GET `/session`. |
| `REDGRES_TOOL_GATE_PGADMIN_LISTEN` | Implemented | Optional loopback `host:port` for the pgAdmin tool gate (Tunnel origin). Empty skips the gate. Non-loopback fails Load. |
| `REDGRES_TOOL_GATE_PGADMIN_UPSTREAM` | Implemented | Optional loopback URL for the pgAdmin container. Empty skips the gate. Non-loopback fails Load. |
| `REDGRES_TOOL_GATE_REDISINSIGHT_LISTEN` | Implemented | Optional loopback `host:port` for the RedisInsight tool gate. Empty skips the gate. Non-loopback fails Load. |
| `REDGRES_TOOL_GATE_REDISINSIGHT_UPSTREAM` | Implemented | Optional loopback URL for the RedisInsight container. Empty skips the gate. Non-loopback fails Load. |

When set, the value must be an absolute URL with a scheme and host, no userinfo, and no fragment. Query string and path are allowed. Relative URLs and `javascript:`, `data:`, and `file:` schemes are rejected. Production requires `https`. Development accepts `http` or `https`. Validation errors name the environment variable and never echo the URL. There is no silent default hostname.

## Feature gates

| Key | What it allows |
|---|---|
| `REDGRES_FEATURE_POSTGRES_ROW_EDIT` | Edit and add rows |
| `REDGRES_FEATURE_POSTGRES_ROW_DELETE` | Delete rows |
| `REDGRES_FEATURE_POSTGRES_TRUNCATE` | Empty a table or every table of a database |
| `REDGRES_FEATURE_POSTGRES_DROP` | Drop a database (needs a verified backup as well) |
| `REDGRES_FEATURE_REDIS_KEY_EDIT` | Change Redis keys, values and expiry times |
| `REDGRES_FEATURE_REDIS_KEY_DELETE` | Delete Redis keys |

Everything is off by default. A key that is **not set** leaves the decision to the owner, who turns the switch on in the console with the owner password ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md)). A key that **is set** decides it: the console shows the switch and cannot change it. Set a key to `false` to forbid the change for good.

`1`/`true`/`yes`/`on` turn a switch on and `0`/`false`/`no`/`off` turn it off. Any other value stops the start and names the key, never the value. One key never affects another.

There is no `REDGRES_FEATURE_POSTGRES_CREATE`. Create is not a destructive flag.
There is no `REDGRES_FEATURE_POSTGRES_ROTATE`. Rotate is not a destructive flag.
There is no `REDGRES_FEATURE_POSTGRES_DUPLICATE`. Duplicate is not a destructive flag.
There is no `ENABLE_DESTRUCTIVE_ACTIONS` and no `REDGRES_FEATURE_POSTGRES_DELETE`.

Enabling a flag makes the server-side workflow reachable; it never bypasses capabilities, protected targets, CSRF, confirmation, reauthentication, or audit. Flag-off DELETE rows is `403` `forbidden` with copy **Row delete is turned off.** before JSON decode. Flag-off POST truncate is `403` `forbidden` with copy **Truncate is turned off.** before JSON decode. Flag-off DELETE database is `403` `forbidden` with copy **Drop is turned off.** before JSON decode. `GET /api/v1/session` does not gain a `features` object in this slice. `REDGRES_BACKUP_CATALOG` is loaded (optional). Unset is allowed at `config.Load`. Production values must be under `/var/lib/redgres`. Reserved `?`, `#`, `%`, and NUL are rejected without echoing the path. HTTP DROP loads jail-root `current.json` via `backup.LoadCurrent` and calls `EvaluateDropGate` after AUTH-006 and before terminate/`DROP DATABASE`. Unset or unusable catalog is `503` **Redgres found no usable backup. The database was not dropped.** (never echo the path). The catalog file is jail-root `current.json` only. `redgres backup run` writes it.

## Owner bootstrap CLI

`redgres create-owner` does not call full `config.Load` (production BaseURL/CookieSecure checks would block a local bootstrap). Flags: `--username` (required), `--sqlite-path` (default `REDGRES_SQLITE_PATH` or `./redgres.db`), `--replace`. Password is read twice from a TTY via `golang.org/x/term`; there is no `--password` flag or password environment variable. Run as root on the database of the installed service, it also gives a terminal that is on the new password. Where the account `redgres` can write to the folder of the database, root stores the owner as that account, so the files belong to the service and a restored database must belong to it too. Development `.env` is applied with the same production-skip rule as `serve`. Password policy constants live in `internal/auth` (15 Unicode code points, 1024-byte maximum); they are not environment keys.

## Precedence

`REDGRES_BASE_URL` must match the origin the browser shows. `127.0.0.1` and `localhost` are different origins. The Vite proxy does not rewrite `Origin`.

| Workflow | `REDGRES_ADDRESS` | `REDGRES_BASE_URL` | Open in browser |
|---|---|---|---|
| Unified dev (`npm --prefix web run dev:full`) | `127.0.0.1:8989` | `http://127.0.0.1:8989` | `http://127.0.0.1:8989` |
| Vite HMR (`npm run dev` in `web/`) | `127.0.0.1:8790` | `http://127.0.0.1:5173` | `http://127.0.0.1:5173` |
| Embedded UI (`npm run build` + `redgres serve`) | `127.0.0.1:8790` | `http://127.0.0.1:8790` | `http://127.0.0.1:8790` |

`dev:full` sets `REDGRES_DEV_ASSET_DIR` itself so rebuilt UI assets are served without restarting the Go process. `internal/config` resolves and validates the value; `internal/web` reads no environment and opens the directory as an `os.Root` so links inside it cannot resolve outside it. There is no CLI flag for it.

Recommended precedence: explicit flags (non-secret) > process environment > optional development `.env` > defaults. Production does not read repository `.env` files, including when selected with `-environment production`. A `.env` that sets `REDGRES_ENVIRONMENT=production` is rejected. Dotenv applies only `REDGRES_*` keys and never overwrites an already-set process variable. `REDGRES_BASE_URL` must be an origin (`scheme://host[:port]`) with no userinfo, path, query, or fragment. `REDGRES_SQLITE_PATH` must not contain `?`, `#`, `%`, or NUL; errors never echo the path. SQLite is opened with a filesystem path (not a concatenated `file:` URI and not `_pragma` query parameters). In production the file is created and opened relative to a verified real `/var/lib/redgres` directory; a lexical prefix check alone is not sufficient. Ancestor and intermediate directory components are inspected with `Lstat` and must not be symlinks; development and test paths still reject those components and must not create files outside a planted symlink. SQLite main/journal/WAL/SHM files and application secret files are opened as regular files with final-component no-symlink and file-identity checks. `OpenRegular` rejects `O_TRUNC`. Secret-file/systemd-credential values take precedence over secret environment variables; conflicting definitions fail closed.

## Startup validation

Production startup fails for default/empty admin values, non-loopback UI bind, insecure base URL, insecure remote Redis, unavailable secret files, permissive secret modes, impossible session durations, duplicate public endpoints, missing vault secret when legacy data exists, invalid protected lists, unsupported detected service versions, expected-version mismatches, or missing required service capabilities.

Validation errors identify the variable/path but never echo its value.
