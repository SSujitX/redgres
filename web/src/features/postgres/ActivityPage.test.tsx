import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { lookupDoc } from "../docs/catalog";
import { headingPlace } from "../docs/places";
import ActivityPage from "./ActivityPage";
import { byHand, slowArticle, slowHeadings } from "./activityText";

const session = {
  id: "7-1-1-1",
  pid: 7,
  who: "project",
  database: "shop",
  user: "shop_app",
  program: "node",
  client: "local",
  state: "running",
  seconds: 8,
  transaction_seconds: 8,
  waits: "",
  blocked_by: null,
  blocks: false,
  query: "SELECT '…'\u202e FROM users",
  cut: true,
  may_end: true,
};
const now = {
  at: "2026-12-28T10:30:10Z",
  sees_all: true,
  connections: {
    used: 5,
    max: 100,
    kept: 3,
    databases: [
      { database: "shop", used: 5, running: 1, open: 0, project: true },
      { database: "postgres", used: 1, running: 0, open: 0, project: false },
    ],
  },
  sessions: [session],
  more: false,
};
const table = {
  database: "shop",
  schema: "public",
  name: "orders",
  size_bytes: 1 << 30,
  index_bytes: 1 << 20,
  estimated_rows: null,
  dead_rows: 0,
  vacuum_late: false,
};

type Answers = { now: object; queries: object; tables: object; stop: () => Response };
let answers: Answers;
let sent: { path: string; body: unknown }[];
const went = { article: vi.fn(), section: vi.fn(), database: vi.fn() };

function show() {
  render(<ActivityPage csrf="token" onNavigate={went.section} onSelectArticle={went.article} onSelectDatabase={went.database} />);
}

beforeEach(() => {
  sent = [];
  answers = {
    now,
    queries: { state: "on", since: null, sees_all: true, queries: null },
    tables: { at: now.at, tables: [table], unknown: null, more: false },
    stop: () => Response.json({ stopped: true }),
  };
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).replace("/api/v1/postgres/activity", "").replace(/\?.*/, "");
    if (init?.method === "POST") {
      sent.push({ path, body: JSON.parse(String(init.body)) });
      return answers.stop();
    }
    return Response.json(path === "/queries" ? answers.queries : path === "/tables" ? answers.tables : answers.now);
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

it("shows what runs, without letting its text turn around what stands beside it", async () => {
  show();
  const row = (await screen.findByRole("heading", { level: 3, name: "Has been running for 8 seconds" })).closest("li")!;
  expect(row).toHaveTextContent("SELECT '…'\ufffd FROM users …");
  expect(screen.getByText(/because it can be a password/)).toBeInTheDocument();
  expect(await screen.findByText("None of your projects has asked anything yet.")).toBeInTheDocument();
  expect(await screen.findByRole("rowheader", { name: /^orders/ })).toBeInTheDocument();
  fireEvent.click(within(screen.getByRole("region", { name: "Connections" })).getByRole("button", { name: "shop" }));
  expect(went.database).toHaveBeenCalledWith("shop");
  expect(screen.getByRole("region", { name: "Connections" })).toHaveTextContent("5 of 97 in use. 3 more are kept for Redgres and for root.");
  // The page Databases does not have this one.
  expect(screen.getByRole("rowheader", { name: "postgres" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "postgres" })).not.toBeInTheDocument();
});

it("sends exactly the query that was shown, once, and says when it still runs", async () => {
  answers.stop = () => Response.json({ stopped: false });
  show();
  fireEvent.click(await screen.findByRole("button", { name: "Cancel query of shop_app in shop, process 7" }));
  const dialog = screen.getByRole("dialog", { name: "Cancel this query?" });
  expect(dialog).toHaveTextContent("shop_app");
  const confirm = within(dialog).getByRole("button", { name: "Cancel query" });
  fireEvent.click(confirm);
  fireEvent.click(confirm);
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(sent).toEqual([{ path: "/cancel", body: { id: "7-1-1-1" } }]);
  expect(screen.getByText(/^PostgreSQL was asked to cancel the query of shop_app in shop, and it still runs\./)).toBeInTheDocument();
  // The button that was pressed goes with its row.
  expect(screen.getByRole("heading", { name: "Right now" })).toHaveFocus();
});

it("asks with the time that the row says, and tells of the whole transaction", async () => {
  answers.now = { ...now, sessions: [{ ...session, seconds: 2, transaction_seconds: 7_300 }] };
  show();
  fireEvent.click(await screen.findByRole("button", { name: /^Cancel query/ }));
  const dialog = screen.getByRole("dialog");
  expect(dialog).toHaveTextContent("Running for2 secondsTransaction open for2 hours");
  expect(dialog).toHaveTextContent("What it has changed and not saved yet is undone, also by queries before this one.");
});

it("says why it cannot stop a website whose user was made by hand, and leads to what helps", async () => {
  answers.now = { ...now, sessions: [{ ...session, who: "by_hand", may_end: false }] };
  show();
  const row = (await screen.findByRole("heading", { level: 3, name: "Has been running for 8 seconds" })).closest("li")!;
  expect(row).toHaveTextContent("Its user was made by hand. What to do");
  expect(row).not.toHaveTextContent("Not a project");
  fireEvent.click(within(row).getByRole("button"));
  expect(went.article).toHaveBeenCalledWith(byHand.article, headingPlace(byHand.heading));
});

it("never says that more are in use than there are", async () => {
  answers.now = { ...now, connections: { ...now.connections, used: 30, max: 40, kept: 13 } };
  show();
  expect(await screen.findByRole("region", { name: "Connections" })).toHaveTextContent(
    "27 of 27 in use. 13 more are kept for Redgres and for root, and 3 of them are in use.",
  );
});

it("says what it cannot see, and leads to how to change that", async () => {
  answers.now = { ...now, sees_all: false };
  answers.queries = { state: "hidden", since: null, sees_all: false, queries: [] };
  answers.tables = { at: now.at, tables: [], unknown: ["shop", "blog"], more: false };
  show();
  expect(await screen.findByText(/only the connections of your projects/)).toBeInTheDocument();
  expect(await screen.findByText(/Redgres may not read the numbers yet/)).toBeInTheDocument();
  expect(
    await screen.findByText(
      "shop and blog could not be measured, so a large table of them can be missing here. A database that is too slow, has no connection left or is closed to Redgres cannot be measured.",
    ),
  ).toBeInTheDocument();
  for (const button of screen.getAllByRole("button", { name: "How to change that" })) {
    fireEvent.click(button);
  }
  expect(went.article.mock.calls).toEqual(Array(2).fill([slowArticle, headingPlace(slowHeadings.rights)]));
});

it("says what to do when not even this page gets a connection", async () => {
  const refuse = (fields?: object) =>
    vi.fn(async () => Response.json({ error: { code: "dependency_unavailable", message: "All of them are in use.", fields } }, { status: 503 }));
  vi.stubGlobal("fetch", refuse({ reason: "too_many_connections" }));
  show();
  expect(await screen.findByRole("alert")).toHaveTextContent("All of them are in use. What to do");
  fireEvent.click(screen.getByRole("button", { name: "What to do" }));
  expect(went.article).toHaveBeenCalledWith(slowArticle, headingPlace(slowHeadings.connections));
  cleanup();

  // With another reason this would lead to the wrong passage.
  vi.stubGlobal("fetch", refuse());
  show();
  await screen.findByRole("alert");
  expect(screen.queryByRole("button", { name: "What to do" })).not.toBeInTheDocument();
});

it("says who fills the room for locks, and leads to what to do, also when it gets no answer", async () => {
  answers.now = { ...now, locks: { percent: 82 }, sessions: [{ ...session, id: "7-1-0-1", state: "idle", transaction_seconds: null, locks: 9000 }] };
  show();
  const row = (await screen.findByRole("heading", { level: 3, name: "Holds 9,000 locks" })).closest("li")!;
  expect(row).toHaveTextContent("Nothing runs in it.");
  const warning = screen.getByText(/^The room for locks is 82% used\. All databases share it\./);
  fireEvent.click(within(warning).getByRole("button", { name: "What to do" }));
  fireEvent.click(within(row).getByRole("button", { name: "End connection of shop_app in shop, process 7" }));
  expect(screen.getByRole("dialog", { name: "End this connection?" })).toHaveTextContent("Locks9,000");
  cleanup();

  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ error: { code: "dependency_unavailable", message: "No room.", fields: { reason: "locks_full" } } }, { status: 503 })),
  );
  show();
  fireEvent.click(within(await screen.findByRole("alert")).getByRole("button", { name: "What to do" }));
  expect(went.article.mock.calls).toEqual(Array(2).fill([slowArticle, headingPlace(slowHeadings.locks)]));
});

it("leads only to passages that there are", () => {
  expect(lookupDoc(slowArticle)?.headings).toEqual(expect.arrayContaining(Object.values(slowHeadings)));
  expect(lookupDoc(byHand.article)?.headings).toContain(byHand.heading);
});
