import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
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
  hostnames: { console: "console.example.com", db: "db.example.com", rs: "rs.example.com" },
  access: "allow",
  credential: "api_token",
  dns_provider: "cloudflare",
  bootstrap_still_open: false,
  tls: { db: "issued", rs: "issued" },
};

const well = {
  checked_at: "2027-01-10T08:00:00Z",
  certificate: { state: "valid", service: "postgres", not_after: "2027-04-03T09:12:00Z" },
  token: { state: "works" },
  door: { state: "closed" },
};

/** The server behind the page. What it says can change while the test runs. */
function server(start: { status?: object; health?: object | null } = {}) {
  const now = {
    status: { ...connected, ...start.status } as object,
    health: start.health === undefined ? well : start.health,
    token: json(202, { ok: true, status: "in_progress" }),
    issue: () => json(202, { ok: true, status: "in_progress" }),
    records: {} as Record<string, string>,
    sent: [] as { url: string; body: Record<string, unknown> }[],
    looks: 0,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (init?.method && init.method !== "GET") {
        now.sent.push({ url, body: init.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : {} });
        return url.endsWith("/token") ? now.token : url.endsWith("/verify") ? json(200, { results: now.records }) : now.issue();
      }
      if (url === "/api/v1/domain/health") {
        now.looks += 1;
        return now.health === null ? json(503, { error: { code: "dependency_unavailable" } }) : json(200, now.health);
      }
      return json(200, now.status);
    }),
  );
  return now;
}

const status = () => screen.findByRole("region", { name: "Status" });

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("what is true now", () => {
  it("shows how long the certificate is good for, and no warning while all is well", async () => {
    server();
    render(<DomainNetworkPage csrf={csrf} />);
    const part = await status();
    expect(await within(part).findByText("Certificate valid until 3 April 2027")).toBeInTheDocument();
    expect(within(part).getByText("API token, accepted")).toBeInTheDocument();
    expect(within(part).getByText("Only allowed emails")).toBeInTheDocument();
    expect(part.textContent).toContain("Checked 10 Jan 2027, 08:00");
    expect(screen.queryByRole("button", { name: "Get it again" })).not.toBeInTheDocument();
  });

  it("says why the renewal failed, gets the certificate again and looks once more", async () => {
    const now = server({
      health: {
        ...well,
        certificate: {
          state: "ending",
          service: "postgres",
          not_after: "2027-01-24T09:12:00Z",
          problem: { what: "renewal", code: "dns", at: "2027-01-09T02:00:00Z" },
        },
      },
    });
    render(<DomainNetworkPage csrf={csrf} />);
    const again = await screen.findByRole("button", { name: "Get it again" });
    expect(screen.getByText("The certificate for db.example.com runs out on 24 January 2027.")).toBeInTheDocument();
    expect(screen.getByText(/did not find the DNS record/)).toBeInTheDocument();

    now.status = {
      ...connected,
      activity: { operation: "tls", in_progress: true, steps: [{ id: "issue_tls", state: "running" }] },
    };
    fireEvent.click(again);
    expect(await screen.findByRole("heading", { name: "Getting the certificate" })).toBeInTheDocument();
    expect(now.sent.map((request) => request.url)).toEqual(["/api/v1/domain/tls/issue"]);
    expect(again).toHaveAttribute("aria-disabled", "true");

    now.status = connected;
    now.health = well;
    expect(await screen.findByText("Certificate valid until 3 April 2027", undefined, { timeout: 4000 })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Get it again" })).not.toBeInTheDocument();
  });

  it.each(["renewal", "trial"])("waits with a %s as long as Let's Encrypt asks for", async (what) => {
    server({
      health: {
        ...well,
        certificate: {
          ...well.certificate,
          problem: { what, code: "rate_limited", at: "2027-01-09T02:00:00Z", retry_after: "2099-01-12T00:00:00Z" },
        },
      },
    });
    render(<DomainNetworkPage csrf={csrf} />);
    // The time stands in the sentence: on the button it does not fit on a phone.
    expect(await screen.findByRole("button", { name: "Get it again" })).toBeDisabled();
    expect(screen.getByText(/Try again after 12 January 2099, 00:00\sUTC\./)).toBeInTheDocument();
  });

  it("says why it was refused, also while the setup address is still open", async () => {
    const now = server({
      status: { bootstrap_still_open: true },
      health: {
        ...well,
        certificate: {
          state: "ending",
          service: "postgres",
          not_after: "2027-01-24T09:12:00Z",
          problem: { what: "renewal", code: "dns", at: "2027-01-09T02:00:00Z" },
        },
      },
    });
    now.issue = () => json(409, { error: { code: "conflict", message: "Another change to the domain is running" } });
    render(<DomainNetworkPage csrf={csrf} />);
    fireEvent.click(await screen.findByRole("button", { name: "Get it again" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Another change to the domain is running");
  });

  it("says it once while the step for the certificates is there", async () => {
    const now = server({ status: { tls: { db: "not_issued", rs: "not_issued" } }, health: { ...well, certificate: undefined } });
    now.issue = () => json(409, { error: { code: "conflict", message: "Another change to the domain is running" } });
    render(<DomainNetworkPage csrf={csrf} />);
    fireEvent.click(await screen.findByRole("button", { name: "Issue TLS certificates" }));
    expect(await screen.findAllByText("Another change to the domain is running")).toHaveLength(1);
  });

  it("does not call a certificate ready for Redis that ran out", async () => {
    const now = server({
      status: { tls: { db: "issued", rs: "certificate_prepared" } },
      health: { ...well, certificate: { state: "expired", service: "postgres", not_after: "2027-01-09T09:12:00Z" } },
    });
    render(<DomainNetworkPage csrf={csrf} />);
    const part = await status();
    expect(await within(part).findAllByText("Certificate ran out on 9 January 2027")).toHaveLength(2);
    expect(within(part).queryByText("Certificate ready, not in use yet")).not.toBeInTheDocument();

    // A newer one is on the server, and Redis would get that one.
    now.health = {
      ...well,
      certificate: { state: "expired", service: "postgres", not_after: "2027-01-09T09:12:00Z", renewed_until: "2027-04-03T09:12:00Z" },
    };
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await within(part).findByText("Certificate ready, not in use yet")).toBeInTheDocument();
  });

  it("does not say in the steps that only allowed people come in while everybody does", async () => {
    server({ status: { bootstrap_still_open: true }, health: { ...well, door: { state: "open" } } });
    render(<DomainNetworkPage csrf={csrf} />);
    const step = await screen.findByRole("region", { name: "Say who may sign in" });
    expect(await within(step).findByText("Everybody can reach the sign-in page")).toBeInTheDocument();
    expect(within(step).getByText("Now")).toBeInTheDocument();
    expect(screen.queryByText("Only allowed emails")).not.toBeInTheDocument();
  });

  it("says in sentences what the DNS servers know about records made by hand", async () => {
    const now = server({
      status: { dns_provider: "manual", access: undefined, credential: "none", tls: {}, origin_ip: "203.0.113.10" },
      health: { ...well, token: undefined, certificate: undefined, door: undefined },
    });
    now.records = { "db.example.com": "missing", "rs.example.com": "mismatch", "pg.example.com": "unknown", "ok.example.com": "ok" };
    render(<DomainNetworkPage csrf={csrf} />);
    fireEvent.click(await screen.findByRole("button", { name: "Verify public DNS" }));
    expect((await screen.findByText("db.example.com")).closest("li")).toHaveTextContent(
      "db.example.com has no record yet. Add it at your DNS provider, and check again in some minutes.",
    );
    expect(screen.getByText("rs.example.com").closest("li")).toHaveTextContent(
      "points somewhere else. Correct the record at your DNS provider so that it points to 203.0.113.10, and check again in some minutes.",
    );
    expect(screen.getByText("pg.example.com").closest("li")).toHaveTextContent("could not be checked. Try again in some minutes.");
    expect(screen.getByText("ok.example.com").closest("li")).toHaveTextContent("points to this server.");
    expect(screen.queryByText(/missing|mismatch|unknown/)).not.toBeInTheDocument();
  });

  it("says that everybody can reach the sign-in page, and where to look", async () => {
    server({ health: { ...well, door: { state: "open" } } });
    render(<DomainNetworkPage csrf={csrf} />);
    expect(await screen.findByText("Everybody can reach the sign-in page.")).toBeInTheDocument();
    expect(screen.queryByText("Only allowed emails")).not.toBeInTheDocument();
    const link = screen.getByRole("link", { name: "Open Access at Cloudflare" });
    expect(link).toHaveAttribute("href", expect.stringMatching(/^https:\/\/one\.dash\.cloudflare\.com\//));
    expect(link).toHaveAttribute("rel", "noreferrer");
  });

  it("claims nothing when the check did not work", async () => {
    const now = server({ health: null });
    render(<DomainNetworkPage csrf={csrf} />);
    expect(await screen.findByText(/could not be checked/)).toBeInTheDocument();
    expect(screen.getByText("Certificate in use")).toBeInTheDocument();
    expect(screen.getByText("API token, not checked")).toBeInTheDocument();
    expect(screen.getByText("Only allowed emails, not checked")).toBeInTheDocument();
    now.health = well;
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByText("Certificate valid until 3 April 2027")).toBeInTheDocument();
    expect(now.looks).toBe(2);
  });

  it("claims no check while the server is busy with something else", async () => {
    const now = server({
      status: { activity: { operation: "tls", in_progress: true, steps: [{ id: "issue_tls", state: "running" }] } },
    });
    render(<DomainNetworkPage csrf={csrf} />);
    await status();
    expect(screen.queryByText(/^Check/)).not.toBeInTheDocument();
    expect(now.looks).toBe(0);
  });

  it("does not ask before a domain is connected", async () => {
    const now = server({ status: { configured: false } });
    render(<DomainNetworkPage csrf={csrf} />);
    await screen.findByLabelText("API token");
    expect(now.looks).toBe(0);
  });
});

describe("replacing the token", () => {
  async function open(from = 0) {
    render(<DomainNetworkPage csrf={csrf} />);
    fireEvent.click((await screen.findAllByRole("button", { name: "Replace the token" }))[from]);
    return screen.findByRole("dialog", { name: "Replace the Cloudflare token" });
  }

  function fill(dialog: HTMLElement) {
    fireEvent.change(within(dialog).getByLabelText("New API token"), { target: { value: " canary-new-token " } });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "canary password" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Replace the token" }));
  }

  it("is always there, takes the password, and says how the trial went", async () => {
    const now = server();
    const dialog = await open();
    expect(within(dialog).getByRole("button", { name: "Replace the token" })).toBeDisabled();
    now.status = {
      ...connected,
      activity: { operation: "token", in_progress: true, steps: [{ id: "try_renewal", state: "running" }] },
    };
    fill(dialog);
    expect(await screen.findByText(/Redgres now tries a renewal with it/)).toBeInTheDocument();
    expect(now.sent).toEqual([
      { url: "/api/v1/domain/token", body: { token: "canary-new-token", owner_password: "canary password" } },
    ]);
    expect(document.body.textContent).not.toContain("canary");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(await screen.findByText("Trying a renewal with the new token")).toBeInTheDocument();

    now.status = {
      ...connected,
      activity: { operation: "token", in_progress: false, steps: [{ id: "try_renewal", state: "done" }] },
    };
    expect(await screen.findByText(/A trial renewal of the certificate went well/, undefined, { timeout: 4000 })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Replace the token" })).toBeInTheDocument();
  });

  it("keeps the dialog when Cloudflare refuses the new one, and asks for the password again", async () => {
    const now = server({ health: { ...well, token: { state: "refused" } } });
    now.token = json(400, {
      error: { code: "validation_error", message: "Cloudflare does not accept this token", fields: { token: "refused" } },
    });
    const dialog = await open();
    fill(dialog);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Cloudflare does not accept this token");
    const field = within(dialog).getByLabelText("New API token");
    expect(field).toHaveFocus();
    expect(field).toHaveAttribute("aria-invalid", "true");
    expect(within(dialog).getByLabelText("Your Redgres password")).toHaveValue("");
  });

  it("says that the password was wrong beside the button", async () => {
    const now = server();
    now.token = json(403, { error: { code: "reauth_required", message: "Owner password is incorrect" } });
    const dialog = await open();
    fill(dialog);
    expect(await within(dialog).findByText("Your Redgres password is incorrect.")).toBeInTheDocument();
    await waitFor(() => expect(within(dialog).getByLabelText("Your Redgres password")).toHaveFocus());
    expect(within(dialog).getByLabelText("New API token")).toHaveValue(" canary-new-token ");
  });

  it("asks for a new token when the old one is refused", async () => {
    server({ health: { ...well, token: { state: "refused" } } });
    render(<DomainNetworkPage csrf={csrf} />);
    expect(await screen.findByText(/Cloudflare does not take the token any more/)).toBeInTheDocument();
    expect(screen.getByText("API token, not accepted")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Replace the token" })).toHaveLength(2);
  });

  it("is not there for a domain that was set up by hand", async () => {
    server({ status: { dns_provider: "manual", credential: "none", tls: {} }, health: { ...well, token: undefined, certificate: undefined } });
    render(<DomainNetworkPage csrf={csrf} />);
    await status();
    await screen.findByText(/Checked/);
    expect(screen.queryByRole("button", { name: "Replace the token" })).not.toBeInTheDocument();
  });
});
