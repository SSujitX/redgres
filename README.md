<div align="center">

<img src="web/public/assets/redgres-logo-light.png" alt="Redgres — self-hosted PostgreSQL and Redis control plane" width="280">

<h1>Redgres</h1>

<p><strong>Self-hosted PostgreSQL + Redis control plane</strong> on your own Ubuntu, Debian or AlmaLinux server.<br>
Raw package install — not a hosted DBaaS, not an ORM.</p>

<p>
  <a href="https://github.com/SSujitX/redgres/actions/workflows/install.yml"><img src="https://img.shields.io/github/actions/workflow/status/SSujitX/redgres/install.yml?branch=master&style=for-the-badge&label=CI" alt="Installer CI status"></a>
  <a href="https://github.com/SSujitX/redgres/releases"><img src="https://img.shields.io/github/v/release/SSujitX/redgres?style=for-the-badge&logo=github" alt="Latest GitHub release"></a>
  <a href="https://github.com/SSujitX/redgres/stargazers"><img src="https://img.shields.io/github/stars/SSujitX/redgres?style=for-the-badge&logo=github" alt="GitHub stars"></a>
  <img src="https://img.shields.io/badge/Status-Development-f59e0b?style=for-the-badge" alt="Project status: development">
  <img src="https://img.shields.io/badge/Deploy-Self--hosted-2563eb?style=for-the-badge" alt="Self-hosted deployment">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue?style=for-the-badge&logo=apache&logoColor=white" alt="Apache 2.0 license"></a>
  <a href="https://redgres.com/sponsor/"><img src="https://img.shields.io/badge/Sponsor-looking-db61a2?style=for-the-badge&logo=githubsponsors&logoColor=white" alt="Looking for sponsorship"></a>
</p>

<p>
  <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/React-19.2-20232A?style=for-the-badge&logo=react&logoColor=61DAFB" alt="React 19.2">
  <img src="https://img.shields.io/badge/TypeScript-7.0-3178C6?style=for-the-badge&logo=typescript&logoColor=white" alt="TypeScript 7.0">
  <img src="https://img.shields.io/badge/PostgreSQL-17%20%7C%2018-4169E1?style=for-the-badge&logo=postgresql&logoColor=white" alt="PostgreSQL 17 and 18">
  <img src="https://img.shields.io/badge/Redis-8.2%20%7C%208.8-DC382D?style=for-the-badge&logo=redis&logoColor=white" alt="Redis 8.2 and 8.8">
  <img src="https://img.shields.io/badge/Ubuntu-22.04%20%7C%2024.04%20%7C%2026.04-E95420?style=for-the-badge&logo=ubuntu&logoColor=white" alt="Ubuntu 22.04, 24.04 and 26.04">
  <img src="https://img.shields.io/badge/Debian-12%20%7C%2013-A81D33?style=for-the-badge&logo=debian&logoColor=white" alt="Debian 12 and 13">
  <img src="https://img.shields.io/badge/AlmaLinux-9%20%7C%2010-0F4266?style=for-the-badge&logo=almalinux&logoColor=white" alt="AlmaLinux 9 and 10">
</p>

</div>

Redgres is a self-hosted Go and React administration console for **one PostgreSQL cluster** and **one Redis instance** on a server you control. A raw installation uses ordinary packages (`postgresql-17` or `postgresql-18`), Docker Redis, optional PgBouncer, and the Redgres systemd unit — then you connect with `psql`, Prisma, Drizzle, or any PostgreSQL driver.

In the console you create databases, roles and Redis users, read and change rows and keys, see the daily backups, read every log of the server, open a terminal on it, and make API keys for scripts and AI assistants. Changing stored data is off until you turn it on, and every change asks for your password.

**Site:** [redgres.com](https://redgres.com/) · [Raw install](https://redgres.com/install/) · [vs Supabase / Neon / Prisma](https://redgres.com/compare/)

**Looking for sponsorship:** [redgres.com/sponsor](https://redgres.com/sponsor/)

> [!WARNING]
> Not production-accepted. Do not retire an existing console until [docs/TRACEABILITY.md](docs/TRACEABILITY.md) and [docs/ACCEPTANCE_CHECKLIST.md](docs/ACCEPTANCE_CHECKLIST.md) are complete.

## Not Supabase, Neon, Prisma, or Drizzle

Redgres installs and administers **raw PostgreSQL and Redis on your VPS**. It is not a hosted backend and not a query library.

| | Redgres | Supabase | Neon | Prisma / Drizzle |
|---|---|---|---|---|
| Where it runs | Your Ubuntu, Debian or AlmaLinux server | Their cloud (or their stack) | Their cloud | Inside your app |
| What you get | One Postgres + one Redis + operator console | Postgres + Auth + Storage + API | Serverless Postgres | ORM / query builder |
| Install | `git clone` + `sudo ./deploy/install.sh` | Platform project | Platform project | `npm` package |
| Client apps | Any: `psql`, pgx, Prisma, Drizzle, `node-postgres` | Their SDKs + Postgres | Their driver + Postgres | Talks to *your* Postgres |
| Use Redgres when | You want a single-server control plane and credentials you hold | You want a hosted BaaS | You want serverless scale-to-zero | You want typed SQL in application code |

Pick **one** install path. Full stack already installs the Redgres app — do not also run `curl …/install.sh`.

---

# Full stack (PostgreSQL + Redis + app)

Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, or AlmaLinux 9 or 10, on amd64. Clone **as root**: the installer refuses a copy that another user could change. `sudo -i` opens a root shell (`su -` on a Debian without sudo), so the commands below create `/root/redgres`. If `git` is missing, install it with `apt-get update && apt-get install -y git`, on AlmaLinux with `dnf install -y git`. The server must not already have a PostgreSQL cluster. The running binary still lands in `/opt/redgres`.

## One command

Creates `~/redgres` and starts the interactive installer (defaults: PostgreSQL 18, Redis 8.2, PgBouncer fresh on loopback `6432`). If `~/redgres` already exists, remove or rename it first.

```bash
sudo -i
```

```bash
umask 022; cd && git clone https://github.com/SSujitX/redgres.git && cd redgres && ./deploy/install.sh
```

If a step fails, fix the cause and run the exact command the installer prints. It continues where it stopped and keeps the passwords and the cluster it already created.

## Go home, as root

```bash
sudo -i
```

## Clone

Creates `~/redgres` (the repo). Stay in that folder for every `deploy/install.sh` command below.

```bash
git clone https://github.com/SSujitX/redgres.git
```

## Enter the repo

```bash
cd ~/redgres
```

PostgreSQL **17 or 18**. Redis **8.2 or 8.8**. PgBouncer **fresh or disabled**. No `latest`. Live install is a **new** cluster + **new** Redis only. Fresh PgBouncer listens on `127.0.0.1:6432` (not public).

## Ask on the terminal

Defaults: PostgreSQL 18, Redis 8.2, PgBouncer fresh.

```bash
sudo ./deploy/install.sh
```

## Preview (no host changes)

Add `--dry-run` to any live command. Swap `17`/`18`, `8.2`/`8.8`, `disabled`/`fresh`.

```bash
sudo ./deploy/install.sh --non-interactive --dry-run --mode fresh-postgres --postgres-version 18 --redis-mode fresh --redis-version 8.2 --pgbouncer-mode fresh
```

## PostgreSQL 18 + Redis 8.2

```bash
sudo ./deploy/install.sh --non-interactive --mode fresh-postgres --postgres-version 18 --redis-mode fresh --redis-version 8.2 --pgbouncer-mode fresh
```

## PostgreSQL 17 + Redis 8.2

```bash
sudo ./deploy/install.sh --non-interactive --mode fresh-postgres --postgres-version 17 --redis-mode fresh --redis-version 8.2 --pgbouncer-mode fresh
```

## PostgreSQL 18 + Redis 8.8

```bash
sudo ./deploy/install.sh --non-interactive --mode fresh-postgres --postgres-version 18 --redis-mode fresh --redis-version 8.8 --pgbouncer-mode fresh
```

## PostgreSQL 17 + Redis 8.8

```bash
sudo ./deploy/install.sh --non-interactive --mode fresh-postgres --postgres-version 17 --redis-mode fresh --redis-version 8.8 --pgbouncer-mode fresh
```

## PostgreSQL 18 + Redis 8.2 without PgBouncer

```bash
sudo ./deploy/install.sh --non-interactive --mode fresh-postgres --postgres-version 18 --redis-mode fresh --redis-version 8.2 --pgbouncer-mode disabled
```

Password prints once on your TTY. Open the printed `:8989` URL. It accepts only the IP you installed from; the finish report says so and how to change it (`REDGRES_BOOTSTRAP_ALLOW_FROM` in `/etc/redgres/redgres.env`, then `systemctl restart redgres`).

**The port closes for good 30 minutes after the service starts**, or earlier when you confirm the domain. The finish report prints the exact time. It does not open again, also not after a restart. After that, sign in through SSH from your own computer:

```bash
ssh -L 8790:127.0.0.1:8790 root@SERVER
```

Keep that session open and go to `http://127.0.0.1:8790`.

## Later: upgrade the app only

Databases stay. Run from any directory.

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash
```

Already on the latest version? It says so and changes nothing. A failed upgrade restores the previous release; run it again after fixing the cause. Also after a power failure in the middle of an upgrade: the same command first brings back the release that ran before. Add `-s -- --repair` after `bash` to reinstall the same version.

---

# App only (you already have PostgreSQL and Redis)

No clone. Does not install databases: you need a PostgreSQL 17 or 18 that accepts TLS and a Redis 8.2 or 8.8. Without them, use the full stack above.

**Redgres does not run right after this.** It does not know your databases yet, so the installer ends with an error code and prints what to do: put the two passwords into files, name both connections in `/etc/redgres/redgres.env`, create the owner, and start it with `sudo systemctl enable --now redgres`.

This way also sets up no password vault. The console shows your databases, but it cannot create or copy one, nor show or change its password. Only the full stack can do that.

It also installs no `cloudflared` and no certificate helper. **Domain & Network** can then create the DNS records, tunnel, and Access apps at Cloudflare, but the hostnames do not reach this server and it cannot issue certificates. Use the full stack above for a working domain, or the SSH way in after the first 30 minutes: `ssh -L 8790:127.0.0.1:8790 root@SERVER`, then `http://127.0.0.1:8790`.

## Latest Redgres

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash
```

## Pin Redgres `v=1.0.0`

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash -s -- v=1.0.0
```

## Latest, no prompts

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/install.sh | sudo bash -s -- --non-interactive
```

## Upgrade app

Keeps `/etc/redgres` and `/var/lib/redgres`.

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash
```

---

# Debug, logs, and fixes (on the server)

The console has the same help, with every command, under **Documentation**. This part is for when the console does not open.

SSH to the host. Do not paste `/etc/redgres/redgres.env`, password files, or connection URLs into tickets or chat.

| Path | What it is |
|---|---|
| `/opt/redgres/current/redgres` | Running binary |
| `/etc/redgres/redgres.env` | Non-secret app config (`root:redgres`) |
| `/var/lib/redgres/redgres.db` | Control-plane SQLite (not project credentials) |
| `/etc/redgres/redis-compose.yml` | Redis Compose file |
| `redgres.service` | systemd unit (`User=redgres`) |

## Is it running?

```bash
systemctl status redgres.service --no-pager
/opt/redgres/current/redgres version
ss -lntp | grep -E '8790|8989|5432|6380|6432'
```

First-run console is the printed `:8989` URL. The app origin stays loopback `127.0.0.1:8790`. After Domain & Network confirm-reachable, or 30 minutes after the service starts, `:8989` closes for good; then use `ssh -L 8790:127.0.0.1:8790 root@SERVER` and `http://127.0.0.1:8790`.

## Terminal in the console

A root shell in the browser. It opens with your Redgres password and is off until you turn it on. The interactive installer asks; later, run this on the server:

```bash
sudo /opt/redgres/current/redgres terminal on
```

It works over HTTPS or an SSH port forward. `terminal off` turns it off and ends the open shell. When you change your Redgres password, the terminal follows. Whoever knows that password and can reach the console has root on the server while the terminal is on.

## API and AI assistants

Everything the console does with PostgreSQL, Redis, backups and logs is also an HTTP API, described at `/api/v1/openapi.json`, and an [MCP](https://modelcontextprotocol.io) server at `/mcp` for assistants such as Claude, Cursor or Codex. Make a key under **API and MCP**, choose what it may do, and copy the settings for your client from the same page:

```bash
claude mcp add --transport http redgres https://CONSOLE/mcp --header "Authorization: Bearer rgk_…"
```

A key only reads unless you tick more, ends after the time you choose, and can never open the terminal, make keys or turn on data changes. Through a domain it also needs a service token of Cloudflare Access; through `ssh -L 8790:127.0.0.1:8790` it does not. What an assistant reads goes to the company that runs it.

## Logs

The console shows every log of this server under **Logs**. On the server, `journald` is the log. Redgres has a journal of its own, so name it: without `--namespace=+redgres` you only see when it started and stopped. There is no required `/var/log/redgres` file.

```bash
journalctl --namespace=+redgres -u redgres -n 200 --no-pager
journalctl --namespace=+redgres -u redgres -f
journalctl --namespace=+redgres -u redgres --since "1 hour ago" --no-pager
```

Turn on debug (never logs passwords or request bodies), then restart:

```bash
sudo sed -i '/^REDGRES_LOG_LEVEL=/d' /etc/redgres/redgres.env
echo 'REDGRES_LOG_LEVEL=debug' | sudo tee -a /etc/redgres/redgres.env
sudo systemctl restart redgres.service
```

When finished, run the first and the last line again. Without the setting the level is `info`.

## Health

```bash
curl -fsS http://127.0.0.1:8790/api/v1/healthz
```

Expect HTTP 200. If this fails, read `redgres.service` logs before changing the firewall.

## Restart / stop

```bash
sudo systemctl restart redgres.service
sudo systemctl stop redgres.service
sudo systemctl start redgres.service
```

## Cannot sign in (owner password)

Password prints once at install. Reset on a real TTY (prints the new password to the terminal only):

```bash
sudo /opt/redgres/current/redgres create-owner --generate --replace --username admin --sqlite-path /var/lib/redgres/redgres.db
```

`--replace` revokes existing owner sessions. A terminal that is on asks for the new password too. There is no HTTP bootstrap route.

## PostgreSQL not up

Fresh install creates cluster `main` for the major you chose (`17` or `18`).

```bash
pg_lsclusters
sudo -u postgres pg_isready -h 127.0.0.1 -p 5432
sudo systemctl status 'postgresql@*-main.service' --no-pager
sudo tail -n 100 /var/log/postgresql/postgresql-*-main.log
```

PostgreSQL writes its own log to that file; the journal only shows starts and stops. Do not run `pg_dropcluster` or `initdb` to “fix” a failed start.

## Redis not up

Redis is the `redgres-redis` container, published on `127.0.0.1:6380`.

```bash
sudo docker compose -f /etc/redgres/redis-compose.yml ps
sudo docker logs redgres-redis --tail 100
sudo systemctl status docker --no-pager
```

Do not put the Redis password on a command line.

## PgBouncer (only if you installed `fresh`)

```bash
systemctl status pgbouncer --no-pager
sudo tail -n 100 /var/log/postgresql/pgbouncer.log
ss -lntp | grep 6432
```

## Listeners and firewall

```bash
sudo ufw status verbose
ss -lntp | grep -E '8790|8989|5432|6380|6432'
```

Run the installer, then open the printed `:8989` URL. After Domain & Network confirm (or the bootstrap TTL), that port closes. Do not open `8989/tcp` to the world.

## App failed after an upgrade — roll back the binary

As root. This switches `/opt/redgres/current` only. It does not undo PostgreSQL, Redis, vault, or credentials, and does not check whether the older release can read a newer SQLite schema.

```bash
"$(readlink -f /opt/redgres/current)/installer/install.sh" rollback --non-interactive --to VERSION
```

It works without a clone, because every release carries its installer. In a clone, `./deploy/install.sh rollback` does the same.

`VERSION` is a path-safe release directory name under `/opt/redgres/releases/`.

```bash
ls /opt/redgres/releases
```

## Common failures

| Symptom | What to run |
|---|---|
| Unit `failed` / `activating` | `journalctl --namespace=+redgres -u redgres -n 200 --no-pager` |
| `healthz` refused | `ss -lntp \| grep 8790` then the same journal |
| `:8989` closed | Expected after confirm-reachable or 30 minutes. Use the HTTPS console origin, or `ssh -L 8790:127.0.0.1:8790 root@SERVER` and `http://127.0.0.1:8790` |
| Forgot owner password | `create-owner --generate --replace` above |
| Postgres `pg_isready` fails | `pg_lsclusters` + `tail -n 100 /var/log/postgresql/postgresql-*-main.log` |
| Redis container exited | `docker logs redgres-redis --tail 100` |
| Need a newer app, keep data | `upgrade.sh` (app only) |

Full runbook: [docs/OPERATIONS.md](docs/OPERATIONS.md). Tunnel units: [docs/CLOUDFLARED.md](docs/CLOUDFLARED.md).

---

# Uninstall

## App only (keep databases)

Keeps config, state, secrets, the Cloudflare Tunnel, and the databases.

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash -s -- -y --app-only
```

## Ask first

Lists the clusters and databases it will delete, then asks.

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash
```

## Everything Redgres created (destroys its PostgreSQL and Redis data)

```bash
curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/uninstall.sh | sudo bash -s -- -y
```

PostgreSQL clusters, Redis, and PgBouncer that Redgres did not create are kept, with their packages. To delete **every** PostgreSQL cluster on the server as well, add `--purge-all-databases`.

Full purge also deletes a git clone of this repo at `/root/redgres` or `~/redgres` (and the tree that contains `uninstall.sh` if you ran it from a clone). The script `cd`s away first, then removes leftover PostgreSQL config/log directories and leftover apt packages as `[8/8]`.

---

# Looking for sponsorship

Redgres is Apache-2.0 and still finishing production gates. Sponsorship pays for test hosts, release work, and time — not influence over security defaults.

Write about funding, infrastructure, or partnership: [redgres.com/sponsor](https://redgres.com/sponsor/)

---

# FAQ

**Is Redgres a self-hosted Supabase or Neon alternative?**
No. Supabase and Neon are hosted (or platform) Postgres products. Redgres is an operator console plus a raw install of one PostgreSQL cluster and one Redis instance. You keep the data directory, roles, and network on your VPS.

**Do I need Prisma or Drizzle to use Redgres?**
No. Prisma and Drizzle are application ORMs. Redgres talks to PostgreSQL with parameterized `pgx` and never embeds an ORM. Apps you provision can still use Prisma, Drizzle, `psql`, or any driver against the project database URLs.

**What does “raw installation” mean?**
The full-stack path installs named packages of your system and of the PostgreSQL project (`postgresql-17` or `postgresql-18`), Docker Redis, optional `pgbouncer`, and the `redgres.service` unit. It does not wrap Postgres in a proprietary cloud API.

**Which versions are in scope?**
PostgreSQL 17 or 18, Redis 8.2 or 8.8, on Ubuntu 22.04, 24.04 or 26.04, Debian 12 or 13, or AlmaLinux 9 or 10. See [docs/COMPATIBILITY.md](docs/COMPATIBILITY.md). Upstream `latest` tags are rejected.

Apache-2.0. [docs/INSTALLER_SPEC.md](docs/INSTALLER_SPEC.md) · [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) · [docs/CONFIGURATION.md](docs/CONFIGURATION.md)
