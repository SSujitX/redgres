import type { Page } from "@playwright/test";

/** A domain whose setup is finished, as GET /api/v1/domain says it. */
export const finishedDomain = {
  configured: true,
  zone: "example.com",
  hostname: "console.example.com",
  hostnames: {
    console: "console.example.com",
    db: "db.example.com",
    rs: "rs.example.com",
    pgadmin: "pgadmin.example.com",
    redis: "redis.example.com",
  },
  origin_ip: "203.0.113.10",
  tunnel_id: "6f1c2a7e-0b7d-4c1c-9a55-2f1f6f0c9b1e",
  dns_provider: "cloudflare",
  access: "allow",
  credential: "api_token",
  bootstrap_still_open: false,
  tls: { db: "issued", rs: "certificate_prepared" },
  instructions: [],
};

/** Nothing is wrong. */
export const calmHealth = {
  checked_at: "2026-12-28T09:30:00Z",
  certificate: { state: "valid", service: "postgres", not_after: "2027-04-03T08:12:00Z" },
  token: { state: "works" },
  door: { state: "closed" },
  request_id: "e2e-health",
};

/** The worst day: everybody comes to the sign-in page, and what ends the certificate is not repaired. */
export const badHealth = {
  ...calmHealth,
  certificate: {
    state: "expired",
    service: "postgres",
    not_after: "2026-12-20T08:12:00Z",
    problem: { what: "renewal", code: "credentials", at: "2026-12-28T04:10:00Z" },
  },
  token: { state: "refused" },
  door: { state: "open" },
};

/** Let's Encrypt says how long to wait. That is the longest sentence of the page. */
export const limitedHealth = {
  ...calmHealth,
  certificate: {
    ...calmHealth.certificate,
    problem: { what: "trial", code: "rate_limited", at: "2026-12-28T04:10:00Z", retry_after: "2099-12-28T10:04:00Z" },
  },
};

/** The certificates were refused before there were any, and the setup address is open. */
export const limitedDomain = {
  ...finishedDomain,
  bootstrap_still_open: true,
  tls: { db: "failed", rs: "failed" },
  activity: {
    operation: "tls",
    in_progress: false,
    steps: [{ id: "issue_tls", state: "failed", failure_code: "rate_limited", retry_after: "2099-12-28T10:04:00Z" }],
  },
};

export async function mockDomain(page: Page, health: object | null, domain: object = finishedDomain) {
  await page.route("**/api/v1/domain", (route) => route.fulfill({ json: domain }));
  await page.route("**/api/v1/domain/health", (route) =>
    health === null
      ? route.fulfill({ status: 500, json: { error: { code: "internal", message: "no" } } })
      : route.fulfill({ json: health }),
  );
}
