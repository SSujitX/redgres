import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import CredentialTicket from "./CredentialTicket";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document, "execCommand");
});

const credential = { username: "project_a", password: "canary-ticket-password" };
const once = { ...credential, oneTime: true };

function closeTab(): boolean {
  const event = new Event("beforeunload", { cancelable: true });
  window.dispatchEvent(event);
  return event.defaultPrevented;
}

describe("CredentialTicket", () => {
  it("moves focus to its heading", () => {
    render(<CredentialTicket credential={once} onDismiss={() => {}} />);
    expect(screen.getByRole("heading", { name: "This password is shown once. Copy it now." })).toHaveFocus();
  });

  it("does not call a saved Redis password one that is shown once", () => {
    render(<CredentialTicket credential={credential} onDismiss={() => {}} />);
    expect(screen.getByRole("heading", { name: "Connect as project_a" })).toHaveFocus();
    expect(screen.getByText("Redgres can show this password again from the encrypted vault.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Done" })).toBeInTheDocument();
  });

  it("warns before the tab closes only while a one-time password is shown", () => {
    const { unmount } = render(<CredentialTicket credential={once} onDismiss={() => {}} />);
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
    expect(await screen.findByRole("alert")).toHaveTextContent("The browser did not allow copying. Select the");
    expect(screen.getByText("canary-ticket-password")).toBeInTheDocument();
  });

  describe("with URLs", () => {
    const direct = "postgresql://project_a:canary-ticket-password@127.0.0.1:5432/a?sslmode=require";
    const pooled = "postgresql://project_a:canary-ticket-password@127.0.0.1:6432/a?sslmode=require";
    const labels = () => [...document.querySelectorAll("dt")].map((label) => label.textContent);

    it("puts the URLs before the user and the password, each with its own button", () => {
      render(
        <CredentialTicket
          kind="postgres"
          credential={{ ...credential, directUrl: direct, pooledUrl: pooled, reach: "network" }}
          onDismiss={() => {}}
        />,
      );
      expect(screen.getByRole("alertdialog", { name: "Connect as project_a" })).toBeInTheDocument();
      expect(labels()).toEqual(["Direct URL", "Pooled URL", "Username", "Password"]);
      expect(screen.getAllByRole("button", { name: /^Copy / }).map((button) => button.getAttribute("aria-label"))).toEqual([
        "Copy Direct URL",
        "Copy Pooled URL",
        "Copy username",
        "Copy password",
      ]);
      expect(screen.getByRole("group", { name: "Direct URL" })).toHaveTextContent(direct);
      expect(screen.queryByText(/on this server only/)).not.toBeInTheDocument();
    });

    it("says where URLs of this server work, and leads to where that can be changed", () => {
      const onElsewhere = vi.fn();
      render(
        <CredentialTicket
          kind="postgres"
          credential={{ ...credential, directUrl: direct, pooledUrl: pooled, reach: "server" }}
          onDismiss={() => {}}
          onElsewhere={onElsewhere}
        />,
      );
      expect(screen.getByText(/^These URLs work for programs on this server only\./)).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "open access" }));
      expect(onElsewhere).toHaveBeenCalledOnce();
    });

    it("sends Redis to the tunnel, because its port stays closed", () => {
      const onElsewhere = vi.fn();
      render(
        <CredentialTicket
          credential={{ ...credential, url: "redis://project_a:canary-ticket-password@127.0.0.1:6380/0", reach: "server" }}
          onDismiss={() => {}}
          onElsewhere={onElsewhere}
        />,
      );
      expect(labels()).toEqual(["URL", "Username", "Password"]);
      const note = screen.getByText(/^This URL works for programs on this server only\./);
      expect(note).not.toHaveTextContent("open access");
      fireEvent.click(within(note).getByRole("button", { name: "use an SSH tunnel" }));
      expect(onElsewhere).toHaveBeenCalledOnce();
    });

    it("counts a copied URL as a copied password, because it holds it", async () => {
      vi.stubGlobal("navigator", { ...window.navigator, clipboard: { writeText: vi.fn(async () => {}) } });
      render(
        <CredentialTicket
          credential={{ ...once, url: "redis://project_a:canary-ticket-password@127.0.0.1:6380/0" }}
          onDismiss={() => {}}
        />,
      );
      expect(closeTab()).toBe(true);
      fireEvent.click(screen.getByRole("button", { name: "Copy URL" }));
      expect(await screen.findByRole("status")).toHaveTextContent("URL copied.");
      expect(closeTab()).toBe(false);
    });
  });
});
