import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { backupsNow, copiesToServer, copiesToStorage, sentLastNight } from "../../../e2e/backups-data";
import { lookupDoc } from "../docs/catalog";
import { copiesHeading, copyState, fieldProblems, keptThere, placeTrouble } from "./copiesText";

beforeEach(() => {
  vi.useFakeTimers({ now: new Date(backupsNow) });
});
afterEach(() => {
  vi.useRealTimers();
});

const plain = (text: string) => text.replaceAll("\u00a0", " ");

it("has a sentence for every reason that the server knows", async () => {
  const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
  const places = files.readFileSync("../internal/copystore/copystore.go", "utf8").split("\nconst (")[1].split("\n)")[0];
  const work = files.readFileSync("../internal/backupwork/copies.go", "utf8").split("\nconst (")[2].split("\n)")[0];
  const codes = [...`${places}\n${work}`.matchAll(/^\s+\w+\s+= "([a-z_]+)"/gm)].map(([, code]) => code).filter((code) => code !== "internal");
  expect(codes).toHaveLength(24);
  const usual = placeTrouble("something new");
  const said = codes.map((code) => placeTrouble(code));
  expect(said.filter((text) => text === usual)).toEqual([]);
  expect(new Set(said).size).toBe(codes.length);
  expect(said.join(" ")).not.toMatch(/_|undefined|\bis unavailable\b/);
});

it("speaks of the user, the key or the password that the place knows", () => {
  expect(placeTrouble("key_refused")).toContain("Look at both halves of it.");
  expect(placeTrouble("key_refused", "", copiesToServer.place)).toContain("with the key of Redgres");
  expect(placeTrouble("key_refused", "", { kind: "sftp", sign_in: "password" })).toContain("this user with this password");
  expect(placeTrouble("write_refused", "", copiesToServer.place)).toBe("This user may not write there.");
  expect(placeTrouble("region", "eu-west-1")).toBe("This bucket is in the region eu-west-1. Enter that one.");
});

it("says how the last copy went", () => {
  const { last, good } = copiesToStorage;
  expect(plain(copyState(last, good, [sentLastNight].map(() => ({ id: "1" }))))).toBe("Last copy: today, 02:45 UTC, 1.2 GB.");
  expect(copyState({ ...sentLastNight, failed: "clock" }, good, [])).toMatch(/^Last complete copy: /);
  const running = { ...sentLastNight, running: true, ended_at: null, sent: 640 * 1024 ** 2 };
  expect(plain(copyState(running, good, []))).toBe("The backup from today, 02:41 UTC, is on its way: 640 MB of 1.2 GB.");
  expect(copyState({ ...sentLastNight, failed: "clock" }, null, [{ id: "1" }])).toBe("There is no copy yet.");
  expect(copyState(null, null, [])).toBe("There is no copy yet. The first backup sends one.");
  expect(keptThere(0)).toBe("All, nothing is deleted");
  expect(keptThere(30)).toBe("The newest of each of the last 30 days");
});

it("puts what cannot be right next to its field", () => {
  expect(Object.keys(fieldProblems({ bucket: "invalid", secret: "invalid", owner_password: "invalid" }))).toEqual(["bucket", "secret"]);
  expect(fieldProblems(undefined)).toEqual({});
});

it("leads to a heading that the article has", () => {
  expect(lookupDoc("backups")?.headings).toContain(copiesHeading);
});
