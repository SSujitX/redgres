# Redgres UI design system

This page owns how the Redgres web application looks, moves and adapts to the screen. [UX.md](UX.md) owns what is where and how the workflows behave, [PRD.md](PRD.md) the requirements, and [SECURITY.md](SECURITY.md) the security boundaries.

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

Tokens live in `web/src/styles/tokens.css`; feature code never uses raw color values. `globals.css` loads the style files in this order: `fonts.css`, `tokens.css`, `components.css`, `browse.css` (lists of things to open), `data.css` (stored data), `shell.css`, then one file per page. A page file styles only its own classes.

### Color

| Token | Light | Dark | Purpose |
|---|---:|---:|---|
| `surface` | `#FFFFFF` | `#14181D` | The workspace |
| `canvas` | `#F7F8FA` | `#0F1215` | Sidebar and the rare quiet block |
| `surface-raised`, `-sunken`, `-hover`, `-active` | | | Floating things, wells, a row under the pointer, and a row that is chosen or pressed |
| `canvas-hover` | `#EFF2F5` | `#1B2026` | A row of the menu under the pointer |
| `ink` / `ink-soft` / `muted` | `#17202A` / `#3A4653` / `#5A6673` | `#EDF0F3` / `#C5CCD4` / `#97A2AE` | Text, from the wordmark |
| `line` / `line-strong` | `#E6EAEE` / `#D0D7DE` | `#252C34` / `#37414C` | Hairlines / control borders |
| `accent` | ink | ink | Primary buttons. Ink, so that no engine or status color ever means "click me" |
| `postgres`, `redis` | `#2B6693`, `#C92E22` | `#82B7DF`, `#F28178` | Engine identity only: the engine marks and the active navigation icon |
| `success`, `warning`, `danger` | `#13754C`, `#865400`, `#B3261E` | `#66CF9E`, `#ECB552`, `#F58A80` | State. `-soft` is the background of a message; `success-mark` and `warning-mark` color the marks |
| `focus` | `#2F6FED` | `#6D9BFF` | Keyboard focus only |
| `overlay-ink`, `overlay-strength` | `#17202A`, 28% | black, 55% | The page behind a dialog. The strip beside the scrollbar takes the same mix, so no light edge remains |
| `terminal-ground`, `terminal-0` … `terminal-15`, `terminal-selection`, `terminal-slider` | | | The terminal. The sixteen colors are the ones programs ask for by number, tuned per theme so that each reads on the ground. A terminal in the light theme is light |

Every text pair passes WCAG 2.2 AA in both themes. State is never color alone: reachable is a dot, a failure is a diamond, not set up is a ring, each next to a word. Redis red is identity; a failure is `danger`.

Inputs and controls keep a light resting border (`line-strong`, under 3:1) on purpose: the label, the fill and the 2px focus ring identify the field, and a heavier border on every field would make forms loud. When the system asks for more contrast (`prefers-contrast: more`), `line-strong` rises to at least 3:1 in both themes.

Checkboxes and radio buttons are drawn by one rule in `components.css`, 16px on the ground of the page. Often their line is all there is to see of them, so it has 3:1 in both themes. Chosen is ink with a mark in the ground color: a tick, a dash when only some of the rows are chosen, a dot. In high contrast the system draws them.

### Typography

- **Red Hat Display** for page titles and section headings, 600–650 weight, slightly tight.
- **Red Hat Text** for everything else. Base 14.5px, 13px in tables, 12px only for metadata. A page title is 26px, 24px on phones; the title of an opened database, key or ACL user is 20px; the sign-in title is 30px.
- Font sizes come from the `--text-*` tokens only. Set the line height with `--leading`, not `line-height`: it is rounded to whole pixels, so rows and rules stay sharp.
- **Red Hat Mono** for identifiers, URLs and commands (`.identifier`, `code`).
- Numbers that are compared use tabular figures. Sentence case everywhere.

The fonts are bundled (OFL-1.1, Latin subset, 83 KB); the Content-Security-Policy allows no other origin.

### Shape, depth, space

- 4px grid. 40px page gutters on desktop, 28px on tablet, 16px on phones. Sections are separated by space first, a hairline second, a box last.
- Radius: 6px for a part inside a control, 8px controls, 12px surfaces, 16px dialogs.
- Only things that float (menus, dialogs, tooltips) have a shadow.
- Controls are 36px high for a mouse, and 44px for touch and on every screen under 768px (`--control`). Text fields in a form are 40px, those in a toolbar (search, filter) 36px, and the page-size menu 28px. All of them grow to 44px in the same cases.
- What stands closer than 44px for touch, like a link in a text, keeps its look and gets the room around it (`.link-button`, `.doc-link`). Two links in one text get less of it, because they can stand below each other and neither may lie over the other. Nothing that can be pressed is smaller than 24px, the least that WCAG 2.2 allows: `.link-button` and `.switch` are as high as that.
- Every text field and list has letters of 16px (`--text-md`) for touch and under 768px, the sign-in included; with smaller ones iOS zooms into the page. One rule in `components.css` says so for all of them. Do not set a size of its own on a field for these cases.
- Page content is at most 1720px wide (`--content-width`) and centred in the space beside the sidebar. The top bar uses the same two edges (`--edge-space`). The measure is the same on every page, so nothing moves sideways between them, and lines, tables and controls end at the same right edge everywhere; text keeps its own shorter measure.
- Icons: Phosphor, regular weight, solid for the current page (`Icon`). PostgreSQL and Redis use their own marks (`EngineMark`), and the server has one of the same weight for the menu (`TreeMark`). No two pages of the menu share an icon. An icon button without visible text needs an accessible name and a `title`; the rail shows its own label instead.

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
| `.field-stack`, `NameField`, `.field-hint`, `.field-problem` | A form: label, field, hint, and the problem tied to its field. `NameField` is for typed names: mono, no autocorrect |
| `Dialog`, `DialogError` | Every dialog: title, intro, body, actions. It keeps focus, locks its fields while a request runs, returns focus, shows its error beside its buttons, and asks before it drops what was typed (`unsaved`). See section 6 |
| `DestructiveDialog` | A `Dialog` that takes the typed name and the owner's Redgres password |
| `RotateDialog` | A `Dialog` that takes the typed name, for both engines |
| `CopyButton` | Copy with an icon. It becomes "Copied" in the same place and at the same size, also when longer words stood there, and its name says it too ("Copy Pooled URL: Copied"). When the browser refuses, the text beside it begins with "The browser did not allow copying." (`copyRefused`) and says what to do |
| `UrlText` | A URL in the page. It wraps after a separator, not inside a name |
| `NameText` | A database, role, table, user or key name that may be long. It wraps after `_`, `.`, `-` or `:`, not inside a word |
| `AddressText` | An IP address or a network. An IPv4 one stays in one piece with its mask, an IPv6 one wraps only after a colon, and a host name wraps like a name |
| `.command-line` | A command the owner runs in a terminal, on its own line |
| `CommandText` | The text of a command that may wrap: each line on its own, the rest of a long line indented past the start of that line, options and paths in one piece. A word that is longer than the line goes on after a `/`, `=`, `|` or the like, never inside a name |
| `CopyCommand` | One command with **Copy** beside it, for a page that waits until the owner has run it |
| `.command-effect`, `.command-effect-stops` | What a command does to the server, in words: ink for a change, `warning` for an interruption |
| `CommandLine`, `CopyBlock` | A server command of the documentation: title, what it changes or stops, the command in the full width, and **Copy** and **Put into terminal** below it at the right. `CopyBlock` is the part below the title, for any text to copy whole; with `secret` it copies more than it shows, and its button says so |
| `OneTime` (`useOneTime`, `LeaveQuestion`) | What a ticket does with something shown only once: leaving asks until it was copied, and so does closing the tab |
| `.view-links`, `.view-link` | Links between two views of one page that have an address each. The current one is ink with a line below it |
| `.ticket-url` | A URL in a credential ticket: one line that scrolls sideways |
| `.ticket-urls` | The URLs of a ticket, before its other values: the name in ink, what it is for beside it, the URL below. On phones the URL has the whole width, and **Copy** stays beside the name |
| `UrlReachNote` | The sentence below connection URLs that work on this server only, with the way to change that |
| `SettingRow` in `.setting-rows` | One setting: name and explanation on the left, what changes it at the right edge. With `wide` the control gets a line of its own under 768px. `.settings-part` puts the heading of a part beside its rows from 1280px, one part of the width to three |
| `.switch` | A `button` with `role="switch"`. It says what is in force, never what a press would do |
| `LoadProblem` | A page or a part of it that could not be loaded, with **Try again**. The text comes from `loadMessage`: what is wrong and what that means; the button says what to do. `onRetry` clears the message first, so it never stands beside a loading line. When the message goes, the focus goes to the nearest part that can take it, or to its heading. Where several parts can fail together, the page shows one for all of them, and each part says in one muted line what is missing |
| `AccessMark` | Whether other computers may connect, in the same words in Settings and Security overview |
| `.access-facts` | Three facts side by side between hairlines, for one state of the server. They stand below each other on phones |
| `.backup-facts` | Four facts between hairlines, side by side, two by two where there is less room, and below each other on phones. Each has a mark whose shape also changes: a dot for good, a ring in amber for old, turned off or stopped, a full diamond for failed, a grey ring for not known yet |
| `.backup-days` | The days of the week as seven buttons that stay pressed. Each is a real checkbox with the whole name of its day |
| `.backup-row` | One backup: when, what, size and restore test in columns, and three places for its buttons, so that a missing one leaves its own empty. Under 1280px the buttons take a second line, and their words begin where the words above them do. On phones each value has its label, and the buttons have borders |
| `.backup-kept` | A sentence with its buttons at the right edge, for what a restore left behind and what can come back |
| `.terminal-frame`, `.terminal-bar` | The one frame of the terminal page. It holds the question for the password, the shell and every state between, so nothing jumps when the state changes |
| `LockoutText` | What went wrong and, after too many attempts, the countdown, as one message. Sign-in, setup, Terminal and, through `Dialog`, Change password |
| `AuthFrame`, `PasswordInput` (`features/auth`) | The page before the console, with its heading, sentence and drawing; and a password field with the button that shows it. Sign-in and setup share both |
| `CodeField`, `PasswordQuestion` (`features/auth`) | The field for a code of the app, with the way to a recovery code; and the one question for the password before a saved password is shown. It is mounted once in the shell; `api/client.ts` opens it and repeats the request, so no page asks by itself |
| `QrPicture`, `.app-key`, `.recovery-codes` (`features/settings`) | The key for an app as a picture, always dark on white (`--qr-dark`, `--qr-light`) in both themes because many apps cannot read it the other way round; and codes in two columns, on phones too |
| `.steady-label` | The label of a button that changes while it works. `data-longest` holds the width |
| `.log-lines` | Lines of a log in shared columns: time, level, origin, text. No zebra, no boxes; only a warning or an error has a mark, and its word, and only a line that is cut has a chevron |
| `confirmLeave`, `useLeaveGuard` (`leaveGuard.ts`) | Everything that leaves a page asks here first, so a one-time password can stop it |
| `ServiceLead` with `.service-row`, `StateText` | One service or tool: mark, name, purpose, state. **Updates and clean-up** and **Domain & Network** share it |
| `Timeline` (`features/server`) | Charts of the same hour below each other, with one row of times and one moment for all. See section 6 |
| `ReleaseText`, `NoteText` (`features/server`) | The notes of a release: plain lists on one line with the heading, 72 characters wide, no box and no label in color. What the owner has to know is in `ink`, the changes in `ink-soft` |
| `.share-bar` | How much of the whole something is, below its number. `.share-bar-low` when little is left |
| `useShownPart`, `showPart` | The one way to a part of a page, from another page or the same one: the heading stands below the top bar (`scroll-margin-top`) and has the focus. Settings and Updates and clean-up use it |
| `showBelowTheBar`, `showOpened` | What the page does when something opens on it. A table comes to stand right below the top bar, and nothing of what is above it shows. Where the height is known, as of a Redis key, the page goes to its top instead when all of it fits there. The top bar never cuts through a list or a button |
| `CareDialog` | The window of every action on the server: what happens, the password, the button named after the action. Without a request it only says why there is nothing to do. With `follows` it shows what the server says now, and a change is confirmed again in place |
| `.care-more-open` | The way to fold a long list again. It stays at the lower edge of the window while the list is in view |
| `.care-run` | What the server does now, or how it ended, with a ground of its own; `.care-run-past` is the quiet line it becomes. `.care-run-partly` is for something that ended and is not complete |
| `RunningPanel` (`features/server`) | The `.care-run` of something that runs: its name, a stopwatch for the eyes, the step in `role="status"`, and since when a silent server has not answered. With `short` it takes one line, for what is over in a moment. Updates and clean-up and Backups share it |
| `.ext-told` with `usePressed` (`features/postgres`) | What happens where the owner pressed, in a list whose rows each start something: the `.care-run` between the head of the row and what is open below it, as wide as the row. Running, refused and done stand in the same place. With `.ext-told-stays` it stays below the top bar beside a long list. The focus goes back to the button without scrolling |
| `RestoredServer` (`features/backups`) | The panel on Overview after everything came from another server: `.care-run` in its quiet form, with `.restored-partly` when a database is missing. What is missing comes first, then what is left to do as a numbered list, and one button that closes it |
| `FindingsList` (`features/alerts`) | What needs the owner, first on Overview: one line for each between hairlines, with the shapes of the mark in the top bar (a full diamond, an open one, a ring), and the page that helps at the right edge. Under 768px that stands below the sentence |
| `.setting-actions` | The buttons of one setting, when it has more than one |
| `useKeptFocus` (`features/backups`) | For a page whose panels come and go by themselves. When the element with the focus is taken away, the focus goes to the `.care-run` in its place, or else to the page |
| `Said` (`features/backups`) | A sentence from `backupText.ts`. Names of databases in it are apart from the words, so they wrap where a name may and cannot hide what they say |
| `BackupDialog` | Every window of the page Backup and restore: what happens, the fields, the Redgres password last, the button named after the action. What the server would refuse stands in place of the password, and **Close** in place of the button. With `onFields` a refusal stands at the field it is about, and the password stays. The dialogs of **Alerts** use it too |
| `Choice` in `.choice-list` | One of two or three ways, as a card that is a radio button: its name and what it means. The harmless one comes first |
| `.browse` and `.browse-row` | A full-width list of things to open, for databases and ACL users |
| `ItemStrip` | Stands above an opened thing: the way back, and its neighbours in the list. One Tab stop, arrow keys between the neighbours. The open one stands in the middle; a name longer than the strip begins at its start |
| `useInspectorFocus` | Moves focus into what was opened and back to its row |
| `IndexList` | Names in ruled columns, read downwards like the index of a book, each with its number. Tables and key groups. While it loads it keeps the length it had last time |
| `.sheet` with `DataGrid` | Stored data: rows, keys, the parts of a key. Header, tools, grid, bar. One Tab stop, arrow keys between cells. The header, and each row's checkbox and number, stay in view |
| `ChangeBar` | The foot of a sheet: how to change something, or how many changes wait |
| `ReviewDialog` | Old value struck through, new value below it, the Redgres password. Nothing is overwritten without it |
| `ValueField` | One value with its type, NULL, undo and the room it needs. Its small buttons have their place from the start, so the first letter moves nothing |
| `useChangeSwitches` | What this console may change, and the question that allows it |
| `UnsavedQuestion` | Asks before unsaved changes are lost |
| `PasswordField` | The owner's Redgres password. Always the last field of a dialog |
| `RecentAudit` | The short audit list of Overview |
| `.tool-missing`, `.tool-facts`, `.tool-events` | The page of pgAdmin or Redis Insight: what is missing and the way to it, what to enter the first time, and when the tool was opened |
| `CommandGroups` | The commands of Redis for Custom: one ruled line for each group with a tick for all of it, its name, a sentence and how many are chosen. The commands of a group open below its line |
| `.danger-zone` | The destructive actions, at the end of what they belong to |
| `.open-more` | What is needed rarely, closed under its name: the settings and data removal of a database |
| `.loading-line` and the page skeletons | The first load. A skeleton has the shape of the content it stands for, and it does not move. What is known before the answer (service names, labels) is already real text |

`.table-wrap`, `.row-grid-wrap` and `.ticket-url` fade at the edge while there is more to scroll to, and so do the navigation, the list of logs and the contents beside an article at their lower edge, in browsers that support scroll-driven animation. The fade is as wide as what is out of sight, at most 40px, so nothing that ends there looks turned off. What is opened or gets the focus in such a list stands above it.

## 3. Authenticated application shell

- **Sidebar**, 256px on `canvas`: wordmark and navigation. Its ground and line are painted by the page (`.shell-content`), so they end where the page ends. Overview stands alone; PostgreSQL, Redis and Server are trees; API and MCP, Settings and Documentation end the menu at the lower edge of the window, 12px from it as from the left one. What a high window leaves free is in one place, above them; a tree opens into it, and they stand still. The set of pages never changes while navigating, so nothing jumps; only a folded tree opens for the page that was asked for. Every name fits on one line, also in the weight of the open page. Entries and wordmark are links (`PageLink`), so a page can be opened in a new tab. "Create database" is an action and a button: it appears as a plus on the Databases row while a PostgreSQL page is open.
- **Tree** (`PrimaryNav`): the name is a full row and a button, weight 600, with its mark and a chevron on the same axis as the plus of Databases and the green dot of an open shell. The dot for a newer Redgres is `ink`, 7px, and sits on the corner of the icon, because beside the longest name there is no room; a row never grows because of a dot. With forced colors it is a ring. The marks of the engines have their own colour, that of the server is `ink-soft`. The icons of its pages begin where the name does. A 1px line starts below the mark and bends to each page; every page draws its own piece, so the line fits rows of any height and stays still while a page is pressed. Room for the focus ring (5px) is part of what the fold cuts off.
- **Rail**, 69px between 768 and 1023px: icons with a label on hover and focus. Small marks stand above the pages of each tree; nothing folds there. It ends at the lower edge like the sidebar.
- **Low windows**: for a mouse all 23 rows stay in view down to 640px of height. They are 34px high from 954px on, 30px from 862px, 28px from 792px, 26px from 746px, 24px from 692px and 22px below that, which is the lowest a mouse still hits with ease. The gaps between the groups go from 12 to 10px under 862px, 6px under 808px, 4px under 746px and 2px under 646px. Rows have even heights, so the icons stand on whole pixels. For touch the rows stay 44px, and only the gaps change, to 8px, under 800px.
- The rail has 44px squares from 1024px of height on, so a tablet of 768x1024 has them. There they touch each other, from 1068px on they have 2px between them, and the gaps between its groups are 4px, from 1100px on 12px. Below 1024px its rows are 34px, 30px under 919px and 28px under 835px. Under 756px, or under 1024px for touch, it scrolls, and its labels are for screen readers only.
- **Drawer** under 768px, opened from the top bar, 300px wide and at most 86% of the screen. It traps focus, closes on selection and Escape, and restores focus.
- **Top bar**, 60px (56px on phones), white; a rule appears only when content scrolls under it. Search at the left edge of the page content; health, help, theme and the owner menu at its right edge. The page names itself in its title, not in the bar. On phones search becomes an icon beside the one of the menu, and Help leaves: Documentation is in the drawer.
- Health in the top bar asks again and opens Overview. Only `HealthReader` asks for it; a page that learns something about the services tells the shell and does not ask itself. It is the mark and its word at every width, because a finger gets no tooltip, and the first of the group at the right, so a longer word moves nothing else. Each state has a mark of its own shape: a ring while it is not known, a dot for **Healthy**, an open diamond for **Needs a look**, a full one for **No answer**. No shell surface shows hostnames, URLs or DSNs.
- Page actions belong in the page header, never in the top bar.

### Search

- On desktop a palette, at most 620px wide and 560px or 72% of the height tall. Under 768px it fills the screen below the safe-area inset.
- Results are grouped, and each names its engine and type. A database and an ACL user with the same name must stay distinguishable.
- It opens without motion. What it finds and how the keys work is in [UX.md](UX.md#search).

## 4. Responsive behavior

Breakpoints describe behavior, not device brands:

| Range | Shell | Content behavior |
|---|---|---|
| 320–599px | top bar and drawer | One column, 16px gutters. Dialogs are bottom sheets, and their actions share the width |
| 600–767px | top bar and drawer | One column, 16px gutters. Dialogs float again |
| 768–1023px | 69px rail and top bar | 28px gutters |
| 1024px and above | 256px sidebar and top bar | 40px gutters. Logs shows its list beside the lines, and Documentation its contents beside the article, only from 1280px |

Required responsive invariants:

- Core workflows function at 320 CSS px width and at 200% browser zoom.
- The viewport itself has no horizontal scrolling. Rows and keys scroll inside their own frame under a sticky header, and on phones that frame uses the whole width of the screen; the audit and security tables become labelled stacks under 768px.
- Destructive confirmation and credential tickets remain explicit and are not compressed into tiny cards.
- Safe-area insets are respected on mobile, also at the sides of a phone that lies on its side. Virtual keyboard appearance must not hide the focused control or primary action: phones lay the keyboard over the page, so `keyboardRoom.ts` measures it (`--keyboard`, `--above-view`) and a dialog ends above it. With less than 360px left (`data-room="little"`) a wide dialog scrolls as a whole, as in a window that is so low. With less than 240px (`"least"`), as on a phone on its side, the actions no longer stay in view, because they would cover the field.
- Hover enhancements are optional; all information and actions work with touch, keyboard, and pointer.
- Loading skeletons preserve layout and never animate. Nothing on the page moves when the answer arrives or when the sidebar changes mode.

## 5. Sign-in, setup and session surfaces

- From 1024px: the form on white at the left, the hub-and-engines drawing on `canvas` at the right, without any state. Below that, the form alone.
- The page keeps no room for a scroll bar, unlike the console, where a page must not move when one comes. What is seen of the logo and of the theme button stands on the edges of the fields on phones.
- One heading, one sentence, username, password with a show/hide control inside the field, and **Sign in**. Username has the focus. Messages appear above the fields they concern; after a refusal the password is focused and selected.
- No service health, database names, dependency failures, password hints, or account creation on the sign-in page.
- The setup page (`/setup`) is the same page in every measure: both draw `AuthFrame`, and their fields, buttons and edges stand on the same lines. It has what only it needs: one line below the password (`.password-verdict`) that is there from the start, so nothing moves while its words change.
- **Restore from a backup file** is a quiet button of the full width below the form. The word **or** between the two stands in a hairline (`.login-or`). It is the second choice of the page and must not compete with the first.
- The steps of a restore on `/setup` are the `Step` of Domain & Network, with its nodes and the wire between them, in the same 348px as the form. Only the step that is due is open. The panel stands at a fixed distance from the top of the window and not in its middle, so that the heading stays where it is while the steps change their height.
- What waits says so beside a small turning ring (`Doing`), and never fills the step with a bar that knows nothing.
- A link that does not work shows the command in `CopyCommand`, and **Sign in** as a quiet button of the full width.
- Session expiry clears sensitive state before the form appears and says why.

## 6. Content patterns

### Page header

One title, at most one sentence that helps the owner, at most one primary action on the right.

### Lists and what they open

- A list uses the full width and shows in columns what tells its entries apart. What is opened takes the place of the list, at full width, below a strip that leads back and to its neighbours. There is no side panel: it would leave the least room for the data that matters most.
- An open database answers in the order people ask: how do I connect, and what is in it. Its settings and what can be destroyed stand between the two, closed.
- Empty states say why the list is empty and offer the next action.
- On phones a row keeps its labels; a table never becomes a stack of unlabeled values.

### Stored data

- The data is the content, so it carries no decoration: hairlines between rows, no zebra, no icons in cells. Numbers stand right, NULL is a small muted word, and long values are cut in the grid and whole in the row.
- One long value never pushes other columns away. A column of a `DataGrid` with `fill` takes its part of the room the others leave, whatever is in it, and has the whole value in its title. In the tables of Security overview the columns are fixed and a long name takes more lines.
- A table fits its frame, or is wider by so much that it shows. It never scrolls by a few pixels.
- A changed cell keeps its place and gets the `warning-soft` ground; a removed row is struck through, an added one stands on top. The bar below says how many changes wait.
- The editor lies over its cell, so no column or row changes its size while someone types.
- Every change goes through one of three gates: the review, the typed name, or the list of what is deleted. They stay when a permission is on.

### Dialogs

- 540px wide, 780px where values are read or compared, and pinned near the top, so it does not move when its content grows. Under 600px it is a sheet at the bottom edge.
- The actions stay in view at the bottom while the body scrolls. A dialog that compares values scrolls only its list (`.dialog-scroll`, at least 80px), so its title, the password and the actions stay; only in a window under 360px high does the whole dialog scroll. A hairline above the actions appears only while content is hidden; a browser without scroll-driven animation always shows it.
- An error stands in the row of the actions, where the reader is looking after pressing the button. Where the row is too narrow it goes above the buttons, and Cancel and the main button stay together (`.form-buttons`).
- `Dialog` measures the bar of the actions (`--actions-height`) and keeps the field with the focus above it, whatever stands in the bar and whatever grows above the field. It does not scroll back to a field that the owner has scrolled away. No dialog needs a number of its own.
- A dialog opens at its top. When its first control is not in view there, which happens in low windows, the dialog itself has the focus, and Tab goes to that control.
- Escape and Cancel close it; a click on the backdrop does not. If something typed would be lost, a small dialog above it asks first, also when the page is left. A dialog with fields of several lines is `multiline`: its button shows Ctrl Enter, or ⌘ Enter on a Mac.

### Forms and checklists

- A `select` shows the arrow of Redgres (`--select-mark`), at the distance from the edge that its text has on the left (`--select-inset`). The list it opens is that of the browser. Set `background-color` on it, not `background`, which would remove the arrow. It answers the pointer like a field, with a darker border.
- Labels above fields, hints below, 6px and 10px apart. An example belongs in the hint, not in a placeholder. A rule that can be checked in the page is said before sending. In a `NameField` it stands below the field from the start and turns into the problem, so nothing moves. Dialog actions: confirm on the right, Cancel left of it; on phones both share the width.
- Command allow-lists use `.command-checklist`: labeled checkboxes in columns.
- A button that is disabled or waiting does not answer the pointer.
- While a request runs the button keeps its place and width, and focus stays where it was: use `aria-disabled`/`readOnly`, or restore focus when the request ends. A waiting button that has the focus fades its words, its edge and its ground, and not its ring. A button with `disabled` loses the focus, and with it the place of whoever works with the keys.
- The name of a control begins with the words that stand on it, so that somebody who speaks to the page can say them. Leave `aria-label` away where the words are enough.
- What has the focus has a ring, or as a field a border in `focus`. `components.css` gives that also to a field whose page draws its border itself.
- Values that are old because the server does not answer lose their colors (`data-stale`) and nothing else: faded, they were too faint to read.
- Text is cut only where a press or the title shows the whole of it. The list of these places is `shortened` in `web/e2e/accessibility.ts`.
- Buttons below each other have one width, at least 8 px more than the longest of them needs: letters are not equally wide on every computer.

### High contrast

- With `forced-colors: active` the system removes grounds and shadows and paints text, borders and icons by itself. What only a ground or a shadow shows is drawn again in `forced-colors.css`, the last stylesheet: marks, switches, segments, the open entry of a list, the storage bar, messages, the focus ring of fields, and an edge around dialogs, menus and the drawer.
- Use system colors there (`CanvasText`, `Highlight`, `ButtonText`), and `forced-color-adjust: none` only on the mark itself. A theme sets its own ground through a token or a custom property, not through a stronger rule: that one would win here too (`.segmented` and `--chosen`).
- A new mark or control that is made of a ground gets its line there. The menu and the charts have theirs in their own files.

### Status and metrics

- Labeled facts, no charts from a single value. No gauges.
- Charts are drawn in ink on hairlines, without a color for each line. Two lines in one chart are told apart by their place: one grows up from the middle, the other down. So they read the same in both themes and for people who see colors differently.
- A chart is drawn by the page itself (`features/server/series.ts`), with the numbers beside it in text. A gap in the measurements is a gap in the line. Numbers that change have figures of equal width and a place of fixed width.
- One mark per page may be loud. On Live stats it is the time on the ruler, in the color of a primary action.
- Color only where something needs attention: `warning` for a number that runs out, never for one that is merely high for a moment.
- One dependency failing never blanks another.
- While a refresh runs, the last answer stays and fades to half strength after 120ms.
- Never claim more than the server proved: unknown is not failed, and a query parameter is not a result.

### Stored and attacker-influenced text

Audit history (and any later surface that renders stored actor, target, action, outcome, request identifiers, or similar fields) replaces bidirectional and other format/control characters with U+FFFD at render time, then wraps the visible value in `unicode-bidi: isolate` with base `direction: ltr`. CSS isolation is defense in depth only: source bidi controls remain honored until replaced. See `web/src/text/displayText.ts` and the PLAT-003 audit-history UI entry in [TRACEABILITY.md](TRACEABILITY.md). Homoglyph detection is out of scope.

### Credentials and danger

- A credential ticket shows each value with its copy control beside it, the connection URLs first; a URL stays on one line and scrolls. Copying is confirmed at that control, without repeating the value.
- Never toast a password or a complete connection URL.
- Destructive actions sit in a `.danger-zone`, each with one line about what is lost.

## 7. Motion

Motion explains where something came from or confirms a press. It is never decoration.

| What | How |
|---|---|
| Press | scale 0.975, `--motion-fast`. Wide rows (navigation, results, list rows, choices) use 0.99, because the same scale moves their edges further |
| Hover | color only, `--motion-fast`, only for a real pointer. It is always weaker than what is chosen or open: a row takes `surface-hover` and `surface-active`, a choice in a row of choices half of the ground of the chosen one. The line below a word to press takes the color of the text, the border of a field or list gets darker |
| Menu | fades and scales from 0.96 at its trigger, `--motion-base` |
| Dialog | fades, rises 6px and scales from 0.98, `--motion-base`; a phone sheet rises 24px. Cancel and Escape fade it out in `--motion-fast` |
| Drawer | slides, `--motion-base`, `--ease-drawer` |
| Tree in the menu | the rows below close over its pages or make room for them, and the chevron turns, `--motion-base` |
| Wiring | draws once when Overview or sign-in opens, `--motion-draw` |
| Choosing a table | the page scrolls to its rows; at once under reduced motion |
| Search, page changes, selection, theme | none: they happen too often, many by keyboard. The theme changes everywhere in one frame |

Entrances use `@starting-style` with `--ease-out`; nothing uses ease-in or bounce. `--motion-fast` is 120ms, `--motion-base` 180ms, `--motion-draw` 620ms; they become zero under `prefers-reduced-motion`. The one loop is the spinner of a running operation, and reduced motion stops it. Credential reveal and destructive confirmation get no extra motion.

## 8. Implementation and review gate

Before a UI slice is accepted:

1. Map it to PRD requirements and use real Redgres terminology/content.
2. Use shared tokens and shell primitives; do not create page-local visual systems.
3. Capture and inspect at least 320×640, 768×1024, 1280×800, and 1600×1000, plus 200% zoom for a core workflow. Add each new page, state and window to `web/e2e/views.ts`: `bun run test:a11y` goes through all of them ([TESTING.md](TESTING.md), "Accessibility").
4. Verify keyboard order, visible focus, drawer/dialog focus behavior, screen-reader labels/announcements, touch targets, contrast, and reduced motion.
5. Test loading, empty, error, degraded dependency, long identifier, dense data, session expiry, and credential clearing states.
6. Run frontend unit/component tests, production build, and browser-level responsive checks from [TESTING.md](TESTING.md).

[UI_WORKLOG.md](UI_WORKLOG.md) says how to look at a page with realistic data. No screenshot is approval by itself. The implementation must satisfy functional, security, responsive, and accessibility tests.
