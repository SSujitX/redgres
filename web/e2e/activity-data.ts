import type { Page, Route } from "@playwright/test";
import type { Activity, ActivitySession, LargeTables, SlowQueries } from "../src/api/activity";

const json = (route: Route, body: unknown, status = 200) =>
  route.fulfill({ status, headers: { "Cache-Control": "no-store" }, json: { ...(body as object), request_id: "a".repeat(32) } });

export function session(more: Partial<ActivitySession> & { pid: number }): ActivitySession {
  return {
    id: `${more.pid}-1766900000000000-1766900000000000-1766900000000000`,
    who: "project",
    database: "shop",
    user: "shop_app",
    program: "",
    client: "172.19.0.4",
    state: "running",
    seconds: 4,
    transaction_seconds: 4,
    waits: "",
    blocked_by: [],
    blocks: false,
    locks: 0,
    query: "SELECT id, total FROM orders WHERE customer_id = 4711 ORDER BY created_at DESC",
    cut: false,
    may_end: true,
    ...more,
  };
}

/** A server on which nothing takes long. */
export const calmActivity: Activity = {
  at: "2026-12-28T10:30:10Z",
  sees_all: true,
  connections: {
    used: 11,
    max: 100,
    kept: 3,
    databases: [
      { database: "shop", used: 6, running: 1, open: 0, project: true },
      { database: "blog", used: 3, running: 0, open: 0, project: true },
      { database: "postgres", used: 2, running: 0, open: 0, project: false },
    ],
  },
  locks: { percent: 1 },
  sessions: [],
  more: false,
};

const update = "UPDATE products SET stock = stock - 1 WHERE id = 1207 RETURNING stock";

/** Somebody opened a transaction in a program and went to lunch, and the shop stands still behind it. */
export const stuckActivity: Activity = {
  ...calmActivity,
  connections: {
    used: 92,
    max: 100,
    kept: 3,
    databases: [
      { database: "shop", used: 71, running: 5, open: 2, project: true },
      { database: "blog", used: 9, running: 1, open: 0, project: true },
      { database: "customer_relationship_management_and_billing_of_the_year_2026", used: 6, running: 1, open: 1, project: true },
      { database: "analytics", used: 4, running: 1, open: 0, project: true },
      { database: "postgres", used: 2, running: 0, open: 0, project: false },
    ],
  },
  sessions: [
    session({
      pid: 4242,
      program: "DBeaver 25.3.1 - Main",
      client: "10.20.0.7",
      state: "open",
      seconds: 742,
      transaction_seconds: 771,
      blocks: true,
      query: "UPDATE products SET price = 24.9, label = '…' WHERE id = 1207",
    }),
    session({ pid: 4310, seconds: 96, transaction_seconds: 96, waits: "lock", blocked_by: [4242], blocks: true, query: update }),
    session({ pid: 4318, seconds: 61, transaction_seconds: 61, waits: "lock", blocked_by: [4310, 4242], query: update }),
    session({ pid: 4355, seconds: 12, transaction_seconds: 13, waits: "lock", blocked_by: [4242], query: "DELETE FROM cart_items WHERE product_id = 1207" }),
    session({
      pid: 3977,
      database: "customer_relationship_management_and_billing_of_the_year_2026",
      user: "customer_relationship_management_and_billing_of_the_year_2026",
      program: "node",
      state: "open",
      seconds: 5_460,
      transaction_seconds: 5_461,
      query: "SELECT '…'",
    }),
    session({
      pid: 4401,
      database: "analytics",
      user: "analytics",
      program: "Metabase v0.58",
      seconds: 214,
      transaction_seconds: 214,
      waits: "disk",
      query:
        "SELECT date_trunc('…', e.created_at) AS day, e.kind, count(*) AS events, count(DISTINCT e.visitor_id) AS visitors FROM events e LEFT JOIN visitors v ON v.id = e.visitor_id WHERE e.created_at >= now() - interval '…' AND v.country IN ('…', '…', '…') GROUP BY 1, 2 HAVING count(*) > 10 ORDER BY 1 DESC, 3 DESC, 4 DESC, e.kind COLLATE \"C\" LIMIT 5000 OFFSET 20000 FOR",
      cut: true,
    }),
    session({
      pid: 4402,
      who: "vacuum",
      database: "blog",
      user: "",
      client: "local",
      seconds: 38,
      transaction_seconds: 38,
      may_end: false,
      query: "autovacuum: VACUUM ANALYZE public.comments",
    }),
    session({
      pid: 4409,
      who: "administrator",
      database: "shop",
      user: "postgres",
      program: "psql",
      client: "local",
      seconds: 3,
      may_end: false,
      query: "SELECT pg_sleep(60)",
      waits: "timer",
    }),
  ],
};

/** One website takes locks in a loop and does not give them back. Its second connection makes thousands of tables. */
export const crowdedActivity: Activity = {
  ...calmActivity,
  locks: { percent: 96 },
  sessions: [
    session({ pid: 5120, locks: 9_214, state: "idle", seconds: 1_310, transaction_seconds: null, query: "SELECT pg_try_advisory_lock($1)" }),
    session({ pid: 5121, locks: 14_876, seconds: 38, transaction_seconds: 41, query: "CREATE TABLE import_4711 (LIKE orders INCLUDING ALL)" }),
    session({ pid: 5130, database: "blog", user: "blog", seconds: 6, transaction_seconds: 6 }),
  ],
};

export const slowQueries: SlowQueries = {
  state: "on",
  since: "2026-12-21T04:12:55Z",
  sees_all: true,
  queries: [
    {
      database: "analytics",
      user: "analytics",
      calls: 412,
      mean_ms: 41_283.4,
      total_ms: 17_008_760,
      share_percent: 61.2,
      rows: 1_204_133,
      query:
        "SELECT date_trunc($1, e.created_at) AS day, e.kind, count(*) AS events, count(DISTINCT e.visitor_id) AS visitors FROM events e LEFT JOIN visitors v ON v.id = e.visitor_id WHERE e.created_at >= now() - $2 GROUP BY 1, 2 ORDER BY 1 DESC",
      cut: false,
    },
    {
      database: "shop",
      user: "shop_app",
      calls: 18_402_118,
      mean_ms: 0.31,
      total_ms: 5_704_656,
      share_percent: 20.5,
      rows: 18_402_118,
      query: "SELECT * FROM sessions WHERE token = $1",
      cut: false,
    },
    {
      database: "shop",
      user: "shop_app",
      calls: 88_214,
      mean_ms: 18.7,
      total_ms: 1_649_601,
      share_percent: 5.9,
      rows: 882_140,
      query: "SELECT p.* FROM products p WHERE p.name ILIKE $1 ORDER BY p.sold DESC LIMIT $2",
      cut: false,
    },
    {
      database: "customer_relationship_management_and_billing_of_the_year_2026",
      user: "customer_relationship_management_and_billing_of_the_year_2026",
      calls: 96,
      mean_ms: 902.1,
      total_ms: 86_601,
      share_percent: 0.3,
      rows: 96,
      query: "INSERT INTO invoices (customer_id, number, total, issued_at) VALUES ($1, $2, $3, now()) RETURNING id",
      cut: false,
    },
    ...Array.from({ length: 9 }, (_, index) => ({
      database: "blog",
      user: "blog",
      calls: 900 - index,
      mean_ms: 0.004 + index,
      total_ms: 3.6 + index * 890,
      share_percent: 0.02,
      rows: 0,
      query: `UPDATE posts SET views = views + $1 WHERE id = $2 AND part = ${index}`,
      cut: false,
    })),
  ],
};

export const largeTables: LargeTables = {
  at: "2026-12-28T10:30:11Z",
  tables: [
    {
      database: "analytics",
      schema: "public",
      name: "events",
      size_bytes: 48_318_382_080,
      index_bytes: 13_421_772_800,
      estimated_rows: 412_883_120,
      dead_rows: 91_220_411,
      vacuum_late: true,
    },
    {
      database: "shop",
      schema: "public",
      name: "sessions",
      size_bytes: 2_254_857_830,
      index_bytes: 966_367_641,
      estimated_rows: 9_120_334,
      dead_rows: 1_204,
      vacuum_late: false,
    },
    {
      database: "customer_relationship_management_and_billing_of_the_year_2026",
      schema: "archive_of_the_old_system",
      name: "invoices_and_credit_notes_before_the_migration",
      size_bytes: 734_003_200,
      index_bytes: 104_857_600,
      estimated_rows: null,
      dead_rows: 0,
      vacuum_late: false,
    },
    ...Array.from({ length: 11 }, (_, index) => ({
      database: "blog",
      schema: "public",
      name: `comments_${2015 + index}`,
      size_bytes: 52_428_800 - index * 4_194_304,
      index_bytes: 8_388_608,
      estimated_rows: 120_000 - index * 9_000,
      dead_rows: 12,
      vacuum_late: false,
    })),
  ],
  unknown: [],
  more: false,
};

export type ActivityAnswers = { now?: unknown; queries?: unknown; tables?: unknown; status?: number };

/** What the page asks for. `answers` may be changed while the page is open. */
export async function mockActivity(page: Page, answers: ActivityAnswers = {}) {
  await page.route(/\/api\/v1\/postgres\/activity(\?.*)?$/, (route) => json(route, answers.now ?? calmActivity, answers.status));
  await page.route("**/api/v1/postgres/activity/queries", (route) => json(route, answers.queries ?? slowQueries));
  await page.route("**/api/v1/postgres/activity/tables", (route) => json(route, answers.tables ?? largeTables));
}

export const refused = (message: string) => ({ error: { code: "dependency_unavailable", message } });

/** What the server says when not even the console gets a connection. */
export const noneLeft = {
  error: {
    code: "dependency_unavailable",
    message: "All connections of PostgreSQL are in use, so Redgres gets none either. It keeps trying.",
    fields: { reason: "too_many_connections" },
  },
};

export const noRoomForLocks = {
  error: {
    code: "dependency_unavailable",
    message: "PostgreSQL has no room for locks left, so Redgres gets no answer from it. It keeps trying.",
    fields: { reason: "locks_full" },
  },
};
