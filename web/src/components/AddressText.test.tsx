import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import AddressText from "./AddressText";

afterEach(cleanup);

describe("AddressText", () => {
  it.each([
    ["172.18.0.4", ["172.18.0.4"]],
    ["255.255.255.255/32", ["255.255.255.255/32"]],
    ["2001:db8:85a3::8a2e:370:7348/64", ["2001:", "db8:", "85a3::", "8a2e:", "370:", "7348/64"]],
    ["::ffff:172.18.0.4", ["::", "ffff:", "172.18.0.4"]],
  ])("keeps %j in pieces that never break", (value, parts) => {
    const { container } = render(<AddressText value={value} />);
    expect(container.textContent).toBe(value);
    const address = container.querySelector(".address");
    expect(address?.innerHTML.split("<wbr>")).toEqual(parts);
  });

  it.each([
    ["console.example.com", ["console.", "example.", "com"]],
    ["local", ["local"]],
  ])("treats %j as a name", (value, parts) => {
    const { container } = render(<AddressText value={value} />);
    expect(container.textContent).toBe(value);
    expect(container.innerHTML.split("<wbr>")).toEqual(parts);
  });

  it("shows no hidden control characters", () => {
    const { container } = render(<AddressText value={"1.2.3.4\u202E"} />);
    expect(container.textContent).toBe("1.2.3.4\uFFFD");
  });
});
