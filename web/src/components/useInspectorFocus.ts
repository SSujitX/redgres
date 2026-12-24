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
      // From the top of the page, or right below the top bar when only its first line would show there. Anywhere
      // else the bar would cut through what stands above.
      const top = (inspector?.getBoundingClientRect().top ?? 0) + window.scrollY;
      if (top <= window.innerHeight / 2) {
        window.scrollTo(0, 0);
      } else {
        inspector?.scrollIntoView?.({ block: "start" });
      }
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
