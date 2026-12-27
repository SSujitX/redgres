import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { parseSignInBefore } from "../../api/auth";
import { LastSignIn, PasswordKnown } from "./LastSignIn";

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-28T10:00:00Z"));
});
afterEach(() => vi.useRealTimers());

const last = { at: "2026-12-27T18:10:02Z", address: "203.0.113.7", failed: 3, hadPassword: 0 };
const line = () => document.querySelector("p")!.textContent!.replaceAll("\u00a0", " ");

it("says when and from where the last sign-in was, and how many failed since", () => {
  const onNavigate = vi.fn();
  const { rerender } = render(<LastSignIn last={last} onNavigate={onNavigate} />);
  expect(line()).toBe("Last sign-in: yesterday, 18:10 UTC, from 203.0.113.7, 3 failed since then. Audit");
  fireEvent.click(screen.getByRole("button", { name: "Audit" }));
  expect(onNavigate).toHaveBeenCalledWith("audit");
  rerender(<LastSignIn last={{ ...last, failed: 0, address: "127.0.0.1" }} onNavigate={onNavigate} />);
  expect(line()).toBe("Last sign-in: yesterday, 18:10 UTC, from the server itself, as through SSH. Audit");
});

it("says that somebody has the password", () => {
  const onChangePassword = vi.fn();
  const { rerender } = render(<PasswordKnown last={{ ...last, hadPassword: 2 }} onChangePassword={onChangePassword} />);
  expect(line()).toBe(
    "Since your last sign-in somebody typed your right password and did not get past the code, 2 times. If that was not you, change your password.",
  );
  rerender(<PasswordKnown last={{ ...last, hadPassword: 1 }} onChangePassword={onChangePassword} />);
  expect(line()).toContain("did not get past the code, once.");
  fireEvent.click(screen.getByRole("button", { name: "change your password" }));
  expect(onChangePassword).toHaveBeenCalled();
});

it("takes only an answer that is whole", () => {
  expect(parseSignInBefore({ at: last.at, address: last.address, failed: 3, had_password: 0 })).toEqual(last);
  expect(parseSignInBefore({ at: last.at, address: "", failed: -1, had_password: "2" })).toEqual({ at: last.at, address: "", failed: 0, hadPassword: 0 });
  for (const nothing of [null, undefined, "x", [], { at: last.at }, { address: "x" }]) {
    expect(parseSignInBefore(nothing)).toBeNull();
  }
});
