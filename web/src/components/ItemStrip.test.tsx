import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import ItemStrip from "./ItemStrip";

it("leads back to the list and to the others in it", () => {
  const onBack = vi.fn();
  const onSelect = vi.fn();
  const { rerender } = render(
    <ItemStrip label="Databases" back="All databases" names={["shop", "crm"]} selected="shop" onBack={onBack} onSelect={onSelect} />,
  );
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
