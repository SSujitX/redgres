import { render } from "@testing-library/react";
import { expect, it } from "vitest";
import CommandText from "./CommandText";

it("may break a call of PowerShell before its first argument, and adds nothing to what is copied", () => {
  const text = `[Environment]::SetEnvironmentVariable("REDGRES_API_KEY", "YOUR_KEY", "User")`;
  const { container } = render(<CommandText text={text} />);
  expect(container.textContent).toBe(text);
  expect([...container.querySelectorAll("wbr")].map((mark) => mark.previousSibling?.textContent)).toEqual([
    "[Environment]::",
    "SetEnvironmentVariable(",
  ]);
  expect([...container.querySelectorAll("span > span")].map((part) => part.textContent)).toContain('"REDGRES_API_KEY",');
});
