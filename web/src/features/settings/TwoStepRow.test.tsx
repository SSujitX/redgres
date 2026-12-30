import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { TwoStep } from "../../api/auth";
import TwoStepRow from "./TwoStepRow";
import { useTwoStep } from "./useTwoStep";

type Answer = [status: number, body?: unknown];
type Sent = { path: string; body: unknown };

/** The server did it, and the answer never came. */
const lost = 0;
const codes = Array.from({ length: 10 }, (_, index) => `aaaa-bbbb-cccc-${String(index).padStart(4, "2")}`);
const refused = (code: string, message: string) => ({ error: { code, message } });

function Row() {
  return <TwoStepRow csrf="token" answer={useTwoStep()} onSelectArticle={() => {}} />;
}

/** The server: what it says about the second step now, and its answers to what is done, in their order. */
function open(state: TwoStep, ...answers: Answer[]) {
  const server = { state, sent: [] as Sent[] };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method !== "POST") {
        return Response.json(server.state);
      }
      expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("token");
      server.sent.push({ path: url.replace("/api/v1/auth/two-step/", ""), body: JSON.parse(String(init.body)) });
      const [status, body] = answers.shift()!;
      if (status === lost) {
        throw new TypeError("Failed to fetch");
      }
      return new Response(body === undefined ? null : JSON.stringify(body), { status });
    }),
  );
  render(<Row />);
  return server;
}

const off: TwoStep = { on: false, since: null, recovery_codes_left: 0 };
const on: TwoStep = { on: true, since: "2026-12-20T09:00:00Z", recovery_codes_left: 9 };
const start = { key: "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP", address: "otpauth://totp/Redgres", qr: ["101", "010", "111"] };

const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string) => fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name }));

let written: string[];
beforeEach(() => {
  written = [];
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: async (text: string) => void written.push(text) } });
});
afterEach(() => vi.unstubAllGlobals());

it("turns the second step on: the password, the key, a code, and the recovery codes once", async () => {
  const server = open(off, [200, start], [403, refused("code_wrong", "This code does not fit.")], [200, { recovery_codes: codes }]);
  fireEvent.click(await screen.findByRole("button", { name: "Turn on" }));
  type("Your Redgres password", "secret");
  press("Continue");

  expect(await screen.findByRole("img", { name: "QR code with the key for your app" })).toBeVisible();
  expect(screen.getByText("JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP")).toBeVisible();
  expect(screen.getByRole("link", { name: "Open in an app on this device" })).toHaveAttribute("href", start.address);
  fireEvent.click(screen.getByRole("button", { name: "Copy the key" }));
  await waitFor(() => expect(written).toEqual([start.key]));

  type("Code from your app", "111111");
  press("Turn on");
  expect(await screen.findByRole("alert")).toHaveTextContent("This code does not fit.");
  type("Code from your app", "123456");
  press("Turn on");

  const dialog = await screen.findByRole("dialog", { name: "The second step is on" });
  expect(
    within(dialog)
      .getAllByRole("listitem")
      .map((item) => item.textContent),
  ).toEqual(codes);
  expect(screen.queryByText(/JBSW/)).not.toBeInTheDocument();
  // Nothing of them was kept, so closing asks first.
  press("Done");
  expect(await screen.findByText(/^These codes are shown only once\./)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Back to the codes" }));
  fireEvent.click(screen.getByRole("button", { name: "Copy all codes" }));
  await waitFor(() => expect(written[1]).toBe(codes.join("\n")));
  server.state = { ...on, recovery_codes_left: 10 };
  press("Done");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(await screen.findByText(/^On since 20 Dec 2026\..*10 recovery codes left/)).toBeVisible();
  expect(server.sent).toEqual([
    { path: "start", body: { owner_password: "secret" } },
    { path: "on", body: { code: "111111" } },
    { path: "on", body: { code: "123456" } },
  ]);
});

it("saves the recovery codes as a file that says what they are for", async () => {
  open(on, [200, { recovery_codes: codes }]);
  let file: Blob | null = null;
  vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: (blob: Blob) => ((file = blob), "blob:x"), revokeObjectURL: () => {} }));
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  fireEvent.click(await screen.findByRole("button", { name: "New recovery codes" }));
  type("Code from your app", "123456");
  type("Your Redgres password", "secret");
  press("Make new codes");
  fireEvent.click(await screen.findByRole("button", { name: "Save as a file" }));
  expect(click).toHaveBeenCalledOnce();
  const text = await new Promise((resolve) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result);
    reader.readAsText(file!);
  });
  expect(text).toContain("Recovery codes of Redgres on localhost");
  expect(text).toContain(codes.join("\n"));
  press("Done");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  click.mockRestore();
});

it("turns it off with the password and a code, and clears both after a refusal", async () => {
  const server = open(on, [403, refused("reauth_required", "The password is wrong.")], [204]);
  fireEvent.click(await screen.findByRole("button", { name: "Turn off" }));
  const button = within(screen.getByRole("dialog")).getByRole("button", { name: "Turn off" });
  type("Your Redgres password", "wrong");
  expect(button).toBeDisabled();
  type("Code from your app", "123456");
  fireEvent.click(button);
  expect(await screen.findByRole("alert")).toHaveTextContent("The password is wrong.");
  expect(screen.getByLabelText("Your Redgres password")).toHaveValue("");
  expect(screen.getByLabelText("Code from your app")).toHaveValue("");

  fireEvent.click(screen.getByRole("button", { name: "Phone gone? Use a recovery code" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  type("Recovery code", codes[0]);
  type("Your Redgres password", "secret");
  server.state = off;
  fireEvent.click(button);
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(await screen.findByRole("button", { name: "Turn on" })).toBeVisible();
  // The button that was pressed is gone, so the row has the focus.
  expect(screen.getByRole("button", { name: "Turn on" }).closest('[tabindex="-1"]')).toHaveFocus();
  expect(server.sent[1]).toEqual({ path: "off", body: { owner_password: "secret", code: codes[0] } });
});

it("finds out that the second step is on when the answer to it was lost", async () => {
  const server = open(off, [200, start], [lost], [409, refused("conflict", "The second step is on already. If you got no recovery codes, make new ones.")]);
  fireEvent.click(await screen.findByRole("button", { name: "Turn on" }));
  type("Your Redgres password", "secret");
  press("Continue");
  await screen.findByRole("img", { name: "QR code with the key for your app" });
  server.state = { ...on, recovery_codes_left: 10 };
  type("Code from your app", "123456");
  press("Turn on");
  expect(await screen.findByRole("alert")).toHaveTextContent("the second step may be on already. Close this and look.");
  type("Code from your app", "654321");
  press("Turn on");
  await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("The second step is on already."));
  press("Cancel");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(await screen.findByRole("button", { name: "New recovery codes" })).toBeVisible();
  expect(screen.queryByRole("button", { name: "Turn on" })).not.toBeInTheDocument();
});

it("puts new recovery codes first when few are left", async () => {
  open({ ...on, recovery_codes_left: 0 });
  expect(await screen.findByText(/No recovery code is left\.$/)).toBeVisible();
  expect(screen.getByRole("button", { name: "New recovery codes" })).toHaveClass("primary-button");
});

it("changes nothing on the page after Cancel, and gives the focus back", async () => {
  const server = open(off);
  fireEvent.click(await screen.findByRole("button", { name: "Turn on" }));
  press("Cancel");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(screen.getByRole("button", { name: "Turn on" })).toHaveFocus();
  expect(server.sent).toEqual([]);
});
