# ADR-020: Live stats of the server, updates and clean-up

Status: Accepted
Date: 2026-12-24

## Context

The console shows whether PostgreSQL and Redis answer, but not how the server under them is doing, and an owner who wants to update Ubuntu, remove old kernels or restart the server needs SSH or the terminal. Both belong into the console. Reading the state of a server is harmless; installing packages and restarting it is the most powerful thing the console offers besides the terminal.

## Decision

1. **The web process reads the stats itself, without more rights.** `/proc`, `/sys/fs/cgroup` and `statfs` are open to every account. It keeps the last hour in memory, not on disk. Of a process it shows the name, the account, processor time and memory; never the command line, because programs get passwords that way.
2. **A root job looks after the server, not the web process.** The console writes a request to `/var/lib/redgres/server-care.request`; `redgres care run`, started by a systemd path unit, checks it again and writes what it found and did to `/var/lib/redgres-care/`. `internal/servercare` is the whole language between the two.
3. **Six fixed actions:** look for updates; install the updates of the system (security only, or all); remove what nothing needs any more; restart one service; restart the server; install the newest release of Redgres. A request never holds a command, a package name, an address or a path.
4. **What the owner saw is what happens.** The job resolves every package to an exact version when it looks. An update or a clean-up names that plan; if it is not the same any more, the job changes nothing and shows the new one. Packages are installed with these versions, and nothing is removed by an update.
5. **Updates that restart PostgreSQL, PgBouncer or Redis are a separate choice**, off by default, and the console says which services go down. An update never changes the major version of PostgreSQL ([COMPATIBILITY.md](../COMPATIBILITY.md) section 4); Redis, pgAdmin and Redis Insight are pinned images and change with a release of Redgres. Services are not restarted behind the owner's back because a library changed: the console names the ones that still run the old one.
6. **A clean-up only takes what can be fetched again or what nobody reads:** downloaded packages, packages that nothing needs (old kernels, never the running one), old images of the three programs above, crash reports. It never touches databases, their packages, backups, logs ([ADR-018](ADR-018-space-for-logs-and-records.md) limits those), settings, or images and containers of others.
   The memory that only holds copies of files can be part of it. The job then writes `1` to `/proc/sys/vm/drop_caches`: the kernel gives back what is the same on the disk and nobody uses, keeps what still has to be written, and touches no program. It is no cure for a full memory, because Linux gives this memory to whoever needs it anyway; the console says so, and that databases read from the disk for a while.
7. **The owner password for every action** except looking, a clear sentence about what goes down, and an audit event for the request and for the end. API keys and MCP can read the stats and what the last look found; no key can start an action.
8. **Upgrading Redgres runs the `upgrade.sh` that came with the installed, checksummed release**: the same transaction as on the command line, with snapshot, health check and return to the old release when it fails.
9. **A look runs once a day** and when the owner asks. The lists of the package servers and, from GitHub, the newest release of Redgres and the notes of the releases are the only things it fetches. Nothing is installed without the owner.
10. **Before an upgrade the owner sees what it changes.** With the look, the job reads the notes of every release that is newer than the installed one and turns them into data: the first paragraph, and the lists under **Upgrade notes**, **Added**, **Changed**, **Fixed**, **Security** and **Removed**. Of the text only bold, code, and links to the repository and the website of Redgres remain. The page never gets HTML or Markdown from GitHub. A release that is not written this way is named with its version, its date and a link, and the page says that its notes cannot be shown; it never takes that for "nothing to do". The notes only inform: when they cannot be read, the upgrade still works.

## Consequences

- Installing packages runs their scripts as root, so this job cannot be locked in like the other root jobs. Its rule is a short list of actions and no free text.
- Whoever takes over the web process can ask for these actions without the password: install genuine updates, clean up, restart services or the server, install a genuine release of Redgres. They get no command, no package of their own choice and no older version. The job refuses a second restart of the server within ten minutes, so that it stays reachable over SSH.
- They can also give back the memory that holds copies of files, and the databases then read from the disk for a while without anything going down or saying why. The job does that once in ten minutes at most. It counts from the start of the server, in a file that only root writes, so setting the clock changes nothing. When other parts are asked for as well, only the memory is left out, and the result says so: the pause protects the databases, and the disk may be full. The state names the end of the pause for the console, which only shows it; the job never reads it from there.
- While the job waits for another program, what the owner agreed to can become something else. So it compares again after every wait. It gives `apt` every package with its version, the new ones too, and it removes with `dpkg`, which takes nothing along, while it holds the lock of the packages itself. With `dnf` the process that compares also installs, and it holds the lock of `rpm` from before it reads anything to the end. `rpm` does not give it back in between: its test run takes no lock, and the real run takes the same one again, which a process may do (read in `rpm` 4.16.1.3 and 4.19.1.1, and traced on AlmaLinux 9 and 10).
- What a package server sends must be what was agreed. `apt` takes only signed lists, and they name the checksum of each file. `dnf` also takes lists that are not signed, and a signature on a package says who made it, not which one it is. So before anything is installed, the job compares the name, version and architecture inside each downloaded file with the plan, and asks `rpm` what these files would remove.
- Whoever removes the request decides about it: the job, which then does it, or the console, which then records that nothing was done. A folder that somebody put in its place is moved aside, so it cannot block the console.
- The notes of a release are as trustworthy as the release itself, which runs as root after an upgrade. They are read like foreign text all the same: with limits, without control characters, and as data for assistants. The most important part stays longest: when there is too much, the job leaves out the changes of the oldest releases first and says so.
- The update from 1.3.0 is still made by the job of 1.3.0, which knows no notes. The page then links to them until the first look of the new job.
- A request that is older than two minutes is ignored, so nothing happens again after a restart.
- `unattended-upgrades` of Ubuntu and Debian and `dnf-automatic` of AlmaLinux stay as they are. The console shows whether they are on.
- On AlmaLinux `dnf` would by itself remove a package that a newer one replaces, and the oldest kernel when a new one comes. Neither happens here: the first is shown as held back, and old kernels go with the clean-up, which keeps the running one and the two newest.
- An update never takes a package from another maker. AlmaLinux 10 has a PostgreSQL 18 of its own, with other folders and another service, and `dnf` would take it for the newer one.
- Only AlmaLinux and EPEL say which of their updates are about security. Those of PostgreSQL, Docker and Cloudflare carry no such mark, so "security only" does not install them.

## Alternatives

- **A button that types `apt upgrade` into the terminal.** The terminal is off on most servers, the result is a wall of text, and PostgreSQL would restart without a warning.
- **`docker system prune`, clearing `/tmp` and the journal, as other panels do.** On a server that also does other things this removes what belongs to somebody else.
- **Emptying the swap, or ending programs to free memory.** Without enough free memory the first one makes Linux end a program, often PostgreSQL; the second is an outage. The owner sees what uses the memory and can restart that service.
- **An agent for metrics and a time series database.** One server and one hour need neither.
