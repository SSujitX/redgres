import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { Alerts, AlertWay } from "../../api/alerts";
import AlertsSection from "./AlertsSection";
import { failureText } from "./alertText";
import { useAlerts } from "./useAlerts";

const quiet = { last_at: null, failed_at: null, failed: "" };
const mail: AlertWay = {
  ...quiet,
  id: "0123456789abcdef",
  kind: "email",
  host: "smtp.example.com",
  port: 587,
  user: "you@example.com",
  from: "you@example.com",
  to: "me@example.com",
  last_at: new Date(Date.now() - 3 * 3600_000).toISOString(),
};
const topic: AlertWay = { ...quiet, id: "fedcba9876543210", kind: "ntfy", address: "https://ntfy.sh/…k3f9" };
const nothing: Alerts = {
  server_name: "db1",
  server_name_default: "db1",
  sign_ins: true,
  ways: [],
  most_ways: 5,
  life: null,
  unreadable: false,
};

type Call = { method: string; path: string; body: Record<string, unknown> };

/** Answers with `state`, which `react` changes as the server would. */
function serve(state: Alerts, react: (call: Call) => Response | void = () => {}) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const call = { method: init?.method ?? "GET", path: url.replace("/api/v1/alerts", ""), body: init?.body ? JSON.parse(String(init.body)) : {} };
      if (call.method !== "GET") {
        calls.push(call);
      }
      return react(call) ?? Response.json(state);
    }),
  );
  return calls;
}

function Section() {
  return <AlertsSection csrf="c" answer={useAlerts()} onNavigate={() => {}} onSelectArticle={() => {}} />;
}

const type = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const row = (name: string) => within(screen.getByRole("heading", { level: 3, name }).closest("li")!);
const refusal = (status: number, code: string, fields?: Record<string, string>) =>
  Response.json({ error: { code, message: "Check the marked field", fields } }, { status });

afterEach(() => vi.unstubAllGlobals());

it("adds a mailbox, sends a test at once, and says how it went", async () => {
  const state = { ...nothing };
  const calls = serve(state, ({ path }) => {
    if (path === "/ways") {
      state.ways = [{ ...mail, last_at: null }];
      return Response.json({ ...state, added: mail.id }, { status: 201 });
    }
    if (path.endsWith("/test")) {
      state.ways = [{ ...mail, last_at: null, failed_at: new Date().toISOString(), failed: "sign_in_refused" }];
    }
  });
  render(<Section />);
  fireEvent.click(await screen.findByRole("button", { name: "Add a way" }));
  const save = screen.getByRole("button", { name: "Save and send a test" });
  type("Write to", "me@example.com");
  type("Mail server", "smtp.example.com");
  type("Username", "you@example.com");
  expect(screen.getByLabelText("Sender")).toHaveValue("you@example.com");
  type("Password of the mailbox", "abcd efgh ijkl");
  expect(save).toBeDisabled();
  type("Your Redgres password", "owner");
  fireEvent.click(save);

  expect(await screen.findByText(failureText("sign_in_refused", "email"))).toHaveAttribute("role", "alert");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(calls).toEqual([
    {
      method: "POST",
      path: "/ways",
      body: {
        kind: "email",
        host: "smtp.example.com",
        port: 587,
        user: "you@example.com",
        password: "abcd efgh ijkl",
        from: "you@example.com",
        to: "me@example.com",
        owner_password: "owner",
      },
    },
    { method: "POST", path: `/ways/${mail.id}/test`, body: {} },
  ]);
  expect(document.body.textContent).not.toContain("abcd efgh ijkl");
});

it("says at the field what the server found wrong, and keeps the password for the next attempt", async () => {
  serve(nothing, ({ path }) => (path === "/ways" ? refusal(400, "validation_error", { chat: "nobody_wrote" }) : undefined));
  render(<Section />);
  fireEvent.click(await screen.findByRole("button", { name: "Add a way" }));
  fireEvent.change(screen.getByLabelText("Way"), { target: { value: "telegram" } });
  type("Token of the bot", "123456789:AAExampleExampleExample");
  type("Your Redgres password", "owner");
  press("Save and send a test");
  const chat = screen.getByLabelText("Chat (optional)");
  await waitFor(() => expect(chat).toHaveFocus());
  expect(chat).toHaveAccessibleDescription("Nobody has written to the bot yet. Open the bot in Telegram and press Start. Then save again.");
  expect(chat).toBeInvalid();
  expect(screen.getByLabelText("Your Redgres password")).toHaveValue("owner");
  expect(screen.getByRole("button", { name: "Save and send a test" })).toBeEnabled();
});

it("offers a topic that nobody guesses, and http only for the own network", async () => {
  const calls = serve(nothing, ({ path }) => (path === "/ways" ? refusal(403, "reauth_required") : undefined));
  render(<Section />);
  fireEvent.click(await screen.findByRole("button", { name: "Add a way" }));
  fireEvent.change(screen.getByLabelText("Way"), { target: { value: "ntfy" } });
  const address = screen.getByLabelText<HTMLInputElement>("Address of the topic");
  expect(address.value).toMatch(/^https:\/\/ntfy\.sh\/server-[a-z2-9]{12}$/);
  expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  fireEvent.change(address, { target: { value: "http://10.0.0.5/redgres" } });
  fireEvent.click(screen.getByRole("checkbox", { name: /^It is in my own network/ }));
  type("Your Redgres password", "wrong");
  press("Save and send a test");
  expect(await screen.findByText("Your Redgres password is incorrect.")).toBeInTheDocument();
  expect(calls[0].body).toEqual({ kind: "ntfy", address: "http://10.0.0.5/redgres", token: "", own_network: true, owner_password: "wrong" });
  expect(screen.getByLabelText("Your Redgres password")).toHaveValue("");
});

it("takes no password on an address where others can read along", async () => {
  const calls = serve(nothing);
  render(<Section />);
  vi.stubGlobal("location", new URL("http://203.0.113.10:8989/settings"));
  fireEvent.click(await screen.findByRole("button", { name: "Add a way" }));
  expect(screen.getByRole("dialog")).toHaveTextContent("This connection is not encrypted, and the passwords could be read on their way.");
  expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Save and send a test" })).not.toBeInTheDocument();
  expect(calls).toEqual([]);
});

it("shows a secret by its end only, and keeps it when nothing else is entered", async () => {
  const calls = serve({ ...nothing, ways: [mail, topic] });
  render(<Section />);
  expect(await screen.findByText("Last message 3 hours ago.")).toBeInTheDocument();
  expect(row("ntfy at ntfy.sh").getByText("https://ntfy.sh/…k3f9")).toBeInTheDocument();
  fireEvent.click(row("ntfy at ntfy.sh").getByRole("button", { name: "Change" }));
  const address = screen.getByLabelText("Address of the topic");
  expect(address).toHaveValue("");
  expect(address).toHaveAccessibleDescription("Leave it empty to keep https://ntfy.sh/…k3f9.");
  type("Your Redgres password", "owner");
  press("Save and send a test");
  expect(await screen.findByText(/The test is sent\. Look whether it has arrived\./)).toBeInTheDocument();
  expect(calls[0]).toEqual({
    method: "PUT",
    path: `/ways/${topic.id}`,
    body: { kind: "ntfy", address: "", token: "", own_network: false, owner_password: "owner" },
  });
});

it("warns before the only way goes", async () => {
  const state = { ...nothing, ways: [mail] };
  const calls = serve(state, ({ method }) => {
    if (method === "DELETE") {
      state.ways = [];
    }
  });
  render(<Section />);
  fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
  expect(screen.getByRole("dialog")).toHaveTextContent("It is the only one, so nobody is told when something goes wrong.");
  press("Cancel");
  await waitFor(() => expect(screen.getByRole("button", { name: "Remove" })).toHaveFocus());
  press("Remove");
  type("Your Redgres password", "owner");
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }));
  await waitFor(() => expect(screen.queryByRole("heading", { name: "E-mail to me@example.com" })).not.toBeInTheDocument());
  // The button went with its row, so the list has the focus.
  await waitFor(() => expect(screen.getByRole("list")).toHaveFocus());
  expect(calls).toEqual([{ method: "DELETE", path: `/ways/${mail.id}`, body: { owner_password: "owner" } }]);
});

it("does not offer a sixth way", async () => {
  serve({ ...nothing, ways: Array.from({ length: 5 }, (_, index) => ({ ...topic, id: `000000000000000${index}` })) });
  render(<Section />);
  const add = await screen.findByRole("button", { name: "Add a way" });
  expect(add).toHaveAttribute("aria-disabled", "true");
  expect(add).toHaveAccessibleDescription(/There can be 5 ways at once\./);
  fireEvent.click(add);
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});

it("shows a way of a later version, which can be tested and removed but not changed here", async () => {
  serve({ ...nothing, ways: [{ ...topic, kind: "matrix" as never }] });
  render(<Section />);
  await screen.findByRole("heading", { level: 3, name: "matrix" });
  expect(
    row("matrix")
      .getAllByRole("button")
      .map((button) => button.textContent),
  ).toEqual(["Test", "Remove"]);
});

it("calls a watch service once when it is set up, and turns it off with an empty address", async () => {
  const state = { ...nothing };
  const calls = serve(state, ({ method, path, body }) => {
    if (method === "PUT") {
      state.life = body.address ? { ...quiet, address: "https://hc-ping.com/…9f3a", own_network: false, tells_trouble: true } : null;
    } else if (path === "/life/test") {
      state.life = { ...state.life!, last_at: new Date().toISOString() };
    }
  });
  render(<Section />);
  fireEvent.click(await screen.findByRole("button", { name: "Set up" }));
  type("Address to call", "https://hc-ping.com/6f0c1c2e-0000-4000-8000-0000000a9f3a");
  type("Your Redgres password", "owner");
  press("Save and call once");
  expect(await screen.findByText(/It was called just now\./)).toBeInTheDocument();
  press("Turn off");
  type("Your Redgres password", "owner");
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Turn off" }));
  expect(await screen.findByRole("button", { name: "Set up" })).toBeInTheDocument();
  expect(calls.map(({ method, path, body }) => [method, path, body.address])).toEqual([
    ["PUT", "/life", "https://hc-ping.com/6f0c1c2e-0000-4000-8000-0000000a9f3a"],
    ["POST", "/life/test", undefined],
    ["PUT", "/life", ""],
  ]);
});

it("asks for the password before it is silent about new addresses", async () => {
  const state = { ...nothing };
  const calls = serve(state, ({ method, body }) => {
    if (method === "PUT") {
      state.sign_ins = body.sign_ins === true;
    }
  });
  render(<Section />);
  const toggle = await screen.findByRole("switch", { name: "Sign-ins from a new address" });
  expect(toggle).toBeChecked();
  fireEvent.click(toggle);
  type("Your Redgres password", "owner");
  press("Turn off");
  await waitFor(() => expect(toggle).not.toBeChecked());
  expect(calls[0].body).toEqual({ server_name: "db1", sign_ins: false, owner_password: "owner" });
});

it("says that a damaged file tells nobody anything, and why a test did not start", async () => {
  serve({ ...nothing, unreadable: true, ways: [topic] }, ({ path }) =>
    path.endsWith("/test")
      ? Response.json({ error: { code: "rate_limited", message: "Too many tests at once. Try again in a minute." } }, { status: 429 })
      : undefined,
  );
  render(<Section />);
  expect(await screen.findByRole("alert")).toHaveTextContent(/^The file with these settings is damaged, so nobody is told anything\./);
  press("Test");
  expect(await screen.findByText("Too many tests at once. Try again in a minute.")).toBeInTheDocument();
});

/** The codes of `internal/notify`, which the page has to know. */
it("has words for every failure and every wrong field", async () => {
  const files = await vi.importActual<{ readFileSync(path: string, encoding: "utf8"): string }>("node:fs");
  const source = files.readFileSync("../internal/notify/notify.go", "utf8");
  const codes = [...source.matchAll(/\bFailure\s*=\s*"([a-z_]+)"/g)].map(([, code]) => code);
  expect(codes).toHaveLength(21);
  for (const code of codes) {
    for (const part of ["email", "telegram", "discord", "slack", "ntfy", "web", "life"] as const) {
      expect(failureText(code, part, mail), `${code} ${part}`).not.toBe("The message did not go out.");
    }
  }
});
