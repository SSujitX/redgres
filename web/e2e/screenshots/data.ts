/**
 * What the console shows in the published pictures: the server of a small web agency, with a book shop, a hotel and a
 * museum among its customers. The companies, their data and their addresses are made up. Names end in example.com, and addresses come from the ranges kept for documentation
 * (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24). Nothing here is a person, a password or a real server.
 * Everything is fixed, so that a second run gives the same pictures.
 *
 * The story behind it, which all pages have to agree on: Wednesday morning, 30 December 2026. On Monday at noon the
 * owner made a backup, upgraded Redgres, restarted PostgreSQL once, and turned on the second step, the messages, two
 * backups a day and their copies to a storage outside. All is well since then.
 */
import type { Page, WebSocketRoute } from "@playwright/test";
import type { Activity, ActivitySession, LargeTables, SlowQueries } from "../../src/api/activity";
import type { Alerts } from "../../src/api/alerts";
import type { Copies, SentCopy } from "../../src/api/copies";
import type { Backup } from "../../src/api/backups";
import type { PostgresAccess } from "../../src/api/postgresAccess";
import { backup as oneBackup, calmBackups, everyDay, nightRun } from "../backups-data";
import { calmHealth, finishedDomain } from "../domain-data";
import { extensionsAnswer, installed, onIn, packages } from "../extensions-data";
import { calmHistory, calmStats, quietState, serverNow } from "../server-data";

const KIB = 1024;
const MIB = 1024 ** 2;
const GIB = 1024 ** 3;
const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

export const now = Date.parse("2026-12-30T10:42:08Z");
const ago = (ms: number) => new Date(now - ms).toISOString().replace(/\.\d{3}Z$/, "Z");
/** The same moment for what the tests see at another time. */
const later = (at: string) => new Date(Date.parse(at) + now - serverNow).toISOString();
/** The restart of PostgreSQL on Monday. */
const postgresStarted = "2026-12-28T13:06:20Z";
const requestId = "0".repeat(32);
/** The one on the server. */
const newestRelease = "1.6.3";

const session = {
  owner: { username: "admin" },
  csrf_token: "0".repeat(64),
  sign_in: { at: "2026-12-29T09:02:33Z", address: "198.51.100.24", failed: 0, had_password: 0 },
  capabilities: [
    "platform.read",
    "platform.network",
    "platform.settings",
    "platform.terminal",
    "platform.logs",
    "platform.care",
    "platform.keys",
    "audit.read",
    ...["postgres", "redis"].flatMap((engine) => ["read", "provision", "credentials", "destructive"].map((right) => `${engine}.${right}`)),
  ],
  tool_links: { pgadmin: "https://pgadmin.example.com", redisinsight: "https://redis.example.com" },
  expert_tools: { pgadmin_login: true },
  version: newestRelease,
  system: "debian",
  request_id: requestId,
};

const status = {
  components: ["redgres_state", "postgres_direct", "pgbouncer", "redis", "tool_links"].map((id) => ({ id, state: "ok" })),
  findings: [],
  request_id: requestId,
};

const redisStatus = {
  state: "ok",
  metrics: {
    version: "8.12.2",
    uptime_seconds: 14 * 86_400 + 7 * 3600,
    connected_clients: 14,
    used_memory_bytes: 183.4 * MIB,
    max_memory_bytes: 1 * GIB,
    max_memory_policy: "noeviction",
    ops_per_sec: 1284,
    db_size: 18_412,
    latency_ms: 0.31,
  },
  acl_persistence: "file",
  request_id: requestId,
};

/* ---------------------------------------------------------------- Audit */

/** The last thing that the key of the pipeline did. The page of the keys has it, too. */
const pipelineUsed = "2026-12-30T10:20:42Z";

const event = (id: number, at: string, action: string, target: string, actor = "admin") => ({
  id,
  actor,
  action,
  target,
  outcome: "success",
  request_id: [3, 5, 7, 11].map((factor) => ((id * factor * 2_654_435_761) % 2 ** 32).toString(16).padStart(8, "0")).join(""),
  client_ip: actor === "admin" ? "198.51.100.24" : "192.0.2.61",
  created_at: at,
});

const events = [
  event(4218, "2026-12-30T10:38:56Z", "terminal.open", "root"),
  event(4217, pipelineUsed, "postgres.credential.reveal", "hotel", "key deploy pipeline"),
  event(4216, "2026-12-30T09:17:43Z", "postgres.rows.update", "bookshop"),
  event(4215, "2026-12-30T08:35:51Z", "redis.user.create", "mailing_queue"),
  event(4214, "2026-12-30T08:29:36Z", "owner.login.code", "admin"),
  event(4213, "2026-12-29T16:05:27Z", "postgres.credential.rotate", "analytics"),
  event(4212, "2026-12-29T15:29:12Z", "postgres.access", "open to 192.0.2.0/26 and 1 more"),
  event(4211, "2026-12-29T11:48:19Z", "server.update", "all"),
  event(4210, "2026-12-29T09:02:33Z", "owner.login.code", "admin"),
  event(4209, "2026-12-28T16:20:05Z", "backup.download", "2026-12-28 12:50 UTC"),
  event(4208, "2026-12-28T15:41:27Z", "postgres.extension.on", "vector in bookshop"),
  event(4207, "2026-12-28T15:39:58Z", "postgres.extension.install", "vector"),
  event(4206, "2026-12-28T14:12:10Z", "apikey.create", "assistant, read only"),
  event(4205, "2026-12-28T13:58:46Z", "backup.copies", "s3.example.com"),
  event(4204, "2026-12-28T13:44:02Z", "postgres.role.limit", "bookshop"),
  event(4203, "2026-12-28T13:31:44Z", "alerts.way.add", "email"),
];

/* ----------------------------------------------------------- PostgreSQL */

/** `size` is that of its tables and of what PostgreSQL adds. Three are quiet: PgBouncer has closed their connections. */
const databases = [
  { name: "analytics", size: 3.71 * GIB, connections: 9 },
  { name: "bookshop", size: 471 * MIB, connections: 18 },
  { name: "hotel", size: 9.4 * MIB, connections: 0 },
  { name: "mailing", size: 41.7 * MIB, connections: 4 },
  { name: "museum", size: 88.2 * MIB, connections: 0 },
  { name: "wiki", size: 126 * MIB, connections: 0 },
].map(({ name, size, connections }) => ({
  name,
  owner: `app_${name}`,
  managed: true,
  size: `${Math.round(size / MIB)} MB`,
  size_bytes: Math.round(size),
  connection_count: connections,
}));

/** With those of Redgres itself, which stand under `postgres` and in no project. */
const connectionsInUse = databases.reduce((sum, { connection_count }) => sum + connection_count, 3);
const mostConnections = 200;

/** What the package sources had for PostgreSQL 19 on 26 December 2026, as docs/COMPATIBILITY.md says. */
const versions: Record<string, string> = { vector: "1.0.0", postgis: "3.7.1", h3: "4.2.3", ip4r: "2.4.3", hypopg: "1.4.6" };

/** pgvector was installed for the book shop, PostGIS is offered with what it brings, and PostgreSQL counts its queries. */
const extensionList = extensionsAnswer(
  {
    vector: { ...installed([{ name: "bookshop", version: versions.vector }]), version: versions.vector },
    pg_trgm: onIn("bookshop", "wiki"),
    unaccent: onIn("wiki"),
    citext: onIn("bookshop", "mailing", "museum"),
    "uuid-ossp": onIn("hotel"),
    btree_gist: onIn("hotel"),
    pg_stat_statements: { ...onIn("analytics", "bookshop"), loaded: true },
    pgcrypto: onIn("bookshop", "museum"),
  },
  { databases: databases.map(({ name }) => name), major: 19, preload: "redgres", looked_at: ago(3.2 * HOUR), request_id: requestId },
);
/** The examples of the tests have the packages of PostgreSQL 18. */
const extensions = {
  ...extensionList,
  extensions: extensionList.extensions.map((row) =>
    row.package && packages[row.name]
      ? { ...row, package: { ...row.package, name: row.package.name.replace("postgresql-18-", "postgresql-19-"), version: `${versions[row.name]}-1.pgdg13+1` } }
      : row,
  ),
};

const postgresStatus = {
  state: "ok",
  metrics: {
    version: "19.0",
    uptime_seconds: Math.round((now - Date.parse(postgresStarted)) / 1000),
    connections: connectionsInUse,
    max_connections: mostConnections,
    latency_ms: 0.38,
    cache_hit_percent: 99.42,
  },
  pooled: {
    state: "ok",
    metrics: {
      version: "1.26.2",
      pool_mode: "transaction",
      clients: 86,
      max_clients: 1000,
      server_connections: 21,
      waiting_clients: 0,
      queries_per_second: 412,
      latency_ms: 0.12,
    },
  },
  request_id: requestId,
};

const database = {
  ...databases.find(({ name }) => name === "bookshop"),
  can_take_over: false,
  connection_limit: 40,
  owner_connections: 18,
  collation: "en_US.UTF-8",
  ctype: "en_US.UTF-8",
  locale_provider: "libc",
  locale: null,
  security: {
    public_can_connect: false,
    owner_is_superuser: false,
    owner_can_login: true,
    owner_createdb: false,
    owner_createrole: false,
    owner_replication: false,
  },
  saved_credential: { status: "present", reason: "" },
};

const connection = {
  database: "bookshop",
  owner: "app_bookshop",
  saved_credential: { status: "present", reason: "" },
  masked_direct_url: "postgresql://app_bookshop:********@db.example.com:5432/bookshop?sslmode=require",
  masked_pooled_url: "postgresql://app_bookshop:********@db.example.com:6432/bookshop?sslmode=require",
  reach: "network",
  request_id: requestId,
};

const tables = (
  [
    ["categories", 48, 56 * KIB],
    ["coupons", 212, 96 * KIB],
    ["invoices", 61_830, 48.1 * MIB],
    ["order_items", 194_207, 118 * MIB],
    ["orders", 63_418, 74.3 * MIB],
    ["payments", 62_977, 39.6 * MIB],
    ["products", 1_846, 6.2 * MIB],
    ["returns", 1_204, 1.1 * MIB],
    ["shipments", 60_115, 31.8 * MIB],
    ["stock_moves", 288_340, 142 * MIB],
    ["suppliers", 37, 48 * KIB],
    ["warehouses", 3, 32 * KIB],
  ] as const
).map(([name, rows, size]) => ({ schema: "public", name, owner: "app_bookshop", readable: true, estimated_rows: rows, size_bytes: Math.round(size) }));

const column = (name: string, type: string, nullable = false, primary_key = false) => ({
  name,
  type,
  nullable,
  has_default: primary_key,
  primary_key,
  editable: true,
  sortable: true,
});

const orderColumns = [
  column("id", "bigint", false, true),
  column("number", "text"),
  column("status", "text"),
  column("total", "numeric(10,2)"),
  column("country", "text"),
  column("placed_at", "timestamp with time zone"),
  column("shipped_at", "timestamp with time zone", true),
  column("note", "text", true),
];

const countries = ["Portugal", "Norway", "Germany", "Spain", "Ireland", "Poland", "Portugal", "Austria", "France", "Denmark"];
const notes = [null, null, "Leave at front desk", null, null, null, "Gift wrap", null, "Ordered twice", null];

const orders = Array.from({ length: 50 }, (_, index) => {
  const id = 63_418 - index;
  // One every seven minutes, give or take three.
  const placed = Math.round((index * 7.3 + 4 + ((id * 47) % 61) / 10 - 3) * 60) * 1000;
  // An order leaves the shop after about an hour and a half.
  const state = index === 8 ? "cancelled" : index < 6 ? "paid" : index < 12 ? "packed" : "shipped";
  return {
    id,
    number: `SO-${id}`,
    status: state,
    total: (18.5 + ((id * 7919) % 26_300) / 100).toFixed(2),
    country: countries[(id * 7) % countries.length],
    placed_at: ago(placed).replace("Z", "+00:00"),
    shipped_at: state === "shipped" ? ago(placed - (78 + ((id * 13) % 9)) * MINUTE - ((id * 37) % 60) * 1000).replace("Z", "+00:00") : null,
    note: notes[index % notes.length],
  };
});

const rows = {
  columns: orderColumns.map(({ name }) => name),
  column_details: orderColumns,
  rows: orders,
  refs: orders.map(({ id }) => `row-${id}`),
  cut: orders.map(() => []),
  total: 63_418,
  total_exact: true,
  offset: 0,
  limit: 50,
  request_id: requestId,
};

const access: { access: PostgresAccess; request_id: string } = {
  access: {
    available: true,
    open: true,
    applying: false,
    asked: "open",
    failed: "",
    closed_because: "",
    not_renewed_since: "",
    address: "db.example.com",
    suggested_address: "db.example.com",
    sources: ["198.51.100.24/32", "192.0.2.0/26"],
    direct_port: "5432",
    pooled_port: "6432",
    firewall: "on",
    certificate: "trusted",
    your_address: "198.51.100.24",
  },
  request_id: requestId,
};

/* ------------------------------------------------------------- Activity */

const project: Pick<ActivitySession, "who" | "waits" | "blocked_by" | "blocks" | "locks" | "cut" | "may_end"> = {
  who: "project",
  waits: "",
  blocked_by: [],
  blocks: false,
  locks: 0,
  cut: false,
  may_end: true,
};

/** The owner moves the stock of one warehouse to another in a program of his own, and an order that leaves has to wait. */
const activity: Activity & { request_id: string } = {
  at: ago(0),
  sees_all: true,
  connections: {
    used: connectionsInUse,
    max: mostConnections,
    kept: 13,
    databases: [
      { database: "bookshop", used: 18, running: 2, open: 0, project: true },
      { database: "analytics", used: 9, running: 0, open: 0, project: true },
      { database: "mailing", used: 4, running: 0, open: 0, project: true },
      { database: "postgres", used: 3, running: 0, open: 0, project: false },
    ],
  },
  locks: { percent: 2 },
  sessions: [
    {
      ...project,
      id: "81277-1767090872114208-1767091314402117",
      pid: 81277,
      database: "bookshop",
      user: "app_bookshop",
      program: "DBeaver 25.3.1",
      client: "198.51.100.24",
      state: "running",
      seconds: 14,
      transaction_seconds: 14,
      blocks: true,
      query: "UPDATE stock_moves SET warehouse_id = 3 WHERE warehouse_id = 2",
    },
    {
      ...project,
      id: "81264-1767090015530871-1767091319007730",
      pid: 81264,
      database: "bookshop",
      user: "app_bookshop",
      program: "bookshop-web",
      client: "127.0.0.1",
      state: "running",
      seconds: 9,
      transaction_seconds: 9,
      waits: "lock",
      blocked_by: [81277],
      query: "UPDATE stock_moves SET settled = true WHERE order_id = 63407",
    },
  ],
  more: false,
  request_id: requestId,
};

/** All queries together took this long since PostgreSQL started. */
const allQueriesMs = 4_272_000;

const slowQueries: SlowQueries & { request_id: string } = {
  state: "on",
  since: postgresStarted,
  sees_all: true,
  queries: (
    [
      // Every half hour. The log has the last two.
      ["analytics", 91, 11_842.6, 8_190, "SELECT page, count(*) AS views FROM page_views WHERE at >= $1 GROUP BY page ORDER BY 2 DESC"],
      ["bookshop", 73_682, 14.2, 1_325_804, "SELECT id, name, price FROM products WHERE name ILIKE $1 ORDER BY sold DESC LIMIT $2"],
      ["bookshop", 3_497_761, 0.19, 3_497_761, "SELECT id, name, price, stock FROM products WHERE id = $1"],
      [
        "bookshop",
        547,
        731.4,
        10_940,
        "SELECT p.id, p.name, sum(i.quantity) FROM order_items i JOIN products p ON p.id = i.product_id WHERE i.placed_at > now() - $1::interval GROUP BY p.id, p.name ORDER BY 3 DESC LIMIT $2",
      ],
      ["bookshop", 547, 502.8, 13_449, "UPDATE stock_moves SET settled = $1 WHERE settled = $2 AND created_at < now() - $3::interval"],
      ["mailing", 4_688, 38.6, 2_343_277, "SELECT id, email_hash, list FROM subscriptions WHERE list = $1 AND confirmed ORDER BY id LIMIT $2 OFFSET $3"],
      ["analytics", 1_450_129, 0.09, 1_450_129, "INSERT INTO page_views (visitor_id, page, at) VALUES ($1, $2, now())"],
      ["bookshop", 57_737, 1.3, 412_806, "SELECT id, number, status, total FROM orders WHERE customer_id = $1 ORDER BY placed_at DESC LIMIT $2"],
      ["wiki", 2_335, 22.8, 19_614, "SELECT id, title, ts_rank(search, q) FROM pages, websearch_to_tsquery($1) q WHERE search @@ q ORDER BY 3 DESC LIMIT $2"],
      ["hotel", 10_476, 3.1, 94_284, "SELECT room_id, during FROM bookings WHERE during && tstzrange($1, $2) ORDER BY room_id"],
      ["museum", 115, 184.0, 7_130, "SELECT day, sum(sold) AS sold, sum(places) AS places FROM hours WHERE day >= $1 GROUP BY 1 ORDER BY 1"],
      ["museum", 1_445, 0.62, 1_445, "INSERT INTO tickets (hour_id, visitors, price, code, bought_at) VALUES ($1, $2, $3, $4, $5)"],
    ] as const
  ).map(([name, calls, mean, count, query]) => ({
    database: name,
    user: `app_${name}`,
    calls,
    mean_ms: mean,
    total_ms: calls * mean,
    share_percent: ((calls * mean) / allQueriesMs) * 100,
    rows: count,
    query,
    cut: false,
  })),
  request_id: requestId,
};

/** Those of the book shop have the sizes of its own page. */
const largeTables: LargeTables & { request_id: string } = {
  at: ago(0),
  tables: (
    [
      ["analytics", "page_views", 2_703, 1_044, 11_804_312],
      ["analytics", "visitors", 741, 262, 1_926_410],
      ["analytics", "daily_pages", 268, 96, 842_118],
      ["bookshop", "stock_moves", 142, 41.2, 288_340],
      ["bookshop", "order_items", 118, 34, 194_207],
      ["wiki", "revisions", 84.1, 6.2, 18_204],
      ["bookshop", "orders", 74.3, 17.6, 63_418],
      ["bookshop", "invoices", 48.1, 9.3, 61_830],
      ["museum", "tickets", 47.2, 15.1, 214_806],
      ["bookshop", "payments", 39.6, 11.2, 62_977],
      ["bookshop", "shipments", 31.8, 8.4, 60_115],
      ["mailing", "subscriptions", 24.6, 9.8, 96_532],
      ["museum", "pictures", 21.4, 1.9, 8_117],
      ["wiki", "pages", 18.9, 5.5, 1_306],
    ] as const
  ).map(([name, table, size, indexes, count]) => ({
    database: name,
    schema: "public",
    name: table,
    size_bytes: Math.round(size * MIB),
    index_bytes: Math.round(indexes * MIB),
    estimated_rows: count,
    dead_rows: Math.round(count / 240),
    vacuum_late: false,
  })),
  unknown: [],
  more: false,
  request_id: requestId,
};

/* ---------------------------------------------------------------- Redis */

const key = (name: string, type: string, length: number, size: number, ttl: number | null, preview: string | null = null) => ({
  id: `key-${name}`,
  name,
  printable: true,
  type,
  ttl_ms: ttl,
  size_bytes: Math.round(size),
  length,
  preview,
});

const keys = [
  key("analytics:daily:2026-12-29", "hash", 18, 1.1 * KIB, 13 * DAY),
  key("analytics:popular-pages", "zset", 340, 21.7 * KIB, null),
  key("bookshop:cart:1f0c94", "hash", 3, 296, 5.2 * HOUR),
  key("bookshop:currency", "string", 3, 56, null, "EUR"),
  key("bookshop:featured", "list", 12, 344, null),
  key("bookshop:rates:eur", "hash", 31, 1.4 * KIB, 41 * MINUTE),
  key("bookshop:recent-orders", "stream", 1_000, 88.4 * KIB, null),
  key("bookshop:search:popular", "zset", 200, 9.6 * KIB, 12 * HOUR),
  key("bookshop:visits:2026-12-30", "string", 6, 72, 30 * DAY, "184392"),
  key("hotel:free:2027-01-02", "set", 9, 608, 4.2 * HOUR),
  key("hotel:reminders", "zset", 63, 4.9 * KIB, null),
  key("mailing:queue", "list", 1_208, 164 * KIB, null),
  key("mailing:sent:2026-12-30", "string", 4, 72, 30 * DAY, "1304"),
  key("sessions:1c7e40", "hash", 5, 392, 18 * MINUTE),
  key("sessions:39fa02", "hash", 5, 392, 26 * MINUTE),
];

const keyGroups = {
  prefix: "",
  groups: [
    { prefix: "analytics:", count: 214, deeper: true, printable: true },
    { prefix: "bookshop:", count: 7_248, deeper: true, printable: true },
    { prefix: "hotel:", count: 63, deeper: true, printable: true },
    { prefix: "mailing:", count: 1_508, deeper: true, printable: true },
    { prefix: "sessions:", count: 9_377, deeper: false, printable: true },
  ],
  single: 2,
  scanned: 18_412,
  db_size: 18_412,
  complete: true,
  request_id: requestId,
};

/** The worker takes the jobs of the newsletter and nothing else. It is new, and its program asked for more at first. */
const queueUser = "mailing_queue";

const redisUsers = {
  state: "ok",
  users: [
    { username: "analytics", key_pattern: "analytics:*", preset: "cache-read-write" },
    { username: "bookshop", key_pattern: "bookshop:*", preset: "app" },
    { username: "default", key_pattern: "*", preset: "custom", protected: true, rule_fidelity: "limited" },
    { username: "hotel", key_pattern: "hotel:*", preset: "cache-read-write" },
    { username: "mailing", key_pattern: "mailing:*", preset: "app" },
    { username: queueUser, key_pattern: "mailing:*", preset: "queue-worker", queue_kind: "lists" },
    { username: "sessions", key_pattern: "sessions:*", preset: "cache-read-write" },
  ].map((user) => ({ enabled: true, protected: false, rule_fidelity: "exact", ...user })),
  truncated: false,
  request_id: requestId,
};

/** The commands of the preset for lists, in internal/redisadmin/presets.go. */
const listCommands = [
  ...["blmove", "blmpop", "blpop", "brpop", "brpoplpush", "echo", "hello", "lindex", "linsert", "llen", "lmove", "lmpop"],
  ...["lpop", "lpos", "lpush", "lrange", "ltrim", "ping", "quit", "rpop", "rpoplpush", "rpush"],
];

const redisUser = {
  state: "ok",
  user: { ...redisUsers.users.find(({ username }) => username === queueUser), commands: listCommands, categories: [], channels: [], by_hand: [] },
  request_id: requestId,
};

const redisConnection = {
  username: queueUser,
  saved_credential: { status: "present" },
  masked_url: `redis://${queueUser}:********@127.0.0.1:6380/0`,
  masked_containers_url: `redis://${queueUser}:********@redgres-redis:6379/0`,
  reach: "server",
  request_id: requestId,
};

const redisRefused = {
  refused: [
    { reason: "command", command: "zadd", printable: true, in_script: false, count: 4, first_at: ago(2.05 * HOUR), last_at: ago(1.9 * HOUR), can_allow: true },
    {
      reason: "key",
      command: "lpush",
      name_start: "newsletter:…",
      printable: true,
      in_script: false,
      count: 2,
      first_at: ago(2.08 * HOUR),
      last_at: ago(2.06 * HOUR),
      can_allow: false,
    },
  ],
  request_id: requestId,
};

const redisUserKeys = { prefix: "mailing:", keys: 1_508, bytes: 391 * KIB, complete: true, databases: [0], others: ["mailing"], request_id: requestId };

/* -------------------------------------------- Backups, disk, and switches */

/** What each dump takes. Together with Redis and the records of Redgres that is a backup. */
const saved = [
  { name: "analytics", size: 1_180 },
  { name: "bookshop", size: 141 },
  { name: "hotel", size: 2.6 },
  { name: "mailing", size: 14.2 },
  { name: "museum", size: 21.4 },
  { name: "wiki", size: 38.8 },
].map(({ name, size }) => ({ name, size_bytes: Math.round(size * MIB), test: "passed" as const, restore: "" }));

/** The one of the night is tested. That of the day is saved only. */
const savedOnly: Partial<Backup> = {
  test: "not_tested",
  databases: saved.map((one) => ({ ...one, test: "not_tested" })),
  untested: [
    { part: "databases", reason: "once_a_day" },
    { part: "redis", reason: "once_a_day" },
  ],
};
const newsletter = { name: "newsletter", size_bytes: 61 * MIB, test: "passed" as const, restore: "" };

/** All of the last 48 hours, among them the one by hand before the upgrade, and then one of each day, as it was before. */
const nights: ({ at: string; size: number } & Partial<Backup>)[] = [
  { at: "2026-12-30T02:36:58Z", size: 1.38, newest_good: true },
  { at: "2026-12-29T14:36:41Z", size: 1.38, ...savedOnly },
  { at: "2026-12-29T02:36:49Z", size: 1.37 },
  { at: "2026-12-28T14:36:37Z", size: 1.37, ...savedOnly },
  { at: "2026-12-28T12:50:12Z", size: 1.37, by: "owner" },
  { at: "2026-12-27T02:36:52Z", size: 1.36 },
  { at: "2026-12-26T02:36:44Z", size: 1.36 },
  { at: "2026-12-25T02:37:03Z", size: 1.35 },
  { at: "2026-12-24T02:36:40Z", size: 1.41, last_of: ["newsletter"], databases: [...saved, newsletter] },
];
const backupList = nights.map(({ at, size, ...more }, index) => {
  const bytes = Math.round(size * GIB);
  return oneBackup(index + 1, at, { size_bytes: bytes, file_bytes: bytes + 2_048, databases: saved, redis: { keys: 18_412 - index * 97, users: 5 }, ...more });
});
const [lastBackup] = backupList;
const beforeUpgrade = backupList.find(({ by }) => by === "owner");

const lastRun = { started: "2026-12-30T02:30:04Z", ended: "2026-12-30T02:41:20Z" };
const nextBackup = "2026-12-30T14:30:00Z";

const lastCopy: SentCopy = {
  backup_id: lastBackup.id,
  backup_at: lastBackup.made_at,
  name: "redgres-db-1-2026-12-30-023658-1f2e3d4c.age",
  running: false,
  started_at: "2026-12-30T02:41:22Z",
  ended_at: "2026-12-30T02:46:05Z",
  bytes: lastBackup.file_bytes ?? 0,
  sent: lastBackup.file_bytes ?? 0,
  failed: "",
  detail: "",
  again: null,
};

/** Redgres sends them itself, locked with a password, to a storage with S3. */
const copies: Copies = {
  available: true,
  on: true,
  place: {
    kind: "s3",
    address: "s3.example.com",
    folder: "db-1",
    region: "eu-central-1",
    bucket: "agency-backups",
    user: "",
    sign_in: "",
    host_key: "",
    fingerprint: "",
  },
  keep_days: 30,
  after_own: false,
  last: lastCopy,
  good: lastCopy,
  not_deleted: "",
};

const backup = {
  configured: true,
  overdue: false,
  last_run: { finished_at: lastRun.ended, outcome: "succeeded", failure_code: null },
  last_backup: { completed_at: lastBackup.made_at, database_count: 6, size_bytes: lastBackup.size_bytes, failed_databases: [], without: [], untested: [] },
  last_restore_test: { completed_at: lastRun.ended, outcome: "succeeded" },
  off_host: { configured: true, completed: true, copied_at: lastCopy.ended_at, last_good_at: lastCopy.ended_at, command_at: null, failed: "" },
  outside: [],
  copy_late: false,
  request_id: requestId,
};

const allBackups = {
  ...calmBackups,
  schedule: { ...everyDay, every: 12, times: ["02:30", "14:30"], next_at: nextBackup },
  backup: { ...nightRun, started_at: lastRun.started, ended_at: lastRun.ended, backup_id: lastBackup.id },
  usual_seconds: 676,
  backups: backupList,
  deleted: [{ name: "newsletter", backup_id: backupList[8].id, at: backupList[8].made_at, until: "2027-01-23T02:36:40Z" }],
  room: {
    ...calmBackups.room,
    free_bytes: 41.3 * GIB,
    backups_bytes: backupList.reduce((sum, { size_bytes }) => sum + size_bytes, 0),
    least_bytes: 1.6 * GIB,
    want_bytes: 3.2 * GIB,
  },
  downloaded: { backup_id: beforeUpgrade?.id ?? "", at: "2026-12-28T12:58:30Z" },
  drop_backup_id: lastBackup.id,
  copies,
  request_id: requestId,
};

const storage = {
  disk: { total_bytes: 78.2 * GIB, free_bytes: 41.3 * GIB },
  logs: { limit_mb: 1024, choices_mb: [256, 512, 1024, 2048, 5120], used: { system_bytes: 0.41 * GIB, database_bytes: 0.093 * GIB } },
  audit: { keep_days: 365, choices_days: [30, 90, 180, 365], max_events: 100_000, events: 4_218, oldest_at: ago(203 * DAY) },
  request_id: requestId,
};

const switches = {
  switches: Object.entries({
    postgres_row_edit: true,
    postgres_row_delete: false,
    postgres_truncate: false,
    postgres_drop: false,
    redis_key_edit: true,
    redis_key_delete: false,
  }).map(([name, allowed]) => ({ name, allowed, set_by: "console" })),
  request_id: requestId,
};

/* --------------------------------------------------------------- Alerts */

const testedAt = { last_at: "2026-12-28T13:31:44Z", failed_at: null, failed: "" };

/** Three ways, all tested when they were set up. Nothing has gone wrong since, so nothing was sent. */
const alerts: Alerts & { request_id: string } = {
  server_name: "db-1",
  server_name_default: "db-1",
  sign_ins: true,
  ways: [
    {
      ...testedAt,
      id: "0f3c5a7e91b2d468",
      kind: "email",
      host: "smtp.example.com",
      port: 587,
      user: "server@example.com",
      from: "server@example.com",
      to: "admin@example.com",
    },
    { ...testedAt, id: "3b7d1f5a8c2e4960", kind: "telegram", token: "…q3Xw", chat: "100200300", last_at: "2026-12-28T13:36:09Z" },
    { ...testedAt, id: "77a1c3e5092b4d6f", kind: "ntfy", address: "https://ntfy.sh/…w7dc", own_network: false, last_at: "2026-12-28T13:38:52Z" },
  ],
  most_ways: 5,
  life: { address: "https://hc-ping.com/…9c1e", own_network: false, tells_trouble: true, last_at: ago(2 * MINUTE + 8_000), failed_at: null, failed: "" },
  unreadable: false,
  request_id: requestId,
};

/* ---------------------------------------------------------------- Stats */

/** One process of PostgreSQL for each connection, and nine of its own. */
const stats = {
  ...calmStats,
  at: ago(0),
  system: { ...calmStats.system, os: "Debian GNU/Linux 13 (trixie)", kernel: "6.12.57+deb13-amd64", started_at: later(calmStats.system.started_at) },
  services: calmStats.services.map((service) => (service.id === "postgresql" ? { ...service, processes: connectionsInUse + 9 } : service)),
};
const history = { ...calmHistory, points: calmHistory.points.map((point) => ({ ...point, at: later(point.at) })) };

/* ----------------------------------------------------------------- Logs */

const logSources = [
  ["redgres", "redgres.service"],
  ["backup", "redgres-backup.service"],
  ["terminal", "redgres-terminal.service"],
  ["tunnel", "cloudflared-redgres.service"],
  ["certificates", "certbot.service"],
  ["postgres", "/var/log/postgresql/postgresql-19-main.log"],
  ["pgbouncer", "/var/log/postgresql/pgbouncer.log"],
  ["redis", "redgres-redis"],
  ["pgadmin", "redgres-pgadmin"],
  ["redisinsight", "redgres-redisinsight"],
  ["system", "journal"],
  ["kernel", "journal"],
  ["sign-ins", "journal"],
  ["firewall", "journal"],
  ["packages", "/var/log/dpkg.log"],
  ["docker", "docker.service"],
].map(([id, origin]) => ({ id, available: true, origin }));

type Line = [seconds: number, level: "error" | "warning" | "info", origin: string, text: string];

/** What PostgreSQL 19 writes on an ordinary morning, with one mistake in a query, and each query that took more than a second. */
const written: Line[] = [
  [3541, "info", "", "checkpoint starting: time"],
  [
    3504,
    "info",
    "",
    "checkpoint complete: wrote 362 buffers (2.2%), wrote 1 SLRU buffers; 0 WAL file(s) added, 0 removed, 0 recycled; write=36.204 s, sync=0.018 s, total=36.241 s; sync files=64, longest=0.005 s, average=0.001 s; distance=5402 kB, estimate=8470 kB",
  ],
  [
    2988,
    "info",
    "",
    'automatic vacuum of table "bookshop.public.stock_moves": index scans: 1, pages: 0 removed, 18204 remain, 2911 scanned (15.99% of total), tuples: 24118 removed, 288340 remain',
  ],
  [2941, "info", "", "checkpoint starting: time"],
  [
    2902,
    "info",
    "",
    "checkpoint complete: wrote 401 buffers (2.4%), wrote 2 SLRU buffers; 0 WAL file(s) added, 0 removed, 1 recycled; write=39.017 s, sync=0.024 s, total=39.060 s; sync files=69, longest=0.006 s, average=0.001 s; distance=6688 kB, estimate=8292 kB",
  ],
  [
    2516,
    "info",
    "app_analytics@analytics",
    "duration: 11791.402 ms  statement: SELECT page, count(*) AS views FROM page_views WHERE at >= '2026-12-30' GROUP BY page ORDER BY 2 DESC",
  ],
  [2411, "error", "app_mailing@mailing", 'duplicate key value violates unique constraint "subscriptions_email_hash_key"'],
  [2411, "error", "app_mailing@mailing", "DETAIL: Key (email_hash)=(9b1c5f0e7a) already exists."],
  [2411, "error", "app_mailing@mailing", "STATEMENT: INSERT INTO subscriptions (email_hash, list, created_at) VALUES ($1, $2, now())"],
  [2341, "info", "", "checkpoint starting: time"],
  [
    2303,
    "info",
    "",
    "checkpoint complete: wrote 377 buffers (2.3%), wrote 1 SLRU buffers; 0 WAL file(s) added, 0 removed, 0 recycled; write=37.610 s, sync=0.019 s, total=37.655 s; sync files=66, longest=0.004 s, average=0.001 s; distance=5914 kB, estimate=8054 kB",
  ],
  [1741, "info", "", "checkpoint starting: time"],
  [
    1702,
    "info",
    "",
    "checkpoint complete: wrote 390 buffers (2.4%), wrote 2 SLRU buffers; 0 WAL file(s) added, 0 removed, 1 recycled; write=38.904 s, sync=0.022 s, total=38.947 s; sync files=70, longest=0.005 s, average=0.001 s; distance=6233 kB, estimate=7872 kB",
  ],
  [1320, "error", "app_wiki@wiki", 'column "titles" does not exist at character 8'],
  [1320, "error", "app_wiki@wiki", 'HINT: Perhaps you meant to reference the column "pages.title".'],
  [1320, "error", "app_wiki@wiki", "STATEMENT: SELECT titles FROM pages"],
  [1141, "info", "", "checkpoint starting: time"],
  [
    1103,
    "info",
    "",
    "checkpoint complete: wrote 369 buffers (2.3%), wrote 1 SLRU buffers; 0 WAL file(s) added, 0 removed, 0 recycled; write=37.112 s, sync=0.020 s, total=37.150 s; sync files=63, longest=0.004 s, average=0.001 s; distance=5711 kB, estimate=7656 kB",
  ],
  [768, "warning", "app_analytics@analytics", "there is no transaction in progress"],
  [
    716,
    "info",
    "app_analytics@analytics",
    "duration: 11868.917 ms  statement: SELECT page, count(*) AS views FROM page_views WHERE at >= '2026-12-30' GROUP BY page ORDER BY 2 DESC",
  ],
  [541, "info", "", "checkpoint starting: time"],
  [
    502,
    "info",
    "",
    "checkpoint complete: wrote 412 buffers (2.5%), wrote 2 SLRU buffers; 0 WAL file(s) added, 0 removed, 1 recycled; write=39.311 s, sync=0.023 s, total=39.355 s; sync files=74, longest=0.006 s, average=0.001 s; distance=6904 kB, estimate=7581 kB",
  ],
];

const logPage = {
  entries: written.map(([seconds, level, origin, text], index) => ({ id: `line-${index}`, time: ago(seconds * 1000), level, origin, text, cut: false })),
  older: "",
  newest: "end",
  partial: false,
  request_id: requestId,
};

/* ------------------------------------------------------------- Terminal */

export const terminalPassword = "only for the pictures";
const shellStarted = ago(6 * MINUTE);
const prompt = "\u001b[1;32mroot@db-1\u001b[0m:\u001b[1;34m~\u001b[0m# ";

/** Real commands, with the answers in the form that each program gives. */
const shellText = [
  `${prompt}uptime`,
  " 10:42:08 up 41 days,  7:12,  1 user,  load average: 0.42, 0.31, 0.20",
  `${prompt}pg_isready -h 127.0.0.1`,
  "127.0.0.1:5432 - accepting connections",
  `${prompt}/opt/redgres/current/redgres backup status`,
  `automatic:         every day every 12 hours, counted from 02:30, next ${nextBackup}`,
  `last run:          succeeded, started ${lastRun.started}`,
  `last backup:       ${lastBackup.made_at}, 6 databases, ${lastBackup.size_bytes} bytes`,
  `last restore test: succeeded, ${lastRun.ended}`,
  `off-host copy:     completed, ${lastCopy.ended_at}`,
  `${prompt}df -h /`,
  "Filesystem      Size  Used Avail Use% Mounted on",
  "/dev/sda1        79G   37G   42G  48% /",
  prompt,
].join("\r\n");

/** For the 46 letters that a line has on a phone. */
const shortShellText = [
  `${prompt}pg_isready -h 127.0.0.1`,
  "127.0.0.1:5432 - accepting connections",
  `${prompt}systemctl is-active redgres`,
  "active",
  `${prompt}ls /opt/redgres/releases`,
  `1.6.2  ${newestRelease}`,
  `${prompt}date`,
  "Wed Dec 30 10:42:08 UTC 2026",
  prompt,
].join("\r\n");

/* ---------------------------------------------------------- API and MCP */

const right = (engine: string, ...names: string[]) => names.map((name) => `${engine}.${name}`);

const apiKeys = {
  keys: [
    {
      id: "key-1",
      name: "deploy pipeline",
      prefix: "rgk_Ma4x7Tq2",
      capabilities: ["platform.read", ...right("postgres", "read", "provision", "credentials")],
      created_at: ago(34 * DAY),
      expires_at: ago(-56 * DAY),
      last_used_at: pipelineUsed,
      last_used_from: "192.0.2.61",
      expired: false,
    },
    {
      id: "key-2",
      name: "assistant, read only",
      prefix: "rgk_Zp9dKe5w",
      capabilities: ["platform.read", ...right("postgres", "read"), ...right("redis", "read"), "platform.logs"],
      created_at: ago(9 * DAY),
      expires_at: ago(-21 * DAY),
      last_used_at: ago(2.6 * HOUR),
      last_used_from: "198.51.100.24",
      expired: false,
    },
  ],
  limit: 50,
  endpoint: { https: "https://console.example.com", loopback: "http://127.0.0.1:8790" },
  secure: true,
  request_id: requestId,
};

/* ------------------------------------------------------------- Answers */

const care = {
  available: true,
  state: { ...quietState, at: ago(3.2 * HOUR), release: { installed: newestRelease, latest: newestRelease, newer: false, from: "1.6.2", notes: [] } },
  run: null,
  request_id: requestId,
};

const update = (name: string, from: string, to: string, security = false, restarts?: string[]) => ({ name, from, to, security, restarts });
const waiting = [
  update("curl", "8.14.1-2+deb13u2", "8.14.1-2+deb13u3", true),
  update("libcurl4t64", "8.14.1-2+deb13u2", "8.14.1-2+deb13u3", true),
  update("libssl3t64", "3.5.4-1~deb13u1", "3.5.4-1~deb13u2", true),
  update("openssl", "3.5.4-1~deb13u1", "3.5.4-1~deb13u2", true),
  update("tzdata", "2026b-0+deb13u1", "2026c-0+deb13u1"),
  update("docker-ce", "5:29.7.2-1~debian.13~trixie", "5:29.7.3-1~debian.13~trixie", false, ["redis"]),
];

/** A few updates wait, one of them with a restart, and there is something to remove. */
const careWaiting = {
  ...care,
  state: {
    ...care.state,
    plan: "1".repeat(32),
    packages: waiting,
    package_count: waiting.length,
    security_count: waiting.filter(({ security }) => security).length,
    clean: [
      { part: "downloads", bytes: 412 * MIB, count: 38, items: ["curl_8.14.1-2+deb13u2_amd64.deb", "openssl_3.5.4-1~deb13u1_amd64.deb"] },
      { part: "packages", bytes: 1.31 * GIB, count: 2, items: ["linux-image-6.12.57+deb13-amd64", "linux-headers-6.12.57+deb13-amd64"] },
      { part: "images", bytes: 0, count: 0, items: null },
      { part: "crashes", bytes: 0, count: 0, items: null },
      { part: "memory", bytes: 2.3 * GIB, count: 1, items: null },
    ],
  },
};

/** The certificate of Let's Encrypt has 90 days at most. */
const domainHealth = {
  ...calmHealth,
  checked_at: ago(3.4 * HOUR),
  certificate: { ...calmHealth.certificate, not_after: "2027-03-18T08:12:00Z" },
};

/** What the search finds for "mail" beside pages and documentation. */
const found = {
  groups: [
    { id: "postgres_databases", label: "PostgreSQL databases", service: "postgres", type: "postgres_database", names: ["mailing"] },
    { id: "redis_acl_users", label: "Redis ACL users", service: "redis", type: "redis_acl_user", names: ["mailing", queueUser] },
  ].map(({ names, type, ...group }) => ({ ...group, status: "ok", truncated: false, hits: names.map((name) => ({ id: name, type, label: name })) })),
  limit: 20,
  request_id: requestId,
};

/** The last one that fits answers. What is not listed here is left to others and counted, so that a new question of the console is noticed. */
const answers: [RegExp, unknown][] = [
  [/^\/session$/, session],
  [/^\/status$/, status],
  // Overview asks for the last eight.
  [/^\/audit$/, (url: URL) => ({ events: events.slice(0, Number(url.searchParams.get("limit") ?? 50)), has_more: false, limit: 50, request_id: requestId })],
  [/^\/search$/, found],
  [/^\/domain$/, { ...finishedDomain, request_id: requestId }],
  [/^\/domain\/health$/, domainHealth],
  [/^\/backup$/, backup],
  [/^\/backups$/, allBackups],
  [/^\/storage$/, storage],
  [/^\/settings\/changes$/, switches],
  [/^\/alerts$/, alerts],
  [/^\/auth\/two-step$/, { on: true, since: "2026-12-28T13:22:40Z", recovery_codes_left: 10 }],
  [/^\/postgres\/databases$/, { databases, truncated: false, request_id: requestId }],
  [/^\/postgres\/databases\/bookshop$/, { database, request_id: requestId }],
  [/^\/postgres\/databases\/bookshop\/connection$/, connection],
  [/^\/postgres\/databases\/bookshop\/tables$/, { tables, truncated: false, request_id: requestId }],
  [/^\/postgres\/databases\/bookshop\/tables\/public\/orders\/rows$/, rows],
  [/^\/postgres\/databases\/bookshop\/tables\/public\/orders\/row$/, { column_details: orderColumns, row: orders[0], ref: rows.refs[0], cut: [] }],
  [/^\/postgres\/activity$/, activity],
  [/^\/postgres\/activity\/queries$/, slowQueries],
  [/^\/postgres\/activity\/tables$/, largeTables],
  [/^\/postgres\/access$/, access],
  [/^\/postgres\/extensions$/, extensions],
  [/^\/postgres\/status$/, postgresStatus],
  [/^\/redis\/status$/, redisStatus],
  [/^\/redis\/keys$/, { keys, cursor: "", request_id: requestId }],
  [/^\/redis\/keys\/groups$/, keyGroups],
  [/^\/redis\/users$/, redisUsers],
  [/^\/redis\/users\/mailing_queue$/, redisUser],
  [/^\/redis\/users\/mailing_queue\/connection$/, redisConnection],
  [/^\/redis\/users\/mailing_queue\/refused$/, redisRefused],
  [/^\/redis\/users\/mailing_queue\/keys$/, redisUserKeys],
  [/^\/server\/stats$/, stats],
  [/^\/server\/stats\/history$/, history],
  [/^\/server\/care$/, care],
  [/^\/logs$/, { sources: logSources, request_id: requestId }],
  // The first log of the list opens before another one is chosen.
  [/^\/logs\/redgres$/, { ...logPage, entries: [] }],
  [/^\/logs\/postgres$/, logPage],
  [/^\/terminal$/, { terminal: { state: "ready", user: "root", host: "db-1", wait_seconds: 0, session: null }, request_id: requestId }],
  [/^\/terminal\/open$/, { terminal: { key: "stream", resumed: false, user: "root", host: "db-1", started_at: shellStarted }, request_id: requestId }],
  [/^\/api-keys$/, apiKeys],
];

/** Answers every question of the console. `unknown` collects what it asked and this file does not know. */
export async function answerConsole(page: Page): Promise<string[]> {
  const unknown: string[] = [];
  await page.route("**/api/v1/**", (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname.replace("/api/v1", "");
    const answer = answers.find(([pattern]) => pattern.test(path))?.[1];
    if (answer === undefined) {
      unknown.push(path);
      return route.fallback();
    }
    return route.fulfill({ json: typeof answer === "function" ? (answer as (url: URL) => unknown)(url) : answer });
  });
  await page.routeWebSocket("**/api/v1/terminal/stream", (stream: WebSocketRoute) => {
    stream.onMessage((message) => {
      if (typeof message === "string" && (JSON.parse(message) as { type: string }).type === "attach") {
        stream.send(JSON.stringify({ type: "ready", offset: 0, replay: 0, reset: false, started_at: shellStarted, ends_at: ago(-12 * HOUR) }));
        stream.send(Buffer.from((page.viewportSize()?.width ?? 0) < 600 ? shortShellText : shellText));
      }
    });
  });
  return unknown;
}

/* Pages that need another server than the one above. Each is asked for before the page opens. */

/** Nobody is signed in, and a link for the first account works. */
export async function signedOut(page: Page) {
  await page.route("**/api/v1/session", (route) =>
    route.fulfill({ status: 401, json: { error: { code: "unauthorized", message: "Authentication required" } } }),
  );
  await page.route("**/api/v1/setup/check", (route) => route.fulfill({ status: 204 }));
}

export async function updatesWait(page: Page) {
  await page.route(/\/api\/v1\/server\/care(\?.*)?$/, (route) => route.fulfill({ json: careWaiting }));
}

/** A database for another customer. */
export const newDatabase = "florist";
