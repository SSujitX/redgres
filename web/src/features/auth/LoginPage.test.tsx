import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import LoginPage from "./LoginPage";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("LoginPage", () => {
  it("starts at the username, keeps focus while it signs in, and returns to the password after a refusal", async () => {
    let answer: (response: Response) => void = () => {};
    const fetchMock = vi.fn(() => new Promise<Response>((resolve) => (answer = resolve)));
    vi.stubGlobal("fetch", fetchMock);
    render(<LoginPage onSuccess={() => {}} />);
    expect(screen.getByLabelText("Username")).toHaveFocus();
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "wrong" } });
    const button = screen.getByRole("button", { name: "Sign in" });
    button.focus();
    fireEvent.click(button);
    expect(button).toBeEnabled();
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveFocus();
    fireEvent.click(button);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    answer(
      new Response(JSON.stringify({ error: { code: "unauthorized", message: "Invalid username or password." } }), {
        status: 401,
        headers: { "Content-Type": "application/json" },
      }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("Invalid username or password.");
    await waitFor(() => expect(screen.getByLabelText("Password")).toHaveFocus());
  });

  it("says what to do when the server has no room for the sign-in", async () => {
    const full = "The server cannot write its own records, most often because its disk is full. Make room on it as root, then try again.";
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => Response.json({ error: { code: "dependency_unavailable", message: full } }, { status: 503 })),
    );
    render(<LoginPage onSuccess={() => {}} />);
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: "right" } });
    fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect((await screen.findByRole("alert")).textContent).toBe(full);
  });
});
