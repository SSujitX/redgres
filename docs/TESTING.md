# Test and release-quality strategy

## Test layers

### Go unit tests

- Auth hash/session/CSRF/lockout, expiration and token-at-rest behavior.
- Configuration precedence and production fail-closed validation.
- The setup address: when it has a time limit and when it has none (empty list, single addresses, small and large networks, `REDGRES_BOOTSTRAP_TTL`), who it lets in, and that a closed one stays closed after a restart.
- Identifier/prefix/username validation.
- URL encoding and TLS parameters.
- Protected resource policy.
- Redis preset/allow-list expansion and unknown-command rejection.
- Fernet known-answer vectors and wrong-key/tamper behavior.
- Secret redaction in errors/logs/audit.
- State-machine compensation for create/rotate/duplicate.

### HTTP tests

- Every route auth requirement, method, content type, body limit, unknown fields.
- Origin/Referer and CSRF matrix.
- Cookie attributes and session rotation/expiry.
- Which sign-in closes the setup address: a good one at the console's host name, through the tunnel, with Access allowed. Every other one leaves it open, and a failure to close leaves the sign-in good.
- The second step at sign-in: the tables of RFC 4226 and RFC 6238, a code twice, five wrong ones, a browser that did not send the password, a key file that is gone, recovery codes, and root turning it off meanwhile.
- Who may name the address of a visitor, on Linux with real connections of several accounts (`internal/localpeer`), and the brake over all addresses, which never holds an address that the owner uses.
- Who has the other end of a connection that Redgres opened (`internal/localpeer`), as root on Linux with real sockets of a second account: listening at one address or at all, over IPv4 and IPv6, taking the connection late or never, leaving again, with a full queue. The clients of Redis, PostgreSQL and PgBouncer and the restore job then meet a program of that account in place of the service, and it must not get a byte.
- Stable error codes and request IDs.
- `Cache-Control: no-store` on every credential-bearing response and error path.
- Protected/destructive confirmations and reauthentication.
- No credential in GET responses or audit metadata.
- Every changing route of the catalogue once so that it succeeds and once so that it is refused: both leave an audit event with who, what, which request and from where, and no event holds a value that was sent. A route without an entry in `changingCalls` (`internal/httpapi/change_audit_test.go`) fails the test.
- Every changing route that takes a database, a role or a Redis user, in the path, the query or the body, called with each protected name and with other spellings of it: by the owner, with an API key and as an MCP tool. Each is refused and nothing reaches PostgreSQL, Redis or a root job. A route with a new argument that has no entry in `namedCalls` or `nameless` (`internal/httpapi/protected_names_test.go`) fails the test.
- `docs/API.md` against the code: every route and no other, every name of a request or an answer, every audit action, and every example with the names that the server really writes.

### Frontend tests

- Login/bootstrap/session expiration.
- Login composition without authenticated-shell/dependency leakage across mobile and desktop.
- Sidebar, tablet icon rail, mobile navigation drawer, topbar owner menu, and route/focus restoration.
- Global search keyboard/pointer/touch behavior, service grouping, bounded/degraded states, secret exclusion, and destructive-action rejection.
- Credential ticket copy/dismiss/clear behavior; no storage calls.
- PostgreSQL/Redis create, rotate, delete confirmations and errors.
- Selection changes clear previous secret/details.
- Terminal, Logs, Live stats, Updates and clean-up, Extensions, API and MCP, Settings: every state the server can report, the owner password before a change, and no secret that stays.
- Loading, degraded, stale, and partial-failure states.
- Keyboard/focus/dialog behavior and accessible names.
- Responsive behavior at 320×640, 768×1024, 1280×800, and 1600×1000 plus 200% zoom, long identifiers, dense grids, safe areas, and no viewport overflow.

### Integration tests

Run the service matrix of [COMPATIBILITY.md](COMPATIBILITY.md) section 6 in CI: six pairs, each of PostgreSQL 17, 18 and 19 with two series of Redis. PgBouncer stands in front of each of them, and every connection can be encrypted, as on a server.

- PostgreSQL restricted role/database ACLs, direct URL, catalog inspection, rotate, duplicate ownership isolation, protected-drop rejection, terminate-self exclusion, cleanup behavior.
- PgBouncer direct-vs-pooled compatibility and authentication.
- Redis over TLS refuses an unknown certificate; ACL create/update/enable/disable/rotate/delete, old-password rejection, cross-prefix denial, dangerous command denial.
- Representative frameworks/workloads for every Redis preset, including Lists, Streams consumer groups, and Sorted Sets: `TestLiveRedisPresetsWork` does the work each preset is for, with expiry, counters, `SCAN` over some hundred keys and blocking commands, and checks what it refuses. Real libraries have [a check of their own](#programs-with-their-real-libraries). For `app`: scripts, also with a key that they do not declare, transactions, messages, blocking reads and `SELECT`, each inside the prefix and refused outside of it, and every name of the allow-list accepted by the series.
- A vault that the older console made and filled (`integration/testdata/old-vault`): Redgres shows every password in it, each signs in, and the table has the same checksum before and after. Then Python's `cryptography` reads what Go wrote, and Go reads what Python wrote into the same table.
- A password and its saved copy. The vault refuses the write and works again later. `redgres serve` is killed about 200 times while it makes or copies a database, changes the password of a role, and makes a Redis user or changes its password, each time at another point of what goes over the wire. Many changes of one password come at the same time. Somebody changes a password by hand. After each of them the shown password signs in, or the console, an API key and MCP say that it does not. No password is in the log or in SQLite.
- SQLite backup/restore/integrity under WAL activity.

### Copies away from the server

`scripts/copies-check.sh` starts a storage with S3 ([COMPATIBILITY.md](COMPATIBILITY.md) section 9 names it) and an OpenSSH server in containers, and lets the helper, its client and `redgres backup fetch` work with them. It needs Docker, Go and openssl, and takes about a minute. The job `containers` of `servers.yml` runs it.

- A copy of three parts arrives, and what is fetched has the files of the backup, byte for byte.
- The line breaks in the middle of a part, breaks and stays broken, and the helper is stopped on its way: the copy arrives all the same, and nothing is left there of the ones that were cut off.
- Refused, each with its own words: a clock that is an hour wrong, a certificate that nobody trusts, a wrong key, a bucket that is not there, another region, a folder of somebody else, an SFTP server that nobody accepted or that has another key, an address of this computer without leave.
- A key that may not delete is refused when old copies are to go, and is enough when they all stay.

The rebuild of a whole server from a copy is in the [rehearsal](#rehearsal-of-a-system).

### Capacity and speed

`scripts/capacity-check.sh` makes 500 databases and 5,000 Redis users, as many as [NFR-003](PRD.md) promises, in a PostgreSQL and a Redis of the newest series, which takes about 15 seconds. Then it asks the console about 30 questions, 20 times each: every list, the search, the opening of one database and of one user, and making and changing them. It fails when 19 of the 20 answers are not there within 500 ms (NFR-002). It needs Docker, Go and 1.5 GB of memory, and takes about a minute. The job `containers` of `servers.yml` runs it. The computers of GitHub are shared and now and then stand still for a moment, so there it allows one second.

Four answers are measured without a limit, because they are slow by what they do: `wait=true` for the sizes and for the extensions of all databases, which the page does not ask for, the largest tables on the page Activity, and the deletion of a user, which checks the owner password. Also without a limit are the first list and the first change after a start of Redis. Redis then writes out the rules of all users once, and does nothing else for one to three seconds. The test only checks that both work.

With an 8-core server in December 2026 (PostgreSQL 19.0, Redis 8.12.2) the lists took 60 ms at most, one user or database 20 ms, a change of a user 55 ms and a new database 100 ms. The first list of databases took 170 ms and the first look at the extensions 310 ms. The console held 6 MB when it had answered. While it answers it takes more from the system: with two processors its process had 165 MB at most for one reader of these lists, 100 of them for the check of the password at the sign-in, and 270 MB for twelve readers at once, where 1.6.2 had 1 GB. Code from before 1.6.3 took 0.8 s for the list of users, 1.7 s for a change and 1.3 s for a search, and listed 500 users.

What a browser does with as much is in `web/e2e/many.spec.ts`: 5,000 rows in steps of 500, the search, opening one and going back, and one of 500 databases in the dialog of a restore. `TestBackupsOf500Databases` has two weeks of backups with 500 databases each, and `TestAllUsersComeBack` the list of users of a restore.

### Programs with their real libraries

`scripts/redis-libraries-check.sh` builds small programs with BullMQ, Celery, django-redis, Laravel with Horizon, Rails, Sidekiq and WordPress with Redis Object Cache, each in a container, and runs them as users that Redgres made, against 8.2, 8.8 and 8.12. It needs Docker and Go, and takes about two minutes once its images are built. The job `containers` of `servers.yml` runs it. [ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md) says what they do.

- The programs are in `integration/libraries`, each in its folder, with the exact version of everything it takes and with the digest of its image. A newer library is a new version there, and a look at what the test then says.
- Each program checks its own results. Then the test compares what Redis refused with what ADR-029 and the article "Connect an application to Redis" say it refuses. More and less are both a failure.

### PostgreSQL provisioning and extension tests

For every capability/major combination claimed by a release under [POSTGRESQL_PROVISIONING.md](POSTGRESQL_PROVISIONING.md):

- fresh install resolves exact signed packages and enables only the named databases;
- existing `preserve` mode inventories but changes no packages, configs, preloads, service state, database schemas or `template1`;
- an apply plan rejects unknown capabilities, unavailable/wrong-major packages, package-source drift, changed plan digest, protected/unknown databases and insufficient backup/capacity;
- preload lists merge without dropping existing entries; reload/restart classification is correct; restart refuses without explicit approval;
- approved restart drains/pauses PgBouncer, restarts PostgreSQL once, verifies direct health, resumes PgBouncer and verifies pooled clients;
- extension version/schema/owner and capability smoke queries are checked per named database; a second plan is no-op;
- restore installs exact required extension files before loading the dump and verifies extension-owned metadata/data;
- an extension joins the list of the console only when its package is there on every supported system for PostgreSQL 17, 18 and 19, and after it was turned on and off (`TestRealExtensions`), was updated from every older version that its package can still make and lead on from (the same test), and came back from a backup (`TestLiveRestoreRefusesAndSurvivesTheUnusual`, "every extension that the console offers") on a real PostgreSQL ([ADR-028](decisions/ADR-028-extensions-of-postgresql-from-the-console.md), point 1);
- pg_repack client/server mismatch and disk shortage fail before maintenance; TimescaleDB tuning is never auto-applied; pg_partman has one scheduler; pg_cron uses one control database; pgAudit policy/log-volume checks are explicit.

Matrix jobs must report detected full versions and immutable container digests. A green job using an unreported/floating `latest` image is not compatibility evidence. Version/capability preflight tests also cover unsupported versions, unparseable versions, expected-version mismatches, and prerelease rejection without mutation.

### Deployment tests

- Fresh install, second-run idempotency, update, and rollback on every system of [COMPATIBILITY.md](COMPATIBILITY.md#operating-systems) ([the rehearsal](#rehearsal-of-a-system)).
- Existing-PostgreSQL clone install with invariant checks.
- Existing/fresh PgBouncer modes and PostgreSQL extension preserve/apply plans on disposable hosts.
- Firewall/listener checks from local and external probes.
- Cloudflare route configuration tested in a non-production zone/profile where automation is allowed.
- Cert renewal hook rehearsal with staging ACME where possible. `deploy/tests/certificate_job_test.sh` runs the root job with real certificates of a throwaway authority: the hourly look, a renewal that fails, a copy that a service refuses and that the next look repeats, a new token and its trial, every request it must refuse, and that no request, whatever it is, starts the job without end. On the virtual machines `inside.sh` puts a folder in the place of a request.
- Full backup and isolated restore.
- The root helpers of Terminal and Logs on a systemd host: caller check, password and lockout, one shell, an update and a rollback typed inside the terminal, refusal of the uninstaller, every log source, secrets blanked. Their Linux tests need root and skip without it: the job `backend` of `ci.yml` runs them.
- The ports of the console ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)). `deploy/tests/ports_test.sh` runs the root script, an update, a rollback and an update that fails with a `systemctl` of its own: which address root takes and which it does not, that an older version gets its ports back, what is said when another program has one, and that neither a request which only waits nor the answer of a program of another account is a healthy console. `cmd/redgres/ports_linux_test.go` starts the real program with passed sockets. What systemd does with the units, only the rehearsal shows.
- Every read-only server command of the in-app documentation runs on an installed host.
- API keys and MCP on an installed host: every tool once over HTTP and once over MCP, each answer compared with its description in `/api/v1/openapi.json`, every console-only route refused, no key or password in the audit log or the journal, and one real assistant connected.
- The page API and MCP against a real server, with nothing mocked: `REDGRES_SERVER_URL=http://127.0.0.1:8790 REDGRES_SERVER_PASSWORD=… bun run test:e2e e2e/api-server.spec.ts`. It makes a key in the page, uses it over HTTP and `/mcp`, sees its use, deletes it and is refused, and compares the reference with every call the server describes. Without the two variables it is skipped. Use a test server: signing in ends the session of its owner.

#### Rehearsal of a system

The installer accepts a system only after this cycle passed on a host with systemd ([ADR-021](decisions/ADR-021-systems-redgres-runs-on.md)). Every release repeats it on every system.

1. Fresh install with the defaults, PostgreSQL 19 and Redis 8.12, and PgBouncer.
2. A second install refuses because Redgres is there; an update to the same version changes nothing. Files, rights, units, and the cluster identifier stay the same.
3. Update to a newer release.
4. Update to a release whose program does not start: the version before comes back by itself and is healthy.
   `deploy/tests/upgrade_keeps_databases_test.sh --throwaway NEW_RELEASE.tar.gz` runs steps 3 to 5 and proves that they leave the databases alone. PostgreSQL, PgBouncer, Docker and Redis stay the same processes, connections from before stay open, no write of a program that writes ten times a second fails, and rows, roles, keys, ACL users and settings are the same. It begins with an installed former release and is for a server that may be thrown away.
5. Rollback to the first version, and update again.
6. A backup with its restore test, and the hourly shortening of the logs.
7. The API of the console against the running services: databases, roles, rows, keys, users, backups, logs, terminal, access from other computers, updates and clean-up, extensions. Data from before the first step is still there.
8. Uninstall: the server is what it was before step 1. `deploy/tests/host_state.sh save FOLDER` writes down every file with its checksum, packages, accounts, units, firewall rules, kernel settings, Docker, ports and the hostname; `host_state.sh compare BEFORE AFTER` prints what differs and ends with 1 when something has no known reason. The reasons are in that script: logs, lists and caches of the system, its updates, and a `tar` that the one command brought, with the key of AlmaLinux that came with it. Then a second fresh install.
9. Steps 1 to 8 run in containers, which share the kernel of their host and have no SELinux. So [`systems.yml`](../.github/workflows/systems.yml) repeats the cycle on a virtual machine for every system, on GitHub, with the official cloud image, a kernel and a firewall of its own. `deploy/tests/vm/run.sh` installs, uses the console, opens PostgreSQL for one other computer, brings a database and Redis back from a backup, undoes both and does them again, makes a backup while Redis is stopped, turns automatic backups off and on with another time and several a day and checks what the timer then does, installs the updates of the system, restarts the machine from the console, puts back what 1.5.1 left on a server, updates Redgres, tries the limits for many websites, hands a database that was made by hand over to it, goes back, downloads a backup, and uninstalls. From its first backups on it sends copies to an account of its own SSH server, which stands for another server. Then it installs once more, fetches the newest copy with `redgres backup fetch` and brings everything back from it with `redgres restore`: the rows, the key, the passwords and the account of before. The three systems that begin with the older versions take the downloaded file. Ubuntu 22.04, Debian 12 and AlmaLinux 9 begin with PostgreSQL 18 and Redis 8.2, and the second installation has PostgreSQL 19 and Redis 8.12 everywhere, so the way from the older versions to the newest is part of it. On AlmaLinux SELinux is enforcing: no denial (`ausearch`) since the start of the machine, and no file of Redgres whose label is not the one of the policy. Not part of it: the file sent by a browser, a public address, a domain, and a rented server.

   The limits ([ADR-033](decisions/ADR-033-limits-for-many-websites.md)): the update brings them, restarts nothing and names what waits; the page says it and restarts PostgreSQL; then `deploy/tests/vm/load.sh` lets 20 websites with 40 clients each work through PgBouncer while one more comes late and the console signs in, waits until all 800 are in and says how long that took, and uses up PostgreSQL on port 5432 until only the console and root get in. PostgreSQL is killed and comes back, and stays down when it was stopped. Redis comes back with zeros at the end of its data, as a power cut leaves them, except 8.2, which cannot. The new server has the same limits from the start. `load.sh` makes databases and removes them, so it is never for a server that has any.

   The swap file ([ADR-036](decisions/ADR-036-a-swap-file-for-small-servers.md)): these machines have 6 GB, so `REDGRES_SWAP_BELOW_KB` makes the installer take them for small ones. It has to be on after every step and restart, and gone after the uninstall. For the update it is taken away together with its record, as on a server of 1.6.0 or older: the update brings it, and its end says so.

   The ports of the console ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)): `deploy/tests/vm/ports.py` lets an ordinary account try to take each of them, again and again, while the console restarts, is stopped, and does not start. It must never get one, and requests from that time are answered afterwards. A port next to them, which nobody holds, shows that it would have taken a free one. During each update and rollback the same file asks the console all the time and prints how long it did not answer. After the way back to the older version nothing of root may be left at the ports.

   The console tells the owner when something is wrong: Redis is stopped until the message arrives at a program on the machine, and minutes after it is back comes the one that it is over, each once. On every system pgAdmin and Redis Insight answer the question of the console. E-mail and the chat services are not part of it; `internal/notify` tests them against small servers of its own with TLS.

   While Redis is stopped, a program of the account `nobody` takes its port, and then that of PostgreSQL, where it asks for the password in clear (`deploy/tests/vm/thief.py`, half a minute). It must not get a single byte, also not from PgBouncer, and the console has to say that another program has the port and which account it runs as.

   Redis Insight ([ADR-014](decisions/ADR-014-expert-tool-launch.md)): before the update it has the port of 1.6.2 again, and `deploy/tests/vm/insight.py` saves a connection there as any program could. After the update and one more start of its container the connection is still there, and only the console opens it: a ticket works once, without one its door is closed, its page and its program load, a command in it reaches Redis, a message of Redis arrives over a WebSocket, and all of it ends with the sign-out. Past the console nobody gets an answer: not account `nobody`, not account 1000, not a container beside it.

   The extensions of PostgreSQL go through the same cycle, on the page **Extensions** and with a second project database, `maps`:

   - On and off in one database: `pg_trgm` and `citext`, which come with PostgreSQL, then pgvector and PostGIS from their packages, with a column that uses each. On AlmaLinux 9 PostGIS has to show that the sources do not offer it. `pg_stat_statements` makes PostgreSQL restart once, and the data is still there.
   - Refused, with nothing changed: a wrong owner password, a plan that was not shown, the database `postgres`, an extension that is not on the list, turning off what a column uses, PostGIS beside functions, operators or domains of the project in `public`, and `pg_stat_statements` before the restart.
   - `maps` comes back from a backup in place of itself, and everything still works after the update and the rollback of Redgres. The uninstaller takes the packages along.
   - On the new server `redgres restore` names all extensions that `maps` needs, shows one command for all their packages, brings the rest and ends with 0. The page installs them, `redgres restore --only maps` brings the database, and it works as before. On AlmaLinux 9 `maps` has no PostGIS, so no restore shows a command with CRB there. Its text is a matter of the Go tests (`internal/hostsystem`, `cmd/redgres`), and the rehearsal asks `dnf --assumeno` whether such a command can work.
10. What happens to the data, on machines of their own in the same workflow. Two systems for each cycle are enough: the code is the same everywhere, and the tools of apt and dnf and the kernels differ. "The same" always means equal checksums, over the rows, large objects and schema of every database (`deploy/tests/vm/data.py`) and over every Redis key with its expiry time.

   `data` runs on Ubuntu 24.04, which most servers have, and on AlmaLinux 10, which has XFS, SELinux and the newest kernel. One database has 4 million rows, indexes and 200 large objects, 5.4 GB in all, and Redis has 1.9 GB. The cycle

   - makes a backup and downloads the file whole and cut, and checks the checksums of what is in it;
   - resets the machine in the middle of a backup, of its restore test, of the restore of the large database and, twice, of the restore of everything; and just when old and new data change places, for a database and for Redis. After each the services answer, every database and Redis have all of the old data or all of the new, nothing half made is left, the page says which it is, and the next try succeeds;
   - fills the disk before and in the middle of a backup and of a restore. PostgreSQL goes on, and some of the disk stays free;
   - removes everything and installs again. The first page gets a file with one changed bit, one that was cut off and a photo, which `redgres restore` refuses, and then the right file in pieces, once with a break. The restore of everything goes on by itself after each reset. Rows, large objects, keys, expiry times, passwords, users and audit events are those of before.

   Each step prints how long it took, the room it needed and what the page said about both.

   `deletions` runs on Ubuntu 22.04 and AlmaLinux 9, which have the oldest tools with apt and with dnf. It deletes a database, empties a table, deletes rows, deletes a Redis user with its keys, and installs, updates and removes an extension. After each the other databases, `template1` and the other keys are the same. It types the commands of [BACKUP_RECOVERY.md](BACKUP_RECOVERY.md), sections 5.1 and 8.5, and those that the console shows for a downloaded file, and tries files that are no backup. It lowers the limit for the logs on the page: the older ones go, the newest lines stay, and the settings of journald, logrotate, rsyslog and Docker are the same.

   The job `open` opens a locked backup file on Windows and macOS. It takes the commands from the source of the documentation page, installs the program with them and types the password at the terminal (`deploy/tests/openfile/open.py`). A wrong password and half a file have to end with an error before the second step.

   Not part of it: the first page in a browser, and a dump that is loaded into a PostgreSQL on Windows or macOS.
11. Who gets in, and what stays secret, again on machines of their own. `doors` (`deploy/tests/vm/cycle-doors.sh`, with `doors.py` on the machine) runs on Ubuntu 22.04, which has the oldest systemd, UFW and the older versions of PostgreSQL and Redis, and on AlmaLinux 10 with firewalld, SELinux and the newest versions. The machine has a second network card with an IPv4 and an IPv6 address, so the owner, a friend and a stranger, each a computer of its own, see all of its ports. Without a restart in between it asks the setup address for more than 30 minutes.

   - **The terminal** is off after an installation and does not open with the owner password. `redgres terminal on` turns it on. After a new owner password, from the page or from `create-owner --replace`, only the new one opens it. It opens through `ssh -L`, which is the way without a domain, and not over plain HTTP on port 8989. `redgres terminal off` ends an open shell with what runs in it. Then the console crashes: it comes back, and nothing keeps a copy of its memory. Nothing typed or shown, and no owner password, is in a journal, the audit log or the control database.
   - **Secrets.** A marker stands as a password in the real logs of PostgreSQL, PgBouncer, Redis, Redgres, the unit of the tunnel, `sudo`, the kernel and the system. The page **Logs** shows each of these lines with `[hidden]`, and none of its sources shows a marker. Then the passwords of two projects and two Redis users, before and after Rotate, the owner passwords, a session and an API key are looked for: in the control database with what is not in its file yet, the audit log, all journals, every file of the disk, the databases inside a backup, what the API answers to reading requests, what systemd tells an ordinary account, and in the arguments and the environment of all processes, as that account sees them while passwords are made and a backup runs. The passwords that the installation made and the key of the vault may only be in the files that have to hold them. What another account can read in the folders of Redgres is listed.
   - **Ports.** The stranger asks all TCP ports, over IPv4 and IPv6: after the installation, while PostgreSQL is open for the friend, after a restart, and once without the firewall. All UDP ports he asks without it, before Redgres and after it, because behind a firewall an open one looks like a closed one. Without the firewall Redgres itself refuses him. A closed PostgreSQL answers nobody, and no container answers a computer of the same network.
   - **Files and rights.** What the installation brought is compared with the machine of before: setuid files, capabilities, rules for `sudo`, polkit, D-Bus, cron and PAM, members of groups, and what an ordinary account can write. Only root can change a unit, a helper and what a unit starts as root. An ordinary account and the account `redgres` try to start and stop every unit, run the commands and scripts that are for root, and get into PostgreSQL and PgBouncer over their sockets. The three helpers with a socket and the seven jobs with a file as request get wrong ones: other actions, paths, options, commands inside values, links, pipes, folders and 5 MB.

   Not part of it: a browser, a domain, Cloudflare Access and a tunnel that runs. Compressed files are opened only among the logs and in the backups, and the swap file is left out: it can hold everything that the memory holds, and only root reads it. A program can write a password into a log so that nothing marks it as one; then the page shows it.

   Each cycle of this workflow has a machine of its own and ends with the exact versions of PostgreSQL, PgBouncer, the extensions and the packages, and the digest of each image. What is said above is the cycle `whole`. The cycle `life` (`cycle-life.sh`), on Debian 13 and AlmaLinux 10, is about installations and updates that do not go smoothly:

   - A second installation, also with other versions and through the one command, is refused with what to do instead. No file, package, unit, account or firewall rule changes, and databases, Redis, settings and backups are the same.
   - An update is refused with a wrong checksum, with a file that somebody changed, and on a disk that is nearly full: at once, and the console is not away for a second. A version that does not start goes back by itself, while programs write into PostgreSQL and Redis all the time. The disk that gets full in the middle is healed by the same command as soon as there is room. Without a network the archive is enough. How long the console was away stands in the output: about half a minute for a version that does not start, a few seconds for one that does.
   - An update is killed while the versions are exchanged, with everything it had started, and once the machine loses its power there. The console comes back by itself, and the same command finishes the update.
   - An installation is killed while packages come, while PostgreSQL makes its files, and when the console is there; it loses the network, and the machine loses its power while packages come and while images are loaded. Once files are filled with zeros, as a power cut leaves them: the settings for new clusters on Debian, and what Docker gave `firewalld` on AlmaLinux, where Docker does not start with that. It goes on each time, and the server is the one of a smooth installation. The uninstaller works after three of these moments and after a power cut when Docker has just come, too, and the server is what it was before the installation. A package that the owner of an AlmaLinux installed after the interruption stays.
   - These moments are fixed. Kills and power cuts at random moments found most of the faults behind them. That search is not part of the workflow: its result is another one each time, and what it finds becomes a step here or a test in `deploy/tests`.
   - The page **Server** cleans up beside things of the owner that look alike: exactly what the plan names is gone. Its updates bring exactly the packages and versions of the plan. Every service that it can restart comes back, and nothing else is restarted; a program that only waits stands for `cloudflared`, because there is no domain.
   - PostgreSQL 17 and Redis 8.2 without PgBouncer: the pages say that there is none and nothing calls it down. Then Redis is the one that 1.4 installed, 8.2.9 on Debian and 8.8.2 on AlmaLinux: a database and Redis come back from their backup, the page updates Redis, a backup works after it, and Redgres is updated.

## Required commands

```bash
gofmt -l cmd internal migrations integration    # prints nothing
go vet ./...
go test ./...
go test -race ./...
cd web && bun install --frozen-lockfile && bun run lint && bun run fmt:check && bun run test && bun run build && bun run test:e2e
bash deploy/tests/run.sh                        # Linux, as root in a throwaway container
```

`go test` does not say which tests it skipped. `scripts/go-tests.py` runs it for the workflows, lists them, and fails for a skip that is not in `scripts/skipped-tests.txt` with its reason and the job that runs the test instead. It fails, too, for a line of that list whose test did run, so the list stays true. `deploy/tests/go_tests_test.py` tests it. On a machine of your own that may be thrown away, `python3 scripts/go-tests.py root -exec "bash $PWD/scripts/test-as-root.sh" ./...` builds the tests as you and runs them as root.

The `Makefile` has a target for each. A build with the embedded page is `bun run build` in `web/`, which checks the types first, and then `go build ./cmd/redgres`.

The unit tests of the page run with `bun run test` in jsdom, each file in a page of its own ([ADR-037](decisions/ADR-037-bun-for-the-page.md)). A bare `bun test` lacks `--parallel`: all files share one page then, and one finds what another left behind. They import from `vitest`, a module that Bun has built in. `bun run test LogsPage -t "read"` runs a part of them. A test that has seen what it wanted while its page still loads ends with `await settled()` (`web/src/test/settled.ts`), or React complains.

| Workflow | Starts | Runs |
|---|---|---|
| [`install.yml`](../.github/workflows/install.yml) | push to `master` and pull request | a dry run of the installer, the check that the embedded copies in the scripts are the same, the test of the questions, of the changelog and of the rule for skipped tests |
| [`ci.yml`](../.github/workflows/ci.yml) | by hand, and from `release.yml` | all tests, in the [jobs below](#the-jobs-of-ciyml) |
| [`servers.yml`](../.github/workflows/servers.yml) | from `ci.yml`, and by hand | the tests that need [a whole server](#a-whole-server), and `containers`: [500 databases and 5,000 Redis users](#capacity-and-speed), the copies of the backups at a real storage and a real server, [programs with their real libraries](#programs-with-their-real-libraries), and the `apt` of five systems |
| [`safari.yml`](../.github/workflows/safari.yml) | by hand | the console in the [real Safari](#safari), on a Mac and on the simulator of an iPhone |
| [`systems.yml`](../.github/workflows/systems.yml) | by hand, before a release | the [rehearsal](#rehearsal-of-a-system) on seven virtual machines, one for each system, with two releases built from the commit; its cycles about the data on four more, `doors` on two, `life` on two, and a backup file on Windows and macOS |
| [`release.yml`](../.github/workflows/release.yml) | by hand, from the default branch only | `gate`, which stops within a minute: the notes in `CHANGELOG.md` are written, [PostgreSQL and Redis have their newest patches](#newest-versions), the embedded copies are the same. Then `tests`, which is `ci.yml` with every step of `new-cuts`, on the same commit and with a token that only reads. Only when all of it passed, `linux-amd64` builds and publishes. The build stops when a part of the program has a licence that nobody allowed |
| [`versions.yml`](../.github/workflows/versions.yml) | every Monday, and by hand | `scripts/check-versions.py`: [the newest versions](#newest-versions) |

#### The jobs of ci.yml

| Job | What it does |
|---|---|
| `checks` | `gitleaks` over the whole history, `govulncheck`, the program for `linux/amd64` and `linux/arm64`, the web pages with the linter, the format, the types, the build, `bun audit` and their unit tests, then the program with the pages in it: the licences of all parts (`cmd/parts`), and that it starts |
| `backend` | `gofmt`, `go vet`, the Go tests, the same ones as root, which is where the helpers of root are tested, and messages through a real mail server |
| `race` | the Go tests with the race detector, on two machines |
| `arm64` | the Go tests on [the other processor](COMPATIBILITY.md#processors) |
| `installer` | all installer tests, in four parts one after the other |
| `integration` | the six pairs of PostgreSQL and Redis |
| `servers` | `servers.yml` |
| `playwright`, `browsers` | every page in Chromium, and what browsers do differently in Firefox, in WebKit and as an iPhone |

These are 29 jobs. GitHub gives 20 machines at once, so all of it takes about 20 minutes, and about 25 with every step of `new-cuts`, as in a release. To try the tests of a release on a branch: `gh workflow run ci.yml --ref BRANCH -f every-step=true`. In a job that does several things a step that fails does not stop the others, and its name says what failed.

A test has one place: whatever `ci.yml` runs, a release runs as well. No job there may have an `if`, because a job that is skipped counts as passed. `deploy/tests/run.sh` checks that, and that the publish job waits for the gate and for all tests.

`install.yml` runs `python3 deploy/tests/links_test.py` as well. It follows every link and anchor inside the documents and the website, and the links of the console and the scripts to files of this repository. It also checks that each picture comes light and dark, is shown somewhere, and has the size that the website keeps free for it. It does not ask other websites.

After the tests, `release.yml` dates the notes in `CHANGELOG.md`, tags and builds, publishes the GitHub release with the notes and every commit folded away, and calls [`pages.yml`](../.github/workflows/pages.yml), which fills <https://redgres.com/changelog/> from the same file. `scripts/changelog.py` makes all of it, `deploy/tests/changelog_test.py` tests it.

`integration` runs six of the nine pairs, 19 with 8.12 and 8.2, 18 with 8.12 and 8.8, and 17 with 8.8 and 8.2, on the images that [COMPATIBILITY.md](COMPATIBILITY.md) section 8 pins. `deploy/tests/run.sh` checks that they are the ones a server gets, and that no package of npm runs anything in the job that can write. `scripts/live-services.sh pair` puts PgBouncer in front, with the settings that the installer writes, and gives PostgreSQL, PgBouncer and a second Redis certificates. The two pairs with Redis 8.12 also allow prepared transactions, which PostgreSQL does not by itself, so both kinds of server are tested. A test that skips fails the job, and the summary of each job names the exact versions.

The live tests take away what they make, and their databases, users and containers have names that no other run has, so they can run on the same server again. Two runs at the same time cannot share one: some tests take every connection or all the room for locks, and one takes the table of the vault away for a moment.

### A whole server

Some live tests change the packages of a server, stop PostgreSQL, kill the job that they watch or replace Docker for a while. `scripts/server-tests.sh PART MAJOR` makes a throwaway machine with Ubuntu or Debian into such a server, with the functions of the installer (`scripts/live-services.sh`), and runs one part of them:

| Part | PostgreSQL | What it shows |
|---|---|---|
| `extensions` | 17, 18, 19 | all 27 extensions of the console with the real packages: on, off, to a newer version, at the start of PostgreSQL, and a package that the console installs. `template1` is the same before and after |
| `packages` | none | updates, clean-up and the package of an extension with the `apt` of Ubuntu 22.04, 24.04 and 26.04 and Debian 12 and 13 |
| `backup` | 17, 18, 19 | a backup with its restore test, from databases that make it hard |
| `restore` | 17, 18, 19 | a database comes back, under load, while others change things, and killed after each step |
| `redis`, `cuts`, `patch-cuts`, `job` | 19 | a dump of Redis comes back and Redis gets another version; each of them with a power cut or a kill in the middle; the job that does it on a server |
| `old`, `new`, `new-trouble`, `new-cuts` | 19 to 19, 17 to 19 | a file of one server brings everything back on an empty one, also a hostile file, with a full disk, without PostgreSQL for a while, and when the job is killed after each step |

`servers.yml` runs all of them and prints the exact versions of the system, PostgreSQL, its extensions, PgBouncer and the packages. Nothing may skip there: a new live test that no part gives what it needs fails the part `restore`. `new-cuts` has about 220 steps and needs more than an hour of one machine, so a release, and `servers.yml` when it is started by hand, do each step on five machines, and `ci.yml` does every 15th.

Some parts share a machine, one after the other. The second finds the server that the first one made:

- `extensions`, then `backup`. The extensions take their role, their databases and their settings away and compare `template1`, or they fail. The other way around does not work: the backups leave databases of hostile owners behind, and the extensions need a PostgreSQL where nobody did anything.
- `redis`, then `job`. Every test starts a Redis of its own and removes it, and `job` begins without files of an earlier restore.
- `new`, then `new-trouble`. Every test first makes the server as empty as the installer leaves it, with a new Redis.

`restore` and `backup` stay apart, because the backups remove the vault that a restore needs and count the databases and roles that are there. `cuts` and `patch-cuts` together would take 20 minutes. Each `old` is a server of its own major.

### Variables of the live tests

The live tests in `./integration` skip without their variables, and accept addresses of this computer only:

| Variables | Tests |
|---|---|
| `REDGRES_TEST_POSTGRES_HOST`, `_PORT`, `_PASSWORD_FILE`, `_EXPECTED_MAJOR`; `REDGRES_TEST_REDIS_URL_FILE`, `_EXPECTED_SERIES` | the six pairs |
| `REDGRES_TEST_PYTHON` | the part `python` of `TestLiveOldVault`: an interpreter of Python with what `integration/testdata/old-vault/requirements.txt` pins, installed by hash. `ci.yml` makes one in a folder of its own. Without the variable only this part is left out |
| `REDGRES_TEST_POSTGRES_COUNTS=1` | `TestLiveActivity` then also needs `pg_stat_statements`, loaded at the start of PostgreSQL. Without the variable it leaves that part out where the library is not loaded. The test makes a blocked transaction, a slow query and a forgotten transaction, reads them as a role with exactly the rights of `redgres_admin`, and ends what may be ended and nothing else. It takes a good minute. `TestLiveActivityEndsABusyJob` ends a job that runs a statement every few milliseconds in one transaction, one that holds a lock of its whole connection, and a procedure that saves after each part. `TestLiveLargestTablesPastALimit` measures the others when one database takes no more connections. `TestLiveActivityWithoutFreeConnections` looks while all connections are in use, also after 40 requests that were broken off |
| `REDGRES_TEST_PGBOUNCER_PORT` | the console of PgBouncer, which lets only `redgres_admin` in, with the password of `postgres` in these tests; its line in `/status`; that no website gets all places of PgBouncer and that a full one says so; and, with the certificate of the next row, a project through PgBouncer: prepared statements, wrong, old and unencrypted passwords |
| `REDGRES_TEST_CAPACITY=1`, with those of the first row | `TestLiveCapacity`, see [Capacity and speed](#capacity-and-speed). It fills a PostgreSQL and a Redis with a file for its users, and leaves them full |
| `REDGRES_TEST_LIBRARIES_NETWORK`, with those of Redis | `TestLiveRedisLibraries`, see [Programs with their real libraries](#programs-with-their-real-libraries). The name of a network of Docker, where Redis answers as `redgres-redis:6379` |
| `REDGRES_TEST_TLS_POSTGRES_PORT`, `_CA`; `REDGRES_TEST_TLS_REDIS_URL_FILE` | TLS with a known and an unknown certificate. `scripts/live-services.sh pair CONTAINER REDIS_IMAGE FOLDER` sets up all of the rows above and writes the variables to `FOLDER/env` |
| `REDGRES_TEST_BACKUP_HOST` and `REDGRES_TEST_REDIS_RESTORE`, both `disposable` | `TestLiveBackupOutlastsRedis` in `internal/backupops`: a Redis that is stopped, that does not answer, and that is killed while it saves costs no database. The server of the next row, with Docker. `TestADiskWithoutAFreeByte` and `TestAFullDiskBesideTheBackups` need no variable, only root that may mount, and skip without it: older backups make room before anything is written, and none goes when what is full is another disk |
| `REDGRES_TEST_BACKUP_HOST=disposable` | `TestLiveBackupOfAHostileDatabase` in `internal/backupops`: a real backup with its restore test, after the owner of a database changed every default that could stop it. `TestLiveInventory`: what the backup says about databases, roles, rights, extensions and the vault, against what was set up. `TestLiveFloodOfRights`: one project gives 36 MB of rights on an extension, which costs the others nothing. `TestLiveSmallDiskForTheTest`: on a disk that has room for the test of one database and not of the other, both are saved and the small one is tested. Root on a throwaway Ubuntu with PostgreSQL from apt.postgresql.org in the cluster of `/etc/redgres/tls-targets`, and the users `redgres` and `redgres-restore` |
| `REDGRES_TEST_REDIS_RESTORE=disposable` | `TestLiveRedis…` in `internal/backupops`: a dump comes back in containers of `redis:8.2.9`, `redis:8.8.2` and the 8.12 of this release, from an older one to a newer one as well, with every kind of data; an empty Redis becomes 8.12; a patch of Redis comes while it is used, goes back when it does not work, survives a kill, and leaves Redis in the networks that the owner joined it to; what is refused; a Redis that is full or cannot read its own files; dumps made to do harm; a disk that is nearly full; and a power cut after each step or a kill at each call of Docker, after which Redis has the old data or the new, never less, and still its own name. Root on a throwaway system with `/usr/bin/docker`, which one test replaces for a while, an engine that nobody else needs, and `docker compose` |
| `REDGRES_TEST_RESTORE_HOST=disposable` | `TestLiveRestore…` in `internal/backupops`: the job that brings a database back, with everything a database can have, under load through both ports, from hostile and altered dumps, with a full disk, a database made by hand before and after its user was handed over, while others change things or PostgreSQL and PgBouncer do not answer, with a PostgreSQL that is killed in the middle, and killed after each of its steps. It installs two small extensions and stops processes for some seconds. Root on a throwaway server as for the backup, with PgBouncer in front, `redgres_admin` and the vault in place, `max_prepared_transactions` of 3 or more, and the data folder on a disk of its own that may be filled |
| `REDGRES_TEST_EVERYTHING=/a/folder`, with `REDGRES_TEST_REDIS_RESTORE` and `REDGRES_TEST_RESTORE_HOST` | `TestLiveOldServerMakesFiles`, then `TestLiveNewServer…` on another server that sees the same folder, all in `internal/backupops`: a file made on one server brings everything back on an empty one, compared by rows, rights, roles, sign-ins through PgBouncer and to Redis with the old passwords, the vault, the log and the account; what is refused; hostile files; what was on the server before; PostgreSQL away for longer than the job waits, or killed in the middle and back at once, a full disk, somebody who looks at the plan meanwhile; a database that is added after all keys have expired, and what the end names when the log, the account or a database stays behind; and the job killed after each step, then finished or given up. `REDGRES_TEST_OLD_REDIS` and `REDGRES_TEST_NEW_REDIS` name other images than `redis:8.2.9`, `REDGRES_TEST_CUTS=40-60` does a part of the steps, `1-1000/15` every 15th |
| `REDGRES_REAL_MAIL=/a/folder` | `TestRealPostfix` in `internal/notify`: messages through a Postfix that asks for a sign-in, on 587 with PLAIN and on 465 with LOGIN, read from the mailbox again, and each refusal. `deploy/tests/mail_server.sh` sets it up and fills the folder; the job `backend` does both. Root on a throwaway machine with Ubuntu or Debian |
| `REDGRES_REAL_EXTENSIONS=1`, or `disposable` on a whole machine | `TestRealExtensions` in `internal/carejob`: turning extensions on and off in the PostgreSQL that runs, by all three ways, against a database with an unusual name whose owner put traps into `public`; bringing every older version that can still be made, and from which a script leads on, to the installed one, with the traps, the refusals and the way back when a view is in the way; and loading `pg_stat_statements`, with the way back from a library that PostgreSQL cannot load. `template1` has to be the same afterwards. On a machine called `disposable` an extension without its package is a failure. Root on a throwaway system that has PostgreSQL 17, 18 or 19 as the installer leaves it; the part with the restarts skips without systemd |
| `REDGRES_REAL_APT=1`, or `disposable` on a whole machine | `TestRealApt…` in `internal/carejob`: updates, clean-up and the package of an extension with the real `apt`, which does only what was agreed. Root in a throwaway container of Ubuntu or Debian: they replace its package sources with packages of their own. `TestRealPgdgExtension` installs HypoPG instead and needs apt.postgresql.org with its lists and a PostgreSQL server |

Playwright (`web/e2e`, Chromium) answers the calls of the API itself, so it needs no server: every page at the documented sizes and at 200% zoom, keyboard and focus, dialogs, credentials that are not stored, and the workflows of data, settings, updates, extensions, terminal and domain. The one exception, against a real server, is under [Deployment tests](#deployment-tests).

#### Accessibility

```bash
cd web && bun run test:a11y
```

`web/e2e/accessibility.spec.ts` looks at everything that the console can show: the sign-in, the code, the setup, every page, its states, the menus and about 70 windows. They stand in `web/e2e/views.ts`, and a new one gets its line there. Each is opened 320 px wide with a finger, and 1280 px wide with a mouse:

- The rules of WCAG 2.2, A and AA, that [axe-core](https://github.com/dequelabs/axe-core) can check, in light and in dark. No rule and no part of a page is left out.
- Nothing goes sideways and no text is cut, also at 640×400 and at 320×400, which is what 200% and 400% zoom leave of 1280×800. Cut is also what a list has chosen, what an empty field says, or a number in a field when it needs more room, and a word that is wider than its box and lies over its neighbor. A few places cut text because the whole of it is one press away: `shortened` in `web/e2e/accessibility.ts` names them, each with its reason.
- Nothing is drawn beyond the right edge of the column, no choice is squeezed, no notice touches what stands above it, and no frame scrolls sideways by less than 40 px.
- Tab goes to everything that can be pressed. What has the focus has a ring, and nothing lies on top of it.
- Escape closes the window or the menu, and the focus is back on what opened it.

These are the tests of `test:e2e` too, so the job `playwright` runs them. A program finds only a part of what makes a page hard to use. Whether a name says enough, and whether the order makes sense, somebody still has to look at.

#### Other browsers

About 50 of these tests carry the tag `@browsers`: copying over HTTPS and on the setup address, dialogs and the keyboard of a phone, the terminal, downloads and uploads, sign-in, changed rows, a restore. The job `browsers` of `ci.yml` runs them in Firefox, in WebKit, which is the engine of Safari, and as an iPhone, in about a minute and a half each. On your own computer:

```bash
cd web && bunx playwright install firefox webkit
E2E_BROWSERS=1 bun run test:e2e --project=firefox --project=webkit --project=iphone
```

A new test gets the tag when it is about something that browsers do differently. What they do not have in common:

- Only Chromium knows a permission for the clipboard. `pasted()` pastes into a field, as a person does.
- WebKit scrolls and draws a moment later, and on a machine without a graphics card half a second later. Wait for a place with `expect.poll`, and do not count frames.
- WebKit on Linux is not Safari in three things: it gives the focus to a button that is pressed with a mouse, Tab stops at buttons, and there is no keyboard on the screen. `Dialog.test.tsx` and `forms.spec.ts` play the first and the last.
- Firefox draws no focus ring after a mouse, stops with Tab at a list that scrolls, and turns one page at most with a wheel.
- The tests for sizes and for the pointer expect a mouse, so an iPhone runs only the ones with the tag.

#### Safari

`safari.yml` opens the console in the real Safari, on a computer of GitHub with macOS and on the simulator of an iPhone. Nobody but Apple has that Safari, so it runs only there. It signs in with a code, opens every page, uses the menu, chooses a log in a list, changes a password that is refused, copies a URL, scrolls a table, opens the terminal, and goes through nine pages in the dark. On each it asks what the test of the accessibility asks: the rules of WCAG, nothing sideways, no text cut. The pictures of the screen are in the artifacts `safari-mac` and `safari-iphone`; look at them.

There is no framework behind it. `web/e2e/safari/driver.ts` sends the few calls of WebDriver to `safaridriver`, which comes with Safari, and `server.ts` serves the built page with the answers of the other tests. On a Mac of your own:

```bash
sudo safaridriver --enable
cd web && bun run build && bun e2e/safari/safari.ts mac
```

What to know when it fails:

- "The job was not acquired by Runner": GitHub had no Mac free for a quarter of an hour. Start it again.
- "Safari went away": the driver lost it, as it does now and then on these computers. The test starts it again, at most three times, and goes on.
- The simulator gets no keys from the driver, and its finger goes down and does not come up again. So the words come into the fields as if somebody had pasted them, and the page presses its buttons itself.
- Safari copies only after a real press. On the simulator the test sees what the page shows when a browser refuses. On the Mac it reads the clipboard.
- Safari 27 on a Mac gives the inside of every list a style, and reports it as one that the policy of the page refuses. The page has none there, so `server.ts` leaves out this one report.
- On the Macs of GitHub with a processor of Apple, a small gray spot stands in the corner of everything that scrolls, also on a page with nothing but a box. Safari draws it there. On those with a processor of Intel there is none.

Not there yet:

- A Go linter besides `gofmt` and `go vet`, and ShellCheck for the scripts.
- Signatures for the releases.
- The console on an iPhone in the hand. The simulator has its Safari and its size, and not its fingers and its speed.
- A person who works with a screen reader has not tried the console.
- `gitleaks-action` needs a `GITLEAKS_LICENSE` if the repository moves to an organization. The pinned program with a recorded checksum would replace it.

Dependency/toolchain update changes additionally record old/new exact versions, official release/security notes, compatibility or migration impact, lockfile/checksum diff, vulnerability/license result, and full affected test/build evidence. Automated update pull requests never merge solely because dependency resolution succeeds.

Use browser-level automation for the responsive shell, search palette, login/session transitions, keyboard focus, and critical credential/destructive workflows. Component tests alone are insufficient for viewport overflow, drawer focus, sticky shell behavior, or zoom. Visual snapshots may detect drift but never replace semantic and interaction assertions.

### Newest versions

`scripts/check-versions.py` compares what Redgres uses (`deploy/lib/pins.sh` and `internal/release/release.go`) with what the makers have published: [postgresql.org](https://www.postgresql.org/versions.json), the releases of `redis/redis` on GitHub, [redis.io](https://redis.io/docs/latest/operate/oss_and_stack/install/version-mgmt/) for the end of the support, and Docker Hub for pgAdmin and Redis Insight. `deploy/tests/check_versions_test.py` tests it with recorded answers. It is there because 1.4.0 came out with Redis 8.2.9 and 8.8.2, more than two weeks after 8.2.13 and 8.8.6 had closed security holes.

| What it finds | Every week | `--release` |
|---|---|---|
| The image of a series of Redis, or the test image of a major of PostgreSQL, is not the newest patch | error | error |
| `redisSafe` is older than a version of Redis that closes a hole | error | error |
| A newer major of PostgreSQL or series of Redis is final | error | warning |
| The support of a major or a series has ended | error | warning |
| The support of Redis 8.8 has ended, which no question offers any more (`KEPT` in the script) | warning | warning |
| pgAdmin or Redis Insight is newer | notice | notice |
| postgresql.org or GitHub does not answer | ends with 2 | ends with 2 |
| redis.io or Docker Hub does not answer | ends with 2 | warning |

It ends with 1 for an error, and with 2 when a maker did not answer three times or gave an answer that it cannot read. Then start the run again: that is no "all good". On your own computer that can be the limit of GitHub, 60 questions an hour for one address (`HTTP 403`); `GITHUB_TOKEN="$(gh auth token)"` in front of the command raises it.

- A new image can come to Docker Hub some days after the version. A release waits for it.
- After a new patch change the images in `deploy/lib/pins.sh` (with the size of the download), `internal/release/release.go`, `ci.yml`, section 8 of `docs/COMPATIBILITY.md` and the command in `web/src/features/docs/commands.ts` together, and `redisSafe` when the notes speak of security. Tests compare them.
- GitHub sends the mail about a failed weekly run to whoever last changed its time, if the settings of that person allow it. It turns the schedule off after 60 days without activity in the repository: then turn it on again under Actions.

## Test data safety

- Integration tests default to ephemeral local containers and refuse hostnames outside an explicit allow-list.
- Destructive tests use random test prefixes/databases and verify target identity.
- Never load production secrets into ordinary CI.
- The vault in the repository was made for the tests: its names, its passwords and its secret are invented. A copy of a real vault is only read in an isolated protected environment, and nothing of it, no plaintext password above all, comes into the repository or into an output.

## Release gate matrix

| Gate | Required evidence |
|---|---|
| Pull request | Unit + HTTP + frontend, static checks, docs/traceability |
| Merge to default branch | The complete commands above. When the change touches the PostgreSQL or Redis adapter or the installer, also the six pairs of `integration`, and for a claimed extension its own job |
| Release candidate | The jobs of `release.yml` and the [rehearsal](#rehearsal-of-a-system) on every system |
| Production cutover | Live preflight, current backup, external TLS/Access tests, operator approval |
| Legacy retirement | Observation window, parity signoff, restore test, rollback rehearsal |

Flaky tests are failures to investigate, not rerun-until-green evidence.
