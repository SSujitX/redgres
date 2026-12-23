import { useEffect, useLayoutEffect, useRef, type RefObject } from "react";

/** Brings a heading under the top bar and gives it the focus. Its `scroll-margin-top` keeps it clear of the bar. */
export function showPart(heading: HTMLElement | null | undefined) {
  heading?.focus({ preventScroll: true });
  heading?.scrollIntoView?.({ block: "start" });
}

/**
 * Shows the part of a page that another page led to, by the id of its heading. A part that is
 * not there yet gets the focus when it comes, and until then the title of the page has it.
 * What loads above the part later must not push it away, unless the owner has scrolled on.
 * `arrived` changes with every answer that brings something onto the page.
 */
export function useShownPart(pageRef: RefObject<HTMLElement | null>, id: string | null, focusNonce: number, arrived: number) {
  const leftAt = useRef<number | null>(null);
  const waits = useRef(false);
  const find = () => (id ? (pageRef.current?.querySelector<HTMLElement>(`#${id}`) ?? null) : null);

  useEffect(() => {
    const heading = find();
    waits.current = id !== null && heading === null;
    if (waits.current) {
      const title = pageRef.current?.querySelector("h1");
      if (title) {
        title.tabIndex = -1;
        title.focus({ preventScroll: true });
      }
    }
    showPart(heading);
    leftAt.current = id === null ? null : window.scrollY;
  }, [pageRef, id, focusNonce]);

  useLayoutEffect(() => {
    const heading = find();
    if (!heading || leftAt.current !== window.scrollY) {
      return;
    }
    if (waits.current) {
      waits.current = false;
      showPart(heading);
    } else {
      heading.scrollIntoView?.({ block: "start" });
    }
    leftAt.current = window.scrollY;
    // Only an answer that arrives moves what is below it.
  }, [arrived]);
}
