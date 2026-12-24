/**
 * Puts a part of the page right below the top bar, with nothing of what stands above it in view. The `scroll-margin-top`
 * of the part has to be smaller than the bar and the gap above the part. The place around a sheet (`.sheet-place` in
 * data.css) then keeps the room of a window, so that a short sheet gets there too, and stays when its rows arrive.
 */
export function showBelowTheBar(part: HTMLElement, behavior: ScrollBehavior = "auto") {
  part.closest(".sheet-place")?.setAttribute("data-room", "");
  part.scrollIntoView?.({ block: "start", behavior });
}

/**
 * Brings what was just opened into view: from the top of the page when all of it fits there, otherwise below the bar.
 * Anywhere else the bar would cut through what stands above the part. Only for a part whose height is known by now.
 */
export function showOpened(part: HTMLElement) {
  if (part.getBoundingClientRect().bottom + window.scrollY <= window.innerHeight) {
    window.scrollTo(0, 0);
  } else {
    showBelowTheBar(part);
  }
}
