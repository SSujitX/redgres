# Redgres agent contract

Keep this always-loaded file compact; routed documents own detail.

## Start

Before planning or editing:

1. Read `docs/PROJECT_CHARTER.md`, then inspect Git status/diff and preserve user-owned work.
2. Read the applicable `docs/TRACEABILITY.md` row and current slice. Freeze the PRD IDs, acceptance criteria, non-goals, invariants/ADRs, parity needs, and migration/rollback impact. Target prose is not implementation evidence.
3. Load only the relevant route below, locating its heading/endpoint first. Use `docs/INDEX.md` only when no route fits; `README.md` is optional human guidance.

Open `Redgres.code-workspace`. Use one writing command per checkout: `/start-redgres` for new work, `/resume-redgres` for an unfinished slice, `/status-redgres` for reports, `/fix-redgres <issue>` for one reproduced issue, or `/release-redgres` to propose a release.

## Boundary and language

Redgres is a self-hosted, single-owner control plane for one PostgreSQL cluster and one Redis instance—not a public DBaaS or replacement for pgAdmin/RedisInsight. `docs/TRACEABILITY.md` owns current implementation status; a group is Partial until its listed evidence is accepted, then Accepted with the version that accepted it (1.6.3 onward).

Qualify **user** as owner, PostgreSQL role, or Redis ACL user. Prefer **project database/role**, **Redis ACL user**, **direct** (5432), **pooled** (6432), **vault** (`database_console_vault`), **control state** (SQLite; no project credentials), and **protected resource**. `redis-admin` manages ACLs; `redis-insight` explores data. Put new terms in `docs/GLOSSARY.md`; do not recreate `CONTEXT.md`.

Read-only parity sources are `D:\code\github\database-app` (PostgreSQL) and `D:\code\github\redis-ui` (Redis). Never edit or depend on them; pin reviewed commits in `docs/SOURCE_BASELINE.md`.

## Routes and owners

| Change | Read / update canonical owner |
|---|---|
| Product/acceptance | `docs/PRD.md`; `docs/TRACEABILITY.md` |
| HTTP/API, API keys, MCP | `docs/API.md`; `docs/ARCHITECTURE.md`; ADR-017; `internal/httpapi/catalogue.go`; security route when sensitive |
| Go/data flow | `docs/ARCHITECTURE.md`; `docs/COMPATIBILITY.md`; `docs/SOURCE_SYSTEMS.md` only for parity; ADR for durable decisions |
| Auth/secrets/destructive actions | `docs/SECURITY.md`; `docs/DATA_AND_SECRETS.md`; ADR-004 and ADR-023 vault; ADR-032 sign-in, second step; governing ADR |
| Rows, Redis keys, switches | ADR-015; `docs/API.md` |
| Redis ACL users, allow-list, Redis for containers | ADR-029 (with ADR-006, ADR-023); `docs/API.md`; `internal/redisadmin/commands.go` |
| Server features and root helpers | ADR-016 terminal, logs; ADR-018 space for logs; ADR-019 PostgreSQL for other computers; ADR-020 live stats, updates; `docs/SECURITY.md` section 8; `docs/OPERATIONS.md` |
| Alerts, findings, "Healthy" | ADR-031; `internal/watch`, `internal/notify`; `docs/OPERATIONS.md`; `docs/API.md` |
| React/UI | `.agents/skills/redgres-ui-design/SKILL.md`; `docs/UX.md`; `docs/UI_DESIGN_SYSTEM.md`; affected API; ADR-037 Bun, `web/bunfig.toml` |
| Installer/runtime/network/systems | ADR-021; ADR-022 one command, first account; ADR-012 and ADR-024 setup address; ADR-036 swap file; ADR-038 ports of the console, `deploy/systemd/ports.sh`; `docs/INSTALLER_SPEC.md`; `docs/DEPLOYMENT.md`; `docs/CONFIGURATION.md`; `docs/DOMAIN_AND_NETWORK.md`; `docs/COMPATIBILITY.md`; `docs/CLOUDFLARED.md` for tunnel units |
| PostgreSQL lifecycle/extensions | `docs/POSTGRESQL_PROVISIONING.md`; ADR-009; ADR-028 page Extensions; `internal/pgextensions`; ADR-033 limits for many websites, `deploy/lib/limits.sh` |
| What PostgreSQL does now | ADR-035 page Activity; `internal/postgresadmin/activity*.go` |
| Backup/recovery | `docs/BACKUP_RECOVERY.md`; `docs/OPERATIONS.md`; ADR-011/ADR-005; ADR-025; ADR-027 when they run; ADR-034 what one failure costs; ADR-030 copies away |
| Migration/cutover | `docs/MIGRATION.md`; `docs/ROADMAP.md`; `docs/TESTING.md`; affected ADRs |
| Tests/release evidence | `docs/TESTING.md`; `docs/ACCEPTANCE_CHECKLIST.md`; `docs/TRACEABILITY.md` |
| Documentation in the console | `web/src/features/docs/`; `docs/UX.md` |
| Release notes; proposing a release | `CHANGELOG.md`, "Unreleased"; `scripts/changelog.py`; `scripts/check-versions.py`; `.cursor/commands/release-redgres.md` |
| Public GitHub Pages | `site/` only; never publish `docs/` |

## Invariants

1. Browser/admin origins bind loopback behind Cloudflare Tunnel + Access; origin ports stay private, except 8989 for the owner's address until the domain works (ADR-024). Root holds these ports all the time, so that no other account can take one (ADR-038).
2. Tunnel excludes ordinary PostgreSQL/Redis clients; raw endpoints use DNS-only records and end-to-end TLS.
3. Passwords, credential URLs, session/CSRF/tunnel/DNS tokens, API keys, and private keys never enter logs, audits, caches, browser storage, or later responses; server storage is limited to documented mode-0600 secret files. A credential for a stopped or restarting service goes out only after the kernel confirms root or the web account holds that port (ADR-003).
4. Credential responses are `Cache-Control: no-store`; UI clears them on dismiss, navigation, and selection change.
5. Preserve Fernet-vault and `SESSION_SECRET` compatibility until copied-record tests prove migration safety.
6. PostgreSQL destructive actions default off and protect system/state/admin databases, roles, and the configured deny-list.
7. Redis custom permissions use an explicit tested allow-list; arbitrary commands remain unavailable. Keys and channels stay below one prefix; rules added by hand go only when the owner agrees (ADR-029).
8. Rollback changes only application binaries/config—not data, migrations, rotations, Redis state, or backups.
9. Installer runs are idempotent; only explicit fresh-install mode with validated preconditions may overwrite, reinitialize, or remove a PostgreSQL cluster.
10. Backup acceptance requires checksums and an isolated restore; same-server copies are not disaster recovery.
11. `docs/COMPATIBILITY.md` owns support: the newest tested final release is the fresh default (ADR-026), exact immutable artifacts only, no floating tags, implicit majors, or config-based widening.
12. PostgreSQL adoption, packages/extensions, preload/restart, and PgBouncer are separate lifecycles. Existing mode preserves by default; no blanket extension enabling, `template1` changes, or unapproved restart.
13. The web process never gains rights. Root work belongs to a helper with a fixed list of actions, which checks each request again and follows no link in folders that `redgres` or `postgres` can write.
14. Changes of stored data start off. Overwriting or deleting needs the owner password or a key's capability, and is refused when the value changed since it was read (ADR-015).
15. The terminal is off until root turns it on; its helper checks the owner password at every connect; HTTPS or loopback only; input and output are never recorded (ADR-016).
16. A route is closed to API keys until the catalogue opens it. Terminal, keys, owner password, switches, settings, domain, tools, and server actions never open (ADR-017).
17. Logs come from a fixed list with secrets blanked. Only the root job shortens them; the system's `journald`, `logrotate`, and Docker settings stay untouched (ADR-018).
18. PostgreSQL is closed to other computers until the owner opens it, then TLS, SCRAM, project roles, and listed addresses only. Closing never goes back. Redis stays on loopback (ADR-019) and an internal Docker network of the server (ADR-029).
19. Updates and clean-up do exactly the plan the owner saw, never touching databases, backups, logs, or settings (ADR-020).
20. Differences between the seven systems belong in `deploy/lib/platform*.sh` and `internal/hostsystem`. Other systems are refused; no firewall is turned on, no SELinux off (ADR-021).
21. The first account is created only with a link that root made: 256 random bits, once, 30 minutes, and only while there is no owner. The installer shows the link on the terminal, never in a log (ADR-022).
22. The console offers extensions of PostgreSQL from a fixed list only. The root job makes and updates them as `postgres`, in project databases, without running anything a project wrote, and never restarts PostgreSQL for an installation (ADR-028).
23. The page Activity ends only sessions of project roles, after PostgreSQL checked in the same statement that it is still the same one. The text of a query is never logged, audited, stored, or sent with what stands in quotes (ADR-035).
24. Nothing leaves the server by itself before the owner set it up. Copies go locked with a password of the owner to one place (ADR-030), messages without secrets and names of databases to the ways in Settings (ADR-031).

## Engineering

- Work within one accepted PRD slice. Verify external/API/version facts from code or exact primary sources. Use supported pins; new dependencies need compatibility/security evidence.
- Keep the Go/React structure. PostgreSQL lives behind `postgresadmin`, uses parameterized `pgx` without an ORM, and validates/quotes identifiers. APIs live under `/api/v1`.
- State changes emit redacted, secret-safe actor/action/target/outcome/request-ID/client-IP audit events. Typed errors map to stable API errors; dependency errors stay server-side.
- Production paths are explicit, typed, bounded, cancellable where applicable, fail-closed, and tested for observable success/failure.
- PostgreSQL/Redis claims require applicable compatibility-matrix jobs reporting detected full versions and immutable artifacts.
- Never commit runtime SQLite/WAL, `.env`, certificates, tokens, binaries, backups, or credentials.
- After editing `scripts/install-summary.sh`, `scripts/install-common.sh`, `deploy/lib/ui.sh`, the foreign-folder block of `deploy/lib/common.sh`, or a script in `deploy/systemd/`, run `bash scripts/sync-install-summary-embed.sh`; the public scripts embed them.
- Update the canonical owner and one current `docs/TRACEABILITY.md` block with implementation; create no duplicate status ledger. UI work also needs shared tokens/shell, responsive/accessibility evidence, and independent UI review.
- Local edits/commits are allowed by the active workflow. Pushing or changing production, DNS, Cloudflare, secrets, or legacy services requires separate explicit authorization.

## Completion

Before claiming a slice complete:

1. Run its focused and complete `docs/TESTING.md` checks.
2. Inspect the diff for secrets/runtime artifacts and synchronize canonical docs plus one traceability block.
3. Record exactly what ran, what did not, and why.
4. Obtain required independent security/UI review and verify the corrected immutable commit.

Precedence: security invariants, accepted ADRs, PRD, architecture/deployment docs, roadmap, then targets. Resolve contradictions in the same change.

## Local preferences and facts

- Installer commits contain only installer, deploy, and related auth work; exclude unrelated UI/theme changes. Keep `.github/workflows/ci.yml`, leave full CI off push until ready, and use a separate installer workflow gate (`install.yml`). `release.yml` runs its gate and all of `ci.yml` before it publishes.
- Finish application code before host verification. GitHub Actions service containers are development evidence, not production acceptance.
- Atlanta VPS `45.76.250.202` (`root`) is the authorized Redgres test host. SSH, installer uninstall/reinstall, and Cloudflare test-token use there need no further approval. Keep its password/API token only in the operator home env file; never commit them.
- Root `install.sh` installs everything (`curl | sudo bash`): it fetches a release and runs the installer inside it (ADR-022). `--app-only` installs the application alone. A clone with `./deploy/install.sh` still works.
- Windows live-installer checks use `C:\Program Files\Git\bin\bash.exe`; WSL lacks `/bin/bash`.
- The live gate is the rehearsal in `docs/TESTING.md` on every system of `docs/COMPATIBILITY.md` ("Operating systems"). Its packages come by name; that is not exact pinning and does not widen section 6.
