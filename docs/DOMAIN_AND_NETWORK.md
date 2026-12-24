# Domain and network plan

## Names

`example.com` stands for the domain of the owner. The wizard suggests these names; each can be another one.

| Hostname | Purpose | Goes to | Cloudflare |
|---|---|---|---|
| `console.example.com` | Redgres | `127.0.0.1:8790` | Tunnel + Access |
| `pgadmin.example.com` | pgAdmin, opened from **PostgreSQL → pgAdmin** | door in Redgres on `127.0.0.1:5050` → container | Tunnel + Access |
| `redis.example.com` | Redis Insight, opened from **Redis → Redis Insight** | door in Redgres on `127.0.0.1:5540` → container | Tunnel + Access |
| `db.example.com` | PostgreSQL, direct and pooled | `5432`, `6432` | DNS only |
| `rs.example.com` | Redis; only prepared, not reachable in this release | none | DNS only |

The installer binds PostgreSQL, PgBouncer and Redis to `127.0.0.1`, and connecting a domain does not change that. The wizard creates the `db` and `rs` records and puts the `db` certificate into PostgreSQL and PgBouncer. The owner opens `5432` and `6432` to chosen addresses in the console, **Settings** ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)). Redis stays inside the server in this release; applications on other machines reach it through an SSH tunnel.

Never publish Redis itself as `redis.example.com`: that name is for Redis Insight. If a name exists already for something else, apply reports the conflict before changing anything. The names of the two older consoles are in [MIGRATION.md](MIGRATION.md).

## Traffic rules

### Browser applications

- Bind origins to `127.0.0.1` only, except the self-closing first-run bootstrap ([ADR-012](decisions/ADR-012-ui-bootstrap.md)).
- Publish through one remotely managed Cloudflare Tunnel with multiple hostname-to-service routes.
- Require Cloudflare Access policies for every administration hostname.
- Keep application authentication even behind Access; Cloudflare is an outer control, not the only login.
- Trust `CF-Connecting-IP` only from a connection of this server itself ([SECURITY.md](SECURITY.md)); no other forwarding header counts.

**First-run bootstrap ([ADR-012](decisions/ADR-012-ui-bootstrap.md)):** the Redgres console alone gets a temporary `0.0.0.0:8989` listener, source-restricted to the operator's IP. Domain & Network apply leaves bootstrap open under Access deny-by-default; the operator adds an Access allow email, confirms in **Close the setup address** that the console hostname is reachable through Tunnel + Access, then Redgres closes the listener and a root helper removes the firewall rule. pgAdmin and Redis Insight never get a public listener.

### PostgreSQL

- It listens on this server only until the owner opens it for the addresses that may connect. From outside only TLS with SCRAM is accepted, only for project roles and databases ([DEPLOYMENT.md](DEPLOYMENT.md#3-services-and-bindings)).
- List single addresses where the programs have fixed ones.
- `5432` is direct and required for migrations, session features, and administrative workloads.
- `6432` is PgBouncer, normally transaction pooling for application traffic. Document client limitations.
- Redgres administrative connections use 5432, not PgBouncer.

### Redis

- It runs without TLS and stays on `127.0.0.1:6380`. Docker publishes ports past the firewall, so it must not be bound to another address.
- Redgres connects as the password-protected Redis `default` user, which the installer configures. A dedicated, command-restricted ACL administrator is not implemented; treat the `default` password as a full Redis administrator credential and never give it to applications.

## Public inbound ports

A fresh server has only `22/tcp`, and `8989/tcp` for the address of the owner during the first setup. `5432/tcp` and `6432/tcp` follow when the owner opens them. No other port of Redgres is ever open to other computers. Limit SSH to known addresses where possible, with keys and without passwords.

HTTP UI origin ports must not appear in public firewall allow rules or bind to `0.0.0.0`/`::`, except the temporary, source-restricted, self-closing Redgres bootstrap on `8989` ([ADR-012](decisions/ADR-012-ui-bootstrap.md)).

## DNS/TLS ownership

- Cloudflare Tunnel terminates public browser HTTPS; no Certbot certificate is needed for the tunneled UI origin. Operator `cloudflared` wiring: [CLOUDFLARED.md](CLOUDFLARED.md).
- Cloudflare access uses a self-created OAuth app with minimal scopes, or a per-zone API token as fallback; the OAuth/tunnel tokens are stored server-side only and never in browser storage or the control-state SQLite.
- The zone SSL/TLS mode is **Full (strict)** (never Flexible); the tunnel hop is already encrypted, so the loopback UI origin stays plain HTTP.
- Let's Encrypt issues the certificates of `db` and `rs` through DNS-01 and renews them with the same Cloudflare token.
- Tunnel token is a bearer credential and must be rotated if exposed.
- After a renewal the hook copies the certificate to where the service can read it and reloads the service only when its configuration is valid.

## Domain & Network wizard

The **Domain & Network** page implements token-first Cloudflare apply or manual DNS instructions:

1. **Cloudflare path:** choose API token (paste once) or OAuth (only after the live console hostname). API token apply `{zone, origin_ip, hostnames}` creates the tunnel, proxied CNAME, grey-cloud db/rs **A or AAAA**, and deny-by-default Access apps; durably saves the deployment, then queues Let's Encrypt for db/rs. A preflight reports DNS records and Access apps that Redgres did not create before any change; they are replaced only with `replace_existing`. TLS reuses a valid matching canonical or suffixed Certbot lineage before ACME, persists host-bound cooldowns, transactionally applies PostgreSQL/PgBouncer certificates, and ignores unrelated renewals. `rs` remains `certificate_prepared` until Redis TLS is actually applied. Disconnect is retryable/acknowledged, removes the root renewal credential, and preserves lineage/cooldown. A leftover tunnel named `redgres-{console}` with status `inactive` or `down` and no connections is replaced; a healthy/connected tunnel conflicts. A later TLS issue runs in the background and is followed through GET `/domain`. Access allow emails → operator confirms console reachable → bootstrap closes. The wizard does not ask for OAuth after an API-token apply.
2. **Manual DNS path:** apply with `dns_provider:manual` returns operator instructions; `POST /manual/confirm-access` attests Access configured manually; `POST /manual/verify` checks public DNS for db/rs; then confirm-reachable closes bootstrap.

Confirm-reachable is operator attestation only (no server-side HTTP probe) per [ADR-013](decisions/ADR-013-confirm-reachable-attestation.md). Live acceptance: [agents/OPS-009-LIVE-ACCEPTANCE.md](agents/OPS-009-LIVE-ACCEPTANCE.md).

Wizard secrets stay server-side (`0600` under `/var/lib/redgres/secrets`); never SQLite, browser storage, logs, or audit. The installer writes the path keys in `redgres.env`; the files are created when the owner pastes a token or apply writes the tunnel token. Token-first apply (bootstrap host is not a valid OAuth callback); OAuth runs on the live console hostname. Capability is `platform.network`. Disconnect deletes only wizard-created tunnel/DNS/Access objects. Bootstrap closes on confirm-reachable success, with a 30-minute hard-cap timer. Mutations: session + CSRF + origin + audit allow-list. Store token uses the same CSRF path as other mutations; a stale header (`CSRF token is invalid`) is recovered by one `/session` refresh and retry. A missing token-file path is `400`, not CSRF.

Apply uses the API token file for bootstrap and reuses it for Access and certbot DNS-01. Steady-state Cloudflare mutations use OAuth only when the owner later connects OAuth (`resolveCloudflareBearer`). The OAuth callback is a GET bound to the starting browser and session by a callback-only cookie, state and PKCE; it needs no session cookie or CSRF header. See [API.md](API.md) and [CONFIGURATION.md](CONFIGURATION.md).

The program holds no domain of its own; every name comes from the owner.
