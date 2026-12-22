# Redgres UI worklog

Compact record of the 2026 terminal-theme UI work. Future UI agents/skills: read this before changing the shell/login so you reuse the established visual language and can find screenshot evidence.

## Screenshots

All capture screenshots live in `web/screenshots/` (Playwright, mocked `/api/v1/*` routes, deviceScaleFactor 2). Naming: `<surface>-<state>-<theme>.png`. Regenerate with a throwaway script, then delete it.

| Surface | Files |
|---|---|
| Login | `login-desktop-light/dark.png`, `login-mobile-light/dark.png` |
| Shell | `shell-desktop-overview-light/dark.png`, `shell-desktop-databases.png`, `shell-mobile-overview.png`, `shell-sidebar-light.png` |
| Domain & Network | `domain-wizard-light/mobile.png`, `domain-configured-light/dark.png` |
| Databases | `databases-detail-light.png`, `databases-rows-light/dark.png` |

## Visual language (2026 terminal theme)

- **Terminal-green accent** for primary actions and focus: light `#1a7f37`, dark `#3fb950` (`--accent*` in `web/src/styles/tokens.css`).
- **Dual-engine identity**: PostgreSQL blue (`--postgres`), Redis red (`--redis`) — service context via labels/titles only. **No colored left rails anywhere** (sidebar, search results, ledgers, status/endpoint cards, page headers, detail panels): active rows use a neutral ring (`inset 0 0 0 1px var(--line-strong)` + `--surface-hover`). Do not re-add `inset 3px 0 0` lines.
- **Monospace** (`--font-mono`) for identifiers, data, labels, inputs, and action buttons.
- **Panels**: `.panel` (surface card + mono uppercase header), `.panel-sub` (inset sub-card).
- **Login**: terminal-window card (title-bar dots, mono form, green button) + block-grid canvas that bumps near the cursor (rAF, disabled under reduced motion). Logo links to `/`.
- **Light/dark**: `data-theme` on `<html>`, `useTheme` hook, FOUC-prevention script in `web/public/assets/theme-boot.<hash>.js` (an inline script would be blocked by the Content-Security-Policy).
- **Version in footer**: GET `/api/v1/session` returns `version` (default `dev`, overridable via `-ldflags "-X github.com/SSujitX/redgres/internal/buildinfo.Version=…"`); the sidebar footer renders it as a pill next to "Redgres".
- No gradients/glassmorphism/glow cards; quiet ledger surfaces; danger styling only for destructive.

## Changed in this pass

- Sidebar System group: always-visible **Expert tools** page (Open + Reveal login and master password). Installer generates a master-password file and official `MASTER_PASSWORD_HOOK`. Finish box shows TTY-only pgAdmin login + master.

- Domain & Network: compact secret-safe apply/access/TLS/confirm activity log (GET `/domain` `activity`, poll while in flight). TLS failures render only an allow-listed reason and optional retry time; a prepared Redis certificate is not mislabeled as applied TLS. Status facts use denser responsive columns; TLS/close-bootstrap actions share available width. Disconnect stays in a separate **Remove this domain** danger zone and exposes a retryable pending-cleanup state. Tokens, emails, hostnames, and raw errors are dropped client-side.

- System **Expert tools** section: always shows both cards with Ready / Waiting for Domain. Open via POST launch; Reveal when `expert_tools.pgadmin_login`. Overview tool card uses the same Open buttons (no raw hrefs). Wider card padding, 44px buttons with 16px gaps, header Refresh in a row. Recent tool activity uses compact GET `/audit?limit=8` (client filter to tool actions; 8s poll while visible; no request IDs/secrets).

- Domain wizard: API token vs OAuth chosen once; API-token apply never shows OAuth paste. Status copy says the installer enables the Ubuntu connector and apply starts it. TLS retry copy says the same API token is reused.

- `web/src/styles/tokens.css` — accent palette, dark theme, typography, radii, elevation, motion.
- `web/src/styles/globals.css` — typography, buttons, `.panel`, databases page.
- `web/src/styles/shell.css` — sidebar/topbar/cards, nav section gaps (no left service lines on nav), domain page.
- `web/src/styles/login.css` — terminal login.
- `web/src/hooks/useTheme.ts`, `web/src/components/ThemeToggle.tsx`, `web/src/components/icons.tsx` — theme system + sun/moon icons.
- `web/index.html` — loads the theme boot script; theme-color meta.
- `web/src/features/auth/LoginPage.tsx` — terminal login (logo→home, block-grid bump).
- `web/src/features/domain/DomainNetworkPage.tsx` — panelized wizard, button classes, rounded terminal inputs.
- `web/src/features/postgres/DatabasesPage.tsx` — detail panel card, facts grid, rows sub-panel.
- `web/src/components/shell/AppShell.tsx` — theme toggle in topbar, logo→home button, footer version pill.
- `internal/buildinfo` — build-time release version, exposed on `/api/v1/session` (`auth_routes.go` + test).

## Known browser-harness limitation

- e2e: 2 in `e2e/domain-wizard.spec.ts` remain backend-dependent at `:8790`; component/API contract coverage is retained, but this is not live Access/TLS evidence.
