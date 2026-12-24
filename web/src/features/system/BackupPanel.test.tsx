import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import BackupPanel from "./BackupPanel";

function serve(status: number, body: unknown) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })),
  );
}

const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000).toISOString();

function fact(name: string) {
  return screen.getByText(name).nextElementSibling;
}

const healthy = {
  configured: true,
  last_run: { finished_at: hoursAgo(1), outcome: "succeeded" },
  last_backup: { completed_at: "2030-01-02T03:04:05.123Z", database_count: 3, size_bytes: 5 * 1024 * 1024 },
  last_restore_test: { completed_at: "2030-01-02T03:10:00Z", outcome: "succeeded" },
  off_host: { configured: true, completed: true, copied_at: "2030-01-02T03:20:00Z" },
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("BackupPanel", () => {
  it("shows the last backup, restore test and copy separately", async () => {
    serve(200, healthy);
    render(<BackupPanel />);
    expect(await screen.findByText("2 Jan 2030, 03:04:05 UTC")).toBeInTheDocument();
    expect(fact("Last backup")).toHaveTextContent("2 Jan 2030, 03:04:05 UTC3 databases, 5.0 MB");
    expect(fact("Last restore test")).toHaveTextContent("Passed2 Jan 2030, 03:10:00 UTC");
    expect(fact("Copy on another server")).toHaveTextContent("Copied2 Jan 2030, 03:20:00 UTC");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("never presents missing evidence as success", async () => {
    serve(200, {
      configured: true,
      last_run: { finished_at: hoursAgo(1), outcome: "failed", failure_code: "restore_test" },
      last_backup: { completed_at: hoursAgo(1), database_count: 1 },
      last_restore_test: { completed_at: hoursAgo(1), outcome: "failed" },
      off_host: { configured: true, completed: false },
    });
    render(<BackupPanel />);
    expect(await screen.findByRole("alert")).toHaveTextContent("The last backup run failed.");
    expect(fact("Last backup")).toHaveTextContent(/1 databaseThe last run failed$/);
    expect(fact("Last backup")?.parentElement).toHaveClass("backup-bad");
    expect(screen.getAllByRole("alert")).toHaveLength(1);
    expect(fact("Last restore test")).toHaveTextContent(/^Failed/);
    expect(fact("Copy on another server")).toHaveTextContent("Not copied");
  });

  it("names the databases that have no good backup", async () => {
    serve(200, {
      ...healthy,
      last_run: { finished_at: hoursAgo(1), outcome: "failed", failure_code: "postgres_backup_failed" },
      last_backup: {
        ...healthy.last_backup,
        failed_databases: [
          { name: "shop_\u202edb", reason: "restore_failed", last_good_at: "2029-12-30T03:04:05Z" },
          { name: "closed", reason: "no_connections", last_good_at: null },
        ],
      },
      last_restore_test: { completed_at: "2030-01-02T03:10:00Z", outcome: "failed" },
    });
    render(<BackupPanel />);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("These databases have no good backup in the last run:");
    const items = screen.getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent(/^shop_.*dbIts dump did not pass the restore test\. Last good backup: 30 Dec 2029, 03:04:05 UTC$/);
    expect(items[0].textContent).not.toContain("\u202e");
    expect(items[1]).toHaveTextContent("closedIt accepts no connections. This server keeps no good backup of it.");
    expect(fact("Last restore test")).toHaveTextContent(/^Failed for 1 database/);
    expect(fact("Last backup")).toHaveTextContent("3 databases");
  });

  it("warns when the newest backup is old, and when only this server has it", async () => {
    serve(200, { configured: true, last_backup: { completed_at: hoursAgo(48) }, off_host: { configured: false } });
    render(<BackupPanel />);
    expect(await screen.findByRole("alert")).toHaveTextContent("There is no backup from the last 36 hours.");
    expect(fact("Last restore test")).toHaveTextContent("Not run yet");
    expect(fact("Copy on another server")).toHaveTextContent("Losing this server also loses its backups.");
  });

  it("does not call an unfinished or unknown restore test failed", async () => {
    serve(200, {
      configured: true,
      last_backup: { completed_at: hoursAgo(1) },
      last_restore_test: { completed_at: hoursAgo(1), outcome: "running" },
    });
    render(<BackupPanel />);
    expect(await screen.findByText("Result not reported")).toBeInTheDocument();
    expect(screen.queryByText(/failed/i)).not.toBeInTheDocument();
  });

  it.each([
    ["a failed restore test", { completed_at: hoursAgo(2), outcome: "failed" }, "The last restore test failed"],
    ["an old restore test", { completed_at: hoursAgo(24 * 40), outcome: "succeeded" }, "No restore test has passed in the last 30 days"],
  ])("warns about %s", async (_name, last_restore_test, copy) => {
    serve(200, { configured: true, last_backup: { completed_at: hoursAgo(1) }, last_restore_test });
    render(<BackupPanel />);
    expect(await screen.findByRole("alert")).toHaveTextContent(copy);
  });

  it("flags a copy that is older than the last backup", async () => {
    serve(200, {
      configured: true,
      last_backup: { completed_at: hoursAgo(1) },
      off_host: { configured: true, completed: true, copied_at: hoursAgo(24 * 60) },
    });
    render(<BackupPanel />);
    expect(await screen.findByText("Older than the last backup")).toBeInTheDocument();
  });

  it.each([
    [200, { configured: false }, "Backups are not set up on this server."],
    [
      503,
      { error: { code: "dependency_unavailable", message: "Backup status is unavailable" } },
      "Redgres could not read the result of the last backup, so it is not known whether the backups work.",
    ],
    [200, {}, "Redgres did not answer, so it is not known whether the backups work."],
  ])("explains status %s with body %o", async (status, body, copy) => {
    serve(status, body);
    render(<BackupPanel />);
    expect(await screen.findByText(new RegExp(copy.replace(/\./g, "\\.")))).toBeInTheDocument();
    expect(screen.queryByText("Last backup")).not.toBeInTheDocument();
  });

  it("asks again when the button is pressed, and the heading has the focus", async () => {
    serve(503, { error: { code: "dependency_unavailable", message: "x" } });
    render(<BackupPanel />);
    const again = await screen.findByRole("button", { name: "Try again" });
    serve(200, { configured: true, last_backup: { completed_at: hoursAgo(1) } });
    fireEvent.click(again);
    expect(screen.getByRole("heading", { name: "Backups" })).toHaveFocus();
    expect(await screen.findByText("Not run yet")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
