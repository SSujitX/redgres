import "@testing-library/jest-dom/vitest";
import { configure, getConfig } from "@testing-library/react";
import { afterEach, vi } from "vitest";

// A busy computer needs longer than the usual five seconds for a test, and the usual one for what a test waits for.
// Nothing waits longer than it has to.
vi.setConfig({ testTimeout: 15_000 });
configure({ asyncUtilTimeout: 5000 });

// What a test waited for can be on the page before React ran the effects of that change, which move the focus or load
// data. React runs them through setImmediate, so a few turns of it are enough.
// Kept here, because a test with false timers replaces it.
const turn = (globalThis as unknown as { setImmediate: (run: () => void) => void }).setImmediate;
const { asyncWrapper } = getConfig();
configure({
  asyncWrapper: (wait) =>
    asyncWrapper(async () => {
      const result = await wait();
      for (let turns = 0; turns < 4; turns += 1) {
        await new Promise<void>((done) => turn(done));
      }
      return result;
    }),
});

// jsdom has no page to scroll, and would write a line about it for every call.
window.scrollTo = () => {};

// Pages write their path to the URL, which jsdom keeps between tests.
afterEach(() => {
  window.history.replaceState(null, "", "/");
});
