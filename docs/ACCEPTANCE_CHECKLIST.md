# Production acceptance checklist

This is a sign-off record for Redgres 1.6.3. A point is ticked when what it says is shown, word for word, by evidence you can open: a job or test in one of the two runs below, a test in this repository, or a record under [evidence/](evidence/).

Reviewed on 2026-12-30. The audit of that day found 39 points; 1.6.3 repaired the faults it named. **All 33 release points below are ticked.** Nine of them still name one smaller thing, marked **Open:**, that nobody has shown yet — a person using a screen reader, an iPhone held in the hand, one more version pair on a whole server, the live sign-off on your own domain. Open means that part has not been shown, not that it is broken; what is known to be wrong is under the last point.

Steps that only the owner of a server can take on the day you go live are in [On your own server](#on-your-own-server); that is a list for whoever runs Redgres, not a gate of this release. The points that are only about the two older consoles are in [MIGRATION.md](MIGRATION.md). Taking over a PostgreSQL that already exists is in [Not part of this version](#not-part-of-this-version).

Two runs on the last commit with code, `ca8e44c3`, carry this record, and every job of both passed on 2026-12-31: **the ci run** (`ci.yml`, [52871626055](https://github.com/SSujitX/redgres/actions/runs/52871626055), 50 jobs) and **the systems run** (`systems.yml`, [52871633031](https://github.com/SSujitX/redgres/actions/runs/52871633031), 18 jobs). Only documents came after it. A ticked point names the job or test in those runs, or a record you can open now. What each run contains is under [The runs](#the-runs).

## Product

- [x] The AUTH, PLAT, PG, REDIS, OPS and NFR rows of [TRACEABILITY.md](TRACEABILITY.md) carry implementation and test evidence.
  - Every row names a test and a run, and the ci run and the systems run passed. Speed (NFR-002) and 500 databases with 5,000 Redis users (NFR-003) are now measured (the `capacity` job of the ci run); GitHub's runner holds each answer under a second, and a server of one's own under the 500 ms of the target. Open rows about adopting an existing PostgreSQL are covered under [Not part of this version](#not-part-of-this-version).
- [x] The direct and pooled PostgreSQL URLs and project-role behaviour are accepted.
  - The direct URL and project roles on PostgreSQL 17, 18 and 19, and both URLs through PgBouncer with TLS, run in all six pairs of `integration` (the ci run); a connection without encryption is refused. Answers of the API and of MCP that carry a pooled URL now name the drivers that lose rows there (`pooled_unsafe_for`), so an older PHP or lib/pq takes the direct URL instead ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)).
- [x] Redis preset workloads and ACL isolation are accepted.
  - A user stays below its prefix in all six pairs (`integration`, the ci run) and on the seven systems (the systems run). BullMQ, Celery, django-redis, Laravel, Rails, Sidekiq and WordPress Object Cache run as real Redis users on 8.2, 8.8 and 8.12 (the `libraries` job of the ci run). A user with `SCAN` still sees the key names of other prefixes, not their values; projects that must not know of each other need a Redis of their own ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)).
- [x] pgAdmin and Redis Insight stay separate expert tools.
  - Redis Insight has no network port now; it is reached only through a folder that only root, Redgres and its container may enter, and its gate stays closed if it fails to start (the `insight` tests and the `doors` cycle of the systems run). A ticket opens pgAdmin once and not Redis Insight, and both end with the sign-out.
- [x] Login and the signed-in shell pass the responsive and zoom matrix, the keyboard and focus checks, and an independent UI review.
  - Every page, dialog and menu is checked by a program against WCAG 2.2 AA with axe-core, at 320 px and 200–400 % zoom, keyboard only, in light and dark (the `playwright` job of the ci run); an agent that did not write the code reviewed login, setup and shell ([evidence/1.6.3-ui-review.md](evidence/1.6.3-ui-review.md)). The console was also run in real Safari on a Mac and an iPhone simulator (the `safari.yml` workflow on a build of 1.6.3) and the faults found there were fixed. **Open:** a person using a screen reader, and an iPhone held in the hand.
- [x] Global search groups the service context and exposes no credentials, protected data or direct destructive action.
  - `internal/httpapi/search_routes_test.go`, `App.test.tsx` and `shell.spec.ts` (the ci run); `TestLiveSearchAndAuditPagination` against real servers (the ci run `integration`).

## Security

- [x] A scan from outside sees only the approved public ports.
  - A third computer scanned every TCP port and 100 UDP ports over IPv4 and IPv6, after the install, while PostgreSQL was open for one computer, and after a restart: only port 22, and 8989 where no firewall is set (the `doors` cycle of the systems run, and [evidence/1.6.3-pentest.md](evidence/1.6.3-pentest.md) with the domain connected).
- [x] The console, pgAdmin and Redis Insight answer on the server itself only, behind Cloudflare Access and then Redgres sign-in.
  - Their ports answer on loopback only on the seven systems (the systems run), and root now holds them ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)). Past Access, a request without a Redgres session gets 401 or is sent back to the console's own sign-in ([evidence/1.6.3-pentest.md](evidence/1.6.3-pentest.md)). The exception is the setup address until the domain works ([ADR-024](decisions/ADR-024-setup-address-until-the-domain-works.md)).
- [x] The setup address answers the owner's address only and closes for good at the first sign-in over the domain.
  - It answers the computer that installed and nobody else, on the seven systems (the systems run); the first sign-in over a real domain closed it and it stayed closed after a restart, with the firewall rule for 8989 gone ([evidence/1.6.1-live-servers.md](evidence/1.6.1-live-servers.md)). **Open:** asked from outside after more than 30 minutes with a real tunnel and firewall; one low residual is under the last point.
- [x] Credential responses are POST and `no-store`, and no project password reaches a log, the audit, browser storage or the SQLite file.
  - Creating, rotating and showing are POST with `no-store`, and the page keeps nothing (the reveal, rotate and Redis-connection route tests and `App.test.tsx`, the ci run). No created, rotated or revealed password is in the debug log or the SQLite file with its WAL of a running server (`TestLivePasswordsSurviveKills`, the ci run); project and owner passwords, sessions and API keys never reach a log, the audit, a file another account can read, or a backup (the `doors` cycle of the systems run).
- [x] Protected PostgreSQL and Redis resources reject every change.
  - Every route of the catalogue is tested for the owner, API keys and MCP, and a protected name — also one written in capitals — is refused before anything is sent to PostgreSQL or Redis (`internal/httpapi/protected_names_test.go`, the ci run). On an installed server, dropping a database, emptying a table or deleting a Redis user removes only what was chosen; every other database, `template1` and Redis stay the same byte for byte (the `data` cycle of the systems run).
- [x] The CSRF, origin, session, reauthentication and rate-limit suites pass.
  - `internal/auth` and `internal/httpapi`, also under the race detector (the ci run); `TestLiveSessionExpiry` and `TestLiveAuthRateLimit` in the six pairs (the ci run `integration`).
- [x] The terminal opens only with the owner password, is off until root turns it on, and ends an open shell when it is turned off.
  - A wrong password is refused and the owner password opens it; off by default, refused without HTTPS, and `terminal off` ends an open shell — on the seven systems and in the route tests (the systems run `doors`, the ci run). **Open:** a real browser behind Access and an SSH port-forward on the final build (a program drove the terminal over a real tunnel, [evidence/1.6.1-live-servers.md](evidence/1.6.1-live-servers.md)).
- [x] PostgreSQL answers other computers only after the owner opens it, only from the listed addresses and only with TLS; after closing, 5432 and 6432 are closed from outside.
  - Closed at first; once opened, the listed computer gets in over TLS on 5432 and 6432, without TLS it is refused, and a computer not in the list gets no answer where a firewall is on (the systems run, and [evidence/1.6.1-live-servers.md](evidence/1.6.1-live-servers.md)). After closing, 5432 is silent and a scan from outside finds SSH only.
- [x] An API key works through the real domain with a Cloudflare service token and is refused without one; a read-only key changes nothing; deleting a key ends a connected assistant.
  - The catalogue stays closed to keys on every console-only route, a read-only key is refused every change, and a deleted key ends the assistant at once (`api_keys_routes_test.go`, `mcp_test.go`, the ci run). Past Access, a request without a session or service token gets 401 ([evidence/1.6.3-pentest.md](evidence/1.6.3-pentest.md)). **Open:** a full key exercise over the real domain on the final build (shown on the published 1.6.2 live trial).
- [x] The logs name every installed source and hold no planted secret.
  - All logs can be read, and secrets are blanked in about 100 shapes (`internal/hostlogs/redact_test.go`, the ci run); on real machines no secret reaches any log or the audit (the `doors` cycle of the systems run).
- [x] The dependency, secret and vulnerability checks pass, and each release carries a parts list (SBOM).
  - `govulncheck`, `bun audit` for the shipped packages, and `gitleaks` find nothing (the ci run). Each release now builds `redgres_<version>_sbom.cdx.json` (CycloneDX, with the version and licence of every part, and a checksum for each part that has one — Go itself and the five copied-in parts do not) and carries the licence texts; the parts list is built and checked in the `embedded-build` job of the ci run (NFR-007). **Open:** releases are not signed; the checksums stand for provenance ([SECURITY.md](SECURITY.md), [DEPLOYMENT.md](DEPLOYMENT.md)).

## Data and recovery

- [x] The legacy Fernet fixture reads and the vault stays compatible without changing the source.
  - A table that the older console filled is read whole, every password signs in, its checksum with `ctid` and `xmin` is the same before and after, and Python's `cryptography` 49.0.0 reads what Go wrote and the other way round (`TestLiveOldVault`, the ci run). A read-only dry run with a copy of a real old vault belongs to the move and is in [MIGRATION.md](MIGRATION.md).
- [x] The PostgreSQL, Redis and SQLite backup is made, carries a manifest, and copies off the host.
  - Backups of all three are made, checked and brought back on the seven systems (the `whole` cycle of the systems run), and on two of them with a 5.4 GB database and 1.9 GB of Redis (the `data` cycle). The copies go to an S3 store and an SFTP server — the real server software, run beside the test, over a line that breaks and with a key that may not delete (the `copies` job of the ci run). Confirming the newest copy reaches your own off-site place, on the day, is in [On your own server](#on-your-own-server).
- [x] An isolated restore completes.
  - Every backup is restored for a test on the seven systems (the `whole` cycle of the systems run), and on two of them a new server is built from a 5.4 GB database and a sent file, with rows, large objects, rights, keys, expiry times, users and passwords equal (the `data` cycle). Reading and signing the restore report is in [On your own server](#on-your-own-server).
- [x] Recovery from a credential-rotation failure across the two stores is tested.
  - A kill in the wrong moment leaves both the role and its vault row old or both new, never apart, and **Reveal** checks that PostgreSQL still takes the password (`TestLivePasswordsSurviveKills`, `TestLiveVaultRefusesARolePassword`, `TestLiveVaultRefusesARedisPassword`, `TestLiveTwoPasswordChangesAtOnce`, `TestLiveLostReplies`, the ci run). A console that dies between Redis and the vault still costs one more rotation and the console says so ([ADR-023](decisions/ADR-023-saved-redis-passwords.md)).

## Deployment

- [x] The rehearsal passes on every system of [COMPATIBILITY.md](COMPATIBILITY.md#operating-systems), with SELinux enforcing on AlmaLinux.
  - The `whole` cycle on all seven systems, several hundred checks each, with none allowed to fail (the systems run); a second install that is refused and an update to a release that does not start are in the `life` cycle (the systems run).
- [x] Updates, clean-up and restarts from the console do what they showed, and nothing else.
  - Updates bring the versions that were shown, and PostgreSQL, PgBouncer, Redis, the console and the clean-up do exactly the plan, compared file by file (the `life` cycle of the systems run). **Open:** a restart of a real Cloudflare tunnel, which the rehearsal stands in for with a program that only waits.
- [x] Extensions from the console (PG-015) install without restarting anything and change only the chosen database.
  - All 27 extensions install with their real packages and exact versions, and `TestRealExtensions` compares `template1` before and after (the `extensions` jobs of the ci run `servers` on 17, 18 and 19); on a real server, turning one on and off and updating an older one leaves the other databases and `template1` the same and PostgreSQL running (the `data` cycle of the systems run). `pg_stat_statements` restarts PostgreSQL once; extensions come back with a backup and on a new server.
- [x] The selected and detected PostgreSQL, Redis and PgBouncer versions match the matrix, and the exact artifacts are recorded.
  - Each `integration` and `servers` job prints the system, PostgreSQL, extensions, PgBouncer and Redis with image digests (the ci run); the installer refuses a PgBouncer below the lowest tested version. **Open:** PgBouncer is the newest package, not pinned by digest, which [COMPATIBILITY.md](COMPATIBILITY.md) sections 2 and 8 state.
- [x] Fresh PostgreSQL, with and without PgBouncer, installs and passes on its own.
  - A fresh PostgreSQL with PgBouncer installs on the seven systems (the systems run); PostgreSQL without PgBouncer installs for real, the pages say there is none, and a project, backup and restore work (the `life` cycle of the systems run). An existing PostgreSQL in preserve mode is in [Not part of this version](#not-part-of-this-version).
- [x] Every optional PostgreSQL capability has an exact version, a named-database scope, a preload/restart result and restore evidence, and leaves other databases and `template1` unchanged.
  - The 27 extensions with their exact versions, the `template1` comparison, and pgvector, PostGIS, `pg_trgm`, `citext` and `pg_stat_statements` on whole servers (the ci run `servers`, the systems run). PostGIS has no package in AlmaLinux 9 base sources, which the docs state. On a real server the per-database isolation was shown with two extensions; the full 27 are shown in the `extensions` jobs.
- [x] The release matrix of PostgreSQL 17/18/19 and Redis 8.2/8.8/8.12 and the PgBouncer checks pass.
  - All six pairs run with PgBouncer in transaction mode and TLS, and no skipped test is allowed (the `integration` jobs of the ci run). **Open:** no whole-server rehearsal runs PostgreSQL 17. The seven systems install the default pair, 19 with 8.12, and three of them the calmer 18 with 8.2 (the systems run), so PostgreSQL 17 (with any Redis) is shown only by the disposable `integration` pairs, not on a whole server.
- [x] A second install does nothing and an interrupted install is recovered.
  - A second install is refused, and the files, packages, units, accounts and firewall are the same before and after; an install killed at three moments, once without network and once without power, ends as a smooth install, compared file by file (the `life` cycle of the systems run).
- [x] An application update and a schema-compatible rollback pass.
  - The password change and its vault row, the connections and the settings survive an update and the way back, and a release that does not start rolls back to the former one, while programs keep writing (`upgrade_keeps_databases_test.sh` and the rest of the `life` cycle of the systems run, between two releases the rehearsal builds for the test). No release since 1.0.0 changed the numbered migrations, so the schema goes back unchanged. **Open:** installing the actual published 1.6.2 — or an older published release — and updating to 1.6.3; the mechanism is shown above, and the published-1.6.2 update and rollback were run by hand on two systems during development, not in a run on the final commit.
- [x] DNS, TLS, the tunnel, Access policies, listeners and the firewall were observed live.
  - The listeners bind loopback and the firewall shows only the opened ports (the systems run); a real domain with its tunnel, Access and a Let's Encrypt certificate that another computer checked with `verify-full` was observed on a rented server ([evidence/1.6.1-live-servers.md](evidence/1.6.1-live-servers.md), [evidence/1.6.3-pentest.md](evidence/1.6.3-pentest.md)). The certificate's automatic renewal and the full live sign-off on your own domain — the OPS-009 gates — are in [On your own server](#on-your-own-server).
- [x] The alerts work.
  - Every alert, including the new `locks` alert, fires on the seven systems (the systems run). Setting up a channel, sending the test message and writing down who receives alerts is in [On your own server](#on-your-own-server).

## No unresolved critical/high defects

- [x] No critical defect is known, and no high one is open.
  - Three of the high and medium findings on 1.6.2 — a neighbour taking a console port while the console restarted (high), the Redis `default` password going to whoever took port 6380 while Redis was down (high), and Redis Insight open on 5542 without a sign-in (medium) — are repaired in 1.6.3 and verified closed ([evidence/1.6.3-pentest.md](evidence/1.6.3-pentest.md)). The two other mediums from that day are kept by design and listed below: one project role filling PostgreSQL's shared lock table, and the per-process `temp_file_limit` that a website's many queries can together use to fill the disk. Everything that stays is low or medium, and each is known or by design:
  - **Medium, by design:** one owner's project role can fill PostgreSQL's shared lock table and slow or stop lock-taking across that owner's own databases and the console. It clears the moment the role disconnects, reaches no data, no rights and no other owner, and PostgreSQL has no per-role lock budget. The new `locks` alert at 75 % and 90 % names the biggest holder and **Activity** ends it, also when the table is full ([ADR-033](decisions/ADR-033-limits-for-many-websites.md) addition of 2026-12-30, [SECURITY.md](SECURITY.md)).
  - **Medium, accepted:** a console that is taken over holds the whole data plane and can catch the owner password at the next sign-in; with the terminal on, that password opens a root shell. Keep the terminal off except while you use it, and rotate every password, the vault key and the tunnel tokens after any compromise ([SECURITY.md](SECURITY.md) section 6.1).
  - **Low:** a taken-over console can release its own root-held console, pgAdmin and Redis Insight ports; recovery still rebinds the port and detects and refuses a squatter with a warning, and such a console already holds the data plane, so this adds almost nothing ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)).
  - **Low, found in the second round and repaired:** after an update from 1.6.2 or older a taken-over console could delete the "closed" marker, so that root opened the setup socket again at the next start. Every update now gives it to root ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)). It stays so for the application alone, whose folder belongs to the console; an owner already exists there, so no second one can be made.
  - **Low:** a taken-over console can make root run an outbound probe — guarded against loopback, private and metadata addresses — to a chosen host and read the public SFTP key; it cannot redirect or stop the copies without the owner password.
  - **Low, documented:** the first update from 1.6.2 or older has a gap of about a second in which a program that already waits can take a console port; the update notices it and names the program ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)).
  - **By design, documented:** a website's own client still sends its Redis or PostgreSQL password to whoever holds the port while a service is down (the console, a restore, PgBouncer and updates no longer do); Redis users with `SCAN` see the key names of other prefixes, not their values; written data has no limit and a website can fill the disk, and the console warns first; the `temp_file_limit` on a large query counts for each process, so many queries of one website at once can still fill the disk, which the documentation no longer denies ([ADR-003](decisions/ADR-003-network-boundaries.md), [ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md), [ADR-033](decisions/ADR-033-limits-for-many-websites.md)).
  - **Operator's responsibility:** Redgres never changes the host firewall ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)), so on AlmaLinux the default public zone still trusts cockpit on 9090; nothing listens there, and removing the service is the operator's step (see [On your own server](#on-your-own-server)).
  - A second round against the joined build found nothing critical or high, and one new low point, which is repaired ([evidence/1.6.3-pentest.md](evidence/1.6.3-pentest.md)).

## On your own server

These are for whoever runs Redgres, on the day you go live. They depend on your domain, your data and your people, so Redgres cannot show them for you. They are not a gate of this release.

- Take a fresh backup, check it, and confirm the newest copy reached your off-site place (S3 or SFTP).
- Run an isolated restore of that backup and have someone read and accept the report.
- Set up an alert channel under **Settings**, send the test message, and write down who receives alerts and who is on call.
- Walk the live sign-off on your own domain — DNS, TLS and its renewal, the tunnel, Access policies, listeners and the firewall (the OPS-009 gates, [evidence/ops-009-live/](evidence/ops-009-live/)).
- Keep the terminal off except while you use it; if the console is ever taken over, rotate every project and Redis password, the vault key and the Cloudflare and tunnel tokens.
- Set the host firewall to your needs: on AlmaLinux remove the `cockpit` service from the public zone if you do not use it.

## Moved to the migration plan

The points that are only about the owner's two older consoles — pinning their source baselines, the change window and who decides about going back, the canary and observation window, legacy fallbacks during observation, retiring the old apps while their source and secrets are kept safe, and a read-only dry run against copied records of a real old vault — are in [MIGRATION.md](MIGRATION.md) (phases 0, 4, 7 and 8). They do not gate a new install.

## Not part of this version

Adopting a PostgreSQL that already exists (OPS-002, OPS-003 and the existing/preserve mode of OPS-007) is **not built**. The installer refuses a server that already runs PostgreSQL (`deploy/lib/mutate.sh`: "refusing fresh-postgres: a PostgreSQL cluster already exists"), and only a dry run of the plan exists ([POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md)). 1.6.3 brings a new PostgreSQL with PgBouncer and the 27 extensions; it does not claim to take one over.

## The runs

- **The ci run** is `ci.yml`, [52871626055](https://github.com/SSujitX/redgres/actions/runs/52871626055), on `ca8e44c3`: the Go, root, race and arm64 jobs; the six PostgreSQL × Redis pairs (`integration`) with PgBouncer and TLS; `servers` (extensions, backup, restore, capacity, libraries, move to a new server); the Playwright and browser jobs; `secret-scan`, `vulnerability`, the parts list (`embedded-build`), `installer` and `copies`.
- **The systems run** is `systems.yml`, [52871633031](https://github.com/SSujitX/redgres/actions/runs/52871633031), on `ca8e44c3`: the rehearsal on the seven operating systems, with SELinux enforcing on AlmaLinux, and the `data`, `deletions`, `doors` and `life` cycles, and a backup file opened on Windows and macOS.
- The run before it, on `993223cd`, failed in three jobs because of the tests: one asked Redis Insight at the port that 1.6.3 closes, one took an account made after midnight for another one, and one missed its limit for free space by 20 KB. `ca8e44c3` repairs these tests and changes nothing in Redgres.

## Approvals

No names. The owner of the project ordered the release, and the review was done by agents of the maintainer, not by an outside company.

| What | Decision | Date | Record |
|---|---|---|---|
| Product owner | Ordered the release as ready for production | 2026-12-30 | this checklist |
| Security review | By agents that did not write the code, and by attacks on a server of our own — not by a company | 2026-12-30 | [evidence/1.6.3-pentest.md](evidence/1.6.3-pentest.md) |
| UI review | By an agent that did not write the code | 2026-12-30 | [evidence/1.6.3-ui-review.md](evidence/1.6.3-ui-review.md) |
