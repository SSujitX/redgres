import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { careRun, calmStats, foreignState, notes130, notes140, notes141, quietState, serverNow, severalReleases, waitingState } from "../../../e2e/server-data";
import { newRelease } from "../../api/newRelease";
import UpdatesPage from "./UpdatesPage";

let care: { available: boolean; state: object | null; run: object | null };
let backup: { status: number; body: object };
let sent: Record<string, unknown>[];
const onNavigate = vi.fn();
const onSelectArticle = vi.fn();
const hoursAgo = (hours: number) => new Date(serverNow - hours * 3_600_000).toISOString();

beforeEach(() => {
  vi.useFakeTimers({ now: serverNow, shouldAdvanceTime: false });
  care = { available: true, state: waitingState, run: null };
  backup = { status: 200, body: { configured: true, last_backup: { completed_at: hoursAgo(8), database_count: 3 } } };
  sent = [];
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.includes("/server/stats")) {
      return Response.json(calmStats);
    }
    if (url.includes("/backup")) {
      return Response.json(backup.body, { status: backup.status });
    }
    if (init?.method === "POST") {
      sent.push(JSON.parse(String(init.body)));
      return Response.json({ id: "7".repeat(32) }, { status: 202 });
    }
    return Response.json(care);
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const settle = () => act(() => vi.advanceTimersByTimeAsync(0));
async function open(release?: object) {
  if (release) {
    care.state = { ...waitingState, release };
  }
  const view = render(<UpdatesPage csrf="csrf" onNavigate={onNavigate} onSelectArticle={onSelectArticle} />);
  await settle();
  await settle();
  return view;
}
const section = () => screen.getByRole("region", { name: "Redgres" });
const heading = (name: string) => within(section()).queryByRole("heading", { name });
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));

it("says what the owner has to know before what is new", async () => {
  await open();
  expect(section()).toHaveTextContent("1.4.0 is out, released 22 Dec 2026. 1.3.0 is installed, released 18 Nov 2026.");
  expect(section()).toHaveTextContent("One command installs everything, and the account is made in the browser.");
  const before = heading("Before you upgrade")!;
  expect(before.compareDocumentPosition(heading("What is new")!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  // All of it, and not only the start.
  expect(section()).toHaveTextContent("On a server that has a PostgreSQL it changes nothing and says so.");
  expect(within(section()).getByText("--app-only").tagName).toBe("CODE");
  expect(within(section()).getByRole("link", { name: "OPERATIONS.md" })).toHaveAttribute(
    "href",
    "https://github.com/SSujitX/redgres/blob/v1.4.0/docs/OPERATIONS.md",
  );
  expect(within(section()).getByRole("link", { name: "Changelog" })).toHaveAttribute("href", "https://redgres.com/changelog/#v1-4-0");
  expect(within(section()).getByRole("link", { name: "1.4.0 on GitHub" })).toHaveAttribute("href", "https://github.com/SSujitX/redgres/releases/tag/v1.4.0");
  // One version needs no name above its notes, and what is installed is no news.
  expect(heading("1.4.0")).toBeNull();
  expect(section()).not.toHaveTextContent("no longer runs as root");
});

it("shortens what is new, and shows all of it when asked", async () => {
  await open();
  const text = "A long name of a database no longer pushes the button out of its row.";
  const news = within(heading("What is new")!.parentElement!);
  // One of every kind, so that what was fixed is not hidden by what was added.
  expect(news.getAllByRole("heading", { level: 4 }).map((one) => one.textContent)).toEqual(["Added", "Changed", "Fixed"]);
  expect(news.getAllByRole("listitem")).toHaveLength(3);
  expect(screen.queryByText(text)).toBeNull();
  press("Show all 8 changes");
  expect(screen.getByText(text)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Show fewer" })).toHaveAttribute("aria-expanded", "true");
  press("Show fewer");
  expect(screen.queryByText(text)).toBeNull();
});

it("fills the short list from the kinds there are", async () => {
  const items = (word: string, count: number) => Array.from({ length: count }, (_, index) => [{ text: `${word} ${index + 1}.` }]);
  const sections = [
    { kind: "added", items: items("New", 5) },
    { kind: "security", items: items("Closed", 1) },
  ];
  await open({ installed: "1.3.0", latest: "1.4.0", newer: true, notes: [{ ...notes140, sections }, notes130] });
  const news = within(heading("What is new")!.parentElement!);
  expect(news.getAllByRole("listitem").map((item) => item.textContent)).toEqual(["New 1.", "New 2.", "Closed 1."]);
  press("Show all 6 changes");
  expect(news.getAllByRole("listitem")).toHaveLength(6);
});

it("shows the notes of every version between, each under its own", async () => {
  await open(severalReleases);
  expect(section()).toHaveTextContent("1.5.0 is out, released 24 Dec 2026.");
  const before = heading("Before you upgrade")!.parentElement!;
  // 1.4.1 has nothing to do before.
  expect(
    within(before)
      .getAllByRole("heading", { level: 4 })
      .map((one) => one.textContent?.trim()),
  ).toEqual(["1.5.0", "1.4.0"]);
  const news = heading("What is new")!.parentElement!;
  expect(
    within(news)
      .getAllByRole("heading", { level: 4 })
      .map((one) => one.textContent),
  ).toEqual(["1.5.0 24 Dec 2026", "1.4.1 23 Dec 2026", "1.4.0 22 Dec 2026"]);
  expect(news).toHaveTextContent("Small corrections of the installer.");
  press("Show all 14 changes");
  expect(news).toHaveTextContent("The progress line no longer jumps in a narrow terminal.");
});

it("says so when there is nothing to do, and asks for no promise", async () => {
  await open({ installed: "1.4.0", latest: "1.4.1", newer: true, notes: [notes141, notes140] });
  expect(section()).toHaveTextContent("The notes name nothing that you have to do.");
  press("Upgrade to 1.4.1");
  expect(within(screen.getByRole("dialog")).queryByRole("checkbox")).toBeNull();
  expect(screen.getByRole("dialog")).not.toHaveTextContent("in short");
});

it("never takes missing notes for nothing to do", async () => {
  // The job of an older version, one that GitHub did not answer, and a release without the known form.
  for (const release of [
    foreignState.release,
    { ...severalReleases, latest: "1.4.0", notes: [notes130] },
    { ...severalReleases, latest: "1.4.0", notes: [{ version: "1.4.0", at: notes140.at }, notes130] },
  ]) {
    const { unmount } = await open(release);
    expect(section()).toHaveTextContent("The notes of 1.4.0 cannot be shown here. Read them on GitHub before you upgrade.");
    expect(section()).not.toHaveTextContent("nothing that you have to do");
    expect(heading("What is new")).toBeNull();
    press("Upgrade to 1.4.0");
    expect(screen.getByRole("dialog")).toHaveTextContent("The notes of 1.4.0 cannot be shown here.");
    unmount();
  }
  await open({ ...severalReleases, notes_cut: true });
  expect(section()).toHaveTextContent("There are more releases between these two.");
});

it("names the version in the window, repeats the notes in short, and waits for the box and the password", async () => {
  await open(severalReleases);
  press("Upgrade to 1.5.0");
  const dialog = screen.getByRole("dialog", { name: "Upgrade Redgres to 1.5.0?" });
  const short = within(dialog).getByRole("group", { name: "Before you upgrade, in short" });
  expect(
    within(short)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual([
    "The timer of the backup now runs at 03:10.",
    "For scripts: install.sh now installs PostgreSQL, Redis, PgBouncer and the console.",
    "redgres create-owner stays for a lost password only.",
  ]);
  const box = within(dialog).getByRole("checkbox", { name: "I have read the notes" });
  const button = within(dialog).getByRole("button", { name: "Upgrade Redgres" });
  expect(box).toHaveFocus();
  fireEvent.change(within(dialog).getByLabelText(/password/i), { target: { value: "owner pw" } });
  expect(button).toBeDisabled();
  fireEvent.click(box);
  expect(button).toBeEnabled();
  fireEvent.click(button);
  await settle();
  expect(sent).toEqual([{ version: "1.5.0", owner_password: "owner pw" }]);
});

it("shows what came with it right after the upgrade, and later when asked", async () => {
  care = { available: true, state: quietState, run: careRun({ action: "upgrade", version: "1.4.0" }) };
  const { unmount } = await open();
  expect(screen.getByRole("region", { name: "Last action" })).toHaveTextContent("Redgres 1.4.0 is installed.");
  expect(section()).toHaveTextContent("1.4.0 is installed, the newest version. It is from 22 Dec 2026.");
  expect(heading("What you have to know")).toBeInTheDocument();
  expect(heading("What is new")).toBeInTheDocument();
  press("Hide what came with it");
  expect(heading("What is new")).toBeNull();
  unmount();

  care.run = careRun({ action: "upgrade", version: "1.4.0", ended_at: hoursAgo(3) });
  await open();
  expect(heading("What is new")).toBeNull();
  press("What came with it");
  expect(heading("What is new")).toBeInTheDocument();
});

it("leads to the notes on GitHub when the server has none of what is installed", async () => {
  await open({ installed: "1.4.0", latest: "1.4.0", newer: false, notes: [] });
  expect(within(section()).getByRole("link", { name: "What came with it" })).toHaveAttribute("href", "https://github.com/SSujitX/redgres/releases/tag/v1.4.0");
});

it("says when the last good backup was, and warns only when there is none or it is old", async () => {
  const answers: [object, string, boolean][] = [
    [backup.body, "24 Dec 2026, 02:42 UTC, 8 hours ago", false],
    [{ configured: true, last_backup: { completed_at: hoursAgo(80) } }, "21 Dec 2026, 02:42 UTC. That is 3 days old.", true],
    [
      { configured: true, last_backup: { completed_at: hoursAgo(8), failed_databases: [{ name: "shop" }] } },
      "24 Dec 2026, 02:42 UTC, without 1 database",
      true,
    ],
    [{ configured: true }, "There is none yet.", true],
    [{ configured: false }, "There is none. Backups are not set up.", true],
  ];
  const fact = () => within(section()).getByText("Last good backup").nextElementSibling!;
  for (const [body, text, warns] of answers) {
    backup.body = body;
    const { unmount } = await open();
    expect(fact()).toHaveTextContent(text);
    expect(fact().querySelector(".care-needed") !== null, text).toBe(warns);
    // It never stands in the way.
    expect(screen.getByRole("button", { name: "Upgrade to 1.4.0" })).toBeEnabled();
    unmount();
  }
  backup = { status: 503, body: { error: { code: "dependency_unavailable", message: "Backup status is unavailable" } } };
  await open();
  expect(fact()).toHaveTextContent("Not known, the result could not be read.");
  expect(fact().querySelector(".care-needed")).toBeNull();
  fireEvent.click(within(section()).getByRole("button", { name: "Backup and restore" }));
  expect(onNavigate).toHaveBeenCalledWith("backups");
  fireEvent.click(within(section()).getByRole("button", { name: "go back by hand" }));
  expect(onSelectArticle).toHaveBeenCalledWith("updates", "doc-go-back-to-an-earlier-version");
});

it("shows text of a release as text, and none of its links to elsewhere", async () => {
  const hostile = {
    version: "1.4.0",
    summary: [{ text: "<img src=x onerror=alert(1)>" }],
    sections: [
      { kind: "upgrade", items: [[{ text: "click", link: "javascript:alert(1)" }, { text: "turn\u202ed" }]] },
      { kind: "unknown", items: null },
    ],
  };
  await open({ installed: "1.3.0", latest: "1.4.0", newer: true, notes: [hostile] });
  expect(section().querySelector("img")).toBeNull();
  expect(section()).toHaveTextContent("<img src=x onerror=alert(1)>");
  expect(screen.queryByRole("link", { name: "click" })).toBeNull();
  expect(section()).toHaveTextContent("clickturn\ufffdd");
});

it("tells the menu that a version is out, until it is installed", async () => {
  const { unmount } = await open();
  expect(newRelease()).toBe("1.4.0");
  unmount();
  care.state = quietState;
  await open();
  expect(newRelease()).toBe("");
});
