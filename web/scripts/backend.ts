/** Leads /api/ of the servers for development to a Redgres that runs on this computer. */
import type { Server, WebSocketHandler } from "bun";

const backend = "http://127.0.0.1:8790";

export async function toBackend(request: Request, server: Server<WebSocket>) {
  const { pathname, search } = new URL(request.url);
  const address = backend + pathname + search;
  try {
    if (request.headers.get("upgrade") === "websocket") {
      return await joinLines(request, server, address);
    }
    server.timeout(request, 0);
    const { method, headers, body, signal } = request;
    return await fetch(address, { method, headers, body, signal, redirect: "manual", decompress: false });
  } catch {
    return new Response(`Redgres does not answer at ${backend}.\n`, { status: 502 });
  }
}

/** The terminal. Host and Origin stay those of the browser, because Redgres compares them. */
async function joinLines(request: Request, server: Server<WebSocket>, address: string) {
  const names = ["cookie", "host", "origin", "user-agent"];
  const headers = Object.fromEntries(names.map((name) => [name, request.headers.get(name) ?? ""]));
  const protocol = request.headers.get("sec-websocket-protocol") ?? "";
  // TypeScript sees the WebSocket of a browser, which takes no headers.
  const line = new WebSocket(address, { headers, protocols: protocol.split(", ") } as unknown as string[]);
  line.binaryType = "arraybuffer";
  await new Promise((opened, refused) => {
    line.onopen = opened;
    line.onerror = refused;
  });
  server.upgrade(request, { data: line, headers: { "Sec-WebSocket-Protocol": line.protocol } });
  return undefined;
}

export const websocket: WebSocketHandler<WebSocket> = {
  open(browser) {
    browser.data.onmessage = ({ data }) => browser.send(data);
    browser.data.onclose = ({ code, reason }) => browser.close(code, reason);
  },
  message(browser, data) {
    browser.data.send(data);
  },
  close(browser) {
    browser.data.close();
  },
};
