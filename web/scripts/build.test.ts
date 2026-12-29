import { afterAll, beforeAll, describe, expect, it } from "bun:test";
import { mkdtemp, readdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { build, web } from "./build";

let folder = "";
let page: Document;
let files: string[] = [];
const read = (name: string) => Bun.file(join(folder, name)).text();
const the = (end: RegExp) => files.filter((name) => end.test(name));

beforeAll(async () => {
  folder = await mkdtemp(join(tmpdir(), "redgres-page-"));
  await Bun.write(join(folder, "assets/index-of-yesterday.js"), "");
  await build(folder);
  files = (await readdir(folder, { recursive: true })).map((name) => name.replaceAll("\\", "/"));
  page = new DOMParser().parseFromString(await read("index.html"), "text/html");
});

afterAll(() => rm(folder, { recursive: true, force: true }));

describe("the page that the Go program carries", () => {
  it("has nothing inline, because the Content-Security-Policy refuses it", () => {
    const scripts = [...page.scripts];
    expect(scripts).toHaveLength(2);
    expect(scripts.map((script) => script.textContent)).toEqual(["", ""]);
    expect(page.querySelector("style, [style], [onload]")).toBeNull();
  });

  it("chooses the theme before anything is drawn", () => {
    const [first, second] = page.scripts;
    // Without type, async or defer, which would let it come later.
    expect(first.getAttributeNames()).toEqual(["src"]);
    expect(first.getAttribute("src")).toMatch(/^\/assets\/theme-boot\./);
    expect(second.type).toBe("module");
    const sheet = page.querySelector('link[rel="stylesheet"]') as Element;
    expect(first.compareDocumentPosition(sheet)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  it("names only files that are there", async () => {
    const named = [...page.querySelectorAll("[src], [href]")].map((one) => one.getAttribute("src") ?? one.getAttribute("href"));
    const inside = await Promise.all(the(/\.(css|js)$/).map(async (name) => [...(await read(name)).matchAll(/["(](\/assets\/[^")]+)/g)]));
    for (const address of [...named, ...inside.flat().map(([, address]) => address)]) {
      expect(files).toContain(String(address).slice(1));
    }
    expect(await read("index.html")).not.toContain("public.invalid");
  });

  it("keeps the fonts in files of their own, and asks early for the same ones", async () => {
    const [sheet] = await Promise.all(the(/\.css$/).map(read));
    const used = [...sheet.matchAll(/url\("?(\/assets\/[^")]+\.woff2)"?\)/g)].map(([, address]) => address);
    const early = [...page.querySelectorAll('link[as="font"]')].map((link) => link.getAttribute("href"));
    expect(used).toHaveLength(3);
    expect(early.sort()).toEqual(used.sort());
    expect(sheet).not.toContain("data:font");
  });

  it("gives every made file a name that changes with it, and leaves nothing of the last build", async () => {
    const kept = await readdir(join(web, "public/assets"));
    const made = the(/^assets\//)
      .map((name) => name.slice("assets/".length))
      .filter((name) => !kept.includes(name));
    expect(files).toHaveLength(kept.length + made.length + 2);
    expect(made).toHaveLength(6);
    for (const name of made) expect(name).toMatch(/-[0-9a-z]{8}\.(js|css|woff2)$/);
  });

  it("writes twice what some browsers know only with a prefix", async () => {
    const [sheet] = await Promise.all(the(/\.css$/).map(read));
    for (const name of ["user-select", "mask", "mask-image", "text-decoration"]) {
      const before = sheet.split(new RegExp(`(?<![\\w-])${name}:`)).slice(0, -1);
      expect(before.length).toBeGreaterThan(0);
      for (const text of before) expect(text).toMatch(new RegExp(`-webkit-${name}:("[^"]*"|[^;"}])+;$`));
    }
  });

  it("loads the terminal only when somebody opens it, and never makes code out of text", async () => {
    const scripts = the(/^assets\/(index|screen)-.*\.js$/);
    expect(scripts).toHaveLength(2);
    const [main, screen] = await Promise.all(scripts.sort().map(read));
    expect(main).toContain(`import("/${scripts[1]}")`);
    expect(await read("index.html")).not.toContain(scripts[1]);
    expect(screen).toContain("xterm");
    expect(main + screen).not.toMatch(/\beval\(|new Function|sourceMappingURL/);
    // The notices that the licences ask for.
    expect(main).toContain("Copyright (c) Meta Platforms");
    expect(screen).toContain("The xterm.js authors");
  });
});
