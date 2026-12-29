/** What every form and every control has in common: what stays in view, and what fingers, pointers and other people's colours need. */
import type { Locator, Page } from "@playwright/test";
import { leaveAboveKeyboard, test, expect } from "./e2e-fixtures";
import { mockCare } from "./server-data";

const sizes = [
  { width: 360, height: 800 },
  { width: 640, height: 400 },
  { width: 1280, height: 800 },
] as const;

const refused = { status: 403, json: { error: { code: "reauth_required", message: "Owner password is incorrect" } } };

const access = {
  available: true,
  open: false,
  applying: false,
  failed: "",
  closed_because: "",
  not_renewed_since: "",
  address: "",
  suggested_address: "203.0.113.7",
  sources: [],
  direct_port: "5432",
  pooled_port: "6432",
  certificate: "self_signed",
  your_address: "2001:db8:85a3:8d3:1319:8a2e:370:7348",
};

/** Without a key the page has no field to search in. */
async function mockOneKey(page: Page) {
  await page.route("**/api/v1/redis/keys**", (route) =>
    route.fulfill({
      json: { keys: [{ id: "1", name: "locale", printable: true, type: "string", ttl_ms: null, size_bytes: 64, length: 2, preview: "en" }], cursor: "" },
    }),
  );
  await page.route("**/api/v1/redis/keys/groups**", (route) =>
    route.fulfill({ json: { prefix: "", groups: [], single: 1, scanned: 1, db_size: 1, complete: true } }),
  );
}

async function mockLogs(page: Page) {
  await page.route("**/api/v1/logs", (route) =>
    route.fulfill({
      json: {
        sources: [
          { id: "redgres", available: true, origin: "redgres.service" },
          { id: "postgres", available: true, origin: "postgresql.log" },
        ],
      },
    }),
  );
  await page.route("**/api/v1/logs/*", (route) =>
    route.fulfill({
      json: {
        entries: [{ id: "1", time: "2026-12-24T10:00:00Z", level: "warning", origin: "redgres", text: "a line", cut: false }],
        older: "",
        newest: "p1",
        partial: false,
      },
    }),
  );
}

/** How far the focused field reaches out of what can be seen of it: over the top, or under the bar with the buttons or the end. */
async function hidden(page: Page): Promise<number> {
  return page.getByRole("dialog").evaluate((dialog) => {
    const field = document.activeElement!.getBoundingClientRect();
    const bar = dialog.querySelector(".form-actions")!.getBoundingClientRect();
    const { top, bottom } = dialog.getBoundingClientRect();
    return Math.ceil(Math.max(top - field.top, field.bottom - Math.min(bar.top, bottom), 0));
  });
}

async function centre(control: Locator): Promise<number> {
  const box = (await control.boundingBox())!;
  return Math.round(box.y + box.height / 2);
}

const dialogs = [
  {
    name: "access",
    confirm: "Open access",
    open: async (page: Page) => {
      await page.route("**/api/v1/postgres/access", (route) =>
        route.request().method() === "GET" ? route.fulfill({ json: { access } }) : route.fulfill(refused),
      );
      await page.goto("/settings");
      await page.getByRole("button", { name: "Open access" }).click();
      await page.getByLabel("Addresses, one per line").fill("198.51.100.4");
    },
  },
  {
    name: "free up",
    confirm: "Free up",
    open: async (page: Page) => {
      (await mockCare(page)).refuse = refused;
      await page.goto("/stats");
      await page.getByRole("button", { name: /^Free up/ }).click();
    },
  },
  {
    name: "fewer logs",
    confirm: "Delete old logs",
    open: async (page: Page) => {
      await page.route("**/api/v1/storage/logs", (route) => route.fulfill(refused));
      await page.goto("/settings");
      await page.getByRole("combobox", { name: "Server logs" }).selectOption("256");
    },
  },
] as const;

test.describe("the field with the focus is never under the buttons", { tag: "@browsers" }, () => {
  for (const { name, confirm, open } of dialogs) {
    for (const size of sizes) {
      test(`${name} at ${size.width}x${size.height}`, async ({ shellPage: page }) => {
        await page.setViewportSize(size);
        await open(page);
        const dialog = page.getByRole("dialog");
        await expect(dialog).toBeVisible();
        expect(await dialog.evaluate((node) => node.contains(document.activeElement))).toBe(true);
        await expect.poll(() => hidden(page), "when it opens").toBe(0);

        const password = dialog.getByLabel("Your Redgres password");
        for (const attempt of ["first", "second"]) {
          await password.fill("wrong");
          await password.press("Enter");
          await expect(dialog.getByRole("alert").filter({ hasText: "incorrect" })).toBeVisible();
          await expect(password).toBeFocused();
          await expect.poll(() => hidden(page), `after the ${attempt} refusal`).toBe(0);
        }
        // The two buttons belong together, whatever stands beside them.
        const cancel = await centre(dialog.getByRole("button", { name: "Cancel" }));
        expect(await centre(dialog.getByRole("button", { name: confirm, exact: false }))).toBe(cancel);
      });
    }
  }
});

test.describe("something grows above the field with the focus", { tag: "@browsers" }, () => {
  /** Makes the content above the password higher, as a longer list or text does. */
  const grow = (page: Page, by: number) =>
    page.getByRole("dialog").evaluate((dialog, height) => {
      const more = document.createElement("div");
      more.style.height = `${height}px`;
      dialog.querySelector("form")!.prepend(more);
    }, by);

  for (const size of sizes) {
    test(`it stays above the buttons, and is left alone when it was scrolled away, at ${size.width}x${size.height}`, async ({ shellPage: page }) => {
      await page.setViewportSize(size);
      await dialogs[1].open(page);
      const password = page.getByRole("dialog").getByLabel("Your Redgres password");
      await password.focus();
      for (const by of [40, 300, 600]) {
        await grow(page, by);
        await expect.poll(() => hidden(page), `${by}px more`).toBe(0);
      }
      // Again before the page has told that it scrolled for the first time.
      await grow(page, 40);
      await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => window.setTimeout(done))));
      await grow(page, 300);
      await expect.poll(() => hidden(page), "twice in a row").toBe(0);
      await expect(password).toBeFocused();
      // Whoever reads at the top is not pulled away from there. Nobody scrolls in the same frame in which
      // the content grew, so the page first gets to see its new height.
      await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
      const scrolled = () => page.getByRole("dialog").evaluate((dialog) => dialog.scrollTop);
      await page.getByRole("dialog").evaluate((dialog) => dialog.scrollTo(0, 0));
      await expect.poll(scrolled).toBe(0);
      await page.waitForTimeout(100);
      await grow(page, 50);
      await page.waitForTimeout(100);
      expect(await scrolled()).toBe(0);
    });
  }
});

test("a dialog opens at its top in a low window, and Tab goes on to its first control", { tag: "@browsers" }, async ({ shellPage: page }) => {
  await page.setViewportSize(sizes[1]);
  const dialog = page.getByRole("dialog");
  const top = () => dialog.evaluate((node) => node.scrollTop);
  await mockCare(page, null, null, false);
  await page.goto("/stats");
  await page.getByRole("button", { name: "Free up space" }).click();
  await expect(dialog).toBeFocused();
  expect(await top(), "the missing helper").toBe(0);
  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("button", { name: "Copy the command that adds the helper" })).toBeFocused();
  await expect.poll(() => hidden(page)).toBe(0);

  await page.route("**/api/v1/domain", (route) =>
    route.fulfill({
      json: {
        configured: true,
        zone: "example.com",
        hostname: "console.example.com",
        hostnames: { console: "console.example.com", db: "db.example.com", redis: "redis.example.com" },
        origin_ip: "203.0.113.10",
        dns_provider: "cloudflare",
        access: "allow",
        credential: "api_token",
        bootstrap_still_open: true,
        instructions: [],
      },
    }),
  );
  await page.goto("/domain");
  await page.getByRole("button", { name: "Disconnect domain" }).click();
  await expect(dialog).toBeFocused();
  expect(await top(), "the domain").toBe(0);
  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("textbox")).toBeFocused();
  await expect.poll(() => hidden(page)).toBe(0);
});

test("the keyboard of a phone covers neither the field nor the buttons of a dialog", { tag: "@browsers" }, async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await dialogs[1].open(page);
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Your Redgres password").focus();
  const edges = async () => {
    const [box, bar] = [await dialog.boundingBox(), await dialog.locator(".form-actions").boundingBox()];
    return [box!.y, Math.round(bar!.y + bar!.height)];
  };
  // Some push the page up as well, to show the field.
  for (const above of [0, 120]) {
    await leaveAboveKeyboard(page, 430, above);
    await expect.poll(async () => (await edges())[1], `${above}px up`).toBe(430 + above);
    expect((await edges())[0], `${above}px up`).toBeGreaterThanOrEqual(above);
    await expect.poll(() => hidden(page), `${above}px up`).toBe(0);
  }
  // Without the keyboard, and with only a bar of the browser, it ends at the window again.
  await leaveAboveKeyboard(page, 740);
  await expect.poll(async () => (await edges())[1]).toBe(800);
});

// About what an iPhone 15 and a Pixel 7 have left on their side.
for (const { width, height, left, above } of [
  { width: 734, height: 343, left: 135, above: 0 },
  { width: 734, height: 343, left: 135, above: 90 },
  { width: 863, height: 360, left: 150, above: 0 },
]) {
  test(
    `on a phone on its side the field is seen above the keyboard, with ${left} of ${height}px left from ${above}px on`,
    { tag: "@browsers" },
    async ({ shellPage: page }) => {
      await page.setViewportSize({ width, height });
      await dialogs[2].open(page);
      const dialog = page.getByRole("dialog");
      const password = dialog.getByLabel("Your Redgres password");
      await password.focus();
      await leaveAboveKeyboard(page, left, above);
      const inView = async (part: Locator, name: string) => {
        await expect
          .poll(async () => {
            const box = (await part.boundingBox())!;
            return Math.min(box.y - above, above + left - box.y - box.height);
          }, name)
          .toBeGreaterThanOrEqual(0);
        // And nothing lies over it.
        expect(
          await part.evaluate((node) => {
            const { left, top, width, height } = node.getBoundingClientRect();
            return [top + 2, top + height / 2, top + height - 2].every((y) => node.contains(document.elementFromPoint(left + width / 2, y)));
          }),
          name,
        ).toBe(true);
      };
      await page.keyboard.type("wrong");
      await inView(password, "the field");
      await inView(dialog.locator("label").filter({ hasText: "Your Redgres password" }), "its name");
      await page.keyboard.press("Enter");
      const refusal = dialog.getByRole("alert").filter({ hasText: "incorrect" });
      await expect(refusal).toBeVisible();
      await expect(password).toBeFocused();
      await inView(password, "the field after a refusal");
      await inView(refusal, "the refusal");
      // The buttons come after it.
      await dialog.evaluate((node) => node.scrollTo(0, node.scrollHeight));
      await inView(dialog.getByRole("button", { name: "Delete old logs" }), "the button");
      // Without the keyboard they stay in view again.
      await leaveAboveKeyboard(page, height);
      await dialog.evaluate((node) => node.scrollTo(0, 0));
      await expect(dialog.locator(".form-actions")).toHaveCSS("position", "sticky");
      expect(await hidden(page)).toBe(0);
    },
  );
}

test("no field makes a phone zoom into the page", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.route("**/api/v1/postgres/access", (route) => route.fulfill({ json: { access } }));
  await page.route("**/api/v1/terminal", (route) =>
    route.fulfill({ json: { terminal: { state: "ready", user: "root", host: "db1", wait_seconds: 0, session: null } } }),
  );
  await mockLogs(page);
  await mockOneKey(page);
  const fields = "input:not([type=checkbox], [type=radio], [hidden]), select, textarea:not(.xterm-helper-textarea)";
  const seen: Record<string, number[]> = {};
  async function measure(name: string) {
    await expect(page.locator(fields).first()).toBeVisible();
    seen[name] = await page.locator(fields).evaluateAll((all) => all.map((field) => parseFloat(getComputedStyle(field).fontSize)));
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), name).toBeLessThanOrEqual(0);
  }
  for (const path of ["/logs", "/redis/keys", "/terminal", "/settings"]) {
    await page.goto(path);
    await measure(path);
  }
  await page.getByRole("button", { name: "Open access" }).click();
  await measure("access dialog");
  await page.route("**/api/v1/session", (route) => route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "" } } }));
  await page.goto("/");
  await measure("sign-in");
  expect(Object.values(seen).flat().length).toBeGreaterThan(9);
  expect(Object.entries(seen).filter(([, all]) => all.some((font) => font < 16))).toEqual([]);
});

test("lists answer the pointer, and a button that waits does not", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.route("**/api/v1/postgres/access", (route) => route.fulfill({ json: { access: { ...access, open: true, applying: true } } }));
  await page.goto("/settings");
  const list = page.getByRole("combobox", { name: "Server logs" });
  await expect(list).toBeVisible();
  const border = () => list.evaluate((node) => getComputedStyle(node).borderTopColor);
  const calm = await border();
  await list.hover();
  await expect.poll(border).not.toBe(calm);

  const waiting = page.locator(".setting-row").filter({ hasText: "Access from other computers" }).getByRole("button", { name: "Change", exact: true });
  await expect(waiting).toHaveAttribute("aria-disabled", "true");
  const ground = () => waiting.evaluate((node) => getComputedStyle(node).backgroundColor);
  const before = await ground();
  await waiting.hover();
  await page.waitForTimeout(300);
  expect(await ground()).toBe(before);
});

test("links, choices, switches and search fields answer the pointer, and what is chosen stays the strongest", async ({ shellPage: page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.setViewportSize({ width: 1280, height: 800 });
  await mockLogs(page);
  const style = (control: Locator, name: string) => control.evaluate((node, property) => getComputedStyle(node).getPropertyValue(property), name);
  const answers = async (control: Locator, name: string) => {
    await page.mouse.move(640, 2);
    const calm = await style(control, name);
    await control.hover();
    await expect.poll(() => style(control, name), `${name} of ${await control.textContent()}`).not.toBe(calm);
  };
  await page.goto("/");
  await answers(page.getByRole("button", { name: "Live stats" }), "text-decoration-color");
  await page.goto("/settings");
  await answers(page.getByRole("combobox", { name: "Audit log" }), "border-top-color");
  await mockOneKey(page);
  await page.goto("/redis/keys");
  await answers(page.getByRole("searchbox", { name: "Search keys" }), "border-top-color");
  await page.goto("/logs");
  await answers(page.getByRole("searchbox", { name: "Find in this log" }), "border-top-color");
  const [chosen, other] = [page.locator(".log-levels label").first(), page.locator(".log-levels label").nth(1)];
  await answers(other, "background-color");
  // Between the row and the chosen one.
  const alpha = await style(other, "background-color");
  expect(alpha).not.toBe(await style(chosen, "background-color"));
  expect(await style(chosen, "background-color")).toBe("rgb(255, 255, 255)");
  await chosen.hover();
  expect(await style(chosen, "background-color")).toBe("rgb(255, 255, 255)");

  const names = ["postgres_row_edit", "postgres_row_delete"];
  await page.route("**/api/v1/settings/changes", (route) =>
    route.fulfill({ json: { switches: names.map((name, index) => ({ name, allowed: index === 0, set_by: "console" })) } }),
  );
  await page.goto("/settings");
  await answers(page.getByRole("switch", { name: "Change rows" }), "background-color");
  await answers(page.getByRole("switch", { name: "Delete rows" }), "background-color");
});

/** Whether two controls look different, for whoever sees only the colours of the system. */
async function look(control: Locator): Promise<string> {
  return (await control.screenshot()).toString("base64");
}

test.describe("in the colours of the system", () => {
  test.beforeEach(async ({ shellPage: page }) => {
    await page.emulateMedia({ forcedColors: "active", reducedMotion: "reduce" });
    await page.setViewportSize({ width: 1280, height: 800 });
  });

  test("a switch shows where it is, and whether it is on", async ({ shellPage: page }) => {
    const names = ["postgres_row_edit", "postgres_row_delete"];
    await page.route("**/api/v1/settings/changes", (route) =>
      route.fulfill({ json: { switches: names.map((name, index) => ({ name, allowed: index === 0, set_by: "console" })) } }),
    );
    await page.goto("/settings");
    const on = page.getByRole("switch", { name: "Change rows" });
    const off = page.getByRole("switch", { name: "Delete rows" });
    await expect(on).toBeChecked();
    await expect(off).not.toBeChecked();
    expect(await off.evaluate((node) => getComputedStyle(node).outlineStyle)).toBe("solid");
    const [ground, knobOff, knobOn] = await Promise.all([
      page.locator("body").evaluate((node) => getComputedStyle(node).backgroundColor),
      off.locator("span").evaluate((node) => getComputedStyle(node).backgroundColor),
      on.evaluate((node) => getComputedStyle(node).backgroundColor),
    ]);
    expect(knobOff).not.toBe(ground);
    expect(knobOn).not.toBe(ground);
  });

  test("what floats has an edge, and the word beside the mark has none", async ({ shellPage: page }) => {
    const edge = (panel: Locator) => panel.evaluate((node) => getComputedStyle(node).outlineStyle);
    await page.goto("/settings");
    expect(await edge(page.locator(".aggregate-health-copy"))).toBe("none");
    await page.getByRole("button", { name: "owner" }).click();
    expect(await edge(page.locator(".owner-dropdown"))).toBe("solid");
    expect(await edge(page.locator(".owner-initial"))).toBe("solid");
    await page.getByRole("menuitem", { name: "Change password" }).click();
    expect(await edge(page.getByRole("dialog"))).toBe("solid");
    await page.keyboard.press("Escape");
    await page.setViewportSize({ width: 360, height: 800 });
    await page.getByRole("button", { name: "Open menu" }).click();
    expect(await edge(page.locator(".nav-drawer"))).toBe("solid");
  });

  for (const colorScheme of ["light", "dark"] as const) {
    test(`a chosen segment differs from the others and can be read, ${colorScheme}`, async ({ shellPage: page }) => {
      await page.emulateMedia({ colorScheme, forcedColors: "active", reducedMotion: "reduce" });
      await mockLogs(page);
      await page.goto("/logs");
      await expect(page.getByRole("radio", { name: "All" })).toBeChecked();
      const labels = page.locator(".log-levels label");
      const grounds = await labels.evaluateAll((all) => all.map((label) => getComputedStyle(label).backgroundColor));
      expect(grounds).toHaveLength(3);
      expect(grounds[0]).not.toBe(grounds[1]);
      expect(grounds[1]).toBe(grounds[2]);
      const [chosen, system] = await labels.first().evaluate((label) => {
        const probe = document.body.appendChild(document.createElement("i"));
        probe.style.cssText = "forced-color-adjust: none; color: HighlightText; background: Highlight";
        const colors = [label, probe].map((node) => [getComputedStyle(node).color, getComputedStyle(node).backgroundColor]);
        probe.remove();
        return colors;
      });
      expect(chosen).toEqual(system);
      // The other rows of choices take the same rule. The pointer must not bring back a colour of the page.
      await labels.first().hover();
      expect(await labels.first().evaluate((label) => getComputedStyle(label).backgroundColor)).toBe(system[1]);
    });
  }

  test("the health mark is drawn, and each state has its own shape", async ({ shellPage: page }) => {
    await page.setViewportSize({ width: 768, height: 1024 });
    const mark = page.locator(".topbar-health .health-mark");
    const shapes: string[] = [];
    for (const redis of ["ok", "unavailable", "silent"]) {
      await page.route(/\/api\/v1\/status(\?.*)?$/, (route) =>
        redis === "silent"
          ? route.abort()
          : route.fulfill({
              json: {
                components: [
                  { id: "redgres_state", state: "ok" },
                  { id: "postgres_direct", state: "ok" },
                  { id: "pgbouncer", state: "ok" },
                  redis === "ok" ? { id: "redis", state: "ok" } : { id: "redis", state: "unavailable", reason: "unreachable" },
                  { id: "tool_links", state: "ok" },
                ],
                request_id: "a".repeat(32),
              },
            }),
      );
      await page.goto("/audit");
      await expect(page.locator(".topbar-health")).not.toContainText("Checking");
      shapes.push(await look(mark));
    }
    expect(new Set(shapes).size).toBe(3);
    const empty = await mark.evaluate((node) => {
      const { backgroundColor, borderTopWidth } = getComputedStyle(node);
      return backgroundColor === getComputedStyle(document.body).backgroundColor && parseFloat(borderTopWidth) === 0;
    });
    expect(empty).toBe(false);
  });
});

for (const forcedColors of ["none", "active"] as const) {
  test(`the filters of a log are readable on a phone, forced colours ${forcedColors}`, async ({ shellPage: page }) => {
    await page.emulateMedia({ forcedColors });
    await page.setViewportSize({ width: 360, height: 800 });
    await mockLogs(page);
    await page.goto("/logs");
    const search = page.getByPlaceholder("Find in this log");
    await expect(search).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    // The room a control has for its words, less their width. A list that the system draws keeps some for its arrow.
    const spare = (control: Locator) =>
      control.evaluate((node: HTMLInputElement | HTMLSelectElement) => {
        const style = getComputedStyle(node);
        const pen = document.createElement("canvas").getContext("2d")!;
        pen.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
        const words = node instanceof HTMLSelectElement ? node.selectedOptions[0].text : node.placeholder;
        const arrow = style.appearance === "auto" && node instanceof HTMLSelectElement ? 20 : 0;
        const sides = parseFloat(style.paddingLeft) + parseFloat(style.paddingRight) + 2 * parseFloat(style.borderLeftWidth);
        return node.getBoundingClientRect().width - sides - arrow - pen.measureText(words).width;
      });
    expect(await spare(search)).toBeGreaterThanOrEqual(0);
    expect(await spare(page.locator(".log-filters select"))).toBeGreaterThanOrEqual(0);
  });
}

/** The last sign of every line but the last one, as the browser has broken the text. */
async function lineEnds(text: Locator): Promise<string[]> {
  return text.evaluate((node) => {
    const ends: string[] = [];
    const walker = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
    let before = "";
    let line = NaN;
    for (let part = walker.nextNode(); part; part = walker.nextNode()) {
      for (let at = 0; at < part.textContent!.length; at++) {
        const range = document.createRange();
        range.setStart(part, at);
        range.setEnd(part, at + 1);
        const { top, width } = range.getBoundingClientRect();
        if (width === 0) {
          continue;
        }
        if (top > line + 4) {
          ends.push(before);
        }
        line = top;
        before = part.textContent![at];
      }
    }
    return ends;
  });
}

test("long commands and addresses are broken where they can be compared", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await mockCare(page, null, null, false);
  await page.goto("/updates");
  const command = await lineEnds(page.locator(".care-missing .command-line"));
  expect(command.length).toBeGreaterThan(1);
  expect(command.filter((sign) => !/[/ \w]/.test(sign))).toEqual([]);
  expect(await page.locator(".care-missing .command-line").evaluate((node) => node.textContent)).toMatch(/^curl .* --repair$/);

  await page.route("**/api/v1/postgres/access", (route) => route.fulfill({ json: { access } }));
  await page.goto("/settings");
  await page.getByRole("button", { name: "Open access" }).click();
  const address = await lineEnds(page.getByRole("button", { name: /^Your address/ }).locator(".identifier"));
  expect(address).toEqual([":"]);
});

test("the sign-in page starts at its top", async ({ shellPage: page }) => {
  await page.setViewportSize({ width: 360, height: 400 });
  await page.goto("/settings");
  await expect(page.getByRole("combobox", { name: "Audit log" })).toBeVisible();
  await page.evaluate(() => window.scrollTo(0, 600));
  await page.route("**/api/v1/storage/logs", (route) => route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "" } } }));
  await page.getByRole("combobox", { name: "Server logs" }).selectOption("5120");
  await expect(page.getByLabel("Username")).toBeFocused();
  await expect(page.locator(".brand-logo-login")).toBeInViewport({ ratio: 1 });
});
