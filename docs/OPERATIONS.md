# Operations runbook

What the owner does on a server that `deploy/install.sh` set up, with the commands. On an app-only host, or where PostgreSQL and Redis were there first, check names, paths and ports before you use one.

## Daily automated checks

Redgres does most of them itself, every minute, and writes to the owner ([next section](#messages-when-something-is-wrong)). What it does not look at:

- The tunnel: `cloudflared-redgres.service`, see [CLOUDFLARED.md](CLOUDFLARED.md). When it is down, the console cannot be reached from outside, but messages still go out.
- Loopback/public listener conformance.
- Redis fragmentation and rejected connections, and how fast the storage of PostgreSQL grows.
- Destructive and credential events in the audit log.

## Messages when something is wrong

[ADR-031](decisions/ADR-031-messages-when-something-is-wrong.md). The owner sets up in **Settings**, part **Alerts**, where messages go: e-mail, Telegram, Discord, Slack, ntfy or another web address, at most five. The article **Be told when something is wrong** in the documentation of the console has the steps for each.

| Check (`id`) | When it counts | Level |
|---|---|---|
| `records_down`, `postgres_down`, `pgbouncer_down`, `redis_down` | No answer three times in a row, a minute apart. With a `reason` the service runs and refuses: all connections are in use, PostgreSQL has no room for locks, it is starting or stopping, it does not let the console in, it has another version than Redgres expects, or a script keeps Redis busy. A Redis that cannot save its data does answer: that is `redis_save` | serious |
| `pgadmin_down`, `redis_insight_down` | The same, asked on the loopback address | look |
| `disk_databases`, `disk_backups`, `disk_system` | Less than 10% or less than 2 GB free; less than 5% is worse | look, serious |
| `redis_save` | The last snapshot or the last write of the append-only file failed | serious |
| `redis_full` | More than 90% of `maxmemory` with the policy `noeviction` | look |
| `connections` | 90% or more of the connections that websites can have (`max_connections` without the reserved ones); from 97% it is worse | look, serious |
| `locks` | 75% or more of the room that PostgreSQL has for the locks of all databases together; from 90% it is worse. The console names the database and the user that hold the most, the message does not. A console that has no connection when the room is gone gets none, and says `postgres_down` with the reason `locks_full` | look, serious |
| `memory` | More than 90% used in every sample of ten minutes | look |
| `console_open` | The console answers over its domain and no other sign-in is in front of it, looked at once a day, and every hour while something is wrong | serious |
| `backup` | There is none, a chosen moment is 12 hours or more ago, the last one failed, or it has no good copy of a database, Redis or the records of Redgres. Not when automatic backups are off | look |
| `backup` with `test_failed` | The last restore test failed, for a database or for Redis, and the backups after it had none. Over when a test passes. Not when the test was turned off since | look |
| `backup` with `untested` | The last one was not tested, because the server had too little room or memory | note |
| `backup_outside` | Databases that somebody made by hand are not in the file for a new server | note |
| `copy` | With a place for copies: they have failed for 45 minutes, in which the same one was tried again twice, or the newest one outside of this server is too old: a week, or a day more than the longest gap between two backups | look |
| `copy` with `none` | The same without a place for copies. A download counts as a copy | note |
| `certificate` | The one that the databases show ends in 21 days or less (sooner when it was made for less than 90) and no newer one is in use; from 3 days it is worse. Or programs refuse it now: `other`, it is not made for the domain, or `no_tls`, the connections are not encrypted | look, serious |
| `domain_token` | Cloudflare refuses the token, so the next renewal fails | look |
| `restart` | The server has needed a restart for 3 days | look |
| `updates` | There have been updates to install for 14 days, not always the same ones | look |
| `messages` | A way or the watch service failed three times in a row. Over after an hour in which messages arrived. With `settings` the file with the settings cannot be read, so nobody is told anything; Overview says it after three looks | look |
| `password_known` | Somebody typed the right password, sent a wrong code or none, and did not get in from the same address within five minutes. In sight for a day after the last time | look |
| `sign_ins_refused` | Ten refused sign-ins within an hour. Over after a day with fewer than ten an hour | look |
| `new_address` | A sign-in from an address that is not in the audit log of the last 90 days, or of the last 30 when it is kept for 30 (IPv6 by /64). Not on the first day of a server, and not when the owner turned it off | note |

A service is over after five minutes in which it answered, or after an hour when it was down before within six hours. One message at the start, one a day while it lasts, one at the end. A service that refused first and then does not answer three times in a row is told once more.

- **The whole server down** is what no message can say. Set up a watch service there too: Redgres calls its address every five minutes. healthchecks.io, Better Stack and Uptime Kuma also get the call for "something is wrong" from the moment a serious check fails until it is over, as in the messages; another service gets no call then. Give it 15 minutes of grace, because an update or a restart takes a minute or two. When PostgreSQL or Redis does not come up after a restart of the server, the console does, and tells you itself.
- **PostgreSQL or Redis does not come up:** sign in to the console all the same. **Overview** says which one and why, as far as it is known, **Logs** has the log of the service, **Updates and clean-up** restarts it, and **Backup and restore** brings Redis back from a backup. All pages that need the one that is down say that it is not there, and work again by themselves. The log of Redgres has one line when a service goes, `the console does not get into Redis`, and one when it is back.
- **Before planned work** nothing has to be done for less than three minutes. For longer, pause the check at the watch service.
- **"This way was changed" or "no more messages here":** somebody changed or removed that way in **Settings**, or turned off the messages about new addresses, and this went out with the settings from before. The message has the address it was done from. If it was not you, change the password at once, and look at **Audit**.
- **Nothing arrives:** the row of the way in **Settings** says why, and **Test** tries it again. Most often the hosting company blocks the port for mail: `nc -vz smtp.example.com 587` on the server shows it. The log has a line `alerts` when a file cannot be read or written: `journalctl --namespace redgres -u redgres`.
- **Files:** `/var/lib/redgres/secrets/alerts.json` (what was set up, with secrets) and `/var/lib/redgres/alerts-state.json` (what was told). Both are in no backup and in no file for a new server. Without the first nobody is told anything; without the second everything that is wrong now is told once more. To begin anew: `rm` the first one, then open **Settings**. No restart is needed.
- **On another monitoring system:** read `GET /api/v1/status` with an API key that has `platform.read`, and alarm when `findings` holds one with a `level` other than `note` ([API.md](API.md#authenticationplatform-endpoints)).

## First setup of the domain

- The console listens on `:8989` for the owner's address until the first sign-in over the domain closes that port. **Close it now** in the step **Close the setup address** on **Domain & Network** does the same by hand, and [DOMAIN_AND_NETWORK.md](DOMAIN_AND_NETWORK.md#the-setup-address) has the rest: when there is a time limit, and what to do when the owner's address changes. Is it still open? `ss -lntp | grep 8989`.
- When it closes, the root helper (`redgres-bootstrap-ufw-remove.path`) removes every firewall rule for port 8989 and then closes the port, which root holds. If that fails, `/var/lib/redgres/bootstrap-ufw-remove.failed` exists, and the API answers `bootstrap_ufw_removed: false` when it was closed by hand: read `journalctl -u redgres-bootstrap-ufw-remove.service`, then run `sudo /usr/libexec/redgres/bootstrap-ufw-remove.sh`.
- db/rs certificate flow: apply saves deployment state before queueing. The root helper snapshots the DNS token into `/var/lib/redgres-tls`, reuses an exact valid lineage before ACME, enforces host-bound cooldown, validates cert↔key, and transactionally updates only `/etc/redgres/tls-targets`. Reload failure or served-leaf mismatch restores every cert/config copy. `/etc/redgres/tls-lineage` gates renewals; unrelated certificates are ignored. `redgres-tls-issue.timer` starts the helper every hour: it renews what certbot's own timer has not renewed in time and copies what a service does not show yet. It also takes over a Cloudflare token that the console stored and whose request never came, and tries it. It writes what it found to `/var/lib/redgres-tls/renewal.result` (times and codes, no secret), and the page shows it. `sudo systemctl start redgres-tls-issue.service` looks at once. Disconnect waits for root cleanup acknowledgement, deletes the renewal token snapshot, and preserves lineage/cooldown for reconnect. Redis gets no public TLS in this release: `rs` stays at `certificate_prepared`, and Redis answers on `127.0.0.1:6380` only, without TLS.
- Domain & Network shows the steps of the current operation, without secrets. Apply/TLS/disconnect also write durable `started` then terminal `success`/`failure` audit events before/after side effects. Server logs: `journalctl --namespace=+redgres -u redgres --no-pager` for the app, `journalctl -u redgres-tls-issue.service --no-pager` for the privileged helper, and `/var/log/letsencrypt/letsencrypt.log` for Certbot. Redact before sharing; raw diagnostics are never returned to the browser.

## Weekly operator checks

- Review failed audit events and unexpected source IPs. When a message says that somebody has your password, that sign-ins were refused or that an address is new, this is where the addresses stand.
- Verify Cloudflare Access membership and tunnel health.
- Test direct and pooled PostgreSQL using a non-production test role.
- Test a Redis ACL user made for that, including denied commands and key prefixes.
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

Full-stack hosts back themselves up, every day at 02:30 unless the owner chose something else on the page **Backup and restore**: other days, another time, how many days are kept, or off ([ADR-027](decisions/ADR-027-the-owner-chooses-when-backups-run.md)). `redgres-backup.timer` looks every half hour whether one is due. What a set holds, its limits and the restore runbook are in [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md).

```bash
/opt/redgres/current/redgres backup status          # when they run and the next one, last run, set, restore test, off-host copy, databases without a good backup
systemctl start redgres-backup.service              # run now, also when automatic ones are off; waits and fails when the backup fails
cat /var/lib/redgres-backup/backup.json             # what it does right now, or how it ended
journalctl -u redgres-backup.service --no-pager     # steps and the reason for a failure
/opt/redgres/current/redgres backup copies          # the copies away from this server, and how the last one went
journalctl -u redgres-copies.service --no-pager     # the same in detail
systemctl stop redgres-backup.service               # cancel; earlier sets stay as they are
systemctl disable --now redgres-backup.timer        # no automatic backups, whatever the console says; updates respect that
```

`systemctl list-timers redgres-backup.timer` shows the next look, not the next backup. The line `automatic:` of `redgres backup status` has that. If you changed the timer with a file of your own, `systemctl revert redgres-backup.timer` removes it; choose the days and the time on the page instead. When the status says that the choice cannot be read, `/var/lib/redgres/backup-schedule.json` is damaged: backups run every day at 02:30 and nothing is deleted because of its age, until you save a choice on the page.

The page **Backup and restore** of the console asks for a backup or a restore, and root jobs do the work ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md)): `redgres-backup.path` and `redgres-restore.path` start them. `redgres-restore.service` also starts with the server and finishes or takes back a restore that was cut off.

```bash
journalctl -u redgres-restore.service -n 50 --no-pager   # what the last restore did
cat /var/lib/redgres-backup/restore.json                 # the same for programs; without "ended_at" it is not done
systemctl start redgres-restore.service                  # finish or take back a restore that was cut off
systemctl disable --now redgres-backup.path redgres-restore.path   # the console cannot start one any more; updates respect that
```

While a restore runs, nothing installs, updates or restarts anything here: `upgrade.sh`, a rollback and the page **Updates and clean-up** say that a restore is running and change nothing. Wait until it is done, or end it on the page **Backup and restore**.

The other settings are `REDGRES_BACKUP_*` in `/etc/redgres/redgres.env` ([CONFIGURATION.md](CONFIGURATION.md)). The next run reads changes by itself; restart `redgres` so that the console sees them too.

| Failure code | Meaning and first step |
|---|---|
| `not_supported` | PostgreSQL or the `redgres-redis` container is not on this host, or `REDGRES_POSTGRES_PORT` is not the port of the installed cluster. The log says which. Back up a remote service there. |
| `disk_full` | Too little space for the set or the restore test. The log names the place and the amount. Free space, or keep fewer days on the page **Backup and restore**; the two newest backups always stay. A backup that would fill the disk is stopped as well, while 256 MiB are free: what did fit is a set, and the page names the rest. A restore test that would fill the disk is stopped; the set is then marked as failed. |
| `postgres_unavailable`, `redis_unavailable` | The service did not answer. Check it, then run again. |
| `postgres_backup_failed`, `redis_backup_failed`, `sqlite_backup_failed` | A tool failed; the log names the step and database. Tool messages are withheld because they can quote data. Run the same tool by hand as `postgres` to see them. `postgres_backup_failed` with names under **WITHOUT A GOOD BACKUP** in `redgres backup status` concerns only these databases; all others are in the new set. Accepts no connections: `ALTER DATABASE … ALLOW_CONNECTIONS true`. An interrupted `DROP DATABASE`: drop it again. A failed dump: look for a session that holds a lock on a table for long, and for a database with many thousands of tables, which needs a larger `max_locks_per_transaction`. |
| `storage_failed` | The catalog directory is missing rights or has the wrong owner. It must belong to `redgres` with mode 0700. |
| `restore_test_failed` | A part of the new set could not be restored. When `redgres backup status` names databases, only those failed: the set is current and good for all others, and their last good dump stays on this server. Without names the whole test failed: the set is kept and marked as failed, `current.json` still names the previous set, and the new one is not to be trusted until the reason is known. A common reason is a function in a `CHECK` or an index that names a table without its schema: a restore sets an empty `search_path`. Give the function its own with `ALTER FUNCTION … SET search_path`. If the log says that the OS user `redgres-restore` does not exist, install the backup units again. If it says that memory is short, Redis needs as much free memory as it uses. |
| `off_host_failed` | The local set is good, the copy is not proven. The command must be in `/etc/redgres-offhost`. Check the command and its own log. |
| `retention_failed` | The set is good, old sets could not be removed. Watch disk space. |
| `cancelled`, `timed_out`, `interrupted` | The run was stopped, reached its limit or waited six hours for a restore, or ended with the host. Run again. An automatic one that a restart of the server ended is made again by itself, at most half an hour after the start; after a power failure it is not. |

**Copies away from this server** ([BACKUP_RECOVERY.md](BACKUP_RECOVERY.md) section 5.1) are sent by `redgres-copies.service`, which systemd starts on `redgres-copies.socket` and which ends when there is nothing to do. The page says in words why one did not work, and `redgres backup status` names the last one as well. `systemctl stop redgres-copies.service` ends one that is under way; it begins again with the next look, at most half an hour later. `systemctl disable --now redgres-copies.socket` takes the helper off the server for good, and updates respect that. An update ends a copy that is under way and starts it anew. After a rollback to a version without them no copies are sent; the settings stay in `/etc/redgres/copies`, and the next update sends again.

### Everything on a new server

`redgres restore` brings a backup that was downloaded from another server back on an empty one: the databases, the PostgreSQL users with their passwords, Redis, the saved passwords, the audit log and the account ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md), points 20 to 24). Install Redgres on the new server first. The domain, access from other computers, settings, API keys, the second step at sign-in, the alerts, the place for copies away from the server, the times of the backups and the packages of extensions do not come along. When only a copy at another place is left, `redgres backup fetch` brings it to the new server first.

```bash
sudo /opt/redgres/current/redgres restore redgres-db1-2026-12-25.age   # a file that you copied to the server
sudo /opt/redgres/current/redgres restore                # the file that the browser sent
sudo /opt/redgres/current/redgres restore --only shop    # one more database, from the files that are still here
sudo /opt/redgres/current/redgres restore --stop         # end it, and remove what it has made
journalctl -u redgres-restore.service --no-pager         # what the job did
```

It asks for the password of the file, shows what is in it and what cannot come back here, and asks. Nothing is changed before that answer. Then it asks nothing more: `redgres-restore.service` does the work, so the window can be closed, and after a restart of the server the work goes on. The same command shows it again, and for a day after the end how it went.

- **The account of the old server** comes along when you type its password. Enter alone makes a new account instead, with a link at the end.
- **The installation still waits for your account** in another window: it ends that by itself, and then the restore begins. It also waits for an update of the server or of Redgres, and says so.
- **Extensions.** Every one on the list of the page **Extensions** is made without a question ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md), point 13). Any other that needs full rights is named before anything is changed, and you say yes or no to all of them or to each one. Enter alone takes only those that come with PostgreSQL. For the rest, such as `postgis_topology`, you have to choose "Use it"; without it, the databases that need it stay away and can be added later. `pg_cron` cannot come back this way: PostgreSQL makes it only in the database that `cron.database_name` names, and a restore first makes the database under another name. Restore such a database by hand ([BACKUP_RECOVERY.md](BACKUP_RECOVERY.md)).
- **A window that is gone**, because the connection broke off at a question: the same command in a new window offers to go on there and ends the old one. During the restore nothing depends on a window.
- **One restore at a time.** A command about another file or another database is refused while one runs, and names the commands that show and end the running one.
- **A database that cannot come back** does not stop the others. The command names it with the reason. When extensions were missing, it names all of them and shows one command for their packages. It also names those for which it knows no package, and those for which the package lists of the server did not answer. Run the command, or install them on the page **Extensions**, then run the command with `--only`. PostGIS on AlmaLinux 9 needs the repository CRB: the shown command uses it for this one time, and the page needs [one more step before](#extensions-of-postgresql). The command with `--only` needs no password again: the opened files stay for a day in `/var/lib/redgres-backup/private/everything/files`, where only root can read them. When everything in the file came back they are removed at once. After they are gone, name the file as well: `restore FILE --only shop`.
- **What is only on the old server** is named before and after the restore: a database that it could not save, one that somebody made there without Redgres, and one that could not be described. The file does not have them. Bring them over by hand before you turn the old server off.
- **The account or the audit log did not come along.** The restore goes on without them and says so at the end, with the reason. If this server has another account, sign in with that; `sudo /opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db` makes a new password for it. If it has none, `sudo /opt/redgres/current/redgres setup-link` makes a link for one.
- **In a script**, `--yes` takes everything as it is shown, also extensions with full rights, and refuses where somebody would have to decide. The passwords come through standard input, first that of the file, then that of the old account. Without the second one there is a new account. While standard input stays open and nothing comes, the command says what it waits for:

  ```bash
  printf '%s\n' "$file_password" "$account_password" | sudo /opt/redgres/current/redgres restore backup.age --yes
  ```

The command ends with 0 when everything is back that it announced, also when it named databases before that are only on the old server, or when it left out single things such as an event trigger; with 1 when another database, the audit log or an account whose password you typed is missing, or when it refuses; with 2 when it was typed wrong; and with 130 when you left it or changed nothing.

## Disk space

| What | Where | Kept | Change it |
|---|---|---|---|
| Logs of the server | systemd journal, `/var/log/syslog`, `auth.log`, `kern.log`; on AlmaLinux `messages`, `secure`, `cron`, `maillog` | with the next two rows together 1 GB | console, **Settings**: 256 MB to 5 GB |
| Log of Redgres itself | its own journal, `journalctl --namespace=+redgres -u redgres` | 32 MB of that limit | not adjustable |
| Logs of PostgreSQL and PgBouncer | `/var/log/postgresql` | a quarter of that limit | same setting |
| Logs of the containers | Docker, `docker logs redgres-redis` | 30 MB for each container | not adjustable |
| Audit log | `/var/lib/redgres/redgres.db` | 365 days, at most 100,000 events | console, **Settings**: 30 to 365 days |
| Backups | `/var/lib/redgres/backups` | all sets of the last 48 hours, then the newest automatic one of each of the last 7 days that have one, or of as many as you chose | console, **Backup and restore**: 3 to 365 days |
| Releases | `/opt/redgres/releases` | the running one and two before it | not adjustable |

`redgres-logs-tidy.timer` shortens the logs every hour, oldest entries first, and a new limit works at once. Between two runs they can be larger. While `logrotate` works, the files are left for the next run.

```bash
systemctl list-timers redgres-logs-tidy.timer                # next run
systemctl start redgres-logs-tidy.service                    # run now
journalctl -u redgres-logs-tidy.service -n 20 --no-pager     # what it did
systemctl disable --now redgres-logs-tidy.timer redgres-logs-tidy.path   # turn it off; updates respect that
```

An update from a version without the limit for containers does not restart Redis. It prints the command that does, and repeats that at each update until it was run.

A server with less than 4 GB of memory and no swap also has a swap file of 1 GB ([ADR-036](decisions/ADR-036-a-swap-file-for-small-servers.md)). The last two lines remove it, and nothing makes it again. If the first of them fails, what is in the file does not fit into the memory: restart the server, then run the second one. Without the file, a server with 1 GB can stand still.

```bash
swapon --show                                                # is it on, and how much of it is in use
systemctl disable --now var-lib-redgres.swap.swap
rm /var/lib/redgres.swap /etc/systemd/system/var-lib-redgres.swap.swap
```

### The disk is full

PostgreSQL stops when it cannot write, and Redis refuses writes when it cannot save. With nothing free at all nobody can sign in to the console either, and once it was restarted it does not start before there is room: its log then says that it cannot write its own records. Find what takes the space, as root:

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

If the backups are the largest part, make sure that they are also off this server, then keep fewer days (**Change** under **Automatic backups** on the page **Backup and restore**); the next backup removes the older sets ([BACKUP_RECOVERY.md](BACKUP_RECOVERY.md)). If it is a database, delete data there or enlarge the disk. Never delete files in `/var/lib/postgresql` (AlmaLinux: `/var/lib/pgsql`), also not in `pg_wal`, nor in `/var/lib/redgres/redis`: that destroys the database. Afterwards check the services:

```bash
systemctl restart redgres
pg_lsclusters                                                # AlmaLinux: systemctl status 'postgresql-*'
docker ps --filter name=redgres-
```

## Release/update procedure

1. Read the release notes.
2. Run `sudo systemctl start redgres-backup.service` and check that it succeeded.
3. Start the update: **Upgrade to** with the new version, on the page **Updates and clean-up**, or the command below over SSH. It checks the archive against `SHA256SUMS`, keeps settings and data, switches `current`, and waits until the new version answers and gets into PostgreSQL and Redis. Releases are not signed.
4. Sign in and look at the health mark in the top bar and at the audit log.

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash
```

If the new version does not answer, the update puts the release before it back; fix the cause and run the same command again. It does so, too, when only the new version does not get into PostgreSQL or Redis. When the one before did not get into it either, or would not after a new start, the update stays and says so: a repair can need the new version. If PostgreSQL was the one, run the command once more with `--repair` when it answers again: an update also sets up something in PostgreSQL. When the version is already installed nothing changes; `--repair` installs it again. There is nothing to clean up: the running release and the two before it stay.

An update or rollback does not fail because of a line in `/etc/redgres/redgres.env`. Of a setting that stands there twice, the last counts. Zero bytes, lines above 8 KB and everything after 256 KB are removed before the other steps, and the installer says so. If Redgres then does not answer, the installer tries the settings it ran with after the last update (`/opt/redgres/.last-settings`), or, on a full installation without that copy, those of the installer. It leaves that out when only PostgreSQL or Redis is missing, both files name the same one, and it does not let root in either. Until it is decided, your file stands beside it as `redgres.env.tried`, and after a run that was cut off the next one brings it back. When `redgres.env` was changed since then, the newer one stays, and that from before is `redgres.env.refused`. An active domain stays, and so do the lines that the update itself wrote for pgAdmin and Redis. What did not work is in `/etc/redgres/redgres.env.refused`: compare the two files, add what you miss, restart `redgres`, and delete it. If nothing helps, the settings are left as they were and the former release comes back.

It does not fail either because a trigger or a timer does not start: one line in the output names the unit and the file it watches. While Redgres is stopped, a link or a folder in the place of a request file in `/var/lib/redgres` is removed; a folder with something in it stays beside it as `NAME.not-a-file.*`. Look at it, then delete it. Only Redgres itself has to run at the end.

An update or rollback that was cut off, by a power failure or a killed process, leaves `/opt/redgres/.unfinished`. The next `upgrade.sh`, `update` or `rollback` sees it: when Redgres does not run, the release before comes back first, then the command goes on. When the new release runs, the update is finished. Nothing happens by itself at the start of the server, so run `upgrade.sh` again when the console does not come back. A power cut leaves the units, the settings, `pgbouncer.ini` and the certificates whole. Up to 1.5.1 they could be empty after it: PgBouncer, the tunnel or the backups then do not start (`systemctl status` says "masked" of an empty unit). The next update repairs these files, and `upgrade.sh --repair` does it when the version is already installed.

During an update the console is away for up to half a minute, and a page that asks in this time gets its answer afterwards. A version up to 1.6.2 opens its ports itself, so a rollback to it takes away the units with which root [holds them](#the-ports-of-the-console).

A rollback to a version without the page **Backup and restore** turns off its two path units and the restore job, and the next update turns them on again. The older version backs up every night by its own rule, also when automatic backups were off: it keeps the newest `REDGRES_BACKUP_KEEP` sets by number, also when several are of one day, and does not keep the last one of a deleted database for 30 days. Download what you need or raise the number before the next night. Version 1.4.0 has the page but not the choice: after a rollback to it there is a backup every night at 02:30, kept for `REDGRES_BACKUP_KEEP` days (7 when nobody changed it). If you chose more days in the console, its next backup deletes the older ones. The rollback says so: write the number that it names into `/etc/redgres/redgres.env` before that night. What you chose stays in its file and counts again after the next update. Versions 1.5.0 and 1.5.1 have the choice, but not several backups a day ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)): after a rollback to one of them there is one backup a day at the chosen time, and its next one deletes all but the newest of each day. A backup without Redis or without the records of Redgres is not in the list of these versions. It stays on the disk and is in the list again after the next update. Databases that a restore kept stay in PostgreSQL, and `/var/lib/redgres-backup` stays as well, so the newer version knows them again. When the last restore was cut off, the rollback first has the job finish it. "The last restore was cut off and could not be finished" means that this did not work: the journal of `redgres-restore` has the reason, and after `systemctl start redgres-restore.service` the rollback can be tried again.

PostgreSQL/PgBouncer/extension packages are not part of an ordinary Redgres application update. The one exception is on AlmaLinux: an update installs `postgresql17-contrib`, `postgresql18-contrib` or `postgresql19-contrib` when it is missing, in the version of the server that is there, because a backup whose databases use `pg_trgm` or another of these extensions could not come back without it. Updates of these packages are on the page **Updates and clean-up**, and the extensions of a fixed list are installed on the page **Extensions** ([below](#extensions-of-postgresql)). Everything else goes only through a separately approved plan from [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md), with exact package and extension release notes, database backups, preload/config diff, capacity review, maintenance window and restore evidence.

## The ports of the console

Root holds the ports on which the console answers, so that no other account of the server, such as a hacked website, can take one while the console restarts, and show you a sign-in page of its own ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)). There is nothing to set up. At each port `ss` shows `systemd`, and `redgres` too while it runs:

```bash
sudo ss -lntp | grep -E ':(8790|5050|5540|8989) '
systemctl list-units --all 'redgres-*.socket'
journalctl -u redgres-ports --no-pager | tail
```

- **While the console is stopped, a page waits** instead of showing an error, and goes on when the console is back. What somebody asked for and then gave up is not done later. systemd says at `systemctl stop redgres` that the sockets are still there, and that is right.
- **To give the ports free** while Redgres does not run: `sudo systemctl stop redgres redgres-{console,pgadmin,redisinsight,setup}.socket`. From then on any account can take them. `sudo systemctl start redgres` brings them back.
- **After a change of an address** in `/etc/redgres/redgres.env` restart `redgres`, and root holds the new one. Root takes only a loopback address in numbers with a port from 1024 on, and for the setup address any address. Another one works as before, but the console opens it itself, and its log says `root does not hold these ports`.
- **"Another program has it":** an update, or `journalctl -u redgres-ports`, names a program, its process and its account. **When you do not know it, somebody else may be on your server: do not sign in to the console, and look at that account first.** End the program, then run `sudo systemctl restart redgres`, or the update once more. Did somebody sign in while it was there? Then [set a new owner password](#redgres-owner).
- **"Root does not hold these ports"** in the log of Redgres: `sudo systemctl restart redgres` tries again, and the journal of `redgres-ports` has the reason. When the files are missing, `upgrade.sh --repair` brings them.
- **Do not restart or stop one of these sockets while the console runs.** It works on, but root holds the port only again after the next start of `redgres`.
- **The first update from 1.6.2 or older has a gap of about a second**: the old console gives its ports free before root can take them. The update names a program that was faster, and so does `journalctl -u redgres-ports`.
- **After going back to 1.6.2 or older** the console opens its ports itself again, and they are free while it restarts.
- **The host firewall is yours.** Redgres never changes it ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)). Mask or remove host services you do not use — for example cockpit on `9090/tcp`, which AlmaLinux's default `public` zone allows and which Redgres neither installs nor uses.

## Limits for many websites

A server for 10 to 20 websites has to share its connections, and one of them must not take everything ([ADR-033](decisions/ADR-033-limits-for-many-websites.md) has the sums). A new installation sets this up, and the update from 1.5.1 or older brings it.

| What | Below 4 GB of memory | 4 GB and more | File |
|---|---|---|---|
| Clients of PgBouncer: of all, of one database, of one user | 1000, 400, 400 | 1000, 400, 400 | `/etc/pgbouncer/pgbouncer.ini` |
| Clients that wait at its door until it takes them, `listen_backlog` | 1024 | 1024 | the same |
| Connections of one database behind it | 5, one more with a second user | 8, one more with a second user | the same |
| Connections of PostgreSQL, and of these for the console | 100 and 10 | 200 and 10 | `conf.d/redgres-limits.conf` |
| A transaction that does nothing | ends after 10 minutes | the same | the same |
| Temporary files of one process of PostgreSQL | a tenth of the disk, at least 1 GB | the same | the same |

- **What has no limit.** Each connection is a process, and so is each helper of a large query. A website with many large queries at once can still fill the disk with temporary files. What it stores, also in its own temporary tables, counts for none of these limits, and nor do its locks ([below](#no-room-for-locks)). The checks `disk_databases` and `locks` tell you when there is little room left.
- The folder is `/etc/postgresql/<version>/main/conf.d`. PgBouncer before 1.24 does not know the limits for the clients of one database and of one user, and gets none.
- **What you changed stays.** Neither an update nor another installation writes `redgres-limits.conf` a second time, and in `pgbouncer.ini` an update changes only the lines that are as the installer of 1.5.1 wrote them. If you gave a website a `pool_size` of its own there, it keeps it, and the limit for one database (`max_db_connections`) is not set. The update adds one line, `postgres` under `[databases]`, when there is none: PgBouncer asks for passwords there. Leave its `max_db_connections` high, because when all of them are taken, nobody can sign in. To have none of the limits of PostgreSQL, empty the file and leave it there.
- **The two numbers of connections of PostgreSQL count from its next restart.** The end of the update says so, and the page **Updates and clean-up** says it at PostgreSQL until you restarted it there. Everything else counts at once, and nothing is restarted for it.
- **Programs should keep their connections open.** A sign-in costs PgBouncer some milliseconds of one processor. A program that opens a connection for each request gets 50 to 110 of them in a second on a small server, and thousands with connections that stay. When 800 clients come at the same moment, after a restart for example, the last one is in after 7 seconds with two processors and 14 with one.
- After a change of yours: `systemctl reload pgbouncer`, or a restart of PostgreSQL. `listen_backlog` counts only from a restart of PgBouncer, which cuts the clients off for a moment. The update of 1.6.3 adds it and does not restart for it. Its end says so, and every later one, until PgBouncer runs with the number of its file.
- One website that needs more gets a line of its own under `[databases]` in `pgbouncer.ini`, for example `shop = host=127.0.0.1 port=5432 pool_size=16 max_db_connections=16`. Its user can hold 20 connections in all.
- More than about 20 websites, or programs that need more connections: raise `max_connections` first and the pools after it. The pools of all databases together have to stay below it, by 13 at least. Each connection that works takes memory.
- **After going back to 1.5.1 or older**, put a `#` in front of the line `temp_file_limit` in `redgres-limits.conf` before you restore a large database, and run `sudo -u postgres psql -c "SELECT pg_reload_conf()"`. A restore of 1.5.1 keeps to that limit. When a large index needs more, it says that the backup is damaged, although it is not. Take the `#` away again after the next upgrade and run the same command, because no update writes this file a second time.

```bash
grep -E '^(max|default_pool)' /etc/pgbouncer/pgbouncer.ini
sudo -u postgres psql -c "SELECT name, setting, unit, sourcefile FROM pg_settings WHERE name IN ('max_connections', 'reserved_connections', 'idle_in_transaction_session_timeout', 'temp_file_limit')"
sudo -u postgres psql -c 'SELECT name FROM pg_settings WHERE pending_restart'
sudo -u postgres psql -c "ALTER ROLE shop_owner SET temp_file_limit = '50GB'"   # more for one user
```

**A new password does not end open connections.** After **Rotate** PostgreSQL refuses the old password at once, on 5432 and 6432, but a program that is connected already stays connected until it leaves. When the old password got into wrong hands, end the connections of that user under **Activity** right after it.

**What stays in a pooled connection.** On port 6432 a program has a connection of PostgreSQL only while its transaction runs. The next one to get it is another request of the same database and user, never of another website, and it finds what the first one left: temporary tables, locks of `pg_advisory_lock` and most values of `SET`. A program that needs these takes `SET LOCAL`, `CREATE TEMP TABLE … ON COMMIT DROP` and `pg_advisory_xact_lock` inside a transaction, which leave nothing, or port 5432.

A user of a project keeps to `temp_file_limit` also while it brings data in, and cannot lift it itself: an index of a very large table then ends with `temporary file size exceeds "temp_file_limit"`. The last line helps, with `-1` for no limit, and `RESET temp_file_limit` puts it back. Restores in the console and the commands of [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md) for a restore by hand have no such limit.

**PostgreSQL that ended by itself comes back** after 30 seconds, on AlmaLinux after 5. One that you stopped stays stopped. While the reason is still there, for example a full disk, it is tried again and again: `journalctl -u 'postgresql*'` says why. The file for it is `/etc/systemd/system/postgresql@<version>-main.service.d/redgres.conf`, on AlmaLinux `postgresql-<version>.service.d/redgres.conf`.

## Updates and restarts of the server

The page **Updates and clean-up** of the console installs the updates of the system and of Redis, removes what nothing needs any more, restarts one service or the whole server, and installs a new release of Redgres. The root job `redgres-care` does the work ([ADR-020](decisions/ADR-020-live-stats-and-server-care.md)). It looks once a day, and it changes nothing that nobody asked for.

- **An update installs exactly the versions of the list.** When the package servers offer something else by then, nothing is changed and the page shows the new list. Changed settings files are kept as they are.
- **What restarts PostgreSQL, PgBouncer or Redis is a choice of its own.** Those packages come last, so the databases are down for their installation only. When the packages do not restart their service themselves (`/usr/sbin/policy-rc.d`), the job does. Not offered here: a new major version of PostgreSQL, packages that are held (`apt-mark hold`, on AlmaLinux `dnf versionlock`), updates that would remove other packages, and updates that the system still rolls out in steps.
- **The patch of Redis is one line of the list.** It is the image that the installed release of Redgres was tested with, so upgrade Redgres first. The page then looks again by itself. Redis stays in its series: 8.2 gets patches of 8.2 only. The image is loaded while Redis goes on. After the packages the container is made again with it: Redis is away while it starts and loads its data, some seconds, or longer when it holds many GB, and its keys and users stay. When it does not come back with all of them, the version from before runs again. A backup that runs is waited for, for 30 minutes at most, and the page says so; while a restore runs, nothing is updated.
- **A look also brings Redis back** when the power went in the middle of its patch. It does that before it asks the package servers, so it needs no network for it.
- pgAdmin and Redis Insight are not in the list. They come with the upgrade of Redgres.
- **Free up space** on **Live stats** does the same clean-up and can also give back the memory that holds copies of files. Nothing is lost by that, but databases read from the disk until the copies are back, so do not make a habit of it; a second time within ten minutes it is left out, and the rest is done all the same. Memory that programs use is not freed this way.
- **No service is restarted because of a library.** The page names the services that still run the old version, and whether the server itself needs a restart.
- **What restarts PostgreSQL, Redis or the server waits for a backup that runs**, because a backup loses all databases that it has not saved yet when PostgreSQL restarts. It waits 30 minutes at most, and the page says so; after that nothing is restarted. An update waits before it installs anything; when a backup begins in the middle of one, what restarts nothing is installed already. The page **Backup and restore** can stop the backup. A restart in a shell does not wait, and neither does opening or closing PostgreSQL for other computers.
- **A restart of the server is refused in the first ten minutes after its start**, while packages are being installed, while Redgres is being updated, and while a restore runs.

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
| The package servers do not answer, or Docker Hub did not in three tries | `apt-get update`; a dead address in `/etc/apt/sources.list.d/` that is not of the system or of PostgreSQL does not stop an update. AlmaLinux: `dnf makecache --refresh` and `/etc/yum.repos.d/`. Docker Hub: `curl -sI https://registry-1.docker.io/v2/` answers 401 when it can be reached. It lets one address load only so many images in some hours. Without the box for what restarts Redis, the rest can be installed meanwhile |
| Installing failed | the end of `run.log`; then `dpkg --audit`. An installation that was cut short appears in the list again, and the next update finishes it. AlmaLinux: `dnf check`; if it names packages that are there twice, `dnf history redo last` finishes the installation |
| Redis could not be updated | the end of `run.log`. When the new version did not work, the last 50 lines that it wrote to its own log stand there: its container is gone, so `docker logs redgres-redis` shows only the version from before, which runs again with all keys and users. The next action, also **Look again**, replaces `run.log`; `journalctl -u redgres-care.service` keeps the same lines |
| Redis could not be updated, and the version from before did not come back as it should | the end of `run.log`, then `df -h /var/lib/docker /var/lib/redgres` and `docker logs redgres-redis --tail 100`. The data is still in `/var/lib/redgres/redis/data`. **Look again** tries once more to bring Redis back, and so does the look once a day |
| Redis cannot read its data | [Redis does not start](#redis-does-not-start) |
| Whether Redis needs an update is not known | `docker ps --all --filter name=redgres-redis`, then `docker logs redgres-redis --tail 100`. It did not answer within ten seconds, or it does not run, or no look has worked since the upgrade of Redgres. Start it, or wait until it has loaded its data, and look again |
| Redis has a newer version, which has to wait | [Redis users after a restart](#redis-users-after-a-restart). Run that command before Redis restarts for any reason, then look again |
| A backup or a restore was running | `systemctl status redgres-backup redgres-restore`, then try again when it is done |
| A service did not come back | `systemctl --failed`, then `journalctl -u UNIT -n 50` |

**"Redis has a newer version, which Redgres does not install."** The container, `/etc/redgres/redis-compose.yml` or one of the settings `dir`, `appendonly`, `appenddirname`, `appendfilename` and `aclfile` is not as the installer made it. A container that is made again could then come back without its data or its users, so the job leaves it alone. Take the change back and look again. If you need it, make a backup, write the image of your series from [COMPATIBILITY.md](COMPATIBILITY.md) into the line `image:` of that file, and run `docker compose -f /etc/redgres/redis-compose.yml up --detach`. Never go to another series this way: there is no way back.

On a system without `apt` or `dnf` the page can look, restart and upgrade Redgres, but it neither installs updates nor cleans up.

## Extensions of PostgreSQL

The page **Extensions** of the console installs an extension of a fixed list, turns it on and off in one project database, gives databases with an older version the one that is installed, and lets PostgreSQL load `pg_stat_statements` at its start, which takes one restart ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md)). What is on the list and where the page stops is in [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md#9-extensions-from-the-console). `redgres-care` does the work, so the commands [above](#updates-and-restarts-of-the-server) show what it did. `run.log` holds what PostgreSQL said, for example what still uses an extension that should be turned off.

An update of a package changes no database: each one stays at the version that it has, and nothing breaks. The row on the page then offers **Update to** the new version. Each database is updated as a whole or not at all, and the output has a line for each. Restart the applications that use the extension afterwards, when it is a package of its own (pgvector, PostGIS, H3, ip4r, HypoPG), and PgBouncer too when they go through port 6432: a connection that was open before goes on with the old library, functions that the update brought or changed can fail in it, and PgBouncer keeps one for up to an hour, whatever the application does. When PostgreSQL itself was updated and not restarted yet, the job refuses until it was.

This stays work by hand, as root:

- **The newer version of an extension that is not on the list**, also of the companions of PostGIS and H3 such as `postgis_raster` and `h3_postgis`, and where the page refuses because of what the project has beside the extension. In every database that has it on, as `postgres`: `ALTER EXTENSION vector UPDATE`, and for PostGIS with its companions `SELECT postgis_extensions_upgrade()`. The script of the update runs with full rights and also looks for functions and types in the schema `public`, so look first at what the project has there (`\df public.*`, `\do public.*` and `\dD public.*` in `psql`), and do it while the application is stopped: a transaction that is still open can hold a function that nobody sees yet.
- **Taking `pg_stat_statements` out of the start.** Turn it off in every database, delete `redgres-preload.conf` (below) and restart PostgreSQL. What Redgres made in the database `postgres` to read the counters can stay. Then choose **Look again** on the page. Do this before you remove `postgresqlNN-contrib` on AlmaLinux: the library is in it, and without it PostgreSQL does not start.
- **Removing a package.** Turn the extension off in every database first: one that still has it cannot be restored without the package, and its backups fail their restore test. Then, for example, `apt-get remove postgresql-19-pgvector`, on AlmaLinux `dnf remove pgvector_19`.
- **PostGIS on AlmaLinux 9** needs a library from the repository CRB, which is off there. Redgres turns no repository on. These commands do, for later updates too; then choose **Look again** on the page:

  ```bash
  dnf install dnf-plugins-core
  dnf config-manager --set-enabled crb
  ```

What PostgreSQL loads at its start:

```bash
runuser -u postgres -- psql -Xc 'SHOW shared_preload_libraries'     # what runs now
cat /etc/postgresql/*/main/conf.d/redgres-preload.conf              # the one file that Redgres writes, on AlmaLinux too
runuser -u postgres -- psql -Xc "SELECT sourcefile, sourceline, name, setting, error FROM pg_file_settings WHERE name = 'shared_preload_libraries' OR error IS NOT NULL ORDER BY seqno"
```

The last command shows every line that sets it for the next start, the last one counts, and every line that PostgreSQL cannot use as it is. While there is such a line, the page restarts nothing, because PostgreSQL might not start again. Some of them only wait for a restart: restart PostgreSQL by itself on the page **Updates and clean-up**, then try again. Repair the others first. When PostgreSQL does not start with the library, the job puts the setting back to what ran before and starts it again; `journalctl -u 'postgresql*' -n 50` has the reason.

A rollback to a version without this page leaves the packages, the extensions and that file as they are. When it comes in the middle of an update of an extension, the job still ends it, and the version from before notes no end of it in the audit log.

## PostgreSQL is slow

The page **Activity** shows who keeps others waiting, what runs for long, the connections, the queries that took the most time and the largest tables, and can stop a query or a connection of a project ([ADR-035](decisions/ADR-035-what-postgresql-does-now.md)). In a shell, for what the page may not end, as `postgres`:

```sql
SELECT pid, usename, datname, state, now() - query_start AS since, pg_blocking_pids(pid) AS waits_for, left(query, 80)
  FROM pg_stat_activity WHERE backend_type = 'client backend' AND state <> 'idle' ORDER BY query_start;
SELECT pg_terminate_backend(4242);
```

A `0` in `waits_for` is a prepared transaction: `SELECT gid, prepared, owner, database FROM pg_prepared_xacts`, then `ROLLBACK PREPARED 'gid'` in that database.

## PostgreSQL capability change

This is for a plan of the installer ([POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md#4-declarative-extension-plan) says how much of that exists), not for the page **Extensions**.

1. Run the read-only `postgres-plan` command and confirm cluster/system identity did not change.
2. Review exact package source/version, named databases, extension owner/schema/version, preload merge, restart requirement, capacity and backup evidence.
3. Reject plans that mention unrequested databases, `template1`, arbitrary packages/SQL, extension upgrades/drops or an implicit PostgreSQL major upgrade.
4. If restart is required, approve a maintenance window and PgBouncer drain/pause; do not rely on application rollback to undo it.
5. Apply with the reviewed plan digest, verify direct PostgreSQL first, then PgBouncer and representative pooled clients.
6. Verify every named database and capability smoke query, capture the redacted report and rerun the plan to prove convergence.

Running pg_repack, creating TimescaleDB hypertables/jobs, configuring pg_partman/pg_cron jobs, or broadening pgAudit classes are separate operational/database changes after installation; package/extension availability does not authorize those actions.

## Databases without a text encoding

On Ubuntu and Debian the installer before 1.3.0 made PostgreSQL without a text encoding (`SQL_ASCII`). Such a database keeps every byte as it comes: a letter like `ü` counts as two characters, `upper()` leaves it as it is, and broken text is accepted. New installations have UTF-8, and a new project database has it on every server. Redgres changes nothing by itself: a database that exists stays as it is until you move it into a new one.

This lists the databases without an encoding. `postgres` and `database_console_vault` can stay that way:

```bash
sudo -u postgres psql -Atc "SELECT datname FROM pg_database WHERE pg_encoding_to_char(encoding) = 'SQL_ASCII' AND NOT datistemplate"
```

To move the database `shop` of the user `app_shop`:

1. Stop the programs that write to it.
2. Create a project database in the console, here `shop_utf8` with the user `app_shop_utf8`, and keep its password at hand. Extensions that only a superuser may create: turn them on there now, on the page **Extensions**, or as `postgres` when it does not list them.
3. On the server, dump the old database and restore it into the new one. `pg_dump` asks for the password of `app_shop`, which the console shows; the other two ask for the new one:

   ```bash
   umask 077
   pg_dump --host=127.0.0.1 --username=app_shop --format=custom --encoding=UTF8 --file=shop.dump shop
   pg_restore --host=127.0.0.1 --username=app_shop_utf8 --no-owner --no-privileges --single-transaction --dbname=shop_utf8 shop.dump
   psql --host=127.0.0.1 --username=app_shop_utf8 --dbname=shop_utf8 --command='ANALYZE'
   ```

   The restore is one transaction: after an error the new database is as empty as before. `ANALYZE` warns that it may not read some tables of the system (`pg_authid` and others); that is expected. When the error is about the comment of an extension from step 2, add `--no-comments`. When it is `temporary file size exceeds "temp_file_limit"`, lift that limit for `app_shop_utf8` meanwhile ([above](#limits-for-many-websites)). Rights that you gave to other roles are not copied.
4. Give the programs the URL of the new database and start them. Look at some texts with special letters.
5. Delete `shop.dump`, and drop the old database when you do not need it any more.

**When the dump stops with `invalid byte sequence for encoding "UTF8"`**, the table it names holds text that is not UTF-8. The old database is unchanged.

- If all text of the database is in one other encoding, name that one in the dump, for example `--encoding=WIN1252`. The restore then converts it.
- If only some rows are wrong, repair them in the old database and dump again. For the column `name` of the table `city`, with Windows-1252 as the encoding these rows came in. Look at the result of the `SELECT` before you run the `UPDATE`, in the same session of `psql`:

  ```sql
  CREATE FUNCTION pg_temp.is_utf8(t text) RETURNS boolean LANGUAGE plpgsql AS $$
  BEGIN
    PERFORM convert_from(convert_to(t, 'SQL_ASCII'), 'UTF8');
    RETURN true;
  EXCEPTION WHEN character_not_in_repertoire THEN
    RETURN false;
  END $$;

  SELECT id, convert_from(convert(convert_to(name, 'SQL_ASCII'), 'WIN1252', 'UTF8'), 'SQL_ASCII') AS repaired
  FROM city WHERE NOT pg_temp.is_utf8(name);

  UPDATE city SET name = convert_from(convert(convert_to(name, 'SQL_ASCII'), 'WIN1252', 'UTF8'), 'SQL_ASCII')
  WHERE NOT pg_temp.is_utf8(name);
  ```

## A database that was made by hand

A user that somebody made as `postgres` belongs to `postgres`. Redgres sees its databases, and marks them **Made by hand**, but PostgreSQL does not let it change the password, copy, restore, delete, empty or download them. The page of the database shows the command that hands the user over. It is the grant that PostgreSQL gives `redgres_admin` on each user that the console makes:

```bash
runuser -u postgres -- psql -X -v role=app_shop <<<'GRANT :"role" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE'
```

- The user, its password, its rights and its open connections stay. Take it back with `REVOKE app_shop FROM redgres_admin`.
- Not for a user that is a superuser, may create roles or databases, or belongs to one of these: the web process would gain that right. Give the database a user of its own instead, as the article **PostgreSQL databases** of the console shows.
- Make a backup afterwards. Only sets from then on can be downloaded and restored in the console.
- A database that belongs to `postgres` itself is not listed at all.

**Tables of another user.** Tables that were loaded as `postgres` belong to `postgres`, and the application gets `permission denied for table`. The page of the database lists them with their owner. The article has the command that gives everything in the database to its user. It leaves what belongs to an extension alone, and says how many things it changed; a second run changes none.

## All connections are in use

Overview and the messages of the console say that all connections of PostgreSQL are in use when it answers with SQLSTATE 53300, and "PostgreSQL is starting or stopping" with 57P03. Neither means that it is down, and a restart is the wrong answer to both. All connections of PgBouncer are in use when it has as many clients as `max_client_conn`.

1. As root, who holds them: `runuser -u postgres -- psql -Xc "SELECT datname, usename, state, count(*) FROM pg_stat_activity WHERE backend_type = 'client backend' GROUP BY 1, 2, 3 ORDER BY 4 DESC"`. PostgreSQL keeps `superuser_reserved_connections` for `postgres`, so this works when nothing else does.
2. Restart or repair the program that holds too many. Let web applications use the pooled URL. PHP, Laravel, and Go with lib/pq, such as Gitea, lose rows there without one more setting, which the page of the database names ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)).
3. The limit of one user is on the page of its database: 20 for a new one, 2 to 500 or none. It protects the other projects, so raise it only as far as the program needs.

A user that has reached its own limit gets the same SQLSTATE. The page of its database then says that all of them are in use, and PostgreSQL is fine for everybody else.

## No room for locks

PostgreSQL has room for about `max_locks_per_transaction` × `max_connections` locks: 14,000 with 200 connections, twice that from version 19 on. All databases share it, and there is no limit for a user. A website that has taken all of it with `pg_advisory_lock`, or with thousands of new tables in one transaction, leaves the others with `out of shared memory` (SQLSTATE 53200). Then nobody can sign in, also not `postgres`.

1. The page **Activity** goes on working, because the console keeps a connection for it that asks PostgreSQL for nothing new. It shows who holds the locks, and **End connection** frees them.
2. If the page has no connection either, for example because the console was started in the middle of this: stop the application, or restart PostgreSQL on the page **Updates and clean-up**.
3. A session of `psql` that is still open shows them with `SELECT pid, count(*) FROM pg_lock_status() GROUP BY pid ORDER BY 2 DESC LIMIT 5`, and `SELECT pg_terminate_backend(4242)` ends one.
4. If the data needs that many: `sudo -u postgres psql -c 'ALTER SYSTEM SET max_locks_per_transaction = 256'`, and a restart of PostgreSQL. With 200 connections that is 10 to 16 MB more of shared memory.
5. When the page answers and shows nobody who holds many: they belong to transactions of `PREPARE TRANSACTION`, which have no connection. PostgreSQL allows these only where somebody raised `max_prepared_transactions`, which Redgres does not do, and they outlive a restart. Nobody can sign in, so write `max_locks_per_transaction = 256` into a file of its own next to `redgres-limits.conf` and restart PostgreSQL. Then `SELECT gid, database FROM pg_prepared_xacts` shows them, and `ROLLBACK PREPARED '…'` in the database of each ends it.

## Redis does not start

`docker ps --all --filter name=redgres-redis` shows `Restarting` again and again, and `docker logs redgres-redis --tail 100` has each time a line such as "Bad file format reading the append only file", "Unknown command … reading the append only file" or "Internal error in RDB reading". A restart from the page **Updates and clean-up** then says that Redis cannot read its data.

After a power cut Redis 8.8 and 8.12 leave out up to 16 MB at the end of their file by themselves and start ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md), point 18). The log then has "Truncating the AOF … at offset N (remaining M)". Redgres then has Redis write its file anew, some seconds after the start. When `journalctl -u redgres-care` says that Redis could not, do not restart Redis before it did: what it wrote since the start would be gone. Mostly the disk is full. Make room, and choose **Look again**. On a server with 1.6.0 or older the upgrade brings that setting, and starts a Redis that is stuck this way. What stays for you is Redis 8.2, which does not know this, more damage than that, and damage inside the name of a command, which Redis takes for a command that it does not know.

The same power cut can damage the log that Docker keeps, and `docker logs` shows nothing behind such a place, without saying so. When the newest line is from before the cut, ask for fewer lines, for example `--tail 20`.

Two ways lead out:

1. **Restore Redis from a backup** on the page **Backup and restore**. It works while Redis does not run, and everything goes back to the time of the backup.
2. **Cut the file where the damage begins.** It keeps what stands before it, also when that is newer than the last backup. As root, one after the other:

```bash
docker stop redgres-redis && cp -a /var/lib/redgres/redis/data /var/lib/redgres/redis/data.before-repair

docker run --rm -it --network none --user 999:999 --volumes-from redgres-redis \
  --entrypoint redis-check-aof "$(docker inspect -f '{{.Config.Image}}' redgres-redis)" \
  --fix /data/appendonlydir/appendonly.aof.manifest

docker start redgres-redis && sleep 5 && docker logs --tail 20 redgres-redis
```

The first line needs room for the data once more. The second shows from where on it would cut and how many bytes, and does it only after `y`. It runs as the account of Redis and in the image that Redis has here, because another version may not read the file. The log has to end with "Ready to accept connections". Delete `data.before-repair` when everything that you need is there.

The second way does not help when the first part of the data (`….base.rdb`) or the list of the files (`appendonly.aof.manifest`) is damaged. Then only a backup does.

**When `docker ps --all` does not list it at all**, somebody removed the container. The data is still in `/var/lib/redgres/redis/data`. A restart of Redis from the page **Updates and clean-up** makes the container again, and so does `docker compose -f /etc/redgres/redis-compose.yml up --detach`. It is then only in the network `redgres`; [Redis for containers](#redis-for-containers) says how a website gets its own network back.

**The line `aof-load-corrupt-tail-max-size` in `/etc/redgres/redis.conf`** makes Redis 8.8 and 8.12 do this by themselves. To have Redis stop at every damage instead, write `0` in place of the number and restart Redis; an update keeps that. Redis takes only a plain number there. Redis 8.2 does not start with the line, so take it out before you ever put that version in place by hand.

## Redis users after a restart

Hosts installed before Redis users were kept in a file lose every ACL user when Redis or the server restarts. An update prints a notice on such hosts. Run once, in a quiet moment (Redis restarts for a few seconds and the console is stopped meanwhile):

```bash
sudo "$(readlink -f /opt/redgres/current)/installer/install.sh" redis-acl-persist
```

It verifies every user before and after, and puts the old configuration and users back if anything fails. Running it again changes nothing.

## Application rollback

1. Confirm failure is application/configuration related, not data corruption or external dependency failure.
2. Verify in the release notes that the prior release supports the current SQLite schema; the rollback command does not check it. Use the installer of the newest release you have, not that of the older one: only the newest knows how `/var/lib/redgres` has to look for each release. With an older one the older release does not start, and the newer one is put back.
3. Roll back to one of the releases in `/opt/redgres/releases`. The command switches `current`, writes the unit of that release, and waits until it answers:

   ```bash
   ls /opt/redgres/releases
   sudo "$(readlink -f /opt/redgres/current)/installer/install.sh" rollback --non-interactive --to VERSION
   ```

   A version before 1.6.0 writes no alerts, sends no copies away, and asks for the password alone, also when the second step was on.

   Before that, look for how many days backups are kept on the page **Backup and restore**. Version 1.4.0 and older ones do not know that number and [delete by their own](#releaseupdate-procedure).

   A version before 1.6.1 does not repair the file of Redis after a power cut ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md), point 19). So this command takes the line `aof-load-corrupt-tail-max-size` out of `/etc/redgres/redis.conf`, unless you wrote it yourself, and the next update brings it back. When Redis left out a damaged end at its last start, the command also has it write its file anew. Where that does not work, it says so. Then do it yourself before anything restarts Redis, with room on the disk for its data once more:

   ```bash
   REDISCLI_AUTH="$(cat /etc/redgres/redis.pass)" docker exec -e REDISCLI_AUTH redgres-redis redis-cli BGREWRITEAOF
   ```

   When the release is not there any more, this fetches it first and does the same. It leaves `/etc/redgres/redis.conf` as it is, so on the way to a version before 1.6.1 take the line out yourself, and run the command above when `docker logs redgres-redis` says `loaded anyway because aof-load-` for the last start:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash -s -- --app-only --version VERSION --force
   ```

4. Verify login, PostgreSQL read-only status, Redis read-only status, and audit.
5. Do not reverse credentials, PostgreSQL/Redis state, or schema automatically.
6. Record incident and rollback evidence.

## Certificate incident

- **Domain & Network** shows which certificate PostgreSQL and PgBouncer really use and why the last renewal failed. **Get it again** renews and copies it, and **Replace the token** is for a token that Cloudflare refuses.
- Confirm affected hostname/service and actual served chain.
- If expired/missing, keep raw endpoint restricted; renew via DNS-01 using least-privilege token.
- Validate name, dates, permissions, and service config before reload.
- Test with hostname verification from an external client.
- Rotate private key/token if exposure is suspected.

## Credential incidents

### Redgres owner

Set a new owner password on the server. The command asks for it twice; with `--generate` it makes one and shows it once:

```bash
sudo /opt/redgres/current/redgres create-owner --replace --sqlite-path /var/lib/redgres/redgres.db
```

It ends every session and every API key, forgets the counted wrong attempts, and keeps the second step at sign-in. Then review the audit log and the log of the tunnel, and rotate the administrator secrets below if somebody may have been inside the console.

On a new server, `redgres setup-link` says that there is an account already. If you did not make it, somebody else used the link: run the command above at once. The event "Create the account in the browser" in the audit log names the address it came from.

### Second step at sign-in

- **The phone is gone.** Sign in with a recovery code, then turn the second step off and on again in **Settings**, which gives the new phone a key of its own. Turning off takes a code as well, so keep a second recovery code at hand.
- **The recovery codes are gone too.** `sudo /opt/redgres/current/redgres two-step off` turns it off. The password stays. The audit log has the change under the name of the owner and without an address, because it did not come through the console.
- **Every code is refused.** The clock of the server or of the phone is wrong. The sign-in says so when they differ; `timedatectl` shows whether the server sets its clock by itself.
- **The sign-in says that it cannot read the key.** `/var/lib/redgres/secrets/two-step.key` is gone or from another server. Recovery codes work; turn it off and on again.
- **Overview or a message says that somebody typed the right password and did not get past the code.** Unless it was you, somebody has the password. Change it at once.

Update Redgres or go back to an earlier version as usual. Before 1.6.0 there is no second step, so after a rollback to 1.5.1 the password alone signs in, until the next upgrade.

### Terminal of the console

`sudo /opt/redgres/current/redgres terminal off` ends the open shell and turns the terminal off. When the helper does not answer, it stops the service `redgres-terminal`, and if that fails too it says so instead of reporting success; `terminal on` asks for the owner password and turns it on again.

The terminal opens with the owner password. If someone else may know it, or a session was exposed, first run `terminal off`, then set a [new owner password](#redgres-owner), and only then turn the terminal on again. Then read `journalctl -u redgres-terminal`: openings, refusals and ends stand there with the client address. That is the journal of the system, where the web process cannot write.

If the terminal refuses the new owner password after a change or after a restore of the control state, it still has the older one: run `sudo /opt/redgres/current/redgres terminal on` and type the present password. To take the terminal off the server for good, also run `systemctl disable --now redgres-terminal.socket`; updates respect that.

### API key

Delete the key under **API and MCP** in the console; it stops working at once. If the console cannot be reached or several keys may be known, set a [new owner password](#redgres-owner) on the server: that ends every key and every session. Then read the audit log for the actor `key NAME`: it holds each change, each password shown, and the first use from each address, for at most 20 addresses a day. The action `apikey.many_addresses` means that there were more. What a key only read is not listed. Rotate the passwords of databases and Redis users that it showed or made. If the key went through Cloudflare Access, delete its service token there as well.

### PostgreSQL project

Identify all consumers, rotate through guarded workflow, update secret stores/deployments, verify direct+pooled clients, revoke old connections as policy allows, review audit/database logs.

### PostgreSQL administrator/vault secret

Contain Redgres service, preserve encrypted vault and evidence, rotate admin credential with least privilege, update protected file, verify. If legacy vault secret is exposed, plan versioned vault re-encryption; changing it alone makes old records unreadable. If somebody may have the vault as well, rotate every password in it: those of the project roles and those of the Redis ACL users.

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

**Close it by hand**, when the application is not installed any more or an older release runs. As root, with `19` as the version of PostgreSQL. On AlmaLinux the service is `postgresql-19` instead of `postgresql@19-main`:

```bash
echo "listen_addresses = '127.0.0.1'" >/etc/postgresql/19/main/conf.d/redgres-listen.conf
sed -i -e 's/^listen_addr = .*/listen_addr = 127.0.0.1/' -e 's/^auth_type = .*/auth_type = scram-sha-256/' -e '/^auth_hba_file = /d' /etc/pgbouncer/pgbouncer.ini
systemctl restart postgresql@19-main pgbouncer
sed -i '/^# BEGIN redgres-access/,/^# END redgres-access/d' /etc/postgresql/19/main/pg_hba.conf
rm -f /etc/pgbouncer/redgres-hba.conf
systemctl reload postgresql@19-main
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
| `postgres_failed` | `journalctl -u postgresql@19-main` (AlmaLinux: `postgresql-19`) and `/var/log/postgresql`. Often another program already uses port 5432 on one address, or `pg_hba.conf` has a line that PostgreSQL does not accept (`SELECT * FROM pg_hba_file_rules WHERE error IS NOT NULL`). |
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

- **`too_many_roles`**: somebody made so many roles that the rules would pass 1 MiB. With ordinary names that takes tens of thousands, with names of control characters fewer than 3,000. More than 250,000 roles or 500,000 memberships count as well, and so does a PostgreSQL that cannot list them within 30 seconds. Nobody needs that many, so somebody who should not knows a password with `CREATEROLE`, most likely the one of `redgres_admin`. Look at the newest roles, delete them, and change that password before you open access again:

  ```sql
  SELECT oid, rolname, rolsuper, rolcreaterole FROM pg_roles ORDER BY oid DESC LIMIT 20;
  -- Every role that may create roles, from the first strange one on. One that owns something stays.
  SELECT format('DROP ROLE %I', rolname) FROM pg_roles
  WHERE rolcreaterole AND NOT rolsuper AND oid >= FIRST_OID \gexec
  ```

- **`not_managed`**: somebody changed the settings by hand, for example `listen_addresses` with `ALTER SYSTEM`, or the lines of Redgres in `pg_hba.conf`. The journal names the setting.

When the reason can pass by itself, access stays open and the job tries again every hour: PostgreSQL or PgBouncer is down, the firewall does not answer, the disk is full. After two runs that failed, the console says since when the rules are old, also when the job was killed or its timer is off. `journalctl -u redgres-access` has the error. The same goes for a line in `pg_hba.conf` that PostgreSQL does not accept, because PostgreSQL would not come back from the restart that closing needs. Correct that line first.

## Redis for containers

Give each website a Docker network that only its containers and Redis are on. Redis answers there as `redgres-redis:6379` ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)), and it does not restart for it. The page of a Redis user has these commands and lines with the name filled in, under **Connect a container**:

```bash
sudo docker network create --internal shop-redis
sudo docker network connect shop-redis redgres-redis
```

Then name the network in the Compose file of the website:

```yaml
services:
  app:
    networks: [default, shop-redis]
networks:
  shop-redis:
    external: true
```

`default` has to stay in that list: the new network gives no way to the internet and none to the other services of the project. A container that runs joins with `sudo docker network connect shop-redis CONTAINER`, but it leaves the network when Compose makes it again, so write it into the file as well. A container with `network_mode: host` cannot join a network. It uses `127.0.0.1:6380`, like a program on the server.

Redgres itself makes one network, `redgres`, at the installation or with an update, and Redis is always on it. One website can use it in place of a network of its own. But all containers on a network reach each other on every port, and one that was broken into can read the passwords that the others send to Redis, because nothing there is encrypted. So two websites never belong on the same one. Containers on two networks do not reach each other.

- An update of Redis by Redgres keeps these networks, and so does `redis-acl-persist`. Whoever makes the container of Redis again in another way, with `docker compose down` or `up`, with a restore by hand or with a new installation, has it only in `redgres`: run the second command again for each website.
- Docker itself has address ranges for 31 networks, and each project of Compose takes one. Then it says `all predefined address pools have been fully subnetted`. That is why the command on the page of a user names a small range, one of 131,072 in `10.64.0.0/10`, which follows from the name of the user. If Docker says `Pool overlaps with other one on this address space`, or your provider uses these addresses for a private network, write another one: `docker network create --internal --subnet 10.99.1.0/27 shop-redis`.
- `docker inspect -f '{{range $name, $_ := .NetworkSettings.Networks}}{{println $name}}{{end}}' redgres-redis` lists the networks that Redis is in.

| Problem | Look at |
|---|---|
| The installer said that containers cannot reach Redis by the network | The notice gives the reason. A network `redgres` of somebody else: `docker network inspect redgres` shows what is on it. Give it another name in its Compose file and remove the old one. Afterwards run the command of the notice. A user without a password: `ACL LIST` shows `nopass`; give it a password or turn it off. A `redis-compose.yml` that was changed by hand and names networks of its own stays as it is |
| The name `redgres-redis` is not found in the container | `docker network inspect shop-redis --format '{{range .Containers}}{{.Name}} {{end}}'`, with the network of the website for `shop-redis`, has to name both. When `redgres-redis` is missing, run the second command above again. Compose needs `external: true` for the network |
| `NOAUTH` or `WRONGPASS` | The network works. The URL has no user or the wrong password; copy the one for containers from the page of the user |
| `NOPERM` | The network and the password work. The page of the user shows under **Refused lately** what Redis did not allow. A pattern of channels below the prefix that Redgres does not know, such as the events of Bull 4, can be given by hand: `ACL SETUSER shop '&shop:bull:mails:active*'`, then `ACL SAVE`. **Edit permissions** names this rule and takes it away again |
| The page cannot show what Redis refused, because a name is too long | `ACL LOG RESET` empties the list. `redis-cli ACL LOG \| cut -c1-100` before that shows the users and the start of each name; without `cut` the whole name comes |

### A script that never ends

Redis runs one script at a time, and everybody waits for it. After five seconds it answers `BUSY` to all others, also to the console. End it on the server:

```bash
sudo sh -c 'REDISCLI_AUTH="$(cat /etc/redgres/redis.pass)" docker exec -e REDISCLI_AUTH redgres-redis redis-cli SCRIPT KILL'
```

`UNKILLABLE` means that the script has changed keys already. Then only a restart ends it: `sudo docker restart -t 10 redgres-redis`. What this script had changed is gone then, and everything from before it is there. Disable the user whose application sent it, or correct that application.

## Database destructive action

Before any database drop/truncate: identify owner/consumers, capture a fresh targeted backup, verify checksum/restore feasibility, record ticket/approval, confirm exact target and protection policy, execute through guarded workflow, verify post-state and dependent services. A same-host snapshot alone is insufficient.

## Common diagnostic order

1. Is the process/container running?
2. Is it listening on the intended interface/port? At a port of the console `systemd` alone means that [root holds it and the console does not run](#the-ports-of-the-console).
3. Is local health successful?
4. Is dependency auth/TLS successful from the service identity?
5. Is firewall/security group correct?
6. Is DNS resolving as intended (tunnel vs DNS-only)?
7. Is Cloudflare route/Access correct for HTTP?
8. Are certificate name/chain/dates correct for raw services?
9. Correlate request ID with redacted logs/audit.

Avoid “fixing” by opening ports, disabling TLS/Access/ACL, using the PostgreSQL superuser, or logging full connection strings.
