import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { showBelowTheBar, showOpened } from "./showOpened";

const scrollTo = vi.fn();
const intoView = vi.fn();

/** A sheet in its place, whose end is at `bottom` from the top of the window. */
function sheet(bottom: number): HTMLElement {
  const place = document.body.appendChild(document.createElement("div"));
  place.className = "sheet-place";
  const node = place.appendChild(document.createElement("section"));
  node.getBoundingClientRect = () => ({ bottom }) as DOMRect;
  node.scrollIntoView = intoView;
  return node;
}

beforeEach(() => {
  vi.stubGlobal("innerHeight", 800);
  vi.stubGlobal("scrollY", 300);
  vi.stubGlobal("scrollTo", scrollTo);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
  document.body.replaceChildren();
});

it("goes to the top of the page when all of the part fits there, wherever the page stands", () => {
  const short = sheet(500);
  showOpened(short);
  expect(scrollTo).toHaveBeenCalledWith(0, 0);
  expect(intoView).not.toHaveBeenCalled();
  expect(short.parentElement).not.toHaveAttribute("data-room");
});

it("puts a part that does not fit there below the top bar, with room below it", () => {
  const long = sheet(501);
  showOpened(long);
  expect(intoView).toHaveBeenCalledWith({ block: "start", behavior: "auto" });
  expect(scrollTo).not.toHaveBeenCalled();
  expect(long.parentElement).toHaveAttribute("data-room");
});

it("puts a part below the top bar however short it is, when nobody knows yet how long it gets", () => {
  const short = sheet(100);
  showBelowTheBar(short, "smooth");
  expect(intoView).toHaveBeenCalledWith({ block: "start", behavior: "smooth" });
  expect(short.parentElement).toHaveAttribute("data-room");
});
