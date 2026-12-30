import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";
import { fileSender } from "./features/backups/fileSender";
import { terminalSession } from "./features/terminal/session";
import { settled } from "./test/settled";

type Handler = (url: string, init?: RequestInit) => Response | Promise<Response> | undefined;

const requestId = "a".repeat(32);
const secret = "canary-one-time-password";
const question = "This password is shown only once. Leave without copying it?";

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function statusBody(pgbouncer: "ok" | "unavailable" = "ok") {
  return {
    components: [
      { id: "redgres_state", state: "ok" },
      { id: "postgres_direct", state: "ok" },
      pgbouncer === "ok" ? { id: "pgbouncer", state: "ok" } : { id: "pgbouncer", state: "unavailable", reason: "unreachable" },
      { id: "redis", state: "ok" },
      { id: "tool_links", state: "ok" },
    ],
    request_id: requestId,
  };
}

function aclUser(username: string) {
  return {
    username,
    enabled: true,
    protected: false,
    rule_fidelity: "exact",
    preset: "read-only",
    key_pattern: `${username}:*`,
  };
}

/** Answers the calls every page makes; `handler` takes the ones a test cares about. */
function stubServer(handler: Handler = () => undefined) {
  const mock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const special = await handler(url, init);
    if (special) {
      return special;
    }
    if (url === "/api/v1/session") {
      return json(200, { owner: { username: "admin" }, csrf_token: "c".repeat(64), request_id: requestId });
    }
    if (url === "/api/v1/status") {
      return json(200, statusBody());
    }
    if (url === "/api/v1/redis/status") {
      return json(200, { state: "not_configured", request_id: requestId });
    }
    if (url.startsWith("/api/v1/audit")) {
      return json(200, { events: [], request_id: requestId });
    }
    if (url === "/api/v1/redis/users" && init?.method === "POST") {
      return json(201, {
        resource: { type: "redis_user", name: "mailer" },
        user: aclUser("mailer"),
        credential: {
          username: "mailer",
          password: secret,
          one_time: true,
          urls: { primary: `rediss://mailer:${secret}@rs.example.com:6380/0` },
        },
        acl_persisted: true,
        request_id: requestId,
      });
    }
    if (url === "/api/v1/redis/users") {
      return json(200, { state: "ok", users: [aclUser("project_a")], truncated: false, request_id: requestId });
    }
    if (url.startsWith("/api/v1/redis/users/")) {
      const username = url.split("/").pop() ?? "";
      return json(200, {
        state: "ok",
        user: { ...aclUser(username), commands: [], categories: [] },
        request_id: requestId,
      });
    }
    if (url.startsWith("/api/v1/search")) {
      return json(200, {
        groups: [
          { id: "postgres_databases", label: "PostgreSQL databases", service: "postgres", status: "ok", hits: [] },
          {
            id: "redis_acl_users",
            label: "Redis ACL users",
            service: "redis",
            status: "ok",
            hits: [{ id: "redis_acl_user:project_a", type: "redis_acl_user", label: "project_a" }],
          },
        ],
        request_id: requestId,
      });
    }
    if (url === "/api/v1/auth/logout") {
      return json(200, { request_id: requestId });
    }
    return json(404, { error: { code: "not_found", message: "Not found" } });
  });
  vi.stubGlobal("fetch", mock);
  return mock;
}

const page = (name: string) => screen.findByRole("heading", { name, level: 1 });
/** By the title in the browser tab: the group and the name from the menu. */
const titled = (name: string) => waitFor(() => expect(document.title).toBe(`${name} \u2014 Redgres`));
const button = (name: string | RegExp) => screen.getByRole("button", { name });

function open(name: string) {
  fireEvent.click(within(screen.getByRole("navigation", { name: "Primary" })).getByRole("link", { name }));
}

async function openTicket() {
  render(<App />);
  await page("Overview");
  open("Audit");
  await page("Audit");
  open("ACL users");
  fireEvent.click(await screen.findByRole("button", { name: "Create ACL user" }));
  const dialog = await screen.findByRole("dialog", { name: "Create ACL user" });
  fireEvent.change(within(dialog).getByLabelText("Username"), { target: { value: "mailer" } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Create" }));
  await screen.findByText(secret);
}

function ownerItem(name: string) {
  fireEvent.click(button("admin"));
  fireEvent.click(screen.getByRole("menuitem", { name }));
}

async function searchHit(typed: string, hit: string | RegExp) {
  fireEvent.click(button("Search"));
  const dialog = await screen.findByRole("dialog", { name: "Search" });
  fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: typed } });
  fireEvent.click(await within(dialog).findByRole("button", { name: hit }));
}

beforeEach(() => {
  window.history.replaceState(null, "", "/");
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("leaving a one-time password", () => {
  const gone = async () => {
    await waitFor(() => expect(document.body.textContent).not.toContain(secret));
  };
  const exits: [string, () => void | Promise<void>, () => Promise<unknown>][] = [
    ["a sidebar page", () => open("Backup and restore"), () => titled("Server · Backup and restore")],
    ["a page of the other engine", () => open("Databases"), () => page("Databases")],
    ["the brand link", () => fireEvent.click(screen.getByRole("link", { name: "Redgres home" })), () => page("Overview")],
    ["Help", () => fireEvent.click(button("Help")), () => page("Documentation")],
    ["the health mark", () => fireEvent.click(button(/Open Overview$/)), () => page("Overview")],
    ["Back", () => act(() => window.history.back()), () => page("Audit")],
    ["a page found by search", () => searchHit("overview", /^Overview/), () => page("Overview")],
    ["an article found by search", () => searchHit("tickets", /^Passwords and tickets/), () => page("Passwords and tickets")],
    ["a user found by search", () => searchHit("project_a", /project_a/), () => screen.findByRole("region", { name: "ACL user details" })],
    [
      "another user in the list",
      () => fireEvent.click(screen.getByRole("button", { name: /^project_a/ })),
      () => screen.findByRole("region", { name: "ACL user details" }),
    ],
    ["Change password", () => ownerItem("Change password"), () => screen.findByRole("dialog", { name: "Change password" })],
    ["Sign out", () => ownerItem("Sign out"), () => screen.findByRole("heading", { name: "Sign in" })],
  ];

  it.each(exits)("asks before %s, and does what the answer says", async (_name, exit, arrived) => {
    stubServer();
    await openTicket();
    await exit();
    expect((await screen.findByText(question)).closest('[role="group"]')).toHaveAccessibleName(question);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(button("Stay")).toHaveFocus();
    await waitFor(() => expect(window.location.pathname).toBe("/redis"));

    fireEvent.click(button("Stay"));
    expect(screen.queryByText(question)).not.toBeInTheDocument();
    expect(screen.getByText(secret)).toBeInTheDocument();
    expect(await page("ACL users")).toBeInTheDocument();
    expect(document.activeElement?.closest(".credential-ticket")).not.toBeNull();

    await exit();
    fireEvent.click(await screen.findByText("Leave"));
    await arrived();
    await gone();
  });

  it("keeps the history whole when Back is stopped, then lets Forward and Back work", async () => {
    stubServer();
    await openTicket();
    const length = window.history.length;
    act(() => window.history.back());
    fireEvent.click(await screen.findByRole("button", { name: "Stay" }));
    await waitFor(() => expect(window.location.pathname).toBe("/redis"));
    act(() => window.history.go(-2));
    fireEvent.click(await screen.findByRole("button", { name: "Leave" }));
    await page("Overview");
    expect(window.location.pathname).toBe("/");
    expect(window.history.length).toBe(length);
    act(() => window.history.forward());
    await page("Audit");
    act(() => window.history.forward());
    await page("ACL users");
    expect(document.body.textContent).not.toContain(secret);
  });

  it("goes to the right page when Leave comes before the stopped Back is undone", async () => {
    stubServer();
    await openTicket();
    // Without act(), which would wait longer than this test may.
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", false);
    const stopped = new Promise((resolve) => window.addEventListener("popstate", resolve, { once: true }));
    window.history.back();
    await stopped;
    // Only microtasks here: the undo is a timer in jsdom, so it cannot have run yet.
    for (let turn = 0; turn < 200 && !screen.queryByText("Leave"); turn += 1) {
      await Promise.resolve();
    }
    expect(window.location.pathname).toBe("/audit");
    fireEvent.click(screen.getByText("Leave"));
    await page("Audit");
    await waitFor(() => expect(window.location.pathname).toBe("/audit"));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(await page("Audit")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/audit");
    expect(window.history.state).toEqual({ index: 1, article: null });
  });

  it("knows its place in the history from the moment the shell is on the page", async () => {
    stubServer();
    let first: unknown = "never shown";
    const observer = new MutationObserver(() => {
      if (first === "never shown" && document.querySelector(".app-shell")) {
        first = window.history.state;
      }
    });
    observer.observe(document.body, { childList: true, subtree: true });
    render(<App />);
    await page("Overview");
    observer.disconnect();
    expect(first).toEqual({ index: 0, article: null });
  });

  it("asks before Forward", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    open("ACL users");
    await page("ACL users");
    open("Backup and restore");
    await titled("Server · Backup and restore");
    act(() => window.history.back());
    fireEvent.click(await screen.findByRole("button", { name: "Create ACL user" }));
    fireEvent.change(await screen.findByLabelText("Username"), { target: { value: "mailer" } });
    fireEvent.click(button("Create"));
    await screen.findByText(secret);
    act(() => window.history.forward());
    fireEvent.click(await screen.findByRole("button", { name: "Leave" }));
    await titled("Server · Backup and restore");
    expect(window.location.pathname).toBe("/backups");
  });

  it.each(["Copy password", "Copy URL"])("does not ask after %s", async (copy) => {
    vi.stubGlobal("navigator", { ...window.navigator, clipboard: { writeText: vi.fn(async () => {}) } });
    stubServer();
    await openTicket();
    fireEvent.click(button(copy));
    await screen.findByText(/copied\.$/);
    open("Backup and restore");
    await titled("Server · Backup and restore");
    await gone();
  });

  it("still asks when only the username was copied", async () => {
    vi.stubGlobal("navigator", { ...window.navigator, clipboard: { writeText: vi.fn(async () => {}) } });
    stubServer();
    await openTicket();
    fireEvent.click(button("Copy username"));
    await screen.findByText(/copied\.$/);
    open("Backup and restore");
    expect(await screen.findByText(question)).toBeInTheDocument();
  });

  it("does not ask after the owner says it is copied", async () => {
    stubServer();
    await openTicket();
    fireEvent.click(button("I have copied it"));
    await gone();
    open("Backup and restore");
    await titled("Server · Backup and restore");
  });

  it("ignores the search shortcut while the ticket is open", async () => {
    stubServer();
    await openTicket();
    fireEvent.keyDown(document.body, { key: "/" });
    fireEvent.keyDown(document.body, { key: "k", ctrlKey: true });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    fireEvent.click(button("I have copied it"));
    fireEvent.keyDown(document.body, { key: "/" });
    expect(screen.getByRole("dialog", { name: "Search" })).toBeInTheDocument();
    await settled();
  });

  it("clears the password without asking when the session ends, even with the question open", async () => {
    let live = true;
    const rotated = { credential: { username: "project_a", password: secret, one_time: true }, acl_persisted: true };
    stubServer((url) => {
      if (url.endsWith("/rotate")) {
        return json(200, { ...rotated, request_id: requestId });
      }
      return !live && url.startsWith("/api/v1/redis/users/") ? json(401, { error: { code: "unauthorized" } }) : undefined;
    });
    render(<App />);
    await page("Overview");
    open("ACL users");
    fireEvent.click(await screen.findByRole("button", { name: /^project_a/ }));
    const details = await screen.findByRole("region", { name: "ACL user details" });
    fireEvent.click(await within(details).findByRole("button", { name: "Rotate" }));
    const dialog = await screen.findByRole("dialog");
    const typed = within(dialog).queryByRole("textbox");
    if (typed) {
      fireEvent.change(typed, { target: { value: "project_a" } });
    }
    const buttons = within(dialog).getAllByRole("button");
    fireEvent.click(buttons.find((item) => /rotate/i.test(item.textContent ?? "")) ?? buttons[0]);
    await screen.findByText(secret);
    open("Backup and restore");
    await screen.findByText(question);
    live = false;
    fireEvent.click(within(details).getByRole("button", { name: "Disable" }));
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(secret);
  });
});

describe("owner menu keys", () => {
  async function openMenu() {
    stubServer();
    render(<App />);
    await page("Overview");
    const trigger = button("admin");
    trigger.focus();
    fireEvent.keyDown(trigger, { key: "ArrowDown" });
    return { trigger, change: screen.getByRole("menuitem", { name: "Change password" }), out: screen.getByRole("menuitem", { name: "Sign out" }) };
  }

  it("moves with the arrows, Home and End, and wraps", async () => {
    const { change, out } = await openMenu();
    expect(change).toHaveFocus();
    fireEvent.keyDown(change, { key: "ArrowDown" });
    expect(out).toHaveFocus();
    fireEvent.keyDown(out, { key: "ArrowDown" });
    expect(change).toHaveFocus();
    fireEvent.keyDown(change, { key: "ArrowUp" });
    expect(out).toHaveFocus();
    fireEvent.keyDown(out, { key: "Home" });
    expect(change).toHaveFocus();
    fireEvent.keyDown(change, { key: "End" });
    expect(out).toHaveFocus();
  });

  it.each(["Escape", "Tab"])("closes on %s and returns to its button", async (key) => {
    const { trigger, change } = await openMenu();
    fireEvent.keyDown(change, { key });
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });

  it("focuses the first item when opened by a click, and the last on ArrowUp", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    fireEvent.click(button("admin"));
    expect(screen.getByRole("menuitem", { name: "Change password" })).toHaveFocus();
    fireEvent.click(button("admin"));
    fireEvent.keyDown(button("admin"), { key: "ArrowUp" });
    expect(screen.getByRole("menuitem", { name: "Sign out" })).toHaveFocus();
  });
});

describe("focus between pages", () => {
  it("offers a skip link first, which leaves the address alone", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    const skip = screen.getByRole("link", { name: "Skip to content" });
    expect(document.querySelector("a[href], button")).toBe(skip);
    fireEvent.click(skip);
    expect(screen.getByRole("main")).toHaveFocus();
    expect(window.location.hash).toBe("");
  });

  it("moves to the page heading on a change of page, but not on the first load", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    expect(document.body).toHaveFocus();
    open("Audit");
    expect(await page("Audit")).toHaveFocus();
    act(() => window.history.back());
    await waitFor(() => expect(screen.getByRole("heading", { name: "Overview", level: 1 })).toHaveFocus());
  });

  it("leaves focus to the details when search opens them", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    const heading = vi.spyOn(HTMLHeadingElement.prototype, "focus");
    await searchHit("project_a", /project_a/);
    const details = await screen.findByRole("region", { name: "ACL user details" });
    await waitFor(() => expect(details).toHaveFocus());
    expect(heading).not.toHaveBeenCalled();
    heading.mockRestore();
  });

  it("has one first-level heading while an article is open", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    open("Documentation");
    fireEvent.click(await screen.findByRole("button", { name: /^Using search / }));
    expect(screen.getAllByRole("heading", { level: 1 }).map((item) => item.textContent)).toEqual(["Using search"]);
  });
});

describe("refresh", () => {
  it("keeps the last answer on Overview until the new one arrives", async () => {
    let answer: (response: Response) => void = () => {};
    let hold = false;
    stubServer((url) => (hold && url === "/api/v1/status" ? new Promise<Response>((resolve) => (answer = resolve)) : undefined));
    render(<App />);
    await page("Overview");
    const row = await screen.findByLabelText("PgBouncer: Reachable");
    hold = true;
    fireEvent.click(button("Refresh"));
    expect(screen.getByLabelText("PgBouncer: Reachable")).toBe(row);
    expect(row.closest("ul")).toHaveAttribute("aria-busy", "true");
    expect(screen.queryByLabelText("Checking health. Open Overview")).not.toBeInTheDocument();
    await act(async () => answer(json(200, statusBody("unavailable"))));
    expect(await screen.findByLabelText("PgBouncer: Unavailable")).toBeInTheDocument();
    await waitFor(() => expect(row.closest("ul") ?? document.querySelector("ul[aria-busy]")).toHaveAttribute("aria-busy", "false"));
  });

  it("does not keep an old answer when the new check fails", async () => {
    let fail = false;
    stubServer((url) => (fail && url === "/api/v1/status" ? json(503, { error: { message: "Storage is gone" } }) : undefined));
    render(<App />);
    await screen.findByLabelText("PgBouncer: Reachable");
    fail = true;
    fireEvent.click(button("Refresh"));
    expect(await screen.findByText("Storage is gone.")).toBeInTheDocument();
    expect(screen.queryByLabelText("PgBouncer: Reachable")).not.toBeInTheDocument();
    expect(screen.getAllByLabelText("Health: No answer. Open Overview").length).toBeGreaterThan(0);
  });
});

it("says the health in words, where its button leads, and every change by itself", async () => {
  stubServer((url) => (url === "/api/v1/status" ? json(200, statusBody("unavailable")) : undefined));
  render(<App />);
  const mark = await screen.findByRole("button", { name: "Health: Needs a look. Open Overview" });
  expect(mark).toHaveTextContent(/^Needs a look$/);
  // Outside the button: inside, it would be a part of its name.
  const spoken = mark.parentElement!.querySelector("[aria-live]");
  expect(spoken).toHaveTextContent(/^Health: Needs a look$/);
  expect(mark).not.toContainElement(spoken as HTMLElement);
});

it("counts in the mark what needs a look, and says the same at the top of Overview", async () => {
  const since = new Date(Date.now() - 3 * 60 * 60 * 1000).toISOString();
  const findings = [
    { id: "redis_down", level: "serious", since, params: {} },
    { id: "backup", level: "look", since, params: { reason: "failed" } },
    { id: "new_address", level: "note", since, params: { address: "203.0.113.9", count: 1, at: since } },
  ];
  stubServer((url) => (url === "/api/v1/status" ? json(200, { ...statusBody("ok"), findings }) : undefined));
  render(<App />);
  expect(await screen.findByRole("button", { name: "Health: Needs a look (2). Open Overview" })).toHaveTextContent(/^Needs a look \(2\)$/);
  const list = screen.getByRole("region", { name: "Needs a look" });
  expect(
    within(list)
      .getAllByRole("listitem")
      .map((item) => item.querySelector("p")!.textContent),
  ).toEqual([
    "Redis does not answer, so caches, sessions and queues do not work. For 3 hours.",
    "The last backup did not work. For 3 hours.",
    "Somebody signed in to the console from 203.0.113.9, which was not seen in the last 90 days. 3 hours ago.",
  ]);
  fireEvent.click(within(list).getByRole("button", { name: "Backup and restore" }));
  expect(await screen.findByRole("heading", { level: 1, name: "Backup and restore" })).toBeInTheDocument();
});

describe("the menu of the owner", () => {
  it("holds actions only, and the version stands below it", async () => {
    stubServer((url) =>
      url === "/api/v1/session" ? json(200, { owner: { username: "admin" }, csrf_token: "c".repeat(64), version: "1.2.3", request_id: requestId }) : undefined,
    );
    render(<App />);
    await page("Overview");
    fireEvent.click(button("admin"));
    const menu = screen.getByRole("menu", { name: "admin" });
    expect([...menu.children].map((child) => child.getAttribute("role"))).toEqual(["menuitem", "menuitem"]);
    expect(screen.getByText("Redgres 1.2.3")).toBeVisible();
    expect(menu).toHaveAccessibleDescription("Redgres 1.2.3");
  });
});

describe("menu drawer", () => {
  it("gives focus back at once and is inert while it slides out", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    fireEvent.click(button("Open menu"));
    const drawer = screen.getByRole("dialog", { name: "Navigation" });
    fireEvent.keyDown(drawer, { key: "Escape" });
    expect(button("Open menu")).toHaveFocus();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(drawer.parentElement).toHaveAttribute("inert");
  });
});

describe("trees in the menu", () => {
  const names = ["PostgreSQL", "Redis", "Server"] as const;
  const tree = (name: string) => within(screen.getByRole("navigation", { name: "Primary" })).getByRole("button", { name });
  const pagesOf = (name: string) =>
    within(document.getElementById(tree(name).getAttribute("aria-controls") ?? "")!)
      .getAllByRole("link")
      .map((link) => link.textContent);
  const unfolded = () => names.filter((name) => tree(name).getAttribute("aria-expanded") === "true");

  it("show their pages until they are folded, each on its own", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    expect(unfolded()).toEqual(names);
    expect(names.map(pagesOf)).toEqual([
      ["Databases", "Activity", "Security overview", "Extensions", "pgAdmin"],
      ["Keys", "ACL users", "Permission presets", "Redis Insight"],
      ["Live stats", "Backup and restore", "Updates and clean-up", "Logs", "Audit", "Terminal", "Domain & Network"],
    ]);
    fireEvent.click(tree("Redis"));
    expect(unfolded()).toEqual(["PostgreSQL", "Server"]);
    fireEvent.click(tree("Server"));
    expect(unfolded()).toEqual(["PostgreSQL"]);
    fireEvent.click(tree("Redis"));
    expect(unfolded()).toEqual(["PostgreSQL", "Redis"]);
    expect(await page("Overview")).toBeInTheDocument();
  });

  it("leave the pages that stand alone outside", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    for (const name of ["Overview", "API and MCP", "Settings", "Documentation"]) {
      const link = within(screen.getByRole("navigation", { name: "Primary" })).getByRole("link", { name });
      expect(link.closest(".nav-tree")).toBeNull();
    }
  });

  it.each([
    ["Redis", "Permission presets"],
    ["Server", "Audit"],
  ])("stand for the open page while they are folded around it: %s", async (name, inside) => {
    stubServer();
    render(<App />);
    await page("Overview");
    open(inside);
    await page(inside);
    expect(tree(name)).not.toHaveAttribute("aria-current");
    fireEvent.click(tree(name));
    for (const each of names) {
      if (each === name) {
        expect(tree(each)).toHaveAttribute("aria-current", "true");
      } else {
        expect(tree(each)).not.toHaveAttribute("aria-current");
      }
    }
  });

  it("unfold when one of their pages opens, from Search as well as with Back, and leave the others alone", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    names.forEach((name) => fireEvent.click(tree(name)));
    await searchHit("presets", /Permission presets/);
    await page("Permission presets");
    expect(unfolded()).toEqual(["Redis"]);
    await searchHit("audit", /^Audit/);
    await page("Audit");
    expect(unfolded()).toEqual(["Redis", "Server"]);
    fireEvent.click(tree("Redis"));
    act(() => window.history.back());
    await page("Permission presets");
    expect(unfolded()).toEqual(["Redis", "Server"]);
  });

  it("are open again after a reload, because nothing about them is stored", async () => {
    stubServer();
    const stored = vi.spyOn(Storage.prototype, "setItem");
    const view = render(<App />);
    await page("Overview");
    names.forEach((name) => fireEvent.click(tree(name)));
    expect(unfolded()).toEqual([]);
    expect(stored).not.toHaveBeenCalled();
    stored.mockRestore();
    view.unmount();
    render(<App />);
    await page("Overview");
    expect(unfolded()).toEqual(names);
  });

  it("say on the name of the server that a shell is open while its page is folded away", async () => {
    stubServer();
    const shell = vi.spyOn(terminalSession, "snapshot").mockReturnValue({ ...terminalSession.snapshot(), phase: "open" });
    render(<App />);
    await page("Overview");
    expect(within(screen.getByRole("navigation", { name: "Primary" })).getByRole("link", { name: /^Terminal/ })).toHaveAccessibleName(
      "Terminal, a shell is open",
    );
    expect(tree("Server")).toHaveAccessibleName("Server");
    fireEvent.click(tree("Server"));
    expect(tree("Server, a shell is open")).toHaveAttribute("aria-expanded", "false");
    shell.mockRestore();
  });

  it.each([
    [{ sending: { name: "a.age", size: 2, received: 1, trouble: "" as const }, error: null }, "a file is being sent"],
    [{ sending: null, error: { text: "There is not enough room." } }, "a file waits for you"],
  ])("say how it stands with a file that goes to the server", async (upload, words) => {
    stubServer();
    const file = vi.spyOn(fileSender, "snapshot").mockReturnValue(upload);
    render(<App />);
    await page("Overview");
    expect(within(screen.getByRole("navigation", { name: "Primary" })).getByRole("link", { name: /^Backup and restore/ })).toHaveAccessibleName(
      `Backup and restore, ${words}`,
    );
    fireEvent.click(tree("Server"));
    expect(tree(`Server, ${words}`)).toHaveAttribute("aria-expanded", "false");
    file.mockRestore();
  });
});

describe("a newer Redgres", () => {
  const care = (newer: boolean) => ({
    available: true,
    state: {
      at: "2026-12-24T07:30:00Z",
      plan: "1".repeat(32),
      package_count: 0,
      security_count: 0,
      release: { installed: "1.3.0", latest: "1.4.0", newer, notes: [] },
    },
    run: null,
  });
  const menu = () => within(screen.getByRole("navigation", { name: "Primary" }));
  const entry = () => menu().getByRole("link", { name: /^Updates and clean-up/ });

  it("is told quietly in the menu, below the owner menu and on Overview", async () => {
    const asked: string[] = [];
    stubServer((url) => {
      if (url === "/api/v1/session") {
        return json(200, { owner: { username: "admin" }, csrf_token: "c".repeat(64), version: "1.3.0", request_id: requestId });
      }
      if (url.startsWith("/api/v1/server/care")) {
        asked.push(url);
        return json(200, care(true));
      }
      return undefined;
    });
    window.history.replaceState(null, "", "/audit");
    render(<App />);
    await page("Audit");
    await waitFor(() => expect(entry()).toHaveAccessibleName("Updates and clean-up, Redgres 1.4.0 is out"));
    // Asked by the shell itself, so it does not count as use of the session.
    expect(asked).toEqual(["/api/v1/server/care?live=1"]);
    expect(screen.queryByRole("alert")).toBeNull();
    fireEvent.click(menu().getByRole("button", { name: "Server" }));
    expect(menu().getByRole("button", { name: "Server, Redgres 1.4.0 is out" })).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(button("admin"));
    expect(screen.getByRole("menu", { name: "admin" })).toHaveAccessibleDescription("Redgres 1.3.0, 1.4.0 is out");

    fireEvent.click(menu().getByRole("link", { name: "Overview" }));
    await page("Overview");
    fireEvent.click(await screen.findByRole("button", { name: "Redgres 1.4.0 is out" }));
    await page("Updates and clean-up");
  });

  it("is not told when it is installed, or when nobody knows", async () => {
    for (const answer of [json(200, care(false)), json(200, { available: false, state: null, run: null }), json(503, {})]) {
      let answered = false;
      stubServer((url) => {
        answered ||= url.startsWith("/api/v1/server/care");
        return url.startsWith("/api/v1/server/care") ? answer.clone() : undefined;
      });
      window.history.replaceState(null, "", "/audit");
      const view = render(<App />);
      await page("Audit");
      await waitFor(() => expect(answered).toBe(true));
      await act(async () => {});
      expect(entry()).toHaveAccessibleName("Updates and clean-up");
      view.unmount();
    }
  });
});

describe("the title in the browser tab", () => {
  it.each([
    ["/postgres/extensions", "PostgreSQL · Extensions", "Extensions"],
    ["/postgres/pgadmin", "PostgreSQL · pgAdmin", "pgAdmin"],
    ["/redis/insight", "Redis · Redis Insight", "Redis Insight"],
    ["/stats", "Server · Live stats", "Live stats"],
    ["/backups", "Server · Backup and restore", "Backup and restore"],
    ["/updates", "Server · Updates and clean-up", "Updates and clean-up"],
    ["/settings", "Settings", "Settings"],
  ])("follows the menu: %s", async (path, title, name) => {
    window.history.replaceState(null, "", path);
    stubServer();
    render(<App />);
    await titled(title);
    expect(within(screen.getByRole("navigation", { name: "Primary" })).getByRole("link", { name })).toHaveAttribute("aria-current", "page");
  });
});

describe("page links", () => {
  it("opens a page here on a plain click and leaves the others to the browser", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    const link = within(screen.getByRole("navigation", { name: "Primary" })).getByRole("link", { name: "Permission presets" });
    expect(link).toHaveAttribute("href", "/redis/presets");
    for (const kind of [{ ctrlKey: true }, { metaKey: true }, { shiftKey: true }, { button: 1 }]) {
      // true: the browser still does what the click asked for.
      expect(fireEvent.click(link, kind)).toBe(true);
    }
    expect(window.location.pathname).toBe("/");
    expect(fireEvent.click(link)).toBe(false);
    await page("Permission presets");
    expect(window.location.pathname).toBe("/redis/presets");
  });

  it("goes back from an article to its place in the list, and keeps it open on reload", async () => {
    stubServer();
    const view = render(<App />);
    await page("Overview");
    open("Documentation");
    fireEvent.click(await screen.findByRole("button", { name: /^Redis ACL users / }));
    await page("Redis ACL users");
    expect(window.location.pathname).toBe("/docs");
    expect(document.title).toBe("Redis ACL users \u2014 Redgres");
    view.unmount();
    render(<App />);
    await page("Redis ACL users");
    act(() => window.history.back());
    await page("Documentation");
    expect(document.title).toBe("Documentation \u2014 Redgres");
    await waitFor(() => expect(screen.getByRole("button", { name: /^Redis ACL users / })).toHaveFocus());
    act(() => window.history.back());
    await page("Overview");
  });

  it("leads back to the list when the page already shows what was opened from it", async () => {
    stubServer();
    render(<App />);
    await page("Overview");
    open("ACL users");
    fireEvent.click(await screen.findByRole("button", { name: /project_a/ }));
    expect(await screen.findByRole("region", { name: "ACL user details" })).toBeInTheDocument();
    open("ACL users");
    expect(screen.queryByRole("region", { name: "ACL user details" })).not.toBeInTheDocument();
    expect(await screen.findByRole("list", { name: "ACL users" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/redis");
  });

  it("goes from an ACL user to the keys it reaches, and to all keys from the menu", async () => {
    const asked: string[] = [];
    stubServer((url) => {
      if (url.startsWith("/api/v1/redis/keys")) {
        asked.push(url);
        return url.startsWith("/api/v1/redis/keys/groups")
          ? json(200, { prefix: "", groups: [], single: 1, scanned: 1, db_size: 1, complete: true })
          : json(200, { keys: [], cursor: "" });
      }
      return undefined;
    });
    render(<App />);
    await page("Overview");
    open("ACL users");
    fireEvent.click(await screen.findByRole("button", { name: /project_a/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Show these keys" }));
    await page("Keys");
    expect(asked).toContain("/api/v1/redis/keys/groups?prefix=project_a%3A");
    // The name of the group stays out of the address.
    expect(window.location.href).not.toContain("project_a");
    asked.length = 0;
    open("Keys");
    await waitFor(() => expect(asked).toContain("/api/v1/redis/keys/groups"));
    expect(screen.queryByRole("navigation", { name: "Key group" })).not.toBeInTheDocument();
  });
});
