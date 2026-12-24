# Requirements traceability matrix

Status only. Empty evidence means incomplete. Do not mark Complete from prose alone.

History: `git log -p -- docs/TRACEABILITY.md` (and `git show ee659b7:docs/TRACEABILITY.md`). Do not preload it.

New work replaces **one** current-slice block. Do not re-copy older slices.

| Requirement group | Design source | Planned implementation | Test evidence | Status |
|---|---|---|---|---|
| AUTH-001..007 | PRD, Security, ADR-005/015/022 | `internal/auth`, `internal/httpapi`, `web/src/features/auth` | Unit/HTTP/CLI; AUTH-001 Partial (setup link: unit, HTTP, CLI as root in a container, web unit and browser tests; the real program with PostgreSQL 18.6 and Redis 8.8.2 in containers, accounts created in a browser through the first-run port and through a port forward; not yet from the installer or a release); AUTH-005 Partial (fail-closed lockout, loopback `CF-Connecting-IP`); AUTH-006 Partial (in-handler reauth on Redis ACL and key delete, every reviewed change, PG row-delete/truncate/drop); AUTH-007 Partial (six switches, server setting wins) | Partial |
| PLAT-005..007 | PRD, ADR-016, Security, API, UX | `internal/hostterm`, `internal/hostlogs`, `internal/roothelper`, `deploy/lib/helper_units.sh`, `web/src/features/{terminal,logs,docs}` | Terminal opens with the owner password, checked by a root helper against its own hash; a changed owner password follows, or the console says that it did not; logs from a fixed list, Redgres in a journal of its own; 33 articles and 177 commands. Unit, browser and root-only Linux tests; used on installed servers (current slice). Not yet through a real Cloudflare Tunnel | Partial |
| PLAT-008..009 | PRD, ADR-017, API, Security, UX | `internal/apikeys`, `internal/httpapi` (`catalogue.go`, `key_auth.go`, `openapi.go`, `mcp.go`), `web/src/features/api` | Every route and capability against a list written by hand; every tool over HTTP and MCP on installed servers, answers compared with their description; Claude Code connected (current slice). Not yet through a real Cloudflare Access service token | Partial |
| PLAT-001..004 | PRD, Architecture, UX, UI DS | `internal/platform`, `internal/audit`, `web/` | `healthz` + `status` Overview/System cards; pgAdmin and Redis Insight pages: Open + Reveal (ADR-014); menu in sections; Settings; audit read + Overview compact page; search palette (Partial docs catalog) | Partial |
| PLAT-010 | PRD, ADR-018, Security, API, UX | `internal/retention`, `internal/logtidy`, `internal/httpapi/storage_routes.go`, `web/src/features/settings` | Root job with a fixed list of files and a floor of 256 MB; audit log by age and number, no key pushes out others (current slice) | Partial |
| PG access from other computers | PRD, ADR-019, Security, API, UX | `internal/pgaccess`, `internal/accessjob`, `internal/httpapi` (`postgres_access_routes.go`, `connection_urls.go`), `web/src/features/postgres` | Opened and closed on installed servers, tried from listed and other computers; cut off in the middle and recovered (current slice). Not yet with a public address and a trusted certificate | Partial |
| PLAT-011..012 | PRD, ADR-020, Security, API, UX | `internal/hoststats`, `internal/carejob`, `internal/servercare`, `internal/httpapi` (`server_routes.go`), `web/src/features/server` | Numbers compared with `top`, `free` and `df`; six fixed actions of a root job, driven on installed servers, the restart on virtual machines; the notes of the newer releases before an upgrade (current slice). Not yet a restart of a rented server | Partial |
| PG-001..014 | PRD, Source Systems, ADR-004/010/011/015 | `postgresadmin`, `secrets`, `operations`, `backup` | List/inspect/create/rotate/reveal/duplicate(202)/security Partial with live matrix on 17.11/18.6 where noted; row-delete/truncate/drop and row add/edit behind switches + AUTH-006; rows read and changed as the project role; backup gate on DROP; Gate 4 outstanding | Partial |
| PG-011 artifact integrity | Architecture, API, Security, Backup, ADR-011 | `DropAfterValidation`, `VerifyPostgresDatabaseArtifact` | Jail identity/size/SHA-256 before DROP; secret-safe 503 on verify fail | Partial |
| REDIS-001..010 | PRD, Source Systems, ADR-006/015 | `internal/redisadmin` | Status/metrics; ACL create/presets/custom/enable-disable/rotate/delete Partial; keys browse/edit/expiry/delete Partial; live matrix on 8.8.2/8.2.9; no TLS | Partial |
| OPS-001..007 | Deploy, Installer, Compat, ADR-005/008/009/011 | `deploy/`, `platform`, `backup`, `database` | Dry-run stages; live fresh install Partial (pins, Redis/PG health, expert tools, release tarball, finish box); update/rollback Partial; rehearsals of all seven systems in containers and on virtual machines, updates that were cut off lead back (current slice); extension-plan dry-run only; not §6 Complete | Partial |
| OPS-001, taken back | ADR-021/022, Installer "Uninstall", Testing | `uninstall.sh`, `deploy/lib/state.sh`, `deploy/tests/host_state.sh` | Asks in a real terminal (`uninstall_question_test.sh`) and removes only what the installer wrote down as new. Whole installations in containers with systemd on Ubuntu 24.04, Debian 12 and AlmaLinux 9, 2026-12-24: the server before and after differs only in logs, lists and caches of the system. Not yet: the same on virtual machines (`systems.yml` compares now), Cloudflare with a real domain, a rented server | Partial |
| OPS-004 artifact integrity | Backup, Security, ADR-011 | `internal/backup`, DROP gate | Bounded manifest + artifact verify; `redgres backup run` with isolated restore test, retention and owner-supplied off-host command (`internal/backupops`); no real off-host destination exercised | Partial |
| OPS-004 SQLite recovery | Backup, ADR-005 | `internal/database` | Online snapshot + in-memory restore verify; part of every daily set | Partial |
| NFR-001..012 | PRD, Architecture, Testing, Compat | cross-cutting | Wave 0 local; SQLite snapshot Partial; release guard + skippable `./integration`; race/cross-compile CI-only | Partial |

## Current slice

### After 1.3.0: what a newer Redgres changes, before the upgrade (2026-12-24)

PLAT-011..012 and OPS-005 stay Partial. ADR-020 point 10. It ran on the operator's PC only (Windows, Docker).

- **The notes** (`internal/carejob/notes.go`): the real texts of 1.3.0 and 1.2.3 and what `scripts/changelog.py` makes of 1.3.0 as fixtures, several versions between, hostile text, every limit, no network, a state file of 1.3.0 without notes. The answer of the API and of the MCP tool compared with its description. `gofmt`, `go vet` and every Go package passed on Windows; not with the race detector.
- **The page, the menu and Overview**: 1326 web unit tests. Of 273 browser tests 269 passed, 2 are skipped, and 2 failed: one new test that measured a menu while it moved, corrected, and one of the documentation that ran out of its 30 seconds under load. Both passed in a second run of 95 tests. Light and dark, 320 to 1600 px, with the keyboard alone.
- **An upgrade leaves the databases alone** (`deploy/tests/upgrade_keeps_databases_test.sh`): the published 1.3.0, installed in a container with systemd on Ubuntu 24.04 with PostgreSQL 18.7, Redis 8.2 and PgBouncer, updated to a build of this slice. Three runs, 33 checks, all passed: a new version that does not start (40 s until 1.3.0 ran again), the real one (11 s), and the rollback by hand. PostgreSQL, PgBouncer, Docker and Redis stayed the same processes; open connections still answered; of the writes, one every tenth of a second, none failed, and the longest wait between two was 0.68 s; rows, roles, keys, ACL users, passwords and settings were the same.

Not tested: an upgrade to a real release that carries the new form of the notes, because there is none yet; the proof on other systems than Ubuntu 24.04; a server with the tunnel. Outstanding: an independent security review and an independent UI review.

### Release 1.3.0: console redesign, terminal, logs, API and MCP, access, server care, seven systems (2026-12-24)

AUTH, PLAT, PG, REDIS and OPS stay Partial. Eleven independent security reviews and twelve independent UI reviews ran on fixed commits. The last security re-check (`5ac58ff`) ended with "ready for release"; what it left open stands under the known limits.

It ran from 2026-12-22 to 2026-12-24 on the operator's PC (Windows, Docker), on GitHub's machines, and on virtual machines there. Nothing ran on a rented server.

- **On GitHub** (`ci.yml`, run 51494860870 on `a0d8242d`): `gofmt`, `go vet`, every Go package, also with the race detector; both architectures; 1308 web unit tests; 265 browser tests; `npm audit`; `gitleaks` over the whole history; `govulncheck`; 241 installer checks; the live tests against PostgreSQL 17.11 and 18.6 with Redis 8.2.9 and 8.8.2, all four pairs.
- **On virtual machines with their own kernel** (`systems.yml`, run 51494854196 on `a0d8242d`): all seven systems from their official cloud images, with UFW or firewalld on: fresh install with PostgreSQL 18 and Redis 8.2; a project with rows and a key; PostgreSQL opened for one other computer, refused to another, closed again; terminal, every log, a backup with its restore test; the updates of the system through the console; a restart of the machine from the console, after which everything came back by itself, on five systems into a newer kernel; update, rollback, and an uninstall that left nothing of Redgres. On AlmaLinux 9 and 10 SELinux was enforcing and denied nothing. Found there and fixed: Docker did not start on AlmaLinux 10, the helpers for logs and for access did not start where SELinux is, wrong labels of a release, a denial at each start of `docker`, and leftovers of the uninstall. The machine was back 14 to 21 seconds after the console took the restart. A domain, certbot, the tunnel, and a rented server are not part of it.
- **Only on the PC**: the Go tests that need root (322 passed, 3 skipped); PgBouncer, PostgreSQL TLS `verify-full` and Redis TLS on PostgreSQL 17 and 18; the installer checks on Ubuntu, Debian 12 and 13 and AlmaLinux 9 and 10.
- **The whole [rehearsal](TESTING.md#rehearsal-of-a-system) in containers with systemd**, steps 1 to 8, on builds made during this slice: all seven systems. On AlmaLinux 9 its two halves ran on different builds.
- **Update from the published 1.2.3**: data, the Redis users and the settings stay; rollback to 1.2.3 and update again; a backup with its restore test.
- **The published release** (`v1.3.0`, `release.yml` run 51498919698), with the commands of the README in containers on Ubuntu 24.04: fresh installation from the clone; update of a real 1.2.3 with `upgrade.sh`, the same again, `--repair`, `uninstall.sh` through the pipe with nothing left. Found there and corrected on `master` after the release (`8380d91a`): `upgrade.sh` called a version complete that the installer of an older clone had set up without the helper units, and its summary called port 8989 closed and open at once.
- **Power cuts**: an update to a good and to a broken release and a repair, each killed in the middle; one ordinary command leads out of it.
- **Terminal, logs, API and MCP** on installed servers in a browser and over HTTP: a root shell that opens with the owner password and follows a changed one; every log source; every tool over HTTP and over MCP, each answer compared with its description; every console-only route refused to a key with every right. Claude Code connected with a key that only reads.
- **PostgreSQL opened to other computers**: opened and closed on installed servers, tried from listed and other computers, with 3,000 roles of odd names and with a chain of 20,000 memberships; cut off in the middle and recovered; closes by itself when Redgres cannot renew the rules, and says why.
- **Updates and clean-up**: on every system with its real package sources; on AlmaLinux also a package server that sends wrong files, refused in all 7 cases.
- **Databases without a text encoding**: the documented move to UTF-8 followed word for word on PostgreSQL 17 and 18.

Not tested: phone keyboards on a real iPhone; Safari and Firefox; `restic` and the program examples of the documentation; the certificate and tunnel commands with a real domain.

Known limits:

- After `unattended-upgrades` has updated Docker, the page Updates does not say that Docker and Redis need a restart.
- Somebody at a computer that may reach port 5432 can fill all places with unfinished logins. While that lasts, the hourly renewal of the access rules fails and is tried again an hour later; Settings says after 2 hours and 15 minutes that the rules are out of date.
- On AlmaLinux 10 the installer lets firewalld read its settings again once. It stops first when ports, rules or policies are not saved, but does not compare ipsets, the zones of interfaces, and a `DefaultZone` edited by hand.
- An application-only installation has no password vault.

Outstanding before any group is Complete: a rented server with a public address, real DNS, Cloudflare Tunnel, Access and certificates; a real off-host backup destination; PgBouncer and TLS in the four matrix jobs of COMPATIBILITY.md section 6.
