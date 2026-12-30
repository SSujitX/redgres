# Deployment architecture

Where the installer puts what, and who may reach it. What passed on a real host is in [TRACEABILITY.md](TRACEABILITY.md).

## 1. Supported production profile

- Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, or AlmaLinux 9 or 10, on amd64. What each of them passed is in [COMPATIBILITY.md](COMPATIBILITY.md#operating-systems).
- systemd for Redgres, a selected supported PostgreSQL release (17, 18 or 19), PgBouncer, cloudflared, timers, and log lifecycle.
- Docker Engine + Compose plugin for a selected supported Redis release (8.12 or 8.2; 8.8 on servers that have it) and optional Redis Insight.
- PostgreSQL and PgBouncer host-native to preserve existing cluster integration and simplify direct backup/recovery.
- Cloudflare Tunnel + Access for browser consoles.
- Certbot with the DNS challenge for the certificates of the databases.
- UFW where the system has it (Ubuntu; on Debian after `apt-get install ufw`), on AlmaLinux firewalld, plus provider firewall/security group where available.
- The host firewall stays the operator's: Redgres never changes it ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)). Close or mask any host service you do not use — for example `cockpit.socket` on `9090/tcp`, which AlmaLinux's default `public` zone allows and which Redgres neither installs nor uses.

Kubernetes and an installation in containers only are out of scope: one path that is tested, not two that are half tested.

The authoritative choices, defaults, detection rules, and required test combinations are in [COMPATIBILITY.md](COMPATIBILITY.md). Exact patch versions, package repositories, image tags, and image digests are pinned by each Redgres release; deployment never follows an upstream `latest` tag. The live installer path installs **named** packages: `postgresql-17|18|19` (AlmaLinux: `postgresql17|18|19-server`) from PGDG and the Docker packages of the system or, on Debian 12 and AlmaLinux, of Docker itself ([the table](COMPATIBILITY.md#operating-systems)). It records the resolved versions. A working Docker engine that is already on the host is used, and no Docker package is installed ([INSTALLER_SPEC.md](INSTALLER_SPEC.md)). That is not a COMPATIBILITY.md §6 widening of production support.

PostgreSQL may be safely adopted when already installed or provisioned fresh on this host. PostgreSQL packages, optional extension packages, per-database extension state, preload/restart changes and PgBouncer are separate lifecycles governed by [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md); no production profile installs every optional capability.

## 2. Filesystem hierarchy

```text
/opt/redgres/
├── releases/<version>/          # redgres (with the web files and migrations inside), VERSION, installer/
└── current -> releases/<version>

/etc/redgres/
├── redgres.env                  # settings without secrets
├── postgres.pass, redis.pass, redis.url
├── pgadmin/                     # for root and Docker
├── redisinsight/                # the script that opens the socket of Redis Insight
└── secrets/                     # key of the vault

/var/lib/redgres/
├── redgres.db                   # SQLite state
├── redis/, pgadmin/, redisinsight/  # data of the containers
├── redisinsight-door/           # the socket through which the console reaches Redis Insight
├── secrets/                     # Cloudflare tokens, the pgAdmin login, the key of the second step, where alerts go
└── backups/                     # backup sets, see BACKUP_RECOVERY.md
    └── sets/<id>/
```

`journald` is primary logging. `redgres.service` has a journal of its own, read with `journalctl --namespace=+redgres -u redgres`. What is kept and for how long is in [OPERATIONS.md](OPERATIONS.md#disk-space).

What the installer sets:

| Path | Owner/mode | Notes |
|---|---|---|
| `/opt/redgres` | `root:root 0755` | Releases immutable to service user |
| `/etc/redgres` | `root:redgres 0750` | Directory traversal limited; not used for PostgreSQL TLS files |
| `/etc/redgres/postgres.pass`, `/etc/redgres/redis.url` | `redgres:redgres 0600` | Password of `redgres_admin` and the address of Redis with its password. The web process reads both |
| `/etc/redgres/redis.pass` | `root:root 0600` | Password of the Redis user `default` |
| `/etc/redgres/secrets` | `root:redgres 0750` | Key of the vault; the web process cannot replace what is in it |
| `/etc/redgres/secrets/legacy-vault-secret` | `root:root 0600` | Key material of the vault, made once and handed over as a systemd credential |
| `/etc/redgres/secrets/legacy-vault-secret.managed` | `root:root 0600` | Root-only authority that keeps the managed source selected across upgrades |
| `/etc/redgres/secrets/legacy-vault-secret.adopt` | `root:root 0600` | Optional one-time root authorization for a legacy source path; consumed after successful adoption |
| `/etc/ssl/redgres` | `root:root 0755` | Staging Let's Encrypt copies |
| `/etc/postgresql/*/main/redgres-*.pem` | `postgres:postgres` `0644`/`0600` | Files PostgreSQL reload can re-read |
| `redgres.env` | `root:redgres 0660` | Mutable non-secret application settings only; never a trust source for privileged credential selection |
| `/etc/redgres/pgadmin` | `root:root 0700` | What root and Docker read for pgAdmin: its two passwords, the secret of the console, the hook that prints the master password, the environment file for Docker Compose |
| `/etc/redgres/redisinsight/door.js` | `root:root 0644` | The script that Redis Insight loads first and that opens its socket; no secret. Every update writes it again |
| `/var/lib/redgres/redisinsight` | `5540:1000 0700` | Data of Redis Insight, with the passwords that are saved in it |
| `/var/lib/redgres/redisinsight-door` | `5540:redgres 0750` | The socket of Redis Insight, the only way to it |
| `/var/lib/redgres` | `root:redgres 1770` next to containers, `redgres:redgres 0750` without | State of the console. The sticky bit keeps the web process from exchanging the folders of the containers |
| `/var/lib/redgres/secrets` | `redgres:redgres 0700` | Cloudflare tokens, the token of the tunnel, copies of the pgAdmin login and of the secret of the console, what opens the key of the second step at sign-in; files `0600` |
| `/var/lib/redgres/bootstrap.closed` | `redgres:redgres 0600` while the setup address is open, `root:redgres 0640` after it closed | Marks the setup address ([ADR-024](decisions/ADR-024-setup-address-until-the-domain-works.md)) closed for good. The web process writes it; at the close the root helper rewrites it as root, so the web process cannot remove it in the sticky state folder and have the port created again ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)) |
| `/var/lib/redgres-tls` | `root:root 0755` | Results of the certificate job (`0644`) and its own copy of the DNS token (`0600`) |
| `/var/lib/redgres/log-limit` | `redgres:redgres 0600` | Limit for the server logs in MB, written by Redgres. The root job accepts only the values of the console |
| `/etc/systemd/journald@redgres.conf` | `root:root 0644` | Limit of 32 MB for the journal of `redgres.service`; every update writes it again |
| `/var/lib/redgres/backups` | `redgres:redgres 0700` | Backup sets; files `0600` |
| `/var/lib/redgres-terminal` | `root:root 0700` | The terminal helper's own hash of the owner password; exists once the terminal was turned on |
| `/var/lib/redgres-care` | `root:root 0755` | What the job for updates and extensions found and did (`state.json`, `run.json`, readable by everybody) and what the programs said (`run.log`, `root:redgres 0640`). The console asks through `/var/lib/redgres/server-care.request` |
| `/var/lib/redgres-backup` | `root:root 0755` | What the jobs for backups and restores do and did (`backup.json`, `restore.json`, `kept.json`, `moved.json`, readable by everybody). `private` in it (`0700`) has the lock of the two jobs and what a restore has to finish or take back. An update, a rollback and an older version leave this folder alone |
| `/var/lib/redgres/backup.request`, `restore.request`, `backup.stop` | `redgres:redgres 0600` | What the console asks these two jobs for: a backup, a restore, or the end of one. The jobs check it again |
| `/var/lib/redgres/backup-schedule.json` | `redgres:redgres 0600` | When automatic backups run and for how many days they are kept; there once the owner chose something. The root job takes only what the page can offer |
| `/var/lib/redgres/incoming`, `/var/lib/redgres/opened` | `redgres:redgres 0700` | Backups that came from a file: still locked for at most a day, opened for a week |
| `/run/redgres-terminal.sock`, `/run/redgres-logs.sock` | `root:redgres 0660` | Made by systemd; the only way from Redgres to its two root helpers |
| `/var/lib/redgres/postgres-access.request` | `redgres:redgres 0600` | Who may reach PostgreSQL, as the console asks for it; the root job checks it again |
| `/var/lib/redgres-access` | `root:root 0755` | `postgres.result`: what is in force, readable for the console, no secret. `postgres.undo` exists only while a change is made and holds the state that a run after a power cut goes to: the one from before, or closed |
| `/etc/systemd/system/redgres-console.socket`, `redgres-pgadmin.socket`, `redgres-redisinsight.socket`, `redgres-setup.socket` | `root:root 0644` | The ports of the console, held by root ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)). `/usr/libexec/redgres/ports.sh` writes them for the addresses in `redgres.env` before every start of the console, so a change by hand is gone at the next one |
| `/etc/systemd/system/redgres.service.d/redgres.conf` | `root:root 0644` | Lets the console take these ports. Files of the owner in the same folder stay |
| `/var/lib/redgres.swap` | `root:root 0600` | Swap file of 1 GB, only on servers with less than 4 GB of memory that had no swap ([ADR-036](decisions/ADR-036-a-swap-file-for-small-servers.md)). `/etc/systemd/system/var-lib-redgres.swap.swap` turns it on |
| `/run/redgres-access/lock` | `root:root 0600` | Held by whoever changes the settings of PostgreSQL and PgBouncer: the access job and both certificate scripts |

Redis data ownership follows the container UID/GID and must be explicitly validated; do not recursively chown it to `redgres`.

### AlmaLinux

The files of Redgres are where they are on Ubuntu and Debian. This differs, here with PostgreSQL 19:

| What | Where |
|---|---|
| Data of PostgreSQL | `/var/lib/pgsql/19/data` |
| Settings of PostgreSQL | `/etc/postgresql/19/main/`: `postgresql.conf`, `pg_hba.conf`, `pg_ident.conf`, `conf.d/`. The `postgresql.conf` in the data folder ends with four lines that point there. The `pg_hba.conf` in the data folder is not read. |
| Programs of PostgreSQL | `/usr/pgsql-19/bin`; `psql` and `pg_dump` also in `/usr/bin` |
| Services | `postgresql-19.service`, `pgbouncer.service` |
| Logs of the databases | `/var/log/postgresql/postgresql-19-main.log` and `pgbouncer.log`, kept short by `/etc/logrotate.d/redgres-postgresql` |
| PgBouncer | runs as `pgbouncer`, its socket is in `/run/pgbouncer` |
| First certificate of the databases | `/etc/pki/tls/private/ssl-cert-snakeoil.pem` and `.key`, made by the installer |
| Package sources | `/etc/yum.repos.d/redgres-postgresql.repo`, `docker-ce.repo`, `cloudflared.repo`; EPEL for certbot. Packages are checked against their key; those of PostgreSQL and Docker are pinned by fingerprint. |
| Firewall | firewalld |

SELinux stays enforcing. Redgres sets no rule and no exception: its files have the labels of their folders, and PostgreSQL, PgBouncer and Redgres run as `unconfined_service_t`, as the packages of PostgreSQL do without Redgres. This was tried on virtual machines with AlmaLinux 9 and 10, and with an upgrade, the way back and a backup on two rented servers where SELinux was turned on; the others ran in permissive mode, as they came ([COMPATIBILITY.md](COMPATIBILITY.md#operating-systems)).

## 3. Services and bindings

| Service | Manager | Bind/listener |
|---|---|---|
| Redgres | systemd | `127.0.0.1:8790`; `0.0.0.0:8989` until the domain works ([the setup address](DOMAIN_AND_NETWORK.md#the-setup-address)) |
| Doors to the expert tools | inside Redgres | `127.0.0.1:5050` (pgAdmin), `127.0.0.1:5540` (Redis Insight) |
| Ports of the console (`redgres-ports`) | systemd, as root, before every start of Redgres | the sockets of the two rows above. Root holds them, also while Redgres does not run, and Redgres answers on them ([OPERATIONS.md](OPERATIONS.md#the-ports-of-the-console)) |
| Terminal and Logs helpers | systemd, started on demand as root | Unix sockets in `/run`, no network port |
| Limit for the server logs (`redgres-logs-tidy`) | systemd timer and path unit, as root | none |
| Updates, clean-up, restarts and extensions of PostgreSQL from the console (`redgres-care`) | systemd path unit, timer and start of the server, as root | none; asks the package servers and `github.com` with `api.github.com` |
| Access job (`redgres-access`) | systemd, root, started by a request of the console, every hour by a timer, and at every start of the server | none |
| Backups (`redgres-backup`) | systemd timer that looks every half hour whether one is due (`redgres-backup-due`), and a path unit for the page Backup and restore, as root | none |
| Restores (`redgres-restore`) | systemd path unit, and at every start of the server, as root | none |
| Copies of the backups (`redgres-copies`) | systemd socket, as root, started by a backup or by the console | none; sends to the one place that the owner chose |
| Certificates (`redgres-tls-issue`) | systemd path unit, and a timer that belongs to it and looks every hour, as root | none; asks Let's Encrypt and Cloudflare |
| Closing port 8989 and removing its firewall rule (`redgres-bootstrap-ufw-remove`) | systemd path unit, as root | none |
| PostgreSQL 17, 18 or 19 | systemd | `127.0.0.1:5432` |
| PgBouncer | systemd | `127.0.0.1:6432` |
| Redis 8.2, 8.8 or 8.12, without TLS | Docker | `127.0.0.1:6380`; for containers of this server `redgres-redis:6379` on the internal Docker network `redgres` |
| pgAdmin | Docker | `127.0.0.1:5052` |
| Redis Insight | Docker | no port; the Unix socket `/var/lib/redgres/redisinsight-door/http.sock`, for the console only ([ADR-014](decisions/ADR-014-expert-tool-launch.md)) |
| cloudflared | systemd | outbound tunnel, no listener |

The installer opens no database port, also not after a domain is connected.

The owner opens PostgreSQL and PgBouncer in the console, for the addresses that may connect ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)). Both then listen on every address of the server, and these files decide who gets in:

| File | While open | Closed |
|---|---|---|
| `/etc/postgresql/<version>/main/conf.d/redgres-listen.conf` | `listen_addresses = '*'` | `listen_addresses = '127.0.0.1'` |
| `/etc/postgresql/<version>/main/pg_hba.conf` | a block between `# BEGIN redgres-access` and `# END redgres-access`, after the lines that were there | no block |
| `/etc/pgbouncer/pgbouncer.ini` | `listen_addr = *`, `auth_type = hba`, `auth_hba_file = /etc/pgbouncer/redgres-hba.conf` | `listen_addr = 127.0.0.1`, `auth_type = scram-sha-256` |
| `/etc/pgbouncer/redgres-hba.conf` | the same rules for PgBouncer | no file |

From other computers only TLS with SCRAM is accepted, only for the listed addresses, and never for a superuser, a role that can create roles or replicate, `redgres_admin`, `postgres`, the databases `postgres`, `template1` and `database_console_vault`, replication, or the console of PgBouncer. The server reaches both through its own addresses as well. Containers on the server have addresses of their own and count as other computers: let in their network, for example `172.17.0.0/16`.

With PgBouncer, `pg_hba.conf` begins with `local postgres redgres_admin scram-sha-256`, open or closed: there PgBouncer asks for the passwords of its clients ([ADR-003](decisions/ADR-003-network-boundaries.md#2026-12-30-who-has-the-port), point 8). Without that line nobody signs in on port 6432.

The job changes only what the installer wrote. When one of these settings was changed by hand, or `ALTER SYSTEM` sets `listen_addresses`, it touches nothing and says that it does not manage this server. Lines of the owner in `pg_hba.conf` stay as they are. They can let others in as soon as PostgreSQL listens outside; the job writes a warning to its journal when there are such lines.

Ports are discovered and checked before installation. The installer fails on unexplained conflicts.

## 4. Release model

A release is `redgres_<version>_linux_amd64.tar.gz`, the list of its parts and `SHA256SUMS`, which has a line for both. The archive holds the program, `VERSION` and the installer of that version, and the licence of Redgres and those of its parts (`installer/LICENSE`, `installer/THIRD_PARTY_NOTICES.txt`). Releases are not signed.

The list, `redgres_<version>_sbom.cdx.json`, is CycloneDX 1.6 and is what scanners read: every Go module in the program and Go itself, every package in the page, and what is copied into the repository, each with its version and licence, and with the checksum that `go.sum` or `web/bun.lock` has for it. `cmd/parts` makes it from the built program and `web/bun.lock`, and the same program gives the same list. It stops the build when a part has no licence, one it does not know, or one that is not in the list in `cmd/parts/licences.go`. Nothing on a server needs the list, so the installer and `upgrade.sh` do not download it.

An update checks the sum, unpacks into a new folder, switches `current` in one step, restarts and asks for the health. The program applies the migrations of SQLite when it starts. When the new version does not become healthy, the update goes back by itself. The running release and the two before it are kept; a successful update removes older ones.

Rollback flips the symlink to a prior binary after restoring that release's runtime snapshot, and requires a passing health check. It does **not** check SQLite schema compatibility (releases do not declare one), and prints `schema_compat: not checked`: read the release notes before going back across a migration. It does not modify PostgreSQL/Redis data, vault records, credentials, or DNS.

## 5. Cloudflare

- `cloudflared` comes from Cloudflare's apt or rpm repository. The signing key is trusted because it is downloaded over HTTPS from `pkg.cloudflare.com`. Its fingerprint is not pinned: Cloudflare publishes none to compare with, and replaced the key in October 2025, so a pinned value would add no independent trust and would break installs at the next change. The key is refreshed on every run.
- One remotely managed tunnel publishes all names for the browser. Its token is a secret: never in the history of a shell, the text of a unit or the repository.
- Cloudflare Access policies should use least privilege, MFA/identity requirements, short sessions, and deny-by-default.
- Route changes require origin health checks before and external Access tests after.
- The DNS records of the databases are DNS-only (grey cloud).

## 6. TLS

- The names `db` and `rs` get certificates through DNS-01. PostgreSQL and PgBouncer use the one of `db`; the one of `rs` is only prepared, because Redis has no TLS in this release.
- Services use full chain and private key with least-readable ownership.
- PostgreSQL remote clients should prefer hostname verification (`verify-full`) with a trusted CA; `require` encrypts but does not necessarily verify identity in all client configurations.
- Renewal hook validates certificate dates/names, copies atomically, validates service config, reloads service, and verifies a real TLS connection.
- Alert well before expiry.

## 7. Firewall

Only SSH needs to be open. The console and the expert tools are never published on a port of the server. Limit SSH to known addresses where that is possible.

Verification checks both firewall policy and actual socket bindings; a firewall rule alone does not prove a service is private.

Where UFW is active, opening PostgreSQL adds one rule per address for 5432 and 6432, with the comment `redgres-database`. Closing removes exactly those. A rule of the owner that says the same is left alone, and UFW is never turned on. If UFW is turned on later, the next hourly run adds the rules; `systemctl start redgres-access` does it at once. While UFW is off, the rules that are there stay. A rule of the owner that denies and stands earlier wins. The firewall of a hosting provider is outside of what Redgres sees.

On AlmaLinux the same holds for firewalld. Its rules have no comments, so those of Redgres are rich rules with the priority `15432`, in force and saved, in every zone that a computer can come in through. firewalld is never turned on. While it is off no rule is added, and closing removes the saved ones.

Until the domain works, port 8989 is open for the address of the owner only ([the setup address](DOMAIN_AND_NETWORK.md#the-setup-address)). On Ubuntu and Debian that is a UFW rule with the comment `redgres-bootstrap`. On AlmaLinux it is a rich rule of firewalld with the priority 8989, in the zone of the network interface, both saved and in force. When the port closes, a root helper removes every rule for 8989, in all zones.

## 8. Host resource guidance

| Memory | Processors | Good for |
|---|---|---|
| 1 GB | 1 | Trying Redgres. The installer refuses less than 900 MB. Hardly anything is left for databases |
| 2 GB | 1 | The smallest server for websites: one to three small ones |
| **4 GB** | 2 | **Recommended.** About ten small websites. From here on PostgreSQL takes 200 connections instead of 100 |
| 8 GB or more | 4 | 10 to 20 websites |

The disk needs 4 GB free for the installation. Recommended are 40 GB or more on an SSD: the data, the backups of a week on the same disk, and 1 GB of logs. The system with all of Redgres, the expert tools and two nearly empty databases used 0.6 to 1.7 GB of memory on the virtual machines of the rehearsal, which have 6 GB. These sizes are for small websites whose data fits into memory; they are a starting point and no promise, because what decides is the data and the queries. How many connections the websites get, and how that was reckoned, is in [ADR-033](decisions/ADR-033-limits-for-many-websites.md).

**Swap.** Rented servers have none. Below 4 GB of memory the installer makes a swap file of 1 GB, unless there is some already ([ADR-036](decisions/ADR-036-a-swap-file-for-small-servers.md)). On a server with 1 GB, 550 MB of it were in use after the installation and the first tests; without it that server stood still for minutes. It needs 1 GB more on the disk, 5024 MB free in all; with less there is none, and the installer says so. In containers such as LXC the swap belongs to the server below.

A fresh installation gives PostgreSQL and Redis a quarter of the memory each and Redis no right to delete keys ([INSTALLER_SPEC.md](INSTALLER_SPEC.md)); a cache may want another limit and an eviction policy. Avoid memory overcommit between PostgreSQL, Redis, Docker, and backup compression.

## 9. Pre-production evidence

- Complete hardware/disk/RAM/service/DNS/port inventory.
- Existing PostgreSQL cluster/version/data/config backup and restore rehearsal.
- Existing PostgreSQL package/extension/preload/PgBouncer inventory, or an approved fresh PostgreSQL and extension desired-state plan.
- Redis persistence mode, volume, ACL file, memory policy, and TLS inventory.
- Certificate names/renewal and Cloudflare routes/Access policies.
- Real application source IPs and connection pooling requirements.
- Conflict-free loopback ports.
- Tested installer in both modes on disposable hosts.
