# Production acceptance checklist

This is a sign-off record, not a substitute for automated evidence. Every checked item must link to a report, CI run, commit, manifest, or operator record.

Gone through on 2026-12-30 for 1.6.2, by agents that read the tests and the logs themselves and by others that tried to prove them wrong. **5 of 39 points are shown word for word and ticked.** Most of the others are shown in part: below each one stands what is shown and what is open. An open point means that nobody has shown it yet, not that it is broken; what is known to be wrong stands under "No unresolved critical/high defects".

The runs: [ci] is `ci.yml` on `31df80da`, all 25 jobs. [systems] is `systems.yml` on `fbb70a92`, seven systems with a virtual machine each, driven over the API of the console. From there to 1.6.2 no code of the product changed. [release] is the run that published 1.6.2. Tests that need root, PgBouncer, TLS or a server of their own are skipped in [ci]. What is marked 1.6.1 or [record][live] was not repeated with 1.6.2.

## Product parity

- [ ] Source baselines/provenance pinned.
  - The PostgreSQL console is pinned at `1c3e8e2f`, which is its newest commit ([SOURCE_BASELINE.md](SOURCE_BASELINE.md)). Open: of the Redis console there are five file hashes and no commit, and its folder was not found on 2026-12-30, so the hashes cannot be checked.
- [ ] AUTH, PLAT, PG, REDIS, OPS, and NFR rows in `TRACEABILITY.md` have implementation/test evidence.
  - Every row says what was tested and where, and [ci] and [systems] passed; NFR-001..012 share one row. Open: what stands behind "Not yet" in the rows, first of all the speed (NFR-002) and 500 databases with 5,000 Redis users (NFR-003), which nobody has measured, and taking over services that exist (OPS-002), which is not built.
- [ ] PostgreSQL direct/pooled URL and project-role behavior accepted.
  - The direct URL and the project roles on PostgreSQL 17, 18 and 19 (`integration/pg_behavior_test.go`, [ci]); both URLs on seven systems with 18 and 19, refused without encryption ([systems]). Open: PostgreSQL 17 through PgBouncer was tried by hand only. Through the pooled URL PHP before 8.4, or with an old libpq, loses rows, and Go with lib/pq mixes them up, unless the program gets one more setting ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)); the console and its documentation warn, answers of the API and MCP do not.
- [ ] Redis preset workloads and ACL isolation accepted.
  - A user stays below its prefix on seven systems ([systems]) and in six pairs of versions (`integration/redis_behavior_test.go`, `redis_apps_live_test.go`, [ci]). BullMQ, Celery, Socket.IO and Laravel ran by hand on Redis 8.2; on 8.8 and 8.12 only the commands that they send were checked. Open: in the automatic tests the preset `cache-read-write` ran only `PING`, `SET` and `GET`, and no waiting command ran for the presets of queues.
- [ ] pgAdmin and RedisInsight remain correctly separated expert tools.
  - pgAdmin behind its door on seven systems ([systems]); the doors in `internal/toolgate` and `internal/httpapi/tool_routes_test.go` ([ci]); both opened from the console over a real domain ([record][live]). Open: no automatic test opens Redis Insight through its door on a server, and its port 5542 on the server itself asks for no password, so every program there can use what the owner saved in it.
- [ ] Login and authenticated shell pass the responsive/zoom viewport matrix, keyboard/focus checks, and independent UI review.
  - Widths, zoom, keyboard and focus: `login.spec.ts` (360 to 1600 px and 200%), `shell.spec.ts` (320 to 1600 px) and `sign-in.spec.ts` ([ci]). Open: the sign-in at 320 px, and a record of a review of login and shell on the released commit.
- [x] Global search groups service context correctly and exposes no credentials, protected data, or direct destructive actions.
  - `internal/httpapi/search_routes_test.go`, `App.test.tsx` and `shell.spec.ts` ([ci]); `TestLiveSearchAndAuditPagination` with real servers ([release]).

## Security

- [x] External scan sees only approved public ports.
  - With a candidate of 1.6.1 a third computer scanned all TCP ports of seven systems over IPv4: after the installation, after the uninstall, and with a firewall. The published 1.6.1 was scanned on two of them ([record][live]). Not scanned: 1.6.2, UDP, IPv6, and a server while its domain is connected or PostgreSQL is open.
- [x] UI origins bind loopback only and require Cloudflare Access plus Redgres auth.
  - The ports of the console, pgAdmin and Redis Insight answer on the server itself only, on seven systems ([systems]). On a real domain, with a candidate of 1.6.1, a request without a sign-in or a service token is sent to the sign-in of Access, and past it Redgres still asks for its own ([record][live]). On the server itself the port of Redis Insight asks for no password, see above. The exception is the setup address until the domain works ([ADR-024](decisions/ADR-024-setup-address-until-the-domain-works.md)).
- [ ] The [setup address](DOMAIN_AND_NETWORK.md#the-setup-address) answers the owner's address only, and still does after more than 30 minutes and a restart. The first sign-in over the domain closes it, the firewall rule for 8989 is gone, and no restart opens it again.
  - It answers the computer that installed and nobody else, on seven systems ([systems]). The first sign-in over a real domain closed it, and it stayed closed after a restart; that server had no firewall ([TRACEABILITY.md](TRACEABILITY.md), 1.6.1). That the rule of the firewall goes, too, was shown in containers. Open: asking it from outside after a restart and after more than 30 minutes, and the firewall together with a real tunnel.
- [ ] Credential responses are POST/no-store and absent from browser persistence/logs/audit/SQLite.
  - Creating, rotating and showing are POST with `no-store`, the passwords are not in the audit log, and the page keeps nothing (`postgres_reveal_routes_test.go`, `postgres_rotate_routes_test.go`, `redis_connection_routes_test.go`, `App.test.tsx`, [ci]). The passwords of the installation are in no log on seven systems ([systems]). Open: a search for the password of a project in the logs and the SQLite file of an installed server.
- [ ] Protected PostgreSQL and Redis resources reject every mutation.
  - Creating, deleting, duplicating, rotating, emptying, changing rows, extensions and restoring beside refuse the protected databases; creating, changing, turning on, rotating and deleting refuse the protected Redis users ([ci]). Open: the same test for the limit of connections and for deleting the keys of a Redis user, and one test that goes over every route.
- [x] CSRF/origin/session/reauth/rate-limit suites pass.
  - `internal/auth` and `internal/httpapi`, also with the race detector; `TestLiveSessionExpiry` and `TestLiveAuthRateLimit` in six pairs of versions ([ci]).
- [ ] The terminal opens only with the owner password, over HTTPS through the real tunnel or an SSH port forward; a changed owner password opens it and the old one does not; it is off after a fresh install unless the owner answered yes, and `terminal off` ends an open shell.
  - A wrong password is refused and the owner password opens it, on seven systems ([systems]). Through a real tunnel it answered a program, not yet a browser ([record][live]). A changed password, off by default, refused without HTTPS, and the end of an open shell: tests with a shell that is imitated ([ci]). Open: these on an installed server, a port forward through SSH, and a browser behind Access.
- [ ] PostgreSQL answers other computers only after the owner opened it, only from the listed addresses and only with TLS; after closing, an outside probe finds 5432 and 6432 closed.
  - Closed at first; once opened, the computer in the list gets in over TLS on 5432 and 6432, and without TLS it is refused, on seven systems ([systems]) and on rented servers. A computer that is not in the list gets no answer where a firewall is on, and a refusal of PostgreSQL where none is. After closing, 5432 is silent, and where a firewall is on a scan from outside finds SSH only ([record][live]). Open: asking 6432 after closing from the computer that was in the list, or on a server without a firewall.
- [ ] An API key works through the real domain with a Cloudflare service token and is refused without one; a key that only reads changes nothing; deleting it ends an assistant that is connected.
  - Open: no API key was used over a real domain yet. Over one, a request without a sign-in or a service token is sent to the sign-in of Access ([record][live]). That a key without a right is refused, and that a deleted key ends the assistant, is shown by tests (`api_keys_routes_test.go`, `mcp_test.go`, [ci]).
- [ ] Logs show every installed source and no secret planted in the PostgreSQL, Redis, tunnel and application logs.
  - All 16 logs can be read on seven systems, where the log of the firewall was empty on AlmaLinux ([systems]), and secrets are blanked in about 100 shapes (`internal/hostlogs/redact_test.go`, [ci]). Open: secrets planted in the real logs of an installed server and read through the console.
- [ ] Dependency, secret, and vulnerability checks pass or have approved exceptions; the missing SBOM is recorded as one.
  - `govulncheck`, `bun audit` for the shipped packages (high and critical only) and `gitleaks` over 2,418 commits find nothing ([ci]). Open: the list of parts (SBOM) and the check of licenses that NFR-007 asks for do not exist, and nobody has approved that.

## Data and recovery

- [ ] Legacy Fernet fixture and copied-record tests pass without source mutation.
  - What Python's `cryptography` 49.0.0 wrote is read (`internal/secrets/fernet_test.go`, [ci]). Open: a copied table of an old vault, and a comparison that the source did not change.
- [ ] Current PostgreSQL/Redis/SQLite backup manifest and off-host copy verified.
  - Backups of all three are made, tested and brought back on seven systems ([systems]); there the copy goes to another account of the same machine. Two rented servers were built from a copy on another computer and three from the file (1.6.1). S3 and SFTP: [ci], job `copies`. Open: the newest backup and copy of the server in question, on the day.
- [ ] Isolated restore completed and report approved.
  - Every backup is restored for a test on seven systems ([systems]), and five rented servers were built from one (1.6.1). Open: somebody reads a report and signs.
- [ ] Cross-store credential-rotation failure recovery tested.
  - A vault that fails is tested with a stand-in (`internal/postgresadmin/rotate_test.go`), a lost answer of `ALTER ROLE` with a real PostgreSQL (`TestLiveLostReplies`, [ci]). Open: rotating once more after the failure, Redis without the vault, and a program that ends between the two writes. From reading the code, the console would then show the old password of a PostgreSQL role without a warning.

## Deployment

- [ ] The [rehearsal](TESTING.md#rehearsal-of-a-system) passed on every system of [COMPATIBILITY.md](COMPATIBILITY.md#operating-systems), also on the virtual machines of `systems.yml`, on AlmaLinux with SELinux enforcing.
  - All seven systems, with SELinux enforcing on both AlmaLinux: 472 to 491 checks each, none failed ([systems]). Open: steps 2 and 4 of the rehearsal, a second installation that is refused and an update to a program that does not start, are not in that run.
- [ ] Updates, clean-up and restarts from the console do what they showed before, and nothing else.
  - Updates bring the versions that were shown (six systems; the seventh had none), and PostgreSQL and the whole server restart, on seven systems ([systems]). Clean-up and the restarts of PgBouncer, Redis and Redgres ran by hand on three systems before 1.3.0. Open: these with the current version, a restart of the tunnel, and a comparison that nothing else changed.
- [ ] Extensions from the console (PG-015): installing brings what was shown and restarts nothing, on and off change the chosen project database only, a database with an older version gets the installed one and keeps its data, `pg_stat_statements` restarts PostgreSQL once, they come back with a backup and on a new server, and the uninstaller takes their packages on a server with a complete record.
  - On seven systems: installing brings the packages that were shown and PostgreSQL runs on, an old version is moved up and its rows stay, `pg_stat_statements` comes with its restart, pgvector and `pg_trgm` come back with a backup and on a new server, and the uninstall leaves no package ([systems]). PostGIS ran on six of them; AlmaLinux 9 has no package of it in its normal sources. Open: that no other service restarts, and that a second project database stays as it was for each extension.
- [ ] Existing-postgres installer mode rehearsed, once it exists as a live install.
  - Does not apply yet: the installer refuses a server with a PostgreSQL of its own. Only the dry run exists.
- [ ] Selected and detected PostgreSQL/Redis/PgBouncer versions match the release compatibility matrix and exact artifacts/digests are recorded.
  - PostgreSQL and Redis match on seven systems ([systems]), and the images of Redis are fixed by digest (`TestPinsAreTheSameEverywhere`). Open: PgBouncer is the newest package, neither fixed nor compared, and no run writes down the exact packages that were installed.
- [ ] PostgreSQL and PgBouncer existing/fresh modes pass independently; existing PostgreSQL preserve mode proves zero unapproved package/config/restart/extension changes.
  - New ones together on seven systems ([systems]). Open: PostgreSQL without PgBouncer was never installed for real, and taking over an existing one is not built.
- [ ] Every claimed optional PostgreSQL capability has exact package/extension versions, named-database scope, preload/restart result and restore evidence; unrequested databases and `template1` are unchanged.
  - One database with all 27 extensions went through a backup and back on PostgreSQL 17, 18 and 19, by hand; pgvector, PostGIS, `pg_trgm`, `citext` and `pg_stat_statements` ran on whole servers ([systems]). Open: a list with the exact version of each, a run on GitHub that repeats the tests made by hand, the comparison of `template1` for more than one, and a kept log of h3, ip4r and HypoPG being turned on by the console.
- [ ] The release matrix of PostgreSQL 17/18/19 and Redis 8.2/8.8/8.12 ([COMPATIBILITY.md](COMPATIBILITY.md) section 6) and required PgBouncer checks pass.
  - The six pairs pass ([ci], [release]). PgBouncer, TLS, backup and restore ran on whole servers with PostgreSQL 18 and Redis 8.2, and with 19 and 8.12 ([systems]). Open: PostgreSQL 17 and Redis 8.8 on a whole server, and PgBouncer and TLS in each of the six.
- [ ] Second-run idempotency and interrupted-run recovery pass.
  - A second upgrade ended at once and without an error, on three systems each, with the published [1.6.1][visitor161] and [1.6.2][visitor162]; no files were compared. A second installation that changed nothing and a stopped one that went on were seen by hand before 1.3.0; for the current version both are tested with stand-ins ([ci], jobs `installer`). Open: both on whole servers with the current version, with a comparison of the files.
- [x] Application update and schema-compatible rollback pass.
  - From the published 1.5.1 to the commit of 1.6.0, back and forward again on seven systems, with the data checked each time ([run 52315277377](https://github.com/SSujitX/redgres/actions/runs/52315277377)), although 1.6.0 adds tables; from the published 1.6.0 to a candidate of 1.6.1, back and forward again on seven rented servers. For 1.6.2 the way back was tried between two builds of the same commit ([systems]), not to 1.6.1. No release since 1.0.0 changed the numbered migrations.
- [ ] DNS, TLS, renewal hooks, tunnel routes, Access policies, listeners, and firewall observed live.
  - Listeners and firewall ([record][live]), and a real domain with its tunnel, Access and a certificate that another computer checked with `verify-full` ([TRACEABILITY.md](TRACEABILITY.md), 1.6.1). Open: a renewal by the real Let's Encrypt; so far only a test server renewed one.
- [ ] Monitoring/alert ownership and incident contacts configured.
  - For the owner of a server: set up a way under **Settings**, send the test message, and write down who gets it. That the alerts work is shown on seven systems ([systems]).

## Cutover and retirement

- [ ] Change window and rollback owner approved.
  - Only for the move from the two older consoles ([MIGRATION.md](MIGRATION.md), phase 7). Not planned yet.
- [ ] Canary and observation window completed.
  - Only for that move (phase 8): at least 14 days with one backup and restore, one rotation, and new databases and Redis users. Not started.
- [ ] Legacy fallbacks tested during observation.
  - Only for that move. Not started.
- [ ] No unresolved critical/high defects.
  - No critical one is known. One high one is: a program on the server that takes the port of Redis while Redis is down gets the password of its user `default` ([SECURITY.md](SECURITY.md)). To be rated, see above: the pooled URL with older PHP and with lib/pq, the port of Redis Insight without a password, and the old password that the console may show after a rotation that was cut off.
- [ ] Legacy retirement plan preserves source/history and handles runtime secrets/artifacts safely.
  - The plan is phase 8 of [MIGRATION.md](MIGRATION.md), and the PostgreSQL console is in a Git repository. Open: the Redis console is in none, and no document says what happens to each file and secret of the two.

Approvals:

| Role | Name | Date | Evidence |
|---|---|---|---|
| Product owner | TODO | TODO | TODO |
| Security reviewer | TODO | TODO | TODO |
| Operations owner | TODO | TODO | TODO |
| Release owner | TODO | TODO | TODO |

[ci]: https://github.com/SSujitX/redgres/actions/runs/52634565114
[systems]: https://github.com/SSujitX/redgres/actions/runs/52634437593
[release]: https://github.com/SSujitX/redgres/actions/runs/52641636201
[visitor161]: https://github.com/SSujitX/redgres/actions/runs/52619806209
[visitor162]: https://github.com/SSujitX/redgres/actions/runs/52642802468
[live]: evidence/1.6.1-live-servers.md
