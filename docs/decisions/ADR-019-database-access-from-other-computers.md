# ADR-019: Connection URLs that work, and access from other computers

Status: Accepted
Date: 2026-12-24
Changed: 2026-12-24, firewalld on AlmaLinux (points 4 and 8)
Changed: 2026-12-24, closing never goes back, and an hourly run (points 3 to 5, 7 and 10)

## Context

A credential without an address is half an answer. The installer binds PostgreSQL and PgBouncer to `127.0.0.1`, and Redgres left the URLs out unless the owner had written a public host into `redgres.env`, without saying why they were missing. A URL with the public address of the server would have been wrong as well: nothing answers there. [ADR-003](ADR-003-network-boundaries.md) already plans public `5432` and `6432` with TLS, SCRAM and source restrictions; no release opened them.

## Decision

1. **Every credential comes with URLs, and every URL works from where Redgres says it does.** Closed, they name the address on which the server itself reaches PostgreSQL (`127.0.0.1`) and are marked as for programs on this server. Open, they name the domain of the database if one is connected, otherwise the address the owner confirmed. `REDGRES_POSTGRES_PUBLIC_HOST` still overrides both.
2. **The owner opens and closes it in the console, under Settings.** Closed is the default, also after an update. Opening asks for the owner password, for the address of the server, and for the addresses that may connect; "every address" is a choice of its own and never the preselected one. A network shorter than `/8` (IPv6: `/16`) counts as every address, because `0.0.0.0/1` with `128.0.0.0/1` is the same without saying so. Nothing left over stands in the way of closing: a request that cannot be read counts as none, and one from the future as over. API keys can read the state and never change it.
3. **A root job applies it, not the web process.** The console writes a request to `/var/lib/redgres/postgres-access.request`; `redgres access apply`, started by a systemd path unit, checks it again and writes what is in force to `/var/lib/redgres-access/postgres.result`. The job knows two ports and nothing else. The web account owns the directory of the request, so whoever reads it as root follows no link, does not wait on a pipe, reads at most 16 KB and never repeats the content in an error. The job takes away what is no request: a link that leads nowhere would keep the path unit from starting. A folder with something in it only gets another name, because its owner decides how much there is to delete. A timer starts the job every hour, and after each run the path unit is started again. `OnFailure=` on the path unit would do that at once, but without end when the cause stays. The units of the job name no path below `/var/lib/redgres`: systemd follows links there, so one could keep the job from starting or hide from it what it looks at. A job that cannot see who listens says open, never closed.
4. **What the job changes:** `listen_addresses` in the drop-in that Redgres wrote; a marked block at the end of `pg_hba.conf`; `listen_addr` and an HBA file for PgBouncer; rules of its own in the firewall where one is active. It never turns a firewall on. The result says whether one is active, and the console says where none backs the list of addresses. An opening, or a change of the addresses, that does not end with both services answering is taken back.
   - **UFW** keeps a comment with each rule: `redgres-database`.
   - **firewalld** keeps none, so these rules are rich rules with the priority `15432`, which nothing else uses. A priority above zero also puts them behind the rules of the owner: what those refuse stays refused. Each stands in the list in force and in the permanent one. The job never reloads firewalld, because that drops every rule that others have only in the first list. While firewalld is stopped, closing still removes them from the permanent list.
   - With firewalld every zone that a computer can come in through gets the rules: the default zone, and those with a network card or with addresses of their own. A zone that accepts everything needs none. One that only holds addresses the owner shut out gets none.
5. **From outside, only TLS and SCRAM, only project roles, only project databases.** Superusers, the Redgres administrator, `postgres`, the vault database, replication and the PgBouncer console are refused from every address but the server itself, in both files. PostgreSQL knows no rule for "every superuser", so the files name them. No name can escape that: PostgreSQL reads one that starts with `/` as a pattern, also in quotes, so such a name, and one that does not fit on a line, is written as a pattern that fits it alone. PgBouncer has no patterns. While a role exists whose name it cannot hold, such as one with a line break, its file names the roles that may come in, and a new project waits for the next run. A role that becomes powerful later is refused after the next hourly run: for **up to an hour** it can sign in from the listed addresses, with its password. `systemctl start redgres-access` does it at once.
6. **It restarts PostgreSQL and PgBouncer**, because both read the listen address only at start. The console says so before the owner confirms.
7. **Only a cluster that Redgres installed.** An adopted one keeps its settings; the console says that the owner opens it by hand and sets `REDGRES_POSTGRES_PUBLIC_HOST`. What listens on 5432 or 6432 there still counts as open, and the console leads to the way to close it by hand.
8. **Redis stays inside the server.** It runs without TLS, and Docker publishes ports past the firewall. Its URL names `127.0.0.1`.
9. **The audit log tells how it really ended.** The request carries the ID of its audit event to the job and back. The console compares the two files with the audit log, at its start as well, and records one end for each request, however late the job answers. As long as nobody knows the end it says `no_answer`, never `failure`: the ports may be open. An opening request that the job sees only after those four minutes is not carried out (`too_late`). One to close is never too old.
10. **Closed is the safe end.** Closing never goes back. When a step fails, the job goes on with the others, leaves closed what is closed, and leaves the closed settings in the files for a service that did not restart. The result says open as long as one of the two still listens to others. A closing that was cut short is finished by the next run. What only the way back needs, such as the record of the change, does not stop it.

## Consequences

- An open database port is an attack surface that a closed one is not. Generated passwords have 192 bits or more, and the address list keeps strangers from trying.
- Without a domain the certificate is self-signed: `sslmode=require` encrypts, but a client cannot tell this server from another one that sits in between. With a domain, clients can use `verify-full`.
- A firewall of the hosting provider stands outside of what Redgres can see or change.
- Whoever takes over the web process can open the ports. It holds the administrator password of PostgreSQL already; the rules of point 5 still hold, because root writes them.

## Alternatives

- **A URL with the public address while the port is closed.** It looks complete and fails at the first use.
- **Opening the ports when a domain is connected.** The owner connects a domain to reach the console; that must not put the database on the internet as well.
- **A proxy in front that listens outside.** PostgreSQL would see every client as local, so its own rules would no longer tell them apart.
