# Working on the UI

Where to look, and how to see a page with realistic data.

## Where the rules live

- [UI_DESIGN_SYSTEM.md](UI_DESIGN_SYSTEM.md): how the interface looks, moves and adapts.
- [UX.md](UX.md): what is where, and how each workflow behaves.
- [API.md](API.md): what the server answers.
- `web/src/styles/tokens.css`: every color, size and duration.

## How the style files load

`web/src/styles/globals.css` imports them in this order, and later files win:

1. `fonts.css`, `tokens.css`
2. `components.css`, `browse.css`, `data.css`: shared pieces
3. `shell.css`, `login.css`
4. one file per area: `overview.css`, `tools.css`, `postgres.css`, `redis.css`, `audit.css`, `system.css`, `settings.css`, `server.css`, `domain.css`, `logs.css`, `terminal.css`, `docs.css`, `api.css`
5. `forced-colors.css`: the high contrast colors of the system, last so that it wins

Put a rule in a shared file only if two pages need it.

## Look at a page with realistic data

- `web/e2e/e2e-fixtures.ts` answers the API calls of the signed-in console, so no server or database is needed. Its `shellPage` fixture opens the console on Overview.
- Its database and ACL user lists are empty. In your own spec, call `shellPage.route(...)` with fuller answers before you open the page. A later route wins over the fixture's.
- Use long names, a failed service and a truncated list, not only the good case.
- Take a picture with `page.screenshot()` and keep it out of the repository.
- The pictures in `README.md` and on the website come from one script: [web/e2e/screenshots](../web/e2e/screenshots/README.md). Run it after a visible change of a page that it shows.
- In `web/`, `npx playwright test e2e/shell.spec.ts` runs one file. It builds the application first and serves it on `127.0.0.1:8791`.

## What to check

- 360×800, 768×1024, 1280×800 and 1600×1000, in both themes.
- 320px width and 200% zoom: no page scrolls sideways.
- Keyboard only, and with reduced motion.

[TESTING.md](TESTING.md) lists the tests to run.
