# ADR-021: The systems Redgres installs on

Status: Accepted
Date: 2026-12-24

## Context

The full installation refused every system but Ubuntu 24.04 and 26.04. Many servers run Ubuntu 22.04, Debian or AlmaLinux, and hosting providers offer these as standard images. The program itself is one static file and runs on each of them; what differs is how packages, PostgreSQL, Docker and the firewall are installed and where they keep their files.

## Decision

1. **Seven systems, amd64:** Ubuntu 22.04, 24.04, 26.04; Debian 12, 13; AlmaLinux 9, 10. Anything else is refused before the first change, with this list. Rocky, RHEL and other relatives of AlmaLinux are refused too: nobody tests them here.
2. **A system counts as supported only when it passed the same rehearsal as Ubuntu 24.04** on a host with systemd: fresh install, second run, update, broken update that goes back, rollback, uninstall, reinstall, and every check of the console against the running services. Until then the installer does not accept it.
3. **Two families, one installer.** What differs stands in one place per family (`debian`, `rhel`): package names and repositories, the paths and the service of PostgreSQL, the firewall, the automatic updates. The rest of the installer, the root jobs and the console ask that place and never look at the name of a system.
4. **PostgreSQL comes from its own project everywhere** (`apt.postgresql.org`, `download.postgresql.org`), so the versions in [COMPATIBILITY.md](../COMPATIBILITY.md) are the same on all seven. Redis, pgAdmin and Redis Insight stay pinned images.
5. **Docker comes from the system where it is new enough** (Ubuntu, Debian 13), otherwise from Docker's own repository (Debian 12, AlmaLinux). An engine that is already there is used and never replaced.
6. **On AlmaLinux** the firewall is firewalld, SELinux stays enforcing, and Redgres brings what it needs to work with it. Turning SELinux off is never a step of the installation.

## Consequences

- Every release rehearses seven systems instead of two. The rehearsal is a script with the image as its argument.
- Certbot is older on Ubuntu 22.04 and Debian 12; the certificate job uses only what the oldest one can do.
- The packages of AlmaLinux come from three more sources (PostgreSQL, Docker, EPEL for certbot), each with its pinned key.

## Alternatives

- **Everything in containers, PostgreSQL too.** The same on every system, but it would change how PostgreSQL is installed, updated and backed up on servers that already run Redgres.
- **Accepting every relative by `ID_LIKE`.** It installs in more places and breaks in ways nobody has seen before.
