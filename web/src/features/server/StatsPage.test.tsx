import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  calmHistory,
  calmStats,
  careRun,
  emptyHistory,
  foreignState,
  freshHistory,
  hiddenStats,
  quietState,
  running,
  serverNow,
  smallHistory,
  smallStats,
  unseenState,
  waitingState,
} from "../../../e2e/server-data";
import StatsPage from "./StatsPage";

let stats: object;
let history: object;
let care: object;
let sent: { url: string; body: unknown }[];
let away: boolean;
let storage: object | null;
let refuse: (() => Response) | null;
const onNavigate = vi.fn();
const onOpenUpdates = vi.fn();
const onSelectArticle = vi.fn();
const onOpenSettings = vi.fn();

beforeEach(() => {
  vi.useFakeTimers({ now: serverNow });
  stats = calmStats;
  history = calmHistory;
  care = { available: true, state: waitingState, run: null };
  sent = [];
  away = false;
  storage = { logs: { limit_mb: 1024 }, audit: {} };
  refuse = null;
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    if (away) {
      throw new TypeError("Failed to fetch");
    }
    const url = String(input);
    if (init?.method === "POST") {
      const body = init.body ? JSON.parse(String(init.body)) : null;
      sent.push({ url, body });
      if (refuse) {
        return refuse();
      }
      care = { ...care, run: running({ action: url.split("/").pop(), parts: body?.parts, step: "removing" }) };
      return Response.json({ id: "7".repeat(32) }, { status: 202 });
    }
    if (url.includes("/server/care")) {
      return Response.json(care);
    }
    if (url.endsWith("/api/v1/storage")) {
      return storage ? Response.json(storage) : new Response("", { status: 503 });
    }
    return Response.json(String(input).endsWith("/history") ? history : { ...stats, at: new Date().toISOString() });
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const page = () => (
  <StatsPage csrf="csrf" onNavigate={onNavigate} onOpenUpdates={onOpenUpdates} onSelectArticle={onSelectArticle} onOpenSettings={onOpenSettings} />
);
const settle = (time = 0) => act(() => vi.advanceTimersByTimeAsync(time));
async function open() {
  const view = render(page());
  await settle();
  return view;
}
const row = (name: string | RegExp) => screen.getByRole("rowheader", { name }).closest("tr") as HTMLElement;

it("says what the logs may take of the disk, and leads to that limit", async () => {
  await open();
  await settle();
  const disks = screen.getByRole("heading", { name: "Disk space" }).closest("section") as HTMLElement;
  expect(disks).toHaveTextContent(/Server logs may take up to 1\sGB of it\./);
  fireEvent.click(within(disks).getByRole("button", { name: "Change the limit" }));
  expect(onOpenSettings).toHaveBeenCalledExactlyOnceWith("records");
});

it("says nothing about the logs when their limit is not known", async () => {
  storage = null;
  await open();
  expect(screen.getByRole("heading", { name: "Disk space" })).toBeInTheDocument();
  expect(screen.queryByText(/Server logs may take/)).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("says how the server is doing before anything else, and what uses it", async () => {
  await open();
  expect(screen.getByText("db-1 has been running for 41 days. Nothing is running out.")).toBeInTheDocument();
  expect(screen.queryByText(/form-warning/)).toBeNull();
  expect(row(/^PostgreSQL/)).toHaveTextContent("PostgreSQL27 processes6.8%1.2 GB");
  expect(row(/^Everything else/)).toHaveTextContent("The system and other programs");
  expect(screen.getByText("41.3 GB free").parentElement).toHaveTextContent("of 78.2 GB");
  expect(screen.getByText("0.42, 0.31, 0.20")).toBeInTheDocument();
});

it("shows one moment in all charts with the arrow keys, says it in words, and goes back to now", async () => {
  const { container } = await open();
  const slider = screen.getByRole("slider", { name: "Moment" });
  expect(slider).toHaveAttribute("aria-valuetext", "Now");
  expect(container.querySelectorAll(".track-moment")).toHaveLength(0);

  fireEvent.keyDown(slider, { key: "PageDown" });
  expect(slider).toHaveAttribute("aria-valuenow", "-5");
  expect(slider.getAttribute("aria-valuetext")).toMatch(
    /^10:37:0\d UTC\. Processor \d+% busy\. Memory \d+% used\. Network [\d.]+ KB\/s received, [\d.]+ MB\/s sent\. Disk activity [\d.]+ KB\/s read, [\d.]+ [KM]B\/s written\.$/,
  );
  expect(container.querySelectorAll(".track-moment")).toHaveLength(4);
  expect(screen.getByText("5 minutes ago")).toBeInTheDocument();

  fireEvent.keyDown(slider, { key: "Home" });
  expect(slider).toHaveAttribute("aria-valuenow", "-60");
  fireEvent.keyDown(slider, { key: "ArrowLeft" });
  expect(slider).toHaveAttribute("aria-valuenow", "-60");
  fireEvent.keyDown(slider, { key: "Escape" });
  expect(slider).toHaveAttribute("aria-valuetext", "Now");
  // A key that means something else is left alone.
  expect(fireEvent.keyDown(slider, { key: "Tab" })).toBe(true);
});

it("tells a screen reader nothing while the numbers go on", async () => {
  await open();
  const live = () => screen.getAllByRole("status").map((status) => status.textContent);
  const before = live();
  await settle(20_000);
  expect(live()).toEqual(before);
  expect(screen.getByRole("slider")).toHaveAttribute("aria-valuetext", "Now");
});

it("can be paused, and goes on", async () => {
  await open();
  fireEvent.click(screen.getByRole("button", { name: "Live. Stop showing new numbers" }));
  stats = { ...calmStats, cpu: { ...calmStats.cpu, percent: 77 } };
  await settle(10_000);
  expect(screen.queryByText("77%")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Paused. Go on showing new numbers" }));
  await settle();
  expect(screen.getByText("77%")).toBeInTheDocument();
});

it("says since when there is no answer, and comes back by itself", async () => {
  await open();
  away = true;
  await settle(2000);
  expect(screen.getByText("No answer from the server since 10:42:08 UTC. This page keeps asking.")).toBeInTheDocument();
  expect(screen.getByRole("status")).toHaveTextContent("The server does not answer.");
  away = false;
  await settle(5000);
  expect(screen.queryByText(/No answer/)).toBeNull();
});

it("has a place for everything before the first answer, and says when there is none", async () => {
  away = true;
  render(page());
  expect(screen.getByRole("status")).toHaveTextContent("Loading the stats of this server.");
  expect(screen.getByRole("heading", { name: "Processor" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: /^Live/ })).toBeDisabled();
  await settle();
  expect(screen.getByText("The stats of this server are unavailable. This page keeps asking.")).toBeInTheDocument();
});

it("names what runs out on a small server, and leads to what helps", async () => {
  stats = smallStats;
  history = smallHistory;
  await open();
  const problems = [...document.querySelectorAll(".form-warning")].map((problem) => problem.textContent);
  expect(problems).toEqual([
    "Redis is not running. Restart it",
    "Only 3% of the disk is free. PostgreSQL stops when its disk is full. Make room",
    "The memory is almost used up. When it is, Linux ends a program, and often that is PostgreSQL. What to do",
    "The processor has been busy for five minutes without a break. What to do",
  ]);
  expect(screen.queryByText(/Nothing is running out/)).toBeNull();
  expect(row(/^Redis/)).toHaveTextContent("Not running");
  fireEvent.click(screen.getByRole("button", { name: "Restart it" }));
  expect(onOpenUpdates).toHaveBeenCalledWith("restart");
  fireEvent.click(screen.getAllByRole("button", { name: "What to do" })[0]);
  expect(onSelectArticle).toHaveBeenCalledWith("server-health", "doc-memory");
  expect(screen.getByRole("heading", { name: "/mnt/volume_fra1_customer_backups" })).toBeInTheDocument();
});

const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));

it("leaves the memory alone when a full disk needs room", async () => {
  stats = smallStats;
  await open();
  press("Make room");
  await settle();
  const dialog = screen.getByRole("dialog", { name: "Free up memory and disk?" });
  expect(within(dialog).getByRole("checkbox", { name: "Memory" })).not.toBeChecked();
  expect(within(dialog).getByRole("checkbox", { name: "Downloaded packages" })).toBeChecked();
  expect(dialog).toHaveTextContent("Memory is left out, because it makes no room on the disk.");
  press("Cancel");
  // The same window from the top of the page has all of it.
  press("Free up space");
  await settle();
  expect(screen.getByRole("checkbox", { name: "Memory" })).toBeChecked();
  expect(screen.getByRole("dialog")).not.toHaveTextContent("left out, because");
});

it("leads from a full disk that a clean-up cannot help to what does", async () => {
  stats = { ...calmStats, disks: [{ ...calmStats.disks[0], mount: "/mnt/data", free_bytes: 0 }] };
  await open();
  expect(screen.getByText(/of the disk at \/mnt\/data is free/)).toHaveTextContent("What to do");
  press("What to do");
  expect(onSelectArticle).toHaveBeenCalledWith("disk-space", "doc-if-the-disk-is-full");
});

it("shows what is there now when the server has changed, and asks once more", async () => {
  await open();
  press("Free up space");
  await settle();
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveTextContent("Looked at the disk 3 hours ago.");
  const password = () => within(dialog).getByLabelText<HTMLInputElement>("Your Redgres password");
  const confirm = within(dialog).getByRole("button", { name: "Free up" });
  fireEvent.click(within(dialog).getByRole("checkbox", { name: "Memory" }));
  fireEvent.change(password(), { target: { value: "owner pw" } });
  refuse = () => Response.json({ error: { code: "conflict", message: "Not what the server needs any more." } }, { status: 409 });
  care = {
    ...care,
    state: {
      ...waitingState,
      at: new Date().toISOString(),
      plan: "9".repeat(32),
      clean: waitingState.clean.map((part) =>
        part.part === "downloads"
          ? { ...part, bytes: 0, count: 0, items: null }
          : part.part === "packages"
            ? { ...part, bytes: 2.1 * 1024 ** 3 }
            : part.part === "crashes"
              ? { ...part, bytes: 5 * 1024 ** 2, count: 2, items: ["a.crash", "b.crash"] }
              : part,
      ),
    },
  };
  fireEvent.click(confirm);
  await settle();
  await settle();
  expect(within(dialog).getByRole("alert")).toHaveTextContent("Something changed on the server. Look at the sizes again and confirm once more.");
  const rowOf = (name: string) => within(dialog).getByRole("checkbox", { name }).closest("li");
  expect(rowOf("Downloaded packages")).toHaveTextContent(/Nothing.*was 412 MB$/);
  expect(within(dialog).getByRole("checkbox", { name: "Downloaded packages" })).not.toBeChecked();
  expect(rowOf("Unused packages")).toHaveTextContent(/2\.1 GB.*was 1\.3 GB$/);
  expect(rowOf("Crash reports")).toHaveTextContent(/5 MB.*new$/);
  expect(rowOf("Memory")).not.toHaveTextContent("was");
  // What was left out stays out, and the password is needed again. The reader is at the new list.
  expect(within(dialog).getByRole("checkbox", { name: "Memory" })).not.toBeChecked();
  expect(within(dialog).getByRole("list", { name: "What can be freed" })).toHaveFocus();
  expect(password()).toHaveValue("");
  expect(confirm).toBeDisabled();
  expect(dialog).toHaveTextContent("Looked at the disk just now.");

  refuse = null;
  fireEvent.change(password(), { target: { value: "owner pw" } });
  fireEvent.click(confirm);
  await settle();
  expect(sent.at(-1)).toEqual({
    url: "/api/v1/server/care/clean",
    body: { plan: "9".repeat(32), parts: ["packages", "crashes"], owner_password: "owner pw" },
  });
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("says after a run that found something else what is true on this page", async () => {
  care = { ...care, run: careRun({ action: "clean", failed: "changed" }) };
  await open();
  const result = screen.getByRole("region", { name: "Last action" });
  expect(result).toHaveTextContent("Choose again from what is there now.");
  fireEvent.click(within(result).getByRole("button", { name: "Free up space" }));
  expect(screen.getByRole("dialog", { name: "Free up memory and disk?" })).toBeInTheDocument();
});

/** What the server says while the memory has to wait. */
const waits = (seconds: number, clean: object[] = waitingState.clean) => ({
  ...waitingState,
  clean: clean.map((part) => ("part" in part && part.part === "memory" ? { ...part, wait_seconds: seconds } : part)),
});
const onlyMemory = waitingState.clean.map((part) => (part.part === "memory" ? part : { ...part, bytes: 0, count: 0, items: null }));

it("does not offer memory that was freed a moment ago, and does the rest without it", async () => {
  care = { ...care, state: waits(7 * 60 - 20) };
  await open();
  press("Free up space");
  await settle();
  const dialog = screen.getByRole("dialog", { name: "Free up memory and disk?" });
  const memory = within(dialog).getByRole("checkbox", { name: "Memory" });
  expect(memory).not.toBeChecked();
  expect(memory).toBeDisabled();
  expect(memory).toHaveAccessibleDescription("Freed 3 minutes ago. Possible again in 7 minutes.");
  // No clock of the server or the browser is compared, so the minutes go on by themselves.
  await settle(60_000);
  expect(memory).toHaveAccessibleDescription("Freed 4 minutes ago. Possible again in 6 minutes.");
  fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner pw" } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Free up" }));
  await settle();
  expect(sent.at(-1)?.body).toEqual({ plan: waitingState.plan, parts: ["downloads", "packages"], owner_password: "owner pw" });
});

it("offers the memory again when the wait is over, in the open window, and leaves the choice to the owner", async () => {
  care = { ...care, state: waits(90) };
  await open();
  press("Free up space");
  await settle();
  const dialog = screen.getByRole("dialog");
  fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner pw" } });
  care = { ...care, state: { ...waitingState, clean: waitingState.clean.map((part) => (part.part === "memory" ? { ...part, bytes: 3 * 1024 ** 3 } : part)) } };
  await settle(89_000);
  expect(within(dialog).getByRole("checkbox", { name: "Memory" })).toBeDisabled();
  await settle(1_000);
  const memory = within(dialog).getByRole("checkbox", { name: "Memory" });
  expect(memory).toBeEnabled();
  expect(memory).not.toBeChecked();
  expect(memory.closest("li")).toHaveTextContent("up to 3 GB");
  // What was typed is still there, and it works as before.
  fireEvent.click(memory);
  fireEvent.click(within(dialog).getByRole("button", { name: "Free up" }));
  await settle();
  expect(sent.at(-1)?.body).toMatchObject({ parts: ["memory", "downloads", "packages"], owner_password: "owner pw" });
});

it("says in the window that only the memory could be freed, and when", async () => {
  care = { ...care, state: { ...waits(4 * 60, onlyMemory), at: new Date(serverNow - 2 * 3_600_000).toISOString() } };
  await open();
  press("Free up space");
  await settle();
  const dialog = screen.getByRole("dialog", { name: "Free up memory and disk" });
  expect(dialog).toHaveTextContent(
    "There is nothing to free right now. The memory was freed 6 minutes ago and can be freed again in 4 minutes. Looked at the disk 2 hours ago.",
  );
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  // A screen reader hears the first sentence once, and not every minute.
  expect(within(dialog).getAllByRole("status")[0]).toHaveTextContent(/^There is nothing to free right now\.$/);
  care = { ...care, state: { ...waitingState, clean: onlyMemory } };
  await settle(4 * 60_000);
  expect(within(screen.getByRole("dialog", { name: "Free up memory and disk?" })).getByRole("checkbox", { name: "Memory" })).toBeEnabled();
});

it("tells the truth after a run that was only done in part, and leads to a second try", async () => {
  care = {
    ...care,
    state: waits(9 * 60),
    run: careRun({ action: "clean", failed: "no_space", removed: 38, freed: 412 * 1024 ** 2, freed_memory: 2 * 1024 ** 3 }),
  };
  await open();
  const result = screen.getByRole("region", { name: "Last action" });
  expect(result).toHaveTextContent("Cleaning up worked only in part");
  expect(result).toHaveTextContent("2 GB of memory were freed, and 412 MB of files are gone, so there is more room for a second try.");
  fireEvent.click(within(result).getByRole("button", { name: "Free up space" }));
  await settle();
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByRole("checkbox", { name: "Memory" })).toBeDisabled();
  expect(within(dialog).getByRole("checkbox", { name: "Unused packages" })).toBeChecked();
});

it("has the button after a refusal, and says when the memory was left out", async () => {
  care = { ...care, run: careRun({ action: "clean", failed: "too_soon" }) };
  const { unmount } = await open();
  const result = () => screen.getByRole("region", { name: "Last action" });
  expect(result()).toHaveTextContent("The memory was freed less than ten minutes ago, so it was not freed again. The rest can go at any time.");
  expect(within(result()).getByRole("button", { name: "Free up space" })).toBeInTheDocument();
  unmount();
  care = { ...care, run: careRun({ action: "clean", removed: 38, freed: 412 * 1024 ** 2, left_out: ["memory"] }) };
  await open();
  expect(result()).toHaveTextContent("412 MB freed.The memory was left out, because it had been freed less than ten minutes before.");
});

it("says what is missing in its own words when the server has an error, and asks again", async () => {
  care = { error: { code: "dependency_unavailable", message: "Control-plane storage is unavailable" } };
  await open();
  press("Free up space");
  await settle();
  const dialog = screen.getByRole("dialog", { name: "Free up memory and disk" });
  expect(dialog).toHaveTextContent("Redgres could not find out what can be freed on this server.");
  expect(dialog).not.toHaveTextContent(/storage|waiting/);
  care = { available: true, state: waitingState, run: null };
  const again = within(dialog).getByRole("button", { name: "Try again" });
  fireEvent.click(again);
  expect(dialog).toHaveTextContent("Asking the server what can be freed.");
  await settle();
  expect(within(dialog).getAllByRole("checkbox")).toHaveLength(3);
  expect(sent).toEqual([]);
});

it("shows how much went over the network since the server started", async () => {
  await open();
  const fact = screen.getByText("Traffic since the start");
  expect(fact.nextElementSibling).toHaveTextContent("412 GB received, 988 GB sent");
});

it("gives back what was chosen, follows it to its end and says how much it was", async () => {
  await open();
  const opener = screen.getByRole("button", { name: "Free up space" });
  fireEvent.click(opener);
  await settle();
  const dialog = screen.getByRole("dialog", { name: "Free up memory and disk?" });
  // The memory first, and nothing that is empty.
  const boxes = () => within(dialog).getAllByRole<HTMLInputElement>("checkbox");
  expect(boxes().map((box) => box.labels?.[0].textContent)).toEqual(["Memory", "Downloaded packages", "Unused packages"]);
  expect(boxes().every((box) => box.checked)).toBe(true);
  expect(within(dialog).getByText("2.3 GB")).toBeInTheDocument();

  const confirm = within(dialog).getByRole("button", { name: "Free up" });
  fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner pw" } });
  boxes().forEach((box) => fireEvent.click(box));
  expect(confirm).toBeDisabled();
  boxes()
    .slice(0, 2)
    .forEach((box) => fireEvent.click(box));
  fireEvent.click(confirm);
  await settle();
  expect(sent).toEqual([{ url: "/api/v1/server/care/clean", body: { plan: waitingState.plan, parts: ["memory", "downloads"], owner_password: "owner pw" } }]);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByText("Cleaning up")).toBeInTheDocument();
  // Meanwhile nothing else can begin, and the window says so.
  fireEvent.click(opener);
  expect(screen.getByRole("dialog")).toHaveTextContent("The server is at work already: cleaning up. Wait until that is done.");
  expect(within(screen.getByRole("dialog")).queryByLabelText(/password/)).toBeNull();
  press("Close");

  care = { ...care, run: careRun({ action: "clean", freed: 412 * 1024 ** 2, freed_memory: 2 * 1024 ** 3 }) };
  await settle(2_500);
  expect(screen.getByText("412 MB on the disk and 2 GB of memory freed.")).toBeInTheDocument();
  expect(screen.getByText("The memory chart does not count these copies of files, so it looks the same as before.")).toBeInTheDocument();
});

it("shows what else the server does, but not the result of it", async () => {
  care = { available: true, state: waitingState, run: running({ action: "update" }) };
  await open();
  expect(screen.getByText("Installing updates")).toBeInTheDocument();
  care = { ...care, run: careRun({ action: "update", updated: 3 }) };
  await settle(2_500);
  expect(screen.queryByText("Installing updates")).toBeNull();
  expect(screen.queryByText(/installed\.$/)).toBeNull();
});

it.each([
  ["the helper is missing", { available: false, state: null, run: null }, "The helper on the server is missing.", null],
  ["nobody has looked yet", { available: true, state: null, run: null }, "Nobody has looked at this server yet.", "Look now"],
  [
    "the first look failed",
    { available: true, state: unseenState, run: null },
    "The last look got no answer from the package servers, or a package source of this server is broken.",
    "Look now",
  ],
  ["there is nothing", { available: true, state: quietState, run: null }, "There is nothing to free right now. Looked at the disk just now.", "Look again"],
  ["the system is foreign", { available: true, state: foreignState, run: null }, "Redgres cannot clean up this system.", null],
  [
    "something else is done",
    { available: true, state: waitingState, run: running({ action: "update" }) },
    "The server is at work already: installing updates.",
    null,
  ],
])("says in the window why nothing can be freed when %s", async (_, answer, why, action) => {
  care = answer;
  await open();
  press("Free up space");
  await settle();
  const dialog = screen.getByRole("dialog", { name: "Free up memory and disk" });
  expect(dialog).toHaveTextContent(why);
  expect(within(dialog).queryByLabelText(/password/)).toBeNull();
  expect(within(dialog).queryByRole("checkbox")).toBeNull();
  expect(action ? within(dialog).getByRole("button", { name: action }) : within(dialog).queryByRole("button", { name: /^Look/ })).toEqual(
    action ? expect.anything() : null,
  );
  expect(onNavigate).not.toHaveBeenCalled();
  press("Close");
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("has the command for a missing helper in the window", async () => {
  care = { available: false, state: null, run: null };
  await open();
  press("Free up space");
  expect(within(screen.getByRole("dialog")).getByRole("button", { name: "Copy the command that adds the helper" })).toBeInTheDocument();
});

it("looks at the server from the window, and then shows in it what can go", async () => {
  care = { available: true, state: null, run: null };
  await open();
  press("Free up space");
  await settle();
  press("Look now");
  await settle();
  expect(sent).toEqual([{ url: "/api/v1/server/care/check", body: null }]);
  expect(screen.getByRole("dialog")).toHaveTextContent("Looking at the server. This can take a minute.");
  care = { available: true, state: waitingState, run: careRun({ action: "check" }) };
  await settle(2_500);
  expect(within(screen.getByRole("dialog", { name: "Free up memory and disk?" })).getAllByRole("checkbox")).toHaveLength(3);
});

it("can be asked while the server is silent, and shows the list once it answers", async () => {
  away = true;
  await open();
  expect(screen.getByRole("button", { name: "Free up space" })).toBeEnabled();
  press("Free up space");
  await settle();
  expect(screen.getByRole("dialog")).toHaveTextContent("The server does not answer. This page keeps asking.");
  away = false;
  await settle(2_500);
  expect(within(screen.getByRole("dialog")).getAllByRole("checkbox")).toHaveLength(3);
});

it("says that something is not measured instead of 0", async () => {
  stats = {
    ...calmStats,
    network: null,
    services: [{ id: "postgresql", running: true, cpu_percent: null, memory_bytes: null, processes: null }],
    processes: [{ ...calmStats.processes[0], cpu_percent: null }],
  };
  history = freshHistory;
  await open();
  expect(screen.getByText("Not measured")).toBeInTheDocument();
  expect(within(row(/^PostgreSQL/)).getAllByLabelText("Not measured")).toHaveLength(2);
  expect(within(row("postgres")).getAllByLabelText("Not measured")).toHaveLength(1);
  expect(screen.getByText(/^Redgres measures while it runs, and began at \d\d:\d\d UTC\.$/)).toBeInTheDocument();
});

it("stays a page on a server that hides everything", async () => {
  stats = { ...hiddenStats, disks: null, services: null, processes: null };
  history = { ...emptyHistory, points: null };
  await open();
  expect(screen.getByText("This server does not let Redgres measure how busy it is. This happens in some containers.")).toBeInTheDocument();
  expect(screen.queryByRole("slider")).toBeNull();
  expect(screen.queryByRole("heading", { level: 2 })).toBeNull();
});

it("says for each part what a server hides while it shows the rest", async () => {
  stats = { ...hiddenStats, disks: calmStats.disks };
  history = emptyHistory;
  await open();
  expect(screen.getByText("This server does not let Redgres tell its services apart.")).toBeInTheDocument();
  expect(screen.getByText("This server does not let Redgres see its processes.")).toBeInTheDocument();
  expect(screen.getByText("It does not say what it is.")).toBeInTheDocument();
  expect(screen.getByText("41.3 GB free")).toBeInTheDocument();
});

it("orders the processes by processor or by memory", async () => {
  await open();
  const first = () => within(screen.getAllByRole("table")[1]).getAllByRole("rowheader")[0].textContent;
  expect(first()).toBe("postgres");
  fireEvent.click(screen.getByRole("radio", { name: "Memory" }));
  expect(first()).toBe("node");
  expect(within(screen.getAllByRole("table")[1]).getAllByRole("rowheader")).toHaveLength(10);
});

it("shows names from the server as text that cannot turn the page around", async () => {
  stats = { ...calmStats, system: { ...calmStats.system, hostname: "db\u202e1" }, processes: [{ ...calmStats.processes[0], name: "a\u0007b" }] };
  await open();
  expect(document.body.textContent).not.toMatch(/[\u0007\u202e]/);
});
