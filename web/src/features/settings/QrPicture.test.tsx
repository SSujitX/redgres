import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import QrPicture from "./QrPicture";

it("draws each run of dark squares, with room around the whole for the camera", () => {
  render(<QrPicture rows={["1101", "0000", "0111"]} label="code" />);
  const picture = screen.getByRole("img", { name: "code" });
  expect(picture).toHaveAttribute("viewBox", "0 0 11 11");
  expect(picture.querySelector("path")).toHaveAttribute("d", "M4 4h2v1h-2zM7 4h1v1h-1zM5 6h3v1h-3z");
});
