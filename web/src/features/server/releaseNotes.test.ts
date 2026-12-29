import { expect, it } from "vitest";
import { notes130, notes140, notes141, notes150, spans } from "../../../e2e/server-data";
import type { Release, ReleaseNotes } from "../../api/server";
import { firstSentence, isOwnLink, notesAhead, notesBehind, unreadable } from "./releaseNotes";

const shape = (one: Partial<ReleaseNotes>) => ({ summary: [], cut: false, ...one }) as ReleaseNotes;
const all = ([notes150, notes141, notes140, notes130] as ReleaseNotes[]).map(shape);
const release = (more: Partial<Release>): Release => ({ installed: "1.3.0", latest: "1.5.0", newer: true, notes: all, ...more });
const versions = (notes: ReleaseNotes[]) => notes.map(({ version }) => version);
const short = (text: string) =>
  firstSentence(spans(text))
    .map((span) => span.text)
    .join("");

it("tells what is ahead from what is installed, by the numbers", () => {
  expect(versions(notesAhead(release({})))).toEqual(["1.5.0", "1.4.1", "1.4.0"]);
  expect(versions(notesBehind(release({})))).toEqual(["1.3.0"]);
  expect(versions(notesAhead(release({ installed: "1.4.0-3-gabc123" })))).toEqual(["1.5.0", "1.4.1"]);
  const ten = release({ installed: "1.9.0", notes: [shape({ version: "1.10.0", sections: [] })] });
  expect(versions(notesAhead(ten))).toEqual(["1.10.0"]);
});

it("names the versions whose notes nobody can read here", () => {
  expect(unreadable(release({}), all)).toEqual([]);
  expect(unreadable(release({ notes: [] }), [])).toEqual(["1.5.0"]);
  expect(unreadable(release({}), [all[0], shape({ version: "1.4.1", sections: [] })])).toEqual(["1.4.1"]);
});

it("keeps the first sentence, and does not end it in a version, a file name or code", () => {
  expect(short("For scripts: `install.sh` now installs all of 1.4.0 and more. It did not before.")).toBe(
    "For scripts: install.sh now installs all of 1.4.0 and more.",
  );
  expect(short("Look at `a. B` first. Then go on.")).toBe("Look at a. B first.");
  expect(short("Run **this.** Then that.")).toBe("Run this.");
  expect(short("Use one, e.g. the first. Done.")).toBe("Use one, e.g. the first.");
  expect(short("No end at all")).toBe("No end at all");
});

it("lets no link through that leads anywhere else", () => {
  for (const own of ["https://redgres.com", "https://redgres.com/changelog/", "https://github.com/SSujitX/redgres#top"]) {
    expect(isOwnLink(own)).toBe(true);
  }
  for (const other of [
    undefined,
    "",
    "javascript:alert(1)",
    "http://redgres.com/",
    "https://redgres.com.evil.example/",
    "https://redgres.com@evil.example/",
    "https://github.com/SSujitX/redgres-evil",
  ]) {
    expect(isOwnLink(other)).toBe(false);
  }
});
