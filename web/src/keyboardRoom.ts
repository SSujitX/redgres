/** Less than this is a bar of the browser and no keyboard. */
const smallest = 120;
/** With less height than this left, a wide dialog scrolls as a whole, as it does in a window that is so low. */
const little = 360;
/** With less than this, as on a phone that lies on its side, the bar with the buttons would cover the field. */
const least = 240;

/**
 * The keyboard of a phone lies over the page: the window stays as high as it was, and what stands at its lower edge
 * is behind the keys. `--keyboard` is how much of the window they cover, and `--above-view` how far the browser has
 * pushed the page up to show the field. Dialogs keep clear of both, and `data-room` tells them when little is left.
 */
export function followKeyboard() {
  const view = window.visualViewport;
  if (!view) {
    return;
  }
  const { style, dataset } = document.documentElement;
  const measure = () => {
    const covered = window.innerHeight - view.height;
    delete dataset.room;
    // Whoever zooms in sees less of the page as well.
    if (view.scale === 1 && covered > smallest) {
      const above = Math.max(0, Math.round(view.offsetTop));
      style.setProperty("--above-view", `${above}px`);
      style.setProperty("--keyboard", `${Math.max(0, Math.round(covered) - above)}px`);
      if (view.height < little) {
        dataset.room = view.height < least ? "least" : "little";
      }
    } else {
      style.removeProperty("--above-view");
      style.removeProperty("--keyboard");
    }
  };
  view.addEventListener("resize", measure);
  view.addEventListener("scroll", measure);
}
