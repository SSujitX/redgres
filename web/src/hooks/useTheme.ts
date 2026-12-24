import { useCallback, useEffect, useState } from "react";

export type Theme = "light" | "dark";

const STORAGE_KEY = "redgres-theme";
const THEME_COLOR_LIGHT = "#f7f8fa";
const THEME_COLOR_DARK = "#0f1215";

function systemTheme(): Theme {
  if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
    return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  return "light";
}

function readStoredTheme(): Theme | null {
  try {
    const value = window.localStorage.getItem(STORAGE_KEY);
    return value === "light" || value === "dark" ? value : null;
  } catch {
    return null;
  }
}

export function initialTheme(): Theme {
  return readStoredTheme() ?? systemTheme();
}

export function applyTheme(theme: Theme): void {
  const root = document.documentElement;
  const switching = root.dataset.theme !== undefined && root.dataset.theme !== theme;
  if (switching) {
    root.dataset.themeSwitching = "";
  }
  root.dataset.theme = theme;
  root.style.colorScheme = theme;
  if (switching) {
    // The new colours are settled while transitions are off, so the whole page changes in one frame.
    void root.offsetHeight;
    delete root.dataset.themeSwitching;
  }
  const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (meta) {
    meta.content = theme === "dark" ? THEME_COLOR_DARK : THEME_COLOR_LIGHT;
  }
}

export function useTheme() {
  const [theme, setTheme] = useState<Theme>(initialTheme);
  const [chosen, setChosen] = useState(() => readStoredTheme() !== null);

  useEffect(() => applyTheme(theme), [theme]);

  // Until the owner chooses, the page changes along with the system.
  useEffect(() => {
    if (chosen || typeof window.matchMedia !== "function") {
      return;
    }
    const dark = window.matchMedia("(prefers-color-scheme: dark)");
    const follow = () => setTheme(systemTheme());
    dark.addEventListener("change", follow);
    return () => dark.removeEventListener("change", follow);
  }, [chosen]);

  const toggle = useCallback(() => {
    const next = theme === "dark" ? "light" : "dark";
    setTheme(next);
    setChosen(true);
    try {
      window.localStorage.setItem(STORAGE_KEY, next);
    } catch {
      // Storage may be unavailable; the theme still applies for this session.
    }
  }, [theme]);

  return { theme, toggle };
}
