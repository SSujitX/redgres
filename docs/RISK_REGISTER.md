# Risk register

| ID | Risk | Likelihood/impact | Mitigation | Exit evidence |
|---|---|---|---|---|
| R-001 | Copied production Fernet records not proven decryptable in Go | Medium/Critical | In-process fixture decrypt exists in `internal/secrets` (Python `cryptography==49.0.0`); Gate 4 copied-record dry run and immutable secret backup remain | 100% sampled production records decrypt read-only |
| R-002 | PostgreSQL destructive policy targets system/shared data | Medium/Critical | Central protected policy, re-read, confirmations, integration/fault tests | Protected matrix passes with flags enabled |
| R-003 | Redis custom commands grant escalation or break apps | Medium/High | Explicit versioned allow-list + representative workloads | Supported Redis-series integration matrix |
| R-004 | One owner/login increases blast radius | Medium/High | Access outer layer, Argon2id, server sessions, the password again for what changes data or the server, API keys with chosen capabilities, audit | Security test/review |
| R-005 | Public raw DB ports attacked | High/High | Closed until the owner opens them, and then for listed addresses only: `pg_hba.conf`, PgBouncer and firewall, TLS, SCRAM, no superuser ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)) | External negative/positive tests |
| R-006 | Existing installer damages PostgreSQL | Low/Critical | Separate modes, cluster identity guard, backup gate, VM clone rehearsal | Existing-mode invariant test |
| R-007 | Backup succeeds but restore fails | Medium/Critical | Checksums, complete RDB/AOF/ACL/SQLite procedure, isolated drills | Signed restore report |
| R-008 | Release rollback incompatible with migrated SQLite | Medium/High | Schema compatibility metadata, expand/contract migrations | Upgrade/rollback suite |
| R-009 | Runtime artifacts/secrets enter public Git | Medium/Critical | Ignore rules, provenance review, secret scanning, clean import | History/diff scan |
| R-010 | Legacy and Redgres port/route conflict | Medium/Medium | Stage on 8790, route inventory, listener checks | Coexistence verification |
| R-011 | Cross-store PostgreSQL password rotation leaves unknown secret | Medium/High | Operation state, retry/compensation, block concurrent rotation, incident path | Fault-injection tests |
| R-012 | Externally managed Redis ACL rewritten incorrectly | Medium/High | Detect unrepresentable rules, read-only/adoption gate | Import/adoption tests |
| R-013 | One-host resource contention harms databases | Medium/High | Live sizing, Redis maxmemory, PG tuning, resource limits, capacity alerts | Load/capacity report |
| R-014 | Documentation diverges from code | High/Medium | Traceability, generated config/API refs, PR checks | CI/doc review evidence |
| R-015 | Project name conflicts legally | Unknown/Medium | Formal availability/trademark check before launch | Recorded approval |
| R-016 | Untested service version or floating artifact changes administrative behavior | Medium/Critical | Release-owned compatibility matrix, exact package/image/digest pinning, runtime detection/capability checks, no implicit major/series upgrade | Complete matrix CI plus fresh/adoption and restore evidence |
| R-017 | Desktop-only or generic UI hides context/actions on smaller devices or confuses PostgreSQL/Redis scope | Medium/High | Shared UI contract/tokens, explicit shell modes, viewport/zoom/browser tests, accessibility checks, independent UI reviewer | NFR-012 evidence at required viewports and no critical/high UI findings |
| R-018 | PostgreSQL capability plan upgrades packages, overwrites preload settings, restarts unexpectedly, or enables extensions in the wrong database | Medium/Critical | Existing-mode preserve default, release-owned capability registry, named database scope, config merge/diff, backup/capacity/restart approval, direct-path and restore tests | OPS-007 evidence for each claimed PostgreSQL-major/capability combination |
| R-019 | The terminal gives root to whoever has the owner password and a session | Low/Critical | Off until root turns it on, password at every connect checked by a root helper against its own hash, HTTPS or loopback only, one shell, lockout, audit ([ADR-016](decisions/ADR-016-terminal-and-logs.md)) | Terminal line of the acceptance checklist |
| R-020 | An API key leaks or an AI assistant does more than was meant | Medium/High | Reading by default, chosen capabilities, end date, never terminal, keys, settings or network, header only, audit under the name of the key, delete at once ([ADR-017](decisions/ADR-017-api-keys-and-mcp.md)) | API key line of the acceptance checklist |
| R-021 | The web process is taken over and misleads a root job | Low/Critical | Fixed request files read without following links, a fixed list of actions, limits checked again by root, no path or command from the request, sandboxed units | Hostile-request tests as root |
| R-022 | An update of the server breaks a database or removes a package | Medium/High | Exact versions shown before, nothing removed by an update, restarts of databases as a choice of their own, no new major version ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)) | Rehearsal on every system |
| R-023 | A supported system behaves differently (paths, SELinux, firewall, old systemd) | Medium/High | One place for the differences, the rehearsal on every system for each release ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)) | [Rehearsal](TESTING.md#rehearsal-of-a-system) |

Owners and due dates are assigned in the issue tracker when implementation begins. “Accepted” risks require explicit maintainer/operator approval, not silence.
