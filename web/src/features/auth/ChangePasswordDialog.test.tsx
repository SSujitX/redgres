import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import ChangePasswordDialog from "./ChangePasswordDialog";

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const csrf = "c".repeat(64);

function fill(current: string, next: string, confirm: string) {
  fireEvent.change(screen.getByLabelText("Current password"), { target: { value: current } });
  fireEvent.change(screen.getByLabelText("New password"), { target: { value: next } });
  fireEvent.change(screen.getByLabelText("Confirm new password"), { target: { value: confirm } });
}

describe("ChangePasswordDialog", () => {
  it("submits with CSRF and reports success", async () => {
    const onSuccess = vi.fn();
    const fetchMock = vi.fn(async (input: RequestInfo, init?: RequestInit) => {
      expect(String(input)).toBe("/api/v1/auth/password");
      expect(init?.method).toBe("POST");
      expect(init?.credentials).toBe("same-origin");
      expect(new Headers(init?.headers).get("X-CSRF-Token")).toBe(csrf);
      expect(JSON.parse(String(init?.body))).toEqual({
        current_password: "old-secret-password",
        new_password: "new-secret-password",
      });
      return jsonResponse(200, { ok: true, terminal: "unchanged", request_id: "r1" });
    });
    vi.stubGlobal("fetch", fetchMock);

    render(<ChangePasswordDialog csrf={csrf} onClose={() => {}} onSuccess={onSuccess} />);
    expect(screen.getByRole("button", { name: "Change password" })).toBeDisabled();
    fill("old-secret-password", "new-secret-password", "new-secret-password");
    fireEvent.click(screen.getByRole("button", { name: "Change password" }));

    await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1));
    expect(onSuccess).toHaveBeenCalledWith(expect.objectContaining({ terminal: "unchanged" }));
  });

  it("shows current-password error on reauth_required", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(403, { error: { code: "reauth_required", message: "Current password is incorrect" }, request_id: "r1" }),
    );
    vi.stubGlobal("fetch", fetchMock);

    render(<ChangePasswordDialog csrf={csrf} onClose={() => {}} onSuccess={() => {}} />);
    fill("wrong", "new-secret-password", "new-secret-password");
    fireEvent.click(screen.getByRole("button", { name: "Change password" }));

    expect(await screen.findByText("Current password is incorrect.")).toBeInTheDocument();
  });

  it("shows weak-new error on validation failure", async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(422, { error: { code: "validation_error", fields: { new_password: "too_weak" } }, request_id: "r1" }),
    );
    vi.stubGlobal("fetch", fetchMock);

    render(<ChangePasswordDialog csrf={csrf} onClose={() => {}} onSuccess={() => {}} />);
    fill("old-secret-password", "administrator-1", "administrator-1");
    fireEvent.click(screen.getByRole("button", { name: "Change password" }));

    expect(await screen.findByText("Use at least 15 characters, and not your username.")).toBeInTheDocument();
    expect(screen.getByLabelText("New password")).toBeInvalid();
    fireEvent.change(screen.getByLabelText("New password"), { target: { value: "another-long-password" } });
    expect(screen.queryByText("Use at least 15 characters, and not your username.")).not.toBeInTheDocument();
  });

  it("says that a password is too short once its field is left", () => {
    render(<ChangePasswordDialog csrf={csrf} onClose={() => {}} onSuccess={() => {}} />);
    expect(screen.getByLabelText("New password")).toHaveAccessibleDescription("At least 15 characters.");
    fill("old-secret-password", "short", "short");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Change password" })).toBeDisabled();
    fireEvent.blur(screen.getByLabelText("New password"));
    expect(screen.getByRole("alert")).toHaveTextContent("Use at least 15 characters.");
    expect(screen.getByLabelText("New password")).toBeInvalid();
  });

  it("names a different confirmation as soon as it differs, and cannot be sent", () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);

    render(<ChangePasswordDialog csrf={csrf} onClose={() => {}} onSuccess={() => {}} />);
    fill("old-secret-password", "new-secret-password", "new-secret");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    fireEvent.blur(screen.getByLabelText("Confirm new password"));
    expect(screen.getByRole("alert")).toHaveTextContent("The two passwords do not match.");
    fill("old-secret-password", "new-secret-password", "new-secret-password");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    fill("old-secret-password", "new-secret-password", "different-secret");
    expect(screen.getByLabelText("Confirm new password")).toHaveAccessibleDescription("The two passwords do not match.");
    const send = screen.getByRole("button", { name: "Change password" });
    expect(send).toBeDisabled();
    fireEvent.submit(send.closest("form")!);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("closes with Escape, but not while the password is being changed", async () => {
    let answer: (response: Response) => void = () => {};
    vi.stubGlobal("fetch", vi.fn(() => new Promise<Response>((resolve) => (answer = resolve))));
    const onClose = vi.fn();
    render(<ChangePasswordDialog csrf={csrf} onClose={onClose} onSuccess={() => {}} />);
    fill("wrong", "new-secret-password", "new-secret-password");
    fireEvent.click(screen.getByRole("button", { name: "Change password" }));
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).not.toHaveBeenCalled();
    answer(jsonResponse(403, { error: { code: "reauth_required", message: "no" }, request_id: "r1" }));
    expect(await screen.findByText("Current password is incorrect.")).toBeInTheDocument();
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
