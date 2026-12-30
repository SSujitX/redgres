# If something goes wrong

The documentation in the console has help for every page. This page is for when the console itself does not open, or when you want to look on the server. Run the commands there as root (`sudo -i` first), and do not paste `/etc/redgres/redgres.env`, password files or connection URLs into tickets or chats.

| What you see | What to do |
|---|---|
| A step of the installation failed | Read the reason, correct it and run the same command again: it goes on where it stopped, with the same answers. The whole output is in `/var/lib/redgres-install/install.log`, that of an update in `upgrade.log` beside it |
| The service is `failed` or `activating` | `journalctl --namespace=+redgres -u redgres -n 200 --no-pager` |
| `healthz` is refused, or does not answer | `ss -lntp \| grep 8790`, then the same journal. `systemd` alone at the port means that the console does not run |
| "Another program has it", in an update or in a log | Do not sign in to the console. The message names the program and its account: [what to do](OPERATIONS.md#the-ports-of-the-console) |
| Port 8989 does not open | Normal after you signed in at your domain, and on a server installed with 1.3.0 or older, where it closed after 30 minutes. Otherwise your IP address has changed. In each case use [SSH](DOMAIN_AND_NETWORK.md#the-way-in-through-ssh) |
| "The server cannot write its own records" when you sign in | Most often its disk is full: [make room](OPERATIONS.md#the-disk-is-full), then sign in again |
| You forgot your password | [Set a new one](#a-lost-password) |
| Your phone and the recovery codes are gone | [Turn off the second step](#a-lost-password) |
| PostgreSQL does not answer | [Look at its state and its log](#postgresql) |
| All connections of PostgreSQL are in use | [See who holds them](OPERATIONS.md#all-connections-are-in-use) |
| The Redis container has exited, or starts again and again | `docker logs redgres-redis --tail 100`, then [Redis does not start](OPERATIONS.md#redis-does-not-start) |
| The console does not come back after a power failure during an update | Run [the update](OPERATIONS.md#releaseupdate-procedure) again: it first brings back the release that ran before |

| Path | What it is |
|---|---|
| `/opt/redgres/current/redgres` | The running program |
| `/etc/redgres/redgres.env` | Settings without secrets (`root:redgres`) |
| `/var/lib/redgres/redgres.db` | The state of Redgres, SQLite, without project passwords |
| `/etc/redgres/redis-compose.yml` | Compose file of Redis |
| `redgres.service` | The systemd unit (`User=redgres`) |

## Is it running?

```bash
systemctl status redgres.service --no-pager
/opt/redgres/current/redgres version
ss -lntp | grep -E '8790|8989|5432|6380|6432'
curl -fsS -m 10 http://127.0.0.1:8790/api/v1/healthz
```

The last one must answer with `"status":"ok"`. While the console does not run, it waits and gives up after 10 seconds, because root holds the port until the console is back. Then read the log before you change the firewall. To start Redgres again:

```bash
systemctl restart redgres.service
```

## The logs of Redgres

Redgres has a journal of its own, so name it: without `--namespace=+redgres` you only see when it started and stopped. There is no file in `/var/log/redgres`.

```bash
journalctl --namespace=+redgres -u redgres -n 200 --no-pager
journalctl --namespace=+redgres -u redgres -f
journalctl --namespace=+redgres -u redgres --since "1 hour ago" --no-pager
```

For more detail, turn on debug. It never logs passwords or the content of requests. When you are done, run the first and the last line again; without the setting the level is `info`.

```bash
sed -i '/^REDGRES_LOG_LEVEL=/d' /etc/redgres/redgres.env
echo 'REDGRES_LOG_LEVEL=debug' >> /etc/redgres/redgres.env
systemctl restart redgres.service
```

## A lost password

This makes a new password for the owner and prints it with your user name, to the terminal only. It ends every session and deletes every API key. On version 1.3.0 or older run the update first: there, a running console does not take the new password.

```bash
/opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db
```

The second step at sign-in stays on, if you use it. Without your phone, sign in with a recovery code. If those are gone, too, this turns it off, and the password alone signs in:

```bash
/opt/redgres/current/redgres two-step off
```

If somebody else may know a password, read [Credential incidents](OPERATIONS.md#credential-incidents) as well.

## The terminal of the console

It is a root shell and off until you turn it on. The installer asks; later, run this on the server. `terminal off` turns it off and ends the open shell.

```bash
/opt/redgres/current/redgres terminal on
```

It works over HTTPS or an SSH port forward, not on port 8989. When you change your Redgres password, the terminal takes the new one, too.

## PostgreSQL

It is the cluster `main` of the version you chose. It writes its log to a file; the journal only shows starts and stops. Do not run `pg_dropcluster` or `initdb` to "fix" a failed start: both can destroy the databases.

```bash
pg_lsclusters
pg_isready -h 127.0.0.1 -p 5432
systemctl status 'postgresql@*-main.service' --no-pager
tail -n 100 /var/log/postgresql/postgresql-*-main.log
```

On AlmaLinux there is no `pg_lsclusters`, and the next two are different, here for PostgreSQL 19:

```bash
/usr/pgsql-19/bin/pg_isready -h 127.0.0.1 -p 5432
systemctl status postgresql-19 --no-pager
```

When it runs and is only slow, see [PostgreSQL is slow](OPERATIONS.md#postgresql-is-slow).

## Redis

It is the container `redgres-redis` on `127.0.0.1:6380`. Do not put its password on a command line.

```bash
docker compose -f /etc/redgres/redis-compose.yml ps
docker logs redgres-redis --tail 100
systemctl status docker --no-pager
```

## PgBouncer

If you installed it:

```bash
systemctl status pgbouncer --no-pager
tail -n 100 /var/log/postgresql/pgbouncer.log
ss -lntp | grep 6432
```

## The firewall

On Ubuntu and Debian, and then on AlmaLinux. Do not open port 8989 to the world.

```bash
ufw status verbose
firewall-cmd --list-all
```

## Report a fault

If it is a fault of Redgres, [open an issue](https://github.com/SSujitX/redgres/issues/new/choose) with the version, the system and the lines of the log that belong to it. Read the lines first and take out names and addresses. A weakness goes [the private way](../SECURITY.md).
