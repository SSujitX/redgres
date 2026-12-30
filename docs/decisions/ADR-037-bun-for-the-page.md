# ADR-037: Bun builds and tests the page

Status: Accepted
Date: 2026-12-30
Changes: [ADR-001](ADR-001-go-modular-monolith.md) (Node.js at build time). The program that runs on a server stays one Go binary with the page in it

## Context

The page was built with four tools: Node.js ran it all, npm installed 163 packages, Vite bundled, Vitest tested, and TypeScript checked the types. Nothing looked for mistakes that types do not show, and nothing kept the format. Bun 1.5.0 (18 December 2026) has all of this in one program.

## Decision

1. **Bun 1.5.0 is the only tool for `web/`:** package manager, type check, linter, formatter, test runner, bundler and server for development. Node, npm, Vite, Vitest and the package `typescript` are gone. `packageManager` in `web/package.json` names the version, and `scripts/bun.sha256` the archive for Linux with its checksum, for GitHub, releases and `install-dev.sh` ([ADR-022](ADR-022-one-command-install.md#note-of-2026-12-30-bun)). A test compares the two. From npm come React, xterm.js, jsdom, Testing Library, Playwright and types.
2. **`bun.lock` was made from `package-lock.json`,** so no version changed by itself: all 163 packages had the same version and checksum in both files. 89 of them fell away and three came, `bun-types` and the two that it needs.
3. **What Bun installs is held back in two ways** (`web/bunfig.toml`). No package runs a script of its own. And a new version is taken only 7 days after it came out, because a package that was taken over is mostly found out within days. `bun.lock` goes past that: what it names is installed at any time. So it is never in the way of a build, and for a repair that cannot wait there is `bun add react@19.2.9 --minimum-release-age 0`.
4. **The page is built by `web/scripts/build.ts`** with the same outcome as before: names with a hash, the fonts and logos asked for early, the theme before everything else, nothing inline, no source maps, the terminal in a file of its own that is loaded when somebody opens it. The same commit gives the same bytes on Windows and on Linux. `web/scripts/build.test.ts` checks the made page in every test run.
5. **The browsers stay the same:** Chrome and Edge 111, Firefox 114, Safari 16.4. That was the default of Vite 8 and now stands in `build.ts`, so another Bun cannot change it unseen.
6. **Two programs for the type check.** The page must not know Bun and Node, so `tsconfig.page.json` leaves them out. The page tests and the scripts, which nothing checked before, are in `tsconfig.tools.json`.
7. **No package `typescript`.** No setting of this project points an editor to it, so editors use the TypeScript that they bring, as they did. `bun check` follows TypeScript 7.1.2 (`bun -p process.versions.typescript`).
8. **The linter runs with its own choice of rules,** among them those for React's hooks, and one more: a promise that nobody waits for, above all an `expect()` of a page test. One rule is off, because the terminal and the logs have to name control characters. A warning fails the run. Where an effect of React leaves out something on purpose, the reason stands beside it.
9. **The formatter runs with 160 characters,** and 120 for the articles. Of the widths from 80 to 320 these change about the fewest lines of what was there. It still changed 272 of 488 files, in one commit with nothing else in it, which `.git-blame-ignore-revs` names. It is worth that once: several people and programs write here at the same time, and from now on a difference in a commit means something. The program that is built from it is the same, but for where a text is cut into pieces.

## What was measured

On one machine of GitHub with 4 processors, the middle of several runs:

| | Node 24, npm, Vite, Vitest | Bun 1.5.0 |
|---|---|---|
| Packages in the lock file, `node_modules` on Windows | 163, 134 MB | 77, 77 MB |
| Install, nothing cached / cached | 2.8 s / 2.0 s | 0.45 s / 0.04 s |
| Check the types and build | 2.5 s | 0.6 s |
| Unit tests | 165 s | 135 s |
| Page tests, Chromium | 50 s for a sixth of them | 49 s |
| Linter, formatter | none | 0.1 s, 0.1 s |

All 2176 unit tests are still there, and 8 new ones for the made page. All page tests pass in Chromium, Firefox and WebKit on machines without Node.

The page itself, from 1.6.1 as it stood on that day, built both ways and installed one after the other on a virtual machine. In bytes, plain and as Redgres sends them with gzip:

| | Vite | Bun |
|---|---|---|
| `index.html` | 1,714 / 721 | 1,659 / 684 |
| Main script | 1,438,720 / 413,865 | 1,364,422 / 416,140 |
| Styles | 186,951 / 35,029 | 192,178 / 36,694 |
| Fonts | 83,180 | the same files |
| With the terminal, script | 336,983 / 83,841 | 349,961 / 89,681 |
| With the terminal, styles | 3,939 / 1,004 | in the main sheet |

So the first page is 4 kB larger on the way, of about 640 kB with its pictures, and the terminal 5 kB. About 2 kB of that are the notices of React and xterm.js, which Vite left out. The headers of every file are the same, the policy too, and each font is asked for once in Chromium, Firefox and WebKit.

The rules of both style sheets, read by a browser, say the same: 2361 rules each. 59 pictures of 15 pages, light, dark and on a phone, are the same byte for byte from both builds in Chromium 151. 24 pictures of 8 pages in WebKit 16.4 and Chromium 112, the oldest ones there were to try, are the same as well, but for a few pixels of two pages on a phone. Those differ by one or two steps of 255, and as much between two runs of one build.

## What does not work, and what was done

- **Fonts as `data:`.** By default Bun puts what CSS names into the CSS. The Content-Security-Policy refuses such fonts, and the CSS was 3.5 times as large. The loader `copy` keeps them as files, and `index.html` names the same ones.
- **Addresses of `public/` in `index.html`.** Bun wants to find each on the disk. Neither `external` nor a plugin changes that, so `build.ts` hides them and puts them back. The server for development gives them its whole address.
- **Prefixes.** Bun 1.5.0 writes no `-webkit-` for `user-select`, `mask` and `text-decoration`, also when `cssTarget` names a browser that needs it. Without it Safari let people select what they should not, showed no wavy line in the terminal, and Chrome before 120 a square in the place of an icon. `web/scripts/prefixes.ts` writes them twice. Bun leaves out others as well, such as `backdrop-filter` and `hyphens`. Nothing here uses them, and `build.test.ts` fails when something does without its prefix.
- **Styles of a part that is loaded later.** Bun puts them into the main sheet and makes a second file that nothing asks for. So the sheet of xterm.js stands in `globals.css`.
- **An unknown key in `bunfig.toml`** says nothing. `timeout` under `[test]` is one, so the 15 seconds stand in `web/src/test/setup.ts`.
- **Warnings of React about `act(...)`** in the output of the tests were not new. Vitest wrote exactly 100 on GitHub, and left them out only where an AI runs it. They came from 45 tests that ended while their page still loaded. These wait for it now.
- **On Windows** Bun fails to remove a relative path that is not there (`EINVAL`), so the scripts use whole paths. And Windows does not remove a folder that a running Redgres has open, so the build empties it.
- **On Windows, a change of branch under `bun run dev`** often left the page blank until the broken file was saved again. git takes a file away and writes it anew, and when Bun reads it in between, it can miss that the file is back. So `web/scripts/dev.ts` gives a file that came back a new date. Linux does not have this.

## Consequences

- One vendor makes all tools. If Bun gets something wrong, everything here can have it at once. Against that stand the exact version, the test of the made page, and the page tests in three browsers, which look at the page that is delivered.
- Bun 1.5.0 is twelve days old, and its type check, linter and formatter are new. None of them is part of what is delivered; the bundler is.
- A new version of Bun is a change of its own: `packageManager`, `scripts/bun.sha256` and `scripts/bun-mac.sha256` together, read what it says about CSS and the bundler, compare the sizes, run the page tests in all browsers, and look whether `prefixes.ts` is still needed.

## Note of 2026-12-30: Safari and axe-core

The tests in Safari need Bun on a Mac. `scripts/bun-mac.sha256` names that archive, whose program is the one of `bun-darwin-aarch64.zip` on GitHub. `install-dev.sh` does not read it.

`axe-core` 4.14.1 is a new package for the tests: it knows the rules of WCAG and needs no other package. Its license is MPL-2.0, and it is in no file that is delivered.

## Going back

Nothing in `web/src` depends on Bun. The tests import from `vitest`, and what is bundled is ordinary TypeScript and CSS. Going back means to undo the commits of this decision, or by hand, with the files as 1.6.1 has them:

- In `web/`: `package.json`, `vite.config.ts`, `tsconfig.json`, `tsconfig.node.json`, `playwright.config.ts`, `.nvmrc`, `scripts/`, and a lock file from `npm install --package-lock-only` with the versions of `bun.lock`.
- Outside of it: `deploy/build-release.sh`, `scripts/sync-version.sh`, the workflows, and what the tests in `deploy/tests` say about Bun.
- `scripts/bun.sha256` has to go. By that file alone `install-dev.sh` decides whether a commit gets Bun or Node, so one that keeps it is not built.

A server notices nothing of it, because it gets the made page.

## Alternatives

- **Bun only as the package manager and to run Vite and Vitest.** That works without a change and installs quicker. But all the packages stay, and Vitest is as slow on Bun as on Node (163 s).
- **Node 26.** Two of the unit tests failed, because Node has a `localStorage` of its own now, and nothing gets faster.
- **ESLint and Prettier beside Vite.** Two more tools with packages of their own, and Prettier took 10 s for what Bun does in 0.1 s.
