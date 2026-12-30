/**
 * The built console with the data of the page tests, for a browser in which nobody can answer in place of the network.
 * The answers come from the same functions, which get this server in place of a page of Playwright. It sends the headers
 * of Redgres, and one script more: it says which mistakes the page made, and that the day is the one of the data.
 */
import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { Page } from "@playwright/test";
import type { ServerWebSocket } from "bun";
import { page as built } from "../../scripts/build";
import { calmHealth, mockDomain } from "../domain-data";
import { interceptShellAPIs } from "../e2e-fixtures";
import { answerConsole, now } from "../screenshots/data";

type Answer = { status?: number; json?: unknown; body?: string; headers?: Record<string, string>; contentType?: string };
type Handler = (route: ReturnType<typeof routeOf>) => unknown;
type Line = { heard?: (message: string | Buffer) => void };

const middleware = readFileSync(join(import.meta.dir, "../../../internal/httpapi/middleware.go"), "utf8");
const policy = /contentSecurityPolicy = "([^"]+)"/.exec(middleware)![1];

const script = `
(() => {
  const shift = ${now} - Date.now();
  const Real = Date;
  window.Date = class extends Real {
    constructor(...parts) { if (parts.length) super(...parts); else super(Real.now() + shift); }
    static now() { return Real.now() + shift; }
  };
  window.mistakes = [];
  const say = (text) => window.mistakes.push(String(text).slice(0, 300));
  addEventListener("error", (event) => say(event.message || "a file did not load"), true);
  addEventListener("unhandledrejection", (event) => say(event.reason));
  document.addEventListener("securitypolicyviolation", ({ target, violatedDirective, blockedURI }) => {
    // Safari 27 gives the inside of every list a style, and reports it as one of the page, also for a list without one.
    if (!(target instanceof HTMLSelectElement && violatedDirective === "style-src-attr" && !target.hasAttribute("style"))) {
      say(violatedDirective + " " + blockedURI + " " + (target.outerHTML ?? "").slice(0, 200));
    }
  });
  const { error } = console;
  console.error = (...words) => { say(words.join(" ")); error(...words); };
})();`;

/** One question of the browser, as a route of Playwright. */
function routeOf(request: { method: string; url: string; body: string; headers: Headers }) {
  let answer: Answer | null = null;
  let passed = false;
  return {
    request: () => ({
      method: () => request.method,
      url: () => request.url,
      headers: () => Object.fromEntries(request.headers),
      postData: () => request.body || null,
      postDataJSON: () => (request.body ? JSON.parse(request.body) : null) as unknown,
    }),
    fulfill: (given: Answer) => {
      answer = given;
    },
    fallback: () => {
      passed = true;
    },
    result: () => ({ answer, passed }),
  };
}

/** `**` stands for anything, and `*` for anything within one part of the address. */
function matcher(pattern: string | RegExp) {
  if (pattern instanceof RegExp) {
    return pattern;
  }
  const quoted = pattern.replaceAll(/[.+?^${}()|[\]\\]/g, String.raw`\$&`);
  return new RegExp(`^${quoted.replaceAll("**", "\0").replaceAll("*", "[^/]*").replaceAll("\0", ".*")}$`);
}

export async function serve(port: number, width: number) {
  const routes: [RegExp, Handler][] = [];
  let line: ((stream: object) => void) | null = null;
  const page = {
    route: (pattern: string | RegExp, handler: Handler) => {
      routes.unshift([matcher(pattern), handler]);
    },
    routeWebSocket: (_: string, handler: (stream: object) => void) => {
      line = handler;
    },
    viewportSize: () => ({ width, height: 800 }),
  };
  const asPage = page as unknown as Page;
  await interceptShellAPIs(asPage);
  await answerConsole(asPage);
  await mockDomain(asPage, calmHealth);

  const server = Bun.serve<Line>({
    hostname: "127.0.0.1",
    port,
    async fetch(request, itself) {
      const { pathname } = new URL(request.url);
      if (pathname === "/api/v1/terminal/stream") {
        const protocol = request.headers.get("sec-websocket-protocol")?.split(",")[0].trim();
        itself.upgrade(request, { data: {}, headers: protocol ? { "Sec-WebSocket-Protocol": protocol } : {} });
        return undefined;
      }
      if (pathname === "/test-only.js") {
        return new Response(script, { headers: { "Content-Type": "text/javascript" } });
      }
      if (!pathname.startsWith("/api/")) {
        const file = Bun.file(join(built, pathname));
        if (pathname !== "/" && (await file.exists())) {
          return new Response(file);
        }
        const html = await Bun.file(join(built, "index.html")).text();
        return new Response(html.replace("<head>", '<head><script src="/test-only.js"></script>'), {
          headers: { "Content-Type": "text/html; charset=utf-8", "Content-Security-Policy": policy, "Cache-Control": "no-store" },
        });
      }
      const asked = { method: request.method, url: request.url, body: await request.text(), headers: request.headers };
      for (const [pattern, handler] of routes) {
        if (!pattern.test(request.url)) {
          continue;
        }
        const route = routeOf(asked);
        await handler(route);
        const { answer, passed } = route.result() as { answer: Answer | null; passed: boolean };
        if (passed || !answer) {
          continue;
        }
        const { status = 200, json, body, headers = {}, contentType = "application/json" } = answer;
        return new Response(status === 204 ? null : json === undefined ? body : JSON.stringify(json), {
          status,
          headers: { "Content-Type": contentType, "Cache-Control": "no-store", ...headers },
        });
      }
      return Response.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 });
    },
    websocket: {
      open(socket: ServerWebSocket<Line>) {
        line?.({
          onMessage: (heard: (message: string | Buffer) => void) => {
            socket.data.heard = heard;
          },
          send: (data: string | Buffer) => socket.send(data),
          close: () => socket.close(),
        });
      },
      message(socket: ServerWebSocket<Line>, message) {
        socket.data.heard?.(message);
      },
    },
  });
  return { page: asPage, address: `http://127.0.0.1:${server.port}`, stop: () => server.stop(true) };
}
