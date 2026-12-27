# ADR-009: Separate PostgreSQL adoption, extension enablement, and PgBouncer lifecycle

Status: Accepted
Date: 2026-08-23

## Context

Redgres must work both when PostgreSQL/PgBouncer already exist on the server and when an operator wants a fresh installation. PostgreSQL capabilities also have different scopes: host packages make extension files available, `CREATE EXTENSION` enables SQL objects in one database, preload libraries alter cluster startup, and PgBouncer is a separate service. Treating them as one “install all” switch would cause unapproved restarts, package upgrades, schema mutations, excessive resource use, or damage to an existing cluster.

## Decision

- PostgreSQL supports explicit `existing` and `fresh` modes. PgBouncer independently supports `existing`, `fresh`, and development-only `disabled` modes.
- Existing mode defaults to inventory-and-preserve. It never initializes, upgrades, restarts, installs packages, edits preload configuration, or runs extension DDL without an approved desired-state plan.
- Fresh mode installs only a release-supported PostgreSQL major and explicitly selected extension capabilities. The default optional-extension set is empty.
- Extension selection uses canonical capability IDs and explicitly named databases. Release metadata derives exact packages, SQL names, preload libraries, companion components and verification checks.
- A required PostgreSQL restart is planned and separately approved. PgBouncer is drained/paused and verified around the restart.
- Redgres never enables optional extensions in `template1`, never enables every extension in every database, and never upgrades/drops extensions as a side effect of application install/update/rollback.
- PostgreSQL administrative and extension operations always use the direct connection, not PgBouncer.
- The complete operational contract and initial registry live in [../POSTGRESQL_PROVISIONING.md](../POSTGRESQL_PROVISIONING.md).

### Databases that somebody made by hand (2026-12-28, 1.6.0)

- **Redgres shows them and does not take them over.** A role that `postgres` made gives `redgres_admin` nothing: no new password, no copy, no restore. The list and the page say so, and each action that cannot work is not offered or says why, with `409` instead of "unavailable".
- **Taking over is one `GRANT` that root runs** (`WITH ADMIN TRUE, INHERIT TRUE, SET TRUE`), the same that PostgreSQL gives the console on a role that it makes itself. A button would need a root job that gives the web process rights, which invariant 13 forbids. The page prints the command only for a role without rights of an administrator, its own or through another role; the command in the article checks the same.
- **What the console cannot see is said, not left out.** The size is asked for only where PostgreSQL allows it, so that one closed database does not take the page down. Tables are read from `pg_catalog`, because `information_schema` hides those on which the reader has no rights, and gigabytes looked like "no tables yet".
- **Changing the owner of everything in a database stays a command**, too: it needs a superuser, and it is a repair after a mistake at loading, not something to do every week. `REASSIGN OWNED` was rejected, because it takes the objects of extensions along and those of the whole server that belong to that role.
- **The connection limit belongs to the owner.** Rotate had set it back to 20 each time. Now only a new role starts with 20, and the page changes it, from 2 (the console signs in as the role to show rows) to 500, or to none.

## Consequences

- Existing production clusters remain the safest adoption path and can be connected without mutation.
- Fresh installations can offer pgvector, PostGIS, TimescaleDB and other capabilities without bloating every deployment.
- Some selections require packages, additional repositories, memory/worker review, PostgreSQL restart, per-database DDL and expanded restore testing.
- The release matrix grows by PostgreSQL major and capability; Redgres must not claim support where exact packages or tests are unavailable.
- Ongoing arbitrary extension management in the browser remains out of scope for the first release. The versioned installer/CLI owns approved capability changes. Since 1.5.0 the console offers a fixed list of extensions on its page **Extensions** ([ADR-028](ADR-028-extensions-of-postgresql-from-the-console.md)); arbitrary packages, SQL and names stay out.

## Rejected alternatives

- **Install and enable all listed extensions:** unnecessary attack surface/resource use and unsafe restarts/schema mutations.
- **Treat package installation as extension enablement:** false because SQL extensions are database-local.
- **Put extensions in `template1`:** silently changes every future database and complicates restore/ownership policy.
- **Send extension DDL through PgBouncer:** administration depends on direct session/cluster semantics and must bypass pooling.
- **Automatically tune existing clusters:** workload and capacity decisions cannot be inferred safely.
