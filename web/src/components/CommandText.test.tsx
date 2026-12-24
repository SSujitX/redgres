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

it.each(["\\", "`"])("keeps the %s at the end of a line with the word before it", (sign) => {
  const text = `claude mcp add ${sign}\n  --header 'Bearer KEY' ${sign}\n  --header 'Id: ID'`;
  const { container } = render(<CommandText text={text} />);
  expect(container.textContent).toBe(text);
  const kept = [...container.querySelectorAll("span > span")].map((part) => part.textContent);
  expect(kept).toEqual(expect.arrayContaining([`add ${sign}`, `KEY' ${sign}`]));
});

it("keeps a quote that stands alone with the word before it", () => {
  const text = "ss -lntp | grep -E ':(8790|8989|5432|6432|6380|5050) ' && true";
  const { container } = render(<CommandText text={text} />);
  expect(container.textContent).toBe(text);
  expect([...container.querySelectorAll("span > span")].map((part) => part.textContent)).toContain("':(8790|8989|5432|6432|6380|5050) '");
});

it.each([
  ["RESTIC_REPOSITORY_FILE=/etc/redgres-offhost/repository", ["RESTIC_REPOSITORY_FILE=", "/etc/", "redgres-offhost/", "repository"]],
  ["'/^REDGRES_POSTGRES_(PUBLIC_HOST|DIRECT_PORT)=/d'", ["'/^REDGRES_POSTGRES_(", "PUBLIC_HOST|", "DIRECT_PORT)=", "/d'"]],
  ["postgresql://USER:PASSWORD@HOST:5432/DATABASE?sslmode=require';", ["postgresql://USER:", "PASSWORD@", "HOST:", "5432/", "DATABASE?", "sslmode=", "require';"]],
])("breaks %s only between its names", (word, names) => {
  const { container } = render(<CommandText text={`run ${word}`} />);
  expect(container.textContent).toBe(`run ${word}`);
  expect([...container.querySelectorAll("span > span > span")].map((name) => name.textContent)).toEqual(names);
});
