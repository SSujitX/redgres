# Backup and recovery specification

A successful dump is not proof of recoverability. Redgres makes backup sets by itself, every day unless the owner chooses other days, restores one of each day and each that was made by hand into throwaway copies, sends a locked copy to a storage or another server when the owner has named one, and hands it to a command of the owner when there is one. This document describes what exists, its limits, and how to restore.

## 1. Recovery objectives

Initial targets, to be adjusted after business review:

- PostgreSQL RPO: 24 hours for logical backups with one every day, which is the default; fewer days in the schedule make it longer, and several a day bring it down to 1 hour. Lower RPO requires WAL archiving/PITR as a separate design.
- Redis RPO: persistence-policy dependent; target at most 24 hours for backup copies with one every day, with AOF/RDB durability documented.
- Redgres SQLite RPO: 24 hours with one every day, plus audit-loss acceptance; consider more frequent snapshots.
- RTO: 4 hours for a single-server rebuild after infrastructure is available.

Do not claim PITR or near-zero RPO unless WAL/AOF handling and restore drills prove it.

## 2. When backups run, and what one does

`redgres-backup.service` runs `redgres backup run` as root. It covers the full-stack install only: PostgreSQL 17, 18 or 19 and the `redgres-redis` container on the same host. On any other install the command says so, records `not_supported`, exits non-zero and creates no set.

**When.** The owner chooses it on the page **Backup and restore**, with the owner password ([ADR-027](decisions/ADR-027-the-owner-chooses-when-backups-run.md)): automatic backups on or off, one to seven days of the week, a time in half hours, how often on such a day (once, or every 12, 6, 4, 3 or 2 hours, or every hour, [ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)), and for how many days they are kept (section 6). Without a choice there is one every day at 02:30. The time is that of the server's time zone. `redgres backup status` says the schedule and the next one in its first line.

- The choice stands in `/var/lib/redgres/backup-schedule.json` (`redgres`, 0600) and nowhere else, also not in a backup. When the file is missing, the default counts. When it is broken, the default schedule counts as well, and nothing is deleted because of its age until it is right again; a new choice on the page writes it anew.
- `redgres-backup.timer` fires at every full and every half hour and starts `redgres-backup-due.service`, which runs `redgres backup due`. That starts `redgres-backup.service` only when a chosen moment has passed that no automatic backup has served yet. So a backup begins about a minute after its time at the latest.
- **Several a day** are counted from the chosen time in both directions within the day: 02:30 every 6 hours is 02:30, 08:30, 14:30 and 20:30. The full restore test (section 4) runs once a day, with the first one at or after the chosen time. The others are saved and say that they were not tested. The day has its test also when that failed; it has none yet when there was no room for any database, and then the next one tries it.
- One that was missed because the server was off is made up for at the next look, at most half an hour after the start. However many were missed, it is one. An automatic backup waits for a restore (below). One that failed is not tried again before the next chosen moment. One that never began, because the restore took longer than the wait, begins at the next look, unless the owner ended it. So does one that a restart of the server ended, whether it had begun or not: the job asks systemd whether the server goes down, and `systemctl stop redgres-backup.service` is the wish of the owner. No message says that it failed as long as it is still to be made. After a power failure it is not made again before the next chosen moment.
- New days or a new time count from the moment they are saved: 14:00, saved at 15:00, begins on the next chosen day. A backup by hand that worked counts for the chosen moment before it.
- When a backup began stands in `/var/lib/redgres-backup/backup.json`, and in the date of `private/daily` when that file cannot be written. When neither can, no automatic backup is made: there would be one every half hour. It counts as failed.
- On the days when the clock changes there is exactly one as well. When it jumps over the chosen time, that one begins an hour earlier or later. With several a day, each time of the clock comes once.
- A backup is overdue 12 hours after a chosen moment, and 6 hours after it with more than two a day.
- Install and update turn the timer on. `systemctl disable --now redgres-backup.timer` turns automatic backups off from the server: updates respect that, and the console cannot turn them on again. The page then says that they are stopped on the server, and has the command for that.

One run:

1. Takes the lock that backups and restores share, `/var/lib/redgres-backup/private/lock`. An automatic run waits up to 6 hours for a restore, one by hand 1 minute; a second backup stops at once. Then clears up after a run that a crash or a power cut ended: half a set is removed, a complete one goes to the console as not tested, and old sets go (section 6), because their room may be what this run needs.
2. Checks that PostgreSQL and enough free disk space are there: about the size of all databases plus Redis memory, and 256 MiB that must stay free. The log and the console name what is needed and what is free. A run asks for this room only. When there is less, or less than what the restore test in `/var/tmp` needs besides (twice the largest database plus 512 MiB and Redis memory), older sets go first (section 6, "When the disk is nearly full"). When only the test does not fit after that, the set is made and says so (section 4). The PostgreSQL cluster is the one that the installer recorded in `/etc/redgres/tls-targets` (hosts installed before 1.1.6 get that file with their next update); a `REDGRES_POSTGRES_PORT` that points elsewhere stops the run.
3. Writes every artifact into a hidden directory, with a SHA-256 checksum and size for each file, and the inventory (section 3). The directory is flushed to disk and renamed into place only when it is complete. When something else fills the disk meanwhile, the file that is being written stops as soon as less than 256 MiB are free, and is removed: PostgreSQL would stop with the last byte. Redis is asked for its dump only when that fits. The run ends with `disk_full`, and what did fit is a set that names what is missing (since 1.6.3; before, a run could write until nothing was free).
4. Restores every part of the set into throwaway copies (section 4).
5. Runs the optional off-host command (section 5), publishes `current.json` and prunes old sets (section 6). A run that was stopped does the last as well, for at most a minute.

A failed or cancelled run never damages an older set and leaves no partial files. If the restore test as a whole fails, the new set stays on disk, marked as failed, for inspection, and is still copied off the host; `current.json` stays on the previous set. If only the off-host command fails, the local set is published without off-host evidence and the run still exits non-zero.

**A backup by hand.** It is always tested. `systemctl start redgres-backup.service` makes one at once, also when automatic backups are off. **Back up now** in the console puts `/var/lib/redgres/backup.request` there, and a systemd path unit starts the same service. The job removes the request before it does anything else, and refuses one that is older than 2 minutes, is not one, or comes before the pause is over: 10 minutes after the end of the last one that the console asked for, or as long as that one took when this is more. There is no pause after one that wrote nothing because the disk was too full. The pause stands in a file that only root can write. While `backup.json` cannot be written, there is no backup from the console, because the pause would not stand anywhere.

An automatic run that was due while such a backup was made or refused is not lost. The job compares the last chosen moment with when the last automatic run began, or a good one by hand ended, and makes it at once. When the server goes down meanwhile, `status.json` names the automatic run as `interrupted`, and it is made after the start.

`/var/lib/redgres-backup/backup.json` says what the run does and how the last one ended; the console shows it. `status.json` in the catalog answers whether the server is backed up by itself. So a backup from the console that fails changes nothing there, and one that works counts like an automatic one. When an automatic run had to wait too long, `status.json` names it as failed with `timed_out`.

`/var/lib/redgres/backup.stop` with the ID of the run ends it within a second or two, as `systemctl stop redgres-backup.service` does. The job looks at it only for its own ID.

**What is left out.** Databases with a name like `redgres_restore_1a2b3c4d`, which a restore under way makes for itself, and those that a restore left beside a project, as long as `/var/lib/redgres-backup/kept.json` names them with their OID and name. They do not count as failed or missing. When that file cannot be read, everything is backed up.

**One database does not stop the others.** A database that cannot be dumped or does not restore is recorded as failed, and the run goes on. The run then exits non-zero and names every such database, with the reason but without the text of PostgreSQL. The set with the good databases is copied off the host and published like any other. The status in the console and `redgres backup status` list the databases without a good backup and say when each last had one.

| Reason | What happened |
|---|---|
| `no_connections` | The owner closed the database (`ALLOW_CONNECTIONS false`). Not even the superuser can read it |
| `interrupted_drop` | A `DROP DATABASE` was interrupted. PostgreSQL lets nobody in; the database can only be dropped again |
| `dump_failed` | The dump failed. Usual causes: a session holds a lock on a table for more than a minute, the database has more tables than `max_locks_per_transaction` allows to lock at once, its time was up, or the disk ran full |
| `restore_failed` | The dump did not restore, or not to the same tables and row counts. The dump stays in the set under the kind `postgres.database.unverified` (section 9), so that it can be looked at |

Only when no database at all could be dumped or restored does the whole run count as failed, as it does when the roles fail.

**Redis and the records of Redgres do not stop the databases** ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)). When one of them cannot be saved, because it does not run, ends in the middle, is damaged or has no room, the run leaves it out and removes what was half written. It exits non-zero with the reason, and the set with the databases is tested, copied off the host and published like any other. `inventory.json` and `status.json` name what is not in it in `without`, and the list, Overview, the download with its `README.txt`, `redgres restore` and `redgres backup status` say it.

| Part | Reason | What happened |
|---|---|---|
| `redis` | `redis_unavailable` | Redis did not run or did not answer |
| `redis` | `redis_backup_failed` | It ended or failed while it was saved, or its dump could not be read |
| `records` | `sqlite_backup_failed` | The state database of Redgres could not be copied, or is damaged |
| either | `disk_full` | It did not fit |

**Time limits.** A dump waits at most 1 minute for a lock. One database may take 30 minutes plus 1 second for each 2 MiB for its dump and the same again for its restore, without an upper limit: 100 GB get 14 hours. Saving, loading and copying Redis and the off-host copy get more time in the same way. A whole run ends after 12 hours, or, from about 25 GB on, after 2 hours plus 3 seconds for each 2 MiB. Many databases that each use up their time can therefore still fill a run; the status then names the run as `timed_out`. The limit of a run that may last longer than 12 hours stands as `limit_seconds` in `status.json` while it is under way.

**Measured** on virtual machines with 4 processors and 11 GB of memory, with one database of 5.4 GB and 1.9 GB in Redis ([TESTING.md](TESTING.md#rehearsal-of-a-system), step 10): a backup with its restore test took 2.5 to 4 minutes and at most 8.5 GB of the disk, while the console asks for 21 GB to be sure. The file to download had 2.4 GB. The database came back in 1.5 to 2 minutes, and everything on a new server in 4 to 4.5 minutes, with two power cuts on the way. A slower disk needs longer.

## 3. What a set contains

Sets live in `<REDGRES_BACKUP_CATALOG>/sets/<32 hex id>/`, directories 0700 and files 0600. The directory, the manifest, the inventory, the dumps of the databases whose owner role `redgres_admin` belongs to, Redis with its users and the SQLite state belong to `redgres`. They change hands when the run no longer writes there, the directory last. The web application makes the download from them and checks a dump before a DROP. It can read nothing there that it cannot read from the running services as well ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md), point 5). That holds for the dump of such a database that did not restore as well: it is in the download, marked as not verified. Everything else belongs to `root`: the globals, the dump of the credential vault, `postgres`, and databases of any other role. In sets from before 1.4.0, Redis, SQLite and dumps that did not restore belong to `root` too.

| File | Contents |
|---|---|
| `manifest.json` | Schema v1 manifest of this set, with paths relative to the set directory |
| `postgres-globals.sql` | Roles, password hashes, grants and tablespaces from `pg_dumpall --globals-only` |
| `postgres-NNNN.dump` | One custom-format dump per database, including `database_console_vault` (the encrypted passwords of project roles and Redis users), `postgres` and databases marked as a template, but not `template0` and `template1`. The manifest maps each file to its database name. The numbers have gaps when a database failed |
| `redis.rdb` | The RDB written by a `BGSAVE` that this run started and saw succeed |
| `redis-users.acl` | `ACL LIST` output: Redis users with password hashes. A restore makes those again that have only rules which Redgres gives, and patterns of channels below their own prefix, and names the others. 1.6.0 to 1.6.2 also left out every user with the preset for applications, because of its channels. Their backups have these users, so a newer release brings them back from the same file |
| `redgres.sqlite` | Consistent SQLite control state (section 7) |
| `inventory.json` | From 1.4.0. What another server has to know to bring this back |

**The inventory** describes the databases that belong to Redgres (owner, size, encoding, locale, limits, settings, grants, default rights, extensions, row counts up to 100,000), taken in the snapshot of the dump; their roles with SCRAM verifiers; and the saved passwords of these roles and of the Redis users, as they are in the vault, encrypted, with a fingerprint of the key. It names the databases and roles that somebody made without Redgres, and the databases without a dump. `internal/backupwork` has its form and its limits. What is over a limit, such as a comment of 100 KB, is left out and named in the log, and never costs the rest. The owner of a project can make any number of rights, so one database gets 1 MiB apart from the names of its tables: without room, first its rights on extensions go, then its default rights, and at last it is only named as made without Redgres. When all together are over 32 MiB, the largest databases lose the row counts first.

When the inventory cannot be made at all, for example because the roles cannot be read, the backup has none and the log says so. Such a backup is like one from before 1.4.0: it cannot be downloaded, and its databases can be brought back only while they still exist.

It is not an artifact in the manifest. Version 1.3 reads the set as before, also after a rollback, and removes the file together with its set. With 1020 databases, one more artifact would make the manifest too long for 1.3. So nothing checks the inventory against a checksum on this server, and nothing trusts it either.

**A backup that is damaged here can come back from its download.** Open the file in the console: when it holds what the manifest and the inventory here say, as far as they can be read, and something here is damaged or missing, it takes the place of this set in the list for a week, and a restore reads it. The set itself stays as it is on the disk. When everything here is whole, nothing is added. A file with the same ID and other contents is refused.

A set does **not** contain `/etc/redgres` (configuration, passwords, `secrets/legacy-vault-secret`), TLS keys, Cloudflare tokens, PostgreSQL configuration files, `template0` and `template1`, or extension packages. Without `legacy-vault-secret` the passwords in the vault, of project roles and of Redis users, cannot be read again. Keep these files separately, encrypted, and not next to the sets.

**Tables of an extension.** Rows of a table that belongs to an extension are in a dump only if the extension asks for that. The role that created an extension can add a table of its own to it (`ALTER EXTENSION … ADD TABLE`), and `pg_dump` then leaves out the table and its rows. Redgres does not notice this, because PostGIS and `pg_cron` keep such tables too. Do not add project tables to an extension.

A set holds all application data and password hashes unencrypted. Treat every copy as a secret.

A Redis from an older installer has no `aclfile` and forgets its ACL users when its container restarts (see ACL persistence in [API.md](API.md)). A backup taken after that holds only the `default` user; take the ACL from an older set, using section 8.4. `sudo ./deploy/install.sh redis-acl-persist` ends this.

PostgreSQL tools have the major version of the running server and run as the `postgres` OS user over the local socket, so no database password is used. Dumps of different databases are taken one after another, so they do not share one point in time. There is no WAL archiving: recovery is to the last backup, not to a chosen moment.

## 4. The restore test

`REDGRES_BACKUP_RESTORE_TEST` (default `true`) controls it. When it is off, sets get no restore evidence and the DROP gate closes.

- **PostgreSQL:** for every database a new cluster of the same major in a private directory under `/var/tmp`, reachable only over a socket there, inside the sandbox described below. The globals and the one dump are restored; any error fails the test of that database. Table counts and row counts (up to 100,000 rows per table) must equal those taken in the dump's own snapshot. Background workers are off, so `pg_cron` jobs do not run.
- **Redis:** a container named `redgres-restore-test` from the running image, without network. It loads the RDB and the ACL. The key count and the user names must match. When they do not, the run fails, and the databases keep the result of their own test.
- **SQLite:** `database.VerifySQLiteSnapshotRestore` (section 7).

The databases are tested one after the other, the smallest first, and each copy is removed before the next one is made. All copies are removed afterwards.

**Saved, but not tested** ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)). `untested` in `inventory.json` and in `status.json` says which part nobody tested and why. Such a set is good to restore from. It is no evidence: it opens no deletion, it does not count as the last good one, and `current.json` stays on the newest tested set while that is younger than 24 hours.

| Reason | What happened |
|---|---|
| `no_room` | There was not enough free disk space for this database, or for the test of Redis. What fits is tested |
| `no_memory` | Not enough free memory for a second copy of Redis |
| `once_a_day` | Another run of this day has the test |
| `turned_off` | `REDGRES_BACKUP_RESTORE_TEST` is off |

Every artifact is checked against its checksum while it is read. The test proves that the files restore on this host; it does not prove that applications work with the data.

Limits: the Redis test needs as much free memory as Redis uses, and is left out without it. When memory runs out anyway, the kernel ends the copy first. The test of a database also stops when less than 256 MiB of disk space is left, and that database counts as not tested. That is a check four times a second, not a quota: a dump written to do harm can fill the disk faster. The Redis copy lives in Docker's own directory, which the check does not cover when that is another file system. Databases with extensions that need special restore steps, such as TimescaleDB, can fail the test although the dump is usable.

### Code inside a dump

Restoring a database runs functions that its owner stored in it, for example in a CHECK constraint, and in the throwaway cluster they run as superuser. A project's database password is enough to plant such a function, and a superuser can start programs. The restore test therefore treats every dump as hostile. `initdb`, `postgres`, `pg_restore` and `psql` all run in a sandbox:

- The OS account is `redgres-restore`. The backup units create it. It has no home, no login shell and no other group, and nothing on the host belongs to it. If it is missing, the set is kept, the restore test is recorded as failed and the run exits non-zero.
- The sandbox has its own mount, PID, network and IPC namespaces. It has no network, not even the host's loopback. Its root holds only `/usr`, `/etc` without `/etc/redgres`, a few devices such as `/dev/null`, and its own work directory. Everything but the work directory is read-only. `/run`, with the socket of the real PostgreSQL and of Docker, and `/var/lib` do not exist there.
- The dumps come in as open read-only file descriptors. The process has no capabilities, cannot gain any (`no_new_privs`), and is limited to 256 processes.
- When the test ends, fails or is cancelled, the kernel ends every process in the sandbox. The run then checks that no process of the account is left, and only after that deletes the work directory, without following symlinks.

The Redis copy gets no host directory, network or capabilities either.

The owner of a database can also give it defaults (`ALTER DATABASE … SET`) that end a session, make it read only, take the rights of the superuser away or choose an encoding that cannot hold the data. Every connection of a backup and of its restore test overrides the defaults that could stop it or change what is read: `role`, `local_preload_libraries`, `quote_all_identifiers`, `default_transaction_read_only`, the lock, statement, transaction and idle limits, `array_nulls`, `restrict_nonsystem_relation_kind`, `client_encoding` and `search_path`. `pg_dump` and `pg_restore` set the others that matter themselves. `standard_conforming_strings` stays as the database has it, because functions in it can depend on it, also those that compute a stored column while its rows come back. PostgreSQL 19 does not know the setting off any more and refuses such a dump. The restore then ends with `old_strings`, and the owner has to turn it on in the old database first. PgBouncer keeps the old value for its new connections until it is restarted (tried with 1.26.2), and a setting of the role wins over the one of the database, so the documentation in the console lets the owner look at it over port 6432 with the user of the application.

What such code can still do:

- Read the role names and password hashes, which are restored into every throwaway cluster. It has no way to send them anywhere. Other databases and the vault are not there: every dump gets a cluster of its own.
- Falsify the result for its own database: make the test fail, or make its broken dump look restored. The other databases, the dumps, checksums and the real cluster stay out of its reach.
- Use CPU, memory and disk space in `/var/tmp` until the run ends.
- Attack the Linux kernel. Keep the host updated.

The restore job of 8.2 uses the same sandbox. The commands of section 8 do not: they restore into the real cluster as the superuser, so read the warning there.

## 5. Copies away from this server

### 5.1 By Redgres itself

The owner names one place on the page **Backup and restore**: a storage with S3 or a server with SFTP ([ADR-030](decisions/ADR-030-copies-away-from-the-server.md)). After each automatic backup, and after one by hand if the owner wants that or nothing was sent there yet, `redgres-copies.service` sends it there.

- **What goes** is the same locked file as a download, `redgres-SERVER-DATE-TIME-SENDER.age`: the databases, Redis, the records of Redgres and the key of the vault, locked with the password of the copies. It is made while it is sent, so it needs no room on the disk. A set that failed its test goes as well, because it may be all that is left; the file says so. While a set is still being tested, the one before it counts as the newest. Databases that somebody made without Redgres are not in the file; the page names them.
- **What it needs there:** a bucket and a key that may write, read, list and delete in it, or a user with SFTP. A key that may not delete or list is enough when nothing is to be deleted. Without the right to list, `backup copies` cannot name the copies: take the name from your provider for `backup fetch NAME`. A provider that asks for a region says so in the test.
- **When it fails** the backup still counts. It is tried again after 5 minutes, half an hour and 2 hours, and then with the next backup, with its newest set. A restart of the server or of the helper does not lose it: within half an hour the newest set goes. A set that is not newer than the last complete copy is not sent, nor one with a date in the future. What was sent of a file that broke off is removed there, and a half one never has the name of a whole one.
- **Which ones stay there:** all of the last 48 hours, and before that the newest of each day, for as many days with a copy as the owner chose. Never deleted are the last complete one, the last whose set passed its restore test, and whatever is not from this server.
- **Somebody who breaks into this server** could delete the copies there, too, when the key may delete. A storage with S3 can prevent that: choose **Always, delete nothing**, give Redgres a key that may not delete, and let the storage keep old versions, because such a key can still overwrite a file.
- **A copy counts for the DROP gate** (section 9) like one of the command below, when it holds the database that is to be deleted.
- **What is kept on this server** for it, and who can read it, is in [DATA_AND_SECRETS.md](DATA_AND_SECRETS.md). Without the password of the copies nobody can open them, so keep it elsewhere.
- **An address in the own network** is refused until root allows it: one address or network in a line of `/etc/redgres/copies/allowed-addresses`. So is a public address of this server itself. Redgres does not notice it behind NAT, behind a proxy such as Cloudflare, or when the server has a second address in the same network. A copy there is lost with the server.

```bash
R=/opt/redgres/current/redgres
$R backup copies              # how it stands, and the copies that are there
$R backup copies password     # give the helper the present owner password, when the page says that it has an older one
$R backup copies off          # without the console: forget the place with its secrets
$R backup export FILE         # the locked file of the newest set on a disk; "-" writes it to a pipe
$R backup fetch               # bring one back into this folder; on another server it asks for the place first
journalctl -u redgres-copies.service --no-pager
```

### 5.2 By a command of the owner

This is independent of 5.1, and both can run. Set `REDGRES_BACKUP_OFFHOST_COMMAND` to the absolute path of your own executable. It runs as root after the restore test, with the set directory as its only argument, for at most six hours, plus 1 second for each 2 MiB. A set that failed its test is copied as well, because it may be all that is left if this server is lost; its manifest says `failed`. Exit status 0 means that the copy is complete, and only then does the manifest say so. Copying to another disk of the same server is not an off-host copy, and Redgres cannot tell the difference. Somebody who already controls the `redgres` account can also swap the directory while your command reads it, so treat a copy made after a break-in as untrusted.

The file must be in `/etc/redgres-offhost`, a regular file owned by `root` with mode `0700`, below directories that only root can write. Its output is discarded because it may contain credentials; let it write its own log if you need one. The unit hides `/home` and `/root`, makes everything except `/var/lib/redgres` read-only, and gives the run its own empty `/tmp` and `/var/tmp`, which are deleted afterwards. So the command has to send the set over the network; it cannot copy it to a mounted disk.

Example with [restic](https://restic.readthedocs.io/), which encrypts before upload:

```bash
install -d -m 0700 /etc/redgres-offhost
# repository: one line such as sftp:backup@backup.example.com:/srv/redgres
# password:   one long random line; keep a second copy away from this server
install -m 0600 /dev/null /etc/redgres-offhost/repository
install -m 0600 /dev/null /etc/redgres-offhost/password
# On AlmaLinux: vi in place of editor
editor /etc/redgres-offhost/repository
editor /etc/redgres-offhost/password

cat >/etc/redgres-offhost/copy <<'SCRIPT'
#!/bin/bash
set -euo pipefail
export RESTIC_REPOSITORY_FILE=/etc/redgres-offhost/repository
export RESTIC_PASSWORD_FILE=/etc/redgres-offhost/password
exec /usr/bin/restic --no-cache backup --host redgres --tag redgres "$1"
SCRIPT
chmod 0700 /etc/redgres-offhost/copy

RESTIC_REPOSITORY_FILE=/etc/redgres-offhost/repository \
RESTIC_PASSWORD_FILE=/etc/redgres-offhost/password restic init
```

Then set `REDGRES_BACKUP_OFFHOST_COMMAND=/etc/redgres-offhost/copy` in `/etc/redgres/redgres.env`, restart `redgres`, and run a backup. For SFTP, name the SSH key and `known_hosts` file explicitly with restic's `sftp.args` option, because `/root/.ssh` is not visible to the unit. Redgres never deletes remote copies. Whoever controls root on this server can delete whatever these credentials can delete, so prefer an append-only destination and prune from another machine.

## 6. Storage and retention

- The owner chooses on the page **Backup and restore** for how many days backups are kept: 3, 7, 14, 30, 60, 90 or 365. Until then `REDGRES_BACKUP_KEEP` counts, 1 to 365 (default 7). Fewer days delete older sets with the next backup, not at once.
- Kept are all sets of the last 48 hours, the two newest of all, and one for each of that many days: the newest that the timer made, and one by hand only on a day without one. So several backups by hand on one day push out neither the days before nor the one of the night. Days are those of the server's time zone. A day without a backup does not count: a server that was off for a week keeps what it has, and with a backup on Sundays only, 7 days are the last seven Sundays. The current set, the newest set that passed its restore test, the newest one with Redis and the newest one with the records of Redgres are always kept as well, and so is the newest one whose Redis, or whose records, passed the test, when newer ones do not load.
- For every database that still exists, the newest set with a good dump of it is kept too, however long the database has failed since. When there is none, the newest set with any dump of it is kept. Several failing databases can keep several old sets. Make its backup work again, and the next run removes them.
- For a database that does not exist any more, that same set is kept for 30 days from the first run that missed the database, however old the set is. `/var/lib/redgres-backup/deleted.json` holds these dates; only root can write it. When it is lost, the 30 days begin again.
- A set dated in the future, written while the clock was wrong, counts as the oldest.
- Only directories below `sets/` with a 32-hex name and a readable manifest of their own are pruned. Anything else is left alone. Symlinks are never followed.
- **When the disk is nearly full**, the sets that stay only because they are from the last 48 hours go first, the oldest at the head, and only as many as are needed: for the set and its test, or for the set alone. None goes when all of them together would not be enough. An automatic run does that by itself. By hand the page names them first and asks for the owner password; the job removes only those of the named ones that its own rule can spare. The rule is `internal/backupwork/retention.go`, for the job and the console.
- Plan disk space for one set for each day that is kept and 2 more, with several a day for all sets of two days, plus the one that is being made, plus one for each database that keeps failing or was deleted in the last 30 days, plus the restore test in `/var/tmp`.
- The catalog directory must belong to `redgres` with mode 0700. The run creates it when missing and refuses it otherwise.
- A full `uninstall.sh` removes `/var/lib/redgres` including all sets. Download them in the console under **Backup and restore**, or copy them away first.

## 7. SQLite capture

`redgres backup run` starts the SQLite part as the `redgres` OS user, because that user can write to the directory of the database.

`database.CaptureSQLiteSnapshot` is the bounded producer for the online path. It accepts an already-open SQLite handle and an existing private staging root, creates an identity-pinned operation-private directory and exclusive target, verifies the pinned driver's pathname-reopened destination before its first copy step, and copies in cancellation-aware batches. It independently requires the standalone copy's `PRAGMA integrity_check` result to be exactly `ok` between two matching size/SHA-256 passes. The returned path is the retained file inside that generated operation directory.

`database.VerifySQLiteSnapshotRestore` performs isolated verification of that exact producer artifact and accepts snapshots no larger than 512 MiB. On Linux it copies and hashes the pinned bytes into a write/grow/shrink/seal-protected `memfd`, confirms the complete seal set, re-hashes the frozen descriptor, and serves that descriptor to SQLite through a read-only VFS; the lexical non-Linux source is development-only. The verifier checks retained identity and metadata, opens the sealed source read-only, restores in bounded steps into one fresh connection-owned in-memory database, requires exact integrity success and zero foreign-key violations, verifies a bounded complete embedded migration set with exact checksums and no missing/newer version, and returns non-secret counts for owners, sessions, login attempts, audit events, operations, and operation locks. The destination is discarded and matching original source size/SHA-256 is required afterward. A state database larger than 512 MiB therefore fails the backup run.

## 8. Restore runbook

Run everything as root in one `bash` shell. The commands use PostgreSQL 19; change the path for 18 or 17. On AlmaLinux it is `/usr/pgsql-19/bin`. Try a restore on an isolated host before you replace production data.

**Warning:** the commands restore as the PostgreSQL superuser, so functions stored in the dump run with full control of the cluster and of the `postgres` OS account. That is how `pg_restore` works. If you suspect that somebody misused a project's password, do not restore its dump this way. Read it first with `pg_restore --file=- "$DUMP" | less`, looking at functions, triggers and CHECK constraints, or restore it on a throwaway machine.

### 8.1 Choose and check a set

`redgres backup status` shows the last results. `current.json` names the current set in `backup_set_id`. That is the newest tested one; a newer one that was only saved can stand beside it in `sets/`, for example with several backups a day. For a copy that your own command made, fetch the set directory first and set `SET` to it.

A copy that Redgres sent is a locked file and not a set. `redgres backup fetch` brings it to a server, also to a new one. There `redgres restore FILE` brings everything back (section 8.7), and on a server in use **Upload a backup** opens it. Without Redgres: `age -d -o backup.tar FILE`, then `tar -xf backup.tar`; its `README.txt` says which file is which database.

```bash
BACKUPS=/var/lib/redgres/backups
ID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["backup_set_id"])' "$BACKUPS/current.json")
SET=$BACKUPS/sets/$ID
PG=/usr/lib/postgresql/19/bin
# The defaults that a project gave its database must not stop the restore.
export PGOPTIONS='-c role=none -c local_preload_libraries= -c quote_all_identifiers=off -c default_transaction_read_only=off -c statement_timeout=0 -c lock_timeout=0 -c transaction_timeout=0 -c idle_session_timeout=0 -c idle_in_transaction_session_timeout=0 -c array_nulls=on -c restrict_nonsystem_relation_kind='

# Every line must end in OK.
(cd "$SET" && python3 -c 'import json
for a in json.load(open("manifest.json"))["artifacts"]: print(a["sha256"] + "  " + a["path"])' | sha256sum -c)

# When it was made, whether its restore test passed, and which file is which database.
python3 -c 'import json,sys
m = json.load(open(sys.argv[1]))
print(m["completed_at"], "restore test:", m["restore"]["outcome"])
for a in m["artifacts"]: print(a["path"], a["kind"], a["name"])' "$SET/manifest.json"
```

A database that is missing here, or has the kind `postgres.database.unverified`, had no good backup in this run. Look for it in the older sets: `grep -l '"name": "shop"' "$BACKUPS"/sets/*/manifest.json`.

### 8.2 Restore one PostgreSQL database

The page **Backup and restore** does this without the commands below, through a root job (`internal/backupops/restore_*.go`, [ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md) points 12 to 17). The warning above does not hold for it: no code from the dump gets the rights of the superuser, or those of the project.

- It needs PostgreSQL 19.0, 18.7 or 17.12, or a newer patch of these. A backup of a newer major version than the one here is refused before anything is made: by its inventory, or by what `pg_restore --list` says when it has none.
- It needs on the disk of the data directory the size of the database, `max_wal_size` and 2 GiB. When less than 1 GiB is left while it works, it ends and takes back what it made.
- `pg_restore` runs in the sandbox of section 4. It signs in as `redgres_restore_<8 hex digits>`, a login that is a member of nothing and owns an empty database of the same name. A first run without rows shows what such a login cannot restore. That is left out and named: event triggers, subscriptions, functions in C and a few more kinds. When anything else fails, nothing is restored.
- **Extensions.** One that PostgreSQL marks as trusted is made by the dump, with the login of the restore. It belongs to the project afterwards, also when the console had made it as `postgres`. The job makes the others as `postgres`, while the new database is still empty and nobody else gets in: every one that the page **Extensions** lists ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md), point 13), and any other that the present database has. When the files of one are not on this server, or it is neither on that list nor in the present database, the restore ends with `extension_missing`, names every such extension and changes nothing. That page installs the listed ones; then restore again. A backup without an inventory (section 3) does not say in which schema an extension was, so only those of the present database count. Turn a missing one on there first.
- Rows in a table of an extension come back only when the project may write there itself. Extensions such as `timescaledb` do what stands in their tables with the rights of the superuser. With PostGIS that means the systems of coordinates that somebody added to `spatial_ref_sys`; when there are none, nothing is named. The database from before still has them.
- A database with hypertables of `timescaledb` does not come back this way, because a login without rights cannot make their chunks. The restore says so and changes nothing. A superuser can restore it by hand, with [the steps that TimescaleDB describes](https://www.tigerdata.com/docs/self-hosted/latest/backup-and-restore/logical-backup): the extension in the version of the backup (`inventory.json` names it), `timescaledb_pre_restore()`, `pg_restore`, `timescaledb_post_restore()`.
- The rows of each table are counted against the inventory. Only then does the database go to the project and get its name, together with its settings, grants, default rights, comment and limits. These are the ones that the present database has at that moment. The role of a deleted database comes back as well, and can sign in as soon as its database is there.
- To put it in the place of the present one, it pauses the pool of PgBouncer, ends the sessions and renames both databases in one transaction. The present one stays as `shop_before_<date>`: it belongs to `redgres_admin`, and no application gets in.
- Before every change the job writes down what it is about to do, in `/var/lib/redgres-backup/private/journal.json`. After a power cut the next start of the server finishes that or takes it back, by name and OID. While this file is there, do not rename or drop databases by hand.
- The file also stays when PgBouncer did not open the pool again. The job then tries it once a minute. By hand: `RESUME shop` in the console of PgBouncer, or `systemctl restart pgbouncer`. **Updates and clean-up** does not restart it meanwhile, because the restore is not over, and no other restore begins.
- When PostgreSQL does not let the job remove something that it made, because somebody else's things depend on it, that is written into `left.json` in the same folder. Other restores go on, and each start of the job tries it again. `journalctl -u redgres-restore` says what it is.

A database whose user was made by hand is in every set, but the console cannot download or restore it. Hand the user over as in [OPERATIONS.md](OPERATIONS.md#a-database-that-was-made-by-hand) and then make a new backup: whether Redgres manages a database stands in the inventory of a set, written while the set is made, so an older set keeps the old answer.

`/var/lib/redgres-backup/kept.json` lists the databases that restores left beside a project. One that you drop or rename by hand leaves the list with the next restore. The console cannot drop one that has a subscription, a slot of logical replication in use or a prepared transaction: `DROP SUBSCRIPTION`, the program that reads the slot, or `ROLLBACK PREPARED` has to end that first.

By hand, when Redgres does not run or PostgreSQL has an older patch than these, but never with a backup of a newer major version:

This keeps the damaged database under another name until you are satisfied. Replace the file name with the one from 8.1. The file says which database it holds:

```bash
DUMP=$SET/postgres-0003.dump
DB=$("$PG/pg_restore" --list "$DUMP" | sed -n 's/^; *dbname: //p')
export PG
sql() { PGOPTIONS="$PGOPTIONS -c search_path=pg_catalog" runuser -u postgres -- "$PG/psql" -X -v ON_ERROR_STOP=1 "$@"; }
alone() {
  sql -qAt -v db="$DB" "$@" -c 'DO $do$ BEGIN
    PERFORM pg_terminate_backend(pid) FROM pg_locks
    WHERE locktype = $$advisory$$ AND objid = 8989 AND pid <> pg_backend_pid();
    PERFORM pg_advisory_lock(8989);
  END $do$' -f -
}
reopen() {
  sql -qAt -v db="$DB" <<'SQL' && echo "Nothing was changed."
SELECT format('ALTER DATABASE %I ALLOW_CONNECTIONS true', datname) FROM pg_database
WHERE datname = :'db'::name AND NOT datallowconn \gexec
SQL
  false
}
cd /
echo "The database is called: $DB"
```

Put it aside, and restore:

```bash
alone <<'SQL' || reopen
-- What an interrupted DROP DATABASE left behind. PostgreSQL allows nothing else with it.
SELECT format('DROP DATABASE %I', datname) FROM pg_database
WHERE datname = :'db'::name AND datconnlimit = -2 \gexec
SELECT count(*) = 1 AS here,
  substr((repeat('x', 23) || :'db')::name::text, 24) || to_char(now(), '"_before_"YYYYMMDD_HH24MISS') AS aside
FROM pg_database WHERE datname = :'db'::name \gset
\if :here
ALTER DATABASE :"db" ALLOW_CONNECTIONS false;
SELECT count(pg_terminate_backend(pid)) AS ended FROM pg_stat_activity WHERE datname = :'db'::name \gset
ALTER DATABASE :"db" RENAME TO :"aside";
\echo :db is now called :aside
\else
\echo :db is not there, so nothing has to be put aside.
\endif
SQL

alone 3<"$DUMP" <<'SQL' || echo "If $DB is there now, put it aside before you restore again."
SELECT count(*) = 1 AS here FROM pg_database WHERE datname = :'db'::name \gset
\if :here
\echo :db is still there. Put it aside first. Nothing was changed.
\else
\! PGOPTIONS="$PGOPTIONS -c temp_file_limit=-1" "$PG/pg_restore" --create --exit-on-error --dbname=template1 <&3
\if :SHELL_ERROR
SET client_min_messages = warning;
DROP DATABASE IF EXISTS :"db" WITH (FORCE);
\echo Nothing was restored.
\else
\echo :db is restored.
\endif
\endif
SQL
```

The damaged database gets a name with the date and time, such as `shop_before_20261226_143205`, and is closed for everybody. If the database is there already, the restore says so and changes nothing. After an error it deletes what it had begun.

Only one of these commands works at a time. Each one that changes a name first ends the session of the one before it, and the restore deletes only through its own session. So a shell that lost its connection and still restores cannot delete what a newer shell made.

If `pg_restore` reports that a role does not exist, the role was deleted too. Restore that role from the globals, and run the restore again:

```bash
unset ROLE
ROLE=app_shop
{
  grep -E "^((CREATE|ALTER) ROLE \"?$ROLE\"?[ ;]|GRANT (\"?$ROLE\"? TO |[^ ]+ TO \"?$ROLE\"?[ ;]))" "$SET/postgres-globals.sql" ||
    echo '\echo This backup does not have this user.'
} | sql -q
```

This lists what was put aside, and gives one of them the name of the database again. What has that name until then is put aside in the same way, so nothing is deleted:

```bash
sql <<'SQL'
SELECT datname AS name, pg_size_pretty(pg_database_size(oid)) AS size,
  (pg_stat_file('base/' || oid || '/PG_VERSION', true)).modification::timestamp(0) AS made
FROM pg_database WHERE datname ~ '_before_[0-9]{8}_[0-9]{6}$' ORDER BY datname;
SQL

unset OLD
OLD=NAME
alone -v old="$OLD" <<'SQL' || reopen
SELECT format('DROP DATABASE %I', datname) FROM pg_database
WHERE datname = :'db'::name AND datconnlimit = -2 \gexec
SELECT substr((repeat('x', 23) || :'db')::name::text, 24) || '_before_' AS begins \gset
SELECT count(*) FILTER (WHERE datname = :'db'::name) = 1 AS here,
  count(*) FILTER (WHERE datname = :'old'::name AND starts_with(datname, :'begins')
    AND datname ~ '_before_[0-9]{8}_[0-9]{6}$') = 1 AS found,
  :'begins' || to_char(now(), 'YYYYMMDD_HH24MISS') AS aside
FROM pg_database \gset
\if :found
ALTER DATABASE :"old" ALLOW_CONNECTIONS false;
\if :here
ALTER DATABASE :"db" ALLOW_CONNECTIONS false;
\endif
SELECT count(pg_terminate_backend(pid)) AS ended FROM pg_stat_activity
WHERE datname IN (:'db'::name, :'old'::name) \gset
BEGIN;
\if :here
ALTER DATABASE :"db" RENAME TO :"aside";
\endif
ALTER DATABASE :"old" RENAME TO :"db";
ALTER DATABASE :"db" ALLOW_CONNECTIONS true;
COMMIT;
\echo :old is called :db again.
\if :here
\echo What had this name until now is called :aside
\endif
\else
\echo :old is no copy of :db that is in the list, so nothing was changed.
\endif
SQL
```

After a restore that was cut off, the new database is only half restored. In a new shell, run the commands of 8.1 and the first block of 8.2 again, with the same set and the same file as before: a set that was made since then may hold the half restored database. Then use these two commands, or put the half one aside as well and restore again.

Look into each copy before you delete it. The first command opens it, and closes it again after `\q`. The second one deletes it, and nothing that is not in the list. In a new shell, run the commands of 8.1 and the first block of 8.2 first:

```bash
unset COPY
COPY=NAME
look() { PGDATABASE="$COPY" PGOPTIONS="$PGOPTIONS -c default_transaction_read_only=on" runuser -u postgres -- "$PG/psql" -X; }
ASK="SELECT coalesce((SELECT datallowconn::text FROM pg_database WHERE datname = :'db'::name), 'none')"
case "$(sql -At -v db="$COPY" <<<"$ASK")" in
false)
  sql -q -v db="$COPY" <<<'ALTER DATABASE :"db" ALLOW_CONNECTIONS true'
  look
  sql -q -v db="$COPY" <<<'ALTER DATABASE :"db" ALLOW_CONNECTIONS false' ;;
true) look ;;
none) echo "There is no database $COPY."; false ;;
*) false ;;
esac

unset COPY
COPY=NAME
sql -qAt -v db="$COPY" <<'SQL'
SELECT count(*) = 1 AS found FROM pg_database
WHERE datname = :'db'::name AND datname ~ '_before_[0-9]{8}_[0-9]{6}$' \gset
\if :found
SELECT format('ALTER DATABASE %I IS_TEMPLATE false', datname) FROM pg_database
WHERE datname = :'db'::name AND datistemplate \gexec
DROP DATABASE :"db" WITH (FORCE);
\echo :db is deleted.
\else
\echo :db is not in the list, so nothing was deleted.
\endif
SQL
```

If the project was deleted through Redgres, its stored password is gone from the vault as well: rotate the password of the project role in Redgres to create a new one.

### 8.3 Restore the whole PostgreSQL cluster on a new host

1. Install the same Redgres version and PostgreSQL major with the full-stack installer, plus every extension package that the old host had: the page **Extensions** installs those on its list, and their names are in [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md#9-extensions-from-the-console). Create the directories of any tablespaces named in `postgres-globals.sql`, owned by `postgres`.
2. If the old cluster set `shared_preload_libraries`, for example for `pg_cron` or TimescaleDB, set it on the new one too, together with settings such as `cron.database_name`, and restart PostgreSQL. Databases using these extensions do not restore without it. For `pg_stat_statements` alone, **Restart PostgreSQL** on the page **Extensions** does this, before or after the restore.
3. Put back the old `/etc/redgres/secrets/legacy-vault-secret` (`root:root`, mode 0600).
4. Restore. Errors that a role already exists are expected while the globals load; nothing else is. The loop leaves out dumps that did not pass the restore test. Restore those databases from an older set, or by hand after you have read the dump.

```bash
systemctl stop redgres
cd /
runuser -u postgres -- "$PG/psql" -X -q -d template1 <"$SET/postgres-globals.sql"

python3 -c 'import json,sys
for a in json.load(open(sys.argv[1]))["artifacts"]:
    if a["kind"] == "postgres.database": print(a["path"])' "$SET/manifest.json" |
while read -r file; do
  echo "$file"
  # An index of a large table may need more temporary files than one query may have (ADR-033).
  PGOPTIONS="$PGOPTIONS -c temp_file_limit=-1" runuser -u postgres -- "$PG/pg_restore" --create --clean --if-exists --exit-on-error --dbname=template1 <"$SET/$file" || break
done

# The globals brought back the old administrator password. Use the new host's.
{ printf "ALTER ROLE redgres_admin PASSWORD '"; tr -d '\n' </etc/redgres/postgres.pass; printf "';\n"; } |
  runuser -u postgres -- "$PG/psql" -X -q -d template1
runuser -u postgres -- "$PG/vacuumdb" --all --analyze-in-stages --quiet
systemctl start redgres
```

### 8.4 Restore Redis

The restore job does this itself (`internal/backupops/restore_redis.go`). It has the `redis-check-rdb` of the installed image read the dump, stops Redis, makes the dump the first part of the append-only file and starts Redis again. What was there stays in a folder of its own in `/var/lib/redgres/redis/data` until the owner deletes it. It comes back when Redis cannot load the dump, says nothing for 5 minutes, or needs more than a tenth above its `maxmemory`. Redis need not run before: that it cannot read its own files any more is a reason to restore. A copy needs its size and 256 MiB of free disk space, going back 16 MiB.

A Redis reads the dumps of its own series and of older ones: 8.2 up to form 12, 8.8 up to 14, 8.12 up to 17. The page **Backup and restore** refuses a dump that is too new for the Redis here. Only a restore of everything changes the series, and only of an empty Redis (section 8.7).

The same code makes the container again when the page **Updates and clean-up** brings a patch of Redis (`internal/backupops/redis_image.go`, [ADR-020](decisions/ADR-020-live-stats-and-server-care.md)). It takes the lock of the jobs, so no backup and no restore works meanwhile. It writes the users into their file, holds back the writes of the applications for as long as it counts what is there, and starts the new version with the same data, in the Docker networks that the container was in, also those that the owner joined it to. When that does not start, or users, functions or keys are missing, the version of before runs again. The output of the job then ends with the last 50 lines that the new one wrote; what stands there in quotes is hidden, because it can be a setting or data. When the version of before does not run either, the job says that Redis may not work now. `/var/lib/redgres-backup/private/redis-image.json` holds both images and what was counted, from before Redis is stopped until it works again. After a power cut the next look for updates goes by it: Redis runs again with all it had, and the patch is offered once more when it was not finished. A Redis whose compose file was changed, or which keeps its users in another place, is not touched.

The commands below do it by hand, on a server where Redgres does not run. The two ways do not mix: when `/var/lib/redgres/redis/data` has a folder `swap.*`, the job was cut off and ends its work at the next start of the server.

Redis ignores an RDB file when it starts with `appendonly yes`, so the file is loaded once without it. The users come from the set, except `default`, whose password belongs to this host. If `/etc/redgres/redis.conf` has no `aclfile` line, run `sudo ./deploy/install.sh redis-acl-persist` first.

```bash
COMPOSE="docker compose -f /etc/redgres/redis-compose.yml"
DATA=/var/lib/redgres/redis/data
$COMPOSE down
mv "$DATA" "$DATA.before-restore"
install -d -o 999 -g 999 -m 0750 "$DATA"
install -o 999 -g 999 -m 0600 "$SET/redis.rdb" "$DATA/dump.rdb"
{ grep '^user default ' "$DATA.before-restore/users.acl"
  sed '/^user default /d' "$SET/redis-users.acl"; } |
  install -o 999 -g 999 -m 0600 /dev/stdin "$DATA/users.acl"

$COMPOSE run --rm --detach --name redgres-redis-load redis redis-server --dir /data --appendonly no --save ''
load() { docker exec redgres-redis-load redis-cli "$@"; }
until load INFO persistence | grep -q '^loading:0'; do sleep 1; done
load DBSIZE
load CONFIG SET appendonly yes
until load INFO persistence | grep -q '^aof_rewrite_in_progress:0' &&
      load INFO persistence | grep -q '^aof_rewrite_scheduled:0'; do sleep 1; done
load INFO persistence | grep '^aof_last_bgrewrite_status:ok'    # must print the line
docker stop redgres-redis-load
$COMPOSE up --detach
```

Compose warns about orphan containers and a network still in use, because pgAdmin and Redis Insight belong to the same project. Ignore both warnings and do not use `--remove-orphans`.

Redis is only in the network `redgres` now. When websites have a [network of their own](OPERATIONS.md#redis-for-containers) with Redis, join it to each of them again.

`up` starts Redis with the user file, so check it: `docker exec redgres-redis redis-cli PING` must answer `NOAUTH`, and the Redis users page must list the users of the set. Remove `$DATA.before-restore` when you are satisfied.

The users have the passwords from the time of the backup, while the vault still holds the newest ones. For a user that was rotated or deleted in between, Redgres has no password that works, and does not show the other one: rotate it, and update its application.

### 8.5 Restore the Redgres control state

This brings back the owner account, sessions and audit log as they were. The owner password is the one from the time of the backup.

```bash
DB_FILE=/var/lib/redgres/redgres.db
systemctl stop redgres
for f in "$DB_FILE" "$DB_FILE-wal" "$DB_FILE-shm"; do [ ! -e "$f" ] || mv "$f" "$f.before-restore"; done
install -o redgres -g redgres -m 0600 "$SET/redgres.sqlite" "$DB_FILE"
systemctl start redgres
```

Sign in, and check the audit log. API keys that were deleted after the backup work again, as long as the owner password was the same: look through them under **API and MCP** and delete them once more. Use a Redgres version that is not older than the one in the manifest.

The [second step at sign-in](OPERATIONS.md#second-step-at-sign-in) is as it was at the time of the backup, too. On the same server the app and the recovery codes from then fit again, also an app on a phone that is lost and codes used since then: turn it off and on again in **Settings**. On another server the file that opens its key is not there, so no code of the app fits: sign in with a recovery code from then, and turn it off and on again. When nothing that you have fits, run `sudo /opt/redgres/current/redgres two-step off`, and turn it on again.

### 8.6 After a restore

Check that applications can connect, reveal one project password (this proves the vault key), and run `systemctl start redgres-backup.service` so that a set of the restored state exists. While a database that was put aside by hand is there, that service and the automatic runs end with an error, because a closed database cannot be saved. All others are in the set, and `redgres backup status` names the one that is not. Change DNS or firewall rules only after that.

For each drill record the date, backup set ID, target host, tool versions, duration, checksum result, database and table counts, Redis key and user counts, the vault reveal, the Redgres sign-in, failures, and who approved it.

### 8.7 What the restore of everything does

`redgres restore` unlocks a file into `/var/lib/redgres-backup/private/everything/files`, shows a plan and writes the order `order.json` beside it ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md), points 20 to 24). `redgres-restore.service` does the work (`internal/backupops/everything_*.go`). Before each change it writes `record.json`, so after a kill or a power cut the next start goes on with what is not done.

The order of the work, and why:

1. It looks at the file and at the server once more, now under the lock of the jobs. Until here nothing is changed.
2. An empty Redis of an older series becomes 8.12 when only that can read the file.
3. The vault key of the old server takes the place of the present one, passwords that are saved here are encrypted with it, and `redgres.service` starts again, because it reads the key only at its start. All saved passwords arrive after that.
4. Redis: data, users and their saved passwords. It comes before the databases because it takes minutes and ends everything when it fails.
5. All logins, then their memberships among each other. A login that is here already stays as it is.
6. The databases, one after the other. One that fails is named and does not stop the others. The same goes for one that the old server had and that is not in the file: it could not be saved (`missing` in the inventory), or somebody made it without Redgres or it could not be described (`outside`). The plan names both already, each with its own reason (`backup_missing`, `outside`). Extensions come back as in 8.2, except that there is no present database to compare with: those that the page **Extensions** does not list are made only when root agreed. An extension whose package is missing keeps its databases away, and the plan names it. What PostgreSQL loads at its start does not come along: `pg_stat_statements` is on again, but its views give an error until **Restart PostgreSQL** on the page **Extensions**.
7. The audit log of the old server, before that of this one and at most as long as a log can be. When its newest event is here already, because the same backup was brought before, it does not come twice. Then `backup.restore.everything`.
8. The account. Sessions, API keys and the setup link of this server end with it.

A file can be **without Redis or without the records** of the old server, because they could not be saved ([ADR-034](decisions/ADR-034-what-one-failure-costs-and-several-backups-a-day.md)). The plan says so with the reason before anything begins. Then step 4, or steps 7 and 8, are left out: the Redis of this server stays as it is, and `redgres setup-link` makes a new account. The end names the part with `backup_missing`, and the command ends with 0. A file that lacks a part and does not say so in its inventory is damaged and is refused.

Nothing else comes out of the old control state. It is read by a program that runs as `redgres`, because the file is foreign and the reader is large.

**When it cannot go on,** because the disk is full, Redis cannot take the data, no database came back, or root ends it with the ID of the order in `private/everything/stop`, it removes what it made, puts the vault key back and leaves an empty server. A Redis that became 8.12 stays 8.12, because an older one cannot read its files any more. A PostgreSQL that does not answer, also one that crashed and is back after seconds, or a job that holds the lock is tried again five times first. What such a try left of a database, by `journal.json` of 8.2, is removed before the next one begins. From step 7 on nothing is taken back: a step that fails five times is left out.

The job does not end while an order is open, because nothing else would start it again. When it can neither go on nor clean up, for example because it cannot write `record.json` on a full disk, it tries again once a minute, and `journalctl -u redgres-restore` says why. The same goes for settings in `/etc/redgres/redgres.env` that are wrong: it reads them again each time. When one of the two holds it up and nothing has moved for a minute, the window of `redgres restore` says which. On a full disk make room first, because the order to end the restore has to be written there.

**What the end says.** "Everything is back" stands there only when nothing is missing. When the log or the account did not come along, the record says so in `parts`, with the reason: the step failed five times, the old log cannot be read, somebody made another account meanwhile, or root did not type the password of the old one. The account is not named when it is here already from an earlier restore of the same backup, still with its old password. When only databases are away that were made without Redgres or could not be described, it is "Everything in the file is back", with their names below, and the command ends with 0: they are no failure, but they are only on the old server. Single things that were left out (`left_out`), such as an event trigger, count too, as in "Everything is back, except 3 things"; they do not change how the command ends. The command, the first page and Overview name the same things with the same reasons; of single things the first page only says how many. How to sign in goes by whether the old account is really here. If it is not, and this server has an account, that one counts, and `redgres create-owner --generate --replace` gives it a new password; if it has none, `redgres setup-link` makes a link for one.

**The unlocked files** and a file that was sent to the first page go at once when everything in them is back. Otherwise they stay for a day, so that a missing database can be added, for example after its extension was installed on the page **Extensions** or in a shell. After that the next backup or restore removes them. `record.json` stays: it says that these files belong to this server, and without it single databases cannot be added. With it they can, also when nothing else of the file is left here, for example because all keys of Redis had an expiry time. When something of the file came back and the server is empty again, the same file can be restored as a whole once more. How all of it came here, over the first restore and those that added a database, stays in `/var/lib/redgres-backup/moved.json` for Overview and the first page.

## 9. DROP gate catalog (schema v1)

`redgres backup run` writes this catalog. This section freezes the filesystem manifest types used by `backup.EvaluateDropGate` ([ADR-011](decisions/ADR-011-drop-backup-gate.md)). There is no SQLite backup table. The catalog jail is `REDGRES_BACKUP_CATALOG`. The only manifest the gate reads is jail-root **`current.json`**; artifact files referenced by that manifest also live below the jail. `status.json` next to it records the last run for `GET /api/v1/backup` and has no influence on the gate. Clients never supply a path.

Required identity: `schema_version` = 1; `backup_set_id` 32 lowercase hex; `completed_at` RFC3339Nano; `cluster.system_identifier` decimal string of `SELECT system_identifier FROM pg_control_system()` ([17](https://www.postgresql.org/docs/17/functions-info.html), [18](https://www.postgresql.org/docs/18/functions-info.html), [19](https://www.postgresql.org/docs/19/functions-info.html)).

Required PostgreSQL artifact for DROP of database `D`: `kind=postgres.database`, `name=D`, `sha256` 64 lowercase hex, `size_bytes` ≥ 0, `path` relative and jail-local via `internal/securefile`. `restore` speaks for the artifacts of this kind only.

A dump that did not pass its restore test has the kind `postgres.database.unverified` with the same fields. The gate matches the exact kind, so such a dump never opens it, in this release or an older one. Schema v1 is unchanged: `kind` always was free text, and manifests written before this kind existed are read as before.

Off-host: `off_host.completed=true` and `completed_at` ≤ `copied_at` ≤ evaluation `Now` for this set. A copy that Redgres sent stands in its own record, not in the manifest: it counts when it is complete, is of exactly this set, and its file holds the database. Off-host age is not a second 24h window. No transport credentials on the manifest.

Restore evidence: `restore.isolated=true`, `restore.outcome=succeeded`, `restore.backup_set_id` equal, and `completed_at` ≤ `restore.completed_at` ≤ evaluation `Now`; restore evidence must also be ≤30d old. Evaluation `Now` must be non-zero (fail closed).

`completed_at` must not be in the future and must be ≤24h old at evaluation time. `ParseManifest` reads at most 8 MiB, accepts at most 1024 artifacts before typed allocation, requires valid UTF-8 and well-formed JSON surrogate pairs, requires exact case-sensitive root/nested schema keys, rejects duplicate keys, and bounds JSON depth/tokens plus artifact kind/name/path, system identifier, restore evidence, and Redgres identity text. Fail closed on missing fields, extra JSON, case aliases, traversal (`..`, absolute, NUL, `?`, `#`, `%`), oversized input, or identity mismatch. Truncate and row-delete stay ungated. Optional empty `redgres.version` / `redgres.compatibility_policy_revision` do not fail DROP evaluation. Redis/SQLite artifacts are optional for this predicate. `EvaluateDropGate` remains a pure manifest predicate and does not read artifact bytes. After that predicate allows HTTP DROP, `backup.VerifyPostgresDatabaseArtifact` requires exactly one matching `postgres.database` artifact, opens the existing regular file without creating paths or following symlinks, streams its bytes with request cancellation, rechecks file identity, and verifies exact size plus lowercase SHA-256 before terminate/`DROP DATABASE`. Missing, replaced, non-regular, wrong-size, or wrong-hash artifacts fail closed as a secret-safe `503`.

A set is valid for DROP for 24 hours. A run takes time, so also with one every day the gate can be closed for a while around it, and with fewer days, or with automatic backups off, it is closed most of the time. **Back up now** or `systemctl start redgres-backup.service` opens it again when copies go to another place (section 5). Without that, the owner downloads the newest backup on the page **Backup and restore** and confirms that they have the file ([ADR-025](decisions/ADR-025-backups-to-take-away-and-bring-back.md)).
