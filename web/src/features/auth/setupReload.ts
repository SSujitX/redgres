/**
 * What this window had to do with a backup file before it was loaded again. The link and the key of the file are gone
 * then, because no secret is kept in the browser. This one word stands with the address of the page, so that it can say
 * how to go on.
 */
const words = ["sending", "sent", "done", "other-account", "no-account"] as const;
type Remembered = "" | (typeof words)[number];

const key = "setupFile";

export function rememberUpload(word: Remembered) {
  const { [key]: _before, ...state } = (window.history.state ?? {}) as Record<string, unknown>;
  window.history.replaceState(word ? { ...state, [key]: word } : state, "");
}

export function rememberedUpload(): Remembered {
  const remembered = (window.history.state as Record<string, unknown> | null)?.[key];
  return words.find((word) => word === remembered) ?? "";
}
