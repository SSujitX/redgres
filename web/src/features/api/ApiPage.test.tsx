import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../../App";
import type { ApiKey, ApiKeyList } from "../../api/apiKeys";
import { settled } from "../../test/settled";

type Answer = { status: number; body: unknown; headers?: Record<string, string> };

const secret = "rgk_Ab3dE009QwErTyUiOpAsDfGhJkLzXcVbNm123456789";
const csrf = "csrf".padEnd(64, "0");
const endpoint = { https: "https://redgres.example.com", loopback: "http://127.0.0.1:8790" };
const writeText = vi.fn<(text: string) => Promise<void>>();

const inDays = (days: number) => new Date(Date.now() + days * 24 * 60 * 60 * 1000).toISOString();

function key(name: string, more: Partial<ApiKey> = {}): ApiKey {
  return {
    id: `id-${name}`,
    name,
    prefix: "rgk_Ab3dE009",
    capabilities: ["platform.read", "postgres.read"],
    created_at: inDays(-3),
    expires_at: inDays(80),
    last_used_at: null,
    last_used_from: null,
    expired: false,
    ...more,
  };
}

const openapi = {
  servers: [{ url: "https://redgres.example.com" }],
  paths: {
    "/api/v1/postgres/databases/{db}/rows": {
      delete: {
        summary: "Delete rows of a table",
        tags: ["PostgreSQL"],
        parameters: [{ name: "db", in: "path", required: true, schema: { type: "string", description: "Name of the database" } }],
        "x-redgres": { capabilities: ["postgres.destructive"], tool: "redgres_delete_rows", switch: "postgres_row_delete" },
      },
    },
    "/api/v1/redis/keys": {
      get: { summary: "List Redis keys", tags: ["Redis"], "x-redgres": { capabilities: ["redis.read"], tool: "redgres_list_redis_keys" } },
    },
    "/api/v1/status": { get: { summary: "Health of the services", tags: ["Server"], "x-redgres": { capabilities: ["platform.read"] } } },
    "/api/v1/healthz": { get: { summary: "Check that Redgres answers", tags: ["Server"], "x-redgres": { capabilities: [] } } },
    "/api/v1/terminal/open": {
      post: {
        summary: "Open the terminal",
        tags: ["Console"],
        "x-redgres": { capabilities: ["platform.terminal"], console_only: "The terminal is a root shell." },
      },
    },
  },
};

/** The parts of the server this page talks to. Each test changes what it is about. */
function server(list: Partial<ApiKeyList> = {}) {
  const state = {
    list: { keys: [key("claude laptop")], limit: 50, endpoint, secure: true, ...list } as ApiKeyList,
    listAnswer: null as Answer | null,
    post: { status: 201, body: { key: key("new laptop"), secret } } as Answer,
    remove: { status: 200, body: {} } as Answer,
    openapi: { status: 200, body: openapi } as Answer,
    live: true,
    sent: [] as { method: string; url: string; body: unknown }[],
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const answer = ((): Answer => {
        if (url === "/api/v1/auth/logout") {
          return { status: 200, body: {} };
        }
        if (!state.live) {
          return { status: 401, body: { error: { code: "unauthorized", message: "Authentication required" } } };
        }
        if (url === "/api/v1/session") {
          return { status: 200, body: { owner: { username: "admin" }, csrf_token: csrf } };
        }
        if (url === "/api/v1/settings/changes") {
          return { status: 200, body: { switches: [{ name: "postgres_row_delete", allowed: true, set_by: "console" }] } };
        }
        if (url === "/api/v1/openapi.json") {
          return state.openapi;
        }
        if (url.startsWith("/api/v1/api-keys")) {
          if (method === "GET") {
            return state.listAnswer ?? { status: 200, body: state.list };
          }
          state.sent.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : null });
          return method === "POST" ? state.post : state.remove;
        }
        return { status: 404, body: { error: { code: "not_found", message: "Not found" } } };
      })();
      return new Response(JSON.stringify(answer.body), {
        status: answer.status,
        headers: { "Content-Type": "application/json", ...answer.headers },
      });
    }),
  );
  return state;
}

async function open(path = "/api-keys") {
  window.history.replaceState(null, "", path);
  render(<App />);
  await screen.findByRole("heading", { level: 1, name: "API and MCP" });
}

async function openDialog(name = "new laptop", password = "owner password") {
  fireEvent.click(await screen.findByRole("button", { name: "New key" }));
  const dialog = within(screen.getByRole("dialog", { name: "New key" }));
  fireEvent.change(dialog.getByLabelText("Name"), { target: { value: name } });
  fireEvent.change(dialog.getByLabelText("Your Redgres password"), { target: { value: password } });
  return dialog;
}

const makeButton = () => screen.getByRole("button", { name: "Make the key" });

async function makeKey() {
  await openDialog();
  fireEvent.click(makeButton());
  return screen.findByRole("alertdialog", { name: "This key is shown once. Copy it now." });
}

/** Everything a person or an extension could read from the page or the browser. */
function expectNoSecret() {
  expect(document.documentElement.outerHTML).not.toContain(secret);
  expect([...document.querySelectorAll("input, textarea")].map((field) => (field as HTMLInputElement).value)).not.toContain(secret);
  expect(window.location.href).not.toContain("rgk_");
  expect(JSON.stringify({ ...window.localStorage, ...window.sessionStorage })).not.toContain("rgk_");
}

beforeEach(() => {
  writeText.mockReset().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", Object.create(navigator, { clipboard: { value: { writeText } }, platform: { value: "Linux" } }));
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

describe("the list of keys", () => {
  it("says in words what a key may do, when and from where it was used, and when it ends", async () => {
    server({
      keys: [
        key("claude laptop", { last_used_at: "2026-12-22T15:29:07Z", last_used_from: "127.0.0.1" }),
        key("ci", { last_used_at: "2026-12-22T15:29:07Z", last_used_from: "203.0.113.7", expires_at: inDays(6) }),
        key("old", { expired: true, expires_at: inDays(-2) }),
      ],
    });
    await open();
    await screen.findByRole("heading", { name: "claude laptop" });
    const [first, second, third] = [...document.querySelectorAll<HTMLElement>(".key-list > li")];
    expect(first).toHaveTextContent("Read PostgreSQL");
    expect(first).toHaveTextContent("22 Dec 2026, 15:29 UTC");
    expect(within(first!).getByTitle("2026-12-22T15:29:07Z")).toBeInTheDocument();
    expect(first).toHaveTextContent("through SSH or on the server");
    expect(first).toHaveTextContent("in 80 days");
    expect(second).toHaveTextContent("from 203.0.113.7");
    expect(second).toHaveTextContent("Ends soon, in 6 days");
    expect(third).toHaveTextContent("Never used");
    expect(third).toHaveTextContent("Expired");
  });

  it("shows ten and then the rest, and keeps the focus in the list", async () => {
    server({ keys: Array.from({ length: 50 }, (_, index) => key(`job ${index + 1}`)) });
    await open();
    expect(await screen.findByText(/50 keys work now/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New key" })).toBeDisabled();
    expect(document.querySelectorAll(".key-list > li")).toHaveLength(10);
    fireEvent.click(screen.getByRole("button", { name: "Show 40 more" }));
    expect(document.querySelectorAll(".key-list > li")).toHaveLength(50);
    await waitFor(() => expect(screen.getByRole("button", { name: "Delete job 11" })).toHaveFocus());
  });

  it("explains what a key is for while there is none", async () => {
    server({ keys: [] });
    await open();
    expect(await screen.findByRole("heading", { name: "No keys yet" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "New key" })).toHaveLength(1);
  });

  it("offers another try after a failure", async () => {
    const state = server();
    state.listAnswer = { status: 503, body: { error: { code: "dependency_unavailable", message: "Storage is unavailable" } } };
    await open();
    expect(await screen.findByRole("alert")).toHaveTextContent("Storage is unavailable.");
    state.listAnswer = null;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("heading", { name: "claude laptop" })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("makes no key without encryption, says what to do, and still deletes", async () => {
    server({ secure: false, endpoint: { ...endpoint, https: null } });
    await open();
    expect(await screen.findByRole("heading", { name: "No key can be made on this address" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New key" })).not.toBeInTheDocument();
    expect(document.body).toHaveTextContent(`ssh -N -L 8790:127.0.0.1:8790 root@${window.location.hostname}`);
    expect(screen.getByRole("button", { name: "Delete claude laptop" })).toBeEnabled();
  });
});

describe("deleting a key", () => {
  it("asks once, needs no password, and leaves the focus in the list", async () => {
    const state = server();
    await open();
    fireEvent.click(await screen.findByRole("button", { name: "Delete claude laptop" }));
    const dialog = within(screen.getByRole("dialog", { name: "Delete this key?" }));
    expect(dialog.queryByLabelText(/password/i)).not.toBeInTheDocument();
    state.list = { ...state.list, keys: [] };
    fireEvent.click(dialog.getByRole("button", { name: "Delete" }));
    expect(await screen.findByRole("heading", { name: "No keys yet" })).toBeInTheDocument();
    expect(state.sent).toEqual([{ method: "DELETE", url: "/api/v1/api-keys/id-claude%20laptop", body: null }]);
    expect(screen.getByRole("region", { name: "Keys" })).toHaveFocus();
  });

  it("takes a key that is gone already for deleted, and says when it failed", async () => {
    const state = server();
    state.remove = { status: 503, body: { error: { code: "dependency_unavailable", message: "Storage is unavailable" } } };
    await open();
    fireEvent.click(await screen.findByRole("button", { name: "Delete claude laptop" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Storage is unavailable.");
    state.remove = { status: 404, body: { error: { code: "not_found", message: "Not found" } } };
    state.list = { ...state.list, keys: [] };
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect(await screen.findByRole("heading", { name: "No keys yet" })).toBeInTheDocument();
  });

  it("closes the ticket of the key it deletes", async () => {
    const state = server();
    await open();
    state.list = { ...state.list, keys: [key("new laptop")] };
    await makeKey();
    fireEvent.click(await screen.findByRole("button", { name: "Delete new laptop" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expectNoSecret();
  });
});

describe("a new key", () => {
  it("starts with reading only, for 90 days, and sends what is ticked", async () => {
    const state = server();
    await open();
    const dialog = await openDialog("  new laptop ");
    expect(dialog.getAllByRole("checkbox", { checked: true }).map((box) => box.getAttribute("aria-label"))).toEqual(["Read, PostgreSQL", "Read, Redis"]);
    expect(dialog.getByRole("radio", { name: "90 days" })).toBeChecked();
    fireEvent.click(dialog.getByRole("checkbox", { name: "Read, Redis" }));
    fireEvent.click(dialog.getByRole("checkbox", { name: "Change and delete, PostgreSQL" }));
    fireEvent.click(dialog.getByRole("checkbox", { name: "Logs of the server" }));
    fireEvent.click(dialog.getByRole("radio", { name: "7 days" }));
    expect(await dialog.findByText(/On now: Delete rows\./)).toBeInTheDocument();
    fireEvent.click(makeButton());
    await screen.findByRole("alertdialog");
    expect(state.sent).toEqual([
      {
        method: "POST",
        url: "/api/v1/api-keys",
        body: {
          name: "new laptop",
          capabilities: ["postgres.read", "postgres.destructive", "platform.logs"],
          expires_in_days: 7,
          owner_password: "owner password",
        },
      },
    ]);
  });

  it("checks the name while it is typed, and lets an expired key give its name away", async () => {
    server({ keys: [key("claude laptop"), key("old", { expired: true })] });
    await open();
    const dialog = await openDialog("Claude LAPTOP");
    const name = dialog.getByLabelText("Name");
    expect(name).toHaveAccessibleDescription("Another key has this name.");
    expect(makeButton()).toBeDisabled();
    for (const [typed, problem] of [
      ["-x", /Begin and end with a letter or digit/],
      ["a".repeat(61), /at most 60/],
      ["käse", /Use letters, digits/],
      ["claude ", /Who uses it/],
      ["claude-", /Who uses it/],
    ] as const) {
      fireEvent.change(name, { target: { value: typed } });
      expect(name).toHaveAccessibleDescription(problem);
    }
    fireEvent.change(name, { target: { value: "claude-" } });
    fireEvent.blur(name);
    expect(name).toHaveAccessibleDescription(/end with a letter/);
    fireEvent.change(name, { target: { value: "old" } });
    expect(makeButton()).toBeEnabled();
    await settled();
  });

  it("puts a refused name at the name, and a wrong password at the password", async () => {
    const state = server();
    state.post = { status: 409, body: { error: { code: "conflict", message: "Another key has this name", fields: { name: "taken" } } } };
    await open();
    const dialog = await openDialog();
    fireEvent.click(makeButton());
    expect(await dialog.findByText("Another key has this name.")).toBeInTheDocument();
    expect(dialog.getByLabelText("Name")).toHaveFocus();

    fireEvent.change(dialog.getByLabelText("Name"), { target: { value: "another" } });
    state.post = { status: 403, body: { error: { code: "reauth_required", message: "x" } } };
    fireEvent.click(makeButton());
    expect(await dialog.findByText("Your Redgres password is incorrect.")).toBeInTheDocument();
    expect(dialog.getByLabelText("Your Redgres password")).toHaveValue("");
    expect(dialog.getByLabelText("Your Redgres password")).toHaveFocus();
  });

  it("waits after too many attempts, and passes on every other refusal", async () => {
    const state = server();
    state.post = { status: 403, body: { error: { code: "insecure_transport", message: "Open the console over HTTPS" } } };
    await open();
    const dialog = await openDialog();
    fireEvent.click(makeButton());
    expect(await dialog.findByText("Open the console over HTTPS.")).toBeInTheDocument();
    state.post = {
      status: 429,
      body: { error: { code: "rate_limited", message: "Too many attempts. Try again later." } },
      headers: { "Retry-After": "90" },
    };
    fireEvent.click(makeButton());
    await waitFor(() => expect(dialog.getByRole("alert")).toHaveTextContent("Too many attempts. Try again in 1:30 minutes."));
    expect(makeButton()).toBeDisabled();
  });
});

describe("the key that is shown once", () => {
  it("takes the focus, is copied whole, and is gone after closing", async () => {
    server();
    await open();
    const ticket = within(await makeKey());
    await waitFor(() => expect(ticket.getByRole("heading")).toHaveFocus());
    expect(ticket.getByText(secret)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New key" })).toBeDisabled();
    fireEvent.click(ticket.getByRole("button", { name: "Copy the key" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(secret));
    fireEvent.click(ticket.getByRole("button", { name: "I have copied it" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Keys" })).toHaveFocus();
    expectNoSecret();
  });

  it("asks before leaving, and is gone after leaving", async () => {
    server();
    await open();
    await makeKey();
    fireEvent.click(screen.getByRole("link", { name: "Reference" }));
    expect(screen.getByText("This key is shown only once. Leave without copying it?")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stay" }));
    expect(screen.getByText(secret)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Reference" }));
    fireEvent.click(screen.getByRole("button", { name: "Leave" }));
    expect(await screen.findByRole("searchbox", { name: "Search the reference" })).toBeInTheDocument();
    expectNoSecret();
    fireEvent.click(screen.getByRole("link", { name: "Keys and connection" }));
    await screen.findByRole("heading", { name: "claude laptop" });
    expectNoSecret();
  });

  it("warns when the tab is closed, until it was copied", async () => {
    server();
    await open();
    const closing = () => {
      const event = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(event);
      return event.defaultPrevented;
    };
    const ticket = within(await makeKey());
    await waitFor(() => expect(closing()).toBe(true));
    fireEvent.click(ticket.getByRole("button", { name: "Copy the key" }));
    await waitFor(() => expect(closing()).toBe(false));
  });

  it("is gone after signing out and when the session ends", async () => {
    const state = server();
    await open();
    await makeKey();
    fireEvent.click(screen.getByRole("button", { name: /admin/ }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Sign out" }));
    fireEvent.click(screen.getByRole("button", { name: "Leave" }));
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expectNoSecret();

    cleanup();
    await open();
    await makeKey();
    state.live = false;
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expectNoSecret();
  });

  it("says so when the browser blocks the copy", async () => {
    server();
    await open();
    const ticket = within(await makeKey());
    writeText.mockRejectedValue(new Error("blocked"));
    vi.stubGlobal("navigator", Object.create(navigator, { clipboard: { value: undefined } }));
    fireEvent.click(ticket.getByRole("button", { name: "Copy the key" }));
    expect(await ticket.findByRole("alert")).toHaveTextContent("Select the key above");
  });
});

describe("Connect", () => {
  const steps = () => document.querySelector<HTMLElement>(".connect-steps")!;
  const choose = (name: string) => fireEvent.click(within(screen.getByRole("list", { name: "Client" })).getByRole("button", { name }));

  it("copies the whole setting with the key while the page shows it short", async () => {
    server();
    await open();
    await makeKey();
    await screen.findByRole("heading", { name: "Connect" });
    // The command asks for the key, so it is copied without it.
    expect(steps()).toHaveTextContent("Then copy the key above and paste it there.");
    fireEvent.click(screen.getByRole("button", { name: "Copy: Command that asks for the key" }));
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    expect(writeText.mock.lastCall![0]).not.toContain("rgk_");
    choose("Claude Desktop");
    expect(steps()).toHaveTextContent('"REDGRES_AUTH": "Bearer rgk_Ab3dE009…"');
    expect(steps().textContent).not.toContain(secret);
    const button = screen.getByRole("button", { name: /^Copy with key/ });
    fireEvent.click(button);
    // The button keeps the width of the longer words.
    await waitFor(() => expect(button.querySelector("[data-was='Copy with key']")).toHaveTextContent("Copied"));
    expect(JSON.parse(writeText.mock.lastCall![0]).mcpServers.redgres.env.REDGRES_AUTH).toBe(`Bearer ${secret}`);

    // The key is in the clipboard now, so leaving asks no more.
    fireEvent.click(screen.getByRole("link", { name: "Reference" }));
    expect(await screen.findByRole("searchbox", { name: "Search the reference" })).toBeInTheDocument();
    expectNoSecret();
  });

  it("holds YOUR_KEY and says what to fill in without a new key", async () => {
    server();
    await open();
    await screen.findByRole("heading", { name: "Connect" });
    expect(steps()).toHaveTextContent("It asks for the key and for the two values of the service token");
    expect(steps()).toHaveTextContent("Paste your key there.");
    choose("Claude Desktop");
    expect(steps()).toHaveTextContent('"REDGRES_AUTH": "Bearer YOUR_KEY"');
    expect(steps()).toHaveTextContent("Put in your key and the two values of the service token.");
    expect(screen.queryByRole("button", { name: /with key/ })).not.toBeInTheDocument();
  });

  it("has steps for every client, both ways and both systems", async () => {
    server();
    await open();
    await screen.findByRole("heading", { name: "Connect" });
    for (const way of ["Through the domain", "Through SSH"]) {
      fireEvent.click(screen.getByRole("radio", { name: way }));
      for (const client of ["Claude Code", "Claude Desktop", "Cursor", "VS Code", "Codex", "Another client", "A script with curl"]) {
        choose(client);
        expect(within(steps()).getByRole("heading", { level: 3, name: client })).toBeInTheDocument();
        const address = way === "Through SSH" ? "http://127.0.0.1:8790" : "https://redgres.example.com";
        expect(steps(), `${client} ${way}`).toHaveTextContent(address);
        expect(steps().textContent?.includes("CF-Access-Client-Id") ?? false).toBe(way === "Through the domain");
      }
    }
    expect(steps()).toHaveTextContent("Run this in a terminal on the computer of the client");
    fireEvent.click(screen.getByRole("radio", { name: "Windows" }));
    expect(steps()).toHaveTextContent('SetEnvironmentVariable("REDGRES_API_KEY"');
    expect(steps()).toHaveTextContent("Run this in PowerShell on the computer of the client");
    for (const [client, file] of [
      ["Cursor", "%USERPROFILE%\\.cursor\\mcp.json"],
      ["VS Code", "%USERPROFILE%\\.copilot\\mcp-config.json"],
      ["Codex", "%USERPROFILE%\\.codex\\config.toml"],
    ] as const) {
      choose(client);
      expect(steps()).toHaveTextContent(`${file}. Make the file if it is not there.`);
    }
    fireEvent.click(screen.getByRole("radio", { name: "macOS or Linux" }));
    expect(steps()).toHaveTextContent("~/.codex/config.toml. Make the file if it is not there.");
  });

  it("starts with SSH without a domain, and says what the other way needs", async () => {
    server({ endpoint: { ...endpoint, https: null } });
    await open();
    expect(await screen.findByRole("radio", { name: "Through SSH" })).toBeChecked();
    fireEvent.click(screen.getByRole("radio", { name: "Through the domain" }));
    expect(screen.getByText(/No domain is connected to this server yet/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Go to Domain & Network" }));
    expect(window.location.pathname).toBe("/domain");
    await settled();
  });

  it("leads to the article that helps", async () => {
    server();
    await open();
    fireEvent.click(await screen.findByRole("button", { name: "Read what to check" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Connect an AI assistant" })).toBeInTheDocument();
  });
});

describe("the reference", () => {
  const rows = () => screen.queryAllByRole("button", { name: /^(GET|POST|PUT|PATCH|DELETE) / });

  it("shows every call with the right it needs, and what no key may do last with the reason", async () => {
    server();
    await open("/api-keys/reference");
    await screen.findByText("5 calls");
    expect(rows().map((row) => row.textContent)).toEqual([
      "DELETE Delete rows of a table /api/v1/postgres/databases/{db}/rows Change and delete in PostgreSQL",
      "GET List Redis keys /api/v1/redis/keys Read Redis",
      "GET Health of the services /api/v1/status Every key",
      "GET Check that Redgres answers /api/v1/healthz Needs no key",
      "POST Open the terminal /api/v1/terminal/open Console only",
    ]);
    expect(screen.getByText("The terminal is a root shell.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Save the OpenAPI file" })).toHaveAttribute("href", "/api/v1/openapi.json");
  });

  it("opens a call: the switch, the tool, the fields and an example with the headers of the domain", async () => {
    server();
    await open("/api-keys/reference");
    const row = await screen.findByRole("button", { name: /Delete rows of a table/ });
    expect(row).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(row);
    expect(row).toHaveAttribute("aria-expanded", "true");
    const details = within(document.getElementById(row.getAttribute("aria-controls")!)!);
    expect(details.getByText("Delete rows, in Settings, must be on")).toBeInTheDocument();
    expect(details.getByText("redgres_delete_rows")).toBeInTheDocument();
    expect(details.getByText("Name of the database")).toBeInTheDocument();
    fireEvent.click(details.getByRole("button", { name: /^Copy: Example/ }));
    await waitFor(() => expect(writeText.mock.lastCall![0]).toContain('"https://redgres.example.com/api/v1/postgres/databases/DB/rows"'));
    expect(writeText.mock.lastCall![0]).toContain("CF-Access-Client-Id: $REDGRES_ACCESS_ID");
    fireEvent.click(row);
    expect(row).toHaveAttribute("aria-expanded", "false");
  });

  it("finds by any words, and by part of the server", async () => {
    server();
    await open("/api-keys/reference");
    const search = await screen.findByRole("searchbox", { name: "Search the reference" });
    fireEvent.change(search, { target: { value: "keys LIST" } });
    expect(await screen.findByText("1 call")).toBeInTheDocument();
    // What only an open row shows, or the column of the rights.
    for (const words of ["switch must be on", "name of the database", "change and delete in postgresql"]) {
      fireEvent.change(search, { target: { value: words } });
      expect(await screen.findByText("1 call"), words).toBeInTheDocument();
      expect(rows()[0], words).toHaveTextContent("Delete rows of a table");
    }
    // "read" is in the right of the first call and in the name of the second.
    fireEvent.change(search, { target: { value: "redis" } });
    await waitFor(() => expect(rows()[0]).toHaveTextContent("List Redis keys"));
    fireEvent.change(search, { target: { value: "zzz" } });
    expect(await screen.findByText(/Nothing matches/)).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "" } });
    fireEvent.click(screen.getByRole("radio", { name: "Console" }));
    expect(await screen.findByText("1 call")).toBeInTheDocument();
    expect(rows()[0]).toHaveTextContent("Open the terminal");
  });

  it("moves between the rows with the arrow keys", async () => {
    server();
    await open("/api-keys/reference");
    await screen.findByText("5 calls");
    const all = rows();
    act(() => all[0]!.focus());
    fireEvent.keyDown(all[0]!, { key: "ArrowDown" });
    expect(all[1]).toHaveFocus();
    fireEvent.keyDown(all[1]!, { key: "End" });
    expect(all[4]).toHaveFocus();
    fireEvent.keyDown(all[4]!, { key: "ArrowDown" });
    expect(all[4]).toHaveFocus();
    fireEvent.keyDown(all[4]!, { key: "Home" });
    expect(all[0]).toHaveFocus();
  });

  it("offers another try after a failure", async () => {
    const state = server();
    state.openapi = { status: 500, body: {} };
    await open("/api-keys/reference");
    expect(await screen.findByRole("alert")).toHaveTextContent("Redgres did not answer, so the reference cannot be shown.");
    state.openapi = { status: 200, body: openapi };
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("5 calls")).toBeInTheDocument();
  });
});
