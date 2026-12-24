import { fileURLToPath } from "node:url";
import { test } from "@playwright/test";

/** The picture that chats and social networks show beside a link to the website. It contains the overview, so it comes last. */
test("og", async ({ browser }) => {
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 }, colorScheme: "light" });
  await page.goto(new URL("preview.html", import.meta.url).href);
  await page.evaluate(async () => {
    await document.fonts.ready;
    await Promise.all([...document.images].map((image) => image.decode()));
  });
  await page.screenshot({ path: fileURLToPath(new URL("../../../site/assets/og.png", import.meta.url)) });
  await page.close();
});
