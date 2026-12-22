import { render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import SecurityOverview from "./SecurityOverview";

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

function stubSecurity(databases: unknown[]) {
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
        connections: [{ database: "plain", user: "", client: "", application: "", state: "idle", count: 1 }],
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

afterEach(() => vi.unstubAllGlobals());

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

  it("marks a protected database by its name", async () => {
    stubSecurity([database("vault", { protected: true }), database("plain")]);
    render(<SecurityOverview />);
    const table = await screen.findByRole("table", { name: "Database security" });
    const [, vault, plain] = within(table).getAllByRole("row");
    expect(within(vault).getAllByRole("cell")[0]).toHaveTextContent("Protected");
    expect(plain).not.toHaveTextContent("Protected");
  });

  it("lets the keyboard scroll its wide tables", async () => {
    stubSecurity([database("plain")]);
    render(<SecurityOverview />);
    for (const name of ["Database security table", "Connection groups table"]) {
      expect(await screen.findByRole("region", { name })).toHaveAttribute("tabindex", "0");
    }
  });
});
