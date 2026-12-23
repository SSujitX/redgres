# Deployment architecture

Status: target and provisional until verified against the live VPS.

## 1. Supported production profile

- Ubuntu Server 24.04 LTS (production profile). The installer also accepts Ubuntu 22.04 and 26.04, Debian 12 and 13 and AlmaLinux 9 and 10; which of them passed the rehearsal is in [COMPATIBILITY.md](COMPATIBILITY.md#operating-systems); none of these is production-supported until §6 there.
- systemd for Redgres, a selected supported PostgreSQL 17/18 release, PgBouncer, cloudflared, timers, and log lifecycle.
- Docker Engine + Compose plugin for a selected supported Redis 8.2/8.8 release and optional Redis Insight.
- PostgreSQL and PgBouncer host-native to preserve existing cluster integration and simplify direct backup/recovery.
- Cloudflare Tunnel + Access for browser consoles.
- Certbot DNS challenge for raw database TLS certificates.
- UFW where the system has it (Ubuntu; on Debian after `apt-get install ufw`), on AlmaLinux firewalld, plus provider firewall/security group where available.

Kubernetes is out of scope. A fully containerized alternative may be documented later, but production should have one supported path, not two half-tested paths.

The authoritative choices, defaults, detection rules, and required test combinations are in [COMPATIBILITY.md](COMPATIBILITY.md). Exact patch versions, package repositories, image tags, and image digests are pinned by each Redgres release; deployment never follows an upstream `latest` tag. The live installer path installs **named** packages: `postgresql-17|18` (AlmaLinux: `postgresql17|18-server`) from PGDG and the Docker packages of the system or, on Debian 12 and AlmaLinux, of Docker itself ([the table](COMPATIBILITY.md#operating-systems)). It records the resolved versions. A working Docker engine that is already on the host is used, and no Docker package is installed ([INSTALLER_SPEC.md](INSTALLER_SPEC.md)). That is not a COMPATIBILITY.md §6 widening of production support.

PostgreSQL may be safely adopted when already installed or provisioned fresh on this host. PostgreSQL packages, optional extension packages, per-database extension state, preload/restart changes and PgBouncer are separate lifecycles governed by [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md); no production profile installs every optional capability.

## 2. Filesystem hierarchy

```text
/opt/redgres/
├── releases/<version>/          # immutable binary, web assets if external, release metadata
├── current -> releases/<version>
└── deploy/                      # versioned operational entry points

/etc/redgres/
├── redgres.env                  # non-secret configuration
└── secrets/                     # credentials/token files or systemd credential sources

/var/lib/redgres/
├── redgres.db                   # SQLite state
├── redis/                       # Redis persistent bind mounts (service ownership may differ)
├── secrets/                     # Cloudflare tokens and the pgAdmin login
└── backups/                     # backup sets, see BACKUP_RECOVERY.md
    └── sets/<id>/
```

`journald` is primary logging. `redgres.service` has a journal of its own, read with `journalctl --namespace=+redgres -u redgres`. `/var/log/redgres` is optional only for tools that require files. What is kept and for how long is in [OPERATIONS.md](OPERATIONS.md#disk-space).

Recommended permissions, adjusted for the selected systemd credential mechanism:

| Path | Owner/mode | Notes |
|---|---|---|
| `/opt/redgres` | `root:root 0755` | Releases immutable to service user |
| `/etc/redgres` | `root:redgres 0750` | Directory traversal limited; not used for PostgreSQL TLS files |
| `/etc/redgres/secrets` | `root:redgres 0750` | Root-controlled application-secret directory; service cannot replace entries |
| `/etc/redgres/secrets/legacy-vault-secret` | `root:root 0600` | Fresh-install Fernet KDF source; generated once and loaded through systemd credentials |
| `/etc/redgres/secrets/legacy-vault-secret.managed` | `root:root 0600` | Root-only authority that keeps the managed source selected across upgrades |
| `/etc/redgres/secrets/legacy-vault-secret.adopt` | `root:root 0600` | Optional one-time root authorization for a legacy source path; consumed after successful adoption |
| `/etc/ssl/redgres` | `root:root 0755` | Staging Let's Encrypt copies |
| `/etc/postgresql/*/main/redgres-*.pem` | `postgres:postgres` `0644`/`0600` | Files PostgreSQL reload can re-read |
| `redgres.env` | `root:redgres 0660` | Mutable non-secret application settings only; never a trust source for privileged credential selection |
| secret source files | `root:root 0600` | Inject via systemd credentials; group-readable `0640` is not accepted by the production reader |
| `/etc/redgres/pgadmin` | `root:root 0700` | What root and Docker read for pgAdmin: its two passwords, the hook that prints the master password, the environment file for Docker Compose |
| `/var/lib/redgres` | `root:redgres 1770` next to containers, `redgres:redgres 0700` without | SQLite/application state. The sticky bit keeps the web process from exchanging the folders of the containers |
| `/var/lib/redgres/log-limit` | `redgres:redgres 0600` | Limit for the server logs in MB, written by Redgres. The root job accepts only the values of the console |
| `/etc/systemd/journald@redgres.conf` | `root:root 0644` | Limit of 32 MB for the journal of `redgres.service`; every update writes it again |
| `/var/lib/redgres/backups` | `redgres:redgres 0700` | Backup sets; files `0600` |
| `/var/lib/redgres-terminal` | `root:root 0700` | The terminal helper's own hash of the owner password; exists once the terminal was turned on |
| `/var/lib/redgres-care` | `root:root 0755` | What the job for updates found and did (`state.json`, `run.json`, readable by everybody) and what the programs said (`run.log`, `root:redgres 0640`). The console asks through `/var/lib/redgres/server-care.request` |
| `/run/redgres-terminal.sock`, `/run/redgres-logs.sock` | `root:redgres 0660` | Made by systemd; the only way from Redgres to its two root helpers |
| `/var/lib/redgres/postgres-access.request` | `redgres:redgres 0600` | Who may reach PostgreSQL, as the console asks for it; the root job checks it again |
| `/var/lib/redgres-access` | `root:root 0755` | `postgres.result`: what is in force, readable for the console, no secret. `postgres.undo` exists only while a change is made and holds the state that a run after a power cut goes to: the one from before, or closed |
| `/run/redgres-access/lock` | `root:root 0600` | Held by whoever changes the settings of PostgreSQL and PgBouncer: the access job and both certificate scripts |

Redis data ownership follows the container UID/GID and must be explicitly validated; do not recursively chown it to `redgres`.

### AlmaLinux

The files of Redgres are where they are on Ubuntu and Debian. This differs:

| What | Where |
|---|---|
| Data of PostgreSQL | `/var/lib/pgsql/18/data` |
| Settings of PostgreSQL | `/etc/postgresql/18/main/`: `postgresql.conf`, `pg_hba.conf`, `pg_ident.conf`, `conf.d/`. The `postgresql.conf` in the data folder ends with four lines that point there. The `pg_hba.conf` in the data folder is not read. |
| Programs of PostgreSQL | `/usr/pgsql-18/bin`; `psql` and `pg_dump` also in `/usr/bin` |
| Services | `postgresql-18.service`, `pgbouncer.service` |
| Logs of the databases | `/var/log/postgresql/postgresql-18-main.log` and `pgbouncer.log`, kept short by `/etc/logrotate.d/redgres-postgresql` |
| PgBouncer | runs as `pgbouncer`, its socket is in `/run/pgbouncer` |
| First certificate of the databases | `/etc/pki/tls/private/ssl-cert-snakeoil.pem` and `.key`, made by the installer |
| Package sources | `/etc/yum.repos.d/redgres-postgresql.repo`, `docker-ce.repo`, `cloudflared.repo`; EPEL for certbot. Packages are checked against their key; those of PostgreSQL and Docker are pinned by fingerprint. |
| Firewall | firewalld |

SELinux stays enforcing. Redgres sets no rule and no exception: its files have the labels of their folders, and PostgreSQL, PgBouncer and Redgres run as `unconfined_service_t`, as the packages of PostgreSQL do without Redgres. This follows from the policy of AlmaLinux 9 and 10; it has not been tried on a server with SELinux on yet ([COMPATIBILITY.md](COMPATIBILITY.md#operating-systems)).

## 3. Services and bindings

| Service | Manager | Bind/listener |
|---|---|---|
| Redgres | systemd | `127.0.0.1:8790` during migration |
| Terminal and Logs helpers | systemd, started on demand as root | Unix sockets in `/run`, no network port |
| Limit for the server logs (`redgres-logs-tidy`) | systemd timer and path unit, as root | none |
| Updates, clean-up and restarts from the console (`redgres-care`) | systemd path unit, timer and start of the server, as root | none; asks the package servers and `api.github.com` |
| Access job (`redgres-access`) | systemd, root, started by a request of the console, every hour by a timer, and at every start of the server | none |
| Legacy database app | existing systemd/container | `127.0.0.1:6969` |
| Legacy Redact | existing systemd | `127.0.0.1:8787` |
| Selected PostgreSQL 17/18 | systemd | local + required external interface on 5432 |
| PgBouncer | systemd | local + required external interface on 6432 |
| Selected Redis 8.2/8.8 plaintext | Docker | loopback/container network 6379 only |
| Selected Redis 8.2/8.8 TLS | Docker/proxy design | external 6380 |
| Redis Insight | Docker | `127.0.0.1:5540` |
| pgAdmin | Apache/container | loopback selected port |
| cloudflared | systemd | outbound tunnel; no inbound listener required |

This is the target. The live installer of this release binds PostgreSQL to `127.0.0.1:5432`, PgBouncer to `127.0.0.1:6432` and Redis without TLS to `127.0.0.1:6380`. It opens no database port, also not after a domain is connected.

The owner opens PostgreSQL and PgBouncer in the console, for the addresses that may connect ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)). Both then listen on every address of the server, and these files decide who gets in:

| File | While open | Closed |
|---|---|---|
| `/etc/postgresql/<version>/main/conf.d/redgres-listen.conf` | `listen_addresses = '*'` | `listen_addresses = '127.0.0.1'` |
| `/etc/postgresql/<version>/main/pg_hba.conf` | a block between `# BEGIN redgres-access` and `# END redgres-access`, after the lines that were there | no block |
| `/etc/pgbouncer/pgbouncer.ini` | `listen_addr = *`, `auth_type = hba`, `auth_hba_file = /etc/pgbouncer/redgres-hba.conf` | `listen_addr = 127.0.0.1`, `auth_type = scram-sha-256` |
| `/etc/pgbouncer/redgres-hba.conf` | the same rules for PgBouncer | no file |

From other computers only TLS with SCRAM is accepted, only for the listed addresses, and never for a superuser, a role that can create roles or replicate, `redgres_admin`, `postgres`, the databases `postgres`, `template1` and `database_console_vault`, replication, or the console of PgBouncer. The server reaches both through its own addresses as well. Containers on the server have addresses of their own and count as other computers: let in their network, for example `172.17.0.0/16`.

The job changes only what the installer wrote. When one of these settings was changed by hand, or `ALTER SYSTEM` sets `listen_addresses`, it touches nothing and says that it does not manage this server. Lines of the owner in `pg_hba.conf` stay as they are. They can let others in as soon as PostgreSQL listens outside; the job writes a warning to its journal when there are such lines.

Ports are discovered and checked before installation. The installer fails on unexplained conflicts.

## 4. Release model

Each release directory contains:

- `redgres` binary;
- `VERSION` with semantic version, Git commit, build time, Go version;
- `SHA256SUMS` and optionally signature/provenance;
- migration files embedded or checksummed;
- operator release notes.

Deployment extracts to a new immutable release, verifies checksums, runs compatibility/preflight checks, applies forward-safe SQLite migrations, switches `current` atomically, restarts, and runs health verification. The running release and the two before it are kept; a successful update removes older ones.

Rollback flips the symlink to a prior binary after restoring that release's runtime snapshot, and requires a passing health check. It does **not** check SQLite schema compatibility (releases do not declare one), and prints `schema_compat: not checked`: read the release notes before going back across a migration. It does not modify PostgreSQL/Redis data, vault records, credentials, or DNS.

## 5. Cloudflare

- `cloudflared` comes from Cloudflare's apt or rpm repository. The signing key is trusted because it is downloaded over HTTPS from `pkg.cloudflare.com`. Its fingerprint is not pinned: Cloudflare publishes none to compare with, and replaced the key in October 2025, so a pinned value would add no independent trust and would break installs at the next change. The key is refreshed on every run.
- One remotely managed tunnel may publish all browser hostnames.
- Store the tunnel token as a bearer secret, not in shell history, unit command text, repository, or general environment dumps.
- Cloudflare Access policies should use least privilege, MFA/identity requirements, short sessions, and deny-by-default.
- Route changes require origin health checks before and external Access tests after.
- Direct/raw database DNS records are grey-cloud/DNS-only in this architecture.

## 6. TLS

- PostgreSQL and Redis public names receive certificates through DNS-01.
- Services use full chain and private key with least-readable ownership.
- PostgreSQL remote clients should prefer hostname verification (`verify-full`) with a trusted CA; `require` encrypts but does not necessarily verify identity in all client configurations.
- Renewal hook validates certificate dates/names, copies atomically, validates service config, reloads service, and verifies a real TLS connection.
- Alert well before expiry.

## 7. Firewall

Default deny inbound. Permit only expected listeners. Where application egress addresses are stable, create narrow source rules for 5432/6432/6380. SSH is source-limited when feasible. UI ports are neither published nor allowed.

Verification checks both firewall policy and actual socket bindings; a firewall rule alone does not prove a service is private.

Where UFW is active, opening PostgreSQL adds one rule per address for 5432 and 6432, with the comment `redgres-database`. Closing removes exactly those. A rule of the owner that says the same is left alone, and UFW is never turned on. If UFW is turned on later, the next hourly run adds the rules; `systemctl start redgres-access` does it at once. While UFW is off, the rules that are there stay. A rule of the owner that denies and stands earlier wins. The firewall of a hosting provider is outside of what Redgres sees.

During the first setup port 8989 is open for the address of the owner only. On Ubuntu and Debian that is a UFW rule with the comment `redgres-bootstrap`. On AlmaLinux it is a rich rule of firewalld with the priority 8989, in the zone of the network interface, both saved and in force. When the console has its own address, a root helper removes every rule for 8989, in all zones.

## 8. Host resource guidance

Redis UI is not the deciding resource cost; PostgreSQL, Redis data, backup jobs, and cache policy are. Establish sizing from live inventory. As a conservative starting point for both databases and admin tools on one host, use at least 4 vCPU, 8 GB RAM, adequate SSD/NVMe, and separate/off-host backup capacity; production data size/workload may require much more. Configure Redis `maxmemory` and eviction policy intentionally. Avoid memory overcommit between PostgreSQL, Redis, Docker, and backup compression.

## 9. Pre-production evidence

- Complete hardware/disk/RAM/service/DNS/port inventory.
- Existing PostgreSQL cluster/version/data/config backup and restore rehearsal.
- Existing PostgreSQL package/extension/preload/PgBouncer inventory, or an approved fresh PostgreSQL and extension desired-state plan.
- Redis persistence mode, volume, ACL file, memory policy, and TLS inventory.
- Certificate names/renewal and Cloudflare routes/Access policies.
- Real application source IPs and connection pooling requirements.
- Conflict-free loopback ports.
- Tested installer in both modes on disposable hosts.
