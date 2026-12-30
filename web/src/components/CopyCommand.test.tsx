import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import CopyCommand from "./CopyCommand";

afterEach(() => vi.unstubAllGlobals());

it("says when it copied, and when the browser refused", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", Object.create(navigator, { clipboard: { value: { writeText } } }));
  render(<CopyCommand text="ssh root@SERVER" label="Copy the SSH command" />);
  const button = screen.getByRole("button", { name: "Copy the SSH command" });
  fireEvent.click(button);
  await waitFor(() => expect(button).toHaveTextContent("Copied"));
  // Whoever says what stands on a button to press it has to find these words in its name.
  expect(button).toHaveAccessibleName("Copy the SSH command: Copied");
  expect(writeText).toHaveBeenCalledWith("ssh root@SERVER");

  writeText.mockRejectedValue(new Error("blocked"));
  fireEvent.click(button);
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("The browser did not allow copying. Select the text and copy it."));
  expect(button).toHaveTextContent("Copy");
});
