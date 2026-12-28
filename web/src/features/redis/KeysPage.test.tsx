import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { KeyEntry, KeyGroup, KeyItem, KeyValue } from "../../api/redisKeys";
import type { ChangeKind, ChangeSwitch } from "../../api/settings";
import KeysPage from "./KeysPage";

const base = "/api/v1/redis/keys";

type Call = { url: URL; method: string; body: Record<string, unknown> | null; csrf: string | null };
type Answer = (call: Call) => Response | Promise<Response> | undefined;

let calls: Call[] = [];
let allowed: Partial<Record<ChangeKind, ChangeSwitch>> = {};
let values: Record<string, Partial<KeyValue>> = {};

function item(name: string, more: Partial<KeyItem> = {}): KeyItem {
  return {
    id: `id-${name}`,
    name,
    printable: true,
    type: "string",
    ttl_ms: null,
    size_bytes: 72,
    length: 5,
    preview: "hello",
    ...more,
  };
}

function entry(field: string | null, value: string, more: Partial<KeyEntry> = {}): KeyEntry {
  return { field, value, cut: false, printable: true, ...more };
}

const stored = [
  item("shop:config", { type: "hash", length: 2, preview: "currency: EUR" }),
  item("shop:queue", { type: "list", length: 2, preview: "a" }),
  item("shop:tags", { type: "set", length: 2, preview: "new" }),
  item("shop:top", { type: "zset", length: 2, preview: "ada" }),
  item("shop:events", { type: "stream", length: 1, preview: "1-0" }),
  item("shop:motd", { ttl_ms: 90_000 }),
];

function group(prefix: string, count: number, more: Partial<KeyGroup> = {}): KeyGroup {
  return { prefix, count, deeper: false, printable: true, ...more };
}

function problem(status: number, code: string, message: string) {
  return Response.json({ error: { code, message } }, { status });
}

function stubApi(answer: Answer = () => undefined) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const call: Call = {
        url: new URL(String(input), "http://console.test"),
        method: init?.method ?? "GET",
        body: init?.body ? JSON.parse(String(init.body)) : null,
        csrf: new Headers(init?.headers).get("X-CSRF-Token"),
      };
      calls.push(call);
      const own = await answer(call);
      if (own) {
        return own;
      }
      const path = call.url.pathname;
      if (path === "/api/v1/settings/changes") {
        return Response.json({ switches: Object.values(allowed) });
      }
      if (path === `${base}/groups`) {
        const prefix = call.url.searchParams.get("prefix") ?? "";
        const groups =
          prefix === "" ? [group("shop:", 6), group("cache:", 48210, { deeper: true })] : [group("cache:page:", 40000)];
        return Response.json({ prefix, groups, single: 0, scanned: 50000, db_size: 50000, complete: true });
      }
      if (path === base && call.method === "GET") {
        const prefix = call.url.searchParams.get("prefix") ?? "";
        return Response.json({ keys: stored.filter((key) => key.name.startsWith(prefix)), cursor: "" });
      }
      if (path === `${base}/value` && call.method === "GET") {
        const id = call.url.searchParams.get("id") ?? "";
        const key = stored.find((candidate) => candidate.id === id);
        return key && values[key.name]
          ? Response.json({ key, text: null, entries: null, cursor: "", ...values[key.name] })
          : problem(404, "not_found", "Not found");
      }
      if (call.method !== "GET") {
        return Response.json({ deleted: 1, changed: 1 });
      }
      return new Response("not stubbed", { status: 500 });
    }),
  );
}

function allow(...kinds: ChangeKind[]) {
  const all: ChangeKind[] = ["redis_key_edit", "redis_key_delete"];
  allowed = Object.fromEntries(all.map((name) => [name, { name, allowed: kinds.includes(name), set_by: "console" }]));
}

function changes(method = "PATCH") {
  return calls.filter((call) => call.method === method);
}

async function openPage(start = "") {
  render(<KeysPage csrf="csrf-token" start={{ level: start, leaf: null, openKey: null }} />);
  const list = await screen.findByRole("region", { name: "Keys" });
  await waitFor(() => expect(list).toHaveAttribute("aria-busy", "false"));
  return list;
}

async function openKey(name: string) {
  await openPage();
  fireEvent.click(await screen.findByRole("button", { name }));
  const view = await screen.findByRole("region", { name: `Key ${name}` });
  await waitFor(() => expect(view).toHaveAttribute("aria-busy", "false"));
  return view;
}

function typeInto(target: HTMLElement, value: string) {
  target.focus();
  fireEvent.keyDown(target, { key: "Enter" });
  const editor = document.querySelector<HTMLInputElement>(".cell-editor input") as HTMLInputElement;
  fireEvent.change(editor, { target: { value } });
  fireEvent.keyDown(editor, { key: "Enter" });
}

function cell(text: string) {
  return screen.getByText(text).closest("td") as HTMLElement;
}

/** Opens the review of what waits, gives the password and saves. */
async function save(view: HTMLElement, count: number) {
  fireEvent.click(within(view).getByRole("button", { name: "Review and save" }));
  const title = count === 1 ? "Save 1 change?" : `Save ${count} changes?`;
  const review = screen.getByRole("dialog", { name: title });
  fireEvent.change(within(review).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
  fireEvent.click(within(review).getByRole("button", { name: /^Save/ }));
  await within(view).findByText(count === 1 ? "1 change saved." : `${count} changes saved.`);
}

beforeEach(() => {
  calls = [];
  allow("redis_key_edit", "redis_key_delete");
  values = {
    "shop:config": { entries: [entry("currency", "EUR"), entry("locale", "de")] },
    "shop:queue": { entries: [entry("0", "a"), entry("1", "b")] },
    "shop:tags": { entries: [entry(null, "new"), entry(null, "sale")] },
    "shop:top": { entries: [entry("ada", "10"), entry("bob", "7.5")] },
    "shop:events": { entries: [entry("1-0", "type: order")] },
    "shop:motd": { text: "hello", printable: true, cut: false },
  };
  stubApi();
});
afterEach(() => vi.unstubAllGlobals());

describe("finding keys", () => {
  it("shows the groups with their counts and every key with what it holds", async () => {
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const list = await openPage();
    expect(await screen.findByRole("button", { name: "cache: 48,210" })).toBeInTheDocument();
    const row = within(list).getByRole("button", { name: "shop:config" }).closest("tr") as HTMLElement;
    expect(row).toHaveTextContent("hash");
    expect(row).toHaveTextContent("2 fields");
    expect(row).toHaveTextContent("72 B");
    expect(row).toHaveTextContent("never");
    expect(within(list).getByRole("button", { name: "shop:motd" }).closest("tr")).toHaveTextContent("in 90 seconds");
    expect(within(list).getByText("6 keys shown")).toBeInTheDocument();
    expect(setItem).not.toHaveBeenCalled();
    setItem.mockRestore();
  });

  it("goes into a group and back, and keeps the index for a group without inner groups", async () => {
    await openPage();
    fireEvent.click(await screen.findByRole("button", { name: /^cache:/ }));
    expect(await screen.findByRole("button", { name: /^page:/ })).toBeInTheDocument();
    // The group that was chosen is gone, so focus is on the ones in it.
    expect(screen.getByRole("region", { name: "Groups" })).toHaveFocus();
    const path = screen.getByRole("navigation", { name: "Key group" });
    expect(within(path).getByRole("button", { name: "cache:" })).toHaveAttribute("aria-current", "true");
    fireEvent.click(within(path).getByRole("button", { name: "All keys" }));
    fireEvent.click(await screen.findByRole("button", { name: /^shop: 6/ }));
    expect(screen.getByRole("button", { name: /^shop: 6/ })).toHaveAttribute("aria-current", "true");
    await waitFor(() => expect(calls.at(-1)?.url.search).toBe("?prefix=shop%3A&limit=50"));
  });

  it("shows the start of the values only when one has a start to show", async () => {
    const list = await openPage();
    expect(within(list).getByRole("columnheader", { name: "Starts with" })).toBeInTheDocument();
    stubApi((call) =>
      call.url.pathname === base && call.method === "GET"
        ? Response.json({ keys: [item("shop:queue", { type: "list", preview: null })], cursor: "" })
        : undefined,
    );
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(screen.queryByRole("columnheader", { name: "Starts with" })).not.toBeInTheDocument());
    expect(await screen.findByRole("button", { name: "shop:queue" })).toBeInTheDocument();
  });

  it("starts in the group it was sent to", async () => {
    await openPage("cache:");
    expect(calls.some((call) => call.url.pathname === `${base}/groups` && call.url.search === "?prefix=cache%3A")).toBe(true);
    expect(calls.some((call) => call.url.pathname === base && call.url.searchParams.get("prefix") === "cache:")).toBe(true);
  });

  it("asks on while the pages come back empty, and says so when it gives up for now", async () => {
    stubApi((call) =>
      call.url.pathname === base && call.url.searchParams.get("q") === "rare"
        ? Response.json({ keys: [], cursor: "more" })
        : undefined,
    );
    const list = await openPage();
    fireEvent.change(within(list).getByLabelText("Search keys"), { target: { value: "rare" } });
    fireEvent.click(within(list).getByRole("button", { name: "Search" }));
    expect(await within(list).findByText("Nothing matches so far. There are more keys to search.")).toBeInTheDocument();
    const asked = calls.filter((call) => call.url.searchParams.get("q") === "rare");
    expect(asked).toHaveLength(12);
    expect(asked[1].url.searchParams.get("cursor")).toBe("more");
    expect(within(list).getByRole("button", { name: "Keep searching" })).toBeInTheDocument();
    expect(window.location.search).toBe("");
  });

  it("filters by type", async () => {
    const list = await openPage();
    fireEvent.change(within(list).getByLabelText("Type"), { target: { value: "zset" } });
    await waitFor(() => expect(calls.at(-1)?.url.searchParams.get("type")).toBe("zset"));
  });

  it("says how data gets here while Redis holds none", async () => {
    stubApi((call) =>
      call.url.pathname === `${base}/groups`
        ? Response.json({ prefix: "", groups: [], single: 0, scanned: 0, db_size: 0, complete: true })
        : call.url.pathname === base
          ? Response.json({ keys: [], cursor: "" })
          : undefined,
    );
    const onNavigate = vi.fn();
    render(<KeysPage csrf="c" onNavigate={onNavigate} />);
    expect(await screen.findByRole("heading", { name: "Redis holds no keys yet." })).toBeInTheDocument();
    // The step it names is one press away.
    fireEvent.click(screen.getByRole("button", { name: "Create an ACL user" }));
    expect(onNavigate).toHaveBeenCalledExactlyOnceWith("redis");
  });

  it("says when Redis cannot be reached", async () => {
    stubApi((call) =>
      call.url.pathname.startsWith(base) ? problem(503, "dependency_unavailable", "Redis is unavailable.") : undefined,
    );
    render(<KeysPage csrf="c" />);
    expect(await screen.findByRole("alert")).toHaveTextContent("Redis did not answer, so your keys cannot be shown.");
    expect(screen.queryByText("Redis holds no keys yet.")).not.toBeInTheDocument();
  });

  it("keeps focus with the list when a failed one is asked for again", async () => {
    let down = true;
    stubApi((call) => (down && call.url.pathname === base ? problem(503, "x", "Redis is unavailable.") : undefined));
    render(<KeysPage csrf="c" />);
    const again = await screen.findByRole("button", { name: "Try again" });
    down = false;
    again.focus();
    fireEvent.click(again);
    expect(await screen.findByRole("button", { name: "shop:config" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Keys" })).toHaveFocus();
  });

  it("reads an open key again when the page is refreshed", async () => {
    const view = await openKey("shop:config");
    const values = () => calls.filter((call) => call.method === "GET" && call.url.pathname === `${base}/value`).length;
    expect(values()).toBe(1);
    const refresh = screen.getByRole("button", { name: "Refresh" });
    refresh.focus();
    fireEvent.click(refresh);
    await waitFor(() => expect(values()).toBe(2));
    expect(view).toBeInTheDocument();
    expect(refresh).toHaveFocus();
  });

  it("asks for a value again that did not load, and says when the key is gone instead", async () => {
    let status = 503;
    stubApi((call) =>
      call.url.pathname === `${base}/value` && status !== 200
        ? problem(status, "x", status === 404 ? "This key no longer exists" : "Redis is unavailable")
        : undefined,
    );
    fireEvent.click(within(await openPage()).getByRole("button", { name: "shop:config" }));
    const view = await screen.findByRole("region", { name: "Key shop:config" });
    expect(await within(view).findByRole("alert")).toHaveTextContent(
      /^Redis did not answer, so this value cannot be shown\.$/,
    );
    status = 404;
    fireEvent.click(within(view).getByRole("button", { name: "Try again" }));
    expect(view).toHaveFocus();
    expect(await within(view).findByRole("alert")).toHaveTextContent(/^This key no longer exists\./);
    expect(within(view).queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("goes back from a key to its row", async () => {
    const view = await openKey("shop:config");
    expect(view).toHaveFocus();
    expect(screen.queryByRole("region", { name: "Keys" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "All keys" }));
    expect(screen.queryByRole("region", { name: "Key shop:config" })).not.toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Keys" })).getByRole("button", { name: "shop:config" })).toHaveFocus();
  });
});

describe("changing a value", () => {
  it("reviews a changed text and sends what it was changed from", async () => {
    const view = await openKey("shop:motd");
    expect(view).toHaveTextContent("expires in 90 seconds");
    fireEvent.change(within(view).getByLabelText("Value"), { target: { value: "hello\nworld" } });
    expect(changes()).toHaveLength(0);
    fireEvent.click(within(view).getByRole("button", { name: "Review and save" }));
    const review = screen.getByRole("dialog", { name: "Save 1 change?" });
    expect(review).toHaveTextContent("Old value: hello");
    expect(within(review).getByRole("button", { name: "Save change" })).toBeDisabled();
    fireEvent.click(within(review).getByRole("button", { name: "Cancel" }));
    await save(view, 1);
    expect(changes()[0].url.pathname).toBe(`${base}/value`);
    expect(changes()[0].csrf).toBe("csrf-token");
    expect(changes()[0].body).toEqual({
      id: "id-shop:motd",
      type: "string",
      owner_password: "owner-pass",
      changes: [{ op: "set", value: "hello\nworld", expected: "hello" }],
    });
  });

  it.each([
    [{ printable: false }, "This value is not plain text, so it cannot be changed here."],
    [{ cut: true }, "This value is longer than 256 KB. Only its start is shown, so it cannot be changed here."],
    [{ text: "x".repeat(28 * 1024 + 1) }, "This value is longer than 28 KB, which is the most that can be changed here."],
  ])("says why a text cannot be changed: %#", async (more, text) => {
    values["shop:motd"] = { ...values["shop:motd"], ...more };
    const view = await openKey("shop:motd");
    expect(within(view).getByLabelText("Value")).toHaveAttribute("readonly");
    expect(within(view).getByLabelText("Value")).toHaveAccessibleDescription(text);
  });

  it("changes, adds and removes fields in one save", async () => {
    const view = await openKey("shop:config");
    typeInto(cell("EUR"), "USD");
    fireEvent.click(within(view).getByRole("checkbox", { name: "Select locale" }));
    fireEvent.click(within(view).getByRole("button", { name: "Remove 1 field" }));
    fireEvent.click(within(view).getByRole("button", { name: "Add field" }));
    const dialog = screen.getByRole("dialog", { name: "Add a field" });
    fireEvent.change(within(dialog).getByLabelText("Field"), { target: { value: "currency" } });
    expect(within(dialog).getByRole("button", { name: "Add" })).toBeDisabled();
    expect(within(dialog).getByText("This field is already there. Change it in the list instead.")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("Field"), { target: { value: "theme" } });
    fireEvent.change(within(dialog).getByLabelText("Value"), { target: { value: "light" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    expect(changes()).toHaveLength(0);

    fireEvent.click(within(view).getByRole("button", { name: "Review and save" }));
    expect(screen.getByRole("dialog", { name: "Save 3 changes?" })).toHaveTextContent("Is removed");
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
    await save(view, 3);
    expect(changes()[0].body?.changes).toEqual([
      { op: "set", field: "currency", value: "USD", expected: "EUR" },
      { op: "remove", field: "locale", expected: "de" },
      { op: "set", field: "theme", value: "light" },
    ]);
  });

  it("changes an item of a list at its position, and offers no way to add or remove one", async () => {
    const view = await openKey("shop:queue");
    expect(within(view).queryByRole("checkbox")).not.toBeInTheDocument();
    expect(within(view).queryByRole("button", { name: /^Add/ })).not.toBeInTheDocument();
    typeInto(cell("b"), "c");
    await save(view, 1);
    expect(changes()[0].body?.changes).toEqual([{ op: "set", field: "1", value: "c", expected: "b" }]);
  });

  it("adds and removes members of a set", async () => {
    const view = await openKey("shop:tags");
    fireEvent.click(within(view).getByRole("checkbox", { name: "Select sale" }));
    fireEvent.click(within(view).getByRole("button", { name: "Remove 1 member" }));
    fireEvent.click(within(view).getByRole("button", { name: "Add member" }));
    const dialog = screen.getByRole("dialog", { name: "Add a member" });
    fireEvent.change(within(dialog).getByLabelText("Member"), { target: { value: "gift" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add" }));
    await save(view, 2);
    expect(changes()[0].body?.changes).toEqual([
      { op: "remove", field: "sale" },
      { op: "set", field: "gift", value: "" },
    ]);
  });

  it("takes only a number for a score", async () => {
    const view = await openKey("shop:top");
    fireEvent.click(within(view).getByRole("button", { name: "Add member" }));
    const dialog = screen.getByRole("dialog", { name: "Add a member" });
    fireEvent.change(within(dialog).getByLabelText("Member"), { target: { value: "cleo" } });
    const add = within(dialog).getByRole("button", { name: "Add" });
    expect(add).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Score"), { target: { value: "ten" } });
    expect(within(dialog).getByText("Enter a number.")).toBeInTheDocument();
    expect(add).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Score"), { target: { value: "-1.5e3" } });
    fireEvent.click(add);
    await save(view, 1);
    expect(changes()[0].body?.changes).toEqual([{ op: "set", field: "cleo", value: "-1.5e3" }]);
  });

  it("removes stream entries, which cannot be changed", async () => {
    const view = await openKey("shop:events");
    fireEvent.click(within(view).getByRole("checkbox", { name: "Select 1-0" }));
    fireEvent.click(within(view).getByRole("button", { name: "Remove 1 entry" }));
    await save(view, 1);
    expect(changes()[0].body?.changes).toEqual([{ op: "remove", field: "1-0" }]);
  });

  it("does not compare a value it only knows in part, and never offers to type one", async () => {
    values["shop:config"] = {
      entries: [entry("long", "x".repeat(20), { cut: true }), entry('"\\xff\\x00"', "v", { printable: false })],
    };
    const view = await openKey("shop:config");
    expect(within(view).getByRole("checkbox", { name: 'Select "\\xff\\x00"' })).toBeDisabled();
    // Enter opens it to read instead of an editor in the cell.
    const long = screen.getByText(`${"x".repeat(20)}…`).closest("td") as HTMLElement;
    long.focus();
    fireEvent.keyDown(long, { key: "Enter" });
    expect(document.querySelector(".cell-editor")).toBeNull();
    const dialog = screen.getByRole("dialog", { name: "long" });
    expect(within(dialog).getByLabelText("Value")).toHaveAttribute("readonly");
    expect(within(dialog).queryByRole("button", { name: "Keep change" })).not.toBeInTheDocument();
    fireEvent.click(within(dialog).getAllByRole("button", { name: "Close" })[0]);
    fireEvent.click(within(view).getByRole("checkbox", { name: "Select long" }));
    fireEvent.click(within(view).getByRole("button", { name: "Remove 1 field" }));
    await save(view, 1);
    expect(changes()[0].body?.changes).toEqual([{ op: "remove", field: "long" }]);
  });

  it("keeps the changes when someone else was faster", async () => {
    stubApi((call) =>
      call.method === "PATCH" ? problem(409, "conflict", "This value changed since you loaded it. Nothing was changed.") : undefined,
    );
    const view = await openKey("shop:config");
    typeInto(cell("EUR"), "USD");
    fireEvent.click(within(view).getByRole("button", { name: "Review and save" }));
    const review = screen.getByRole("dialog", { name: "Save 1 change?" });
    fireEvent.change(within(review).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(review).getByRole("button", { name: "Save change" }));
    expect(await within(review).findByRole("alert")).toHaveTextContent("This value changed since you loaded it.");
    fireEvent.click(within(review).getByRole("button", { name: "Cancel" }));
    expect(within(view).getByRole("group", { name: "Changes that are not saved" })).toHaveTextContent("1 change");
  });

  it("asks before a change that nobody saved is lost", async () => {
    const view = await openKey("shop:motd");
    fireEvent.change(within(view).getByLabelText("Value"), { target: { value: "bye" } });
    fireEvent.click(screen.getByRole("button", { name: "All keys" }));
    fireEvent.click(within(screen.getByRole("dialog", { name: "Leave without saving?" })).getByRole("button", { name: "Stay" }));
    expect(within(view).getByLabelText("Value")).toHaveValue("bye");
    fireEvent.click(screen.getByRole("button", { name: "All keys" }));
    fireEvent.click(
      within(screen.getByRole("dialog", { name: "Leave without saving?" })).getByRole("button", { name: "Discard and leave" }),
    );
    expect(await screen.findByRole("region", { name: "Keys" })).toBeInTheDocument();
  });

  it("loads more entries of a long key", async () => {
    stubApi((call) =>
      call.url.pathname === `${base}/value`
        ? Response.json({
            key: stored[0],
            text: null,
            entries: call.url.searchParams.get("cursor") === "next" ? [entry("b", "2")] : [entry("a", "1")],
            cursor: call.url.searchParams.get("cursor") === "next" ? "" : "next",
          })
        : undefined,
    );
    const view = await openKey("shop:config");
    fireEvent.click(within(view).getByRole("button", { name: "Load more" }));
    expect(await within(view).findByText("2")).toBeInTheDocument();
    expect(within(view).getByText("1")).toBeInTheDocument();
    expect(within(view).queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });
});

describe("expiry and deleting", () => {
  it("sets how long a key lives, in the unit that was chosen", async () => {
    const view = await openKey("shop:config");
    fireEvent.click(within(view).getByRole("button", { name: "Change expiry" }));
    const dialog = screen.getByRole("dialog", { name: "Change the expiry" });
    const confirm = within(dialog).getByRole("button", { name: "Change expiry" });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(dialog).getByRole("radio", { name: "Expires in" }));
    fireEvent.change(within(dialog).getByLabelText("Amount"), { target: { value: "0" } });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Amount"), { target: { value: "3" } });
    fireEvent.change(within(dialog).getByLabelText("Unit"), { target: { value: "days" } });
    fireEvent.click(confirm);
    expect(await within(view).findByText("This key now expires in 3 days.")).toBeInTheDocument();
    expect(changes()[0].url.pathname).toBe(`${base}/expiry`);
    expect(changes()[0].body).toEqual({ id: "id-shop:config", owner_password: "owner-pass", ttl_seconds: 259200 });
  });

  it("takes the expiry away", async () => {
    const view = await openKey("shop:motd");
    fireEvent.click(within(view).getByRole("button", { name: "Change expiry" }));
    const dialog = screen.getByRole("dialog", { name: "Change the expiry" });
    expect(within(dialog).getByLabelText("Amount")).toHaveValue("90");
    expect(within(dialog).getByLabelText("Unit")).toHaveValue("seconds");
    fireEvent.click(within(dialog).getByRole("radio", { name: "Never expires" }));
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Change expiry" }));
    expect(await within(view).findByText("This key no longer expires.")).toBeInTheDocument();
    expect(changes()[0].body?.ttl_seconds).toBeNull();
    expect(within(view).getByText("never expires")).toBeInTheDocument();
  });

  it("deletes the open key and goes back to the list", async () => {
    const view = await openKey("shop:tags");
    fireEvent.click(within(view).getByRole("button", { name: "Delete key" }));
    const dialog = screen.getByRole("dialog", { name: "Delete this key?" });
    expect(dialog).toHaveTextContent("shop:tags and everything in it are gone.");
    const confirm = within(dialog).getByRole("button", { name: "Delete key" });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(confirm);
    expect(await screen.findByRole("region", { name: "Keys" })).toBeInTheDocument();
    expect(changes("DELETE")[0].body).toEqual({ ids: ["id-shop:tags"], owner_password: "owner-pass" });
    expect(changes("DELETE")[0].csrf).toBe("csrf-token");
  });

  it("lists the selected keys before they are deleted, and keeps them after a wrong password", async () => {
    const answers = [problem(403, "reauth_required", "no"), Response.json({ deleted: 2 })];
    stubApi((call) => (call.method === "DELETE" ? answers.shift() : undefined));
    const list = await openPage();
    fireEvent.click(within(list).getByRole("checkbox", { name: "Select shop:config" }));
    fireEvent.click(within(list).getByRole("checkbox", { name: "Select shop:queue" }));
    fireEvent.click(within(list).getByRole("button", { name: "Delete 2 keys" }));
    const dialog = screen.getByRole("dialog", { name: "Delete 2 keys?" });
    expect(within(dialog).getAllByRole("listitem").map((node) => node.textContent)).toEqual(["shop:config", "shop:queue"]);
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "wrong" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete 2 keys" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete 2 keys" }));
    expect(await within(list).findByText("2 keys deleted.")).toBeInTheDocument();
    expect(within(list).queryByRole("button", { name: "shop:config" })).not.toBeInTheDocument();
    expect(within(list).getByRole("button", { name: "shop:tags" })).toBeInTheDocument();
  });

  it("only reads while changes are turned off", async () => {
    allow();
    const view = await openKey("shop:config");
    expect(within(view).getByRole("grid")).toHaveAttribute("aria-readonly", "true");
    expect(within(view).getByText("Read only.")).toBeInTheDocument();
    fireEvent.click(within(view).getByRole("button", { name: "Delete key" }));
    expect(screen.getByRole("dialog", { name: "Allow deleting Redis keys?" })).toBeInTheDocument();
    expect(changes("DELETE")).toHaveLength(0);
  });

  it("says that an open key is gone", async () => {
    delete values["shop:motd"];
    await openPage();
    fireEvent.click(await screen.findByRole("button", { name: "shop:motd" }));
    const view = await screen.findByRole("region", { name: "Key shop:motd" });
    expect(await within(view).findByRole("alert")).toHaveTextContent("This key no longer exists. It was deleted or it expired.");
    expect(within(view).getByRole("button", { name: "Delete key" })).toBeDisabled();
  });
});
