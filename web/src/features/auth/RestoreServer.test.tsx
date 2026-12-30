import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../../App";
import type { SetupFile } from "../../api/setupFile";
import { wholeCommand } from "../../test/command";

const token = "Abc-_123".padEnd(43, "x");
const requestId = "a".repeat(32);
const name = "redgres-db1-2026-12-25.age";
const GIB = 1024 ** 3;

function json(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}

const failure = (status: number, code: string, message: string, fields?: Record<string, string>) =>
  json(status, { error: { code, message, fields, request_id: requestId } });
const noKey = () => failure(403, "setup_link_invalid", "This page cannot go on with the file. Open the setup link again.");

/** A server without an account, as docs/API.md describes the three routes of the file. */
function stubServer() {
  const server = {
    file: null as { name: string; size: number; received: number; begins?: string } | null,
    restore: null as Partial<SetupFile> | null,
    /** Answers in place of the usual, or throws like a service that is away. */
    post: null as (() => Response) | null,
    put: null as (() => Response) | null,
    get: null as (() => Response) | null,
    check: () => new Response(null, { status: 204 }) as Response,
    key: "",
    begun: [] as unknown[],
    pieces: [] as number[],
    /** So many pieces come through, and then the line is gone. */
    stopAfter: Infinity,
    asked: 0,
    /** Holds back the next answer about the file until the test calls what this returns. */
    wait() {
      let go = () => {};
      held = new Promise<void>((resolve) => {
        go = resolve;
      });
      return go;
    },
  };
  let held: Promise<void> | null = null;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://localhost");
      if (url.pathname === "/api/v1/setup/check") {
        return server.check();
      }
      if (url.pathname !== "/api/v1/setup/file") {
        return failure(401, "unauthorized", "Authentication required");
      }
      if (init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { name?: string; size_bytes?: number; begins?: string };
        server.begun.push(body);
        await held;
        if (server.post) {
          return server.post();
        }
        if (body.name && (server.file?.name !== body.name || server.file.size !== body.size_bytes || (server.file.begins ?? begins) !== body.begins)) {
          server.file = { name: body.name, size: body.size_bytes ?? 0, received: 0, begins: body.begins };
        }
        if (!server.file) {
          return failure(404, "not_found", "This file is not here any more. Choose it again.");
        }
        server.key = `key-${server.begun.length}`;
        return json(200, {
          id: "1",
          key: server.key,
          name: server.file.name,
          size_bytes: server.file.size,
          received_bytes: server.file.received,
          begins: btoa(atob(server.file.begins ?? begins).slice(0, Math.min(server.file.received, 54))),
          piece_bytes: 16,
        });
      }
      if (new Headers(init?.headers).get("X-Redgres-Upload") !== server.key) {
        return noKey();
      }
      const file = server.file ?? { name: "", size: 40, received: 0 };
      if (init?.method === "PUT") {
        if (server.put) {
          return server.put();
        }
        const offset = Number(url.searchParams.get("offset"));
        if (server.pieces.length >= server.stopAfter) {
          throw new TypeError("Failed to fetch");
        }
        server.pieces.push(offset);
        file.received = offset + (init.body as ArrayBuffer).byteLength;
        return json(200, { received_bytes: file.received });
      }
      server.asked += 1;
      if (server.get) {
        return server.get();
      }
      return json(200, {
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
        ...server.restore,
      });
    }),
  );
  return server;
}

function backupFile(named = name, rest = "0123456789012345678") {
  return new File([`age-encryption.org/v1${rest}`], named);
}

/** What the server is told about the file above. */
const begins = btoa("age-encryption.org/v10123456789012345678");

const chooseButton = () => screen.findByRole("button", { name: "Choose file" });

async function openRestore() {
  window.history.replaceState(null, "", `/setup#${token}`);
  const page = render(<App />);
  fireEvent.click(await screen.findByRole("button", { name: "Restore from a backup file" }));
  await screen.findByRole("heading", { name: "Restore your server" });
  await act(async () => {});
  return page;
}

async function choose(file: File) {
  await act(async () => {
    fireEvent.change(screen.getByLabelText("Backup file"), { target: { files: [file] } });
  });
}

/** The step that the page is at. */
const current = () => within(document.querySelector<HTMLElement>(".step-current")!);
const later = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

beforeEach(() => vi.stubGlobal("scrollTo", () => Promise.resolve()));

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

describe("a backup file on the first page of a new server", () => {
  it("is sent in pieces, waits for its password on the server, and ends with the way to sign in", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    await openRestore();
    expect(server.begun).toEqual([{ token }]);
    expect(screen.queryByLabelText(/password/i, { selector: "input" })).toBeNull();

    await choose(backupFile());
    expect(await screen.findByText("Waiting for the password.")).toBeTruthy();
    expect(server.begun[1]).toEqual({ token, name, size_bytes: 40, begins });
    expect(server.pieces).toEqual([0, 16, 32]);
    expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres restore"))).toBeTruthy();

    server.restore = { state: "restoring", step: "databases", done: 5, total: 12 };
    await later(2_000);
    // One number for the eyes and for the ears.
    expect(screen.getByText("Restoring the databases, 5 of 12.")).toBeTruthy();
    expect(screen.getByRole("progressbar").getAttribute("aria-valuetext")).toBe("5 of 12 databases");
    expect(screen.queryByRole("button", { name: "Create a new account instead" })).toBeNull();

    server.restore = { state: "done", account: true, databases: [{ name: "shop", failed: "", detail: "", new_password: false }] };
    await later(2_000);
    expect(current().getByText(/Everything is back. Use the name and password of your old server/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "Sign in" }).getAttribute("href")).toBe("/");
    const asked = server.asked;
    await later(20_000);
    expect(server.asked).toBe(asked);
  });

  it("names the copies at another place, and the command that loads one, until a file is chosen", async () => {
    stubServer();
    await openRestore();
    expect(
      current().getByText("The file you downloaded under Backup and restore, or a copy that Redgres sent to another place. It stays locked on its way."),
    ).toBeTruthy();
    // In that window the installer mostly still waits for the account, and would take the command for nothing.
    expect(
      current().getByText(/^The server can also load such a copy itself\. Run this in the window where you installed Redgres\. .* press Ctrl\+C there first\./),
    ).toBeTruthy();
    const load = wholeCommand("sudo /opt/redgres/current/redgres backup fetch");
    expect(current().getByText(load)).toBeTruthy();
    await choose(backupFile());
    await screen.findByText("Waiting for the password.");
    expect(screen.queryByText(load)).toBeNull();
  });

  it("keeps no secret in the browser, only the word that a file was sent", async () => {
    const server = stubServer();
    await openRestore();
    await choose(backupFile());
    await screen.findByText("Waiting for the password.");
    const stored = JSON.stringify([{ ...localStorage }, { ...sessionStorage }, window.history.state, document.cookie, window.location.href]);
    expect(stored).not.toContain(token);
    expect(stored).not.toContain(server.key);
    expect(window.history.state).toEqual({ setupFile: "sent" });
  });

  it("goes on with the same file, and asks before another one takes its place", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 32 };
    await openRestore();
    expect(current().getByText(/Choose the same file again, and it goes on where it stopped/)).toBeTruthy();

    await choose(backupFile("other.age"));
    const question = await screen.findByRole("dialog", { name: "Send the other file?" });
    fireEvent.click(within(question).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(server.pieces).toEqual([]);

    await choose(backupFile());
    await screen.findByText("Waiting for the password.");
    expect(server.pieces).toEqual([32]);
    // The key was enough, so a link that is over by now does not matter.
    expect(server.begun).toHaveLength(1);

    await choose(backupFile("other.age"));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Send the other file" }));
    await waitFor(() => expect(server.pieces).toEqual([32, 0, 16, 32]));
    expect(server.begun[1]).toEqual({ token, name: "other.age", size_bytes: 40, begins });
  });

  it("does not go on with another download of the same backup", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 32, begins };
    await openRestore();
    await choose(backupFile(name, "another download..."));
    const question = await screen.findByRole("dialog", { name: "Send the other file?" });
    expect(question).toHaveTextContent("This one has the same name, but it is another file. It takes its place.");
    fireEvent.click(within(question).getByRole("button", { name: "Send the other file" }));
    await waitFor(() => expect(server.pieces).toEqual([0, 16, 32]));
  });

  it("knows the file that it sent, also when nothing of it was there before", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 0 };
    await openRestore();
    server.stopAfter = 1;
    await choose(backupFile());
    await screen.findByText(/The connection was lost/);
    await choose(backupFile(name, "another download..."));
    expect(await screen.findByRole("dialog", { name: "Send the other file?" })).toBeTruthy();
    expect(server.pieces).toEqual([0]);
  });

  it.each([
    ["while it is sent", 1, /The server has a part of redgres-db1-2026-12-25\.age\. The other file takes its place\./],
    ["when all of it is there", 3, /The server has redgres-db1-2026-12-25\.age\. The other file takes its place\./],
  ])("asks before another file takes the place of one that was just sent: %s", async (_when, arriving, says) => {
    const server = stubServer();
    await openRestore();
    server.stopAfter = arriving;
    await choose(backupFile());
    await screen.findByText(arriving === 3 ? "Waiting for the password." : /The connection was lost/);
    await choose(backupFile("other.age"));
    const question = await screen.findByRole("dialog", { name: "Send the other file?" });
    expect(question.textContent).toMatch(says);
    expect(server.begun).toHaveLength(2);
    expect(server.file?.name).toBe(name);

    server.stopAfter = Infinity;
    fireEvent.click(within(question).getByRole("button", { name: "Send the other file" }));
    await waitFor(() => expect(server.file).toMatchObject({ name: "other.age", size: 40, received: 40 }));
  });

  it("goes on with the same file at the place that was reached, when it is chosen while it is sent", async () => {
    const server = stubServer();
    await openRestore();
    server.stopAfter = 2;
    await choose(backupFile());
    await screen.findByText(/The connection was lost/);
    server.stopAfter = Infinity;
    await choose(backupFile());
    await screen.findByText("Waiting for the password.");
    expect(server.pieces).toEqual([0, 16, 32]);
    expect(server.begun).toHaveLength(2);
  });

  it("takes a file with the same name and another size for another one", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 16 };
    await openRestore();
    await choose(backupFile(name, "a longer one than before"));
    expect(await screen.findByRole("dialog", { name: "Send the other file?" })).toBeTruthy();
    expect(server.pieces).toEqual([]);
  });

  it.each([
    [40, "Waiting for the password."],
    [32, /are here\. Choose the same file again/],
  ])("keeps the file that is there when the other one is refused (%i of 40)", async (received, says) => {
    const server = stubServer();
    server.file = { name, size: 40, received };
    await openRestore();
    server.post = () =>
      failure(409, "conflict", "There is not enough room for this file", { reason: "no_space", need_bytes: `${9 * GIB}`, free_bytes: `${4 * GIB}` });
    await choose(backupFile("other.age"));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Send the other file" }));
    expect((await screen.findByRole("alert")).textContent).toBe("The other file needs 9\u00a0GB on the server, and 4\u00a0GB are free.");
    expect(screen.getByText(says)).toBeTruthy();
    // Beside the name of the file that is there, "this file" would be that one.
    await choose(new File([], "empty.age"));
    await waitFor(() => expect(screen.getByRole("alert").textContent).toBe("The other file is empty."));
  });

  it("says that it asks what is there when the answer takes a while", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    const late = server.wait();
    await openRestore();
    expect(screen.queryByText("Asking the server what is here.")).toBeNull();
    await later(600);
    expect(screen.getByText("Asking the server what is here.")).toBeTruthy();
    // It may take none, so nothing is offered yet.
    expect(screen.queryByRole("button", { name: "Choose file" })).toBeNull();
    late();
    expect(await screen.findByText("Waiting for the password.")).toBeTruthy();
    expect(screen.queryByText(/Asking the server/)).toBeNull();
  });

  it("takes the second file when it was chosen before the server had answered to the first", async () => {
    const server = stubServer();
    await openRestore();
    const late = server.wait();
    await choose(backupFile());
    await choose(backupFile("other.age"));
    late();
    expect(await screen.findByText("Waiting for the password.")).toBeTruthy();
    // Nothing of the first one had arrived, so there was nothing to ask.
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(server.file).toMatchObject({ name: "other.age", size: 40, received: 40 });
  });

  it("says so when the line breaks, and goes on by itself", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    await openRestore();
    server.put = () => {
      throw new TypeError("Failed to fetch");
    };
    await choose(backupFile());
    expect(await screen.findByText("The connection was lost. This goes on by itself when it is back.")).toBeTruthy();
    server.put = null;
    await later(1_000);
    expect(await screen.findByText("Waiting for the password.")).toBeTruthy();
    expect(server.pieces).toEqual([0, 16, 32]);
  });

  it.each([
    ["an empty one", new File([], name), "This file is empty."],
    ["any other one", new File(["%PDF-1.7 and some more letters"], "holiday.pdf"), "This file is not a backup of Redgres."],
  ])("refuses %s before it is sent", async (_what, file, says) => {
    const server = stubServer();
    await openRestore();
    await choose(file);
    expect((await screen.findByRole("alert")).textContent).toBe(says);
    expect(server.begun).toHaveLength(1);
    expect(await chooseButton()).toBeTruthy();
  });

  it.each([
    [
      () => failure(409, "conflict", "There is not enough room for this file", { reason: "no_space", need_bytes: `${9 * GIB}`, free_bytes: `${4 * GIB}` }),
      "This file needs 9\u00a0GB on the server, and 4\u00a0GB are free.",
    ],
    [
      () => failure(400, "validation_error", "This file cannot be sent", { name: "invalid" }),
      "This file has a name that the server cannot use. Give it a shorter one, without unusual characters.",
    ],
    [() => failure(429, "rate_limited", "Too many attempts. Try again later."), "Too many attempts. Try again later."],
    [() => new Response("<html>", { status: 502 }), "Redgres did not answer. Try it again."],
  ])("says why the server does not take it (%#)", async (answer, says) => {
    const server = stubServer();
    await openRestore();
    server.post = answer;
    await choose(backupFile());
    expect((await screen.findByRole("alert")).textContent).toBe(says);
    // The next try is a click away.
    server.post = null;
    await choose(backupFile());
    expect(await screen.findByText("Waiting for the password.")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it.each([
    ["app_only", /only the application of Redgres/],
    ["off", /Backups are not set up on this server/],
  ])("says when a server cannot open one: %s", async (reason, says) => {
    const server = stubServer();
    server.post = () => failure(503, "dependency_unavailable", "Backups are not set up", { reason });
    await openRestore();
    expect(await screen.findByText(says)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Choose file" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Create a new account instead" }));
    expect(await screen.findByRole("button", { name: "Create account" })).toBeTruthy();
  });

  it("names the command when the link is over or a restore is under way", async () => {
    const server = stubServer();
    await openRestore();
    server.post = () => failure(403, "setup_link_invalid", "This link does not work. It was used already or is too old.");
    await choose(backupFile());
    expect(document.activeElement).toBe(await screen.findByRole("heading", { name: "This link does not work" }));
    expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres setup-link"))).toBeTruthy();
    cleanup();

    server.check = () => failure(409, "operation_in_progress", "A backup is being restored on this server. Look into its terminal.");
    window.history.replaceState(null, "", `/setup#${token}`);
    render(<App />);
    expect(await screen.findByRole("heading", { name: "A backup is being restored" })).toBeTruthy();
    expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres restore"))).toBeTruthy();
    expect(screen.getByRole("link", { name: "Sign in" })).toBeTruthy();
  });

  it("bears a service that is away for minutes", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    server.restore = { state: "restoring", step: "redis" };
    await openRestore();
    expect(await screen.findByText("Restoring Redis.")).toBeTruthy();
    server.get = () => {
      throw new TypeError("Failed to fetch");
    };
    await later(4_000);
    expect(screen.getByText("Restoring Redis.")).toBeTruthy();
    await later(60_000);
    expect(screen.getByText("The server does not answer right now. It starts again during a restore, so this page keeps asking.")).toBeTruthy();
    server.get = () => new Response("Bad gateway", { status: 502 });
    await later(300_000);
    expect(screen.getByText(/has not answered for some minutes/)).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    server.get = null;
    server.restore = { state: "done", account: true, databases: [] };
    await later(2_000);
    expect(screen.getByText(/Everything is back/)).toBeTruthy();
  });

  it("does not speak of a restore while it waits for the password", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    await openRestore();
    await screen.findByText("Waiting for the password.");
    server.get = () => new Response("Bad gateway", { status: 502 });
    await later(10_000);
    expect(screen.getByText("The server does not answer right now. This page keeps asking.")).toBeTruthy();
  });

  it("names what is missing, and how to get an account when the old one did not come along", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    server.restore = {
      state: "done",
      account: false,
      databases: ["shop", "geo", "wiki"].map((one) => ({
        name: one,
        failed: one === "geo" ? "extension_missing" : "",
        detail: "vector",
        missing_extensions: ["vector", "postgis"],
        new_password: false,
      })),
      parts: [{ name: "account", failed: "not_started", detail: "" }],
    };
    await openRestore();
    expect((await screen.findByText(/2 of 3 databases are back/)).textContent).toBe("2 of 3 databases are back.");
    expect(screen.getByRole("listitem").textContent).toBe("geo. It needs the extensions vector and postgis.");
    expect(screen.getByText("Overview shows how to add what can still come back.")).toBeTruthy();
    expect(screen.getByText("The account of the old server did not come along. Its password was not typed, or did not fit.")).toBeTruthy();
    expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres setup-link"))).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Sign in" })).toBeNull();
  });

  it("says that a database is only on the old server, and that the file has no more", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    server.restore = {
      state: "done",
      account: true,
      databases: ["shop", "legacy"].map((one) => ({ name: one, failed: one === "legacy" ? "outside" : "", detail: "", new_password: false })),
    };
    await openRestore();
    expect(await screen.findByText("Everything in the file is back. Use the name and password of your old server.")).toBeTruthy();
    expect(screen.getByRole("listitem").textContent).toBe(
      "legacy. It was made without Redgres or could not be described, so it is only on the old server and not in the file.",
    );
    expect(screen.queryByText(/Overview/)).toBeNull();
  });

  it.each([
    [1, "One thing did not come back. Overview says which, and why."],
    [3, "3 things did not come back. Overview says which, and why."],
  ])("does not call it everything when %i single things were left out", async (left_count, says) => {
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    server.restore = { state: "done", account: true, databases: [], left_count };
    await openRestore();
    expect(await screen.findByText("All databases are back. Use the name and password of your old server.")).toBeTruthy();
    expect(screen.getByText(says)).toBeTruthy();
  });

  it("does not speak of the old password when another account is here", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    server.restore = {
      state: "done",
      account: true,
      databases: [],
      parts: [
        { name: "account", failed: "internal", detail: "" },
        { name: "records", failed: "backup_damaged", detail: "" },
      ],
    };
    await openRestore();
    expect((await screen.findByText(/^All databases are back/)).textContent).toBe("All databases are back.");
    expect(screen.getByText("The account of the old server did not come along. The logs say why.")).toBeTruthy();
    expect(screen.getByText("The audit log of the old server did not come along. It is damaged in the file.")).toBeTruthy();
    expect(screen.getByText("Use the account of this server.")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Sign in" })).toBeTruthy();
    expect(
      screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db")),
    ).toBeTruthy();
    expect(screen.queryByText(/your old server/)).toBeNull();
    cleanup();
    render(<App />);
    expect(await screen.findByText(/Sign in with the account of this server\. If you do not have its password/)).toBeTruthy();
    expect(screen.getByText(/create-owner/)).toBeTruthy();
  });

  it("says before the password and after the restore that nothing hides them on the way without a domain", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    vi.stubGlobal("location", new URL(`http://203.0.113.7:8989/setup#${token}`));
    await openRestore();
    expect((await screen.findByText(/asks for the password/)).textContent).toMatch(
      /press Ctrl\+C there first\. The command asks for the password, because this page is not encrypted\.$/,
    );

    server.restore = { state: "done", account: true, databases: [] };
    await later(2_000);
    expect(screen.getByRole("link", { name: "Sign in" })).toBeTruthy();
    expect(screen.getByText("This address is not encrypted. Change your password once your domain works.")).toBeTruthy();
  });

  it("follows a restore that failed, because the server can begin again", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    server.restore = { state: "failed", failed: "interrupted" };
    await openRestore();
    expect((await screen.findByRole("alert")).textContent).toBe("The restore stopped. The window on the server says why.");
    server.restore = { state: "restoring", step: "users" };
    await later(10_000);
    expect(screen.getByText("Restoring the users.")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("asks for the file again when it is gone, but not between two looks", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    await openRestore();
    await screen.findByText("Waiting for the password.");
    server.restore = { state: "failed", failed: "interrupted", received_bytes: 0 };
    await later(2_000);
    expect(screen.getByText("Waiting for the password.")).toBeTruthy();
    await later(4_000);
    expect(screen.getByRole("alert").textContent).toBe("The file is not complete on the server any more. Choose it again.");
    expect(await chooseButton()).toBeTruthy();
  });

  it("says when another window took the file over, and can take it back", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    await openRestore();
    await screen.findByText("Waiting for the password.");
    server.key = "of another window";
    await later(2_000);
    expect(screen.getByRole("alert").textContent).toBe("The file goes on in another window, or it is older than a day.");
    fireEvent.click(screen.getByRole("button", { name: "Go on in this window" }));
    expect(await screen.findByText("Waiting for the password.")).toBeTruthy();
  });

  it("says when another window took the file over while it was sent", async () => {
    const server = stubServer();
    await openRestore();
    server.put = noKey;
    server.get = noKey;
    await choose(backupFile());
    expect(await screen.findByRole("button", { name: "Go on in this window" })).toBeTruthy();
    expect(screen.getByRole("alert").textContent).toBe("The file goes on in another window, or it is older than a day.");
  });

  it("tells that an account was made meanwhile", async () => {
    const server = stubServer();
    await openRestore();
    server.put = noKey;
    server.restore = { account: true };
    await choose(backupFile());
    await waitFor(() =>
      expect(screen.getByRole("alert").textContent).toBe("There is an account on this server by now. Sign in, and upload the file under Backup and restore."),
    );
  });

  it("leads back to the form after a question, and finds the file again", async () => {
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    await openRestore();
    await screen.findByText("Waiting for the password.");
    fireEvent.click(screen.getByRole("button", { name: "Create a new account instead" }));
    const question = await screen.findByRole("dialog", { name: "Create a new account instead?" });
    fireEvent.click(within(question).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByText("Waiting for the password.")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Create a new account instead" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Create a new account" }));
    await screen.findByRole("button", { name: "Create account" });
    expect(document.activeElement).toBe(screen.getByLabelText("Password", { selector: "input" }));

    fireEvent.click(screen.getByRole("button", { name: "Restore from a backup file" }));
    expect(await screen.findByText("Waiting for the password.")).toBeTruthy();
    expect(server.begun).toHaveLength(1);
  });

  it("goes back without a question when nothing was sent, and stops what is being sent", async () => {
    const server = stubServer();
    await openRestore();
    fireEvent.click(screen.getByRole("button", { name: "Create a new account instead" }));
    expect(await screen.findByRole("button", { name: "Create account" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Restore from a backup file" }));
    await chooseButton();
    let calls = 0;
    server.put = () => {
      calls += 1;
      if (calls === 1 && server.file) {
        server.file.received = 16;
        return json(200, { received_bytes: 16 });
      }
      throw new TypeError("Failed to fetch");
    };
    await choose(backupFile());
    await screen.findByText(/The connection was lost/);
    expect(window.history.state).toEqual({ setupFile: "sending" });
    fireEvent.click(screen.getByRole("button", { name: "Create a new account instead" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Create a new account" }));
    await screen.findByRole("button", { name: "Create account" });
    expect(window.history.state).toEqual({});

    fireEvent.click(screen.getByRole("button", { name: "Restore from a backup file" }));
    expect(await screen.findByText(/Choose the same file again/)).toBeTruthy();
    expect(calls).toBe(2);
    // A part of the file is there, so it is asked again.
    fireEvent.click(screen.getByRole("button", { name: "Create a new account instead" }));
    expect((await screen.findByRole("dialog", { name: "Create a new account instead?" })).textContent).toContain(
      "What has arrived of the file stays on the server for a day.",
    );
  });
});

describe("the first page after it was loaded again", () => {
  it.each([
    ["sending", "This page has forgotten your link", "sudo /opt/redgres/current/redgres setup-link"],
    ["sent", "The file is on the server", "sudo /opt/redgres/current/redgres restore"],
    ["no-account", "The restore is over", "sudo /opt/redgres/current/redgres setup-link"],
    ["other-account", "The restore is over", "sudo /opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db"],
  ])("says how to go on with a file: %s", async (word, heading, command) => {
    stubServer();
    window.history.replaceState({ setupFile: word }, "", "/setup");
    render(<App />);
    expect(await screen.findByRole("heading", { name: heading })).toBeTruthy();
    expect(screen.getByText(wholeCommand(command))).toBeTruthy();
  });

  it.each([
    [true, "Sign in with the name and password of your old server. Overview says what came back."],
    [false, "The account of your old server did not come along. This command makes a link for a new one."],
  ])("knows that everything is back (account: %s)", async (account, says) => {
    const server = stubServer();
    server.file = { name, size: 40, received: 40 };
    server.restore = { state: "done", account, databases: [], parts: account ? [] : [{ name: "account", failed: "not_started", detail: "" }] };
    await openRestore();
    // Without the account it is not everything.
    await screen.findByText(account ? /^Everything is back\./ : /^All databases are back\.$/);
    cleanup();
    render(<App />);
    expect(await screen.findByText(says)).toBeTruthy();
    expect(screen.getByRole("link", { name: "Sign in" }).className).toBe(account ? "primary-button" : "text-button");
    expect(screen.queryByText(/redgres restore/)).toBeNull();
  });
});
