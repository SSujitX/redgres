# Documentation index

Do not preload this file. Agents and humans route from [AGENTS.md](../AGENTS.md). Setup: [README.md](../README.md). Public site: [site/](../site/) → https://redgres.com/ (not this `docs/` tree).

## Canonical owners

Listed in the routes of `AGENTS.md`. Status matrix: [TRACEABILITY.md](TRACEABILITY.md). ADRs: [decisions/](decisions/).

## Operator extras (not always-loaded)

- [TROUBLESHOOTING.md](TROUBLESHOOTING.md) — the console does not open: what to look at on the server, a lost password
- [OPERATIONS.md](OPERATIONS.md) — what to do on the server: disk full, update, rollback, extensions, incidents
- [GLOSSARY.md](GLOSSARY.md)
- [RISK_REGISTER.md](RISK_REGISTER.md)
- [UI_WORKLOG.md](UI_WORKLOG.md) — see a page with realistic data
- [CLOUDFLARED.md](CLOUDFLARED.md) — cloudflared systemd (`LoadCredential` + ingress)
- [agents/OPS-009-LIVE-ACCEPTANCE.md](agents/OPS-009-LIVE-ACCEPTANCE.md) — live domain gates G1–G9

## Status labels

- **Verified current**: inspected in a named source repository and pinned baseline.
- **Target**: approved design, not necessarily implemented.
- **Provisional**: must be checked against the live VPS/provider state.
- **Gate**: objective evidence required before progression.
