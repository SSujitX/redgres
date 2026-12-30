# Configuration reference

Every variable that Redgres reads is listed here. `internal/config` loads and checks them when the service starts. On a server they stand in `/etc/redgres/redgres.env`; after a change run `sudo systemctl restart redgres`.

## Core

| Variable | Required in production | Example | Rule |
|---|---:|---|---|
| `REDGRES_ENVIRONMENT` | Yes | `production` | `development` or `production`; controls fail-closed validation, not authorization |
| `REDGRES_ADDRESS` | Yes | `127.0.0.1:8790` | Production must be loopback unless an ADR approves a trusted private bind. Root holds this port and those of the next row and of the tool gates, when they are addresses in numbers with a port from 1024 on ([OPERATIONS.md](OPERATIONS.md#the-ports-of-the-console)) |
| `REDGRES_BOOTSTRAP_ADDRESS` | No | `0.0.0.0:8989` | Listener of the [setup address](DOMAIN_AND_NETWORK.md#the-setup-address) (PRD OPS-008, ADR-012, ADR-024). Empty disables it (fail-closed), and for good when the domain in Redgres is the one in `REDGRES_BASE_URL`. May bind a non-loopback address: `REDGRES_BOOTSTRAP_ALLOW_FROM` and the firewall restrict who gets in, not the bind. Must be a distinct `host:port` from `REDGRES_ADDRESS`; validation errors never echo the value. Once it has closed, `bootstrap.closed` next to SQLite skips this listener even if the value is still set. A sign-in over the domain and **Close the setup address** also empty the value. |
| `REDGRES_BOOTSTRAP_TTL` | No | `30m` | Time limit of the setup address, counted from the start of the service; must be positive. When it is set it always counts. Default: none while `REDGRES_BOOTSTRAP_ALLOW_FROM` names only single addresses or small networks (IPv4 `/24` or longer, IPv6 `/64` or longer), otherwise 30 minutes ([when it closes](DOMAIN_AND_NETWORK.md#the-setup-address)). At the end of the time it writes `bootstrap.closed`, so a restart does not reopen `:8989`. Stopping or restarting the service before that closes nothing for good, and the time starts again. |
| `REDGRES_BOOTSTRAP_ALLOW_FROM` | No | `203.0.113.10` | Comma-separated IPs or CIDRs allowed to reach the setup address. Redgres checks the TCP peer address itself, so it works without a firewall; loopback is always allowed; empty allows every source, logs a warning and brings the time limit of 30 minutes, as an entry larger than `/24` (IPv4) or `/64` (IPv6) does. New installs write the operator IP here and to the rule in UFW or firewalld. The installer takes one IP: this variable from its own environment, else the SSH client address (`SSH_CONNECTION` / `SSH_CLIENT`, also recovered after `sudo`, or `who -m`), else it asks on a terminal. If the IP stays unknown, the value is `127.0.0.1` and the first page opens through SSH only. To change it, edit `/etc/redgres/redgres.env`, run `systemctl restart redgres`, and allow the address in the firewall if one is on. |
| `REDGRES_CLOUDFLARE_TOKEN_FILE` | No | `/var/lib/redgres/secrets/cloudflare-api-token` | Optional path where the per-zone Cloudflare API token is stored (server-side secret, PRD OPS-009). Empty disables the Domain & Network wizard. The value is a path, never the token itself; production must be under `/var/lib/redgres`. Live install/upgrade writes this path; the file is created later when the owner pastes a token. |
| `REDGRES_TUNNEL_TOKEN_FILE` | No | `/var/lib/redgres/secrets/cloudflared-tunnel-token` | Path where apply stores the one-time cloudflared connector token (`0600`, never returned). Must match `LoadCredential=` in `deploy/systemd/cloudflared-redgres.service`. Production path must be under `/var/lib/redgres`. Live install/upgrade writes this path. See [CLOUDFLARED.md](CLOUDFLARED.md). |
| `REDGRES_CLOUDFLARE_OAUTH_CLIENT_FILE` | No | `/var/lib/redgres/secrets/cloudflare-oauth-client.json` | OAuth app `{client_id, client_secret}` pasted by operator (`0600`). Live install/upgrade writes this path. |
| `REDGRES_CLOUDFLARE_OAUTH_TOKEN_FILE` | No | `/var/lib/redgres/secrets/cloudflare-oauth-token.json` | Steady-state OAuth `{access_token, refresh_token, expires_at}` (`0600`, never returned). Live install/upgrade writes this path. |
| `REDGRES_CLOUDFLARE_OAUTH_AUTH_URL` | No | `https://dash.cloudflare.com/oauth2/auth` | OAuth authorization endpoint override. |
| `REDGRES_CLOUDFLARE_OAUTH_TOKEN_URL` | No | `https://dash.cloudflare.com/oauth2/token` | OAuth token endpoint override. |
| `REDGRES_CLOUDFLARE_OAUTH_REVOKE_URL` | No | `https://dash.cloudflare.com/oauth2/revoke` | OAuth revoke endpoint override. |
| `REDGRES_CERTBOT_BIN` | No | `certbot` | Development/direct-issuer override only. The production root helper uses the fixed executable from its sanitized system path. |
| `REDGRES_CERTBOT_DNS_TOKEN_FILE` | No | `/var/lib/redgres/secrets/certbot-dns.ini` | certbot-dns-cloudflare credentials file (never returned). This path is installer-owned and fixed in production so the unprivileged app and root helper cannot diverge. |
| `REDGRES_TLS_ISSUE_REQUEST_FILE` | No | `/var/lib/redgres/tls-issue.request` | Request file for `redgres-tls-issue.path`: hostnames, a renewal, a new token or a cleanup, never a secret. This path is installer-owned and fixed in production. Only the full-stack installer sets this and the result file, because only it installs the root helper. On an app-only host both stay unset, and the app-only scripts and updates remove the values an older version wrote. |
| `REDGRES_TLS_ISSUE_RESULT_FILE` | No | `/var/lib/redgres-tls/issue.result` | Atomic helper result/cooldown in the root-owned systemd state directory: `issued` + covered hostnames, or `failed` + an allow-listed reason and optional RFC 3339 retry time. The app can read but cannot replace/delete it. Sibling root files are `active.request`, `cleanup.result`, `renewal.result`, `renewal.running`, `certbot.output` while certbot works (`0600`), and the `0600` renewal credential snapshot. |
| `REDGRES_TLS_CERT_DIR` | No | `/etc/ssl/redgres` | Root-helper staging directory; not an application production override. A root-owned `/etc/redgres/tls-targets` manifest limits service updates to the cluster and PgBouncer instance explicitly created by the full-stack installer. |
| `REDGRES_BOOTSTRAP_UFW_REMOVE_CMD` | No | `/usr/libexec/redgres/bootstrap-ufw-remove.sh` | Helper that removes every UFW or firewalld rule for port 8989 and proves none remain. Only root can run it: whatever closes the setup address writes `/var/lib/redgres/bootstrap-ufw-remove.requested`, a systemd path unit starts the helper, and the file disappears. On failure the file becomes `bootstrap-ufw-remove.failed`. |
| `REDGRES_BASE_URL` | Yes | `https://console.example.com` | Exact **browser page origin** for cookie/origin checks; production must be `https` except while `REDGRES_BOOTSTRAP_ADDRESS` is set, when `http` is allowed so the owner can open `:8989`. This is not the listen address. |
| `REDGRES_PROXY_ACCOUNT` | No | `www-data` | The account on this server under which your own proxy runs, such as nginx in front of the console ([ADR-032](decisions/ADR-032-second-step-at-sign-in.md)). Redgres then believes the header `CF-Connecting-IP` from it, and the proxy must set that header itself to the address it sees, never pass on what a visitor sent. Whatever else runs under that account can name visitors too, so leave it empty when PHP of a website runs as the same account, or give the proxy one of its own. Not needed for the tunnel that Redgres set up. Without it everybody who comes through the proxy counts as one address. A name of letters, digits, `.`, `_` and `-`, or a number |
| `REDGRES_SQLITE_PATH` | Yes | `/var/lib/redgres/redgres.db` | Must not contain `?`, `#`, `%`, or NUL. Production path must be a file beneath a verified real `/var/lib/redgres` directory (not a lexical prefix check alone); development keeps relative and temporary paths |
| `REDGRES_SESSION_TTL` | No | `12h` | Idle expiry; minimum 5m, maximum 24h |
| `REDGRES_ABSOLUTE_SESSION_TTL` | No | `24h` | Must be >= idle expiry and at most 168h |
| `REDGRES_COOKIE_SECURE` | Yes | `true` | Must be true in production except while `REDGRES_BOOTSTRAP_ADDRESS` is set, when `false` is allowed for HTTP `:8989`. When the domain works, closing the setup address rewrites the file to `true` and an `https` `REDGRES_BASE_URL`. |
| `REDGRES_LOG_LEVEL` | No | `info` | `debug`, `info`, `warn`, or `error`. Never enables secret/body logging |
| `REDGRES_DEV_ASSET_DIR` | No (rejected) | `./internal/web/dist/app` | Development only; must be an existing directory; rejected in production; must not contain `?`, `#`, or NUL. Empty selects the embedded assets |
| `REDGRES_TERMINAL_SOCKET` | No | `/run/redgres-terminal.sock` | Socket of the root helper behind the terminal ([ADR-016](decisions/ADR-016-terminal-and-logs.md)). Must be an absolute path. The default is the path in `deploy/systemd/redgres-terminal.socket`; change it only where the helper runs without systemd, with `redgres terminal serve --socket PATH`. This setting does not turn the terminal on: only `redgres terminal on`, run as root on the server, does. |
| `REDGRES_LOGS_SOCKET` | No | `/run/redgres-logs.sock` | Socket of the root helper that reads the logs of this server ([ADR-016](decisions/ADR-016-terminal-and-logs.md)). Must be an absolute path. The default is the path in `deploy/systemd/redgres-logs.socket`; change it only where the helper runs without systemd, with `redgres logs serve --socket PATH`. Without a helper the logs page says that it is not available. |
| (no variable) | | | Live stats, server care ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)) and extensions of PostgreSQL ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md)) have no settings. The stats always run, every ten seconds, and keep one hour in memory. Server care is there when `redgres-care.path` is installed; its files are fixed in `internal/servercare`, and the list of extensions in `internal/pgextensions`. Which PostgreSQL gets them stands in `/etc/redgres/tls-targets`, which the installer writes. |
| (no variable) | | | Messages when something is wrong ([ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md)) have no setting here. The checks always run, once a minute. Where messages go, the watch service and the name of the server are chosen in **Settings**, part **Alerts**, and stand with their secrets in `/var/lib/redgres/secrets/alerts.json`; what was told stands in `/var/lib/redgres/alerts-state.json`. Both lie beside `REDGRES_SQLITE_PATH`. |
| (no variable) | | | Backups and restores from the console ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md)) are there when `redgres-backup.path` and `redgres-restore.path` are installed; their files are fixed in `internal/backupwork`. When automatic backups run is no variable either: the owner chooses it on the page, and it stands in `/var/lib/redgres/backup-schedule.json` ([ADR-027](decisions/ADR-027-the-owner-chooses-when-backups-run.md)). The settings of the backup itself are the next rows. |
| (no variable) | | | The limits for many websites ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)) are in the files of PostgreSQL and PgBouncer, `conf.d/redgres-limits.conf` and `/etc/pgbouncer/pgbouncer.ini`, and are changed there ([OPERATIONS.md](OPERATIONS.md#limits-for-many-websites)). |
| `REDGRES_BACKUP_CATALOG` | No | `/var/lib/redgres/backups` | Optional catalog jail directory. Must not contain `?`, `#`, `%`, or NUL (never echo the path). Production must be `/var/lib/redgres` or a path under it. Empty is allowed at Load. The only catalog file is jail-root `current.json`. HTTP DROP loads that file and evaluates the backup gate. `redgres backup run` writes sets, `current.json`, and `status.json` there. Empty turns backups and HTTP DROP off. |
| `REDGRES_BACKUP_KEEP` | No | `7` | For how many days to keep backups, 1–365, until the owner chooses it on the page **Backup and restore**; from then on this setting does not count. It is the newest automatic set of each of the last days that have one, or one by hand on a day without. All sets of the last 48 hours, the two newest sets, the current one, the newest that passed its restore test, the newest with Redis, the newest with the records of Redgres, the newest in which each of these two passed the test and, for each database, the newest set with a good dump of it are kept in addition. When the disk is full, sets that stay only because of the 48 hours go first ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)). |
| `REDGRES_BACKUP_RESTORE_TEST` | No | `true` | Restore every new set into throwaway copies. With several backups a day it runs once a day. `false` saves time, memory and disk, but then sets carry no restore evidence and HTTP DROP stays closed. |
| `REDGRES_BACKUP_OFFHOST_COMMAND` | No | `/etc/redgres-offhost/copy` | Absolute path of an owner-supplied executable that copies a set off this host. It runs as root with the set directory as its only argument; exit 0 means copied. It must be in `/etc/redgres-offhost`, owned by root with mode 0700, below directories that only root can write. No arguments, no shell. Empty means no copy by a command. The copies that Redgres sends itself do not need it. See [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md) section 5. |

The place for the copies that Redgres sends itself ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)) is no setting in this file. The owner chooses it on the page **Backup and restore**, and root keeps it in `/etc/redgres/copies/settings.json`, which is not to be edited. One file there is written by hand: `allowed-addresses`, with one address or network in a line (`#` begins a remark), names what copies may go to inside this server or its network. Without it only public addresses of other servers are taken.

## PostgreSQL

| Variable | Purpose |
|---|---|
| `REDGRES_POSTGRES_HOST` / `PORT` / `DATABASE` / `USER` | Direct administrative connection components. Never a full admin DSN on the CLI. Redgres also signs in here as the role of a project to show and change its rows, so `pg_hba.conf` must accept those roles with a password from the address of Redgres. The PostgreSQL packages allow this from the same machine by default. On ports 5432 and 6432 of this server, with the role `redgres_admin` and an unchecked certificate, the console signs in only when `postgres` (or `pgbouncer`) or root has the port ([ADR-003](decisions/ADR-003-network-boundaries.md#2026-12-30-who-has-the-port)). |
| `REDGRES_POSTGRES_PASSWORD_FILE` | Only password source. Symlinks and non-regular files are rejected. Production also rejects missing, empty, or group/world-readable files. |
| `REDGRES_POSTGRES_SSLMODE` | Development default `prefer`. Production requires `require`, `verify-ca`, or `verify-full`. With `localhost` or a loopback address the password is never sent in clear, also not inside TLS, so `pg_hba.conf` must not say `password` there ([SECURITY.md](SECURITY.md#31-passwords-of-projects-and-changes-to-postgresql)). |
| `REDGRES_POSTGRES_SSLROOTCERT` | Trusted CA path when verifying |
| `REDGRES_POSTGRES_EXPECTED_MAJOR` | Optional identity assertion (`17`, `18` or `19`); the version that PostgreSQL names on each new connection remains authoritative |
| `REDGRES_POSTGRES_PROTECTED_DATABASES` | Additional comma-separated deny set (plus hard-coded `postgres`, `template0`, `template1`, `database_console_vault`, and the admin catalog database) |
| `REDGRES_POSTGRES_PROTECTED_ROLES` | Additional owner deny set (plus hard-coded admin/builtin roles and `pg_*`) |
| `REDGRES_POSTGRES_PUBLIC_HOST` | Optional host for project `postgresql://` URLs, for a cluster that Redgres did not install or that sits behind another address. It overrides what the console knows about the address ([API.md](API.md#connection-addresses)) and opens nothing by itself. No whitespace, `@`, `/`, or URI scheme. Without it, URLs name where PostgreSQL answers now ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)). Does not mark PostgreSQL configured. |
| `REDGRES_POSTGRES_DIRECT_PORT` | Optional TCP port (1–65535) of the direct URL together with `REDGRES_POSTGRES_PUBLIC_HOST`. Default: `REDGRES_POSTGRES_PORT`. Does not mark PostgreSQL configured. |
| `REDGRES_POSTGRES_POOLED_PORT` | Optional TCP port (1–65535) with two consumers: (1) PgBouncer console observation on GET `/api/v1/status` (admin host/user/password/TLS; virtual database `pgbouncer`); (2) the port of the **pooled** project URL. No silent `6432`. Live `fresh` PgBouncer writes `6432` only after the installer has configured and health-checked loopback listen. Production `serve` does not require it. Set only when the administrative PostgreSQL connection is otherwise configured (same fail-closed partial-key rule as other `REDGRES_POSTGRES_*` keys). Observation never uses the public URL host. The admin role must be in PgBouncer `admin_users` or `stats_users`. Never a second password file, `pgbouncer_auth`, or `userlist.txt` for the application (the installer may write PgBouncer's own `auth_file` for `auth_user` only). |
| `REDGRES_LEGACY_VAULT_SECRET_FILE` | Optional path to the exact legacy KDF secret (`SESSION_SECRET` bytes). File path only. Not part of `PostgresConfigured` / `postgresAnySet`. Fresh install generates the root-owned source once at `/etc/redgres/secrets/legacy-vault-secret`, preserves it on rerun, and records root-only managed-key metadata that the service cannot forge. A managed source always reaches the app through a read-only systemd credential, regardless of app-writable `redgres.env`; the source path is never written there. The installed unit forces production mode and explicitly clears any unmarked vault env value. A legacy upgrade requires the explicit root-only adoption procedure below; it never trusts service-writable selection. When set in a trusted runtime and PostgreSQL is configured, `postgresadmin.Open` applies fail-closed regular-file/no-symlink checks (`TrimRight` `\r\n`; empty rejected). Production accepts owner-only files, plus only systemd's exact root-owned `0440` `legacy-vault-secret` under the active `/run/credentials/...` directory; other group/world access is rejected. Errors name this env var and never echo contents. Open stores the derived Fernet key on the service and wipes the raw secret. Unset → Open succeeds; POST reveal and POST create return `503`. Does not mark PostgreSQL configured. |

Without PostgreSQL in the settings, which only development allows, list/details then return `503` `dependency_unavailable` and do not fabricate an empty healthy cluster. Production `serve` fails closed if the administrative connection is incomplete or the password file is unusable. Production `serve` does not require `REDGRES_POSTGRES_POOLED_PORT`, `REDGRES_POSTGRES_PUBLIC_HOST`, `REDGRES_POSTGRES_DIRECT_PORT`, or `REDGRES_LEGACY_VAULT_SECRET_FILE`. Connecting **to** the `postgres` catalog database is required; listing or detailing that database is forbidden. Without a pooled port there is no pooled URL.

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

These are application connection settings, not authority to install PostgreSQL or change extensions. Installer-only lifecycle values such as `POSTGRES_MODE`, `POSTGRES_MAJOR`, `PGBOUNCER_MODE`, `POSTGRES_EXTENSION_POLICY`, and `POSTGRES_EXTENSION_PLAN_FILE` live in the protected install configuration and are validated under [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md). The main installer dry-run checks the syntax of exactly those five keys from a trusted, descriptor-pinned file: one `KEY=VALUE` per line, optional empty lines and `#` comments, no duplicate or unknown keys, no `export` syntax, maximum 64 KiB. Values are inert bytes and are never sourced, evaluated, interpolated, exported, or printed. The values are checked, not applied: a live install refuses `--config`. The application environment never accepts package names, repositories, arbitrary extension SQL or preload libraries.

## Redis

| Variable | Purpose |
|---|---|
| `REDGRES_REDIS_ADMIN_URL_FILE` | Path to a regular, non-symlink file containing one `redis://` or `rediss://` admin URL. File path only; a raw URL as the env value is rejected. No `REDGRES_REDIS_ADMIN_URL` fallback. Production `serve` fails closed if the file is missing, empty, unreadable, group/world-readable, replaced while opening, or not regular. Without Redis in the settings, which only development allows, GET `/status` and GET `/api/v1/redis/status` then report `not_configured`. `skip_verify=true` / `1` (go-redis `ParseURL` `InsecureSkipVerify` on `rediss`) is rejected in every environment as `REDGRES_REDIS_ADMIN_URL_FILE: invalid value`; the error never echoes the URL or password. With `redis://` and port 6380 of this server, where the installer has Docker publish Redis, the console signs in only when root or its own account has the port. Give a Redis of your own that runs under another account another port ([ADR-003](decisions/ADR-003-network-boundaries.md#2026-12-30-who-has-the-port)). |
| `REDGRES_REDIS_ALLOW_PLAINTEXT` | Default false. `redis://` to non-loopback requires true. Loopback `redis://` is allowed without it. `rediss://` is always accepted. |
| `REDGRES_REDIS_PUBLIC_HOST` | Optional host for the `rediss://` URLs of Redis ACL users, together with the next key. Without both, URLs name where Redgres itself reaches Redis. No whitespace, `@`, `/`, or URI scheme. |
| `REDGRES_REDIS_PUBLIC_PORT` | Optional TCP port (1–65535) for the same URLs. No silent default. |
| `REDGRES_REDIS_CONTAINER_ADDRESS` | Where containers of this server reach Redis, as `host:port`; the installer writes `redgres-redis:6379` when Redis is on the Docker network `redgres`, and takes the line away when it is not ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)). With it, the console shows a second URL for containers. A name in small letters and a port; anything else stops the start and names this variable. Redgres itself never connects to it. |
| `REDGRES_REDIS_EXPECTED_SERIES` | Optional identity assertion (`8.2`, `8.8` or `8.12`); detected `INFO server` `redis_version` remains authoritative. Empty is allowed. Any other value fails `Load` and names this env var (never echoes the value). Setting it without `REDGRES_REDIS_ADMIN_URL_FILE` fails closed (same partial-key pattern as `REDGRES_POSTGRES_EXPECTED_MAJOR`). It cannot widen the release-owned matrix in [COMPATIBILITY.md](COMPATIBILITY.md). |

Plain `redis://` to non-loopback is rejected unless the explicit private-path override is true. Public generated URLs use `rediss://`. Validation errors name the environment variable and never echo the URL, userinfo, or host from the secret file.

Supported service versions are defined by the Redgres release and [COMPATIBILITY.md](COMPATIBILITY.md), not by environment configuration. Expected-version settings detect connection to the wrong server; they cannot make an unsupported version supported. PostgreSQL is detected by the version that it names on each new connection, Redis from `INFO server`, and PgBouncer with `SHOW VERSION`, followed by required capability checks.

## UI/tool links

GET `/api/v1/session` returns the two public addresses, and GET `/api/v1/status` says whether they are set. Opening uses POST launch + a loopback tool gate ([ADR-014](decisions/ADR-014-expert-tool-launch.md)). Redgres never fetches, pings, proxies, or iframes these URLs at Load or on GET `/status`, and never proxies them on the console origin.

| Variable | Purpose |
|---|---|
| `REDGRES_PGADMIN_URL` | Optional absolute public hostname for the expert pgAdmin tool. Empty/unset is valid. Production `serve` does not require it. Independent of `REDGRES_REDISINSIGHT_URL`. Full-stack Domain apply writes `https://pgadmin.{zone}` into the env file and the running process. |
| `REDGRES_REDISINSIGHT_URL` | Optional absolute public hostname for RedisInsight. Empty/unset is valid. Production `serve` does not require it. Independent of `REDGRES_PGADMIN_URL`. Full-stack Domain apply writes `https://redis.{zone}` into the env file and the running process. |
| `REDGRES_PGADMIN_EMAIL` | Optional pgAdmin login email for `POST /api/v1/tools/pgadmin/credentials/reveal`. Empty/unset is valid and yields `404`. |
| `REDGRES_PGADMIN_PASSWORD_FILE` | Optional path to the pgAdmin login password file. Production path must be under `/var/lib/redgres`. Reveal opens a regular file only (no symlink), caps the read at 4 KiB, and returns `404` with no path echo if the file is missing, empty, oversized, or not regular. Never returned on GET `/session`. |
| `REDGRES_PGADMIN_MASTER_PASSWORD_FILE` | Optional path to the generated pgAdmin master-password / `MASTER_PASSWORD_HOOK` key. Production path must be under `/var/lib/redgres`. Reveal includes `master_password` only when this regular file is present and readable; missing file omits the key and still returns login. Never returned on GET `/session`. |
| `REDGRES_PGADMIN_GATE_SECRET_FILE` | Path to the secret with which the pgAdmin tool gate proves to pgAdmin that a request comes from the console. The installer and every update write it. Production path must be under `/var/lib/redgres`. Read for every request; when it is set and cannot be read, the gate answers `503`. It is sent only to a program with the user ID `5050`, which is the one of pgAdmin in its container. Never returned by any route. |
| `REDGRES_TOOL_GATE_PGADMIN_LISTEN` | Optional loopback `host:port` for the pgAdmin tool gate (Tunnel origin). Empty skips the gate. Non-loopback fails Load. |
| `REDGRES_TOOL_GATE_PGADMIN_UPSTREAM` | Optional loopback URL for the pgAdmin container. Empty skips the gate. Non-loopback fails Load. |
| `REDGRES_TOOL_GATE_REDISINSIGHT_LISTEN` | Optional loopback `host:port` for the RedisInsight tool gate. Empty skips the gate. Non-loopback fails Load. |
| `REDGRES_TOOL_GATE_REDISINSIGHT_UPSTREAM` | Optional loopback URL for RedisInsight. Empty skips the gate. Non-loopback fails Load. With the socket below nothing is sent to this address. |
| `REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET` | Optional path of the Unix socket that leads to RedisInsight. The installer and every update write it; its container has no port ([ADR-014](decisions/ADR-014-expert-tool-launch.md)). When it is set, the gate and GET `/status` use only this way, and a missing socket counts as not reachable. Production path must be under `/var/lib/redgres`. Empty means the address above, for a RedisInsight of your own. Never returned by any route. |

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

Creating and copying a database and changing a password have no switch, because they destroy nothing. There is no key that turns everything on at once.

Enabling a flag makes the server-side workflow reachable; it never bypasses capabilities, protected targets, CSRF, confirmation, reauthentication, or audit. The refusals are in [API.md](API.md), the backup that a drop needs in [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md).

## Owner bootstrap CLI

The account is created in the browser with a link, or on the command line.

`redgres setup-link` makes the link ([ADR-022](decisions/ADR-022-one-command-install.md)). On a server, as root and without options, it takes everything from the installed service:

```bash
sudo /opt/redgres/current/redgres setup-link
```

| Flag | Meaning |
|---|---|
| `--sqlite-path` | The control state. Default: that of the installed service |
| `--base-url` | The address in the link, such as `http://203.0.113.10:8989`. Default: `REDGRES_BASE_URL` while it answers. When the setup address is closed, the link names `http://127.0.0.1:8790`, and the `ssh -L` line that leads there stands below it |
| `--link-fifo` | Absolute path of a named pipe, for the installer. The link goes there once and not to the terminal |

The link works once and for 30 minutes. A new one replaces the one before. The command shows it on the terminal only; without a terminal and without `--link-fifo` it stops and stores nothing. If there is an owner it ends with code 1 and names the command for a lost password. It reads the settings file as text that it does not trust, and like `create-owner` it does not need valid settings.

`redgres create-owner` does not call full `config.Load` (production BaseURL/CookieSecure checks would block a local bootstrap). Flags: `--username` (default: the present one; `admin` for a first owner), `--sqlite-path` (default: `REDGRES_SQLITE_PATH`, then the state of the installed service, and `./redgres.db` only where no service is installed), `--replace` for an owner that exists, `--generate` for a password that Redgres makes and shows once on the terminal, and `--password-fifo PATH` with it, which hands that password to the installer through a named pipe. Without `--generate` the password is typed twice on a terminal; there is no `--password` flag or password environment variable. Run as root on the database of the installed service, it also gives a terminal that is on the new password. Where the account `redgres` can write to the folder of the database, root stores the owner as that account, so the files belong to the service and a restored database must belong to it too. A development `.env` in the present folder is read only where no service is installed, with the same production-skip rule as `serve`. Password policy constants live in `internal/auth` (15 Unicode code points, 1024-byte maximum); they are not environment keys. `--replace` keeps the second step at sign-in and names the command below; it clears the counted wrong attempts.

`redgres two-step status` says whether the second step at sign-in is on, and `redgres two-step off` turns it off, for an owner without phone and recovery codes. Both run as root on the server and touch the control state as the account `redgres`. They have no flags and find the control state as `create-owner` does.

## Origins in development

`REDGRES_BASE_URL` must match the origin the browser shows. `127.0.0.1` and `localhost` are different origins. The proxy of `bun run dev` changes neither `Origin` nor `Host`, and passes the WebSocket of the terminal on.

| Workflow | `REDGRES_ADDRESS` | `REDGRES_BASE_URL` | Open in browser |
|---|---|---|---|
| Unified dev (`bun run --cwd web dev:full`) | `127.0.0.1:8989` | `http://127.0.0.1:8989` | `http://127.0.0.1:8989` |
| Page with changes at once (`bun run dev` in `web/`) | `127.0.0.1:8790` | `http://127.0.0.1:5173` | `http://127.0.0.1:5173` |
| Embedded UI (`bun run build` in `web/` + `redgres serve`) | `127.0.0.1:8790` | `http://127.0.0.1:8790` | `http://127.0.0.1:8790` |

`dev:full` sets `REDGRES_DEV_ASSET_DIR` itself so rebuilt UI assets are served without restarting the Go process. `internal/config` resolves and validates the value; `internal/web` reads no environment and opens the directory as an `os.Root` so links inside it cannot resolve outside it. There is no CLI flag for it.

## Precedence

Flags > process environment > development `.env` > defaults. No secret is a flag or a variable: variables name files. Production does not read repository `.env` files, including when selected with `-environment production`. A `.env` that sets `REDGRES_ENVIRONMENT=production` is rejected. Dotenv applies only `REDGRES_*` keys and never overwrites an already-set process variable. `REDGRES_BASE_URL` must be an origin (`scheme://host[:port]`) with no userinfo, path, query, or fragment. `REDGRES_SQLITE_PATH` must not contain `?`, `#`, `%`, or NUL; errors never echo the path. SQLite is opened with a filesystem path (not a concatenated `file:` URI and not `_pragma` query parameters). In production the file is created and opened relative to a verified real `/var/lib/redgres` directory; a lexical prefix check alone is not sufficient. Ancestor and intermediate directory components are inspected with `Lstat` and must not be symlinks; development and test paths still reject those components and must not create files outside a planted symlink. SQLite main/journal/WAL/SHM files and application secret files are opened as regular files with final-component no-symlink and file-identity checks. `OpenRegular` rejects `O_TRUNC`.

## Startup validation

Production does not start with an empty administrative connection, a public or unspecified address of the console, a base URL or cookie that is not secure (unless `REDGRES_BOOTSTRAP_ADDRESS` is set), Redis over plain text to another machine, a secret file that is missing, empty or readable by others, session durations out of range, or an expected PostgreSQL major or Redis series that this release does not support.

It does start while PostgreSQL, PgBouncer or Redis does not answer: the owner can sign in, sees what is wrong, and all of it works by itself as soon as they answer. So their versions are checked on every new connection. One that this release does not support, or another than the expected one, is not used, and the log names it: `the console does not get into Redis error="Redis 8.8 runs, but the settings of Redgres expect 8.12 (REDGRES_REDIS_EXPECTED_SERIES)."` A backup stops at once when PostgreSQL does not answer. Without Redis it saves the databases all the same, and says what is missing.

Validation errors identify the variable/path but never echo its value.
