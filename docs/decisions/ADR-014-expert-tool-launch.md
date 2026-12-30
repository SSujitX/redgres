# ADR-014: Expert tool launch tickets

Status: Accepted
Date: 2026-08-30
Changed by: [ADR-038](ADR-038-root-holds-the-ports-of-the-console.md) (root opens the ports of the two doors, so that no other account can take them)

## Context

pgAdmin and RedisInsight stay separate expert tools ([ADR-012](ADR-012-ui-bootstrap.md)). The Domain wizard publishes Tunnel + Access hostnames for them. Access email is not the Redgres owner session. A host-only console cookie is not sent to `pgadmin.*` or `redis.*`. SECURITY.md treats those URLs as hrefs and forbids Redgres from proxying or embedding them on GET `/status`.

## Decision

- The owner opens tools only from the authenticated Redgres UI.
- `POST /api/v1/tools/{pgadmin|redisinsight}/launch` (session + CSRF + `platform.network`) mints a one-time, short-lived ticket and returns a `launch_url` on that tool hostname. The raw ticket is not logged or audited.
- A loopback **tool gate** in `redgres serve` sits on the Tunnel origin ports and reverse-proxies to the container. It consumes `/__redgres/launch?ticket=` and sets an HttpOnly `SameSite=Strict` host-only tool cookie on that hostname. Requests without a valid cookie are not proxied.
- A ticket and its tool cookie belong to the console session that opened them. They stop working when that session ends: sign-out, password change, a newer sign-in, owner replacement, or the absolute session limit. Open WebSockets close within 15 seconds. The console idle timeout alone does not end a tool session; the tool cookie itself lasts at most 4 hours.
- Redgres does not proxy the tools on the console origin and does not iframe them.
- Cloudflare Access remains the outer hostname gate.
- pgAdmin login email/password are revealed from a server-side file via `POST /api/v1/tools/pgadmin/credentials/reveal` (`no-store`); the UI clears them on dismiss, navigation, and selection change.
- After a valid tool cookie, the pgAdmin gate sets `X-Forwarded-User` / `Remote-User` to `REDGRES_PGADMIN_EMAIL` and strips any client-supplied values. The installer configures pgAdmin official webserver authentication so Open from Redgres skips the pgAdmin login form. RedisInsight has no login of its own; [the note of 2026-12-30](#note-of-2026-12-30-the-way-to-redis-insight) says what stands in its place.
- Since pgAdmin 9.20 a header names the user only when three settings allow it, and the installer sets all of them: `WEBSERVER_REMOTE_USER_FROM_HEADER`, `WEBSERVER_TRUSTED_PROXIES=['127.0.0.1']`, and `WEBSERVER_SHARED_SECRET`. pgAdmin listens on loopback, where every program of the server reaches it, a hacked website too, so the address alone proves nothing. The gate therefore shows a secret of 24 random bytes in `X-Pgadmin-Webserver-Secret` with every request, and strips that header from what a browser sends. The secret is in two files, `/etc/redgres/pgadmin/pgadmin.gate` (`0400`, for the container) and `REDGRES_PGADMIN_GATE_SECRET_FILE` (`0600`, for the console). pgAdmin reads its file itself: the setting holds the name of the file, so neither `docker inspect` nor the process list shows the secret. The gate reads its file for every request, and answers 503 without asking pgAdmin when it cannot be read. pgAdmin reads its file when it starts, and only then. So the compose file holds the start of the SHA-256 sum of the secret as a label of the container: with a new secret Compose makes the container again, and the former one signs in nobody any more. To change a secret that somebody saw, stop pgAdmin (`docker stop redgres-pgadmin`), delete both files and the folder `/var/lib/redgres/pgadmin/sessions`, and run `upgrade.sh` with `--repair`. pgAdmin keeps its sessions in that folder, also over a new start, so whoever signed in with the former secret would otherwise stay signed in. The user that pgAdmin makes for the header is no administrator of pgAdmin, whose own page About would show its settings.
- Before the gate shows the secret, it looks in `/proc/net/tcp` whose program listens at the address of pgAdmin (`internal/localpeer`). Only the account of pgAdmin in its container, user ID `5050`, gets it. While pgAdmin is away, for example during an update, any program of the server can take port 5052, and would otherwise be sent the secret and sign in with it later. The gate then answers 503 and says how to find that program.
- Versions 1.5.0 and 1.5.1 brought pgAdmin 9.20 without these settings, and it refused the owner. The next update writes the settings and starts the container again; PostgreSQL and Redis are not touched. After a rollback to one of them pgAdmin refuses the owner again, and nothing else changes: the old console does not know the secret.
- The installer generates a pgAdmin master-password file and sets official `MASTER_PASSWORD_HOOK` to a script that prints that file ([config.py MASTER_PASSWORD_HOOK](https://www.pgadmin.org/docs/pgadmin4/9.17/config_py.html), [master password](https://www.pgadmin.org/docs/pgadmin4/9.17/master_password.html)). That supplies the vault key for webserver auth so the **Set Master Password** dialog is not required. Reveal returns login email/password and `master_password` from `REDGRES_PGADMIN_MASTER_PASSWORD_FILE`. pgAdmin does not persist the master password itself; Redgres stores the generated key in `/etc/redgres/pgadmin`, which only root can enter, and gives the console the operator file as a copy.
- A tool-gate deny never redirects to bootstrap `:8989` or a raw public-IP HTTP origin. It uses the persisted `https://{console}` hostname when Domain apply has stored one.

## Consequences

- Tunnel ingress can keep pointing at `127.0.0.1:5050` / `5540` when those listeners are the gates and the containers bind other loopback ports.
- Full-stack install starts digest-pinned loopback compose for pgAdmin and RedisInsight and writes gate env keys. Domain apply persists the public tool URLs into `redgres.env` and the running process so System Open/Reveal work without a one-off host patch.
- A missing password file is `404` / not configured, never a leaked path.

## Note of 2026-12-30: the way to Redis Insight

Up to 1.6.2 the container of Redis Insight had the port `127.0.0.1:5542`. The gate asked for a ticket, the port asked for nothing: every program of the server, a hacked website too, could open it, read and change all of Redis, and fetch the passwords that the owner had saved in it (`POST /api/databases/export` with `withSecrets`). Every container in the same Docker network reached the same at `redisinsight:5540`.

Redis Insight has no sign-in, and no setting that asks for a secret ([its settings](https://redis.io/docs/latest/operate/redisinsight/configuration/)). TLS of its own protects the line and asks nobody who he is. So there is no way to it any more except the gate, and no secret is needed:

1. **It listens on the loopback address of its own container** (`RI_APP_HOST=127.0.0.1`, a setting of the maker), and no port is published. No network leads there, neither that of the server nor that of Docker.
2. **The one way in is a Unix socket**, `/var/lib/redgres/redisinsight-door/http.sock`, in a folder that only root, Redgres and the container can enter (`5540:redgres`, `0750`). A script of thirty lines, `/etc/redgres/redisinsight/door.js`, opens it and passes everything on to Redis Insight. Node, which runs Redis Insight, loads it first (`NODE_OPTIONS=--require`), so there is no second program and no second image. It does so only in process 1, because any other Node in the container would take the socket away; `init: false` keeps that so on a server whose Docker puts an init in front of every container.
3. **The gate and the state on the page Overview know only the socket** (`REDGRES_TOOL_GATE_REDISINSIGHT_SOCKET`). Nothing is sent to a port that any program could have taken. The container can write in the folder of its socket, so the gate follows no link there: one would lead the browser of the owner into other sockets that only Redgres may open.
4. **The container runs as `5540:1000`**, not as account 1000 of the image. On many servers account 1000 is the first that somebody made, for a website too, and the kernel shows an account the files of every program with its number (`/proc/<pid>/root`), also the database of a container.

What happens when a part of it fails:

- The script does not load, or cannot open the socket: Node ends, or the socket is missing. Redis Insight is then closed, not open. The gate answers 503 and names the command, the page Overview says that it does not answer, and the alerts say so too.
- A later Redis Insight does not know `RI_APP_HOST` any more, or somebody changed the compose file: every installation and update asks after the start whether Redis Insight has a port or answers at an address of its container. Then it stops the container and says so in a notice.
- The images of an update do not fit on the disk or cannot be loaded: both tools stay as they are, so Redis Insight keeps its port. The notice says that, with the command for the next try.

Root still gets in without the console, and without a domain: `ssh -L 5542:/var/lib/redgres/redisinsight-door/http.sock root@SERVER` brings the socket to a computer of the owner.

An update makes the container again and gives the data to the new account; the saved connections stay. Versions before 1.6.3 know only the port. So the way back to one of them gives the container its port and its account 1000 again and says what that means, and the next update takes both away. The group 1000 stayed the group of the data, because such a version can also be installed over this one: its installer runs the container as `1000:1000`, and gives that account only the folder and nothing in it.

Not chosen:

- **A secret in a header, as for pgAdmin.** Redis Insight checks none, so the script would have to: it would hang in the inside of the program, once for requests and once for WebSockets, and it would be open when that place moves. The secret would be one more file to keep and to change.
- **A proxy in a container of its own** in front of it: another image to load and to keep new, for the same thirty lines.
- **A firewall rule by account**: Redgres turns no firewall on ([ADR-021](ADR-021-systems-redgres-runs-on.md)), and the rules of a server belong to its owner.
