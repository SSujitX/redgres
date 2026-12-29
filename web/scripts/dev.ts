/** `bun run dev`: the page with changes that appear at once, before a Redgres that runs at 127.0.0.1:8790. */
import { watch } from "node:fs";
import { utimes } from "node:fs/promises";
import { join } from "node:path";
import page from "../index.html";
import { toBackend, websocket } from "./backend";

const server = Bun.serve({
  hostname: "127.0.0.1",
  port: 5173,
  development: true,
  maxRequestBodySize: Infinity,
  routes: {
    // With the slash, because /api-keys is a page.
    "/api/*": toBackend,
    "/assets/*": async (request) => {
      const file = Bun.file(join(import.meta.dir, "../public", new URL(request.url).pathname));
      return (await file.exists()) ? new Response(file) : new Response(null, { status: 404 });
    },
    "/*": page,
  },
  websocket,
});
console.log(`The page: ${server.url}`);

// On Windows git takes a file away and writes it anew. When Bun reads it in between, it can miss that the file is back,
// and the page stays blank until the next change. So a file that came back gets a new date.
if (process.platform === "win32") {
  const back = new Set<string>();
  let soon: Timer | undefined;
  // The first is for index.html.
  for (const folder of ["..", "../src"]) {
    const whole = join(import.meta.dir, folder);
    watch(whole, { recursive: folder === "../src" }, (event, name) => {
      if (event !== "rename" || !name) return;
      back.add(join(whole, name));
      clearTimeout(soon);
      soon = setTimeout(() => {
        // It fails for one that did not come back.
        for (const file of back) utimes(file, new Date(), new Date()).catch(() => {});
        back.clear();
      }, 300);
    });
  }
}
