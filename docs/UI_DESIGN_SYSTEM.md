# Redgres UI design system

Status: target. This is the visual and responsive implementation contract for the Redgres web application. It complements [UX.md](UX.md), the functional requirements in [PRD.md](PRD.md), and the security boundaries in [SECURITY.md](SECURITY.md).

## 1. Product and design thesis

Redgres is an operator console for one PostgreSQL cluster and one Redis instance. Its user is the technical owner, who visits to answer one of three questions: is everything reachable, where is the connection string, what changed. Then they leave.

**The idea: the mark is the map.** The Redgres mark is a hub with wires to its nodes, and that is what the product is. Overview draws the same graph from live checks: one hub, one wire per dependency, and a wire breaks when its check fails. Sign-in shows the graph without state. This is the single expressive element. Everything around it is quiet: white paper, ink text, hairlines, and room.

What makes a screen feel generated is banned here:

- a box around every fact, boxes inside boxes, and equal weight for unequal things;
- monospace as a costume. Mono is only for text a person would copy or type: names, URLs, commands, IDs;
- small uppercase labels, eyebrow text, and headings that repeat the navigation;
- borrowed color with no meaning, gradients, glass, glow, colored shadows, decorative icons and illustrations, fake windows;
- copy that explains the interface or the implementation instead of helping the owner decide;
- motion that delays someone who does this every day.

## 2. Visual foundation

Tokens live in `web/src/styles/tokens.css`; feature code never uses raw color values. Style files load in this order: tokens, `components.css`, shell, one file per page. A page file styles only its own classes.

### Color

| Token | Light | Purpose |
|---|---:|---|
| `surface` | `#FFFFFF` | The workspace |
| `canvas` | `#F7F8FA` | Sidebar and the rare quiet block |
| `ink` / `ink-soft` / `muted` | `#17202A` / `#3A4653` / `#5A6673` | Text, from the wordmark |
| `line` / `line-strong` | `#E6EAEE` / `#D0D7DE` | Hairlines / control borders |
| `accent` | ink | Primary buttons. Ink, so that no engine or status color ever means "click me" |
| `postgres`, `redis` | `#2B6693`, `#C92E22` | Engine identity only: the engine marks and the active navigation icon |
| `success`, `warning`, `danger` | with `-mark` and `-soft` variants | State. `-soft` is the background of a message |
| `focus` | `#2F6FED` | Keyboard focus only |

Every text pair passes WCAG 2.2 AA in both themes. State is never color alone: reachable is a dot, a failure is a diamond, not set up is a ring, each next to a word. Redis red is identity; a failure is `danger`.

Inputs and controls keep a light resting border (`line-strong`, under 3:1) on purpose: the label, the fill and the 2px focus ring identify the field, and a heavier border on every field would make forms loud. When the system asks for more contrast (`prefers-contrast: more`), `line-strong` rises to at least 3:1 in both themes.

### Typography

- **Red Hat Display** for page titles and section headings, 600–650 weight, slightly tight.
- **Red Hat Text** for everything else. Base 14.5px on 1.55 line height, 13px in tables, 12px only for metadata.
- **Red Hat Mono** for identifiers, URLs and commands (`.identifier`, `code`).
- Numbers that are compared use tabular figures. Sentence case everywhere.

The fonts are bundled (OFL-1.1, Latin subset, 83 KB); the Content-Security-Policy allows no other origin.

### Shape, depth, space

- 4px grid. 40px page gutters on desktop, 28px on tablet, 16px on phones. Sections are separated by space first, a hairline second, a box last.
- Radius: 8px controls, 12px surfaces, 16px dialogs.
- Only things that float (menus, dialogs, tooltips) have a shadow.
- Controls are 36px high for a mouse and 44px for touch (`--control`).
- Icons: Phosphor, regular weight, solid for the current page (`Icon`). PostgreSQL and Redis use their own marks (`EngineMark`). An icon without visible text needs an accessible name and a `title`.

### Shared components

| Class or component | Use |
|---|---|
| `.primary-button` | At most one per view: the thing most people came to do |
| `.text-button` | Every other action. Add `.quiet-button` inside dense rows |
| `.danger-button` | Solid only in the confirming dialog. Inside `.danger-zone` it is an outline |
| `.icon-button` | Icon-only, with accessible name and `title` |
| `.form-warning`, `.form-error` | A message with a consequence. Not for hints; hints are `.muted-copy` |
| `.status-ok`, `.status-unavailable`, `.not-connected` | State in words with its mark |
| `.data-table` in `.table-wrap` | Any table. Hairlines, sticky header, its own horizontal scroll |
| `.fact-list` | Label above value. Group by question, most needed first; no boxes per fact |
| `ActionText`, `OutcomeText`, `WhenStamp`, `RecordedText` | Audit data in words. Times are UTC and say so; the stored value stays in `title` |
| `.field-stack`, `.search-dialog` | Forms and dialogs; a dialog is a bottom sheet under 600px |

## 3. Authenticated application shell

- **Sidebar**, 248px on `canvas`: wordmark, navigation, then health and version. Overview stands alone; the PostgreSQL and Redis groups carry their mark; the pages about the server follow after a gap. The set of pages never changes while navigating, so nothing jumps. "Create database" is an action: it appears as a plus on the Databases row while a PostgreSQL page is open.
- **Rail**, 68px between 768 and 1023px: icons with a label on hover and focus.
- **Drawer** under 768px, opened from the top bar. It traps focus, closes on selection and Escape, and restores focus.
- **Top bar**, 60px, white; a rule appears only when content scrolls under it. Context on the left; search, help, theme and the owner menu on the right. On phones search becomes an icon and Help moves to the drawer.
- Health in the sidebar (or the top bar when there is no sidebar) comes from the shell-owned status request. No shell surface shows hostnames, URLs or DSNs.
- Page actions belong in the page header, never in the top bar.

### Global search / command palette

- Open from the topbar, `/`, or `Ctrl/Cmd+K`; do not steal `/` while typing in a field/editor.
- Search is authenticated, bounded, cancellable, and grouped into PostgreSQL databases, Redis ACL users, navigation, documentation, and safe read-only actions.
- Results show an explicit service marker and human-readable type. Identically named PostgreSQL/Redis resources must remain distinguishable.
- Search never indexes or displays passwords, complete credential URLs, secret files, session/CSRF tokens, admin connection values, raw audit metadata, or hidden/protected resources the owner cannot manage.
- Destructive actions do not execute from search. Search may navigate to their dedicated guarded surface.
- Empty, loading, degraded-service, too-short-query, and no-result states provide a useful next action. Keyboard and screen-reader behavior are first-class.
- On narrow screens the search surface is full-screen below the safe-area inset. On desktop it is a centered palette no wider than 720px.

## 4. Responsive behavior

Breakpoints describe behavior, not device brands:

| Range | Shell | Content behavior |
|---|---|---|
| 320–479px | mobile topbar + navigation drawer | One column; full-width sheets; 16px gutters; primary action may become a labeled icon or full-width button |
| 480–767px | mobile topbar + navigation drawer | One column; related fields may form two columns only when labels/values remain readable |
| 768–1023px | 72px icon rail + topbar | Master list and detail usually switch views rather than squeeze side-by-side |
| 1024–1439px | 248px sidebar + topbar | List/detail split allowed; page gutters 24–32px |
| 1440px and above | 264px sidebar + topbar | Content uses available width up to a sensible reading/data maximum; avoid giant empty margins around tables |

Required responsive invariants:

- Core workflows function at 320 CSS px width and at 200% browser zoom.
- The viewport itself has no horizontal scrolling. Wide data grids own their bounded horizontal scroll, preserve row/header context, and offer a stacked detail view on small screens.
- Dialogs become bottom/full-screen sheets where necessary; destructive confirmation and credential tickets remain explicit and are not compressed into tiny cards.
- Safe-area insets are respected on mobile. Virtual keyboard appearance must not hide the focused control or primary action.
- Hover enhancements are optional; all information and actions work with touch, keyboard, and pointer.
- Loading skeletons preserve layout and do not animate under reduced motion. Content does not jump when the sidebar changes mode.

## 5. Sign-in and session surfaces

- From 1024px: the form on white at the left, the hub-and-engines drawing on `canvas` at the right, without any state. Below that, the form alone.
- One heading, one sentence, username, password with a show/hide control inside the field, and **Log in**. Messages appear above the fields they concern.
- No service health, database names, dependency failures, password hints, or account creation.
- After sign-in keep only a validated safe route. Session expiry clears sensitive state before the form appears and says why.

## 6. Content patterns

### Page header

One title, at most one sentence that helps the owner, at most one primary action on the right.

### Lists and inspectors

- From 1024px a list and its inspector sit side by side: a narrow list (260–320px) and a wide inspector. Selecting keeps the list and scroll position. Below 1024px the inspector replaces the list, with a way back.
- The inspector answers in the order people ask: how do I connect, what is in it, what are its settings, and last, separated, what can I destroy.
- Empty states say why the list is empty and offer the next action.
- On phones a row keeps its labels; a table never becomes a stack of unlabeled values.

### Forms and checklists

- Labels above fields, hints below, 6px and 10px apart. Dialog actions: confirm on the right, Cancel left of it; on phones both share the width.
- Command allow-lists use `.command-checklist`: labeled checkboxes in columns.
- While a request runs the button keeps its place and width, and focus stays where it was: use `aria-disabled`/`readOnly`, or restore focus when the request ends.

### Status and metrics

- Labeled facts, no charts from a single value.
- One dependency failing never blanks another.
- Never claim more than the server proved: unknown is not failed, and a query parameter is not a result.

### Stored and attacker-influenced text

Audit history (and any later surface that renders stored actor, target, action, outcome, request identifiers, or similar fields) replaces bidirectional and other format/control characters with U+FFFD at render time, then wraps the visible value in `unicode-bidi: isolate` with base `direction: ltr`. CSS isolation is defense in depth only: source bidi controls remain honored until replaced. See `web/src/text/displayText.ts` and the PLAT-003 audit-history UI entry in [TRACEABILITY.md](TRACEABILITY.md). Homoglyph detection is out of scope.

### Credentials and danger

- A credential ticket shows each value on one line with its copy control beside it. Copying is confirmed at that control, without repeating the value.
- Never toast a password or a complete connection URL.
- Destructive actions sit in a `.danger-zone` at the end of the page, each with one line about what is lost.

## 7. Motion

Motion explains where something came from or confirms a press. It is never decoration.

| What | How |
|---|---|
| Press | scale 0.975, `--motion-fast` |
| Hover | color only, `--motion-fast`, only for a real pointer |
| Menu | fades and scales from its trigger, `--motion-base` |
| Dialog | fades and rises 6px, `--motion-base`; a sheet slides on phones |
| Drawer | slides, `--motion-drawer`, `--ease-drawer` |
| Wiring | draws once when Overview or sign-in opens, `--motion-draw` |
| Search, page changes, selection | none: they happen too often, many by keyboard |

Entrances use `@starting-style` with `--ease-out`; nothing uses ease-in, bounce, or ambient loops. All durations are tokens that become zero under `prefers-reduced-motion`. Credential reveal and destructive confirmation get no extra motion.

## 8. Implementation and review gate

Before a UI slice is accepted:

1. Map it to PRD requirements and use real Redgres terminology/content.
2. Use shared tokens and shell primitives; do not create page-local visual systems.
3. Capture and inspect at least 360×800, 768×1024, 1280×800, and 1600×1000, plus 200% zoom for a core workflow.
4. Verify keyboard order, visible focus, drawer/dialog focus behavior, screen-reader labels/announcements, touch targets, contrast, and reduced motion.
5. Test loading, empty, error, degraded dependency, long identifier, dense data, session expiry, and credential clearing states.
6. Run frontend unit/component tests, production build, and browser-level responsive checks from [TESTING.md](TESTING.md).

No screenshot is approval by itself. The implementation must satisfy functional, security, responsive, and accessibility tests.
