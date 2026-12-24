import { fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { expect, it } from "vitest";
import ValueField from "./ValueField";

function Field({ stored, placeholder }: { stored?: string | null; placeholder?: string }) {
  const [value, setValue] = useState<string | null | undefined>(undefined);
  return <ValueField name="city" type="text" nullable stored={stored} placeholder={placeholder} value={value} onChange={setValue} />;
}

const offered = () => screen.queryAllByRole("button").map((button) => button.textContent);
const inPlace = () => Array.from(document.querySelectorAll(".value-field-acts button"), (button) => button.textContent);

it("keeps the place of its buttons from the start, and offers each only when it does something", () => {
  render(<Field placeholder="NULL" />);
  // A place that is there already cannot push the field away with the first letter.
  expect(inPlace()).toEqual(["Clear", "Set to NULL"]);
  expect(offered()).toEqual([]);
  fireEvent.change(screen.getByLabelText(/^city/), { target: { value: "L" } });
  expect(offered()).toEqual(["Clear", "Set to NULL"]);
  fireEvent.click(screen.getByRole("button", { name: "Clear" }));
  expect(screen.getByLabelText(/^city/)).toHaveValue("");
  expect(offered()).toEqual([]);
});

it("offers Undo for a stored value that was changed, and NULL for one that is not NULL", () => {
  render(<Field stored="Lisbon" />);
  expect(offered()).toEqual(["Set to NULL"]);
  fireEvent.click(screen.getByRole("button", { name: "Set to NULL" }));
  expect(offered()).toEqual(["Undo"]);
  expect(inPlace()).toEqual(["Undo", "Set to NULL"]);
  fireEvent.click(screen.getByRole("button", { name: "Undo" }));
  expect(screen.getByLabelText(/^city/)).toHaveValue("Lisbon");
});
