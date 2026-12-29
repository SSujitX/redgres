import { useEffect, useLayoutEffect, useRef, type RefObject } from "react";

/** Brings a heading under the top bar and gives it the focus. Its `scroll-margin-top` keeps it clear of the bar. */
export function showPart(heading: HTMLElement | null | undefined) {
  heading?.focus({ preventScroll: true });
  heading?.scrollIntoView?.({ block: "start" });
}

/** Where the page and the heading in it were left. */
type Place = { scroll: number; top: number };

function placeOf(heading: HTMLElement | null): Place {
  return { scroll: window.scrollY, top: heading ? heading.getBoundingClientRect().top : NaN };
}

/** At its end the page cannot move along all the way, so the heading can be some pixels off. */
const slack = 8;

/**
 * When something grows above, some browsers leave the page where it is and others move it
 * along, so that the heading stays. After scrolling by hand neither is where it was.
 */
function isWhereItWas(heading: HTMLElement, left: Place): boolean {
  const now = placeOf(heading);
  return now.scroll === left.scroll || Math.abs(now.top - left.top) < slack;
}

/**
 * Shows the part of a page that another page led to, by the id of its heading. A part that is
 * not there yet gets the focus when it comes, and until then the title of the page has it.
 * What loads above the part later must not push it away, unless the owner has scrolled on.
 * `arrived` changes with every answer that brings something onto the page.
 */
export function useShownPart(pageRef: RefObject<HTMLElement | null>, id: string | null, focusNonce: number, arrived: number) {
  const leftAt = useRef<Place | null>(null);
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
    leftAt.current = id === null ? null : placeOf(heading);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- find looks at pageRef and id
  }, [pageRef, id, focusNonce]);

  useLayoutEffect(() => {
    const heading = find();
    if (!heading || !leftAt.current || !isWhereItWas(heading, leftAt.current)) {
      return;
    }
    if (waits.current) {
      waits.current = false;
      showPart(heading);
    } else {
      heading.scrollIntoView?.({ block: "start" });
    }
    leftAt.current = placeOf(heading);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only an answer that arrives moves what is below it
  }, [arrived]);
}
