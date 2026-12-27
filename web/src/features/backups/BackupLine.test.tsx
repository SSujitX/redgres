import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import BackupLine from "./BackupLine";
import { lastSeen } from "./lastSeen";

const now = "2026-12-25T14:11:00Z";
const good = { configured: true, overdue: false, last_run: { outcome: "succeeded" }, last_backup: { completed_at: "2026-12-25T02:41:07Z", failed_databases: [] } };
let status: object | null;

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(now), toFake: ["Date"] });
  vi.stubGlobal("fetch", async () => (status ? Response.json(status) : new Response("", { status: 503 })));
});
afterEach(() => {
  lastSeen.forget();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function show(body: object | null) {
  status = body;
  const onNavigate = vi.fn();
  await act(async () => {
    render(<BackupLine asked={0} onNavigate={onNavigate} />);
  });
  return onNavigate;
}

it.each<[string, object | null]>([
  ["all is well", good],
  ["nobody set backups up", { configured: false }],
  ["the server does not say", null],
  ["a new server has none yet", { configured: true, overdue: false, last_run: null, last_backup: null }],
  ["a copy is somewhere else", { ...good, copy_late: false, off_host: { last_good_at: "2026-12-20T02:41:07Z", failed: "key_refused" } }],
  ["the last one is old and none was due since, as with every Sunday or when they are off", { ...good, last_backup: { completed_at: "2026-12-19T14:00:00Z" } }],
])("says nothing when %s", async (_, body) => {
  await show(body);
  expect(document.body).toHaveTextContent(/^$/);
});

it.each<[string, object]>([
  ["No backup for 3 days.", { ...good, overdue: true, last_backup: { completed_at: "2026-12-22T14:00:00Z" } }],
  ["The last backup did not work.", { ...good, last_run: { outcome: "failed" } }],
  ["No copy of a backup has left this server for a week or more. If the server is lost, so are they all.", { ...good, copy_late: true }],
  ["The last backup did not work.", { ...good, copy_late: true, last_run: { outcome: "failed" } }],
  ["The last backup has no good copy of 2 databases.", { ...good, last_backup: { ...good.last_backup, failed_databases: [{ name: "a" }, { name: "b" }] } }],
])("says it in one line, with the way there: %s", async (words, body) => {
  const onNavigate = await show(body);
  expect(screen.getByRole("status")).toHaveTextContent(`${words} Backup and restore`);
  fireEvent.click(screen.getByRole("button", { name: "Backup and restore" }));
  expect(onNavigate).toHaveBeenCalledExactlyOnceWith("backups");
});

it("says that there is none when one was due", async () => {
  await show({ configured: true, overdue: true, last_run: null, last_backup: null });
  expect(screen.getByRole("status")).toHaveTextContent("There is no backup yet. Backup and restore");
});

it("stands there from the first moment at the next visit, and is gone when all is well again", async () => {
  await show({ ...good, last_run: { outcome: "failed" } });
  cleanup();
  const { unmount } = render(<BackupLine asked={0} onNavigate={() => {}} />);
  expect(screen.getByRole("status")).toHaveTextContent("The last backup did not work.");
  unmount();
  await show(good);
  expect(document.body).toHaveTextContent(/^$/);
  cleanup();
  render(<BackupLine asked={0} onNavigate={() => {}} />);
  expect(document.body).toHaveTextContent(/^$/);
});
