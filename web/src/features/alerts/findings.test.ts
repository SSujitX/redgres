import { beforeAll, expect, it, vi } from "vitest";
import type { Finding } from "../../api/status";
import { pagePath } from "../../route";
import { placeOf, sentenceOf } from "./findings";

type Sentences = { now: string; sentences: { id: string; params: Finding["params"]; text: string }[] };
let shared: Sentences;

beforeAll(async () => {
  const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
  shared = JSON.parse(files.readFileSync("../internal/watch/testdata/sentences.json", "utf8")) as Sentences;
});

// The same file holds the messages of the server to these sentences, so that both say the same.
it("says every finding in the words of the messages", () => {
  const now = Date.parse(shared.now);
  expect(shared.sentences.length).toBeGreaterThan(30);
  for (const { id, params, text } of shared.sentences) {
    expect(sentenceOf({ id, params }, now).replaceAll("\u00a0", " "), id).toBe(text);
  }
});

it("leads from every finding to a page", () => {
  for (const id of new Set(shared.sentences.map((sentence) => sentence.id))) {
    const place = placeOf(id);
    expect(place, id).not.toBeNull();
    expect(pagePath(place!.to.page as Parameters<typeof pagePath>[0]), id).toMatch(/^\//);
  }
});

it("still says something about one that it does not know", () => {
  expect(sentenceOf({ id: "constructor", params: {} }, 0)).toBe("Something needs a look.");
  expect(placeOf("constructor")).toBeNull();
});
