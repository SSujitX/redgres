# Changelog

What each release brings, in plain words. The text of the GitHub release, <https://redgres.com/changelog/> and the update page of the console are made from this file.

What is not released yet stands under "Unreleased": one to three sentences about the whole, then the sections, one line for each point. "Upgrade notes" is what somebody has to know or do before the upgrade, and what may break. The release turns it into the new version (`scripts/changelog.py`).

## Unreleased

## 1.7.0 (2027-01-02)

Redgres is an early alpha: use it with caution. A wrong answer in the installation can now be corrected.

### Upgrade notes

- **Redgres calls itself an alpha until 2.0.0.** Few servers run it so far. Nothing was taken away, and the upgrade works as before.
- The releases before this one are no longer on GitHub, so `--version` cannot name them any more.

### Added

- **The installation shows all your answers in one list before it begins, and each can be changed there**: go to its line and press Enter. It begins only with "Install now".
- **Esc or the left arrow goes back to the question before.** A line below the answers says so.

### Fixed

- A restore of everything that was cut off right after it brought the account, and then goes on by itself, no longer takes over the sign-in addresses of the old server too early.

## 1.6.5 (2026-12-31)

A restart of the console closes hardly any request without an answer any more.

### Fixed

- **A page or a click that comes in the instant in which the console restarts gets its answer.** Before, about one in a hundred restarts of our tests closed such a request without one. Through a domain it can still happen, very rarely: load the page again, the request was not carried out. The same now holds for pgAdmin and Redis Insight, which a restart of the console cut off in the middle of an answer: they get up to three seconds to finish it.

## 1.6.4 (2026-12-31)

The screens of the installation, the upgrade and the uninstallation look better.

### Changed

- **The installation begins with the name of Redgres in large letters**, and ends with the link for your account between two lines, in bold and underlined, so that nobody overlooks it. Nothing stands beside the link, so it can be copied whole. A narrow window and a terminal without these signs get a simpler screen.
- **The upgrade and the uninstallation show how they began and how they ended in a box each.** In a script and in the log of the console they are plain lines, as before.

## 1.6.3 (2026-12-31)

Redgres was gone through once more as a whole, point by point, and then attacked on a rented server of our own: as a stranger, as a hacked website, and as a program on the same server. This release repairs what that showed, and what more than 400 power cuts and kills showed. With it the README calls Redgres ready for production, and says what is tested and what is not.

### Upgrade notes

- **`systemctl stop redgres` no longer frees the ports of the console.** Root keeps them now, so a page waits until the console is back instead of showing an error, and systemctl rightly says that some sockets are still active. The command that frees them is in the operations guide, under "The ports of the console".
- **If the upgrade says that another program has a port of the console, do not sign in before that program is gone.** The message names it, with its process and account.
- The upgrade adds one line at the beginning of `pg_hba.conf` and one entry to `pgbouncer.ini`. PostgreSQL, PgBouncer and Redis are not restarted. Without that line nobody can sign in on port 6432, so leave it there.
- If you run a Redis of your own on port 6380 of the server, under an account other than root and without TLS: give it another port, or the console no longer signs in to it.
- A script that changes Redis users may get the code `outcome_unknown` with a 503 where it got `dependency_unavailable`. It means: load the user again before you repeat the change.
- If you go back to 1.6.2, all data stays, and the old behaviour returns. Restore Redis with 1.6.3 and not with 1.6.2, which leaves out the users of applications.

### Added

- **An alert when one website takes the room that all of them share for locks in PostgreSQL.** When it is full, every website gets errors and nobody can sign in. The console names the database and the user that hold the most, and **Activity** ends their connections, also when PostgreSQL has no room left.
- **All Redis users are listed, also 5,000 of them**, with a search and **Load more**. Before, the page stopped at 500. API keys and MCP can ask for pages with `limit` and `cursor`, and search with `q`.
- Answers of the API and of MCP with a pooled URL name the drivers that lose rows there (`pooled_unsafe_for`), so that scripts and assistants take the direct URL for them.
- Each release has a list of all its parts, `redgres_<version>_sbom.cdx.json` (CycloneDX), with each part's version and licence, and a checksum for every part but Go itself and the handful copied into the source. The package contains the texts of the licences.

### Changed

- With hundreds of databases and thousands of Redis users, the lists, the search and the pages of a user answer at once, in tens of milliseconds where 1.6.2 took around a second, and up to nearly two for a change. Sizes follow a moment later.
- A new installation refuses PgBouncer below 1.26.2, the lowest version that Redgres was tested with. An upgrade leaves yours as it is.
- PgBouncer has places for 1,024 programs that connect at the same moment, for example after a restart. On a server that runs already this counts from its next restart.
- The documentation says how to turn on Redis Object Cache of WordPress (with its button, not with `wp redis enable`), what BullMQ, django-redis and Rails are refused, that Sidekiq does not fit, what to do about "out of shared memory", and what the limits for one website do not cover.
- The console now works with a keyboard alone and names its controls for a screen reader, checked against the rules of WCAG 2.2 AA that a program can check, in light and dark, on a phone as narrow as 320 px, and at 200 % to 400 % zoom. The checks found and repaired the names of buttons, the focus ring, the focus after a dialog closes, and the contrast of faded numbers shown while the server does not answer. It was also tested on a real Safari on a Mac and on an iPhone simulator, which showed a long press that marked text and lost the press.

### Fixed

- **A password change that was cut off no longer leaves the old password in Redgres.** A restart at the wrong moment did that, and **Reveal** showed the old one as the right one. The password and its saved copy now change together or not at all, and **Reveal** and **Copy** offer **Rotate now** when PostgreSQL no longer takes a saved password.
- **Redis users of applications come back from a backup.** With 1.6.0 to 1.6.2 a restore of Redis or of everything left out each user with the preset for applications, and named it as "A Redis user with other rules". They come back now, also from backups that were made before.
- **An installation that was cut off, also by a power cut, goes on with the same command** and ends as the same server. Before, it could stop for good when PostgreSQL was just making its files, when an image of Docker was damaged, or on AlmaLinux when the packages were half installed. The uninstaller cleans up after such an installation, too.
- **An upgrade that does not fit on the disk is refused before anything changes**, and says how much room it needs. One from a downloaded archive works without a network. One that was cut off leaves no files behind.
- **A backup stops while 256 MB are still free** when something else fills the disk during it. Before, it could write until nothing was left, and PostgreSQL stops on a full disk. The page says that the room was not enough, and names what is missing.
- **A backup upload that broke off no longer continues under a second download of the same backup.** The two are locked differently, so the file on the server was mixed and could not be opened. Redgres now tells them apart by the first bytes of the file, which hold no secret, and starts fresh when it is a different backup.
- A power cut soon after an update of Redis, pgAdmin or Redis Insight can no longer leave a damaged image behind.
- A download of a backup counts as soon as every byte was sent. Sometimes the console said that it broke off, and then refused to delete a database because of it.
- The log clean-up no longer takes away much more of the system journal than the size you set. Before, at the smallest setting even the newest entries could go; the newest lines now stay.
- When Redis took a change and its answer got lost, the console looks again instead of saying that the change failed. The same when the page was closed right after it, and when only the audit log could not be written.
- **Rotate** no longer gives out a password for a user whose end date in PostgreSQL has passed. It says why.
- After a start of Redis with thousands of users the console no longer calls it unavailable.
- An extension that is on in more than 100 databases can be updated, 100 at a time.
- A server on which `REDGRES_ADDRESS` is not `127.0.0.1:8790` can be updated. Before, the update asked at the wrong port and took the new version back.
- Redis could stay down for good when the job that updates it was killed while Redis was slow to stop. The next check now starts it again.
- `install-dev.sh` finds the checksum of the package also when `SHA256SUMS` names more than one file.

### Security

- **Another program on your server can no longer take the place of the console.** Up to 1.6.2 its ports were free for a moment at every update, crash and server start, so a hacked website could take one and show you a false sign-in page at the right address. Root holds them now from the start of the server; the first upgrade to 1.6.3 still has a gap of about a second, and it checks whether anyone used it.
- **Another program can no longer get the passwords of Redgres by taking the port of Redis, PostgreSQL or PgBouncer while that is down.** The console, a restore and PgBouncer make sure who answers before they send anything. The overview, the alerts and the messages say when another program has such a port, and which account it runs under.
- **Redis Insight is no longer open to the rest of the server.** Up to 1.6.2 any account or container could reach it on port 5542 without a password, read and change Redis, and read out the passwords it kept. It now listens only inside its own container, publishes no port, and is reached through a folder that only root, Redgres and the container may enter.
- **A setup address that has closed stays closed, also when the console itself was taken over.** On a server that came from 1.6.2 or older, the console could delete the note that says so. It belongs to root now.
- New databases, roles and Redis users cannot take a protected name in capitals either, and protected names are refused before anything is sent to PostgreSQL or Redis.
- **Every change is in the audit log now, also one that was refused.** Some left no trace, such as a new password for the copies. "No answer" means that PostgreSQL or Redis did not say how a change ended.

## 1.6.2 (2026-12-30)

A small release: one repair of the backups, which the many tests of 1.6.1 brought to light. The web pages are now built with Bun, and a server notices nothing of that.

### Changed

- Bun 1.5.0 builds the web pages, in the place of Node and npm. Whoever builds from source needs it and Go. A server that installs a release needs neither, and `install-dev.sh` brings both itself.

### Fixed

- **A backup no longer comes out without Redis for no reason.** It happened to about one in a thousand, when it began in the very first moment of a second: Redgres took the file that Redis had just saved for an old one, left it out and said that Redis could not be saved. The next backup had it again.

## 1.6.1 (2026-12-29)

**Some programs lose rows or mix them up through the pooled URL, often without an error, and the documentation sent them there.** If you run a Laravel website, another PHP program, or a program in Go such as Gitea, Grafana or Miniflux, read the first two notes now, also before you upgrade. The rest repairs what tests on rented servers showed, with real power cuts, full disks and a memory of 1 GB, and what Safari, Firefox and phones did differently.

### Upgrade notes

- **A Laravel website, or another PHP program with PDO, may have lost rows if it uses the pooled URL, port 6432.** This is so with PHP older than 8.4 or with a libpq older than 17, and most servers have one of the two. A transaction with one insert was lost, and PHP reported success. One with several statements failed with `SQLSTATE[25P02]: current transaction is aborted`. The upgrade cannot repair it, because the setting stands in your program. In Laravel add `'options' => [(PHP_VERSION_ID >= 80500 ? Pdo\Pgsql::ATTR_DISABLE_PREPARES : PDO::PGSQL_ATTR_DISABLE_PREPARES) => true],` to the connection `pgsql` in `config/database.php`. In other PHP set `PDO::ATTR_EMULATE_PREPARES => true`. Or change to the direct URL, port 5432. Do that also for a finished program whose files you do not change yourself, such as one in a container. Then restart the program and its workers, and look at the data for what is missing. Lines with `pdo_stmt_` in **Logs**, under **Database server**, show that a program without the setting is running. What was lost is in no backup, because PostgreSQL never kept it.
- **A Go program with the package lib/pq, such as Gitea, may have wrong rows if it uses the pooled URL.** It got the answers of other queries, and rows can stand in the wrong table. Grafana, Mattermost, Miniflux, Memos, listmonk, Gatus, Woodpecker, Semaphore, Shiori and Dex use this package as well, and there are more. Its messages begin with `pq:`. Add `binary_parameters=yes` to the URL, or for Gitea write `NAME = gitea?binary_parameters=yes` below `[database]` in `app.ini`, with the name of your database. Or change to the direct URL. Then restart the program, and look at the data for what is missing and for what stands in the wrong table. Python with pg8000 does the same, and takes the direct URL.
- The direct URL is right for all of them, but the user of a database may hold only 20 connections there, unless you change that on the page of the database.
- **The upgrade restarts neither PostgreSQL nor Redis.** It adds one setting to Redis 8.8 and 8.12, and on AlmaLinux a small file to the service of PostgreSQL. A server with less than 4 GB of memory and without swap gets a swap file of 1 GB, `/var/lib/redgres.swap`, once. The end of the upgrade then shows the two commands that remove it.
- If you go back to 1.6.0, all data stays, and the setting of Redis goes. A power cut that damages the file of Redis then stops it again until you repair it, as before.

### Added

- Below the connection URLs of a database you can also choose **Go with lib/pq**, which adds the setting to the URL, and **PHP, Laravel**, which has the line for Laravel to copy. Before you choose, one sentence names the programs that need it.
- "Connect an application to PostgreSQL" in the documentation says which programs need a setting for the pooled URL, how Java, .NET, SQLAlchemy and Ecto take the URL, and what more errors mean. "Connect an application to Redis" has the settings of n8n and Gitea.
- The search leads from an error that this article explains to the place where it stands. Paste the line as it is in the log.

### Changed

- The choice **Node.js** is now called **Node.js with pg**. It is for this package and what is built on it: Drizzle with `pg`, Sequelize, TypeORM, and Prisma 7 and 8. The package `postgres` and Bun run in the same place and need **Most programs**.

### Fixed

- **In Safari, a restore could bring back another database than the one you saw.** It could happen when you typed the name in the list **What** instead of picking it: the field showed one database, and Redgres had another one chosen. The list **From** could do the same with a backup that had just ended. Now what you see is what comes back.
- **Redis starts again after a power cut.** A power cut can damage the last part of its file, and then Redis stopped at every start until somebody repaired the file by hand. Now it leaves the damaged end out, starts, and writes its file anew. Writes of the last seconds before the cut can be missing, as before. The upgrade also helps a Redis that is stuck that way right now. Redis 8.2 cannot do it.
- **You can sign in while PostgreSQL or Redis is down.** Until now the console often did not start then, so nobody could see what was wrong, press **Restore Redis** or get a message. Now it says what is down, what does not need it goes on working, and everything works by itself as soon as the service answers again.
- **PostgreSQL on AlmaLinux comes back after a full disk.** When the disk was full for more than a minute, it stayed down for good, also when there was room again. Now it is back within seconds.
- **A server with 1 GB of memory no longer stands still for minutes.** Rented servers have no swap, so turning on the terminal or an update of the system was enough to fill the memory, and then not even SSH answered. The swap file above bridges such moments.
- **"Restart" of Redis no longer says that it worked when Redis does not start.** **Updates and clean-up** waits until Redis answers, also when it reads its data for minutes. When it cannot read its data, the page leads to the two ways out: a restore from a backup, or a repair with three commands. And when somebody removed the container of Redis, **Restart** makes it again with all its data.
- **A Redis that cannot save, for example because the disk is full, is no longer called silent.** The console and the messages said "Redis does not answer" and sent you to restart it, which does not help. They now also say when Redis is still reading its data, does not let Redgres in, or has another version than Redgres expects.
- **When the disk is full, the sign-in page says so**, and what to do about it. The message about it names the way over SSH, and a backup without room says that the disk is full, and no longer that its folder cannot be written.
- **A hacked website can no longer get the password of Redgres for PostgreSQL while that is down.** Every program of the server can take the port of a PostgreSQL that does not run, and Redgres gave its password to whoever asked for it there. With it one gets into all databases. Now it never sends it in clear on the same server. If you installed PostgreSQL yourself, its `pg_hba.conf` must not say `password` for Redgres; `scram-sha-256` is right.
- **A clock that was wrong for a while no longer keeps you out.** Whoever typed a wrong password while the clock of the server was a day ahead had to wait a day.
- An upgrade that begins while PostgreSQL or Redis is down, hangs or has no connection free does not go back because of that, and ends with a notice. When an upgrade fails and the old version comes back, the output no longer says that it did not.
- **The installation and the upgrade bring `tar` themselves** when the server has none, as with AlmaLinux 9 and 10 at Hetzner. Until now the installation stopped there.
- **The console opens faster over a slow line** while your server has no domain yet, and through SSH: its first page is 0.6 MB instead of 1.8 MB. Over a very slow line it stayed empty, because the server broke each file off after 30 seconds. Now it comes whole.
- **In Safari and Firefox**, the terminal cut off the lower end of letters such as g, p and y, and the password field of a window could stand behind its buttons.
- **On a phone**, the keyboard no longer covers the field or the buttons of a window, every link can be pressed, and the menu is no longer behind the camera of an iPhone that lies on its side. The keyboard of an iPhone no longer corrects the names and values that you type.
- In Safari, the list of databases on the page **Extensions** no longer jumps when you turn something on, **Activity** always shows what became of a query that you stopped, and after a window closes the keyboard goes on from the button that you pressed.
- **A database that needs several extensions**, such as pgvector and PostGIS, no longer sends you from one to the next. `redgres restore`, **Backup and restore**, **Overview** and the page for a new server name all that are missing at once, and the command shows one line that installs them all. For PostGIS on AlmaLinux 9 it now works, too.
- **A new server has no updates of Redgres waiting.** Right after the installation the console said "6 updates are waiting" on Debian 13, and "2 updates" on Ubuntu 26.04. On a server that you have already, install them on **Updates and clean-up**.
- When a new server with Ubuntu or Debian does not get the package lists of the PostgreSQL project, the installation stops and says so, and no longer takes the PostgreSQL of the system without a word. A package that you hold back (`apt-mark hold`) no longer stops the installation.
- The documentation said that the pooler handles the prepared statements of every driver. It handles only those with a name. It also says now that an application that migrates by itself when it starts takes the direct URL, and what else the firewall closes when you turn it on.
- **The uninstall now removes the tunnel at Cloudflare as well.** It removed the DNS records and the sign-in rules, and the tunnel stayed behind. If you removed Redgres from a server before, look at Cloudflare under **Zero Trust**, **Networks**, **Tunnels** for one whose name begins with `redgres-` and that is down, and delete it.
- **Domain & Network** no longer says "Looking up the zone: Failed" while it only asks whether it may replace what an old installation left at Cloudflare.
- On the setup address, such as `http://203.0.113.10:8989`, the browser no longer writes an error about "Cross-Origin-Opener-Policy" on every page.
- The log of Redgres says when PostgreSQL, PgBouncer or Redis is gone, why, and when it is back, with one line each.

## 1.6.0 (2026-12-28)

Redgres now tells you when something is wrong, sends your backups away from the server by itself, and has room for 10 to 20 websites. It also closes a security hole: on some servers a hacked website could become the administrator of PostgreSQL. And pgAdmin opens again from the console, one closed database no longer takes the page **Databases** down, and a Redis that is stopped no longer costs you the backup.

### Upgrade notes

- **Three things to do once after the upgrade.** In **Settings**, under **Alerts**, say where Redgres should write to you. On **Backup and restore**, set up **Copies away from this server**. And look at **Domain & Network**, which now says whether your certificate and your token are still good. Until you do the first two, nobody is told anything and no backup leaves the server by itself.
- **PostgreSQL and PgBouncer get new limits.** The upgrade restarts neither PostgreSQL nor Redis. The next three points count as soon as the upgrade is over. Only the number of connections of PostgreSQL, and the ten of them that are kept for the console, wait for its next restart. The page **Updates and clean-up** then says "Some of its settings wait for a restart" at PostgreSQL. Restart it there when a pause of some seconds suits you.
- **A transaction that is open and does nothing for 10 minutes is ended from the upgrade on**, because it holds a connection and locks that others need. A query that runs is not touched, however long it takes, and neither are backups and restores. "Connect an application to PostgreSQL" in the documentation of the console says how a project turns this off.
- One query may use a tenth of the disk for temporary files, and at least 1 GB. Before, one could fill the whole disk. A very large import can reach this limit. "Bring a database from another server" in the documentation has the command that lifts it for one user.
- Each database gets 8 connections behind the pooled port, or 5 on a server with less than 4 GB of memory. Before, one could take 20. Requests above that wait for their turn, mostly for milliseconds. If you changed numbers of PgBouncer or PostgreSQL yourself, yours stay, and so does a pool that you gave to one website.
- **Update PgBouncer soon, if your server has a version before 1.26.2.** The one of 15 December closes ten security holes. Through one of them, a query of one website could end up in the connection of another. **Updates and clean-up** offers it and restarts what it has to. The upgrade of Redgres does not touch it.
- The mark in the top bar may no longer be green. It now also counts a backup that failed, a disk that is nearly full, a server that has needed a restart for days, and more. **Overview** says what it is and which page helps.
- Backups take more room than before: all of the last two days stay, and not only one of each day. When the disk is nearly full, the oldest of these make room. The last good one is never deleted for that.
- Your Redis users keep exactly the permissions they have. To give an older one more, open it, choose **Edit permissions** and then **App with cache and jobs**. Its password stays.
- **Disable** now ends the open connections of a Redis user at once. Before, a program that was connected went on.
- A saved password is shown only when you typed your owner password during the last 30 minutes. The console asks by itself. API keys are not asked.
- If a proxy of your own on the same server, such as nginx, passes `CF-Connecting-IP` on to Redgres, name the account it runs as: `REDGRES_PROXY_ACCOUNT=www-data` in `/etc/redgres/redgres.env`, then restart Redgres. Leave it out when PHP of a website runs as the same account, because a website that somebody broke into could then pretend to be any visitor. Without it all visitors count as one address, so after the wrong passwords of a stranger you may have to wait. The tunnel and SSH need nothing.
- The upgrade changes a few things on the server, without a restart: a Docker network with the name `redgres` for Redis, a small job that looks at the certificate every hour, and the right to read statistics (`pg_read_all_stats`) for the PostgreSQL user of Redgres.
- If you go back to 1.5.1, all data stays. But nobody is told when something is wrong, no copies are sent, there is one backup a day, and the password alone signs in, also when you had turned the second step on. The next upgrade goes on where you were.
- For scripts and assistants with an API key: a change of the permissions of a Redis user that has rules added by hand is refused until the request names them (`drop_rules`). Everything else answers as before.

### Added

- **Redgres writes to you when something is wrong**, by e-mail, Telegram, Discord, Slack, ntfy or to any web address: when it starts, once a day while it lasts, and when it is over. Every minute it checks PostgreSQL, PgBouncer, Redis, pgAdmin and Redis Insight, the disks, the memory, the connections, the backups and their copies, the domain, waiting updates and refused sign-ins. **Test** tries each way and says in words what is wrong. For the case that the whole server is down, it calls a watch service every five minutes, such as healthchecks.io, Better Stack or Uptime Kuma, and that one writes to you.
- **Your backups leave the server by themselves**, to a storage with S3 or to a server with SFTP, locked with a password of your own. The file is the same as a download, so a new server takes it on its first page. You choose how long copies stay. With "Always, delete nothing", a key that may not delete and a storage that keeps old versions, whoever takes your server cannot destroy them. `redgres backup fetch` brings a copy back, also on a new server.
- **Several backups a day**, on **Backup and restore**, under **Automatic backups**: once a day, or every 12, 6, 4, 3 or 2 hours, or every hour. One of each day is restored as a test.
- **Room for 10 to 20 websites on one server.** PgBouncer takes 1000 connections of applications instead of 200, and shares those of PostgreSQL between the databases, so that all of them get their answers when many websites are busy. From 4 GB of memory on, PostgreSQL takes 200 connections instead of 100. Ten of them are kept for the console, which always gets in. An upgrade brings this to your server, too.
- **The page Activity**, under PostgreSQL in the menu, for the moment when everything is slow. It shows which connection keeps others waiting, transactions that a program left open, queries that run for long, and how many connections are left, with **Cancel query** and **End connection**. It also has the queries that took the most time and the largest tables. What stands in quotes in a query is not shown, because it can be a password.
- **A second step at sign-in**, if you want it: after the password the console asks for a code from an app on your phone. Turn it on in **Settings**, under **Your sign-in**. There are ten recovery codes for the day your phone is gone, and without them `sudo /opt/redgres/current/redgres two-step off` on the server turns it off.
- **Overview** says when and from where you signed in the last time, and how many tries failed since. When somebody had your right password and stopped at the code, it warns you.
- **Redis for real applications: "App with cache and jobs".** BullMQ, Laravel with its queue and Horizon, Celery, Socket.IO, django-redis, the object cache of WordPress and most locks now work with a Redis user of Redgres. Everything stays below the prefix of the user. The documentation says for each library where its prefix is set, and what does not fit: Sidekiq and Action Cable of Rails have no prefix.
- **Containers on the same server reach Redis** as `redgres-redis:6379`. The page of a Redis user shows this URL, the two commands for a Docker network that only this website and Redis are on, and the lines for its Compose file.
- **Refused lately**, on the page of a Redis user: which command, key or channel Redis refused, and how often. **Allow** adds a command in one step. The page also says how many keys the user has stored and about how much memory they take, and **Delete keys** removes all of them, when deleting is turned on in Settings.
- **Databases that you made by hand or brought along** are marked **Made by hand**. Their page says what does not work with them, and shows the one command that hands them over to Redgres. "Bring a database from another server" in the documentation has the way from Supabase, Neon, RDS or a .sql file, with every command ready to copy.
- The page of a database shows how many connections its user holds and may hold, and you can change that number. Below the connection URLs you choose **Most programs** or **Node.js**: the package `pg` refused the copied URL while the server had no domain.
- **Update** for extensions of PostgreSQL. After an update of the server a database keeps the version of an extension that it was turned on with. The page **Extensions** now says which ones are older, and updates them, one or all.
- **Domain & Network** says until when the certificate is valid that your databases really show, whether Cloudflare still takes your token, and whether everybody can reach the sign-in page, for example because the rule at Cloudflare was deleted. **Replace the token** is for a token that ran out or that somebody else saw. It tries the new one before it takes it.
- API keys and AI assistants can read what needs a look (`GET /api/v1/status`) and the page Activity (`GET /api/v1/postgres/activity`, `/queries` and `/tables`), and set how many connections the user of a database may hold (`PUT /api/v1/postgres/databases/{db}/connection-limit`).
- More documentation in the console: "Be told when something is wrong", "PostgreSQL is slow", "A table that was deleted", and "Close SSH to passwords", which shows for all seven systems how not to lock yourself out.

### Changed

- **Healthy** means that nothing needs you. Before, the mark was green as long as the services answered, also after a backup that failed.
- After the first two days the newest automatic backup of each day stays, for as many days as you chose. Before, two backups by hand on one day deleted the good one of the night. When there is no room for another one, **Back up now** shows which older ones would go, and asks for your password.
- Every message of **Domain & Network** about a step that failed says what to do.
- The PostgreSQL user of a database is called **User** on every page. **Security overview** called it Owner and Role, though the owner is you, and its "Active connections" were all open ones.
- **Logs** shows its times in UTC and says so, like every other page. Before, it used the clock of your browser, so what you saw in **Live stats** or **Audit** stood at another hour there. The two times in the terminal are in UTC, too.
- **Rotate** can end the open connections of a Redis user as well, for a password that is in wrong hands. **Custom** shows the commands of Redis in groups with a sentence each.
- PostgreSQL on Ubuntu and Debian comes back by itself when it ended by itself, for example after the disk was full. One that you stopped stays stopped.
- The installer tells a server with 1 GB of memory what it is good for, and says until when the makers support each version of Redis.

### Fixed

- **pgAdmin signs you in again from the console.** Since 1.5.0 it showed its own sign-in page. And only the console can sign you in now: another program on the server cannot open pgAdmin in your name.
- **One database that was closed to other users** took the whole page **Databases**, the security overview, the search and the size on **Overview** down. Now only its size is unknown.
- **A Redis that is stopped**, or that cannot save its data, no longer costs the backup of all your databases. They are saved and tested, and the backup says that it is without Redis, and why.
- A server with a large database made no backup at all when there was no room for the restore test. Now the backup is made, and says what was not tested.
- **The certificate of the databases** was called "Issued and applied" for ever, also when it had run out. One that was renewed but did not get into PostgreSQL or PgBouncer is now put there within the hour, and Redgres renews it itself when the system did not.
- **A hacked website could become the administrator of PostgreSQL** on a server whose PostgreSQL began as version 14 or older, or where somebody had opened the schema `public` of the database `postgres` to all. When the database port was opened, renewed or closed, Redgres asked PostgreSQL a question into which such a website could put code of its own. Redgres now looks only into what belongs to PostgreSQL itself.
- Other programs on the server could pretend to be any visitor, and so guess passwords without the brake. Redgres now asks the system which account a connection belongs to, and believes only the tunnel. Wrong passwords are counted over all addresses too, and slow down new places only.
- A database whose tables belong to another user said "This database has no tables yet". Now they are listed with that user, and the page leads to the command that repairs it.
- **Containers on this server**, in the access to PostgreSQL, adds both networks that Docker takes addresses from. Before, it added one, and with many websites in containers PostgreSQL refused the later ones. If you opened the access for containers before, choose **Change** in **Settings** and add the second one, `192.168.0.0/16`.
- **Rotate** on a database set the connection limit of its user back to 20.
- When all connections are in use, or PostgreSQL is starting, the console says so. Before, it was "PostgreSQL is unavailable".
- **Duplicate** says before that applications cannot use the original until the copy is complete.
- **Edit permissions** of a Redis user took away rules that somebody had added on the server, without a word. Now it names them and asks.
- When another sign-in ends your session, the page says when that was and from which address. `create-owner --replace`, the command for a lost password, also clears the counted wrong attempts, those with codes too.
- When the power went within half a minute after an upgrade, files of Redgres could be empty afterwards. Then PgBouncer, the tunnel or the automatic backups did not start any more, and the next upgrade left the backups off, as if you had turned them off. Now these files are whole after a power cut, and the upgrade repairs empty ones.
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
