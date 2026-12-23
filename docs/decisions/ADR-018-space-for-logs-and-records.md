# ADR-018: How much space logs and records may take

Status: Accepted
Date: 2026-12-23

## Context

A full disk stops PostgreSQL. On an installed server these grew without a size limit: the logs of the three containers (Docker's default), the logs of PostgreSQL and PgBouncer (a weekly rotation without a limit, and none at all on a minimal Ubuntu, which has no `logrotate`), and the copies `rsyslog` keeps of the journal. The journal itself takes up to 4 GB. The audit log had fixed limits that the owner could neither see nor change.

## Decision

1. **Two choices in Settings.** How much space the logs of the server may take (256 MB, 512 MB, 1 GB, 2 GB, 5 GB; 1 GB unless chosen) and how long the audit log is kept (30, 90, 180, 365 days; 365 unless chosen, and never more than 100,000 entries). Beside them stands what is used now. Health and backups shows how much of the disk is free.
2. **A root job shortens the logs, not the web process.** `redgres logs tidy` runs every hour, and at once after a new choice. It is the same binary in a sandbox of its own, started by systemd, and it only knows a fixed list of logs: the journal; `/var/log/postgresql`; `syslog`, `auth.log` and `kern.log` in `/var/log`. The logs helper of ADR-016 stays without the right to write.
3. **The web process can only pick from the list.** It writes the chosen number to `/var/lib/redgres/log-limit`. The job takes a listed number and treats everything else as the default. The smallest choice is a floor on purpose: whoever takes over the web process cannot have the traces deleted.
4. **Shares.** Half for the journal, a quarter for PostgreSQL and PgBouncer, a quarter for the copies of `rsyslog`. The oldest go first. A single file that grew past an eighth of its share is cut to its newest part, with the file names `logrotate` uses, so both can work side by side and the pages of the console follow as before. Only that newest part is copied, so the job also works when one file has nearly filled the disk. The copy notes in a file attribute, `user.redgres.origin`, where it was cut, so a page that follows the log neither repeats nor skips a line. A line cut in half is dropped, because the console could not recognise half a password.
5. **The configuration of the system stays as it is.** No drop-in for `journald`, no changed rule of `logrotate`, no `/etc/docker/daemon.json`. Removing Redgres leaves nothing behind that would limit the logs of others.
6. **Containers limit themselves**: 10 MB per file, three files, in the compose files Redgres writes.
7. **A lower choice deletes records, so it asks for the owner password** and is itself an audit entry that names the old and the new value. A higher one does not. API keys may read the figures and never change them: a key must not be able to shorten the record of what it did.
8. **Kept in the state database, in a table outside the numbered migrations**, for the reason in `internal/changes`: a rollback to an older release must still open the file. Such a release uses its fixed limits. The file for the job is written inside the transaction, just before the commit; when the commit fails the old number goes back, and every start of Redgres writes the stored one again.

## Consequences

- The limit can be passed for up to an hour. What writes gigabytes within minutes can still fill a disk; Health and backups then shows it.
- Logs of the system that Redgres did not create are shortened too, because they fill the same disk. The upgrade notes say so. An owner who does not want that turns `redgres-logs-tidy.timer` and `redgres-logs-tidy.path` off.
- `journald` writes files of up to 128 MB and removes only whole ones. The newest finished one always stays, so at the smallest choice the journal can take more than its share. Journals of other machine IDs, left by the image a server was made from, go first.
- A file with the date in its name counts as in use and is shortened, never deleted. With many of them in `/var/log/postgresql` that share can be passed.
- The job opens nothing through a link. Where `/var/log/postgresql` is one, those logs are neither shortened nor counted; the job says so and ends as failed.
- Cutting a file that a process holds open can lose the lines written in the instant between copying and cutting, as with `copytruncate` of `logrotate`.
- Whoever takes over the web process can lower the limit to 256 MB and the audit log to 30 days in the state file it owns anyway. The journal keeps its own record of openings of the terminal.
- Backups keep their own rule ([BACKUP_RECOVERY.md](../BACKUP_RECOVERY.md)), `REDGRES_BACKUP_KEEP`.

## Alternatives

- **`logrotate` with a size.** It would have to be installed, its rule for `/var/log/postgresql` belongs to the PostgreSQL packages, and a second rule for the same files is an error to it. Its copy needs the full size of the file again.
- **Giving the web process the right to delete logs.** It would let a fault in it remove its own traces.
- **`SystemMaxUse` in a drop-in for `journald`.** It changes the system for everything on it, needs a restart of `journald`, and would stay behind or change again on removal. The same holds for `SystemMaxFileSize`, which would keep the journal closer to a small share.
