# Roadmap

Roadmap items are not implementation claims. Each milestone exits only through the gates in the PRD and migration plan.

## M0 — specification and provenance

- Complete authoritative docs, ADRs, traceability skeleton.
- Initialize Git and choose public owner/module after availability/legal check.
- Pin/import Redis source provenance and PostgreSQL source commit.
- Inventory live infrastructure.

## M1 — secure Redgres foundation

- Go/React project bootstrap from reviewed Redis foundation.
- Owner auth/session/audit/config/SQLite migration.
- Distinctive responsive shell, login, sidebar/icon rail/mobile drawer, topbar search/owner menu, status, and versioned API.
- Release, CI, secret scan, exact dependency/toolchain pinning, and reviewed automated update proposals.

## M2 — Redis parity

- Explicit command allow-list and versioned presets.
- No-store credential handling; the passwords are saved in the vault since 1.4 ([ADR-023](decisions/ADR-023-saved-redis-passwords.md)).
- ACL management and the TLS integration matrix with every series of Redis in [COMPATIBILITY.md](COMPATIBILITY.md).
- Migration from legacy Redact without importing runtime SQLite blindly.

## M3 — PostgreSQL read-only parity

- pgx adapter, inventory/details/security/tables/rows.
- Direct/PgBouncer health and URL metadata.
- Protected target policy.
- Catalog and capability compatibility matrix with every PostgreSQL in [COMPATIBILITY.md](COMPATIBILITY.md).

## M4 — vault and PostgreSQL provisioning

- Fernet compatibility gates.
- Create/reveal/rotate with operation state and audit.
- Duplicate database parity.

## M5 — guarded destructive operations

- Row delete, truncate, drop with feature flags, reauth, backup policy, fault tests.

## The server in the console

Added to the first plan by [ADR-015](decisions/ADR-015-data-changes-from-the-console.md) to [ADR-021](decisions/ADR-021-systems-redgres-runs-on.md):

- Rows and Redis keys changed from the console, after a review.
- Terminal, logs and the documentation in the console; limits for logs and records.
- API keys, the described API and MCP.
- PostgreSQL opened to chosen computers and closed again.
- Live stats, updates, clean-up and restarts.
- Seven systems: Ubuntu, Debian and AlmaLinux.

## M6 — deployment and production cutover

- Idempotent fresh/existing installer.
- Operator service-version selection/detection with exact package/image pinning.
- Independent PostgreSQL/PgBouncer existing/fresh modes plus preserve/apply extension plans from [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md).
- Backup/restore automation.
- Staging/shadow period, controlled cutover, observation, legacy retirement.

## Post-v1 candidates

- Redis with TLS for other computers.
- A live install next to PostgreSQL and Redis that are there already.
- An SBOM for each release.
- Multiple operator accounts and scoped RBAC. The second step at sign-in came with 1.6.0 (ADR-032).
- Multiple PostgreSQL/Redis targets with explicit trust boundaries.
- WebAuthn/passkeys.
- PostgreSQL PITR/WAL backup integration.
- External secret-manager integration.
- OIDC mapped to internal capabilities.
- Signed update channel and automated provenance verification.

Do not add multi-server/HA/RBAC complexity before the single-server migration is correct and recoverable.
