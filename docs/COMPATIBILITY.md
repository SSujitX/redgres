# Service compatibility and version policy

A version is supported when the release jobs, the rehearsal of the installer and the restore tests passed with it. What passed, and with which release, is in [TRACEABILITY.md](TRACEABILITY.md).

This document is the authoritative Redgres service-version matrix. Other documents should link here instead of independently claiming support. Exact package versions, container tags, and image digests belong in each release manifest.

## 1. Terms

- **Supported** means the Redgres release passed the required integration, installer, backup, restore, and security tests for that service version.
- **Provisioning support** means the installer may create and configure that version on a fresh target.
- **Connection support** means Redgres may administer an existing instance after detecting its real version and capabilities.
- **Latest tested** means the newest stable version explicitly approved in the Redgres release manifest. It never means an upstream `latest` package, container tag, beta, RC, or nightly build.
- **Expected version** is an optional operator assertion used to detect the wrong server. It cannot expand the supported matrix.

## 2. Target matrix

| Component | Version unit | Fresh provisioning choices | Default | Existing-instance connection |
|---|---|---|---|---|
| PostgreSQL | major | 19, 18, 17 | 19 | 17, 18, 19 |
| Redis Open Source | minor series | 8.12, 8.2 | 8.12 | 8.2, 8.8, 8.12 |
| PgBouncer | full release | newest package of the PostgreSQL project, 1.26.2 or newer, not pinned | newest package | detected version must pass compatibility checks |

The default of a fresh installation is the newest final release that this release of Redgres was tested with ([ADR-026](decisions/ADR-026-newest-versions-by-default.md)). The older choices are the calmer ones:

| Version | Its makers support it until | In Redgres |
|---|---|---|
| PostgreSQL 19 | 19 November 2031 | default |
| PostgreSQL 18 | 14 November 2030 | choice |
| PostgreSQL 17 | 8 November 2029 | choice |
| Redis 8.12 | not set yet; by their rule six months after the next series | default |
| Redis 8.2 | 1 September 2030, the long support | choice |
| Redis 8.8 | 29 January 2027 | for servers that have it, with its patches until then |

Sources: [PostgreSQL versioning](https://www.postgresql.org/support/versioning/) and [Redis version management](https://redis.io/docs/latest/operate/oss_and_stack/install/version-mgmt/), read by `scripts/check-versions.py` on 26 December 2026. No question of the installer offers Redis 8.8 any more. Whoever names it with `--redis 8.8` still gets it, with a warning. Redis 8.10 was never part of this matrix. That a newer version is out does not make it supported (see §7). These are targets, not implementation evidence.

The numbers of Redis are compared part by part: 8.12 is newer than 8.8 and 8.2, although it is smaller as text and as a decimal number (`internal/release`).

PostgreSQL extension support is a second release-owned matrix keyed by PostgreSQL major, architecture and capability. The candidate registry and lifecycle are in [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md). A server major may be supported while a particular optional capability is unavailable; installer input cannot turn missing/unverified extension packaging into support. What the console offers is a list of its own, [below](#extensions-of-the-console). PgBouncer is a service of its own, not an extension row.

**PgBouncer is not pinned.** The sources of the PostgreSQL project offer one version, the newest, and replace it, so an installation could not get an older one later. Instead there is a lowest version, 1.26.2 (`redgres_lowest_pgbouncer` in `deploy/lib/pins.sh`): the lowest one that the [six pairs](#6-required-ci-and-release-matrix) and an installation on every [system](#operating-systems) ran with. The installer refuses a package below it before it installs PostgreSQL or PgBouncer. Each job prints which version it had. A server that has an older one keeps it at an update of Redgres; the page **Updates and clean-up** offers the newer package.

PostgreSQL patch releases and Redis patch releases must be updated to an approved security/current patch within their selected major or series. Automation must pin the exact resolved package version and, for containers, the immutable image digest. Floating `postgres:latest`, `redis:latest`, unbounded package upgrades, prereleases, and unsupported repositories are forbidden.

### Operating systems

The full installation accepts these systems on amd64 and refuses every other one before the first change, relatives with an `ID_LIKE` included ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)). `deploy/lib/platform.sh` holds the list and everything that differs. A system is released only after the rehearsal in [TESTING.md](TESTING.md#rehearsal-of-a-system).

All seven passed it on 24 December 2026, in containers and on virtual machines, with the versions of 1.4.0. What passed with PostgreSQL 19 and Redis 8.12 is in [TRACEABILITY.md](TRACEABILITY.md). With 1.6.1 all seven also ran on rented servers.

| System | systemd | Docker Engine and Compose | Key of the PostgreSQL repository |
|---|---|---|---|
| Ubuntu 22.04 (jammy) | 249 | `docker.io`, `docker-compose-v2` | inside a script of `postgresql-common` |
| Ubuntu 24.04 (noble) | 255 | `docker.io`, `docker-compose-v2` | file of `postgresql-common` |
| Ubuntu 26.04 (resolute) | 259 | `docker.io`, `docker-compose-v2` | file of `postgresql-common` |
| Debian 12 (bookworm) | 252 | `docker-ce`, `docker-ce-cli`, `containerd.io`, `docker-compose-plugin` from Docker's own repository | file of `postgresql-common` |
| Debian 13 (trixie) | 257 | `docker.io`, `docker-cli`, `docker-compose` | file of `postgresql-common` |
| AlmaLinux 9 (every 9.x) | 252 | `docker-ce`, `docker-ce-cli`, `containerd.io`, `docker-compose-plugin` from Docker's own repository | downloaded, fingerprint checked |
| AlmaLinux 10 (every 10.x) | 257 | as on AlmaLinux 9 | downloaded, fingerprint checked |

PostgreSQL 17, 18 and 19 and PgBouncer come from the PostgreSQL project on all of them (`apt.postgresql.org`, on AlmaLinux `download.postgresql.org`), cloudflared from `pkg.cloudflare.com`, certbot from the system, on AlmaLinux from EPEL.

What is different on one of them:

- Units may use only what systemd 249 knows. Two settings of `redgres-logs.socket` (`PollLimitIntervalSec`, `PollLimitBurst`) are newer; an older systemd ignores them, and `MaxConnections=16` still limits the socket. The same goes for the limit of starts in `redgres-backup.path`, `redgres-restore.path` and `redgres-tls-issue.path` (`TriggerLimitIntervalSec`, `TriggerLimitBurst`), which matters only when a job ends at once and leaves its request. The units for access from other computers, updates, the size of the logs and the journal of Redgres were started on systemd 249, 252 and 257.
- A minimal Debian has no `sudo`, `ufw`, `rsyslog`, `python3` or `curl`. The installer brings the last two. Without UFW it adds no firewall rule and says so. Without rsyslog the logs come from the journal alone. Without `unattended-upgrades` nothing on Debian records that a restart is needed, so the updates page cannot say it.
- AlmaLinux has its own names for many things. The installer gives PostgreSQL the layout of Debian, so that the rest of Redgres finds it in one place ([DEPLOYMENT.md](DEPLOYMENT.md#almalinux)).
- AlmaLinux 10 has a `postgresql18-server` of its own, with other paths. The repository of the PostgreSQL project goes first (`priority=1`). AlmaLinux 9 has PostgreSQL as a module, which is switched off. The extensions that the server package of Debian and Ubuntu brings, such as `pg_trgm`, are in `postgresql17-contrib`, `postgresql18-contrib` and `postgresql19-contrib` there; an installation has them, and an update adds them.
- Docker writes its firewall rules with `iptables`. AlmaLinux 10 leaves that program out, and its kernel modules (`xt_addrtype`, `nft_compat` and others) are in `kernel-modules-extra`; the Docker package only recommends both. The installer brings `iptables-nft`, and that package for the kernel that runs and for the newest one. firewalld finds `iptables` only after it has read its settings again. The installer has it do that, but stops first when firewalld has rules that are not saved, because they would be lost. On a virtual machine with AlmaLinux 10, Docker started that way, and again after an update brought a newer kernel and the machine restarted into it.
- On AlmaLinux SELinux stays on. A Docker engine that was there first and labels its containers for SELinux (`selinux-enabled` in `/etc/docker/daemon.json`, off by default) is refused before the first change.
- SELinux in enforcing mode was tried on virtual machines with AlmaLinux 9 and 10 on GitHub ([step 9 of the rehearsal](TESTING.md#rehearsal-of-a-system)): nothing was denied, and every file had the label of the policy, after the installation, a restart, an update and a rollback. Nothing was denied on two rented servers either, after an upgrade, the way back and a backup; there nobody looked again after the uninstall. The policy lets nobody mount over `/etc/shadow`, so the units of the helpers do not hide that file where SELinux is ([SECURITY.md](SECURITY.md#8-service-hardening)).

### Processors

A server needs amd64. The installer refuses every other processor before the first change, and a release has the program for `linux/amd64` only.

On `linux/arm64` the program is built and tested, not offered. The job `arm64` of `ci.yml` runs all Go tests on a computer with such a processor, and those of the helpers of root as root: accounts and folders, the terminal, the logs. So the program itself does there what it does on amd64, with SQLite, locked files and signals.

It proves nothing about a server: not the installer and its paths, not the packages of PostgreSQL and PgBouncer or the images of Redis and Redis Insight for arm64, not the live tests, a backup or a restore. An offer of arm64 needs all of that, a second archive in the release that the installers and `upgrade.sh` choose by the processor, and the [rehearsal](TESTING.md#rehearsal-of-a-system).

### Extensions of the console

The page **Extensions** offers 27 extensions, on all seven systems and for PostgreSQL 17, 18 and 19 ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md)). 22 of them are part of PostgreSQL; on AlmaLinux they are in the `contrib` package, see above. pgvector, PostGIS, H3, ip4r and HypoPG are packages of the PostgreSQL project, with the names in [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md#9-extensions-from-the-console).

- **Versions are not pinned.** The page installs what the package sources have on that day and shows it before. On 26 December 2026 (AlmaLinux: 24 December) they had every package for every combination: pgvector 1.0.0, PostGIS 3.7.1, ip4r 2.4.3, HypoPG 1.4.6 and H3 4.2.3 (AlmaLinux: 4.5.0).
- **Most need a new patch of PostgreSQL.** Those of that day want at least 19.0, 18.7 or 17.12: on AlmaLinux all five, on Ubuntu and Debian with PostgreSQL 17 or 18 only pgvector and HypoPG. With an older one the page asks for the updates of the server first.
- **PostGIS** needs the repository CRB on AlmaLinux 9, which is off there ([how to turn it on](OPERATIONS.md#extensions-of-postgresql)). AlmaLinux 10 has it on. On Ubuntu it needs `universe`, which is on unless somebody turned it off.

The rehearsal installs pgvector on every system and PostGIS on all but AlmaLinux 9, where the page has to say what is missing. What passed is in [TRACEABILITY.md](TRACEABILITY.md).

### What builds Redgres

A server that installs a release needs none of this. `install-dev.sh` brings both for the time of a build ([ADR-022](decisions/ADR-022-one-command-install.md#note-of-2026-12-30-bun)).

| Tool | Version | Where it stands |
|---|---|---|
| Go | 1.27.5 | `go.mod`; its SHA-256 sum in `install-dev.sh` |
| Bun, for the web pages and their tests | 1.5.0 | `packageManager` in `web/package.json`; the archive for Linux and its SHA-256 sum in `scripts/bun.sha256`, and the one for the tests in Safari on a Mac in `scripts/bun-mac.sha256` |

A test compares them. Bun needs a processor with SSE4.2, which Intel has since 2008 and AMD since 2011. `install-dev.sh` looks for it before the large downloads. Some virtual machines hide it, such as those of the type `kvm64`. A processor without AVX2 needs no other archive: since 1.5 there is one program for all, tried on 30 December 2026 on a virtual machine whose processor has no AVX. The build of `install-dev.sh` takes 1.4 GB of memory with two processors and 1.8 GB with four, nearly all of it for Go, and 1.9 GB of disk.

## 3. Selection and detection behavior

### Fresh services

- The operator selects a supported PostgreSQL major and Redis series.
- Interactive setup presents recommended choices first and labels compatibility alternatives clearly.
- Non-interactive setup requires explicit values; `latest-tested` may be accepted only if it resolves through the signed/reviewed Redgres release manifest and the resolved version is recorded before mutation.
- Preflight rejects a selection outside this matrix before installing packages, creating data directories, or changing listeners.

### Existing services

- Redgres detects PostgreSQL by the version that it names on each new connection.
- Redgres detects Redis from `INFO server` and records `redis_version`.
- Redgres detects PgBouncer with `SHOW VERSION` and verifies required pooling/authentication behavior.
- An expected-version input is an identity guard. A mismatch fails before mutation; it does not trigger an upgrade or override detection.
- Unsupported or unparseable versions fail closed for administrative mutations. A future read-only diagnostic mode requires its own documented contract and must not imply support.

Until a non-eval credential path exists, installer existing-mode `--dry-run` resolves each PATH candidate once, rejects symlink/non-regular/writable or root-untrusted paths, and inventories the validated absolute host binary with `postgres --version`, `redis-server --version`, and `pgbouncer --version` (no `-D`/`PGDATA`, no Redis conf, no PgBouncer ini; not `psql -V`, not `redis-cli`, not SQL `SHOW` / Redis `INFO` / PgBouncer `SHOW VERSION`). Runtime Redgres detection remains `SHOW server_version_num`, `INFO server` (`redis_version`), and `SHOW VERSION` as specified above. Configured `postgresadmin.Open` and `redisadmin.Open` fail closed through `internal/release` (policy revision `2`) on unsupported or unparseable versions, prereleases, Redis series 8.10, and expected-key mismatch; expected keys cannot widen this matrix. This runtime guard is not §6 evidence. A host `--version` string is not proof that a cluster is running and does not widen this matrix.

Version strings are necessary but insufficient. Startup/preflight also checks required capabilities, catalog/query behavior, authentication, TLS, Redis ACL commands, persistence layout, and PgBouncer pooling behavior.

## 4. Upgrade boundaries

- Redgres application updates never perform a PostgreSQL major upgrade implicitly.
- Redgres does not run `pg_upgrade`. Moving PostgreSQL from 17 to 18 or 19, or from 18 to 19, requires a separate operator-approved workflow using an appropriate method such as `pg_upgrade`, dump/restore, or logical replication, with current backups and rollback planning. What Redgres offers is a new server with the newer version and the restore of everything on it ([BACKUP_RECOVERY.md](BACKUP_RECOVERY.md)).
- Redis series upgrades require release-note review, verified RDB/AOF/ACL backups, isolated restore/load testing, and explicit operator approval. Redgres does none on a Redis that holds data. There is no way back from one: a newer series writes files that an older one cannot read. The newest format that each series reads is 12 for 8.2, 14 for 8.8 and 17 for 8.12.
- Patch updates may be automated only by a separately tested maintenance policy; they remain visible in the operation report and release manifest. The page **Updates and clean-up** of the console is not that automation: it installs patch versions of PostgreSQL, PgBouncer, Docker and Redis only when the owner chooses them, with the exact versions shown before ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)). The patch of Redis is the image that the installed release of Redgres names for the series that runs, so it is there after an upgrade of Redgres. A new major version of PostgreSQL that the package `postgresql` would bring is not offered.
- Application rollback never rolls back PostgreSQL, Redis, or PgBouncer binaries or data formats automatically.

## 5. Installer and configuration ownership

Provisioning inputs are non-secret installer settings such as:

```text
POSTGRES_MODE=fresh|existing
POSTGRES_MAJOR=19|18|17
REDIS_MODE=fresh|existing
REDIS_SERIES=8.12|8.2
```

For an existing service, the version value is an optional expected-version assertion, for Redis also `8.8`; runtime detection remains authoritative. The supported-version list is owned by Redgres release metadata/code and is not configurable through environment variables.

Every successful install or adoption report records:

- selected and detected version;
- exact package/container version and repository;
- image digest where applicable;
- PostgreSQL cluster identity and PgBouncer version;
- compatibility checks executed and their results;
- Redgres release and compatibility-policy revision.

The report contains no credentials or credential-bearing URLs.

Full-stack live install also starts installer-owned expert-tool images (not §6, not a support widening):

| Tool | Pin | Notes |
|---|---|---|
| pgAdmin | `dpage/pgadmin4:9.20@sha256:be5b963a2c81bef2aef121e88d0258842b9594f096d83eb95ab6b11f071e1077` | Network of the host, listening on loopback `127.0.0.1:5052` only, so that it reaches PostgreSQL and PgBouncer on `127.0.0.1`; its mail server is off; gate on `5050`. Persistent data is a private bind mount owned by the image's `5050:5050` runtime identity. The first version that knows PostgreSQL 19. |
| Redis Insight | `redis/redisinsight:3.12.0@sha256:5a3015f1e220c8e3ffe9c4cab0677e118880a885ca584244fcc8c90a74b0e13f` | No port: a Unix socket that only the console can open; gate on `5540`. It runs as `5540:1000`, not as `1000:1000` of the image, and persistent `/data` is a private bind mount of that account ([ADR-014](decisions/ADR-014-expert-tool-launch.md)). An amd64 server downloads 406 MB for it; 3.8.0 was 111 MB. |

Sources: [pgAdmin container deployment](https://www.pgadmin.org/docs/pgadmin4/latest/container_deployment.html); [Docker Hub `dpage/pgadmin4`](https://hub.docker.com/r/dpage/pgadmin4); [Redis Insight Docker installation](https://redis.io/docs/latest/operate/redisinsight/install/install-on-docker/) (it asks for UID 1000 at `/data`, for the account of the image); [Docker Hub `redis/redisinsight`](https://hub.docker.com/r/redis/redisinsight). These pins are installer artifacts only, in `deploy/lib/pins.sh`. The digests are those of the tags on 26 December 2026, as Docker Hub gives them to `docker pull`.

## 6. Required CI and release matrix

Three versions of each make nine pairs. Six of them are required: every version with two partners, and among them the two defaults together.

| Job | PostgreSQL | Redis |
|---|---:|---:|
| compatibility-19-8.12 | 19 | 8.12 |
| compatibility-19-8.2 | 19 | 8.2 |
| compatibility-18-8.12 | 18 | 8.12 |
| compatibility-18-8.8 | 18 | 8.8 |
| compatibility-17-8.8 | 17 | 8.8 |
| compatibility-17-8.2 | 17 | 8.2 |

Each applicable job covers the administrative catalog/SQL behavior, roles and protected resources, PgBouncer direct-versus-pooled behavior, Redis ACL presets and representative workloads, TLS/authentication, backup capture, and isolated restore. The jobs `integration` of `ci.yml` and `release.yml` are the six ([section 8](#8-images-and-packages-of-the-live-tests)). The installer tests on virtual machines cover both defaults on all seven systems, and on three of them PostgreSQL 18 with Redis 8.2 first.

Optional PostgreSQL capabilities add focused jobs rather than multiplying every capability into the core PostgreSQL × Redis matrix. Each focused job records the PostgreSQL major, exact package/extension versions, fresh versus existing-preserve/apply path, preload/restart behavior, named database state and restore result.

## 7. Adding, deprecating, or removing a version

A version-matrix change requires:

1. An ADR update or superseding ADR explaining the lifecycle decision.
2. Official release/support-policy review and dependency/package availability verification.
3. Green integration and installer jobs for the complete affected matrix.
4. Backup and isolated restore evidence for the new version or upgrade path.
5. Updated release metadata, documentation, examples, and operator-facing warnings.
6. A documented deprecation window before removing an already supported version, except for an urgent security reason.

Discovery that an upstream version exists is not enough to claim support. `scripts/check-versions.py` finds it: in every release and once a week it compares the pins with what the makers have published. A missing patch stops a release. A new major version or series, or the end of the support of one, is only a warning there, because a release that closes a hole must not wait for that work.

## 8. Images and packages of the live tests

What the jobs `integration` run on. A job of these on GitHub is evidence for a pair of versions, and not for production: the machines there have none of what a server collects over time.

| Service | Pin | Forbidden |
|---|---|---|
| PostgreSQL 19 | `postgres:19.0` | `postgres:latest`, floating `postgres:19` |
| PostgreSQL 18 | `postgres:18.7` | floating `postgres:18` |
| PostgreSQL 17 | `postgres:17.12` | floating `postgres:17` |
| Redis Open Source 8.12 | `redis:8.12.2` | `redis:latest`, floating `redis:8.12` |
| Redis Open Source 8.8 | `redis:8.8.6` | floating `redis:8.8` |
| Redis Open Source 8.2 | `redis:8.2.13` | floating `redis:8.2` |
| PgBouncer | the newest package of the PostgreSQL project, as on a server | images of others on Docker Hub |

Tags are mutable, so the digest counts. These are the digests of the tags on 26 December 2026:

```text
postgres:19.0@sha256:a3b48114862b375a73475637947e96ac529f8833eb805f85e9b3c7257e5f03e8
postgres:18.7@sha256:5bf055c7e002b432aea71501b03b09c53097f68e4456a87529efb48637fae579
postgres:17.12@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57
redis:8.12.2@sha256:1a83f8503a70bf0197c8a1dbf96a12ade5954714e9170955cc6e9159431b7a71
redis:8.8.6@sha256:ef1f11f58200523aa62f1838b1e8021d13f3a451dfaafc18623e9ba21008bbf4
redis:8.2.13@sha256:af882a19a8c1a631440473ac3442aa399d0c3440a8f2634e74f3e8926d8038a8
```

`scripts/capacity-check.sh` and `scripts/redis-libraries-check.sh` read the images from this list. The programs of the second one have their own images and versions, pinned in `integration/libraries` and, for MariaDB, in the test. They show that the libraries work, and nothing there reaches a server.

`internal/release/release.go` holds those of PostgreSQL and Redis, and `TestPinsAreTheSameEverywhere` compares them with the installer and the workflows. A server gets the same images of Redis; PostgreSQL comes there as a package. When `docker pull` gives another digest for one of these tags, the image behind it has changed: look at why before the pin moves. A green job on a floating tag is not evidence.

The `integration` jobs of `ci.yml` and `release.yml` run six pairs on these images: 19×8.12, 19×8.2, 18×8.12, 18×8.8, 17×8.8 and 17×8.2. The images are the newest patches with the security fixes of that day. Older ones have known holes: 8.2.9 and 8.8.2 of Redis, and 18.6 and 17.11 of PostgreSQL (CVE-2026-116314 in `pg_restore`, fixed in 18.7 and 17.12; 19.0 is not on its list).

`scripts/live-services.sh pair` completes the two images to what a server has:

- **PgBouncer** as a package on the host, in transaction mode, with the settings that the installer writes: `redgres_admin` asks for the passwords of all others (`auth_query`), both ways are encrypted, and the limits of [ADR-033](decisions/ADR-033-limits-for-many-websites.md) hold. The tests ask its console, fill it until it refuses, and use a project through it: the certificate is checked, prepared statements survive a change of the connection, a password that is wrong, old or not encrypted is refused, and a new one counts at once.
- **A certificate** for PostgreSQL and PgBouncer, from an authority that only the job knows. `sslmode=verify-full` works with it and fails without it.
- **A second Redis** that takes encrypted connections only. Redgres does not know who signed its certificate and refuses it.

Each job prints the exact versions of the system, PostgreSQL, its extensions, PgBouncer and Redis, with the digests of the images. PgBouncer is not pinned, so that table says which one was tested. The [tests of a whole server](TESTING.md#a-whole-server) do the same with PostgreSQL 17, 18 and 19 and the extensions as packages.

Sources: [Docker Official Image `postgres`](https://hub.docker.com/_/postgres), [Docker Official Image `redis`](https://hub.docker.com/_/redis), and the release notes of [PostgreSQL](https://www.postgresql.org/docs/release/) and Redis [8.12](https://github.com/redis/redis/blob/8.12/00-RELEASENOTES), [8.8](https://github.com/redis/redis/blob/8.8/00-RELEASENOTES) and [8.2](https://github.com/redis/redis/blob/8.2/00-RELEASENOTES).

## 9. Places for copies of the backups

Redgres speaks two languages with a place for copies ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)):

- **S3** with Signature 4 over HTTPS: `PutObject`, `GetObject`, `HeadObject`, `ListObjectsV2`, `DeleteObject`, and the requests of a multipart upload. Nothing beyond these is used, so it does not need one maker. The certificate has to be one that the system trusts.
- **SFTP** version 3, signed in with an Ed25519 key or a password. `posix-rename@openssh.com`, `fsync@openssh.com` and `statvfs@openssh.com` are used when the server has them.

`scripts/copies-check.sh` runs both against real servers. Accounts at providers were not tried.

| Place | Tested with |
|---|---|
| Storage with S3 | `versity/versitygw:v1.12.0@sha256:6c597c8e9f7aa4ea25ebc1c414349949d1b385a08eac84705e1ec2a876bb8158` |
| Server with SFTP | the OpenSSH of Debian 13 |

The program contains `github.com/pkg/sftp` 1.13.13 (BSD-2-Clause) and `github.com/kr/fs` 0.1.0 (BSD-3-Clause) for it, over `golang.org/x/crypto/ssh`, which was there. The client for S3 is part of Redgres.
