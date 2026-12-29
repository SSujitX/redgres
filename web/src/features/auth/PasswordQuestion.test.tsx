import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { apiRequest } from "../../api/client";
import PasswordQuestion from "./PasswordQuestion";

const reveal = "/api/v1/redis/users/worker/reveal";
const needed = { error: { code: "password_needed", message: "Type your password again." } };

/** A server that shows a password only after the owner password, which is "right". */
function server(confirm: (password: string) => [number, unknown, Record<string, string>?]) {
  const asked: string[] = [];
  let proved = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      asked.push(url);
      if (url === "/api/v1/auth/confirm") {
        expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("token");
        const [status, body, headers] = confirm(JSON.parse(String(init.body)).owner_password);
        proved = status === 204;
        return new Response(status === 204 ? null : JSON.stringify(body), { status, headers });
      }
      return proved ? Response.json({ password: "saved" }) : Response.json(needed, { status: 403 });
    }),
  );
  return asked;
}

const takes = (password: string): [number, unknown] =>
  password === "right" ? [204, null] : [403, { error: { code: "reauth_required", message: "The password is wrong." } }];

function type(password: string) {
  fireEvent.change(screen.getByLabelText("Your Redgres password"), { target: { value: password } });
  fireEvent.click(screen.getByRole("button", { name: "Continue" }));
}

const ask = (signal?: AbortSignal) => apiRequest<{ password?: string }>(reveal, { method: "POST", csrf: "token", signal });

afterEach(() => vi.unstubAllGlobals());

it("asks once, and the request goes on by itself", async () => {
  const asked = server(takes);
  render(<PasswordQuestion csrf="token" />);
  const both = Promise.all([ask(), ask()]);
  expect(await screen.findByRole("dialog", { name: "Type your password again" })).toBeVisible();
  await waitFor(() => expect(asked).toHaveLength(2));
  type("wrong");
  expect(await screen.findByRole("alert")).toHaveTextContent("The password is wrong.");
  expect(screen.getByLabelText("Your Redgres password")).toHaveValue("");
  type("right");
  expect((await act(() => both)).map((answer) => answer.body.password)).toEqual(["saved", "saved"]);
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(asked.filter((url) => url === reveal)).toHaveLength(4);
});

it("leaves the refusal to the page when the owner cancels, and asks again the next time", async () => {
  server(takes);
  render(<PasswordQuestion csrf="token" />);
  for (let time = 0; time < 2; time++) {
    const answer = ask();
    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
    expect((await answer).status).toBe(403);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  }
});

it("closes when the page that asked is gone", async () => {
  server(takes);
  render(<PasswordQuestion csrf="token" />);
  const page = new AbortController();
  const answer = ask(page.signal);
  await screen.findByRole("dialog");
  act(() => page.abort());
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect((await answer).status).toBe(403);
});

it("waits after too many wrong passwords", async () => {
  server(() => [429, { error: { code: "rate_limited", message: "Too many wrong passwords." } }, { "Retry-After": "60" }]);
  render(<PasswordQuestion csrf="token" />);
  void ask();
  await screen.findByRole("dialog");
  type("wrong");
  expect(await screen.findByRole("alert")).toHaveTextContent("1:00 minutes");
  expect(screen.getByRole("button", { name: "Continue" })).toBeDisabled();
});

it("does not ask outside the console", async () => {
  server(takes);
  expect((await ask()).status).toBe(403);
});
