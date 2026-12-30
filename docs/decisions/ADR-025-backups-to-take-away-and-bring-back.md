# ADR-025: Backups to take away and to bring back

Status: Accepted
Date: 2026-12-25
Changes: [ADR-011](ADR-011-drop-backup-gate.md) (points 8 and 17), [ADR-022](ADR-022-one-command-install.md) (point 21), [ADR-023](ADR-023-saved-redis-passwords.md) (the vault key in the file, point 5), OPS-004
Changed by: [ADR-027](ADR-027-the-owner-chooses-when-backups-run.md) (when backups run and for how long they are kept is the choice of the owner: points 4 to 6, 17 and 25), [ADR-028](ADR-028-extensions-of-postgresql-from-the-console.md) (point 15: every extension that the console offers may be made with full rights), [ADR-034](ADR-034-what-one-failure-costs-and-several-backups-a-day.md) (point 4: a backup by hand that has to delete older ones asks for the password; point 5: a backup can be without Redis or without the records of Redgres; point 6: what is kept), [ADR-030](ADR-030-copies-away-from-the-server.md) (points 8 and 9: Redgres sends the same file to another place by itself, and keeps a password for that)

## Context

Redgres saves all databases, Redis and its own records every night and restores the copy as a test. The owner asked for what is missing: a backup that can be downloaded, a restore without a page of commands, and one file that brings everything to a new server.

What makes this hard:

- A project's password is with an application, so a project can put code into its database. Whoever restores a dump runs that code. The runbook restores as the PostgreSQL superuser.
- After a run the folder of a backup belongs to the account `redgres`, so the web process can exchange a backup together with its checksums.
- A file with everything is worth as much as the server.
- PostgreSQL's own programs had faults that let a prepared archive run code as the account that reads it (CVE-2026-116314, fixed in 18.7 and 17.12; 19.0 is not on the list of affected versions).

The first draft was tried out on real servers and attacked from three sides (security, operation, owner). What follows is the result.

## Decision

### The rule behind everything

1. **Whatever stands in a backup is foreign**, on this server and in a file. Nothing in it gets more rights than one project has, no SQL from it runs as superuser, and root does not trust its checksums, only that they fit. So it does not matter who could have changed a backup, no backup needs a second record of root, and the ones from before 1.4.0 can be used as well.

### What the owner gets

2. **A page "Backup and restore"** (`/backups`, called "Backups" in 1.4.0) takes the place of "Health and backups". The state of the services is on Overview, and the disk space moves to Live stats. The page lists the backups on this server, says what is wrong if something is, and has **Back up now**, **Restore**, **Download**, **Delete** and **Upload a backup**.
3. In the console it is always "a backup", never "a set".

### Making and keeping

4. **Back up now** needs no password: it only adds something. The console writes a request, a systemd path unit starts the same job as the timer. Between the end of one run by hand and the next lies a pause, ten minutes or as long as the run took. The page shows the step ("Saving the databases, 3 of 12"), not a percentage, and a run can be stopped.
5. **A backup gets an inventory**, `inventory.json`: what a new server has to know (versions, databases with owner, size, encoding, locale, limits, settings, grants and extensions, their roles with password verifiers, the rows of the vault as they are, encrypted). The manifest stays schema v1, so 1.3 can still read it. The inventory, the Redis dump and users and the copy of the control state are handed to the account `redgres` like the dumps of projects: it can read all of that from the running services today. What belongs to the PostgreSQL superuser stays with root and is only named.
6. **Kept are** the newest backup of each of the last `REDGRES_BACKUP_KEEP` days that have one and the two newest of all, and as before the newest that passed its test and the newest good one of each database. The last good backup of a **deleted** database stays for 30 days.
7. **Delete** removes one backup, with the owner password. The newest one that passed its test cannot be deleted, and the last one of a deleted database only after a second question.

### Download

8. **One file, locked with a password that the owner chooses for it**, in the format of [age](https://age-encryption.org/v1) (scrypt, 2^17), and in it a plain `tar`. It can be opened without Redgres: `age -d -o backup.tar FILE`, then `tar -xf backup.tar`. Redgres does not keep this password. A finished download of the current backup counts as the copy outside this server that deleting a database asks for, when the owner confirms having the file.
9. **The web process makes the file while it is sent**, from what it can read (point 5), and nothing is written to the disk. No root helper and no switch are needed, because the file holds nothing that this process cannot get today. Databases and roles that somebody made by hand as superuser are not in it; the page names them. Since 1.6.0 the page of such a database shows the command that hands its role over ([ADR-009](ADR-009-postgres-adoption-and-extensions.md)); it is in the file, and can be restored, from the next backup on.
10. The file holds the databases, their users and passwords, Redis with its users, the vault key, and the copy of the control state. **It never holds** the domain and its tokens, certificates, the administrator passwords of this server, or its addresses.
11. The exact size is known before, a break ends the connection and never the answer, and the page says itself whether the file was sent completely. A broken download starts again from the beginning. It is asked for with the owner password in a POST, which gives a ticket for this session, for 60 seconds and one use. Not on an address that others can read along (port 8989).

### Restore a database

12. **Two ways, the harmless one first.** *Beside the present database* makes a copy, `NAME_from_YYYYMMDD`; the application notices nothing, and the owner can look and take back single rows. *In place of the present database* then also exchanges the names; the present one stays as `NAME_before_YYYYMMDD`. A copy can be put in place later, and an exchange can be undone. A database that was deleted comes back under its name with its user and password.
13. **A root job does it.** The web process checks the owner password and writes a request: which backup, which database, which way. The job checks everything again. It needs PostgreSQL 19.0, 18.7 or 17.12, or a newer patch of these, room for the restored database with its real size and a reserve, and a database whose owner `redgres_admin` belongs to. The page says these things before the password is asked.
14. **`pg_restore` runs as a login that has rights in the copy only**, not even those of the project. The login `redgres_restore_<hex>` is made for this one restore, owns the empty copy and is a member of nothing. The program runs in the sandbox of the restore test, as the account `redgres-restore`, without a network. Its only way out is a socket file; the job behind it lets only this login into this database and nowhere else. Afterwards the job ends the login's sessions, hands everything over to the project role, and removes the login.
15. **What needs more rights is left out and named.** A rehearsal without data shows which entries of the dump a login without rights cannot restore: event triggers, subscriptions, functions in C and a few more. Only these kinds may be missing. If anything else fails, nothing is restored. Extensions that need the superuser are made by the job, by name only: the ones that the live database has, or, when it was deleted, the ones that the installed PostgreSQL calls trusted. Since 1.5.0 also every extension on the list of the console that the inventory of the backup names, whatever the database was ([ADR-028](ADR-028-extensions-of-postgresql-from-the-console.md), point 13).
16. **The exchange** pauses the pool in PgBouncer, renames both databases in one transaction while sessions are ended, and lets the pool go on. Either both names change or none. Both names and OIDs are written down before, so that after a power cut the job sees from PostgreSQL what happened, and goes on or cleans up. The clean-up drops a database only if name and OID are the ones it wrote down, and never one with a live name.
17. **A kept database** belongs to `redgres_admin`, lets no application in, and is left out of the nightly backup. It is deleted with password and name, but without the gate of ADR-011: root's record says that it is only there because of a restore. A project has at most three.
18. **Redis** can be brought back as well, all keys together. Its users and passwords stay as they are, the present data is kept beside until the owner deletes it, and Redis is away for some seconds.

### A file that comes back

19. **"Upload a backup"** (called "Open a file" in 1.4.0) takes a downloaded file into the console, in pieces of at most 8 MiB, so that it also works through a proxy and goes on after a break. With the file's password it is opened in the web process, checked to its end and put into a folder beside the backups. It stands in the list for a week and can be used like the others. Since 1.6.3 it goes on after a break only when the file begins as the one on the server does. Before, name and size decided, and those are the same for two downloads of one backup, which are locked differently: the mixture could not be opened.
20. **Restore everything on a new server.** The first page offers "Restore from a backup file" beside "Create account". The browser sends the locked file. Its password is typed on the server, because the first address is not encrypted: `sudo /opt/redgres/current/redgres restore`. The command also takes the name of a file, for those who copy it with `scp`.
21. **Only root starts it, and only on an empty server:** no project database, no key in Redis. An account that was already made is replaced after a question. The account of the old server comes along when its password, typed on the terminal, fits; otherwise root gets a new setup link. So the rule of ADR-022 holds: the first account comes from something that only root can do.
22. The command opens and checks the whole file, shows what is in it, what does not fit and why, and asks. From then on a unit of systemd does the work; the terminal only shows it and can be closed. After a restart of the server it goes on by itself, because the opened files lie in a folder of root. **One database that cannot come back does not stop the others.**
23. It uses the inventory only through a closed list of things: logins with fixed attributes and no membership outside the file, databases as in points 14 and 15, extensions by name after they were shown to root, the Redis dump and users except `default`, the vault key, the audit log. API keys, sessions, switches, open work and the domain do not come along. The new server keeps its own administrator passwords, addresses and settings, and PostgreSQL stays closed to other computers.
24. An empty Redis is changed to the newest series, today 8.12, when its own cannot read the file. This is the only way in which Redgres changes the series of a Redis ([ADR-026](ADR-026-newest-versions-by-default.md)). A newer PostgreSQL or a newer Redgres in the file is refused before the first change.

### Order among the jobs

25. Backup and restore share one lock in a folder of root. The nightly run waits for it and goes first over one by hand; a restore waits for a backup and says so, and the backup can be stopped. While a restore runs, updates, restarts and a rollback of Redgres are refused by name, and it does not begin while one of them runs. A patch of Redis takes the lock as well: it waits for a backup, and is refused while a restore works.

### Who may do it

26. API keys and MCP read the state of the backups, as today. Everything else here is for the owner in the console: a backup holds every password of this server.
27. Installations with `--app-only` have no backups. The page says so.

## What it costs, and why this is acceptable

- **Whoever takes over the web process** can order a backup or a restore, delete backups, and learns the password of a file that is made or opened meanwhile. It can already read, change and delete the data of all projects and delete backups. It gets no right on the server and none of the superuser's databases.
- **The password proves who locked the file, not that the old server was clean.** That is why point 1 holds for a file as well.
- **A restore needs room** for the whole database a second time, and applications get one error on their connection when the names are exchanged; the pause was under half a second in the trial.
- **The file is not the whole server.** Files that applications keep on the disk are not in it, and the page says so.

## Alternatives

- **An unencrypted ZIP, as other panels offer.** It lies in the download folder with every password in it.
- **A root helper that makes the file, behind a switch.** Safer only for databases made by hand, which are now left out instead. It cost a helper, a second hash of the owner password, and a command before the first download.
- **A login that is a member of the project role.** In the trial a hostile dump changed the project's password, closed the live database for writing and ended the application's sessions.
- **A fixed list of what to leave out.** The table of contents does not show the language of a function or who gave a right.
- **Taking the control state over as it is.** It brings back sessions, deleted API keys, and switches from a file that somebody else may have made.
- **A copy of the whole disk.** The provider's snapshot does that better.
