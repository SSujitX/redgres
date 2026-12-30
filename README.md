<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="web/public/assets/redgres-logo-dark.png">
  <img src="web/public/assets/redgres-logo-light.png" alt="Redgres" width="280">
</picture>

<h1>Redgres</h1>

<p><strong>One PostgreSQL and one Redis on your own Linux server, with a console in the browser to run them.</strong></p>

<p>
  <a href="https://github.com/SSujitX/redgres/actions/workflows/install.yml"><img src="https://img.shields.io/github/actions/workflow/status/SSujitX/redgres/install.yml?branch=master&style=for-the-badge&label=CI" alt="CI of the installer" height="28"></a>
  <a href="https://github.com/SSujitX/redgres/releases"><img src="https://img.shields.io/github/v/release/SSujitX/redgres?style=for-the-badge&logo=github" alt="Latest release" height="28"></a>
  <a href="https://github.com/SSujitX/redgres"><img src="https://img.shields.io/github/stars/SSujitX/redgres?style=for-the-badge&logo=github" alt="Stars on GitHub" height="28"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue?style=for-the-badge&logo=apache&logoColor=white" alt="Licence: Apache 2.0" height="28"></a>
</p>

<p>
  <img src="https://img.shields.io/badge/Status-Development-f59e0b?style=for-the-badge" alt="Status: development" height="28">
  <img src="https://img.shields.io/badge/Deploy-Self--hosted-2563eb?style=for-the-badge" alt="Self-hosted" height="28">
  <a href="https://redgres.com/sponsor/"><img src="https://img.shields.io/badge/Sponsor-looking-db61a2?style=for-the-badge&logo=githubsponsors&logoColor=white" alt="Looking for sponsors" height="28"></a>
</p>

<p>
  <img src="https://img.shields.io/badge/PostgreSQL-17%20%7C%2018%20%7C%2019-4169E1?style=for-the-badge&logo=postgresql&logoColor=white" alt="PostgreSQL 17, 18 and 19" height="28">
  <img src="https://img.shields.io/badge/Redis-8.2%20%7C%208.12-DC382D?style=for-the-badge&logo=redis&logoColor=white" alt="Redis 8.2 and 8.12" height="28">
  <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27" height="28">
  <img src="https://img.shields.io/badge/React-19.2-20232A?style=for-the-badge&logo=react&logoColor=61DAFB" alt="React 19.2" height="28">
  <img src="https://img.shields.io/badge/TypeScript-7.0-3178C6?style=for-the-badge&logo=typescript&logoColor=white" alt="TypeScript 7.0" height="28">
</p>

<p>
  <img src="https://img.shields.io/badge/Ubuntu-22.04%20%7C%2024.04%20%7C%2026.04-E95420?style=for-the-badge&logo=ubuntu&logoColor=white" alt="Ubuntu 22.04, 24.04 and 26.04" height="28">
  <img src="https://img.shields.io/badge/Debian-12%20%7C%2013-A81D33?style=for-the-badge&logo=debian&logoColor=white" alt="Debian 12 and 13" height="28">
  <img src="https://img.shields.io/badge/AlmaLinux-9%20%7C%2010-0F4266?style=for-the-badge&logo=almalinux&logoColor=white" alt="AlmaLinux 9 and 10" height="28">
</p>

<p>
  <a href="https://redgres.com/">Website</a> ·
  <a href="#screenshots">Screenshots</a> ·
  <a href="#install">Install</a> ·
  <a href="#documentation">Documentation</a> ·
  <a href="https://redgres.com/changelog/">Changelog</a> ·
  <a href="https://github.com/SSujitX/redgres/releases">Releases</a> ·
  <a href="https://redgres.com/compare/">Comparison</a>
</p>

<p><strong>Looking for sponsors.</strong> Redgres is free. Money pays for test servers, releases and time.<br>
<a href="https://redgres.com/sponsor/"><strong>Sponsor Redgres</strong></a></p>

</div>

> [!WARNING]
> Not accepted for production yet. Do not retire an existing console until [docs/TRACEABILITY.md](docs/TRACEABILITY.md) and [docs/ACCEPTANCE_CHECKLIST.md](docs/ACCEPTANCE_CHECKLIST.md) are complete. [What is tested](#what-is-tested)

## Screenshots

<table>
  <tr>
    <td colspan="2"><a href="docs/images/overview-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/overview-dark.webp"><img src="docs/images/overview-light.webp" alt="Overview of the console: Redgres in the middle with a line to PostgreSQL, PgBouncer, Redis and the tools, each reachable and with its version and figures, and below them the last sign-in and the last events of the audit log" width="1440"></picture></a><br><strong>Overview</strong><br>What runs, whether it answers, and what happened last</td>
  </tr>
  <tr>
    <td width="50%" valign="top"><a href="docs/images/database-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/database-dark.webp"><img src="docs/images/database-light.webp" alt="The database shop, opened: its size, the direct and the pooled connection URL with the password hidden, and its twelve tables with their rows and sizes" width="1440"></picture></a><br><strong>A database</strong><br>Its size, its connection URLs and its tables</td>
    <td width="50%" valign="top"><a href="docs/images/rows-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/rows-dark.webp"><img src="docs/images/rows-light.webp" alt="The table orders of a database with the first of its 63,418 rows: number, status, total, country and date, and a search above them" width="1440"></picture></a><br><strong>The rows of a table</strong><br>Search, sort and change them</td>
  </tr>
  <tr>
    <td colspan="2"><a href="docs/images/extensions-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/extensions-dark.webp"><img src="docs/images/extensions-light.webp" alt="The page Extensions: a list by purpose, each extension with what it is for, whether it is installed and the databases it is on in, and a button for its databases or to install it" width="1440"></picture></a><br><strong>Extensions of PostgreSQL</strong><br>What each one is for, installed from the page, and on or off for each database</td>
  </tr>
  <tr>
    <td colspan="2"><a href="docs/images/activity-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/activity-dark.webp"><img src="docs/images/activity-light.webp" alt="The page Activity: one connection keeps another waiting, each with its query and buttons to cancel it or to end the connection, below them the connections of each database and the queries that took the most time" width="1440"></picture></a><br><strong>Activity of PostgreSQL</strong><br>Who keeps whom waiting, and which queries take the most time</td>
  </tr>
  <tr>
    <td width="50%" valign="top"><a href="docs/images/keys-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/keys-dark.webp"><img src="docs/images/keys-light.webp" alt="The keys of Redis in five groups, and a list of them with type, content, memory and expiry" width="1440"></picture></a><br><strong>Redis keys</strong><br>In groups, with type, size and expiry</td>
    <td width="50%" valign="top"><a href="docs/images/redis-user-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/redis-user-dark.webp"><img src="docs/images/redis-user-light.webp" alt="The page of the Redis user mailing_queue: one URL for programs and one for containers with the password hidden, its permissions, its prefix and its 1,508 keys, and two commands that Redis refused" width="1440"></picture></a><br><strong>A Redis user</strong><br>Its URLs, its permissions, and what Redis refused lately</td>
  </tr>
  <tr>
    <td width="50%" valign="top"><a href="docs/images/stats-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/stats-dark.webp"><img src="docs/images/stats-light.webp" alt="Live stats: charts of the last hour for processor, memory, network and disk, and the services with what each of them uses" width="1440"></picture></a><br><strong>Live stats</strong><br>The server and each service, now and over the last hour</td>
    <td width="50%" valign="top"><a href="docs/images/alerts-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/alerts-dark.webp"><img src="docs/images/alerts-light.webp" alt="The alerts in the settings: messages by e-mail, Telegram and ntfy, a watch service, and a switch for sign-ins from a new address" width="1440"></picture></a><br><strong>Alerts</strong><br>A message when something goes wrong, and when it is over</td>
  </tr>
  <tr>
    <td width="50%" valign="top"><a href="docs/images/backups-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/backups-dark.webp"><img src="docs/images/backups-light.webp" alt="The page Backup and restore: the last backup, its restore test and the copy outside the server, the place the copies go to, and a list of backups with Restore, Download and Delete" width="1440"></picture></a><br><strong>Backups</strong><br>Made when you choose, restored once a day as a test, and copied to another place</td>
    <td width="50%" valign="top"><a href="docs/images/restore-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/restore-dark.webp"><img src="docs/images/restore-light.webp" alt="A window that restores the database shop from a backup of today, beside the present database or in its place" width="1440"></picture></a><br><strong>Bringing one back</strong><br>Beside the present database, or in its place with an undo</td>
  </tr>
  <tr>
    <td width="50%" valign="top"><a href="docs/images/logs-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/logs-dark.webp"><img src="docs/images/logs-light.webp" alt="The log of PostgreSQL with times, errors and warnings, and a list of the other logs beside it" width="1440"></picture></a><br><strong>Logs</strong><br>Every service in one place, live, with filters</td>
    <td width="50%" valign="top"><a href="docs/images/terminal-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/terminal-dark.webp"><img src="docs/images/terminal-light.webp" alt="The terminal with commands about the server, PostgreSQL and the last backup and their answers, and a list of commands beside it" width="1440"></picture></a><br><strong>Terminal</strong><br>A root shell in the browser, off until you turn it on</td>
  </tr>
  <tr>
    <td width="50%" valign="top"><a href="docs/images/api-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/api-dark.webp"><img src="docs/images/api-light.webp" alt="Two keys with what each may do, its last use and its end, and the steps to connect Claude Code" width="1440"></picture></a><br><strong>API and MCP</strong><br>For scripts and AI assistants, each with its own key</td>
    <td width="50%" valign="top"><a href="docs/images/settings-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/settings-dark.webp"><img src="docs/images/settings-light.webp" alt="The settings of PostgreSQL: open to one address and one network, and switches for changing rows, deleting rows, emptying tables and deleting databases" width="1440"></picture></a><br><strong>Settings</strong><br>Who may connect, and what the console may change</td>
  </tr>
</table>

The names and numbers in them are invented. Click a picture to see it in full size.

## What you can do with it

### PostgreSQL

Create a database, and it comes with its own user, a strong password and its connection URLs, direct and through PgBouncer. Duplicate it, renew its password, see who may connect and how many connections it may hold. Open it to look at its tables, and search, sort and change the rows.

A database from another server moves in with `pg_dump`. The documentation in the console has each command ready to copy, also for Supabase, Neon and Amazon RDS. One that you made here by hand, with an ordinary user of its own, is marked **Made by hand**, and its page has the command that hands it over to Redgres. One that belongs to `postgres` needs such a user first; the documentation shows how.

Add extensions from a page that says what each one is for: pgvector for search by meaning, PostGIS for maps, `pg_trgm` for search in text, `pg_stat_statements` to find slow queries, and 23 more. **Install** shows what is downloaded and how far it is, and PostgreSQL keeps running. Then you turn it on for the databases that need it, and off again. When an update of the server brings a newer version of one, the page names the databases that still have the older one, and you update them with one button.

When a website is slow, the page **Activity** shows which connection keeps others waiting, which transactions were left open and which queries take long. You can cancel the query or end the connection there. The page also has the largest tables and, once `pg_stat_statements` is on, the queries that took the most time.

A server with 8 GB of memory has room for [10 to 20 small websites](#how-large-the-server-should-be), one with 4 GB for about ten. PgBouncer takes up to 1000 connections from applications and shares the connections of PostgreSQL between the databases, so that one busy website does not take them all. PostgreSQL keeps ten connections for the console, so you get in even when all others are in use.

Changing data is off until you turn it on in Settings, one kind at a time. You see every old value beside the new one and confirm with your password before anything is overwritten or deleted.

PostgreSQL answers on the server only. In Settings you open it to the addresses you name, over TLS, and close it again.

### Redis

Give each application its own user, which reaches the keys with its prefix and runs the commands you allow. **App with cache and jobs** fits most applications: BullMQ, Laravel with Horizon, Celery, Socket.IO and django-redis work with it, and the documentation says where each one sets its prefix. There are smaller choices for a cache, for reading and for a queue, or you pick the commands yourself. Sidekiq does not work, because it has no setting for a prefix.

Containers on the same server reach Redis as `redgres-redis:6379`. Give each website a Docker network that only its containers and Redis are on: the page of a user has the two commands and the lines for your Compose file. It also shows which commands Redis refused to that user, and how many keys it has stored.

Browse the keys in groups and read values of every type. You can change a value or its expiry, and delete keys.

### The server

- **Live stats:** processor, memory, disks and network, now and over the last hour, and what PostgreSQL, Redis and the busiest processes use.
- **Alerts:** Redgres writes to you by e-mail, Telegram, Discord, Slack, ntfy or to a web address: when something goes wrong, once a day while it lasts, and when it is over. It watches the services, the disks, the memory, the connections, the backups, the domain, waiting updates and refused sign-ins. A server that is down cannot write, so Redgres can also call a watch service such as healthchecks.io, which writes to you when the calls stop.
- **Updates and clean-up:** which updates of the system and of Redis wait and which of them restart a database. The console installs what you choose, frees disk space and memory, restarts a service or the server, and updates Redgres.
- **Backups:** all databases, Redis and the state of Redgres, every night or when you choose, as often as every hour. One backup a day is restored into a throwaway copy as a test. Bring back one database, beside the present one or in its place, and undo it if you like. Redgres can send a copy of each automatic backup to a storage with S3 or to a server with SFTP. It is one locked file, and [a new server gets the databases, their users and passwords, Redis and your account back from it](#backups-and-another-server).
- **Logs:** PostgreSQL, PgBouncer, Redis, the tunnel, sign-ins, the kernel and more, live, with filters. Once an hour they are shortened to the size you choose. Those of the containers have a limit of their own.
- **Terminal:** a root shell in the browser. It is off until you turn it on.
- **Audit log:** every change with who, what, when and from where, for up to a year.

Scripts and AI assistants can do much of this through an [API and an MCP server](#api-and-ai-assistants). The console works on a phone, by keyboard alone, and in a light and a dark theme.

## What it is not

- **No service for others.** It has one owner, no teams, and no customers who sign up.
- **No replication, failover or cluster.** It is one server. If that is down, so are the databases.
- **No recovery to a chosen minute.** You can go back to a backup: one is made every night, or as often as every hour if you choose that, and one when you ask for it.
- **No Redis for other computers.** It answers programs and containers on its own server only. From another computer you need an SSH tunnel.
- **No SQL editor of its own.** The full installation brings pgAdmin and Redis Insight for that, and opens them from the menu.
- **No adoption of an existing cluster by the installer**, and no upgrade to another major version of PostgreSQL, such as from 18 to 19. The way there is a new server and [a backup file](#backups-and-another-server).

### Beside Supabase, Neon, Prisma and Drizzle

| | Redgres | Supabase | Neon | Prisma, Drizzle |
|---|---|---|---|---|
| What it is | An installer and a console for PostgreSQL and Redis | A platform to build an application on, with PostgreSQL | A serverless platform with PostgreSQL | Libraries for queries in your code (ORMs) |
| Where it runs | On one Linux server of yours | In their cloud, or on your server with Docker | In their cloud | In your application |
| Redis | Yes | No | No | No |
| Your application gets | Connection URLs for any driver or ORM | Sign-in, an API, file storage, functions | Sign-in, an API, file storage, functions | Queries with types, and migrations |
| Who looks after it | You | They, or you on your own server | They | You |

Prisma and Drizzle work with a database from Redgres like with any other. Prisma also offers a managed PostgreSQL. [The whole comparison](https://redgres.com/compare/) has the backups, the sources, and when something else fits better.

## What it runs on

| | Versions |
|---|---|
| System | Ubuntu 22.04, 24.04, 26.04 · Debian 12, 13 · AlmaLinux 9, 10, on amd64 |
| PostgreSQL | 19 (default), 18 or 17, from the packages of the PostgreSQL project |
| Redis | 8.12 (default) or 8.2, in a Docker container |
| PgBouncer | Optional, from the same packages as PostgreSQL |

The full installation refuses every other system before anything is changed, relatives of these included. `latest` is never installed: each release names its versions, and the images are pinned by digest. [docs/COMPATIBILITY.md](docs/COMPATIBILITY.md) has the details.

The default is the newest final version that the release was tested with. If you like it calmer, or need an extension that is not ready for 19 yet, such as TimescaleDB, take PostgreSQL 18. Redis 8.2 has the support of its makers until 1 September 2030. For 8.12 they have not named a day; normally a series ends six months after the next one comes out. They end Redis 8.8 on 29 January 2027, so the installer does not offer it any more; a server that has it goes on working and gets its patches until then. An update never moves a server to another major version of PostgreSQL or another series of Redis, such as from 8.2 to 8.12.

### How large the server should be

| Memory | Processors | Enough for |
|---|---|---|
| 1 GB | 1 | Trying Redgres |
| 2 GB | 1 | One to three small websites |
| **4 GB** | 2 | About ten small websites. Recommended |
| 8 GB or more | 4 | 10 to 20 small websites |

**With less than 4 GB of memory and no swap, the installer makes a swap file of 1 GB** (`/var/lib/redgres.swap`). Without one a server with 1 GB stood still for minutes. The file bridges short peaks and is no substitute for memory: a server that needs it all the time is slow and too small.

Take a disk of 40 GB or more, because the backups of a week lie on it, too. The installer refuses a server with less than 900 MB of memory or less than 4 GB of free disk. The numbers of websites are a starting point and no promise: what decides is your data and your queries.

### What is tested

The console, the API and the installer have automated tests. Each release is tested with six pairs of versions: PostgreSQL 19 and 18 with Redis 8.12, 19 and 17 with 8.2, 18 and 17 with 8.8. The installation, the upgrade and the uninstall are tested on all seven systems: in containers with systemd, on virtual machines with a restart and with SELinux enforcing on AlmaLinux, and on rented servers. There Redis and PostgreSQL also went through real power cuts, a full disk and a server with 1 GB of memory. The console is tested in Chromium, Firefox and the engine of Safari, but not yet on a real iPhone or Mac. Few production servers have run Redgres so far: try it on a server that you could lose, and keep a copy of your data elsewhere.

## Install

One command on a new server. It installs PostgreSQL, Redis, PgBouncer and the console:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash
```

Choose the versions with the arrow keys and Enter. Then one screen shows how far it is, and at the end you get a link to create your account in the browser. On a Debian without sudo, open a root shell with `su -` and leave `sudo` out. If `curl` is missing too, `apt-get update && apt-get install -y curl` brings it.

The server must not have a PostgreSQL yet. If it has one, take [the application alone](#the-application-alone).

If a step fails, you see the reason. Correct it and run the same command again: it continues where it stopped, with the same answers. The whole output is in `/var/lib/redgres-install/install.log`.

### What it asks

| Question | Choices |
|---|---|
| Version | The newest release of Redgres, or an older one from 1.3.0 on |
| PostgreSQL | **19**, 18 or 17 |
| Redis | **8.12** or 8.2 |
| PgBouncer | **Yes** or no. It lets many programs share a few connections |
| Terminal in the console | Yes or **no**. A root shell in the browser. You can turn it on later |
| System updates that wait | **Install them first** or not now. It never restarts the server |

Only versions that were tested are in the list. The recommended answer is chosen already.

### Without questions

`--yes` takes the recommended answers. Each of them can be changed:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash -s -- --yes --postgres 18 --redis 8.2
```

| Option | |
|---|---|
| `--version 1.4.0` | This release instead of the newest, with the PostgreSQL and Redis that it knows |
| `--postgres 18` | PostgreSQL 19, 18 or 17 |
| `--redis 8.2` | Redis 8.12 or 8.2 |
| `--pgbouncer no` | Without PgBouncer |
| `--terminal yes` | Turn on the terminal of the console |
| `--system-update no` | Leave the waiting updates of the system |
| `--verbose` | Show all output instead of the one screen |

### The application alone

For a server that has its own PostgreSQL 17, 18 or 19, which accepts TLS, and a Redis 8.2, 8.8 or 8.12. It installs no databases:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash -s -- --app-only
```

**Redgres does not run right after this.** It does not know your databases yet, so the installer ends with an error code and prints what to do: create a PostgreSQL user for it, put the two passwords into files, name both connections in `/etc/redgres/redgres.env`, create the owner, and start it with `sudo systemctl enable --now redgres`.

This way also sets up no password vault and no backups. The console shows your databases, but it cannot create or copy one, nor show or change its password. The password of a Redis user is shown once there, when you create or rotate it. Only the full installation can save passwords.

It also installs no `cloudflared` and no certificate helper. **Domain & Network** can then create the DNS records, tunnel, and Access apps at Cloudflare, but the hostnames do not reach this server and it cannot issue certificates. Use the full installation for a working domain, or the way in through SSH that [First sign-in](#first-sign-in) describes.

### Unreleased code

`install.sh` installs releases only, never code from the branch. To try what is on `master` and not released yet, on a server for tests:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install-dev.sh | sudo bash
```

It builds the newest commit on the server, which takes some minutes and about 2 GB of memory, and then asks and installs like the other command. On a server that has Redgres it moves the application to that commit and keeps the databases. `upgrade.sh` leads back to the newest release.

### From a clone

To read everything first, or to see the plan without changing anything. Work as root: the installer refuses a copy that another user could change.

```bash
umask 022; git clone https://github.com/SSujitX/redgres.git /root/redgres
```

```bash
/root/redgres/deploy/install.sh --non-interactive --dry-run --mode fresh-postgres --postgres-version 19 --redis-mode fresh --redis-version 8.12 --pgbouncer-mode fresh
```

Without any option, `/root/redgres/deploy/install.sh` asks and installs like the one command.

## First sign-in

The installer ends with a link, `http://ADDRESS:8989/setup#…`. Open it, choose a user name and a password, and you are in the console. The link works once and for 30 minutes. If it is too old, make another one on the server:

```bash
sudo /opt/redgres/current/redgres setup-link
```

This address is not encrypted, so set up your domain first and change your password when it works. The address accepts only the IP address you installed from; the installer says which one.

**Port 8989 stays open for you until you sign in at your own domain.** Then it closes by itself, for good. If your domain does not go through a Cloudflare Tunnel, close it yourself with **Close it now** under **Domain & Network**. After that, or when your own IP address has changed, go in through SSH from your own computer:

```bash
ssh -L 8790:127.0.0.1:8790 root@SERVER
```

Keep that session open and go to `http://127.0.0.1:8790` in Chrome, Edge or Firefox. Safari does not keep you signed in there. If you have no account yet, put `/setup#` and the rest of your link behind that address. If SSH says `cannot listen to port: 8790` or `bind [127.0.0.1]:8790`, your own computer uses that port already: write `-L 18790:127.0.0.1:8790` and open `http://127.0.0.1:18790`.

To reach the console on a domain of your own, open **Domain & Network**. With a domain at Cloudflare it sets up the tunnel, the DNS records, the certificates and who may enter. For DNS elsewhere it lists what to enter. Later the page says until when the certificate is valid and whether Cloudflare still takes your token, and lets you replace the token.

Three things are left to do then. They hold secrets, so they work on your domain or through SSH, and not on port 8989:

- **Settings, Alerts:** where Redgres writes to you when something is wrong. Until you set it up, nobody is told anything.
- **Backup and restore, Copies away from this server:** where your backups go. Until then they stay on this server.
- **Settings, Your sign-in:** a second step, if you want it. After the password the console then asks for a code from an app on your phone.

[The setup address](docs/DOMAIN_AND_NETWORK.md#the-setup-address) says how to let another IP address in, and how to give port 8989 a time limit.

## Update and roll back

In the console, under **Updates and clean-up**, or on the server from any folder. It updates the application and keeps `/etc/redgres`, `/var/lib/redgres` and the databases. PostgreSQL and Redis go on with the version they have; their patches are on the same page, separate, because they restart a database.

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash
```

Already on the latest version? It says so and changes nothing. A failed upgrade restores the previous release; run it again after fixing the cause. Also after a power failure in the middle of an upgrade: the same command first brings back the release that ran before. Add `-s -- --repair` after `bash` to reinstall the same version.

To go back to a version that is still on the server, run this as root, with a name from the first command in place of `VERSION`:

```bash
ls /opt/redgres/releases
```

```bash
"$(readlink -f /opt/redgres/current)/installer/install.sh" rollback --non-interactive --to VERSION
```

A rollback changes the application only. It does not undo anything in PostgreSQL, Redis or the stored passwords, and does not check whether the older release can read a newer SQLite schema. A release before 1.6.0 writes no alerts, sends no copies, and asks for the password alone, also when the second step was on. It works without a clone, because every release carries its installer; in a clone, `./deploy/install.sh rollback` does the same.

## Backups and another server

The page **Backup and restore** shows what is saved and whether its restore test passed. Four things you do there:

- **Restore** brings back one database. Beside the present one, you can take back a few rows. In its place, the present one is kept, and **Undo** puts it back. A deleted database can come back for 30 days, with its user and password.
- **Copies away from this server** sends each automatic backup to a storage with S3 or to a server with SFTP. Set this up, because the backups lie on the same disk as the databases. The copies are locked with a password you choose, and you say how long they stay. **Test** tells you whether your place works: Redgres was tried with one S3 server and with OpenSSH, not with accounts at providers.
- **Download** makes the same kind of file for your own computer, with a password of its own.
- **Upload a backup** takes such a file back into the console, also one from another server.

In a shell `sudo /opt/redgres/current/redgres backup fetch` brings a copy back, also on a new server. There it asks for the place first.

Somebody who breaks into this server could delete the copies at the other place, too. A storage with S3 can prevent that: choose **Always, delete nothing**, give Redgres an access key that may not delete, and let the storage keep old versions, because such a key can still overwrite a file.

To move to another server, or after the old one is lost, install Redgres there. On its first page choose **Restore from a backup file** instead of creating an account; it then shows the command that asks for the password of the file. Or copy the file to the server yourself and run:

```bash
sudo /opt/redgres/current/redgres restore FILE
```

The databases, their users and passwords, Redis and your account come back. The domain, API keys, what you chose in Settings, the place for the copies and the files of your applications do not. A database that somebody made without Redgres is in the backup on the server, but not in the file, until you hand it over to Redgres. The console explains each step under **Documentation**, "Move to another server".

## Uninstall

Over SSH, not in the terminal of the console:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash
```

It lists what is on this server: the databases with their size, Redis, the backups, the programs that came with Redgres. Then you choose:

- **Cancel.** Nothing is changed.
- **Only the console, keep the databases.** PostgreSQL, Redis, the settings, the saved passwords, the backups and the Cloudflare Tunnel stay. `install.sh` with `--app-only` puts the console back on top.
- **Everything.** You type the name of the server to confirm. There is no way back, so download a backup first, or copy `/var/lib/redgres/backups` to another place.

After "Everything" the server is what it was before the installation. Docker, PostgreSQL, PgBouncer and the packages that came with them go only if Redgres brought them and nothing else needs them. Databases, containers and packages of others stay, and the end says what stays and why. A clone of this repository at `/root/redgres` or `~/redgres` is deleted, too.

If you installed with 1.3.0 or older, Docker and the packages that came with it stay, because that installer did not write down what was there before. The end shows the commands that remove them.

To see the whole list without changing anything, add `--list`. For scripts, without a question:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash -s -- -y
```

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash -s -- -y --app-only
```

The first removes everything, the second only the console. To delete **every** PostgreSQL cluster on the server, also those that Redgres did not create, add `--purge-all-databases`.

## Security in plain words

- **The console listens on the server only.** You reach it through a Cloudflare Tunnel with Cloudflare Access, or through SSH. The one exception is port 8989: until your domain works, it is open for your own IP address, without encryption.
- **The databases are closed.** PostgreSQL and PgBouncer let in only the addresses you name, only over TLS, and never an administrator. When Redgres can no longer renew these rules, it closes them to other computers by itself. Redis stays on the server.
- **A second step at sign-in**, if you turn it on: after the password a code from an app on your phone. There are ten recovery codes for the day the phone is gone. **Overview** says when and from where somebody signed in last.
- **Passwords of databases and Redis users are stored encrypted.** They never go into logs, the audit log or the address of a page. The console shows them when you ask, and wants your own password again if you last typed it more than 30 minutes ago.
- **Your own password is asked for** before data is overwritten or deleted, a database is dropped, the terminal opens or the server is updated. After repeated wrong passwords the sign-in is locked for a while.
- **Dropping a database** also needs a backup from the last 24 hours that passed its restore test and that you have outside the server, too: downloaded, sent there by Redgres, or copied by a command of yours. For 30 days the database can come back.
- **Every change is in the audit log**, without the values.

What it cannot do: protect a server on which somebody else is root. Without the second step at sign-in, whoever knows your password and reaches the console can do everything you can, and with the terminal turned on that is root. The backups on the server are not encrypted, and a command of yours copies them as they are, so treat both as a secret.

The file that you download is locked with a password of its own. Redgres does not keep that password, and without it nobody can open the file. The copies that Redgres sends away are locked, too. Their password is on the server, in a file that only root can read, so that they can go at night. Save it somewhere else as well: when the server is lost, nobody can open a copy without it.

[docs/SECURITY.md](docs/SECURITY.md) has the whole model. Do not report a weakness in a public issue; see [SECURITY.md](SECURITY.md).

## API and AI assistants

What the console does with PostgreSQL, Redis and logs is also an HTTP API, described at `/api/v1/openapi.json`, and an [MCP](https://modelcontextprotocol.io) server at `/mcp` for assistants such as Claude, Cursor or Codex. Make a key under **API and MCP**, choose what it may do, and copy the settings for your client from the same page:

```bash
claude mcp add --transport http redgres https://CONSOLE/mcp --header "Authorization: Bearer rgk_…"
```

A key only reads unless you tick more, ends after the time you choose, and can never open the terminal, make keys or turn on data changes. It can see what needs a look on the server, what PostgreSQL is doing, and whether the last backup is good; only you can make, download, restore or delete one, in the console. Through a domain it also needs a service token of Cloudflare Access; through `ssh -L 8790:127.0.0.1:8790` it does not. What an assistant reads goes to the company that runs it.

## If something goes wrong

The console has this help, with every command, under **Documentation**. These are for when the console does not open. Run them on the server as root (`sudo -i` first), and do not paste `/etc/redgres/redgres.env`, password files or connection URLs into tickets or chats.

| What you see | What to do |
|---|---|
| The service is `failed` or `activating` | `journalctl --namespace=+redgres -u redgres -n 200 --no-pager` |
| `healthz` is refused, or does not answer | `ss -lntp \| grep 8790`, then the same journal. `systemd` alone at the port means that the console does not run |
| Port 8989 does not open | Normal after you signed in at your domain, and on a server installed with 1.3.0 or older, where it closed after 30 minutes. Otherwise your IP address has changed. In each case use [SSH](#first-sign-in) |
| "The server cannot write its own records" when you sign in | Its disk is full, most often. `du -xh / \| sort -h \| tail -n 20` shows what takes the space, and `journalctl --vacuum-size=100M` shortens the log of the system. Never delete files of PostgreSQL by hand. Then sign in again |
| You forgot your password | [Set a new one](#a-lost-password) |
| Your phone and the recovery codes are gone | [Turn off the second step](#a-lost-password) |
| PostgreSQL does not answer | [Look at its state and its log](#postgresql-redis-and-pgbouncer) |
| The Redis container has exited | `docker logs redgres-redis --tail 100` |

| Path | What it is |
|---|---|
| `/opt/redgres/current/redgres` | The running program |
| `/etc/redgres/redgres.env` | Settings without secrets (`root:redgres`) |
| `/var/lib/redgres/redgres.db` | The state of Redgres, SQLite, without project passwords |
| `/etc/redgres/redis-compose.yml` | Compose file of Redis |
| `redgres.service` | The systemd unit (`User=redgres`) |

### Is it running?

```bash
systemctl status redgres.service --no-pager
/opt/redgres/current/redgres version
ss -lntp | grep -E '8790|8989|5432|6380|6432'
curl -fsS http://127.0.0.1:8790/api/v1/healthz
```

The last one must answer with HTTP 200. If it does not, read the log before you change the firewall.

```bash
sudo systemctl restart redgres.service
sudo systemctl stop redgres.service
sudo systemctl start redgres.service
```

### Logs

Redgres has a journal of its own, so name it: without `--namespace=+redgres` you only see when it started and stopped. There is no required file in `/var/log/redgres`.

```bash
journalctl --namespace=+redgres -u redgres -n 200 --no-pager
journalctl --namespace=+redgres -u redgres -f
journalctl --namespace=+redgres -u redgres --since "1 hour ago" --no-pager
```

For more detail, turn on debug. It never logs passwords or the content of requests. When you are done, run the first and the last line again; without the setting the level is `info`.

```bash
sudo sed -i '/^REDGRES_LOG_LEVEL=/d' /etc/redgres/redgres.env
echo 'REDGRES_LOG_LEVEL=debug' | sudo tee -a /etc/redgres/redgres.env
sudo systemctl restart redgres.service
```

### A lost password

This makes a new password for the owner and prints it with your user name, to the terminal only. It ends every session and deletes every API key. If you still have version 1.3.0 or older, run the upgrade first: there, a running console does not take the new password. A terminal of the console that is on asks for the new password too.

```bash
sudo /opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db
```

The second step at sign-in stays on, if you use it. Without your phone, sign in with a recovery code. If those are gone, too, this turns it off, and the password alone signs in:

```bash
sudo /opt/redgres/current/redgres two-step off
```

### The terminal of the console

It is a root shell and off until you turn it on. The installer asks; later, run this on the server. `terminal off` turns it off and ends the open shell.

```bash
sudo /opt/redgres/current/redgres terminal on
```

It works over HTTPS or an SSH port forward. When you change your Redgres password, the terminal follows.

### PostgreSQL, Redis and PgBouncer

PostgreSQL is the cluster `main` of the version you chose. It writes its log to a file; the journal only shows starts and stops. Do not run `pg_dropcluster` or `initdb` to "fix" a failed start.

```bash
pg_lsclusters
pg_isready -h 127.0.0.1 -p 5432
systemctl status 'postgresql@*-main.service' --no-pager
sudo tail -n 100 /var/log/postgresql/postgresql-*-main.log
```

On AlmaLinux there is no `pg_lsclusters`, and the next two are different, here for PostgreSQL 19:

```bash
/usr/pgsql-19/bin/pg_isready -h 127.0.0.1 -p 5432
systemctl status postgresql-19 --no-pager
```

Redis is the container `redgres-redis` on `127.0.0.1:6380`. Do not put its password on a command line.

```bash
sudo docker compose -f /etc/redgres/redis-compose.yml ps
sudo docker logs redgres-redis --tail 100
sudo systemctl status docker --no-pager
```

PgBouncer, if you installed it:

```bash
systemctl status pgbouncer --no-pager
sudo tail -n 100 /var/log/postgresql/pgbouncer.log
ss -lntp | grep 6432
```

The firewall, on Ubuntu and Debian. Do not open port 8989 to the world.

```bash
sudo ufw status verbose
```

## Documentation

- In the console, under **Documentation**: every page, task and server command, searchable.
- [docs/OPERATIONS.md](docs/OPERATIONS.md): daily work, alerts, limits for connections, disk space, updates, incidents.
- [docs/BACKUP_RECOVERY.md](docs/BACKUP_RECOVERY.md): what a backup holds, the copy to another server, how to restore, also by hand.
- [docs/DOMAIN_AND_NETWORK.md](docs/DOMAIN_AND_NETWORK.md) and [docs/CLOUDFLARED.md](docs/CLOUDFLARED.md): names, ports, tunnel.
- [docs/CONFIGURATION.md](docs/CONFIGURATION.md): every setting.
- [docs/INSTALLER_SPEC.md](docs/INSTALLER_SPEC.md) and [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md): what the installer does and where everything lies.
- [docs/API.md](docs/API.md): the HTTP API. [Changelog](https://redgres.com/changelog/): what each release brings.
- [CONTRIBUTING.md](CONTRIBUTING.md): how to work on Redgres. It is written in Go and React.

## Sponsor

Redgres is free and looking for sponsors. Money pays for test servers, for the work on releases and for time. It does not buy a say in the security defaults. [redgres.com/sponsor](https://redgres.com/sponsor/)

## Licence

[Apache License 2.0](LICENSE). The licences of what is in it are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
