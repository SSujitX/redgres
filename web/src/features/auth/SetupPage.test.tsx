import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../../App";
import { wholeCommand } from "../../test/command";

const token = "Abc-_123".padEnd(43, "x");
const otherToken = "Zyx-_987".padEnd(43, "y");
const password = "a long enough sentence";
const requestId = "a".repeat(32);

type Answer = () => Response | Promise<Response>;

function json(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}

const failure = (status: number, code: string, message: string, more: object = {}, headers = {}) =>
  json(status, { error: { code, message, request_id: requestId, ...more } }, headers);
const good: Answer = () => new Response(null, { status: 204 });
const refused: Answer = () => failure(403, "setup_link_invalid", "This link does not work. It was used already or is too old.");
const limited: Answer = () =>
  failure(429, "rate_limited", "Too many attempts. Try again later.", {}, { "Retry-After": "2" });

/** A server without an account. `signIn` is what creating the account does to the session. */
function stubServer({ check = good, create = good }: { check?: Answer; create?: Answer } = {}) {
  const server = { check, create, signedIn: false, calls: [] as { url: string; body: unknown }[] };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.startsWith("/api/v1/setup")) {
        server.calls.push({ url, body: JSON.parse(String(init?.body)) });
        return url.endsWith("/check") ? server.check() : server.create();
      }
      if (url === "/api/v1/session") {
        return server.signedIn
          ? json(200, { owner: { username: "admin" }, csrf_token: "c".repeat(64), request_id: requestId })
          : failure(401, "unauthorized", "Authentication required");
      }
      return failure(404, "not_found", "Not found");
    }),
  );
  return server;
}

function open(address: string) {
  window.history.replaceState(null, "", address);
  render(<App />);
}

const passwordField = () => screen.getByLabelText("Password", { selector: "input" });
const create = () => screen.findByRole("button", { name: "Create account" });

async function fillAndSend(value = password) {
  fireEvent.change(passwordField(), { target: { value } });
  fireEvent.click(await create());
}

function expectNothingStored() {
  const stored = JSON.stringify([{ ...localStorage }, { ...sessionStorage }, window.history.state, document.cookie]);
  for (const secret of [token, otherToken, password]) {
    expect(stored).not.toContain(secret);
    expect(window.location.href).not.toContain(secret);
  }
}

// New browsers answer with a promise, which must not become the clean-up of an effect.
beforeEach(() => vi.stubGlobal("scrollTo", () => Promise.resolve()));

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

describe("the setup page", () => {
  it("takes the secret out of the address before it asks, and creates the account", async () => {
    const server = stubServer();
    server.create = () => {
      server.signedIn = true;
      return json(200, { owner: { username: "admin" }, csrf_token: "c".repeat(64), request_id: requestId });
    };
    open(`/setup#${token}`);
    expect(window.location.href).not.toContain(token);
    expect(window.location.pathname).toBe("/setup");

    expect(await screen.findByRole("heading", { name: "Create your account" })).toBeInTheDocument();
    await create();
    expect(server.calls).toEqual([{ url: "/api/v1/setup/check", body: { token } }]);
    expect(document.title).toBe("Create your account — Redgres");

    // What a password manager looks for.
    const username = screen.getByLabelText("Username");
    expect(username).toHaveValue("admin");
    expect(username).toHaveAttribute("autocomplete", "username");
    expect(passwordField()).toHaveAttribute("autocomplete", "new-password");
    expect(passwordField()).toHaveFocus();
    expectNothingStored();

    fireEvent.click(screen.getByRole("button", { name: "Show password" }));
    expect(passwordField()).toHaveAttribute("type", "text");
    fireEvent.change(username, { target: { value: "maria" } });
    await fillAndSend();
    expect(await screen.findByRole("navigation", { name: "Primary" })).toBeInTheDocument();
    expect(server.calls[1]).toEqual({ url: "/api/v1/setup", body: { token, username: "maria", password } });
    expect(window.location.pathname).toBe("/");
    expectNothingStored();
    expect(document.body.innerHTML).not.toContain(password);
  });

  it("says while it is typed what the password lacks, and asks the server only when it is fine", async () => {
    const server = stubServer();
    open(`/setup#${token}`);
    await create();
    expect(passwordField()).toHaveAccessibleDescription("At least 15 characters.");
    fireEvent.change(passwordField(), { target: { value: "too short" } });
    expect(passwordField()).toHaveAccessibleDescription("6 more characters.");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    fireEvent.click(await create());
    expect(screen.getByRole("alert")).toHaveTextContent("6 more characters.");
    expect(passwordField()).toHaveAttribute("aria-invalid", "true");
    expect(passwordField()).toHaveFocus();
    expect(server.calls).toHaveLength(1);

    fireEvent.change(passwordField(), { target: { value: password } });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(passwordField()).toHaveAccessibleDescription("Long enough.");
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: " " } });
    fireEvent.click(await create());
    expect(screen.getByRole("alert")).toHaveTextContent("Enter a username.");
    expect(screen.getByLabelText("Username")).toHaveFocus();
    expect(server.calls).toHaveLength(1);
  });

  it.each([
    [{ username: "invalid" }, "This username cannot be used.", "Username"],
    [{ password: "too_weak" }, "Use at least 15 characters, and not your username.", "Password"],
    [{ password: "too_long" }, "This password is too long.", "Password"],
  ])("puts what the server refuses at its field: %o", async (fields, text, label) => {
    stubServer({ create: () => failure(422, "validation_error", "The request is invalid", { fields }) });
    open(`/setup#${token}`);
    await create();
    await fillAndSend();
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    const field = screen.getByLabelText(label, { selector: "input" });
    expect(field).toHaveFocus();
    expect(field).toHaveAccessibleDescription(expect.stringContaining(text));
    // Nothing has to be typed again.
    expect(passwordField()).toHaveValue(password);
  });

  it("sends the account once, however often the button is pressed", async () => {
    let answer: (response: Response) => void = () => {};
    const server = stubServer({ create: () => new Promise<Response>((resolve) => (answer = resolve)) });
    open(`/setup#${token}`);
    await create();
    await fillAndSend();
    const button = await create();
    expect(button).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(button);
    expect(server.calls).toHaveLength(2);
    await act(async () => answer(refused() as Response));
  });

  it("names the command for a new link when the link was used or is too old, and forgets the password", async () => {
    const server = stubServer({ check: refused });
    open(`/setup#${token}`);
    const heading = await screen.findByRole("heading", { name: "This link does not work" });
    expect(heading).toHaveFocus();
    expect(screen.getByText(/It was used already or is too old\./)).toBeInTheDocument();
    expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres setup-link"))).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute("href", "/");
    expect(screen.queryByLabelText("Password", { selector: "input" })).not.toBeInTheDocument();

    // Another link in the same tab: the browser does not load the page again.
    server.check = good;
    act(() => {
      window.location.hash = otherToken;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await create();
    expect(server.calls.at(-1)).toEqual({ url: "/api/v1/setup/check", body: { token: otherToken } });
    await waitFor(() => expect(passwordField()).toHaveFocus());
    expectNothingStored();

    // Somebody was faster.
    server.create = refused;
    await fillAndSend();
    expect(await screen.findByRole("heading", { name: "This link does not work" })).toHaveFocus();
    expect(document.body.innerHTML).not.toContain(password);
  });

  it.each(["", "#", `#${token.slice(1)}`, `#${token}x`, `#${token.slice(1)}%20`])(
    "asks nothing about an address that cannot be a whole link: %j",
    async (hash) => {
      const server = stubServer();
      open(`/setup${hash}`);
      expect(await screen.findByRole("heading", { name: "This link is not complete" })).toBeInTheDocument();
      expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres setup-link"))).toBeInTheDocument();
      expect(window.location.hash).toBe("");
      expect(server.calls).toEqual([]);
    },
  );

  it("does not blame the link when Redgres does not answer, and asks again", async () => {
    const server = stubServer({ check: () => Promise.reject(new TypeError("Failed to fetch")) });
    open(`/setup#${token}`);
    expect(await screen.findByRole("alert")).toHaveTextContent(/so your link could not be checked\.$/);
    expect(screen.queryByText(/does not work/)).not.toBeInTheDocument();
    server.check = good;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    await create();
    expect(server.calls).toHaveLength(2);
  });

  it("keeps what was typed when the answer to it is lost", async () => {
    stubServer({ create: () => Promise.reject(new TypeError("Failed to fetch")) });
    open(`/setup#${token}`);
    await create();
    await fillAndSend();
    expect(await screen.findByRole("alert")).toHaveTextContent("your account may not be there yet");
    expect(passwordField()).toHaveValue(password);
    expect(await create()).toBeEnabled();
  });

  it("counts the wait down after too many attempts and then checks the link again", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const server = stubServer({ check: limited });
    open(`/setup#${token}`);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Too many attempts. Try again in 2 seconds.");
    expect(await create()).toBeDisabled();
    server.check = good;
    await act(async () => vi.advanceTimersByTimeAsync(2100));
    expect(await create()).toBeEnabled();
    expect(server.calls).toHaveLength(2);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getAllByText("You can try again now.").length).toBeGreaterThan(0);
  });

  it("opens the console for somebody who is signed in, and asks nothing about the link", async () => {
    const server = stubServer();
    server.signedIn = true;
    open(`/setup#${token}`);
    expect(await screen.findByRole("navigation", { name: "Primary" })).toBeInTheDocument();
    expect(server.calls).toEqual([]);
    expect(window.location.pathname).toBe("/");
    expectNothingStored();
  });

  it("leaves the sign-in page as it is: it does not say that there is no account", async () => {
    const server = stubServer();
    open("/");
    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
    expect(document.title).toBe("Sign in — Redgres");
    expect(screen.queryByText(/account|setup/i)).not.toBeInTheDocument();
    expect(server.calls).toEqual([]);
  });
});
