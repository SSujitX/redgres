import { defineConfig, devices } from "@playwright/test";

export default defineConfig({
  testDir: "./e2e",
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  use: {
    baseURL: "http://127.0.0.1:8791",
    trace: "on-first-retry",
  },
  webServer: {
    command: "npm run build && npx vite preview --host 127.0.0.1 --port 8791 --strictPort",
    url: "http://127.0.0.1:8791",
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
  },
  projects: [
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"] },
    },
    // Only when they are asked for, because each needs a browser of its own: docs/TESTING.md, "Other browsers".
    ...(process.env.E2E_BROWSERS
      ? [
          { name: "firefox", grep: /@browsers/, use: { ...devices["Desktop Firefox"] } },
          { name: "webkit", grep: /@browsers/, use: { ...devices["Desktop Safari"] } },
          { name: "iphone", grep: /@browsers/, use: { ...devices["iPhone 15"] } },
        ]
      : []),
  ],
});
