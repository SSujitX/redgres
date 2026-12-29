import { expect, it } from "vitest";

const sources = import.meta.glob<string>("./**/*.tsx", { query: "?raw", import: "default", eager: true });

/** Up to the bracket that ends it: what stands in braces can have brackets of its own. */
function tagAt(source: string, start: number): string {
  let depth = 0;
  for (let at = start; at < source.length; at++) {
    if (source[at] === "{") {
      depth++;
    } else if (source[at] === "}") {
      depth--;
    } else if (source[at] === ">" && depth === 0) {
      return source.slice(start, at + 1);
    }
  }
  return source.slice(start);
}

it("lets no phone correct what somebody types into a field", () => {
  const fields = Object.entries(sources)
    .filter(([path]) => !path.endsWith(".test.tsx"))
    .flatMap(([path, source]) => Array.from(source.matchAll(/<(input|textarea)\b/g), ({ index }) => ({ path, tag: tagAt(source, index) })))
    // In these a phone corrects nothing by itself, or there is nothing to type.
    .filter(({ tag }) => !/type="(password|email|checkbox|radio|file|range)"|inputMode="numeric"|readOnly hidden/.test(tag));
  expect(fields.length).toBeGreaterThan(15);
  expect(fields.filter(({ tag }) => !tag.includes('autoCorrect="off"'))).toEqual([]);
});
