import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  backup,
  backupRun,
  backups,
  backupsNow,
  calmBackups,
  databaseList,
  everyDay,
  everySixHours,
  everythingRestored,
  keptCopy,
  keptDatabase,
  keptRedis,
  nightRun,
  noBackups,
  restored,
  restoreRun,
  severalADay,
} from "../../../e2e/backups-data";
import { lookupDoc } from "../docs/catalog";
import { headingPlace } from "../docs/places";
import BackupsPage from "./BackupsPage";
import RestoreDialog from "./RestoreDialog";
import { fileSender } from "./fileSender";
import { fileTaker } from "./fileTaker";

type Sent = { method: string; path: string; body: Record<string, unknown> | null; csrf: string | null };
let body: Record<string, unknown>;
let away: boolean;
let answer: (sent: Sent) => Response;
let sent: Sent[];
let asked: string[];
let offHost: object;
let audit: { id: number; action: string; outcome: string; target?: string; request_id?: string }[] | null;
let connection: { protocol: string; hostname: string };
const id = "7".repeat(32);
const go = { onNavigate: vi.fn(), onOpenUpdates: vi.fn(), onSelectArticle: vi.fn(), onSelectDatabase: vi.fn() };
const ago = (minutes: number) => new Date(Date.parse(backupsNow) - minutes * 60_000).toISOString();

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(backupsNow), shouldAdvanceTime: false });
  body = structuredClone(calmBackups);
  away = false;
  sent = [];
  asked = [];
  offHost = {};
  audit = [{ id: 7, action: "owner.login", outcome: "success" }];
  connection = { protocol: "https:", hostname: "console.example.com" };
  answer = () => Response.json({ id }, { status: 202 });
  vi.stubGlobal("location", { ...window.location, ...connection });
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (away) {
      throw new TypeError("Failed to fetch");
    }
    if (url.includes("/api/v1/audit")) {
      asked.push(url.split("/api/v1/")[1]);
      return audit ? Response.json({ events: audit }) : new Response("", { status: 502 });
    }
    if (url.endsWith("/api/v1/backup")) {
      return Response.json({ configured: true, off_host: offHost });
    }
    if (url.endsWith("/api/v1/postgres/databases")) {
      return Response.json({ databases: databaseList, truncated: false });
    }
    const path = url.split("/api/v1/backups")[1];
    if (init?.method && init.method !== "GET") {
      const one = {
        method: init.method,
        path,
        body: typeof init.body === "string" ? JSON.parse(init.body) : null,
        csrf: new Headers(init.headers).get("X-CSRF-Token"),
      };
      sent.push(one);
      return answer(one);
    }
    asked.push(`backups${path}`);
    return Response.json(body);
  });
});
afterEach(() => {
  act(() => {
    fileSender.forget();
    fileTaker.forget();
  });
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  vi.restoreAllMocks();
});

const settle = (time = 0) => act(() => vi.advanceTimersByTimeAsync(time));
async function open() {
  const view = render(<BackupsPage csrf="csrf" {...go} />);
  await settle();
  await settle();
  return view;
}
/** A time and its UTC never part, and the tests are easier to read without that. */
const named = (name: string | RegExp) => (typeof name === "string" ? (value: string) => value.replaceAll("\u00a0", " ") === name : name);
const button = (name: string | RegExp) => screen.getByRole("button", { name: named(name) });
const press = (name: string | RegExp) => fireEvent.click(button(name));
const dialog = () => screen.getByRole("dialog");
const text = (node: HTMLElement) => (node.textContent ?? "").replaceAll("\u00a0", " ");
const type = (label: string | RegExp, value: string) => fireEvent.change(within(dialog()).getByLabelText(label), { target: { value } });
const choose = (label: string, value: string) => fireEvent.change(within(dialog()).getByLabelText(label), { target: { value } });
async function confirm(name: string) {
  fireEvent.click(within(dialog()).getByRole("button", { name }));
  await settle();
}
const refusal =
  (error: object, status = 409) =>
  () =>
    Response.json({ error }, { status });
const plainText = (value: string) => value.replaceAll("\u00a0", " ");
const fact = (name: string) => text(screen.getByText(name, { selector: "dt" }).parentElement as HTMLElement);

/* ---------------------------------------------------------- What it shows */

it("leads to the articles that have the way on, at headings that are there", async () => {
  body = { ...calmBackups, restore: { ...restored, way: "beside", name: "storefront_from_20261225", kept_name: "storefront_from_20261225" } };
  await open();
  press("How it works");
  expect(go.onSelectArticle).toHaveBeenLastCalledWith("move-server");
  expect(lookupDoc("move-server")).toBeDefined();
  press("How to take them back");
  const heading = "Take back only some rows";
  expect(go.onSelectArticle).toHaveBeenLastCalledWith("restore", headingPlace(heading));
  expect(lookupDoc("restore")?.headings).toContain(heading);
});

it("answers the four questions, and lists every backup with what can be done", async () => {
  await open();
  expect(fact("Last backup")).toBe("Last backupToday, 02:41 UTC12 databases and Redis, 1.2 GB");
  expect(fact("Restore test")).toContain("Passed");
  expect(fact("Copy outside this server")).toBe("Copy outside this serverDownloaded 9 days agoDownload the newest");
  expect(fact("Automatic backups")).toBe("Automatic backupsEvery day at 02:30Next: tomorrow, 02:30 UTC. Change");
  const rows = within(screen.getByRole("list", { name: "Backups on this server" })).getAllByRole("listitem");
  expect(rows).toHaveLength(7);
  expect(text(rows[2])).toContain("Failed for 1 database");
  // One from a file is here already, and one from before 1.4.0 has no file.
  expect(within(rows[5]).queryByRole("button", { name: /Download/ })).toBeNull();
  expect(within(rows[6]).queryByRole("button", { name: /Download/ })).toBeNull();
  expect(text(rows[6])).toContain("Made before 1.4.0, single databases only");
  expect(screen.getByText(/7 backups take/)).toHaveTextContent(
    "7 backups take 8.4 GB, and 71 GB are free. Those of the last 2 days all stay, and then one for each of the last 7 days with a backup. When there is no room for a new one, the oldest of these 2 days go first, but never the last good one. The last one of a deleted database stays for 30 days. The newest that passed its test cannot be deleted.",
  );
  expect(screen.getByText("Not in a backup: files that your applications keep on this server.")).toBeInTheDocument();
  expect(screen.queryByText(/age-|set\b|artifact|inventory/)).toBeNull();
  // Nothing runs, so the page asks once.
  await settle(60_000);
  expect(asked.filter((path) => path.startsWith("backups"))).toEqual(["backups"]);
});

it("does not call the last backup good when a database is missing from it", async () => {
  const [last, ...older] = backups;
  body.backups = [{ ...last, databases: last.databases.filter(({ name }) => name !== "crm"), missing: [{ name: "crm", reason: "no_connections" }] }, ...older];
  await open();
  expect(fact("Last backup")).toBe("Last backupToday, 02:41 UTC11 databases and Redis, without crm, 1.2 GB");
  expect(screen.getByText("Last backup", { selector: "dt" }).parentElement).toHaveClass("backup-old");
});

it("shows the newest ten of many, with those from a file, and the rest when asked", async () => {
  const many = Array.from({ length: 40 }, (_, day) => backup(100 + day, ago(60 * 24 * day + 60)));
  const opened = backup(9, ago(60 * 24 * 50), { by: "file", server: "db1", until: ago(-60 * 24), file_bytes: null });
  body.backups = [...many, opened];
  await open();
  const rows = () => within(screen.getByRole("list", { name: "Backups on this server" })).getAllByRole("listitem");
  expect(rows()).toHaveLength(11);
  expect(text(rows()[10])).toContain("From your computer, made on db1");
  press("Show all 41");
  expect(rows()).toHaveLength(41);
  expect(rows()[10]).toHaveFocus();
  expect(screen.queryByRole("button", { name: /^Show all/ })).toBeNull();
});

it("shows all when only one more would be left out", async () => {
  body.backups = Array.from({ length: 11 }, (_, day) => backup(100 + day, ago(60 * 24 * day + 60)));
  await open();
  expect(within(screen.getByRole("list", { name: "Backups on this server" })).getAllByRole("listitem")).toHaveLength(11);
  expect(screen.queryByRole("button", { name: /^Show all/ })).toBeNull();
});

it("says on a new server when the first one comes", async () => {
  body = noBackups;
  await open();
  expect(fact("Restore test")).toBe("Restore testNot run yetOne backup of each day is restored as a test.");
  // Once is enough.
  expect(fact("Last backup")).toBe("Last backupNone yet");
  expect(screen.getByText("There is no backup yet. The first one runs tomorrow, 02:30 UTC, or make one now.", { normalizer: plainText })).toBeInTheDocument();
  expect(button("Upload a backup")).toBeInTheDocument();
});

it("says where the databases are when only the application is here", async () => {
  body = { ...noBackups, available: false, problem: "app_only", schedule: null };
  await open();
  expect(screen.getByRole("status")).toHaveTextContent("Its databases are elsewhere, so back them up there.");
  expect(screen.queryByRole("button")).toBeNull();
});

it.each([
  ["off", "Backups are not set up on this server"],
  ["job_missing", "The helper for backups is missing."],
])("gives the command that repairs it when the problem is %s", async (problem, words) => {
  body = { ...calmBackups, available: false, problem, schedule: problem === "off" ? null : everyDay };
  await open();
  expect(document.body).toHaveTextContent(words);
  expect(screen.queryByRole("button", { name: "Change automatic backups" })).toBeNull();
  expect(screen.queryByText(/^Redgres saves everything/)).toBeNull();
  expect(document.body).toHaveTextContent("sudo bash -s -- --repair");
  expect(screen.queryByRole("button", { name: "Back up now" })).toBeNull();
  expect(screen.queryByRole("button", { name: /^Restore/ })).toBeNull();
  expect(screen.queryByRole("button", { name: "Upload a backup" })).toBeNull();
  // What is there can still be taken away.
  expect(screen.queryAllByRole("button", { name: /^Download the backup/ }).length > 0).toBe(problem === "job_missing");
});

it("does not say that there is no copy elsewhere when the owner has his own command", async () => {
  body.downloaded = null;
  offHost = { configured: true, completed: true, copied_at: "2026-12-25T02:44:00Z", last_good_at: "2026-12-25T02:44:00Z", command_at: "2026-12-25T02:44:00Z" };
  await open();
  expect(fact("Copy outside this server")).toContain("Copied 11 hours ago");
  expect(fact("Copy outside this server")).toContain("By your own command");
});

it("shows one warning with its way out", async () => {
  body.postgres = { version: "18.6", ready: false, needed: "18.7" };
  await open();
  expect(screen.getByText(/PostgreSQL 18.6 cannot restore safely/)).toBeInTheDocument();
  press("Updates and clean-up");
  expect(go.onNavigate).toHaveBeenCalledWith("updates");
});

it("keeps asking when there is no answer at first", async () => {
  away = true;
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent("The server does not answer. This page keeps asking.");
  away = false;
  await settle(2_000);
  expect(screen.queryByRole("alert")).toBeNull();
  expect(fact("Last backup")).toContain("Today");
});

it("has its button from the start, so that nothing moves down when the answer comes", async () => {
  render(<BackupsPage csrf="csrf" {...go} />);
  expect(button("Back up now")).toHaveAttribute("aria-disabled", "true");
  await settle();
  await settle();
  expect(button("Back up now")).not.toHaveAttribute("aria-disabled");
});

it("keeps asking while PostgreSQL does not answer, and restores no database meanwhile", async () => {
  body.postgres = null;
  body.restore = null;
  await open();
  expect(screen.getByText(/^PostgreSQL does not answer, so no database can be restored right now/)).toHaveTextContent("This page keeps asking. Open the logs");
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "database storefront");
  expect(dialog()).toHaveTextContent("PostgreSQL does not answer, so no database can be restored right now.");
  expect(within(dialog()).queryByLabelText("Your Redgres password")).toBeNull();
  // The data of Redis does not need it.
  choose("What", "redis");
  expect(within(dialog()).getByLabelText("Your Redgres password")).toBeInTheDocument();
  choose("What", "database storefront");
  body.postgres = calmBackups.postgres;
  await settle(10_000);
  expect(asked.at(-1)).toBe("backups?live=1");
  expect(within(dialog()).getByLabelText("Your Redgres password")).toBeInTheDocument();
  expect(screen.queryByText(/PostgreSQL does not answer/)).toBeNull();
});

it("leaves out the room when nobody can tell how much is free", async () => {
  body.room = null;
  await open();
  expect(screen.getByText(/Those of the last 2 days all stay/)).toHaveTextContent(/^Those of the last 2 days/);
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "database storefront");
  expect(within(dialog()).getByLabelText("Your Redgres password")).toBeInTheDocument();
});

it("says that the first backup is being made", async () => {
  body = { ...noBackups, backup: backupRun };
  await open();
  expect(fact("Last backup")).toBe("Last backupNone yet");
  expect(screen.getByText("There is no backup yet. The first one is being made.")).toBeInTheDocument();
});

it.each([false, true])("does not promise a first backup when one should be there already (overdue: %s)", async (overdue) => {
  body = { ...noBackups, overdue };
  await open();
  expect(screen.queryByText("No backup was ever made, although one was due.", { exact: false }) !== null).toBe(overdue);
  expect(screen.queryByText(/The first one runs/) === null).toBe(overdue);
  expect(screen.queryByText(/^Redgres saves everything by itself/) === null).toBe(overdue);
});

it("does not say that all is saved above a warning that says otherwise", async () => {
  body.backup = { ...nightRun, failed: "redis_unavailable", backup_id: "" };
  await open();
  expect(screen.getByText(/The last backup did not work/)).toBeInTheDocument();
  expect(screen.queryByText(/saves everything by itself/)).toBeNull();
  expect(screen.getByText("What is saved on this server, and how to bring it back.")).toBeInTheDocument();
});

it("asks less often when the server stays away, and says that it goes on", async () => {
  const fetched = vi.fn(async () =>
    Response.json({ error: { code: "dependency_unavailable", message: "Control-plane storage is unavailable" } }, { status: 503 }),
  );
  vi.stubGlobal("fetch", fetched);
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent("Redgres could not reach its own data, so the backups cannot be shown. This page keeps asking.");
  await settle(10_000);
  const quick = fetched.mock.calls.length;
  await settle(60_000);
  expect(quick).toBeGreaterThanOrEqual(5);
  expect(fetched.mock.calls.length - quick).toBeLessThanOrEqual(6);
  expect(fetched.mock.calls.length - quick).toBeGreaterThanOrEqual(5);
});

/* ----------------------------------------------------- Automatic backups */

const workdays = { ...everyDay, days: ["mon", "tue", "wed", "thu", "fri"] };
const off = { ...everyDay, enabled: false, next_at: null };
const stopped = { ...everyDay, stopped: true, next_at: null };

it.each<[string, object, string, string]>([
  ["on some days", workdays, "Monday to Friday at 02:30Next: tomorrow, 02:30 UTC. Change", "backup-good"],
  [
    "in another time zone",
    { ...everyDay, zone: "Europe/Berlin", offset_minutes: 60, next_at: "2026-12-26T01:30:00Z" },
    "Every day at 02:30Next: tomorrow, 02:30 (01:30 UTC). Change",
    "backup-good",
  ],
  ["off", off, "OffOnly when you choose Back up now. Turn on", "backup-old"],
  [
    "stopped by root",
    stopped,
    "Stopped on the serverSomebody turned the timer off there. This turns it on again:sudo systemctl enable --now redgres-backup.timer",
    "backup-old",
  ],
])("says when backups are made, and what can be done: %s", async (_, schedule, words, mark) => {
  body.schedule = schedule;
  await open();
  expect(fact("Automatic backups").replace("Copy the command", "")).toContain(`Automatic backups${words}`);
  expect(screen.getByText("Automatic backups", { selector: "dt" }).parentElement).toHaveClass(mark);
  // What was chosen is no fault, so it is no warning either. The lead just does not claim more than is true.
  expect(document.querySelector(".form-warning")).toBeNull();
  expect(screen.getByText(/^Redgres saves everything/)).toHaveTextContent(
    mark === "backup-good"
      ? "Redgres saves everything by itself and proves that it can be restored."
      : "Redgres saves everything when asked and proves that it can be restored.",
  );
});

it.each<[object, string]>([
  [off, "There is no backup yet. Automatic backups are off, so make one now."],
  [stopped, "There is no backup yet. Automatic backups are stopped on the server, so make one now."],
])("promises no first backup when none comes by itself", async (schedule, words) => {
  body = { ...noBackups, schedule };
  await open();
  expect(screen.getByText(words)).toBeInTheDocument();
});

const day = (name: string) => within(dialog()).getByRole("checkbox", { name });
const chosen = () =>
  within(dialog())
    .getAllByRole<HTMLInputElement>("checkbox")
    .filter(({ checked }) => checked)
    .map((one) => one.getAttribute("aria-label"));

it("lets the owner choose the days, the time and how long they stay, and shows it at once", async () => {
  await open();
  const opener = button("Change automatic backups");
  expect(opener).toHaveAccessibleDescription("Every day at\u00a002:30");
  opener.focus();
  fireEvent.click(opener);
  expect(dialog()).toHaveAccessibleName("Automatic backups");
  expect(within(dialog()).getByRole("radio", { name: "On" })).toBeChecked();
  expect(chosen()).toEqual(["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]);
  expect(within(dialog()).getByLabelText("Time")).toHaveValue("02:30");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveValue("7");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveTextContent("3 days7 days14 days30 days60 days90 days365 days");
  for (const name of ["Tuesday", "Thursday", "Saturday", "Sunday"]) {
    fireEvent.click(day(name));
  }
  expect(dialog()).toHaveTextContent("Mon, Wed, Fri");
  choose("Time", "14:00");
  choose("Keep backups for", "30");
  expect(dialog()).not.toHaveTextContent("Older backups");
  expect(within(dialog()).getByRole("button", { name: "Save" })).toBeDisabled();
  type("Your Redgres password", "owner pw");

  const schedule = { ...everyDay, days: ["mon", "wed", "fri"], time: "14:00", next_at: "2026-12-28T14:00:00Z" };
  answer = () => {
    away = true;
    return Response.json({ schedule, keep_days: 30, request_id: "r1" });
  };
  await confirm("Save");
  expect(sent).toEqual([
    {
      method: "PUT",
      path: "/schedule",
      body: { enabled: true, days: ["mon", "wed", "fri"], time: "14:00", every: 0, keep_days: 30, owner_password: "owner pw" },
      csrf: "csrf",
    },
  ]);
  // Before the server says anything more.
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(fact("Automatic backups")).toBe("Automatic backupsMon, Wed, Fri at 14:00Next: 28 Dec, 14:00 UTC. Change");
  expect(screen.getByText(/one for each of the last 30 days/)).toBeInTheDocument();
  expect(button("Change automatic backups")).toHaveFocus();
});

it("waits for a day and for the password", async () => {
  body.schedule = { ...everyDay, days: ["sun"] };
  await open();
  press("Change automatic backups");
  type("Your Redgres password", "owner pw");
  expect(dialog()).toHaveTextContent("Every Sunday");
  fireEvent.click(day("Sunday"));
  expect(dialog()).toHaveTextContent("Choose at least one day.");
  expect(within(dialog()).getByRole("button", { name: "Save" })).toBeDisabled();
  await confirm("Save");
  expect(sent).toHaveLength(0);
  fireEvent.click(day("Saturday"));
  expect(within(dialog()).getByRole("button", { name: "Save" })).toBeEnabled();
  type("Your Redgres password", "");
  await confirm("Save");
  expect(sent).toHaveLength(0);
});

it("turns them off without forgetting the days, and says what that means", async () => {
  await open();
  press("Change automatic backups");
  // Off without a day is no choice of days.
  within(dialog())
    .getAllByRole("checkbox")
    .forEach((one) => fireEvent.click(one));
  fireEvent.click(within(dialog()).getByRole("radio", { name: "Off" }));
  // The days and the time keep their place, so that the switch stays below the finger.
  within(dialog())
    .getAllByRole("checkbox")
    .forEach((one) => expect(one).toBeDisabled());
  expect(within(dialog()).getByLabelText("Time")).toBeDisabled();
  expect(within(dialog()).getByLabelText("Keep backups for")).toBeEnabled();
  expect(dialog()).toHaveTextContent("Nothing is backed up by itself. What is there stays.");
  // Two sentences about the same backups never say the opposite.
  choose("Keep backups for", "3");
  expect(dialog()).not.toHaveTextContent("What is there stays.");
  expect(dialog()).toHaveTextContent("Older backups are deleted with the next one.");
  choose("Keep backups for", "7");
  type("Your Redgres password", "owner pw");
  answer = () => {
    body.schedule = off;
    return Response.json({ schedule: off, keep_days: 7 });
  };
  await confirm("Turn off");
  expect(sent[0].body).toEqual({ enabled: false, days: everyDay.days, time: "02:30", every: 0, keep_days: 7, owner_password: "owner pw" });
  expect(fact("Automatic backups")).toContain("Off");
  // The way back begins with "on".
  press("Turn on automatic backups");
  expect(within(dialog()).getByRole("radio", { name: "On" })).toBeChecked();
  expect(chosen()).toHaveLength(7);
  expect(within(dialog()).getByRole("button", { name: "Turn on" })).toBeInTheDocument();
});

it("says that fewer days delete older backups, and keeps a number of its own in the list", async () => {
  body.keep_days = 10;
  await open();
  press("Change automatic backups");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveValue("10");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveTextContent("3 days7 days10 days14 days");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveAccessibleDescription("Days without a backup do not count.");
  choose("Keep backups for", "7");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveAccessibleDescription("Older backups are deleted with the next one.");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveTextContent("3 days7 days10 days14 days");
});

it("keeps what was chosen after a wrong password, and when the server says something new", async () => {
  await open();
  press("Change automatic backups");
  fireEvent.click(day("Monday"));
  choose("Time", "23:30");
  answer = refusal({ code: "reauth_required", message: "x" }, 403);
  type("Your Redgres password", "wrong");
  await confirm("Save");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
  body.schedule = off;
  body.keep_days = 90;
  await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
  await settle();
  expect(fact("Automatic backups")).toContain("Off");
  expect(chosen()).toEqual(["Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]);
  expect(within(dialog()).getByLabelText("Time")).toHaveValue("23:30");
  expect(within(dialog()).getByLabelText("Keep backups for")).toHaveValue("7");
  answer = refusal({ code: "dependency_unavailable", message: "The schedule could not be written on the server. Nothing was changed." }, 503);
  type("Your Redgres password", "owner pw");
  await confirm("Turn on");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("The schedule could not be written on the server. Nothing was changed.");
});

it("shows a backup that begins by itself, and is calm again when none comes", async () => {
  body.schedule = { ...everyDay, next_at: "2026-12-25T14:30:00Z" };
  await open();
  const questions = () => asked.filter((path) => path.startsWith("backups")).length;
  const until = Date.parse("2026-12-25T14:30:00Z") - Date.now();
  await settle(until);
  expect(questions()).toBe(1);
  body.schedule = everyDay;
  await settle(1_000);
  expect(questions()).toBe(2);
  body.backup = { ...backupRun, by: "timer" };
  await settle(10_000);
  expect(screen.getByRole("region", { name: "What the server does now" })).toHaveTextContent("Backing up");
  body.backup = nightRun;
  for (let step = 0; step < 20; step += 1) {
    await settle(10_000);
  }
  const calm = questions();
  await settle(3_500_000);
  expect(questions()).toBe(calm);
});

it.each([
  ["behind", -30 * 24 * 60],
  ["ahead", 4],
])("asks once an hour with a clock that is far %s, neither without end nor never again", async (_, minutes) => {
  vi.setSystemTime(Date.parse(backupsNow) + minutes * 60_000);
  body.schedule = { ...everyDay, next_at: backupsNow };
  await open();
  const questions = () => asked.filter((path) => path.startsWith("backups")).length;
  for (let step = 0; step < 20; step += 1) {
    await settle(10_000);
  }
  const before = questions();
  await settle(3 * 3_600_000);
  expect(questions()).toBe(before + 3);
});

it("says what the time of the server is for the owner", async () => {
  vi.spyOn(Date.prototype, "getTimezoneOffset").mockReturnValue(-360);
  body.schedule = { ...everyDay, zone: "America/New_York", offset_minutes: -300 };
  await open();
  press("Change automatic backups");
  expect(within(dialog()).getByLabelText("Time")).toHaveAccessibleDescription("In the server’s time zone, America/New York. For you that is now 13:30.");
  choose("Time", "23:30");
  expect(within(dialog()).getByLabelText("Time")).toHaveAccessibleDescription(/For you that is now 10:30 on the day after\.$/);
});

it("has the way on when the timer is gone, and still makes a backup", async () => {
  body.schedule = null;
  await open();
  expect(fact("Automatic backups")).toBe("Automatic backupsNot runningTheir timer is missing on the server.");
  expect(screen.getByRole("alert")).toHaveTextContent("The timer for automatic backups is missing. Nothing is backed up by itself.");
  expect(button("Copy the command that installs it again")).toBeInTheDocument();
  expect(button("Back up now")).not.toHaveAttribute("aria-disabled");
});

it("marks an old backup where none comes by itself", async () => {
  const mark = () => screen.getByText("Last backup", { selector: "dt" }).parentElement?.className;
  body.schedule = off;
  const view = await open();
  expect(mark()).toBe("backup-good");
  view.unmount();
  vi.setSystemTime(Date.parse(backupsNow) + 8 * 86_400_000);
  const later = await open();
  expect(mark()).toBe("backup-old");
  later.unmount();
  // With one a week the age alone is no news: the server says when one is late.
  body.schedule = { ...everyDay, days: ["sun"], next_at: "2027-01-03T02:30:00Z" };
  await open();
  expect(mark()).toBe("backup-good");
});

/* ------------------------------------------------------------ Back up now */

it("backs up at once, shows it before the server speaks, and says how it ended", async () => {
  await open();
  press("Back up now");
  await settle();
  expect(sent).toEqual([{ method: "POST", path: "/run", body: {}, csrf: "csrf" }]);
  const now = () => screen.getByRole("region", { name: "What the server does now" });
  expect(now()).toHaveTextContent("Backing up");
  expect(within(now()).getByRole("status")).toHaveTextContent("The server begins within some seconds.");
  expect(button("Back up now")).toHaveAttribute("aria-disabled", "true");

  body.backup = { ...backupRun, id };
  await settle(500);
  expect(within(now()).getByRole("status")).toHaveTextContent("Saving the databases, 3 of 12.");
  expect(now()).toHaveTextContent("Your applications go on. You can close this page. The last one took 6 minutes.");
  // The time is for the eyes only, and nothing pretends to know how much is left.
  expect(within(now()).getByText("1:24")).toHaveAttribute("aria-hidden", "true");
  expect(now().textContent).not.toContain("%");
  expect(asked.at(-1)).toBe("backups?live=1");

  body.backup = { ...nightRun, id, by: "owner", started_at: ago(6), ended_at: ago(0) };
  await settle(2_000);
  expect(screen.getByText("The backup is done and passed its test.")).toBeInTheDocument();
  press("Download it");
  expect(dialog()).toHaveAccessibleName("Download this backup?");
});

it("tells when the next one can begin, without a question to the server", async () => {
  body.wait_seconds = 240;
  body.backup = { ...nightRun, by: "owner", started_at: ago(12), ended_at: ago(6) };
  await open();
  press("Back up now");
  await settle();
  expect(sent).toHaveLength(0);
  expect(text(screen.getAllByRole("status")[0])).toBe("You made one 6 minutes ago. The next one can begin at 14:15 UTC.");
});

it("names the day when the next one can only begin after midnight", async () => {
  vi.setSystemTime(new Date("2026-12-25T23:55:00Z"));
  body.wait_seconds = 540;
  body.backup = { ...nightRun, by: "owner", started_at: "2026-12-25T23:53:00Z", ended_at: "2026-12-25T23:54:00Z" };
  await open();
  press("Back up now");
  await settle();
  expect(text(screen.getAllByRole("status")[0])).toBe("You made one 1 minute ago. The next one can begin tomorrow, 00:04 UTC.");
});

it("stops a backup, and says that nothing is left of it", async () => {
  body.backup = backupRun;
  await open();
  press("Stop the backup");
  await settle();
  expect(sent[0]).toMatchObject({ path: "/stop", body: { id: backupRun.id } });
  body.backup = { ...backupRun, running: false, ended_at: ago(0), failed: "cancelled" };
  await settle(2_000);
  expect(screen.getByText("The backup was stopped. Nothing was kept of it.")).toBeInTheDocument();
});

it("keeps the focus where the button was that the end of a backup takes away", async () => {
  body.backup = backupRun;
  await open();
  button("Stop the backup").focus();
  press("Stop the backup");
  await settle();
  expect(within(screen.getByRole("region", { name: "What the server does now" })).getByRole("status")).toHaveTextContent("Stopping.");
  body.backup = { ...backupRun, running: false, ended_at: ago(0), failed: "cancelled" };
  await settle(2_000);
  expect(screen.getByRole("region", { name: "What happened last" })).toHaveFocus();
});

it("says nothing when the backup ended before it could be stopped", async () => {
  body.backup = backupRun;
  await open();
  answer = refusal({ code: "conflict", message: "Nothing with this ID is running" });
  press("Stop the backup");
  await settle();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("takes back what it said about a request as soon as something else runs", async () => {
  await open();
  answer = refusal({ code: "dependency_unavailable", message: "The helper does not answer" }, 503);
  press("Back up now");
  await settle();
  expect(screen.getByRole("alert")).toHaveTextContent("The helper does not answer.");
  body.backup = backupRun;
  await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
  await settle();
  expect(screen.getByText("Backing up")).toBeInTheDocument();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("shows what is at work already in place of a refusal", async () => {
  await open();
  answer = () => {
    away = true;
    return refusal({ code: "operation_in_progress", message: "A backup is running" })();
  };
  press("Back up now");
  await settle();
  // Until the next answer has come the refusal does not flash by either.
  expect(screen.queryByRole("alert")).toBeNull();
  away = false;
  body.backup = backupRun;
  await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
  await settle();
  expect(screen.getByText("Backing up")).toBeInTheDocument();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("survives a silent server while a backup runs", async () => {
  body.backup = backupRun;
  await open();
  away = true;
  await settle(4_000);
  expect(screen.getByText(/Saving the databases/)).toBeInTheDocument();
  await settle(8_000);
  expect(screen.getByText(/The server does not answer right now/)).toBeInTheDocument();
  away = false;
  await settle(4_000);
  expect(screen.getByText(/Saving the databases/)).toBeInTheDocument();
});

it("offers what helps when the disk is full, and tells an old failure as a warning", async () => {
  const failed = { ...nightRun, failed: "disk_full", backup_id: "", need_bytes: 9 * 1024 ** 3, free_bytes: 4 * 1024 ** 3 };
  body.backup = failed;
  await open();
  expect(text(screen.getByText(/The last backup did not work/))).toContain("The disk is full: 9 GB are needed, 4 GB are free. The older ones are still there.");
  press("Make room");
  expect(go.onOpenUpdates).toHaveBeenCalledWith("clean");
});

it("tells the result as news for ten minutes, and then no more", async () => {
  body.backup = { ...nightRun, ended_at: ago(9) };
  const { unmount } = await open();
  expect(screen.getByText("The backup is done and passed its test.")).toBeInTheDocument();
  unmount();
  body.backup = { ...nightRun, ended_at: ago(11) };
  await open();
  expect(screen.queryByText("The backup is done and passed its test.")).toBeNull();
});

/* ---------------------------------------------------------------- Restore */

it("restores beside the present database first, under the name that it says", async () => {
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  expect(within(dialog()).getByRole("button", { name: "Restore" })).toBeDisabled();
  choose("What", "database storefront");
  expect(within(dialog()).getByRole("radio", { name: "Beside the present database" })).toBeChecked();
  expect(dialog()).toHaveTextContent("Makes a copy named storefront_from_20261225. Your application goes on.");
  type("Your Redgres password", "owner pw");
  await confirm("Make the copy");
  expect(sent).toEqual([
    {
      method: "POST",
      path: "/restore",
      csrf: "csrf",
      body: { backup_id: backups[0].id, what: "database", database: "storefront", way: "beside", owner_password: "owner pw" },
    },
  ]);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("region", { name: "What the server does now" })).toHaveTextContent("Restoring storefront");
  expect(button(/Restore from the backup of today/)).toHaveAttribute("aria-disabled", "true");
});

it("says what replacing means, and that it can be undone", async () => {
  body.backup = backupRun;
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "database storefront");
  fireEvent.click(within(dialog()).getByRole("radio", { name: "In place of the present database" }));
  expect(text(dialog())).toContain(
    "What was written since today, 02:41 UTC, is then only in the present database, which is kept as storefront_before_20261225.",
  );
  expect(dialog()).toHaveTextContent("This waits for the backup that is running.");
  type("Your Redgres password", "owner pw");
  await confirm("Replace database");
  expect(sent.at(-1)?.body).toMatchObject({ way: "replace" });
});

it("brings a deleted database back under its name", async () => {
  await open();
  expect(text(screen.getByRole("region", { name: "Deleted databases" }))).toContain(
    "shop_old can come back as it was 22 Dec, 02:44 UTC. Its last backup stays until 21 Jan 2027.",
  );
  press("Bring it back: shop_old");
  await settle();
  expect(within(dialog()).getByLabelText("From")).toHaveValue(backups[4].id);
  expect(within(dialog()).queryByRole("radio")).toBeNull();
  type("Your Redgres password", "owner pw");
  await confirm("Bring it back");
  expect(sent[0].body).toMatchObject({ backup_id: backups[4].id, database: "shop_old", way: "back" });
});

it("makes a database here that comes from another server, and does not call it deleted", async () => {
  body.backups = [
    ...backups,
    backup(9, ago(60 * 24 * 9), {
      by: "file",
      server: "db1",
      until: ago(-60 * 24 * 7),
      file_bytes: null,
      databases: [{ name: "tours", size_bytes: 1024, test: "passed", restore: "" }],
    }),
  ];
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  expect(within(dialog()).getByRole("option", { name: "tours (not on this server)" })).toBeInTheDocument();
  expect(within(dialog()).getByRole("option", { name: "shop_old (deleted)" })).toBeInTheDocument();
  choose("What", "database tours");
  expect(text(dialog())).toContain("tours is made on this server as it was 16 Dec, 14:11 UTC, with the user and password from then.");
  type("Your Redgres password", "owner pw");
  await confirm("Restore database");
  expect(sent[0].body).toMatchObject({ database: "tours", way: "back" });
});

/** Its date, its server and its test are what the file says. */
const byFile = (made_at: string) => backup(9, made_at, { by: "file", server: "", until: ago(-60 * 24 * 7), file_bytes: null });

it.each([
  ["a minute newer", () => new Date(Date.parse(backups[0].made_at) + 60_000).toISOString(), "Today, 02:42 UTC, 11 hours ago, from a file", "today, 02:42 UTC,"],
  ["from the future", () => "2999-01-01T00:00:00Z", "1 Jan 2999, 00:00 UTC, from a file", "the backup"],
])("never chooses a backup from a file by itself when there is an own one, and names it: %s", async (_, madeAt, words, since) => {
  body.backups = [byFile(madeAt()), ...backups];
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "database storefront");
  expect(within(dialog()).getByLabelText("From")).toHaveValue(backups[0].id);
  expect(dialog()).not.toHaveTextContent("comes from a file");
  const own = within(dialog()).getAllByRole("option").map(text);
  expect(own).toContain("Today, 02:41 UTC, 11 hours ago");
  expect(own).toContain(words);
  choose("From", byFile(madeAt()).id);
  expect(dialog()).toHaveTextContent("This backup comes from a file and not from this server. Restore it only when you know who made it.");
  fireEvent.click(within(dialog()).getByRole("radio", { name: "In place of the present database" }));
  expect(text(dialog())).toContain(`What was written since ${since} is then only in the present database`);
});

it("does not say that a backup from a file is good, and takes it when nothing else has the database", async () => {
  const other = { ...byFile(ago(60 * 24 * 9)), databases: [{ name: "tours", size_bytes: 1024, test: "passed" as const, restore: "" }] };
  body.backups = [...backups, other];
  await open();
  const row = within(screen.getByRole("list", { name: "Backups on this server" }))
    .getAllByRole("listitem")
    .at(-1) as HTMLElement;
  expect(text(row)).toContain("Restore test Passed, says the file");
  expect(row.querySelector(".status-ok")).toBeNull();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "database tours");
  expect(within(dialog()).getByLabelText("From")).toHaveValue(other.id);
  expect(dialog()).toHaveTextContent("comes from a file");
});

it("restores the keys of Redis as a whole", async () => {
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "redis");
  expect(text(dialog())).toContain("All keys of all projects go back to today, 02:41 UTC, and Redis is away for some seconds.");
  type("Your Redgres password", "owner pw");
  await confirm("Replace Redis data");
  expect(sent[0].body).toEqual({ backup_id: backups[0].id, what: "redis", way: "replace", owner_password: "owner pw" });
});

it("replaces the data of Redis only while there is room for another earlier state", async () => {
  body.kept = [23, 24, 25].map((n) => ({ ...keptRedis, id: String(n).padStart(32, "0") }));
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "redis");
  expect(text(dialog())).toContain("Three earlier states are still kept. Delete one of them first.");
  expect(within(dialog()).queryByLabelText("Your Redgres password")).toBeNull();
  choose("What", "database crm");
  expect(within(dialog()).getByLabelText("Your Redgres password")).toBeInTheDocument();
});

it.each<[string, () => void, string]>([
  ["the test failed", () => (body.backups = [{ ...backups[2], id: backups[0].id, made_at: backups[0].made_at }]), "did not pass its test. Choose another one."],
  [
    "it cannot be read",
    () => (body.backups = [{ ...backups[0], databases: backups[0].databases.map((one) => ({ ...one, restore: "backup_damaged" })) }]),
    "This backup is damaged. Choose another one.",
  ],
  [
    // The server cannot read what 1.3.0 did not hand over, and calls it damaged.
    "the test of an older version failed",
    () =>
      (body.backups = [
        {
          ...backups[2],
          id: backups[0].id,
          made_at: backups[0].made_at,
          databases: backups[2].databases.map((one) => ({ ...one, restore: "backup_damaged" })),
        },
      ]),
    "did not pass its test. Choose another one.",
  ],
  [
    "there is no room",
    () => (body.room = { ...calmBackups.room, free_bytes: 200 * 1024 ** 2 }),
    "There is not enough room for a second copy: 320 MB are needed, 200 MB are free.",
  ],
  [
    "PostgreSQL is too old",
    () => (body.postgres = { version: "18.6", ready: false, needed: "18.7" }),
    "PostgreSQL 18.6 cannot restore safely. Update it to 18.7 first.",
  ],
  [
    "it comes from a newer PostgreSQL",
    () => {
      body.postgres = { version: "18.7", ready: true, needed: "18.7" };
      body.backups = [{ ...backups[0], databases: backups[0].databases.map((one) => ({ ...one, restore: "postgres_differs" })) }];
    },
    "This backup comes from PostgreSQL 19.0, and this server has 18.7. It only comes back on a server with PostgreSQL 19 or newer. How to move to a new server",
  ],
  [
    "three are kept",
    () => (body.backups = [{ ...backups[0], databases: backups[0].databases.map((one) => ({ ...one, restore: "too_many_kept" })) }]),
    "Three earlier states are still kept. Delete one of them first.",
  ],
])("refuses before a password is typed when %s", async (_, change, words) => {
  change();
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "database crm");
  expect(text(dialog())).toContain(words);
  expect(within(dialog()).queryByLabelText("Your Redgres password")).toBeNull();
  expect(within(dialog()).getByRole("button", { name: "Close" })).toBeInTheDocument();
});

it("keeps every name at its place in the list when one is chosen, because Safari counts the places", async () => {
  await open();
  press(/^Restore from the backup of today/);
  const places = () => Array.from(within(dialog()).getByLabelText<HTMLSelectElement>("What").options, ({ value }) => value);
  const before = places();
  choose("What", "database storefront");
  expect(places()).toEqual(before);
  await settle();
});

it("holds a list still while it has the focus, also when a backup ends meanwhile", async () => {
  body.backup = backupRun;
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  const list = (label: string) => within(dialog()).getByLabelText<HTMLSelectElement>(label);
  const entries = (label: string) => Array.from(list(label).options, ({ value }) => value);
  const names = entries("What");
  const times = backups.filter(({ databases }) => databases.some(({ name }) => name === "storefront")).map((one) => one.id);
  expect(list("What")).toHaveFocus();
  /** Its first database stands above all others in the list. */
  const ends = async (n: number) => {
    const fresh = backup(n, backupsNow, { by: "owner" });
    fresh.databases = [{ name: `aa_${n}`, size_bytes: 1, test: "passed", restore: "" }, ...fresh.databases];
    body = { ...body, backups: [fresh, ...(body.backups as object[])] };
    await settle(3_000);
    return fresh.id;
  };
  const first = await ends(40);
  expect(entries("What")).toEqual(names);
  choose("What", "database storefront");
  act(() => list("From").focus());
  expect(entries("What")).toEqual([names[0], "database aa_40", ...names.slice(1)]);
  expect(entries("From")).toEqual([first, ...times]);
  const second = await ends(41);
  expect(entries("From")).toEqual([first, ...times]);
  // Then it is there, and the choice stays.
  act(() => within(dialog()).getByLabelText("Your Redgres password").focus());
  expect(entries("From")).toEqual([second, first, ...times]);
  expect(list("From")).toHaveValue(backups[0].id);
});

it("keeps the chosen backup in the field when it goes meanwhile", async () => {
  body.backup = backupRun;
  await open();
  press("Restore from the backup of yesterday, 16:20 UTC");
  await settle();
  choose("What", "database storefront");
  body.backups = backups.filter((one) => one !== backups[1]);
  await settle(3_000);
  expect(within(dialog()).getByLabelText("From")).toHaveValue(backups[1].id);
  answer = refusal({ code: "conflict", message: "x", fields: { reason: "backup_missing" } });
  type("Your Redgres password", "owner pw");
  await confirm("Make the copy");
  expect(sent.at(-1)?.body).toMatchObject({ backup_id: backups[1].id });
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("This backup is gone. Choose another one.");
});

it("takes the first backup of a database when it ends while the dialog is open", async () => {
  const dialogOf = (now: object) => (
    <RestoreDialog
      now={now as never}
      start={{ database: "storefront" }}
      csrf="csrf"
      go={go}
      returnFocusRef={{ current: null }}
      onStarted={vi.fn()}
      onOutdated={vi.fn()}
      onCancel={vi.fn()}
    />
  );
  const { rerender } = render(dialogOf({ ...noBackups, backup: backupRun }));
  await settle();
  expect(dialog()).toHaveTextContent("There is no backup of this database yet. One is being made.");
  rerender(dialogOf(calmBackups));
  expect(within(dialog()).getByLabelText("From")).toHaveValue(backups[0].id);
  type("Your Redgres password", "owner pw");
  await confirm("Make the copy");
  expect(sent.at(-1)?.body).toMatchObject({ backup_id: backups[0].id, database: "storefront" });
});

it("stands in with a backup that has the database, and goes back to the chosen one", async () => {
  await open();
  press("Restore from the backup of yesterday, 16:20 UTC");
  await settle();
  // Somebody who types "storefront" passes "shop_old", which only an older backup has.
  choose("What", "database shop_old");
  expect(within(dialog()).getByLabelText("From")).toHaveValue(backups[4].id);
  choose("What", "database storefront");
  expect(within(dialog()).getByLabelText("From")).toHaveValue(backups[1].id);
});

it("clears a wrong password, and names what the server refused", async () => {
  await open();
  press("Bring it back: shop_old");
  await settle();
  answer = refusal({ code: "reauth_required", message: "x" }, 403);
  type("Your Redgres password", "wrong");
  await confirm("Bring it back");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
  expect(within(dialog()).getByLabelText("Your Redgres password")).toHaveValue("");
  answer = refusal({ code: "conflict", message: "x", fields: { reason: "name_taken" } });
  type("Your Redgres password", "owner pw");
  await confirm("Bring it back");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("There is a database with this name again.");
});

const ofRedis = { what: "redis", way: "", database: "", name: "" };

it.each<[string, object, string]>([
  ["a copy", { way: "beside", name: "storefront_from_20261225", kept_name: "storefront_from_20261225" }, "The copy is ready: storefront_from_20261225"],
  ["a replacement", {}, "storefront is back as it was today, 02:41 UTC."],
  [
    "a deleted one",
    { way: "back", database: "shop_old", name: "shop_old", kept_name: "" },
    "shop_old is here as it was today, 02:41 UTC.Its user and password are those of the backup.",
  ],
  ["a new password", { new_password: true }, "It has a new password, which your application needs."],
  [
    "one thing without rights",
    { left_out: [{ kind: "EVENT TRIGGER", name: "audit_ddl" }], left_count: 1 },
    "Event trigger audit_ddl did not come back. This needs an administrator of PostgreSQL.Does your application need it? How to add it",
  ],
  [
    "things for several reasons",
    {
      left_out: [
        { kind: "ACL", name: "SCHEMA audit" },
        { kind: "TABLE DATA", name: "spatial_ref_sys" },
        { kind: "DEFAULT ACL", name: "TABLES for ops" },
        { kind: "MEMBERSHIP", name: "ops" },
        { kind: "DATABASE", name: "comment" },
      ],
      left_count: 5,
    },
    "Rights on schema audit, default rights on tables for ops and membership in ops did not come back. This is about a user who is not on this server, or does not belong to the project." +
      "Rows of spatial_ref_sys did not come back. This needs an administrator of PostgreSQL." +
      "Comment of the database did not come back. This is too long for Redgres to copy." +
      "Does your application need them? How to add them",
  ],
  [
    "an undo after a user was deleted",
    {
      action: "exchange",
      way: "",
      kept_state: "before",
      kept_name: keptCopy.name,
      database: "crm",
      name: "crm",
      left_out: [{ kind: "ACL", name: "DATABASE for reporting" }],
      left_count: 1,
    },
    "crm is again what it was before the restore.Rights on the database for reporting did not come back.",
  ],
  ["Redis", { what: "redis", database: "", name: "", keys: 48_210 }, "Redis is back as it was today, 02:41 UTC: 48,210 keys."],
  [
    "an undo",
    { action: "exchange", way: "", kept_state: "before", kept_name: keptCopy.name, database: "crm", name: "crm" },
    "crm is again what it was before the restore.Look at your application now. What was in use until then is kept below.",
  ],
  [
    "a copy that takes the place",
    { action: "exchange", way: "", kept_state: "copy", kept_name: keptDatabase.name },
    "storefront is now the state from the backup.Look at your application now. What was in use until then is kept below.",
  ],
  // Three are kept below, and the list does not say which of them was exchanged.
  [
    "an undo for Redis",
    { ...ofRedis, action: "exchange", kept_state: "before", kept_name: "redis" },
    "Redis is again what it was before the restore.Look at your application now. What",
  ],
  [
    "a copy of Redis that takes the place",
    { ...ofRedis, action: "exchange", kept_state: "copy", kept_name: "redis" },
    "Redis is now the state from the backup.",
  ],
  [
    "an exchange that somebody else asked for",
    { ...ofRedis, action: "exchange", kept_state: "", kept_name: "redis" },
    "Redis was exchanged with what was kept.",
  ],
  ["a deletion", { action: "delete", way: "", name: "", kept_name: keptDatabase.name }, "storefront_before_20261225 is deleted."],
  ["a deletion of kept Redis data", { ...ofRedis, action: "delete", kept_name: "redis" }, "The kept data of Redis is deleted."],
  [
    "a kept database with a subscription",
    { action: "delete", way: "", name: "", kept_name: keptDatabase.name, failed: "in_use", detail: "SUBSCRIPTION From old" },
    "storefront_before_20261225 was not deleted.It gets data from another server through the subscription From old, which has to go first. What to do",
  ],
  [
    "a kept database that a program uses",
    { action: "delete", way: "", name: "", kept_name: keptDatabase.name, failed: "in_use" },
    "storefront_before_20261225 was not deleted.A program still uses it, for example one that copies its changes. Stop that program first. What to do",
  ],
  [
    "a kept database with half a transaction",
    { action: "delete", way: "", name: "", kept_name: keptDatabase.name, failed: "prepared", detail: keptDatabase.name },
    "storefront_before_20261225 was not deleted.A transaction that waits for its second half is still open in it. What to do",
  ],
  ["something in use", { failed: "in_use" }, "Something kept storefront in use, so nothing was exchanged."],
  [
    "rows that differ",
    { failed: "rows_differ" },
    "The restore of storefront did not work. Nothing was changed, and your application still uses the same data.The restored tables did not have the rows of the backup.",
  ],
  [
    "a backup of a newer PostgreSQL",
    { failed: "postgres_differs", detail: "20.1" },
    "This backup comes from PostgreSQL 20.1, and this server has 19.0. It only comes back on a server with PostgreSQL 20 or newer. How to move to a new server",
  ],
  [
    "a backup of a newer Redis",
    { ...ofRedis, way: "replace", failed: "redis_too_old", detail: "8.12.2" },
    "The restore of Redis did not work. Nothing was changed, and your application still uses the same data.This backup comes from Redis 8.12.2, which the Redis of this server cannot read. Redgres changes Redis to a newer series only when it restores everything on a new server, and there this backup comes back. How to move to a new server",
  ],
  [
    "a database that was deleted meanwhile",
    { failed: "database_missing" },
    "The restore of storefront did not work. Nothing was changed.This database is not on this server any more. Choose Restore again, and it comes back under its name.",
  ],
  ["a copy that could not be made", { way: "beside", failed: "rows_differ" }, "The restore of storefront did not work. Nothing was changed.The restored"],
  [
    "an extension that is missing",
    { failed: "extension_missing", detail: "postgis" },
    "The restore of storefront did not work. Nothing was changed, and your application still uses the same data.It needs the extension postgis. Install it on the page Extensions and restore again. If the page does not list it, only an administrator can add it, and the database comes back only by hand. Open Extensions",
  ],
  [
    "two extensions that are missing",
    { failed: "extension_missing", detail: "vector", missing_extensions: ["vector", "postgis"] },
    "It needs the extensions vector and postgis. Install them on the page Extensions and restore again. If the page does not list one of them, only an administrator can add that one, and the database comes back only by hand. Open Extensions",
  ],
  [
    "an undo whose user is gone",
    { action: "exchange", way: "", kept_state: "before", name: "", kept_name: "", failed: "owner_missing", detail: "storefront_user" },
    "The exchange of storefront did not work. Nothing was changed, and your application still uses the same data.The user storefront_user, to whom it belonged, is not on this server any more.",
  ],
  [
    "an undo that did not work",
    { action: "exchange", way: "", failed: "busy" },
    "The exchange of storefront did not work. Nothing was changed, and your application still uses the same data.",
  ],
  [
    "a deletion that did not work",
    { action: "delete", way: "", name: "", kept_name: keptDatabase.name, failed: "busy" },
    "storefront_before_20261225 was not deleted.",
  ],
  ["a stop", { failed: "stopped" }, "The restore of storefront was stopped. Nothing was changed."],
  ["a stop for Redis", { what: "redis", database: "", name: "", failed: "stopped" }, "The restore of Redis was stopped. Nothing was changed."],
  ["a restart", { failed: "interrupted" }, "The restore of storefront was cut off."],
])("says how a restore ended: %s", async (_, more, words) => {
  body.kept = [keptRedis, keptCopy, { ...keptRedis, id: "f".repeat(32), state: "copy" }];
  body.restore = { ...restored, ...more };
  await open();
  expect(text(screen.getByRole("region", { name: "What happened last" }))).toContain(words);
});

it("names three things of a kind, and the rest when asked", async () => {
  const left_out = ["a", "b", "c", "d", "e"].map((name) => ({ kind: "EVENT TRIGGER", name }));
  body.restore = { ...restored, left_out, left_count: 57 };
  await open();
  const said = () => text(screen.getByRole("region", { name: "What happened last" }));
  expect(said()).toContain("Event trigger a, event trigger b, event trigger c and 2 more did not come back.");
  expect(said()).toContain("52 more things did not come back. Does your application need them?");
  press("2 more");
  expect(said()).toContain("event trigger c, event trigger d and event trigger e did not come back.");
  expect(document.activeElement).toHaveTextContent(/^Event trigger a/);
});

it.each<[string, object, string, string, string]>([
  [
    "what did not come back",
    { left_out: [{ kind: "CAST", name: "CAST (text AS box)" }], left_count: 1 },
    "How to add it",
    "restore",
    "What does not come back",
  ],
  ["what holds a kept database", { action: "delete", failed: "in_use" }, "What to do", "restore", "If a kept database cannot be deleted"],
  [
    "hypertables",
    { failed: "dump_refused", detail: "TABLE _hyper_1_1_chunk in _timescaledb_internal" },
    "How to do that",
    "restore-by-hand",
    "A database with TimescaleDB",
  ],
  ["the old strings", { failed: "old_strings" }, "How to do that", "move-server", "If a database has the old strings"],
  [
    "the memory of Redis",
    { what: "redis", failed: "redis_memory", need_bytes: 3 * 1024 ** 3, free_bytes: 1024 ** 3 },
    "Give Redis more",
    "redis-keys",
    "If Redis is full",
  ],
])("leads to the heading that has the way on: %s", async (_, more, button, article, heading) => {
  body.restore = { ...restored, ...more };
  await open();
  press(button);
  expect(go.onSelectArticle).toHaveBeenLastCalledWith(article, headingPlace(heading));
  expect(lookupDoc(article)?.headings).toContain(heading);
});

it("leads from a restore that needs an extension to the page that installs it", async () => {
  body.restore = { ...restored, failed: "extension_missing", detail: "postgis" };
  await open();
  press("Open Extensions");
  // The page has no address for one extension, so its name goes nowhere.
  expect(go.onNavigate).toHaveBeenCalledExactlyOnceWith("postgres-extensions");
  expect(go.onSelectArticle).not.toHaveBeenCalled();
});

it("shows what a restore does now, and stops it only while that is possible", async () => {
  body.restore = restoreRun;
  await open();
  expect(screen.getByText("Putting the data back beside the present database. Your application goes on.")).toBeInTheDocument();
  press("Stop it");
  await settle();
  expect(sent[0]).toMatchObject({ path: "/stop", body: { id: restoreRun.id } });
  expect(screen.getByText("Stopping.")).toBeInTheDocument();
  body.restore = { ...restoreRun, step: "exchanging", can_stop: false };
  await settle(2_000);
  expect(screen.getByText("Exchanging the databases. Your application is away for some seconds.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Stop it" })).toBeNull();
});

/* ------------------------------------------------------- What was left behind */

it("undoes a restore, puts a copy in place and deletes what is kept", async () => {
  body.kept = [keptDatabase, keptCopy, keptRedis];
  await open();
  const kept = text(screen.getByRole("region", { name: "Kept from a restore" }));
  expect(kept).toContain(
    "storefront was replaced today, 14:05 UTC, by the backup from today, 02:41 UTC. The database from before is kept as storefront_before_20261225. 800 MB",
  );
  expect(kept).toContain("crm_from_20261224 is a copy of crm from a backup of yesterday, 16:20 UTC. No application uses it.");
  expect(kept).toContain("Redis was replaced today, 14:05 UTC");

  press("Open it: crm_from_20261224");
  expect(go.onSelectDatabase).toHaveBeenCalledWith("crm_from_20261224");

  press("Undo the restore of storefront");
  expect(dialog()).toHaveAccessibleName("Undo this restore?");
  type("Your Redgres password", "owner pw");
  await confirm("Undo restore");
  expect(sent.at(-1)).toMatchObject({ path: `/kept/${keptDatabase.id}/exchange`, body: { owner_password: "owner pw" } });
});

it("says before an exchange what goes out of use, and where it is then", async () => {
  // The name of today is in use already.
  body.kept = [keptCopy, { ...keptDatabase, name: "crm_before_20261225", of: "crm" }, { ...keptRedis, state: "copy" }];
  await open();
  press("Put it in place: crm_from_20261224");
  await settle();
  expect(text(dialog())).toContain(
    "crm gets the data of crm_from_20261224. What was written since yesterday, 16:20 UTC, is then only in the present database, which is kept as crm_before_20261225_2. Your application is away for some seconds.",
  );
  await confirm("Cancel");
  await settle(200);
  press("Use it again: the kept Redis data");
  await settle();
  expect(text(dialog())).toContain("What was written since then is only in the present data, which is kept. Redis is away for some seconds.");
});

it("says what to do after a break-in where present data goes out of use", async () => {
  await open();
  press("Restore from the backup of today, 02:41 UTC");
  await settle();
  choose("What", "database storefront");
  expect(dialog()).not.toHaveTextContent("If somebody broke into");
  fireEvent.click(within(dialog()).getByRole("radio", { name: "In place of the present database" }));
  expect(dialog()).toHaveTextContent("If somebody broke into this application, take a backup from before that day.");
  choose("What", "redis");
  expect(dialog()).toHaveTextContent("If somebody broke into one of your applications, take a backup from before that day.");
});

it("deletes a kept database with its name and the password", async () => {
  body.kept = [keptDatabase];
  await open();
  press("Delete storefront_before_20261225");
  expect(text(dialog())).toContain("holds everything that was written up to today, 14:05 UTC. After this the restore cannot be undone.");
  type("Your Redgres password", "owner pw");
  expect(within(dialog()).getByRole("button", { name: "Delete kept database" })).toBeDisabled();
  type("Confirm database name", keptDatabase.name);
  await confirm("Delete kept database");
  expect(sent[0]).toMatchObject({ path: `/kept/${keptDatabase.id}/delete`, body: { name_confirmation: keptDatabase.name, owner_password: "owner pw" } });
});

it("asks twice before the last backup of a deleted database goes, and never offers to delete the newest good one", async () => {
  await open();
  expect(screen.getAllByRole("button", { name: /^Delete the backup of/ })).toHaveLength(6);
  expect(screen.queryByRole("button", { name: named("Delete the backup of today, 02:41 UTC") })).toBeNull();

  press("Delete the backup of 22 Dec, 02:44 UTC");
  expect(dialog()).toHaveTextContent("It is the last good backup of a database that was deleted: shop_old");
  type("Your Redgres password", "owner pw");
  expect(within(dialog()).getByRole("button", { name: "Delete backup" })).toBeDisabled();
  fireEvent.click(within(dialog()).getByRole("checkbox"));
  answer = () => Response.json({});
  await confirm("Delete backup");
  expect(sent[0]).toMatchObject({ path: `/${backups[4].id}/delete`, body: { owner_password: "owner pw", last_of: ["shop_old"] } });
  expect(screen.queryByRole("button", { name: /Delete the backup of 22 Dec/ })).toBeNull();
});

/* ---------------------------------------------------------- To take away */

it("takes a file away with one press, and learns from the server that it arrived", async () => {
  const clicked = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    asked.push(`click ${this.getAttribute("href")} ${this.download}`);
  });
  answer = () => Response.json({ ticket: "t/1", name: "redgres-db1-2026-12-25.age", size_bytes: 1_289_000_000 });
  await open();
  press("Download the backup of today, 02:41 UTC");
  const confirmButton = within(dialog()).getByRole("button", { name: "Download" });
  expect(dialog()).not.toHaveTextContent("The download that runs now");
  type("Password for the file", "too short");
  type("Your Redgres password", "owner pw");
  expect(confirmButton).toBeDisabled();
  type("Password for the file", "pässwort für die datei");
  expect(within(dialog()).getByRole("alert")).toHaveTextContent("Use only English letters, digits and signs");
  type("Password for the file", "a long password for it");
  await confirm("Download");
  expect(sent[0]).toMatchObject({ path: `/${backups[0].id}/download`, body: { file_password: "a long password for it", owner_password: "owner pw" } });
  expect(asked).toContain("click /api/v1/backups/download/t%2F1 redgres-db1-2026-12-25.age");
  expect(document.querySelector("a[download]")).toBeNull();
  expect(screen.getByText(/Your browser saves/)).toHaveTextContent("Your browser saves redgres-db1-2026-12-25.age");
  // A second press would only end the first one.
  expect(button(/Download the backup of yesterday, 16:20/)).toHaveAttribute("aria-disabled", "true");

  await settle(4_000);
  expect(screen.queryByText("The file was sent completely.")).toBeNull();
  body.downloaded = { backup_id: backups[0].id, at: ago(-1) };
  await settle(2_000);
  expect(screen.getByText("The file was sent completely.")).toBeInTheDocument();
  expect(button(/Download the backup of yesterday, 16:20/)).not.toHaveAttribute("aria-disabled");
  clicked.mockRestore();
});

const began = (n: number, more = {}) => ({ id: n, action: "backup.download", outcome: "started", target: backups[0].made_at, request_id: `r${n}`, ...more });

async function takeAway() {
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    asked.push("click");
  });
  answer = () => Response.json({ ticket: "t", name: "redgres-db1-2026-12-25.age", size_bytes: 1_289_000_000 });
  await open();
  press("Download the backup of today, 02:41 UTC");
  type("Password for the file", "a long password for it");
  type("Your Redgres password", "owner pw");
  await confirm("Download");
}

it("says that a download was cut off, by the audit log of the server", async () => {
  audit = [began(7, { outcome: "failure" })];
  await takeAway();
  await settle(10_000);
  // The one from before is no news, and neither is a wrong password in another window.
  audit = [began(9, { outcome: "failure", request_id: "somebody" }), began(8), ...audit!];
  await settle(10_000);
  expect(screen.getByText(/Your browser saves/)).toBeInTheDocument();
  audit = [began(10, { outcome: "failure", request_id: "r8" }), ...audit];
  await settle(10_000);
  expect(screen.getByRole("alert")).toHaveTextContent("The download was cut off. The backup is fine.");
  expect(asked).toContain("audit?limit=500&live=1");
  press("Start it again");
  expect(within(dialog()).getByLabelText("Password for the file")).toHaveValue("");
});

it("knows a download that goes on while the owner looks at another page", async () => {
  await takeAway();
  cleanup();
  await settle(3_600_000);
  asked = [];
  audit = [began(8), ...audit!];
  await open();
  expect(screen.getByText(/Your browser saves/)).toHaveTextContent("redgres-db1-2026-12-25.age");
  expect(button(/Download the backup of yesterday, 16:20/)).toHaveAttribute("aria-disabled", "true");
  cleanup();
  body.downloaded = { backup_id: backups[0].id, at: new Date().toISOString() };
  await open();
  expect(screen.getByText("The file was sent completely.")).toBeInTheDocument();
});

it("does not begin a download that the owner signed out of", async () => {
  await takeAway();
  expect(asked.filter((path) => path === "click")).toHaveLength(1);
  cleanup();
  fileTaker.forget();
  asked = [];
  void fileTaker.take(backups[0], { ticket: "t", name: "x.age" }, null);
  fileTaker.forget();
  await settle(1_000);
  expect(asked).not.toContain("click");
  expect(fileTaker.snapshot()).toBeNull();
});

it.each<[string, () => void]>([
  ["the server saw no beginning", () => {}],
  ["the audit log cannot be read", () => (audit = null)],
])("says that the server has not seen a download begin when %s", async (_, change) => {
  change();
  await takeAway();
  expect(button("Download the newest")).toHaveAttribute("aria-disabled", "true");
  await settle(100_000);
  expect(screen.getByText(/Your browser saves/)).toBeInTheDocument();
  await settle(30_000);
  expect(screen.getByText("The server has not seen the download begin.")).toBeInTheDocument();
  expect(text(screen.getByRole("region", { name: "What happened last" }))).toContain(
    "Look in your browser. If it does not save redgres-db1-2026-12-25.age, start it again.",
  );
  // Nothing keeps the owner from taking it again, or from closing this.
  expect(button("Download the newest")).not.toHaveAttribute("aria-disabled");
  press("Hide this");
  expect(screen.queryByText("The server has not seen the download begin.")).toBeNull();
});

it("finds its download in the audit log also when that could not be read at the start", async () => {
  audit = null;
  await takeAway();
  audit = [began(9), began(6, { outcome: "failure", request_id: "r5" }), began(5)];
  await settle(130_000);
  expect(screen.getByText(/Your browser saves/)).toBeInTheDocument();
  audit = [began(10, { outcome: "failure", request_id: "r9" }), ...audit];
  await settle(10_000);
  expect(screen.getByRole("alert")).toHaveTextContent("The download was cut off.");
});

it("offers the last good backup to take away when the newest is not good", async () => {
  const bad = { ...backups[2], id: "e".repeat(32), made_at: ago(60), newest_good: false };
  body.backups = [bad, ...backups];
  await open();
  press("Download the last good one");
  expect(text(dialog())).toContain("It is from today, 02:41 UTC");
  await confirm("Cancel");
  await settle(200);
  press(/^Download the backup of today, 13:11/);
  expect(text(dialog())).toContain("The restore test failed for crm. This file may not bring it back.");
});

it.each([
  ["running", "Its restore test has not ended yet."],
  ["not_tested", "Nobody has tested whether it can be restored."],
])("says before the download that the test is %s", async (test, words) => {
  body.backups = [{ ...backups[0], test }];
  await open();
  press("Download the newest");
  expect(dialog()).toHaveTextContent(words);
});

it("does not call a copy good whose restore test failed", async () => {
  body.downloaded = { backup_id: backups[2].id, at: ago(60) };
  await open();
  expect(fact("Copy outside this server")).toBe("Copy outside this serverDownloaded 1 hour agoThat backup did not pass its restore test. Download the newest");
});

it("names what is not in the file", async () => {
  body.backups = [
    {
      ...backups[0],
      outside: [
        { kind: "database", name: "metrics" },
        { kind: "role", name: "ops" },
        { kind: "database", name: "legacy" },
      ],
      missing: [{ name: "blog", reason: "dump_failed" }],
    },
  ];
  await open();
  press("Download the backup of today, 02:41 UTC");
  expect(text(dialog())).toContain("This backup is without blog: it could not be saved.");
  expect(text(dialog())).toContain(
    "metrics and legacy were made by hand. This file is without them, so they do not come to a new server. How to hand them over",
  );
  expect(text(dialog())).toContain("Never in it: the domain, and files that your applications keep on this server.");
  fireEvent.click(within(dialog()).getByRole("button", { name: "How to hand them over" }));
  expect(go.onSelectArticle).toHaveBeenLastCalledWith("postgres-databases", headingPlace("A database that was made by hand"));
});

it("names the databases that no download has above the list, with the way to take them over", async () => {
  body.backups = [
    {
      ...backups[0],
      outside: [
        { kind: "database", name: "legacy" },
        { kind: "role", name: "ops" },
      ],
    },
    ...backups.slice(1),
  ];
  await open();
  const note = screen.getByText(/made by hand/);
  expect(text(note)).toBe("legacy was made by hand. A download is without it, so it does not come to a new server. How to hand it over");
  press("How to hand it over");
  expect(go.onSelectArticle).toHaveBeenLastCalledWith("postgres-databases", headingPlace("A database that was made by hand"));
});

/* ------------------------------------ What one failure costs, and several a day */

const rowsOf = () => within(screen.getByRole("list", { name: "Backups on this server" })).getAllByRole("listitem");

it("says what a backup is without and what nobody tested, and that the rest is saved", async () => {
  body = { ...calmBackups, backups: severalADay, schedule: everySixHours };
  await open();
  const rows = rowsOf().map(text);
  expect(rows[0]).toContain("12 databasesWithout Redis");
  expect(rows[0]).toContain("Not tested");
  expect(rows[1]).not.toContain("Without");
  expect(rows[2]).toContain("Passed");
  expect(rows[4]).toContain("Not testedNot enough room for the test");
  expect(rows[5]).toContain("Passed for 11 of 12Not enough room for the test");
  expect(fact("Last backup")).toBe("Last backupToday, 14:06 UTC12 databases, without Redis, 1.1 GB");
  // The test of the day speaks for the ones after it.
  expect(fact("Restore test")).toBe("Restore testPassedRestored into a closed copy and counted. The backup from today, 02:07 UTC.");
  expect(fact("Automatic backups")).toBe("Automatic backupsEvery 6 hoursNext: today, 20:00 UTC. Change");
  expect(screen.getByText(/6 backups take/)).toHaveTextContent("One of each day is tested.");
  expect(text(document.querySelector(".backup-page > .form-warning") as HTMLElement)).toBe(
    "The last backup is without Redis: it did not run or did not answer. All else is saved. The last one with Redis is from today, 08:05 UTC. Open the logs",
  );
  press("Download the backup of today, 14:06 UTC");
  expect(text(dialog())).toContain("One file for a new server: 12 databases with their users and passwords and the records of Redgres.");
  expect(text(dialog())).toContain("This backup is without Redis: it did not run or did not answer.");
});

it.each<[string, Partial<(typeof backups)[number]>, string]>([
  [
    "two databases",
    {
      missing: [
        { name: "blog", reason: "dump_failed" },
        { name: "crm", reason: "dump_failed" },
      ],
    },
    "blog and crm: they could not be saved.",
  ],
  [
    "a database and Redis",
    { missing: [{ name: "blog", reason: "dump_failed" }], without: [{ part: "redis", reason: "redis_backup_failed" }] },
    "blog, and without Redis: they could not be saved.",
  ],
  ["the records", { without: [{ part: "records", reason: "sqlite_backup_failed" }] }, "the records of Redgres: they could not be read."],
])("says that several could not be saved: %s", async (_what, lacks, words) => {
  body.backups = [{ ...backups[0], ...lacks }];
  await open();
  press("Download the backup of today, 02:41 UTC");
  expect(text(dialog())).toContain(`This backup is without ${words}`);
});

it("offers Redis only from a backup that has it, and from none whose copy did not load", async () => {
  const bad = { ...backups[0], untested: [{ part: "redis", reason: "restore_failed" }] };
  body.backups = [severalADay[0], bad, backups[1]];
  await open();
  expect(text(rowsOf()[1])).toContain("Failed for Redis");
  press("Restore from the backup of today, 14:06 UTC");
  choose("What", "redis");
  expect(within(dialog()).getByLabelText("From")).toHaveValue(backups[1].id);
  expect(within(dialog()).getByLabelText("From")).toHaveTextContent("Today, 02:41 UTC, 11 hours ago, test failed");
  choose("From", bad.id);
  expect(text(dialog())).toContain("The copy of Redis from today, 02:41 UTC did not pass its test. Choose another one.");
  await settle();
});

const short = { free_bytes: 2 * 1024 ** 3, backups_bytes: 0, least_bytes: 1.5 * 1024 ** 3, want_bytes: 2.8 * 1024 ** 3, goes: [backups[1].id] };

it("deletes nothing for a new backup before the owner has read what goes", async () => {
  body.room = short;
  await open();
  press("Back up now");
  expect(sent).toHaveLength(0);
  expect(text(dialog())).toContain("The new backup needs about 2.8 GB, and 2 GB are free. So this one is deleted first:Yesterday, 16:20 UTC, 1.2 GB");
  expect(text(dialog())).toContain("The newest one that passed its test stays");
  expect(within(dialog()).getByRole("button", { name: "Delete and back up" })).toBeDisabled();
  type("Your Redgres password", "owner pw");
  await confirm("Delete and back up");
  expect(sent).toEqual([{ method: "POST", path: "/run", body: { remove: [backups[1].id], owner_password: "owner pw" }, csrf: "csrf" }]);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(nowDoing()).toContain("Backing up");
});

it("backs up without the test when nothing shall go for it", async () => {
  body.room = short;
  await open();
  press("Back up now");
  await confirm("Delete nothing and skip the test");
  expect(sent).toEqual([{ method: "POST", path: "/run", body: {}, csrf: "csrf" }]);
});

it("offers no backup without its test when there is no room for that either", async () => {
  body.room = { ...short, least_bytes: 2.5 * 1024 ** 3, want_bytes: 9 * 1024 ** 3 };
  await open();
  press("Back up now");
  expect(text(dialog())).toContain("The new backup needs about 2.5 GB, and 2 GB are free.");
  expect(text(dialog())).toContain("There is still no room for the restore test then, so the new one is only saved.");
  expect(within(dialog()).queryByRole("button", { name: /skip the test/ })).toBeNull();
});

it("lets the owner choose several backups a day, and says which times that are and how many stay", async () => {
  await open();
  press("Change automatic backups");
  const often = within(dialog()).getByLabelText("How often on such a day");
  expect(often).toHaveTextContent("OnceEvery 12 hoursEvery 6 hoursEvery 4 hoursEvery 3 hoursEvery 2 hoursEvery hour");
  choose("How often on such a day", "6");
  expect(often).toHaveAccessibleDescription(
    /^At 02:30, 08:30, 14:30 and 20:30\. The one at 02:30 is also restored as a test\. Those of the last 2 days all stay, so there are about 8 of 1\.2.GB each\.$/,
  );
  choose("Counted from", "14:00");
  expect(often).toHaveAccessibleDescription(/^At 02:00, 08:00, 14:00 and 20:00\. The one at 14:00/);
  choose("How often on such a day", "1");
  expect(often).toHaveAccessibleDescription(/^24 a day, the first at 00:00\./);
  type("Your Redgres password", "owner pw");
  answer = () => Response.json({ schedule: { ...everyDay, time: "14:00", every: 1, next_at: "2026-12-25T15:00:00Z" }, keep_days: 7 });
  await confirm("Save");
  expect(sent[0].body).toEqual({ enabled: true, days: everyDay.days, time: "14:00", every: 1, keep_days: 7, owner_password: "owner pw" });
  expect(fact("Automatic backups")).toBe("Automatic backupsEvery hourNext: today, 15:00 UTC. Change");
});

it("asks for no password on an address that others can read along", async () => {
  vi.stubGlobal("location", { ...window.location, protocol: "http:", hostname: "203.0.113.7" });
  await open();
  for (const name of ["Download the backup of today, 02:41 UTC", "Upload a backup"]) {
    press(name);
    expect(dialog()).toHaveTextContent("This connection is not encrypted, and the passwords could be read on their way.");
    expect(dialog()).toHaveTextContent("ssh -L 8790:127.0.0.1:8790 root@203.0.113.7");
    expect(dialog().querySelector("input")).toBeNull();
    await confirm("Close");
    await settle(200);
  }
});

/* -------------------------------------------------------- To bring back */

const file = new File(["0123456789".repeat(2)], "redgres-db1-2026-12-14.age");
const nowDoing = () => text(screen.getByRole("region", { name: "What the server does now" }));

it("sends a file in pieces and opens it with its password", async () => {
  answer = ({ method, path }) =>
    method === "PUT"
      ? Response.json({ received_bytes: 20 })
      : path === "/file"
        ? Response.json({ id, received_bytes: 0, piece_bytes: 20 })
        : Response.json({}, { status: 202 });
  await open();
  press("Upload a backup");
  fireEvent.change(within(dialog()).getByLabelText("File"), { target: { files: [file] } });
  type("Password of the file", "the password of the file");
  type("Your Redgres password", "owner pw");
  body.file = { id, name: file.name, size_bytes: 20, received_bytes: 20, state: "opening", done_bytes: 0, failed: "", need_bytes: 0, free_bytes: 0 };
  await confirm("Upload");
  await settle(500);
  expect(sent.map(({ method, path }) => `${method} ${path}`)).toEqual(["POST /file", `PUT /file/${id}?offset=0`, `POST /file/${id}/open`]);
  expect(sent[0].body).toEqual({ name: file.name, size_bytes: 20, begins: btoa("0123456789".repeat(2)) });
  expect(sent[2].body).toEqual({ file_password: "the password of the file", owner_password: "owner pw" });
  expect(nowDoing()).toMatch(/^Checking redgres-db1-2026-12-14\.age/);

  body.file = null;
  body.backups = [...backups, backup(9, "2026-12-14T14:05:00Z", { by: "file", server: "db1", until: "2027-01-01T14:11:00Z", file_bytes: null })];
  await settle(2_000);
  expect(text(screen.getByText(/The file is good/))).toBe("The file is good: 12 databases and Redis from db1, 14 Dec, 14:05 UTC.");
});

it("goes on with a file after the page was loaded again", async () => {
  body.file = { id, name: file.name, size_bytes: 20, received_bytes: 10, state: "sending", done_bytes: 0, failed: "", need_bytes: 0, free_bytes: 0 };
  await open();
  expect(screen.getByText("Choose the same file again, and it goes on where it stopped. What is here is removed after a day.")).toBeInTheDocument();
  press("Choose the file");
  expect(dialog()).toHaveAccessibleName("Go on with this file");
  expect(text(dialog())).toContain("The same backup downloaded a second time is another file, and is uploaded from the beginning.");
  fireEvent.change(within(dialog()).getByLabelText("File"), { target: { files: [new File(["x"], "other.age")] } });
  expect(dialog()).toHaveTextContent("This is another file, so it is uploaded from the beginning.");
  await confirm("Cancel");
  await settle(200);
  // So little is sent again in a moment.
  press("Delete what was uploaded");
  await settle();
  expect(sent).toMatchObject([{ method: "DELETE", path: `/file/${id}` }]);
});

it("asks before hours of sending are deleted, and says how much that was", async () => {
  body.file = {
    id,
    name: file.name,
    size_bytes: 40 * 1024 ** 3,
    received_bytes: 12 * 1024 ** 3,
    state: "sending",
    done_bytes: 0,
    failed: "",
    need_bytes: 0,
    free_bytes: 0,
  };
  await open();
  press("Delete what was uploaded");
  expect(dialog()).toHaveAccessibleName("Delete what was uploaded?");
  expect(text(dialog())).toContain("The server has 12 GB of redgres-db1-2026-12-14.age. To open it later you would have to upload that again.");
  await confirm("Cancel");
  await settle(200);
  expect(sent).toEqual([]);
  press("Delete what was uploaded");
  body.file = null;
  await confirm("Delete");
  expect(sent).toMatchObject([{ method: "DELETE", path: `/file/${id}` }]);
  expect(screen.queryByRole("region", { name: "A file that is not complete" })).toBeNull();
});

it("deletes a file that nothing can be done with without a question", async () => {
  body.file = {
    id,
    name: file.name,
    size_bytes: 12 * 1024 ** 3,
    received_bytes: 12 * 1024 ** 3,
    state: "failed",
    done_bytes: 0,
    failed: "damaged",
    need_bytes: 0,
    free_bytes: 0,
  };
  await open();
  press("Delete what was uploaded");
  await settle();
  expect(sent).toMatchObject([{ method: "DELETE", path: `/file/${id}` }]);
});

it("shows how much of a file the server has checked", async () => {
  body.file = {
    id,
    name: file.name,
    size_bytes: 1_200_000_000,
    received_bytes: 1_200_000_000,
    state: "opening",
    done_bytes: 300_000_000,
    failed: "",
    need_bytes: 0,
    free_bytes: 0,
  };
  await open();
  expect(screen.getByRole("progressbar", { name: "Checked" })).toHaveAttribute("aria-valuenow", "25");
  // How much is done takes the place of the time, which nobody knows after a reload.
  expect(nowDoing()).toMatch(/^Checking redgres-db1-2026-12-14\.age286 MB of 1\.1 GB/);
});

it("has a button of its own for the file, and says beside it which one was chosen", async () => {
  await open();
  press("Upload a backup");
  const opened = vi.spyOn(HTMLInputElement.prototype, "click").mockImplementation(() => {});
  expect(within(dialog()).getByLabelText("File")).not.toBeVisible();
  expect(within(dialog()).getByRole("button", { name: "Choose file" })).toHaveAttribute("data-autofocus");
  fireEvent.click(within(dialog()).getByRole("button", { name: "Choose file" }));
  expect(opened).toHaveBeenCalledTimes(1);
  fireEvent.change(within(dialog()).getByLabelText("File"), { target: { files: [file] } });
  expect(text(dialog())).toContain("Choose another fileredgres-db1-2026-12-14.age, 20 B");
});

it("asks only for the passwords when the whole file is here", async () => {
  body.file = {
    id,
    name: file.name,
    size_bytes: 20,
    received_bytes: 20,
    state: "failed",
    done_bytes: 0,
    failed: "wrong_password",
    need_bytes: 0,
    free_bytes: 0,
  };
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent("This password does not open the file.");
  press("Type it again");
  expect(within(dialog()).queryByLabelText("File")).toBeNull();
  type("Password of the file", "the password of the file");
  type("Your Redgres password", "owner pw");
  await confirm("Open");
  expect(sent).toMatchObject([{ method: "POST", path: `/file/${id}/open` }]);
  expect(nowDoing()).toMatch(/^Checking redgres-db1-2026-12-14\.age/);
});

it.each([
  ["not_a_backup", "This is not a backup file of Redgres."],
  ["damaged", "The file is not complete, or it was changed. Download it again."],
  ["no_space", "There is not enough room: 3 GB are needed, 1 GB is free."],
  ["newer", "A newer version of Redgres made this file. Update this one first."],
  ["differs", "This server has that backup already, and the file holds something else. The one that is here stays."],
])("says why a file was not opened: %s", async (failed, words) => {
  body.file = {
    id,
    name: file.name,
    size_bytes: 20,
    received_bytes: 20,
    state: "failed",
    done_bytes: 0,
    failed,
    need_bytes: 3 * 1024 ** 3,
    free_bytes: 1024 ** 3,
  };
  await open();
  const panel = text(screen.getByRole("region", { name: "What happened last" }));
  expect(panel).toMatch(/^redgres-db1-2026-12-14\.age was not opened\./);
  expect(panel).toContain(words);
});

/** The server that takes `file` in one piece, and says to it what `put` says. */
async function send(put: () => Response) {
  answer = ({ method, path }) =>
    method === "PUT" ? put() : path === "/file" ? Response.json({ id, received_bytes: 0, piece_bytes: 10 }) : Response.json({}, { status: 202 });
  await open();
  press("Upload a backup");
  fireEvent.change(within(dialog()).getByLabelText("File"), { target: { files: [file] } });
  type("Password of the file", "the password of the file");
  type("Your Redgres password", "owner pw");
  body.file = { id, name: file.name, size_bytes: 20, received_bytes: 10, state: "sending", done_bytes: 0, failed: "", need_bytes: 0, free_bytes: 0 };
  await confirm("Upload");
}

it("stops sending without losing what is here, and offers no second file meanwhile", async () => {
  await send(() => {
    throw new TypeError("Failed to fetch");
  });
  expect(screen.getByText("The connection was lost. This goes on by itself when it is back.")).toBeInTheDocument();
  expect(screen.getByRole("progressbar", { name: "Uploaded" })).toHaveAttribute("aria-valuetext", "0 of 20\u00a0B");
  expect(nowDoing()).toMatch(/^Uploading redgres-db1-2026-12-14\.age0 of 20 B/);
  press("Upload a backup");
  expect(button("Upload a backup")).toHaveAttribute("aria-disabled", "true");
  expect(screen.queryByRole("dialog")).toBeNull();
  button("Stop uploading").focus();
  press("Stop uploading");
  await settle();
  await settle();
  expect(sent.map(({ method }) => method)).not.toContain("DELETE");
  expect(text(screen.getByRole("region", { name: "A file that is not complete" }))).toContain("10 of 20 B of redgres-db1-2026-12-14.age are here");
  expect(screen.getByRole("region", { name: "A file that is not complete" })).toHaveFocus();
});

it("says why a file was not sent completely, with the way to what helps", async () => {
  await send(refusal({ code: "conflict", message: "x", fields: { reason: "no_space", need_bytes: String(3 * 1024 ** 3), free_bytes: String(1024 ** 3) } }));
  await settle();
  expect(screen.getByRole("alert")).toHaveTextContent("The file was not uploaded completely.");
  const panel = text(screen.getByRole("region", { name: "A file that is not complete" }));
  expect(panel).toContain("There is not enough room: 3 GB are needed, 1 GB is free. Make room");
  expect(panel).toContain("10 of 20 B of redgres-db1-2026-12-14.age are here. Choose the same file again, and it goes on where it stopped.");
  press("Make room");
  expect(go.onOpenUpdates).toHaveBeenCalledWith("clean");
});

it("lets the owner close what it says about a file that is not on the server any more", async () => {
  await send(refusal({ code: "not_found", message: "x" }, 404));
  body.file = null;
  await settle(1_000);
  expect(screen.getByRole("alert")).toHaveTextContent("The file was not opened.");
  expect(screen.getByText("The server does not have the first part of the file any more.")).toBeInTheDocument();
  // Nothing is there that could be deleted.
  press("Hide this");
  await settle();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(sent.map(({ method }) => method)).not.toContain("DELETE");
});

it("says that a file is good whose backup is in the list already", async () => {
  // Another file was opened a moment ago, and what it says of that one is not about this one.
  body.backups = [...backups, backup(9, "2026-12-14T14:05:00Z", { by: "file", server: "db1", until: "2027-01-01T14:08:00Z", file_bytes: null })];
  body.file = { id, name: file.name, size_bytes: 20, received_bytes: 20, state: "opening", done_bytes: 0, failed: "", need_bytes: 0, free_bytes: 0 };
  await open();
  expect(nowDoing()).toMatch(/^Checking redgres-db1-2026-12-14\.age/);
  body.file = null;
  await settle(2_000);
  expect(text(screen.getByRole("region", { name: "What happened last" }))).toBe(
    "The file is good.This server has the same backup already, so the list stays as it was.",
  );
});

it("does not ask for a file again that is on the server and only had no room", async () => {
  body.file = {
    id,
    name: file.name,
    size_bytes: 20,
    received_bytes: 20,
    state: "failed",
    done_bytes: 0,
    failed: "no_space",
    need_bytes: 3 * 1024 ** 3,
    free_bytes: 1024 ** 3,
  };
  await open();
  press("Open it");
  expect(within(dialog()).queryByLabelText("File")).toBeNull();
  expect(dialog()).toHaveTextContent("is on the server already and does not have to be uploaded again.");
});

/* --------------------------------------- A server that came out of a file */

it("shows a restore that root started with a file, which nobody can stop from here", async () => {
  body.restore = { ...everythingRestored, running: true, ended_at: null, step: "databases", done: 4, total: 12, databases: [] };
  await open();
  const panel = screen.getByRole("region", { name: "What the server does now" });
  expect(text(panel)).toContain("Restoring from a backup file");
  expect(text(panel)).toContain("Restoring the databases, 4 of 12.");
  expect(within(panel).queryByRole("button")).toBeNull();
  body.restore = everythingRestored;
  await settle(2_000);
  expect(screen.getByText("12 databases came back from the backup file.")).toBeInTheDocument();
});

it.each([
  [
    { databases: everythingRestored.databases.map((one) => (one.name === "crm" ? { ...one, failed: "extension_missing" } : one)) },
    "11 databases came back from the backup file.crm did not. Overview says why.",
  ],
  [
    { parts: [{ name: "account", failed: "not_started", detail: "" }] },
    "12 databases came back from the backup file.The account of the old server did not come along. Its password was not typed, or did not fit.",
  ],
  [{ failed: "stopped" }, "The restore was stopped on the server.The window on the server says what became of it."],
  [{ failed: "redis_failed" }, "The restore from the backup file did not work.The window on the server says what became of it."],
])("says how a restore from a file ended (%#)", async (more, says) => {
  body.restore = { ...everythingRestored, ...more };
  await open();
  expect(text(screen.getByRole("region", { name: "What happened last" }))).toContain(says);
});
