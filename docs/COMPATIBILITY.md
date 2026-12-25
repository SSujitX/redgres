# Service compatibility and version policy

Status: target; no version is production-supported until the corresponding release jobs, installer rehearsals, and restore tests pass.

This document is the authoritative Redgres service-version matrix. Other documents should link here instead of independently claiming support. Exact package versions, container tags, and image digests belong in each release manifest.

## 1. Terms

- **Supported** means the Redgres release passed the required integration, installer, backup, restore, and security tests for that service version.
- **Provisioning support** means the installer may create and configure that version on a fresh target.
- **Connection support** means Redgres may administer an existing instance after detecting its real version and capabilities.
- **Latest tested** means the newest stable version explicitly approved in the Redgres release manifest. It never means an upstream `latest` package, container tag, beta, RC, or nightly build.
- **Expected version** is an optional operator assertion used to detect the wrong server. It cannot expand the supported matrix.

## 2. Initial target matrix

| Component | Version unit | Fresh provisioning choices | Existing-instance connection | Local default | Production default |
|---|---|---|---|---|---|
| PostgreSQL | major | 17, 18 | 17, 18 | 18 | 18 |
| Redis Open Source | minor series | 8.2, 8.8 | 8.2, 8.8 | 8.8 | 8.2 |
| PgBouncer | full release | release-pinned tested version | detected version must pass compatibility checks | release-pinned | release-pinned |

PostgreSQL 17 remains supported for existing deployments and compatibility testing; a fresh installation defaults to PostgreSQL 18. Redis 8.2 is the conservative production default because it has a published long support window. Redis 8.8 is the Redgres local latest-tested default ([ADR-008](decisions/ADR-008-service-version-policy.md)); it is not Hub `redis:latest`. On 2026-08-26 the official Redis image grouped `latest` with **8.10.1**, a series this matrix does not include. Discovery of a newer upstream series is not support (see §7). These are initial targets, not implementation evidence.

PostgreSQL extension support is a second release-owned matrix keyed by PostgreSQL major, architecture and capability. The candidate registry and lifecycle are in [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md). A server major may be supported while a particular optional capability is unavailable; installer input cannot turn missing/unverified extension packaging into support. PgBouncer remains a separately pinned service, not an extension row.

PostgreSQL patch releases and Redis patch releases must be updated to an approved security/current patch within their selected major or series. Automation must pin the exact resolved package version and, for containers, the immutable image digest. Floating `postgres:latest`, `redis:latest`, unbounded package upgrades, prereleases, and unsupported repositories are forbidden.

### Operating systems

The full installation accepts these systems on amd64 and refuses every other one before the first change, relatives with an `ID_LIKE` included ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)). `deploy/lib/platform.sh` holds the list and everything that differs. A system is released only after the rehearsal in [TESTING.md](TESTING.md#rehearsal-of-a-system).

All seven passed it on 24 December 2026, in containers and on virtual machines. None of them has run on a rented server yet.

| System | systemd | Docker Engine and Compose | Key of the PostgreSQL repository |
|---|---|---|---|
| Ubuntu 22.04 (jammy) | 249 | `docker.io`, `docker-compose-v2` | inside a script of `postgresql-common` |
| Ubuntu 24.04 (noble) | 255 | `docker.io`, `docker-compose-v2` | file of `postgresql-common` |
| Ubuntu 26.04 (resolute) | 259 | `docker.io`, `docker-compose-v2` | file of `postgresql-common` |
| Debian 12 (bookworm) | 252 | `docker-ce`, `docker-ce-cli`, `containerd.io`, `docker-compose-plugin` from Docker's own repository | file of `postgresql-common` |
| Debian 13 (trixie) | 257 | `docker.io`, `docker-cli`, `docker-compose` | file of `postgresql-common` |
| AlmaLinux 9 (every 9.x) | 252 | `docker-ce`, `docker-ce-cli`, `containerd.io`, `docker-compose-plugin` from Docker's own repository | downloaded, fingerprint checked |
| AlmaLinux 10 (every 10.x) | 257 | as on AlmaLinux 9 | downloaded, fingerprint checked |

PostgreSQL 17 and 18 and PgBouncer come from the PostgreSQL project on all of them (`apt.postgresql.org`, on AlmaLinux `download.postgresql.org`), cloudflared from `pkg.cloudflare.com`, certbot from the system, on AlmaLinux from EPEL.

What is different on one of them:

- Units may use only what systemd 249 knows. Two settings of `redgres-logs.socket` (`PollLimitIntervalSec`, `PollLimitBurst`) are newer; an older systemd ignores them, and `MaxConnections=16` still limits the socket. The same goes for the limit of starts in `redgres-backup.path` and `redgres-restore.path` (`TriggerLimitIntervalSec`, `TriggerLimitBurst`), which matters only when a job ends at once and leaves its request. The units for access from other computers, updates, the size of the logs and the journal of Redgres were started on systemd 249, 252 and 257.
- A minimal Debian has no `sudo`, `ufw`, `rsyslog`, `python3` or `curl`. The installer brings the last two. Without UFW it adds no firewall rule and says so. Without rsyslog the logs come from the journal alone. Without `unattended-upgrades` nothing on Debian records that a restart is needed, so the updates page cannot say it.
- AlmaLinux has its own names for many things. The installer gives PostgreSQL the layout of Debian, so that the rest of Redgres finds it in one place ([DEPLOYMENT.md](DEPLOYMENT.md#almalinux)).
- AlmaLinux 10 has a `postgresql18-server` of its own, with other paths. The repository of the PostgreSQL project goes first (`priority=1`). AlmaLinux 9 has PostgreSQL as a module, which is switched off. The extensions that the server package of Debian and Ubuntu brings, such as `pg_trgm`, are in `postgresql17-contrib` and `postgresql18-contrib` there; an installation has them, and an update adds them.
- Docker writes its firewall rules with `iptables`. AlmaLinux 10 leaves that program out, and its kernel modules (`xt_addrtype`, `nft_compat` and others) are in `kernel-modules-extra`; the Docker package only recommends both. The installer brings `iptables-nft`, and that package for the kernel that runs and for the newest one. firewalld finds `iptables` only after it has read its settings again. The installer has it do that, but stops first when firewalld has rules that are not saved, because they would be lost. On a virtual machine with AlmaLinux 10, Docker started that way, and again after an update brought a newer kernel and the machine restarted into it.
- On AlmaLinux SELinux stays on. A Docker engine that was there first and labels its containers for SELinux (`selinux-enabled` in `/etc/docker/daemon.json`, off by default) is refused before the first change.
- SELinux in enforcing mode was tried on virtual machines with AlmaLinux 9 and 10 on GitHub ([step 9 of the rehearsal](TESTING.md#rehearsal-of-a-system)), not on a rented server: nothing was denied, and every file had the label of the policy, after the installation, a restart, an update and a rollback. The policy lets nobody mount over `/etc/shadow`, so the units of the helpers do not hide that file where SELinux is ([SECURITY.md](SECURITY.md#8-service-hardening)).

## 3. Selection and detection behavior

### Fresh services

- The operator selects a supported PostgreSQL major and Redis series.
- Interactive setup presents recommended choices first and labels compatibility alternatives clearly.
- Non-interactive setup requires explicit values; `latest-tested` may be accepted only if it resolves through the signed/reviewed Redgres release manifest and the resolved version is recorded before mutation.
- Preflight rejects a selection outside this matrix before installing packages, creating data directories, or changing listeners.

### Existing services

- Redgres detects PostgreSQL with `SHOW server_version_num` and records the server-reported full version.
- Redgres detects Redis from `INFO server` and records `redis_version`.
- Redgres detects PgBouncer with `SHOW VERSION` and verifies required pooling/authentication behavior.
- An expected-version input is an identity guard. A mismatch fails before mutation; it does not trigger an upgrade or override detection.
- Unsupported or unparseable versions fail closed for administrative mutations. A future read-only diagnostic mode requires its own documented contract and must not imply support.

Until a non-eval credential path exists, installer existing-mode `--dry-run` resolves each PATH candidate once, rejects symlink/non-regular/writable or root-untrusted paths, and inventories the validated absolute host binary with `postgres --version`, `redis-server --version`, and `pgbouncer --version` (no `-D`/`PGDATA`, no Redis conf, no PgBouncer ini; not `psql -V`, not `redis-cli`, not SQL `SHOW` / Redis `INFO` / PgBouncer `SHOW VERSION`). Runtime Redgres detection remains `SHOW server_version_num`, `INFO server` (`redis_version`), and `SHOW VERSION` as specified above. Configured `postgresadmin.Open` and `redisadmin.Open` fail closed through `internal/release` (policy revision `1`) on unsupported or unparseable versions, prereleases, Redis series 8.10, and expected-key mismatch; expected keys cannot widen this matrix. This runtime guard is not §6 evidence. A host `--version` string is not proof that a cluster is running and does not widen this matrix.

Version strings are necessary but insufficient. Startup/preflight also checks required capabilities, catalog/query behavior, authentication, TLS, Redis ACL commands, persistence layout, and PgBouncer pooling behavior.

## 4. Upgrade boundaries

- Redgres application updates never perform a PostgreSQL major upgrade implicitly.
- Moving PostgreSQL 17 to 18 requires a separate operator-approved workflow using an appropriate method such as `pg_upgrade`, dump/restore, or logical replication, with current backups and rollback planning.
- Redis series upgrades require release-note review, verified RDB/AOF/ACL backups, isolated restore/load testing, and explicit operator approval.
- Patch updates may be automated only by a separately tested maintenance policy; they remain visible in the operation report and release manifest. The page **Updates and clean-up** of the console is not that automation: it installs patch versions of PostgreSQL, PgBouncer and Docker only when the owner chooses them, with the exact versions shown before ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)). A new major version of PostgreSQL that the package `postgresql` would bring is not offered.
- Application rollback never rolls back PostgreSQL, Redis, or PgBouncer binaries or data formats automatically.

## 5. Installer and configuration ownership

Provisioning inputs are non-secret installer settings such as:

```text
POSTGRES_MODE=fresh|existing
POSTGRES_MAJOR=17|18
REDIS_MODE=fresh|existing
REDIS_SERIES=8.2|8.8
```

For an existing service, the version value is an optional expected-version assertion; runtime detection remains authoritative. The supported-version list is owned by Redgres release metadata/code and is not configurable through environment variables.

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
| pgAdmin | `dpage/pgadmin4:9.17@sha256:2f4ce946ddf8360680d7eff4eaba1d91859eb6b4003e6623bad5c63a322c2f4d` | Network of the host, listening on loopback `127.0.0.1:5052` only, so that it reaches PostgreSQL and PgBouncer on `127.0.0.1`; its mail server is off; gate on `5050`. Persistent data is a private bind mount owned by the image's `5050:5050` runtime identity. Digest from `docker pull` 2026-08-30. |
| Redis Insight | `redis/redisinsight:3.8.0@sha256:b5e19ee240abef6edb435871b90ff8a210995422e8e018ab61c0339d318a1f84` | Loopback `127.0.0.1:5542`; gate on `5540`. Persistent `/data` is a private bind mount owned by the image's `1000:1000` runtime identity. Digest from `docker pull` 2026-08-30. |

Sources: [pgAdmin container deployment](https://www.pgadmin.org/docs/pgadmin4/latest/container_deployment.html); [Docker Hub `dpage/pgadmin4`](https://hub.docker.com/r/dpage/pgadmin4); [Redis Insight Docker installation](https://redis.io/docs/latest/operate/redisinsight/install/install-on-docker/) (mounted `/data` requires UID 1000 access); [Docker Hub `redis/redisinsight`](https://hub.docker.com/r/redis/redisinsight). These pins are installer artifacts only.

## 6. Required CI and release matrix

The initial service matrix contains four primary combinations:

| Job | PostgreSQL | Redis |
|---|---:|---:|
| compatibility-17-8.2 | 17 | 8.2 |
| compatibility-17-8.8 | 17 | 8.8 |
| compatibility-18-8.2 | 18 | 8.2 |
| compatibility-18-8.8 | 18 | 8.8 |

Each applicable job covers the administrative catalog/SQL behavior, roles and protected resources, PgBouncer direct-versus-pooled behavior, Redis ACL presets and representative workloads, TLS/authentication, backup capture, and isolated restore. Installer VM tests cover both defaults and at least one non-default supported selection.

Optional PostgreSQL capabilities add focused jobs rather than multiplying every capability into the core PostgreSQL × Redis matrix. Each focused job records the PostgreSQL major, exact package/extension versions, fresh versus existing-preserve/apply path, preload/restart behavior, named database state and restore result.

## 7. Adding, deprecating, or removing a version

A version-matrix change requires:

1. An ADR update or superseding ADR explaining the lifecycle decision.
2. Official release/support-policy review and dependency/package availability verification.
3. Green integration and installer jobs for the complete affected matrix.
4. Backup and isolated restore evidence for the new version or upgrade path.
5. Updated release metadata, documentation, examples, and operator-facing warnings.
6. A documented deprecation window before removing an already supported version, except for an urgent security reason.

Discovery that an upstream version exists is not enough to claim support.

## 8. Local skippable live-test pins (not §6 evidence)

This section freezes artifacts for **skippable** local live tests when Docker is available. It does **not** make any version production-supported. It does **not** pass §6 (four jobs, PgBouncer, TLS, backup, restore). [TESTING.md](TESTING.md) already treats skippable live tests as distinct from that matrix. The `integration` jobs of `ci.yml` and `release.yml` consume all four Hub index snapshot pins (`18.6`×`8.8.2`, `18.6`×`8.2.9`, `17.11`×`8.8.2`, `17.11`×`8.2.9`). They are not §6, not production support, and not a `RepoDigests` freeze. A local-only skippable PgBouncer console probe (`TestLivePgBouncerConsole`, enabled by `REDGRES_TEST_PGBOUNCER_PORT`) uses the container pin below; it is not part of the four-cell CI job.

First cell (local defaults: PostgreSQL 18 × Redis 8.8):

| Service | Pin | Forbidden |
|---|---|---|
| PostgreSQL | `postgres:18.6` | `postgres:latest`, floating `postgres:18` |
| Redis Open Source | `redis:8.8.2` | `redis:latest`, floating `redis:8.8` |
| PgBouncer (console probe) | `edoburu/pgbouncer:1.22.1-p0` | `edoburu/pgbouncer:latest`, any other third-party Hub `pgbouncer` image |

Sources (retrieved 2026-08-26): PostgreSQL 18.6 news and [release notes](https://www.postgresql.org/docs/release/18.6/); [Docker Official Image `postgres`](https://hub.docker.com/_/postgres); Redis 8.8 [release notes](https://github.com/redis/redis/blob/8.8/00-RELEASENOTES) (8.8.2 SECURITY, 2026-08-17); [Docker Official Image `redis`](https://hub.docker.com/_/redis). PgBouncer publishes [source/tarballs](https://www.pgbouncer.org/downloads/) and distro packages, not a Docker Official Image (`library/pgbouncer` 404). For the disposable console probe the community `edoburu/pgbouncer:1.22.1-p0` image (PgBouncer 1.22.1 stable) was pulled on 2026-08-26; its `RepoDigests` is pull evidence (below), unlike the Hub index snapshots. This is disposable-test-only; production PgBouncer remains host-native ([ADR-002](decisions/ADR-002-hybrid-deployment.md)).

Official `postgres` and `redis` images do **not** start TLS by default. A plaintext loopback cell cannot satisfy §6 TLS/authentication. A local-only skippable TLS probe (`TestLivePostgresTLSVerifyFull`, `TestLiveRedisTLSFailClosed`; `REDGRES_TEST_TLS_POSTGRES_PORT`/`_CA` + `REDGRES_TEST_TLS_REDIS_URL_FILE`) runs a TLS PostgreSQL (self-signed CA generated in-container via an initdb script) and a TLS-only Redis (self-signed) to verify `verify-full` with the CA succeeds and untrusted TLS fails closed; it is not part of the four-cell CI job and is not §6.

Hub tags are mutable. The Hub v2 index digest snapshot from 2026-08-26 is **not** pull evidence:

```text
postgres:18.6@sha256:1957b2ff3137e4ef7f3bc813e74fff50b1e1ffddc85c8b9d6f14ade972be8687
redis:8.8.2@sha256:c514823c0ec1a40764df434efc2dc4ab5ec669c71c1cb00e4f7b1a694cee9fc3
```

PgBouncer container `RepoDigests` (pulled 2026-08-26; **pull evidence**, not a snapshot):

```text
edoburu/pgbouncer@sha256:7f39cf2f872c8d9a0bb0e6a5440c3bf5814036eccf284102870ab08e2603a2c7
```

Remaining matrix cells (skippable live-test pins only; not production support; not §6 Complete):

| Service | Pin | Forbidden |
|---|---|---|
| PostgreSQL 17 | `postgres:17.11` | `postgres:latest`, floating `postgres:17` |
| Redis Open Source 8.2 | `redis:8.2.9` | `redis:latest`, `redis:8.10.1`, floating `redis:8.2` |
| PgBouncer (console probe) | `edoburu/pgbouncer:1.22.1-p0` | `edoburu/pgbouncer:latest`, any other third-party Hub `pgbouncer` image |

Sources (retrieved 2026-08-26): PostgreSQL 17.11 [news](https://www.postgresql.org/about/news/postgresql-186-1711-1615-1519-1424-and-19-beta-3-released-3365/) and [release notes](https://www.postgresql.org/docs/release/17.11/); [versioning](https://www.postgresql.org/support/versioning/); [Docker Official Image `postgres`](https://hub.docker.com/_/postgres). Redis 8.2 [00-RELEASENOTES](https://github.com/redis/redis/blob/8.2/00-RELEASENOTES) (8.2.9 SECURITY, 2026-08-17); [OSS version-mgmt](https://redis.io/docs/latest/operate/oss_and_stack/install/version-mgmt/) (Extended, EOL 2030-09-01); [Docker Official Image `redis`](https://hub.docker.com/_/redis). Hub `latest` remains grouped with **8.10.1**; do not add 8.10. PgBouncer: still no Official Image (`library/pgbouncer` 404); the same `edoburu/pgbouncer:1.22.1-p0` disposable console pin applies (RepoDigests above).

Hub v2 index digest snapshot (same caveats as the first-cell snapshot; not pull evidence):

```text
postgres:17.11@sha256:0b657ff48d7f76a1e907f381b1693eb4f2bf54c1d2df4feb6743d7dc601768dd
redis:8.2.9@sha256:7d1e4ce8b9395088377ab382d1f6cfdbd13b3690795198a0399ab8d683064d6d
```

Authoritative freeze is `RepoDigests` from the first successful `docker pull`, plus runtime `SHOW server_version` / `SHOW server_version_num` and Redis `INFO server` `redis_version`. If pull digests differ from the snapshot, freeze the pull digest. A green job on floating `latest` is not evidence.
