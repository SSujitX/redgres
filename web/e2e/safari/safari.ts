/**
 * The console in the real Safari, on a Mac or on the simulator of an iPhone: `bun e2e/safari/safari.ts mac|iphone`.
 * It needs the built page. .github/workflows/safari.yml runs it; docs/TESTING.md, "Safari", says what it looks at.
 */
import { mkdir } from "node:fs/promises";
import axe from "axe-core";
import { brokenRules, cutText, rules, shortened, sideways } from "../accessibility";
import { databasePassword } from "../databases-data";
import { sessionWith } from "../e2e-fixtures";
import { terminalPassword } from "../screenshots/data";
import { drive, keys, type Element } from "./driver";
import { serve } from "./server";

const phone = process.argv[2] === "iphone";
const pictures = process.env.PICTURES ?? "test-results/safari";
await mkdir(pictures, { recursive: true });

const { page, address, stop } = await serve(8793, phone ? 390 : 1280);
let signedIn = false;
await page.route("**/api/v1/session", (route) =>
  signedIn ? route.fallback() : route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "" } } }),
);
await page.route("**/api/v1/auth/login", (route) => route.fulfill({ json: { step: "code" } }));
await page.route("**/api/v1/auth/login/code", (route) => {
  signedIn = route.request().postDataJSON().code === "123456";
  return signedIn
    ? route.fulfill({ json: { owner: sessionWith({}).owner, csrf_token: sessionWith({}).csrf_token } })
    : route.fulfill({ status: 401, json: { error: { code: "code_wrong", message: "This code does not fit." } } });
});
await page.route("**/api/v1/auth/password", (route) =>
  route.fulfill({ status: 403, json: { error: { code: "reauth_required", message: "Owner password is incorrect" } } }),
);
const url = `postgresql://app_bookshop:${databasePassword}@db.example.com:6432/bookshop?sslmode=require`;
await page.route("**/api/v1/postgres/databases/bookshop/connection/reveal", (route) =>
  route.fulfill({
    json: {
      credential: {
        username: "app_bookshop",
        password: databasePassword,
        urls: { direct: url.replace("6432", "5432"), pooled: url, reach: "network" },
      },
    },
  }),
);

const device = process.env.SIMULATOR ?? "";
if (phone) {
  await Bun.$`xcrun simctl launch ${device} com.apple.mobilesafari`;
}
const start = () =>
  drive(8794, phone ? { browserName: "Safari", platformName: "iOS", "safari:useSimulator": true, "safari:deviceUDID": device } : { browserName: "Safari" });
let safari = await start();
console.log(JSON.stringify(safari.capabilities));

const faults: string[] = [];
let step = "";

/** Waits until it holds, and says what it was at last. */
async function until<T>(what: string, ask: () => Promise<T>, good: (found: T) => boolean): Promise<T> {
  let last: T | undefined;
  for (const end = Date.now() + (phone ? 30_000 : 10_000); Date.now() < end; await Bun.sleep(150)) {
    last = await ask();
    if (good(last)) {
      return last;
    }
  }
  throw new Error(`${what}: ${JSON.stringify(last)}`);
}

/** What can be pressed or filled in and has this name, as somebody sees it who cannot see. */
const find = (name: string, within = "body") =>
  until(
    `nothing is called ${name}`,
    () =>
      safari.run(
        (name, within) =>
          ([...document.querySelectorAll<HTMLElement>(within)]
            .flatMap((root) => [...root.querySelectorAll<HTMLElement>("button, a, input, select, summary, [role=menuitem], [tabindex]")])
            .find((one) => {
              const label = one.getAttribute("aria-label") ?? (one as HTMLInputElement).labels?.[0]?.textContent ?? one.textContent ?? "";
              return (
                (label.trim() === name || label.trim().startsWith(`${name}\n`)) && one.checkVisibility({ visibilityProperty: true }) && !one.closest("[inert]")
              );
            }) as unknown as Element | undefined) ?? null,
        name,
        within,
      ),
    (found) => found !== null,
  ) as Promise<Element>;

/** On the simulator the driver puts its finger down and lifts it only for the next press. So the page does it itself there. */
const pressAt = (element: Element) =>
  phone
    ? safari.run((element) => {
        const at = element as unknown as HTMLElement;
        at.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, pointerType: "touch" }));
        at.click();
      }, element)
    : safari.click(element);

const press = async (name: string, within?: string) => pressAt(await find(name, within));

/** Opens the row of a list that begins with these words. */
const row = async (words: string) =>
  pressAt(
    (await until(
      `${words} is not in the list`,
      () =>
        safari.run(
          (words) => ([...document.querySelectorAll("main button")].find((one) => one.textContent?.trim().startsWith(words)) as unknown as Element) ?? null,
          words,
        ),
      (found) => found !== null,
    ))!,
  );

async function fill(name: string, words: string, within?: string) {
  const field = await find(name, within);
  await safari.type(field, words);
  // The simulator has no keyboard that the driver could press. Then the words come as if somebody had pasted them.
  if (phone && (await safari.run((field) => (field as unknown as HTMLInputElement).value === "", field))) {
    await safari.run(
      (field, words) => {
        (field as unknown as HTMLInputElement).focus();
        return document.execCommand("insertText", false, words);
      },
      field,
      words,
    );
  }
}

const text = (selector: string) => safari.run((selector) => document.querySelector<HTMLElement>(selector)?.innerText ?? "", selector);
const sees = (selector: string, words: string) =>
  until(
    `${selector} does not say ${words}`,
    () => text(selector),
    (found) => found.includes(words),
  );
const focused = () =>
  safari.run(() => {
    const at = document.activeElement;
    return at?.getAttribute("aria-label") || at?.id || at?.textContent?.trim() || "";
  });

let count = 0;
async function picture(name: string) {
  count += 1;
  const file = `${pictures}/${phone ? "iphone" : "mac"}-${String(count).padStart(2, "0")}-${name.replaceAll(" ", "-")}.png`;
  // The whole phone, because its bars lie over the page.
  await (phone ? Bun.$`xcrun simctl io ${device} screenshot ${file}`.quiet() : Bun.write(file, await safari.picture()));
}

/** What holds everywhere: no mistake of the page, nothing sideways, no text cut, and the rules of WCAG. */
async function look(name: string) {
  const say = (kind: string, all: string[]) => faults.push(...all.map((one) => `${step}, ${name}: ${kind}: ${one}`));
  say("the page says", await safari.run(() => (window as unknown as { mistakes: string[] }).mistakes.splice(0)));
  const wide = await safari.run(sideways);
  if (wide > 0) {
    say("moves sideways by", [String(wide)]);
  }
  say("text", await safari.run(cutText, shortened));
  if (!(await safari.run(() => "axe" in window))) {
    await safari.source(axe.source);
  }
  say("axe", await safari.run(brokenRules, rules));
  await picture(name);
}

/** How often Safari may go away: its driver loses it now and then on the computers of GitHub. */
let again = 3;

async function test(name: string, work: () => Promise<unknown>): Promise<void> {
  step = name;
  const began = Date.now();
  try {
    await work();
    console.log(`ok      ${name} (${((Date.now() - began) / 1000).toFixed(1)} s)`);
  } catch (fault) {
    if (again > 0 && /invalid session id|unknown error: $/.test(String(fault))) {
      again -= 1;
      console.log(`Safari went away during: ${name}`);
      await safari.end();
      safari = await start();
      return test(name, work);
    }
    faults.push(`${name}: ${fault}`);
    console.log(`not ok  ${name}: ${fault}`);
    await picture("failed").catch(() => {});
  }
}

const pages = {
  "/": "Overview",
  "/postgres": "Databases",
  "/postgres/activity": "Activity",
  "/postgres/security": "Security overview",
  "/postgres/extensions": "Extensions",
  "/postgres/pgadmin": "pgAdmin",
  "/redis/keys": "Keys",
  "/redis": "ACL users",
  "/redis/presets": "Permission presets",
  "/redis/insight": "Redis Insight",
  "/stats": "Live stats",
  "/backups": "Backup and restore",
  "/updates": "Updates and clean-up",
  "/logs": "Logs",
  "/audit": "Audit",
  "/domain": "Domain & Network",
  "/api-keys": "API and MCP",
  "/settings": "Settings",
  "/docs": "Documentation",
};

async function open(path: string) {
  await safari.go(address + path);
  await until(
    `${path} has no heading`,
    () => text("main h1"),
    (found) => found !== "",
  );
  await until(
    `${path} still loads`,
    () => safari.run(() => document.querySelectorAll("main [aria-busy=true], main .loading-line").length),
    (left) => left === 0,
  );
}

try {
  if (!phone) {
    await safari.size(1280, 860);
  }

  await test("sign in with a password and a code", async () => {
    signedIn = false;
    await safari.go(address);
    await until("the name has the focus", focused, (found) => found === "username");
    await look("sign-in");
    await fill("Username", "owner");
    await fill("Password", "a password of nobody");
    await press("Sign in");
    await sees("h2", "Enter your code");
    await fill("Code from your app", "111111");
    await press("Sign in");
    await sees("[role=alert]", "This code does not fit.");
    await look("a wrong code");
    await fill("Code from your app", "123456");
    await press("Sign in");
    await sees("main h1", "Overview");
  });
  // Whatever became of it, the pages are looked at.
  signedIn = true;

  for (const [path, title] of Object.entries(pages)) {
    await test(`page ${path}`, async () => {
      await open(path);
      await sees("main h1", title);
      await look(title.toLowerCase().replaceAll(/[^a-z]+/g, "-"));
    });
  }

  await test("a list gives what somebody chooses", async () => {
    await open("/logs");
    const choice = await safari.run(
      () => [...document.querySelectorAll<HTMLOptionElement>("main option")].find((one) => one.label === "Database server") as unknown as Element,
    );
    await safari.click(choice);
    await sees("main", "duration: 11791.402 ms");
    await look("a log");
  });

  await test("the menu leads to a page", async () => {
    await open("/");
    if (phone) {
      await press("Open menu");
      await until("the menu is open", () => safari.run(() => document.querySelector(".nav-drawer")?.contains(document.activeElement) ?? false), Boolean);
      await look("menu");
    }
    await press("Logs", phone ? ".nav-drawer" : ".app-sidebar");
    await sees("main h1", "Logs");
  });

  await test("a dialog opens, says what is wrong, closes, and gives the focus back", async () => {
    await open("/settings");
    await press("Change password");
    await until(
      "the dialog is open",
      () => text("[role=dialog] h2"),
      (found) => found === "Change password",
    );
    await until("a field has the focus", () => safari.run(() => document.activeElement instanceof HTMLInputElement), Boolean);
    await fill("Current password", "not the right one", "[role=dialog]");
    await fill("New password", "a longer password of nobody", "[role=dialog]");
    await fill("Confirm new password", "a longer password of nobody", "[role=dialog]");
    await look("dialog");
    await press("Change password", "[role=dialog]");
    await sees("[role=dialog] [role=alert]", "incorrect");
    const free = await safari.run(() => {
      const view = window.visualViewport!;
      const field = document.activeElement!.getBoundingClientRect();
      return [field.top - view.offsetTop, view.offsetTop + view.height - field.bottom];
    });
    if (free.some((room) => room < 0)) {
      throw new Error(`the field with the focus is out of sight: ${free}`);
    }
    await look("dialog-refused");
    await (phone ? press("Cancel", "[role=dialog]") : safari.press([keys.escape]));
    await until(
      "the dialog is gone",
      () => safari.run(() => document.querySelectorAll("[role=dialog]:not([inert] *)").length),
      (left) => left === 0,
    );
    await until("the button has the focus", focused, (found) => found === "Change password");
  });

  await test(phone ? "a copy that Safari refuses is said, and shown" : "a value is copied", async () => {
    await open("/postgres");
    await row("bookshop");
    await sees("main h2", "bookshop");
    await look("database");
    await press("Copy Pooled URL");
    if (phone) {
      // Safari copies only after a real finger. Without one the page has to say so, and to show what there is to copy.
      await sees("main", "The browser did not allow copying.");
      await sees("main", url);
      return look("not-copied");
    }
    await until(
      "it says that it was copied",
      () => text(".is-copied"),
      (found) => found.includes("Copied"),
    );
    await until("it is in the clipboard", async () => (await Bun.$`pbpaste`.quiet().text()) === url, Boolean);
  });

  await test("a table scrolls inside its frame, and the page does not", async () => {
    await row("orders");
    await until(
      "the rows are there",
      () => text(".row-grid"),
      (found) => found.includes("SO-63418"),
    );
    if (!phone) {
      await safari.size(800, 860);
    }
    const [frame, first] = await safari.run(() => {
      const frame = document.querySelector(".row-grid-wrap")!;
      frame.scrollIntoView({ block: "center" });
      frame.scrollLeft = 200;
      return new Promise<number[][]>((done) =>
        setTimeout(() => {
          const lefts = [...frame.querySelectorAll("tbody tr:first-child > *")].slice(0, 2).map((cell) => cell.getBoundingClientRect().left);
          done([[frame.scrollLeft, frame.scrollWidth - frame.clientWidth, frame.getBoundingClientRect().left, window.scrollX], lefts]);
        }, 300),
      );
    });
    console.log("the frame", frame, "its first cells", first);
    if (frame[0] <= 0 || frame[3] !== 0) {
      throw new Error(`the frame did not scroll: ${frame}`);
    }
    await look("rows");
    if (!phone) {
      await safari.size(1280, 860);
    }
  });

  await test("the terminal opens and shows what the shell says", async () => {
    await open("/terminal");
    await fill("Your Redgres password", terminalPassword);
    await look("terminal-question");
    await press("Connect");
    await until(
      "the shell is there",
      () => text(".xterm-rows"),
      (found) => /Mounted on|UTC 2026/.test(found.replaceAll("\u00a0", " ")),
    );
    await look("terminal");
  });

  await test("dark", async () => {
    await open("/");
    await press("Switch to dark theme");
    await until(
      "it is dark",
      () => safari.run(() => document.documentElement.dataset.theme ?? ""),
      (found) => found === "dark",
    );
    await look("dark-overview");
    for (const path of ["/postgres/activity", "/redis/keys", "/stats", "/backups", "/settings", "/domain", "/logs", "/docs"] as const) {
      await open(path);
      await look(`dark-${path.slice(1).replaceAll("/", "-")}`);
    }
  });
} finally {
  await safari.end();
  await stop();
}

console.log(faults.length === 0 ? "nothing is wrong" : `${faults.length} faults:\n${faults.join("\n")}`);
process.exit(faults.length === 0 ? 0 : 1);
