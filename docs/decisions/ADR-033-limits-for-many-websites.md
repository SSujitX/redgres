# ADR-033: Limits for many websites, and how an update brings them

Status: Accepted
Date: 2026-12-28
Changed: 2026-12-30, what has no limit: the locks, all temporary files together, stored data (point 6, [note](#note-of-2026-12-30-what-has-no-limit))
Changed: 2026-12-30, room for clients that come at the same moment ([addition](#addition-of-30-december-2026-800-clients-that-come-at-the-same-moment))
Changes: [ADR-020](ADR-020-live-stats-and-server-care.md) (the page says when settings wait for a restart), [ADR-028](ADR-028-extensions-of-postgresql-from-the-console.md) (point 10: which waiting settings hold up a restart for an extension), OPS-001

## Context

Redgres is for one server with 10 to 20 websites. Up to 1.5.1 nothing was set up for that: PgBouncer took 200 clients in all and gave each database up to 20 connections, while PostgreSQL took 100 for everybody. With 20 websites of 40 clients each, most were turned away with "no more connections allowed". And when programs on port 5432 held every connection, the console did not get in either, which is when the owner needs it. Nothing ended a transaction that was opened and forgotten, and one query could fill the disk with temporary files, which takes every database down.

Servers that run already need this as much as new ones. But a restart of PostgreSQL is an outage that the owner chooses, and what the owner changed by hand is not Redgres's to change.

## Decision

1. **The numbers go by the memory of the server**, in two steps. The line is 4 GB, which is 3,500,000 kB as the kernel counts them.

   | | below 4 GB | 4 GB and more |
   |---|---|---|
   | PostgreSQL: `max_connections` | 100 (its default, not written) | 200 |
   | of these for the console, `reserved_connections` | 10 | 10 |
   | of these for root, `superuser_reserved_connections` | 3 (its default) | 3 |
   | **left for websites** | **87** | **187** |
   | PgBouncer: connections of a database and user, `default_pool_size` | 5 | 8 |
   | at most for one database, `max_db_connections` | 6 | 9 |
   | clients of all, `max_client_conn` | 1000 | 1000 |
   | clients of one database, `max_db_client_connections` | 400 | 400 |
   | clients of one user, `max_user_client_connections` | 400 | 400 |

   The last one is there because the user of a website may also name the databases `postgres` and `template1`, with 400 clients in each.

2. **The pools of all websites fit into PostgreSQL, also when all of them are busy.** PgBouncer has no limit for the sum. And when PostgreSQL refuses a connection, a pool that has none yet sends all its waiting clients away. So a pool does not grow for a busy website:
   - 4 GB and more: 20 websites × 8 = 160, and 2 with which PgBouncer asks for passwords (point 4) = 162, of 187. The other 25 are for programs on port 5432, and for a second user of a database: with one in each of the 20 it is 182.
   - below 4 GB: 17 websites × 5 = 85, and 2 = 87, of 87.

   Eight connections carry far more than eight clients, because a request holds one only while its transaction runs. More of them than the server has processors for do not make it faster.
3. **200 connections cost little memory while they are idle.** A connection that nobody uses takes no process: PgBouncer closes one after 10 minutes. PostgreSQL itself needs 7 MB more for the 100 places. Under load a connection took 1.7 MB of its own. What a query takes comes on top, with `work_mem` at its default of 4 MB for each sort: 162 of them that all sort at once are 920 MB, which a server with 4 GB survives. With 1 or 2 GB it would not, so those keep 100. PgBouncer took 50 MB with 800 clients.
4. **The console always gets in.** `redgres_admin` is a member of `pg_use_reserved_connections` and gets the 10 connections that nobody else does. PgBouncer asks for the password of a client as `redgres_admin` too, so it gets a pool of its own for the database `postgres` with two connections (`pool_size=2`): it could use up the reserved ones otherwise. That line has `max_db_connections=100`, a number that websites do not reach. This one counts for all users together, and every project may connect to `postgres`: with 2, a website with two long queries there would keep all others from signing in. Without it, the 9 of the table would count. Since 1.6.3 the questions go through a database of their own, `redgres-lookup`, with the same two numbers ([ADR-003](ADR-003-network-boundaries.md#2026-12-30-who-has-the-port), point 8). The line for `postgres` stays.
5. **A forgotten transaction ends after 10 minutes** (`idle_in_transaction_session_timeout`). It counts only while a transaction does nothing, not while a query runs, so a migration that works for an hour is not touched. Backups, restores and the job for extensions turned it off for themselves already, and so do `pg_dump` and `pg_restore`. A project can change it for its user.
6. **One process of PostgreSQL may take a tenth of the disk for temporary files**, at least 1 GB (`temp_file_limit`). Each connection is one, and a large query has some more, so there is [no limit for all of them together](#note-of-2026-12-30-what-has-no-limit). A project cannot lift this one. A restore sorts the indexes of whole tables in such files, so the login that the job makes for a restore has no such limit. The restore test of a backup runs in a cluster of its own. The commands for a restore by hand, which run as `postgres`, turn it off for `pg_restore`: it counts for a superuser, too. A project that builds an index of more than a tenth of the disk, also while it brings its data in, needs help from root: `ALTER ROLE … SET temp_file_limit`. The documentation has the command.
7. **Files that are open.** systemd gives a service 1024 of them, and PgBouncer needs one for every connection on both sides: 1000 + 162. Its unit gets `LimitNOFILE=8192` in a file beside it, on every system, because none of the packages sets it. In PostgreSQL each connection is a process with its own 1024, and it stays below that by itself, so nothing is set there.
8. **PostgreSQL comes back.** Its package for Debian and Ubuntu leaves it down when it ended by itself, for example after a full disk. A file beside the unit of the cluster starts it again after 30 seconds.
   - The comment in the unit of the package says that this would keep `pg_ctlcluster stop` from working. With `Restart=on-failure` alone it would: the unit ignores how PostgreSQL itself ended, but when it was stopped without systemd, nothing is left for `ExecStop`, and that counts as a failure. So the file tells the two apart by how PostgreSQL ended: `RestartForceExitStatus` has the codes and signals with which it ends by itself, and with `RestartPreventExitStatus=0` a stop that was asked for stays, by `systemctl`, by `pg_ctlcluster` or as the user `postgres`.
   - `on-failure` is for a start that failed, for example while the disk is still full. It is tried every 30 seconds. A start by hand does not wait for that.
   - `OOMPolicy=continue` belongs to it: when the kernel ends one process of PostgreSQL for lack of memory, the others recover by themselves, while systemd would stop them all.
   - The package for AlmaLinux restarts it itself, after five seconds. But it gives up for good after ten starts in two minutes, and a disk that is full for longer leaves PostgreSQL down also when there is room again. There the file has `StartLimitIntervalSec=0`, with `OOMPolicy=continue` for the reason above, and everything else stays as the package has it.
9. **An update brings all of this without a restart.**
   - PgBouncer: a line of `pgbouncer.ini` is changed only when it is exactly the one that Redgres wrote up to 1.5.1. A comment marks what was changed, and with it no update and no installation changes the numbers again. `max_db_connections` stays out where the owner gave a database or a user a pool of its own: it would count there, too, and make that pool smaller. The line `postgres` of point 4 is added in any case, unless there is one. Then `systemctl reload`, each time, because an update before may have ended between the two. The room for open files goes to the running process as well.
   - PostgreSQL: a file of its own, `conf.d/redgres-limits.conf`, with those settings that nobody chose yet. It is written once. Emptying it is a way to say no. The time and the temporary files count at once after a reload, the two numbers of connections from the next restart. The end of the update names them, and the page **Updates and clean-up** says it at PostgreSQL, where the restart is offered, until it was done.
   - Until that restart PostgreSQL takes 100 connections, and the pools can ask for more. They asked for more before, with 20 each.
   - A failure in this ends nothing: the update goes on and says that `--repair` tries it again.
10. **Nothing that could keep PostgreSQL from starting is raised.** More connections need more shared memory at the start, a few MB with the usual settings. Where `huge_pages`, `max_locks_per_transaction` or `max_pred_locks_per_transaction` were changed it can be much more, so `max_connections` stays as it is there. `redgres-limits.conf` is checked by PostgreSQL itself before it counts, and goes away when PostgreSQL finds a mistake in it.
11. **A repeated installation keeps `pgbouncer.ini`.** It wrote the whole file anew up to 1.5.1, and the numbers of the owner and the certificate of the domain with it. Now it adds only what is missing in one that Redgres wrote. One with nothing in it, which a power cut could leave up to 1.5.1, keeps PgBouncer from starting. An update writes that one anew, with the certificate of the domain, and open to other computers when it was.
12. **The two waiting numbers do not stop an extension.** The page **Extensions** refuses to restart PostgreSQL while other settings wait, because it could not promise the way back (ADR-028, point 10). `max_connections = 200` and `reserved_connections = 10` in `redgres-limits.conf` are left out of that, and count from that restart on.

**Prepared statements** work behind the pooler when the driver makes them with the protocol and gives them a name: `max_prepared_statements` is 200 in every PgBouncer since 1.24, and it follows only those with a name. Those that a program writes as SQL, with `PREPARE` and `EXECUTE`, belong to one connection and do not work in transaction mode. Until 1.6.0 this paragraph and the documentation of the console said that those of every driver work. Measured with PgBouncer 1.26.2 in December 2026, two kinds of program lose data there, often without an error:

- **Go with lib/pq** sends a statement without a name in one step and its values in the next. The second step can reach another connection: answers get mixed up, and rows land in the wrong table. With `binary_parameters=yes` both go in one step. pg8000 for Python does the same, and so do sqlx with its cache switched off and pgx with `describe_exec`.
- **PDO of PHP**, and so Laravel, clears a statement with the SQL command `DEALLOCATE` when PHP is older than 8.4 or its libpq older than 17. PgBouncer gave the statement another name, so the command fails and breaks the transaction, and `COMMIT` becomes a rollback that PDO reports as success.

In transaction mode PgBouncer has no setting against either. So the page of a database names both beside its URLs, and the documentation has the setting for each program. Since 1.6.3 (2026-12-30) the answers of the API name them too, in `pooled_unsafe_for`, and the tools for assistants say what to do about it: an assistant that writes the settings of a website never saw the page.

## Note of 2026-12-30: what has no limit

**Locks.** PostgreSQL has one table for the locks of all databases, with a fixed number of places: `max_locks_per_transaction`, times the connections and processes that it allows. With the 200 connections of point 1 that is 14,272 in PostgreSQL 17 and 18, which can take some more from a reserve, and 30,208 in 19. There is no limit for a role. One website that calls `pg_advisory_lock` in a loop, or makes thousands of tables in one transaction, takes all places. The other websites get `out of shared memory`, and nobody can sign in, also not over the ten connections of point 4.

1. **A setting does not help.** A larger table is full a little later, and it counts from a restart. So nothing is raised, and the owner is told in time.
2. **The check `locks`** (`internal/watch`) reports from 75% on, and from 90% on as serious. A dump of a database with thousands of tables can pass 75% for a while. A message goes out only after three looks in a row, as for the connections. The console names the database and the role that hold the most. The message leaves them out, as every message does.
3. **The page Activity shows who holds many** from half of the room on, and ends their connections ([ADR-035](ADR-035-what-postgresql-does-now.md#note-of-2026-12-30-when-there-is-no-room-for-locks)).
4. **Both work when no place is left.** The usual questions do not, because the lists of databases, roles and sessions need a lock themselves, and so does PostgreSQL when it reads a statement for the first time. The console therefore asks for the locks and sessions with functions that need none, on the connection that it keeps for the page. It asks them every minute, so that PostgreSQL knows them before the table is full. A console that starts in the middle of it gets no connection. Then `postgres_down` says with `locks_full` what is wrong, and a restart of PostgreSQL helps, which takes a second or two.
5. **One look takes 1 to 2 ms, and 60 to 120 ms with 22,000 locks.** PostgreSQL makes the list of all locks for it. While it copies them, which is the smaller part of that, no session gets a new place in the table.

**Temporary files.** Point 6 said "one query" at first. PostgreSQL counts them for each process. Every connection is one, and a parallel query has helpers that count on their own. A role may have 20 connections, so a website with many large queries at once can still fill the disk. Temporary tables that a program makes itself do not count.

**Stored data** has no limit. PostgreSQL knows none for a database or a role. A website that writes without end fills the disk for all. The checks `disk_databases`, `disk_backups` and `disk_system` report from 10% or 2 GB of free space on.

## Consequences

- With 20 websites of 40 clients each every request is answered, and the console signs in while PostgreSQL has no connection left for websites. `deploy/tests/vm/load.sh` tries it on every system in the rehearsal, after an update and its restart.
- A website whose requests each hold a transaction for long gets slower at 8 connections, where it could take 20 before. It was those that slowed the others. One that needs more gets a line of its own under `[databases]`, and `docs/OPERATIONS.md` shows it.
- Programs on port 5432 are not in the sum. A role holds at most 20 there, so ten such programs can use up what the pools need. The documentation sends applications to port 6432.
- More than 23 websites that all have work in the same 10 minutes are more than the sum allows at 4 GB, and more than 17 below it: the last of them gets errors. Who has them raises `max_connections`, which needs memory.
- **After a rollback** to 1.5.1 all files stay and work: 1.5.1 reads none of them and writes none of them in an update. The file of PgBouncer has only settings that the installed PgBouncer knows. Only a repeated installation with 1.5.1 writes `pgbouncer.ini` as it did. One thing does not work as before: 1.5.1 does not free the login of a restore from `temp_file_limit`, so the restore of a database with a very large index can fail there and call the backup damaged. The rollback does not change files of PostgreSQL, so `docs/OPERATIONS.md` says what to do.
- The uninstall removes both files beside the units.

## Alternatives

- **A reserve for the busy ones**, so that a pool of 8 grows to 16 when a request has waited for a second. This was built first. With 20 busy websites the first ones took all 187 connections, and four websites got nothing but errors.
- **Ten connections for each website.** 20 × 10 = 200 are more than 187. With 250 connections in PostgreSQL it would fit, for more memory and nothing that a website would notice.
- **Numbers in more steps**, for 8 and 16 GB. More connections do not make more memory useful: the copies of data do, and they follow the memory already (`redgres-memory.conf`). An owner with such a server and more websites changes two lines.
- **`max_user_connections` instead of `max_db_connections`.** The same for a project with one user. With a second user of the same database it would count twice.
- **`idle_session_timeout`** would also end quiet connections without a transaction. They cost little, and the pools of many programs do not expect it.
- **A restart of PostgreSQL in the update.** All websites would be away at a moment that nobody chose.
- **`ALTER SYSTEM`.** It wins over every file in `conf.d`, so it would undo what an owner writes there later.
- **Telling the owner how to make PostgreSQL restart**, instead of doing it. The night in which it ends by itself is when nobody reads it.

## Addition of 30 December 2026: 800 clients that come at the same moment

On small rented servers `deploy/tests/vm/load.sh` found 396 to 760 of its 800 clients at PgBouncer, although every request was answered. Measured with PgBouncer 1.26.2 on Ubuntu 24.04, with the processors limited and the clients on the same server:

| Processors | Until the last of 800 was in, while the others worked | Pages in 40 seconds |
|---|---|---|
| 2 | 7 s | 55,000 |
| 1 | 14 s | 25,000 |
| 0.6 | 25 s | 13,000 |

- **It is the processor.** PgBouncer works with one thread. A sign-in costs it 2.6 ms, most of that for the encryption, and the program about as much. The test looked after ten seconds and gave each connection 15, which was too early on a slow server. It now waits until all are there, and says how long that took.
- **It is not** the number of open files (8192, point 7), the limit of the kernel for waiting connections (4096), or the pool that asks for passwords: more connections there changed nothing.
- **The queue at the door was too short, too.** PgBouncer lets 128 connections wait until it takes them (`listen_backlog`). When more come at once, Linux drops them, and they knock again after one, three and seven seconds. With one processor up to 15 of 114 programs that connected during such a rush waited longer than a second, 2.5 at most. `listen_backlog = 1024` has room for all clients that PgBouncer takes, and none is dropped. The last client is not in earlier for it: that is the work above.

**What a website notices.** Nothing, while it keeps its connections open: 40 new ones take a fifth of a second. After a restart of PgBouncer or of the server all of them come back together, and the last one waits as long as the table says. A program that opens a connection for each request pays for it each time: the server then answers 50 to 110 requests of one query in a second, and 6,000 to 12,000 with connections that stay open. So the documentation of the console says to keep them open.

**An update** adds the line below `listen_port`, also where the owner changed the numbers, unless there is a `listen_backlog` already. PgBouncer reads it only when it starts, so it counts from its next restart. Nothing restarts it by itself: without that all is as before. The end of the update says so when the PgBouncer that runs has another number than its file (`SHOW CONFIG`). **After a rollback** the line stays. Every PgBouncer knows it.
