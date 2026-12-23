# Data and secrets contract

## Data stores

| Store | Contains | Must not contain |
|---|---|---|
| Redgres SQLite | Owner hashes, hashed session/CSRF tokens, login attempts, redacted audit events, operation state | Project passwords, credential URLs, admin URLs, TLS/private keys, Cloudflare tokens |
| PostgreSQL cluster | Project databases/roles and legacy `database_console_vault` | Redgres browser sessions or Cloudflare credentials |
| Redis data volume | Application Redis data, RDB/AOF state | Redgres owner password or Cloudflare credentials |
| Redis ACL file/config | Redis ACL users and password hashes/rules | Plaintext issued project passwords |
| `/etc/redgres` | Non-secret service configuration | World-readable secrets |
| `/etc/redgres/secrets` | Root-protected token/admin credential files | Application logs or backups without encryption |
| `/var/lib/redgres/backups` | Backup sets: all application data, PostgreSQL and Redis password hashes, encrypted vault rows, SQLite control state, manifests (0700/0600; `redgres` owns the manifests and the dumps of databases that `redgres_admin` may drop, `root` the rest) | The vault key, configuration, off-host credentials, plaintext passwords |
| `/var/lib/redgres/server-care.request` | The one action that the owner asked the root job for: action, plan, scope, parts, service or version (0600, gone when the job took it) | The owner password, commands, package names, paths |
| Memory of the Redgres process | The last hour of the server: processor, memory, network and disk activity; the names, accounts and use of the busiest processes of the last look | Command lines and environments of processes, which are never read |
| `/var/lib/redgres-tls` | Root-owned TLS result/cooldown, active request, cleanup acknowledgement, and Certbot renewal credential snapshot | Application-writable state or raw diagnostic output |
| `/var/lib/redgres/postgres-access.request`, `/var/lib/redgres-access` | What the console asked for and what is in force: open or closed, the address of the server, which addresses may connect. Everybody on the server may read the result. The audit log holds the same addresses | Passwords or anything else that is secret |
| `/var/lib/redgres-terminal` | Root-only (0700): the helper's own Argon2id hash of the owner password, the count of wrong passwords | The password, what was typed or printed, anything `redgres` can read |

## Secret classes

1. Redgres owner password: known only to operator; stored as Argon2id hash.
2. Redgres session/CSRF tokens: browser gets raw value; SQLite stores only SHA-256 hashes; expire and rotate.
3. PostgreSQL console administrator credential: gives controlled cluster privileges; file-readable by Redgres only.
4. PostgreSQL project passwords: encrypted in the legacy-compatible PostgreSQL vault; revealed only through explicit action.
5. Legacy vault key material: current Python `SESSION_SECRET`; must remain stable and root-protected throughout migration.
6. Redis ACL administrator URL/password: root-owned file consumed by Redgres service; never displayed.
7. Redis project passwords: shown only on create/rotate, not persisted by Redgres. DELETE `/api/v1/redis/users/{username}` request body `owner_password` is the Redgres owner password for AUTH-006 reauth; it is never logged, audited, cached, persisted, or returned. DELETE `/api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows` request body `owner_password` is the same owner password class; it is never logged, audited, cached, persisted, or returned. POST `/api/v1/postgres/databases/{db}/truncate` request body `owner_password` is the same owner password class; it is never logged, audited, cached, persisted, or returned. DELETE `/api/v1/postgres/databases/{db}` request body `owner_password` is the same owner password class; it is never logged, audited, cached, persisted, or returned. `primary_key_values` are not secrets but must not appear in audit metadata.
8. Cloudflare tunnel token: root-owned bearer token file.
9. Cloudflare OAuth access/refresh tokens: root-owned; issued by the self-created minimal-scope OAuth app (or a per-zone API token as fallback); authorize the DNS/TLS/tunnel/Access API calls. Never in SQLite, browser storage, logs, or audit.
10. Cloudflare Certbot DNS token: the app writes `/var/lib/redgres/secrets/certbot-dns.ini`; the fixed root helper validates it with no-follow/bounded reads and atomically snapshots only the strict token line to `/var/lib/redgres-tls/certbot-dns.ini` (`root:root 0600`) for Certbot renewal. A normal issue/reuse refreshes the snapshot. Domain disconnect deletes the root snapshot after acknowledged cleanup but preserves the certificate lineage/cooldown; full uninstall deletes both.
11. TLS private keys: readable only by root and the exact service group where necessary.
12. Backup encryption/off-host credentials: isolated from application runtime where practical.
13. Expert-tool launch tickets and tool-session cookies: process-local SHA-256 hashes only; raw ticket is one-time (60s) in `launch_url` query and is not logged or audited. pgAdmin login password lives in `REDGRES_PGADMIN_PASSWORD_FILE`. The generated master-password key lives in `REDGRES_PGADMIN_MASTER_PASSWORD_FILE` and is supplied to pgAdmin only through official `MASTER_PASSWORD_HOOK`. Both files are copies for the console; pgAdmin and Docker use the originals in `/etc/redgres/pgadmin` (`root:root 0700`), and the next update replaces a copy that was changed. Both are revealed only by POST reveal (`no-store`); never on GET `/session`. The install finish box prints them once on a TTY (or test TTY sink) and never to installer logs.
14. Owner password at the terminal: the same password as for the console. Once root turned the terminal on, a second Argon2id hash of it, with its own salt, lies where only root can read it. `redgres terminal on`, a password change in the console and `create-owner --replace` as root write that hash. The password passes through the web process when it is typed or changed and is never logged, audited, stored or returned there. The key that reconnects a page is random, lives in the memory of that page, and is never in an address.
15. API keys (`rgk_…`): shown once when they are made. SQLite stores the SHA-256, the first 12 characters, name, capabilities, times and the address of the last use, and a hash that ties the key to the owner password of that time. A key is never logged, audited or returned again. The holder keeps it; what a key reads goes to the program or assistant that uses it.

## Credential response policy

All credential-bearing endpoints:

- use POST, never GET;
- require authentication, same-origin, and CSRF;
- use `Cache-Control: no-store, max-age=0` and `Pragma: no-cache` defense-in-depth;
- use `Referrer-Policy: no-referrer` globally;
- never include the credential in URL/query/path, redirects, request IDs, error metadata, metrics, audit records, or logs;
- return a fixed schema with explicit “one-time” semantics;
- clear frontend memory when dismissed, on logout, route change, or another target selection;
- do not support browser autofill or persistence.

PostgreSQL reveal is repeatable only because an encrypted vault entry exists. Redis create returns a one-time password (and an optional public `rediss://` URL only when both public host and port are configured). Redgres does not persist that password. Redis reveal is impossible; rotate again if lost. pgAdmin reveal is repeatable from the server password file (vault-like UI copy). The launch ticket in `launch_url` is not a password.

## Legacy Fernet compatibility

Source record:

```text
Database: database_console_vault
Table: public.project_credentials
Primary key: role_name text
Ciphertext: encrypted_password text (ASCII Fernet token)
Timestamp: updated_at timestamptz
Key bytes: SHA-256("database-console-vault-v1:" + SESSION_SECRET)
Fernet key: urlsafe-base64(key bytes)
```

Compatibility gates:

1. Python-generated fixtures decrypt in Go.
2. Go-generated tokens decrypt in Python if Redgres ever writes legacy-format entries.
3. Invalid/tampered/wrong-key/expired-policy test vectors fail safely.
4. Copied production ciphertext records decrypt in an isolated environment using the production secret without modifying source data.
5. Role names and Unicode/password bytes round-trip exactly as UTF-8.
6. Timing/timestamps are not incorrectly treated as credential expiry.

PG-005 Partial in-process contract: `internal/secrets` decrypts committed Python `cryptography==49.0.0` fixtures (`internal/secrets/testdata/python49.json`; official [Fernet spec](https://github.com/fernet/spec/blob/master/Spec.md) and [cryptography 49.0.0 fernet.py](https://github.com/pyca/cryptography/blob/49.0.0/src/cryptography/fernet.py)) in Go using the KDF above and **no Fernet TTL** (gate 6; old timestamps still decrypt). Invalid, tampered, malformed, and wrong-key tokens fail as a single invalid-token class and must not echo the key, token, or plaintext (gate 3 without treating token age as expiry). Gate 1 and UTF-8 plaintext (gate 5) are the fixture seam. Gate 2 is required in the PG-003 create slice: implement `secrets.Encrypt` as the Fernet inverse of `Decrypt` (no new Go module) and roundtrip the same fixture plaintext. If local Python + `cryptography==49.0.0` can decrypt one committed Go token, record it; otherwise record that Python Gate 2 was not executed. Gate 4 copied production ciphertext remains outstanding and blocks Complete. This package does not load `REDGRES_LEGACY_VAULT_SECRET_FILE`, query PostgreSQL, or expose HTTP.

PG-005/PG-012 Partial existence GET (no decrypt): existing `GET /api/v1/postgres/databases/{db}` and `GET /api/v1/postgres/security` query whether owner role names exist in `database_console_vault.public.project_credentials`. SQL is `SELECT role_name FROM public.project_credentials WHERE role_name = ANY($1)` (or parameterized `IN` of unique owners, capped by the existing 500-database list) after the same `connectTarget` pattern used for table list, with `Database=database_console_vault`. The query must not mention `encrypted_password` or `updated_at`. Empty role lists return an empty set without connecting. Vault DB missing (`3D000`), undefined table (`42P01`), CONNECT/query denied, or timeout is an explicit unavailable class mapped to HTTP 200 `not_available` / `vault_unavailable` — not 503 and not a silent empty set. Sibling `ensure_vault()` DDL and `except Exception: return set()` are not copied. `internal/secrets` is not on this GET request path. `REDGRES_LEGACY_VAULT_SECRET_FILE` is not loaded on GET. Gate 4 remains outstanding.

PG-004/PG-005 Partial masked connection GET (no decrypt): `GET /api/v1/postgres/databases/{db}/connection` reuses the same existence query and `saved_credential` shape. It never selects ciphertext, never loads `REDGRES_LEGACY_VAULT_SECRET_FILE`, and does not import `internal/secrets`. Masked URLs use `REDGRES_POSTGRES_PUBLIC_HOST` plus `REDGRES_POSTGRES_DIRECT_PORT` and/or `REDGRES_POSTGRES_POOLED_PORT`; they never copy the administrative host or port. The password slot is the literal `********` inside an omitted-or-present URL key (Redis omit analog: omit the key rather than sibling `null`). Project URLs hardcode `sslmode=require` and do not copy admin `REDGRES_POSTGRES_SSLMODE`. GET `/connection` still does not decrypt.

PG-005 Partial HTTP reveal: `POST /api/v1/postgres/databases/{db}/connection/reveal` loads `REDGRES_LEGACY_VAULT_SECRET_FILE` in `postgresadmin.Open` (derived Fernet key only; raw secret wiped). Catalog SQL is `SELECT encrypted_password FROM public.project_credentials WHERE role_name = $1` (no `updated_at`, no `ensure_vault`). Decrypt uses existing `secrets.DeriveVaultKey` + `secrets.Decrypt` (no TTL; fixtures in `internal/secrets/testdata/python49.json`). `internal/secrets` still does not read env or HTTP. Missing vault row is HTTP 404. Vault unavailable, missing secret file, and invalid token are HTTP 503. Success audit metadata is `database` and `owner` only. Fail-closed: audit insert failure after decrypt must not return the credential. Gate 4 copied production ciphertext remains outstanding and blocks Complete.

Row reading, row changes and truncate (PG-007 to PG-009, PG-013, PG-014) decrypt the saved password of the database owner on each request, with the same query and key as the reveal, and use it only to sign in to PostgreSQL as that role ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md)). It is not returned, logged, audited or cached. A missing or unusable entry is `409` and nothing is read or changed.

PG-003 Partial HTTP create (vault write): `POST /api/v1/postgres/databases` encrypts the generated password with `secrets.Encrypt` and INSERTs:

```sql
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at)
VALUES ($1, $2, now())
```

No `ON CONFLICT` upsert (that is rotate). No `ensure_vault` DDL. Unique `role_name` violation is HTTP 409 plus compensation. `one_time` is JSON `false` because the row is revealable. Compensation DELETEs only that `role_name`. `internal/secrets` still does not read env or HTTP. Gate 4 remains outstanding.

PG-006 Partial HTTP rotate (vault upsert): `POST /api/v1/postgres/databases/{db}/credentials/rotate` encrypts a newly generated password with `secrets.Encrypt` and upserts:

```sql
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (role_name)
DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()
```

Create INSERT stays without `ON CONFLICT`. No `ensure_vault` DDL. The generated password stays in process memory only; SQLite must not store it (`operations.result_json` / `error_json` are non-secret; ADR-010 forbids passwords and credential URLs). If upsert fails after `ALTER ROLE`, Redgres reports that the PostgreSQL password was changed but the vault could not be saved and does not return the credential; rotate again is recovery. `internal/secrets` still does not read env or HTTP. Gate 4 remains outstanding.

PG-010 Partial HTTP duplicate (vault INSERT in the worker): `POST /api/v1/postgres/databases/{db}/duplicate` returns **202** after `InsertQueued` with no credential. The worker encrypts a newly generated password with `secrets.Encrypt` and INSERTs using the **create** SQL (no `ON CONFLICT`). No `ensure_vault` DDL. Unique `role_name` violation fails the operation and compensates the leftover clone only, then the role/vault only if that role owns zero databases. Compensation never deletes a pre-existing source vault row or a vault row for a role that still owns another database. Existing vault `role_name` for the new owner is HTTP `409` before enqueue (existence only, no decrypt). SQLite must not store the project password (`002_operations.sql` stores non-secret `result_json` `{database,owner,source}` only). `internal/secrets` still does not read env or HTTP. Gate 4 remains outstanding.

PG-011 Partial HTTP drop (vault DELETE, no decrypt): `DELETE /api/v1/postgres/databases/{db}` deletes `public.project_credentials` by `role_name` **only if** `DROP ROLE` succeeded after `DROP DATABASE`. The vault is keyed by role, not database. Never delete the vault row if the role is kept (`OwnerDenied` or `OwnedDatabaseCount ≠ 0`). No SELECT of `encrypted_password`. No `ensure_vault`. Gate 4 does not apply.

Do not rotate or repurpose the legacy secret in the same change as the application migration. A future dedicated key/versioned envelope needs an ADR and reversible migration tool.

## Configuration files

Recommended:

```text
/etc/redgres/redgres.env                         root:redgres 0660
/etc/redgres/secrets/postgres-admin-password     root:root    0600
/etc/redgres/secrets/legacy-vault-secret         root:root    0600
/etc/redgres/secrets/legacy-vault-secret.managed root:root    0600
/etc/redgres/secrets/redis-admin-url              root:root    0600
/var/lib/redgres/secrets                          redgres:redgres 0700
/var/lib/redgres/secrets/cloudflare-api-token     redgres:redgres 0600
/var/lib/redgres/secrets/cloudflared-tunnel-token  redgres:redgres 0600
/var/lib/redgres/secrets/cloudflare-oauth-client.json redgres:redgres 0600
/var/lib/redgres/secrets/cloudflare-oauth-token.json  redgres:redgres 0600
/var/lib/redgres/secrets/certbot-dns.ini          redgres:redgres 0600
/var/lib/redgres-tls/certbot-dns.ini              root:root       0600
/var/lib/redgres-tls/issue.result                 root:root       0644
/var/lib/redgres-tls/cleanup.result               root:root       0644
```

If systemd runs as `redgres`, root-only source files cannot be read directly after privilege drop. The fresh installer therefore keeps the generated legacy-vault source and its exact managed-key marker `root:root 0600`, then uses `LoadCredential=` to expose an ephemeral read-only copy in the unit credential directory. Only the root-owned marker authorizes privileged unit regeneration to select the canonical source; app-writable `redgres.env` cannot suppress or replace it. Ubuntu systemd presents the private copy as `root:root 0440`; production accepts only that exact filename, ownership, mode, and active `/run/credentials/...` path. The unit's `ExecStart` forces production mode and sets the managed credential path; when no trusted marker exists it explicitly clears the vault variable. `EnvironmentFile` values cannot override either property. During an upgrade, a legacy source is adopted only when root stages the exact bytes as `root:root 0600` beneath trusted ancestors and writes that path to the one-time `root:root 0600` `/etc/redgres/secrets/legacy-vault-secret.adopt` manifest. The privileged installer descriptor-pins the manifest, staged source, and configured owner-only legacy source, requires bounded non-symlink files beneath non-writable root/owner ancestors, compares exact bytes, copies to the canonical source, creates the marker, and consumes the manifest; missing authorization, duplicates, mismatch, unsafe metadata, collisions, and invalid markers fail before service mutation. Rollback to a pre-1.1.9 reader keeps the root source authoritative and copies the systemd credential into a service-private `0600` runtime file before starting the old binary. Ordinary group-readable `0640` sources remain rejected.

Application secret inputs must be regular files, not symlinks. Redgres validates the final path component and the opened file identity, then checks production permissions from the open file before reading its contents.

## Rotation

Every secret class needs owner, trigger, steps, verification, rollback/compensation, and dependent-service inventory. Rotating a database/Redis project credential requires explicit downstream application coordination; Redgres cannot update unknown consumers automatically.
