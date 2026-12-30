import { fileURLToPath } from "node:url";
import { writeFileSync } from "node:fs";
import { test } from "@playwright/test";
import { toWebp } from "./webp";

const shown = ["overview", "backups", "stats"];

/** Three phones side by side for the README, from the pictures of the website. */
for (const theme of ["light", "dark"] as const) {
  test(`phones-${theme}`, async ({ browser }) => {
    const context = await browser.newContext({ viewport: { width: 1440, height: 832 }, deviceScaleFactor: 2, colorScheme: theme });
    const page = await context.newPage();
    await page.goto(new URL("phones.html", import.meta.url).href);
    await page.evaluate(
      async (sources) => {
        document.body.replaceChildren(...sources.map((source) => Object.assign(new Image(), { src: source })));
        await Promise.all([...document.images].map((image) => image.decode()));
      },
      shown.map((name) => `../../../site/assets/screens/phone-${name}-${theme}.webp`),
    );
    const png = await page.screenshot({ omitBackground: true });
    const webp = await toWebp(await context.newPage(), png);
    writeFileSync(fileURLToPath(new URL(`../../../docs/images/phones-${theme}.webp`, import.meta.url)), webp);
    await context.close();
  });
}
