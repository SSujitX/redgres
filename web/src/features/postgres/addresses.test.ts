import { describe, expect, it } from "vitest";
import { countSources, hostProblem, isEveryAddress, readSources, shortSource, sourcesProblem } from "./addresses";

describe("the addresses that may connect", () => {
  it("are read from lines, commas and spaces, each once", () => {
    expect(readSources(" 198.51.100.4 \n\n10.0.0.0/8, 2001:db8::1;198.51.100.4\r\n")).toEqual([
      "198.51.100.4",
      "10.0.0.0/8",
      "2001:db8::1",
    ]);
    expect(readSources(" \n ")).toEqual([]);
  });

  it.each(["198.51.100.4", "10.0.0.0/8", "0.0.0.0", "2001:db8::1", "2001:db8::/32", "::ffff:198.51.100.4", "::1/128"])(
    "may be %s",
    (source) => expect(sourcesProblem([source])).toBe(""),
  );

  it.each(["198.51.100", "198.51.100.256", "198.51.100.04", "10.0.0.0/33", "10.0.0.0/8/8", "10.0.0.0/", "2001:db8::/129", "2001:db8:::1", "host.example.com", "/8"])(
    "cannot be %s, and the problem names it",
    (source) => expect(sourcesProblem(["10.0.0.1", source])).toBe(`“${source}” is not an IP address or a network.`),
  );

  it.each(["0.0.0.0/0", "::/0", "10.0.0.0/0"])("do not become every address by typing %s", (source) => {
    expect(sourcesProblem([source])).toContain("choose “Every address” above");
  });

  it.each(["0.0.0.0/1", "8.0.0.0/7", "2000::/3", "2a00::/15"])("do not come close to every address by typing %s", (source) => {
    expect(sourcesProblem(["10.0.0.1", source])).toBe(
      `${source} is so large that it comes close to every address. If you want that, choose “Every address” above.`,
    );
  });

  it("are at least one and at most 32", () => {
    const many = Array.from({ length: 33 }, (_, index) => `10.0.0.${index}`);
    expect(sourcesProblem([])).toBe("Enter at least one address.");
    expect(sourcesProblem(many.slice(0, 32))).toBe("");
    expect(sourcesProblem(many)).toContain("at most 32");
  });

  it("are shown without the length that says one address", () => {
    expect(shortSource("203.0.113.7/32")).toBe("203.0.113.7");
    expect(shortSource("2001:db8::1/128")).toBe("2001:db8::1");
    expect(shortSource("2001:db8::/32")).toBe("2001:db8::/32");
    expect(isEveryAddress(["0.0.0.0/0", "::/0"])).toBe(true);
    expect(isEveryAddress(["203.0.113.7/32", "128.0.0.0/1"])).toBe(true);
    expect(isEveryAddress(["10.0.0.0/8", "2001::/16", "203.0.113.7"])).toBe(false);
  });
});

describe("the address of this server", () => {
  it.each(["203.0.113.7", "2001:db8::7", "[2001:db8::7]", "db.example.com", "db.example.com.", "a-1.example"])(
    "may be %s",
    (host) => expect(hostProblem(host)).toBe(""),
  );

  it.each(["", "db", "https://db.example.com", "db.example.com:5432", "203.0.113", "203.0.113.999", "-a.example.com", "a b.example"])(
    "cannot be “%s”",
    (host) => expect(hostProblem(host)).toContain("without https:// and without a port"),
  );

  it.each(["127.0.0.1", "localhost", "::1", "[::1]"])("cannot be %s, which other computers would find on themselves", (host) => {
    expect(hostProblem(host)).toContain("what the server calls itself");
  });

  it.each([
    [["198.51.100.4/32"], "1 address"],
    [["198.51.100.4/32", "2001:db8::1/128", "203.0.113.9"], "3 addresses"],
    [["10.0.0.0/8"], "1 network"],
    [["198.51.100.4/32", "10.0.0.0/8", "172.16.0.0/12"], "1 address and 2 networks"],
  ])("are counted apart from networks: %j", (sources, text) => expect(countSources(sources)).toBe(text));
});
