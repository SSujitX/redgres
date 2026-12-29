import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import SettingsPage from "./SettingsPage";

const answers: Record<string, unknown> = {
  "/api/v1/postgres/access": {
    access: {
      available: true,
      open: false,
      applying: false,
      failed: "",
      address: "",
      suggested_address: "203.0.113.7",
      sources: [],
      direct_port: "5432",
      pooled_port: "6432",
      certificate: "self_signed",
      your_address: "198.51.100.4",
    },
  },
  "/api/v1/settings/changes": {
    switches: ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop", "redis_key_edit", "redis_key_delete"].map((name) => ({
      name,
      allowed: false,
      set_by: "console",
    })),
  },
  "/api/v1/auth/two-step": { on: false, since: null, recovery_codes_left: 0 },
  "/api/v1/storage": {
    disk: null,
    logs: { limit_mb: 1024, choices_mb: [512, 1024], used: null },
    audit: { keep_days: 365, choices_days: [90, 365], max_events: 100000, events: 0, oldest_at: null },
  },
  "/api/v1/alerts": { server_name: "db1", server_name_default: "db1", sign_ins: true, ways: [], most_ways: 5, life: null, unreadable: false },
};

function stubServer(away: string[]) {
  const asked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      asked.push(url);
      if (away.includes(url)) {
        throw new TypeError("Failed to fetch");
      }
      return Response.json(answers[url]);
    }),
  );
  return asked;
}

function open() {
  render(<SettingsPage csrf="c" onNavigate={() => {}} onSelectArticle={() => {}} onChangePassword={() => {}} />);
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("says once that the server does not answer, and one button asks for everything that is missing", async () => {
  const away = Object.keys(answers);
  const asked = stubServer(away);
  open();
  await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(1));
  expect(screen.getByRole("alert")).toHaveTextContent(/^Redgres did not answer, so the settings cannot be shown\.$/);
  expect(screen.getAllByRole("button", { name: "Try again" })).toHaveLength(1);
  // Every part says what is missing in it, and nothing looks as if it were turned off.
  for (const name of ["PostgreSQL", "Redis", "Logs and records", "Alerts", "Your sign-in"]) {
    expect(within(screen.getByRole("region", { name })).getAllByText(/not loaded\.$/).length).toBeGreaterThan(0);
  }
  expect(screen.queryByRole("switch")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Change password" })).toBeEnabled();

  away.length = 0;
  asked.length = 0;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.getByRole("heading", { name: "Settings", level: 1 })).toHaveFocus();
  await waitFor(() => expect(screen.getAllByRole("switch")).toHaveLength(7));
  expect(await screen.findAllByRole("combobox")).toHaveLength(2);
  expect(asked.filter((url) => url === "/api/v1/settings/changes")).toHaveLength(1);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("keeps what was loaded, and names the rest as missing", async () => {
  stubServer(["/api/v1/settings/changes"]);
  open();
  expect(await screen.findByRole("alert")).toHaveTextContent(/^Redgres did not answer, so some settings cannot be shown\.$/);
  expect(await screen.findByRole("button", { name: "Open access" })).toBeEnabled();
  expect(await screen.findAllByRole("combobox")).toHaveLength(2);
  expect(screen.getAllByText("The switches are not loaded.")).toHaveLength(2);
});

it("says it at the part itself when only the records did not load, because a message above would move the switches", async () => {
  const away = ["/api/v1/storage"];
  stubServer(away);
  open();
  const records = screen.getByRole("region", { name: "Logs and records" });
  expect(await within(records).findByRole("alert")).toHaveTextContent(/^Redgres did not answer, so the sizes on the disk cannot be shown\.$/);
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  away.length = 0;
  fireEvent.click(within(records).getByRole("button", { name: "Try again" }));
  expect(within(records).getByRole("heading", { name: "Logs and records" })).toHaveFocus();
  expect(await within(records).findAllByRole("combobox")).toHaveLength(2);
});

describe("a switch below who may connect", () => {
  const pass = (milliseconds: number) => act(() => vi.advanceTimersByTimeAsync(milliseconds));
  /** That of the alerts only opens a question, so it waits for nothing. */
  const switches = () => screen.getAllByRole("switch").filter((item) => item.closest('[aria-labelledby="settings-alerts"]') === null);
  const usable = () => switches().filter((item) => !item.hasAttribute("disabled")).length;

  /** The switches have their answer from the start; `state` answers who may connect. */
  function stubAccess(state: { access: () => Promise<Response> }) {
    const asked = { access: 0 };
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        if (url !== "/api/v1/postgres/access") {
          return Response.json(answers[url]);
        }
        asked.access += 1;
        return Promise.race([
          state.access(),
          new Promise<Response>((_, reject) => init?.signal?.addEventListener("abort", () => reject(new TypeError("aborted")))),
        ]);
      }),
    );
    return asked;
  }

  const answer = (more = {}) => {
    const { access } = answers["/api/v1/postgres/access"] as { access: object };
    return Response.json({ access: { ...access, ...more } });
  };

  it("cannot be used before that has its answer", async () => {
    let arrive = (_: Response) => {};
    stubAccess({ access: () => new Promise((done) => (arrive = done)) });
    open();
    expect(await screen.findByRole("combobox", { name: "Server logs" })).toBeInTheDocument();
    expect(switches()).toHaveLength(6);
    expect(usable()).toBe(0);
    arrive(answer({ open: true }));
    await waitFor(() => expect(usable()).toBe(6));
    expect(screen.getByRole("button", { name: "Close access" })).toBeInTheDocument();
  });

  it("can be used after ten seconds without an answer, and a later answer then waits for the owner", async () => {
    vi.useFakeTimers();
    const state = { access: () => new Promise<Response>(() => {}) };
    const asked = stubAccess(state);
    open();
    await pass(9_900);
    expect(usable()).toBe(0);
    await pass(200);
    expect(usable()).toBe(6);
    expect(screen.getByRole("alert")).toHaveTextContent(/^Redgres could not find out whether other computers may connect\.$/);
    const before = asked.access;
    state.access = async () => answer({ open: true });
    await pass(60_000);
    expect(asked.access).toBe(before);
    expect(screen.queryByRole("button", { name: "Close access" })).not.toBeInTheDocument();

    let arrive = (_: Response) => {};
    state.access = () => new Promise((done) => (arrive = done));
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "PostgreSQL" })).toHaveFocus();
    expect(usable()).toBe(0);
    arrive(answer({ open: true }));
    await pass(0);
    expect(usable()).toBe(6);
    expect(screen.getByRole("button", { name: "Close access" })).toBeInTheDocument();
  });

  it("cannot be used while access is being changed, because its row grows when that is done", async () => {
    vi.useFakeTimers();
    let applying = true;
    stubAccess({ access: async () => answer({ applying, open: !applying }) });
    open();
    await pass(0);
    expect(switches()).toHaveLength(6);
    expect(usable()).toBe(0);
    applying = false;
    await pass(2_000);
    expect(usable()).toBe(6);
  });
});
