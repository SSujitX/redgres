import "@testing-library/jest-dom/vitest";
import { afterEach } from "vitest";

// Pages write their path to the URL, which jsdom keeps between tests.
afterEach(() => {
  window.history.replaceState(null, "", "/");
});
