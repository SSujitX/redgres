import { describe, expect, it } from "vitest";
import { parseDomainHealth, type DomainHealth } from "../../api/domain";
import { certificateLine, reasonOf, troublesOf } from "./health";

const names = { console: "console.example.com", db: "db.example.com", zone: "example.com", manual: false, leaving: false };
const checked = { checked_at: "2027-01-10T08:00:00Z" };
const until = "2027-04-03T09:12:00Z";

function look(certificate: DomainHealth["certificate"]): DomainHealth {
  return { ...checked, certificate };
}

describe("certificateLine", () => {
  it.each([
    ["valid", "Certificate valid until 3 April 2027", undefined],
    ["ending", "Certificate runs out on 3 April 2027", "warn"],
    ["old", "Old certificate in use, until 3 April 2027", "warn"],
    ["expired", "Certificate ran out on 3 April 2027", "bad"],
    ["other", "Certificate of another name in use", "bad"],
    ["no_tls", "Certificate not in use", "bad"],
    ["no_answer", "Certificate not checked, PostgreSQL did not answer", "warn"],
  ] as const)("says %s in words", (state, text, mark) => {
    expect(certificateLine(look({ state, not_after: until }))).toEqual(mark ? { text, mark } : { text });
  });

  it("says nothing before the answer", () => {
    expect(certificateLine(null)).toBeNull();
    expect(certificateLine(checked)).toBeNull();
  });
});

describe("troublesOf", () => {
  it("finds nothing when all is well, or when somebody did not answer", () => {
    expect(troublesOf(null, names)).toEqual([]);
    expect(
      troublesOf({ ...look({ state: "valid", not_after: until }), token: { state: "works" }, door: { state: "closed" } }, names),
    ).toEqual([]);
    expect(
      troublesOf({ ...look({ state: "no_answer" }), token: { state: "unknown" }, door: { state: "no_answer" } }, names),
    ).toEqual([]);
  });

  it("puts what is wrong now before what will go wrong", () => {
    const found = troublesOf(
      { ...look({ state: "ending", not_after: until }), token: { state: "refused" }, door: { state: "open" } },
      names,
    );
    expect(found.map((trouble) => [trouble.id, trouble.now])).toEqual([
      ["door", true],
      ["certificate", false],
      ["token", false],
    ]);
    expect(found[0].what).toBe("Everybody can reach the sign-in page.");
    expect(found[0].todo).toContain("console.example.com");
  });

  it("does not name Cloudflare for a domain that was set up by hand", () => {
    const [door] = troublesOf({ ...checked, door: { state: "open" } }, { ...names, manual: true });
    expect(door.todo).not.toContain("Cloudflare");
  });

  it("says why a renewal did not work and what to do", () => {
    const [ending] = troublesOf(
      look({
        state: "ending",
        service: "postgres",
        not_after: until,
        problem: { what: "renewal", code: "credentials", at: "2027-03-20T02:00:00Z" },
      }),
      names,
    );
    expect(`${ending.what} ${ending.todo}`).toBe(
      "The certificate for db.example.com runs out on 3 April 2027. The last try to renew it, on 20 March 2027, did not work. Cloudflare refused the token. Replace the token, then ask for the certificate again.",
    );
  });

  it("says which service still uses the old certificate", () => {
    const [old] = troublesOf(
      look({
        state: "old",
        service: "pgbouncer",
        not_after: until,
        renewed_until: "2027-06-30T09:12:00Z",
        problem: { what: "copy", code: "pgbouncer" },
      }),
      names,
    );
    expect(old.what).toBe("PgBouncer still uses the old certificate, which runs out on 3 April 2027.");
    expect(old.todo).toContain("Look whether PgBouncer runs");
  });

  it("tells of a failed renewal while the certificate is still good for long", () => {
    const [failed] = troublesOf(
      look({ state: "valid", not_after: until, problem: { what: "renewal", code: "dns", at: "2027-03-08T02:00:00Z" } }),
      names,
    );
    expect(failed.now).toBe(false);
    expect(failed.what).toBe("The certificate could not be renewed.");
    expect(failed.todo).toContain("name servers of Cloudflare");
    expect(failed.todo).toContain("valid until 3 April 2027");
  });

  it("names the right that a token lacks as Cloudflare does", () => {
    const [token] = troublesOf({ ...checked, token: { state: "lacks_right", right: "Zone, DNS, Edit" } }, names);
    expect(token.what).toBe("The token lacks a right at Cloudflare: Zone · DNS · Edit.");
    expect(token.todo).toContain("the certificate of your databases is not renewed");
    const [tunnel] = troublesOf({ ...checked, token: { state: "lacks_right", right: "Account, Cloudflare Tunnel, Edit" } }, names);
    expect(tunnel.todo).not.toContain("certificate");
    const [unknown] = troublesOf({ ...checked, token: { state: "lacks_right", right: "<b>x</b>" } }, names);
    expect(unknown.what).toBe("The token lacks a right at Cloudflare.");
  });
});

describe("reasonOf", () => {
  it("says when to try again after too many certificates", () => {
    expect(reasonOf("rate_limited", "2027-03-08T02:05:00Z")).toContain("Try again after 8 March 2027, 02:05\u00a0UTC.");
    expect(reasonOf("rate_limited")).toContain("Try again tomorrow.");
  });

  it("does not repeat a code that it does not know", () => {
    expect(reasonOf("constructor")).toBeNull();
    expect(reasonOf("token=secret")).toBeNull();
  });
});

describe("parseDomainHealth", () => {
  it("leaves out what it does not know", () => {
    expect(parseDomainHealth({})).toBeNull();
    expect(
      parseDomainHealth({
        checked_at: "2027-01-10T08:00:00Z",
        certificate: { state: "sideways" },
        token: { state: "works", right: 7 },
        door: "open",
      }),
    ).toEqual({ checked_at: "2027-01-10T08:00:00Z", token: { state: "works", right: undefined } });
  });
});
