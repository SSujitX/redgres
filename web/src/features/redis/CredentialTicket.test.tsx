import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import CredentialTicket from "./CredentialTicket";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document, "execCommand");
});

const credential = { username: "project_a", password: "canary-ticket-password" };

function closeTab(): boolean {
  const event = new Event("beforeunload", { cancelable: true });
  window.dispatchEvent(event);
  return event.defaultPrevented;
}

describe("CredentialTicket", () => {
  it("moves focus to its heading", () => {
    render(<CredentialTicket credential={credential} onDismiss={() => {}} />);
    expect(screen.getByRole("heading", { name: "This password is shown once. Copy it now." })).toHaveFocus();
  });

  it("warns before the tab closes only while a one-time password is shown", () => {
    const { unmount } = render(<CredentialTicket credential={credential} onDismiss={() => {}} />);
    expect(closeTab()).toBe(true);
    unmount();
    expect(closeTab()).toBe(false);

    render(<CredentialTicket credential={credential} onDismiss={() => {}} kind="postgres" />);
    expect(closeTab()).toBe(false);
  });

  it("confirms a copy without repeating the value", async () => {
    const writeText = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...window.navigator, clipboard: { writeText } });
    render(<CredentialTicket credential={credential} onDismiss={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "Copy password" }));
    expect(await screen.findByRole("status")).toHaveTextContent(/^Password copied\.$/);
    expect(writeText).toHaveBeenCalledWith("canary-ticket-password");
  });

  it("says so when the browser blocks the copy, and keeps the password visible", async () => {
    vi.stubGlobal("navigator", { ...window.navigator, clipboard: undefined });
    Object.defineProperty(document, "execCommand", { configurable: true, value: () => false });
    render(<CredentialTicket credential={credential} onDismiss={() => {}} />);
    fireEvent.click(screen.getByRole("button", { name: "Copy password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The browser blocked the copy.");
    expect(screen.getByText("canary-ticket-password")).toBeInTheDocument();
  });
});
