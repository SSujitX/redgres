import { useEffect, type RefObject } from "react";

/** What runs, and how it ended: the parts of the page that come and go by themselves. */
const panels = ".care-run";

/**
 * Keeps the focus where it was when what has it goes away: the button of a backup that ends, or a link that is not
 * needed any more. It goes to the panel that stands in its place, or else to the page.
 */
export function useKeptFocus(ref: RefObject<HTMLElement | null>) {
  useEffect(() => {
    const page = ref.current;
    if (!page) {
      return;
    }
    let last: { element: Element; place: number } | null = null;

    function onFocus({ target }: FocusEvent) {
      const element = target as Element;
      // A dialog gives the focus back itself.
      if (page && !element.closest('[role="dialog"]')) {
        const panel = element.closest(panels);
        last = { element, place: panel ? [...page.querySelectorAll(panels)].indexOf(panel) : -1 };
      }
    }

    const observer = new MutationObserver(() => {
      if (last === null || last.element.isConnected || document.activeElement !== document.body) {
        return;
      }
      const next = page.querySelectorAll<HTMLElement>(panels)[last.place] ?? page;
      last = null;
      next.tabIndex = -1;
      next.focus({ preventScroll: true });
    });

    page.addEventListener("focusin", onFocus);
    observer.observe(page, { childList: true, subtree: true });
    return () => {
      page.removeEventListener("focusin", onFocus);
      observer.disconnect();
    };
  }, [ref]);
}
