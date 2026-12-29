/** Answers of GET /api/v1/backups for the tests, as docs/API.md describes them. All of it is seen at one moment. */
import type { Page } from "@playwright/test";
import type { Backup, BackupRun, Backups, Kept, Moved, RestoreRun, Schedule } from "../src/api/backups";
import type { Copies, SentCopy } from "../src/api/copies";

export const backupsNow = "2026-12-25T14:11:00Z";

/** As long as PostgreSQL lets a name be, without a place where a line would break. */
export const longName = "customerportalproductionarchiveofthenorthernregioninoneyear2026";

const MIB = 1024 ** 2;
const GIB = 1024 ** 3;

const id = (n: number) => n.toString(16).padStart(32, "0");

const sizes: Record<string, number> = {
  analytics: 210 * MIB,
  billing: 96 * MIB,
  blog: 41 * MIB,
  crm: 320 * MIB,
  forum: 87 * MIB,
  inventory: 130 * MIB,
  mail_queue: 12 * MIB,
  newsletter: 54 * MIB,
  notes: 9 * MIB,
  storefront: 800 * MIB,
  tickets: 77 * MIB,
  wiki: 63 * MIB,
};

const databases = Object.entries(sizes).map(([name, size_bytes]) => ({ name, size_bytes, test: "passed" as const, restore: "" }));

export function backup(n: number, made_at: string, more: Partial<Backup> = {}): Backup {
  return {
    id: id(n),
    made_at,
    by: "timer",
    server: "",
    postgres: "19.0",
    until: null,
    size_bytes: 1.2 * GIB,
    file_bytes: 1.2 * GIB + 2_048,
    test: "passed",
    newest_good: false,
    last_of: [],
    databases,
    missing: [],
    outside: [],
    redis: { keys: 48_210, users: 4 },
    without: [],
    untested: [],
    ...more,
  };
}

const lastNight = backup(1, "2026-12-25T02:41:07Z", { newest_good: true });
const shopOld = { name: "shop_old", size_bytes: 88 * MIB, test: "passed" as const, restore: "" };

export const backups = [
  lastNight,
  backup(2, "2026-12-24T16:20:12Z", { by: "owner" }),
  backup(3, "2026-12-24T02:44:30Z", {
    test: "failed",
    databases: databases.map((one) => (one.name === "crm" ? { ...one, test: "failed" as const } : one)),
  }),
  backup(4, "2026-12-23T02:41:55Z"),
  backup(5, "2026-12-22T02:44:01Z", { databases: [...databases, shopOld], last_of: ["shop_old"], size_bytes: 1.3 * GIB }),
  backup(6, "2026-12-14T14:05:00Z", {
    by: "file",
    server: "db1",
    until: "2026-12-30T09:12:00Z",
    file_bytes: null,
    databases: databases.slice(0, 4),
    size_bytes: 612 * MIB,
  }),
  backup(7, "2026-12-11T02:40:10Z", {
    by: "",
    postgres: "",
    file_bytes: null,
    redis: null,
    test: "not_tested",
    size_bytes: 940 * MIB,
    databases: databases.slice(0, 11).map((one) => ({ ...one, size_bytes: null, test: "not_tested" as const })),
  }),
];

const savedOnly = databases.map((one) => ({ ...one, test: "not_tested" as const }));
const testedOnceADay: Backup["untested"] = [
  { part: "databases", reason: "once_a_day" },
  { part: "redis", reason: "once_a_day" },
];

/** One every 6 hours from 02:00, and that one is tested. Redis did not run at 14:00, and there was no room for a test yesterday. */
export const severalADay = [
  backup(11, "2026-12-25T14:06:12Z", {
    test: "not_tested",
    redis: null,
    without: [{ part: "redis", reason: "redis_unavailable" }],
    untested: [testedOnceADay[0]],
    databases: savedOnly,
    outside: [{ kind: "database", name: "legacy_shop" }],
    size_bytes: 1.1 * GIB,
  }),
  backup(12, "2026-12-25T08:05:40Z", { test: "not_tested", untested: testedOnceADay, databases: savedOnly }),
  backup(1, "2026-12-25T02:07:31Z", { newest_good: true }),
  backup(13, "2026-12-24T20:05:12Z", { test: "not_tested", untested: testedOnceADay, databases: savedOnly }),
  backup(2, "2026-12-24T16:20:12Z", {
    by: "owner",
    test: "not_tested",
    untested: [
      { part: "databases", reason: "no_room" },
      { part: "redis", reason: "no_room" },
    ],
    databases: savedOnly,
  }),
  backup(14, "2026-12-24T02:08:02Z", {
    untested: [{ part: "database", name: "storefront", reason: "no_room" }],
    databases: databases.map((one) => (one.name === "storefront" ? { ...one, test: "not_tested" as const } : one)),
  }),
];

export const keptDatabase: Kept = {
  id: id(21),
  what: "database",
  state: "before",
  name: "storefront_before_20261225",
  of: "storefront",
  state_at: "2026-12-25T14:05:00Z",
  present_at: "2026-12-25T02:41:07Z",
  made_at: "2026-12-25T14:05:00Z",
  size_bytes: 800 * MIB,
  keys: 0,
};

export const keptCopy: Kept = {
  ...keptDatabase,
  id: id(22),
  state: "copy",
  name: "crm_from_20261224",
  of: "crm",
  state_at: "2026-12-24T16:20:12Z",
  present_at: null,
  made_at: "2026-12-25T13:20:00Z",
  size_bytes: 320 * MIB,
};

export const keptRedis: Kept = {
  ...keptDatabase,
  id: id(23),
  what: "redis",
  name: "redis",
  of: "",
  size_bytes: 120 * MIB,
  keys: 51_004,
};

export const backupRun: BackupRun = {
  id: id(31),
  by: "owner",
  running: true,
  waiting: false,
  step: "databases",
  done: 3,
  total: 12,
  started_at: "2026-12-25T14:09:36Z",
  ended_at: null,
  failed: "",
  backup_id: "",
  need_bytes: 0,
  free_bytes: 0,
};

/** The one of last night, which is no news any more. */
export const nightRun: BackupRun = {
  ...backupRun,
  id: id(30),
  by: "timer",
  running: false,
  step: "",
  done: 0,
  total: 0,
  started_at: "2026-12-25T02:35:02Z",
  ended_at: "2026-12-25T02:41:07Z",
  backup_id: lastNight.id,
};

export const restoreRun: RestoreRun = {
  id: id(41),
  action: "restore",
  what: "database",
  way: "replace",
  database: "storefront",
  kept_id: "",
  backup_id: lastNight.id,
  backup_at: lastNight.made_at,
  running: true,
  waiting: false,
  can_stop: true,
  step: "restoring",
  done: 0,
  total: 0,
  started_at: "2026-12-25T14:10:20Z",
  ended_at: null,
  failed: "",
  detail: "",
  need_bytes: 0,
  free_bytes: 0,
  name: "",
  kept_name: "",
  kept_state: "",
  keys: 0,
  new_password: false,
  left_out: [],
  left_count: 0,
  databases: [],
  parts: [],
};

/** The same, five minutes ago and through. */
export const restored: RestoreRun = {
  ...restoreRun,
  running: false,
  can_stop: false,
  step: "",
  started_at: "2026-12-25T14:04:10Z",
  ended_at: "2026-12-25T14:05:03Z",
  name: "storefront",
  kept_name: keptDatabase.name,
};

/** What root brought back from a file of another server. */
export const everythingRestored: RestoreRun = {
  ...restored,
  id: id(41),
  what: "everything",
  way: "",
  database: "",
  name: "",
  kept_name: "",
  backup_id: id(9),
  backup_at: "2026-12-25T13:05:00Z",
  databases: Object.keys(sizes).map((name) => ({ name, failed: "", detail: "", new_password: false })),
};

/** The same as it stays, whatever is restored after it. */
export const movedServer: Moved = {
  backup_id: everythingRestored.backup_id,
  backup_at: everythingRestored.backup_at,
  ended_at: everythingRestored.ended_at ?? "",
  files_until: "2026-12-26T14:05:03Z",
  databases: everythingRestored.databases,
  parts: [],
  left_out: [],
  left_count: 0,
};

/** What holds until the owner chooses something. */
export const everyDay: Schedule = {
  enabled: true,
  days: ["mon", "tue", "wed", "thu", "fri", "sat", "sun"],
  time: "02:30",
  every: 0,
  times: ["02:30"],
  zone: "UTC",
  offset_minutes: 0,
  next_at: "2026-12-26T02:30:00Z",
  stopped: false,
};

export const everySixHours: Schedule = { ...everyDay, time: "02:00", every: 6, times: ["02:00", "08:00", "14:00", "20:00"], next_at: "2026-12-25T20:00:00Z" };

/** How the last one of them ended, five minutes ago. */
export const withoutRedisRun: BackupRun = {
  ...nightRun,
  id: id(32),
  started_at: "2026-12-25T14:00:02Z",
  ended_at: "2026-12-25T14:06:12Z",
  failed: "redis_unavailable",
  backup_id: id(11),
};

/** A server that sends no copies, as after the installation. */
export const noCopies: Copies = {
  available: true,
  on: false,
  place: null,
  keep_days: 0,
  after_own: false,
  last: null,
  good: null,
  not_deleted: "",
};

/** The backup of last night, four minutes later at the other place. */
export const sentLastNight: SentCopy = {
  backup_id: lastNight.id,
  backup_at: lastNight.made_at,
  name: "redgres-db1-2026-12-25-024107-1f2e3d4c.age",
  running: false,
  started_at: "2026-12-25T02:41:09Z",
  ended_at: "2026-12-25T02:45:30Z",
  bytes: 1.2 * GIB + 2_048,
  sent: 1.2 * GIB + 2_048,
  failed: "",
  detail: "",
  again: null,
};

export const copiesToStorage: Copies = {
  ...noCopies,
  on: true,
  place: {
    kind: "s3",
    address: "s3.eu-central-1.amazonaws.com",
    folder: "db1",
    region: "eu-central-1",
    bucket: "shop-backups",
    user: "",
    sign_in: "",
    host_key: "",
    fingerprint: "",
  },
  keep_days: 30,
  last: sentLastNight,
  good: sentLastNight,
};

/** As an authorized_keys file has it, and as ssh-keygen shows it. */
export const hostKey = {
  line: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPo4p2ST7Q7L4jCOptF4BK72BPQPLSYjoyuYYpKTV8fN",
  fingerprint: "SHA256:2pKDXQhO1mVVl3xk8t0ySg1vYxT0Wc6nC1mW1m3b4lA",
};

export const publicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGv0pQ5kqk2v1nJcQ7l5Wm4n0Q0o1m3s5u7w9y1A3C5E redgres";

export const copiesToServer: Copies = {
  ...copiesToStorage,
  place: {
    kind: "sftp",
    address: "u123456.your-storagebox.de:23",
    folder: "backups/db1",
    region: "",
    bucket: "",
    user: "u123456",
    sign_in: "key",
    host_key: hostKey.line,
    fingerprint: hostKey.fingerprint,
  },
  keep_days: 0,
};

export const calmBackups = {
  available: true,
  problem: "" as Backups["problem"],
  schedule: everyDay as Schedule | null,
  overdue: false,
  keep_days: 7,
  backup: nightRun as BackupRun | null,
  usual_seconds: 365,
  wait_seconds: 0,
  restore: null as RestoreRun | null,
  moved: null as Moved | null,
  file: null as object | null,
  backups,
  deleted: [{ name: "shop_old", backup_id: id(5), at: "2026-12-22T02:44:01Z", until: "2027-01-21T02:44:01Z" }],
  kept: [] as Kept[],
  room: { free_bytes: 71 * GIB, backups_bytes: 8.4 * GIB, least_bytes: 1.5 * GIB, want_bytes: 2.8 * GIB, goes: [] } as Backups["room"],
  postgres: { version: "19.0", ready: true, needed: "19.0" } as Backups["postgres"],
  downloaded: { backup_id: id(9), at: "2026-12-16T09:12:00Z" } as { backup_id: string; at: string } | null,
  drop_backup_id: lastNight.id,
  copies: noCopies as Copies | null,
  request_id: "00000000000000000000000000000011",
};

/** A new server: nothing was saved yet. */
export const noBackups = {
  ...calmBackups,
  backup: null,
  usual_seconds: 0,
  backups: [],
  deleted: [],
  downloaded: null,
  drop_backup_id: "",
  room: { free_bytes: 71 * GIB, backups_bytes: 0, least_bytes: 0, want_bytes: 0, goes: [] },
};

export const databaseList = Object.keys(sizes).map((name, index) => ({
  name,
  owner: `${name}_user`,
  connection_count: (index * 7) % 5,
  size: `${Math.round(sizes[name] / MIB)} MB`,
}));

export type BackupsMock = {
  /** What GET answers. A test changes it, as the server does. */
  body: typeof calmBackups;
  /** Nothing answers, as while the service restarts. */
  away: boolean;
  /** What was sent, the pieces of a file with their size in place of a body. */
  sent: { method: string; path: string; body: unknown }[];
  answer: (path: string, method: string) => object;
};

/** The server with its backups. The clock of the page has to stand at `backupsNow`. */
export async function mockBackups(page: Page, change: Partial<typeof calmBackups> = {}): Promise<BackupsMock> {
  const mock: BackupsMock = { body: { ...calmBackups, ...change }, away: false, sent: [], answer: () => ({ status: 202, json: { id: id(50) } }) };
  await page.route(/\/api\/v1\/backups(\/[^?]*)?(\?.*)?$/, (route) => {
    const request = route.request();
    if (mock.away) {
      return route.abort("connectionrefused");
    }
    if (request.method() === "GET") {
      return route.fulfill({ json: mock.body });
    }
    const path = request.url().split("/api/v1/backups")[1];
    const sent = path.startsWith("/file/") && request.method() === "PUT" ? (request.postDataBuffer()?.length ?? 0) : request.postDataJSON();
    mock.sent.push({ method: request.method(), path, body: sent });
    return route.fulfill(mock.answer(path, request.method()));
  });
  await page.route("**/api/v1/postgres/databases", (route) => route.fulfill({ json: { databases: databaseList, truncated: false } }));
  return mock;
}
