import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { calmHistory, calmStats, emptyHistory, freshHistory, hiddenStats, serverNow, smallHistory, smallStats } from "../../../e2e/server-data";
import StatsPage from "./StatsPage";

let stats: object;
let history: object;
let away: boolean;
const onNavigate = vi.fn();
const onSelectArticle = vi.fn();

beforeEach(() => {
  vi.useFakeTimers({ now: serverNow });
  stats = calmStats;
  history = calmHistory;
  away = false;
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
    if (away) {
      throw new TypeError("Failed to fetch");
    }
    return Response.json(String(input).endsWith("/history") ? history : { ...stats, at: new Date().toISOString() });
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const settle = (time = 0) => act(() => vi.advanceTimersByTimeAsync(time));
async function open() {
  const view = render(<StatsPage onNavigate={onNavigate} onSelectArticle={onSelectArticle} />);
  await settle();
  return view;
}
const row = (name: string | RegExp) => screen.getByRole("rowheader", { name }).closest("tr") as HTMLElement;

it("says how the server is doing before anything else, and what uses it", async () => {
  await open();
  expect(screen.getByText("db-1 has been running for 41 days. Nothing is running out.")).toBeInTheDocument();
  expect(screen.queryByText(/form-warning/)).toBeNull();
  expect(row(/^PostgreSQL/)).toHaveTextContent("PostgreSQL27 processes6.8%1.2\u00a0GB");
  expect(row(/^Everything else/)).toHaveTextContent("The system and other programs");
  expect(screen.getByText("41.3\u00a0GB free").parentElement).toHaveTextContent("of 78.2\u00a0GB");
  expect(screen.queryByRole("button", { name: "Clean up" })).toBeNull();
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
    /^10:37:0\d UTC\. Processor \d+% busy\. Memory \d+% used\. Network \d+ KB\/s received, [\d.]+ MB\/s sent\. Disk activity \d+ KB\/s read, [\d.]+ [KM]B\/s written\.$/,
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
  render(<StatsPage onNavigate={onNavigate} onSelectArticle={onSelectArticle} />);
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
  fireEvent.click(screen.getByRole("button", { name: "Make room" }));
  expect(onNavigate).toHaveBeenCalledWith("updates");
  fireEvent.click(screen.getAllByRole("button", { name: "What to do" })[0]);
  expect(onSelectArticle).toHaveBeenCalledWith("server-health", "doc-memory");
  expect(screen.getByRole("heading", { name: "/mnt/volume_fra1_customer_backups" })).toBeInTheDocument();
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
  expect(screen.getByText(/^Redgres measures while it runs\. It started to at \d\d:\d\d UTC\.$/)).toBeInTheDocument();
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
  expect(screen.getByText("41.3\u00a0GB free")).toBeInTheDocument();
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
