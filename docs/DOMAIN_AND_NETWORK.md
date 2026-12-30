# Domain and network plan

## Names

`example.com` stands for the domain of the owner. The wizard suggests these names; each can be another one.

| Hostname | Purpose | Goes to | Cloudflare |
|---|---|---|---|
| `console.example.com` | Redgres | `127.0.0.1:8790` | Tunnel + Access |
| `pgadmin.example.com` | pgAdmin, opened from **PostgreSQL → pgAdmin** | door in Redgres on `127.0.0.1:5050` → container | Tunnel + Access |
| `redis.example.com` | Redis Insight, opened from **Redis → Redis Insight** | door in Redgres on `127.0.0.1:5540` → socket of the container | Tunnel + Access |
| `db.example.com` | PostgreSQL, direct and pooled | `5432`, `6432` | DNS only |
| `rs.example.com` | Redis; only prepared, not reachable in this release | none | DNS only |

The installer binds PostgreSQL, PgBouncer and Redis to `127.0.0.1`, and connecting a domain does not change that. The wizard creates the `db` and `rs` records and puts the `db` certificate into PostgreSQL and PgBouncer. The owner opens `5432` and `6432` to chosen addresses in the console, **Settings** ([ADR-019](decisions/ADR-019-database-access-from-other-computers.md)). Redis stays inside the server in this release; applications on other machines reach it through an SSH tunnel.

Never publish Redis itself as `redis.example.com`: that name is for Redis Insight. If a name exists already for something else, apply reports the conflict before changing anything. The names of the two older consoles are in [MIGRATION.md](MIGRATION.md).

## Traffic rules

### Browser applications

- Bind origins to `127.0.0.1` only, except [the setup address](#the-setup-address) of the console.
- Root holds the ports to which the tunnel leads, so that no other account of the server can answer there while the console restarts ([ADR-038](decisions/ADR-038-root-holds-the-ports-of-the-console.md)).
- Publish through one remotely managed Cloudflare Tunnel with multiple hostname-to-service routes.
- Require Cloudflare Access policies for every administration hostname.
- Keep application authentication even behind Access; Cloudflare is an outer control, not the only login.
- Trust `CF-Connecting-IP` only from the tunnel, from the account in `REDGRES_PROXY_ACCOUNT`, or from root after a setup by hand ([SECURITY.md](SECURITY.md)); no other forwarding header counts.

### The setup address

`http://ADDRESS:8989` is the console of a new server before it has a domain: a second listener of Redgres on `0.0.0.0:8989`, over plain HTTP ([ADR-012](decisions/ADR-012-ui-bootstrap.md), [ADR-024](decisions/ADR-024-setup-address-until-the-domain-works.md)). pgAdmin and Redis Insight never get one.

**Who can open it.** Only the addresses in `REDGRES_BOOTSTRAP_ALLOW_FROM`. The installer enters the one address that the owner installed from. Redgres checks it itself, so this also holds without a firewall. Where there is one, the installer adds a rule for the address. When the installer does not know the address, nobody can open port 8989 from another computer, and the first page opens through SSH. An empty list lets everybody in; the installer does not leave it empty.

**When it closes.** For good, as soon as one of these happens:

- The owner signs in at the console's own address, through the tunnel, after **Allow these people** (with manual DNS: **Access configured manually**). Then it closes by itself.
- The owner closes it by hand, in the step **Close the setup address** on **Domain & Network**. This is needed only when the way to the console is not a Cloudflare Tunnel, or when closing by itself failed.
- A time limit is over, if there is one.

**The time limit.** There is none while only chosen addresses can open it: every entry in `REDGRES_BOOTSTRAP_ALLOW_FROM` is a single address or a small network, IPv4 `/24` or longer, IPv6 `/64` or longer. Then it stays open, also after a restart. When the list is empty or one entry is larger, it closes 30 minutes after the service started. `REDGRES_BOOTSTRAP_TTL` sets another limit, and that one always counts.

Closing writes `bootstrap.closed` next to the control state, so no restart opens the port again, and a root helper removes every firewall rule for it and closes the socket that root holds there.

**It is not encrypted.** Whoever can listen on the way reads every password that is typed or shown there. The console says so on that address. Set up the domain first, and change the owner password when it works.

**It does not open any more?** Then it has closed, or the internet address of the owner has changed. [The way through SSH](#the-way-in-through-ssh) always works. When `/var/lib/redgres/bootstrap.closed` exists, it has closed, and no setting opens it again. If not, let the new address in: put it into `REDGRES_BOOTSTRAP_ALLOW_FROM` in `/etc/redgres/redgres.env`, run `systemctl restart redgres`, and allow it in the firewall if one is on. A server of 1.3.0 or older closed its port 30 minutes after the start.

**To close it without a domain**, put `REDGRES_BOOTSTRAP_TTL=1m` into the same file and restart. One minute later it is closed for good, and SSH is the way in.

### The way in through SSH

It needs no domain and no open port, and it is encrypted. On your own computer, with the address of the server in place of `SERVER`:

```bash
ssh -L 8790:127.0.0.1:8790 root@SERVER
```

Keep that session open and go to `http://127.0.0.1:8790` in Chrome, Edge or Firefox. Safari does not keep you signed in there.

- **No account yet?** Put `/setup#` and the rest of the link behind that address. When the link is older than 30 minutes or was used, `sudo /opt/redgres/current/redgres setup-link` makes another one on the server.
- **`cannot listen to port: 8790` or `bind [127.0.0.1]:8790`:** your own computer uses that port already. Write `-L 18790:127.0.0.1:8790` and open `http://127.0.0.1:18790`.

### PostgreSQL

- It listens on this server only until the owner opens it for the addresses that may connect. From outside only TLS with SCRAM is accepted, only for project roles and databases ([DEPLOYMENT.md](DEPLOYMENT.md#3-services-and-bindings)).
- List single addresses where the programs have fixed ones.
- `5432` is direct and required for migrations, session features, and administrative workloads.
- `6432` is PgBouncer, normally transaction pooling for application traffic. Document client limitations.
- Redgres administrative connections use 5432, not PgBouncer.

### Redis

- It runs without TLS and stays on `127.0.0.1:6380`. Docker publishes ports past the firewall, so it must not be bound to another address.
- For containers of the same server it also answers on the internal Docker network `redgres` as `redgres-redis:6379`, without TLS ([ADR-029](decisions/ADR-029-redis-for-applications-and-containers.md)). That opens no port, and neither UFW, firewalld nor the firewall of the hosting provider has to know of it.
- Redgres connects as the password-protected Redis `default` user, which the installer configures. A dedicated, command-restricted ACL administrator is not implemented; treat the `default` password as a full Redis administrator credential and never give it to applications.

## Public inbound ports

A fresh server has only `22/tcp`, and `8989/tcp` for the address of the owner until the domain works ([the setup address](#the-setup-address)). `5432/tcp` and `6432/tcp` follow when the owner opens them. No other port of Redgres is ever open to other computers. Limit SSH to known addresses where possible, with keys and without passwords.

HTTP UI origin ports must not appear in public firewall allow rules or bind to `0.0.0.0`/`::`, except [the setup address](#the-setup-address) on `8989`.

## DNS/TLS ownership

- Cloudflare Tunnel terminates public browser HTTPS; no Certbot certificate is needed for the tunneled UI origin. Operator `cloudflared` wiring: [CLOUDFLARED.md](CLOUDFLARED.md).
- Cloudflare access uses a self-created OAuth app with minimal scopes, or a per-zone API token as fallback; the OAuth/tunnel tokens are stored server-side only and never in browser storage or the control-state SQLite.
- The zone SSL/TLS mode is **Full (strict)** (never Flexible); the tunnel hop is already encrypted, so the loopback UI origin stays plain HTTP.
- Let's Encrypt issues the certificates of `db` and `rs` through DNS-01 and renews them with the same Cloudflare token.
- The root job `redgres-tls-issue` looks after that certificate every hour ([ADR-003](decisions/ADR-003-network-boundaries.md#2026-12-28-the-domain-is-looked-after)): it renews when less than 25 of 90 parts of its time are left and certbot's own timer has not done it, at most every 20 hours, and copies a newer certificate that PostgreSQL or PgBouncer does not show yet.
- Tunnel token is a bearer credential and must be rotated if exposed.
- After a renewal by certbot's own timer the hook starts the same job. It copies the certificate to where the service can read it and reloads the service only when its configuration is valid. A copy that failed is repeated with the next look.

## Domain & Network wizard

The **Domain & Network** page implements token-first Cloudflare apply or manual DNS instructions:

1. **Cloudflare path:** choose API token (paste once) or OAuth (only after the live console hostname). API token apply `{zone, origin_ip, hostnames}` creates the tunnel, proxied CNAME, grey-cloud db/rs **A or AAAA**, and deny-by-default Access apps; durably saves the deployment, then queues Let's Encrypt for db/rs. A preflight reports DNS records and Access apps that Redgres did not create before any change; they are replaced only with `replace_existing`. TLS reuses a valid matching canonical or suffixed Certbot lineage before ACME, persists host-bound cooldowns, transactionally applies PostgreSQL/PgBouncer certificates, and ignores unrelated renewals. `rs` remains `certificate_prepared` until Redis TLS is actually applied. Disconnect is retryable/acknowledged, removes the root renewal credential, and preserves lineage/cooldown. A leftover tunnel named `redgres-{console}` with status `inactive` or `down` and no connections is replaced; a healthy/connected tunnel conflicts. A later TLS issue runs in the background and is followed through GET `/domain`. Access allow emails → the owner signs in at the console's host name → [the setup address](#the-setup-address) closes. The wizard does not ask for OAuth after an API-token apply.
2. **Manual DNS path:** apply with `dns_provider:manual` returns operator instructions; `POST /manual/confirm-access` attests Access configured manually; `POST /manual/verify` checks public DNS for db/rs. The setup address closes as on the Cloudflare path when a Cloudflare Tunnel leads to the console. Otherwise the owner closes it by hand.

Redgres closes the setup address on no test of its own ([ADR-013](decisions/ADR-013-confirm-reachable-attestation.md)). The proof is the owner's sign-in there, or the owner's word on the button. Live acceptance: [agents/OPS-009-LIVE-ACCEPTANCE.md](agents/OPS-009-LIVE-ACCEPTANCE.md).

### Once the domain is connected

The page asks what is true now, when it opens, and the server asks for itself once a day, and every hour while something is wrong ([API.md](API.md#domain-health)):

- **The certificate.** The server connects to PostgreSQL and PgBouncer as a program does and reads the certificate they show. The page warns when 21 of 90 days are left, when it has run out, when it is not the one on the disk, and when the last renewal failed, with the reason and **Get it again**.
- **The token.** Cloudflare is asked whether it still takes the token and the token still has its rights. Before **Replace the token** stores another one, Cloudflare is asked the same about it; then the root job tries a renewal with it at the test server of Let's Encrypt.
- **The front door.** The server asks the public name of the console for two pages that need no sign-in, as a stranger would: without a cookie or a secret, without following where it is sent, and only at a public address. When Redgres itself answers, everybody can reach the sign-in page, and the page says so. A rule of Access that lets in everybody after a sign-in at Cloudflare is not seen this way.

Cloudflare can tell the owner by mail that the tunnel is down, with the notification **Tunnel Health Alert** ([available notifications](https://developers.cloudflare.com/notifications/notification-available/)). Redgres does not turn it on.

A domain that is new at Cloudflare is refused before anything is made while its name servers are elsewhere, with the ones to enter. So is an account without a Zero Trust team name, because Access needs one.

Wizard secrets stay server-side (`0600` under `/var/lib/redgres/secrets`); never SQLite, browser storage, logs, or audit. The installer writes the path keys in `redgres.env`; the files are created when the owner pastes a token or apply writes the tunnel token. Token-first apply (bootstrap host is not a valid OAuth callback); OAuth runs on the live console hostname. Capability is `platform.network`. Disconnect deletes only wizard-created tunnel/DNS/Access objects. Mutations: session + CSRF + origin + audit allow-list. Replacing the token of a connected domain, or connecting OAuth in its place, also takes the owner password, and Cloudflare is asked first whether the new authorization works for this domain. Store token uses the same CSRF path as other mutations; a stale header (`CSRF token is invalid`) is recovered by one `/session` refresh and retry. A missing token-file path is `400`, not CSRF.

Apply uses the API token file for bootstrap and reuses it for Access and certbot DNS-01. Steady-state Cloudflare mutations use OAuth only when the owner later connects OAuth (`resolveCloudflareBearer`). The OAuth callback is a GET bound to the starting browser and session by a callback-only cookie, state and PKCE; it needs no session cookie or CSRF header. See [API.md](API.md) and [CONFIGURATION.md](CONFIGURATION.md).

The program holds no domain of its own; every name comes from the owner.
