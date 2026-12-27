/**
 * What the console shows in the published pictures: the server of a small shop. The company, its data and its
 * addresses are made up. Names end in example.com, and addresses come from the ranges kept for documentation
 * (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24). Nothing here is a person, a password or a real server.
 * Everything is fixed, so that a second run gives the same pictures.
 */
import type { Page, WebSocketRoute } from "@playwright/test";
import { backup as oneBackup, calmBackups, everyDay, nightRun } from "../backups-data";
import { extensionsAnswer, installed, onIn } from "../extensions-data";
import { calmHistory, calmStats, serverNow, waitingState } from "../server-data";

const KIB = 1024;
const MIB = 1024 ** 2;
const GIB = 1024 ** 3;
const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

export const now = serverNow;
const ago = (ms: number) => new Date(now - ms).toISOString().replace(/\.\d{3}Z$/, "Z");
const requestId = "0".repeat(32);

const session = {
  owner: { username: "admin" },
  csrf_token: "0".repeat(64),
  capabilities: [
    "platform.read",
    "platform.network",
    "platform.settings",
    "platform.terminal",
    "platform.logs",
    "platform.care",
    "audit.read",
    ...["postgres", "redis"].flatMap((engine) => ["read", "provision", "credentials", "destructive"].map((right) => `${engine}.${right}`)),
  ],
  tool_links: { pgadmin: "https://pgadmin.example.com", redisinsight: "https://redisinsight.example.com" },
  expert_tools: { pgadmin_login: true },
  version: "1.4.0",
  system: "debian",
  request_id: requestId,
};

const status = {
  components: ["redgres_state", "postgres_direct", "pgbouncer", "redis", "tool_links"].map((id) => ({ id, state: "ok" })),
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
    ops_per_sec: 1284,
    db_size: 18_412,
    latency_ms: 0.31,
  },
  acl_persistence: "file",
  request_id: requestId,
};

/* ---------------------------------------------------------------- Audit */

const event = (id: number, before: number, action: string, target: string, actor = "admin", outcome = "success") => ({
  id,
  actor,
  action,
  target,
  outcome,
  request_id: id.toString(16).padStart(32, "0"),
  client_ip: actor === "admin" ? "198.51.100.24" : "192.0.2.61",
  created_at: ago(before),
});

const events = [
  event(4218, 3 * MINUTE + 12_000, "owner.login", "admin"),
  event(4217, 21 * MINUTE, "postgres.database.create", "bookings", "key deploy pipeline"),
  event(4216, 1.4 * HOUR, "postgres.rows.update", "shop.public.orders"),
  event(4215, 2.1 * HOUR, "redis.user.create", "mailing_queue"),
  event(4214, 18.6 * HOUR, "postgres.credential.rotate", "analytics"),
  event(4213, 19.2 * HOUR, "postgres.access", "2 addresses"),
  event(4212, 22.9 * HOUR, "server.update", "14 packages"),
  event(4211, 23.4 * HOUR, "terminal.open", "root"),
];

/* ----------------------------------------------------------- PostgreSQL */

const databases = [
  { name: "accounting", size: 88.2 * MIB, connections: 3 },
  { name: "analytics", size: 3.71 * GIB, connections: 9 },
  { name: "bookings", size: 9.4 * MIB, connections: 2 },
  { name: "mailing", size: 41.7 * MIB, connections: 4 },
  { name: "shop", size: 1.24 * GIB, connections: 18 },
  { name: "wiki", size: 126 * MIB, connections: 1 },
].map(({ name, size, connections }) => ({
  name,
  owner: `app_${name}`,
  size: `${Math.round(size / MIB)} MB`,
  size_bytes: Math.round(size),
  connection_count: connections,
}));

/** pgvector was installed for the shop, PostGIS is offered with what it brings, and pg_stat_statements waits for a restart. */
const extensions = extensionsAnswer(
  {
    vector: installed(["shop"]),
    pg_trgm: onIn("shop", "wiki"),
    unaccent: onIn("wiki"),
    citext: onIn("accounting", "mailing", "shop"),
    "uuid-ossp": onIn("bookings"),
    btree_gist: onIn("bookings"),
    pgcrypto: onIn("accounting", "shop"),
  },
  { databases: databases.map(({ name }) => name), request_id: "0".repeat(32) },
);

const postgresStatus = {
  state: "ok",
  metrics: {
    version: "19.0",
    uptime_seconds: 14 * 86_400 + 7 * 3600,
    connections: 23,
    max_connections: 100,
    latency_ms: 0.38,
    cache_hit_percent: 99.42,
  },
  pooled: {
    state: "ok",
    metrics: {
      version: "1.26.2",
      pool_mode: "transaction",
      clients: 86,
      max_clients: 200,
      server_connections: 11,
      waiting_clients: 0,
      queries_per_second: 412,
      latency_ms: 0.12,
    },
  },
  request_id: requestId,
};

const database = {
  ...databases.find(({ name }) => name === "shop"),
  managed: true,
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
  database: "shop",
  owner: "app_shop",
  saved_credential: { status: "present", reason: "" },
  masked_direct_url: "postgresql://app_shop:********@db.example.com:5432/shop?sslmode=require",
  masked_pooled_url: "postgresql://app_shop:********@db.example.com:6432/shop?sslmode=require",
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
).map(([name, rows, size]) => ({ schema: "public", name, estimated_rows: rows, size_bytes: Math.round(size) }));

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
  column("currency", "character(3)"),
  column("items", "integer"),
  column("country", "text"),
  column("placed_at", "timestamp with time zone"),
  column("shipped_at", "timestamp with time zone", true),
  column("note", "text", true),
];

const countries = ["Portugal", "Norway", "Germany", "Spain", "Ireland", "Poland", "Portugal", "Austria", "France", "Denmark"];
const notes = [null, null, "Leave at the front desk", null, null, null, "Gift wrap", null, "Second delivery attempt", null];

const orders = Array.from({ length: 50 }, (_, index) => {
  const id = 63_418 - index;
  const placed = index * 7.3 * MINUTE + 4 * MINUTE;
  // An order leaves the shop after about an hour and a half.
  const state = index === 8 ? "cancelled" : index < 6 ? "paid" : index < 12 ? "packed" : "shipped";
  return {
    id,
    number: `SO-${id}`,
    status: state,
    total: (18.5 + ((id * 7919) % 26_300) / 100).toFixed(2),
    currency: "EUR",
    items: 1 + ((id * 31) % 6),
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

const access = {
  access: {
    available: true,
    open: true,
    applying: false,
    asked: "open",
    failed: "",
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
  key("analytics:daily:2026-12-23", "hash", 18, 1.1 * KIB, 13 * DAY),
  key("analytics:popular-pages", "zset", 340, 21.7 * KIB, null),
  key("bookings:free:2026-12-28", "set", 9, 608, 4.2 * HOUR),
  key("bookings:reminders", "zset", 63, 4.9 * KIB, null),
  key("mailing:queue", "list", 1_208, 164 * KIB, null),
  key("mailing:sent:2026-12-24", "string", 4, 72, 30 * DAY, "1304"),
  key("sessions:1c7e40", "hash", 5, 392, 18 * MINUTE),
  key("sessions:39fa02", "hash", 5, 392, 26 * MINUTE),
  key("shop:cart:1f0c94", "hash", 3, 296, 5.2 * HOUR),
  key("shop:currency", "string", 3, 56, null, "EUR"),
  key("shop:featured", "list", 12, 344, null),
  key("shop:rates:eur", "hash", 31, 1.4 * KIB, 41 * MINUTE),
  key("shop:recent-orders", "stream", 1_000, 88.4 * KIB, null),
  key("shop:search:popular", "zset", 200, 9.6 * KIB, 12 * HOUR),
  key("shop:visits:2026-12-24", "string", 6, 72, 30 * DAY, "184392"),
];

const keyGroups = {
  prefix: "",
  groups: [
    { prefix: "analytics:", count: 214, deeper: true, printable: true },
    { prefix: "bookings:", count: 63, deeper: true, printable: true },
    { prefix: "mailing:", count: 1_508, deeper: true, printable: true },
    { prefix: "sessions:", count: 9_377, deeper: false, printable: true },
    { prefix: "shop:", count: 7_248, deeper: true, printable: true },
  ],
  single: 2,
  scanned: 18_412,
  db_size: 18_412,
  complete: true,
  request_id: requestId,
};

/* -------------------------------------------- Backups, disk, and switches */

const backup = {
  configured: true,
  overdue: false,
  last_run: { finished_at: ago(8.08 * HOUR), outcome: "succeeded", failure_code: "" },
  last_backup: { completed_at: ago(8.1 * HOUR), database_count: 6, size_bytes: Math.round(1.38 * GIB), failed_databases: [] },
  last_restore_test: { completed_at: ago(8.08 * HOUR), outcome: "succeeded" },
  off_host: { configured: true, completed: true, copied_at: ago(8.07 * HOUR), last_good_at: ago(8.07 * HOUR), failed: "" },
  copy_late: false,
  request_id: requestId,
};

const saved = [
  ["accounting", 88.2 * MIB],
  ["analytics", 3.71 * GIB],
  ["bookings", 9.4 * MIB],
  ["mailing", 41.7 * MIB],
  ["shop", 1.24 * GIB],
  ["wiki", 126 * MIB],
].map(([name, size]) => ({ name: String(name), size_bytes: Math.round(Number(size)), test: "passed" as const, restore: "" }));

/** One of each night, some seconds and a few megabytes apart, and one by hand. */
const backupList = [
  { at: 8.1 * HOUR, size: 1.38, newest_good: true },
  { at: 18.8 * HOUR, size: 1.37, by: "owner" as const },
  { at: DAY + 8.12 * HOUR, size: 1.37 },
  { at: 2 * DAY + 8.09 * HOUR, size: 1.36 },
  { at: 3 * DAY + 8.11 * HOUR, size: 1.36 },
  { at: 4 * DAY + 8.1 * HOUR, size: 1.35 },
  { at: 5 * DAY + 8.12 * HOUR, size: 1.41, last_of: ["newsletter"] },
  { at: 6 * DAY + 8.08 * HOUR, size: 1.41 },
].map(({ at, size, ...more }, index) => {
  const gone = index > 5 ? [{ name: "newsletter", size_bytes: 61 * MIB, test: "passed" as const, restore: "" }] : [];
  const bytes = Math.round(size * GIB);
  return oneBackup(index + 1, ago(at), { size_bytes: bytes, file_bytes: bytes + 2_048, databases: [...saved, ...gone], redis: { keys: 18_412 - index * 97, users: 4 }, ...more });
});

const nextBackup = ago(-(15 * HOUR + 47 * MINUTE + 52_000));

const allBackups = {
  ...calmBackups,
  schedule: { ...everyDay, next_at: nextBackup },
  backup: { ...nightRun, started_at: ago(8.2 * HOUR), ended_at: ago(8.08 * HOUR), backup_id: backupList[0].id },
  usual_seconds: 412,
  backups: backupList,
  deleted: [{ name: "newsletter", backup_id: backupList[6].id, at: backupList[6].made_at, until: ago(-24.7 * DAY) }],
  room: { ...calmBackups.room, free_bytes: 41.3 * GIB, backups_bytes: 11 * GIB },
  downloaded: { backup_id: backupList[1].id, at: ago(18.5 * HOUR) },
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

/* ----------------------------------------------------------------- Logs */

const logSources = [
  ["redgres", "redgres.service"],
  ["backup", "redgres-backup.service"],
  ["terminal", "redgres-terminal.service"],
  ["tunnel", "cloudflared.service"],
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

/** What PostgreSQL 19 writes on an ordinary morning, with one mistake in a query. */
const written: Line[] = [
  [3241, "info", "", "checkpoint starting: time"],
  [3204, "info", "", "checkpoint complete: wrote 362 buffers (2.2%), wrote 1 SLRU buffers; 0 WAL file(s) added, 0 removed, 0 recycled; write=36.204 s, sync=0.018 s, total=36.241 s; sync files=64, longest=0.005 s, average=0.001 s; distance=5402 kB, estimate=8470 kB"],
  [2988, "info", "", "automatic vacuum of table \"shop.public.stock_moves\": index scans: 1, pages: 0 removed, 18204 remain, 2911 scanned (15.99% of total), tuples: 24118 removed, 288340 remain"],
  [2941, "info", "", "checkpoint starting: time"],
  [2902, "info", "", "checkpoint complete: wrote 401 buffers (2.4%), wrote 2 SLRU buffers; 0 WAL file(s) added, 0 removed, 1 recycled; write=39.017 s, sync=0.024 s, total=39.060 s; sync files=69, longest=0.006 s, average=0.001 s; distance=6688 kB, estimate=8292 kB"],
  [2411, "error", "app_mailing@mailing", "duplicate key value violates unique constraint \"subscriptions_email_hash_key\""],
  [2411, "error", "app_mailing@mailing", "DETAIL: Key (email_hash)=(9b1c5f0e7a) already exists."],
  [2411, "error", "app_mailing@mailing", "STATEMENT: INSERT INTO subscriptions (email_hash, list, created_at) VALUES ($1, $2, now())"],
  [2341, "info", "", "checkpoint starting: time"],
  [2303, "info", "", "checkpoint complete: wrote 377 buffers (2.3%), wrote 1 SLRU buffers; 0 WAL file(s) added, 0 removed, 0 recycled; write=37.610 s, sync=0.019 s, total=37.655 s; sync files=66, longest=0.004 s, average=0.001 s; distance=5914 kB, estimate=8054 kB"],
  [1874, "info", "app_shop@shop", "duration: 742.118 ms  statement: SELECT p.id, p.name, sum(i.quantity) FROM order_items i JOIN products p ON p.id = i.product_id WHERE i.placed_at > now() - interval '30 days' GROUP BY 1, 2 ORDER BY 3 DESC LIMIT 20"],
  [1741, "info", "", "checkpoint starting: time"],
  [1702, "info", "", "checkpoint complete: wrote 390 buffers (2.4%), wrote 2 SLRU buffers; 0 WAL file(s) added, 0 removed, 1 recycled; write=38.904 s, sync=0.022 s, total=38.947 s; sync files=70, longest=0.005 s, average=0.001 s; distance=6233 kB, estimate=7872 kB"],
  [1320, "error", "app_wiki@wiki", "column \"titles\" does not exist at character 8"],
  [1320, "error", "app_wiki@wiki", "HINT: Perhaps you meant to reference the column \"pages.title\"."],
  [1320, "error", "app_wiki@wiki", "STATEMENT: SELECT titles, updated_at FROM pages ORDER BY updated_at DESC LIMIT 10"],
  [1141, "info", "", "checkpoint starting: time"],
  [1103, "info", "", "checkpoint complete: wrote 369 buffers (2.3%), wrote 1 SLRU buffers; 0 WAL file(s) added, 0 removed, 0 recycled; write=37.112 s, sync=0.020 s, total=37.150 s; sync files=63, longest=0.004 s, average=0.001 s; distance=5711 kB, estimate=7656 kB"],
  [768, "warning", "app_analytics@analytics", "there is no transaction in progress"],
  [541, "info", "", "checkpoint starting: time"],
  [502, "info", "", "checkpoint complete: wrote 412 buffers (2.5%), wrote 2 SLRU buffers; 0 WAL file(s) added, 0 removed, 1 recycled; write=39.311 s, sync=0.023 s, total=39.355 s; sync files=74, longest=0.006 s, average=0.001 s; distance=6904 kB, estimate=7581 kB"],
  [214, "info", "app_shop@shop", "duration: 518.904 ms  statement: UPDATE stock_moves SET settled = true WHERE settled = false AND created_at < now() - interval '1 day'"],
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
  `automatic:         every day at 02:30, next ${nextBackup}`,
  `last run:          succeeded, started ${ago(8.2 * HOUR)}`,
  `last backup:       ${backup.last_backup.completed_at}, 6 databases, ${backup.last_backup.size_bytes} bytes`,
  `last restore test: succeeded, ${backup.last_restore_test.completed_at}`,
  `off-host copy:     completed, ${backup.off_host.copied_at}`,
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
  "1.3.0  1.4.0",
  `${prompt}date`,
  "Thu Dec 24 10:42:08 UTC 2026",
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
      last_used_at: ago(21 * MINUTE),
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
  endpoint: { https: "https://redgres.example.com", loopback: "http://127.0.0.1:8790" },
  secure: true,
  request_id: requestId,
};

/* ------------------------------------------------------------- Answers */

const care = { available: true, state: { ...waitingState, release: { installed: "1.4.0", latest: "1.4.0", newer: false } }, run: null, request_id: requestId };

/** The last one that fits answers. What is not listed here is refused, so that a new question of the console is noticed. */
const answers: [RegExp, unknown][] = [
  [/^\/session$/, session],
  [/^\/status$/, status],
  [/^\/audit$/, { events, has_more: false, limit: 8, request_id: requestId }],
  [/^\/backup$/, backup],
  [/^\/backups$/, allBackups],
  [/^\/storage$/, storage],
  [/^\/settings\/changes$/, switches],
  [/^\/auth\/two-step$/, { on: true, since: ago(40 * DAY), recovery_codes_left: 9 }],
  [/^\/postgres\/databases$/, { databases, truncated: false, request_id: requestId }],
  [/^\/postgres\/databases\/shop$/, { database, request_id: requestId }],
  [/^\/postgres\/databases\/shop\/connection$/, connection],
  [/^\/postgres\/databases\/shop\/tables$/, { tables, truncated: false, request_id: requestId }],
  [/^\/postgres\/databases\/shop\/tables\/public\/orders\/rows$/, rows],
  [/^\/postgres\/access$/, access],
  [/^\/postgres\/extensions$/, extensions],
  [/^\/postgres\/status$/, postgresStatus],
  [/^\/redis\/status$/, redisStatus],
  [/^\/redis\/keys$/, { keys, cursor: "", request_id: requestId }],
  [/^\/redis\/keys\/groups$/, keyGroups],
  [/^\/server\/stats$/, calmStats],
  [/^\/server\/stats\/history$/, calmHistory],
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
    const path = new URL(route.request().url()).pathname.replace("/api/v1", "");
    const found = answers.find(([pattern]) => pattern.test(path));
    if (!found) {
      unknown.push(path);
      return route.fulfill({ status: 404, json: { error: { code: "not_found", message: "Not found" } } });
    }
    return route.fulfill({ json: found[1] });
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
