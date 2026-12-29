import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import SecurityOverview from "./SecurityOverview";
import { slowPlace } from "./activityText";

function database(name: string, extra: Record<string, unknown> = {}) {
  return {
    name,
    owner: `${name}_app`,
    protected: false,
    public_can_connect: false,
    owner_is_superuser: false,
    owner_can_login: true,
    owner_createdb: false,
    owner_createrole: false,
    owner_replication: false,
    active_connections: 0,
    rotation_eligible: true,
    ...extra,
  };
}

function stubSecurity(databases: unknown[], client = "") {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        summary: {
          database_count: databases.length,
          public_connect_count: 0,
          active_connection_count: 1,
          connection_group_count: 1,
          missing_password_count: 0,
        },
        saved_credential: { status: "ok", reason: "" },
        databases,
        connections: [{ database: "plain", user: "", client, application: "", state: "idle", count: 1 }],
        truncated: false,
      }),
    ),
  );
}

async function privileges() {
  const table = await screen.findByRole("table", { name: "Database security" });
  return within(table)
    .getAllByRole("row")
    .slice(1)
    .map((row) => within(row).getAllByRole("cell")[3].textContent);
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("SecurityOverview", () => {
  it("names only the privileges an owner has, and does not guess the ones it was not told", async () => {
    stubSecurity([
      database("plain"),
      database("more", { owner_createdb: true, owner_replication: true }),
      database("none", { owner_can_login: false }),
      database("unknown", {
        owner_can_login: undefined,
        owner_is_superuser: undefined,
        owner_createdb: undefined,
        owner_createrole: undefined,
        owner_replication: undefined,
      }),
    ]);
    render(<SecurityOverview />);
    expect(await privileges()).toEqual(["Log in", "Log in, Create databases, Replicate", "—", "Not available"]);
  });

  it("says User and Open connections, as Databases and Activity do", async () => {
    stubSecurity([database("plain")]);
    render(<SecurityOverview />);
    const heads = async (name: string) =>
      within(await screen.findByRole("table", { name }))
        .getAllByRole("columnheader")
        .map((head) => head.textContent);
    expect(await heads("Database security")).toEqual(["Database", "User", "Anyone can connect", "User privileges", "Connections", "Rotation eligible"]);
    expect(await heads("Connection groups")).toEqual(["Database", "User", "Client", "Application", "State", "Count"]);
    expect(screen.getByText("Open connections").closest("div")).toHaveTextContent("Open connections1");
    // The owner is who signs in to this console.
    expect(document.body).not.toHaveTextContent(/\bowner\b|\brole\b/i);
  });

  it("marks a protected database by its name", async () => {
    stubSecurity([database("vault", { protected: true }), database("plain")]);
    render(<SecurityOverview />);
    const table = await screen.findByRole("table", { name: "Database security" });
    const [, vault, plain] = within(table).getAllByRole("row");
    expect(within(vault).getAllByRole("cell")[0]).toHaveTextContent("Protected");
    expect(plain).not.toHaveTextContent("Protected");
  });

  it("says when PostgreSQL hides where a connection comes from, and leads to the way to change that", async () => {
    stubSecurity([database("plain")], "(hidden)");
    const onSelectArticle = vi.fn();
    render(<SecurityOverview onSelectArticle={onSelectArticle} />);
    expect(within(await screen.findByRole("table", { name: "Connection groups" })).getByText("(hidden)")).toBeInTheDocument();
    expect(screen.getByText(/PostgreSQL does not show Redgres where some connections come from\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "How to change that" }));
    expect(onSelectArticle).toHaveBeenCalledExactlyOnceWith("postgres-slow", slowPlace("rights"));
    cleanup();

    stubSecurity([database("plain")], "172.18.0.4/32");
    render(<SecurityOverview />);
    await screen.findByRole("table", { name: "Connection groups" });
    expect(screen.queryByRole("button", { name: "How to change that" })).not.toBeInTheDocument();
  });

  it("lets the keyboard scroll its wide tables", async () => {
    stubSecurity([database("plain")]);
    render(<SecurityOverview />);
    for (const name of ["Database security table", "Connection groups table"]) {
      expect(await screen.findByRole("region", { name })).toHaveAttribute("tabindex", "0");
    }
  });

  it("waits for PostgreSQL while it restarts, instead of calling it unavailable", async () => {
    vi.useFakeTimers();
    const pass = (milliseconds: number) => act(() => vi.advanceTimersByTimeAsync(milliseconds));
    const state = { available: true, open: false, applying: true, failed: "", sources: [], direct_port: "5432" };
    let applying = true;
    let up = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        if (String(input) === "/api/v1/postgres/access") {
          return Response.json({ access: { ...state, applying } });
        }
        return up
          ? Response.json({ summary: {}, databases: [database("plain")], connections: [] })
          : Response.json({ error: { code: "dependency_unavailable", message: "PostgreSQL is unavailable." } }, { status: 503 });
      }),
    );
    render(<SecurityOverview />);
    await pass(0);
    expect(screen.getByText("Applying the change")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    // The change is done, but PostgreSQL needs a moment more.
    applying = false;
    await pass(2_000);
    expect(screen.getByText("Closed")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    up = true;
    await pass(2_000);
    expect(screen.getByRole("table", { name: "Database security" })).toBeInTheDocument();
  });

  it("says that PostgreSQL does not answer when it stays away after the restart", async () => {
    vi.useFakeTimers();
    let applying = true;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) =>
        String(input) === "/api/v1/postgres/access"
          ? Response.json({ access: { available: true, open: false, applying, failed: "" } })
          : Response.json({ error: { code: "dependency_unavailable", message: "PostgreSQL is unavailable." } }, { status: 503 }),
      ),
    );
    render(<SecurityOverview />);
    await act(() => vi.advanceTimersByTimeAsync(0));
    applying = false;
    await act(() => vi.advanceTimersByTimeAsync(2_000));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(10_000));
    expect(screen.getByRole("alert")).toHaveTextContent("PostgreSQL did not answer, so it is not known who can reach the databases.");
  });

  const access = (state: Record<string, unknown>) => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) =>
        String(input) === "/api/v1/postgres/access"
          ? Response.json({ access: { available: true, applying: false, failed: "", direct_port: "5432", ...state } })
          : Response.json({ summary: {}, databases: [], connections: [] }),
      ),
    );
  };

  it.each([
    [{ open: false, sources: [] }, "Closed"],
    [{ open: true, sources: ["198.51.100.4/32", "198.51.100.5/32", "2001:db8::1/128"] }, "Open to 3 addresses"],
    [{ open: true, sources: ["198.51.100.4/32", "10.0.0.0/8"] }, "Open to 1 address and 1 network"],
    [{ open: true, sources: ["0.0.0.0/0", "::/0"] }, "Open to every address"],
    [{ open: false, sources: [], closed_because: "too_many_roles" }, "Closed", ". Redgres closed it by itself."],
    [{ open: true, sources: ["10.0.0.0/8"], closed_because: "not_managed" }, "Open to 1 network", ". Redgres tried to close it by itself."],
    [{ open: true, sources: ["10.0.0.0/8"], not_renewed_since: "2026-12-24T08:30:00Z" }, "Open to 1 network", ". Its rules are out of date."],
  ])("says in one line whether other computers may connect, and leads to the setting: %j", async (state, text, more = "") => {
    access(state);
    const onOpenSettings = vi.fn();
    render(<SecurityOverview onOpenSettings={onOpenSettings} />);
    expect(await screen.findByText(text)).toBeInTheDocument();
    expect(screen.getByText(text).closest("p")).toHaveTextContent(`Access from other computers: ${text}${more} Change in Settings`);
    expect(screen.queryByRole("button", { name: /Open access|Close access/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Change in Settings" }));
    expect(onOpenSettings).toHaveBeenCalledExactlyOnceWith("postgres");
  });

  it("leads to the documentation where there is no such setting", async () => {
    access({ available: false, open: false });
    const onSelectArticle = vi.fn();
    render(<SecurityOverview onSelectArticle={onSelectArticle} />);
    fireEvent.click(await screen.findByRole("button", { name: "How to open it by hand" }));
    expect(onSelectArticle).toHaveBeenCalledExactlyOnceWith("postgres-connect", "doc-open-it-by-hand");
    expect(screen.queryByRole("button", { name: "Change in Settings" })).not.toBeInTheDocument();
  });

  it("does not hide that such a PostgreSQL is open", async () => {
    access({ available: false, open: true });
    const onSelectArticle = vi.fn();
    render(<SecurityOverview onSelectArticle={onSelectArticle} />);
    const button = await screen.findByRole("button", { name: "How to close it by hand" });
    expect(button.closest("p")).toHaveTextContent("Access from other computers: open, not managed by Redgres.");
    fireEvent.click(button);
    expect(onSelectArticle).toHaveBeenCalledExactlyOnceWith("postgres-connect", "doc-close-it-by-hand");
  });
});
