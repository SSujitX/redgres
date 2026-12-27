import { describe, expect, it } from "vitest";
import { navEntries } from "./nav";
import { pageFromPath, pagePath, type PageId } from "./route";

describe("page paths", () => {
  it("round-trips every navigation page", () => {
    for (const entry of navEntries) {
      if (entry.id === "postgres-create") {
        continue;
      }
      const page = entry.id as PageId;
      expect(pagePath(page)).toMatch(/^\/[a-z/-]*$/);
      expect(pageFromPath(pagePath(page))).toBe(page);
      expect(pageFromPath(`${pagePath(page)}/`)).toBe(page);
    }
  });

  it("leads the old address of the backups to their page", () => {
    expect(pageFromPath("/system")).toBe("backups");
    expect(pageFromPath("/system/")).toBe("backups");
    expect(pagePath("backups")).toBe("/backups");
  });

  it("gives the extensions of PostgreSQL a path below it", () => {
    expect(pagePath("postgres-extensions")).toBe("/postgres/extensions");
    expect(pageFromPath("/postgres/extensions")).toBe("postgres-extensions");
  });

  it("opens Overview for unknown paths and never reads a resource name", () => {
    expect(pageFromPath("/nope")).toBe("overview");
    expect(pageFromPath("/postgres/project_a")).toBe("overview");
    expect(pageFromPath("/postgres/extensions/vector")).toBe("overview");
    expect(pageFromPath("/__proto__")).toBe("overview");
  });
});
