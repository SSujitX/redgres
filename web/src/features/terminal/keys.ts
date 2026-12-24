export const isMac = /Mac|iPhone|iPad/.test(navigator.platform);

/** The terminal takes every key, also Tab. These lead out of it. */
export const leaveKeys = isMac ? "⌘ Shift ↑" : "Ctrl Shift ↑";
export const leaveHint = `${leaveKeys} moves focus from the terminal to the buttons above it.`;
