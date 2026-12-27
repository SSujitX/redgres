# Changelog

What each release brings, in plain words. The text of the GitHub release, <https://redgres.com/changelog/> and the update page of the console are made from this file.

What is not released yet stands under "Unreleased": one to three sentences about the whole, then the sections, one line for each point. "Upgrade notes" is what somebody has to know or do before the upgrade, and what may break. The release turns it into the new version (`scripts/changelog.py`).

## Unreleased

Upgrades no longer meet the limit of GitHub.

### Fixed

- `upgrade.sh`, the page **Updates and clean-up** and `install.sh --yes` find the newest version without the API of GitHub, which answers one internet address only 60 times an hour. A server that shares its address with others could be told to wait an hour, or that it has no internet.
- When GitHub refuses the list of older versions because of that limit, the message of `install.sh` names the command with the newest version. Before, it named 1.3.0.

## 1.5.1 (2026-12-27)

The upgrade no longer keeps the console away while it downloads pgAdmin and Redis Insight.

### Fixed

- An upgrade downloads new versions of pgAdmin and Redis Insight before it stops the console. Until now the console was away for the whole download, on a slow line for many minutes. When a download fails, both stay as they are, and the upgrade says so. PostgreSQL and Redis always ran on.
- When GitHub refuses a connection, the commands for the installation and the upgrade try it again. Until now one refusal ended them.

## 1.5.0 (2026-12-27)

New servers get PostgreSQL 19 and Redis 8.12, unless you choose older ones, and a server that you have keeps the versions it runs. A new page, **Extensions**, installs extensions of PostgreSQL such as pgvector and PostGIS and turns them on for each database. The Redis of a server that you have has security holes that a patch closes: upgrade Redgres first, then install the update of Redis in the console (see below).

### Upgrade notes

- **Redis needs an update for its security.** The upgrade of Redgres does not install it, because Redis restarts for it. After the upgrade, open **Updates and clean-up**, tick the box **Also the one that restarts Redis**, and install. When updates of PostgreSQL wait too, one box is for all of them, such as **Also the 3 that restart PostgreSQL and Redis**. Redis 8.2 becomes 8.2.13, and 8.8 becomes 8.8.6. Its keys and users stay. It is away until it has read them again: some seconds, or longer when there are many GB. This is for the Redis that Redgres installed. If you installed the application alone (`--app-only`), update your Redis yourself. If the page says "Redis has a newer version, which Redgres does not install", its files were changed, and Redgres leaves it alone.
- **A server that was first installed with 1.2.3 or older** keeps the users of Redis only in memory, unless you have used the command `redis-acl-persist` since: every restart of Redis or of the server deletes them. The update of Redis waits there until its users are in a file. The page **Updates and clean-up** says so, and **What to do** has the one command for it. Use it before you restart anything.
- Nothing moves your server to another major version of PostgreSQL or another series of Redis. PostgreSQL 18 stays 18, and Redis 8.2 stays 8.2.
- The makers of Redis end 8.8 on 29 January 2027. A server that has it goes on working and gets the patches until then. The way to 8.12 is a new server on which you restore a backup of the old one ("Move to another server" in the documentation of the console).
- If one of your databases has the old setting `standard_conforming_strings` off: PostgreSQL 19 does not have it any more. Before such a database can move to a server with 19, you have to turn it on. "Move to another server" in the documentation says how. On 18 and 17 nothing changes.
- The upgrade also loads new versions of pgAdmin and Redis Insight. Redis Insight is a bigger download than before, 406 MB instead of 111 MB. When less than about 2 GB of the disk are free, both stay as they are, and the upgrade says so.
- Automatic backups now begin at 02:30 in the time zone of the server, and no longer up to half an hour later. Nothing else about them changes until you choose something on the page **Backup and restore**. From then on the number of days that you choose there counts, and `REDGRES_BACKUP_KEEP` does not. If you changed `redgres-backup.timer` on the server with a file of your own, remove that with `sudo systemctl revert redgres-backup.timer` and choose the days and the time on the page.
- For scripts: `install.sh --yes` now installs PostgreSQL 19 and Redis 8.12. `--postgres 18 --redis 8.2` brings what it brought before. `--redis 8.8` still works, with a warning.

### Added

- PostgreSQL 19 and Redis 8.12, for new servers and for the application alone (`--app-only`).
- The page **Extensions**, under PostgreSQL in the menu. It lists 27 extensions with what each one is for: pgvector for search by meaning, PostGIS for maps, `pg_trgm` for search in text, `citext`, `pg_stat_statements` and more. **Install** shows what is downloaded and how far it is, and PostgreSQL keeps running. **Turn on** and **Turn off** are for one database at a time. Everything asks for your password first.
- An extension that PostgreSQL has to load when it starts, `pg_stat_statements`, is loaded from the same page. The page says before that PostgreSQL restarts for it, and puts the setting back if PostgreSQL does not start.
- A restore of a backup made with 1.4.0 or newer brings every extension of this list back by itself, also for a database that was deleted and for a backup file from another server. When the files of one are missing, the answer leads to the page **Extensions**.
- API keys and AI assistants can read which extensions there are and where each is on (`GET /api/v1/postgres/extensions`, the tool `redgres_postgres_extensions`). They cannot install or change one.
- Patches of Redis on the page **Updates and clean-up**. Before, Redis stayed at the version that was installed first.
- You choose when backups are made: on which days of the week, at what time, and for how many days they are kept. You can also turn automatic backups off. It is on the page **Backup and restore**, under **Automatic backups**.
- The documentation in the console says until when each version of PostgreSQL and Redis gets corrections ("What Redgres does").

### Changed

- A new server gets the newest versions that were tested: PostgreSQL 19 instead of 18, and Redis 8.12 instead of 8.2. Both came out in November 2026, and some extensions, such as TimescaleDB, have no package for PostgreSQL 19 yet. If you need one of them or like it calmer, choose 18. Redis 8.2 is there as well, and its makers support it until 1 September 2030.
- Redis 8.8 is not offered to new servers any more.
- The page **Backups** is now called **Backup and restore**, and its button **Open a file** is **Upload a backup**.
- pgAdmin 9.20, which knows PostgreSQL 19, and Redis Insight 3.12.0.
- When you restore a backup file on a new server whose Redis is too old for it, the empty Redis becomes 8.12. Before, it became 8.8.

### Fixed

- Typing a version at a question of the installer now chooses that version, and only Enter answers. Before, the first digit chose a row at once: 17 gave PostgreSQL 18.
- What you type while the installer or the uninstaller still works answers no question any more. Before, pressing Enter a few times answered all of them before you saw them.
- `./deploy/install.sh --non-interactive` asks nothing any more, as its help says. Before, it asked for the address of your computer when it could not tell it. Now the first page opens through SSH only then.
- An installation that was stopped, and then got a newer Redgres with `--app-only`, goes on with the newer one. Before, the older one replaced it.
- The commands in "Restore by hand" read the name of the database from its file, and delete after an error only what they made themselves. Every copy now has the date and time in its name, and there are commands to list the copies, to look into one, and to put it back.
- A backup file from a server with a newer PostgreSQL is refused before anything begins when you restore one database from it. Before, the restore began, and then it gave a wrong reason or could leave out a function.
- When a backup comes from a newer Redis than the server has, the page **Backup and restore** says so and shows how to move to a new server. Before, it sent you to **Updates and clean-up**, which does not help.
- With the high contrast of Windows, a chosen button in a row of buttons shows that it has the focus of the keyboard.

### Security

- Redis 8.2.13, 8.8.6 and 8.12.2. In older ones, commands that a Redis user had begun could run as the user `default`, who may do everything, after you had deleted that user.
- When the console makes a database or a new password for one, PostgreSQL gets only the check value that it stores, and not the password. Before, the password could stand in the log of PostgreSQL when that failed, and in `pg_stat_statements` when you had loaded it by hand. If you have, run `SELECT pg_stat_statements_reset()` once after the upgrade.
- A release of Redgres is no longer published while a patch of PostgreSQL or Redis is missing in it, and every week a check looks for new versions.

## 1.4.0 (2026-12-26)

Backups you can download and bring back: one database with a click, or everything on a new server. One command installs Redgres, and you create your account in the browser. After a crash Redgres no longer loses its own records.

### Upgrade notes

- **Health and backups** is now **Backups**. The state of the services is on Overview, and the disk space is on Live stats.
- `REDGRES_BACKUP_KEEP` counts days now, not backups: of each of the last 7 days that have a backup, the newest one stays, and always the two newest of all. The last good backup of a deleted database stays for 30 days more. Backups that you start yourself take room as well, so look at the free space on the page **Backups** now and then.
- To bring back a database, PostgreSQL has to be 18.7 or 17.12, because older ones have a security fault in the program that reads backups. The page says so when it is older, and leads to the updates.
- Backups made before this version cannot be downloaded, and they bring back only databases that still exist. Choose **Back up now** on the page **Backups** once after the upgrade, or wait for the next night.
- On AlmaLinux the upgrade installs the package with the extensions of PostgreSQL (`postgresql18-contrib` or `postgresql17-contrib`), which a restored database may need. PostgreSQL is not restarted for it.
- Redis users that you made before this version have no saved password, because Redgres never kept it. To get their URL on the page, choose **Rotate** once. That stops their old password at once, so put the new URL into the application right after.
- API keys that may show and renew passwords in Redis could only renew them. Now they can also read the saved ones, also keys that you made before this version. Delete a key that should not.
- Servers with less than about 2 GB of memory that were installed with 1.3.0 or older: Redis has 64 MB there, and when that is full it deletes the keys that were not used for the longest time. The upgrade does not change it. The documentation in the console says how to give it more ("If Redis is full").
- For scripts: `install.sh` now installs PostgreSQL, Redis, PgBouncer and the console. It installed the application alone before; that is `--app-only` now. Without a terminal, add `--yes`. On a server that has a PostgreSQL it changes nothing and says so.
- For new installations: port 8989 has no time limit any more while only your address may open it. `REDGRES_BOOTSTRAP_TTL=30m` in `/etc/redgres/redgres.env` and a restart of Redgres bring it back. When the installer cannot tell your address, the port now lets nobody in, and the first page opens through SSH; before, it was open to everybody then. `REDGRES_BOOTSTRAP_ALLOW_FROM` names the address.

### Added

- A page **Backups**: what is saved, whether its test passed, and **Back up now**. It shows what it does at the moment, and you can stop it.
- **Download** makes one file of a backup, locked with a password that you choose. It holds the databases made with Redgres, their users and passwords, and Redis. It does not hold files that your applications keep on the server, databases that somebody made without Redgres, and the domain. You can also open it without Redgres, with the free program `age`; the documentation says how.
- **Restore** brings back one database: beside the present one, so that you can take back only some rows, or in its place. The present one is always kept, and **Undo** puts it back. Whatever a backup holds, it cannot reach the server or your other databases while it comes back; what would need more rights is left out and named. A database with hypertables of TimescaleDB comes back only by hand; the documentation shows how. In its place, an application loses its connection and is away for some seconds.
- A deleted database can come back for 30 days, with its user and its old password.
- Redis can be brought back too, all keys together. What was there is kept until you delete it.
- A new server takes the file on its first page, **Restore from a backup file**, or with `sudo /opt/redgres/current/redgres restore FILE`. It brings back the databases, users, passwords, Redis, your account and the audit log. Its password is typed on the server, because the first page is not encrypted. The work goes on when you close the window and after a restart of the server. One database that cannot come back does not stop the others. Overview then lists what is left to do, such as the domain, and which databases are missing and why.
- Articles in the console: Backups, Restore a database, Move to another server, Open a backup file without Redgres, Restore by hand.
- One command installs everything: `curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash`. No clone and no root shell first. You choose the release, PostgreSQL, Redis, PgBouncer and the terminal with the arrow keys, from the versions that were tested, or take the recommended ones with `--yes`.
- One screen shows the installation: each step on one line and a percentage that comes from what `apt`, `dnf` and Docker report. All other output is in `/var/lib/redgres-install/install.log`. When a step fails you see the reason, and the same command continues where it stopped.
- The installer can install the waiting updates of the system first and removes the downloaded package files afterwards. It never restarts the server.
- `install-dev.sh` installs code that is not released yet, directly from `master`, on a server for tests. It needs no preparation any more: it brings the tools for the build, builds, and deletes them again. `install.sh` installs releases only.
- Updates and clean-up shows what a newer Redgres changes before you install it: first what you have to know, from every version between, then what is new, what the upgrade touches, and when the last good backup was. The menu, the owner menu and Overview say quietly that a version is out.
- You create your account in the browser, with a link that works once and for 30 minutes. The server keeps only a hash of it, and `sudo /opt/redgres/current/redgres setup-link` makes another one. No generated password has to be copied any more. If you lose yours, `sudo /opt/redgres/current/redgres create-owner --generate --replace` makes a new one and keeps your user name; on a server without a browser at hand it makes the account.
- `uninstall.sh` shows what is on the server, with sizes and numbers, and lets you choose: cancel, only the console, or everything, which needs the name of the server typed. `--list` shows it and changes nothing. Without a terminal it changes nothing either, unless you add `-y`: that removes everything without a question, also all databases and backups. `-y --app-only` removes only the console.
- After removing everything the server is what it was before: Docker, PostgreSQL and every package that came with Redgres go, too, unless something else needs them. The installer writes down what was there first, so this holds for new installations. On older ones Docker stays, and the end shows the commands that remove it.
- Overview shows the version of PostgreSQL and PgBouncer and how they do: uptime, connections, databases, size and cache hits; pool mode, clients, waiting clients and queries per second. Until now only Redis had this. Also for API keys and assistants: `GET /api/v1/postgres/status`.
- The page of a Redis user shows its connection URL at any time, as the page of a database does: **Copy** puts the whole URL into the clipboard, **Reveal** shows the password. New and rotated passwords are saved in the encrypted vault for that. One that no longer works in Redis is never shown.
- A new installation fits PostgreSQL and Redis to the memory of the server: a quarter each, an eighth below about 2 GB. A full Redis refuses to store more and deletes nothing. Overview warns when it is 90% full, and says what happens then.
- `upgrade.sh` says in a few lines which version was here, which one runs now, what you have to do, and how to get back. Everything else is in `/var/lib/redgres-install/upgrade.log`; `--verbose` shows it.

### Changed

- Deleting a database accepts the newest backup as the copy outside the server when you downloaded it and say that you have the file. Before, only a copy command on the server counted.
- While a restore runs, an update, a restart of a service and a rollback change nothing and say why. Start them again when it is done.
- New installations: PgBouncer connects again within a second after a restart of PostgreSQL, before after 15 seconds.
- The setup address of a new server, port 8989, no longer closes 30 minutes after the start in the middle of your work. It stays open for the address you installed from, also after a restart, until you sign in at your own domain. Then it closes by itself, for good; with a domain but without a Cloudflare Tunnel you close it under **Domain & Network**. On a server where it has closed, it stays closed. It is not encrypted, so Overview says so there and leads to **Domain & Network**.

### Fixed

- After a crash or a power failure, Redgres could lose what it had recorded since its last backup or the last `redgres` command on the server: its settings, API keys, a new password of the console, the audit log. Every version so far had this fault. It touched only the records of Redgres, never PostgreSQL or Redis. A normal restart and the upgrade keep everything.
- A new password that you made on the server with `create-owner` while version 1.3.0 ran could leave the index of the audit log wrong. No entry is lost, but every backup of the records of Redgres would fail. 1.4.0 looks for that at each start and builds the index again.
- Connecting a domain could leave the settings file of Redgres empty when the disk was full or the server crashed at that moment. Now the former settings stay.
- `upgrade.sh` completes an installation that was made with an older clone of this repository. Its installer takes the newest program, but not the helpers of the console, and the upgrade then said "Already up to date".
- After an upgrade, the summary no longer says that port 8989 is open when it is closed for good. It names the way in that works, and the rollback command that needs no clone.
- An update on a server without `curl` was called done without a look at whether the new version starts. Now it is always looked at, and Redgres goes back to the version before when it does not start.
- `redgres create-owner` without `--sqlite-path` made a new, empty database in the folder where you happened to be, closed that folder to other users, and said that all was well; the lost password stayed lost. Now it finds the account of the server, whatever folder you are in.
- On Debian 12, a package that you updated from **Updates and clean-up** counted as chosen by you from then on, so the clean-up never offered to remove it, even when nothing needed it any more.
- When the clock of the server was set back by a few seconds just after a click, the console could say that an update, a clean-up or a restart had not started. It no longer takes that for an old request.

## 1.3.0 (2026-12-24)

A new console for PostgreSQL, Redis and the server under them: rows and keys that can be changed, live stats, logs, updates, a terminal, an API with an MCP server, and a backup every night that is restored as a test. It runs on seven Linux systems.

### Upgrade notes

- Redis on servers installed with 1.2.3 or earlier keeps its ACL users in memory only: a Redis restart deletes them. After updating, run the `redis-acl-persist` command that the update prints. Redis restarts for a few seconds.
- The logs of the server are now kept below 1 GB together: the journal, PostgreSQL, PgBouncer, and the copies `rsyslog` makes. The oldest go first, and the first run starts with the update. If you need older lines, copy them off the server before; afterwards choose another limit in Settings. The audit log keeps one year and at most 100,000 events; it had no limit before.
- Dropping a database now needs a backup from the last 24 hours that passed its restore test and was copied off the server. Put your copy command in `/etc/redgres-offhost` and name it in `REDGRES_BACKUP_OFFHOST_COMMAND` first ([BACKUP_RECOVERY.md](docs/BACKUP_RECOVERY.md)).
- On a full installation the update turns on a daily backup at about 02:30. It keeps the newest 7 sets in `/var/lib/redgres/backups`; look whether the disk has room for them, or lower `REDGRES_BACKUP_KEEP`.
- Reading and changing rows now signs in to the database as its own project user, no longer as the PostgreSQL administrator. A database whose saved password is missing or no longer works shows its tables, but its rows only after **Rotate**.
- Databases on servers installed with 1.2.3 or earlier have no text encoding (`SQL_ASCII`): they count and sort bytes and accept broken text. New installations and new project databases get UTF-8. Existing databases stay as they are; a dump and a restore into a new project database moves one ([OPERATIONS.md](docs/OPERATIONS.md#databases-without-a-text-encoding)).
- Redgres writes to a journal of its own, so its lines cannot push out those of the system. Read it with `journalctl --namespace=+redgres -u redgres`; without the option you see the older lines only.
- Updating restarts the Cloudflare Tunnel connector once, because it no longer runs as root.
- The terminal of the console is off after an update. To use it, run `sudo /opt/redgres/current/redgres terminal on` once on the server and type your Redgres password. It works over HTTPS or an SSH port forward, never on port 8989.
- The log of the Redis container is limited only after the container was made again. The update does not restart Redis; it prints the command.
- `uninstall.sh` now deletes only the PostgreSQL cluster, PgBouncer, and Redis that Redgres created. `--purge-all-databases` is the explicit way to delete everything.
- For scripts: TLS issuance answers `202` and continues in the background; read the result from `GET /api/v1/domain`.

### Added

- The console has a new design, in a light and a dark theme, for phone, tablet and desktop. It works with the keyboard alone, asks before a password that is shown once is lost, and explains in plain words what each action does. The menu has a section for PostgreSQL, Redis and the server, each a tree that opens and closes. pgAdmin and Redis Insight stand with their engine.
- A terminal: a root shell on the server, in the console. It asks for your Redgres password at every connect. A small root service checks it against its own copy of the hash, so the web process cannot open a shell by itself. When you change your password, the terminal follows. The installer asks whether to turn it on; the default is no. A lost connection or an update of Redgres does not end the work. Every opening is in the audit log.
- A Logs page: Redgres, backups, PostgreSQL, PgBouncer, Redis, pgAdmin, Redis Insight, the tunnel, certificates, sign-ins, the kernel and the system, each on its own, live, with filters for level, time and text. Known kinds of secrets are hidden.
- Logs and records can no longer fill the disk. Health and backups shows how much of the disk is free, and in Settings you choose how much space the logs may have and how long the audit log is kept. Updates keep the running version and the two before it, and remove older ones.
- Every password of a database or Redis user now comes with its connection URLs, direct and pooled. They name an address that really answers, and say whether it answers other computers or programs on the server only.
- PostgreSQL can be opened to other computers in the console, under Settings: for the addresses you enter, with your password, encrypted. The URLs then name your domain or the IP address of the server. It is closed until you open it, and one click closes it again. An opening that fails, or is cut off by a power failure, is taken back; closing never opens anything again. When Redgres can no longer keep the rules against administrators up to date, it closes access by itself and says why. Settings says when no firewall of the server backs the list of addresses. The audit log says to whom it was opened and how that ended.
- Live stats: processor, memory, disks, network, the services of Redgres and the busiest processes, now and over the last hour. An API key that may read the platform sees them too, with the names and accounts of the busiest processes.
- Updates and clean-up: the console shows which updates of the system wait, which of them restart the databases, and what can go to make room. It installs exactly what you saw, restarts a service or the server, and updates Redgres. Each action asks for your password; updates that restart the databases are a separate choice.
- **Free up space** on Live stats gives back memory and room on the disk in one step, shows the size of each part before, and what was freed after. No program is stopped. If nothing can be freed, it says why.
- The whole menu is in view from 640px of window height on, and it ends at the lower edge of the window: API and MCP, Settings and Documentation stay there while a group opens or closes. The health of the server is in the top bar, with its word at every width and a mark of its own shape for each state. The version is in the owner menu.
- The full installation also runs on Ubuntu 22.04, Debian 12 and 13, and AlmaLinux 9 and 10, there with SELinux enforcing.
- On AlmaLinux 9 and 10, updates and clean-up use `dnf`, access from other computers uses firewalld, and Logs, Live stats and the documentation show the files and commands of that system.
- API keys: scripts can use the same API as the console, with the rights you choose for each key and an end date. A key only reads unless you allow more, and can never open the terminal, make keys or turn on data changes. The audit log names the key behind every change, and says when one key is used from many addresses. The API describes itself at `/api/v1/openapi.json`.
- An MCP server at `/mcp`: Claude, Cursor, Codex and other AI assistants can work with the server through 47 tools, as far as their key allows. The API and MCP page has the settings for each client.
- Complete documentation inside the console: 33 articles and 177 server commands, each with what it does and whether it changes or interrupts something. A command can be copied or put into the terminal.
- Databases, tables and Redis users open at full width below their list, no longer in a panel at the side.
- Rows can be added, changed, sorted and deleted, and one table can be emptied. Changes wait until you have seen every old value next to the new one and entered your password. A row that someone else changed in the meantime is not overwritten.
- A Keys page for Redis: groups, search, every value, changes with the same review, expiry times, and deleting keys.
- Settings: one page for everything that can be changed. Access to PostgreSQL from other computers, a switch for each kind of data change, the space for logs and records, and your password. All switches start turned off. Settings on the server still win.
- A daily backup of every PostgreSQL database, Redis and the Redgres state. Each set is restored into throwaway copies before it counts as good. Install and update turn it on; Health and backups shows the last result; an optional command of yours copies each set off the server. A database that cannot be dumped or restored does not stop the backup of the others: the run counts as failed and names it, and its last good dump is kept.
- Pages have their own address, so reload, bookmarks, and Back work.
- `install.sh --release-tarball` installs a local release. A failed install prints the command that continues it. Updates can be retried, and `--repair` reinstalls the running version.
- The console is always reachable through an SSH port forward, also after the domain was disconnected.

### Security

- Built with Go 1.27.5, which fixes six flaws in Go's own library that Redgres could be reached through.
- Code stored in a project database, such as a cast, an operator or a trigger, could run with the rights of the PostgreSQL administrator when its rows were read or changed in the console. It now runs only as the user of that database.
- Someone who had taken over the web process could write lines into `redgres.env` that made every later update and rollback fail, or that sent control characters to root's terminal. Neither works any more: an update goes on with the last settings that worked, and says so.
- Someone who had taken over the web process could also stop every update and rollback with a link in the place of one of its request files, or a pipe in the place of the tunnel token. Neither stops them now, nor does a trigger that does not start.
- Someone who had taken over the web process could plant a link in its folder and, at the next update, installation or `create-owner` on the server, be given a file or folder of root, and with it the server. Root no longer opens the state of the web process or follows links at these places. The same is closed for the files of pgAdmin, for the folders of the containers, and for the user `postgres` when a certificate is installed or renewed.
- Uninstalling follows no link that the accounts `postgres` or `redgres` left in their folders, and no longer runs a compose file from the folder of the web process. With one, somebody who had taken over that process could have had containers and volumes of another project removed.
- GitHub Actions are pinned to commits, and a release is published only after the Go, web, and installer tests pass, including the live PostgreSQL and Redis tests, and only from the default branch.

### Fixed

- Redis: every ACL change is saved to disk, and rules left by hand-written selectors are cleared. The console warns when Redis cannot save them.
- The application-only installer no longer reports success with a console that cannot start. Without PostgreSQL and Redis in the settings it says what is missing, how to start Redgres then, and ends with an error code. It names the PostgreSQL user `redgres_admin`, which can create databases and users, in place of the superuser `postgres`.
- An update or rollback that a power failure cut off no longer leaves the server stuck: run the same command again, and it first brings back the release that ran before.
- The triggers for the tunnel, the certificates and the setup port come back within an hour when something stopped them, and a rollback starts them all again.
- PostgreSQL: duplicating a database keeps sequence ownership; a clone interrupted by a restart is never reported as finished without proof; other changes to the same database wait for it; large integer keys are exact; extension tables are not truncated.
- pgAdmin could not reach PostgreSQL or PgBouncer, because its container had a network of its own and the databases listen on the server only. The next update corrects it.
- A project database that is marked as a template stays visible in the console.
- A change of a row whose answer was lost says that it may have been saved, instead of that it failed.
- Domain: connecting with Cloudflare OAuth works from a normal browser; a failed apply removes what it created; existing DNS records and Access apps are never replaced without confirmation; port 8989 is really closed; a disconnect can be finished with a new token.
- Sessions: an expired session returns to the sign-in form and clears shown passwords; signing out also ends access to pgAdmin and Redis Insight, including open connections, and clears every other tab of the console; a sign-in lockout ends without a reload.
- Long operations are no longer cut off by the server's write timeout. Dropping a large or busy database is not cancelled halfway; Redgres says when PostgreSQL is still working and records the final result.
- Domain & Network no longer stays blocked, and a disconnect no longer stays pending, when the root TLS helper is missing. Replacing existing Cloudflare records or Access apps first writes them to the server log.
- Installer: command failures that were hidden now stop the install; passwords are filtered from logs with Ubuntu's default `awk`; the first-run port is limited to the operator's address by the listener as well as the firewall; another Cloudflare tunnel on the server keeps running. A working Docker engine is used as it is. A server that cannot change its host name, or has no public address of its own, no longer stops the install. The installer says when port 8989 closes for good and how to sign in through SSH afterwards. It notices a service that was enabled but did not start.
- Uninstall keeps a cloudflared package it did not bring, runs the local script instead of a download, no longer calls `apt-get autoremove`, and checks reliably whether a cluster was really deleted. It takes the package repositories it added along with their keys; a leftover entry without its key made `apt-get update` report errors.
- Servers installed before 1.1.6 get the record of their PostgreSQL cluster with the next update. Without it, renewed certificates did not reach PostgreSQL.
- A rollback was always refused on a server without the TLS helper. It works there now.
- The health mark follows the server while the console is open, and says **No answer** instead of staying green when the server does not answer.
- Back opens the database, Redis user or key again that was open. Their names stay out of the history of the browser.
- What you open stands clear of the top bar, and checkboxes fit the dark theme.
- In dialogs, an error no longer hides the field to correct. Phones no longer zoom into the page when a field is touched. Marks, switches and choices are visible in the high contrast colors of the system. Long commands in the documentation break between names, not inside them.
- When something cannot be loaded, the console says what is wrong and what that means, with one **Try again** beside it.
- Tables are emptied and databases are deleted: the buttons, questions and messages no longer say truncate or drop. The API and the audit log keep their names.
- The console no longer says Degraded because PgBouncer or Redis was never set up, and Security overview no longer counts PostgreSQL's own database as something to fix.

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
