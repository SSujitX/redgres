/** Answers about the server that look like those of a real one, by the contract of docs/API.md. */
import type { Page } from "@playwright/test";

const KIB = 1024;
const MIB = 1024 ** 2;
const GIB = 1024 ** 3;

export const serverNow = Date.parse("2026-12-24T10:42:08Z");
const iso = (t: number) => new Date(t).toISOString();

/** The same waves in every run, so that two pictures can be compared. */
function wave(index: number, seed: number): number {
  const noise = Math.sin(index * 12.9898 + seed * 78.233) * 43758.5453;
  return 0.5 + 0.22 * Math.sin(index / 23 + seed) + 0.13 * Math.sin(index / 7 + seed * 2) + 0.3 * (noise - Math.floor(noise) - 0.5);
}

type Point = Record<"cpu_percent" | "memory_percent" | "received" | "sent" | "read" | "written", number | null> & { at: string };

function hour(make: (index: number) => Omit<Point, "at"> | null): { every_seconds: number; points: Point[]; request_id: string } {
  const points = Array.from({ length: 360 }, (_, index) => {
    const values = make(index);
    return values && { at: iso(serverNow - (360 - index) * 10_000), ...values };
  });
  return { every_seconds: 10, points: points.filter((point) => point !== null), request_id: "a".repeat(32) };
}

const system = {
  hostname: "db-1",
  os: "Ubuntu 24.04.3 LTS",
  kernel: "6.8.0-51-generic",
  arch: "x86_64",
  cpu_model: "AMD EPYC 7543P 32-Core Processor",
  started_at: iso(serverNow - 41.3 * 86_400_000),
  timezone: "Etc/UTC",
};

const process = (pid: number, name: string, account: string, cpu_percent: number | null, memory: number, service: string) => ({
  pid,
  name,
  account,
  cpu_percent,
  memory_bytes: memory * MIB,
  service,
});

export const calmStats = {
  at: iso(serverNow),
  system,
  cpu: { percent: 12.4, cores: 4, load: [0.42, 0.31, 0.2], waiting_percent: 0.3, stolen_percent: 0 },
  memory: {
    total_bytes: 7.75 * GIB,
    used_bytes: 3.1 * GIB,
    available_bytes: 4.65 * GIB,
    swap_total_bytes: 2 * GIB,
    swap_used_bytes: 0.12 * GIB,
  },
  disks: [{ mount: "/", type: "ext4", total_bytes: 78.2 * GIB, used_bytes: 36.9 * GIB, free_bytes: 41.3 * GIB, files_percent: 4.1 }],
  disk_activity: { read_bytes_per_second: 212 * KIB, written_bytes_per_second: 1.3 * MIB },
  network: { received_bytes_per_second: 348 * KIB, sent_bytes_per_second: 1.9 * MIB, received_bytes: 412 * GIB, sent_bytes: 988 * GIB },
  services: [
    { id: "postgresql", running: true, cpu_percent: 6.8, memory_bytes: 1.24 * GIB, processes: 27 },
    { id: "pgbouncer", running: true, cpu_percent: 0.4, memory_bytes: 11.6 * MIB, processes: 1 },
    { id: "redis", running: true, cpu_percent: 1.1, memory_bytes: 312 * MIB, processes: 1 },
    { id: "redgres", running: true, cpu_percent: 0.3, memory_bytes: 41.2 * MIB, processes: 1 },
    { id: "tunnel", running: true, cpu_percent: 0.2, memory_bytes: 36.7 * MIB, processes: 1 },
    { id: "pgadmin", running: true, cpu_percent: 0.1, memory_bytes: 284 * MIB, processes: 4 },
    { id: "redis_insight", running: true, cpu_percent: 0.0, memory_bytes: 128 * MIB, processes: 2 },
    { id: "other", running: true, cpu_percent: 3.5, memory_bytes: 1.06 * GIB, processes: 148 },
  ],
  processes: [
    process(81277, "postgres", "postgres", 3.9, 212, "postgresql"),
    process(2214, "node", "deploy", 2.6, 388, "other"),
    process(81301, "postgres", "postgres", 1.8, 164, "postgresql"),
    process(1733, "redis-server", "999", 1.1, 312, "redis"),
    process(1190, "postgres", "postgres", 0.7, 141, "postgresql"),
    process(1204, "pgbouncer", "postgres", 0.4, 11.6, "pgbouncer"),
    process(990, "redgres", "redgres", 0.3, 41.2, "redgres"),
    process(1011, "cloudflared", "cloudflared", 0.2, 36.7, "tunnel"),
    process(612, "dockerd", "root", 0.2, 92, "other"),
    process(2608, "gunicorn", "5050", 0.1, 188, "pgadmin"),
    process(1, "systemd", "root", 0.0, 12.9, "other"),
    process(2611, "node", "node", 0.0, 128, "redis_insight"),
    process(418, "systemd-journald", "root", 0.0, 63, "other"),
  ],
  request_id: "b".repeat(32),
};

export const calmHistory = hour((i) => ({
  cpu_percent: 7 + 11 * wave(i, 1) + (i > 212 && i < 226 ? 48 * Math.sin(((i - 212) / 14) * Math.PI) : 0),
  memory_percent: 38.4 + 2.4 * wave(i, 2) + (i > 212 ? 0.8 : 0),
  received: (180 + 330 * wave(i, 3)) * KIB,
  sent: (0.6 + 1.9 * wave(i, 4) + (i > 212 && i < 226 ? 2.1 : 0)) * MIB,
  read: i > 210 && i < 228 ? (4 + 3 * wave(i, 5)) * MIB : 160 * wave(i, 5) * KIB,
  written: (0.3 + 1.4 * wave(i, 6)) * MIB,
}));

/** 1 GB of memory, and everything that can be short is short. */
export const smallStats = {
  ...calmStats,
  system: { ...system, hostname: "small", started_at: iso(serverNow - 5.2 * 3_600_000), cpu_model: "Intel Xeon Processor (Skylake, IBRS)" },
  cpu: { percent: 97.2, cores: 1, load: [3.42, 2.98, 1.71], waiting_percent: 31.4, stolen_percent: 6.2 },
  memory: {
    total_bytes: 957 * MIB,
    used_bytes: 891 * MIB,
    available_bytes: 66 * MIB,
    swap_total_bytes: 0,
    swap_used_bytes: 0,
  },
  disk_activity: { read_bytes_per_second: 21.4 * MIB, written_bytes_per_second: 6.1 * MIB },
  network: { ...calmStats.network, received_bytes_per_second: 31 * KIB, sent_bytes_per_second: 52 * KIB },
  disks: [
    { mount: "/", type: "ext4", total_bytes: 24.1 * GIB, used_bytes: 23.2 * GIB, free_bytes: 0.92 * GIB, files_percent: 21 },
    { mount: "/mnt/volume_fra1_customer_backups", type: "xfs", total_bytes: 98.2 * GIB, used_bytes: 50 * GIB, free_bytes: 48.2 * GIB, files_percent: 1 },
  ],
  services: [
    { id: "postgresql", running: true, cpu_percent: 71.6, memory_bytes: 402 * MIB, processes: 34 },
    { id: "pgbouncer", running: true, cpu_percent: 1.2, memory_bytes: 8.1 * MIB, processes: 1 },
    { id: "redis", running: false, cpu_percent: null, memory_bytes: null, processes: 0 },
    { id: "redgres", running: true, cpu_percent: 2.1, memory_bytes: 38.4 * MIB, processes: 1 },
    { id: "tunnel", running: true, cpu_percent: 0.6, memory_bytes: 29.7 * MIB, processes: 1 },
    { id: "other", running: true, cpu_percent: 21.7, memory_bytes: 412 * MIB, processes: 96 },
  ],
  processes: [
    process(9120, "postgres", "postgres", 48.3, 121, "postgresql"),
    process(9133, "postgres", "postgres", 21.9, 96, "postgresql"),
    process(77, "kswapd0", "root", 12.4, 0, "other"),
    process(3301, "php-fpm8.3", "www-data", 6.8, 148, "other"),
    process(990, "redgres", "redgres", 2.1, 38.4, "redgres"),
    process(1204, "pgbouncer", "postgres", 1.2, 8.1, "pgbouncer"),
    process(1011, "cloudflared", "cloudflared", 0.6, 29.7, "tunnel"),
    process(418, "systemd-journald", "root", 0.4, 21, "other"),
  ],
};

export const smallHistory = hour((i) => ({
  cpu_percent: Math.min(100, i < 280 ? 30 + 30 * wave(i, 1) : 93 + 9 * wave(i, 1)),
  memory_percent: Math.min(98, 74 + i / 20 + 2 * wave(i, 2)),
  received: 60 * wave(i, 3) * KIB,
  sent: 90 * wave(i, 4) * KIB,
  read: (8 + 22 * wave(i, 5)) * MIB,
  written: (2 + 6 * wave(i, 6)) * MIB,
}));

/** Redgres started twenty minutes ago, was away for a while, and the network could not be read. */
export const freshHistory = hour((i) =>
  i < 240 || (i > 300 && i < 318)
    ? null
    : { cpu_percent: 9 + 9 * wave(i, 1), memory_percent: 39 + 2 * wave(i, 2), received: null, sent: null, read: 0, written: 90 * wave(i, 6) * KIB },
);

/** A server that hides everything, as some containers do. Its architecture is always known. */
export const hiddenStats = {
  at: iso(serverNow),
  system: { hostname: null, os: null, kernel: null, arch: "x86_64", cpu_model: null, started_at: null, timezone: null },
  cpu: null,
  memory: null,
  disks: [],
  disk_activity: null,
  network: null,
  services: [],
  processes: [],
  request_id: "c".repeat(32),
};

export const emptyHistory = { every_seconds: 10, points: [], request_id: "d".repeat(32) };

/** The time of the server goes on by two seconds with every question. */
export async function mockStats(page: Page, stats: object = calmStats, history: object = calmHistory) {
  let asked = 0;
  const questions: string[] = [];
  await page.route("**/api/v1/server/stats**", (route) => {
    const url = route.request().url();
    questions.push(url.slice(url.indexOf("/api/")));
    if (url.endsWith("/history")) {
      return route.fulfill({ json: history });
    }
    asked += 1;
    return route.fulfill({ json: { ...stats, at: iso(serverNow + (asked - 1) * 2000) } });
  });
  return questions;
}

/* ------------------------------------------------- Updates and clean-up */

const pack = (name: string, from: string, to: string, security = false, restarts?: string[]) => ({
  name,
  from,
  to,
  security,
  ...(restarts ? { restarts } : {}),
});

export const waitingPackages = [
  pack("base-files", "13ubuntu10.2", "13ubuntu10.3"),
  pack("curl", "8.5.0-2ubuntu10.5", "8.5.0-2ubuntu10.6", true),
  pack("libcurl4t64", "8.5.0-2ubuntu10.5", "8.5.0-2ubuntu10.6", true),
  pack("libssl3t64", "3.0.13-0ubuntu3.5", "3.0.13-0ubuntu3.6", true),
  pack("linux-image-6.8.0-52-generic", "", "6.8.0-52.53", true),
  pack("linux-image-virtual", "6.8.0-51.52", "6.8.0-52.53", true),
  pack("openssl", "3.0.13-0ubuntu3.5", "3.0.13-0ubuntu3.6", true),
  pack("postgresql-client-18", "18.0-1.pgdg24.04+3", "18.1-1.pgdg24.04+2"),
  pack("snapd", "2.66.1+24.04", "2.67.1+24.04"),
  pack("systemd", "255.4-1ubuntu8.4", "255.4-1ubuntu8.5", true),
  pack("tzdata", "2024a-3ubuntu1.1", "2024b-0ubuntu0.24.04"),
  pack("containerd.io", "1.7.24-1", "1.7.25-1", false, ["redis"]),
  pack("docker-ce", "5:27.4.0-1~ubuntu.24.04~noble", "5:27.4.1-1~ubuntu.24.04~noble", false, ["redis"]),
  // Its server has no list of security updates, so it is never marked.
  pack("postgresql-18", "18.0-1.pgdg24.04+3", "18.1-1.pgdg24.04+2", false, ["postgresql"]),
];

/* The notes of releases, as the root job reads them from GitHub. */

type Span = { text: string; bold?: boolean; code?: boolean; link?: string };

/** `code`, **bold** and [a link](https://…) become spans, as in the job. */
export function spans(text: string): Span[] {
  return text
    .split(/(`[^`]+`|\*\*[^*]+\*\*|\[[^\]]+\]\([^)]+\))/)
    .filter(Boolean)
    .map((part) => {
      const link = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(part);
      return link
        ? { text: link[1], link: link[2] }
        : part.startsWith("`")
          ? { text: part.slice(1, -1), code: true }
          : part.startsWith("**")
            ? { text: part.slice(2, -2), bold: true }
            : { text: part };
    });
}

const section = (kind: string, ...items: string[]) => ({ kind, items: items.map(spans) });

export const notes130 = {
  version: "1.3.0",
  at: "2026-11-18T09:12:00Z",
  sections: [
    section("upgrade", "Updating restarts the Cloudflare Tunnel connector once, because it no longer runs as root."),
    section("added", "A terminal: a root shell on the server, in the console.", "A Keys page for Redis: groups, search, every value, and deleting keys."),
    section("fixed", "Sessions end on the server as well when you sign out."),
  ],
};

export const notes140 = {
  version: "1.4.0",
  at: "2026-12-22T14:05:00Z",
  summary: spans("One command installs everything, and the account is made in the browser. The console says what an upgrade changes before you start it."),
  sections: [
    section(
      "upgrade",
      "For scripts: `install.sh` now installs PostgreSQL, Redis, PgBouncer and the console. It installed the application alone before; that is `--app-only` now. On a server that has a PostgreSQL it changes nothing and says so.",
      "`redgres create-owner` stays for a lost password only. The first account is made with a link that works once, see [OPERATIONS.md](https://github.com/SSujitX/redgres/blob/v1.4.0/docs/OPERATIONS.md).",
    ),
    section(
      "added",
      "One command installs everything. No clone and no root shell first. You choose the release, PostgreSQL, Redis, PgBouncer and the terminal with the arrow keys, from the versions that were tested, or take the recommended ones with `--yes`.",
      "One screen shows the installation: each step on one line and a percentage that comes from what `apt`, `dnf` and Docker report. When a step fails you see the reason, and the same command continues where it stopped.",
      "The installer can install the waiting updates of the system first. It never restarts the server.",
      "**Updates and clean-up** shows what a newer Redgres changes, and what you have to know before.",
    ),
    section("changed", "The website has a changelog with every release, at [redgres.com](https://redgres.com/changelog/)."),
    section(
      "fixed",
      "`upgrade.sh` completes an installation that was made with an older clone of the repository.",
      "After an upgrade, the summary no longer says that port 8989 is open when it is closed for good.",
      "A long name of a database no longer pushes the button out of its row.",
    ),
  ],
};

export const notes141 = {
  version: "1.4.1",
  at: "2026-12-23T08:30:00Z",
  summary: spans("Small corrections of the installer."),
  sections: [section("fixed", "The progress line no longer jumps in a narrow terminal.", "A server without IPv6 gets the right address in the link.")],
};

export const notes150 = {
  version: "1.5.0",
  at: "2026-12-24T07:00:00Z",
  summary: spans("PostgreSQL 19 can be installed, and backups can go to S3."),
  sections: [
    section(
      "upgrade",
      "The timer of the backup now runs at 03:10. If you start something of your own after it, move that too. Look at `systemctl list-timers`.",
    ),
    section(
      "added",
      "PostgreSQL 19 for new installations. An existing one stays as it is.",
      "Backups can be copied to any storage that speaks S3.",
      "A search in the audit log.",
    ),
    section("security", "The session of the console ends when its address changes to another country."),
  ],
};

export const severalReleases = { installed: "1.3.0", latest: "1.5.0", newer: true, notes: [notes150, notes141, notes140, notes130] };

export const waitingState = {
  at: iso(serverNow - 3.2 * 3_600_000),
  plan: "1".repeat(32),
  packages: waitingPackages,
  package_count: waitingPackages.length,
  security_count: waitingPackages.filter(({ security }) => security).length,
  held_back: ["ubuntu-pro-client"],
  automatic: true,
  reboot_needed: true,
  reboot_for: ["linux-image-6.8.0-51-generic", "linux-base"],
  restart_needed: ["pgbouncer"],
  services: ["postgresql", "pgbouncer", "redis", "tunnel", "redgres"],
  clean: [
    { part: "downloads", bytes: 412 * MIB, count: 38, items: ["curl_8.5.0-2ubuntu10.4_amd64.deb", "openssl_3.0.13-0ubuntu3.4_amd64.deb"] },
    {
      part: "packages",
      bytes: 1.31 * GIB,
      count: 6,
      items: [
        "linux-headers-6.8.0-48",
        "linux-headers-6.8.0-48-generic",
        "linux-image-6.8.0-48-generic",
        "linux-modules-6.8.0-48-generic",
        "linux-modules-extra-6.8.0-48-generic",
        "libllvm17t64",
      ],
    },
    { part: "images", bytes: 0, count: 0, items: [] },
    { part: "crashes", bytes: 0, count: 0, items: null },
    { part: "memory", bytes: 2.3 * GIB, count: 1, items: null },
  ],
  release: { installed: "1.3.0", latest: "1.4.0", newer: true, notes: [notes140, notes130] },
};

/** The same server a moment later: the downloads are gone, and there is more of the rest. */
export const changedState = {
  ...waitingState,
  at: iso(serverNow),
  plan: "9".repeat(32),
  clean: [
    { part: "downloads", bytes: 0, count: 0, items: null },
    { ...waitingState.clean[1], bytes: 2.1 * GIB },
    { part: "images", bytes: 0, count: 0, items: null },
    { part: "crashes", bytes: 5 * MIB, count: 2, items: ["_usr_bin_python3.12.0.crash", "_usr_sbin_php-fpm8.3.33.crash"] },
    { part: "memory", bytes: 2.2 * GIB, count: 1, items: null },
  ],
};

/** The patch of Redis is the only thing that waits. */
export const redisState = {
  ...waitingState,
  plan: "5".repeat(32),
  packages: [{ ...pack("Redis", "8.2.9", "8.2.13", true, ["redis"]), image: true }],
  package_count: 1,
  security_count: 1,
  held_back: null,
  reboot_needed: false,
  reboot_for: null,
  restart_needed: null,
};

/** It waits together with the updates of the system. */
export const redisAndMoreState = {
  ...waitingState,
  plan: "6".repeat(32),
  packages: [...redisState.packages, ...waitingPackages],
  package_count: waitingState.package_count + 1,
  security_count: waitingState.security_count + 1,
};

/** Nothing waits, nothing to remove. A list without anything is null, as Go writes it. */
export const quietState = {
  ...waitingState,
  at: iso(serverNow - 25_000),
  plan: "2".repeat(32),
  packages: null,
  package_count: 0,
  security_count: 0,
  held_back: null,
  reboot_needed: false,
  reboot_for: null,
  restart_needed: null,
  clean: ["downloads", "packages", "images", "crashes", "memory"].map((part) => ({ part, bytes: 0, count: 0, items: null })),
  release: { installed: "1.4.0", latest: "1.4.0", newer: false, from: "1.3.0", notes: [notes140] },
};

/** Redis did not answer the last look, or it does not run. */
export const redisUnknownState = { ...quietState, plan: "8".repeat(32), redis_unknown: true };

/** An installer before 1.3.0 wrote no file for the users of Redis. An update of Docker restarts it as well. */
export const redisUsersState = {
  ...quietState,
  plan: "9".repeat(32),
  packages: [{ name: "docker-ce", from: "5:29.7.2-1~ubuntu.24.04~noble", to: "5:29.7.3-1~ubuntu.24.04~noble", security: false, restarts: ["redis"] }],
  package_count: 1,
  held_back: ["Redis"],
  redis_users_in_memory: true,
};

/** The first look at the server failed, so nothing is known. Go writes no time as the year 1. */
export const unseenState = {
  ...quietState,
  at: "0001-01-01T00:00:00Z",
  failed: "offline",
  plan: "",
  automatic: false,
  services: null,
  release: { installed: "", newer: false },
};

/** Its job is from before the notes, so it wrote none. */
export const foreignState = {
  ...quietState,
  failed: "not_supported",
  automatic: false,
  clean: null,
  release: { installed: "1.3.0", latest: "1.4.0", newer: true },
};

export const careRun = (run: object) => ({
  id: "7".repeat(32),
  action: "update",
  running: false,
  waiting: false,
  step: "",
  failed: "",
  started_at: iso(serverNow - 100_000),
  ended_at: iso(serverNow - 16_000),
  scope: "",
  databases: false,
  parts: null,
  service: "",
  version: "",
  updated: 0,
  removed: 0,
  freed: 0,
  freed_memory: 0,
  ...run,
});

export const running = (run: object) => careRun({ running: true, step: "installing", started_at: iso(serverNow - 84_000), ended_at: null, ...run });

export const aptOutput = `Reading package lists...
Building dependency tree...
The following packages will be upgraded:
  base-files curl libcurl4t64 libssl3t64 linux-image-virtual openssl
Get:1 http://archive.ubuntu.com/ubuntu noble-updates/main amd64 base-files amd64 13ubuntu10.3 [73.2 kB]
Get:2 http://archive.ubuntu.com/ubuntu noble-security/main amd64 libssl3t64 amd64 3.0.13-0ubuntu3.6 [1940 kB]
Fetched 214 MB in 11s (19.4 MB/s)
Preparing to unpack .../libssl3t64_3.0.13-0ubuntu3.6_amd64.deb ...
Unpacking libssl3t64:amd64 (3.0.13-0ubuntu3.6) over (3.0.13-0ubuntu3.5) ...
Setting up libssl3t64:amd64 (3.0.13-0ubuntu3.6) ...
Setting up linux-image-6.8.0-52-generic (6.8.0-52.53) ...
`;

export type CareMock = {
  care: { available: boolean; state: object | null; run: object | null };
  /** The server does not answer. */
  away: boolean;
  /** What each action answers. Without it: accepted. */
  refuse: { status: number; json: object; headers?: Record<string, string> } | null;
  /** Every request for an action, as it was sent. */
  sent: { action: string; body: Record<string, unknown> | null }[];
  /** Every question for the state, as it was asked. */
  asked: string[];
};

/** The job of the server, moved on by the test. */
export async function mockCare(page: Page, state: object | null = waitingState, run: object | null = null, available = true): Promise<CareMock> {
  const mock: CareMock = { care: { available, state, run }, away: false, refuse: null, sent: [], asked: [] };
  await page.route(/\/api\/v1\/server\/care(\?.*)?$/, (route) => {
    mock.asked.push(route.request().url().split("/server/")[1]);
    return mock.away ? route.abort("connectionrefused") : route.fulfill({ json: { ...mock.care, request_id: "e".repeat(32) } });
  });
  await page.route("**/api/v1/server/care/*", (route) => {
    const action = new URL(route.request().url()).pathname.split("/").pop() ?? "";
    if (action === "output") {
      return route.fulfill({ json: { text: aptOutput, cut: false, request_id: "f".repeat(32) } });
    }
    const body = route.request().postDataJSON() as Record<string, unknown> | null;
    mock.sent.push({ action, body });
    if (mock.refuse) {
      return route.fulfill(mock.refuse);
    }
    const { owner_password: _, ...asked } = body ?? {};
    mock.care.run = running({ action, waiting: true, step: "", started_at: null, ...asked });
    return route.fulfill({ status: 202, json: { id: "7".repeat(32), request_id: "f".repeat(32) } });
  });
  return mock;
}
