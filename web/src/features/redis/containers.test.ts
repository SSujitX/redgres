import { describe, expect, it } from "vitest";
import { ownNetworkCommand, rangeOf } from "./containers";

describe("the network of a website", () => {
  it("has a range of its own that Docker takes, and always the same one", () => {
    const names = Array.from({ length: 200 }, (_, i) => [`shop-${i}`, `customer_${i}_queue`, "a".repeat(i + 1)]).flat();
    const ranges = names.map(rangeOf);
    for (const range of ranges) {
      const [first, second, third, last] = range.replace("/27", "").split(".").map(Number);
      expect(range).toMatch(/^[0-9.]+\/27$/);
      expect(first).toBe(10);
      expect(second).toBeGreaterThanOrEqual(64);
      expect(second).toBeLessThanOrEqual(127);
      expect(third).toBeLessThanOrEqual(255);
      expect([0, 32, 64, 96, 128, 160, 192, 224]).toContain(last);
    }
    // 600 websites on one server, thirty times as many as one has room for.
    expect(new Set(ranges).size).toBeGreaterThan(596);
    expect(rangeOf("shop")).toBe(rangeOf("shop"));
    expect(ownNetworkCommand("shop")).toBe(
      `docker network create --internal --subnet ${rangeOf("shop")} shop-redis\ndocker network connect shop-redis redgres-redis`,
    );
  });
});
