# Production acceptance checklist

This is a sign-off record, not a substitute for automated evidence. Every checked item must link to a report, CI run, commit, manifest, or operator record.

## Product parity

- [ ] Source baselines/provenance pinned.
- [ ] AUTH, PLAT, PG, REDIS, OPS, and NFR rows in `TRACEABILITY.md` have implementation/test evidence.
- [ ] PostgreSQL direct/pooled URL and project-role behavior accepted.
- [ ] Redis preset workloads and ACL isolation accepted.
- [ ] pgAdmin and RedisInsight remain correctly separated expert tools.
- [ ] Login and authenticated shell pass the responsive/zoom viewport matrix, keyboard/focus checks, and independent UI review.
- [ ] Global search groups service context correctly and exposes no credentials, protected data, or direct destructive actions.

## Security

- [ ] External scan sees only approved public ports.
- [ ] UI origins bind loopback only and require Cloudflare Access plus Redgres auth.
- [ ] The [setup address](DOMAIN_AND_NETWORK.md#the-setup-address) answers the owner's address only, and still does after more than 30 minutes and a restart. The first sign-in over the domain closes it, the firewall rule for 8989 is gone, and no restart opens it again.
- [ ] Credential responses are POST/no-store and absent from browser persistence/logs/audit/SQLite.
- [ ] Protected PostgreSQL and Redis resources reject every mutation.
- [ ] CSRF/origin/session/reauth/rate-limit suites pass.
- [ ] The terminal opens only with the owner password, over HTTPS through the real tunnel or an SSH port forward; a changed owner password opens it and the old one does not; it is off after a fresh install unless the owner answered yes, and `terminal off` ends an open shell.
- [ ] PostgreSQL answers other computers only after the owner opened it, only from the listed addresses and only with TLS; after closing, an outside probe finds 5432 and 6432 closed.
- [ ] An API key works through the real domain with a Cloudflare service token and is refused without one; a key that only reads changes nothing; deleting it ends an assistant that is connected.
- [ ] Logs show every installed source and no secret planted in the PostgreSQL, Redis, tunnel and application logs.
- [ ] Dependency, secret, and vulnerability checks pass or have approved exceptions; the missing SBOM is recorded as one.

## Data and recovery

- [ ] Legacy Fernet fixture and copied-record tests pass without source mutation.
- [ ] Current PostgreSQL/Redis/SQLite backup manifest and off-host copy verified.
- [ ] Isolated restore completed and report approved.
- [ ] Cross-store credential-rotation failure recovery tested.

## Deployment

- [ ] The [rehearsal](TESTING.md#rehearsal-of-a-system) passed on every system of [COMPATIBILITY.md](COMPATIBILITY.md#operating-systems), also on the virtual machines of `systems.yml`, on AlmaLinux with SELinux enforcing.
- [ ] Updates, clean-up and restarts from the console do what they showed before, and nothing else.
- [ ] Extensions from the console (PG-015): installing brings what was shown and restarts nothing, on and off change the chosen project database only, a database with an older version gets the installed one and keeps its data, `pg_stat_statements` restarts PostgreSQL once, they come back with a backup and on a new server, and the uninstaller takes their packages on a server with a complete record.
- [ ] Existing-postgres installer mode rehearsed, once it exists as a live install.
- [ ] Selected and detected PostgreSQL/Redis/PgBouncer versions match the release compatibility matrix and exact artifacts/digests are recorded.
- [ ] PostgreSQL and PgBouncer existing/fresh modes pass independently; existing PostgreSQL preserve mode proves zero unapproved package/config/restart/extension changes.
- [ ] Every claimed optional PostgreSQL capability has exact package/extension versions, named-database scope, preload/restart result and restore evidence; unrequested databases and `template1` are unchanged.
- [ ] The release matrix of PostgreSQL 17/18/19 and Redis 8.2/8.8/8.12 ([COMPATIBILITY.md](COMPATIBILITY.md) section 6) and required PgBouncer checks pass.
- [ ] Second-run idempotency and interrupted-run recovery pass.
- [ ] Application update and schema-compatible rollback pass.
- [ ] DNS, TLS, renewal hooks, tunnel routes, Access policies, listeners, and firewall observed live.
- [ ] Monitoring/alert ownership and incident contacts configured.

## Cutover and retirement

- [ ] Change window and rollback owner approved.
- [ ] Canary and observation window completed.
- [ ] Legacy fallbacks tested during observation.
- [ ] No unresolved critical/high defects.
- [ ] Legacy retirement plan preserves source/history and handles runtime secrets/artifacts safely.

Approvals:

| Role | Name | Date | Evidence |
|---|---|---|---|
| Product owner | TODO | TODO | TODO |
| Security reviewer | TODO | TODO | TODO |
| Operations owner | TODO | TODO | TODO |
| Release owner | TODO | TODO | TODO |
