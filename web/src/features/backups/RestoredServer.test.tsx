import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { backupsNow, calmBackups, everythingRestored, movedServer, restored } from "../../../e2e/backups-data";
import type { Moved, RestoreRun } from "../../api/backups";
import { wholeCommand } from "../../test/command";
import { restoreOnly } from "../auth/commands";
import { lookupDoc } from "../docs/catalog";
import { headingPlace } from "../docs/places";
import { lastSeen } from "./lastSeen";
import RestoredServer from "./RestoredServer";

const go = { onNavigate: vi.fn(), onOpenSettings: vi.fn(), onOpenUpdates: vi.fn(), onSelectArticle: vi.fn() };
let asked: string[];
let store: Map<string, string>;

beforeEach(() => {
  store = new Map();
  vi.useFakeTimers({ now: new Date(backupsNow), toFake: ["Date"] });
  asked = [];
});
afterEach(() => {
  lastSeen.forget();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

async function show(moved: Moved | null, restore: RestoreRun | null = everythingRestored) {
  cleanup();
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
    asked.push(String(input));
    return Response.json({ ...calmBackups, moved, restore });
  });
  vi.stubGlobal("localStorage", { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => store.set(key, value) });
  await act(async () => {
    render(
      <main tabIndex={-1}>
        <RestoredServer asked={0} {...go} />
      </main>,
    );
  });
}

const panel = () => screen.queryByRole("region", { name: /^Restored from the backup of/ });
const words = () => (panel()?.textContent ?? "").replaceAll("\u00a0", " ");
const without = (failures: Record<string, Partial<Moved["databases"][number]>>, more: Partial<Moved> = {}): Moved => ({
  ...movedServer,
  databases: movedServer.databases.map((one) => ({ ...one, ...failures[one.name] })),
  ...more,
});

it("says from which backup the server came, and what only the owner can do", async () => {
  await show(movedServer);
  expect(words()).toMatch(/^Restored from the backup of today, 13:05 UTC/);
  expect(screen.getAllByRole("listitem")).toHaveLength(8);
  expect(words()).toContain("Users and passwords are the same as on the old server.");
  // Looking at Overview keeps no session alive.
  expect(asked).toEqual(["/api/v1/backups?live=1"]);
  fireEvent.click(screen.getByRole("button", { name: "Domain & Network" }));
  fireEvent.click(screen.getByRole("button", { name: "API keys" }));
  expect(go.onNavigate.mock.calls).toEqual([["domain"], ["api-keys"]]);
  fireEvent.click(screen.getByRole("button", { name: "Settings" }));
  expect(go.onOpenSettings).toHaveBeenLastCalledWith("postgres");
  fireEvent.click(screen.getByRole("button", { name: "Your sign-in" }));
  expect(go.onOpenSettings).toHaveBeenLastCalledWith("account");
  // Where the messages went is in no backup, so the owner has to do it again.
  fireEvent.click(screen.getByRole("button", { name: "alerts" }));
  expect(go.onOpenSettings).toHaveBeenLastCalledWith("alerts");
  // So are the place for the copies and the times of the backups.
  expect(words()).toContain(
    "If the old server sent its backups away, or made them at times that you chose, set that up again under Backup and restore. Until then no copy leaves this server.",
  );
  fireEvent.click(screen.getByRole("button", { name: "Backup and restore" }));
  expect(go.onNavigate).toHaveBeenLastCalledWith("backups");
});

it("names what is lost with the old server before it says to turn that off", async () => {
  await show(movedServer);
  const items = screen.getAllByRole("listitem").map((item) => item.textContent ?? "");
  expect(items[1]).toBe("Copy the files that your applications keep on the old server. What else stays behind");
  expect(items[2]).toMatch(/or turn that server off\.$/);
  fireEvent.click(screen.getByRole("button", { name: "What else stays behind" }));
  expect(go.onSelectArticle).toHaveBeenCalledWith("move-server", headingPlace("What comes along"));
  expect(lookupDoc("move-server")?.headings).toContain("What comes along");
});

it("says to change the password only where it could be read on its way", async () => {
  vi.stubGlobal("location", { ...window.location, protocol: "http:", hostname: "203.0.113.7" });
  await show(movedServer);
  expect(words()).toContain("Then change your password, because this address is not encrypted.");
  vi.stubGlobal("location", { ...window.location, protocol: "https:", hostname: "console.example.com" });
  await show(movedServer);
  expect(words()).not.toContain("change your password");
});

it("stands there from the first moment at the next visit, so that nothing moves down", async () => {
  await show(movedServer);
  cleanup();
  vi.stubGlobal("fetch", () => new Promise(() => {}));
  render(<RestoredServer asked={0} {...go} />);
  expect(panel()).not.toBeNull();
  cleanup();
  // The next owner of this window starts with nothing.
  lastSeen.forget();
  render(<RestoredServer asked={0} {...go} />);
  expect(panel()).toBeNull();
});

it.each<[string, Partial<Moved["databases"][number]>, string, () => void]>([
  ["the logs", { failed: "timed_out" }, "Open the logs", () => expect(go.onNavigate).toHaveBeenCalledWith("logs")],
  ["room on the disk", { failed: "no_space" }, "Make room", () => expect(go.onOpenUpdates).toHaveBeenCalledWith("clean")],
  [
    "the page that installs an extension",
    { failed: "extension_missing", detail: "postgis" },
    "Open Extensions",
    () => expect(go.onNavigate).toHaveBeenCalledExactlyOnceWith("postgres-extensions"),
  ],
])("leads from a reason to %s", async (_what, failure, label, led) => {
  await show(without({ crm: failure }));
  fireEvent.click(screen.getByRole("button", { name: label }));
  led();
});

it("stays away in this browser once it was closed, also when a database is added later", async () => {
  await show(movedServer);
  fireEvent.click(screen.getByRole("button", { name: "Done" }));
  expect(panel()).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole("main"));
  await show({ ...movedServer, files_until: "2026-12-26T18:00:00Z" });
  expect(panel()).toBeNull();
  await show({ ...movedServer, backup_id: "9".repeat(32) });
  expect(panel()).not.toBeNull();
});

it.each<[string, Moved | null]>([
  ["on a server that did not come out of a file", null],
  ["a month later", { ...movedServer, ended_at: "2026-11-20T10:00:00Z" }],
])("shows nothing %s", async (_when, moved) => {
  await show(moved);
  expect(panel()).toBeNull();
});

it.each<[string, RestoreRun]>([
  ["a single database is restored", restored],
  ["adding one of the missing worked", { ...everythingRestored, databases: [{ name: "crm", failed: "", detail: "", new_password: false }] }],
  ["it did not work", { ...everythingRestored, failed: "no_space", databases: [] }],
  ["it runs", { ...everythingRestored, running: true, ended_at: null, databases: [] }],
])("still says all that is missing and new when %s", async (_what, run) => {
  await show(without({ wiki: { failed: "extension_missing", detail: "postgis" }, billing: { new_password: true } }), run);
  expect(words()).toContain("One database did not come back:wiki. It needs the extension postgis.");
  expect(words()).toContain("billing has a new password");
  expect(words()).toContain("The other users and passwords are the same as on the old server.");
  expect(screen.getByRole("button", { name: "Done" })).toBeTruthy();
});

it("names every extension that a database needs", async () => {
  await show(without({ crm: { failed: "extension_missing", detail: "vector", missing_extensions: ["vector", "postgis"] } }));
  expect(words()).toContain("crm. It needs the extensions vector and postgis.");
});

it("names what is missing with the reason, and the command that adds it", async () => {
  await show(without({ crm: { failed: "extension_missing", detail: "postgis" }, wiki: { failed: "rows_differ" }, blog: { failed: "not_started" } }));
  expect(words()).toContain("Some databases did not come back:");
  expect(words()).toContain("crm. It needs the extension postgis.");
  expect(words()).toContain("wiki. The restored tables did not have the rows of the backup.");
  expect(words()).toContain("blog. You left it out.");
  expect(words()).toContain("blog and crm can still come back when nothing is in the way any more. This command works until tomorrow, 14:05 UTC:");
  expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres restore --only=blog --only=crm"))).toBeTruthy();
});

it("says nothing of a hindrance when there is none", async () => {
  await show(without({ blog: { failed: "not_started" }, wiki: { failed: "backup_damaged" } }));
  expect(words()).toContain("blog can still come back. This command works until");
  expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres restore --only=blog"))).toBeTruthy();
});

it("names the language that is missing as the command does", async () => {
  await show(without({ crm: { failed: "not_supported", detail: "de_DE.UTF-8" } }));
  expect(words()).toContain("crm. This server does not have the language de_DE.UTF-8.");
});

it("leads to the page Backup and restore when the opened files are gone", async () => {
  await show(without({ crm: { failed: "extension_missing", detail: "postgis" } }, { files_until: "2026-12-25T14:10:00Z" }));
  expect(words()).toContain("One database did not come back:");
  expect(words()).toContain(
    "crm can still come back when nothing is in the way any more. Upload the backup file under Backup and restore and restore from there.",
  );
  expect(words()).not.toContain("sudo");
  fireEvent.click(screen.getAllByRole("button", { name: "Backup and restore" })[0]);
  expect(go.onNavigate).toHaveBeenCalledWith("backups");
});

it("offers no command for a database that can never come from this file", async () => {
  await show(without({ wiki: { failed: "backup_damaged" }, crm: { failed: "backup_missing" } }));
  expect(words()).toContain("wiki. Its backup is damaged.");
  expect(words()).toContain("crm. The old server could not save it in this backup.");
  expect(words()).not.toContain("can still come back");
});

it("names a database that is only on the old server, without a way that cannot help", async () => {
  await show(without({ wiki: { failed: "outside" } }));
  expect(words()).toContain(
    "One database did not come back:wiki. It was made without Redgres or could not be described, so it is only on the old server and not in the file.",
  );
  expect(words()).not.toContain("can still come back");
});

it.each<[string, Moved["parts"][number], string, string]>([
  [
    "the account that was left out",
    { name: "account", failed: "not_started", detail: "" },
    "The account of the old server did not come along. Its password was not typed, or did not fit.",
    "",
  ],
  [
    "the account when another was made",
    { name: "account", failed: "not_allowed", detail: "bob" },
    "The account of the old server did not come along. The account bob was made on this server meanwhile.",
    "",
  ],
  [
    "the audit log",
    { name: "records", failed: "internal", detail: "" },
    "The audit log of the old server did not come along. The logs say why.",
    "Open the logs",
  ],
])("names %s when it did not come along", async (_what, part, said, way) => {
  await show({ ...movedServer, parts: [part] });
  expect(words()).toContain(said);
  expect(panel()?.className).toContain("restored-partly");
  if (way) {
    fireEvent.click(screen.getByRole("button", { name: way }));
    expect(go.onNavigate).toHaveBeenCalledWith("logs");
  }
});

it.each<[string, string, string, string | undefined]>([
  [
    "hypertables",
    "TABLE _hyper_1_1_chunk in _timescaledb_internal",
    "It has hypertables of TimescaleDB, which come back only by hand. How to do that",
    headingPlace("A database with TimescaleDB"),
  ],
  [
    "something that no project can have",
    "SHELL TYPE box in app",
    "The backup holds something that a project cannot have: shell type box in app. Restore by hand",
    undefined,
  ],
])("leads to the way by hand for a database with %s", async (_what, detail, said, place) => {
  await show(without({ wiki: { failed: "dump_refused", detail } }));
  expect(words()).toContain(`wiki. ${said}`);
  expect(words()).not.toContain("can still come back");
  fireEvent.click(screen.getByRole("button", { name: /How to do that|Restore by hand/ }));
  expect(go.onSelectArticle.mock.calls).toEqual([place ? ["restore-by-hand", place] : ["restore-by-hand"]]);
});

it("names the databases with a new password, and what did not come back in them", async () => {
  await show(without({ blog: { new_password: true } }, { left_out: [{ kind: "EVENT TRIGGER", name: "audit_ddl", database: "notes" }], left_count: 1 }));
  expect(words()).toContain("blog has a new password, which your application needs. Databases shows it.");
  expect(words()).toContain("The other users and passwords are the same as on the old server.");
  expect(words()).toContain("Event trigger audit_ddl in notes did not come back. This needs an administrator of PostgreSQL.");
  fireEvent.click(screen.getByRole("button", { name: "How to add it" }));
  expect(go.onSelectArticle).toHaveBeenCalledWith("restore", headingPlace("What does not come back"));
});

it.each([
  ["shop", "--only=shop"],
  ["my shop", "--only='my shop'"],
  ["it's", "--only='it'\\''s'"],
  ["-x", "--only='-x'"],
  ["$(reboot)", "--only='$(reboot)'"],
  ["zürich", "--only=$'z\\xc3\\xbcrich'"],
  ["a\nb'", "--only=$'a\\x0ab\\x27'"],
])("makes one word of a command out of the name %j", (name, word) => {
  expect(restoreOnly([name])).toBe(`sudo /opt/redgres/current/redgres restore ${word}`);
});
