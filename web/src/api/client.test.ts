import { afterEach, describe, expect, it, vi } from "vitest";
import { apiRequest, errorMessage, loadMessage, subscribeCsrf } from "./client";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("apiRequest CSRF recovery", () => {
  it("refreshes the session CSRF once after hash-invalid and retries the mutation", async () => {
    const stale = "stale".padEnd(64, "0");
    const next = "next".padEnd(64, "1");
    const published: string[] = [];
    const unsubscribe = subscribeCsrf((csrf) => {
      published.push(csrf);
    });
    const fetchMock = vi.fn(async (input: RequestInfo, init?: RequestInit) => {
      const url = String(input);
      const header = new Headers(init?.headers).get("X-CSRF-Token");
      if (url === "/api/v1/domain/token" && header === stale) {
        return jsonResponse(403, {
          error: { code: "csrf_invalid", message: "CSRF token is invalid" },
        });
      }
      if (url === "/api/v1/session") {
        expect(init?.method ?? "GET").toBe("GET");
        return jsonResponse(200, { csrf_token: next, owner: { username: "admin" } });
      }
      if (url === "/api/v1/domain/token" && header === next) {
        return jsonResponse(200, { ok: true, request_id: "r2" });
      }
      throw new Error(`unexpected ${url} csrf=${header ?? ""}`);
    });
    vi.stubGlobal("fetch", fetchMock);

    const result = await apiRequest<{ ok?: boolean }>("/api/v1/domain/token", {
      method: "POST",
      csrf: stale,
      body: JSON.stringify({ token: "cf-token" }),
    });

    unsubscribe();
    expect(result.status).toBe(200);
    expect(result.body).toEqual({ ok: true, request_id: "r2" });
    expect(published).toEqual([next]);
    expect(fetchMock).toHaveBeenCalledTimes(3);
  });

  it("does not retry Origin check failed", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(403, {
        error: { code: "csrf_invalid", message: "Origin check failed" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);

    const result = await apiRequest("/api/v1/domain/token", {
      method: "POST",
      csrf: "csrf".padEnd(64, "0"),
      body: JSON.stringify({ token: "cf-token" }),
    });

    expect(result.status).toBe(403);
    expect(result.body).toEqual({
      error: { code: "csrf_invalid", message: "Origin check failed" },
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("returns the hash-invalid error when session refresh fails", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo) => {
      const url = String(input);
      if (url === "/api/v1/domain/token") {
        return jsonResponse(403, {
          error: { code: "csrf_invalid", message: "CSRF token is invalid" },
        });
      }
      if (url === "/api/v1/session") {
        return jsonResponse(401, {
          error: { code: "unauthorized", message: "Authentication required" },
        });
      }
      throw new Error(`unexpected ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);

    const result = await apiRequest("/api/v1/domain/token", {
      method: "POST",
      csrf: "csrf".padEnd(64, "0"),
      body: JSON.stringify({ token: "cf-token" }),
    });

    expect(result.status).toBe(403);
    expect(result.body).toEqual({
      error: { code: "csrf_invalid", message: "CSRF token is invalid" },
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("does not loop when the retried mutation is still hash-invalid", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo) => {
      const url = String(input);
      if (url === "/api/v1/domain/token") {
        return jsonResponse(403, {
          error: { code: "csrf_invalid", message: "CSRF token is invalid" },
        });
      }
      if (url === "/api/v1/session") {
        return jsonResponse(200, { csrf_token: "next".padEnd(64, "1") });
      }
      throw new Error(`unexpected ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);

    const result = await apiRequest("/api/v1/domain/token", {
      method: "POST",
      csrf: "stale".padEnd(64, "0"),
      body: JSON.stringify({ token: "cf-token" }),
    });

    expect(result.status).toBe(403);
    expect(fetchMock).toHaveBeenCalledTimes(3);
  });
});

describe("errorMessage", () => {
  it("shows no invisible characters of a name in a refusal", () => {
    const message = "The value for na\u202eme\u0007 does not fit its type, integer. Nothing was saved.";
    expect(errorMessage({ error: { code: "validation_error", message } }, "Failed")).toBe(
      "The value for na\uFFFDme\uFFFD does not fit its type, integer. Nothing was saved.",
    );
    expect(errorMessage({}, "Failed")).toBe("Failed.");
  });

  it("leaves it to the button to say that one can try again", () => {
    const say = (message: string) => errorMessage({ error: { message } }, "Failed");
    expect(say("The tables are in use. No rows were removed. Try again.")).toBe("The tables are in use. No rows were removed.");
    expect(say("Too many wrong passwords. Try again later.")).toBe("Too many wrong passwords. Try again later.");
  });
});

describe("loadMessage", () => {
  const answer = (status: number, message?: string) => ({
    status,
    body: message === undefined ? {} : { error: { code: "x", message } },
    retryAfter: null,
  });

  // TestConsoleKnowsTheseMessages in internal/httpapi keeps them the words of the server.
  it.each([
    ["PostgreSQL is unavailable", "PostgreSQL did not answer, so the rows cannot be shown."],
    ["Redis is unavailable", "Redis did not answer, so the rows cannot be shown."],
    ["Control-plane storage is unavailable", "Redgres could not reach its own data, so the rows cannot be shown."],
    [
      "Backup status is unavailable",
      "Redgres could not read the result of the last backup, so the rows cannot be shown.",
    ],
    ["The logs of this server are unavailable", "Redgres could not read the logs, so the rows cannot be shown."],
  ])("says what “%s” means", (message, text) => {
    expect(loadMessage(answer(503, message), "the rows cannot be shown")).toBe(text);
  });

  it("says that nobody answered, also when the tunnel answers in the place of Redgres", () => {
    const text = "Redgres did not answer, so the rows cannot be shown.";
    expect(loadMessage(null, "the rows cannot be shown")).toBe(text);
    expect(loadMessage(answer(502), "the rows cannot be shown")).toBe(text);
    expect(loadMessage(answer(500), "the rows cannot be shown")).toBe(text);
  });

  it("keeps what the server says about this one request", () => {
    expect(loadMessage(answer(409, "This table has no primary key"), "the rows cannot be shown")).toBe(
      "This table has no primary key.",
    );
    expect(loadMessage(answer(401, "Authentication required"), "the rows cannot be shown")).toBe(
      "Your session has expired. Sign in again to continue.",
    );
  });
});
