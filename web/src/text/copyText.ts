/** What a page says then. What to do instead follows it. */
export const copyRefused = "The browser did not allow copying.";

/** Resolves to false when the browser refused the copy. */
export async function copyText(value: string): Promise<boolean> {
  if (value === "") {
    return false;
  }
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value);
      return true;
    } catch {
      // Fall through to execCommand for permission or transient failures.
    }
  }
  // Selecting the textarea takes focus, and removing it would leave focus on <body>.
  const focused = document.activeElement;
  const area = document.createElement("textarea");
  area.value = value;
  area.setAttribute("readonly", "true");
  area.style.position = "fixed";
  area.style.left = "-9999px";
  document.body.appendChild(area);
  area.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    document.body.removeChild(area);
    if (focused instanceof HTMLElement && focused !== document.body) {
      focused.focus({ preventScroll: true });
    }
  }
}

/** Keeps a user-gesture alive while an async value is fetched (e.g. POST reveal). */
export async function copyTextFromPromise(getValue: () => Promise<string>): Promise<boolean> {
  const value = getValue();
  if (navigator.clipboard?.write && typeof ClipboardItem !== "undefined") {
    const blob = value.then((text) => new Blob([text], { type: "text/plain" }));
    // The browser may refuse the write without reading this promise.
    blob.catch(() => {});
    try {
      await navigator.clipboard.write([new ClipboardItem({ "text/plain": blob })]);
      return true;
    } catch {
      // Either the value failed, which awaiting it below reports, or the browser
      // refused the write, which must not look like a failed request.
    }
  }
  return copyText(await value);
}
