import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { backups, backupsNow, calmBackups, copiesToServer, copiesToStorage, hostKey, noCopies, publicKey, sentLastNight } from "../../../e2e/backups-data";
import type { Copies } from "../../api/copies";
import BackupsPage from "./BackupsPage";

type Sent = { method: string; path: string; body: Record<string, unknown> };
let body: Record<string, unknown>;
let sent: Sent[];
let asked: number;
let offHost: Record<string, unknown>;
let answers: Record<string, (sent: Sent) => Response>;
const go = { onNavigate: vi.fn(), onOpenUpdates: vi.fn(), onSelectArticle: vi.fn(), onSelectDatabase: vi.fn() };
const filePassword = "a long password for the copies";
const ownerPassword = "owner password 1";

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(backupsNow), shouldAdvanceTime: false });
  body = structuredClone(calmBackups);
  sent = [];
  asked = 0;
  offHost = {};
  answers = {
    "PUT /copies": () => Response.json({ copies: { ...copiesToStorage, last: null, good: null } }),
    "POST /copies/test": () => Response.json({ ok: true }),
    "POST /copies/key": () => Response.json({ key: publicKey }),
    "POST /copies/send": () => Response.json({ ok: true }, { status: 202 }),
    "POST /copies/off": () => Response.json({ copies: noCopies }),
  };
  vi.stubGlobal("location", { ...window.location, protocol: "https:", hostname: "console.example.com" });
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.endsWith("/api/v1/backup")) {
      return Response.json({ configured: true, off_host: offHost });
    }
    if (url.includes("/api/v1/audit")) {
      return Response.json({ events: [] });
    }
    const path = url.split("/api/v1/backups")[1];
    if (init?.method && init.method !== "GET") {
      const one = { method: init.method, path, body: JSON.parse(String(init.body)) };
      sent.push(one);
      return answers[`${one.method} ${path}`](one);
    }
    asked += 1;
    return Response.json(body);
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const settle = (time = 0) => act(() => vi.advanceTimersByTimeAsync(time));
async function open(copies: Partial<Copies> | null = null) {
  if (copies) {
    body.copies = { ...copiesToStorage, ...copies };
  }
  render(<BackupsPage csrf="csrf" {...go} />);
  await settle();
  await settle();
}
const plain = (node: HTMLElement) => (node.textContent ?? "").replaceAll("\u00a0", " ");
const card = () => screen.getByRole("region", { name: "Copies away from this server" });
const inCard = () => plain(card());
const press = async (name: string) => {
  fireEvent.click(within(card()).getByRole("button", { name }));
  await settle();
};
const dialog = () => screen.getByRole("dialog");
const button = (name: string) => within(dialog()).getByRole("button", { name });
const type = (label: string, value: string) => fireEvent.change(within(dialog()).getByLabelText(label), { target: { value } });
const tick = (name: string) => fireEvent.click(within(dialog()).getByRole("checkbox", { name }));
const choose = (name: string) => fireEvent.click(within(dialog()).getByRole("radio", { name }));
async function confirm(name: string) {
  fireEvent.click(button(name));
  await settle();
}
const refuses =
  (fields: Record<string, string>, code = "conflict", status = 409) =>
  () =>
    Response.json({ error: { code, message: "No.", fields } }, { status });
const last = (path: string) => sent.filter((one) => one.path === path).at(-1)?.body;

function typeStorage() {
  type("Address", "s3.eu-central-1.amazonaws.com");
  type("Bucket", "shop-backups");
  type("Region", "eu-central-1");
  type("Access key ID", "AKIDEXAMPLE");
  type("Secret access key", "the secret half");
}

/* --------------------------------------------------------------- The card */

it("says what it can do, and that is all", async () => {
  await open();
  expect(inCard()).toContain("Redgres can send every backup to a storage with S3 or to a server with SFTP");
  expect(
    within(card())
      .getAllByRole("button")
      .map((one) => one.textContent),
  ).toEqual(["Set up"]);
});

it("shows where the copies go, how the last one went, and asks no more than usual", async () => {
  await open({});
  expect(inCard()).toContain("Last copy: today, 02:45 UTC, 1.2 GB.");
  expect(inCard()).toContain("Placeshop-backups at s3.eu-central-1.amazonaws.com, folder db1");
  expect(inCard()).toContain("Kept thereThe newest of each of the last 30 days with a copy");
  const fact = screen.getByText("Copy outside this server", { selector: "dt" }).parentElement as HTMLElement;
  expect(plain(fact)).toBe("Copy outside this serverCopied 11 hours agoBy Redgres, to s3.eu-central-1.amazonaws.com");
  await settle(60_000);
  expect(asked).toBe(1);
});

it("says why the last one did not work, when it is tried again, and which one is good", async () => {
  const failed = { ...sentLastNight, backup_id: "f".repeat(32), ended_at: "2026-12-25T14:06:00Z", failed: "key_refused", again: "2026-12-25T14:36:00Z" };
  await open({ last: failed, not_deleted: "delete_refused" });
  expect(inCard()).toContain("The last copy did not work. The storage does not accept this key. Look at both halves of it. The next try is today, 14:36 UTC.");
  expect(inCard()).toContain("Old copies could not be deleted there. The key works, but it may not delete there.");
  expect(inCard()).toContain("Last complete copy: today, 02:45 UTC, 1.2 GB.");
  const fact = screen.getByText("Copy outside this server", { selector: "dt" }).parentElement as HTMLElement;
  expect(plain(fact)).toContain("The one after it did not work.");
  // The page is there when the next try begins.
  body.copies = { ...copiesToStorage, last: { ...failed, running: true, ended_at: null, failed: "", again: null } };
  await settle(25 * 60_000 + 2_000);
  expect(inCard()).toContain("is on its way");
});

it("follows a copy to its end, and sees the one that comes after a backup", async () => {
  body.copies = { ...copiesToStorage, last: { ...sentLastNight, running: true, ended_at: null, sent: 640 * 1024 ** 2 } };
  await open();
  expect(within(card()).getByRole("progressbar", { name: "Sent" })).toHaveAttribute("aria-valuetext", expect.stringMatching(/^640\sMB of 1\.2\sGB$/));
  expect(within(card()).getByRole("button", { name: "Copy now" })).toHaveAttribute("aria-disabled", "true");
  body.copies = copiesToStorage;
  await settle(2_000);
  expect(within(card()).queryByRole("progressbar")).toBeNull();
  await settle(1_000); // it looks once more when something has ended
  const before = asked;
  await settle(60_000);
  expect(asked).toBe(before);
});

it("looks out for the copy of a backup that has just ended", async () => {
  body.backup = { ...(body.backup as object), backup_id: "e".repeat(32), started_at: "2026-12-25T14:05:00Z", ended_at: "2026-12-25T14:10:55Z" };
  await open({});
  await settle(10_000);
  expect(asked).toBe(2);
  await settle(120_000);
  const before = asked;
  await settle(120_000);
  expect(asked).toBe(before);
});

it.each([
  ["the first one goes also when it was made by hand", null, true],
  ["a later one by hand stays here", sentLastNight, false],
])("%s", async (_, last, goes) => {
  body.backup = { ...(body.backup as object), by: "owner", backup_id: "e".repeat(32), started_at: "2026-12-25T14:05:00Z", ended_at: "2026-12-25T14:10:55Z" };
  await open({ after_own: false, last, good: last });
  const before = asked;
  await settle(10_000);
  expect(asked > before).toBe(goes);
});

it("sends the newest one now, or says why not", async () => {
  await open({ last: null, good: null });
  await press("Copy now");
  expect(sent.at(-1)).toEqual({ method: "POST", path: "/copies/send", body: {} });
  expect(inCard()).toContain("The backup from today, 02:41 UTC, is on its way: 0 B of 1.2 GB.");
  body.copies = copiesToStorage;
  await settle(2_000);
  answers["POST /copies/send"] = refuses({ reason: "there" });
  await press("Copy now");
  expect(inCard()).toContain("The newest backup is there already.");
});

it("names the command when the helper is missing", async () => {
  await open({ available: false });
  expect(inCard()).toContain("The helper that sends the copies is missing, so none leaves this server.");
  expect(inCard()).toContain("sudo bash -s -- --repair");
  expect(within(card()).queryByRole("button", { name: /Copy now|Turn off|Change/ })).toBeNull();
});

/* ---------------------------------------------------------- The first copy */

it("tests a storage first, and then locks the copies", async () => {
  await open();
  await press("Set up");
  expect(button("Test")).toBeDisabled();
  typeStorage();
  await confirm("Test");
  expect(last("/copies/test")).toEqual({
    place: {
      kind: "s3",
      address: "s3.eu-central-1.amazonaws.com",
      folder: "",
      region: "eu-central-1",
      bucket: "shop-backups",
      user: "",
      sign_in: "key",
      host_key: "",
      key_id: "AKIDEXAMPLE",
      secret: "the secret half",
    },
    file_password: "",
    keep_days: 30,
    after_own: false,
  });
  expect(plain(dialog())).toContain("The test worked: Redgres can write, read and delete at shop-backups at s3.eu-central-1.amazonaws.com.");

  type("Password for the copies", filePassword);
  type("The same once more", "a different one");
  expect(dialog()).toHaveTextContent("The two are not the same.");
  type("The same once more", filePassword);
  type("Your Redgres password", ownerPassword);
  // Nobody turns this on without a word about the password.
  expect(button("Turn on")).toBeDisabled();
  tick("I have saved it somewhere else");
  type("Keep copies there for", "90");
  tick("Also send the backups that I make by hand");
  await confirm("Turn on");
  expect(last("/copies")).toMatchObject({ file_password: filePassword, keep_days: 90, after_own: true, owner_password: ownerPassword });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(inCard()).toContain("The backup from today, 02:41 UTC, is on its way");
  expect(document.body).not.toHaveTextContent(filePassword);
});

it.each([
  ["clock", "The clock of your server is wrong"],
  ["bucket_missing", "There is no bucket with this name."],
  ["address_refused", "/etc/redgres/copies/allowed-addresses"],
])("says in words what is wrong with a place: %s", async (place, words) => {
  await open();
  await press("Set up");
  typeStorage();
  answers["POST /copies/test"] = refuses({ place });
  await confirm("Test");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent(words);
  // What was typed is still there.
  expect(within(dialog()).getByLabelText("Bucket")).toHaveValue("shop-backups");
});

it("marks the field that cannot be right", async () => {
  await open();
  await press("Set up");
  typeStorage();
  answers["POST /copies/test"] = refuses({ bucket: "invalid" }, "validation_error", 400);
  await confirm("Test");
  expect(within(dialog()).getByLabelText("Bucket")).toHaveAccessibleDescription("No bucket can have this name.");
  type("Bucket", "shop");
  expect(within(dialog()).getByLabelText("Bucket")).toBeValid();
  expect(dialog()).not.toHaveTextContent("No bucket can have this name.");
});

it("goes on with a key that may not delete, and then deletes nothing", async () => {
  await open();
  await press("Set up");
  typeStorage();
  answers["POST /copies/test"] = ({ body: { keep_days: days } }) => (days === 0 ? Response.json({ ok: true }) : refuses({ place: "delete_refused" })());
  await confirm("Test");
  expect(plain(dialog())).toContain("It may not delete there, so every copy stays.");
  expect(within(dialog()).getByLabelText("Keep copies there for")).toHaveValue("0");
  // With 0 days the server minds nothing, so the second test may not begin with that.
  await confirm("Change the place");
  await confirm("Test");
  expect(plain(dialog())).toContain("Redgres can write and read at");
  expect(sent.filter(({ path }) => path === "/copies/test").map((one) => one.body.keep_days)).toEqual([30, 0, 30, 0]);
  // Another key may do it, and the choice for the one before is over.
  await confirm("Change the place");
  answers["POST /copies/test"] = () => Response.json({ ok: true });
  await confirm("Test");
  expect(plain(dialog())).toContain("Redgres can write, read and delete at");
  expect(within(dialog()).getByLabelText("Keep copies there for")).toHaveValue("30");
  expect(dialog()).toHaveTextContent("Days without a copy do not count.");
});

it("says before the first copy which databases are not in it", async () => {
  body.backups = (body.backups as { outside: unknown[] }[]).map((one, index) =>
    index === 0 ? { ...one, outside: [{ kind: "database", name: "legacy_shop" }] } : one,
  );
  await open();
  const note = () => document.querySelector(".backup-outside");
  expect(note()).toHaveTextContent("A download is without it");
  await press("Set up");
  expect(dialog()).toHaveTextContent("legacy_shop was made by hand. The copies are without it, so it does not come to a new server.");
  await confirm("Cancel");
  body.copies = copiesToStorage;
  cleanup();
  await open();
  expect(note()).toHaveTextContent("legacy_shop was made by hand. A download and a copy away from this server are without it");
});

it("shows the key for a server with SFTP, and sends nothing before the owner knows the server", async () => {
  await open();
  await press("Set up");
  choose("Server with SFTP");
  await settle();
  expect(dialog()).toHaveTextContent(publicKey);
  type("Address", "backup.example.com:23");
  type("User", "copies");
  answers["POST /copies/test"] = ({ body: { place } }) =>
    (place as { host_key: string }).host_key === hostKey.line
      ? Response.json({ ok: true })
      : refuses({ place: "host_key_new", host_key: hostKey.line, fingerprint: hostKey.fingerprint })();
  await confirm("Test");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("The other server answers. Look first whether it is the right one.");
  expect(dialog()).toHaveTextContent(hostKey.fingerprint);
  expect(button("Test")).toBeDisabled();
  expect(within(dialog()).getByLabelText("I compared it, and this is my server")).toHaveFocus();
  tick("I compared it, and this is my server");
  // Another address is another server.
  type("Address", "backup.example.com");
  expect(dialog()).not.toHaveTextContent(hostKey.fingerprint);
  await confirm("Test");
  tick("I compared it, and this is my server");
  await confirm("Test");
  expect(last("/copies/test")).toMatchObject({
    place: { kind: "sftp", address: "backup.example.com", user: "copies", sign_in: "key", host_key: hostKey.line, secret: "" },
  });
  expect(button("Turn on")).toBeInTheDocument();
});

it("types no secret over a connection that others can read", async () => {
  vi.stubGlobal("location", { ...window.location, protocol: "http:", hostname: "203.0.113.7" });
  await open();
  await press("Set up");
  expect(dialog()).toHaveTextContent("This connection is not encrypted");
  expect(within(dialog()).queryByRole("textbox")).toBeNull();
  expect(within(dialog()).queryByRole("button", { name: "Test" })).toBeNull();
});

/* ------------------------------------------------------------- A change */

it("keeps the key as long as the place is the same", async () => {
  await open({});
  await press("Change the place");
  type("Folder in the bucket", "db2");
  type("Your Redgres password", ownerPassword);
  expect(button("Save")).toBeEnabled();
  // The key must not go to a place that nobody typed it for.
  type("Address", "s3.example.com");
  expect(button("Save")).toBeDisabled();
  expect(within(dialog()).getByLabelText("Access key ID")).toHaveAccessibleDescription("This is another place, so enter both halves of the key once more.");
  type("Address", "S3.eu-central-1.amazonaws.com ");
  answers["PUT /copies"] = () => Response.json({ copies: copiesToStorage });
  await confirm("Save");
  expect(last("/copies")).toMatchObject({ place: { folder: "db2", key_id: "", secret: "" }, file_password: "", keep_days: 30, after_own: false });
  expect(inCard()).toContain("Last copy: today, 02:45 UTC");
});

it("warns when a server shows another key than before", async () => {
  await open(copiesToServer);
  await press("Change the place");
  await settle();
  answers["PUT /copies"] = refuses({ place: "host_key_changed", host_key: "ssh-ed25519 AAAAother", fingerprint: "SHA256:other" });
  type("Your Redgres password", ownerPassword);
  await confirm("Save");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("The other server shows another key than the one that you accepted.");
  expect(dialog()).toHaveTextContent("The key that it shows now: SHA256:other");
  type("Your Redgres password", ownerPassword);
  expect(button("Save")).toBeDisabled();
  expect(dialog()).toHaveTextContent("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub");
});

it("says that a password has to be typed again for a server with another key", async () => {
  await open({ ...copiesToServer, place: { ...copiesToServer.place!, sign_in: "password" } });
  await press("Change the place");
  expect(within(dialog()).getByLabelText("Password of that user")).toHaveAccessibleDescription("Leave it empty to keep the one from before.");
  answers["PUT /copies"] = refuses({ place: "host_key_changed", host_key: "ssh-ed25519 AAAAother", fingerprint: "SHA256:other" });
  type("Your Redgres password", ownerPassword);
  await confirm("Save");
  tick("I compared it, and this is my server");
  type("Your Redgres password", ownerPassword);
  expect(button("Save")).toBeDisabled();
  expect(within(dialog()).getByLabelText("Password of that user")).toHaveAccessibleDescription(
    "This is another place or another key, so type the password once more.",
  );
  type("Password of that user", "the password of before");
  expect(button("Save")).toBeEnabled();
});

it("changes how long they stay without the password of the copies, and a new one only with the warning", async () => {
  await open({});
  await press("Change how they are kept");
  type("Keep copies there for", "0");
  type("Your Redgres password", ownerPassword);
  expect(button("Save")).toBeEnabled();
  type("New password for the copies", filePassword);
  expect(button("Save")).toBeDisabled();
  type("The same once more", filePassword);
  tick("I have saved it somewhere else");
  answers["PUT /copies"] = () => Response.json({ copies: { ...copiesToStorage, keep_days: 0 } });
  await confirm("Save");
  expect(last("/copies")).toMatchObject({ file_password: filePassword, keep_days: 0, place: { bucket: "shop-backups", secret: "" } });
  expect(inCard()).toContain("is on its way");
});

it("says how the helper learns the password that the console already has", async () => {
  offHost = { configured: true, completed: true, copied_at: "2026-12-25T02:45:00Z", last_good_at: "2026-12-25T02:45:00Z", command_at: null };
  await open({});
  await press("Turn off");
  answers["POST /copies/off"] = refuses({ password: "older" }, "reauth_required", 403);
  type("Your Redgres password", ownerPassword);
  await confirm("Turn off");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("sudo /opt/redgres/current/redgres backup copies password");
  answers["POST /copies/off"] = () => Response.json({ copies: noCopies });
  type("Your Redgres password", ownerPassword);
  await confirm("Turn off");
  expect(last("/copies/off")).toEqual({ owner_password: ownerPassword });
  // Nobody has a command of his own here, whatever the server knows of the last copy.
  expect(document.body).not.toHaveTextContent("By your own command");
  expect(within(card()).getByRole("button", { name: "Set up" })).toBeInTheDocument();
});

it("has no copies where the server knows nothing of them", async () => {
  body.copies = null;
  await open();
  expect(screen.queryByRole("region", { name: "Copies away from this server" })).toBeNull();
  expect(backups.length).toBeGreaterThan(0);
});
