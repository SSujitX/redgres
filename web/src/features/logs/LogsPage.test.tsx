import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { wholeCommand } from "../../test/command";
import LogsPage from "./LogsPage";

const sources = [
  { id: "redgres", available: true, origin: "redgres.service" },
  { id: "postgres", available: true, origin: "/var/log/postgresql/postgresql-18-main.log" },
  { id: "redis", available: true, origin: "redgres-redis" },
  { id: "sign-ins", available: true, origin: "journal" },
  { id: "firewall", available: false, origin: "journal" },
];

const line = (id: string, level: string, text: string, cut = false) => ({
  id,
  time: `2026-12-23T10:00:0${id}.123456Z`,
  level,
  origin: "postgresql-18-main.log",
  text,
  cut,
});

let asked: URL[] = [];
let answer: (url: URL) => Response = () => Response.json({});

beforeEach(() => {
  asked = [];
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
    const url = new URL(String(input), "http://x");
    if (url.pathname === "/api/v1/logs") {
      return Response.json({ sources });
    }
    asked.push(url);
    return answer(url);
  });
  answer = () =>
    Response.json({
      entries: [line("1", "info", "database system is ready"), line("2", "error", "duplicate key\nDETAIL: Key (id)=(1) already exists", true)],
      older: "",
      newest: "p2",
      partial: false,
    });
});
afterEach(() => vi.unstubAllGlobals());

it("lists the logs in groups, and those that this server does not have at the end", async () => {
  render(<LogsPage />);
  const list = await screen.findByRole("navigation", { name: "Logs" });
  expect(
    within(list)
      .getAllByRole("heading")
      .map((heading) => heading.textContent),
  ).toEqual(["Redgres", "PostgreSQL", "Redis", "Server", "Not on this server"]);
  expect(within(list).queryByRole("button", { name: "Firewall" })).toBeNull();
  fireEvent.click(within(list).getByRole("button", { name: "Database server" }));
  expect(within(list).getByRole("button", { name: "Database server" })).toHaveAttribute("aria-current", "true");
  await waitFor(() => expect(asked.at(-1)?.pathname).toBe("/api/v1/logs/postgres"));
  expect(await screen.findByText("database system is ready")).toBeInTheDocument();
  expect(screen.getByText("Start of this log")).toBeInTheDocument();
  expect(screen.getByRole("combobox", { name: "Log" })).toHaveValue("postgres");
});

it("opens a line, says that its end is missing, and moves between lines with the arrow keys", async () => {
  render(<LogsPage />);
  const region = await screen.findByRole("region", { name: "Lines" });
  expect(within(region).getByText("Error")).toBeInTheDocument();
  const [first, second] = within(region).getAllByRole("button", { name: "Whole line" });
  expect(first).toHaveAttribute("tabindex", "-1");
  expect(second).toHaveAttribute("tabindex", "0");
  expect(within(region).queryByText(/too long/)).toBeNull();
  second.focus();
  fireEvent.click(second);
  expect(second).toHaveAttribute("aria-expanded", "true");
  expect(within(region).getByText(/too long/)).toBeInTheDocument();
  fireEvent.keyDown(second, { key: "ArrowUp" });
  expect(first).toHaveFocus();
  expect(first).toHaveAttribute("tabindex", "0");
  expect(second).toHaveAttribute("tabindex", "-1");
});

it("asks with the filter, marks the text, and names the filter when nothing is there", async () => {
  render(<LogsPage />);
  await screen.findByRole("region", { name: "Lines" });
  fireEvent.click(screen.getByRole("radio", { name: "Errors" }));
  fireEvent.change(screen.getByRole("combobox", { name: "Time" }), { target: { value: "1h" } });
  await waitFor(() => expect(Object.fromEntries(asked.at(-1)!.searchParams)).toEqual({ limit: "200", level: "error", since: "1h" }));

  fireEvent.change(screen.getByRole("searchbox", { name: "Find in this log" }), { target: { value: " KEY " } });
  await waitFor(() => expect(asked.at(-1)?.searchParams.get("q")).toBe("KEY"));
  await waitFor(() => expect(screen.getAllByText(/^key$/i, { selector: "mark" })).toHaveLength(2));

  answer = () => Response.json({ entries: [], older: "p9", newest: "p9", partial: true });
  fireEvent.change(screen.getByRole("searchbox", { name: "Find in this log" }), { target: { value: "nothing" } });
  expect(await screen.findByText("No errors with “nothing” in the last hour.")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Look further back" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Save the lines on this page to a file" })).toBeDisabled();

  fireEvent.click(screen.getByRole("button", { name: "Show everything" }));
  await waitFor(() => expect(Object.fromEntries(asked.at(-1)!.searchParams)).toEqual({ limit: "200" }));
  expect(screen.getByRole("radio", { name: "All" })).toBeChecked();
  expect(screen.getByRole("searchbox", { name: "Find in this log" })).toHaveValue("");
});

it("shows only on a cut line that there is more", async () => {
  // jsdom has no layout: here every text with the word "duplicate" is wider than its column.
  const width = vi.spyOn(Element.prototype, "scrollWidth", "get").mockImplementation(function (this: Element) {
    return this.matches(".log-text") && this.textContent?.includes("duplicate") ? 900 : 0;
  });
  render(<LogsPage />);
  const region = await screen.findByRole("region", { name: "Lines" });
  const [short, long] = [...region.querySelectorAll(".log-line")];
  expect(short).not.toHaveAttribute("data-cut");
  expect(long).toHaveAttribute("data-cut");
  // The whole line stays the target, also of one that is not cut.
  fireEvent.click(within(short as HTMLElement).getByText("database system is ready"));
  expect(within(short as HTMLElement).getByRole("button", { name: "Whole line" })).toHaveAttribute("aria-expanded", "true");
  width.mockRestore();
});

it("says so of a line whose origin is cut, too", async () => {
  const width = vi.spyOn(Element.prototype, "scrollWidth", "get").mockImplementation(function (this: Element) {
    return this.matches(".log-from") && this.textContent?.includes("statistics") ? 900 : 0;
  });
  answer = () =>
    Response.json({
      entries: ["statistics_of_the_shop@storefront", "app@storefront"].map((origin, index) => ({ ...line(String(index), "info", "a line"), origin })),
      older: "",
      newest: "p1",
      partial: false,
    });
  render(<LogsPage />);
  fireEvent.click(within(await screen.findByRole("navigation", { name: "Logs" })).getByRole("button", { name: "Database server" }));
  await screen.findAllByText("a line");
  const [long, short] = [...document.querySelectorAll(".log-line")];
  expect(long).toHaveAttribute("data-cut");
  expect(short).not.toHaveAttribute("data-cut");
  width.mockRestore();
});

it("keeps user and database on every line of the database server, and says one origin of another log once", async () => {
  const from = (origin: string) => () => Response.json({ entries: [{ ...line("1", "info", "a line"), origin }], older: "", newest: "p1", partial: false });
  const columnHidden = () => document.querySelector(".log-lines")?.classList.contains("log-lines-one-origin");
  answer = from("app@storefront");
  render(<LogsPage />);
  const list = await screen.findByRole("navigation", { name: "Logs" });
  fireEvent.click(within(list).getByRole("button", { name: "Database server" }));
  await screen.findByText("a line");
  expect(columnHidden()).toBe(false);

  answer = from("sshd");
  fireEvent.click(within(list).getByRole("button", { name: "Sign-ins" }));
  await waitFor(() => expect(document.querySelector(".log-origin")).toHaveTextContent(/^sshd$/));
  expect(columnHidden()).toBe(true);
  expect(screen.queryByText("journal")).toBeNull();
});

it("shows every time in UTC, says so at the day, and begins a day where UTC does", async () => {
  // A browser in New York or in Dhaka has another day than UTC at one of these moments.
  const at = (id: string, time: string) => ({ ...line(id, "info", `line ${id}`), time });
  answer = () =>
    Response.json({
      entries: [at("1", "2026-12-28T11:59:39.123456Z"), at("2", "2026-12-28T23:59:59.000000Z"), at("3", "2026-12-29T00:00:01.000000Z")],
      older: "",
      newest: "p3",
      partial: false,
    });
  render(<LogsPage />);
  await screen.findByText("line 3");
  const shown = [...document.querySelectorAll(".log-day, .log-line > time")].map((element) => element.textContent);
  expect(shown).toEqual(["28 Dec 2026, UTC", "11:59:39", "23:59:59", "29 Dec 2026, UTC", "00:00:01"]);
});

it("copies the lines with their whole time and origin", async () => {
  const writeText = vi.fn(async () => {});
  vi.stubGlobal("navigator", { ...window.navigator, clipboard: { writeText } });
  render(<LogsPage />);
  await screen.findByRole("region", { name: "Lines" });
  fireEvent.click(screen.getByRole("button", { name: "Copy the lines on this page" }));
  await waitFor(() =>
    expect(writeText).toHaveBeenCalledWith(
      "2026-12-23T10:00:01.123456Z INFO    postgresql-18-main.log: database system is ready\n" +
        "2026-12-23T10:00:02.123456Z ERROR   postgresql-18-main.log: duplicate key\nDETAIL: Key (id)=(1) already exists\n",
    ),
  );
  expect(await screen.findByText("Copied", { selector: "[role=status]" })).toBeInTheDocument();
});

it("says how to start the service that reads the logs, and tries again", async () => {
  const fetch = vi.fn(async () =>
    Response.json({ error: { code: "dependency_unavailable", message: "The logs of this server are unavailable" } }, { status: 503 }),
  );
  vi.stubGlobal("fetch", fetch);
  render(<LogsPage />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Redgres could not read the logs, so there is nothing to show here.");
  expect(screen.getByText(wholeCommand("sudo systemctl enable --now redgres-logs.socket"))).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Copy the command that starts the service" })).toBeInTheDocument();
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Try again" })));
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("leads to how much space the logs may take", async () => {
  const onOpenSettings = vi.fn();
  render(<LogsPage onOpenSettings={onOpenSettings} />);
  fireEvent.click(await screen.findByRole("button", { name: "Change the limit" }));
  expect(onOpenSettings).toHaveBeenCalledExactlyOnceWith("records");
});
