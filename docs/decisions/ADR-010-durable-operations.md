# ADR-010: Durable operations ledger

Status: Accepted
Date: 2026-08-26

## Context

PG-010 duplicate is in-request **201**. `CREATE DATABASE … TEMPLATE` cannot run inside a transaction and can exceed the 30s HTTP bound. User freeze: persist non-secret operations; long duplicate returns **202** + operation ID; restart reconciles interrupted work. Sibling `database-app` has no 202 ledger to copy.

## Decision

SQLite tables `operations` and `operation_locks` in `migrations/002_operations.sql`. IDs are 32 lowercase hex from `crypto/rand` (same construction as HTTP `request_id`). Do not add `github.com/google/uuid`.

This slice persists **only** `postgres.database.duplicate`. Other action names may exist on the type; no workers are added here.

### HTTP

- Duplicate **target** after enqueue is **always 202** `{ "operation": { "id", "status": "queued" }, "request_id" }`. Never wait for TEMPLATE. Never return a credential on that POST.
- Implemented duplicate POST is **202 after InsertQueued**. Worker `postgresadmin.RunQueuedDuplicates` runs under `operations.MaxRuntime` (15m). `cmd/redgres` Open → `Reconcile(live Probe, Compensator)` → 1s `ListQueued` poller that repeats `Reconcile` every 30s on the same goroutine.
- Persist intended `result_json` `{database,owner,source}` at `queued`. GET still omits `result` unless `succeeded`.
- After `succeeded`, the operator uses existing Reveal. GET operations never includes passwords or credential URLs.
- `GET /api/v1/operations/{id}` is session + `platform.read`, no CSRF. No collection GET, no cancel endpoint. Invalid id → 400; missing → 404; SQLite down → 503. `Cache-Control: no-store`.
- AUTH-006 stays in-handler owner password. This ADR does not add `POST /api/v1/auth/reauth` or a reauth cookie/TTL.

### State machine

`queued` → `running` → (`succeeded` | `failed` | `compensating` | `interrupted`).

`compensating` → (`failed` | `indeterminate`).

`interrupted` → (`succeeded` | `failed` | `compensating` | `indeterminate`).

`queued` → `canceled` only.

`indeterminate` → (`interrupted` | `failed`) only while the operation still holds its locks. Without locks `indeterminate` is final, because the names may have been reused.

Never `interrupted` → `running` to retry `CREATE DATABASE` (not idempotent).

Phases of a running duplicate only move forward and are stored before the work they name: `cloning` (role with its vault row, copy, CONNECT lock, source check) → `transferring_ownership` (object owners, final source check) → `vaulting` (everything is done; up to 1.6.2 the vault row was written here). A worker failure before `CREATE ROLE` goes `running` → `failed` directly.

Idempotent writes: same `(id, from, to)` is a no-op success. Illegal edges leave the row unchanged and return a typed error. Claim `queued`→`running` is one `UPDATE … WHERE status='queued'`.

Worker bound: constant **15m** (`operations.MaxRuntime`). No new env key. No heartbeat. Single instance (ADR-005): Reconcile runs only on the worker goroutine, before the first duplicate and between two of them, so every `running` row it sees is orphaned and becomes `interrupted`.

Retention: delete **terminal** rows older than **30d**; never delete non-terminal rows or rows that hold locks; cap **10 000** terminal by oldest `finished_at`.

### Locks

PK `(resource_kind, resource_name)`. Duplicate holds `postgres.database/<source>`, `postgres.database/<new>`, `postgres.role/<new_owner>`. Insert locks in the same transaction as `queued`. Terminal status deletes locks in the same transaction as the status update. Unique violation maps to `operation_in_progress` in backend-integration. Locks of an unfinished or unresolved duplicate also block create, rotate, row delete, truncate, and drop on the same database or role (`409` `operation_in_progress`), and a running mutation blocks the enqueue. Both checks share one in-process mutex in `postgresadmin`; the worker is exempt from its own locks.

Allow-list `resource_kind`: `postgres.database`, `postgres.role`, `redis.user`.

### Proof of origin

`CREATE ROLE`, `COMMENT ON ROLE … IS 'redgres duplicate <operation id>'` and the vault row commit together (since 1.6.3; before, the vault row came last). The role is the operation's own only with that comment, and the clone only while that role owns it. Probe and Compensator ignore every other object with the same name.

### Reconcile (before the first copy and every 30s)

The console also starts while PostgreSQL does not answer. The worker then asks for it every 3 seconds, and does nothing before it answers: no Reconcile, because nothing can be proved and an outage must not use up the 24 hours of step 5, and no queued copy, because the ones from before are not settled. Their locks stay meanwhile, so nothing else changes those databases and roles. Later it leaves Reconcile out for as long as PostgreSQL does not answer.

1. `running` → `interrupted`
2. Resume `compensating` (compensation only). The Compensator drops the operation's clone, vault row, and role, in this order, **before** terminal + lock release. Compensator error → `indeterminate` with `KeepLocks`. Nil Compensator keeps fail-and-release (tests only).
3. For each `interrupted` duplicate, a live `Probe` inspects clone, role, and vault row (`SavedRoleNames`, no decrypt).
4. Nothing created → `failed`. Phase `vaulting` with clone, role, and vault row → `succeeded`. Anything else → `compensating`, then the Compensator. Cannot tell → `indeterminate` with `KeepLocks`.
5. `indeterminate` that still holds locks: repeat the failed step (probe, or compensation when the phase is `compensating`). 24 hours (`ResolveWindow`) after the operation first became unresolved, the locks are released and the row stays `indeterminate` with a message to check for leftovers. The names stay protected by the existence checks of create and duplicate.
6. `queued` stays queued. `ListQueued` is the dispatcher seam (1s in-process poller after the first live Reconcile).
7. Prune terminal rows

`Reconcile(ctx, probe, compensator, now)`. Do not ship 202 with a nil Probe.

### Secrets

Forbidden in SQLite `result_json` / `error_json` and in GET JSON: password, credential URL, ciphertext, session/CSRF/tunnel tokens, private keys, raw `err.Error()`, SQL with values. Duplicate result keys are exactly `database`, `owner`, `source`.

## Consequences

- GET existed before duplicate became 202.
- Duplicate POST is 202 after enqueue. Crash during TEMPLATE cannot safely retry CREATE DATABASE; interrupted work is inspected, not blindly retried.
- Multi-instance HA still requires a future ADR (leases/heartbeats).
- Audit `postgres.database.duplicate` stays in the worker (backend-integration), fail-closed after cluster+vault. Optional metadata key `operation_id`. Audit failure after worker success keeps `succeeded` and does not compensate a complete clone.

### Every end of a copy is in the audit log (2026-12-30, 1.6.3)

The worker wrote an event only when a copy had succeeded, so a copy that failed was nowhere in the audit log. Now the store of the operations writes them: `started` in the transaction that accepts the copy, and one end (`success`, `failure`, or `no_answer` for `indeterminate`) in the transaction that ends it. The worker writes none any more. Nothing in the tables changed. A copy that 1.6.2 accepted has no `started` and gets its end all the same; one that 1.6.3 accepted and 1.6.2 ends after a rollback gets its end only when it succeeds.
