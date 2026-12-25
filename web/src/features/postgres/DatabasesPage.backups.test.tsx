import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { backups, backupsNow, calmBackups, databaseList, keptCopy, keptDatabase } from "../../../e2e/backups-data";
import DatabasesPage from "./DatabasesPage";

const base = "/api/v1/postgres/databases";
const go = { onNavigate: vi.fn(), onOpenUpdates: vi.fn(), onSelectArticle: vi.fn() };
let known: object | null;
let sent: { url: string; body: unknown }[];
let refusal: string;

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(backupsNow), toFake: ["Date"] });
  known = calmBackups;
  sent = [];
  refusal = "";
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (init?.method === "POST" || init?.method === "DELETE") {
      sent.push({ url, body: JSON.parse(String(init.body)) });
      return refusal
        ? Response.json({ error: { code: "conflict", message: refusal } }, { status: 409 })
        : Response.json({ id: "7".repeat(32) }, { status: url.endsWith("/restore") ? 202 : 200 });
    }
    if (url === "/api/v1/backups") {
      return known ? Response.json(known) : new Response("", { status: 502 });
    }
    if (url === "/api/v1/settings/changes") {
      return Response.json({ switches: [{ name: "postgres_drop", allowed: true, set_by: "console" }] });
    }
    if (url === base) {
      return Response.json({ databases: [...databaseList, { name: keptDatabase.name, owner: "storefront_user" }, { name: keptCopy.name, owner: "crm_user" }], truncated: false });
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
  expect(screen.queryByRole("alert")).toBeNull();
});

it("takes the word of the owner for a file from today", async () => {
  known = { ...calmBackups, downloaded: { backup_id: backups[0].id, at: "2026-12-25T14:05:00Z" } };
  refusal = "Off-host copy is incomplete.";
  const dialog = await askToDelete("storefront");
  const have = await within(dialog).findByRole("checkbox");
  expect(text(have.closest("label") as HTMLElement)).toMatch(/^I have the file from today, \d\d:\d\d UTC$/);
  fireEvent.click(within(dialog).getByRole("button", { name: "Delete database" }));
  expect(await within(dialog).findByRole("alert")).toHaveTextContent("The last backup has not left this server yet. Say below that you have its file.");
  expect(sent[0].body).not.toHaveProperty("have_file");
  refusal = "";
  fireEvent.click(have);
  fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner pw" } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Delete database" }));
  await waitFor(() => expect(sent).toHaveLength(2));
  expect(sent[1].body).toMatchObject({ have_file: true });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("does not offer that for a file from another day, and leads to the backups when they are the reason", async () => {
  refusal = "Off-host copy is incomplete.";
  const dialog = await askToDelete("storefront");
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  fireEvent.click(within(dialog).getByRole("button", { name: "Delete database" }));
  expect(await within(dialog).findByRole("alert")).toHaveTextContent("The last backup has not left this server yet. Download it first.");
  fireEvent.click(within(dialog).getByRole("button", { name: "Backups" }));
  expect(go.onNavigate).toHaveBeenCalledExactlyOnceWith("backups");
});
