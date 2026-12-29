import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { backupsNow, copiesToServer, copiesToStorage, sentLastNight } from "../../../e2e/backups-data";
import { lookupDoc } from "../docs/catalog";
import { copiesHeading, copyState, fieldProblems, hostKeyCommand, keptThere, nextTry, placeTrouble } from "./copiesText";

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
  expect(codes).toHaveLength(25);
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
  expect(
    plain(
      copyState(
        last,
        good,
        [sentLastNight].map(() => ({ id: "1" })),
      ),
    ),
  ).toBe("Last copy: today, 02:45 UTC, 1.2 GB.");
  expect(copyState({ ...sentLastNight, failed: "clock" }, good, [])).toMatch(/^Last complete copy: /);
  const running = { ...sentLastNight, running: true, ended_at: null, sent: 640 * 1024 ** 2 };
  expect(plain(copyState(running, good, []))).toBe("The backup from today, 02:41 UTC, is on its way: 640 MB of 1.2 GB.");
  expect(copyState({ ...sentLastNight, failed: "clock" }, null, [{ id: "1" }])).toBe("There is no copy yet.");
  expect(copyState(null, null, [])).toBe("There is no copy yet. The first backup sends one.");
  expect(keptThere(0)).toBe("All, nothing is deleted");
  expect(keptThere(30)).toBe("The newest of each of the last 30 days with a copy");
});

it("names the minute of the next try only when the server keeps it", () => {
  const at = (minutes: number) => new Date(Date.parse(backupsNow) + minutes * 60_000).toISOString();
  const ended_at = at(-20);
  expect(plain(nextTry({ failed: "no_connection", again: "2026-12-25T14:36:00Z", ended_at }))).toBe(" The next try is today, 14:36 UTC.");
  expect(nextTry({ failed: "key_refused", again: null, ended_at })).toBe("");
  // The helper was stopped, and the next look of the server starts it again.
  expect(nextTry({ failed: "interrupted", again: at(5), ended_at })).toBe(" It goes on by itself within half an hour.");
  expect(nextTry({ failed: "interrupted", again: at(-10), ended_at })).toBe(" It goes on by itself within half an hour.");
  expect(nextTry({ failed: "interrupted", again: null, ended_at: null })).toBe(" It goes on by itself within half an hour.");
  // It did go on, and its backup was not there any more.
  expect(nextTry({ failed: "interrupted", again: null, ended_at })).toBe("");
  expect(nextTry({ failed: "interrupted", again: at(110), ended_at })).toMatch(/^ The next try is /);
});

it("shows how to look at the key of a server of one's own", () => {
  expect(hostKeyCommand("ssh-ed25519 AAAA")).toBe("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub");
  expect(hostKeyCommand("ecdsa-sha2-nistp256 AAAA")).toContain("ssh_host_ecdsa_key.pub");
  expect(hostKeyCommand("ssh-rsa AAAA")).toContain("ssh_host_rsa_key.pub");
});

it("puts what cannot be right next to its field", () => {
  expect(Object.keys(fieldProblems({ bucket: "invalid", secret: "invalid", owner_password: "invalid" }))).toEqual(["bucket", "secret"]);
  expect(fieldProblems(undefined)).toEqual({});
});

it("leads to a heading that the article has", () => {
  expect(lookupDoc("backups")?.headings).toContain(copiesHeading);
});
