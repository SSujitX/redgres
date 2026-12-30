import { useEffect, useLayoutEffect, type RefObject } from "react";

const FOCUSABLE =
  'button:not([disabled]), [href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [tabindex]:not([tabindex="-1"])';
const CONTROL = "button, [href], input, select, textarea, summary, [tabindex]";

/** A group of radio buttons is one stop for Tab: the chosen one, where there is one. */
function isPassedOver(node: HTMLElement, root: HTMLElement): boolean {
  return (
    node instanceof HTMLInputElement &&
    node.type === "radio" &&
    !node.checked &&
    Array.from(root.querySelectorAll<HTMLInputElement>('input[type="radio"]')).some((one) => one.checked && one.name === node.name)
  );
}

/** Some buttons keep their place while they are not there: the browser gives such a one no focus. */
function isSeen(node: HTMLElement): boolean {
  return node.checkVisibility?.({ visibilityProperty: true }) ?? true;
}

function focusableIn(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (node) => !node.hasAttribute("disabled") && node.tabIndex !== -1 && isSeen(node) && !isPassedOver(node, root),
  );
}

/** The region around a control, which can take focus when the control is gone. */
function regionOf(node: Element | null | undefined): HTMLElement | null {
  return node?.parentElement?.closest<HTMLElement>('[tabindex="-1"]:not([data-cell])') ?? null;
}

/**
 * Focuses the control the reader came from. A container stands for its first
 * control, and a control that is disabled by now for the region around it.
 */
export function returnFocus(target: HTMLElement | null | undefined) {
  if (!target?.isConnected) {
    return;
  }
  const control = target.matches(CONTROL) ? target : focusableIn(target)[0];
  control?.focus();
  if (document.activeElement !== control) {
    regionOf(target)?.focus({ preventScroll: true });
  } else {
    // Safari goes there a moment later, and not at all when the page changes in that moment.
    control?.scrollIntoView?.({ block: "nearest" });
  }
}

/** Whether a control shows while the dialog still stands at its top. The bar with the actions covers the end of it, and always shows. */
function inFirstView(root: HTMLElement, control: HTMLElement): boolean {
  const covered = control.closest(".form-actions") ? 0 : parseFloat(getComputedStyle(root).scrollPaddingBottom) || 0;
  return control.getBoundingClientRect().bottom <= root.getBoundingClientRect().bottom - covered;
}

/** What was pressed last with a mouse or a finger. */
let pressed: Element | null = null;

document.addEventListener(
  "pointerdown",
  ({ target }) => {
    pressed = target instanceof Element ? target.closest(CONTROL) : null;
  },
  true,
);

/**
 * What has the focus. Safari gives none to a button that is pressed with a mouse or a finger: there it goes to what lies
 * around the button, or to nothing. The reader came from that button all the same.
 */
function whereTheReaderIs(): HTMLElement | null {
  const focused = document.activeElement;
  const at = pressed?.isConnected && focused?.contains(pressed) ? pressed : focused;
  return at instanceof HTMLElement && at !== document.body ? at : null;
}

/** What holds focus, in the order it was opened. Only the last one answers. */
const holders: HTMLElement[] = [];

/** True for what was opened last. The keys are meant for it, wherever focus is. */
export function ownsKeys(root: HTMLElement): boolean {
  return holders[holders.length - 1] === root;
}

/** True while something other than `root` is open. */
export function openBeside(root: HTMLElement | null): boolean {
  return holders.some((holder) => holder !== root);
}

/**
 * Keeps focus inside what is open, and gives it back afterwards: to
 * `restoreFocusRef`, or without one to what had it before.
 */
export function useFocusTrap(containerRef: RefObject<HTMLElement | null>, active: boolean, restoreFocusRef?: RefObject<HTMLElement | null>) {
  // With the drawing and not after it: a key that comes in between is lost otherwise.
  useLayoutEffect(() => {
    const root = containerRef.current;
    if (!active || !root) {
      return;
    }
    holders.push(root);
    return () => {
      holders.splice(holders.lastIndexOf(root), 1);
    };
  }, [active, containerRef]);

  useEffect(() => {
    if (!active) {
      return;
    }
    const root = containerRef.current;
    if (!root) {
      return;
    }
    const before = whereTheReaderIs();
    const region = regionOf(restoreFocusRef?.current ?? before);

    // A menu opens where the reader already is; anything else at the control it is there for, or at its
    // first one. The top of the dialog stays in view, so in a low window these wait for their turn, and
    // the dialog itself has the focus until then.
    const wanted = root.querySelector<HTMLElement>("[data-autofocus]");
    const current = root.querySelector<HTMLElement>("[aria-current]");
    const start = [wanted, current, focusableIn(root)[0]].find((control) => control && (control === current || inFirstView(root, control)));
    (start ?? root).focus({ preventScroll: start === wanted });

    function onKeyDown(event: KeyboardEvent) {
      if (event.key !== "Tab" || !root || !ownsKeys(root)) {
        return;
      }
      const items = focusableIn(root);
      if (items.length === 0) {
        event.preventDefault();
        return;
      }
      const at = document.activeElement;
      const outside = !root.contains(at);
      const first = items[0];
      const last = items[items.length - 1];
      if (event.shiftKey && (outside || at === first || at === root)) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && (outside || at === last)) {
        event.preventDefault();
        first.focus();
      }
    }

    // Tab can also come from the bars of the browser, and then arrives behind the dialog.
    // What an extension adds next to the app is left alone.
    let app: HTMLElement = root;
    while (app.parentElement && app.parentElement !== document.body) {
      app = app.parentElement;
    }
    function onFocusIn(event: FocusEvent) {
      if (root && ownsKeys(root) && event.target instanceof Node && !root.contains(event.target) && app.contains(event.target)) {
        (focusableIn(root)[0] ?? root).focus();
      }
    }

    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("focusin", onFocusIn);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("focusin", onFocusIn);
      // eslint-disable-next-line react-hooks/exhaustive-deps -- what is there afterwards
      const target = restoreFocusRef ? restoreFocusRef.current : before;
      if (target?.isConnected) {
        returnFocus(target);
      } else if (document.activeElement === document.body) {
        region?.focus({ preventScroll: true });
      }
    };
  }, [active, containerRef, restoreFocusRef]);
}
