import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import NameText from "./NameText";

afterEach(cleanup);

describe("NameText", () => {
  it.each([
    ["customer_notifications", ["customer_", "notifications"]],
    ["console.example.com", ["console.", "example.", "com"]],
    ["storefront-cache:*", ["storefront-", "cache:", "*"]],
    ["a__b", ["a__", "b"]],
    ["_private", ["_", "private"]],
    ["plain", ["plain"]],
    ["", []],
  ])("offers a break after each separator of %j and keeps the text", (value, parts) => {
    const { container } = render(<NameText value={value} />);
    expect(container.textContent).toBe(value);
    expect(container.innerHTML.split("<wbr>").filter(Boolean)).toEqual(parts);
  });
});
