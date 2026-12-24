# ADR-015: Reading and changing data from the console

Status: Accepted
Date: 2026-12-23

## Context

The owner wants to see and change project data in Redgres itself: tables and rows in PostgreSQL, and keys and values in Redis. Until now the console could page through rows, delete rows by primary key, empty a database and drop it. Each of these was a server environment switch, default off. Redis key browsing was a non-goal.

## Decision

1. **Scope.** The console reads and changes *data*: rows, and Redis keys and their values. It does not run SQL or Redis commands that someone typed, and it does not change table structure. Those stay in pgAdmin and Redis Insight. The Redis non-goal in the charter is withdrawn.
2. **Off until the owner turns it on.** Six switches: edit and add rows, delete rows, empty tables, drop databases, edit Redis keys, delete Redis keys. Each starts off. Turning one on in the console needs the owner password; turning it off does not. Both are audited.
3. **The server has the last word.** `REDGRES_FEATURE_*` set to on or off fixes a switch; the console then shows it and cannot change it.
4. **Every change warns first.** Edits are collected in the page and listed as old and new values. Nothing is sent before the owner confirms that list with the owner password. Adding a row overwrites nothing and needs no password. Deleting, emptying and dropping keep their typed name and password.
5. **Nobody's change is overwritten unseen.** A row is addressed by the version that was read (database, table, the file that holds it, `ctid`, `xmin`), so tables without a primary key work as well, and a row that changed or moved in the meantime is refused. A Redis value is compared with the type and value that were read, inside `WATCH`/`MULTI`.
6. **All or nothing.** The changes of one confirmation run in one transaction.
7. **Data stays out of the records.** The audit names the database, table, columns and counts, and for Redis the type and the first part of the key name. It never holds a value, a row version or a complete key name, because key names can contain session tokens. The first part of a key name is recorded only when it is a short word in one case; a name written in plain letters fits too and is then recorded.
8. **No schema migration.** The switches live in a table that is created when it is missing. An older release refuses a state file with a newer schema version, so a numbered migration would block the rollback to it.

9. **Project data is touched only as the project role.** PostgreSQL runs code of the project (casts, triggers, defaults, checks, row policies, index expressions) with the rights of whoever reads or changes a row. If that were the administrator of Redgres, anybody who can change a project database could take over the cluster by waiting for the owner to open a table. So Redgres signs in as the role that owns the database, with its saved password, and refuses when it cannot. `SET ROLE` inside the administrator session was rejected, because a function can switch the role back.

## Consequences

- A database without a working saved password can be listed but not browsed until its password is rotated, and PostgreSQL has to accept the project roles from the address of Redgres.

- An owner session plus the owner password is now enough to turn on destructive actions. An operator who does not want that sets the environment switches to `false`.
- After a rollback to an older release only the environment switches count, so everything is off by default again.
- Dropping a database keeps its backup gate ([ADR-011](ADR-011-drop-backup-gate.md)).
