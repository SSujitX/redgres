import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import UrlText from "./UrlText";

afterEach(cleanup);

describe("UrlText", () => {
  it.each([
    [
      "postgresql://shop_app:YOUR_PASSWORD@127.0.0.1:5432/shop?sslmode=require",
      ["postgresql://", "shop_", "app:", "YOUR_", "PASSWORD@", "127.", "0.", "0.", "1:", "5432/", "shop?", "sslmode=require"],
    ],
    ["redis://a@[2001:db8::1]:6380", ["redis://", "a@", "[2001:", "db8:", ":", "1]:", "6380"]],
    ["a/", ["a/"]],
    ["", []],
  ])("offers a break after each separator of %j and keeps the text", (value, parts) => {
    const { container } = render(<UrlText value={value} />);
    expect(container.textContent).toBe(value);
    expect(container.innerHTML.split("<wbr>").filter(Boolean)).toEqual(parts);
  });
});
