import { mkdirSync, writeFileSync } from "node:fs";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test, type Page } from "@playwright/test";
import { answerConsole, newDatabase, now, signedOut, terminalPassword, updatesWait } from "./data";
import { toWebp } from "./webp";

const themes = ["light", "dark"] as const;
const desktop = { width: 1440, height: 900 };
/** The website shows these on narrow screens, where nobody could read a desktop. */
const phone = { width: 390, height: 844 };

type Picture = {
  name: string;
  /** The website has no place for it. */
  readmeOnly?: true;
  /** The height on a desktop, where the best of the page comes further down. It ends below a whole row. */
  tall?: number;
  open: (page: Page) => Promise<void>;
};

async function openShop(page: Page) {
  await page.goto("/postgres");
  await page
    .getByRole("list", { name: "Databases" })
    .getByRole("button", { name: /^bookshop/ })
    .click();
  await expect(page.getByRole("region", { name: "Tables" }).getByRole("button", { name: /^orders/ })).toBeVisible();
}

const pictures: Picture[] = [
  {
    name: "overview",
    tall: 1238,
    open: async (page) => {
      await page.goto("/");
      await expect(page.getByText("1,284")).toBeVisible();
      await expect(page.getByText("41.3 GB free")).toBeVisible();
      await expect(page.getByText(/^Last sign-in: yesterday, 15:24/)).toBeVisible();
    },
  },
  {
    name: "database",
    open: async (page) => {
      await openShop(page);
      await expect(page.getByText("db.example.com:6432")).toBeVisible();
      await page.evaluate(() => window.scrollTo(0, 0));
    },
  },
  {
    name: "rows",
    open: async (page) => {
      await openShop(page);
      await page
        .getByRole("region", { name: "Tables" })
        .getByRole("button", { name: /^orders/ })
        .click();
      await expect(page.getByRole("region", { name: "Rows for public.orders" }).getByText("SO-63418")).toBeVisible();
    },
  },
  {
    name: "extensions",
    open: async (page) => {
      await page.goto("/postgres/extensions");
      await expect(page.getByText("8 extensions are on in your databases.")).toBeVisible();
      await expect(page.getByText(/^Not installed\. Version 3\.7\.1 for PostgreSQL 19, 38 packages, 54\.2\sMB\.$/)).toBeVisible();
    },
  },
  {
    name: "activity",
    tall: 1212,
    open: async (page) => {
      await page.goto("/postgres/activity");
      await expect(page.getByText("1 connection keeps 1 other waiting.")).toBeVisible();
      await expect(page.getByText("page_views", { exact: true })).toBeVisible();
      await expect(page.getByText(/^SELECT page, count/)).toBeVisible();
    },
  },
  {
    name: "keys",
    open: async (page) => {
      await page.goto("/redis/keys");
      await expect(page.getByText("mailing:queue")).toBeVisible();
      await expect(page.getByText("9,377")).toBeVisible();
    },
  },
  {
    name: "redis-user",
    tall: 980,
    open: async (page) => {
      await page.goto("/redis");
      await page.getByRole("button", { name: /^mailing_queue/ }).click();
      const details = page.getByRole("region", { name: "ACL user details" });
      await expect(details.getByText("redgres-redis:6379")).toBeVisible();
      await expect(details.getByText("1,508 keys")).toBeVisible();
      await expect(details.getByRole("button", { name: "Allow zadd" })).toBeVisible();
      await page.evaluate(() => window.scrollTo(0, 0));
    },
  },
  {
    name: "stats",
    tall: 1290,
    open: async (page) => {
      await page.goto("/stats");
      await expect(page.getByText("PgBouncer").first()).toBeVisible();
    },
  },
  {
    name: "backups",
    tall: 936,
    open: async (page) => {
      await page.goto("/backups");
      await expect(page.locator(".backup-list > li")).toHaveCount(9);
    },
  },
  {
    name: "restore",
    readmeOnly: true,
    tall: 880,
    open: async (page) => {
      await page.goto("/backups");
      await page
        .locator(".backup-list > li")
        .first()
        .getByRole("button", { name: /^Restore/ })
        .click();
      const dialog = page.getByRole("dialog", { name: "Restore from a backup" });
      await dialog.getByLabel("What", { exact: true }).selectOption("bookshop");
      await expect(dialog.getByRole("radio", { name: "Beside the present database" })).toBeVisible();
    },
  },
  {
    name: "logs",
    open: async (page) => {
      await page.goto("/logs");
      const list = page.getByRole("navigation", { name: "Logs" });
      const choice = page.getByRole("combobox", { name: "Log" });
      await expect(list.or(choice)).toBeVisible();
      if (await choice.isVisible()) {
        await choice.selectOption({ label: "Database server" });
      } else {
        await list.getByRole("button", { name: "Database server" }).click();
      }
      await expect(page.getByText(/duration: 11791\.402 ms/)).toBeVisible();
    },
  },
  {
    name: "terminal",
    open: async (page) => {
      await page.goto("/terminal");
      await page.getByLabel("Your Redgres password").fill(terminalPassword);
      await page.keyboard.press("Enter");
      await expect(page.locator(".xterm-rows")).toContainText(/Mounted on|UTC 2026/);
      await page.getByRole("button", { name: "Commands" }).click();
      await expect(page.locator(".terminal-commands")).toBeVisible();
    },
  },
  {
    name: "api",
    open: async (page) => {
      await page.goto("/api-keys");
      await expect(page.getByText("deploy pipeline")).toBeVisible();
      // Otherwise the picture depends on the computer that makes it.
      await page.getByRole("radio", { name: "macOS or Linux" }).check({ force: true });
      await page.evaluate(() => window.scrollTo(0, 0));
    },
  },
  {
    name: "settings",
    tall: 930,
    open: async (page) => {
      await page.goto("/settings");
      await expect(page.getByText("198.51.100.24").first()).toBeVisible();
    },
  },
  {
    name: "alerts",
    open: async (page) => {
      await page.goto("/settings");
      const title = page.getByRole("heading", { name: "Alerts", exact: true });
      await expect(page.getByText("E-mail to admin@example.com")).toBeVisible();
      await expect(page.getByText("https://hc-ping.com/…9c1e")).toBeVisible();
      await title.evaluate((heading) => heading.scrollIntoView({ block: "start" }));
    },
  },
  {
    name: "sign-in",
    readmeOnly: true,
    open: async (page) => {
      await signedOut(page);
      await page.goto("/");
      await page.getByLabel("Username").fill("admin");
      await page.getByLabel("Password", { exact: true }).fill(terminalPassword);
      await expect(page.getByRole("button", { name: "Sign in" })).toBeEnabled();
    },
  },
  {
    name: "setup",
    readmeOnly: true,
    open: async (page) => {
      await signedOut(page);
      await page.goto(`/setup#${"0".repeat(43)}`);
      await expect(page.getByRole("button", { name: "Create account" })).toBeVisible();
      await page.getByLabel("Password", { exact: true }).fill(terminalPassword);
      await expect(page.getByText("Long enough.", { exact: true })).toBeVisible();
    },
  },
  {
    name: "new-database",
    readmeOnly: true,
    open: async (page) => {
      await page.goto("/postgres");
      await page.getByRole("button", { name: "Create database" }).first().click();
      const dialog = page.getByRole("dialog");
      await dialog.getByLabel("Database name").fill(newDatabase);
      await expect(dialog.getByLabel("Project user")).toHaveValue(`app_${newDatabase}`);
    },
  },
  {
    name: "containers",
    readmeOnly: true,
    tall: 950,
    open: async (page) => {
      await page.goto("/redis");
      await page.getByRole("button", { name: /^mailing_queue/ }).click();
      const details = page.getByRole("region", { name: "ACL user details" });
      await expect(details.getByText("1,508 keys")).toBeVisible();
      await details.getByText("Connect a container").click();
      await expect(details.getByText("external: true")).toBeVisible();
      await page.evaluate(() => window.scrollTo(0, 0));
    },
  },
  {
    name: "copies",
    readmeOnly: true,
    tall: 1300,
    open: async (page) => {
      await page.goto("/backups");
      await page.getByRole("button", { name: "Change the place" }).click();
      await expect(page.getByRole("dialog").getByLabel("Bucket", { exact: true })).toHaveValue("agency-backups");
    },
  },
  {
    name: "updates",
    readmeOnly: true,
    tall: 1300,
    open: async (page) => {
      await updatesWait(page);
      await page.goto("/updates");
      await expect(page.getByText("libssl3t64")).toBeVisible();
    },
  },
  {
    name: "domain",
    readmeOnly: true,
    tall: 940,
    open: async (page) => {
      await page.goto("/domain");
      await expect(page.getByText("Certificate valid until 18 March 2027")).toBeVisible();
    },
  },
  {
    name: "audit",
    readmeOnly: true,
    open: async (page) => {
      await page.goto("/audit");
      await expect(page.getByRole("table").getByText("backup.copies")).toBeVisible();
    },
  },
  {
    name: "documentation",
    readmeOnly: true,
    open: async (page) => {
      await page.goto("/docs");
      await page
        .getByRole("button", { name: /^Connect an application to PostgreSQL/ })
        .first()
        .click();
      await expect(page.getByRole("heading", { name: "Connect an application to PostgreSQL" })).toBeVisible();
    },
  },
  {
    name: "search",
    readmeOnly: true,
    open: async (page) => {
      await page.goto("/");
      await expect(page.getByText("1,284")).toBeVisible();
      await page.keyboard.press("/");
      await page.keyboard.type("mail");
      await expect(page.getByRole("dialog").getByText("mailing_queue")).toBeVisible();
    },
  },
];

const mostBytes = 220_000;
const root = new URL("../../../", import.meta.url);

function write(path: string, bytes: Buffer) {
  const file = fileURLToPath(new URL(path, root));
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, bytes);
}

for (const theme of themes) {
  for (const size of [desktop, phone]) {
    for (const { name, readmeOnly, tall, open } of pictures) {
      if (readmeOnly && size === phone) {
        continue;
      }
      const file = `${size === phone ? "phone-" : ""}${name}-${theme}`;
      test(file, async ({ browser, baseURL }) => {
        const context = await browser.newContext({
          baseURL,
          viewport: size === desktop ? { ...desktop, height: tall ?? desktop.height } : size,
          deviceScaleFactor: 2,
          colorScheme: theme,
          reducedMotion: "reduce",
          hasTouch: size === phone,
          isMobile: size === phone,
          locale: "en-GB",
          timezoneId: "UTC",
        });
        const page = await context.newPage();
        await page.clock.setFixedTime(now);
        const unknown = await answerConsole(page);
        await open(page);
        await page.evaluate(() => document.fonts.ready);
        // Nothing of the pointer or of the keyboard belongs in the picture.
        await page.mouse.move(0, 0);
        await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
        const png = await page.screenshot({ animations: "disabled", caret: "hide" });
        expect(unknown).toEqual([]);

        const webp = await toWebp(await context.newPage(), png);
        expect(webp.length, "bytes of the picture").toBeLessThanOrEqual(mostBytes);
        if (!readmeOnly) {
          write(`site/assets/screens/${file}.webp`, webp);
        }
        // The README shows the desktop only.
        if (size === desktop) {
          write(`docs/images/${file}.webp`, webp);
        }
        await context.close();
      });
    }
  }
}
