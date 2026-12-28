import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import FindingsList from "./FindingsList";

it("says when somebody typed the password, and not for how long", () => {
  const ago = (hours: number) => new Date(Date.now() - hours * 60 * 60 * 1000).toISOString();
  const openSettings = vi.fn();
  render(
    <FindingsList
      findings={[{ id: "password_known", level: "look", since: ago(5), params: { address: "203.0.113.9", count: 2, at: ago(3) } }]}
      onNavigate={vi.fn()}
      onOpenSettings={openSettings}
      onOpenUpdates={vi.fn()}
    />,
  );
  expect(screen.getByRole("heading", { name: "Needs a look" })).toBeInTheDocument();
  expect(screen.getByRole("listitem").querySelector("p")!.textContent).toBe(
    "Somebody typed your right password and did not get past the code. 3 hours ago.",
  );
  screen.getByRole("button", { name: "Settings" }).click();
  expect(openSettings).toHaveBeenCalledWith("account");
});
