import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ExpertTool } from "../../api/tools";
import { docArticles } from "../docs/catalog";
import { headingPlace } from "../docs/places";
import ExpertToolsPage from "./ExpertToolsPage";
import { settled } from "../../test/settled";

const csrf = "expert-tools-csrf".padEnd(64, "0");
const launchURL = "https://pgadmin.example.com/__redgres/launch?ticket=launch-ticket-32chars!!!!!!!!";
const links = { pgadmin: "https://pgadmin.example.com", redisinsight: "https://redis.example.com" };
const password = "pgadmin-canary-password-32chars!!";
const master = "pgadmin-master-canary-32chars!!!!";

function answer(status: number, body: unknown) {
  return { ok: status >= 200 && status < 300, status, headers: new Headers(), json: async () => body };
}

function event(id: number, action: string, target: string, more: Record<string, unknown> = {}) {
  return {
    id,
    actor: "owner",
    action,
    target,
    outcome: "success",
    client_ip: `203.0.113.${id}`,
    request_id: `request-id-of-${id}-must-not-show`,
    created_at: "2026-08-30T11:00:00.000000000Z",
    ...more,
  };
}

/** Answers the audit log; `handler` takes the rest. */
function stubServer(events: unknown[] = [], handler?: (url: string, init?: RequestInit) => unknown) {
  const fetch = vi.fn(async (url: string, init?: RequestInit) => (url.startsWith("/api/v1/audit") ? answer(200, { events }) : handler?.(url, init)));
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

function stubPopup() {
  const popup = { closed: false, location: { replace: vi.fn() }, close: vi.fn() };
  return { popup, open: vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window) };
}

function show(tool: ExpertTool, props: Partial<Parameters<typeof ExpertToolsPage>[0]> = {}) {
  return render(<ExpertToolsPage tool={tool} csrf={csrf} toolLinks={links} expertTools={{ pgadmin_login: true }} {...props} />);
}

const auditCalls = (fetch: ReturnType<typeof stubServer>) => fetch.mock.calls.filter(([url]) => url.startsWith("/api/v1/audit"));
const button = (name: string) => screen.getByRole("button", { name });
const recent = () => within(screen.getByRole("region", { name: "Recent activity" }));

afterEach(() => {
  Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("the page of a tool", () => {
  it("opens the tool in the tab that came with the press, through a link that is never shown", async () => {
    const { popup, open } = stubPopup();
    const fetch = stubServer([event(9, "tools.launch", "pgadmin")], (url, init) => {
      expect(url).toBe("/api/v1/tools/pgadmin/launch");
      expect(init?.method).toBe("POST");
      expect(new Headers(init?.headers).get("X-CSRF-Token")).toBe(csrf);
      expect(init?.body ?? "").toBe("");
      return answer(200, { launch_url: launchURL });
    });
    show("pgadmin");
    fireEvent.click(button("Open pgAdmin"));
    expect(open).toHaveBeenCalledWith("about:blank", "_blank");
    // It waits and keeps the focus. A button that is turned off would lose it.
    expect(button("Open pgAdmin")).toHaveAttribute("aria-disabled", "true");
    expect(button("Open pgAdmin")).toBeEnabled();
    fireEvent.click(button("Open pgAdmin"));
    expect(open).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(popup.location.replace).toHaveBeenCalledWith(launchURL));
    expect(popup.close).not.toHaveBeenCalled();
    await waitFor(() => expect(button("Open pgAdmin")).not.toHaveAttribute("aria-disabled"));
    // Once at the start and once after it was opened.
    await waitFor(() => expect(auditCalls(fetch)).toHaveLength(2));
    expect(document.body.innerHTML).not.toContain("ticket=");
    expect(document.body.innerHTML).not.toContain("example.com");
  });

  it("asks for pop-ups when the browser blocks the tab", async () => {
    vi.spyOn(window, "open").mockReturnValue(null);
    stubServer([], () => answer(200, { launch_url: launchURL }));
    show("redisinsight");
    fireEvent.click(button("Open Redis Insight"));
    expect(await screen.findByRole("alert")).toHaveTextContent("Allow pop-ups for this site, then try Open again.");
  });

  it("reveals the login of pgAdmin with copy controls, and clears it on Done", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    stubServer([], (url, init) => {
      expect(url).toBe("/api/v1/tools/pgadmin/credentials/reveal");
      expect(init?.method).toBe("POST");
      expect(new Headers(init?.headers).get("X-CSRF-Token")).toBe(csrf);
      return answer(200, { email: "admin@redgres.com", password, master_password: master });
    });
    show("pgadmin");
    fireEvent.click(button("Reveal login"));
    expect(await screen.findByRole("alertdialog", { name: "pgAdmin login" })).toBeInTheDocument();
    for (const text of ["admin@redgres.com", password, master]) {
      expect(screen.getByText(text)).toBeInTheDocument();
    }
    fireEvent.click(button("Copy password"));
    fireEvent.click(button("Copy master password"));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith(password);
      expect(writeText).toHaveBeenCalledWith(master);
    });
    fireEvent.click(button("Done"));
    expect(document.body.textContent).not.toContain(password);
    expect(document.body.textContent).not.toContain(master);
    expect(button("Reveal login")).toHaveFocus();
  });

  it("drops the login with the page and stores nothing", async () => {
    const stored = vi.spyOn(Storage.prototype, "setItem");
    stubServer([], () => answer(200, { email: "admin@redgres.com", password }));
    const view = show("pgadmin");
    fireEvent.click(button("Reveal login"));
    expect(await screen.findByText(password)).toBeInTheDocument();
    view.unmount();
    expect(document.body.textContent).not.toContain(password);
    expect(stored).not.toHaveBeenCalled();
  });

  it("offers no login where there is none, and says so for pgAdmin", async () => {
    stubServer();
    const view = show("pgadmin", { expertTools: {} });
    expect(screen.queryByRole("button", { name: "Reveal login" })).not.toBeInTheDocument();
    expect(screen.getByText(/^Redgres has no login for pgAdmin on this server/)).toBeInTheDocument();
    view.unmount();
    show("redisinsight");
    expect(screen.queryByRole("button", { name: "Reveal login" })).not.toBeInTheDocument();
    expect(screen.queryByText(/has no login/)).not.toBeInTheDocument();
    await settled();
  });

  it.each([
    ["pgadmin", "pgAdmin"],
    ["redisinsight", "Redis Insight"],
  ] as const)("leads %s to Domain & Network while it has no address", async (tool, name) => {
    stubServer();
    const onNavigate = vi.fn();
    show(tool, { toolLinks: {}, onNavigate });
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent(name);
    const missing = within(screen.getByRole("region", { name: `${name} has no address yet` }));
    expect(missing.getByText(/Set up Domain & Network first/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: `Open ${name}` })).not.toBeInTheDocument();
    fireEvent.click(missing.getByRole("button", { name: "Set up Domain & Network" }));
    expect(onNavigate).toHaveBeenCalledWith("domain");
    await settled();
  });

  it.each([
    ["pgadmin", "127.0.0.1", "5432", "From Databases", "postgres"],
    ["redisinsight", "redgres-redis", "6379", "From ACL users", "redis"],
  ] as const)("says what to enter in %s the first time, and leads to the rest", async (tool, host, port, from, page) => {
    stubServer();
    const onNavigate = vi.fn();
    const onSelectArticle = vi.fn();
    show(tool, { onNavigate, onSelectArticle });
    expect(screen.getByText(host)).toBeInTheDocument();
    expect(screen.getByText(port)).toBeInTheDocument();
    fireEvent.click(button(from));
    expect(onNavigate).toHaveBeenCalledWith(page);
    fireEvent.click(button("See every step"));
    const [id, place] = onSelectArticle.mock.calls[0] ?? [];
    // A heading that is really there.
    expect(docArticles.find((article) => article.id === id)?.headings.map(headingPlace)).toContain(place);
    await settled();
  });

  it("lists the newest uses of this tool only, and from where", async () => {
    const fetch = stubServer([
      event(1, "owner.login", "admin"),
      event(2, "tools.pgadmin.reveal", "pgadmin"),
      event(3, "tools.launch", "redisinsight"),
      event(4, "postgres.database.create", "pgadmin"),
      ...Array.from({ length: 9 }, (_, index) => event(10 + index, "tools.launch", "pgadmin")),
    ]);
    const view = show("pgadmin");
    expect(await recent().findByText("Reveal pgAdmin login")).toBeInTheDocument();
    expect(recent().getAllByRole("listitem")).toHaveLength(6);
    expect(recent().getByText("203.0.113.2")).toBeInTheDocument();
    expect(recent().queryByText("203.0.113.3")).not.toBeInTheDocument();
    expect(recent().queryByText("203.0.113.4")).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain("must-not-show");
    expect(fetch.mock.calls[0]?.[0]).toBe("/api/v1/audit?limit=100");
    expect(new Headers(fetch.mock.calls[0]?.[1]?.headers).get("X-CSRF-Token")).toBeNull();
    view.unmount();
    show("redisinsight");
    expect(await recent().findByText("203.0.113.3")).toBeInTheDocument();
    expect(recent().getAllByRole("listitem")).toHaveLength(1);
  });

  it("claims no more than it read when there is nothing to list", async () => {
    stubServer([event(1, "owner.login", "admin")]);
    show("pgadmin");
    expect(await screen.findByText("pgAdmin was not opened recently.")).toBeInTheDocument();
  });

  it("says when the list cannot be read, and never calls that empty", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => answer(503, {})),
    );
    show("pgadmin");
    expect(await recent().findByRole("alert")).toHaveTextContent("Redgres did not answer, so it is not known who opened this tool.");
    expect(screen.queryByText(/not opened recently/)).not.toBeInTheDocument();
    expect(button("Open pgAdmin")).toBeEnabled();
  });

  it("reads the list again when the reader comes back, and never by the clock", async () => {
    vi.useFakeTimers();
    const fetch = stubServer();
    show("pgadmin");
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(auditCalls(fetch)).toHaveLength(1);
    const turn = (value: string) =>
      act(async () => {
        Object.defineProperty(document, "visibilityState", { configurable: true, value });
        document.dispatchEvent(new Event("visibilitychange"));
        await vi.advanceTimersByTimeAsync(10);
      });
    await turn("hidden");
    expect(auditCalls(fetch)).toHaveLength(1);
    await turn("visible");
    expect(auditCalls(fetch)).toHaveLength(2);
  });
});
