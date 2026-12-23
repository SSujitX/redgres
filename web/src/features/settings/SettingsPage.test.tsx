import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SettingsPart } from "../../nav";
import SettingsPage from "./SettingsPage";

const answers: Record<string, () => unknown> = {
  "/api/v1/postgres/access": () => ({ access: { available: true, open: false, applying: false, failed: "", sources: [], direct_port: "5432" } }),
  "/api/v1/settings/changes": () => ({
    switches: [
      "postgres_row_edit",
      "postgres_row_delete",
      "postgres_truncate",
      "postgres_drop",
      "redis_key_edit",
      "redis_key_delete",
    ].map((name) => ({ name, allowed: false, set_by: "console" })),
  }),
  "/api/v1/storage": () => ({
    disk: null,
    logs: { limit_mb: 1024, choices_mb: [512, 1024], used: null },
    audit: { keep_days: 90, choices_days: [30, 90], max_events: 100000, events: 0, oldest_at: null },
  }),
};

/** A server without an answer for the paths in `broken`. */
function stubServer(broken: string[] = []) {
  const asked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      asked.push(path);
      return broken.includes(path) ? new Response("", { status: 503 }) : Response.json(answers[path]!());
    }),
  );
  return asked;
}

const scrollIntoView = vi.fn();
const onChangePassword = vi.fn();

function page(part: SettingsPart | null = null, focusNonce = 0) {
  return (
    <SettingsPage
      csrf="c"
      part={part}
      focusNonce={focusNonce}
      onNavigate={() => {}}
      onSelectArticle={() => {}}
      onChangePassword={onChangePassword}
    />
  );
}

const partOf = (name: string) => within(screen.getByRole("region", { name }));
const everything = async () => {
  await screen.findByRole("button", { name: "Open access" });
  await screen.findByRole("combobox", { name: "Server logs" });
  await waitFor(() => expect(screen.getByRole("switch", { name: "Change rows" })).toBeEnabled());
};

beforeEach(() => {
  Element.prototype.scrollIntoView = scrollIntoView;
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  Reflect.deleteProperty(Element.prototype, "scrollIntoView");
});

describe("Settings", () => {
  it("has four parts, and asks the server for each kind of setting once", async () => {
    const asked = stubServer();
    render(page());
    await everything();
    expect(screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent)).toEqual([
      "PostgreSQL",
      "Redis",
      "Logs and records",
      "Your password",
    ]);
    const switches = (name: string) => partOf(name).getAllByRole("switch").map((found) => found.id || found.getAttribute("aria-labelledby"));
    expect(switches("PostgreSQL")).toHaveLength(4);
    expect(switches("Redis")).toHaveLength(2);
    expect(partOf("Logs and records").getAllByRole("combobox")).toHaveLength(2);
    expect([...asked].sort()).toEqual(Object.keys(answers).sort());
    expect(document.body).toHaveFocus();
    expect(scrollIntoView).not.toHaveBeenCalled();
  });

  it("opens the dialog for a new password", async () => {
    stubServer();
    render(page());
    const change = partOf("Your password").getByRole("button", { name: "Change password" });
    expect(change).toHaveAccessibleDescription(/terminal.*sign in again.*API keys stop working/);
    fireEvent.click(change);
    expect(onChangePassword).toHaveBeenCalledOnce();
    await everything();
  });

  it("starts at the part another page led to, and goes there again when asked again", async () => {
    stubServer();
    const view = render(page("records", 1));
    const heading = screen.getByRole("heading", { name: "Logs and records" });
    expect(heading).toHaveFocus();
    expect(scrollIntoView.mock.contexts[0]).toBe(heading);
    // No smooth movement, so there is none to turn off for those who do not want it.
    expect(scrollIntoView).toHaveBeenCalledWith({ block: "start" });
    await everything();
    screen.getByRole("switch", { name: "Change rows" }).focus();
    view.rerender(page("records", 2));
    expect(heading).toHaveFocus();
    view.rerender(page("redis", 3));
    expect(screen.getByRole("heading", { name: "Redis" })).toHaveFocus();
    expect(scrollIntoView.mock.contexts.at(-1)).toBe(screen.getByRole("heading", { name: "Redis" }));
  });

  it("keeps the part in place while others load, but not after the owner has scrolled", async () => {
    stubServer();
    vi.stubGlobal("scrollY", 300);
    const view = render(page("records", 1));
    const first = scrollIntoView.mock.calls.length;
    await everything();
    expect(scrollIntoView.mock.calls.length).toBeGreaterThan(first);
    view.unmount();

    render(page("records", 1));
    const before = scrollIntoView.mock.calls.length;
    vi.stubGlobal("scrollY", 900);
    await everything();
    expect(scrollIntoView.mock.calls.length).toBe(before);
  });

  it.each([
    ["/api/v1/settings/changes", ["PostgreSQL", "Redis"], "The switches could not be loaded."],
    ["/api/v1/storage", ["Logs and records"], "These sizes could not be loaded."],
  ])("says in the part itself that %s failed, and leaves the others usable", async (path, parts, text) => {
    stubServer([path]);
    render(page());
    await screen.findByRole("button", { name: "Open access" });
    await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(parts.length));
    for (const name of parts) {
      expect(partOf(name).getByRole("alert")).toHaveTextContent(text);
    }
    expect(screen.queryAllByRole("switch").length).toBe(path.endsWith("changes") ? 0 : 6);
    expect(screen.queryAllByRole("combobox").length).toBe(path.endsWith("storage") ? 0 : 2);
    expect(screen.getByRole("button", { name: "Change password" })).toBeEnabled();
  });

  it("keeps its switches and limits while nobody knows who may connect", async () => {
    vi.useFakeTimers();
    try {
      stubServer(["/api/v1/postgres/access"]);
      render(page());
      await act(() => vi.advanceTimersByTimeAsync(12_000));
      expect(partOf("PostgreSQL").getByRole("alert")).toHaveTextContent("could not find out whether other computers may connect");
      expect(screen.getAllByRole("switch")).toHaveLength(6);
      expect(screen.getAllByRole("combobox")).toHaveLength(2);
    } finally {
      vi.useRealTimers();
    }
  });
});
