import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, it, vi } from "vitest";
import type { HealthView } from "../../components/shell/HealthReader";
import SystemPage from "./SystemPage";

const noHealth = "Redgres did not answer, so it is not known what is running.";
const waiting: HealthView = { components: null, error: "", loading: true, answers: 0, state: "loading" };
const failed: HealthView = { components: null, error: noHealth, loading: false, answers: 1, state: "unavailable" };
const fine: HealthView = {
  components: [
    { id: "redgres_state", state: "ok" },
    { id: "postgres_direct", state: "ok" },
  ],
  error: "",
  loading: false,
  answers: 2,
  state: "healthy",
};

let set: (view: HealthView) => void = () => {};
const onRead = vi.fn();

function Page() {
  const [health, setHealth] = useState(waiting);
  set = setHealth;
  return <SystemPage health={health} onRead={onRead} />;
}

afterEach(() => {
  vi.unstubAllGlobals();
  onRead.mockClear();
});

function stubServer() {
  const server = { away: true, asked: [] as string[] };
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    server.asked.push(url);
    if (server.away) {
      throw new TypeError("Failed to fetch");
    }
    return url.includes("backup")
      ? Response.json({ configured: false })
      : Response.json({
          disk: { total_bytes: 100, free_bytes: 50 },
          logs: { limit_mb: 1024, choices_mb: [1024], used: null },
          audit: { keep_days: 365, choices_days: [365], max_events: 1, events: 0, oldest_at: null },
        });
  }));
  return server;
}

it("says once that nothing loaded, and one button asks for all of it", async () => {
  const server = stubServer();
  render(<Page />);
  act(() => set(failed));
  expect(await screen.findByText("The backups are not loaded.")).toBeInTheDocument();
  expect(await screen.findByText("The space on the disk is not loaded.")).toBeInTheDocument();
  expect(screen.getAllByRole("alert").map((alert) => alert.textContent)).toEqual([noHealth]);

  server.away = false;
  server.asked.length = 0;
  onRead.mockClear();
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(onRead).toHaveBeenCalledTimes(1);
  expect(server.asked).toHaveLength(2);
  act(() => set(fine));
  expect(screen.getByRole("heading", { name: "Health and backups" })).toHaveFocus();
  expect(await screen.findByText(/Backups are not set up/)).toBeInTheDocument();
  expect(await screen.findByText(/free of/)).toBeInTheDocument();
  expect(screen.queryByText(/not loaded/)).not.toBeInTheDocument();
});

it("lets a part speak for itself when only that part did not load", async () => {
  stubServer();
  render(<Page />);
  act(() => set({ ...fine, answers: 1 }));
  expect(await screen.findAllByRole("button", { name: "Try again" })).toHaveLength(2);
  expect(screen.getAllByRole("alert").map((alert) => alert.textContent)).toEqual([
    "Redgres did not answer, so it is not known whether the backups work.",
    "Redgres did not answer, so the sizes on the disk cannot be shown.",
  ]);
});
