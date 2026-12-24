/** How a stored value is changed, for the device at hand. */
export function editHint(one: "cell" | "value"): string {
  return window.matchMedia?.("(hover: none)").matches
    ? `Tap a ${one} twice to change it.`
    : `Double-click a ${one} to change it, or select it and type.`;
}
