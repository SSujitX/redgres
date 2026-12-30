# ADR-018: How much space logs and records may take

Status: Accepted
Date: 2026-12-23
Changed: 2026-12-24, after a security review: a journal of its own for Redgres (point 9), and a lock against `logrotate` (point 4); the file names of AlmaLinux (points 2 and 4); 2026-12-30: how `journalctl` counts (Consequences)

## Context

A full disk stops PostgreSQL. On an installed server these grew without a size limit: the logs of the three containers (Docker's default), the logs of PostgreSQL and PgBouncer (a weekly rotation without a limit, and none at all on a minimal Ubuntu, which has no `logrotate`), and the copies `rsyslog` keeps of the journal. The journal itself takes up to 4 GB. The audit log had fixed limits that the owner could neither see nor change.

## Decision

1. **Two choices in Settings.** How much space the logs of the server may take (256 MB, 512 MB, 1 GB, 2 GB, 5 GB; 1 GB unless chosen) and how long the audit log is kept (30, 90, 180, 365 days; 365 unless chosen, and never more than 100,000 entries). Beside them stands what is used now. Health and backups shows how much of the disk is free.
2. **A root job shortens the logs, not the web process.** `redgres logs tidy` runs every hour, and at once after a new choice. It is the same binary in a sandbox of its own, started by systemd, and it only knows a fixed list of logs: the journal of the system; `/var/log/postgresql`; `syslog`, `auth.log` and `kern.log` in `/var/log`, on AlmaLinux `messages`, `secure`, `cron` and `maillog`. The logs helper of ADR-016 stays without the right to write.
3. **The web process can only pick from the list.** It writes the chosen number to `/var/lib/redgres/log-limit`. The job takes a listed number and treats everything else as the default. The smallest choice is a floor on purpose. A floor alone protects no traces: whoever can write enough pushes the older lines out, so point 9 belongs to it.
4. **Shares.** Half for the journals, a quarter for PostgreSQL and PgBouncer, a quarter for the copies of `rsyslog`. The oldest go first. A single file that grew past an eighth of its share is cut to its newest part, with the file names `logrotate` uses, so the pages of the console follow as before. Only that newest part is copied, so the job also works when one file has nearly filled the disk. The copy notes in a file attribute, `user.redgres.origin`, where it was cut, so a page that follows the log neither repeats nor skips a line. A line cut in half is dropped, because the console could not recognise half a password.
   - **The job and `logrotate` never work at the same time.** Side by side they lost the newest lines: one emptied a log while the other still copied it. `logrotate` holds a lock on its state file (`/var/lib/logrotate/status`, on AlmaLinux `logrotate.status` beside it) while it runs and gives up when it cannot have it. The job looks at the sizes without the lock. Only when something must go it takes the same lock, without waiting, for the files alone and not for the journal. When `logrotate` has it, the files stay as they are until the next hour.
   - `logrotate.service` waits for the job (`Before=`), so it does not give up for the day. Only a `logrotate` that somebody starts by hand in that moment says that its state file is locked.
   - `logrotate` of AlmaLinux names an archive after its day, `messages-20261220`. The job counts and removes such archives like the others. What it cuts itself gets `.1`, `.2.gz` there too, where the console looks for the end of a log.
   - Two checks work without the lock: an archive that grew while it was copied is kept, and a log whose first archive was moved away within the last hour is left alone. Before the first run ever of `logrotate` there is no file to lock. As services the two still do not meet. Only a `logrotate` that somebody starts by hand in that moment, while the job shortens a file, can still cost the newest lines.
5. **The configuration of the system stays as it is.** No drop-in for `journald`, no changed rule of `logrotate`, no `/etc/docker/daemon.json`. The one file for `journald`, `/etc/systemd/journald@redgres.conf`, holds for the journal of Redgres alone. Removing Redgres leaves nothing behind that would limit the logs of others.
6. **Containers limit themselves**: 10 MB per file, three files, in the compose files Redgres writes.
7. **A lower choice deletes records, so it asks for the owner password** and is itself an audit entry that names the old and the new value. A higher one does not. API keys may read the figures and never change them: a key must not be able to shorten the record of what it did.
8. **Kept in the state database, in a table outside the numbered migrations**, for the reason in `internal/changes`: a rollback to an older release must still open the file. Such a release uses its fixed limits. The file for the job is written inside the transaction, just before the commit; when the commit fails the old number goes back, and every start of Redgres writes the stored one again.
9. **`redgres.service` writes to a journal of its own** (`LogNamespace=redgres`), which `journald` keeps below 32 MB. In the journal of the system the web process could push out everything older within seconds, the record of the terminal included. Now its noise only replaces its own lines, and none of them reach `rsyslog`.
   - Those 32 MB are always taken off the share of the journals, used or not. So the limit of the owner holds for all of it, and what the web process writes does not decide how much of the journal of the system stays.
   - **Redgres** and **System** in the console show both journals as one, old lines included. **Sign-ins** and the others read the journal of the system only, so the web process cannot write into them. On the server: `journalctl --namespace=+redgres -u redgres`. Without the option only starts, stops and the lines from before this change appear.
   - The unit gets this line only for a version that reads that journal. A rollback writes the old unit, removes the file for `journald` and leaves the lines for the next update.

## Consequences

- The limit can be passed for up to an hour. What writes gigabytes within minutes can still fill a disk; Health and backups then shows it.
- Logs of the system that Redgres did not create are shortened too, because they fill the same disk. The upgrade notes say so. An owner who does not want that turns `redgres-logs-tidy.timer` and `redgres-logs-tidy.path` off.
- `journald` writes files of up to 128 MB and removes only whole ones. The newest finished one always stays, so at the smallest choice the journal can take more than its share. Journals of other machine IDs, left by the image a server was made from, go first.
- `journalctl --vacuum-size` counts the files in use as well, though it removes only finished ones; that of Ubuntu 22.04 (systemd 249) counts only the finished ones. Up to 1.6.2 the job did not know that. It removed more than the choice of the owner asked for, up to the size of the files in use, and at the smallest choice sometimes every finished journal with the newest lines in it. Since 1.6.3 (2026-12-30) it adds the files in use and looks at what is left before it asks again.
- A file with the date in its name counts as in use and is shortened, never deleted. With many of them in `/var/log/postgresql` that share can be passed.
- The job opens nothing through a link. Where `/var/log/postgresql` is one, those logs are neither shortened nor counted; the job says so and ends as failed.
- Cutting a file that a process holds open can lose the lines written in the instant between copying and cutting, as with `copytruncate` of `logrotate`.
- Whoever takes over the web process can lower the limit to 256 MB and the audit log to 30 days in the state file it owns anyway. By writing it can push out its own journal, and the logs of PostgreSQL with statements that fail. The record of the terminal is in the journal of the system. The web process cannot write there, but like every program on the server it can make other services write, for example by connecting to SSH again and again. Who needs traces that nobody on the server can remove must send them to another computer.
- On a server that keeps its journal only in memory, the journal of Redgres creates `/var/log/journal`. From the next start on the journal of the system is then kept on the disk too, within the same limit.
- What the web process logs is no longer in `/var/log/syslog` (AlmaLinux: `/var/log/messages`).
- Backups keep their own rule ([BACKUP_RECOVERY.md](../BACKUP_RECOVERY.md)): `REDGRES_BACKUP_KEEP`, or the number of days that the owner chose in the console ([ADR-027](ADR-027-the-owner-chooses-when-backups-run.md)).

## Alternatives

- **`logrotate` with a size.** It would have to be installed, its rule for `/var/log/postgresql` belongs to the PostgreSQL packages, and a second rule for the same files is an error to it. Its copy needs the full size of the file again.
- **Giving the web process the right to delete logs.** It would let a fault in it remove its own traces.
- **`SystemMaxUse` in a drop-in for `journald`.** It changes the system for everything on it, needs a restart of `journald`, and would stay behind or change again on removal. The same holds for `SystemMaxFileSize`, which would keep the journal closer to a small share.
