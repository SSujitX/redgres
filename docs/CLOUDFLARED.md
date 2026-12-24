# Cloudflare Tunnel (cloudflared) wiring for Redgres

The installer and every update install the `cloudflared` package of Cloudflare and the units of Redgres. Apply in the console writes the token of the tunnel, and `cloudflared-redgres.path` starts the connector. What was tried with a real Cloudflare account is in [TRACEABILITY.md](TRACEABILITY.md).

Primary Cloudflare references:

- [Create a tunnel (API)](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/get-started/create-remote-tunnel-api/) — `config_src: "cloudflare"`, then `PUT …/cfd_tunnel/{id}/configurations` ingress, then DNS CNAME to `<tunnel-id>.cfargotunnel.com`
- [Downloads / Linux packages](https://developers.cloudflare.com/cloudflare-one/networks/connectors/cloudflare-tunnel/downloads/) and [pkg.cloudflare.com](https://pkg.cloudflare.com/)
- Prefer `TUNNEL_TOKEN` env over `--token` on argv (avoids process-list exposure; Wrangler/tunnel guidance)

## What Redgres does on apply

`POST /api/v1/domain/apply` (after a per-zone API token is stored):

1. Creates a **remotely managed** tunnel (`config_src=cloudflare`).
2. Sets tunnel **ingress**: `hostname` → `http://127.0.0.1:<port>` where `<port>` comes from `REDGRES_ADDRESS` (always loopback origin on this host), plus the pgAdmin and RedisInsight tool gates.
3. Creates the proxied DNS CNAMEs to `<tunnel-id>.cfargotunnel.com`, with the comment `Managed by Redgres (tunnel <tunnel-id>)`. Keep the comment: a later install uses it to recognise leftovers.
4. Creates a deny-by-default Access app named `Redgres: <hostname>` for each of these hostnames (you still must add an allow policy).
5. Writes the one-time connector token to `REDGRES_TUNNEL_TOKEN_FILE` (mode `0600`, never returned by the API).

Without `cloudflared` running with that token, the public hostname will not reach Redgres.

## Setup by hand

Only for a server where the installer did not do it, or to check what it did. Run as root. Paths below match production defaults; if you change `REDGRES_TUNNEL_TOKEN_FILE`, edit the unit `LoadCredential=` and path unit paths to match.

### 1. Paths and Redgres env

```bash
install -d -m 0700 -o redgres -g redgres /var/lib/redgres/secrets
```

Ensure Redgres is configured (example):

```bash
# REDGRES_ADDRESS=127.0.0.1:8790
# REDGRES_CLOUDFLARE_TOKEN_FILE=/var/lib/redgres/secrets/cloudflare-api-token
# REDGRES_TUNNEL_TOKEN_FILE=/var/lib/redgres/secrets/cloudflared-tunnel-token
```

Canonical bind must already answer on loopback before the tunnel is useful:

```bash
curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8790/api/v1/healthz
```

### 2. Install cloudflared

On Ubuntu and Debian the source is the **`any` suite** on [pkg.cloudflare.com](https://pkg.cloudflare.com/) (the same for every supported Ubuntu and Debian). On AlmaLinux the source is `https://pkg.cloudflare.com/cloudflared/rpm`; the installer writes it to `/etc/yum.repos.d/cloudflared.repo`.

```bash
mkdir -p --mode=0755 /usr/share/keyrings
curl -fsSL https://pkg.cloudflare.com/cloudflare-main.gpg | tee /usr/share/keyrings/cloudflare-main.gpg >/dev/null
echo 'deb [signed-by=/usr/share/keyrings/cloudflare-main.gpg] https://pkg.cloudflare.com/cloudflared any main' \
  | tee /etc/apt/sources.list.d/cloudflared.list
apt-get update && apt-get install -y cloudflared
command -v cloudflared
cloudflared --version
```

The package does not create a `cloudflared.service`; `cloudflared service install` does, for a tunnel of your own. Redgres never stops that one: both connectors can run side by side. Do not run `cloudflared service install` for the Redgres tunnel, because it puts the token on the command line.

### 3. Install Redgres unit helpers from this repo

From a checked-out release tree on the server:

```bash
install -d -m 0755 /usr/libexec/redgres
install -m 0755 deploy/systemd/cloudflared-run.sh /usr/libexec/redgres/cloudflared-run.sh
install -m 0644 deploy/systemd/cloudflared-redgres.service /etc/systemd/system/cloudflared-redgres.service
install -m 0644 deploy/systemd/cloudflared-redgres-restart.service /etc/systemd/system/cloudflared-redgres-restart.service
install -m 0644 deploy/systemd/cloudflared-redgres.path /etc/systemd/system/cloudflared-redgres.path
systemctl daemon-reload
```

How the connector gets the token:

1. Apply writes the plaintext connector token to `/var/lib/redgres/secrets/cloudflared-tunnel-token` (`0600` via `securefile`). The token **does** live on disk by design; the parent directory is `0700` and belongs to the app user `redgres`.
2. `cloudflared-redgres.service` uses `LoadCredential=TUNNEL_TOKEN:<that path>` (systemd copies into `$CREDENTIALS_DIRECTORY/TUNNEL_TOKEN`).
3. `cloudflared-run.sh` exports `TUNNEL_TOKEN` and execs `cloudflared tunnel --no-autoupdate run` — **no `--token` on argv** (avoids process-list exposure). “Never on argv” does **not** mean the token exists only inside systemd.
4. `cloudflared-redgres.service` has `ConditionPathExists` on the token file and is enabled so boot starts the connector when the file already exists.
5. The connector does not run as root. The app user controls the token file, so the unit uses `DynamicUser=yes`: a throwaway account without capabilities that cannot read `/etc/redgres`, `/var/lib/redgres`, or the original token file, only its own systemd copy. `/usr/libexec/redgres` must therefore be mode `0755`. An update installs this unit on existing hosts and restarts a running connector once, which interrupts the tunnel for a few seconds.
6. `cloudflared-redgres.path` uses **PathChanged only** (not PathExists). PathExists + the oneshot restart retriggers in a loop once the file exists (register/unregister, Error 1033). PathChanged restarts only when apply rewrites the token. systemd can give a path unit up; `redgres-logs-tidy.service` starts it again every hour.

### 4. Enable connector + path watcher

```bash
systemctl enable cloudflared-redgres.service
systemctl enable --now cloudflared-redgres.path
```

Order relative to Domain apply:

1. Paste API token + run apply in the UI/API (creates tunnel, ingress, DNS, Access app, token file).
2. Enable+start the connector if the token file already exists; later token rewrites restart it via the path unit:

```bash
systemctl start cloudflared-redgres.service
systemctl status cloudflared-redgres.service --no-pager
journalctl -u cloudflared-redgres.service -n 50 --no-pager
```

### 5. Verify

```bash
# Tunnel should show healthy / connections in Zero Trust → Networks → Tunnels
# Public hostname (Access may still deny until you add an allow policy):
curl -sS -o /dev/null -w '%{http_code}\n' https://redgres.example.com/
```

Expect Access challenge / deny until a policy exists — that still proves the tunnel hop works if Cloudflare returns Access HTML rather than a tunnel error.

### 6. Access policy (required for browser login)

Apply creates an Access **application** only (deny by default). On Domain & Network, use **Allow these people** and then **Close the setup address** (`POST /api/v1/domain/access-policy`, `POST /api/v1/domain/confirm-reachable`) before treating the domain as steady-state. Bootstrap `:8989` stays open until confirm succeeds (or the hard-cap TTL fires).

### 7. Firewall

- cloudflared needs **outbound** reachability to Cloudflare: `cloudflared-run.sh` pins `--protocol http2`, because QUIC was unstable on the tested server. HTTP/2 uses outbound **TCP 7844**, and the installer and API calls use **TCP 443**. Strict egress must allow both; UDP 7844 (QUIC) is not used.
- It does **not** need a public inbound UI port.
- Keep Redgres canonical bind on `127.0.0.1:8790` (or your configured loopback). Do not open `:8790` publicly.

## Disconnect

`DELETE /api/v1/domain` deletes Cloudflare resources Redgres created and removes the tunnel token file. Resources you already deleted in the dashboard count as removed. PathChanged treats that delete as a change, so the oneshot restarts the connector; `ConditionPathExists` then fails and the unit stays inactive. Explicit stop is still safe:

```bash
systemctl stop cloudflared-redgres.service
```

The console hostname and the expert tool links stop working. Reach the console through SSH instead, from any computer that can sign in to the server:

```bash
ssh -L 8790:127.0.0.1:8790 root@your-server
```

Then open `http://127.0.0.1:8790`. This also works when the tunnel or Access is misconfigured. Use Chrome, Edge, or Firefox: Safari does not send the secure session cookie over plain HTTP.

## Security rules

- Never put the tunnel token in unit `Environment=`, shell history, or long-lived `cloudflared … --token …` commands.
- Never commit token files. Protect `/var/lib/redgres/secrets` (`0700`) and the token file (`0600`).
- Do not share one Cloudflare OAuth app / API token across unrelated customer domains; each install uses its own per-zone token.
