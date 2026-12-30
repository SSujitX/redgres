import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  extensionsAnswer,
  foreignExtensions,
  helperlessExtensions,
  installed,
  lateExtensions,
  loadedExtensions,
  onIn,
  outdatedExtensions,
  packages,
  silentExtensions,
  usedExtensions,
  type ExtensionsBody,
} from "../../../e2e/extensions-data";
import { careRun, quietState, running, serverNow } from "../../../e2e/server-data";
import { ExtensionsPage } from "./ExtensionsPage";
import { articlePlace } from "./extensionText";

type Sent = { action: string; body: Record<string, unknown> | null; csrf: string | null };
let care: { available: boolean; state: object | null; run: object | null };
let list: ExtensionsBody;
/** In place of the list, when the server has something else to say. */
let listAnswer: (() => Response | Promise<Response>) | null;
let away: boolean;
let answer: () => Response;
let sent: Sent[];
/** Every question about the job, and every question about the list. */
let asked: string[];
let listed: string[];
const onNavigate = vi.fn();
const onOpenUpdates = vi.fn();
const onSelectArticle = vi.fn();
const onServicesChanged = vi.fn();
const id = "7".repeat(32);
const secret = "owner pw";

beforeEach(() => {
  vi.useFakeTimers({ now: serverNow, shouldAdvanceTime: false });
  care = { available: true, state: quietState, run: null };
  list = usedExtensions;
  listAnswer = null;
  away = false;
  sent = [];
  asked = [];
  listed = [];
  answer = () => Response.json({ id }, { status: 202 });
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (away) {
      throw new TypeError("Failed to fetch");
    }
    if (url.includes("/postgres/extensions")) {
      listed.push(url.split("/postgres/")[1]);
      return listAnswer ? listAnswer() : Response.json(list);
    }
    const action = url.split("?")[0].split("/server/care")[1]?.slice(1);
    if (init?.method === "POST") {
      const response = answer();
      sent.push({ action, body: init.body ? JSON.parse(String(init.body)) : null, csrf: new Headers(init.headers).get("X-CSRF-Token") });
      return response;
    }
    if (action === "output") {
      return Response.json({ text: "ERROR: cannot drop extension vector because other objects depend on it", cut: false });
    }
    asked.push(url.split("/server/")[1]);
    return Response.json(care);
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const settle = (time = 0) => act(() => vi.advanceTimersByTimeAsync(time));
async function open() {
  const view = render(
    <ExtensionsPage
      csrf="csrf"
      onServicesChanged={onServicesChanged}
      onNavigate={onNavigate}
      onOpenUpdates={onOpenUpdates}
      onSelectArticle={onSelectArticle}
    />,
  );
  await settle();
  await settle();
  return view;
}
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const section = (name: string | RegExp) => screen.getByRole("region", { name });
/** The row of one extension, by the name people know. */
const row = (name: string | RegExp) => screen.getByRole("heading", { level: 3, name }).closest("li")!;
/** How it stands on this server, as its row says it. */
const state = (name: string | RegExp) => row(name).querySelector<HTMLElement>(".ext-state")!;
/** Which of its databases have an older version, and the button for them. */
const late = (name: string | RegExp) => row(name).querySelector<HTMLElement>(".ext-late");
const topStatus = () => screen.getAllByRole("status")[0];
/** The list of the server with other words about some extensions. */
const usedWith = (rows: Parameters<typeof extensionsAnswer>[0], top?: Parameters<typeof extensionsAnswer>[1]) =>
  extensionsAnswer({ ...Object.fromEntries(usedExtensions.extensions.map((item) => [item.name, item])), ...rows }, top);
/** Answers the dialog with the owner password. */
async function agree(name: string) {
  const dialog = screen.getByRole("dialog");
  fireEvent.change(within(dialog).getByLabelText(/password/i), { target: { value: secret } });
  fireEvent.click(within(dialog).getByRole("button", { name }));
  await settle();
}
/** The password is nowhere on the page, and nothing at all was kept by the browser. */
function nothingKept() {
  expect(document.body.innerHTML).not.toContain(secret);
  // Nor the names: not in what the browser keeps, and not in the address.
  const stored = JSON.stringify([{ ...window.localStorage }, { ...window.sessionStorage }, window.history.state, document.cookie, window.location.href]);
  expect(stored).not.toMatch(/owner pw|vector|postgis|pg_stat|shop|blog/);
}
const refuse = (status: number, code: string, headers?: Record<string, string>) => {
  answer = () => Response.json({ error: { code, message: "No." } }, { status, headers });
};

it("counts what is on, and says of every extension in one line how it stands", async () => {
  await open();
  expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Extensions");
  expect(topStatus()).toHaveTextContent("5 extensions are on in your databases. Looked for packages 3 hours ago.");
  expect(screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent)).toEqual([
    "Search",
    "Maps and places",
    "Kinds of values",
    "Indexes and speed",
    "Tools for SQL",
  ]);
  expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(27);
  expect(
    within(section("Search"))
      .getAllByRole("heading", { level: 3 })
      .map((heading) => heading.textContent),
  ).toEqual(["pgvector, in SQL vector", "pg_trgm", "fuzzystrmatch", "unaccent", "dict_int"]);

  expect(row(/^pgvector/)).toHaveTextContent("Stores vectors and finds the nearest ones. For search by meaning, with embeddings from an AI model.");
  expect(state(/^pgvector/)).toHaveTextContent(/^On in shop\. Version 0\.8\.1, the newest for PostgreSQL 18\.$/);
  expect(state("pg_trgm")).toHaveTextContent(/^On in blog and shop\. Version 1\.6, the newest for PostgreSQL 18\.$/);
  expect(state("fuzzystrmatch")).toHaveTextContent(/^Off in every database\. Version 1\.2, the newest for PostgreSQL 18\.$/);
  expect(state(/^PostGIS/)).toHaveTextContent(/^Not installed\. Version 3\.6\.1 for PostgreSQL 18, 38 packages, 54\.2\sMB\.$/);
  expect(state(/^HypoPG/)).toHaveTextContent(/^Not installed\. Version 1\.4\.2 for PostgreSQL 18, 1 package, 61\sKB\.$/);
  expect(state("pg_stat_statements")).toHaveTextContent(/^PostgreSQL has to load it when it starts\. That takes one restart\.$/);
  expect(state("pg_stat_statements")).toHaveClass("care-needed");

  // At most one button in a row, and each says in its name which extension it is for.
  for (const item of screen.getAllByRole("heading", { level: 3 })) {
    expect(within(item.closest("li")!).getAllByRole("button").length).toBeLessThanOrEqual(1);
  }
  expect(within(row(/^pgvector/)).getByRole("button", { name: "Databases of pgvector" })).toHaveTextContent(/^Databases$/);
  expect(within(row(/^PostGIS/)).getByRole("button", { name: "Install PostGIS" })).toHaveTextContent(/^Install$/);
  expect(within(row("pg_stat_statements")).getByRole("button", { name: "Restart PostgreSQL to load pg_stat_statements" })).toHaveTextContent(
    /^Restart PostgreSQL$/,
  );
  expect(button("Look again")).toBeEnabled();
  expect(button("Look again")).not.toHaveAttribute("aria-disabled");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByRole("region", { name: /Last action|What the server does now|Added by hand/ })).toBeNull();
  // The first question of each kind is the owner's.
  expect([asked, listed]).toEqual([["care"], ["extensions"]]);
});

it("says so when none is on, and names the many databases of one in part", async () => {
  list = extensionsAnswer();
  const { unmount } = await open();
  expect(topStatus()).toHaveTextContent("No extension is on yet. Looked for packages 3 hours ago.");
  unmount();

  const six = ["accounting", "analytics", "bookings", "mailing", "shop", "wiki"];
  list = extensionsAnswer({ pg_trgm: onIn(...six), citext: onIn(...six.slice(0, 4)) }, { databases: six });
  await open();
  expect(topStatus()).toHaveTextContent("2 extensions are on in your databases.");
  expect(state("pg_trgm")).toHaveTextContent(/^On in accounting, analytics, bookings and 3 more\. Version 1\.6, the newest for PostgreSQL 18\.$/);
  expect(state("citext")).toHaveTextContent(/^On in accounting, analytics, bookings and mailing\. Version 1\.8, the newest for PostgreSQL 18\.$/);
});

it("installs what the owner agreed to, counts the packages, and offers the databases afterwards", async () => {
  await open();
  press("Install PostGIS");
  const dialog = screen.getByRole("dialog", { name: "Install PostGIS?" });
  expect(dialog).toHaveTextContent(
    /Downloads 38 packages \(54\.2\sMB\) from the package sources of this server and installs them\. PostgreSQL keeps running\. After that you choose the databases\./,
  );
  expect(within(dialog).getByRole("button", { name: "Install" })).toBeDisabled();
  await agree("Install");
  expect(sent).toEqual([{ action: "extension-install", csrf: "csrf", body: { extension: "postgis", plan: packages.postgis.plan, owner_password: secret } }]);
  expect(screen.queryByRole("dialog")).toBeNull();
  nothingKept();

  // What happens stands in the row, between its head and what comes below it. The page has not moved, and the button has the focus.
  const now = section("What the server does now");
  expect(row(/^PostGIS/)).toContainElement(now);
  expect(state(/^PostGIS/).compareDocumentPosition(now)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(button("Install PostGIS")).toHaveFocus();
  expect(window.scrollTo).not.toHaveBeenCalled();
  expect(now).toHaveTextContent("Installing PostGIS");
  expect(within(now).getByRole("status")).toHaveTextContent("The server begins within some seconds.");
  expect(within(now).queryByRole("progressbar")).toBeNull();
  // What would start more work waits, at its place. What only shows goes on.
  for (const name of ["Install PostGIS", "Install H3", "Restart PostgreSQL to load pg_stat_statements", "Look again"]) {
    expect(button(name)).toHaveAttribute("aria-disabled", "true");
    expect(button(name)).toBeEnabled();
  }
  press("Install H3");
  expect(screen.queryByRole("dialog")).toBeNull();
  press("Databases of pgvector");
  expect(button("Databases of pgvector")).toHaveAttribute("aria-expanded", "true");
  expect(button("Turn off pgvector in shop")).toHaveAttribute("aria-disabled", "true");
  press("Turn off pgvector in shop");
  expect(screen.queryByRole("dialog")).toBeNull();

  care.run = running({ action: "extension-install", extension: "postgis", step: "downloading", done: 9, total: 76 });
  await settle(2000);
  const bar = within(now).getByRole("progressbar", { name: "Packages" });
  expect(bar).toHaveAttribute("aria-valuetext", "Downloaded 9 of 38");
  expect(bar).toHaveAttribute("aria-valuenow", "11");
  expect(now).toHaveTextContent("Installing PostGISDownloaded 9 of 38");
  expect(within(now).getByRole("status")).toHaveTextContent("Loading the packages.");
  care.run = running({ action: "extension-install", extension: "postgis", step: "installing", done: 57, total: 76 });
  await settle(2000);
  expect(within(now).getByRole("progressbar")).toHaveAttribute("aria-valuetext", "Installed 19 of 38");
  expect(within(now).getByRole("progressbar")).toHaveAttribute("aria-valuenow", "75");
  expect(within(now).getByRole("status")).toHaveTextContent("The packages are being set up. PostgreSQL keeps running.");
  expect(listed).toEqual(["extensions"]);

  // It worked, but the new list is not here yet. Until then nothing says so beside a row that still offers to install it.
  let give = (_: Response) => {};
  listAnswer = () => new Promise<Response>((resolve) => (give = resolve));
  care.run = careRun({ action: "extension-install", extension: "postgis", done: 76, total: 76 });
  await settle(2000);
  await settle();
  expect(section("What the server does now")).toHaveTextContent("Checking that PostgreSQL offers it now.");
  expect(screen.queryByRole("region", { name: "Last action" })).toBeNull();
  expect(button("Install PostGIS")).toHaveAttribute("aria-disabled", "true");
  give(Response.json(usedWith({ postgis: installed() })));
  await settle();
  const last = section("Last action");
  expect(row(/^PostGIS/)).toContainElement(last);
  expect(within(last).getByRole("status")).toHaveTextContent(/^PostGIS is installed\. Choose the databases\.$/);
  expect(last).toHaveTextContent(/^PostGIS is installed\. Choose the databases\.$/);
  expect(screen.queryByRole("region", { name: "What the server does now" })).toBeNull();
  // Choosing them is the next step, so they stand there already, and the button in the place of Install has the focus.
  expect(within(row(/^PostGIS/)).getByRole("list", { name: "Databases of PostGIS" })).toBeInTheDocument();
  expect(button("Databases of PostGIS")).toHaveAttribute("aria-expanded", "true");
  expect(button("Databases of PostGIS")).toHaveFocus();
  expect(window.scrollTo).not.toHaveBeenCalled();
  // The page asked for the list again by itself, which keeps no session alive.
  expect(listed).toEqual(["extensions", "extensions?live=1"]);
  expect(onServicesChanged).toHaveBeenCalledTimes(1);
  expect(state(/^PostGIS/)).toHaveTextContent(/^Off in every database\. Version 3\.6\.1, the newest for PostgreSQL 18\.$/);
  expect(button("Databases of PostGIS")).not.toHaveAttribute("aria-disabled");
  expect(button("Look again")).not.toHaveAttribute("aria-disabled");
  expect(asked[0]).toBe("care");
  expect(asked.slice(1).every((url) => url === "care?live=1")).toBe(true);
  asked = [];
  await settle(20_000);
  expect(asked).toEqual([]);
  expect(listed).toHaveLength(2);
  // Closed by the owner it stays closed.
  press("Databases of PostGIS");
  expect(screen.queryByRole("list", { name: "Databases of PostGIS" })).toBeNull();
  listAnswer = null;
  fireEvent(document, new Event("visibilitychange"));
  await settle();
  expect(screen.queryByRole("list", { name: "Databases of PostGIS" })).toBeNull();
  expect(section("Last action")).toHaveTextContent("PostGIS is installed.");
});

it("opens the databases in the row, and turns an extension on and off there", async () => {
  await open();
  const opener = button("Databases of pgvector");
  expect(opener).toHaveAttribute("aria-expanded", "false");
  expect(screen.queryByRole("list", { name: "Databases of pgvector" })).toBeNull();
  fireEvent.click(opener);
  expect(opener).toHaveAttribute("aria-expanded", "true");
  const databases = screen.getByRole("list", { name: "Databases of pgvector" });
  expect(opener).toHaveAttribute("aria-controls", databases.id);
  expect(row(/^pgvector/)).toContainElement(databases);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(
    within(databases)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual(["blogoffTurn on", "shopon, version 0.8.1Turn off"]);

  press("Turn on pgvector in blog");
  const turnOn = screen.getByRole("dialog", { name: "Turn on pgvector in blog?" });
  expect(turnOn).toHaveTextContent("Adds its types and functions to the database blog. Nothing that is there changes.");
  await agree("Turn on");
  expect(sent).toEqual([{ action: "extension-on", csrf: "csrf", body: { extension: "vector", database: "blog", owner_password: secret } }]);
  nothingKept();
  // It is told in the row, above the list of its databases, and the button that was pressed has the focus.
  expect(row(/^pgvector/)).toContainElement(section("What the server does now"));
  expect(section("What the server does now").compareDocumentPosition(databases)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(button("Turn on pgvector in blog")).toHaveFocus();
  expect(window.scrollTo).not.toHaveBeenCalled();
  expect(section("What the server does now")).toHaveTextContent("Turning on pgvector in blog");
  care.run = running({ action: "extension-on", extension: "vector", database: "blog", step: "database" });
  await settle(2000);
  expect(within(section("What the server does now")).getByRole("status")).toHaveTextContent("Adding its types and functions to the database.");
  expect(within(section("What the server does now")).queryByRole("progressbar")).toBeNull();

  care.run = careRun({ action: "extension-on", extension: "vector", database: "blog" });
  list = usedWith({ vector: installed(["blog", "shop"]) });
  await settle(2000);
  await settle();
  expect(within(section("Last action")).getByRole("status")).toHaveTextContent(/^pgvector is on in blog\.$/);
  // One quiet sentence, without a time or an output.
  expect(section("Last action")).toHaveTextContent(/^pgvector is on in blog\.$/);
  expect(row(/^pgvector/)).toContainElement(section("Last action"));
  expect(button("Turn off pgvector in blog")).toHaveFocus();
  expect(state(/^pgvector/)).toHaveTextContent(/^On in blog and shop\. Version 0\.8\.1, the newest for PostgreSQL 18\.$/);
  // The list of the row is still open, and shows the new answer.
  expect(within(screen.getByRole("list", { name: "Databases of pgvector" })).getAllByRole("listitem")[0]).toHaveTextContent("blogon, version 0.8.1Turn off");

  press("Turn off pgvector in shop");
  const turnOff = screen.getByRole("dialog", { name: "Turn off pgvector in shop?" });
  expect(turnOff).toHaveTextContent(
    "Takes out of the database shop what it brought: types and functions. While a column, an index, a view or a function still uses it, PostgreSQL refuses and nothing changes.",
  );
  await agree("Turn off");
  expect(sent[1]).toEqual({ action: "extension-off", csrf: "csrf", body: { extension: "vector", database: "shop", owner_password: secret } });
  expect(section("What the server does now")).toHaveTextContent("Turning off pgvector in shop");
  // The result of the action before is gone, and nothing is told twice.
  expect(screen.queryByRole("region", { name: "Last action" })).toBeNull();
  expect(screen.queryByText("pgvector is on in blog.")).toBeNull();
  nothingKept();

  // What was refused stays whole: why, when, and what the server printed.
  care.run = careRun({ action: "extension-off", extension: "vector", database: "shop", failed: "in_use" });
  await settle(2000);
  await settle();
  const last = section("Last action");
  expect(row(/^pgvector/)).toContainElement(last);
  expect(within(last).getByRole("alert")).toHaveTextContent("Turning off pgvector in shop did not work");
  expect(last).toHaveTextContent("Something in the database shop still uses pgvector, so nothing was changed.");
  expect(last).toHaveTextContent("24 Dec 2026, 10:41 UTC, took 1 minute");
  expect(within(last).getByRole("button", { name: "Show the output" })).toBeInTheDocument();
  expect(button("Turn off pgvector in shop")).toHaveFocus();
  expect(button("Turn off pgvector in shop")).not.toHaveAttribute("aria-disabled");

  fireEvent.click(button("Databases of pgvector"));
  expect(button("Databases of pgvector")).toHaveAttribute("aria-expanded", "false");
  expect(screen.queryByRole("list", { name: "Databases of pgvector" })).toBeNull();
});

it("restarts PostgreSQL to load a library only after the owner has read what goes down", async () => {
  await open();
  press("Restart PostgreSQL to load pg_stat_statements");
  const dialog = screen.getByRole("dialog", { name: "Restart PostgreSQL to load pg_stat_statements?" });
  expect(dialog).toHaveTextContent(
    "All databases are away for some seconds, also through PgBouncer. Open connections break, and applications have to connect again.",
  );
  const confirm = within(dialog).getByRole("button", { name: "Restart PostgreSQL" });
  fireEvent.change(within(dialog).getByLabelText(/password/i), { target: { value: secret } });
  expect(confirm).toBeDisabled();
  fireEvent.click(within(dialog).getByRole("checkbox", { name: "Restart PostgreSQL and break the open connections" }));
  expect(confirm).toBeEnabled();
  fireEvent.click(confirm);
  await settle();
  expect(sent).toEqual([{ action: "extension-load", csrf: "csrf", body: { extension: "pg_stat_statements", owner_password: secret } }]);
  nothingKept();
  expect(section("What the server does now")).toHaveTextContent("Restarting PostgreSQL to load pg_stat_statements");

  // PostgreSQL is away while it restarts. The panel says that already, and nothing else complains.
  care.run = running({ action: "extension-load", extension: "pg_stat_statements", step: "restarting" });
  list = silentExtensions;
  await settle(2000);
  fireEvent(document, new Event("visibilitychange"));
  await settle();
  expect(within(section("What the server does now")).getByRole("status")).toHaveTextContent("PostgreSQL restarts. All databases are away for some seconds.");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(state("pg_trgm")).toHaveTextContent(/^PostgreSQL did not answer\.$/);
  expect(row("pg_stat_statements")).toContainElement(section("What the server does now"));
  // Nobody knows how the row stands now, so its button is away.
  expect(document.body).toHaveFocus();

  care.run = careRun({ action: "extension-load", extension: "pg_stat_statements" });
  list = loadedExtensions;
  await settle(2000);
  await settle();
  expect(within(section("Last action")).getByRole("status")).toHaveTextContent(
    /^PostgreSQL was restarted and has loaded pg_stat_statements\. Choose the databases\.$/,
  );
  // The button that took its place has the focus, and what comes next stands below it.
  expect(button("Databases of pg_stat_statements")).toHaveFocus();
  expect(screen.getByRole("list", { name: "Databases of pg_stat_statements" })).toBeInTheDocument();
  expect(window.scrollTo).not.toHaveBeenCalled();
  expect(state("pg_stat_statements")).toHaveTextContent(/^Off in every database\. Version 1\.12, the newest for PostgreSQL 18\.$/);
  expect(state("pg_stat_statements")).not.toHaveClass("care-needed");
  expect(button("Databases of pg_stat_statements")).toBeInTheDocument();
  expect(onServicesChanged).toHaveBeenCalledTimes(1);
});

it("leads on where an extension cannot be installed from here", async () => {
  list = extensionsAnswer({ postgis: { why: "update" }, h3: { package: null, why: "sources" }, ip4r: { package: null } });
  await open();
  expect(state(/^PostGIS/)).toHaveTextContent(/^It needs the updates of this server first\.$/);
  expect(state(/^PostGIS/)).toHaveClass("care-needed");
  fireEvent.click(within(row(/^PostGIS/)).getByRole("button", { name: "Open updates" }));
  expect(onNavigate).toHaveBeenCalledWith("updates");

  expect(state(/^H3/)).toHaveTextContent(/^The package sources of this server do not offer it\. What to do$/);
  expect(state("ip4r")).toHaveTextContent(/^The package sources of this server do not offer it\. What to do$/);
  expect(within(row(/^H3/)).queryByRole("button", { name: /Install/ })).toBeNull();
  fireEvent.click(within(row(/^H3/)).getByRole("button", { name: "What to do" }));
  expect(onSelectArticle).toHaveBeenCalledWith("postgres-extensions", articlePlace("sources"));
});

it("leaves a setting alone that somebody made by hand, and says where to add the library", async () => {
  list = extensionsAnswer({}, { preload: "elsewhere" });
  await open();
  expect(state("pg_stat_statements")).toHaveTextContent(
    /^shared_preload_libraries was set by hand on this server\. Add pg_stat_statements there\. How to do that$/,
  );
  expect(screen.queryByRole("button", { name: /Restart PostgreSQL/ })).toBeNull();
  fireEvent.click(within(row("pg_stat_statements")).getByRole("button", { name: "How to do that" }));
  expect(onSelectArticle).toHaveBeenCalledWith("postgres-extensions", articlePlace("preload"));
});

it("says which databases could not be asked, and offers nothing for them", async () => {
  list = extensionsAnswer(
    { pg_trgm: onIn("shop") },
    { databases: ["shop", { name: "wiki", known: false, others: [] }, { name: "old", known: false, others: [] }], databases_cut: true },
  );
  await open();
  expect(topStatus()).toHaveTextContent("1 extension is on in the databases that answered.");
  expect(state("pg_trgm")).toHaveTextContent(/^On in shop\. 2 databases could not be asked\. Version 1\.6, the newest for PostgreSQL 18\.$/);
  expect(state("citext")).toHaveTextContent(/^Off in every database that answered\. 2 could not be asked\. Version 1\.8, the newest for PostgreSQL 18\.$/);
  press("Databases of pg_trgm");
  const items = within(screen.getByRole("list", { name: "Databases of pg_trgm" })).getAllByRole("listitem");
  expect(items.map((item) => item.textContent)).toEqual([
    "shopon, version 1.6Turn off",
    "wikicould not be asked",
    "oldcould not be asked",
    "These are the first 3 databases by name. In the others it is turned on by hand. How to do that",
  ]);
  expect(within(items[1]).queryByRole("button")).toBeNull();
  fireEvent.click(within(items[3]).getByRole("button", { name: "How to do that" }));
  expect(onSelectArticle).toHaveBeenCalledWith("postgres-extensions", articlePlace("byHand"));
});

it("says in the line of each whether it is the newest for this PostgreSQL, or what waits", async () => {
  list = extensionsAnswer({
    vector: { ...installed(["shop"]), update: { version: "1.0.0-1.pgdg24.04+1", held: false } },
    postgis: { ...installed(), update: { version: "", held: true } },
    // Only the package was built anew. The extension in it is the same.
    h3: { ...installed(["shop"]), update: { version: "4.2.3-2.pgdg24.04+1", held: false } },
  });
  const first = await open();
  expect(state(/^pgvector/)).toHaveTextContent(/^On in shop\. Version 0\.8\.1\. Version 1\.0\.0 waits in the updates of this server\. Open updates$/);
  fireEvent.click(within(state(/^pgvector/)).getByRole("button", { name: "Open updates" }));
  expect(onNavigate).toHaveBeenCalledExactlyOnceWith("updates");
  expect(state(/^PostGIS/)).toHaveTextContent(/^Off in every database\. Version 3\.6\.1\. A newer one is held back on this server\.$/);
  expect(state(/^H3/)).toHaveTextContent(/^On in shop\. Version 4\.2\.3, the newest for PostgreSQL 18\.$/);
  first.unmount();

  // Nobody asked the package sources yet, so nothing is claimed about them.
  list = extensionsAnswer({ vector: installed(["shop"]) }, { looked_at: null });
  await open();
  expect(state(/^pgvector/)).toHaveTextContent(/^On in shop\. Version 0\.8\.1, made for PostgreSQL 18\.$/);
  expect(state("pg_trgm")).toHaveTextContent(/^Off in every database\. Version 1\.6, the newest for PostgreSQL 18\.$/);
});

it("updates an extension in the one database that has an older version", async () => {
  list = outdatedExtensions;
  await open();
  expect(state(/^pgvector/)).toHaveTextContent(/^On in blog and shop\. Version 0\.8\.1, the newest for PostgreSQL 18\.$/);
  // It stands in the row, so that nobody has to open the list to learn of it.
  expect(late(/^pgvector/)).toHaveTextContent(/^blog still has version 0\.8\.0\.Update to 0\.8\.1$/);
  press("Update to 0.8.1: pgvector in blog");
  const dialog = screen.getByRole("dialog", { name: "Update pgvector in blog to 0.8.1?" });
  expect(dialog).toHaveTextContent("Gives the database blog version 0.8.1 instead of 0.8.0. Your data stays. If something is in the way, nothing changes.");
  expect(dialog).toHaveTextContent("Your tables can hold values of its types, so make sure there is a backup from the last day.");
  expect(dialog).toHaveTextContent("Restart your application afterwards. If it uses port 6432, restart PgBouncer too.");
  await agree("Update");
  expect(sent).toEqual([
    { action: "extension-update", csrf: "csrf", body: { extension: "vector", version: "0.8.1", targets: ["blog"], owner_password: secret } },
  ]);
  nothingKept();
  expect(row(/^pgvector/)).toContainElement(section("What the server does now"));
  expect(section("What the server does now")).toHaveTextContent("Updating pgvector in blog");
  expect(button("Update to 0.8.1: pgvector in blog")).toHaveFocus();
  expect(button("Update to 0.8.1: pgvector in blog")).toHaveAttribute("aria-disabled", "true");

  care.run = careRun({ action: "extension-update", extension: "vector", version: "0.8.1", targets: ["blog"], done: 1, total: 1 });
  list = usedWith({ vector: installed(["blog", "shop"]) });
  await settle(2000);
  await settle();
  expect(section("Last action")).toHaveTextContent(/^pgvector has version 0\.8\.1 in blog now\.$/);
  expect(late(/^pgvector/)).toBeNull();
  // The button is gone, and the one of its row has the focus.
  expect(button("Databases of pgvector")).toHaveFocus();
});

it("updates 100 databases at a time, because the server takes no more", async () => {
  const names = Array.from({ length: 130 }, (_, i) => `db${String(i).padStart(3, "0")}`);
  list = usedWith({ vector: installed(names.map((name) => ({ name, version: "0.8.0" }))) }, { databases: names });
  await open();
  press("Update in all databases: pgvector to 0.8.1");
  const dialog = screen.getByRole("dialog", { name: "Update pgvector in 100 of 130 databases to 0.8.1?" });
  expect(dialog).toHaveTextContent("30 databases more can follow when these are done.");
  await agree("Update");
  expect(sent[0].body).toMatchObject({ targets: names.slice(0, 100) });
});

it("has the same button beside the database in the open list, and only there", async () => {
  list = outdatedExtensions;
  await open();
  press("Databases of pgvector");
  expect(late(/^pgvector/)).toBeNull();
  const items = () => within(screen.getByRole("list", { name: "Databases of pgvector" })).getAllByRole("listitem");
  expect(items().map((item) => item.textContent)).toEqual(["blogon, version 0.8.0Update to 0.8.1Turn off", "shopon, version 0.8.1Turn off"]);
  press("Update to 0.8.1: pgvector in blog");
  await agree("Update");
  expect(sent[0].body).toMatchObject({ targets: ["blog"] });
  care.run = careRun({ action: "extension-update", extension: "vector", version: "0.8.1", targets: ["blog"], failed: "still_used" });
  await settle(2000);
  await settle();
  const last = section("Last action");
  expect(within(last).getByRole("alert")).toHaveTextContent("Updating pgvector in blog did not work");
  expect(last).toHaveTextContent("A view or a function in the database blog uses a part of pgvector that the update replaces, so nothing was changed.");
  expect(button("Update to 0.8.1: pgvector in blog")).toHaveFocus();

  await act(async () => press("Update to 0.8.1: pgvector in blog"));
  await agree("Update");
  care.run = careRun({ action: "extension-update", extension: "vector", version: "0.8.1", targets: ["blog"] });
  list = usedWith({ vector: installed(["blog", "shop"]) });
  await settle(2000);
  await settle();
  expect(items()[0]).toHaveTextContent(/^blogon, version 0\.8\.1Turn off$/);
  expect(button("Turn off pgvector in blog")).toHaveFocus();
});

it("updates an extension in all databases that have an older version, and says which keep it", async () => {
  list = lateExtensions;
  await open();
  expect(late(/^pgvector/)).toHaveTextContent(/^3 databases still have an older version\.Update in all databases$/);
  press("Update in all databases: pgvector to 1.0.0");
  const dialog = screen.getByRole("dialog", { name: "Update pgvector in 3 databases to 1.0.0?" });
  expect(dialog).toHaveTextContent(
    "Gives blog, crm and shop version 1.0.0, one after the other. Your data stays. A database where something is in the way keeps the version it has.",
  );
  await agree("Update");
  expect(sent[0]).toMatchObject({ action: "extension-update", body: { extension: "vector", version: "1.0.0", targets: ["blog", "crm", "shop"] } });
  care.run = running({
    action: "extension-update",
    extension: "vector",
    version: "1.0.0",
    targets: ["blog", "crm", "shop"],
    step: "database",
    done: 1,
    total: 3,
  });
  await settle(2000);
  const now = section("What the server does now");
  expect(now).toHaveTextContent("Updating pgvector in 3 databases");
  expect(within(now).getByRole("progressbar", { name: "Databases" })).toHaveAttribute("aria-valuetext", "Done with 1 of 3");

  care.run = careRun({
    action: "extension-update",
    extension: "vector",
    version: "1.0.0",
    targets: ["blog", "crm", "shop"],
    refused: [{ database: "crm", failed: "database_busy" }],
    failed: "some_databases",
    done: 3,
    total: 3,
  });
  list = extensionsAnswer(
    {
      vector: {
        ...installed(["blog", { name: "crm", version: "0.8.1" }, "shop"].map((one) => (typeof one === "string" ? { name: one, version: "1.0.0" } : one))),
        version: "1.0.0",
      },
    },
    { databases: ["blog", "crm", "shop", "wiki"] },
  );
  await settle(2000);
  await settle();
  const last = section("Last action");
  expect(within(last).getByRole("alert")).toHaveTextContent("Updating pgvector in 3 databases worked only in part");
  expect(last).toHaveTextContent("2 of 3 databases have version 1.0.0 now. The others keep the version they had, and work as before.");
  expect(
    within(last)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual(["crm: something else was at work in it."]);
  expect(late(/^pgvector/)).toHaveTextContent(/^crm still has version 0\.8\.1\.Update to 1\.0\.0$/);
});

it("names what of PostGIS keeps its version, and leads from the window to the backups and to the documentation", async () => {
  list = lateExtensions;
  await open();
  press("Update to 3.7.1: PostGIS in crm");
  const dialog = screen.getByRole("dialog", { name: "Update PostGIS in crm to 3.7.1?" });
  expect(dialog).toHaveTextContent("postgis_raster keeps its version, because it was added by hand.");
  fireEvent.click(within(dialog).getByRole("button", { name: "How to update by hand" }));
  expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-extensions", articlePlace("update"));
  fireEvent.click(within(dialog).getByRole("button", { name: "Open backups" }));
  expect(onNavigate).toHaveBeenLastCalledWith("backups");
  // PgBouncer is restarted there, and it keeps connections with the old program.
  fireEvent.click(within(dialog).getByRole("button", { name: "Go to Restart" }));
  expect(onOpenUpdates).toHaveBeenLastCalledWith("restart");
});

it("updates a database with any name together with the others", async () => {
  const names = ['Café "x"', "blog", "my-shop"];
  list = extensionsAnswer({ vector: { ...installed(names.map((name) => ({ name, version: "0.8.1" }))), version: "1.0.0" } }, { databases: names });
  await open();
  press("Update in all databases: pgvector to 1.0.0");
  await agree("Update");
  expect(sent[0]).toMatchObject({ action: "extension-update", body: { targets: names } });
});

it("names every database that kept its version, however many they are", async () => {
  // Only here stands which of them has which reason.
  const names = Array.from({ length: 20 }, (_, index) => `website_${String(index + 1).padStart(2, "0")}`);
  list = extensionsAnswer({ vector: { ...installed(names.map((name) => ({ name, version: "0.8.1" }))), version: "1.0.0" } }, { databases: names });
  await open();
  press("Update in all databases: pgvector to 1.0.0");
  await agree("Update");
  care.run = careRun({
    action: "extension-update",
    extension: "vector",
    version: "1.0.0",
    targets: names,
    refused: names.slice(5, 14).map((database) => ({ database, failed: "still_used" })),
    failed: "some_databases",
    done: 20,
    total: 20,
  });
  await settle(2000);
  await settle();
  expect(
    within(section("Last action"))
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual([
    "website_06, website_07, website_08, website_09, website_10, website_11, website_12, website_13 and website_14: a view or a function uses a part that the update replaces.",
  ]);
});

it("offers no update where it cannot be done, and none that leads back", async () => {
  // Without the helper the page only shows.
  list = { ...outdatedExtensions, available: false, reason: "job_missing" };
  const first = await open();
  expect(late(/^pgvector/)).toHaveTextContent(/^blog still has version 0\.8\.0\. How to update by hand$/);
  fireEvent.click(within(late(/^pgvector/)!).getByRole("button", { name: "How to update by hand" }));
  expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-extensions", articlePlace("update"));
  first.unmount();

  // The database came from a server with a newer package.
  list = extensionsAnswer({ vector: installed([{ name: "blog", version: "1.0.0" }]) });
  await open();
  expect(late(/^pgvector/)).toBeNull();
  press("Databases of pgvector");
  expect(within(screen.getByRole("list", { name: "Databases of pgvector" })).getAllByRole("listitem")[0]).toHaveTextContent(
    /^blogon, version 1\.0\.0The server has an older one, 0\.8\.1\.Turn off$/,
  );
});

it("leads to a new database where there is none yet", async () => {
  list = extensionsAnswer({}, { databases: [] });
  const first = await open();
  // Once, above the list, and not in every row again.
  expect(topStatus()).toHaveTextContent(/^Create a database first\. Looked for packages/);
  expect(state("pg_trgm")).toHaveTextContent(/^Version 1\.6, the newest for PostgreSQL 18\.$/);
  expect(screen.queryByRole("button", { name: /^Databases of|Turn on/ })).toBeNull();
  press("Create a database");
  expect(onNavigate).toHaveBeenCalledWith("postgres-create");
  first.unmount();

  // Without the helper no database would help, so that comes first.
  list = extensionsAnswer({}, { databases: [], available: false, reason: "job_missing" });
  await open();
  expect(topStatus()).toHaveTextContent("No extension is on yet. To change that, this page needs a small helper on the server.");
});

it("shows at the end what somebody added by hand, and offers nothing for it", async () => {
  list = extensionsAnswer(
    {},
    {
      databases: [
        { name: "blog", known: true, others: ["pg_cron", "pgaudit"] },
        { name: "shop", known: true, others: ["timescaledb"] },
        { name: "wiki", known: true, others: [] },
      ],
    },
  );
  await open();
  const byHand = section("Added by hand");
  expect(byHand).toHaveTextContent("blog has pg_cron and pgaudit. Redgres leaves them as they are.");
  expect(byHand).toHaveTextContent("shop has timescaledb. Redgres leaves it as it is.");
  expect(byHand).not.toHaveTextContent("wiki");
  expect(within(byHand).queryByRole("button")).toBeNull();
  expect(screen.getByRole("article").lastElementChild).toBe(byHand);
  // What is not on the list does not count as one of its own.
  expect(topStatus()).toHaveTextContent("No extension is on yet.");
});

it("only shows where PostgreSQL was not set up by the installer", async () => {
  list = {
    ...foreignExtensions,
    extensions: foreignExtensions.extensions.map((item) =>
      item.name === "pg_trgm" ? { ...item, databases: [{ name: "shop", version: item.version }] } : item,
    ),
  };
  await open();
  expect(topStatus()).toHaveTextContent(/^This PostgreSQL was not set up by the Redgres installer, so extensions are added by hand\. How to do that$/);
  expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(27);
  expect(state("pg_trgm")).toHaveTextContent(/^On in shop\. Version 1\.6, the newest for this PostgreSQL\.$/);
  expect(state(/^pgvector/)).toHaveTextContent(/^Not installed\.$/);
  expect(state("pg_stat_statements")).toHaveTextContent(/^PostgreSQL has to load it when it starts\.$/);
  expect(screen.getAllByRole("button").map((item) => item.textContent)).toEqual(["How to do that"]);
  press("How to do that");
  expect(onSelectArticle).toHaveBeenCalledWith("postgres-extensions", articlePlace("byHand"));
});

it("says how to add the helper where it is missing, and offers nothing that cannot work", async () => {
  list = helperlessExtensions;
  await open();
  expect(topStatus()).toHaveTextContent("No extension is on yet. To change that, this page needs a small helper on the server.");
  expect(screen.getByText(/upgrade\.sh/).closest("code")).toHaveTextContent("--repair");
  expect(screen.getByText(/^The helper/)).toHaveTextContent(
    "The helper installs extensions and turns them on and off in your databases. Installing the same version of Redgres again adds it. Your data and settings stay.",
  );
  press("with commands on the server");
  expect(onSelectArticle).toHaveBeenCalledWith("postgres-extensions", articlePlace("byHand"));
  expect(screen.queryByRole("button", { name: /Install|Databases|Turn|Restart|Look/ })).toBeNull();
  expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(27);
  expect(state(/^pgvector/)).toHaveTextContent(/^Not installed\.$/);
});

it("keeps the list when PostgreSQL does not answer, and says what is not known", async () => {
  list = silentExtensions;
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent("PostgreSQL did not answer, so nobody knows in which databases the extensions are on.");
  expect(screen.getAllByRole("button", { name: "Try again" })).toHaveLength(1);
  expect(topStatus()).toHaveTextContent("What can be added to PostgreSQL, and in which databases it is on.");
  expect(topStatus()).not.toHaveTextContent(/No extension|are on/);
  expect(state(/^pgvector/)).toHaveTextContent(/^PostgreSQL did not answer\.$/);
  expect(state("pg_stat_statements")).toHaveTextContent(/^PostgreSQL did not answer\.$/);
  expect(screen.queryByRole("button", { name: /^Databases/ })).toBeNull();
  // What is on the disk is known all the same.
  expect(state(/^PostGIS/)).toHaveTextContent(/^Not installed\. Version 3\.6\.1 for PostgreSQL 18, 38 packages/);
  expect(button("Install PostGIS")).toBeInTheDocument();

  list = usedExtensions;
  press("Try again");
  expect(screen.queryByRole("alert")).toBeNull();
  await settle();
  expect(listed).toEqual(["extensions", "extensions"]);
  expect(state(/^pgvector/)).toHaveTextContent(/^On in shop\. Version 0\.8\.1, the newest for PostgreSQL 18\.$/);
  expect(screen.queryByRole("alert")).toBeNull();
});

it("shows every name before the server has answered, and nothing to press", async () => {
  const waiting: Record<string, (response: Response) => void> = {};
  vi.stubGlobal("fetch", (input: RequestInfo | URL) => new Promise<Response>((resolve) => (waiting[String(input)] = resolve)));
  await open();
  expect(topStatus()).toHaveTextContent("What can be added to PostgreSQL, and in which databases it is on.");
  expect(screen.getAllByRole("status")[1]).toHaveTextContent("Loading where each extension is on.");
  expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(27);
  expect(row(/^PostGIS/)).toHaveTextContent("Points, lines and areas on a map");
  expect(document.querySelectorAll(".ext-state > .loading-line")).toHaveLength(27);
  // Nothing turns or pulses while it waits.
  expect(document.querySelector(".ext-page .spinner")).toBeNull();
  expect(screen.getAllByRole("button").map((item) => item.textContent)).toEqual(["Look again"]);
  expect(button("Look again")).toHaveAttribute("aria-disabled", "true");

  // The list is here, but not yet whether something runs on the server: what would start work waits for that.
  waiting["/api/v1/postgres/extensions"](Response.json(usedExtensions));
  await settle();
  expect(document.querySelector(".loading-line")).toBeNull();
  expect(screen.getAllByRole("status")).toHaveLength(1);
  expect(button("Install PostGIS")).toHaveAttribute("aria-disabled", "true");
  press("Install PostGIS");
  expect(screen.queryByRole("dialog")).toBeNull();
  waiting["/api/v1/server/care"](Response.json(care));
  await settle();
  expect(button("Install PostGIS")).not.toHaveAttribute("aria-disabled");
});

it("says why there is no list, with one way to try again", async () => {
  listAnswer = () => Response.json({ error: { code: "dependency_unavailable", message: "PostgreSQL is unavailable." } }, { status: 503 });
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent("PostgreSQL did not answer, so the extensions cannot be listed.");
  expect(screen.getAllByRole("button").map((item) => item.textContent)).toEqual(["Try again"]);
  expect(screen.queryByRole("heading", { level: 3 })).toBeNull();
  expect(document.querySelector(".loading-line")).toBeNull();

  listAnswer = () => Response.json({ available: true, postgres: true, extensions: [{ name: "vector" }], databases: [] });
  press("Try again");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(27);
  await settle();
  // An answer of the wrong shape is no answer.
  expect(screen.getByRole("alert")).toHaveTextContent("Redgres did not answer, so the extensions cannot be listed.");

  listAnswer = null;
  press("Try again");
  await settle();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(state(/^pgvector/)).toHaveTextContent(/^On in shop\. Version 0\.8\.1, the newest for PostgreSQL 18\.$/);
  expect(listed).toEqual(["extensions", "extensions", "extensions"]);
});

it("asks again when the owner comes back, and keeps what it knows when that gets no answer", async () => {
  await open();
  list = extensionsAnswer({ pg_trgm: onIn("shop") });
  fireEvent(document, new Event("visibilitychange"));
  await settle();
  expect(listed).toEqual(["extensions", "extensions"]);
  expect(asked).toEqual(["care", "care"]);
  expect(topStatus()).toHaveTextContent("1 extension is on in your databases.");

  away = true;
  fireEvent(document, new Event("visibilitychange"));
  await settle();
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(screen.getByRole("alert")).toHaveTextContent("Redgres did not answer, so this list may be out of date.");
  expect(state("pg_trgm")).toHaveTextContent(/^On in shop\. Version 1\.6, the newest for PostgreSQL 18\.$/);
  expect(screen.getAllByRole("button", { name: "Try again" })).toHaveLength(1);
  away = false;
  await settle(2000);
  await settle();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(state("pg_trgm")).toHaveTextContent(/^On in shop\. Version 1\.6, the newest for PostgreSQL 18\.$/);
});

it("keeps asking a server that does not answer, and reads the list when it is back", async () => {
  away = true;
  await open();
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(screen.getByRole("alert")).toHaveTextContent("Redgres did not answer, so the extensions cannot be listed.");
  away = false;
  await settle(2000);
  await settle();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(state(/^pgvector/)).toHaveTextContent(/^On in shop\. Version 0\.8\.1, the newest for PostgreSQL 18\.$/);
  expect(button("Look again")).not.toHaveAttribute("aria-disabled");
});

it("looks again at what can be installed, without a password", async () => {
  list = extensionsAnswer({}, { looked_at: null });
  await open();
  expect(topStatus()).toHaveTextContent("No extension is on yet. Choose Look now to see what can be installed.");
  expect(state(/^pgvector/)).toHaveTextContent(/^Not installed\.$/);
  expect(screen.queryByRole("button", { name: /^Install/ })).toBeNull();
  // Nothing was looked at yet, so the button does not say "again", and it is what comes first here.
  expect(button("Look now")).toHaveClass("primary-button");
  press("Look now");
  await settle();
  expect(sent).toEqual([{ action: "check", csrf: "csrf", body: null }]);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(button("Look now")).toHaveAttribute("aria-disabled", "true");
  expect(topStatus()).toHaveTextContent("Looking at what can be installed. This can take a minute.");
  // A look is told in that sentence, and has no panel of its own here.
  expect(screen.queryByRole("region", { name: "What the server does now" })).toBeNull();
  expect(button("Restart PostgreSQL to load pg_stat_statements")).toHaveAttribute("aria-disabled", "true");

  care.run = careRun({ action: "check" });
  list = usedExtensions;
  await settle(2500);
  await settle();
  expect(topStatus()).toHaveTextContent("5 extensions are on in your databases. Looked for packages 3 hours ago.");
  expect(button("Look again")).not.toHaveAttribute("aria-disabled");
  expect(screen.queryByRole("region", { name: "Last action" })).toBeNull();
  expect(listed).toEqual(["extensions", "extensions?live=1"]);
});

it("says why a look was not taken, and tells a look that failed", async () => {
  care.state = { ...quietState, failed: "offline" };
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The last look got no answer from the package servers, or a package source of this server is broken. Look again, and the output names it. What an installation would bring is from 24 Dec 2026, 07:30 UTC.",
  );
  refuse(409, "operation_in_progress");
  press("Look again");
  await settle();
  expect(screen.getAllByRole("alert")[0]).toHaveTextContent("No.");
  expect(button("Look again")).not.toHaveAttribute("aria-disabled");
});

it("keeps the dialog open with the reason when the server refuses, and empties the password every time", async () => {
  await open();
  press("Install PostGIS");
  const dialog = screen.getByRole("dialog");
  const field = () => within(dialog).getByLabelText(/password/i);

  refuse(403, "reauth_required");
  await agree("Install");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
  expect(field()).toHaveValue("");
  nothingKept();

  refuse(403, "protected_resource");
  await agree("Install");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("No.");
  expect(field()).toHaveValue("");

  refuse(503, "dependency_unavailable");
  await agree("Install");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("No.");
  expect(field()).toHaveValue("");

  away = true;
  await agree("Install");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("The server did not take the request. Nothing was changed.");
  expect(field()).toHaveValue("");
  away = false;

  // What an installation brings has changed: the page reads both again, as the owner, and the window has to be closed.
  refuse(409, "conflict");
  [asked, listed] = [[], []];
  await agree("Install");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("Something changed since you opened this page. Close this and look at the new list.");
  await settle();
  expect([asked, listed]).toEqual([["care"], ["extensions"]]);
  expect(field()).toHaveValue("");
  fireEvent.change(field(), { target: { value: "again" } });
  expect(within(dialog).getByRole("button", { name: "Install" })).toBeDisabled();
  expect(sent).toHaveLength(4);
  expect(sent.every(({ action }) => action === "extension-install")).toBe(true);
  expect(screen.queryByRole("region", { name: "What the server does now" })).toBeNull();
  press("Cancel");
  expect(screen.queryByRole("dialog")).toBeNull();
  nothingKept();
});

it("says that the server is at work already, and counts down after too many wrong passwords", async () => {
  await open();
  press("Databases of pgvector");
  press("Turn off pgvector in shop");
  refuse(409, "operation_in_progress");
  await agree("Turn off");
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("The server is at work already. Close this and wait until it is done.");
  expect(within(dialog).getByLabelText(/password/i)).toHaveValue("");
  press("Cancel");

  press("Turn off pgvector in shop");
  answer = () => Response.json({ error: { code: "rate_limited", message: "Too many tries." } }, { status: 429, headers: { "Retry-After": "90" } });
  await agree("Turn off");
  expect(within(screen.getByRole("dialog")).getByRole("alert")).toHaveTextContent(/1:30|90/);
  expect(within(screen.getByRole("dialog")).getByRole("button", { name: "Turn off" })).toBeDisabled();
  expect(within(screen.getByRole("dialog")).getByLabelText(/password/i)).toHaveValue("");
});

it("tells every refusal of the job in a sentence, and leads on from it", async () => {
  care.run = careRun({ action: "extension-off", extension: "vector", database: "shop", failed: "in_use" });
  const first = await open();
  let last = section("Last action");
  // It was not started here, or before a reload: then it stands at the top, and in no row.
  expect(last.parentElement).toBe(screen.getByRole("article"));
  expect(last.compareDocumentPosition(section("Search"))).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(within(last).getByRole("alert")).toHaveTextContent("Turning off pgvector in shop did not work");
  expect(last).toHaveTextContent(
    "Something in the database shop still uses pgvector, so nothing was changed. The output names what it is. If you need what is in it, leave pgvector on. If not, change or remove it first, then turn pgvector off again.",
  );
  fireEvent.click(within(last).getByRole("button", { name: "Show the output" }));
  await settle();
  expect(screen.getByLabelText("Output")).toHaveTextContent("other objects depend on it");
  // The page is as it was: the buttons work again.
  expect(button("Install PostGIS")).not.toHaveAttribute("aria-disabled");
  first.unmount();

  care.run = careRun({ action: "extension-on", extension: "postgis", database: "shop", failed: "own_functions" });
  const second = await open();
  last = section("Last action");
  expect(last).toHaveTextContent("Turning on PostGIS in shop did not work");
  expect(last).toHaveTextContent("The database shop has functions or types of its own in the schema public");
  fireEvent.click(within(last).getByRole("button", { name: "How to do it by hand" }));
  expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-extensions", articlePlace("ownFunctions"));
  second.unmount();

  care.run = careRun({ action: "extension-load", extension: "pg_stat_statements", failed: "preload_elsewhere" });
  const byHand = await open();
  fireEvent.click(within(section("Last action")).getByRole("button", { name: "How to do it by hand" }));
  expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-extensions", articlePlace("preload"));
  byHand.unmount();

  care.run = careRun({ action: "extension-load", extension: "pg_stat_statements", failed: "preload_refused" });
  const refused = await open();
  expect(section("Last action")).toHaveTextContent("PostgreSQL did not restart, and nothing was changed.");
  fireEvent.click(within(section("Last action")).getByRole("button", { name: "Go to Restart" }));
  expect(onOpenUpdates).toHaveBeenLastCalledWith("restart");
  refused.unmount();

  care.run = careRun({ action: "extension-install", extension: "postgis", failed: "no_space" });
  const third = await open();
  expect(section("Last action")).toHaveTextContent("Installing PostGIS did not work");
  fireEvent.click(within(section("Last action")).getByRole("button", { name: "Go to clean-up" }));
  expect(onOpenUpdates).toHaveBeenCalledWith("clean");
  third.unmount();

  care.run = careRun({ action: "extension-load", extension: "pg_stat_statements", failed: "postgres_down" });
  await open();
  expect(section("Last action")).toHaveTextContent("Restarting PostgreSQL to load pg_stat_statements did not work");
  expect(section("Last action")).toHaveTextContent("PostgreSQL does not answer, so nothing was changed. Its log says why.");
  fireEvent.click(within(section("Last action")).getByRole("button", { name: "Open the logs" }));
  expect(onNavigate).toHaveBeenCalledWith("logs");
});

it("keeps an old result small, at the end of the page", async () => {
  care.run = careRun({ action: "extension-on", extension: "vector", database: "shop", ended_at: "2026-12-20T08:00:00Z" });
  await open();
  const last = section("Last action");
  expect(within(last).getByRole("heading", { level: 2, name: "Last action" })).toBeInTheDocument();
  expect(last).toHaveTextContent("pgvector is on in shop.");
  expect(within(last).queryByRole("status")).toBeNull();
  expect(screen.getByRole("article").lastElementChild).toBe(last);
});

it("waits for what another page started, and does not tell how that ended", async () => {
  care.run = running({ action: "update", step: "installing" });
  const { unmount } = await open();
  expect(section("What the server does now")).toHaveTextContent("Installing updates");
  expect(button("Install PostGIS")).toHaveAttribute("aria-disabled", "true");
  expect(button("Look again")).toHaveAttribute("aria-disabled", "true");
  care.run = careRun({ action: "update", updated: 3 });
  await settle(2000);
  await settle();
  expect(screen.queryByRole("region", { name: /Last action|What the server does now/ })).toBeNull();
  expect(button("Install PostGIS")).not.toHaveAttribute("aria-disabled");
  // The update can have brought a new PostgreSQL, so the list was read again.
  expect(listed).toEqual(["extensions", "extensions?live=1"]);
  unmount();

  care.run = careRun({ action: "restart", service: "postgresql" });
  await open();
  expect(screen.queryByRole("region", { name: "Last action" })).toBeNull();
});

/** Installs PostGIS from its row, as far as the server has taken the request. */
async function startInstall() {
  press("Install PostGIS");
  await agree("Install");
}

it("tells in the row only what was started there, and everything else at the top", async () => {
  await open();
  await startInstall();
  expect(row(/^PostGIS/)).toContainElement(section("What the server does now"));

  // Another tab was faster: its run is told at the top, once, and the row says nothing of it.
  care.run = running({ id: "9".repeat(32), action: "extension-on", extension: "postgis", database: "shop", step: "database" });
  await settle(2000);
  const now = section("What the server does now");
  expect(now).toHaveTextContent("Turning on PostGIS in shop");
  expect(now.parentElement).toBe(screen.getByRole("article"));
  care.run = careRun({ id: "9".repeat(32), action: "extension-on", extension: "postgis", database: "shop" });
  await settle(2000);
  await settle();
  expect(section("Last action").parentElement).toBe(screen.getByRole("article"));
  expect(section("Last action")).toHaveTextContent("24 Dec 2026, 10:41 UTC, took 1 minute");
});

it("shows the end of a run also when the tab was hidden meanwhile", async () => {
  await open();
  await startInstall();
  care.run = running({ action: "extension-install", extension: "postgis", step: "installing", done: 57, total: 76 });
  await settle(2000);
  // Nothing was asked for half an hour, as in a tab that the browser put to sleep.
  care.run = careRun({ action: "extension-install", extension: "postgis", done: 76, total: 76, ended_at: new Date(serverNow - 1_800_000).toISOString() });
  list = usedWith({ postgis: installed() });
  fireEvent(document, new Event("visibilitychange"));
  await settle(500);
  await settle();
  expect(row(/^PostGIS/)).toContainElement(section("Last action"));
  expect(section("Last action")).toHaveTextContent("PostGIS is installed. Choose the databases.");
  expect(screen.getAllByRole("region", { name: "Last action" })).toHaveLength(1);
});

it("takes the result out of the row with the next action", async () => {
  await open();
  await startInstall();
  care.run = careRun({ action: "extension-install", extension: "postgis", failed: "offline" });
  await settle(2000);
  await settle();
  expect(row(/^PostGIS/)).toContainElement(section("Last action"));
  expect(section("Last action")).toHaveTextContent(
    "The package servers did not answer, or a package source of this server is broken, so nothing was installed.",
  );
  press("Look again");
  await settle();
  expect(screen.queryByRole("region", { name: /Last action|What the server does now/ })).toBeNull();
});

it("asks for nothing that is not there: no database yet, one, or a list that did not come", async () => {
  list = extensionsAnswer({}, { databases: [] });
  const none = await open();
  await startInstall();
  care.run = careRun({ action: "extension-install", extension: "postgis" });
  list = extensionsAnswer({ postgis: installed() }, { databases: [] });
  await settle(2000);
  await settle();
  expect(section("Last action")).toHaveTextContent(/^PostGIS is installed\.$/);
  expect(topStatus()).toHaveTextContent("Create a database first.");
  none.unmount();

  care.run = null;
  list = extensionsAnswer({}, { databases: ["shop"] });
  const one = await open();
  await startInstall();
  care.run = careRun({ action: "extension-install", extension: "postgis" });
  list = extensionsAnswer({ postgis: installed() }, { databases: ["shop"] });
  await settle(2000);
  await settle();
  expect(section("Last action")).toHaveTextContent(/^PostGIS is installed\. It can be turned on now\.$/);
  one.unmount();

  care.run = null;
  list = usedExtensions;
  await open();
  await startInstall();
  care.run = careRun({ action: "extension-install", extension: "postgis" });
  listAnswer = () => Promise.reject(new TypeError("Failed to fetch"));
  await settle(2000);
  await settle();
  expect(section("Last action")).toHaveTextContent(/^PostGIS is installed\. The line above is from before\.$/);
  expect(screen.getByRole("alert")).toHaveTextContent("Redgres did not answer, so this list may be out of date.");
  // Without the rows the run has no row to stand in, and it is not lost either.
  press("Try again");
  await settle();
  expect(screen.queryByRole("heading", { level: 3 })).toBeNull();
  expect(section("Last action").parentElement).toBe(screen.getByRole("article"));
  expect(section("Last action")).toHaveTextContent("PostGIS is installed. Choose Databases in its row to turn it on.");
});

it("does not take the focus from somebody who has gone on", async () => {
  await open();
  press("Restart PostgreSQL to load pg_stat_statements");
  fireEvent.click(screen.getByRole("checkbox"));
  await agree("Restart PostgreSQL");
  const elsewhere = button("Look again");
  act(() => elsewhere.focus());
  care.run = running({ action: "extension-load", extension: "pg_stat_statements", step: "restarting" });
  list = silentExtensions;
  fireEvent(document, new Event("visibilitychange"));
  await settle();
  care.run = careRun({ action: "extension-load", extension: "pg_stat_statements" });
  list = loadedExtensions;
  await settle(2000);
  await settle();
  expect(button("Databases of pg_stat_statements")).toHaveAttribute("aria-expanded", "true");
  expect(elsewhere).toHaveFocus();
});

it("says that the list is from before, when an extension was turned on and the new list did not come", async () => {
  await open();
  press("Databases of pgvector");
  press("Turn on pgvector in blog");
  await agree("Turn on");
  care.run = careRun({ action: "extension-on", extension: "vector", database: "blog" });
  listAnswer = () => Promise.reject(new TypeError("Failed to fetch"));
  await settle(2000);
  await settle();
  const databases = () => screen.getByRole("list", { name: "Databases of pgvector" });
  expect(within(databases()).getAllByRole("listitem")[0]).toHaveTextContent("blogoffTurn on");
  expect(section("Last action")).toHaveTextContent(/^pgvector is on in blog\. The list below is from before\.$/);
  // With the list closed, the line of the row is what does not know of it.
  press("Databases of pgvector");
  expect(section("Last action")).toHaveTextContent(/^pgvector is on in blog\. The line above is from before\.$/);

  // The new list came after all, and one that fails later is not from before.
  press("Databases of pgvector");
  listAnswer = null;
  list = usedWith({ vector: installed(["blog", "shop"]) });
  fireEvent(document, new Event("visibilitychange"));
  await settle(500);
  await settle();
  expect(within(databases()).getAllByRole("listitem")[0]).toHaveTextContent("blogon, version 0.8.1Turn off");
  expect(section("Last action")).toHaveTextContent(/^pgvector is on in blog\.$/);
  listAnswer = () => Promise.reject(new TypeError("Failed to fetch"));
  fireEvent(document, new Event("visibilitychange"));
  await settle(500);
  await settle();
  expect(screen.getByRole("alert")).toHaveTextContent("Redgres did not answer, so this list may be out of date.");
  expect(section("Last action")).toHaveTextContent(/^pgvector is on in blog\.$/);
});

it("lets a long name of a database wrap where a name may, everywhere it stands in a sentence", async () => {
  const long = "customer_relationship_management_and_billing_of_the_year_2026";
  const wraps = (part: Element | null) => {
    const name = Array.from(part?.querySelectorAll(".identifier") ?? []).find((one) => one.textContent === long);
    return name?.querySelectorAll("wbr").length;
  };
  list = extensionsAnswer({ vector: installed([long]) }, { databases: ["blog", long] });
  await open();
  press("Databases of pgvector");
  // The name of the button, and that of the dialog, are the text alone.
  press(`Turn off pgvector in ${long}`);
  const dialog = screen.getByRole("dialog", { name: `Turn off pgvector in ${long}?` });
  expect(wraps(within(dialog).getByRole("heading", { level: 2 }))).toBe(8);
  expect(wraps(within(dialog).getByText(/^Takes out of the database/))).toBe(8);
  await agree("Turn off");
  expect(wraps(section("What the server does now").querySelector(".care-run-title"))).toBe(8);
  care.run = careRun({ action: "extension-off", extension: "vector", database: long, failed: "in_use" });
  await settle(2000);
  await settle();
  expect(wraps(screen.getByRole("alert"))).toBe(8);
  expect(wraps(section("Last action").querySelector(".care-run-step"))).toBe(8);
  await act(async () => press(`Turn off pgvector in ${long}`));
  await agree("Turn off");
  care.run = careRun({ action: "extension-off", extension: "vector", database: long });
  list = extensionsAnswer({ vector: installed() }, { databases: ["blog", long] });
  await settle(2000);
  await settle();
  expect(section("Last action")).toHaveTextContent(`pgvector is off in ${long}.`);
  expect(wraps(section("Last action"))).toBe(8);
});

it("names everything that somebody added by hand, and says how to add another", async () => {
  const others = ["age", "pg_cron", "pg_partman", "pgaudit", "plpython3u", "timescaledb"];
  list = extensionsAnswer({}, { databases: [{ name: "blog", known: true, others }] });
  const first = await open();
  expect(section("Added by hand")).toHaveTextContent(
    "blog has age, pg_cron, pg_partman, pgaudit, plpython3u and timescaledb. Redgres leaves them as they are.",
  );
  // One quiet line right below the last group.
  const more = screen.getByText(/^Another extension\?/);
  expect(more).toHaveTextContent(/^Another extension\? How to add it by hand$/);
  expect(more.previousElementSibling).toBe(section("Tools for SQL"));
  press("How to add it by hand");
  expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-extensions", articlePlace("byHand"));
  first.unmount();

  // Where that is said below the title, it is not said twice.
  list = foreignExtensions;
  await open();
  expect(screen.queryByText(/^Another extension\?/)).toBeNull();
});

it("closes a long list of databases at its end too, and gives the focus back to where it was opened", async () => {
  const databases = Array.from({ length: 11 }, (_, index) => `project_${index + 1}`);
  list = extensionsAnswer({}, { databases: databases.slice(0, 10) });
  const ten = await open();
  press("Databases of pg_trgm");
  expect(within(screen.getByRole("list", { name: "Databases of pg_trgm" })).getAllByRole("listitem")).toHaveLength(10);
  expect(screen.queryByRole("button", { name: /^Close this list/ })).toBeNull();
  ten.unmount();

  list = extensionsAnswer({}, { databases });
  await open();
  press("Databases of pg_trgm");
  const close = button("Close this list, databases of pg_trgm");
  expect(close).toHaveTextContent(/^Close this list$/);
  expect(screen.getByRole("list", { name: "Databases of pg_trgm" }).compareDocumentPosition(close)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  act(() => close.focus());
  fireEvent.click(close);
  expect(screen.queryByRole("list", { name: "Databases of pg_trgm" })).toBeNull();
  expect(button("Databases of pg_trgm")).toHaveAttribute("aria-expanded", "false");
  expect(button("Databases of pg_trgm")).toHaveFocus();
});
