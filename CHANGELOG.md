# Changelog

All notable changes to Redgres will be documented here. The project intends to follow Semantic Versioning after its first public release.

## Unreleased

### Upgrade notes

- Redis on servers installed with 1.2.3 or earlier keeps its ACL users in memory only: a Redis restart deletes them. After updating, run the `redis-acl-persist` command that the update prints. Redis restarts for a few seconds.
- `uninstall.sh` now deletes only the PostgreSQL cluster, PgBouncer, and Redis that Redgres created. `--purge-all-databases` is the explicit way to delete everything.
- Dropping a database now needs a backup from the last 24 hours that passed its restore test and was copied off the server. Put your copy command in `/etc/redgres-offhost` and name it in `REDGRES_BACKUP_OFFHOST_COMMAND` first ([BACKUP_RECOVERY.md](docs/BACKUP_RECOVERY.md)).
- Reading and changing rows now signs in to the database as its own project user, no longer as the PostgreSQL administrator. A database whose saved password is missing or no longer works shows its tables, but its rows only after **Rotate**.
- The terminal of the console is off after an update. To use it, run `sudo /opt/redgres/current/redgres terminal on` once on the server and type your Redgres password. It works over HTTPS or an SSH port forward, never on port 8989.
- The logs of the server are now kept below 1 GB together: the journal, PostgreSQL, PgBouncer, and the copies `rsyslog` makes. The oldest go first. If you need more, choose it in Settings right after the update; the first run follows within an hour.
- Updating restarts the Cloudflare Tunnel connector once, because it no longer runs as root.
- API keys that may read the platform, also those you made before, now see the live stats, with the names and accounts of the busiest processes, and which updates of the system wait. If you gave such a key to somebody else, decide whether that is fine.
- TLS issuance answers `202` and continues in the background; read the result from `GET /api/v1/domain`.

### Added

- The console has a new design, in a light and a dark theme, for phone, tablet and desktop. It works with the keyboard alone, asks before a password that is shown once is lost, and explains in plain words what each action does. The menu has a section for PostgreSQL, Redis and the server, each a tree that opens and closes. pgAdmin and Redis Insight stand with their engine.
- A terminal: a root shell on the server, in the console. It asks for your Redgres password at every connect. A small root service checks it against its own copy of the hash, so the web process cannot open a shell by itself. When you change your password, the terminal follows. The installer asks whether to turn it on; the default is no. A lost connection or an update of Redgres does not end the work. Every opening is in the audit log.
- A Logs page: Redgres, backups, PostgreSQL, PgBouncer, Redis, pgAdmin, Redis Insight, the tunnel, certificates, sign-ins, the kernel and the system, each on its own, live, with filters for level, time and text. Known kinds of secrets are hidden.
- Redgres writes to a journal of its own, so its lines cannot push out those of the system: `journalctl --namespace=+redgres -u redgres`.
- Logs and records can no longer fill the disk. Health and backups shows how much of the disk is free, and in Settings you choose how much space the logs may have and how long the audit log is kept. Updates keep the running version and the two before it, and remove older ones.
- Every password of a database or Redis user now comes with its connection URLs, direct and pooled. They name an address that really answers, and say whether it answers other computers or programs on the server only.
- PostgreSQL can be opened to other computers in the console, under Settings: for the addresses you enter, with your password, encrypted. The URLs then name your domain or the IP address of the server. It is closed until you open it, and one click closes it again. An opening that fails, or is cut off by a power failure, is taken back; closing never opens anything again. Settings says when no firewall of the server backs the list of addresses.
- Live stats: processor, memory, disks, network, the services of Redgres and the busiest processes, now and over the last hour. API keys can read them.
- Updates and clean-up: the console shows which updates of the system wait, which of them restart the databases, and what can go to make room. It installs exactly what you saw, restarts a service or the server, and updates Redgres. Each action asks for your password; updates that restart the databases are a separate choice.
- **Free up space** on Live stats gives back memory and room on the disk in one step, shows the size of each part before, and what was freed after. No program is stopped. If nothing can be freed, it says why.
- The whole menu is in view from 640px of window height on. The health of the server moved from its lower end to the top bar, and the version to the owner menu.
- The full installation also runs on Ubuntu 22.04, Debian 12 and 13, and AlmaLinux 9 and 10.
- API keys: scripts can use the same API as the console, with the rights you choose for each key and an end date. A key only reads unless you allow more, and can never open the terminal, make keys or turn on data changes. The audit log names the key behind every change, and says when one key is used from many addresses. The API describes itself at `/api/v1/openapi.json`.
- An MCP server at `/mcp`: Claude, Cursor, Codex and other AI assistants can work with the server through 47 tools, as far as their key allows. The API and MCP page has the settings for each client.
- Complete documentation inside the console: 33 articles and 177 server commands, each with what it does and whether it changes or interrupts something. A command can be copied or put into the terminal.
- Databases, tables and Redis users open at full width below their list, no longer in a panel at the side.
- Rows can be added, changed, sorted and deleted, and one table can be emptied. Changes wait until you have seen every old value next to the new one and entered your password. A row that someone else changed in the meantime is not overwritten.
- A Keys page for Redis: groups, search, every value, changes with the same review, expiry times, and deleting keys.
- Settings: one page for everything that can be changed. Access to PostgreSQL from other computers, a switch for each kind of data change, the space for logs and records, and your password. All switches start turned off. Settings on the server still win.
- A daily backup of every PostgreSQL database, Redis and the Redgres state. Each set is restored into throwaway copies before it counts as good. Install and update turn it on; Health and backups shows the last result; an optional command of yours copies each set off the server.
- Pages have their own address, so reload, bookmarks, and Back work.
- `install.sh --release-tarball` installs a local release. A failed install prints the command that continues it. Updates can be retried, and `--repair` reinstalls the running version.
- The console is always reachable through an SSH port forward, also after the domain was disconnected.

### Security

- Built with Go 1.27.5, which fixes six flaws in Go's own library that Redgres could be reached through.
- Code stored in a project database, such as a cast, an operator or a trigger, could run with the rights of the PostgreSQL administrator when its rows were read or changed in the console. It now runs only as the user of that database. When a backup is tested, each dump is restored in a throwaway cluster of its own.
- Text that code in a project database sends along with an error counts toward the size limit in every field.
- Someone who had taken over the web process could write lines into `redgres.env` that made every later update and rollback fail, or that sent control characters to root's terminal. Neither works any more: an update goes on with the last settings that worked, and says so.
- Someone who had taken over the web process could also stop every update and rollback with a link in the place of one of its request files. Both remove it now, and a trigger that does not start no longer ends them.
- Someone who had taken over the web process could plant a link in its folder and, at the next update, installation or `create-owner` on the server, be given a file or folder of root, and with it the server. Root no longer opens the state of the web process or follows links at these places. The same is closed for the files of pgAdmin, for the folders of the containers, and for the user `postgres` when a certificate is installed or renewed.
- Someone who had taken over the web process could keep the job that opens and closes PostgreSQL from running, or make it say "closed" while PostgreSQL was open, with a link, a folder or a role with a strange name. None of it works any more. A pipe in place of the tunnel token no longer stops an update.
- Uninstalling follows no link that the accounts `postgres` or `redgres` left in their folders, and no longer runs a compose file from the folder of the web process. With one, somebody who had taken over that process could have had containers and volumes of another project removed.

### Fixed

- Redis: every ACL change is saved to disk, and rules left by hand-written selectors are cleared. The console warns when Redis cannot save them.
- The application-only installer no longer reports success with a console that cannot start. Without PostgreSQL and Redis in the settings it says what is missing, how to start Redgres then, and ends with an error code.
- An update or rollback that a power failure cut off no longer leaves the server stuck: run the same command again, and it first brings back the release that ran before.
- A rollback also starts the triggers for the tunnel and the setup port again.
- PostgreSQL: duplicating a database keeps sequence ownership; a clone interrupted by a restart is never reported as finished without proof; other changes to the same database wait for it; large integer keys are exact; extension tables are not truncated.
- pgAdmin could not reach PostgreSQL or PgBouncer, because its container had a network of its own and the databases listen on the server only. The next update corrects it.
- Backup: one database that cannot be dumped or restored no longer stops the backup of the others. The run still counts as failed and names the database, and its last good dump is kept. The console and `redgres backup status` show which databases have no good backup, and why.
- A project database that is marked as a template stays visible and is backed up.
- The audit log says to whom PostgreSQL was opened and how that ended, and shows the old and the new limit. One API key can no longer push out the events of others.
- A change of a row whose answer was lost says that it may have been saved, instead of that it failed.
- Domain: connecting with Cloudflare OAuth works from a normal browser; a failed apply removes what it created; existing DNS records and Access apps are never replaced without confirmation; port 8989 is really closed; a disconnect can be finished with a new token.
- Sessions: an expired session returns to the sign-in form and clears shown passwords; signing out also ends access to pgAdmin and Redis Insight, including open connections, and clears every other tab of the console; a sign-in lockout ends without a reload.
- Long operations are no longer cut off by the server's write timeout. Dropping a large or busy database is not cancelled halfway; Redgres says when PostgreSQL is still working and records the final result.
- Domain & Network no longer stays blocked, and a disconnect no longer stays pending, when the root TLS helper is missing. Replacing existing Cloudflare records or Access apps first writes them to the server log.
- Installer: command failures that were hidden now stop the install; passwords are filtered from logs with Ubuntu's default `awk`; the first-run port is limited to the operator's address by the listener as well as the firewall; another Cloudflare tunnel on the server keeps running. A working Docker engine is used as it is. A server that cannot change its host name, or has no public address of its own, no longer stops the install. The installer says when port 8989 closes for good and how to sign in through SSH afterwards. It notices a service that was enabled but did not start.
- Uninstall keeps a cloudflared package it did not bring, runs the local script instead of a download, no longer calls `apt-get autoremove`, and checks reliably whether a cluster was really deleted.
- Servers installed before 1.1.6 get the record of their PostgreSQL cluster with the next update. Without it, renewed certificates did not reach PostgreSQL.
- A rollback was always refused on a server without the TLS helper. It works there now.
- The health mark follows the server while the console is open, and says **No answer** instead of staying green when the server does not answer.
- Back opens the database, Redis user or key again that was open. Their names stay out of the history of the browser.
- In dialogs, an error no longer hides the field to correct. Phones no longer zoom into the page when a field is touched. Marks, switches and choices are visible in the high contrast colors of the system.
- Settings says once that something could not be loaded, with one button to try again.
- The console no longer says Degraded because PgBouncer or Redis was never set up, and Security overview no longer counts PostgreSQL's own database as something to fix.
- The audit log is bounded to one year and 100,000 rows.

### Release process

- GitHub Actions are pinned to commits, and a release is published only after the Go, web, and installer tests pass, including the live PostgreSQL and Redis tests, and only from the default branch.

## 1.2.3 and earlier

Release notes are on GitHub. Early foundation work:

### Fixed

- Databases details ignore a slower prior selection; long identifiers wrap; details announce loading and show the full security flag set.
- Table-list connections pin `search_path` (including `pg_temp`) at startup, re-validate the database name in the adapter, and fetch at most 501 catalog rows.

### Added

- Wave 0 compiling foundation: `github.com/SSujitX/redgres` on Go 1.27.0, Chi v5.3.2, `modernc.org/sqlite` v1.57.0, fail-closed Core configuration, checksummed SQLite migrations, `/api/v1/healthz`, embedded React 19.2.8 boot document, and a SHA-pinned CI skeleton.
- Owner auth (AUTH-001–005, login/logout audit): CLI `create-owner`, Argon2id PHC hashes (`golang.org/x/crypto` v0.55.0), hashed sessions/CSRF, origin+CSRF mutations, username+IP lockout, and `/api/v1` login/logout/session.
- Browser login and authenticated shell chrome (tokens.css). Login never calls `/api/v1/healthz`. Navigation search is client-side only. Redis pages remain “Not connected” placeholders.
- PostgreSQL read-only inventory (PG-001/002): `GET /api/v1/postgres/databases` and `/{db}` via `pgx/v5` `v5.10.0`, plus a Databases ledger/details view. Protected names/owners 404 like missing databases. Vault status is `not_available`. No mutations.
- PostgreSQL table list API (PG-007 partial): `GET /api/v1/postgres/databases/{db}/tables` lists `BASE TABLE` schema/name pairs (cap 500). No row browse or quoting of those names.
- Databases inspector table list (PG-007 partial): schema/name pairs, empty/503/truncated, and stale-selection isolation.
- PostgreSQL row browse API (PG-007 partial): `GET .../tables/{schema}/{table}/rows` with offset/limit and bounded `q`. No DELETE.
- Databases inspector row browse (PG-007 partial): activate a table to load a bounded row grid, submit `q`, and page Previous/Next. No DELETE.
- Initial product, architecture, security, migration, deployment, backup, testing, operations, and open-source specifications.
- Agent instructions, architecture decision records, contribution templates, and requirements traceability skeleton.
