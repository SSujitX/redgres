import { describe, expect, it } from "vitest";
import type { ChangeSwitch } from "../../api/settings";
import { consequences, rightsText } from "./rights";

const all = ["read", "provision", "credentials", "destructive"].flatMap((action) => [`postgres.${action}`, `redis.${action}`]);
const off: ChangeSwitch[] = (["postgres_row_edit", "postgres_drop", "redis_key_delete"] as const).map((name) => ({
  name,
  allowed: false,
  set_by: "console",
}));

describe("rightsText", () => {
  it("says once what holds for both services", () => {
    expect(rightsText(["platform.read"])).toBe("See the state of the services");
    expect(rightsText(["platform.read", "postgres.read"])).toBe("Read PostgreSQL");
    expect(rightsText(["postgres.read", "redis.read", "platform.logs"])).toBe("Read PostgreSQL and Redis. Read the logs");
    expect(rightsText(["postgres.read", "postgres.provision", "redis.credentials"])).toBe(
      "Read and create in PostgreSQL. Renew passwords in Redis",
    );
    expect(rightsText([...all, "platform.logs", "audit.read"])).toBe(
      "Read, create, show and renew passwords, change and delete in PostgreSQL and Redis. Read the logs and the audit log",
    );
  });
});

describe("consequences", () => {
  it("always says that what is read leaves the server", () => {
    expect(consequences([], off)).toBe("What an assistant reads with this key goes to the company that runs it: the state of the services.");
    expect(consequences(["postgres.read", "audit.read"], off)).toMatch(/: the state of the services, rows, the audit log\.$/);
  });

  it("warns of passwords for Create as well, because the answer holds one", () => {
    for (const right of ["postgres.provision", "redis.provision", "postgres.credentials", "redis.credentials"]) {
      expect(consequences([right], off)).toContain("passwords in plain text");
    }
    expect(consequences(["postgres.read", "postgres.destructive"], off)).not.toContain("plain text");
  });

  it("names the switches that are on, and only those of the chosen service", () => {
    const on = off.map((item) => ({ ...item, allowed: item.name !== "postgres_drop" }));
    expect(consequences(["postgres.destructive"], on)).toContain("On now: Change rows.");
    expect(consequences(["redis.destructive"], on)).toContain("On now: Delete Redis keys.");
    expect(consequences(["postgres.destructive"], off)).toContain("All of them are off now.");
    expect(consequences(["postgres.destructive"], null)).toContain("Which of them are on is not known.");
    expect(consequences(["postgres.read"], on)).not.toContain("switch");
  });

  it("says what no switch guards, and what cannot work", () => {
    expect(consequences(["redis.provision"], off)).toContain("It can change and turn off Redis users. No switch guards that.");
    expect(consequences(all, off)).toContain("It can change, turn off and delete Redis users.");
    expect(consequences(["postgres.destructive"], off)).toContain("Without Read for PostgreSQL it cannot find what to change.");
    expect(consequences(all, off)).not.toContain("Without Read");
  });
});
