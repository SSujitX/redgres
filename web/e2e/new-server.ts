/** A server without an account that takes a backup file from its first page, as docs/API.md describes it. */
import type { Page, Route } from "@playwright/test";
import type { SetupFile } from "../src/api/setupFile";
import { interceptShellAPIs } from "./e2e-fixtures";

export const token = "Abc-_123".padEnd(43, "x");
const GIB = 1024 ** 3;
const requestId = "0".repeat(32);

export const databases = ["analytics", "billing", "blog", "crm", "forum", "inventory", "mail_queue", "newsletter", "notes", "storefront", "tickets", "wiki"];

/** What the browser is given to choose. `bytes` is its size, and `salt` differs in each download. */
export function backupFile(name = "redgres-db1-2026-12-25.age", bytes = 4_096, salt = "a") {
  const buffer = Buffer.alloc(bytes, 7);
  buffer.write(`age-encryption.org/v1\n-> scrypt ${salt.repeat(22)} 17\n`);
  return { name, mimeType: "application/octet-stream", buffer };
}

export type NewServer = {
  /** What is on the server. `begins` has its first bytes, as the page told them. */
  file: { name: string; size: number; received: number; begins?: string } | null;
  /** What GET says instead of that, once root has begun. */
  restore: Partial<SetupFile> | null;
  /** The service is away: no request gets an answer. */
  away: boolean;
  /** Answers POST in place of the usual. */
  refusal: { status: number; json: unknown } | null;
  /** The key that is good. Every POST makes a new one. */
  key: string;
  begun: unknown[];
  /** Offsets of the pieces that came. */
  pieces: number[];
  asked: number;
};

const failure = (status: number, code: string, message: string, fields?: Record<string, string>) => ({ status, json: { error: { code, message, fields } } });
export const noLink = failure(403, "setup_link_invalid", "This link does not work. It was used already or is too old.");
export const noRoom = failure(409, "conflict", "There is not enough room for this file", {
  reason: "no_space",
  need_bytes: `${9 * GIB}`,
  free_bytes: `${4 * GIB}`,
});
export const underWay = failure(409, "operation_in_progress", "A backup is being restored on this server. Look into its terminal.");
export const noBackups = (reason: string) => failure(503, "dependency_unavailable", "Backups are not set up", { reason });

export async function newServer(page: Page, start: Partial<NewServer> = {}): Promise<NewServer> {
  const server: NewServer = { file: null, restore: null, away: false, refusal: null, key: "", begun: [], pieces: [], asked: 0, ...start };
  await interceptShellAPIs(page);
  await page.route("**/api/v1/session", (route) =>
    server.away
      ? route.abort("connectionrefused")
      : route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "Authentication required" } } }),
  );
  await page.route("**/api/v1/setup/check", (route) => route.fulfill({ status: 204 }));
  await page.route("**/api/v1/setup/file**", (route) => answer(server, route));
  return server;
}

async function answer(server: NewServer, route: Route) {
  const request = route.request();
  if (server.away) {
    return route.abort("connectionrefused");
  }
  if (request.method() === "POST") {
    const body = request.postDataJSON() as { token: string; name?: string; size_bytes?: number; begins?: string };
    server.begun.push(body);
    if (server.refusal) {
      return route.fulfill(server.refusal);
    }
    const { file } = server;
    if (body.name && (file?.name !== body.name || file.size !== body.size_bytes || (file.begins ?? body.begins) !== body.begins)) {
      server.file = { name: body.name, size: body.size_bytes ?? 0, received: 0, begins: body.begins };
    }
    if (server.file === null) {
      return route.fulfill(failure(404, "not_found", "This file is not here any more. Choose it again."));
    }
    server.key = `${server.begun.length}`.padStart(43, "k");
    const { name, size, received } = server.file;
    const begins = Buffer.from(server.file.begins ?? "", "base64")
      .subarray(0, Math.min(received, 54))
      .toString("base64");
    return route.fulfill({
      json: { id: "f".repeat(32), key: server.key, name, size_bytes: size, received_bytes: received, piece_bytes: 1_024, begins, request_id: requestId },
    });
  }
  if (request.headers()["x-redgres-upload"] !== server.key) {
    return route.fulfill(failure(403, "setup_link_invalid", "This page cannot go on with the file. Open the setup link again."));
  }
  const file = server.file ?? { name: "", size: 0, received: 0 };
  if (request.method() === "PUT") {
    const offset = Number(new URL(request.url()).searchParams.get("offset"));
    server.pieces.push(offset);
    file.received = offset + (request.postDataBuffer()?.length ?? 0);
    return route.fulfill({ json: { received_bytes: file.received, request_id: requestId } });
  }
  server.asked += 1;
  const state: SetupFile = {
    state: file.received < file.size ? "sending" : "complete",
    received_bytes: file.received,
    size_bytes: file.size,
    step: "",
    done: 0,
    total: 0,
    failed: "",
    databases: [],
    parts: [],
    left_count: 0,
    account: false,
  };
  return route.fulfill({ json: { ...state, ...server.restore, request_id: requestId } });
}

/** Opens the link and takes the way of the file. */
export async function openRestore(page: Page) {
  await page.goto(`/setup#${token}`);
  await page.getByRole("button", { name: "Restore from a backup file" }).click();
}
