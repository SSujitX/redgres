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
  <a href="#what-is-tested"><img src="https://img.shields.io/badge/Status-Alpha-d97706?style=for-the-badge" alt="Status: alpha" height="28"></a>
  <img src="https://img.shields.io/badge/Deploy-Self--hosted-2563eb?style=for-the-badge" alt="Self-hosted" height="28">
  <a href="https://redgres.com/sponsor/"><img src="https://img.shields.io/badge/Sponsor-looking-db61a2?style=for-the-badge&logo=githubsponsors&logoColor=white" alt="Looking for sponsors" height="28"></a>
</p>
<p>
  <img src="https://img.shields.io/badge/PostgreSQL-17%20%7C%2018%20%7C%2019-4169E1?style=for-the-badge&logo=postgresql&logoColor=white" alt="PostgreSQL 17, 18 and 19" height="28">
  <img src="https://img.shields.io/badge/Redis-8.2%20%7C%208.12-DC382D?style=for-the-badge&logo=redis&logoColor=white" alt="Redis 8.2 and 8.12" height="28">
  <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27" height="28">
  <img src="https://img.shields.io/badge/React-19.2-20232A?style=for-the-badge&logo=react&logoColor=61DAFB" alt="React 19.2" height="28">
  <img src="https://img.shields.io/badge/TypeScript-7.1-3178C6?style=for-the-badge&logo=typescript&logoColor=white" alt="TypeScript 7.1" height="28">
</p>
<p>
  <img src="https://img.shields.io/badge/Ubuntu-22.04%20%7C%2024.04%20%7C%2026.04-E95420?style=for-the-badge&logo=ubuntu&logoColor=white" alt="Ubuntu 22.04, 24.04 and 26.04" height="28">
  <img src="https://img.shields.io/badge/Debian-12%20%7C%2013-A81D33?style=for-the-badge&logo=debian&logoColor=white" alt="Debian 12 and 13" height="28">
  <img src="https://img.shields.io/badge/AlmaLinux-9%20%7C%2010-0F4266?style=for-the-badge&logo=almalinux&logoColor=white" alt="AlmaLinux 9 and 10" height="28">
</p>
<p>
  <a href="https://redgres.com/">Website</a> · <a href="#screenshots">Screenshots</a> · <a href="#install">Install</a> · <a href="#documentation">Documentation</a> · <a href="https://redgres.com/changelog/">Changelog</a> · <a href="https://redgres.com/compare/">Comparison</a>
</p>
<p><strong>Looking for sponsors.</strong> Redgres is free. Money pays for test servers, releases and time.<br>
<a href="https://redgres.com/sponsor/"><strong>Sponsor Redgres</strong></a></p>

</div>

> [!WARNING]
> This is an early alpha release. Use with caution. I'm sorry in advance for all the issues 🙃

<div align="center">

<a href="docs/images/overview-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/overview-dark.webp"><img src="docs/images/overview-light.webp" alt="Overview of the console: Redgres in the middle with a line to PostgreSQL, PgBouncer, Redis and the tools, each reachable and with its version and figures, and below them the last sign-in and the last events of the audit log" width="1440"></picture></a>

</div>

## What it does

- **PostgreSQL:** each project gets its own database, user and strong password, and a URL to copy. Look at the rows and change them, add extensions such as pgvector and PostGIS, and see which query slows everything down.
- **Redis:** each application gets its own user, which reaches only the keys with its prefix and runs only the commands you allow. Containers on the same server can use it, too.
- **Backups:** all databases, Redis and your account, every night or as often as every hour. One a day is restored as a test. Name a storage with S3 or a server with SFTP, and Redgres sends a locked copy there.
- **Alerts:** a message by e-mail, Telegram, Discord, Slack, ntfy or to a web address when a service stops, a disk fills up or a backup fails, and when it is over.
- **The server:** live stats, logs, updates, clean-up, an audit log and, if you turn it on, a terminal.
- **Scripts and AI assistants:** an [HTTP API](docs/API.md) and an MCP server, with keys that only read unless you tick more.

Your applications connect to PostgreSQL and Redis directly, with any driver or ORM. If Redgres stops, they notice nothing. Redgres has no SQL editor of its own: pgAdmin and Redis Insight are installed with it and open from its menu, once your domain works.

## Screenshots

<table>
  <tr><td width="50%" valign="top"><a href="docs/images/database-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/database-dark.webp"><img src="docs/images/database-light.webp" alt="The database bookshop, opened: its size, the direct and the pooled connection URL with the password hidden, and its twelve tables with their rows and sizes" width="1440"></picture></a><br><strong>A database</strong><br>Its size, its two connection URLs and its tables</td><td width="50%" valign="top"><a href="docs/images/new-database-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/new-database-dark.webp"><img src="docs/images/new-database-light.webp" alt="The window Create database with the name florist and the user app_florist" width="1440"></picture></a><br><strong>A new one</strong><br>It comes with its own user and a strong password</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/rows-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/rows-dark.webp"><img src="docs/images/rows-light.webp" alt="The table orders with the first of its 63,418 rows: number, status, total, country and date, and a search above them" width="1440"></picture></a><br><strong>The rows of a table</strong><br>Search, sort and change them</td><td width="50%" valign="top"><a href="docs/images/extensions-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/extensions-dark.webp"><img src="docs/images/extensions-light.webp" alt="The page Extensions: a list by purpose, each extension with what it is for, whether it is installed and the databases it is on in" width="1440"></picture></a><br><strong>Extensions</strong><br>What each one is for, installed from the page</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/activity-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/activity-dark.webp"><img src="docs/images/activity-light.webp" alt="The page Activity: one connection keeps another waiting, each with its query and buttons to cancel it or to end the connection, below them the connections of each database and the queries that took the most time" width="1440"></picture></a><br><strong>Activity</strong><br>Who keeps whom waiting, and slow queries</td><td width="50%" valign="top"><a href="docs/images/stats-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/stats-dark.webp"><img src="docs/images/stats-light.webp" alt="Live stats: charts of the last hour for processor, memory, network and disk, and the services with what each of them uses" width="1440"></picture></a><br><strong>Live stats</strong><br>The server and each service, live</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/redis-user-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/redis-user-dark.webp"><img src="docs/images/redis-user-light.webp" alt="The Redis user mailing_queue: one URL for programs and one for containers with the password hidden, its permissions, its prefix and its 1,508 keys, and two commands that Redis refused" width="1440"></picture></a><br><strong>A Redis user</strong><br>Its URLs, its permissions, what was refused</td><td width="50%" valign="top"><a href="docs/images/containers-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/containers-dark.webp"><img src="docs/images/containers-light.webp" alt="The same user with the part Connect a container opened: two commands that make a Docker network, and the lines for a Compose file" width="1440"></picture></a><br><strong>Redis for containers</strong><br>The commands and the lines for your Compose file</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/keys-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/keys-dark.webp"><img src="docs/images/keys-light.webp" alt="The keys of Redis in five groups, and a list of them with type, content, memory and expiry" width="1440"></picture></a><br><strong>Redis keys</strong><br>In groups, with type, size and expiry</td><td width="50%" valign="top"><a href="docs/images/alerts-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/alerts-dark.webp"><img src="docs/images/alerts-light.webp" alt="The alerts in the settings: messages by e-mail, Telegram and ntfy, a watch service, and a switch for sign-ins from a new address" width="1440"></picture></a><br><strong>Alerts</strong><br>When something goes wrong, and when it is over</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/backups-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/backups-dark.webp"><img src="docs/images/backups-light.webp" alt="The page Backup and restore: the last backup, its restore test and the copy outside the server, the place the copies go to, and a list of backups with Restore, Download and Delete" width="1440"></picture></a><br><strong>Backups</strong><br>Made when you choose, restored daily as a test</td><td width="50%" valign="top"><a href="docs/images/restore-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/restore-dark.webp"><img src="docs/images/restore-light.webp" alt="A window that restores the database bookshop from a backup of today, beside the present database or in its place" width="1440"></picture></a><br><strong>Bringing one back</strong><br>Beside the present database, or in its place</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/copies-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/copies-dark.webp"><img src="docs/images/copies-light.webp" alt="A window that asks where the copies go: a storage with S3 with its address, bucket, region and folder, or a server with SFTP" width="1440"></picture></a><br><strong>Copies away from the server</strong><br>To a storage with S3 or a server with SFTP, locked</td><td width="50%" valign="top"><a href="docs/images/updates-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/updates-dark.webp"><img src="docs/images/updates-light.webp" alt="The page Updates and clean-up: Redgres is up to date, five updates of the system wait, one that restarts Redis stands apart, and below them is what can be cleaned up" width="1440"></picture></a><br><strong>Updates and clean-up</strong><br>What changes and what restarts, shown first</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/logs-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/logs-dark.webp"><img src="docs/images/logs-light.webp" alt="The log of PostgreSQL with times, errors and warnings, and a list of the other logs beside it" width="1440"></picture></a><br><strong>Logs</strong><br>Every service in one place, live, with filters</td><td width="50%" valign="top"><a href="docs/images/terminal-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/terminal-dark.webp"><img src="docs/images/terminal-light.webp" alt="The terminal with commands about the server, PostgreSQL and the last backup and their answers, and a list of commands beside it" width="1440"></picture></a><br><strong>Terminal</strong><br>A root shell in the browser, off until you turn it on</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/domain-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/domain-dark.webp"><img src="docs/images/domain-light.webp" alt="The page Domain and Network: the addresses of the console, PostgreSQL, Redis, pgAdmin and Redis Insight, until when the certificate is valid, and a button to replace the token" width="1440"></picture></a><br><strong>Domain</strong><br>The tunnel, the DNS records and the certificate</td><td width="50%" valign="top"><a href="docs/images/settings-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/settings-dark.webp"><img src="docs/images/settings-light.webp" alt="The settings of PostgreSQL: open to one address and one network, and switches for changing rows, deleting rows, emptying tables and deleting databases" width="1440"></picture></a><br><strong>Settings</strong><br>Who may connect, and what the console may change</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/audit-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/audit-dark.webp"><img src="docs/images/audit-light.webp" alt="The audit log: the time, who did it, the action, its target, the outcome and the address it came from" width="1440"></picture></a><br><strong>Audit log</strong><br>Who changed what, when and from where</td><td width="50%" valign="top"><a href="docs/images/api-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/api-dark.webp"><img src="docs/images/api-light.webp" alt="Two keys with what each may do, its last use and its end, and the steps to connect Claude Code" width="1440"></picture></a><br><strong>API and MCP</strong><br>For scripts and AI assistants, each with its own key</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/search-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/search-dark.webp"><img src="docs/images/search-light.webp" alt="The search with the word mail: a database, two Redis users, a page of the console and two parts of the documentation" width="1440"></picture></a><br><strong>Search</strong><br>Databases, users, pages and the documentation</td><td width="50%" valign="top"><a href="docs/images/documentation-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/documentation-dark.webp"><img src="docs/images/documentation-light.webp" alt="The article Connect an application to PostgreSQL in the documentation of the console" width="1440"></picture></a><br><strong>Documentation</strong><br>Every page and task, inside the console</td></tr>
  <tr><td width="50%" valign="top"><a href="docs/images/setup-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/setup-dark.webp"><img src="docs/images/setup-light.webp" alt="The first page of a new server, which asks for a user name and a password for the account" width="1440"></picture></a><br><strong>The first page</strong><br>Your account, made with a link that works once</td><td width="50%" valign="top"><a href="docs/images/sign-in-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/sign-in-dark.webp"><img src="docs/images/sign-in-light.webp" alt="The sign-in page with a user name and a password" width="1440"></picture></a><br><strong>Sign-in</strong><br>A password, and a code from your phone if you want it</td></tr>
  <tr><td colspan="2"><a href="docs/images/phones-light.webp"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/phones-dark.webp"><img src="docs/images/phones-light.webp" alt="Three phones side by side: the overview, the page Backup and restore and the live stats" width="1440"></picture></a><br><strong>On a phone</strong><br>The console works there, too</td></tr>
</table>

The names and numbers in them are invented. Click a picture to see it in full size.

## Install

One command on a new server that has no PostgreSQL yet. It installs PostgreSQL, PgBouncer, Redis, pgAdmin, Redis Insight and the console:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash
```

| | What it needs |
|---|---|
| System | Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, AlmaLinux 9 or 10, on amd64, with root access |
| Memory | 4 GB for about ten small websites, 8 GB for 10 to 20. With 2 GB one to three, with 1 GB for trying it. [More about the size](docs/DEPLOYMENT.md#8-host-resource-guidance) |
| Disk | 40 GB or more, because the backups of a week lie on it, too |
| Domain | Not needed to begin. One at Cloudflare is the short way to an address of your own |

It asks a few questions, with the recommended answers chosen already: PostgreSQL **19**, 18 or 17, Redis **8.12** or 8.2, and whether you want PgBouncer, the terminal and the updates of the system that wait. At the end it lists your answers, and you can change each of them before anything is installed. If a step fails, you see the reason. Correct it and run the same command again: it goes on where it stopped.

[Other ways to install](docs/INSTALLER_SPEC.md#the-one-command): without questions, an older release, or the console alone for a PostgreSQL and a Redis that you have already.

## The first ten minutes

1. **Open the link** that the installer shows, and create your account. The link works once, for 30 minutes, and only from the address you installed from.
2. **Connect your domain** under **Domain & Network**. With a domain at Cloudflare the console sets up the tunnel, the DNS records, the certificate and who may enter. For DNS elsewhere it lists what to enter. Until then the address is not encrypted, so change your password when your domain works.
3. **Create a database** and copy its URL.
4. **Say where alerts go**, in **Settings**. Until then nobody is told anything.
5. **Send the backups away**, on the page **Backup and restore**. Until then they lie on the same disk as the databases.
6. **Turn on the second step at sign-in**, if you want it, in **Settings**: a code from an app on your phone.

Steps 4 to 6 take secrets, so they work on your domain or through SSH, not at the first address.

No domain, or the link does not open? Run this on your own computer, and leave it open:

```bash
ssh -L 8790:127.0.0.1:8790 root@SERVER
```

Then go to `http://127.0.0.1:8790` in Chrome, Edge or Firefox. If you have no account yet, put `/setup#` and the rest of your link behind that address. [More about this way in](docs/DOMAIN_AND_NETWORK.md#the-way-in-through-ssh)

## Connect a website

The pages of a database and of a Redis user have the URLs ready to copy, with the password in them:

| | Port | For |
|---|---|---|
| **PostgreSQL, direct** | `5432` | Migrations, `pg_dump`, programs with long sessions |
| **PostgreSQL, pooled** | `6432` | The requests of a website. PHP, Laravel and Go with lib/pq need one more setting, which the page shows, or rows get lost without an error |
| **Redis** | `6380` | Cache, sessions and queues of programs on this server. A container uses `redgres-redis:6379` |

PostgreSQL answers on the server only, until you name in **Settings** who may connect. A container counts as another computer there. A database from another server moves in with `pg_dump`: the documentation in the console has each command, also for Supabase, Neon and Amazon RDS.

## Update

In the console under **Updates and clean-up**, or on the server:

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash
```

It changes Redgres only. Databases, passwords and settings stay, and if the new version does not start, the one before comes back by itself. Patches of PostgreSQL and Redis wait on the same page, because they restart a database. [Go back to an older version](docs/OPERATIONS.md#application-rollback)

## Backups and another server

**Restore** brings one database back, beside the present one or in its place. The one it replaces is kept, and **Undo** puts it back. A deleted database can come back for 30 days. **Download** makes one locked file of everything.

When the server is lost, install Redgres on a new one and choose **Restore from a backup file** on its first page. The databases, their users and passwords, Redis and your account come back. The domain, the settings, the API keys and the files of your applications do not. A database whose user was made without Redgres is not in the file until you hand it over on its page. [Everything on a new server](docs/OPERATIONS.md#everything-on-a-new-server)

## Remove it

Over SSH. It shows what is on the server, then asks: cancel, only the console, or everything. From everything there is no way back.

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash
```

It takes only what Redgres brought. [What stays, and how to run it in a script](docs/INSTALLER_SPEC.md#uninstall)

## Safety

What protects your server:

- The console listens on the server only. You reach it through a Cloudflare Tunnel with Cloudflare Access, or through SSH. Until your domain works it also answers the address you installed from, on port 8989 and without encryption.
- PostgreSQL lets in only the addresses you name, over TLS. Redis stays on the server.
- Saved passwords are encrypted and stand in no log. Changing and deleting data is off until you turn it on, and asks for your password.
- The audit log says who changed what, when and from where, without the values.

What is left to you:

- Set up the domain, or use SSH, and install the updates that wait.
- Keep copies of the backups away from the server, and their password in yet another place. Nobody can open them without it. The backups on the server itself are not encrypted.
- Guard your own password. Without the second step at sign-in, whoever has it and reaches the console can do what you can, and with the terminal turned on that is root. Nothing protects a server on which somebody else is root.

[docs/SECURITY.md](docs/SECURITY.md) has the whole model.

## What is tested

| What | With what |
|---|---|
| Systems | Installation, upgrade, the way back, backup, restore and uninstall on all seven, in virtual machines with restarts, and with SELinux enforcing on AlmaLinux |
| Versions | PostgreSQL 17, 18 and 19 with Redis 8.2, 8.8 and 8.12, in six pairs |
| Failures | Real power cuts, a full disk and a server with 1 GB of memory, on rented servers |
| Browsers | Chromium, Firefox and the engine of Safari, also at the width of a phone. Safari itself on a Mac and on the simulator of an iPhone, not yet on an iPhone in the hand |
| Alerts and copies of backups | A mail server, one server with S3, and OpenSSH. Not yet through the real Telegram, Discord, Slack or ntfy, or with accounts at providers of mail and storage |
| Attacks | As a stranger, a hacked website, another program on the server, and the console itself, on a rented server with a real domain. The faults found were repaired. [The record](docs/evidence/1.6.3-pentest.md) |

Redgres is young: the first release was in August 2026, and few servers run it so far. [What was tested where](docs/TRACEABILITY.md), and [what is still open](docs/ACCEPTANCE_CHECKLIST.md).

Known limits:

- One server and one owner. No replication, no failover, no teams.
- You go back to a backup, not to a chosen minute.
- Redis does not answer other computers. From there you need an SSH tunnel.
- An update never moves to another major version of PostgreSQL, such as from 18 to 19. The way there is a new server and a backup file. The installer does not take over a PostgreSQL that is there already.
- Releases are not signed. The installer checks what it downloads against a checksum.

## If something goes wrong

The documentation in the console has help for every page. If the console itself does not open, ask the server:

```bash
systemctl status redgres.service --no-pager
sudo journalctl --namespace=+redgres -u redgres -n 200 --no-pager
```

[docs/TROUBLESHOOTING.md](docs/TROUBLESHOOTING.md) goes on from there: a lost password or phone, a full disk, PostgreSQL, Redis, PgBouncer and the firewall.

## Documentation

- In the console, under **Documentation**: every page, task and server command, searchable.
- [Operations](docs/OPERATIONS.md), [backup and recovery](docs/BACKUP_RECOVERY.md), [domain and network](docs/DOMAIN_AND_NETWORK.md): daily work and incidents.
- [Installer](docs/INSTALLER_SPEC.md), [deployment](docs/DEPLOYMENT.md), [settings](docs/CONFIGURATION.md), [versions](docs/COMPATIBILITY.md): what is installed, where it lies, and how long it is supported.
- [Contributing](CONTRIBUTING.md): how to work on Redgres. It is written in Go and React.

## Support

[Open an issue](https://github.com/SSujitX/redgres/issues/new/choose) for a fault or a wish, without passwords, connection URLs or `/etc/redgres/redgres.env`. Report a weakness [in private](SECURITY.md). Redgres is free: [sponsors](https://redgres.com/sponsor/) pay for test servers, releases and time, not for a say in the security defaults.

## Licence

[Apache License 2.0](LICENSE). The licences of what is in it are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
