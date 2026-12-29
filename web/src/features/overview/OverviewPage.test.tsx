import { fireEvent, render, screen, within, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { StatusComponent } from "../../api/status";
import OverviewPage from "./OverviewPage";
import { settled } from "../../test/settled";

const components: StatusComponent[] = [
  { id: "redgres_state", state: "ok" },
  { id: "postgres_direct", state: "ok" },
  { id: "pgbouncer", state: "ok" },
  { id: "redis", state: "ok" },
];

function stubServer() {
  const server = { away: true, asked: [] as string[] };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      server.asked.push(url);
      if (server.away || !url.startsWith("/api/v1/audit")) {
        return Response.json({}, { status: 500 });
      }
      return Response.json({ events: [], has_more: false });
    }),
  );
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
  await settled();
});

it("says on the setup address that it is not encrypted, and leads to the domain", async () => {
  stubServer();
  vi.stubGlobal("location", new URL("http://203.0.113.10:8989/"));
  const onNavigate = vi.fn();
  render(<OverviewPage statusComponents={components} statusLoading={false} onNavigate={onNavigate} />);
  expect(screen.getByText(/^This address is not encrypted/)).toHaveTextContent(
    /^This address is not encrypted, so a password you type or reveal here could be read on its way\. Use your own domain instead\.$/,
  );
  fireEvent.click(screen.getByRole("button", { name: "your own domain" }));
  expect(onNavigate).toHaveBeenCalledExactlyOnceWith("domain");
  await settled();
});

it.each(["https://console.example.com/", "http://127.0.0.1:8790/", "http://localhost:8790/", "http://[::1]:8790/"])(
  "says nothing about encryption on %s",
  async (address) => {
    stubServer();
    vi.stubGlobal("location", new URL(address));
    render(<OverviewPage statusComponents={components} statusLoading={false} onNavigate={vi.fn()} />);
    expect(screen.getByRole("heading", { name: "Overview" })).toBeInTheDocument();
    expect(screen.queryByText(/not encrypted/)).not.toBeInTheDocument();
    await settled();
  },
);

it("says only once that somebody typed the right password", async () => {
  stubServer();
  const since = "2026-12-28T09:00:00Z";
  const page = (hadPassword: number) => (
    <OverviewPage
      statusComponents={components}
      statusLoading={false}
      onNavigate={vi.fn()}
      signInBefore={{ at: since, address: "203.0.113.9", failed: 2, hadPassword }}
      findings={[
        { id: "redis_down", level: "serious", since, params: {} },
        { id: "password_known", level: "look", since, params: { count: 2, at: since } },
      ]}
    />
  );
  const { rerender } = render(page(2));
  const list = () => within(screen.getByRole("region", { name: "Needs a look" })).getAllByRole("listitem");
  expect(screen.getAllByText(/typed your right password/)).toHaveLength(1);
  expect(screen.getByRole("button", { name: "change your password" })).toBeInTheDocument();
  expect(list()).toHaveLength(1);
  // It happened while the owner was signed in, so nothing else says it.
  rerender(page(0));
  expect(screen.getAllByText(/typed your right password/)).toHaveLength(1);
  expect(list()).toHaveLength(2);
  await settled();
});

it("asks for the last events alone when only they did not load", async () => {
  const server = stubServer();
  const onRefreshStatus = vi.fn();
  render(<OverviewPage statusComponents={components} statusLoading={false} onRefreshStatus={onRefreshStatus} />);
  expect(await screen.findByRole("alert")).toHaveTextContent(/^Redgres did not answer, so the last events cannot be shown\.$/);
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

const databaseList = {
  databases: [
    { name: "shop", size_bytes: 20971520 },
    { name: "billing", size_bytes: 4194304 },
  ],
};

function answer(status: number, body: object, list: () => Response | Promise<Response> = () => Response.json(databaseList)) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      url === "/api/v1/postgres/status" ? Response.json(body, { status }) : url === "/api/v1/postgres/databases" ? list() : Response.json({}, { status: 500 }),
    ),
  );
}

/** The figures of one service, as they are read out. */
function facts(service: string) {
  const list = screen.getByLabelText(service);
  return Object.fromEntries(
    within(list)
      .getAllByRole("term")
      .map((term) => [term.textContent, term.nextElementSibling?.textContent]),
  );
}

it("shows the version and the figures of PostgreSQL and PgBouncer", async () => {
  answer(200, { state: "ok", metrics: postgresMetrics, pooled: { state: "ok", metrics: poolerMetrics } });
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  await screen.findByText("18.7");
  await screen.findByText("24.0 MB");
  expect(facts("PostgreSQL direct: Reachable")).toEqual({
    Version: "18.7",
    Uptime: "1h 2m",
    "Connections / max": "4 / 100",
    "Cache hits": "99.9%",
    Databases: "2",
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
  const { cache_hit_percent, ...known } = postgresMetrics;
  const body = { state: "ok", metrics: known, pooled: { state: "ok", metrics: { ...poolerMetrics, clients: undefined } } };
  answer(200, body, () => Response.json({}, { status: 503 }));
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  expect(await screen.findAllByText("Unknown")).toHaveLength(3);
  expect(facts("PostgreSQL direct: Reachable")).toMatchObject({ Databases: "Unknown", Size: "Unknown", "Cache hits": "Unknown" });
  const pgbouncer = screen.getByLabelText("PgBouncer: Reachable");
  expect(within(pgbouncer).getByText("Metrics unavailable")).toBeInTheDocument();
  expect(within(pgbouncer).queryByText("1.26.2")).not.toBeInTheDocument();
});

it("does not let the other figures wait for the size of the databases", async () => {
  let arrive = (_: Response) => {};
  answer(
    200,
    { state: "ok", metrics: postgresMetrics, pooled: { state: "ok", metrics: poolerMetrics } },
    () =>
      new Promise((resolve) => {
        arrive = resolve;
      }),
  );
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  await screen.findByText("18.7");
  expect(facts("PostgreSQL direct: Reachable")).toMatchObject({ Uptime: "1h 2m", Databases: "", Size: "" });
  await waitFor(() => expect(document.querySelector(".status-map")).toHaveAttribute("aria-busy", "false"));
  arrive(Response.json({ ...databaseList, truncated: true }));
  expect(await screen.findByText("2+")).toBeInTheDocument();
  expect(facts("PostgreSQL direct: Reachable")).toMatchObject({ Databases: "2+", Size: "24.0\u00a0MB+" });
});

it.each([
  // It refuses to store more then, which is a finding and stands above the services.
  ["noeviction", 950, null],
  ["allkeys-lru", 1003, "Redis is 100% full. When it is full, it deletes keys to make room."],
  ["allkeys-lru", 899, null],
])("says what a nearly full Redis does next: %s at %d of 1000", async (policy, used, warning) => {
  const metrics = {
    version: "8.2.9",
    uptime_seconds: 60,
    connected_clients: 1,
    used_memory_bytes: used,
    max_memory_bytes: 1000,
    max_memory_policy: policy,
    ops_per_sec: 0,
    db_size: 1,
    latency_ms: 0.2,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) =>
      url === "/api/v1/redis/status" ? Response.json({ state: "ok", metrics, acl_persistence: "file" }) : Response.json({}, { status: 500 }),
    ),
  );
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  expect(await screen.findByText("8.2.9")).toBeInTheDocument();
  if (warning) {
    expect(screen.getByText(warning)).toBeInTheDocument();
  } else {
    expect(screen.queryByText(/full/)).not.toBeInTheDocument();
  }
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

it("says that all connections are in use, and does not call PostgreSQL silent", async () => {
  answer(200, { state: "unavailable", reason: "too_many_connections", limit: 100, pooled: { state: "unavailable", reason: "starting" } });
  const refused: StatusComponent[] = [
    ...components.filter((item) => item.id !== "postgres_direct"),
    { id: "postgres_direct", state: "unavailable", reason: "too_many_connections" },
    { id: "tool_links", state: "not_configured" },
  ];
  render(<OverviewPage statusComponents={refused} statusLoading={false} />);
  const postgres = screen.getByLabelText("PostgreSQL direct: Unavailable");
  expect(await within(postgres).findByText("All 100 connections are in use. Stop a program that holds too many, then refresh.")).toBeInTheDocument();
  expect(within(postgres).queryByText("Metrics unavailable")).toBeNull();
  expect(screen.getByText("PostgreSQL direct refused the last check. The rest keeps working.")).toBeInTheDocument();
  expect(screen.getByText("It is starting or stopping. This takes a moment.")).toBeInTheDocument();
});

it("adds up the sizes it knows when one database is closed to Redgres", async () => {
  const closed = { databases: [...databaseList.databases, { name: "site1", size: "", size_bytes: null }], truncated: false };
  answer(200, { state: "ok", metrics: postgresMetrics, pooled: { state: "ok", metrics: poolerMetrics } }, () => Response.json(closed));
  render(<OverviewPage statusComponents={components} statusLoading={false} />);
  expect(await screen.findByText("24.0 MB+")).toBeInTheDocument();
  expect(facts("PostgreSQL direct: Reachable")).toMatchObject({ Databases: "3", Size: "24.0\u00a0MB+" });
});
