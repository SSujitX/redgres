/**
 * Domain & Network wizard e2e (OPS-009 G7).
 * Mocks /api/v1/domain* routes — no real Cloudflare or backend.
 */
import type { Page } from "@playwright/test";
import { CSRF_CANARY, interceptShellAPIs, test, expect } from "./e2e-fixtures";

const ZONE = "example.com";
const CONSOLE = "console.example.com";
const ORIGIN = "203.0.113.10";

type DomainState = {
  configured: boolean;
  access: string;
  bootstrapOpen: boolean;
  dnsProvider: string;
  credential: string;
  instructions: string[];
  existingDNS: boolean;
  hostname?: string;
};

function defaultState(): DomainState {
  return {
    configured: false,
    access: "deny_by_default",
    bootstrapOpen: true,
    dnsProvider: "cloudflare",
    credential: "api_token",
    instructions: [],
    existingDNS: false,
  };
}

async function interceptDomainAPIs(page: Page, state: DomainState) {
  await page.route("**/api/v1/domain**", async (route) => {
    const req = route.request();
    const url = req.url();
    const method = req.method();

    if (url.endsWith("/api/v1/domain") && method === "GET") {
      if (!state.configured) {
        return route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ configured: false, request_id: "e2e-domain-1" }),
        });
      }
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          configured: true,
          zone: ZONE,
          hostname: state.hostname ?? CONSOLE,
          hostnames: { console: CONSOLE, db: `db.${ZONE}`, redis: `redis.${ZONE}` },
          origin_ip: ORIGIN,
          dns_provider: state.dnsProvider,
          access: state.access,
          credential: state.credential,
          bootstrap_still_open: state.bootstrapOpen,
          instructions: state.instructions,
          request_id: "e2e-domain-2",
        }),
      });
    }

    if (url.endsWith("/api/v1/domain/token") && method === "POST") {
      const csrf = req.headers()["x-csrf-token"];
      if (csrf !== CSRF_CANARY) {
        return route.fulfill({ status: 403, body: "{}" });
      }
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, request_id: "e2e-token" }),
      });
    }

    if (url.endsWith("/api/v1/domain/apply") && method === "POST") {
      const body = req.postDataJSON() as { dns_provider?: string; replace_existing?: boolean };
      if (state.existingDNS && !body.replace_existing) {
        return route.fulfill({
          status: 409,
          contentType: "application/json",
          body: JSON.stringify({
            error: {
              code: "conflict",
              message: "Some hostnames already exist in Cloudflare.",
              fields: { "hostnames.db": "exists" },
            },
          }),
        });
      }
      state.configured = true;
      state.access = "deny_by_default";
      state.bootstrapOpen = true;
      if (body.dns_provider === "manual") {
        state.dnsProvider = "manual";
        state.instructions = [
          `Create a proxied CNAME for ${CONSOLE} pointing to your cloudflared tunnel hostname.`,
          `Create a DNS-only A record for db.${ZONE} with content ${ORIGIN}.`,
        ];
        return route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({
            zone: ZONE,
            dns_provider: "manual",
            instructions: state.instructions,
            bootstrap_still_open: true,
            request_id: "e2e-manual-apply",
          }),
        });
      }
      state.dnsProvider = "cloudflare";
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          zone: ZONE,
          hostname: CONSOLE,
          tunnel_id: "tun-e2e-1",
          bootstrap_still_open: true,
          access: "deny_by_default",
          request_id: "e2e-apply",
        }),
      });
    }

    if (url.endsWith("/api/v1/domain/access-policy") && method === "POST") {
      state.access = "allow";
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, access: "allow", bootstrap_still_open: true, request_id: "e2e-access" }),
      });
    }

    if (url.endsWith("/api/v1/domain/manual/confirm-access") && method === "POST") {
      state.access = "allow";
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, access: "allow", request_id: "e2e-manual-access" }),
      });
    }

    if (url.endsWith("/api/v1/domain/confirm-reachable") && method === "POST") {
      state.bootstrapOpen = false;
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          ok: true,
          bootstrap_still_open: false,
          bootstrap_closed: true,
          bootstrap_ufw_removed: true,
          bootstrap_ufw_attempted: true,
          request_id: "e2e-confirm",
        }),
      });
    }

    if (url.endsWith("/api/v1/domain") && method === "DELETE") {
      Object.assign(state, defaultState());
      return route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ ok: true, request_id: "e2e-disconnect" }),
      });
    }

    return route.fulfill({ status: 404, body: '{"error":{"code":"not_found"}}' });
  });
}

async function openDomainPage(page: Page, state: DomainState) {
  await interceptShellAPIs(page);
  await interceptDomainAPIs(page, state);
  await page.goto("/");
  await expect(page.getByRole("button", { name: "owner" })).toBeVisible({ timeout: 15_000 });
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.getByRole("link", { name: "Domain & Network" }).click();
  await expect(page.getByRole("heading", { name: "Domain & Network" })).toBeVisible();
}

test.describe("Domain & Network wizard", () => {
  test("Cloudflare path: token, apply, access allow, close bootstrap", async ({ page }) => {
    const state = defaultState();
    await openDomainPage(page, state);

    await page.getByRole("textbox", { name: "API token" }).fill("e2e-test-token-not-real");
    await page.getByRole("button", { name: "Store token" }).click();
    await expect(page.getByText("It is stored on the server")).toBeVisible();

    await page.getByLabel("Zone").fill(ZONE);
    await page.getByLabel(/^Origin IP/).fill(ORIGIN);
    await page.getByRole("button", { name: "Apply domain" }).click();

    await expect(page.getByText(/is connected\. Continue with the next step/)).toBeVisible();
    await expect(page.getByText("tun-e2e-1").first()).toBeVisible();
    await expect(page.getByText("Only allowed e-mail addresses")).not.toBeVisible();

    await page.getByLabel("Allowed e-mail address 1").fill("owner@example.com");
    await page.getByRole("button", { name: "Allow these people" }).click();
    await expect(page.getByText("Only allowed e-mail addresses").first()).toBeVisible();

    await expect(page.getByRole("link", { name: `https://${CONSOLE}` })).toHaveAttribute("href", `https://${CONSOLE}`);
    await expect(page.getByText("then closes by itself")).toBeVisible();
    await page.getByRole("button", { name: "Close it now" }).click();
    const dialog = page.getByRole("dialog", { name: "Close the setup address?" });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel("Confirm hostname").fill(CONSOLE);
    await dialog.getByRole("button", { name: "Close address" }).click();

    await expect(page.getByText("Closed").first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Close it now" })).not.toBeVisible();
  });

  test("existing Cloudflare entries are replaced only after the typed hostname", async ({ page }) => {
    const state = { ...defaultState(), existingDNS: true };
    await openDomainPage(page, state);

    await page.getByLabel("Zone").fill(ZONE);
    await page.getByLabel(/^Origin IP/).fill(ORIGIN);
    await page.getByRole("button", { name: "Apply domain" }).click();

    const dialog = page.getByRole("dialog", { name: "Replace existing Cloudflare entries?" });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("button", { name: "Replace and apply" })).toBeDisabled();
    await page.setViewportSize({ width: 360, height: 800 });
    const box = await dialog.boundingBox();
    expect(box && box.x >= 0 && box.x + box.width <= 360).toBe(true);
    await dialog.getByLabel("Confirm hostname").fill(CONSOLE);
    await dialog.getByRole("button", { name: "Replace and apply" }).click();
    await expect(page.getByText(/is connected\. Continue with the next step/)).toBeVisible();
  });

  test("manual DNS path: save plan, confirm access, close bootstrap offered", async ({ page }) => {
    const state = defaultState();
    await openDomainPage(page, state);

    await page.getByRole("radio", { name: /Manual DNS/ }).check();
    await expect(page.getByRole("textbox", { name: "API token" })).not.toBeVisible();

    await page.getByLabel("Zone").fill(ZONE);
    await page.getByLabel(/^Origin IP/).fill(ORIGIN);
    await page.getByRole("button", { name: "Save manual plan" }).click();

    await expect(page.getByRole("heading", { name: "Add the records and protect the console" })).toBeVisible();
    await expect(page.getByText(`Create a proxied CNAME for ${CONSOLE}`)).toBeVisible();
    await expect(page.getByRole("button", { name: "Close it now" })).not.toBeVisible();

    await page.getByRole("button", { name: "Access configured manually" }).click();
    await expect(page.getByText("Only allowed e-mail addresses").first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Close it now" })).toBeVisible();
  });

  for (const width of [360, 599, 600, 768, 1280]) {
    test(`the value of every finished step stands at the same place at ${width}`, async ({ page }) => {
      await openDomainPage(page, {
        ...defaultState(),
        configured: true,
        access: "allow",
        hostname: `${"a-very-long-name-for-the-console".repeat(2).slice(0, 63)}.${ZONE}`,
      });
      await page.setViewportSize({ width, height: 800 });
      const steps = page.locator(".step-head:has(p)");
      await expect(steps).toHaveCount(4);
      const places = await steps.evaluateAll((heads) =>
        heads.map((head) => {
          const title = head.querySelector("h2")!.getBoundingClientRect();
          const value = head.querySelector("p")!.getBoundingClientRect();
          return value.top >= title.bottom - 1 && Math.abs(value.left - title.left) < 1 ? "below" : "beside";
        }),
      );
      expect(new Set(places)).toEqual(new Set([width < 600 ? "below" : "beside"]));
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    });
  }
});
