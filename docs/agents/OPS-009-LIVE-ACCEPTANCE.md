# OPS-009 live acceptance runbook

**Purpose:** Operator-executed evidence gate for OPS-009 Complete. Code is validated with fakes in CI; this runbook proves the critical path against **real** Cloudflare, certbot, cloudflared, and UFW on **one throwaway host** and **one dedicated test zone**.

**Authority:** PRD OPS-009, [DOMAIN_AND_NETWORK.md](../DOMAIN_AND_NETWORK.md), [CLOUDFLARED.md](../CLOUDFLARED.md), [CONFIGURATION.md](../CONFIGURATION.md), [ADR-013](../decisions/ADR-013-confirm-reachable-attestation.md), [ADR-024](../decisions/ADR-024-setup-address-until-the-domain-works.md).

**Agents must not** run this runbook against production DNS, real customer zones, or commit secrets. **You** execute; agents update code/docs from failures you report.

---

## Before you start

### Baseline

Record in every evidence file:

```text
baseline_commit: <git rev-parse HEAD>
run_date: YYYY-MM-DD
system: <PRETTY_NAME of /etc/os-release>
zone: <test-zone.example.com>   # dedicated test zone, not production
```

### Throwaway environment

| Item | Requirement |
|---|---|
| VM | a system of [COMPATIBILITY.md](../COMPATIBILITY.md#operating-systems), public IPv4, sudo. The commands below are those of Ubuntu |
| Zone | Cloudflare-managed test zone; you can delete all wizard-created resources |
| Redgres | Built from baseline commit; `REDGRES_ENVIRONMENT=production` paths under `/var/lib/redgres` |
| Setup address | `REDGRES_BOOTSTRAP_ADDRESS=0.0.0.0:8989`; `REDGRES_BOOTSTRAP_ALLOW_FROM` your IP; no `REDGRES_BOOTSTRAP_TTL`; UFW allow `8989/tcp` from your IP only |
| Loopback app | `REDGRES_ADDRESS=127.0.0.1:8790`, `curl http://127.0.0.1:8790/api/v1/healthz` → 200 |

### Secrets layout (production paths)

```bash
# /var/lib/redgres/secrets is redgres:redgres 0700, made by the installer
# Files created by wizard/API only — never paste into Git
# cloudflare-api-token, cloudflared-tunnel-token, cloudflare-oauth-*.json, certbot-dns.ini
```

### API token permissions (Cloudflare dashboard)

UI checklist uses legacy labels; live test **records actual dashboard names**:

- Account · **Cloudflare Tunnel · Edit** (dashboard may say **Cloudflare One Connectors**)
- Account · **Access: Apps and Policies · Edit**
- Zone · **Zone · Read**
- Zone · **DNS · Edit**

---

## Execution order (required)

Run gates in this order on the **Cloudflare API token path**. OAuth callback uses `https://console.<zone>/api/v1/domain/oauth/callback` — **cloudflared (G3) must work before OAuth connect (G4)**.

| Step | Gate | Notes |
|---|---|---|
| 1 | G1 | Apply + Access allow; **keep** deployment |
| 2 | G2 | Scope pin only (documentation) |
| 3 | G3 | cloudflared + console through Access. Do the setup of G6 before: the sign-in here closes the setup address |
| 4 | G4 | OAuth connect (after G3) |
| 5 | G5 | certbot DNS-01 (Cloudflare path only) |
| 6 | G6 | Setup address closed, UFW rule gone |
| 7 | G10 | Renewal, a new token, and the outer door |
| 8 | G7 | Playwright (agents/CI) |
| 9 | G8 | Security sign-off |
| 10 | G9 | Disconnect teardown + TRACEABILITY Complete |

Full **G1 disconnect proof** is the last step, not during the journey.

---

## Gate G1 — Cloudflare apply + Access allow

**Proves:** DiscoverZone → tunnel → ingress → DNS → Access app → allow policy.

### Steps (Cloudflare API token path)

1. Sign in on the setup address `http://<server-ip>:8989` (UFW-restricted).
2. Domain & Network → Cloudflare API → paste token → Apply with:
   - `zone`: test zone
   - `origin_ip`: server public IPv4 (or IPv6 for AAAA-only test — run twice if testing both)
   - `hostnames`: `console.<zone>`, `db.<zone>`, `redis.<zone>`
3. Add the email → **Allow these people**.
4. **Do not** close the setup address yet, neither by hand nor with a sign-in at `https://console.<zone>`. **Do not** disconnect yet.
5. Cloudflare dashboard: confirm tunnel, proxied console CNAME, grey-cloud db/redis **A or AAAA** (one type per origin IP), Access app (deny default + allow policy).

### Pass criteria

- Apply returns 200, `bootstrap_still_open: true`, `access: deny_by_default` then allow.
- GET `/domain` → `configured: true`, `access: allow`.

### Evidence

- `G1-apply-response-redacted.txt`
- `G1-dashboard-records-redacted.png` (optional)

### On failure

Report HTTP status + `request_id` + Cloudflare error code (never token). Agent loop fixes code; re-run G1.

---

## Gate G2 — OAuth scope pin (documentation)

**Proves:** Code scope strings still match Cloudflare’s OAuth scope catalog.

### Steps

1. Open Cloudflare OAuth app creation UI and/or [OAuth scopes documentation](https://developers.cloudflare.com/fundamentals/api/how-to/create-via-api/#fetch-oauth-scopes).
2. Compare each string in `internal/cloudflare/oauth.go` (`RequiredOAuthScopes`) to the dashboard picker labels.
3. Record mapping in evidence (code scope → dashboard label).

Expected scopes:

- `zone.read`, `dns.write`, `ssl-and-certificates.write`, `user-details.read`, `offline_access`
- `access:apps_and_policies:edit`, `cloudflare_one.connectors:edit`

Do **not** use `/user/tokens/verify` for this step — that endpoint is for API tokens, not OAuth scope pinning.

### Pass criteria

- Every required scope is selectable on a new OAuth app; mismatches filed as code/doc bugs before G4.

### Evidence

- `G2-scopes-mapping.txt`

---

## Gate G3 — cloudflared + console through Access

**Proves:** Public hostname reaches loopback Redgres through tunnel + Access (not API reflection alone). **Required before G4** (OAuth redirect URI is the tunneled console hostname).

Follow [CLOUDFLARED.md](../CLOUDFLARED.md):

1. Install `cloudflared` package; enable `cloudflared-redgres.service` + path unit.
2. Token file populated from apply (`REDGRES_TUNNEL_TOKEN_FILE`).
3. `systemctl status cloudflared-redgres` active.
4. Browser: open `https://console.<zone>` → Cloudflare Access → Redgres login.
5. Optional on server: `curl -sS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8790/api/v1/healthz` (loopback only).

### Pass criteria

- Browser reaches Redgres UI after Access allow.
- Tunnel connector healthy in Cloudflare Zero Trust dashboard.

### Evidence

- `G3-cloudflared-status.txt`
- `G3-console-login-redacted.png` (no cookies/tokens visible)

---

## Gate G4 — OAuth connect (live)

**Proves:** authorize → callback → token exchange → steady-state bearer; API token removed.

**Prerequisite:** G3 passed (console hostname reachable through tunnel + Access).

### Steps

1. Open the wizard from `https://console.<zone>`. The setup address is closed since G3.
2. Create Cloudflare OAuth app; redirect URI: `https://console.<zone>/api/v1/domain/oauth/callback`
3. UI step 4 → paste client ID/secret → **Connect Cloudflare** (or API `oauth-client`, `oauth/start`, browser authorize, callback).
4. Verify: API token file removed; OAuth token file exists mode 0600; GET `/domain` → `credential: oauth`.
5. Optional negative: an OAuth flow expires after 10m, and a restart ends it (stale callback → `/?oauth=failed`).

### Pass criteria

- Callback 302 to wizard; no secrets in response/audit.

### Evidence

- `G4-oauth-connect-redacted.txt` (status codes only)

---

## Gate G5 — certbot DNS-01 (real, Cloudflare path only)

**Proves:** `POST /api/v1/domain/tls/issue` invokes real certbot for db + redis hostnames.

**Not available** for `dns_provider: manual` (API returns `409`).

### Prerequisites

- G4 complete (OAuth steady-state recommended).
- `REDGRES_CERTBOT_BIN=certbot` (or full path)
- `REDGRES_CERTBOT_DNS_TOKEN_FILE` → certbot-dns-cloudflare ini (0600, not in Git)
- Grey-cloud db/redis DNS resolves to origin

### Steps

1. UI **Issue TLS certificates** or `POST /api/v1/domain/tls/issue`.
2. On host: `sudo certbot certificates` — certs for `db.<zone>` and `redis.<zone>`.

### Pass criteria

- API `202`, then GET `/domain` → `tls.db` / `tls.redis` `issued`.
- Valid Let's Encrypt chain (not fake/test PEM).

### Evidence

- `G5-certbot-certificates-redacted.txt` (names + expiry only)

---

## Gate G6 — The setup address closes

**Proves:** the sign-in over the domain closes port 8989 by itself, and the root path unit removes every rule for it.

### Setup (before the sign-in of G3)

- The setup address answers your IP, more than 30 minutes after the service started and after one `systemctl restart redgres`; UFW rule allowing `8989/tcp` from your IP.
- Installer-written `REDGRES_BOOTSTRAP_UFW_REMOVE_CMD=/usr/libexec/redgres/bootstrap-ufw-remove.sh`; `systemctl is-active redgres-bootstrap-ufw-remove.path` prints `active`.
- Add an unrelated rule for `18989/tcp` to prove other ports are left alone.

### Steps

1. Sign in at `https://console.<zone>` (G3, step 4). Close nothing by hand.
2. **Domain & Network** there says that the setup address is closed, and GET `/domain` answers `bootstrap_still_open: false`.
3. The way by hand, on another run or when step 2 fails: **Close the setup address** (type the hostname). API response: `bootstrap_closed: true`, `bootstrap_ufw_attempted: true`, `bootstrap_ufw_removed: true` (when helper succeeds).
4. `sudo ufw status numbered` — no `8989` rule (IPv4 or IPv6); the `18989` rule is still there. Neither `/var/lib/redgres/bootstrap-ufw-remove.requested` nor `.failed` exists.
5. `:8989` refused from internet, also after `systemctl restart redgres`; loopback app still on 8790.

### Evidence

- `G6-domain-status-redacted.txt` (GET `/domain` after the sign-in; the response of the way by hand, if you used it)
- `G6-ufw-status-after.txt`

---

## Gate G10 — Looked after: renewal, a new token, the outer door

**Proves:** what only a real domain can show of the look after the domain ([DOMAIN_AND_NETWORK.md](../DOMAIN_AND_NETWORK.md), "Once the domain is connected"). Runs after G6 and before G9. Each step ends on **Domain & Network** with **Refresh**, and with GET `/domain/health` in the evidence.

### Steps

1. **The date.** The databases say "Certificate valid until" and the same day that `openssl s_client -starttls postgres -connect db.<zone>:5432 </dev/null 2>/dev/null | openssl x509 -noout -enddate` shows. Repeat with port 6432.
2. **Get it again.** `sudo systemctl start redgres-tls-issue.service`, then `cat /var/lib/redgres-tls/renewal.result`. It must not ask Let's Encrypt, because the certificate is young: `/var/log/letsencrypt` gets no new file.
3. **A copy that failed.** Stop PgBouncer, run `sudo certbot renew --force-renewal --cert-name db.<zone>` once (it counts at Let's Encrypt), start PgBouncer again. The page says which service still has the old certificate. Within the hour the timer puts the new one in place, and the message goes.
4. **A new token.** Make a second token with the four rights. **Replace the token**, with a wrong owner password first (refused), with a token of another zone (refused, and the old one still works), with the right one. The trial takes some minutes and must end with "The new token works". `sudo ls -l /var/lib/redgres-tls/certbot-dns.ini` is new, `root`, 0600.
5. **A token that ends.** Delete the token at Cloudflare that Redgres uses now. **Refresh** says "Cloudflare does not take the token any more". Store a new one: the message goes.
6. **A right too few.** Take "Account · Access: Apps and Policies · Edit" from the token, **Refresh**: the page names this right. Give it back.
7. **The outer door.** `sudo journalctl -u redgres` shows nothing about the door, and GET `/domain/health` says `door.state: closed`. Delete the Access application of the console at Cloudflare. After **Refresh** the page says "Everybody can reach the sign-in page". A private window shows the sign-in page of Redgres without the one of Cloudflare. Then disconnect the domain and connect it again.
8. **Zero Trust not set up.** With a second Cloudflare account that never opened Zero Trust: **Apply domain** must say that Zero Trust needs a team name first. Write down the status and the error code of Cloudflare if it says something else.

### Evidence

- `G10-health-redacted.txt` (one answer of GET `/domain/health` for each step)
- `G10-error-codes.txt` (status and code of Cloudflare for steps 5, 6 and 8)

---

## Gate G7 — Playwright wizard e2e

You run:

```bash
cd web && bun run test:e2e
```

`e2e/domain-wizard.spec.ts` has the Cloudflare path and the manual one, `DomainNetworkPage.test.tsx` the parts.

### Pass criteria

- E2E green on baseline commit (link CI run URL in evidence).

---

## Gate G8 — Independent security sign-off

1. Freeze immutable commit SHA after code fixes merged.
2. Run **security-review** on that SHA only.
3. Record in [ACCEPTANCE_CHECKLIST.md](../ACCEPTANCE_CHECKLIST.md) Security section.

### Evidence

- `G8-security-review.md`

---

## Gate G9 — Disconnect teardown + OPS-009 Complete

**Proves:** API disconnect deletes Cloudflare resources created by apply.

1. UI → **Disconnect domain** (hostname confirmation) or `DELETE /api/v1/domain`.
2. Dashboard: tunnel, DNS records, Access app/policy **gone**.
3. Stop/disable cloudflared; revoke OAuth in dashboard; remove secret files (see Teardown).
4. When the evidence of G1–G8 and G10 exists, append [TRACEABILITY.md](../TRACEABILITY.md) block marking OPS-009 Complete (or stay Partial with explicit remaining deferrals).

### Evidence

- `G9-teardown-empty-zone-redacted.txt`

---

## Manual DNS path (alternate to G1 apply)

1. Apply with `dns_provider: manual` (UI toggle or API).
2. Follow returned `instructions`; create records + Access manually in dashboard.
3. **Verify public DNS** → **Access configured manually** → G3 → G6 (skip **G4 OAuth** if no Cloudflare API path needed; skip **G5 certbot** — TLS issue returns `409` for manual mode).
4. Teardown: `DELETE /domain` clears SQLite state only; **manually delete** DNS/tunnel/Access records you created outside Redgres.

Evidence: `G1-manual-instructions.txt`, `G1-manual-verify-results.txt`.

---

## Teardown (always)

After acceptance or abort:

1. Run **G9** disconnect if Cloudflare apply path was used.
2. Revoke OAuth tokens in Cloudflare dashboard.
3. Delete OAuth/API token files on host.
4. Stop/disable cloudflared unit.
5. Remove test certs if desired: `certbot delete` (operator choice).
6. Destroy VM or snapshot for audit.

---

## Agent loop when a gate fails

1. Operator captures **request_id**, HTTP status, redacted body, Cloudflare error code.
2. Parent agent: `redgres-planner` → bounded fix packet → `go test` / `bun test` → `redgres-security-reviewer`.
3. No production/DNS changes by agents.
4. Operator re-runs failed gate only.
5. Repeat until G1–G8 and G10 pass; then G9 + TRACEABILITY.

Multi-agent roles: [AGENTS.md](../../AGENTS.md) and `.cursor/rules/50-multi-agent-orchestration.mdc`.
