# Data and secrets contract

## Data stores

| Store | Contains | Must not contain |
|---|---|---|
| Redgres SQLite | Owner hash, the hash and the end of one setup link while there is no owner, hashed session and CSRF tokens, sign-in attempts, addresses from which the owner signed in during the last 90 days, the encrypted key of the second step and the hashes of its recovery codes, hashes of API keys, audit events without secrets, operations, change switches, how much is kept, the domain that is set up, the last requests to the jobs for backups, which backups were downloaded, the hash of the key for sending a backup file to a new server | Project passwords, credential URLs, admin URLs, TLS/private keys, Cloudflare tokens |
| PostgreSQL cluster | Project databases/roles and `database_console_vault` with the encrypted passwords of project roles and Redis ACL users | Redgres browser sessions or Cloudflare credentials |
| Redis data volume | Application Redis data, RDB/AOF state | Redgres owner password or Cloudflare credentials |
| Redis ACL file (`users.acl` in the data volume) | Redis ACL users with password hashes (SHA-256) and rules | Plaintext issued project passwords |
| `/etc/redgres` | Settings, the passwords with which Redgres signs in to PostgreSQL and Redis, the originals of the pgAdmin login, the key of the vault | Passwords of projects |
| `/var/lib/redgres/secrets` | Cloudflare tokens and OAuth app, token of the tunnel, copies of the pgAdmin login, what opens the key of the second step, where the alerts go with the passwords and tokens for it | Passwords of projects or of the owner |
| `/var/lib/redgres/backups` | Backup sets: all application data, PostgreSQL and Redis password hashes, encrypted vault rows, SQLite control state, manifests, inventories with SCRAM verifiers and encrypted vault rows (0700/0600; `redgres` owns what the download is made of, `root` the globals, the vault dump and databases made without Redgres) | The vault key, configuration, off-host credentials, plaintext passwords |
| `/var/lib/redgres/server-care.request` | The one action that the owner asked the root job for: action, plan, scope, parts, service, version, extension or database (0600, gone when the job took it) | The owner password, commands, package names, paths |
| `/var/lib/redgres-care` | What that job found and did: packages and versions, the extension and the project database of the last action (`state.json`, `run.json`, 0644), and what its commands printed (`run.log`, 0640, `root:redgres`), which can name tables, views and functions of a project that use an extension. Only root writes | Passwords, tokens and keys: the job blanks their known shapes in the output |
| `/var/lib/redgres/backup.request`, `restore.request`, `backup.stop` | What the owner asked the jobs for backups for: which backup, which database, which way, or the end of a run (0600, gone when a job took it) | The owner password, the password of a file, paths |
| `/var/lib/redgres/backup-schedule.json` | What the owner chose for automatic backups: on or off, days, time, for how many days they are kept, and since when this counts (0600, `redgres`). Only there: not in SQLite and not in a backup | Anything that is secret |
| `/etc/redgres/copies` | Where the copies of the backups go, the key or password of that place, the password that locks the copies, the private key for SFTP, the helper's own Argon2id hash of the owner password with the count of wrong ones, and the addresses in the own network that root allowed (0700, files 0600, only root). It is in no backup, in no file for another server and not in SQLite: a new server is told the place again | The owner password |
| `/var/lib/redgres-backup/copies.json` | The place without what opens it, and what became of the last copy, the last complete one and the last tested one (0644, only root writes) | Keys, their IDs, passwords |
| `/var/lib/redgres/alerts-state.json` | What the last look of the console found, what each way was told and when the last message arrived, the addresses of new sign-ins of the last day and of those that stopped at the code in the last hour (0600, `redgres`). In no backup | Passwords, tokens, the addresses that messages go to |
| `/var/lib/redgres/incoming`, `/var/lib/redgres/opened` | Backups that came from a file: locked for at most a day, then opened for a week, with everything that a backup holds and the vault key of the server it came from (0700/0600, `redgres`) | The password of the file |
| `/var/lib/redgres-backup` | What the jobs for backups do and did, and the databases that a restore kept (0755, files 0644, only root writes); in `private` (0700) their lock, what a restore has to finish or take back, and the opened files of a restore of everything. While that restore runs, its `everything/record.json` (0600) also holds the vault key and the saved passwords from before, for the way back, and the hash of the account that comes; its end removes them | The password of a file; outside `private` also other passwords and data |
| Memory of the Redgres process | The last hour of the server: processor, memory, network and disk activity; the names, accounts and use of the busiest processes of the last look | Command lines and environments of processes, which are never read |
| `/var/lib/redgres-tls` | Root-owned TLS result/cooldown, active request, cleanup acknowledgement, what the hourly look after the certificate found (`renewal.result`: times and codes), the output of certbot while it works (`certbot.output`, 0600, removed at the end), and Certbot renewal credential snapshot | Application-writable state or raw diagnostic output |
| `/var/lib/redgres/postgres-access.request`, `/var/lib/redgres-access` | What the console asked for and what is in force: open or closed, the address of the server, which addresses may connect. Everybody on the server may read the result. The audit log holds the same addresses | Passwords or anything else that is secret |
| `/var/lib/redgres-terminal` | Root-only (0700): the helper's own Argon2id hash of the owner password, the count of wrong passwords | The password, what was typed or printed, anything `redgres` can read |
| `/var/lib/redgres.swap` | Only on servers with little memory ([ADR-036](decisions/ADR-036-a-swap-file-for-small-servers.md)), 0600, `root`: parts of the memory of any program, so it can hold everything that the memory holds, passwords included. In no backup of Redgres, but in a snapshot of the whole server | |

## Secret classes

1. Redgres owner password: known only to operator; stored as Argon2id hash.
2. Redgres session/CSRF tokens: browser gets raw value; SQLite stores only SHA-256 hashes; expire and rotate.
3. PostgreSQL console administrator credential: gives controlled cluster privileges; file-readable by Redgres only.
4. PostgreSQL project passwords: encrypted in the legacy-compatible PostgreSQL vault; revealed only through explicit action.
5. Legacy vault key material: current Python `SESSION_SECRET`; must remain stable and root-protected throughout migration. No backup that the server makes holds it. A downloaded backup file does, byte for byte and locked, because the saved passwords in it cannot be read without it. A backup that was opened from a file has it unlocked in `/var/lib/redgres/opened/<id>/vault-key` (0600, `redgres`), until the owner deletes it and for a week at most ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md)). A restore of everything puts the key of the old server in the place of that of the new one, and encrypts what is saved there with it.
6. Redis administrator URL and password: a file that the web process reads; never displayed.
7. Redis project passwords: encrypted in the same vault since 1.4 ([ADR-023](decisions/ADR-023-saved-redis-passwords.md)), in a table of their own; revealed only through explicit action, and only while Redis still takes them. One that could not be saved is shown on create or rotate and then kept nowhere. The owner password in the body of a request that destroys or changes data is class 1: it is never logged, audited, cached, stored or returned.
8. Cloudflare tunnel token: a file of the web process; the connector gets a copy from systemd ([CLOUDFLARED.md](CLOUDFLARED.md)).
9. Cloudflare OAuth access/refresh tokens: files of the web process, issued by the self-created minimal-scope OAuth app (or a per-zone API token as fallback); authorize the DNS/TLS/tunnel/Access API calls. Never in SQLite, browser storage, logs, or audit.
10. Cloudflare Certbot DNS token: the app writes `/var/lib/redgres/secrets/certbot-dns.ini`; the fixed root helper validates it with no-follow/bounded reads and atomically snapshots only the strict token line to `/var/lib/redgres-tls/certbot-dns.ini` (`root:root 0600`) for Certbot renewal. A normal issue/reuse refreshes the snapshot, and so does a new token that the owner stores in place of the old one, at the latest with the next hourly look. Domain disconnect deletes the root snapshot after acknowledged cleanup but preserves the certificate lineage/cooldown; full uninstall deletes both.
11. TLS private keys: readable only by root and the exact service group where necessary.
12. Password of the copies, and the key or password of the place they go to: root-only files in `/etc/redgres/copies`, read by the helper `redgres-copies.service` alone. They pass through the web process when the owner types them. What the command of the owner needs lies in `/etc/redgres-offhost`, for root alone as well.
13. Expert-tool launch tickets and tool-session cookies: process-local SHA-256 hashes only; raw ticket is one-time (60s) in `launch_url` query and is not logged or audited. pgAdmin login password lives in `REDGRES_PGADMIN_PASSWORD_FILE`. The generated master-password key lives in `REDGRES_PGADMIN_MASTER_PASSWORD_FILE` and is supplied to pgAdmin only through official `MASTER_PASSWORD_HOOK`. Both files are copies for the console; pgAdmin and Docker use the originals in `/etc/redgres/pgadmin` (`root:root 0700`), and the next update replaces a copy that was changed. Both are revealed only by POST reveal (`no-store`); never on GET `/session`. The secret with which the tool gate proves itself to pgAdmin (`REDGRES_PGADMIN_GATE_SECRET_FILE`, original in `/etc/redgres/pgadmin`) is shown by nothing. The install finish box prints them once on a TTY (or test TTY sink) and never to installer logs.
14. Owner password at the terminal: the same password as for the console. Once root turned the terminal on, a second Argon2id hash of it, with its own salt, lies where only root can read it. `redgres terminal on`, a password change in the console and `create-owner --replace` as root write that hash. The password passes through the web process when it is typed or changed and is never logged, audited, stored or returned there. The key that reconnects a page is random, lives in the memory of that page, and is never in an address.
15. API keys (`rgk_…`): shown once when they are made. SQLite stores the SHA-256, the first 12 characters, name, capabilities, times and the address of the last use, and a hash that ties the key to the owner password of that time. A key is never logged, audited or returned again. The holder keeps it; what a key reads goes to the program or assistant that uses it.
16. Setup link: whoever has it and reaches the console creates the owner. It is shown once on the terminal of root, works once and for 30 minutes. SQLite stores the SHA-256 and the end, and the row goes when the owner is made. The browser keeps the token in the memory of the page only and takes it out of the address at once. Never logged, audited or returned.
17. Password of a backup file: the owner chooses it for each download and types it again to open the file. It is in the memory of the web process while the file is made or opened, and Redgres keeps it nowhere: without it nobody can open the file, not even the owner. Never logged, audited, stored or returned. On a new server root types it in the terminal.
18. Download ticket and upload key of a backup: 256 random bits each. The ticket is in the address of the download, works once, for 60 seconds and in the session that asked for it; memory holds its SHA-256. The upload key is in a header, allows sending one locked file to a server without an owner, and is good for a day; SQLite holds its SHA-256.
19. Key of the second step ([ADR-032](decisions/ADR-032-second-step-at-sign-in.md)): 160 random bits that the owner's app and Redgres share. The browser gets it once, over HTTPS or a loopback origin, as text and as rows of a QR code. SQLite holds it as a Fernet token; what opens that is `two-step.key` below, which no backup has, so a copy of the control state gives no codes. The ten recovery codes have 80 random bits each, are shown once and stored as SHA-256. Neither they nor a typed code are ever logged or audited.
20. Alerts ([ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md)): the password of a mailbox, the token of a bot or of ntfy, and the addresses of webhooks and of the watch service, which are secrets themselves. All in `/var/lib/redgres/secrets/alerts.json` (0600), read by the web process, in no backup and not in the file for a new server. Never in SQLite, a log, the audit log or an answer, which has the last four letters at most.

## Credential response policy

All credential-bearing endpoints:

- use POST, never GET;
- require authentication, same-origin, and CSRF (sign-in and setup come before a session, so same-origin alone);
- use `Cache-Control: no-store, max-age=0` and `Pragma: no-cache` defense-in-depth;
- use `Referrer-Policy: no-referrer` globally;
- never include the credential in URL/query/path, redirects, request IDs, error metadata, metrics, audit records, or logs;
- return a fixed schema in which `one_time` says whether the password can be shown again;
- clear frontend memory when dismissed, on logout, route change, or another target selection;
- do not support browser autofill or persistence, except the owner password on sign-in, setup and password change, which a password manager may keep.

PostgreSQL and Redis reveal are repeatable only because an encrypted vault entry exists, and both ask the server first whether the password still works. Redis create and rotate return the password and a URL with it, and save it in the vault. Without a vault, or when it does not answer, they return `one_time: true`: the password is shown this once, and a lost one is replaced by another rotation. Redis reveal shows a password only when its SHA-256 is among those that Redis has for the user. pgAdmin reveal is repeatable from the server password file (vault-like UI copy). The launch ticket in `launch_url` is not a password.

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
3. Invalid, changed or wrong-key tokens fail safely.
4. Copied production ciphertext records decrypt in an isolated environment using the production secret without modifying source data.
5. Role names and Unicode/password bytes round-trip exactly as UTF-8.
6. Timing/timestamps are not incorrectly treated as credential expiry.

Gates 1, 3, 5 and 6 are tests in `internal/secrets` against tokens made with Python `cryptography==49.0.0` (`internal/secrets/testdata/python49.json`; [Fernet spec](https://github.com/fernet/spec/blob/master/Spec.md)). A token has no age limit. Gate 2 is `TestLiveOldVault` in `integration`: in one table Python reads what Go wrote, and Go reads what Python wrote, with the same version of `cryptography`. The same test gives Redgres a whole vault that the code of the older console made and filled with invented passwords, and compares a checksum of the table before and after everything was shown. **Gate 4 is open:** no copied record of a real server has been read yet, which only its owner can do.

How Redgres uses the vault:

- `postgresadmin.Open` reads `REDGRES_LEGACY_VAULT_SECRET_FILE` once, keeps the derived key in memory and wipes the source. `internal/secrets` itself reads no file, no setting and no database.
- **Does a password exist?** `SELECT role_name … WHERE role_name = ANY($1)`, without the ciphertext. A vault that is missing, refuses or does not answer is `not_available`, not an empty answer.
- **Reveal, reading and changing rows, truncate:** `SELECT encrypted_password … WHERE role_name = $1`. For rows and truncate the password is used only to sign in as that role ([ADR-015](decisions/ADR-015-data-changes-from-the-console.md)); a missing or unusable entry is `409`, and nothing is read or changed. Reveal signs in with it as well and shows only one that PostgreSQL takes ([API.md](API.md), Reveal, step 4). When PostgreSQL cannot be asked, it is shown with `unchecked: true`.
- **Create, duplicate and rotate** write the row in the same transaction that makes the role or changes its password ([ADR-004](decisions/ADR-004-fernet-vault-compatibility.md#addition-of-2026-12-30-one-transaction-and-a-check)). The first two insert and never overwrite; a name that is there already ends the action. **Rotate** overwrites:

```sql
INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at)
VALUES ($1, $2, now())
ON CONFLICT (role_name)
DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()
```

- **Drop** deletes the row only after the role is gone, because the vault is kept by role and not by database.

The passwords of Redis ACL users lie beside them, with the same key and format, in a table of their own, because a Redis user and a role can have the same name ([ADR-023](decisions/ADR-023-saved-redis-passwords.md)):

```text
Table: public.redis_credentials
Primary key: username text
Ciphertext: encrypted_password text (ASCII Fernet token)
Timestamp: updated_at timestamptz
```

- The installer makes the table. In a vault from 1.3 the first saved password does.
- **Create and rotate** of a user write the row after Redis has the password, in place of an earlier one, with 5 seconds at most. When that fails, the user or the rotation stays.
- **Reveal** decrypts the row and compares the SHA-256 of the password with the ones that Redis has for this user before it shows it.
- **Delete** of a user deletes the row after Redis has deleted the user. One that stays behind is never shown.
- Neither the older console nor Redgres 1.3 knows this table; both leave it alone.

Do not rotate or repurpose the legacy secret in the same change as the application migration. A future dedicated key/versioned envelope needs an ADR and reversible migration tool.

## Configuration files

Owners and modes of every folder are in [DEPLOYMENT.md](DEPLOYMENT.md#2-filesystem-hierarchy). The files with secrets:

```text
/etc/redgres/postgres.pass                        redgres:redgres 0600
/etc/redgres/redis.url                            redgres:redgres 0600
/etc/redgres/redis.pass                           root:root       0600
/etc/redgres/pgadmin/                             root:root       0700
/var/lib/redgres/redisinsight/                    5540:1000       0700
/etc/redgres/secrets/legacy-vault-secret          root:root       0600
/var/lib/redgres/secrets/cloudflare-api-token     redgres:redgres 0600
/var/lib/redgres/secrets/cloudflared-tunnel-token  redgres:redgres 0600
/var/lib/redgres/secrets/cloudflare-oauth-client.json redgres:redgres 0600
/var/lib/redgres/secrets/cloudflare-oauth-token.json  redgres:redgres 0600
/var/lib/redgres/secrets/certbot-dns.ini          redgres:redgres 0600
/var/lib/redgres/secrets/two-step.key             redgres:redgres 0600
/var/lib/redgres/secrets/alerts.json              redgres:redgres 0600
/var/lib/redgres-tls/certbot-dns.ini              root:root       0600
```

The database of Redis Insight, `redisinsight.db`, holds the passwords of the connections that the owner saved there, not encrypted. No route of Redgres reads it, the installer enters none, and only the console's gate reaches the program ([ADR-014](decisions/ADR-014-expert-tool-launch.md)).

`redgres.env` (`root:redgres 0660`) holds no secret. The web process cannot read a file of root, so the installer keeps the generated legacy-vault source and its exact managed-key marker `root:root 0600`, then uses `LoadCredential=` to expose an ephemeral read-only copy in the unit credential directory. Only the root-owned marker authorizes privileged unit regeneration to select the canonical source; app-writable `redgres.env` cannot suppress or replace it. systemd presents the private copy as `root:root 0440`; production accepts only that exact filename, ownership, mode, and active `/run/credentials/...` path. The unit's `ExecStart` forces production mode and sets the managed credential path; when no trusted marker exists it explicitly clears the vault variable. `EnvironmentFile` values cannot override either property. During an upgrade, a legacy source is adopted only when root stages the exact bytes as `root:root 0600` beneath trusted ancestors and writes that path to the one-time `root:root 0600` `/etc/redgres/secrets/legacy-vault-secret.adopt` manifest. The privileged installer descriptor-pins the manifest, staged source, and configured owner-only legacy source, requires bounded non-symlink files beneath non-writable root/owner ancestors, compares exact bytes, copies to the canonical source, creates the marker, and consumes the manifest; missing authorization, duplicates, mismatch, unsafe metadata, collisions, and invalid markers fail before service mutation. Rollback to a pre-1.1.9 reader keeps the root source authoritative and copies the systemd credential into a service-private `0600` runtime file before starting the old binary. Ordinary group-readable `0640` sources remain rejected.

Application secret inputs must be regular files, not symlinks. Redgres validates the final path component and the opened file identity, then checks production permissions from the open file before reading its contents.

## Rotation

Every secret class needs owner, trigger, steps, verification, rollback/compensation, and dependent-service inventory. Rotating a database/Redis project credential requires explicit downstream application coordination; Redgres cannot update unknown consumers automatically.
