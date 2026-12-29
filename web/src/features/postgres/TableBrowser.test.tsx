import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ColumnDetail, RowPage, TableItem } from "../../api/postgres";
import type { ChangeKind, ChangeSwitch } from "../../api/settings";
import { confirmLeave } from "../../components/leaveGuard";
import { useChangeSwitches } from "../data/useChangeSwitches";
import TableBrowser from "./TableBrowser";
import { settled } from "../../test/settled";

const base = "/api/v1/postgres/databases/shop/tables";
const rowsPath = `${base}/public/customers/rows`;

type Call = { url: URL; method: string; body: Record<string, unknown> | null; csrf: string | null };
type Answer = (call: Call) => Response | Promise<Response> | undefined;

let calls: Call[] = [];
let allowed: Partial<Record<ChangeKind, ChangeSwitch>> = {};

function column(name: string, type: string, more: Partial<ColumnDetail> = {}): ColumnDetail {
  return { name, type, nullable: true, has_default: false, primary_key: false, editable: true, sortable: true, ...more };
}

const details = [
  column("id", "bigint", { nullable: false, has_default: true, primary_key: true }),
  column("email", "text", { nullable: false }),
  column("active", "boolean", { nullable: false, has_default: true }),
  column("credit", "numeric(12,2)"),
  column("meta", "jsonb"),
  column("full_name", "text", { editable: false }),
];

function rowsAnswer(more: Partial<RowPage> = {}): RowPage {
  return {
    columns: details.map((item) => item.name),
    column_details: details,
    rows: [
      { id: 1, email: "ada@example.com", active: true, credit: "10.50", meta: '{"a": 1}', full_name: "Ada" },
      { id: 2, email: "bob@example.com", active: false, credit: null, meta: null, full_name: null },
      { id: 3, email: "<img src=x onerror=alert(1)>", active: true, credit: "0", meta: null, full_name: "" },
    ],
    refs: ["ref-1", "ref-2", "ref-3"],
    cut: [[], [], []],
    total: 3,
    total_exact: true,
    offset: 0,
    limit: 50,
    ...more,
  };
}

const twoTables: TableItem[] = [
  { schema: "public", name: "customers", estimated_rows: 3 },
  { schema: "public", name: "orders", estimated_rows: 12873 },
];

function problem(status: number, code: string, message: string, fields?: Record<string, string>) {
  return Response.json({ error: { code, message, fields } }, { status });
}

function stubApi(answer: Answer = () => undefined, tables: TableItem[] = twoTables) {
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
      if (path.startsWith("/api/v1/settings/changes/")) {
        const name = path.split("/").pop() as ChangeKind;
        allowed[name] = { name, allowed: call.body?.allowed === true, set_by: "console" };
        return Response.json({ switch: allowed[name] });
      }
      if (path === base) {
        return Response.json({ tables, truncated: false });
      }
      if (path === rowsPath && call.method === "GET") {
        return Response.json(rowsAnswer());
      }
      if (path === `${base}/public/orders/rows` && call.method === "GET") {
        return Response.json(rowsAnswer({ rows: [], refs: [], cut: [], total: 0 }));
      }
      return new Response("not stubbed", { status: 500 });
    }),
  );
}

function allow(...kinds: ChangeKind[]) {
  const all: ChangeKind[] = ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop"];
  allowed = Object.fromEntries(all.map((name) => [name, { name, allowed: kinds.includes(name), set_by: "console" }]));
}

function Page() {
  const permissions = useChangeSwitches("csrf-token");
  return (
    <>
      {permissions.dialog}
      <TableBrowser csrf="csrf-token" db="shop" busy={false} refreshKey={0} permissions={permissions} />
    </>
  );
}

async function openCustomers() {
  const view = render(<Page />);
  fireEvent.click(await screen.findByRole("button", { name: /^customers/ }));
  const sheet = await screen.findByRole("region", { name: "Rows for public.customers" });
  await within(sheet).findByText("ada@example.com");
  return { ...view, sheet };
}

function cell(text: string) {
  return screen.getByText(text).closest("td") as HTMLElement;
}

/** Changes one cell the way a reader does: choose it, press Enter, type, press Enter. */
function typeInto(target: HTMLElement, value: string) {
  target.focus();
  fireEvent.keyDown(target, { key: "Enter" });
  const editor = document.querySelector<HTMLInputElement>(".cell-editor input, .cell-editor select");
  fireEvent.change(editor as HTMLInputElement, { target: { value } });
  fireEvent.keyDown(editor as HTMLInputElement, { key: "Enter" });
}

function sent(method: string) {
  return calls.filter((call) => call.method === method && !call.url.pathname.startsWith("/api/v1/settings"));
}

function reads() {
  return sent("GET").filter((call) => call.url.pathname === rowsPath);
}

beforeEach(() => {
  calls = [];
  allow("postgres_row_edit", "postgres_row_delete", "postgres_truncate");
  stubApi();
});
afterEach(() => vi.unstubAllGlobals());

describe("reading a table", () => {
  it("shows the rows of the chosen table and keeps the index of tables above them", async () => {
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const { sheet } = await openCustomers();
    expect(sheet).toHaveFocus();
    expect(screen.getByRole("button", { name: /^customers/ })).toHaveAttribute("aria-current", "true");
    expect(screen.getByRole("button", { name: /^orders/ })).toHaveTextContent("12,873");
    expect(within(sheet).getByRole("columnheader", { name: /^id primary key/ })).toHaveTextContent("int8");
    expect(within(sheet).getAllByText("NULL").length).toBeGreaterThan(0);
    expect(within(sheet).getByText("1–3 of 3")).toBeInTheDocument();
    expect(reads()).toHaveLength(1);
    expect(reads()[0].url.search).toBe("?limit=50");
    // What is stored stays text, and never leaves the page.
    expect(within(sheet).getByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
    expect(document.querySelector('img[src="x"]')).toBeNull();
    expect(setItem).not.toHaveBeenCalled();
    expect(window.location.href).not.toContain("ada");
    setItem.mockRestore();
  });

  it("says the schema only when it is not the usual one", async () => {
    stubApi(undefined, [...twoTables, { schema: "audit", name: "events", estimated_rows: null }]);
    render(<Page />);
    expect(await screen.findByRole("button", { name: /^public\.\s*customers/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^audit\.events/ })).toBeInTheDocument();
  });

  it("shows the size beside the rows, where the server says it", async () => {
    stubApi(undefined, [{ ...twoTables[0], size_bytes: 2_254_857_830 }, twoTables[1]]);
    render(<Page />);
    expect(await screen.findByRole("button", { name: /^customers/ })).toHaveTextContent(/^customers 3 2\.1 GB$/);
    expect(screen.getByRole("button", { name: /^orders/ })).toHaveTextContent(/^orders 12,873 –$/);
    expect(screen.getByText(/rows are estimates, sizes are with indexes/)).toBeInTheDocument();
  });

  it("searches, sorts and turns pages", async () => {
    stubApi((call) =>
      call.url.pathname === rowsPath && call.method === "GET"
        ? Response.json(rowsAnswer({ total: 120, offset: Number(call.url.searchParams.get("offset") ?? 0) }))
        : undefined,
    );
    const { sheet } = await openCustomers();
    const settled = () => waitFor(() => expect(sheet).toHaveAttribute("aria-busy", "false"));

    fireEvent.click(within(sheet).getByRole("button", { name: "Next rows" }));
    await settled();
    expect(reads().at(-1)?.url.searchParams.get("offset")).toBe("50");
    expect(within(sheet).getByText("51–53 of 120")).toBeInTheDocument();

    fireEvent.click(within(sheet).getByRole("button", { name: /^email/ }));
    await settled();
    expect(reads().at(-1)?.url.search).toBe("?sort=email&dir=asc&limit=50");
    expect(within(sheet).getByRole("columnheader", { name: /^email/ })).toHaveAttribute("aria-sort", "ascending");
    fireEvent.click(within(sheet).getByRole("button", { name: /^email/ }));
    await settled();
    expect(reads().at(-1)?.url.searchParams.get("dir")).toBe("desc");
    fireEvent.click(within(sheet).getByRole("button", { name: /^email/ }));
    await settled();
    expect(reads().at(-1)?.url.search).toBe("?limit=50");

    fireEvent.change(within(sheet).getByLabelText("Search rows"), { target: { value: "ada" } });
    fireEvent.change(within(sheet).getByLabelText("Search in"), { target: { value: "email" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Search" }));
    // Until the answer is here, the number belongs to the rows on screen.
    expect(within(sheet).getByText("120 rows")).toBeInTheDocument();
    await settled();
    expect(reads().at(-1)?.url.search).toBe("?q=ada&column=email&limit=50");
    expect(within(sheet).getByText("120 found")).toBeInTheDocument();
    expect(window.location.search).toBe("");

    fireEvent.change(within(sheet).getByLabelText("Rows per page"), { target: { value: "200" } });
    await settled();
    expect(reads().at(-1)?.url.searchParams.get("limit")).toBe("200");
    expect(reads().at(-1)?.url.searchParams.get("q")).toBe("ada");

    // Emptying the field brings every row back.
    fireEvent.change(within(sheet).getByLabelText("Search rows"), { target: { value: "" } });
    await settled();
    expect(reads().at(-1)?.url.search).toBe("?limit=200");
  });

  it("does not send a search that is too long, and says what the server says about one", async () => {
    stubApi((call) =>
      call.url.searchParams.has("q") ? problem(400, "validation_failed", "Search text is not valid.", { q: "invalid" }) : undefined,
    );
    const { sheet } = await openCustomers();
    const field = within(sheet).getByLabelText("Search rows");
    fireEvent.change(field, { target: { value: "x".repeat(129) } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Search" }));
    expect(within(sheet).getByRole("alert")).toHaveTextContent("Use 128 characters or fewer.");
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(reads()).toHaveLength(1);
    fireEvent.change(field, { target: { value: "ok" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Search" }));
    await waitFor(() => expect(within(sheet).getByRole("alert")).toHaveTextContent("Search text is not valid."));
    expect(within(sheet).getByText("ada@example.com")).toBeInTheDocument();
  });

  it("says that a table is empty, and offers nothing that needs rows", async () => {
    render(<Page />);
    fireEvent.click(await screen.findByRole("button", { name: /^orders/ }));
    expect(await screen.findByText("This table has no rows.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Empty table" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Next rows" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Add row" })).toBeEnabled();
  });

  it.each([
    [503, "PostgreSQL did not answer, so the rows cannot be shown."],
    [401, "Your session has expired. Sign in again to continue."],
  ])("says why there are no rows after a %d", async (status, text) => {
    stubApi((call) => (call.url.pathname === rowsPath ? problem(status, "x", "PostgreSQL is unavailable.") : undefined));
    render(<Page />);
    fireEvent.click(await screen.findByRole("button", { name: /^customers/ }));
    const sheet = await screen.findByRole("region", { name: "Rows for public.customers" });
    expect(await within(sheet).findByRole("alert")).toHaveTextContent(text);
    expect(within(sheet).queryByRole("grid")).not.toBeInTheDocument();
    expect(screen.queryByText("This table has no rows.")).not.toBeInTheDocument();
  });

  it("ignores the slower answer of an earlier question", async () => {
    let answerFirst: (response: Response) => void = () => {};
    stubApi((call) => {
      if (call.url.pathname !== rowsPath || !call.url.searchParams.has("sort")) {
        return undefined;
      }
      return call.url.searchParams.get("dir") === "asc"
        ? new Promise<Response>((resolve) => (answerFirst = resolve))
        : Response.json(rowsAnswer({ rows: [{ id: 9, email: "zoe@example.com" }], refs: ["ref-9"], cut: [[]], total: 1 }));
    });
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: /^email/ }));
    fireEvent.click(within(sheet).getByRole("button", { name: /^email/ }));
    expect(await within(sheet).findByText("zoe@example.com")).toBeInTheDocument();
    answerFirst(Response.json(rowsAnswer()));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(within(sheet).queryByText("ada@example.com")).not.toBeInTheDocument();
  });

  it("goes to another table from the title", async () => {
    const { sheet } = await openCustomers();
    fireEvent.change(within(sheet).getByLabelText("Table"), { target: { value: "1" } });
    expect(await screen.findByRole("region", { name: "Rows for public.orders" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Rows for public.customers" })).not.toBeInTheDocument();
  });
});

describe("changing rows", () => {
  it("shows old and new values and asks for the password before anything is saved", async () => {
    let saved = false;
    stubApi((call) => {
      if (call.url.pathname !== rowsPath) {
        return undefined;
      }
      if (call.method === "PATCH") {
        saved = true;
        return Response.json({ updated: 2 });
      }
      return saved
        ? Response.json(rowsAnswer({ rows: [{ id: 1, email: "ada@new.example", active: true }], refs: ["ref-1b"], cut: [[]], total: 1 }))
        : undefined;
    });
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "ada@new.example");
    typeInto(cell("bob@example.com"), "bob@new.example");
    // Cleared to nothing: NULL for a number, and the row says so.
    typeInto(cell("10.50"), "");
    expect(sent("PATCH")).toHaveLength(0);
    const waiting = within(sheet).getByRole("group", { name: "Changes that are not saved" });
    expect(waiting).toHaveTextContent("3 changes in 2 rows Nothing is saved yet.");
    expect(cell("ada@new.example")).toHaveAttribute("title", "Was: ada@example.com");

    fireEvent.click(within(waiting).getByRole("button", { name: "Review and save" }));
    const review = screen.getByRole("dialog", { name: "Save 3 changes?" });
    expect(review).toHaveTextContent("The old values are overwritten and Redgres keeps no copy of them.");
    const first = within(review).getByRole("region", { name: "id 1" });
    expect(first).toHaveTextContent("Old value: ada@example.com");
    expect(first).toHaveTextContent("New value: ada@new.example");
    expect(first).toHaveTextContent("New value: NULL");
    const save = within(review).getByRole("button", { name: "Save 3 changes" });
    expect(save).toBeDisabled();
    fireEvent.change(within(review).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(save);

    expect(await within(sheet).findByText("2 rows saved.")).toBeInTheDocument();
    expect(sent("PATCH")).toHaveLength(1);
    expect(sent("PATCH")[0].csrf).toBe("csrf-token");
    expect(sent("PATCH")[0].body).toEqual({
      owner_password: "owner-pass",
      changes: [
        { ref: "ref-1", set: { email: "ada@new.example", credit: null } },
        { ref: "ref-2", set: { email: "bob@new.example" } },
      ],
    });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => expect(sheet).toHaveFocus());
    await waitFor(() => expect(reads()).toHaveLength(2));
    expect(within(sheet).queryByRole("group", { name: "Changes that are not saved" })).not.toBeInTheDocument();
  });

  it("drops a change that puts the stored value back", async () => {
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "other");
    typeInto(cell("other"), "ada@example.com");
    expect(within(sheet).queryByRole("group", { name: "Changes that are not saved" })).not.toBeInTheDocument();
  });

  it("keeps the changes and says why, when the password or a value is refused", async () => {
    const answers = [
      problem(403, "reauth_required", "no"),
      problem(409, "conflict", "A value was refused. Nothing was changed.", { "0.email": "unique" }),
    ];
    stubApi((call) => (call.method === "PATCH" ? answers.shift() : undefined));
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "bob@example.com");
    fireEvent.click(within(sheet).getByRole("button", { name: "Review and save" }));
    const review = screen.getByRole("dialog", { name: "Save 1 change?" });
    const password = within(review).getByLabelText("Your Redgres password");
    fireEvent.change(password, { target: { value: "wrong" } });
    fireEvent.click(within(review).getByRole("button", { name: "Save change" }));
    expect(await within(review).findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    expect(password).toHaveValue("");
    expect(password).toHaveFocus();
    fireEvent.change(password, { target: { value: "right" } });
    fireEvent.click(within(review).getByRole("button", { name: "Save change" }));
    expect(await within(review).findByText("Another row already has this value.")).toBeInTheDocument();
    expect(within(review).getByRole("alert")).toHaveTextContent("A value was refused. Nothing was changed.");
    fireEvent.click(within(review).getByRole("button", { name: "Cancel" }));
    expect(within(sheet).getByRole("group", { name: "Changes that are not saved" })).toHaveTextContent("1 change in 1 row");
  });

  it("loads the rows again when the changes are discarded", async () => {
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "other");
    fireEvent.click(within(sheet).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(reads()).toHaveLength(2));
    expect(await within(sheet).findByText("ada@example.com")).toBeInTheDocument();
    expect(sheet).toHaveFocus();
  });

  it("asks before several changes are discarded", async () => {
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "other");
    typeInto(cell("10.50"), "12");
    fireEvent.click(within(sheet).getByRole("button", { name: "Discard" }));
    const question = screen.getByRole("dialog", { name: "Discard 2 changes?" });
    fireEvent.click(within(question).getByRole("button", { name: "Keep them" }));
    expect(within(sheet).getByText("other")).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Discard" })).toHaveFocus();
    fireEvent.click(within(sheet).getByRole("button", { name: "Discard" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(within(sheet).queryByText("other")).not.toBeInTheDocument());
    expect(sheet).toHaveFocus();
  });

  it("asks before a row with something entered is closed", async () => {
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Add row" }));
    const add = screen.getByRole("dialog", { name: "Add a row" });
    fireEvent.change(within(add).getByLabelText(/^email/), { target: { value: "new@example.com" } });
    fireEvent.keyDown(within(add).getByLabelText(/^email/), { key: "Escape" });
    fireEvent.click(within(screen.getByRole("dialog", { name: "Close without keeping it?" })).getByRole("button", { name: "Keep editing" }));
    expect(within(add).getByLabelText(/^email/)).toHaveValue("new@example.com");
    // Enter was meant to send, perhaps.
    expect(add).not.toHaveTextContent("Ends with an empty line");
    fireEvent.change(within(add).getByLabelText(/^email/), { target: { value: "new@example.com\n" } });
    expect(within(add).getByLabelText(/^email/)).toHaveAccessibleDescription("Ends with an empty line, which is saved too.");
    // Nothing entered, nothing to ask.
    fireEvent.click(within(add).getByRole("button", { name: "Clear" }));
    fireEvent.click(within(add).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("offers to try again when the rows cannot be read", async () => {
    let down = true;
    stubApi((call) => (down && call.url.pathname === rowsPath ? problem(503, "unavailable", "PostgreSQL is unavailable.") : undefined));
    render(<Page />);
    fireEvent.click(await screen.findByRole("button", { name: /^customers/ }));
    const again = await screen.findByRole("button", { name: "Try again" });
    down = false;
    again.focus();
    fireEvent.click(again);
    expect(await screen.findByText("ada@example.com")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Rows for public.customers" })).toHaveFocus();
  });

  it("asks for an open row again, and the dialog keeps the focus", async () => {
    let down = true;
    stubApi((call) =>
      call.url.pathname !== `${base}/public/customers/row`
        ? undefined
        : down
          ? problem(503, "unavailable", "PostgreSQL is unavailable")
          : Response.json({ column_details: details, row: { ...(rowsAnswer().rows ?? [])[0] }, ref: "ref-1", cut: [] }),
    );
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Open id 1" }));
    const row = await screen.findByRole("dialog", { name: "id 1" });
    expect(await within(row).findByRole("alert")).toHaveTextContent(
      /^PostgreSQL did not answer, so this row cannot be shown\.$/,
    );
    down = false;
    fireEvent.click(within(row).getByRole("button", { name: "Try again" }));
    expect(within(row).queryByRole("alert")).not.toBeInTheDocument();
    expect(row).toContainElement(document.activeElement as HTMLElement);
    expect(await within(row).findByLabelText(/^email/)).toBeInTheDocument();
  });

  it("opens a row for its long values and leads from there to the review", async () => {
    stubApi((call) =>
      call.url.pathname === `${base}/public/customers/row`
        ? Response.json({
            column_details: details,
            row: { ...(rowsAnswer().rows ?? [])[0] },
            ref: "ref-1",
            cut: ["email"],
          })
        : undefined,
    );
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Open id 1" }));
    const row = await screen.findByRole("dialog", { name: "id 1" });
    const meta = await within(row).findByLabelText(/^meta/);
    expect(calls.at(-1)?.url.searchParams.get("ref")).toBe("ref-1");
    expect(within(row).getByLabelText(/^email/)).toHaveAttribute("readonly");
    expect(within(row).getByText(/longer than 256 KB/)).toBeInTheDocument();
    expect(within(row).getByLabelText(/^full_name/)).toHaveAttribute("readonly");
    expect(within(row).getByRole("button", { name: "Review changes" })).toBeDisabled();
    fireEvent.change(meta, { target: { value: '{"a": 2}' } });
    fireEvent.click(within(row).getByRole("button", { name: "Review changes" }));
    const review = await screen.findByRole("dialog", { name: "Save 1 change?" });
    expect(review).toHaveTextContent('Old value: {"a": 1}');
    expect(review).toHaveTextContent('New value: {"a": 2}');
  });

  it("says why a row cannot be opened", async () => {
    stubApi((call) =>
      call.url.pathname === `${base}/public/customers/row` ? problem(409, "conflict", "The saved password no longer works.") : undefined,
    );
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Open id 1" }));
    const row = await screen.findByRole("dialog", { name: "id 1" });
    expect(await within(row).findByRole("alert")).toHaveTextContent("The saved password no longer works.");
    expect(within(row).queryByRole("button", { name: "Review changes" })).not.toBeInTheDocument();
  });

  it("reads the rows again and keeps what was typed", async () => {
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "other");
    fireEvent.click(within(sheet).getByRole("button", { name: "Refresh rows" }));
    await waitFor(() => expect(reads()).toHaveLength(2));
    expect(reads()[1].url.search).toBe(reads()[0].url.search);
    await waitFor(() => expect(sheet).toHaveAttribute("aria-busy", "false"));
    expect(within(sheet).getByText("other")).toBeInTheDocument();
  });

  it("asks before unsaved changes are left behind", async () => {
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "other");
    const unload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(unload);
    expect(unload.defaultPrevented).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: /^orders/ }));
    let question = screen.getByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(within(question).getByRole("button", { name: "Stay" }));
    expect(sheet).toBeInTheDocument();
    expect(within(sheet).getByText("other")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /^orders/ }));
    question = screen.getByRole("dialog", { name: "Leave without saving?" });
    fireEvent.click(within(question).getByRole("button", { name: "Discard and leave" }));
    expect(await screen.findByRole("region", { name: "Rows for public.orders" })).toBeInTheDocument();
    const left = vi.fn();
    confirmLeave(left);
    expect(left).toHaveBeenCalled();
  });
});

describe("adding a row", () => {
  it("sends only what was entered, and needs no password because nothing is overwritten", async () => {
    stubApi((call) => (call.method === "POST" ? Response.json({ inserted: 1 }, { status: 201 }) : undefined));
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Add row" }));
    const dialog = screen.getByRole("dialog", { name: "Add a row" });
    expect(within(dialog).queryByLabelText(/^full_name/)).not.toBeInTheDocument();
    expect(within(dialog).queryByLabelText("Your Redgres password")).not.toBeInTheDocument();
    expect(within(dialog).getByLabelText(/^id/)).toHaveAttribute("placeholder", "Default");
    const add = within(dialog).getByRole("button", { name: "Add row" });
    expect(add).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText(/^email/), { target: { value: "new@example.com" } });
    fireEvent.click(add);
    expect(await within(sheet).findByText("Row added.")).toBeInTheDocument();
    expect(sent("POST")[0].body).toEqual({ values: { email: "new@example.com" } });
    expect(sent("POST")[0].csrf).toBe("csrf-token");
  });

  it("puts a refused value next to its column", async () => {
    stubApi((call) =>
      call.method === "POST" ? problem(409, "conflict", "The row was refused.", { email: "unique" }) : undefined,
    );
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Add row" }));
    const dialog = screen.getByRole("dialog", { name: "Add a row" });
    const email = within(dialog).getByLabelText(/^email/);
    fireEvent.change(email, { target: { value: "ada@example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add row" }));
    await waitFor(() => expect(email).toHaveAccessibleDescription("Another row already has this value."));
    expect(email).toHaveValue("ada@example.com");
  });

  it("says that a row may be there when the answer got lost", async () => {
    stubApi((call) => {
      if (call.method === "POST") {
        throw new TypeError("network");
      }
      return undefined;
    });
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Add row" }));
    const dialog = screen.getByRole("dialog", { name: "Add a row" });
    fireEvent.change(within(dialog).getByLabelText(/^email/), { target: { value: "new@example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Add row" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Redgres did not answer. It may have been saved. Look at the rows before you add it again.",
    );
    await waitFor(() => expect(reads()).toHaveLength(2));
  });
});

describe("deleting rows", () => {
  it("names the rows and needs the table name and the password", async () => {
    stubApi((call) => (call.method === "DELETE" ? Response.json({ deleted: 2 }) : undefined));
    const { sheet } = await openCustomers();
    expect(within(sheet).queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "Select id 1" }));
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "Select id 3" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "Delete 2 rows" }));
    const dialog = screen.getByRole("dialog", { name: "Delete 2 rows?" });
    expect(dialog).toHaveTextContent("id 1; id 3");
    const confirm = within(dialog).getByRole("button", { name: "Delete 2 rows" });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.change(within(dialog).getByLabelText("Confirm table name"), { target: { value: "customer" } });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(dialog).getByLabelText("Confirm table name"), { target: { value: "customers" } });
    fireEvent.click(confirm);
    expect(await within(sheet).findByText("2 rows deleted.")).toBeInTheDocument();
    expect(sent("DELETE")[0].body).toEqual({
      table_confirmation: "customers",
      owner_password: "owner-pass",
      refs: ["ref-1", "ref-3"],
    });
    expect(sent("DELETE")[0].csrf).toBe("csrf-token");
    // The index of tables counts again.
    await waitFor(() => expect(sent("GET").filter((call) => call.url.pathname === base)).toHaveLength(2));
  });

  it("forgets the change of a row that was deleted", async () => {
    stubApi((call) => (call.method === "DELETE" ? Response.json({ deleted: 1 }) : undefined));
    const { sheet } = await openCustomers();
    typeInto(cell("ada@example.com"), "other");
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "Select id 1" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "Delete 1 row" }));
    const dialog = screen.getByRole("dialog", { name: "Delete 1 row?" });
    fireEvent.change(within(dialog).getByLabelText("Confirm table name"), { target: { value: "customers" } });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete 1 row" }));
    expect(await within(sheet).findByText("1 row deleted.")).toBeInTheDocument();
    expect(within(sheet).queryByRole("group", { name: "Changes that are not saved" })).not.toBeInTheDocument();
  });

  it("selects every row of the page with one box, and none after turning the page", async () => {
    stubApi((call) =>
      call.url.pathname === rowsPath && call.method === "GET" ? Response.json(rowsAnswer({ total: 90 })) : undefined,
    );
    const { sheet } = await openCustomers();
    const all = within(sheet).getByRole("checkbox", { name: "Select all rows on this page" });
    fireEvent.click(all);
    expect(within(sheet).getByRole("button", { name: "Delete 3 rows" })).toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole("button", { name: "Next rows" }));
    expect(within(sheet).queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
    await settled();
  });

  it("empties the whole table only with its name and the password", async () => {
    stubApi((call) => (call.url.pathname.endsWith("/truncate") ? Response.json({}) : undefined));
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Empty table" }));
    const dialog = screen.getByRole("dialog", { name: "Empty customers?" });
    expect(dialog).toHaveTextContent("All 3 rows of public.customers are deleted, not only the ones you see.");
    fireEvent.change(within(dialog).getByLabelText("Confirm table name"), { target: { value: "customers" } });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Empty table" }));
    expect(await within(sheet).findByText("The table is empty.")).toBeInTheDocument();
    expect(sent("POST")[0].body).toEqual({ table_confirmation: "customers", owner_password: "owner-pass" });
  });
});

describe("while changing data is turned off", () => {
  it("offers to turn it on and then carries on", async () => {
    allow();
    const { sheet } = await openCustomers();
    expect(within(sheet).getByRole("grid")).toHaveAttribute("aria-readonly", "true");
    expect(within(sheet).getByText("Read only.")).toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole("button", { name: "Add row" }));
    expect(screen.queryByRole("dialog", { name: "Add a row" })).not.toBeInTheDocument();
    const dialog = screen.getByRole("dialog", { name: "Allow changing rows?" });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Allow" }));
    expect(await screen.findByRole("dialog", { name: "Add a row" })).toBeInTheDocument();
    const put = calls.find((call) => call.method === "PUT");
    expect(put?.url.pathname).toBe("/api/v1/settings/changes/postgres_row_edit");
    expect(put?.body).toEqual({ allowed: true, owner_password: "owner-pass" });
    expect(within(sheet).getByRole("grid")).not.toHaveAttribute("aria-readonly");
  });

  it("goes to the rows once changes are allowed", async () => {
    allow();
    const { sheet } = await openCustomers();
    fireEvent.click(within(sheet).getByRole("button", { name: "Allow changes" }));
    const dialog = screen.getByRole("dialog", { name: "Allow changing rows?" });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-pass" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Allow" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(sheet).toHaveFocus();
  });

  it("offers nothing when the settings of the server decide it", async () => {
    const names: ChangeKind[] = ["postgres_row_edit", "postgres_row_delete", "postgres_truncate"];
    allowed = Object.fromEntries(names.map((name) => [name, { name, allowed: false, set_by: "server" }]));
    const { sheet } = await openCustomers();
    expect(within(sheet).getByText("Read only. This server does not allow changes.")).toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: "Add row" })).toBeDisabled();
    expect(within(sheet).getByRole("button", { name: "Empty table" })).toBeDisabled();
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "Select id 1" }));
    expect(within(sheet).getByRole("button", { name: "Delete 1 row" })).toBeDisabled();
  });
});
