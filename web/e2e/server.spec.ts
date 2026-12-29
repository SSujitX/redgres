import { readFileSync } from "node:fs";
import type { Page, WebSocketRoute } from "@playwright/test";
import { test, expect } from "./e2e-fixtures";

const sizes = [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 768, height: 1024 },
  { width: 1024, height: 768 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];

const password = "a password only for the terminal";
const started = "2026-12-23T10:00:00Z";

/** The console's own policy. Drawing a terminal is what usually breaks one. */
const policy = /contentSecurityPolicy = "([^"]+)"/.exec(
  readFileSync(new URL("../../internal/httpapi/middleware.go", import.meta.url), "utf8"),
)?.[1];

async function underPolicy(page: Page, path: string) {
  expect(policy).toContain("script-src 'self'");
  await page.route(`**${path}`, async (route) => {
    if (route.request().resourceType() !== "document") {
      return route.fallback();
    }
    const response = await route.fetch();
    return route.fulfill({ response, headers: { ...response.headers(), "content-security-policy": policy ?? "" } });
  });
  await page.addInitScript(() => {
    const seen: string[] = [];
    Object.assign(window, { violations: seen });
    document.addEventListener("securitypolicyviolation", (event) => {
      // A filter on the computer may add scripts of its own to a page without HTTPS. They are not ours.
      if (!event.blockedURI.startsWith("http") || event.blockedURI.startsWith(location.origin)) {
        seen.push(`${event.violatedDirective} ${event.blockedURI} ${event.sample}`);
      }
    });
  });
}

const violations = (page: Page) => page.evaluate(() => (window as unknown as { violations: string[] }).violations);
const pageWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);

/** A shell that repeats what is typed and knows no command. */
async function mockTerminal(page: Page) {
  const shell = { busy: false, gone: false, streams: [] as WebSocketRoute[], typed: "", keys: [] as string[] };
  const session = () => (shell.streams.length > 0 ? { started_at: started, attached: true, busy: shell.busy } : null);
  await page.route("**/api/v1/terminal", (route) =>
    route.fulfill({ json: { terminal: { state: "ready", user: "root", host: "db1", wait_seconds: 0, session: session() } } }),
  );
  await page.route("**/api/v1/terminal/open", (route) => {
    const body = route.request().postDataJSON() as { password: string };
    return body.password === password
      ? route.fulfill({ json: { terminal: { key: "stream-key", resumed: false, user: "root", host: "db1", started_at: started } } })
      : route.fulfill({ status: 403, json: { error: { code: "reauth_required", message: "This is not your Redgres password" } } });
  });
  await page.route("**/api/v1/terminal/end", (route) => {
    shell.streams.at(-1)?.send(JSON.stringify({ type: "closed", reason: "ended" }));
    return route.fulfill({ json: { ok: true } });
  });
  await page.routeWebSocket("**/api/v1/terminal/stream", (stream) => {
    let offset = 0;
    const print = (text: string) => {
      const bytes = Buffer.from(text);
      offset += bytes.length;
      stream.send(bytes);
    };
    stream.onMessage((message) => {
      if (typeof message !== "string") {
        const text = message.toString();
        shell.typed += text;
        print(text.replaceAll("\r", "\r\nroot@db1:~# "));
        return;
      }
      const note = JSON.parse(message) as { type: string; key: string; after: number };
      if (note.type === "attach" && shell.gone) {
        void stream.close();
      } else if (note.type === "attach") {
        shell.keys.push(note.key);
        shell.streams.push(stream);
        offset = note.after;
        stream.send(
          JSON.stringify({ type: "ready", offset, replay: 0, reset: false, started_at: started, ends_at: "2099-01-01T00:00:00Z" }),
        );
        if (offset === 0) {
          print("\u001b]0;root@db1\u0007\u001b[?2004h\u001b[1;32mroot@db1\u001b[0m:~# ");
        }
      }
    });
  });
  return shell;
}

async function openTerminal(page: Page) {
  await page.goto("/terminal");
  await page.getByLabel("Your Redgres password").fill(password);
  await page.keyboard.press("Enter");
  await expect(page.getByText("Connected", { exact: true })).toBeAttached();
}

test.describe("terminal", () => {
  test("asks for the Redgres password, and opens a shell under the policy of the console", { tag: "@browsers" }, async ({ shellPage: page }) => {
    const shell = await mockTerminal(page);
    await underPolicy(page, "/terminal");
    await page.goto("/terminal");
    const field = page.getByLabel("Your Redgres password");
    await expect(field).toBeFocused();
    await expect(field).toHaveAttribute("type", "password");
    await field.fill("wrong");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("alert")).toHaveText("This is not your Redgres password.");
    await expect(field).toHaveValue("");
    expect(shell.streams).toHaveLength(0);

    await field.fill(password);
    await page.keyboard.press("Enter");
    await expect(page.locator(".xterm-rows")).toContainText("root@db1:~#");
    await page.keyboard.type("uptime");
    await page.keyboard.press("Enter");
    await expect.poll(() => shell.typed).toBe("uptime\r");
    await expect(page.locator(".xterm-rows")).toContainText("uptime");
    // The prompt is green, so the colors arrive although the policy forbids inline styles.
    const colors = () => page.locator(".xterm-rows span").evaluateAll((spans) => new Set(spans.map((span) => getComputedStyle(span).color)).size);
    await expect.poll(colors).toBeGreaterThan(1);
    // A line that is higher than its row moves the letters down, and their tails are cut off.
    const heights = await page.locator(".xterm-rows > div").evaluateAll((rows) =>
      rows.flatMap((row) => [row, ...row.children]).map((part) => getComputedStyle(part).lineHeight),
    );
    expect(new Set(heights).size, heights.join(" ")).toBe(1);
    expect(await violations(page)).toEqual([]);

    const kept = await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href, history.state, document.cookie]));
    expect(kept).not.toContain("stream-key");
    expect(kept).not.toContain(password);
  });

  test("keeps the shell while another page is open, and comes back after a lost connection", async ({ shellPage: page }) => {
    const shell = await mockTerminal(page);
    await openTerminal(page);
    await page.keyboard.type("export A=1");
    await page.getByRole("link", { name: "Documentation", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Documentation");
    await page.getByRole("link", { name: /^Terminal/ }).click();
    await expect(page.locator(".xterm-rows")).toContainText("export A=1");
    expect(shell.streams).toHaveLength(1);

    await shell.streams[0].close();
    await expect.poll(() => shell.streams.length).toBe(2);
    await expect(page.getByText("Connected", { exact: true })).toBeAttached();
    await expect(page.locator(".xterm-rows")).toContainText("export A=1");
    expect(shell.keys).toEqual(["stream-key", "stream-key"]);
  });

  test("says in words that the connection is lost, also where there is little room", { tag: "@browsers" }, async ({ shellPage: page }) => {
    const shell = await mockTerminal(page);
    for (const [width, words] of [[360, "Reconnecting"], [1280, "Connection lost, trying again"]] as const) {
      await page.setViewportSize({ width, height: 800 });
      shell.gone = false;
      await openTerminal(page);
      shell.gone = true;
      await shell.streams.at(-1)?.close();
      await expect(page.getByText(words, { exact: true })).toBeVisible();
      expect(await pageWidth(page), `${width}`).toBeLessThanOrEqual(width);
    }
  });

  test("shows the commands in place of the terminal in a low window", async ({ shellPage: page }) => {
    await mockTerminal(page);
    await page.setViewportSize({ width: 640, height: 400 });
    await openTerminal(page);
    await page.getByRole("button", { name: "Commands" }).click();
    const panel = await page.locator(".terminal-commands").boundingBox();
    const body = await page.locator(".terminal-body").boundingBox();
    expect(panel).toEqual(body);
    await page.keyboard.press("Escape");
    await expect(page.locator(".terminal-commands")).toHaveCount(0);
    await expect(page.locator(".xterm-helper-textarea")).toBeFocused();
  });

  test("takes a command from the documentation to the prompt and does not run it", { tag: "@browsers" }, async ({ shellPage: page }) => {
    const shell = await mockTerminal(page);
    await page.goto("/docs");
    await page.locator('[data-article="commands"]').click();
    await page.getByRole("button", { name: /^Put into terminal/ }).first().click();
    await expect(page.getByText("After you connect, this will be at the prompt:")).toBeVisible();
    await page.getByLabel("Your Redgres password").fill(password);
    await page.keyboard.press("Enter");
    await expect.poll(() => shell.typed, { timeout: 10_000 }).toMatch(/^\u001b\[200~.+\u001b\[201~$/);
    expect(shell.typed).not.toContain("\r");
  });

  test("asks before it ends a shell with a running command", async ({ shellPage: page }) => {
    const shell = await mockTerminal(page);
    await openTerminal(page);
    shell.busy = true;
    await page.getByRole("button", { name: "End", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "End the shell?" });
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "End shell" }).click();
    await expect(page.getByText("The shell ended.")).toBeVisible();
    await page.getByRole("button", { name: "New shell" }).click();
    await expect(page.getByLabel("Your Redgres password")).toBeFocused();
  });

  test("nothing is lost sideways at any size, and the last line stays in view", async ({ shellPage: page }) => {
    await mockTerminal(page);
    for (const size of sizes) {
      await page.setViewportSize(size);
      await openTerminal(page);
      expect(await pageWidth(page), `${size.width}`).toBeLessThanOrEqual(size.width);
      await expect(page.locator(".xterm-rows")).toContainText("root@db1");
      await expect(page.locator(".terminal-frame")).toBeInViewport({ ratio: 0.99 });
    }
  });
});

const sources = ["redgres", "backup", "terminal", "tunnel", "certificates", "postgres", "pgbouncer", "redis", "pgadmin"]
  .map((id) => ({ id, available: true, origin: id === "postgres" ? "/var/log/postgresql/postgresql-19-main.log" : `${id}.service` }))
  .concat({ id: "firewall", available: false, origin: "journal" });

/** A log of `total` lines, a second apart. Its position is the number of the line. */
async function mockLogs(page: Page) {
  const log = { total: 1000 };
  const line = (index: number) => ({
    id: `f${index}`,
    time: new Date(Date.UTC(2026, 11, 22, 23, 50) + index * 1000).toISOString(),
    level: index % 40 === 0 ? "error" : index % 40 === 7 ? "warning" : "info",
    origin: "app@storefront",
    text: `line ${index} ${"checkpoint complete: wrote buffers and removed files ".repeat((index % 3) + 1)}`,
    cut: false,
  });
  await page.route(/\/api\/v1\/logs$/, (route) => route.fulfill({ json: { sources } }));
  await page.route(/\/api\/v1\/logs\/.+/, (route) => {
    const values = new URL(route.request().url()).searchParams;
    const limit = Number(values.get("limit"));
    const matches = (index: number) => {
      const entry = line(index);
      return (
        (values.get("level") !== "error" || entry.level === "error") && entry.text.includes(values.get("q") ?? "")
      );
    };
    const found: number[] = [];
    const after = values.get("after");
    if (after !== null) {
      for (let index = Number(after); index < log.total; index += 1) {
        if (matches(index)) found.push(index);
      }
      return route.fulfill({ json: { entries: found.map(line), older: after, newest: String(log.total), partial: false } });
    }
    let index = Number(values.get("before") ?? log.total);
    while (index > 0 && found.length < limit) {
      index -= 1;
      if (matches(index)) found.unshift(index);
    }
    return route.fulfill({
      json: { entries: found.map(line), older: index === 0 ? "" : String(index), newest: String(log.total), partial: false },
    });
  });
  return log;
}

test.describe("logs", () => {
  test("starts at the newest line, follows, and holds the view while somebody reads", async ({ shellPage: page }) => {
    const log = await mockLogs(page);
    await underPolicy(page, "/logs");
    await page.goto("/logs");
    await expect(page.getByText(/^line 999 /)).toBeInViewport();
    log.total = 1002;
    await expect(page.getByText(/^line 1001 /)).toBeInViewport();

    const lines = page.getByRole("region", { name: "Lines" });
    await lines.hover();
    await page.mouse.wheel(0, -700);
    const newest = page.getByRole("button", { name: "Newest" });
    await expect(newest).toBeVisible();
    const read = page.getByText(/^line 960 /);
    // Safari scrolls a moment after the wheel has turned.
    const lies = () => lines.evaluate((element) => element.scrollTop);
    await expect(async () => {
      const before = await lies();
      await page.waitForTimeout(100);
      expect(await lies()).toBe(before);
    }).toPass();
    const place = await read.boundingBox();
    log.total = 1005;
    await expect(page.getByRole("button", { name: "3 new lines" })).toBeVisible();
    expect(await read.boundingBox()).toEqual(place);
    await page.getByRole("button", { name: "3 new lines" }).click();
    await expect(page.getByText(/^line 1004 /)).toBeInViewport();
    expect(await violations(page)).toEqual([]);
  });

  test("goes back to the first line without a gap", async ({ shellPage: page }) => {
    await mockLogs(page);
    await page.goto("/logs");
    await expect(page.getByText(/^line 999 /)).toBeInViewport();
    const lines = page.getByRole("region", { name: "Lines" });
    await expect(async () => {
      await lines.evaluate((element) => element.scrollTo(0, 0));
      await expect(page.getByText("Start of this log")).toBeInViewport({ timeout: 200 });
    }).toPass();
    const numbers = await page.locator(".log-text").evaluateAll((texts) => texts.map((text) => Number(text.textContent?.split(" ")[1])));
    expect(numbers).toEqual(Array.from({ length: 1000 }, (_, index) => index));
  });

  test("filters, marks, and names the filter when nothing is there", async ({ shellPage: page }) => {
    await mockLogs(page);
    await page.goto("/logs");
    await page.getByText("Errors", { exact: true }).click();
    await expect(page.locator(".log-line")).toHaveCount(25);
    await page.getByRole("searchbox", { name: "Find in this log" }).fill("line 40 c");
    await expect(page.locator(".log-line")).toHaveCount(1);
    await expect(page.locator("mark")).toHaveText("line 40 c");
    await page.getByRole("searchbox", { name: "Find in this log" }).fill("nowhere");
    await expect(page.getByText("No errors with “nowhere” in this log.")).toBeVisible();
    await page.getByRole("button", { name: "Show everything" }).click();
    await expect(page.locator(".log-line")).toHaveCount(200);
  });

  test("lists what there is, or offers it in a field where the list has no room", async ({ shellPage: page }) => {
    await mockLogs(page);
    for (const size of sizes) {
      await page.setViewportSize(size);
      await page.goto("/logs");
      const last = page.getByText(/^line 999 /);
      // On a very low window the page scrolls to the frame.
      await last.scrollIntoViewIfNeeded();
      await expect(last).toBeInViewport();
      expect(await pageWidth(page), `${size.width}`).toBeLessThanOrEqual(size.width);
      const list = page.getByRole("navigation", { name: "Logs" });
      const field = page.getByRole("combobox", { name: "Log" });
      await expect(size.width >= 1280 ? list : field).toBeVisible();
      await expect(size.width >= 1280 ? field : list).toBeHidden();
      if (size.width >= 1280) {
        await list.getByRole("button", { name: "PgBouncer" }).click();
        await expect(page.getByRole("heading", { name: "PgBouncer" })).toBeVisible();
      } else {
        await field.selectOption("PgBouncer");
        await expect(field).toHaveValue("pgbouncer");
      }
    }
  });
});

// The sidebar holds them all from 630px of height, the rail from 748px. Below, both scroll. The rows get lower in
// steps: just above such a limit the fade once lay on the last page, which then looked turned off.
for (const [part, width, holds, heights] of [
  ["sidebar", 1280, 630, [480, 629, 630, 645, 646, 691, 692, 745, 746, 791, 792, 807, 808, 861, 862, 953, 954]],
  ["rail", 900, 748, [480, 747, 748, 755, 756, 784, 785, 834, 835, 918, 919, 1023, 1024, 1067, 1068, 1099, 1100]],
] as const) {
  test(`every page of the ${part} stays within reach in a low window`, async ({ shellPage: page }) => {
    for (const height of heights) {
      await page.setViewportSize({ width, height });
      await page.goto("/");
      const last = page.locator(".app-sidebar").getByRole("link", { name: "Documentation", exact: true });
      if (height < holds) {
        await last.scrollIntoViewIfNeeded();
      }
      await expect(last, `${width}x${height}`).toBeInViewport({ ratio: 1 });
      const { over, edge } = await page.locator(".app-sidebar .app-nav").evaluate((nav) => ({
        over: nav.scrollHeight - nav.clientHeight - nav.scrollTop,
        edge: parseFloat(getComputedStyle(nav).getPropertyValue("--edge")),
      }));
      // The list ends with 8px of space, so what is out of sight or faded is at most that. Browsers round both heights.
      expect(over, `${width}x${height}`).toBeLessThanOrEqual(9);
      expect(edge, `${width}x${height}`).toBeLessThanOrEqual(8);
      await last.click();
      await expect(page.getByRole("heading", { level: 1 })).toHaveText("Documentation");
    }
  });
}
