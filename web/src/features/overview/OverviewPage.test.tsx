import { fireEvent, render, screen, within } from "@testing-library/react";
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

const postgresMetrics = {
  version: "18.7",
  uptime_seconds: 3723,
  connections: 4,
  max_connections: 100,
  latency_ms: 0.42,
  cache_hit_percent: 99.96,
  databases: 6,
  size_bytes: 25165824,
};
const poolerMetrics = {
  version: "1.26.2",
  pool_mode: "transaction",
  clients: 1200,
  max_clients: 2000,
  server_connections: 11,
  waiting_clients: 0,
  queries_per_second: 412,
  latency_ms: 0.12,
};

function answer(status: number, body: object) {
  vi.stubGlobal("fetch", vi.fn(async (url: string) =>
    url === "/api/v1/postgres/status" ? Response.json(body, { status }) : Response.json({}, { status: 500 }),
  ));
}

/** The figures of one service, as they are read out. */
function facts(service: string) {
  const list = screen.getByLabelText(service);
  return Object.fromEntries(
    within(list).getAllByRole("term").map((term) => [term.textContent, term.nextElementSibling?.textContent]),
  );
}

it("shows the version and the figures of PostgreSQL and PgBouncer", async () => {
  answer(200, { state: "ok", metrics: postgresMetrics, pooled: { state: "ok", metrics: poolerMetrics } });
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  await screen.findByText("18.7");
  expect(facts("PostgreSQL direct: Reachable")).toEqual({
    Version: "18.7",
    Uptime: "1h 2m",
    "Connections / max": "4 / 100",
    "Cache hits": "99.9%",
    Databases: "6",
    Size: "24.0\u00a0MB",
    Latency: "0.42 ms",
  });
  expect(facts("PgBouncer: Reachable")).toEqual({
    Version: "1.26.2",
    "Pool mode": "Transaction",
    "Clients / max": "1,200 / 2,000",
    "Server connections": "11",
    "Queries/s": "412",
    "Waiting clients": "0",
    Latency: "0.12 ms",
  });
});

it("says that a figure is unknown and never shows it as zero", async () => {
  const { databases, size_bytes, cache_hit_percent, ...known } = postgresMetrics;
  answer(200, { state: "ok", metrics: known, pooled: { state: "ok", metrics: { ...poolerMetrics, clients: undefined } } });
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  await screen.findByText("18.7");
  expect(facts("PostgreSQL direct: Reachable")).toMatchObject({ Databases: "Unknown", Size: "Unknown", "Cache hits": "Unknown" });
  const pgbouncer = screen.getByLabelText("PgBouncer: Reachable");
  expect(within(pgbouncer).getByText("Metrics unavailable")).toBeInTheDocument();
  expect(within(pgbouncer).queryByText("1.26.2")).not.toBeInTheDocument();
});

it("keeps the services when their figures did not load", async () => {
  answer(503, { error: { code: "dependency_unavailable", message: "No" } });
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  expect(await screen.findAllByText("Metrics unavailable")).toHaveLength(3);
  expect(screen.getByLabelText("PostgreSQL direct: Reachable")).toBeInTheDocument();
});

it("shows no figures for a PgBouncer that is not set up", async () => {
  answer(200, { state: "ok", metrics: postgresMetrics, pooled: { state: "not_configured" } });
  const without = components.map((item) => (item.id === "pgbouncer" ? { ...item, state: "not_configured" as const } : item));
  render(<OverviewPage statusComponents={without} statusLoading={false} />);
  await screen.findByText("18.7");
  const pgbouncer = screen.getByLabelText("PgBouncer: Not set up");
  expect(within(pgbouncer).queryByRole("term")).not.toBeInTheDocument();
  expect(within(pgbouncer).queryByText("Metrics unavailable")).not.toBeInTheDocument();
});
