/**
 * Everything the console can show (views.ts), on a phone with a finger and on a desk with a mouse, in light and in dark:
 * the rules of WCAG 2.2 A and AA, nothing sideways and no text cut, also at 200 % and 400 % zoom, and all of it with the
 * keyboard alone.
 */
import { expect, test, type Page } from "@playwright/test";
import { atFocus, cutText, outOfLine, shortened, sideways, unreached, violations } from "./accessibility";
import { console_, doors, views, type View } from "./views";

const phone = { width: 320, height: 640 };
const desk = { width: 1280, height: 800 };
/** What is left of the desk at 200 % and at 400 % zoom. */
const zoomed = [
  { width: 640, height: 400 },
  { width: 320, height: 400 },
];

/** What was opened last, or the page. */
const front = "body, [role=dialog], [role=alertdialog]";

/** Colors and places count once nothing moves any more. */
const settled = (page: Page) =>
  page.evaluate(async () => {
    await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)));
    await Promise.all(
      document
        .getAnimations()
        .filter((one) => one.timeline instanceof DocumentTimeline && one.effect?.getComputedTiming().endTime !== Infinity)
        .map((one) => one.finished.catch(() => {})),
    );
  });

async function fits(page: Page, size: { width: number; height: number }) {
  await page.setViewportSize(size);
  await settled(page);
  expect.soft(await page.evaluate(sideways), `sideways at ${size.width}`).toBe(0);
  expect.soft(await page.evaluate(cutText, shortened), `text at ${size.width}`).toEqual([]);
  expect.soft(await page.evaluate(outOfLine), `edges at ${size.width}`).toEqual([]);
}

/** Goes everywhere with Tab: from where the focus is to the end, and from the start to where it was. */
async function walk(page: Page) {
  await page.addStyleTag({ content: "* { transition: none !important }" });
  const wrong: string[] = [];
  for (let steps = 0, ends = 0; steps < 1000 && ends < 2; steps += 1) {
    await page.keyboard.press("Tab");
    const at = await page.evaluate(atFocus);
    wrong.push(...at.wrong);
    ends = at.end ? ends + 1 : 0;
  }
  expect.soft(wrong, "where Tab goes").toEqual([]);
  expect.soft(await page.evaluate(unreached, front), "where Tab does not go").toEqual([]);
}

function check(size: { width: number; height: number }, all: View[], before: (page: Page) => Promise<unknown>) {
  for (const { name, open, shell, long, only } of all) {
    if (only && size !== phone) {
      continue;
    }
    test(`${name}, ${size.width} px`, async ({ page }) => {
      test.setTimeout(long ? 180_000 : 60_000);
      await page.setViewportSize(size);
      await page.emulateMedia({ colorScheme: "light", reducedMotion: "reduce" });
      await before(page);
      const opener = await open(page);
      await fits(page, size);
      for (const small of size === desk ? zoomed : []) {
        await fits(page, small);
      }
      // So high that no bar lies over a part of the page: whatever is below one now can be scrolled away from it.
      await page.setViewportSize({ width: size.width, height: 4000 });
      await page.evaluate(() => window.scrollTo(0, 0));
      for (const colorScheme of ["light", "dark"] as const) {
        await page.emulateMedia({ colorScheme });
        await settled(page);
        expect.soft(await violations(page), colorScheme).toEqual([]);
      }
      await page.setViewportSize(size);
      if (!shell && !(await page.getByRole("menu").isVisible())) {
        await walk(page);
      }
      if (opener) {
        const windows = page.locator("[role=dialog], [role=menu]");
        await page.keyboard.press("Escape");
        // What was typed, or is shown only once, does not go without a question.
        const discard = page
          .getByRole("dialog")
          .last()
          .getByRole("button", { name: /^(Discard|Close)$/ });
        if (await discard.isVisible()) {
          await discard.click();
        }
        await expect(windows.filter({ visible: true })).toHaveCount(0);
        await expect(opener).toBeFocused();
      }
    });
  }
}

for (const size of [phone, desk]) {
  test.describe(size === phone ? "on a phone" : "on a desk", () => {
    test.use({ hasTouch: size === phone });
    test.describe("before the console", () => check(size, doors, async () => {}));
    test.describe("in the console", () => check(size, views, console_));
  });
}
