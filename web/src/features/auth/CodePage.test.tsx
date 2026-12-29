import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { codeWrong } from "./codeWrong";
import LoginPage from "./LoginPage";

type Answer = [status: number, body: unknown, headers?: Record<string, string>];

const right: Answer = [200, { owner: { username: "admin" }, csrf_token: "c" }];
const refused = (code: string, message: string, fields?: Record<string, string>) => ({ error: { code, message, fields } });

/** The server, with what it answers to each code. */
function open(...codes: Answer[]) {
  const sent: [string, unknown][] = [];
  const onSuccess = vi.fn();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit) => {
      sent.push([url, JSON.parse(String(init.body))]);
      const [status, body, headers] = url === "/api/v1/auth/login" ? ([200, { step: "code" }] as Answer) : codes.shift()!;
      return Response.json(body, { status, headers });
    }),
  );
  render(<LoginPage onSuccess={onSuccess} />);
  return { sent, onSuccess };
}

async function password() {
  fireEvent.change(screen.getByLabelText("Username"), { target: { value: "admin" } });
  fireEvent.change(screen.getByLabelText("Password"), { target: { value: "the right one" } });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
  expect(await screen.findByRole("heading", { name: "Enter your code" })).toBeVisible();
}

function code(value: string, label = "Code from your app") {
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
}

afterEach(() => vi.unstubAllGlobals());

it("asks for the code after the right password, and signs in with it", async () => {
  const { sent, onSuccess } = open(right);
  await password();
  const field = screen.getByLabelText("Code from your app");
  expect(field).toHaveFocus();
  expect(field).toHaveAttribute("autocomplete", "one-time-code");
  expect(field).toHaveAttribute("inputmode", "numeric");
  const button = screen.getByRole("button", { name: "Sign in" });
  fireEvent.change(field, { target: { value: "12345" } });
  expect(button).toBeDisabled();
  code("123 456");
  await waitFor(() => expect(onSuccess).toHaveBeenCalledWith("admin", "c"));
  expect(sent).toEqual([
    ["/api/v1/auth/login", { username: "admin", password: "the right one" }],
    ["/api/v1/auth/login/code", { code: "123 456" }],
  ]);
});

it("takes a recovery code when the phone is gone", async () => {
  const { sent, onSuccess } = open(right);
  await password();
  fireEvent.click(screen.getByRole("button", { name: "Phone gone? Use a recovery code" }));
  const field = screen.getByLabelText("Recovery code");
  expect(field).toHaveAttribute("inputmode", "text");
  code("abcd-efgh-jkmn-pqrs", "Recovery code");
  await waitFor(() => expect(onSuccess).toHaveBeenCalled());
  expect(sent[1]).toEqual(["/api/v1/auth/login/code", { code: "abcd-efgh-jkmn-pqrs" }]);
});

it("says that a code was wrong and is ready for the next", async () => {
  const { onSuccess } = open([401, refused("code_wrong", "This code does not fit.")], right);
  await password();
  code("111111");
  expect(await screen.findByRole("alert")).toHaveTextContent("This code does not fit.");
  const field = screen.getByLabelText("Code from your app");
  await waitFor(() => expect(field).toHaveFocus());
  expect(field).toHaveValue("");
  // What was said about that code is over when the owner takes the other way.
  fireEvent.click(screen.getByRole("button", { name: "Phone gone? Use a recovery code" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Use the app" }));
  code("222222");
  await waitFor(() => expect(onSuccess).toHaveBeenCalled());
});

it("begins with the password again when the server forgot the first step", async () => {
  open([401, refused("sign_in_expired", "Enter your user name and password again.")]);
  await password();
  code("111111");
  expect(await screen.findByRole("alert")).toHaveTextContent("Enter your user name and password again.");
  expect(screen.getByLabelText("Username")).toHaveValue("admin");
  const field = screen.getByLabelText("Password");
  expect(field).toHaveValue("");
  expect(field).toHaveFocus();
});

it("says after the fifth wrong code what happened, with the clocks when they differ", async () => {
  open([401, refused("sign_in_expired", "This was the fifth wrong code. Enter your user name and password again.", { server_time: "2020-01-01T10:00:00Z" })]);
  await password();
  code("111111");
  expect(await screen.findByRole("alert")).toHaveTextContent(
    /^This was the fifth wrong code\. Enter your user name and password again\. The clock of the server says 1 Jan 2020, 10:00:00/,
  );
  expect(screen.getByLabelText("Password")).toHaveFocus();
});

it("goes back to the password without a message when the owner wants that", async () => {
  open();
  await password();
  fireEvent.click(screen.getByRole("button", { name: "Start again" }));
  expect(screen.getByLabelText("Password")).toHaveFocus();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("waits after too many codes", async () => {
  open([429, refused("rate_limited", "Too many wrong codes."), { "Retry-After": "90" }]);
  await password();
  code("111111");
  expect(await screen.findByRole("alert")).toHaveTextContent("1:30 minutes");
  fireEvent.change(screen.getByLabelText("Code from your app"), { target: { value: "222222" } });
  expect(screen.getByRole("button", { name: "Sign in" })).toBeDisabled();
});

it("names both clocks when they differ, and only then", () => {
  const now = Date.parse("2026-12-28T10:00:00Z");
  const body = (server_time: string) => refused("code_wrong", "This code does not fit.", { server_time });
  expect(codeWrong(body("2026-12-28T10:00:30Z"), now)).toBe("This code does not fit.");
  expect(codeWrong(body("nonsense"), now)).toBe("This code does not fit.");
  expect(codeWrong(body("2026-12-28T10:07:00Z"), now)).toBe(
    "This code does not fit. The clock of the server says 10:07:00\u00a0UTC, and the one of this computer 10:00:00\u00a0UTC. A code fits only when the server and your phone have the same time.",
  );
  // Seconds apart are enough, and a day apart must not look like the same time.
  expect(codeWrong(body("2026-12-28T10:00:50Z"), now)).toContain("says 10:00:50\u00a0UTC, and the one of this computer 10:00:00\u00a0UTC.");
  expect(codeWrong(body("2026-12-27T10:00:01Z"), now)).toMatch(/says 27 Dec.*, 10:00:01\u00a0UTC, and the one of this computer 28 Dec.*, 10:00:00\u00a0UTC\./);
});
