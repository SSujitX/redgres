# Operations runbook

This runbook defines operator intent. Exact commands must be generated/validated by deployment automation and checked against the live host; never assume service names, paths, or ports without inventory.

## Daily automated checks

- Redgres, PostgreSQL, PgBouncer, Redis, cloudflared service health (`cloudflared-redgres.service` — see [CLOUDFLARED.md](CLOUDFLARED.md)).
- Loopback/public listener conformance.
- Backup result (`redgres backup status`, see below) and disk capacity.
- Certificate remaining lifetime.
- PostgreSQL connection saturation and storage growth.
- Redis memory, eviction, persistence errors, fragmentation, and rejected connections.
- Failed Redgres logins and destructive/credential audit events.

## Domain wizard bootstrap (OPS-009 Partial)

- First-run console may listen on `:8989` until the operator completes Domain & Network steps ([ADR-012](decisions/ADR-012-ui-bootstrap.md)).
- **Close the setup address** is operator attestation only; Redgres does not HTTP-probe the console hostname.
- On confirm, Redgres closes bootstrap gracefully and asks the root helper (`redgres-bootstrap-ufw-remove.path`) to remove every firewall rule for port 8989. If that fails the API returns `bootstrap_ufw_removed: false` and `/var/lib/redgres/bootstrap-ufw-remove.failed` exists: read `journalctl -u redgres-bootstrap-ufw-remove.service`, then run `sudo /usr/libexec/redgres/bootstrap-ufw-remove.sh`.
- db/rs certificate flow: apply saves deployment state before queueing. The root helper snapshots the DNS token into `/var/lib/redgres-tls`, reuses an exact valid lineage before ACME, enforces host-bound cooldown, validates cert↔key, and transactionally updates only `/etc/redgres/tls-targets`. Reload failure or served-leaf mismatch restores every cert/config copy. `/etc/redgres/tls-lineage` gates renewals; unrelated certificates are ignored. Disconnect waits for root cleanup acknowledgement, deletes the renewal token snapshot, and preserves lineage/cooldown for reconnect. Redis public TLS enablement is not part of this Partial (`rs` is `certificate_prepared`; loopback `6380` stays plaintext).
- Domain & Network shows the steps of the current operation, without secrets. Apply/TLS/disconnect also write durable `started` then terminal `success`/`failure` audit events before/after side effects. Server logs: `journalctl --namespace=+redgres -u redgres --no-pager` for the app, `journalctl -u redgres-tls-issue.service --no-pager` for the privileged helper, and `/var/log/letsencrypt/letsencrypt.log` for Certbot. Redact before sharing; raw diagnostics are never returned to the browser.

## Weekly operator checks

- Review failed audit events and unexpected source IPs.
- Verify Cloudflare Access membership and tunnel health.
- Test direct and pooled PostgreSQL using a non-production test role.
- Test Redis TLS and a scoped test ACL user, including denied commands/key prefixes.
- Confirm package/container/release vulnerability status.
- Review disk/inode growth and backup retention.

## Monthly/quarterly

- Follow the restore runbook in [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md) section 8 on an isolated host, starting from the off-host copy.
- Rotate/validate selected operational credentials according to policy.
- Review protected database/role/user lists.
- Rehearse application release rollback.
- Review operator access, SSH keys, Cloudflare tokens, and off-host backup access.
- Capacity-plan using actual PostgreSQL/Redis metrics.

## Backups

Full-stack hosts back up once a day (`redgres-backup.timer`). What a set holds, its limits and the restore runbook are in [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md).

```bash
/opt/redgres/current/redgres backup status          # last run, set, restore test, off-host copy, databases without a good backup
systemctl list-timers redgres-backup.timer          # next run
systemctl start redgres-backup.service              # run now; waits and fails when the backup fails
journalctl -u redgres-backup.service --no-pager     # steps and the reason for a failure
systemctl stop redgres-backup.service               # cancel; earlier sets stay as they are
```

The settings are `REDGRES_BACKUP_*` in `/etc/redgres/redgres.env` ([CONFIGURATION.md](CONFIGURATION.md)). The next run reads changes by itself; restart `redgres` so that the console sees them too.

| Failure code | Meaning and first step |
|---|---|
| `not_supported` | PostgreSQL or the `redgres-redis` container is not on this host, or `REDGRES_POSTGRES_PORT` is not the port of the installed cluster. The log says which. Back up a remote service there. |
| `disk_full` | Too little space for the set or the restore test. The log names the place and the amount. Free space or lower `REDGRES_BACKUP_KEEP`. A restore test that would fill the disk is stopped; the set is then marked as failed. |
| `postgres_unavailable`, `redis_unavailable` | The service did not answer. Check it, then run again. |
| `postgres_backup_failed`, `redis_backup_failed`, `sqlite_backup_failed` | A tool failed; the log names the step and database. Tool messages are withheld because they can quote data. Run the same tool by hand as `postgres` to see them. `postgres_backup_failed` with names under **WITHOUT A GOOD BACKUP** in `redgres backup status` concerns only these databases; all others are in the new set. Accepts no connections: `ALTER DATABASE … ALLOW_CONNECTIONS true`. An interrupted `DROP DATABASE`: drop it again. A failed dump: look for a session that holds a lock on a table for long, and for a database with many thousands of tables, which needs a larger `max_locks_per_transaction`. |
| `storage_failed` | The catalog directory is missing rights or has the wrong owner. It must belong to `redgres` with mode 0700. |
| `restore_test_failed` | A part of the new set could not be restored. When `redgres backup status` names databases, only those failed: the set is current and good for all others, and their last good dump stays on this server. Without names the whole test failed: the set is kept and marked as failed, `current.json` still names the previous set, and the new one is not to be trusted until the reason is known. A common reason is a function in a `CHECK` or an index that names a table without its schema: a restore sets an empty `search_path`. Give the function its own with `ALTER FUNCTION … SET search_path`. If the log says that the OS user `redgres-restore` does not exist, install the backup units again. If it says that memory is short, Redis needs as much free memory as it uses. |
| `off_host_failed` | The local set is good, the copy is not proven. The command must be in `/etc/redgres-offhost`. Check the command and its own log. |
| `retention_failed` | The set is good, old sets could not be removed. Watch disk space. |
| `cancelled`, `timed_out`, `interrupted` | The run was stopped, reached its limit, or ended with the host. Run again. |

## Disk space

| What | Where | Kept | Change it |
|---|---|---|---|
| Logs of the server | systemd journal, `/var/log/syslog`, `auth.log`, `kern.log`; on AlmaLinux `messages`, `secure`, `cron`, `maillog` | with the next two rows together 1 GB | console, **Settings**: 256 MB to 5 GB |
| Log of Redgres itself | its own journal, `journalctl --namespace=+redgres -u redgres` | 32 MB of that limit | not adjustable |
| Logs of PostgreSQL and PgBouncer | `/var/log/postgresql` | a quarter of that limit | same setting |
| Logs of the containers | Docker, `docker logs redgres-redis` | 30 MB for each container | not adjustable |
| Audit log | `/var/lib/redgres/redgres.db` | 365 days, at most 100,000 events | console, **Settings**: 30 to 365 days |
| Backups | `/var/lib/redgres/backups` | the newest `REDGRES_BACKUP_KEEP` sets | `/etc/redgres/redgres.env` |
| Releases | `/opt/redgres/releases` | the running one and two before it | not adjustable |

`redgres-logs-tidy.timer` shortens the logs every hour, oldest entries first, and a new limit works at once. Between two runs they can be larger. While `logrotate` works, the files are left for the next run.

```bash
systemctl list-timers redgres-logs-tidy.timer                # next run
systemctl start redgres-logs-tidy.service                    # run now
journalctl -u redgres-logs-tidy.service -n 20 --no-pager     # what it did
systemctl disable --now redgres-logs-tidy.timer redgres-logs-tidy.path   # turn it off; updates respect that
```

An update from a version without the limit for containers does not restart Redis. It prints the command that does, and repeats that at each update until it was run.

### The disk is full

PostgreSQL stops when it cannot write, and Redis refuses writes when it cannot save. Find what takes the space, as root:

```bash
df -h                                                        # which disk
du -xh --max-depth=3 /var /opt 2>/dev/null | sort -h | tail -n 15
journalctl --namespace=+redgres --disk-usage
docker system df
```

Then free some of it:

```bash
systemctl start redgres-logs-tidy.service                    # logs down to the limit
journalctl --vacuum-size=100M                                # the journal further, once
apt-get clean                                                # downloaded packages; AlmaLinux: dnf clean packages
```

If the backups are the largest part, make sure that they are also off this server, then lower `REDGRES_BACKUP_KEEP`; the next backup removes the older sets ([BACKUP_RECOVERY.md](BACKUP_RECOVERY.md)). If it is a database, delete data there or enlarge the disk. Never delete files in `/var/lib/postgresql` (AlmaLinux: `/var/lib/pgsql`), also not in `pg_wal`, nor in `/var/lib/redgres/redis`: that destroys the database. Afterwards check the services:

```bash
systemctl restart redgres
pg_lsclusters                                                # AlmaLinux: systemctl status 'postgresql-*'
docker ps --filter name=redgres-
```

## Release/update procedure

1. Read release notes and schema compatibility.
2. Run `systemctl start redgres-backup.service` and check that it succeeded.
3. Run preflight and configuration diff.
4. Install immutable release and verify checksum/signature.
5. Run migrations and local health on staging/new port.
6. Run integration smoke tests.
7. Switch `current`/route according to migration state.
8. Monitor logs/audit/latency/errors through observation window.
9. Nothing to clean up: the update keeps the running release and the two before it.

An update or rollback does not fail because of a line in `/etc/redgres/redgres.env`. Of a setting that stands there twice, the last counts. Zero bytes, lines above 8 KB and everything after 256 KB are removed before the other steps, and the installer says so. If Redgres then does not answer, the installer tries the settings it ran with after the last update (`/opt/redgres/.last-settings`), or, on a full installation without that copy, those of the installer. An active domain stays. What did not work is in `/etc/redgres/redgres.env.refused`: compare the two files, add what you miss, restart `redgres`, and delete it. If nothing helps, the settings are left as they were and the former release comes back.

It does not fail either because a trigger or a timer does not start: one line in the output names the unit and the file it watches. While Redgres is stopped, a link or a folder in the place of a request file in `/var/lib/redgres` is removed; a folder with something in it stays beside it as `NAME.not-a-file.*`. Look at it, then delete it. Only Redgres itself has to run at the end.

PostgreSQL/PgBouncer/extension packages are not part of an ordinary Redgres application update. Apply those only through a separately approved plan from [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md), with exact package and extension release notes, database backups, preload/config diff, capacity review, maintenance window and restore evidence.

## Updates and restarts of the server

The page **Updates and clean-up** of the console installs the updates of the system, removes what nothing needs any more, restarts one service or the whole server, and installs a new release of Redgres. The root job `redgres-care` does the work ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)). It looks once a day, and it changes nothing that nobody asked for.

- **An update installs exactly the versions of the list.** When the package servers offer something else by then, nothing is changed and the page shows the new list. Changed settings files are kept as they are.
- **What restarts PostgreSQL, PgBouncer or Redis is a choice of its own.** Those packages come last, so the databases are down for their installation only. When the packages do not restart their service themselves (`/usr/sbin/policy-rc.d`), the job does. Not offered here: a new major version of PostgreSQL, packages that are held (`apt-mark hold`, on AlmaLinux `dnf versionlock`), updates that would remove other packages, and updates that the system still rolls out in steps.
- **Free up space** on **Live stats** does the same clean-up and can also give back the memory that holds copies of files. Nothing is lost by that, but databases read from the disk until the copies are back, so do not make a habit of it; a second time within ten minutes is refused. Memory that programs use is not freed this way.
- **No service is restarted because of a library.** The page names the services that still run the old version, and whether the server itself needs a restart.
- **A restart of the server is refused in the first ten minutes after its start**, while packages are being installed, and while Redgres is being updated.

```bash
systemctl list-timers redgres-care.timer                     # next look
journalctl -u redgres-care.service -n 30 --no-pager          # what it did
cat /var/lib/redgres-care/run.log                            # what apt, dnf, docker or upgrade.sh said during the last action
cat /var/lib/redgres-care/state.json                         # what the last look found
systemctl disable --now redgres-care.path redgres-care.timer redgres-care.service   # turn it off; updates respect that
```

When an action failed:

| The page says | Look at |
|---|---|
| Another program installs packages | `unattended-upgrades` or `dnf-automatic` is usually done after some minutes: `ps -ef \| grep -E 'apt\|dpkg\|dnf'` |
| The package servers do not answer | `apt-get update`; a dead address in `/etc/apt/sources.list.d/` that is not of the system or of PostgreSQL does not stop an update. AlmaLinux: `dnf makecache --refresh` and `/etc/yum.repos.d/` |
| Installing failed | the end of `run.log`; then `dpkg --audit`. An installation that was cut short appears in the list again, and the next update finishes it. AlmaLinux: `dnf check`; if it names packages that are there twice, `dnf history redo last` finishes the installation |
| A service did not come back | `systemctl --failed`, then `journalctl -u UNIT -n 50` |

On a system without `apt` or `dnf` the page can look, restart and upgrade Redgres, but it neither installs updates nor cleans up.

## PostgreSQL capability change

1. Run the read-only `postgres-plan` command and confirm cluster/system identity did not change.
2. Review exact package source/version, named databases, extension owner/schema/version, preload merge, restart requirement, capacity and backup evidence.
3. Reject plans that mention unrequested databases, `template1`, arbitrary packages/SQL, extension upgrades/drops or an implicit PostgreSQL major upgrade.
4. If restart is required, approve a maintenance window and PgBouncer drain/pause; do not rely on application rollback to undo it.
5. Apply with the reviewed plan digest, verify direct PostgreSQL first, then PgBouncer and representative pooled clients.
6. Verify every named database and capability smoke query, capture the redacted report and rerun the plan to prove convergence.

Running pg_repack, creating TimescaleDB hypertables/jobs, configuring pg_partman/pg_cron jobs, or broadening pgAudit classes are separate operational/database changes after installation; package/extension availability does not authorize those actions.

A failed `upgrade.sh` or `deploy/install.sh update` restores the previous release; fix the cause and run the same command again. When the version is already installed nothing changes; `--repair` reinstalls it.

## Redis users after a restart

Hosts installed before Redis users were kept in a file lose every ACL user when Redis or the server restarts. An update prints a notice on such hosts. Run once, in a quiet moment (Redis restarts for a few seconds and the console is stopped meanwhile):

```bash
sudo /opt/redgres/releases/VERSION/installer/install.sh redis-acl-persist
```

It verifies every user before and after, and puts the old configuration and users back if anything fails. Running it again changes nothing.

## Application rollback

1. Confirm failure is application/configuration related, not data corruption or external dependency failure.
2. Verify in the release notes that the prior release supports the current SQLite schema; the rollback command does not check it. Use the installer of the newest release you have, not that of the older one: only the newest knows how `/var/lib/redgres` has to look for each release. With an older one the older release does not start, and the newer one is put back.
3. Switch `current` to exact prior release, restore compatible config if required, restart.
4. Verify login, PostgreSQL read-only status, Redis read-only status, and audit.
5. Do not reverse credentials, PostgreSQL/Redis state, or schema automatically.
6. Record incident and rollback evidence.

## Certificate incident

- Confirm affected hostname/service and actual served chain.
- If expired/missing, keep raw endpoint restricted; renew via DNS-01 using least-privilege token.
- Validate name, dates, permissions, and service config before reload.
- Test with hostname verification from an external client.
- Rotate private key/token if exposure is suspected.

## Credential incidents

### Redgres owner

Reset only through local root/CLI workflow, revoke all sessions, review login/audit/tunnel logs, and rotate downstream administrator secrets if control-plane access may have occurred.

### Terminal of the console

`redgres terminal off` on the server ends the open shell and turns the terminal off. When the helper does not answer, it stops the service `redgres-terminal`, and if that fails too it says so instead of reporting success; `redgres terminal on` asks for the owner password and turns it on again.

The terminal opens with the owner password. If someone else may know it, or a session was exposed, first run `terminal off`, then set a new owner password with `redgres create-owner --replace`, and only then turn the terminal on again. Then read `journalctl -u redgres-terminal`: openings, refusals and ends stand there with the client address. That is the journal of the system, where the web process cannot write.

If the terminal refuses the new owner password after a change or after a restore of the control state, it still has the older one: run `sudo /opt/redgres/current/redgres terminal on` and type the present password. To take the terminal off the server for good, also run `systemctl disable --now redgres-terminal.socket`; updates respect that.

### API key

Delete the key under **API and MCP** in the console; it stops working at once. If the console cannot be reached or several keys may be known, set a new owner password on the server with `redgres create-owner --replace`: that ends every key and every session. Then read the audit log for the actor `key NAME`: it holds each change, each password shown, and the first use from each address, for at most 20 addresses a day. The action `apikey.many_addresses` means that there were more. What a key only read is not listed. Rotate the passwords of databases and Redis users that it showed or made. If the key went through Cloudflare Access, delete its service token there as well.

### PostgreSQL project

Identify all consumers, rotate through guarded workflow, update secret stores/deployments, verify direct+pooled clients, revoke old connections as policy allows, review audit/database logs.

### PostgreSQL administrator/vault secret

Contain Redgres service, preserve encrypted vault and evidence, rotate admin credential with least privilege, update protected file, verify. If legacy vault secret is exposed, plan versioned vault re-encryption; changing it alone makes old records unreadable.

### Redis project/admin

Project: rotate user, update consumers, verify old password rejected and prefix/command restrictions remain. Admin: stop/contain Redgres, create/verify replacement admin ACL safely, update protected file, revoke old admin, test all ACL operations.

### Cloudflare tokens

Revoke/rotate in Cloudflare, update only the matching secret file/service, verify tunnel or Certbot independently, inspect account audit logs. Tunnel and DNS tokens are separate blast radii.

## PostgreSQL for other computers

The owner opens and closes it in the console, under **Settings**, PostgreSQL. The root job `redgres-access` does the work and restarts PostgreSQL and PgBouncer when it opens or closes; a change of the addresses alone restarts nothing and ends the connections of those that are no longer listed. That takes up to a minute when one of them has connected and not logged in yet. What it did stands in `journalctl -u redgres-access`, what is in force in `/var/lib/redgres-access/postgres.result`.

**Close it over SSH**, also when the console does not answer:

```bash
sudo /opt/redgres/current/redgres access close
```

It closes the firewall rules, PostgreSQL and PgBouncer, and prints `Closed` only after both answer on `127.0.0.1` and on no other address.

**Close it by hand**, when the application is not installed any more or an older release runs. As root, with `18` as the version of PostgreSQL. On AlmaLinux the service is `postgresql-18` instead of `postgresql@18-main`:

```bash
echo "listen_addresses = '127.0.0.1'" >/etc/postgresql/18/main/conf.d/redgres-listen.conf
sed -i -e 's/^listen_addr = .*/listen_addr = 127.0.0.1/' -e 's/^auth_type = .*/auth_type = scram-sha-256/' -e '/^auth_hba_file = /d' /etc/pgbouncer/pgbouncer.ini
systemctl restart postgresql@18-main pgbouncer
sed -i '/^# BEGIN redgres-access/,/^# END redgres-access/d' /etc/postgresql/18/main/pg_hba.conf
rm -f /etc/pgbouncer/redgres-hba.conf
systemctl reload postgresql@18-main
ss -Hlnt | grep -E ':(5432|6432) '    # only 127.0.0.1
ufw status numbered                   # delete the rules with the comment redgres-database
```

On AlmaLinux the last step is this, for the rules of Redgres in firewalld. Without `--permanent` it changes what is in force, with it what holds after the next start, so run it both ways, for each zone that `firewall-cmd --get-active-zones` names:

```bash
for list in "" --permanent; do
  firewall-cmd $list --zone=public --list-rich-rules | grep '^rule priority="15432" ' |
    while read -r rule; do firewall-cmd $list --zone=public --remove-rich-rule="$rule"; done
done
```

Then run `systemctl start redgres-access` if the job is installed, so that the console shows it.

**When opening fails**, everything is as it was before. **When closing fails**, nothing opens again: what could be closed is closed, and the console says what still lets others in. Close it again, there or with the command above. What a failed closing left behind without letting anybody in, such as a rule of the firewall, the next hourly run removes.

With a **full disk** neither the settings nor the answer can be written: a service can stay open, and the console may show an older state. Make room first ([Disk space](#disk-space)), then close it again.

The console shows one of these reasons:

| Reason | Look at |
|---|---|
| `not_managed` | Somebody changed one of the settings in [DEPLOYMENT.md](DEPLOYMENT.md#3-services-and-bindings), or Redgres did not install this PostgreSQL. The journal of `redgres-access` names the setting. |
| `postgres_failed` | `journalctl -u postgresql@18-main` (AlmaLinux: `postgresql-18`) and `/var/log/postgresql`. Often another program already uses port 5432 on one address, or `pg_hba.conf` has a line that PostgreSQL does not accept (`SELECT * FROM pg_hba_file_rules WHERE error IS NOT NULL`). |
| `pgbouncer_failed` | `journalctl -u pgbouncer` and `/var/log/postgresql/pgbouncer.log` |
| `firewall_failed` | `ufw status`, on AlmaLinux `firewall-cmd --state` and `journalctl -u firewalld`. After closing, PostgreSQL is closed all the same; only a rule stayed behind. |
| `too_late` | The job saw the request to open only after four minutes and did nothing. `systemctl status redgres-access.path` shows whether the trigger runs; `systemctl start redgres-access` starts it again. |
| `too_many_roles` | The rules name every powerful role, and they no longer fit into 1 MiB. Delete the roles that do not belong here, see [below](#when-redgres-closes-access-by-itself). |
| `internal` | `journalctl -u redgres-access`, for example a full disk |

A computer that is listed and still cannot connect is most often stopped by the firewall of the hosting provider.

Superusers and other powerful roles are refused by name, and PgBouncer knows the addresses of the server by number. `redgres-access.timer` renews both lists every hour, and so does every start of the server. After creating such a role with another tool, or after the server got another address, run `systemctl start redgres-access` to do it at once. A run that finds nothing new changes no setting and writes nothing to the log; while access is open it notes the time in `/var/lib/redgres-access/postgres.result`.

To turn all of it off: `systemctl disable --now redgres-access.timer redgres-access.path redgres-access.service`. Updates respect that. It closes nothing.

Before you open it:

- **Your own lines in `pg_hba.conf`** stand above the ones of Redgres and win. A line that lets in every address was harmless while PostgreSQL listened on this server only, and counts from then on.
- **A container on this server is another computer** for PostgreSQL, unless it uses the network of the host. List its network, for example `172.17.0.0/16`.
- **Behind NAT**, where the public address does not belong to the server itself, list that address too when programs on this server use the public URL.

### When Redgres closes access by itself

A list that cannot be renewed lets in every superuser who comes after it. When the next run could not do better either, the job closes access, and Settings, the audit log and `/var/lib/redgres-access/postgres.result` (`because`) say why:

- **`too_many_roles`**: somebody made so many roles that the rules would pass 1 MiB. With ordinary names that takes tens of thousands, with names of control characters fewer than 3,000. Nobody needs that many, so somebody who should not knows a password with `CREATEROLE`, most likely the one of `redgres_admin`. Look at the newest roles, delete them, and change that password before you open access again:

  ```sql
  SELECT oid, rolname, rolsuper, rolcreaterole FROM pg_roles ORDER BY oid DESC LIMIT 20;
  -- Every role that may create roles, from the first strange one on. One that owns something stays.
  SELECT format('DROP ROLE %I', rolname) FROM pg_roles
  WHERE rolcreaterole AND NOT rolsuper AND oid >= FIRST_OID \gexec
  ```

- **`not_managed`**: somebody changed the settings by hand, for example `listen_addresses` with `ALTER SYSTEM`, or the lines of Redgres in `pg_hba.conf`. The journal names the setting.

When the reason can pass by itself, access stays open and the job tries again every hour: PostgreSQL or PgBouncer is down, the firewall does not answer, the disk is full. After two runs that failed, the console says since when the rules are old, also when the job was killed or its timer is off. `journalctl -u redgres-access` has the error. The same goes for a line in `pg_hba.conf` that PostgreSQL does not accept, because PostgreSQL would not come back from the restart that closing needs. Correct that line first.

## Database destructive action

Before any database drop/truncate: identify owner/consumers, capture a fresh targeted backup, verify checksum/restore feasibility, record ticket/approval, confirm exact target and protection policy, execute through guarded workflow, verify post-state and dependent services. A same-host snapshot alone is insufficient.

## Common diagnostic order

1. Is the process/container running?
2. Is it listening on the intended interface/port?
3. Is local health successful?
4. Is dependency auth/TLS successful from the service identity?
5. Is firewall/security group correct?
6. Is DNS resolving as intended (tunnel vs DNS-only)?
7. Is Cloudflare route/Access correct for HTTP?
8. Are certificate name/chain/dates correct for raw services?
9. Correlate request ID with redacted logs/audit.

Avoid “fixing” by opening ports, disabling TLS/Access/ACL, using the PostgreSQL superuser, or logging full connection strings.
