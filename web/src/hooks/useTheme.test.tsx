import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useTheme } from "./useTheme";

const stored = new Map<string, string>();
const system = { matches: false, listeners: new Set<() => void>() };

beforeEach(() => {
  system.matches = false;
  system.listeners.clear();
  stored.clear();
  vi.stubGlobal("localStorage", {
    getItem: (name: string) => stored.get(name) ?? null,
    setItem: (name: string, value: string) => stored.set(name, value),
  });
  vi.stubGlobal("matchMedia", () => ({
    get matches() {
      return system.matches;
    },
    addEventListener: (_: string, listener: () => void) => system.listeners.add(listener),
    removeEventListener: (_: string, listener: () => void) => system.listeners.delete(listener),
  }));
});
afterEach(() => vi.unstubAllGlobals());

function systemTurns(dark: boolean) {
  system.matches = dark;
  act(() => system.listeners.forEach((listener) => listener()));
}

it("follows the system and stores nothing until the owner chooses", () => {
  const { result } = renderHook(useTheme);
  expect(result.current.theme).toBe("light");
  systemTurns(true);
  expect(result.current.theme).toBe("dark");
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(stored.size).toBe(0);

  act(() => result.current.toggle());
  expect(result.current.theme).toBe("light");
  expect(stored.get("redgres-theme")).toBe("light");
  systemTurns(false);
  systemTurns(true);
  expect(result.current.theme).toBe("light");
});

it("keeps what was chosen before", () => {
  stored.set("redgres-theme", "dark");
  const { result } = renderHook(useTheme);
  expect(result.current.theme).toBe("dark");
  systemTurns(false);
  expect(result.current.theme).toBe("dark");
});
