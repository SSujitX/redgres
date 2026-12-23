import "@testing-library/jest-dom/vitest";
import { configure } from "@testing-library/react";
import { afterEach } from "vitest";

// A busy computer needs longer than the usual second. Nothing waits longer than it has to.
configure({ asyncUtilTimeout: 5000 });

// Pages write their path to the URL, which jsdom keeps between tests.
afterEach(() => {
  window.history.replaceState(null, "", "/");
});
