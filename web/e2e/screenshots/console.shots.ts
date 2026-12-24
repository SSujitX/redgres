import { mkdirSync, writeFileSync } from "node:fs";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test, type Page } from "@playwright/test";
import { answerConsole, now, terminalPassword } from "./data";

const themes = ["light", "dark"] as const;
const desktop = { width: 1440, height: 900 };
/** The website shows these on narrow screens, where nobody could read a desktop. */
const phone = { width: 390, height: 844 };

type Picture = {
  name: string;
  /** Also shown in README.md, the desktop only. */
  readme?: boolean;
  open: (page: Page) => Promise<void>;
};

async function openOrders(page: Page) {
  await page.goto("/postgres");
  await page.getByRole("list", { name: "Databases" }).getByRole("button", { name: /^shop/ }).click();
  await page.getByRole("region", { name: "Tables" }).getByRole("button", { name: /^orders/ }).click();
  await expect(page.getByRole("region", { name: "Rows for public.orders" }).getByText("SO-63418")).toBeVisible();
}

const pictures: Picture[] = [
  {
    name: "overview",
    readme: true,
    open: async (page) => {
      await page.goto("/");
      await expect(page.getByText("1,284")).toBeVisible();
      await expect(page.getByText("41.3 GB free")).toBeVisible();
    },
  },
  { name: "rows", readme: true, open: openOrders },
  {
    name: "keys",
    open: async (page) => {
      await page.goto("/redis/keys");
      await page.getByRole("button", { name: "shop:settings" }).click();
      await expect(page.getByRole("region", { name: "Key shop:settings" }).getByText("free-shipping-from")).toBeVisible();
      await page.evaluate(() => window.scrollTo(0, 0));
    },
  },
  {
    name: "probe-groups",
    open: async (page) => {
      await page.goto("/redis/keys");
      await expect(page.getByRole("button", { name: "shop:settings" })).toBeVisible();
      await page.evaluate(() => window.scrollTo(0, 0));
    },
  },
  {
    name: "probe-users",
    open: async (page) => {
      await page.goto("/redis");
      await page.waitForTimeout(1500);
    },
  },
  {
    name: "probe-databases",
    open: async (page) => {
      await page.goto("/postgres");
      await page.getByRole("list", { name: "Databases" }).getByRole("button", { name: /^shop/ }).click();
      await page.waitForTimeout(1500);
      await page.evaluate(() => window.scrollTo(0, 0));
    },
  },
  {
    name: "stats",
    readme: true,
    open: async (page) => {
      await page.goto("/stats");
      await expect(page.getByText("PgBouncer").first()).toBeVisible();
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
      await expect(page.getByText(/^duration: 518\.904 ms/)).toBeVisible();
    },
  },
  {
    name: "terminal",
    readme: true,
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
    open: async (page) => {
      await page.goto("/settings");
      await expect(page.getByText("198.51.100.24").first()).toBeVisible();
    },
  },
  {
    name: "backups",
    open: async (page) => {
      await page.goto("/system");
      await expect(page.getByRole("heading", { name: "Backups", exact: true })).toBeVisible();
      await expect(page.getByText("Passed")).toBeVisible();
    },
  },
];

const mostBytes = 250_000;
const root = new URL("../../../", import.meta.url);

function write(path: string, bytes: Buffer) {
  const file = fileURLToPath(new URL(path, root));
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, bytes);
}

/** Chromium writes WebP itself, so no other tool is needed. */
async function toWebp(page: Page, png: Buffer, quality: number): Promise<Buffer> {
  const base64 = await page.evaluate(
    async ([data, wanted]) => {
      const picture = new Image();
      picture.src = `data:image/png;base64,${data}`;
      await picture.decode();
      const canvas = document.createElement("canvas");
      canvas.width = picture.naturalWidth;
      canvas.height = picture.naturalHeight;
      canvas.getContext("2d")?.drawImage(picture, 0, 0);
      const blob = await new Promise<Blob | null>((done) => canvas.toBlob(done, "image/webp", wanted));
      const bytes = new Uint8Array(await blob!.arrayBuffer());
      let text = "";
      for (let at = 0; at < bytes.length; at += 32_768) {
        text += String.fromCharCode(...bytes.subarray(at, at + 32_768));
      }
      return btoa(text);
    },
    [png.toString("base64"), quality] as const,
  );
  return Buffer.from(base64, "base64");
}

for (const theme of themes) {
  for (const size of [desktop, phone]) {
    for (const { name, readme, open } of pictures) {
      const file = `${size === phone ? "phone-" : ""}${name}-${theme}`;
      test(file, async ({ browser, baseURL }) => {
        const context = await browser.newContext({
          baseURL,
          viewport: size,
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

        const encoder = await context.newPage();
        let quality = 0.9;
        let webp = await toWebp(encoder, png, quality);
        while (webp.length > mostBytes && quality > 0.6) {
          quality -= 0.05;
          webp = await toWebp(encoder, png, quality);
        }
        expect(webp.length, "bytes of the picture").toBeLessThanOrEqual(mostBytes);
        write(`site/assets/screens/${file}.webp`, webp);
        if (readme && size === desktop) {
          write(`docs/images/${file}.webp`, webp);
        }
        await context.close();
      });
    }
  }
}
