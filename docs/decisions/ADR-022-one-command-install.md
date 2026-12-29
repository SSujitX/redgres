# ADR-022: One command installs everything, and the account is created in the browser

Status: Accepted
Date: 2026-12-24
Changes: AUTH-001 (the owner is no longer created on the command line only)
Changed: 2026-12-30, Bun in the place of Node and npm (points 10 and 11, [note](#note-of-2026-12-30-bun))

## Context

The full installation takes a root shell, `umask`, `git clone` and a script inside the clone. The one command in the README, `curl … | sudo bash`, installs the application alone, and that does not run without databases. Most people expect the opposite: one command that asks a few questions, shows how far it is, and ends with an address to open. The installer printed about 150 lines, and a box of 25 lines at the end with three passwords in it.

Every release archive already carries the whole installer (`installer/`), covered by `SHA256SUMS`. A clone adds nothing to it but Git.

## Decision

1. **`install.sh` at the root of the repository installs everything.** It checks the server, lets the owner choose a release, downloads its archive, checks it against `SHA256SUMS`, and starts the installer inside it from a folder only root can enter. `--app-only` installs the application alone, as before. The clone keeps working.
2. **The installer of the chosen release asks the other questions**, because it knows which versions it was tested with: PostgreSQL, Redis, PgBouncer, the terminal, waiting updates of the system. Only tested versions are offered. "Newest" means the newest tested one; `latest` of another project is never installed (invariant 11). `--yes` takes the recommended answers.
3. **One screen that is redrawn.** Each step is one line. The percentage comes from what `apt-get`, `dnf`, Docker and `curl` report, never goes back, and reaches 100 only at the end. Everything else goes to `/var/lib/redgres-install/install.log` (`root`, 0600) through the filter that removes secrets. Without a terminal, with `TERM=dumb` or with `--verbose` there are plain lines instead.
4. **Waiting updates of the system are installed first**, if the owner agrees: `apt-get upgrade` or `dnf upgrade`, keeping changed configuration files. Never a new release of the system, never a restart. Afterwards the downloaded package files are removed. Packages nobody needs any more stay: removing them shows its plan first, in the console (ADR-020).
5. **The account is created in the browser, with a link that works once.** Root makes the link with `redgres setup-link`. It holds 256 random bits behind a `#`, so a browser never sends them in an address, a log or a `Referer`. The control state keeps their SHA-256 and the time they end, 30 minutes later. The route works only while there is no owner, accepts the bits once, and makes the owner, removes the link and writes the audit event in one transaction. A new link replaces the one before.
6. **The way in stays as narrow as it was:** port 8989 for the one address, or SSH (ADR-012, OPS-008). Whoever has the link and reaches the console becomes the owner, exactly like whoever had the printed password.
7. **`redgres create-owner` stays**, for a lost password and for servers without a browser at hand. Without a terminal the installer prints neither a link nor a password, only the command that makes a link.
8. **The terminal of the console still needs the password typed on the server** (invariant 15): the web process could otherwise set it. If the owner chose the terminal, the installer waits for the account and then asks for its password once.
9. **A failed run is continued with the same command.** The journal keeps the release and the answers, so nothing is asked twice.
10. **`install.sh` installs releases, `install-dev.sh` installs what is not released yet.** The first never takes code from the branch. The second takes the newest commit of `master`, builds the same archive on the server and hands it to the same installer: same questions, same screen, same link. It says that this is for a test server and asks before it starts. The tools for the build (Go, Node) come in the exact versions of the repository, checked against pinned SHA-256 sums, into a folder that is deleted afterwards; the build runs without the rights of root (point 11). On a server that has Redgres it moves the application to that commit through the update transaction. `upgrade.sh` leads back to the newest release.
11. **What the build may do.** Whoever controls a commit of `master` controls the server that installs it, because the program and the installer in it run as root. No sandbox changes that, so the script takes commits of `master` only: GitHub hands out the commits of every copy of the repository under the same address, and the script asks whether `master` holds the one it got. The sandbox is for the other code that runs in a build, some hundred packages of npm and Go. `package-lock.json` and `go.sum` fix their content, npm runs none of their install scripts, and the build is a unit of systemd with an account that exists only for it (`DynamicUser`), no capability, a read-only system, no view of `/root`, `/home` and the processes of others, and its own `/var/tmp`, which systemd deletes with the unit. It reaches the internet, because it downloads the packages, but no service of the server, neither on loopback nor on one of its own addresses, and nothing in a private network, such as the containers of Docker or other servers of the owner (`IPAddressDeny`), and no socket file (`RestrictAddressFamilies`). The name servers are the exception, and systemd can open an address only with all its ports. So the build asks the ones behind `127.0.0.53`, never an address of the server itself, `100.100.100.100` and `fd7a:115c:a1e0::53` of Tailscale included, which are a service on it, and never one where a cloud tells a server its secrets (link-local, such as `169.254.169.254`, and `168.63.129.16` of Azure). When none is left, as with a name server that runs on this server, it asks `1.1.1.1` and `8.8.8.8`. Where the name server is a machine of the private network, the build can reach the other services of that one address. A package that is malicious and in the lock file could still change the program that is built; it cannot touch the server during the build or stay on it. Root unpacks Go, Node and the source itself, into a folder that the build can only read, because `tar` of Ubuntu 26.04 cannot unpack folders inside such a unit. After that root opens no folder of that account. The archive comes out through a file that root made, root computes its sum again, and refuses an archive with links, devices or set-user-ID bits.

## Note of 2026-12-30: Bun

Bun 1.5.0 builds the web pages now, and Node, npm and Vite are gone ([ADR-037](ADR-037-bun-for-the-page.md)). For points 10 and 11 this means:

- **The commit says which Bun builds it.** `scripts/bun.sha256` has the name of the archive, with the version in it, and its SHA-256 sum. `install-dev.sh` reads that file from the source it just fetched, so it can build a commit with another Bun than the one `master` has. That the sum comes from the commit is no weaker than one in the script: whoever controls a commit of `master` controls the server anyway.
- **A commit from before Bun has no such file.** It gets Node 24.19.0, whose sum stays in the script, and is built as it always was.
- **The archive comes from npm** (`@oven/bun-linux-x64`), because it unpacks with `tar`, which the script has already. The one on GitHub needs `unzip`. The program in both is the same, byte for byte. It uses AVX2 only where the processor has it, and since Bun 1.5 the archive `baseline` is another name for the same program.
- **No package of npm runs anything in the build.** Bun installs what `bun.lock` names, without install scripts, and its own type check and bundler do the rest. The sandbox stays as it is: it is still the code of strangers that Bun and Go read there, and commits from before Bun do run packages of npm.
- **`bun ci` takes whatever is newest when there is no lock file.** npm refused that. So the build stops when `bun.lock` is missing.

## Consequences

- Nobody has to copy a generated password, and none is on the screen. The passwords of pgAdmin are in the console, where they were already.
- There is an HTTP route that creates the owner. It is closed by the first of three things: the owner exists, the link was used, 30 minutes are over.
- `install.sh --non-interactive` without another option now installs everything, where it installed the application alone. On a server that has a PostgreSQL it stops before the first change and names `--app-only`.
- An older release keeps the look of its own installer.
- **The uninstall takes back everything that the installation brought**, Docker included. Until now Docker always stayed. The installer writes down what was on the server before its first change and which packages its own runs added; the uninstall removes exactly the difference, except what somebody else uses by now ([INSTALLER_SPEC.md](../INSTALLER_SPEC.md#uninstall)). It never uses `autoremove`, which does not know who needs a package.
- `install.sh` itself comes from `master`, like every script behind `curl … | bash`. It only chooses, checks and starts a release.

## Alternatives

- **A registration page that is open until somebody uses it.** Whoever comes first owns the server. Port 8989 is limited to one address, but not when that address is unknown.
- **A code to type in** instead of a link. The same protection, with one more thing to copy, and a short code can be guessed.
- **A program with a graphical terminal library** (Go, `whiptail`, `gum`). One more file to download and to trust before anything has been checked. Bash is on all seven systems.
- **A development build published for every commit.** Faster for the server, but it needs a job that may write to the repository on every push, and people would take it for a release.
- **Asking for the password in the terminal.** No new route, but it is typed blind, and a password manager cannot help.
