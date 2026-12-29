import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  careRun,
  calmStats,
  foreignState,
  quietState,
  redisAndMoreState,
  redisState,
  redisUnknownState,
  redisUsersState,
  running,
  serverNow,
  unseenState,
  waitingPackages,
  waitingState,
} from "../../../e2e/server-data";
import type { UpdatesPart } from "../../nav";
import UpdatesPage from "./UpdatesPage";

type Sent = { action: string; body: Record<string, unknown> | null; csrf: string | null };
let care: { available: boolean; state: object | null; run: object | null };
let away: boolean;
let answer: () => Response;
let sent: Sent[];
let asked: string[];
const reload = vi.fn();
const onNavigate = vi.fn();
const onSelectArticle = vi.fn();
const id = "7".repeat(32);

beforeEach(() => {
  vi.useFakeTimers({ now: serverNow, shouldAdvanceTime: false });
  care = { available: true, state: waitingState, run: null };
  away = false;
  sent = [];
  asked = [];
  answer = () => Response.json({ id }, { status: 202 });
  vi.stubGlobal("location", { ...window.location, reload });
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.includes("/server/stats")) {
      return Response.json(calmStats);
    }
    if (away) {
      throw new TypeError("Failed to fetch");
    }
    if (url.endsWith("/api/v1/backup")) {
      return Response.json({ configured: false });
    }
    const action = url.split("?")[0].split("/server/care")[1]?.slice(1);
    if (init?.method === "POST") {
      const response = answer();
      sent.push({ action, body: init.body ? JSON.parse(String(init.body)) : null, csrf: new Headers(init.headers).get("X-CSRF-Token") });
      return response;
    }
    if (action === "output") {
      return Response.json({ text: "Setting up curl", cut: true });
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
async function open(part: UpdatesPart | null = null) {
  const view = render(<UpdatesPage csrf="csrf" part={part} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />);
  await settle();
  await settle();
  return view;
}
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const section = (name: string | RegExp) => screen.getByRole("region", { name });
/** Answers the dialog with the owner password. */
async function agree(name: string) {
  const dialog = screen.getByRole("dialog");
  fireEvent.change(within(dialog).getByLabelText(/password/i), { target: { value: "owner pw" } });
  fireEvent.click(within(dialog).getByRole("button", { name }));
  await settle();
}

it("answers at the top whether something is waiting", async () => {
  await open();
  expect(screen.getAllByRole("status")[0]).toHaveTextContent("14 updates are waiting, 7 of them for security. The server needs a restart. Looked 3 hours ago.");
  expect(section("Redgres")).toHaveTextContent("1.4.0 is out, released 22 Dec 2026. 1.3.0 is installed");
  expect(section(/^System updates/)).toHaveTextContent("System updates Ubuntu 24.04.3 LTS");
  expect(section(/^System updates/)).toHaveTextContent("One package is held back and stays as it is: ubuntu-pro-client.");
});

it("installs only what the list shows, and what restarts a database only when it was chosen", async () => {
  await open();
  const updates = section(/^System updates/);
  const listed = (name: string | RegExp) => within(within(updates).getByRole("list", { name })).getAllByRole("listitem");
  expect(within(updates).getByRole("list", { name: "Updates" })).not.toHaveTextContent("postgresql-18");
  expect(within(updates).getByRole("checkbox", { name: /the 3 that restart PostgreSQL and Redis/ })).not.toBeChecked();
  expect(listed("Updates that restart PostgreSQL and Redis")).toHaveLength(3);
  expect(within(updates).getByRole("button", { name: "Install 11 updates" })).toBeInTheDocument();

  // What "Security only" leaves out stands right below the choice, before any list, and again in the window.
  const caveat = screen.getByText(
    "PostgreSQL and Docker do not say which of their updates are for security, so “Security only” leaves those out. Install them soon as well.",
  );
  expect(caveat.previousElementSibling).toContainElement(screen.getByRole("radio", { name: "Security only" }));
  fireEvent.click(screen.getByRole("radio", { name: "Security only" }));
  expect(listed("Updates")).toHaveLength(7);
  expect(within(updates).queryByRole("checkbox")).toBeNull();
  press("Install 7 updates");
  expect(screen.getByRole("dialog", { name: "Install 7 updates?" })).toHaveTextContent("No database goes down");
  expect(screen.getByRole("dialog")).toHaveTextContent("PostgreSQL and Docker are not part of it.");
  press("Cancel");

  fireEvent.click(screen.getByRole("radio", { name: "All updates" }));
  fireEvent.click(within(updates).getByRole("checkbox"));
  press("Install 14 updates");
  expect(screen.getByRole("dialog")).toHaveTextContent("PostgreSQL and Redis are away for up to a minute.");
  expect(screen.getByRole("dialog")).not.toHaveTextContent("not part of it");
  await agree("Install 14 updates");
  expect(sent).toEqual([{ action: "update", csrf: "csrf", body: { plan: waitingState.plan, scope: "all", databases: true, owner_password: "owner pw" } }]);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(section("What the server does now")).toHaveTextContent("Installing updates");
});

it("says of one database that goes down what that means", async () => {
  care.state = { ...waitingState, packages: waitingPackages.filter(({ name }) => name === "postgresql-18"), package_count: 1, security_count: 0 };
  await open();
  expect(screen.getAllByRole("status")[0]).toHaveTextContent("1 update is waiting. The server needs a restart.");
  expect(screen.getByText("PostgreSQL does not say which of its updates are for security. Install them soon as well.")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("checkbox", { name: /the one that restarts PostgreSQL/ }));
  press("Install 1 update");
  expect(screen.getByRole("dialog")).toHaveTextContent("All databases are away for some seconds, also through PgBouncer.");
});

it("offers the patch of Redis on its own, and says that its keys and users stay", async () => {
  care.state = redisState;
  await open();
  expect(screen.getAllByRole("status")[0]).toHaveTextContent("1 security update is waiting.");
  const updates = section(/^System updates/);
  expect(updates).toHaveTextContent("The system also installs security updates by itself, but not the one of Redis.");
  expect(within(updates).queryByRole("radio")).toBeNull();
  expect(within(updates).getByRole("list", { name: "Updates that restart Redis" })).toHaveTextContent("Redis8.2.9 to →8.2.13Security");
  expect(within(updates).getByRole("button", { name: "Install updates" })).toBeDisabled();
  fireEvent.click(
    within(updates).getByRole("checkbox", {
      name: /^Also the one that restarts Redis ?It is the patch that this Redgres was tested with\. Redis is away while it starts again and loads its data: some seconds, or longer when it holds many GB\. Its keys and users stay/,
    }),
  );
  press("Install 1 update");
  expect(screen.getByRole("dialog")).toHaveTextContent(
    "Exactly the versions on this page are installed. Redis is away while it starts again and loads its data: some seconds, or longer when it holds many GB. Its keys and users stay, and applications have to connect again.",
  );
  await agree("Install 1 update");
  expect(sent[0].body).toMatchObject({ plan: redisState.plan, scope: "all", databases: true });
});

it("puts the patch of Redis among the others that restart a database", async () => {
  care.state = redisAndMoreState;
  await open();
  const box = screen.getByRole("checkbox", { name: /the 4 that restart PostgreSQL and Redis/ });
  expect(box.parentElement).toHaveTextContent(
    "They are away for up to a minute while the packages are installed. Applications have to connect again. Redis gets the patch that this Redgres was tested with. Redis takes longer when it holds many GB, because it loads its data. Its keys and users stay.",
  );
  fireEvent.click(box);
  press("Install 15 updates");
  expect(screen.getByRole("dialog")).toHaveTextContent("PostgreSQL and Redis are away for up to a minute.");
  expect(screen.getByRole("dialog")).toHaveTextContent("Redis takes longer when it holds many GB, because it loads its data. Its keys and users stay.");
  press("Cancel");
  // It says what it is for, unlike PostgreSQL.
  fireEvent.click(screen.getByRole("radio", { name: "Security only" }));
  expect(screen.getByRole("checkbox", { name: /the one that restarts Redis/ })).toBeChecked();
  expect(screen.getByRole("button", { name: "Install 8 updates" })).toBeInTheDocument();
});

it("tells why a Redis that somebody has changed is left alone, apart from the packages", async () => {
  care.state = { ...waitingState, held_back: ["Redis", "ubuntu-pro-client"] };
  const { unmount } = await open();
  const said = /Redis has a newer version, which Redgres does not install: the container is not as the installer made it/;
  expect(screen.getByText(said)).toBeInTheDocument();
  expect(section(/^System updates/)).toHaveTextContent("One package is held back and stays as it is: ubuntu-pro-client.");
  unmount();
  care.state = { ...quietState, held_back: ["Redis"] };
  await open();
  expect(screen.getByText(said)).toBeInTheDocument();
  expect(section(/^System updates/)).not.toHaveTextContent("held back");
  expect(screen.getAllByRole("status")[0]).toHaveTextContent("The system is up to date, but Redis is not.");
  press("What to do");
  expect(onSelectArticle).toHaveBeenCalledWith("updates", "doc-if-something-does-not-work");
});

it("never says that all is up to date when Redis did not answer", async () => {
  care.state = redisUnknownState;
  const { unmount } = await open();
  expect(screen.getAllByRole("status")[0]).toHaveTextContent("The system is up to date. Whether Redis needs an update is not known. Looked");
  const updates = section(/^System updates/);
  expect(updates).toHaveTextContent("Every package is up to date.");
  expect(updates).toHaveTextContent("Whether Redis needs an update is not known: it did not answer, or it does not run. Look again in a moment.");
  expect(updates).not.toHaveTextContent("newer version");
  press("What to do");
  expect(onSelectArticle).toHaveBeenCalledWith("updates", "doc-if-something-does-not-work");
  unmount();
  // Also below other updates, where the first line counts only those.
  care.state = { ...waitingState, redis_unknown: true };
  await open();
  expect(section(/^System updates/)).toHaveTextContent("Whether Redis needs an update is not known");
});

it("says what a restart does to a Redis that keeps its users in memory, whatever restarts it", async () => {
  care.state = redisUsersState;
  await open();
  const updates = section(/^System updates/);
  expect(updates).toHaveTextContent("Redis has a newer version, which has to wait: this Redis keeps its users only in memory, and a restart deletes them.");
  expect(updates).not.toHaveTextContent("not as the installer made it");
  const warned = async (opener: string, confirm = opener) => {
    press(opener);
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("A restart deletes all of them except default");
    expect(dialog).not.toHaveTextContent("users stay");
    fireEvent.change(within(dialog).getByLabelText(/password/i), { target: { value: "owner pw" } });
    expect(within(dialog).getByRole("button", { name: confirm })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "Restart Redis without its users" }));
    expect(within(dialog).getByRole("button", { name: confirm })).toBeEnabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await settle();
  };
  await warned("Restart Redis");
  await warned("Restart the server");
  fireEvent.click(screen.getByRole("checkbox", { name: /Also the one that restarts Redis/ }));
  await warned("Install 1 update");
  expect(sent).toEqual([]);
});

it("looks once by itself after an upgrade, and goes on telling how that went", async () => {
  const upgraded = careRun({ action: "upgrade", version: "1.4.0" });
  care = { available: true, state: { ...quietState, outdated: true }, run: upgraded };
  await open();
  expect(sent).toEqual([{ action: "check", csrf: "csrf", body: null }]);
  expect(screen.getByText(/Looking for updates/)).toBeInTheDocument();
  expect(section("Last action")).toHaveTextContent("Redgres 1.4.0 is installed.");
  care = { available: true, state: { ...redisState, release: quietState.release }, run: careRun({ id: "8".repeat(32), action: "check" }) };
  await settle(2500);
  expect(screen.getAllByRole("status")[0]).toHaveTextContent("1 security update is waiting.");
  expect(section("Last action")).toHaveTextContent("Redgres 1.4.0 is installed.");
  // Whoever looks again has seen it.
  press("Look again");
  await settle();
  expect(sent).toHaveLength(2);
  expect(screen.queryByRole("region", { name: "Last action" })).toBeNull();
});

it("does not ask for ever when the look by itself does not work", async () => {
  care.state = { ...quietState, outdated: true };
  answer = () => Response.json({ error: { code: "operation_in_progress", message: "No." } }, { status: 409 });
  await open();
  await settle(60_000);
  expect(sent).toHaveLength(1);
  expect(screen.getAllByRole("status")[0]).toHaveTextContent("The system is up to date. Whether Redis needs an update is not known.");
  expect(section(/^System updates/)).toHaveTextContent("Whether Redis needs an update is not known: no look has worked since Redgres was upgraded.");
  // Nobody has pressed anything, so there is nothing to answer.
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByRole("button", { name: "Look again" })).not.toHaveAttribute("aria-disabled");
});

it("shows a long list in part, all of it when asked, and folds it again", async () => {
  await open();
  const list = () => within(screen.getByRole("list", { name: "Updates" })).getAllByRole("listitem");
  expect(list()).toHaveLength(8);
  screen.getByRole("button", { name: "Show 3 more" }).focus();
  press("Show 3 more");
  expect(list()).toHaveLength(11);
  const fold = screen.getByRole("button", { name: "Show fewer" });
  expect(fold).toHaveFocus();
  expect(fold).toHaveAttribute("aria-expanded", "true");
  press("Show fewer");
  expect(list()).toHaveLength(8);
  expect(screen.getByRole("button", { name: "Show 3 more" })).toHaveFocus();
});

it("goes back to a list that was folded from far below, and never scrolls for a new list", async () => {
  const scrolled = vi.fn();
  Element.prototype.scrollIntoView = scrolled;
  const place = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue(new DOMRect(0, -900, 600, 400));
  await open();
  care.state = { ...waitingState, plan: "3".repeat(32) };
  act(() => void document.dispatchEvent(new Event("visibilitychange")));
  await settle();
  press("Show 3 more");
  expect(scrolled).not.toHaveBeenCalled();
  press("Show fewer");
  expect(scrolled.mock.contexts).toEqual([screen.getByRole("list", { name: "Updates" })]);
  place.mockRestore();
  // @ts-expect-error jsdom has none
  delete Element.prototype.scrollIntoView;
});

it("does not promise a number when the list was cut", async () => {
  care.state = { ...waitingState, package_count: 812 };
  await open();
  expect(screen.getByRole("button", { name: "Install the updates" })).toBeInTheDocument();
  // Said before the list, not after the last of 500 rows.
  const cut = screen.getByText(`The list shows the first ${waitingPackages.length} of 812 updates.`);
  expect(cut.compareDocumentPosition(screen.getByRole("list", { name: "Updates" }))).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
});

it("cleans up what is there and chosen, and nothing that is empty", async () => {
  await open();
  const clean = section("Clean-up");
  expect(within(clean).getByRole("checkbox", { name: "Old images" })).toBeDisabled();
  expect(within(clean).getByRole("checkbox", { name: "Old images" })).not.toBeChecked();
  press("Show 6 packages");
  expect(within(clean).getByText("libllvm17t64")).toBeInTheDocument();
  fireEvent.click(within(clean).getByRole("checkbox", { name: "Downloaded packages" }));
  press("Clean up 1.3\u00a0GB");
  expect(screen.getByRole("dialog")).toHaveTextContent("Unused packages are removed. Nothing goes down");
  await agree("Clean up 1.3\u00a0GB");
  expect(sent[0].body).toEqual({ plan: waitingState.plan, parts: ["packages"], owner_password: "owner pw" });
});

it("restarts one service or the server, and says which of them wait for it", async () => {
  await open();
  const list = section("Restart");
  expect(
    within(list)
      .getAllByRole("heading", { level: 3 })
      .map((heading) => heading.textContent),
  ).toEqual(["PostgreSQL", "PgBouncer", "Redis", "Tunnel", "Redgres", "The server"]);
  expect(within(list).getByRole("heading", { name: "PgBouncer" }).parentElement).toHaveTextContent("still runs the version from before an update");
  expect(list).toHaveTextContent("An update waits for a restart: linux-image-6.8.0-51-generic and linux-base.");
  press("Restart Redis");
  await agree("Restart Redis");
  expect(sent[0]).toMatchObject({ action: "restart", body: { service: "redis" } });
});

it("says at PostgreSQL that settings wait for its restart, and an update before that", async () => {
  const about = () => within(section("Restart")).getByRole("heading", { name: "PostgreSQL" }).parentElement;
  await open();
  expect(about()).not.toHaveTextContent("wait");
  cleanup();
  care.state = { ...waitingState, settings_wait: true };
  await open();
  expect(about()).toHaveTextContent("Some of its settings wait for a restart.");
  expect(section("Restart").textContent?.match(/settings wait/g)).toHaveLength(1);
  cleanup();
  care.state = { ...waitingState, settings_wait: true, restart_needed: ["postgresql"] };
  await open();
  expect(about()).toHaveTextContent("still runs the version from before an update");
  expect(about()).not.toHaveTextContent("settings wait");
});

it("follows an action to its end, with the output, and offers nothing else meanwhile", async () => {
  care.run = running({ action: "update", step: "downloading" });
  await open();
  const now = section("What the server does now");
  expect(now).toHaveTextContent("Installing updates1:24");
  expect(within(now).getByRole("status")).toHaveTextContent("Loading the updates.");
  expect(screen.getByRole("button", { name: "Install 11 updates" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Restart the server" })).toBeDisabled();
  press("Show the output");
  await settle();
  expect(screen.getByLabelText("Output")).toHaveTextContent("… the start is left out … Setting up curl");

  care = { available: true, state: quietState, run: careRun({ updated: 11 }) };
  await settle(2000);
  const last = section("Last action");
  expect(within(last).getByRole("status")).toHaveTextContent("11 updates installed.");
  expect(last).toHaveTextContent("24 Dec 2026, 10:41 UTC, took 1 minute");
  expect(screen.getByText("Every package is up to date.")).toBeInTheDocument();
  // Only the first question was the owner's. The others do not keep the session alive.
  expect(asked[0]).toBe("care");
  expect(asked.slice(1).length).toBeGreaterThan(0);
  expect(asked.slice(1).every((url) => url === "care?live=1")).toBe(true);
  asked = [];
  await settle(20_000);
  expect(asked.length).toBeLessThan(2);
});

it("waits while the server restarts, says so, and shows the result when it is back", async () => {
  await open();
  press("Restart the server");
  await agree("Restart the server");
  away = true;
  await settle(4000);
  expect(section("What the server does now")).not.toHaveTextContent("away");
  await settle(8000);
  expect(section("What the server does now")).toHaveTextContent("The console is away, as expected. This page waits and comes back by itself.");
  await settle(300_000);
  expect(section("What the server does now")).toHaveTextContent("silent for five minutes");
  away = false;
  care.run = careRun({ action: "reboot" });
  await settle(2000);
  expect(section("Last action")).toHaveTextContent("The server was restarted and is back.");
});

it("loads the new console after an upgrade that worked, and stays after one that did not", async () => {
  care.run = running({ action: "upgrade", version: "1.4.0" });
  const { unmount } = await open();
  care.run = careRun({ action: "upgrade", version: "1.4.0", failed: "upgrade_failed" });
  await settle(2000);
  expect(screen.getByRole("alert")).toHaveTextContent("Upgrading Redgres to 1.4.0 did not work");
  expect(section("Last action")).toHaveTextContent("the one from before runs again");
  expect(reload).not.toHaveBeenCalled();
  unmount();

  care.run = running({ action: "upgrade", version: "1.4.0" });
  await open();
  care = { ...care, state: { ...quietState, outdated: true }, run: careRun({ action: "upgrade", version: "1.4.0" }) };
  await settle(2000);
  expect(reload).toHaveBeenCalledTimes(1);
  // The page that loads now looks again, not this one.
  expect(sent).toEqual([]);
});

it("leads on from a failure", async () => {
  care.run = careRun({ action: "restart", service: "postgresql", failed: "service_failed" });
  const { unmount } = await open();
  press("Open the logs");
  expect(onNavigate).toHaveBeenCalledWith("logs");
  unmount();
  care.run = careRun({ action: "restart", service: "redis", failed: "redis_data" });
  const redis = await open();
  press("How to do both");
  expect(onSelectArticle).toHaveBeenCalledWith("redis-restart", "doc-if-redis-cannot-read-its-data");
  redis.unmount();
  care.run = careRun({ failed: "not_started" });
  await open();
  expect(screen.getByRole("button", { name: "Copy the command that starts the helper" })).toBeInTheDocument();
  // Nothing ran, so there is no output and no duration.
  expect(screen.queryByRole("button", { name: "Show the output" })).toBeNull();
  expect(section("Last action")).not.toHaveTextContent("took");
});

it("leads to the clean-up from a full disk, also when that is long ago", async () => {
  for (const ended_at of [careRun({}).ended_at, "2026-12-20T10:02:00Z"]) {
    care.run = careRun({ failed: "no_space", started_at: "2026-12-20T10:00:00Z", ended_at });
    const { unmount } = await open();
    const heading = within(section("Clean-up")).getByRole("heading");
    const scrolled = vi.fn();
    heading.scrollIntoView = scrolled;
    press("Go to clean-up");
    expect(heading).toHaveFocus();
    expect(scrolled).toHaveBeenCalledWith({ block: "start" });
    unmount();
  }
});

it("opens at the part that another page led to, once the server has answered", async () => {
  const scrolled = vi.fn();
  Element.prototype.scrollIntoView = scrolled;
  render(<UpdatesPage csrf="csrf" part="restart" onNavigate={onNavigate} onSelectArticle={onSelectArticle} />);
  // Until then the focus is at the top of the page, not lost.
  expect(screen.getByRole("heading", { level: 1 })).toHaveFocus();
  await settle();
  await settle();
  expect(within(section("Restart")).getByRole("heading", { level: 2 })).toHaveFocus();
  expect(scrolled.mock.contexts).toContain(within(section("Restart")).getByRole("heading", { level: 2 }));
  // @ts-expect-error jsdom has none
  delete Element.prototype.scrollIntoView;
});

it("keeps an old result small, at the end of the page", async () => {
  care.run = careRun({ started_at: "2026-12-20T10:00:00Z", ended_at: "2026-12-20T10:02:00Z", updated: 3 });
  await open();
  const last = section("Last action");
  expect(last).toHaveTextContent("3 updates installed.20 Dec 2026, 10:02 UTC, took 2 minutes");
  expect(within(last).queryByRole("status")).toBeNull();
  expect(last.compareDocumentPosition(section("Restart"))).toBe(Node.DOCUMENT_POSITION_PRECEDING);
});

it("looks for updates without a password, also before anybody has looked", async () => {
  care.state = null;
  await open();
  expect(screen.getByText(/Nobody has looked for updates yet/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Restart the server" })).toBeEnabled();
  press("Look now");
  await settle();
  expect(sent).toEqual([{ action: "check", csrf: "csrf", body: null }]);
  expect(screen.getByRole("button", { name: "Look now" })).toHaveAttribute("aria-disabled", "true");
  expect(screen.getByText(/Looking for updates/)).toBeInTheDocument();
  care = { available: true, state: quietState, run: careRun({ action: "check" }) };
  await settle(2500);
  expect(screen.getByText(/Everything is up to date/)).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "Last action" })).toBeNull();
});

it("tells a look that failed, with what the look before it found", async () => {
  care.state = { ...waitingState, failed: "offline" };
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent(
    "The last look got no answer from the package servers, or a package source of this server is broken. Look again, and the output names it.",
  );
  // The daily look keeps no output.
  expect(screen.queryByRole("button", { name: "Show the output" })).toBeNull();
  expect(screen.getByRole("alert")).toHaveTextContent("What stands below is from 24 Dec 2026, 07:30 UTC.");
  expect(screen.getByRole("button", { name: "Install 11 updates" })).toBeEnabled();
});

it("leads from a look that got no answer to the output that names the source", async () => {
  care = { available: true, state: { ...waitingState, failed: "offline" }, run: careRun({ action: "check", failed: "offline" }) };
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent("or a package source of this server is broken. The output names it.");
  fireEvent.click(screen.getByRole("button", { name: "Show the output" }));
  await settle();
  expect(screen.getByLabelText("Output")).toHaveTextContent("Setting up curl");
});

it("does not call a server up to date that could never be looked at", async () => {
  care.state = unseenState;
  await open();
  expect(screen.getAllByRole("status")[0]).toHaveTextContent(/^What this server needs is not known yet\.$/);
  expect(screen.getByRole("alert")).toHaveTextContent(
    /^The last look got no answer from the package servers, or a package source of this server is broken\. Look again, and the output names it\.$/,
  );
  expect(screen.queryByRole("region", { name: /System updates/ })).toBeNull();
  expect(screen.getByRole("button", { name: "Look now" })).toBeEnabled();
  expect(screen.getByRole("button", { name: "Restart the server" })).toBeEnabled();
});

it("tells a look that was cut off, for as long as it is news", async () => {
  care.run = careRun({ action: "check", failed: "interrupted" });
  const { unmount } = await open();
  expect(section("Last action")).toHaveTextContent("Looking for updates did not work");
  unmount();
  care.run = careRun({ action: "check", failed: "interrupted", ended_at: "2026-12-20T08:00:00Z" });
  await open();
  expect(screen.queryByRole("region", { name: "Last action" })).toBeNull();
});

it("still upgrades Redgres and restarts on a system whose packages it does not know", async () => {
  care.state = foreignState;
  await open();
  expect(section(/^System updates/)).toHaveTextContent("Redgres cannot install the updates of this system");
  expect(screen.queryByRole("region", { name: "Clean-up" })).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByText(/up to date/)).toBeNull();
  expect(screen.getByRole("button", { name: "Upgrade to 1.4.0" })).toBeEnabled();
  expect(screen.getByRole("button", { name: "Restart PostgreSQL" })).toBeEnabled();
});

it("leads to its own Restart when other settings kept PostgreSQL from loading a library", async () => {
  care.run = careRun({ action: "extension-load", extension: "pg_stat_statements", failed: "preload_refused" });
  await open();
  const last = screen.getByRole("region", { name: "Last action" });
  expect(last).toHaveTextContent("PostgreSQL did not restart, and nothing was changed.");
  fireEvent.click(within(last).getByRole("button", { name: "Go to Restart" }));
  expect(screen.getByRole("heading", { name: "Restart" })).toHaveFocus();
});

it("says how to add the helper where it is missing, and offers nothing that cannot work", async () => {
  care = { available: false, state: null, run: null };
  await open();
  expect(screen.getByText(/upgrade\.sh/).closest("code")).toHaveTextContent("--repair");
  expect(screen.queryByRole("button", { name: /Restart|Install|Look/ })).toBeNull();
  press("with commands on the server");
  expect(onSelectArticle).toHaveBeenCalledWith("updates", "doc-the-same-with-commands");
});

it("keeps asking a server that does not answer", async () => {
  away = true;
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent("The server does not answer. This page keeps asking.");
  away = false;
  await settle(2000);
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByRole("button", { name: "Install 11 updates" })).toBeInTheDocument();
});

it("says that it goes on asking also when the server has an error of its own", async () => {
  const known = care;
  care = { error: { code: "dependency_unavailable", message: "Redgres could not find out what is waiting on this server" } } as never;
  await open();
  expect(screen.getByRole("alert")).toHaveTextContent(/^Redgres could not find out what is waiting on this server\. This page keeps asking\.$/);
  care = known;
  await settle(2000);
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByRole("button", { name: "Install 11 updates" })).toBeInTheDocument();
});

it("keeps the dialog open with the reason when the server refuses", async () => {
  await open();
  const refuse = (status: number, code: string, headers?: Record<string, string>) => {
    answer = () => Response.json({ error: { code, message: "No." } }, { status, headers });
  };
  press("Restart Redis");
  refuse(403, "reauth_required");
  await agree("Restart Redis");
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByRole("alert")).toHaveTextContent(/password/i);
  expect(within(dialog).getByLabelText(/password/i)).toHaveValue("");

  refuse(503, "dependency_unavailable");
  await agree("Restart Redis");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("No.");

  refuse(409, "conflict");
  asked = [];
  await agree("Restart Redis");
  expect(within(dialog).getByRole("alert")).toHaveTextContent("Something changed since you opened this page.");
  await settle();
  expect(asked).toEqual(["care"]);
  fireEvent.change(within(dialog).getByLabelText(/password/i), { target: { value: "again" } });
  expect(within(dialog).getByRole("button", { name: "Restart Redis" })).toBeDisabled();
});

it("counts down after too many wrong passwords", async () => {
  await open();
  press("Restart Redis");
  answer = () => Response.json({ error: { code: "rate_limited", message: "Too many tries." } }, { status: 429, headers: { "Retry-After": "90" } });
  await agree("Restart Redis");
  expect(within(screen.getByRole("dialog")).getByRole("alert")).toHaveTextContent(/1:30|90/);
  expect(within(screen.getByRole("dialog")).getByRole("button", { name: "Restart Redis" })).toBeDisabled();
});
