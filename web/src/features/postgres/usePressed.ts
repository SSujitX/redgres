import { useCallback, useEffect, useLayoutEffect, useRef } from "react";

type Pressed = { button: HTMLElement; extension: string; database: string };

/** The button that took the place of another in its row: in the line of the database, or else in the head. */
function inItsPlace({ extension, database }: Pressed): HTMLElement | null {
  const row = Array.from(document.querySelectorAll<HTMLElement>("[data-extension]")).find((one) => one.dataset.extension === extension);
  const line = Array.from(row?.querySelectorAll<HTMLElement>("[data-database]") ?? []).find((one) => one.dataset.database === database);
  return line?.querySelector<HTMLElement>(".text-button") ?? row?.querySelector<HTMLElement>(".ext-act") ?? null;
}

/**
 * Gives the focus back to the button that started something, without moving the page: what happens now is told
 * beside it. When the row changes and that button goes away, the one in its place gets the focus.
 */
export function usePressed(): (button: HTMLElement | null) => void {
  const pressed = useRef<Pressed | null>(null);
  const due = useRef(false);

  // After the dialog has closed, which puts the focus on the page.
  useEffect(() => {
    if (due.current) {
      due.current = false;
      pressed.current?.button.focus({ preventScroll: true });
    }
  });

  useLayoutEffect(() => {
    const was = pressed.current;
    if (was === null || due.current || was.button.isConnected) {
      return;
    }
    if (document.activeElement !== document.body) {
      // The reader has gone on.
      pressed.current = null;
      return;
    }
    const button = inItsPlace(was);
    if (button) {
      pressed.current = { ...was, button };
      button.focus({ preventScroll: true });
    }
  });

  return useCallback((button) => {
    pressed.current = button && {
      button,
      extension: button.closest<HTMLElement>("[data-extension]")?.dataset.extension ?? "",
      database: button.closest<HTMLElement>("[data-database]")?.dataset.database ?? "",
    };
    due.current = button !== null;
  }, []);
}
