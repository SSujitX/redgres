import { useEffect, type RefObject } from "react";

const FOCUSABLE =
  'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

function focusableIn(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (node) => !node.hasAttribute("disabled") && node.tabIndex !== -1,
  );
}

/**
 * Focuses the control the reader came from. A container stands for its first
 * control, and a control that is disabled by now for the region around it.
 */
export function returnFocus(target: HTMLElement | null | undefined) {
  if (!target?.isConnected) {
    return;
  }
  const control = target.matches("button, input, [tabindex]") ? target : focusableIn(target)[0];
  control?.focus();
  if (document.activeElement !== control) {
    target.closest<HTMLElement>('[tabindex="-1"]')?.focus({ preventScroll: true });
  }
}

export function useFocusTrap(
  containerRef: RefObject<HTMLElement | null>,
  active: boolean,
  restoreFocusRef?: RefObject<HTMLElement | null>,
) {
  useEffect(() => {
    if (!active) {
      return;
    }
    const root = containerRef.current;
    if (!root) {
      return;
    }

    // A menu opens where the reader already is; anything else opens at its first control.
    const start = root.querySelector<HTMLElement>('[aria-current="page"]') ?? focusableIn(root)[0];
    start?.focus();

    function onKeyDown(event: KeyboardEvent) {
      if (event.key !== "Tab" || !root || !ownsKey(root, event)) {
        return;
      }
      const items = focusableIn(root);
      if (items.length === 0) {
        event.preventDefault();
        return;
      }
      const firstItem = items[0];
      const lastItem = items[items.length - 1];
      const outside = !root.contains(document.activeElement);
      if (event.shiftKey && (outside || document.activeElement === firstItem)) {
        event.preventDefault();
        lastItem.focus();
        return;
      }
      if (!event.shiftKey && (outside || document.activeElement === lastItem)) {
        event.preventDefault();
        firstItem.focus();
      }
    }

    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      returnFocus(restoreFocusRef?.current);
    };
  }, [active, containerRef, restoreFocusRef]);
}

/** Pressing on plain text moves focus to <body>, and the keys still belong to what is open. */
export function ownsKey(root: HTMLElement, event: KeyboardEvent): boolean {
  return event.target === document.body || (event.target instanceof Node && root.contains(event.target));
}
