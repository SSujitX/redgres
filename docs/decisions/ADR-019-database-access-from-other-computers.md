# ADR-019: Connection URLs that work, and access from other computers

Status: Accepted
Date: 2026-12-24

## Context

A credential without an address is half an answer. The installer binds PostgreSQL and PgBouncer to `127.0.0.1`, and Redgres left the URLs out unless the owner had written a public host into `redgres.env`, without saying why they were missing. A URL with the public address of the server would have been wrong as well: nothing answers there. [ADR-003](ADR-003-network-boundaries.md) already plans public `5432` and `6432` with TLS, SCRAM and source restrictions; no release opened them.

## Decision

1. **Every credential comes with URLs, and every URL works from where Redgres says it does.** Closed, they name the address on which the server itself reaches PostgreSQL (`127.0.0.1`) and are marked as for programs on this server. Open, they name the domain of the database if one is connected, otherwise the address the owner confirmed. `REDGRES_POSTGRES_PUBLIC_HOST` still overrides both.
2. **The owner opens and closes it in the console, PostgreSQL → Security overview.** Closed is the default, also after an update. Opening asks for the owner password, for the address of the server, and for the addresses that may connect; "every address" is a choice of its own and never the preselected one. API keys can read the state and never change it.
3. **A root job applies it, not the web process.** The console writes a request to `/var/lib/redgres/postgres-access.request`; `redgres access apply`, started by a systemd path unit, checks it again and writes what is in force to `/var/lib/redgres-access/postgres.result`. The job knows two ports and nothing else.
4. **What the job changes:** `listen_addresses` in the drop-in that Redgres wrote; a marked block at the end of `pg_hba.conf`; `listen_addr` and an HBA file for PgBouncer; rules with a comment of their own in UFW where UFW is active. It never turns a firewall on. A change that does not end with both services answering is taken back.
5. **From outside, only TLS and SCRAM, only project roles, only project databases.** Superusers, the Redgres administrator, `postgres`, the vault database, replication and the PgBouncer console are refused from every address but the server itself, in both files.
6. **It restarts PostgreSQL and PgBouncer**, because both read the listen address only at start. The console says so before the owner confirms.
7. **Only a cluster that Redgres installed.** An adopted one keeps its settings; the console says that the owner opens it by hand and sets `REDGRES_POSTGRES_PUBLIC_HOST`.
8. **Redis stays inside the server.** It runs without TLS, and Docker publishes ports past UFW. Its URL names `127.0.0.1`.

## Consequences

- An open database port is an attack surface that a closed one is not. Generated passwords have 192 bits or more, and the address list keeps strangers from trying.
- Without a domain the certificate is self-signed: `sslmode=require` encrypts, but a client cannot tell this server from another one that sits in between. With a domain, clients can use `verify-full`.
- A firewall of the hosting provider stands outside of what Redgres can see or change.
- Whoever takes over the web process can open the ports. It holds the administrator password of PostgreSQL already; the rules of point 5 still hold, because root writes them.

## Alternatives

- **A URL with the public address while the port is closed.** It looks complete and fails at the first use.
- **Opening the ports when a domain is connected.** The owner connects a domain to reach the console; that must not put the database on the internet as well.
- **A proxy in front that listens outside.** PostgreSQL would see every client as local, so its own rules would no longer tell them apart.
