# Domain and network plan

## Canonical names

| Hostname | Purpose | Origin/port | Cloudflare mode | Final disposition |
|---|---|---|---|---|
| `console.onelifeltd.xyz` | Redgres Console | `127.0.0.1:8790` during migration; selected final loopback port | Tunnel + Access | Primary UI |
| `database.onelifeltd.xyz` | Legacy FastAPI PostgreSQL console | `127.0.0.1:6969` | Tunnel + Access | Retire after observation |
| `redis-admin.onelifeltd.xyz` | Legacy Redact ACL console | `127.0.0.1:8787` | Tunnel + Access | Retire after observation |
| `pgadmin.onelifeltd.xyz` | Optional pgAdmin | loopback tool gate (default `127.0.0.1:5050`) → container | Tunnel + Access | Expert tool; open from the **Expert tools** page |
| `redis-insight.onelifeltd.xyz` | Optional Redis Insight | loopback tool gate (default `127.0.0.1:5540`) → container | Tunnel + Access | Data explorer; open from the **Expert tools** page |
| `db.onelifeltd.xyz` | PostgreSQL direct and pooled client endpoint | public `5432`, `6432` | DNS-only | Permanent raw DB endpoint |
| `rs.onelifeltd.xyz` | Redis TLS client endpoint | public `6380` | DNS-only | Permanent raw DB endpoint |

The installer binds PostgreSQL, PgBouncer and Redis to `127.0.0.1`, and connecting a domain does not change that. The wizard creates the `db` and `rs` records and puts the `db` certificate into PostgreSQL and PgBouncer. The owner opens `5432` and `6432` to chosen addresses in the console, **PostgreSQL → Security overview** ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)). Redis stays inside the server in this release; applications on other machines reach it through an SSH tunnel.

`redis-admin` always means ACL user administration. `redis-insight` always means Redis Insight. The Domain wizard defaults Redis Insight to `redis.<zone>` and the raw Redis endpoint to `rs.<zone>`; a different Redis Insight hostname such as `redis-insight.<zone>` can be entered. Never publish the raw Redis endpoint as `redis.<zone>`. If that name already exists for something else, apply reports the conflict before changing anything.

## Traffic rules

### Browser applications

- Bind origins to `127.0.0.1` only, except the self-closing first-run bootstrap ([ADR-012](decisions/ADR-012-ui-bootstrap.md)).
- Publish through one remotely managed Cloudflare Tunnel with multiple hostname-to-service routes.
- Require Cloudflare Access policies for every administration hostname.
- Keep application authentication even behind Access; Cloudflare is an outer control, not the only login.
- Trust forwarding headers only from the local tunnel path/configured proxy, never arbitrary internet clients.

**First-run bootstrap ([ADR-012](decisions/ADR-012-ui-bootstrap.md)):** the Redgres console alone gets a temporary `0.0.0.0:8989` listener, source-restricted to the operator's IP. Domain & Network apply leaves bootstrap open under Access deny-by-default; the operator adds an Access allow email, confirms in **Close the setup address** that the console hostname is reachable through Tunnel + Access, then Redgres closes the bootstrap listener. Firewall-rule removal and loopback-only steady-state remain installer/ops follow-through. pgAdmin and Redis Insight never get a public listener.

### PostgreSQL

- PostgreSQL must listen on an externally reachable or private network interface if remote applications connect directly; it cannot be loopback-only in that topology.
- Require TLS and SCRAM in `pg_hba.conf`; reject non-TLS remote connections explicitly.
- Restrict source IPs in UFW/security-group rules whenever application egress IPs are stable.
- `5432` is direct and required for migrations, session features, and administrative workloads.
- `6432` is PgBouncer, normally transaction pooling for application traffic. Document client limitations.
- Redgres administrative connections use 5432, not PgBouncer.

### Redis

- Local plaintext Redis may remain bound only to loopback/container network for trusted local services.
- Public `6380` is TLS + Redis ACL only; no anonymous access.
- Restrict source IPs when possible. Redis ACLs do not replace firewalling or TLS.
- Redgres connects as the password-protected Redis `default` user, which the installer configures. A dedicated, command-restricted ACL administrator is not implemented; treat the `default` password as a full Redis administrator credential and never give it to applications.

## Public inbound ports

Target public listeners. A fresh server has only `22/tcp`, and `8989/tcp` during the first run. `5432` and `6432` follow when the owner opens them; `6380` is not opened by this release:

- `22/tcp` — SSH, source-restricted where possible; key authentication; no password/root login according to host policy.
- `5432/tcp` — PostgreSQL direct TLS/SCRAM.
- `6432/tcp` — PgBouncer TLS/SCRAM.
- `6380/tcp` — Redis TLS/ACL.

HTTP UI origin ports must not appear in public firewall allow rules or bind to `0.0.0.0`/`::`, except the temporary, source-restricted, self-closing Redgres bootstrap on `8989` ([ADR-012](decisions/ADR-012-ui-bootstrap.md)).

## DNS/TLS ownership

- Cloudflare Tunnel terminates public browser HTTPS; no Certbot certificate is needed for the tunneled UI origin. Operator `cloudflared` wiring: [CLOUDFLARED.md](CLOUDFLARED.md).
- Certbot DNS validation is for raw PostgreSQL and Redis service certificates.
- Cloudflare access uses a self-created OAuth app with minimal scopes, or a per-zone API token as fallback; the OAuth/tunnel tokens are stored server-side only and never in browser storage or the control-state SQLite.
- The zone SSL/TLS mode is **Full (strict)** (never Flexible); the tunnel hop is already encrypted, so the loopback UI origin stays plain HTTP.
- Let's Encrypt DNS-01 issues the raw database certificates and reuses the `dns.write` permission for auto-renewal.
- Tunnel token is a bearer credential and must be rotated if exposed.
- Certificate renewal deploy hooks must copy/set ownership to service-readable paths and reload only after configuration validation.

## Domain & Network wizard (OPS-009 Partial)

The **Domain & Network** page implements token-first Cloudflare apply or manual DNS instructions:

1. **Cloudflare path:** choose API token (paste once) or OAuth (only after the live console hostname). API token apply `{zone, origin_ip, hostnames}` creates the tunnel, proxied CNAME, grey-cloud db/rs **A or AAAA**, and deny-by-default Access apps; durably saves the deployment, then queues Let's Encrypt for db/rs. A preflight reports DNS records and Access apps that Redgres did not create before any change; they are replaced only with `replace_existing`. TLS reuses a valid matching canonical or suffixed Certbot lineage before ACME, persists host-bound cooldowns, transactionally applies PostgreSQL/PgBouncer certificates, and ignores unrelated renewals. `rs` remains `certificate_prepared` until Redis TLS is actually applied. Disconnect is retryable/acknowledged, removes the root renewal credential, and preserves lineage/cooldown. A leftover tunnel named `redgres-{console}` with status `inactive` or `down` and no connections is replaced; a healthy/connected tunnel conflicts. A later TLS issue runs in the background and is followed through GET `/domain`. Access allow emails → operator confirms console reachable → bootstrap closes. The wizard does not ask for OAuth after an API-token apply.
2. **Manual DNS path:** apply with `dns_provider:manual` returns operator instructions; `POST /manual/confirm-access` attests Access configured manually; `POST /manual/verify` checks public DNS for db/rs; then confirm-reachable closes bootstrap.

Confirm-reachable is operator attestation only (no server-side HTTP probe) per [ADR-013](decisions/ADR-013-confirm-reachable-attestation.md). Live acceptance: [agents/OPS-009-LIVE-ACCEPTANCE.md](agents/OPS-009-LIVE-ACCEPTANCE.md).

Wizard secrets stay server-side (`0600` under `/var/lib/redgres/secrets`); never SQLite, browser storage, logs, or audit. Live install writes the path keys in `redgres.env`; the files are created when the owner pastes a token or apply writes the tunnel token. Token-first apply (bootstrap host is not a valid OAuth callback); OAuth runs on the live console hostname. Capability is `platform.network`. Disconnect deletes only wizard-created tunnel/DNS/Access objects. Bootstrap closes on confirm-reachable success, with a 30-minute hard-cap timer. Mutations: session + CSRF + origin + audit allow-list. Store token uses the same CSRF path as other mutations; a stale header (`CSRF token is invalid`) is recovered by one `/session` refresh and retry. A missing token-file path is `400`, not CSRF.

Apply uses the API token file for bootstrap and reuses it for Access and certbot DNS-01. Steady-state Cloudflare mutations use OAuth only when the owner later connects OAuth (`resolveCloudflareBearer`). The OAuth callback is a GET bound to the starting browser and session by a callback-only cookie, state and PKCE; it needs no session cookie or CSRF header. See [API.md](API.md) and [CONFIGURATION.md](CONFIGURATION.md).


Documentation examples outside the OneLife profile use:

- `console.example.com`
- `db.example.com:5432/6432`
- `rs.example.com:6380`
- `pgadmin.example.com`
- `redis.example.com` (Redis Insight)

The application must not hard-code `onelifeltd.xyz`; these values are deployment configuration.
