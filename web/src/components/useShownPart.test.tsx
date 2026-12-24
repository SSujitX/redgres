import { useRef } from "react";
import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { useShownPart } from "./useShownPart";

function Page({ arrived }: { arrived: number }) {
  const ref = useRef<HTMLElement | null>(null);
  useShownPart(ref, "records", 1, arrived);
  return (
    <article ref={ref}>
      <h1>Settings</h1>
      <h2 id="records" tabIndex={-1}>
        Records
      </h2>
    </article>
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(Element.prototype, "scrollIntoView");
});

it.each([
  ["the page has not moved", 300, 480, 2],
  ["the browser has moved it along", 780, 0, 2],
  ["the owner has scrolled", 900, -600, 1],
])("brings the part up again when more has loaded, unless the owner has scrolled: %s", (_, scrollY, top, times) => {
  const scrolled = vi.fn();
  Element.prototype.scrollIntoView = scrolled;
  vi.stubGlobal("scrollY", 300);
  const view = render(<Page arrived={0} />);
  const heading = screen.getByRole("heading", { name: "Records" });
  expect(heading).toHaveFocus();
  expect(scrolled).toHaveBeenCalledTimes(1);

  vi.stubGlobal("scrollY", scrollY);
  heading.getBoundingClientRect = () => ({ top }) as DOMRect;
  view.rerender(<Page arrived={1} />);
  expect(scrolled).toHaveBeenCalledTimes(times);
});
