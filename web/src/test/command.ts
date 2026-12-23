/** Finds a command that is drawn in pieces, so that it can break between its words, by the whole of its text. */
export const wholeCommand = (text: string) => (_: string, element: Element | null) =>
  element?.tagName === "CODE" && element.textContent === text;
