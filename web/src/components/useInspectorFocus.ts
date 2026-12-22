import { useEffect, useRef, type RefObject } from "react";

/**
 * Moves focus with the reader: into the details when a row is chosen, and back
 * to that row when the details close. Returns the function that marks the row
 * to return to.
 */
export function useInspectorFocus(
  selected: string | null,
  paneRef: RefObject<HTMLElement | null>,
  inspectorRef: RefObject<HTMLElement | null>,
) {
  const returnTo = useRef<string | null>(null);

  useEffect(() => {
    if (selected) {
      const inspector = inspectorRef.current;
      inspector?.focus({ preventScroll: true });
      // Under the top bar, or so far down that only its first line shows.
      const top = inspector?.getBoundingClientRect().top ?? 0;
      if (top < 64 || top > window.innerHeight / 2) {
        inspector?.scrollIntoView?.({ block: "start" });
      }
      revealSelectedRow(paneRef.current);
      return;
    }
    if (returnTo.current !== null) {
      const name = returnTo.current;
      returnTo.current = null;
      const rows = paneRef.current?.querySelectorAll<HTMLButtonElement>("button[data-row]") ?? [];
      const row = Array.from(rows).find((item) => item.dataset.row === name);
      (row ?? paneRef.current)?.focus();
    }
  }, [selected, paneRef, inspectorRef]);

  /** An unknown name returns to the list itself. */
  return (name: string | null) => {
    returnTo.current = name;
  };
}

/** Keeps the chosen row in view when the list becomes a narrow pane with its own scroll. */
function revealSelectedRow(pane: HTMLElement | null) {
  const row = pane?.querySelector<HTMLElement>('[aria-current="true"]');
  if (!pane || !row) {
    return;
  }
  const paneBox = pane.getBoundingClientRect();
  const rowBox = row.getBoundingClientRect();
  if (rowBox.top < paneBox.top || rowBox.bottom > paneBox.bottom) {
    pane.scrollTop += rowBox.top - paneBox.top - (paneBox.height - rowBox.height) / 2;
  }
}
