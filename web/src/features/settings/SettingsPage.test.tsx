import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import SettingsPage from "./SettingsPage";

const answers: Record<string, unknown> = {
  "/api/v1/postgres/access": {
    access: {
      available: true, open: false, applying: false, failed: "", address: "", suggested_address: "203.0.113.7", sources: [],
      direct_port: "5432", pooled_port: "6432", certificate: "self_signed", your_address: "198.51.100.4",
    },
  },
  "/api/v1/settings/changes": {
    switches: ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop", "redis_key_edit", "redis_key_delete"].map(
      (name) => ({ name, allowed: false, set_by: "console" }),
    ),
  },
  "/api/v1/storage": {
    disk: null,
    logs: { limit_mb: 1024, choices_mb: [512, 1024], used: null },
    audit: { keep_days: 365, choices_days: [90, 365], max_events: 100000, events: 0, oldest_at: null },
  },
};

function stubServer(away: string[]) {
  const asked: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    asked.push(url);
    if (away.includes(url)) {
      throw new TypeError("Failed to fetch");
    }
    return Response.json(answers[url]);
  }));
  return asked;
}

function open() {
  render(<SettingsPage csrf="c" onNavigate={() => {}} onSelectArticle={() => {}} onChangePassword={() => {}} />);
}

afterEach(() => vi.unstubAllGlobals());

it("says once that the server does not answer, and one button asks for everything that is missing", async () => {
  const away = Object.keys(answers);
  const asked = stubServer(away);
  open();
  await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(1));
  expect(screen.getByRole("alert")).toHaveTextContent(/^The settings could not be loaded\.$/);
  expect(screen.getAllByRole("button", { name: "Try again" })).toHaveLength(1);
  // Every part says what is missing in it, and nothing looks as if it were turned off.
  for (const name of ["PostgreSQL", "Redis", "Logs and records"]) {
    expect(within(screen.getByRole("region", { name })).getAllByText(/not loaded\.$/).length).toBeGreaterThan(0);
  }
  expect(screen.queryByRole("switch")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Change password" })).toBeEnabled();

  away.length = 0;
  asked.length = 0;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.getByRole("heading", { name: "Settings", level: 1 })).toHaveFocus();
  expect(await screen.findAllByRole("switch")).toHaveLength(6);
  expect(await screen.findAllByRole("combobox")).toHaveLength(2);
  expect(asked.filter((url) => url === "/api/v1/settings/changes")).toHaveLength(1);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("keeps what was loaded, and names the rest as missing", async () => {
  stubServer(["/api/v1/settings/changes"]);
  open();
  expect(await screen.findByRole("alert")).toHaveTextContent(/^Some settings could not be loaded\.$/);
  expect(await screen.findByRole("button", { name: "Open access" })).toBeEnabled();
  expect(await screen.findAllByRole("combobox")).toHaveLength(2);
  expect(screen.getAllByText("The switches are not loaded.")).toHaveLength(2);
});
