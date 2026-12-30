import { render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import type { Finding } from "../../api/status";
import FindingsList from "./FindingsList";

const ago = (hours: number) => new Date(Date.now() - hours * 60 * 60 * 1000).toISOString();

it.each<[string, Finding, string]>([
  [
    "a late backup says once for how long there was none",
    { id: "backup", level: "look", since: ago(9), params: { reason: "late", at: ago(50) } },
    "There has been no backup for 2 days.",
  ],
  [
    "one that failed says since when",
    { id: "backup", level: "look", since: ago(9), params: { reason: "failed" } },
    "The last backup did not work. For 9 hours.",
  ],
  [
    "a late copy says when the last one arrived",
    { id: "copy", level: "look", since: ago(2), params: { reason: "late", at: ago(9 * 24) } },
    "The newest backups have no copy outside of this server. The last copy arrived 9 days ago.",
  ],
  [
    "a certificate says when it ran out, and not when the warning began",
    { id: "certificate", level: "serious", since: ago(23 * 24), params: { at: ago(3) } },
    "The certificate of the databases has run out. Programs that check it refuse to connect. It ran out 3 hours ago.",
  ],
  [
    "one that still works says only in how many days it runs out",
    { id: "certificate", level: "look", since: ago(9 * 24), params: { count: 12, at: ago(-12.5 * 24) } },
    "The certificate of the databases runs out in 12 days, and no newer one is in use. Programs that check it then refuse to connect.",
  ],
  [
    "a wrong one says since when",
    { id: "certificate", level: "serious", since: ago(9), params: { reason: "no_tls" } },
    "The databases do not encrypt connections. Programs that ask for encryption cannot connect. For 9 hours.",
  ],
  [
    "the locks say whose they are",
    { id: "locks", level: "serious", since: ago(1), params: { percent: 96, database: "shop", user: "app_shop" } },
    "The room for locks in PostgreSQL is 96% used. All databases share it. When it is used up, every website gets errors. The user app_shop holds the most, in shop. For 1 hour.",
  ],
  [
    "refused sign-ins are over when they stop",
    { id: "sign_ins_refused", level: "look", since: ago(21), params: { count: 16, at: ago(20) } },
    "16 sign-ins to the console were refused within one hour. 20 hours ago.",
  ],
  [
    "the updates of today have not been waiting for weeks",
    { id: "updates", level: "look", since: ago(15 * 24), params: { count: 41, security: 3 } },
    "41 updates are waiting, 3 of them for security. There have been updates to install for 15 days.",
  ],
])("%s", (_, finding, text) => {
  render(<FindingsList findings={[finding]} onNavigate={vi.fn()} onOpenSettings={vi.fn()} onOpenUpdates={vi.fn()} />);
  expect(screen.getByRole("listitem").querySelector("p")!.textContent!.replaceAll("\u00a0", " ")).toBe(text);
});

it("says when somebody typed the password, and not for how long", () => {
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
  expect(screen.getByRole("listitem").querySelector("p")!.textContent).toBe("Somebody typed your right password and did not get past the code. 3 hours ago.");
  screen.getByRole("button", { name: "Settings" }).click();
  expect(openSettings).toHaveBeenCalledWith("account");
});
