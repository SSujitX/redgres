# Requirements traceability matrix

Status only. Empty evidence means incomplete. Do not mark Complete from prose alone.

History: `git log -p -- docs/TRACEABILITY.md` (and `git show ee659b7:docs/TRACEABILITY.md`). Do not preload it.

New work replaces **one** current-slice block. Do not re-copy older slices.

| Requirement group | Design source | Planned implementation | Test evidence | Status |
|---|---|---|---|---|
| AUTH-001..007 | PRD, Security, ADR-005/015 | `internal/auth`, `internal/httpapi` | Unit/HTTP/CLI; AUTH-005 Partial (fail-closed lockout, loopback `CF-Connecting-IP`); AUTH-006 Partial (in-handler reauth on Redis ACL and key delete, every reviewed change, PG row-delete/truncate/drop); AUTH-007 Partial (six switches, server setting wins) | Partial |
| PLAT-005..007 | PRD, ADR-016, Security, API, UX | `internal/hostterm`, `internal/hostlogs`, `internal/roothelper`, `deploy/lib/helper_units.sh`, `web/src/features/{terminal,logs,docs}` | Terminal behind its own root-checked password; logs from a fixed list; 31 articles and 161 commands. Unit, browser and root-only Linux tests; used on installed servers on Ubuntu 24.04 and 26.04 (current slice). Not yet through a real Cloudflare Tunnel | Partial |
| PLAT-008..009 | PRD, ADR-017, API, Security, UX | `internal/apikeys`, `internal/httpapi` (`catalogue.go`, `key_auth.go`, `openapi.go`, `mcp.go`), `web/src/features/api` | Every route and capability against a list written by hand; every tool over HTTP and MCP on installed servers, answers compared with their description; Claude Code connected (current slice). Not yet through a real Cloudflare Access service token | Partial |
| PLAT-001..004 | PRD, Architecture, UX, UI DS | `internal/platform`, `internal/audit`, `web/` | `healthz` + `status` Overview/System cards; Expert tools Open + Reveal (ADR-014); audit read + Overview compact page; search palette (Partial docs catalog) | Partial |
| PG-001..014 | PRD, Source Systems, ADR-004/010/011/015 | `postgresadmin`, `secrets`, `operations`, `backup` | List/inspect/create/rotate/reveal/duplicate(202)/security Partial with live matrix on 17.11/18.6 where noted; row-delete/truncate/drop and row add/edit behind switches + AUTH-006; rows read and changed as the project role; backup gate on DROP; Gate 4 outstanding | Partial |
| PG-011 artifact integrity | Architecture, API, Security, Backup, ADR-011 | `DropAfterValidation`, `VerifyPostgresDatabaseArtifact` | Jail identity/size/SHA-256 before DROP; secret-safe 503 on verify fail | Partial |
| REDIS-001..010 | PRD, Source Systems, ADR-006/015 | `internal/redisadmin` | Status/metrics; ACL create/presets/custom/enable-disable/rotate/delete Partial; keys browse/edit/expiry/delete Partial; live matrix on 8.8.2/8.2.9; no TLS | Partial |
| OPS-001..007 | Deploy, Installer, Compat, ADR-005/008/009/011 | `deploy/`, `platform`, `backup`, `database` | Dry-run stages; live fresh install Partial (pins, Redis/PG health, expert tools, release tarball, finish box); update/rollback Partial; container rehearsals on Ubuntu 24.04 and 26.04 (current slice); extension-plan dry-run only; not §6 Complete | Partial |
| OPS-004 artifact integrity | Backup, Security, ADR-011 | `internal/backup`, DROP gate | Bounded manifest + artifact verify; `redgres backup run` with isolated restore test, retention and owner-supplied off-host command (`internal/backupops`); no real off-host destination exercised | Partial |
| OPS-004 SQLite recovery | Backup, ADR-005 | `internal/database` | Online snapshot + in-memory restore verify; part of every daily set | Partial |
| NFR-001..012 | PRD, Architecture, Testing, Compat | cross-cutting | Wave 0 local; SQLite snapshot Partial; release guard + skippable `./integration`; race/cross-compile CI-only | Partial |

## Current slice

### Pre-live hardening, daily backups, console redesign, terminal, logs, API keys and MCP (2026-12-23)

AUTH, PLAT, PG, REDIS and OPS stay Partial. Eight independent security reviews and nine independent UI reviews ran on fixed commits; the last one covered both, on the final corrections (`7298127`), and ended with "ready". Only tests and these records changed after it. The findings are fixed or listed below.

All of it ran on the operator's PC (Windows, Docker) on 2026-12-22 and 2026-12-23. Nothing ran on a real server.

- **Go**: `go vet`, `gofmt`, every package; `internal/httpapi` 502 tests, also with the race detector. Root-only Linux tests of the backup, the terminal helper and the logs helper passed.
- **Live services** (`./integration`): PostgreSQL 17 with Redis 8.2 and PostgreSQL 18 with Redis 8.8, 67 passed on each. PostgreSQL TLS `verify-full`, Redis TLS and the PgBouncer console passed in a run of their own. Backups with hostile and unusual project databases passed on 17 and 18.
- **Installer**: 390 shell checks passed, one of them (the version script of the release workflow) outside the test container, which has no npm.
- **Rehearsals, Ubuntu 24.04 with systemd**, on builds made during this slice: fresh install; install continued after two interruptions; second run refused without a change; update, broken update restored by itself, rollback; the published 1.2.3 updated, rolled back and updated again with its Redis users kept by `redis-acl-persist`; reboot; uninstall beside a PostgreSQL cluster, containers and firewall rules that Redgres did not create, all left intact; reinstall with PostgreSQL 17 and Redis 8.8; daily backup with restore test, off-host command and failure cases; the written restore guide followed word for word.
- **Rehearsal, Ubuntu 26.04 with systemd**: fresh installs with PostgreSQL 18.7 and 17.12 (`-1.pgdg26.04`), Redis 8.8.2 and 8.2.9, PgBouncer 1.26.2, Docker 29.1.3, cloudflared 2026.12.2 and certbot 4.0.0; then create, duplicate, pooled connection, rotate, reveal, Redis user, refused drop, audit without passwords, and a backup with restore test; update, repeated update without a change, `--repair`, rollback, update again, and uninstall beside a PostgreSQL cluster, a container and files that Redgres did not create, all left intact. The certbot package and the Cloudflare package source stay behind.
- **Terminal and logs on those servers**, in a browser: the shell runs as root in its own unit; an update and a rollback typed in the web terminal ran to their end, also the rollback to a release without a terminal; the uninstaller refuses there and works over SSH; every log source readable; live lines without a gap or a repeat over more than 1,200 lines. All 95 read-only server commands of the documentation that need no value of the owner ran on both systems, and 32 of the 62 that change something ran on 24.04, each with a check of its effect.
- **API keys and MCP on those servers**: all 43 tools once over HTTP and once over MCP against PostgreSQL 18 with Redis 8.8 and PostgreSQL 17 with Redis 8.2, each answer compared with its description; every console-only route refused to a key with every right; no key, password or owner password in the audit log or the journal; Claude Code connected with a key that only reads. `govulncheck` reports nothing that the code reaches with Go 1.27.5.
- **The final code on fresh servers**: installed on Ubuntu 24.04 (PostgreSQL 18, Redis 8.8) and 26.04 (PostgreSQL 17, Redis 8.2), every host check passed, all 43 tools passed on both; on 26.04 then repair, update, rollback, update again with the same settings and databases, and an uninstall that left nothing of Redgres behind.
- **Web**: 895 unit tests, 96 browser tests with a test API and 2 against an installed server, and 13 browser checks against a real server with PostgreSQL 18 and Redis 8.8 (every page at 320, 360, 640, 768, 1280 and 1600px, both themes: no sideways scrolling, no console error).

Not tested: phone keyboards on a real iPhone; `ufw allow OpenSSH`, `restic` and the program examples of the documentation; the certificate and firewall commands with a real domain.

Outstanding before any group is Complete: a real server with a public address, real DNS, Cloudflare Tunnel, Access and certificates; a real off-host backup destination; the four matrix jobs of COMPATIBILITY.md section 6; `release.yml` on GitHub.
