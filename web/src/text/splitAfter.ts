/**
 * Cuts a text after every match, where a line may break. Written without a regular
 * expression that looks back: Safari before 16.4 refuses the whole program for one.
 */
export function splitAfter(text: string, mark: RegExp): string[] {
  const parts: string[] = [];
  let start = 0;
  for (const match of text.matchAll(mark)) {
    const end = match.index + match[0].length;
    if (end < text.length) {
      parts.push(text.slice(start, end));
      start = end;
    }
  }
  parts.push(text.slice(start));
  return parts;
}
