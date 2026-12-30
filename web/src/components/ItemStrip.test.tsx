import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import ItemStrip from "./ItemStrip";

it("leads back to the list and to the others in it", () => {
  const onBack = vi.fn();
  const onSelect = vi.fn();
  const { rerender } = render(<ItemStrip label="Databases" back="All databases" names={["shop", "crm"]} selected="shop" onBack={onBack} onSelect={onSelect} />);
  expect(screen.getByRole("navigation", { name: "Databases" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "shop" })).toHaveAttribute("aria-current", "true");
  fireEvent.click(screen.getByRole("button", { name: "shop" }));
  expect(onSelect).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "crm" }));
  expect(onSelect).toHaveBeenCalledExactlyOnceWith("crm");
  fireEvent.click(screen.getByRole("button", { name: "All databases" }));
  expect(onBack).toHaveBeenCalledOnce();
  // The only one says its name below, so the strip does not repeat it.
  rerender(<ItemStrip label="Databases" back="All databases" names={["shop"]} selected="shop" onBack={onBack} onSelect={onSelect} />);
  expect(screen.queryByRole("button", { name: "shop" })).not.toBeInTheDocument();
});

it("is one Tab stop, and the arrow keys move between the names", () => {
  render(<ItemStrip label="Databases" back="All databases" names={["crm", "shop", "wiki"]} selected="shop" onBack={() => {}} onSelect={() => {}} />);
  const strip = within(screen.getByRole("toolbar", { name: "Databases" }));
  const name = (text: string) => strip.getByRole("button", { name: text });
  const shown = vi.fn();
  name("wiki").scrollIntoView = shown;
  expect(["crm", "shop", "wiki"].map((text) => name(text).tabIndex)).toEqual([-1, 0, -1]);
  name("shop").focus();
  fireEvent.keyDown(name("shop"), { key: "ArrowRight" });
  expect(name("wiki")).toHaveFocus();
  expect(shown).toHaveBeenCalledOnce();
  fireEvent.keyDown(name("wiki"), { key: "ArrowRight" });
  expect(name("wiki")).toHaveFocus();
  fireEvent.keyDown(name("wiki"), { key: "Home" });
  expect(name("crm")).toHaveFocus();
});

it("puts the open name in the middle, and a name longer than the strip at its start", () => {
  const box = (left: number, width: number) => ({ left, width }) as DOMRect;
  const widths = { short: 100, long: 700 };
  const at = vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    const name = this.textContent as keyof typeof widths;
    return this.classList.contains("strip-name") ? box(1000, widths[name]) : box(200, 400);
  });
  const strip = (selected: string) => (
    <ItemStrip key={selected} label="Databases" back="All" names={["short", "long"]} selected={selected} onBack={() => {}} onSelect={() => {}} />
  );
  const { rerender } = render(strip("short"));
  // From 1000 to the middle of 200 to 600.
  expect(screen.getByRole("toolbar").scrollLeft).toBe(650);
  rerender(strip("long"));
  // To 236, where the fade at the edge ends.
  expect(screen.getByRole("toolbar").scrollLeft).toBe(764);
  at.mockRestore();
});

it("has the names around the open one, and not hundreds", () => {
  const names = Array.from({ length: 500 }, (_, index) => `shop_${String(index).padStart(3, "0")}`);
  const strip = (selected: string) => (
    <ItemStrip label="Databases" back="All databases" names={names} selected={selected} onBack={() => {}} onSelect={() => {}} />
  );
  const shown = () =>
    within(screen.getByRole("toolbar", { name: "Databases" }))
      .getAllByRole("button")
      .map((button) => button.textContent);
  const { rerender } = render(strip("shop_250"));
  expect(shown()).toHaveLength(101);
  expect([shown()[0], shown()[100]]).toEqual(["shop_200", "shop_300"]);
  rerender(strip("shop_499"));
  expect(shown().at(-1)).toBe("shop_499");
  rerender(strip("shop_000"));
  expect(shown()[0]).toBe("shop_000");
});
