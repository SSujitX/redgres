import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { backups, backupsNow, calmBackups, copiesToStorage, databaseList, keptCopy, keptDatabase, keptRedis, severalADay } from "../../../e2e/backups-data";
import DatabasesPage from "./DatabasesPage";

const base = "/api/v1/postgres/databases";
const go = { onNavigate: vi.fn(), onOpenUpdates: vi.fn(), onSelectArticle: vi.fn() };
let known: object | null;
let sent: { url: string; body: unknown }[];
let refusal: { message: string; fields?: Record<string, string> } | null;

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(backupsNow), toFake: ["Date"] });
  known = calmBackups;
  sent = [];
  refusal = null;
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (init?.method === "POST" || init?.method === "DELETE") {
      sent.push({ url, body: JSON.parse(String(init.body)) });
      return refusal
        ? Response.json({ error: { code: "forbidden", ...refusal } }, { status: 403 })
        : Response.json({ id: "7".repeat(32) }, { status: url.endsWith("/restore") ? 202 : 200 });
    }
    if (url === "/api/v1/backups") {
      return known ? Response.json(known) : new Response("", { status: 502 });
    }
    if (url === "/api/v1/settings/changes") {
      return Response.json({ switches: [{ name: "postgres_drop", allowed: true, set_by: "console" }] });
    }
    if (url === base) {
      return Response.json({
        databases: [
          ...databaseList,
          { name: "metrics", owner: "ops" },
          { name: keptDatabase.name, owner: "storefront_user" },
          { name: keptCopy.name, owner: "crm_user" },
        ],
        truncated: false,
      });
    }
    if (url.endsWith("/connection")) {
      return Response.json({ saved_credential: { status: "absent" } });
    }
    if (url.includes("/tables")) {
      return Response.json({ tables: [], truncated: false });
    }
    const name = url.slice(base.length + 1);
    return Response.json({ database: { name, owner: `${name}_user`, connection_count: 0, security: { owner_can_login: true, owner_is_superuser: false } } });
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const text = (node: HTMLElement) => (node.textContent ?? "").replaceAll("\u00a0", " ");
async function open(name: string) {
  render(<DatabasesPage csrf="csrf" {...go} />);
  fireEvent.click(await screen.findByRole("button", { name: new RegExp(`^${name}(?!_)`) }));
  return screen.findByRole("region", { name: "Database details" });
}
async function askToDelete(name: string) {
  const details = await open(name);
  fireEvent.click(await within(details).findByRole("button", { name: "Delete database" }));
  const dialog = await screen.findByRole("dialog", { name: "Delete this database?" });
  fireEvent.change(within(dialog).getByLabelText("Confirm database name"), { target: { value: name } });
  fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner pw" } });
  return dialog;
}

it("restores the open database, and leaves the rest to the page of the backups", async () => {
  const details = await open("storefront");
  fireEvent.click(await within(details).findByRole("button", { name: "Restore from a backup" }));
  const dialog = await screen.findByRole("dialog", { name: "Restore from a backup" });
  expect(within(dialog).getByLabelText("What")).toHaveValue("database storefront");
  expect(within(dialog).getByLabelText("From")).toHaveValue(backups[0].id);
  fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner pw" } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Make the copy" }));
  await waitFor(() => expect(go.onNavigate).toHaveBeenCalledExactlyOnceWith("backups"));
  expect(sent[0].body).toMatchObject({ database: "storefront", way: "beside" });
});

it("says where a kept database came from, and offers no backup of it", async () => {
  known = { ...calmBackups, kept: [keptDatabase, keptCopy] };
  const details = await open(keptDatabase.name);
  expect(details).toHaveTextContent("kept from before the restore");
  expect(await within(details).findByRole("button", { name: "Duplicate" })).toBeInTheDocument();
  expect(within(details).queryByRole("button", { name: "Restore from a backup" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "All databases" }));
  const list = await screen.findByRole("list", { name: "Databases" });
  expect(within(list).getByRole("button", { name: new RegExp(`^${keptDatabase.name}`) })).toHaveTextContent("kept from before the restore");
  expect(within(list).getByRole("button", { name: new RegExp(`^${keptCopy.name}`) })).toHaveTextContent("copy from a backup");
  expect(within(list).getByRole("button", { name: /^storefront / })).not.toHaveTextContent(/kept|copy/);
});

it("does not take a database with the name redis for the kept data of Redis", async () => {
  const redis = { ...databaseList[0], name: "redis" };
  databaseList.push(redis);
  try {
    known = { ...calmBackups, kept: [keptRedis], backups: [{ ...backups[0], databases: [{ ...backups[0].databases[0], name: "redis" }] }] };
    const details = await open("redis");
    expect(await within(details).findByRole("button", { name: "Restore from a backup" })).toBeInTheDocument();
    expect(details).not.toHaveTextContent("kept from before the restore");
    expect(details).not.toHaveTextContent("A restore left it behind");
  } finally {
    databaseList.pop();
  }
});

it("brings a deleted database back, and speaks of that only when one can come back", async () => {
  const view = render(<DatabasesPage csrf="csrf" {...go} />);
  fireEvent.click(await screen.findByRole("button", { name: "Deleted one by mistake?" }));
  const dialog = await screen.findByRole("dialog", { name: "Restore from a backup" });
  expect(within(dialog).getByLabelText("What")).toHaveValue("database shop_old");
  expect(within(dialog).getByRole("button", { name: "Bring it back" })).toBeInTheDocument();
  view.unmount();
  known = { ...calmBackups, deleted: [] };
  render(<DatabasesPage csrf="csrf" {...go} />);
  await screen.findByRole("list", { name: "Databases" });
  await waitFor(() => expect(screen.queryByRole("button", { name: "Deleted one by mistake?" })).toBeNull());
});

it("does not speak of backups when it knows nothing about them", async () => {
  known = null;
  const details = await open("storefront");
  expect(await within(details).findByRole("button", { name: "Duplicate" })).toBeInTheDocument();
  expect(within(details).queryByRole("button", { name: "Restore from a backup" })).toBeNull();
  expect(details).toHaveTextContent("Needs a backup from the last 24 hours");
  expect(details).not.toHaveTextContent("For 30");
  expect(screen.queryByRole("alert")).toBeNull();
});

const notDownloaded = {
  message: "Off-host copy is incomplete. Download the newest backup on the page Backup and restore, and then confirm that you have the file.",
  fields: { reason: "not_downloaded", backup_id: backups[0].id },
};
const confirmFile = {
  message: "Off-host copy is incomplete. The newest backup was downloaded. Confirm that you have the file.",
  fields: { reason: "confirm_file", backup_id: backups[0].id },
};
const remove = (dialog: HTMLElement) => fireEvent.click(within(dialog).getByRole("button", { name: "Delete database" }));

it("takes the word of the owner for the file of the newest backup, also after midnight", async () => {
  known = { ...calmBackups, downloaded: { backup_id: backups[0].id, at: "2026-12-24T23:58:00Z" } };
  const dialog = await askToDelete("storefront");
  const have = await within(dialog).findByRole("checkbox");
  expect(text(have.closest("label") as HTMLElement)).toBe("I have the file from today, 02:41 UTC");
  expect(have).not.toBeChecked();
  fireEvent.click(have);
  remove(dialog);
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0].body).toMatchObject({ have_file: true });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("asks for that word when the server knows of a download that this page has missed", async () => {
  const dialog = await askToDelete("storefront");
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  refusal = confirmFile;
  remove(dialog);
  expect(await within(dialog).findByRole("alert")).toHaveTextContent(/^The last backup was downloaded\. Say below that you have its file\.$/);
  expect(sent[0].body).not.toHaveProperty("have_file");
  refusal = null;
  fireEvent.click(within(dialog).getByRole("checkbox", { name: /^I have the file from today/ }));
  remove(dialog);
  await waitFor(() => expect(sent).toHaveLength(2));
  expect(sent[1].body).toMatchObject({ have_file: true });
});

it("leads to the backups when the file has to be downloaded first, and takes no old word for a new backup", async () => {
  known = { ...calmBackups, downloaded: { backup_id: backups[0].id, at: "2026-12-25T09:00:00Z" } };
  const dialog = await askToDelete("storefront");
  fireEvent.click(await within(dialog).findByRole("checkbox"));
  // Another backup was made meanwhile, and nobody has downloaded it.
  known = {
    ...calmBackups,
    backups: [{ ...backups[0], id: "b".repeat(32), made_at: "2026-12-25T14:00:00Z" }, ...backups],
    drop_backup_id: "b".repeat(32),
    downloaded: { backup_id: backups[0].id, at: "2026-12-25T09:00:00Z" },
  };
  refusal = notDownloaded;
  remove(dialog);
  expect(await within(dialog).findByRole("alert")).toHaveTextContent("The last tested backup has not left this server yet. Download it first.");
  await waitFor(() => expect(within(dialog).queryByRole("checkbox")).toBeNull());
  fireEvent.click(within(dialog).getByRole("button", { name: "Backup and restore" }));
  expect(go.onNavigate).toHaveBeenCalledExactlyOnceWith("backups");
});

it.each<[string, object, string]>([
  [
    "it is the newest",
    { copies: { ...copiesToStorage, last: null, good: null } },
    "The last tested backup has not left this server yet. Download it, or send it away with Copy now.",
  ],
  [
    "the helper of the copies is missing",
    { copies: { ...copiesToStorage, available: false } },
    "The last tested backup has not left this server yet. Download it first.",
  ],
  // The tested one can be at the other place already, but Copy now sends the one of 14:06.
  [
    "a newer one was not tested",
    { copies: copiesToStorage, backups: severalADay },
    "A newer backup was made after the last tested one. Download the last tested one first.",
  ],
])("names Copy now only when that sends the backup that is asked for: %s", async (_, more, words) => {
  known = { ...calmBackups, ...more };
  refusal = notDownloaded;
  const dialog = await askToDelete("storefront");
  await waitFor(() => expect(dialog).toHaveTextContent("For 30 days"));
  remove(dialog);
  expect(await within(dialog).findByRole("alert")).toHaveTextContent(new RegExp(`^${words.replaceAll(".", "\\.")} Backup and restore$`));
});

it("knows on the first day after an upgrade that the last backup can neither be downloaded nor bring it back", async () => {
  known = { ...calmBackups, backups: [backups[6]], deleted: [], downloaded: null };
  refusal = { message: "Off-host copy is incomplete. The newest backup cannot be downloaded.", fields: { reason: "no_download", backup_id: backups[6].id } };
  const dialog = await askToDelete("storefront");
  await waitFor(() => expect(dialog).toHaveTextContent("The last backup cannot bring it back, as none from before 1.4.0 can. Make a new one first."));
  expect(dialog).not.toHaveTextContent("For 30");
  expect(screen.getByRole("region", { name: "Database details" })).not.toHaveTextContent("For 30");
  remove(dialog);
  expect(await within(dialog).findByRole("alert")).toHaveTextContent("The last backup cannot be downloaded. Make a new one first. Backup and restore");
});

const withMetrics = [{ ...backups[0], outside: [{ kind: "database", name: "metrics" }] }, ...backups.slice(1)];

it("does not send the owner in a circle for a database that no download holds", async () => {
  known = { ...calmBackups, backups: withMetrics, downloaded: { backup_id: backups[0].id, at: "2026-12-25T09:00:00Z" } };
  refusal = notDownloaded;
  const dialog = await askToDelete("metrics");
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  remove(dialog);
  expect(await within(dialog).findByRole("alert")).toHaveTextContent(
    /^The last backup is from before Redgres managed this database, so no download has it\. Make a new one first\. Backup and restore$/,
  );
});

it.each([
  [
    "no_room",
    "The last backup has this database, but there was not enough room to test whether it can be restored. Make room, and then make a new backup. Backup and restore",
  ],
  ["once_a_day", "The last backup has this database, but was not tested. Make one with Back up now, which is always tested. Backup and restore"],
  ["turned_off", "The restore test of backups is turned off on this server. Without it Redgres deletes no database. Backup and restore"],
])("does not say that a backup failed its test when nobody tested it: %s", async (why, words) => {
  refusal = { message: "Restore evidence is missing or stale.", fields: { reason: "not_tested", why } };
  const dialog = await askToDelete("storefront");
  remove(dialog);
  expect(await within(dialog).findByRole("alert")).toHaveTextContent(words);
});

it("says why a refusal without a reason of its own forbids it", async () => {
  refusal = { message: "Backup is older than 24 hours." };
  const dialog = await askToDelete("storefront");
  remove(dialog);
  expect(await within(dialog).findByRole("alert")).toHaveTextContent("The last backup is older than 24 hours. Make a new one first. Backup and restore");
});

it.each<[string, object[], string]>([
  [
    "Redgres did not manage it then",
    withMetrics,
    "This backup is from before Redgres managed this database, so Redgres cannot restore it. Choose a newer one, or make one.",
  ],
  [
    "it could not be saved",
    [{ ...backups[0], missing: [{ name: "metrics", reason: "no_connections" }] }],
    "There is no backup of this database. It accepts no connections. Open the logs",
  ],
  ["it is new", backups, "There is no backup of this database yet. The next one runs tomorrow, 02:30 UTC."],
])("says why a database cannot be restored when %s", async (_, list, words) => {
  known = { ...calmBackups, backups: list };
  const details = await open("metrics");
  fireEvent.click(await within(details).findByRole("button", { name: "Restore from a backup" }));
  const dialog = await screen.findByRole("dialog", { name: "Restore from a backup" });
  expect(text(within(dialog).getByText(new RegExp(words.slice(0, 30))))).toBe(words);
  expect(within(dialog).queryByLabelText("Your Redgres password")).toBeNull();
});

it("restores nothing while PostgreSQL does not answer", async () => {
  known = { ...calmBackups, postgres: null, room: null };
  const details = await open("storefront");
  fireEvent.click(await within(details).findByRole("button", { name: "Restore from a backup" }));
  expect(await screen.findByRole("dialog", { name: "Restore from a backup" })).toHaveTextContent(
    "PostgreSQL does not answer, so no database can be restored right now.",
  );
});

it("leads to the page of the backups for what a restore left behind, in place of a button that is refused", async () => {
  known = { ...calmBackups, kept: [keptDatabase] };
  const details = await open(keptDatabase.name);
  await within(details).findByText("It is deleted on the page Backup and restore, under Kept from a restore.", { exact: false });
  expect(within(details).queryByRole("button", { name: "Delete database" })).toBeNull();
  fireEvent.click(within(details).getByRole("button", { name: "Open Backup and restore" }));
  expect(go.onNavigate).toHaveBeenCalledExactlyOnceWith("backups");
});
