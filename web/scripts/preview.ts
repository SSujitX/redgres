/** `bun run preview [port]`: the page as `bun run build` made it. The page tests use it. */
import { join } from "node:path";
import { toBackend, websocket } from "./backend";
import { page } from "./build";

const server = Bun.serve({
  hostname: "127.0.0.1",
  port: process.argv[2] ?? 8791,
  maxRequestBodySize: Infinity,
  routes: {
    "/api/*": toBackend,
    // An address without a file is one of the page's own.
    "/*": async (request) => {
      const file = Bun.file(join(page, new URL(request.url).pathname));
      return new Response((await file.exists()) ? file : Bun.file(join(page, "index.html")));
    },
  },
  websocket,
});
console.log(`The page: ${server.url}`);
