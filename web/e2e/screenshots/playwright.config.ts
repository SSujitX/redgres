/**
 * Makes the published pictures of the console. Not a test: `bun run test:e2e` does not run it, because it looks for
 * files that end in .spec.ts. README.md in this folder says how to use it.
 */
import { defineConfig } from "@playwright/test";

const port = Number(process.env.SCREENSHOTS_PORT || 8792);
// A console that is served already, instead of a new build.
const running = process.env.SCREENSHOTS_URL;
const address = running || `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: ".",
  projects: [
    { name: "console", testMatch: "console.shots.ts" },
    { name: "preview", testMatch: ["preview.shots.ts", "phones.shots.ts"], dependencies: ["console"] },
  ],
  outputDir: "../../test-results/screenshots",
  fullyParallel: true,
  workers: 3,
  reporter: "line",
  timeout: 60_000,
  use: {
    baseURL: address,
    browserName: "chromium",
    // Another build of Chromium than the one Playwright installs.
    launchOptions: {
      executablePath: process.env.SCREENSHOTS_CHROMIUM || undefined,
      // Without it Chromium on Linux moves every letter to a whole pixel, and words run together.
      args: ["--font-render-hinting=none"],
    },
    locale: "en-GB",
    timezoneId: "UTC",
    contextOptions: { reducedMotion: "reduce" },
  },
  webServer: running
    ? undefined
    : {
        command: `bun run build && bun run preview ${port}`,
        cwd: "../..",
        url: address,
        reuseExistingServer: false,
        timeout: 180_000,
      },
});
