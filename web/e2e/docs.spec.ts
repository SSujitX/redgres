import type { Locator, Page } from "@playwright/test";
import { cutByTheBar, test, expect } from "./e2e-fixtures";

const sizes = [
  { width: 360, height: 800 },
  { width: 768, height: 1024 },
  { width: 1024, height: 768 },
  { width: 1280, height: 800 },
  { width: 1600, height: 1000 },
];

const entry = (page: Page, id: string) => page.locator(`[data-article="${id}"]`);
const title = (page: Page) => page.getByRole("heading", { level: 1 });

/** Below 1024px the contents and an article alternate. */
async function openArticle(page: Page, id: string) {
  await expect(title(page).first()).toBeVisible();
  if (!(await entry(page, id).isVisible())) {
    await page.getByRole("button", { name: "Back to documentation" }).click();
  }
  await entry(page, id).click();
  await expect(page.getByRole("region", { name: "Article" })).toBeVisible();
}

test.describe("documentation", () => {
  for (const size of sizes) {
    test(`no article scrolls sideways or cuts anything off at ${size.width}px`, async ({ shellPage: page }) => {
      await page.setViewportSize(size);
      await page.goto("/docs");
      await expect(title(page)).toHaveText("Documentation");
      const ids = await page
        .locator("[data-article]")
        .evaluateAll((entries) => entries.map((item) => (item as HTMLElement).dataset.article ?? ""));
      expect(ids.length).toBeGreaterThan(20);
      expect(await outside(page)).toEqual([]);
      for (const id of ids) {
        await openArticle(page, id);
        expect(await outside(page), id).toEqual([]);
      }
    });
  }

  test("the top bar cuts through nothing above what a link leads to", async ({ shellPage: page }) => {
    test.slow(); // four hundred places, each measured for itself
    for (const width of [360, 1280]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto("/docs");
      for (const id of ["commands", "postgres-connect"]) {
        await openArticle(page, id);
        const targets = page.locator(".doc-article h2[id], .doc-command[id]");
        expect(await targets.count(), id).toBeGreaterThan(2);
        for (const target of await targets.all()) {
          const reached = await target.evaluate((node) => {
            node.scrollIntoView({ block: "start" });
            // One of the last cannot come up to the bar.
            return window.scrollY < document.documentElement.scrollHeight - window.innerHeight - 1;
          });
          if (reached) {
            expect(await cutByTheBar(target), `${id} at ${width}px`).toEqual([]);
          }
        }
      }
    }
  });

  test("contents stay beside the article from 1024px, and alternate with it below", async ({ shellPage: page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/docs");
    await openArticle(page, "glossary");
    await expect(entry(page, "glossary")).toBeInViewport();
    await page.mouse.move(700, 500);
    await page.mouse.wheel(0, 4000);
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(300);
    await expect(entry(page, "glossary")).toBeInViewport();
    await expect(page.getByRole("button", { name: "Back to documentation" })).toBeHidden();

    await page.setViewportSize({ width: 768, height: 1024 });
    await expect(entry(page, "glossary")).toBeHidden();
    await page.getByRole("button", { name: "Back to documentation" }).click();
    await expect(entry(page, "glossary")).toBeFocused();
  });

  test("back, forward and reload keep the place, and the address never names the article", async ({ shellPage: page }) => {
    await page.goto("/docs");
    await openArticle(page, "backups");
    await expect(title(page)).toHaveText("Backups");
    await page.getByRole("region", { name: "Article" }).getByRole("button", { name: "Bring back a database" }).last().click();
    await expect(title(page)).toHaveText("Bring back a database");
    await page.goBack();
    await expect(title(page)).toHaveText("Backups");
    await page.goForward();
    await expect(title(page)).toHaveText("Bring back a database");
    await page.reload();
    await expect(title(page)).toHaveText("Bring back a database");
    expect(new URL(page.url()).pathname + new URL(page.url()).search + new URL(page.url()).hash).toBe("/docs");
    await page.goBack();
    await page.goBack();
    await expect(title(page)).toHaveText("Documentation");
  });

  test("copies a command with all its lines", async ({ shellPage: page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await page.goto("/docs");
    await openArticle(page, "logs");
    const block = page.locator(".doc-command").filter({ hasText: "Make the console log more" });
    await block.getByRole("button", { name: "Copy: Make the console log more" }).click();
    await expect(block.getByRole("status")).toHaveText("Copied");
    const copied = await page.evaluate(() => navigator.clipboard.readText());
    expect(copied.replace(/\r\n/g, "\n")).toBe(
      [
        "sed -i '/^REDGRES_LOG_LEVEL=/d' /etc/redgres/redgres.env",
        "printf 'REDGRES_LOG_LEVEL=debug\\n' >> /etc/redgres/redgres.env",
        "systemctl restart redgres.service",
      ].join("\n"),
    );
  });

  test("filters all commands, and Search leads to one of them", async ({ shellPage: page }) => {
    await page.goto("/docs");
    await openArticle(page, "commands");
    await page.getByRole("searchbox", { name: "Filter commands" }).fill("ufw status");
    const commands = page.getByRole("region", { name: "Article" }).getByRole("heading", { level: 3 });
    await expect(commands).toHaveCount(2);
    await expect(page.getByText("2 commands match")).toBeVisible();

    await page.keyboard.press("Tab");
    await page.keyboard.press("/");
    await page.getByLabel("Search pages, databases, and ACL users").fill("restart redis");
    await page.getByRole("dialog", { name: "Search" }).getByRole("button", { name: "Restart Redis Command" }).click();
    const found = page.locator("#command-redis-restart");
    await expect(found).toBeFocused();
    await expect(found).toBeInViewport({ ratio: 1 });
    await expect(page.getByRole("searchbox", { name: "Filter commands" })).toHaveValue("");
  });

  test("a heading in the list goes to its place below the top bar", async ({ shellPage: page }) => {
    await page.setViewportSize({ width: 1600, height: 1000 });
    await page.goto("/docs");
    await openArticle(page, "postgres-connect");
    const list = page.getByRole("navigation", { name: "In this article" });
    await list.getByRole("button", { name: "Examples" }).click();
    const heading = page.getByRole("heading", { level: 2, name: "Examples" });
    await expect(heading).toBeFocused();
    await expect(heading).toBeInViewport({ ratio: 1 });
    const bar = await page.locator(".topbar").boundingBox();
    expect((await heading.boundingBox())!.y).toBeGreaterThanOrEqual(bar!.y + bar!.height);
    await expect(list.getByRole("button", { name: "Examples" })).toBeInViewport();
  });

  test("the open article stands above the fade of the list", async ({ shellPage: page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/docs");
    await openArticle(page, "first-steps");
    const hidden = await page.locator(".docs-index").evaluate(async (list) => {
      const wrong: string[] = [];
      for (const entry of [...list.querySelectorAll<HTMLElement>("[data-article]")].reverse()) {
        list.scrollTop = 0;
        entry.click();
        await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)));
        const below = list.scrollHeight - list.clientHeight - list.scrollTop;
        const over = entry.getBoundingClientRect().bottom - (list.getBoundingClientRect().bottom - Math.min(40, below));
        if (entry.getAttribute("aria-current") !== "true" || over > 0) {
          wrong.push(`${entry.dataset.article}: ${over}`);
        }
      }
      return wrong;
    });
    expect(hidden).toEqual([]);
  });

  test("no name in a command is cut at the end of a line", async ({ shellPage: page }) => {
    for (const width of [360, 1280]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto("/docs");
      for (const id of ["postgres-connect", "backups", "restore", "open-backup-file", "restore-by-hand", "commands"]) {
        await openArticle(page, id);
        expect(await cutNames(page.locator(".doc-article .command-text")), `${id} at ${width}px`).toEqual([]);
      }
    }
  });

  test.describe("on a phone", () => {
    test.use({ hasTouch: true, viewport: { width: 360, height: 800 } });

    test("everything to press is large enough", async ({ shellPage: page }) => {
      await page.goto("/docs");
      for (const id of ["backups", "commands"]) {
        await openArticle(page, id);
        const small = await page
          .locator(".doc-article button:not(.doc-link), .doc-article input")
          .evaluateAll((items) =>
            items
              .map((item) => ({ name: item.getAttribute("aria-label") ?? item.textContent, height: item.getBoundingClientRect().height }))
              .filter((item) => item.height > 0 && item.height < 44),
          );
        expect(small, id).toEqual([]);
      }
    });

    test("a link in a text has the room of a finger around it", async ({ shellPage: page }) => {
      await page.goto("/docs");
      await openArticle(page, "backups");
      const reach = await page.locator(".doc-article .doc-link").evaluateAll((links) =>
        links.map((link) => {
          link.scrollIntoView({ block: "center" });
          const box = link.getBoundingClientRect();
          const middle = (box.top + box.bottom) / 2;
          return [middle - 20, middle + 20].every((y) => document.elementFromPoint(box.left + 6, y) === link);
        }),
      );
      expect(reach.length).toBeGreaterThan(0);
      expect(reach).not.toContain(false);
    });
  });
});

/**
 * The places where a line ends inside a name: between two letters, digits or `_`, or after a hyphen between two of them.
 * A name after a slash, an equals sign and the like begins the next line.
 */
function cutNames(commands: Locator): Promise<string[]> {
  return commands.evaluateAll((all) =>
    all.flatMap((command) =>
      [...command.children].flatMap((line) => {
        const cut: string[] = [];
        const walker = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
        let before = "";
        let bottom = NaN;
        for (let part = walker.nextNode(); part; part = walker.nextNode()) {
          for (let at = 0; at < part.textContent!.length; at++) {
            const range = document.createRange();
            range.setStart(part, at);
            range.setEnd(part, at + 1);
            const box = range.getBoundingClientRect();
            if (box.width === 0) {
              continue;
            }
            const sign = part.textContent![at];
            if (box.top >= bottom - 2 && /\w-?$/.test(before) && /\w/.test(sign)) {
              cut.push(`${before.slice(-20)}\u23ce${sign}`);
            }
            before += sign;
            bottom = box.bottom;
          }
        }
        return cut;
      }),
    ),
  );
}

/** What sticks out of the page, or is cut off in its own box. */
function outside(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const width = document.documentElement.clientWidth;
    const wrong: string[] = [];
    if (document.documentElement.scrollWidth > width) {
      wrong.push(`page is ${document.documentElement.scrollWidth} wide`);
    }
    for (const element of document.querySelectorAll<HTMLElement>(".docs-page *")) {
      const box = element.getBoundingClientRect();
      if (box.width <= 1 || getComputedStyle(element).position === "absolute") {
        continue;
      }
      if (box.left < -1 || box.right > width + 1) {
        wrong.push(`${element.tagName} ${element.className}: ${element.textContent?.slice(0, 40)}`);
      }
      if (element.matches("code, table, button") && getComputedStyle(element).display !== "inline" && element.scrollWidth > element.clientWidth + 1) {
        wrong.push(`cut off: ${element.tagName} ${element.textContent?.slice(0, 40)}`);
      }
    }
    return wrong;
  });
}
