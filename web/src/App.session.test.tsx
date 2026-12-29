import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { backups } from "../e2e/backups-data";
import App from "./App";
import { fileSender } from "./features/backups/fileSender";
import { fileTaker } from "./features/backups/fileTaker";

type Handler = (url: string, init?: RequestInit) => Response | Promise<Response> | undefined;

const requestId = "a".repeat(32);
const csrf = "csrf".padEnd(64, "0");
const expired = "Your session has expired. Sign in again to continue.";

function json(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

const unauthorized = () => json(401, { error: { code: "unauthorized", message: "Authentication required" } });

function statusBody(postgres: string) {
  return {
    components: [
      { id: "redgres_state", state: "ok" },
      postgres === "ok"
        ? { id: "postgres_direct", state: "ok" }
        : { id: "postgres_direct", state: "unavailable", reason: "unreachable" },
      { id: "pgbouncer", state: "ok" },
      { id: "redis", state: "ok" },
      { id: "tool_links", state: "ok" },
    ],
    request_id: requestId,
  };
}

const aclUser = {
  username: "project_a",
  enabled: true,
  protected: false,
  rule_fidelity: "exact",
  preset: "read-only",
  key_pattern: "project_a:*",
};

/** Answers the calls every page makes; `handler` takes the ones a test cares about. */
function stubServer(handler: Handler = () => undefined) {
  const mock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const special = await handler(url, init);
    if (special) {
      return special;
    }
    if (url === "/api/v1/session") {
      return json(200, { owner: { username: "admin" }, csrf_token: csrf, request_id: requestId });
    }
    if (url === "/api/v1/status") {
      return json(200, statusBody("ok"));
    }
    if (url === "/api/v1/redis/status") {
      return json(200, { state: "not_configured", request_id: requestId });
    }
    if (url.startsWith("/api/v1/audit")) {
      return json(200, { events: [], next_before: null, request_id: requestId });
    }
    if (url.startsWith("/api/v1/redis/users")) {
      return json(200, { state: "ok", users: [aclUser], truncated: false, request_id: requestId });
    }
    if (url === "/api/v1/domain") {
      return json(200, { configured: false, request_id: requestId });
    }
    return json(404, { error: { code: "not_found", message: "Not found" } });
  });
  vi.stubGlobal("fetch", mock);
  return mock;
}

function open(name: string) {
  fireEvent.click(within(screen.getByRole("navigation", { name: "Primary" })).getByRole("link", { name }));
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("session", () => {
  it("returns to sign-in with a reason when any request finds the session gone", async () => {
    let live = true;
    stubServer((url) => (!live && url.startsWith("/api/v1/audit") ? unauthorized() : undefined));
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    live = false;
    open("Audit");
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(expired);
    expect(screen.queryByRole("navigation", { name: "Primary" })).not.toBeInTheDocument();
  });

  it("clears a one-time Redis password when the session ends", async () => {
    let live = true;
    stubServer((url, init) => {
      if (url === "/api/v1/redis/users" && init?.method === "POST") {
        return json(201, {
          resource: { type: "redis_user", name: "project_b" },
          user: { ...aclUser, username: "project_b" },
          credential: { username: "project_b", password: "canary-one-time-password", one_time: true },
          acl_persisted: true,
          request_id: requestId,
        });
      }
      return !live && url.startsWith("/api/v1/redis/users") ? unauthorized() : undefined;
    });
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    open("ACL users");
    fireEvent.click(await screen.findByRole("button", { name: "Create ACL user" }));
    const dialog = await screen.findByRole("dialog", { name: "Create ACL user" });
    fireEvent.change(within(dialog).getByLabelText("Username"), { target: { value: "project_b" } });
    live = false;
    fireEvent.click(within(dialog).getByRole("button", { name: "Create" }));
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("canary-one-time-password");
  });

  it("leaves the page when the owner signs out in another tab, and tells the others in turn", async () => {
    const channels = new Set<FakeChannel>();
    class FakeChannel {
      onmessage: (() => void) | null = null;
      constructor(readonly name: string) {
        channels.add(this);
      }
      postMessage() {
        channels.forEach((other) => other !== this && other.name === this.name && other.onmessage?.());
      }
      close() {
        channels.delete(this);
      }
    }
    vi.stubGlobal("BroadcastChannel", FakeChannel);
    stubServer((url) => (url === "/api/v1/auth/logout" ? json(200, { ok: true }) : undefined));
    render(<App />);
    await screen.findByRole("navigation", { name: "Primary" });
    const name = [...channels][0]!.name;
    act(() => new FakeChannel(name).postMessage());
    expect(await screen.findByText("You signed out in another tab.")).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Primary" })).not.toBeInTheDocument();
    cleanup();

    const heard = vi.fn();
    new FakeChannel(name).onmessage = heard;
    render(<App />);
    fireEvent.click(await screen.findByRole("button", { name: "admin" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
    await screen.findByRole("heading", { name: "Sign in" });
    expect(heard).toHaveBeenCalledOnce();
    expect(screen.queryByText("You signed out in another tab.")).not.toBeInTheDocument();
  });

  it("lets go of a backup file, its passwords and the download when the session ends", async () => {
    let gone = false;
    let pieces = 0;
    stubServer((url, init) => {
      if (init?.method === "PUT") {
        pieces += 1;
        return json(503, { error: { code: "dependency_unavailable", message: "Not now" } });
      }
      return gone && url === "/api/v1/session" ? unauthorized() : undefined;
    });
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    render(<App />);
    await screen.findByRole("navigation", { name: "Primary" });
    act(() => {
      fileSender.send({ id: "f".repeat(32) }, new File(["0123456789"], "x.age"), "password of the file", "owner pw", csrf);
      void fileTaker.take(backups[0], { ticket: "t", name: "x.age" }, null);
    });
    await waitFor(() => expect(pieces).toBe(1));
    expect(fileTaker.snapshot()).not.toBeNull();
    gone = true;
    await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
    expect(await screen.findByText(expired)).toBeInTheDocument();
    expect(fileSender.snapshot()).toEqual({ sending: null, error: null });
    expect(fileTaker.snapshot()).toBeNull();
    click.mockRestore();
  });

  it("asks for the session when the tab is seen again, and leaves when it ended", async () => {
    let gone = false;
    stubServer((url) => (gone && url === "/api/v1/session" ? unauthorized() : undefined));
    render(<App />);
    await screen.findByRole("navigation", { name: "Primary" });
    await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
    expect(screen.getByRole("navigation", { name: "Primary" })).toBeInTheDocument();
    gone = true;
    await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
    expect(await screen.findByText(expired)).toBeInTheDocument();
  });

  it("goes on with the token of that answer", async () => {
    const sent: (string | null)[] = [];
    let token = 0;
    stubServer((url, init) => {
      if (url === "/api/v1/session") {
        token += 1;
        return json(200, { owner: { username: "admin" }, csrf_token: `token-${token}` });
      }
      if (url === "/api/v1/auth/logout") {
        sent.push(new Headers(init?.headers).get("X-CSRF-Token"));
        return json(200, { ok: true });
      }
      return undefined;
    });
    render(<App />);
    await screen.findByRole("navigation", { name: "Primary" });
    await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
    fireEvent.click(screen.getByRole("button", { name: "admin" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
    await screen.findByLabelText("Username");
    expect(sent).toEqual(["token-2"]);
  });

  it("does not report a wrong password as an expired session", async () => {
    stubServer((url) => {
      if (url === "/api/v1/session") {
        return unauthorized();
      }
      if (url === "/api/v1/auth/login") {
        return json(401, { error: { code: "unauthorized", message: "Invalid username or password." } });
      }
      return undefined;
    });
    render(<App />);
    fireEvent.change(await screen.findByLabelText("Username"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "wrong" } });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByText("Invalid username or password.")).toBeInTheDocument();
    expect(screen.queryByText(expired)).not.toBeInTheDocument();
  });

  it("reuses a rotated CSRF token for the next request", async () => {
    const rotated = "rotated".padEnd(64, "1");
    let sessions = 0;
    const sent: string[] = [];
    stubServer((url, init) => {
      if (url === "/api/v1/session") {
        sessions += 1;
        return json(200, { owner: { username: "admin" }, csrf_token: sessions === 1 ? csrf : rotated });
      }
      if (url.startsWith("/api/v1/redis/users/project_a/") && init?.method === "POST") {
        const token = new Headers(init.headers).get("X-CSRF-Token") ?? "";
        sent.push(token);
        return token === rotated
          ? json(503, { error: { code: "dependency_unavailable", message: "Redis is unavailable." } })
          : json(403, { error: { code: "csrf_invalid", message: "CSRF token is invalid" } });
      }
      if (url === "/api/v1/redis/users/project_a") {
        return json(200, { state: "ok", user: { ...aclUser, commands: [], categories: [] }, request_id: requestId });
      }
      return undefined;
    });
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    open("ACL users");
    fireEvent.click(await screen.findByRole("button", { name: /project_a/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Disable" }));
    await screen.findByText("Redis did not answer.");
    expect(sent).toEqual([csrf, rotated]);
    fireEvent.click(screen.getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(sent).toHaveLength(3));
    expect(sent[2]).toBe(rotated);
    expect(sessions).toBe(2);
  });

  it("opens without a token while the server has no room for one, and gets it with the first change", async () => {
    let room = false;
    const sent: (string | null)[] = [];
    stubServer((url, init) => {
      if (url === "/api/v1/session") {
        return json(200, { owner: { username: "admin" }, csrf_token: room ? csrf : "" });
      }
      if (url === "/api/v1/auth/logout") {
        const token = new Headers(init?.headers).get("X-CSRF-Token");
        sent.push(token);
        return token ? json(200, { ok: true }) : json(403, { error: { code: "csrf_invalid", message: "CSRF token is invalid" } });
      }
      return undefined;
    });
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    room = true;
    fireEvent.click(screen.getByRole("button", { name: "admin" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "Sign out" }));
    await screen.findByLabelText("Username");
    expect(sent).toEqual([null, csrf]);
  });

  it("lets the owner sign in again once a lockout has passed", async () => {
    vi.useFakeTimers();
    stubServer((url) => {
      if (url === "/api/v1/session") {
        return unauthorized();
      }
      if (url === "/api/v1/auth/login") {
        return json(429, { error: { code: "rate_limited", message: "Too many attempts. Try again later." } }, { "Retry-After": "12" });
      }
      return undefined;
    });
    await act(async () => {
      render(<App />);
    });
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "wrong" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByRole("status")).toHaveTextContent("Try again in 12 seconds.");
    expect(screen.getByRole("button", { name: "Sign in" })).toBeDisabled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(4_000);
    });
    // One message says both, and does not say "later" beside the seconds.
    expect(screen.getByRole("alert")).toHaveTextContent(/^Too many attempts\. Try again in 8 seconds\.$/);
    // Announced once, not every second.
    expect(screen.getByRole("status")).toHaveTextContent("Try again in 12 seconds.");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(8_000);
    });
    expect(screen.getByRole("status")).toHaveTextContent("You can try again now.");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Sign in" })).toBeEnabled();
  });
});

describe("page addresses", () => {
  it("opens the page named by the address", async () => {
    window.history.replaceState(null, "", "/backups");
    stubServer();
    render(<App />);
    await waitFor(() => expect(document.title).toBe("Server · Backup and restore \u2014 Redgres"));
    expect(window.location.pathname).toBe("/backups");
  });

  it("leads an old link to the page that took its place", async () => {
    window.history.replaceState(null, "", "/system");
    stubServer();
    render(<App />);
    await waitFor(() => expect(document.title).toBe("Server · Backup and restore \u2014 Redgres"));
    expect(window.location.pathname).toBe("/backups");
  });

  it("closes the password dialog when the owner goes back", async () => {
    stubServer();
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    open("Audit");
    await screen.findByRole("heading", { name: "Audit", level: 1 });
    fireEvent.click(screen.getByRole("button", { name: "admin" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Change password" }));
    fireEvent.change(await screen.findByLabelText("Current password"), { target: { value: "typed-secret" } });
    act(() => window.history.back());
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("follows the browser's Back and Forward buttons", async () => {
    stubServer();
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    open("Audit");
    await screen.findByRole("heading", { name: "Audit", level: 1 });
    expect(window.location.pathname).toBe("/audit");
    act(() => window.history.back());
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeInTheDocument();
    act(() => window.history.forward());
    expect(await screen.findByRole("heading", { name: "Audit", level: 1 })).toBeInTheDocument();
  });

  it.each([
    ["connected", "Cloudflare OAuth is connected."],
    ["failed", "Cloudflare OAuth did not finish."],
  ])("opens Domain after Cloudflare returns with oauth=%s", async (result, copy) => {
    window.history.replaceState(null, "", `/?oauth=${result}`);
    stubServer((url) =>
      url === "/api/v1/domain" && result === "connected"
        ? json(200, { configured: false, credential: "oauth", request_id: requestId })
        : undefined,
    );
    render(<App />);
    expect(await screen.findByText(new RegExp(copy.replace(/\./g, "\\.")))).toBeInTheDocument();
    await waitFor(() => expect(window.location.pathname).toBe("/domain"));
    expect(window.location.search).toBe("");
    open("Audit");
    await screen.findByRole("heading", { name: "Audit", level: 1 });
    open("Domain & Network");
    await screen.findByRole("heading", { name: "Choose who manages your DNS" });
    expect(screen.queryByText(new RegExp(copy.replace(/\./g, "\\.")))).not.toBeInTheDocument();
  });

  it("does not claim OAuth is connected when only the address says so", async () => {
    window.history.replaceState(null, "", "/?oauth=connected");
    stubServer();
    render(<App />);
    expect(await screen.findByText(/Cloudflare OAuth did not finish\./)).toBeInTheDocument();
    expect(screen.queryByText(/Cloudflare OAuth is connected\./)).not.toBeInTheDocument();
  });

  it("ignores an oauth value the server never sends", async () => {
    window.history.replaceState(null, "", "/?oauth=%3Cscript%3E");
    stubServer();
    render(<App />);
    expect(await screen.findByRole("heading", { name: "Overview" })).toBeInTheDocument();
  });
});

describe("health and persistence notices", () => {
  it("updates the header when Overview is refreshed", async () => {
    let postgres = "ok";
    stubServer((url) => (url === "/api/v1/status" ? json(200, statusBody(postgres)) : undefined));
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    await waitFor(() => expect(screen.getAllByLabelText("Health: Healthy. Open Overview").length).toBeGreaterThan(0));
    postgres = "unavailable";
    fireEvent.click(await screen.findByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(screen.getAllByLabelText("Health: Needs a look. Open Overview").length).toBeGreaterThan(0));
    expect(screen.queryByLabelText("Health: Healthy. Open Overview")).not.toBeInTheDocument();
  });

  it("warns on Overview when Redis keeps users in memory only", async () => {
    let persistence = "memory";
    stubServer((url) =>
      url === "/api/v1/redis/status"
        ? json(200, {
            state: "ok",
            metrics: {
              version: "8.8.2",
              uptime_seconds: 60,
              connected_clients: 1,
              used_memory_bytes: 1024,
              max_memory_bytes: 0,
              ops_per_sec: 0,
              db_size: 0,
              latency_ms: 1,
            },
            acl_persistence: persistence,
            request_id: requestId,
          })
        : undefined,
    );
    const { unmount } = render(<App />);
    expect(await screen.findByText(/users created here are lost when Redis restarts/)).toBeInTheDocument();
    unmount();
    persistence = "file";
    render(<App />);
    expect(await screen.findByText("8.8.2")).toBeInTheDocument();
    expect(screen.queryByText(/users created here are lost when Redis restarts/)).not.toBeInTheDocument();
  });

  it.each([
    [false, true],
    [true, false],
  ])("handles acl_persisted=%s after disabling a user", async (persisted, warns) => {
    stubServer((url, init) => {
      if (url === "/api/v1/redis/users/project_a/disable" && init?.method === "POST") {
        return json(200, {
          user: { ...aclUser, enabled: false, commands: [], categories: [] },
          acl_persisted: persisted,
          request_id: requestId,
        });
      }
      if (url === "/api/v1/redis/users/project_a") {
        return json(200, { state: "ok", user: { ...aclUser, commands: [], categories: [] }, request_id: requestId });
      }
      return undefined;
    });
    render(<App />);
    await screen.findByRole("heading", { name: "Overview" });
    open("ACL users");
    fireEvent.click(await screen.findByRole("button", { name: /project_a/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Disable" }));
    expect(await screen.findByRole("button", { name: "Enable" })).toBeInTheDocument();
    expect(screen.queryAllByText(/Redis has no ACL file, so this change is lost when Redis restarts/)).toHaveLength(warns ? 1 : 0);
  });
});
