import type { Page } from "@playwright/test";
import type { Alerts, AlertWay } from "../src/api/alerts";
import type { Finding } from "../src/api/status";

/** The clock of the page stands here. */
export const alertsNow = "2026-12-28T12:00:00Z";

export const noAlerts: Alerts = {
  server_name: "console.example.com",
  server_name_default: "console.example.com",
  sign_ins: true,
  ways: [],
  most_ways: 5,
  life: null,
  unreadable: false,
};

const arrived = { last_at: "2026-12-28T09:12:00Z", failed_at: null, failed: "" };

/** One of each kind but Slack, of which there is no room for a sixth. */
export const ways: AlertWay[] = [
  {
    id: "1".repeat(16),
    kind: "email",
    host: "smtp.example.com",
    port: 587,
    user: "alerts@example.com",
    from: "alerts@example.com",
    to: "the.owner.of.this.server@mail.example.com",
    ...arrived,
  },
  { id: "2".repeat(16), kind: "telegram", token: "…q3Xw", chat: "123456789", ...arrived, failed_at: "2026-12-28T11:58:00Z", failed: "bot_blocked" },
  { id: "3".repeat(16), kind: "discord", address: "https://discord.com/…m8Zk", ...arrived, last_at: null },
  { id: "4".repeat(16), kind: "ntfy", address: "https://ntfy.sh/…w7dc", ...arrived },
  {
    id: "5".repeat(16),
    kind: "web",
    address: "http://10.0.0.7:8080/…hook",
    own_network: true,
    ...arrived,
    last_at: null,
    failed_at: "2026-12-28T11:59:00Z",
    failed: "timed_out",
  },
];

export const life: NonNullable<Alerts["life"]> = {
  address: "https://hc-ping.com/…9c1e",
  own_network: false,
  tells_trouble: true,
  ...arrived,
  last_at: "2026-12-28T11:57:00Z",
};

/** Two that need the owner and one that is only good to know. */
export const findings: Finding[] = [
  {
    id: "disk_databases",
    level: "serious",
    since: "2026-12-28T11:20:00Z",
    params: { percent: 4, bytes: 3_435_973_837, holds: ["databases", "backups", "system"] },
  },
  { id: "backup", level: "look", since: "2026-12-28T02:31:00Z", params: { reason: "incomplete", count: 2 } },
  {
    id: "new_address",
    level: "note",
    since: "2026-12-28T10:31:00Z",
    params: { address: "2001:db8:85a3:8d3:1319:8a2e:370:7348", count: 1, days: 90, at: "2026-12-28T10:31:00Z" },
  },
];

export const statusWith = (found: Finding[], states: Record<string, string> = {}) => ({
  components: ["redgres_state", "postgres_direct", "pgbouncer", "redis", "tool_links"].map((id) => {
    const state = states[id] ?? "ok";
    return state === "unavailable" ? { id, state, reason: "unreachable" } : { id, state };
  }),
  findings: found,
  request_id: "a".repeat(32),
});

export type AlertsMock = {
  body: Alerts;
  sent: { method: string; path: string; body: Record<string, unknown> | null }[];
  /** What the server refuses, or how a test goes. Without an answer it does what was asked. */
  answer: (path: string, method: string) => object | null;
};

export async function mockAlerts(page: Page, change: Partial<Alerts> = {}): Promise<AlertsMock> {
  const mock: AlertsMock = { body: { ...noAlerts, ...change }, sent: [], answer: () => null };
  await page.route(/\/api\/v1\/alerts(\/.*)?$/, (route) => {
    const request = route.request();
    const method = request.method();
    const path = request.url().split("/api/v1/alerts")[1];
    if (method !== "GET") {
      mock.sent.push({ method, path, body: request.postData() ? request.postDataJSON() : null });
      const answer = mock.answer(path, method);
      if (answer) {
        return route.fulfill(answer);
      }
    }
    return route.fulfill({ status: method === "POST" && path === "/ways" ? 201 : 200, json: mock.body });
  });
  return mock;
}
