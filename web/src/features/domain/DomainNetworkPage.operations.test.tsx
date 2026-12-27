import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import DomainNetworkPage from "./DomainNetworkPage";

const csrf = "csrf".padEnd(64, "0");

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

const connected = {
  configured: true,
  zone: "example.com",
  hostname: "console.example.com",
  hostnames: { db: "db.example.com", rs: "rs.example.com" },
  access: "allow",
  dns_provider: "cloudflare",
  tls: { db: "pending", rs: "pending" },
  request_id: "r1",
};

const tlsRunning = {
  ...connected,
  activity: {
    operation: "tls",
    in_progress: true,
    steps: [{ id: "issue_tls", label: "Issuing certificates", state: "running" }],
  },
};

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("DomainNetworkPage long operations", () => {
  it("accepts 202 for TLS and blocks a second request while the server works", async () => {
    let started = false;
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/v1/domain/tls/issue" && init?.method === "POST") {
        started = true;
        return json(202, { ok: true, status: "in_progress", tls: { db: "pending", rs: "pending" } });
      }
      return json(200, started ? tlsRunning : connected);
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<DomainNetworkPage csrf={csrf} />);
    fireEvent.click(await screen.findByRole("button", { name: "Issue TLS certificates" }));
    expect(await screen.findByRole("heading", { name: "Getting the certificate" })).toBeInTheDocument();
    const issue = screen.getByRole("button", { name: "Issue TLS certificates" });
    await waitFor(() => expect(issue).toHaveAttribute("aria-disabled", "true"));
    const posts = () => fetchMock.mock.calls.filter((call) => call[1]?.method === "POST").length;
    fireEvent.click(issue);
    expect(posts()).toBe(1);
    expect(screen.queryByText(/could not be asked for/)).not.toBeInTheDocument();
  });

  it("lets a slow status answer finish instead of restarting it", async () => {
    vi.useFakeTimers();
    const signals: AbortSignal[] = [];
    let answer: (response: Response) => void = () => {};
    let calls = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) !== "/api/v1/domain") {
          return Promise.resolve(json(200, {}));
        }
        calls += 1;
        if (calls === 1) {
          return Promise.resolve(json(200, tlsRunning));
        }
        if (init?.signal) {
          signals.push(init.signal);
        }
        return new Promise<Response>((resolve) => {
          answer = resolve;
        });
      }),
    );
    await act(async () => {
      render(<DomainNetworkPage csrf={csrf} />);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(6_000);
    });
    expect(calls).toBe(2);
    expect(signals[0].aborted).toBe(false);
    await act(async () => {
      answer(json(200, { ...connected, tls: { db: "issued", rs: "issued" } }));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.queryByText("In progress")).not.toBeInTheDocument();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(6_000);
    });
    expect(calls).toBe(2);
  });

  it("gives up on a status answer that never arrives and asks again", async () => {
    vi.useFakeTimers();
    let calls = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn((_input: RequestInfo | URL, init?: RequestInit) => {
        calls += 1;
        if (calls === 1) {
          return Promise.resolve(json(200, tlsRunning));
        }
        return new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
        });
      }),
    );
    await act(async () => {
      render(<DomainNetworkPage csrf={csrf} />);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(18_000);
    });
    expect(calls).toBe(3);
  });
});

describe("DomainNetworkPage OAuth result", () => {
  it.each([
    ["oauth", /Cloudflare OAuth is connected/],
    ["none", /Cloudflare OAuth did not finish/],
  ])("believes the server, not the address: credential %s", async (credential, copy) => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => json(200, { ...connected, credential })),
    );
    render(<DomainNetworkPage csrf={csrf} oauthResult="connected" />);
    expect(await screen.findByText(copy)).toBeInTheDocument();
  });
});

describe("DomainNetworkPage focus", () => {
  it("keeps focus in the dialog when the request fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) =>
        init?.method === "DELETE"
          ? json(503, { error: { code: "dependency_unavailable", message: "Cloudflare is unavailable." } })
          : json(200, connected),
      ),
    );
    render(<DomainNetworkPage csrf={csrf} />);
    fireEvent.click(await screen.findByRole("button", { name: "Disconnect domain" }));
    const dialog = await screen.findByRole("dialog", { name: "Disconnect this domain?" });
    const field = within(dialog).getByLabelText("Confirm hostname");
    field.focus();
    fireEvent.change(field, { target: { value: "console.example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Disconnect" }));
    expect(await within(dialog).findByText("Cloudflare is unavailable.")).toBeInTheDocument();
    expect(field).toHaveFocus();
    fireEvent.keyDown(field, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

describe("DomainNetworkPage existing Cloudflare entries", () => {
  const shared = "An existing Access application also protects other hostnames; change it in Cloudflare first";

  function stubApply(replaceable = true) {
    const applied: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input) === "/api/v1/domain/apply") {
          const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
          applied.push(body);
          return body.replace_existing === true && replaceable
            ? json(200, { zone: "example.com", hostname: "console.example.com", tunnel_id: "tun-1" })
            : json(409, {
                error: {
                  code: "conflict",
                  message: body.replace_existing === true ? shared : "Existing Cloudflare resources use these hostnames",
                  fields: { "hostnames.console": "exists", "hostnames.db": "exists" },
                },
              });
        }
        return json(200, { configured: false, request_id: "r1" });
      }),
    );
    return applied;
  }

  async function apply() {
    render(<DomainNetworkPage csrf={csrf} />);
    fireEvent.change(await screen.findByLabelText("Zone"), { target: { value: "example.com" } });
    fireEvent.change(screen.getByLabelText("Origin IP"), { target: { value: "203.0.113.10" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply domain" }));
    return screen.findByRole("dialog", { name: "Replace existing Cloudflare entries?" });
  }

  it("asks before replacing entries it did not create, and replaces only after the typed hostname", async () => {
    const applied = stubApply();
    const dialog = await apply();
    expect(applied).toHaveLength(1);
    expect(applied[0]).not.toHaveProperty("replace_existing");
    const confirm = within(dialog).getByRole("button", { name: "Replace and apply" });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "console.example.com" } });
    fireEvent.click(confirm);
    expect(await screen.findByText(/is connected\. Continue with the next step/)).toBeInTheDocument();
    expect(applied).toHaveLength(2);
    expect(applied[1]).toMatchObject({ zone: "example.com", replace_existing: true });
  });

  it("explains why a replacement was refused instead of asking again", async () => {
    const applied = stubApply(false);
    const dialog = await apply();
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "console.example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Replace and apply" }));
    expect(await screen.findByText(`${shared}.`)).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(applied).toHaveLength(2);
  });

  it("changes nothing when the owner cancels", async () => {
    const applied = stubApply();
    const dialog = await apply();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(applied).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Apply domain" })).toBeEnabled();
  });
});
