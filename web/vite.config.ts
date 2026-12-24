import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    proxy: {
      // With the slash, because /api-keys is a page.
      "/api/": "http://127.0.0.1:8790",
    },
  },
  build: {
    outDir: "../internal/web/dist/app",
    emptyOutDir: true,
    assetsInlineLimit: 0,
    sourcemap: false,
    modulePreload: { polyfill: false },
  },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: "./src/test/setup.ts",
    testTimeout: 15_000,
    css: true,
    exclude: ["e2e/**", "node_modules/**", "dist/**"],
  },
});
