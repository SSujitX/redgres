import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import AuditPage from "./AuditPage";

const event = {
  id: 2,
  actor: "admin",
  action: "redis.user.create",
  target: "app_a",
  outcome: "success",
  request_id: "aabbccddeeff00112233445566778899",
  client_ip: "127.0.0.1",
  created_at: "2026-08-25T04:11:09.123456789Z",
};

afterEach(() => vi.unstubAllGlobals());

it("shows the action in words with its stored name, and copies the whole request ID", async () => {
  const writeText = vi.fn(async () => {});
  vi.stubGlobal("navigator", { ...window.navigator, clipboard: { writeText } });
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ events: [event], has_more: false })),
  );
  render(<AuditPage />);
  const table = await screen.findByRole("table", { name: "Audit events" });
  expect(within(table).getByText("Create Redis user")).toBeInTheDocument();
  expect(within(table).getByText("redis.user.create")).toBeInTheDocument();
  fireEvent.click(within(table).getByRole("button", { name: "Copy request ID" }));
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(event.request_id));
  expect(await screen.findByText("Request ID copied.")).toBeInTheDocument();
});

it("keeps the rows and the focus while the next page loads, then moves focus when paging ends", async () => {
  let release: () => void = () => {};
  const blocked = new Promise<void>((resolve) => {
    release = resolve;
  });
  const fetch = vi.fn(async (input: RequestInfo | URL) => {
    if (String(input).includes("cursor=")) {
      await blocked;
      return Response.json({ events: [{ ...event, id: 1, target: "app_older" }], has_more: false });
    }
    return Response.json({ events: [event], has_more: true, next_cursor: "next" });
  });
  vi.stubGlobal("fetch", fetch);
  render(<AuditPage />);
  const table = await screen.findByRole("table", { name: "Audit events" });
  const older = screen.getByRole("button", { name: "Older" });
  older.focus();
  fireEvent.click(older);
  fireEvent.click(older);
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(older).toHaveFocus();
  expect(older).toHaveAttribute("aria-disabled", "true");
  expect(within(table).getByText("app_a")).toBeInTheDocument();
  release();
  expect(await screen.findAllByText("app_older")).not.toHaveLength(0);
  expect(older).toBeDisabled();
  await waitFor(() => expect(document.activeElement).toContainElement(screen.getByRole("table")));
  expect(document.activeElement).not.toBe(document.body);
});

it("leads to how long the entries stay", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ events: [event], has_more: false })),
  );
  const onOpenSettings = vi.fn();
  render(<AuditPage onOpenSettings={onOpenSettings} />);
  await screen.findByRole("table", { name: "Audit events" });
  fireEvent.click(screen.getByRole("button", { name: "Change how long they stay" }));
  expect(onOpenSettings).toHaveBeenCalledExactlyOnceWith("records");
});

it("asks again for the page that did not load, without the message beside the loading rows", async () => {
  let away = false;
  const asked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      asked.push(String(input));
      if (away) {
        return Response.json({ error: { message: "Control-plane storage is unavailable" } }, { status: 503 });
      }
      return String(input).includes("cursor=")
        ? Response.json({ events: [{ ...event, id: 1, target: "app_older" }], has_more: false })
        : Response.json({ events: [event], has_more: true, next_cursor: "next" });
    }),
  );
  render(<AuditPage />);
  await screen.findByRole("table", { name: "Audit events" });
  away = true;
  fireEvent.click(screen.getByRole("button", { name: "Older" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(/^Redgres could not reach its own data, so the audit log cannot be shown\.$/);
  away = false;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.getByText("Loading audit events.")).toBeInTheDocument();
  expect(document.activeElement).toHaveClass("audit-results");
  expect(await screen.findAllByText("app_older")).not.toHaveLength(0);
  expect(asked.at(-1)).toContain("cursor=next");
});
