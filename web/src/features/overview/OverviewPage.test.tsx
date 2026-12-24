import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { StatusComponent } from "../../api/status";
import OverviewPage from "./OverviewPage";

const components: StatusComponent[] = [
  { id: "redgres_state", state: "ok" },
  { id: "postgres_direct", state: "ok" },
  { id: "pgbouncer", state: "ok" },
  { id: "redis", state: "ok" },
];

function stubServer() {
  const server = { away: true, asked: [] as string[] };
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    server.asked.push(url);
    if (server.away || !url.startsWith("/api/v1/audit")) {
      return Response.json({}, { status: 500 });
    }
    return Response.json({ events: [], has_more: false });
  }));
  return server;
}

afterEach(() => vi.unstubAllGlobals());

it("offers one button for the whole page when the service state is not known", async () => {
  const server = stubServer();
  const onRefreshStatus = vi.fn();
  const problem = "Redgres did not answer, so it is not known what is running.";
  render(<OverviewPage statusError={problem} statusLoading={false} onRefreshStatus={onRefreshStatus} />);
  expect(screen.getAllByRole("alert").map((alert) => alert.textContent)).toEqual([problem]);
  server.asked.length = 0;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(onRefreshStatus).toHaveBeenCalledTimes(1);
  expect(server.asked).toContain("/api/v1/audit?limit=8");
});

it("asks for the last events alone when only they did not load", async () => {
  const server = stubServer();
  const onRefreshStatus = vi.fn();
  render(<OverviewPage statusComponents={components} statusLoading={false} onRefreshStatus={onRefreshStatus} />);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    /^Redgres did not answer, so the last events cannot be shown\.$/,
  );
  server.away = false;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Recent audit" })).toHaveFocus();
  expect(await screen.findByText("No audit events.")).toBeInTheDocument();
  expect(onRefreshStatus).not.toHaveBeenCalled();
});
