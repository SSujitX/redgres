# ADR-003: Separate browser ingress from database ingress

Status: Accepted
Date: 2026-08-23

## Context

Cloudflare Tunnel is suitable for private browser applications, while ordinary PostgreSQL and Redis clients need native TCP endpoints and drivers. Treating them as the same ingress produces false security assumptions.

## Decision

- Browser applications bind loopback only and use Cloudflare Tunnel + Access.
- PostgreSQL (`db...:5432/6432`) and Redis (`rs...:6380`) use DNS-only records with end-to-end TLS, authentication, and firewall rules.
- PostgreSQL opens only when the owner opens it, for the addresses they list ([ADR-019](ADR-019-database-access-from-other-computers.md)). Redis stays on loopback. Since 1.6.0 it also answers on an internal Docker network of the same server, for the containers that the owner joins to it ([ADR-029](ADR-029-redis-for-applications-and-containers.md)).
- Certbot DNS certificates serve raw database protocols; Cloudflare provides browser HTTPS.

## Consequences

- UI origin ports are not publicly exposed.
- Raw database ports remain public attack surface and need independent hardening/monitoring/source restrictions.
- A single tunnel can route multiple browser hostnames.
- The product/documentation must never imply the tunnel protects native database traffic.

## 2026-12-28: the domain is looked after

Until 1.5.1 the page showed what Redgres had done once: "Issued and applied" stayed there when renewals failed and the certificate had run out, and "Only allowed emails" after somebody had removed the rule at Cloudflare. A token could not be replaced once a domain was connected.

1. **What is shown is asked.** The console reads the certificate from PostgreSQL and PgBouncer themselves, over the connection that programs use, with STARTTLS of PostgreSQL. It does not check the chain: the question is which certificate it is and how long it lasts.
2. **The existing root job looks after the certificate, every hour.** No new job and no new right for the web process. Certbot's own timer still renews first, at 30 days or a third of the time. The job renews by itself when 25 of 90 parts of the time are left, at most every 20 hours, and copies a certificate that a service does not show yet. So a renewal that failed leaves a trace, and a copy that failed is repeated. What it found is in `/var/lib/redgres-tls/renewal.result`: times and codes from a fixed list. The page warns from 21 of 90 parts on, so that three days of tries come first. The parts are used in place of days because certificates get shorter.
3. **Certbot's hook only starts that job.** It copied by itself before, and nobody saw when it could not. Now one program copies, and never two at once.
4. **The timer belongs to the path unit** (`Wants=` and `PartOf=`) and is not enabled for itself. So an update brings it, a rollback to a release without it leaves it off, and an owner who turned the path unit off gets no timer.
5. **Replacing the token takes the owner password**, because the token changes DNS and Access. Cloudflare is asked first whether the new one reaches the same zone and has every right; the right to write is tried by writing one of Redgres' own records as it is. Only then the old one goes. The root job then tries a renewal at the test server of Let's Encrypt, with `certbot renew --dry-run`: it has its own limits and changes no certificate. If the trial fails the new token stays, since Cloudflare takes it, and the page says what went wrong. The sign-in with OAuth puts another authorization in the same place, so it takes the owner password too, for the client and for the start, and Cloudflare is asked the same before the old authorization goes. **Disconnect domain** takes no password, as before 1.6.0: it stores no other authorization, it takes away the tunnel through which the console is open, and connecting the domain again undoes it.
6. **A token is called refused only when Cloudflare says so**: 401, 403, or 400 with the codes of a malformed header. A record, tunnel or application that is gone, and a Cloudflare that does not answer, say nothing about the token.
7. **Once a day the console asks its own public name** whether a stranger reaches Redgres without Cloudflare Access ([ADR-013](ADR-013-confirm-reachable-attestation.md)). Only the console is asked, not pgAdmin and Redis Insight, which have the same rule from the same step. It cannot see a rule that lets in everybody after a sign-in at Cloudflare, and the documentation says so. The error page of a tunnel that is away, a limit and a check against robots are no answer: they neither make nor end the warning.
8. **Every request ends.** The path unit starts the root job for as long as a request is there, and the job has no start limit, because a path unit gives up for good when its service meets one. So every end of the job answers its request, except when the unit is stopped: then the next run goes on with it. What the web process puts in the place of the request and is none, such as a folder or a link, is removed or renamed by the account that owns the folder, never followed. When even that does not work the job waits a minute before it ends, and the path unit fails after 30 starts in a minute (from systemd 250 on) until the tidy job for the logs starts it again.
9. **A new token arrives also without its request.** The console withdraws a request that nobody takes in 5 minutes, but not while the root job works. The hourly look compares the token of the console with the copy of root, takes a new one over and tries it. **Get it again** repeats a trial that failed, because with time left there is nothing to renew.
10. **A version before 1.6.0 gets no request of these kinds.** It would take the words of a renewal for names that need a certificate and call the one in use failed. An update, a rollback and the way back out of a failed update remove such a request while the console and the job are stopped.

Not done: turning on the notification of Cloudflare for a tunnel that is down. It would need another right on the token. The article **Connect a domain** names it.

## 2026-12-30: who has the port

Up to 1.6.2 the console signed in to `127.0.0.1:6380` and sent the password of the Redis user `default` to whoever listened there. An ordinary account can listen on such a port. While the container was stopped, and during every update of Redis, it only had to wait.

1. **Every connection is checked, after it stands and before a byte goes through it** (`internal/localpeer`, `CheckServer`). A check before it would leave a moment in which the port changes hands. A check once for the pool would miss the next connection, which the pool makes by itself when Redis comes back.
2. **The question is about this very connection:** which account has its other end. Root is right, because Docker publishes the port as root, with its proxy or without. So is the account of Redgres itself. A program of root that is not Docker could read the password from its file anyway.
3. **"Account 0" alone proves nothing.** The kernel shows a connection that nobody has taken yet with account 0 as well, and a program can take it later and read what was sent. So the other end has to belong to a program. Until then the console waits, at most 2 seconds, unless who listens is somebody else: then it ends at once.
4. **Without the proxy of Docker** the firewall leads the connection into the container, and no program of the server has the other end. The console believes that only while root listens on the port, because a program can also fill the queue of its port so that the kernel lists no end. Docker itself holds the port then, so nobody else can take it while the container runs: seen with Docker 26, 28 and 29. When nobody listens, nothing says who would get the password, and the console does not send it.
5. **The kernel is asked for this connection by its addresses** (`NETLINK_SOCK_DIAG`, as the program `ss` can). That took 70 microseconds, also with 5,000 connections on the server. The tables in `/proc/net` say the same and are read where a kernel lacks that part. They took 6 milliseconds, and 100 with 5,000 connections.
6. **What is refused is said.** The state is `unavailable` with the reason `other_program` and the account. The page, the finding and the message name both and the command that finds the program.

7. **PostgreSQL and PgBouncer are checked the same way.** The console never told a false one its password, because it refuses to send it in clear. But the sign-in could be handed on: PostgreSQL starts also when 127.0.0.1:5432 is taken, as long as it gets one of its addresses, and `sslmode=require` checks no certificate. A pinned certificate was the other way. The one of a domain is a public one that changes every few weeks, and PgBouncer and PostgreSQL would each need a copy that the console can trust. The accounts are `postgres`, and for PgBouncer also `pgbouncer`: the packages of Debian and Ubuntu start it as `postgres`. The restore job asked for no method, so it did send its password in clear to whoever wanted it. It is checked too, also at the door that it opens for its sandbox.
8. **PgBouncer asks PostgreSQL over the socket.** It signs in as `redgres_admin` to ask for the passwords of its clients, and it knows no way to insist on SCRAM or on one certificate that fits here. A false PostgreSQL on port 5432 that asked in clear was told the password of `redgres_admin`, and any account can make PgBouncer ask, with a user that it does not know. The questions now go to a database of their own, `redgres-lookup` in `pgbouncer.ini`, through `/var/run/postgresql`, where only the account of PostgreSQL can open a socket. For that `pg_hba.conf` gets one line at its beginning, `local postgres redgres_admin scram-sha-256`. The connections of the websites stay on TCP: over the socket PostgreSQL lets in only accounts of the same name, and changing that for all would lock out the ones that an owner uses. An update tries the way over the socket before and after it changes the file, and takes it back when it does not work.
9. **What stays.** Applications do not ask who answers them. While a service is down, a program that has its port gets what they send: with Redis the password, with PostgreSQL whatever their driver gives without a checked certificate. When PostgreSQL runs beside such a program, PgBouncer gives it, if it asks in clear, the SCRAM verifier of a project role, from which nobody can sign in, and a sign-in can be handed on for that role. The finding `other_program` names the account within a minute or two.

Checked are the services where the installer puts them: at a loopback address, Redis on port 6380, PostgreSQL on 5432 and PgBouncer on 6432 with the role `redgres_admin`. Not checked: another port, another computer, another role, `rediss://` and `sslmode=verify-ca` or `verify-full`, where a certificate says who it is, and another system than Linux. Such a service belongs to the owner, and nobody knows as which account it runs.
