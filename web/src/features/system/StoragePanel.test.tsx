import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Storage } from "../../api/storage";
import StoragePanel from "./StoragePanel";

const GB = 1024 ** 3;
const MB = 1024 ** 2;

const full: Storage = {
  disk: { total_bytes: 80 * GB, free_bytes: 41.5 * GB },
  logs: {
    limit_mb: 1024,
    choices_mb: [256, 512, 1024, 2048, 5120],
    used: { system_bytes: 512 * MB, database_bytes: 100.5 * MB },
  },
  audit: { keep_days: 90, choices_days: [30, 90, 180, 365], max_events: 100000, events: 12480, oldest_at: "2026-10-03T08:00:00.25Z" },
};

type Put = { path: string; body: Record<string, unknown> };

/** A server that keeps what it is told. `answer` may refuse, or answer later. */
function stubServer(first: Partial<Storage> = {}, answer: (put: Put) => Response | undefined | Promise<Response | undefined> = () => undefined) {
  const state = { storage: { ...full, ...first }, puts: [] as Put[], reads: 0, read: (): Response | undefined => undefined };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method !== "PUT") {
        state.reads += 1;
        return state.read() ?? Response.json(state.storage);
      }
      const put = { path: String(input), body: JSON.parse(String(init.body)) as Record<string, unknown> };
      expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("c");
      state.puts.push(put);
      const refusal = await answer(put);
      if (refusal) {
        return refusal;
      }
      const { logs, audit } = state.storage;
      state.storage = put.path.endsWith("/logs")
        ? { ...state.storage, logs: { ...logs, limit_mb: Number(put.body.limit_mb) } }
        : { ...state.storage, audit: { ...audit, keep_days: Number(put.body.keep_days) } };
      return Response.json({ request_id: "r" });
    }),
  );
  return state;
}

const refuse = (status: number, code: string, message: string, headers?: HeadersInit) =>
  Response.json({ error: { code, message } }, { status, headers });

afterEach(() => vi.unstubAllGlobals());

const logs = () => screen.findByRole("combobox", { name: "Server logs" });
const audit = () => screen.findByRole("combobox", { name: "Audit log" });
const choose = (select: HTMLElement, value: number) => {
  select.focus();
  fireEvent.change(select, { target: { value: String(value) } });
};

describe("disk space", () => {
  it("says what is there, what it takes and how much of it stays", async () => {
    stubServer();
    render(<StoragePanel csrf="c" />);
    expect(screen.getByRole("status")).toHaveTextContent("Loading disk space.");
    const limit = await logs();
    expect(screen.queryByText("Loading disk space.")).not.toBeInTheDocument();
    expect(screen.getByText("41.5 GB free of 80 GB")).toBeInTheDocument();
    expect(limit).toHaveDisplayValue("Keep at most 1\u00a0GB");
    expect(within(limit).getAllByRole("option").map((option) => option.textContent)).toEqual([
      "Keep at most 256\u00a0MB",
      "Keep at most 512\u00a0MB",
      "Keep at most 1\u00a0GB",
      "Keep at most 2\u00a0GB",
      "Keep at most 5\u00a0GB",
    ]);
    expect(limit).toHaveAccessibleDescription(
      "System 512\u00a0MB, PostgreSQL with PgBouncer 100.5\u00a0MB. Checked every hour, the oldest go first.",
    );
    const days = await audit();
    expect(within(days).getAllByRole("option").map((option) => option.textContent)).toEqual([
      "Keep for 30 days",
      "Keep for 90 days",
      "Keep for 6 months",
      "Keep for 1 year",
    ]);
    expect(days).toHaveDisplayValue("Keep for 90 days");
    expect(days).toHaveAccessibleDescription("12,480 entries since 3 Oct 2026. Never more than 100,000.");
    expect(screen.getByText(/30 MB each/)).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("warns when less than a tenth of the disk is free, and leads to what helps", async () => {
    stubServer({ disk: { total_bytes: 100 * GB, free_bytes: 9.9 * GB } });
    const onSelectArticle = vi.fn();
    render(<StoragePanel csrf="c" onSelectArticle={onSelectArticle} />);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Only 9% of the disk is free. PostgreSQL stops when the disk is full.",
    );
    fireEvent.click(screen.getByRole("button", { name: "What to do" }));
    expect(onSelectArticle).toHaveBeenCalledExactlyOnceWith("disk-space", "doc-if-the-disk-is-full");
  });

  it("does not warn at a tenth, and does not say 0% of a full disk", async () => {
    const server = stubServer({ disk: { total_bytes: 100 * GB, free_bytes: 10 * GB } });
    const view = render(<StoragePanel csrf="c" />);
    await logs();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    server.storage = { ...full, disk: { total_bytes: 100 * GB, free_bytes: 0 } };
    view.rerender(<StoragePanel csrf="c" refreshNonce={1} />);
    expect(await screen.findByRole("alert")).toHaveTextContent("Less than 1% of the disk is free.");
  });

  it("leaves out the disk and says that the size of the logs is not known, and both can still be set", async () => {
    stubServer({ disk: null, logs: { ...full.logs, used: null }, audit: { ...full.audit, events: 0, oldest_at: null } });
    render(<StoragePanel csrf="c" />);
    expect(await logs()).toHaveAccessibleDescription(
      "The size cannot be read right now. Checked every hour, the oldest go first.",
    );
    expect(screen.queryByRole("heading", { name: "Disk" })).not.toBeInTheDocument();
    expect(await audit()).toHaveAccessibleDescription("No entries yet. Never more than 100,000.");
  });

  it("offers another try when it could not be loaded", async () => {
    const server = stubServer();
    server.read = () => new Response("", { status: 503 });
    render(<StoragePanel csrf="c" />);
    expect(await screen.findByRole("alert")).toHaveTextContent("These sizes could not be loaded. Try again.");
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    server.read = () => undefined;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(screen.getByRole("region", { name: "Disk space" })).toHaveFocus();
    expect(await logs()).toHaveValue("1024");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("keeps the last answer when reading it again fails", async () => {
    const server = stubServer();
    const view = render(<StoragePanel csrf="c" />);
    await logs();
    server.read = () => new Response("", { status: 500 });
    view.rerender(<StoragePanel csrf="c" refreshNonce={1} />);
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(await logs()).toHaveValue("1024");
  });
});

describe("keeping more", () => {
  it("is saved at once, without a password, and focus stays", async () => {
    const server = stubServer();
    render(<StoragePanel csrf="c" />);
    const limit = await logs();
    choose(limit, 5120);
    expect(limit).toHaveValue("5120");
    await waitFor(() => expect(server.reads).toBe(2));
    expect(server.puts).toEqual([{ path: "/api/v1/storage/logs", body: { limit_mb: 5120 } }]);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(limit).toHaveValue("5120");
    expect(limit).toHaveFocus();
  });

  it("goes back to the old choice and says why when it was not saved", async () => {
    stubServer({}, () => refuse(503, "dependency_unavailable", "Storage is unavailable"));
    render(<StoragePanel csrf="c" />);
    const days = await audit();
    choose(days, 365);
    expect(await screen.findByRole("alert")).toHaveTextContent("Storage is unavailable.");
    expect(days).toHaveValue("90");
    expect(days).toHaveAccessibleDescription(/Storage is unavailable\.$/);
    expect(days).toHaveFocus();
  });

  it("takes no second choice while the first is on its way, but the other row does", async () => {
    let finish: () => void = () => {};
    const first = new Promise<undefined>((resolve) => (finish = () => resolve(undefined)));
    const server = stubServer({}, ({ path }) => (path.endsWith("/logs") ? first : undefined));
    render(<StoragePanel csrf="c" />);
    const limit = await logs();
    choose(limit, 2048);
    expect(limit).toHaveAttribute("aria-disabled", "true");
    choose(limit, 5120);
    choose(limit, 256);
    expect(limit).toHaveValue("2048");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    const days = await audit();
    choose(days, 180);
    await waitFor(() => expect(server.storage.audit.keep_days).toBe(180));
    await act(async () => finish());
    await waitFor(() => expect(limit).not.toHaveAttribute("aria-disabled"));
    expect(limit).toHaveValue("2048");
    expect(days).toHaveValue("180");
    expect(server.puts.map((put) => put.body)).toEqual([{ limit_mb: 2048 }, { keep_days: 180 }]);
  });

  it("asks after all when the server knows a higher value", async () => {
    stubServer({}, ({ body }) => (body.owner_password ? undefined : refuse(403, "reauth_required", "no")));
    render(<StoragePanel csrf="c" />);
    choose(await audit(), 180);
    expect(await screen.findByRole("dialog", { name: "Keep the audit log for 6 months?" })).toBeInTheDocument();
  });
});

describe("keeping less", () => {
  it("says what is deleted, takes the password and gives the focus back", async () => {
    const answers = [refuse(403, "reauth_required", "no"), undefined];
    const server = stubServer({}, () => answers.shift());
    render(<StoragePanel csrf="c" />);
    const days = await audit();
    choose(days, 30);
    const dialog = screen.getByRole("dialog", { name: "Keep the audit log for 30 days?" });
    expect(dialog).toHaveTextContent("Entries older than 30 days are deleted. This cannot be undone.");
    expect(server.puts).toEqual([]);
    const password = within(dialog).getByLabelText("Your Redgres password");
    const confirm = within(dialog).getByRole("button", { name: "Delete old entries" });
    expect(confirm).toBeDisabled();
    fireEvent.change(password, { target: { value: "wrong" } });
    fireEvent.click(confirm);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    expect(password).toHaveValue("");
    await waitFor(() => expect(password).toHaveFocus());
    fireEvent.change(password, { target: { value: "right" } });
    fireEvent.click(confirm);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(days).toHaveValue("30");
    expect(days).toHaveFocus();
    expect(server.puts).toEqual([
      { path: "/api/v1/storage/audit", body: { keep_days: 30, owner_password: "wrong" } },
      { path: "/api/v1/storage/audit", body: { keep_days: 30, owner_password: "right" } },
    ]);
    // What is left is counted again.
    await waitFor(() => expect(server.reads).toBe(2));
  });

  it("puts the old choice back on Cancel", async () => {
    const server = stubServer();
    render(<StoragePanel csrf="c" />);
    const limit = await logs();
    choose(limit, 256);
    const dialog = screen.getByRole("dialog", { name: "Keep at most 256\u00a0MB of server logs?" });
    expect(dialog).toHaveTextContent(
      "The oldest lines of the system, PostgreSQL and PgBouncer are deleted until the rest fits into 256 MB. This cannot be undone.",
    );
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(limit).toHaveValue("1024");
    expect(limit).toHaveFocus();
    expect(server.puts).toEqual([]);
  });

  it("counts down after too many wrong passwords", async () => {
    stubServer({}, () => refuse(429, "rate_limited", "Too many wrong passwords. Try again later.", { "Retry-After": "40" }));
    render(<StoragePanel csrf="c" />);
    choose(await logs(), 512);
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "guess" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete old logs" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Too many wrong passwords. Try again in 40 seconds.");
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "again" } });
    expect(within(dialog).getByRole("button", { name: "Delete old logs" })).toBeDisabled();
  });
});
