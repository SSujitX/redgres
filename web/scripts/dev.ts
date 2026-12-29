/** `bun run dev`: the page with changes that appear at once, before a Redgres that runs at 127.0.0.1:8790. */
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
