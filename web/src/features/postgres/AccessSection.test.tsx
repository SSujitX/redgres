import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { PostgresAccess } from "../../api/postgresAccess";
import AccessSection from "./AccessSection";
import { useServerAccess } from "./useServerAccess";

const closed: PostgresAccess = {
  available: true,
  open: false,
  applying: false,
  asked: "",
  failed: "",
  closed_because: "",
  not_renewed_since: "",
  address: "",
  suggested_address: "203.0.113.7",
  sources: [],
  direct_port: "5432",
  pooled_port: "6432",
  firewall: "on",
  certificate: "self_signed",
  your_address: "198.51.100.4",
};
const open: PostgresAccess = {
  ...closed,
  open: true,
  address: "203.0.113.7",
  sources: ["198.51.100.4/32", "172.16.0.0/12"],
};
const everyone: PostgresAccess = { ...open, sources: ["0.0.0.0/0", "::/0"] };

function refusal(status: number, code: string, message: string, fields?: Record<string, string>) {
  return () => Response.json({ error: { code, message, fields } }, { status });
}

function answer(access: PostgresAccess, status = 200) {
  return () => Response.json({ access, request_id: "r" }, { status });
}

type Answer = () => Response | Promise<Response>;

/** Each question takes the next answer. The last one stays. */
function stubApi(gets: Answer[], puts: Answer[] = []) {
  const sent: Record<string, unknown>[] = [];
  const fetch = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
    const answers = init?.method === "PUT" ? puts : gets;
    if (init?.method === "PUT") {
      sent.push(JSON.parse(String(init.body)));
    }
    return (answers.length > 1 ? answers.shift()! : answers[0]!)();
  });
  vi.stubGlobal("fetch", fetch);
  return { fetch, sent };
}

const onNavigate = vi.fn();
const onSelectArticle = vi.fn();

function Page() {
  const access = useServerAccess();
  return <AccessSection csrf="token" access={access} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />;
}

async function show(access: PostgresAccess, puts: Answer[] = []) {
  const api = stubApi([answer(access)], puts);
  render(<Page />);
  await screen.findByText(/^(Closed|Open to .+|Applying the change)$/);
  return api;
}

function press(name: string | RegExp, within_: HTMLElement = document.body) {
  fireEvent.click(within(within_).getByRole("button", { name }));
}

function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

function form() {
  const dialog = screen.getByRole("dialog");
  const inside = within(dialog);
  return {
    dialog,
    inside,
    address: inside.getByLabelText("Address of this server"),
    list: () => inside.getByLabelText("Addresses, one per line"),
    password: inside.getByLabelText("Your Redgres password"),
    send: () => press(/^(Open|Change) access/, dialog),
  };
}

async function pass(milliseconds: number) {
  await act(() => vi.advanceTimersByTimeAsync(milliseconds));
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("closed", () => {
  it("says so and offers one action", async () => {
    await show(closed);
    const section = screen.getByRole("group", { name: "Access from other computers" });
    expect(section).toHaveTextContent("Closed PostgreSQL answers programs on this server only.");
    expect(within(section).getAllByRole("button").map((button) => button.textContent)).toEqual(["Open access"]);
  });

  it("opens for the addresses entered, and shows that the change is being made", async () => {
    const { fetch, sent } = await show(closed, [answer({ ...closed, applying: true }, 202)]);
    press("Open access");
    const { address, list, password, dialog, inside, send } = form();
    expect(address).toHaveValue("203.0.113.7");
    expect(list()).toHaveFocus();
    expect(dialog).toHaveTextContent("PostgreSQL and PgBouncer restart. Every open connection breaks for some seconds");
    press(/^Your address 198\.51\.100\.4$/, dialog);
    expect(list()).toHaveValue("198.51.100.4");
    expect(list()).toHaveFocus();
    expect(inside.queryByRole("button", { name: /^Your address/ })).not.toBeInTheDocument();
    press(/^Containers on this server 172\.16\.0\.0\/12 and 192\.168\.0\.0\/16$/, dialog);
    expect(list()).toHaveValue("198.51.100.4\n172.16.0.0/12\n192.168.0.0/16");
    expect(list()).toHaveFocus();
    expect(inside.queryByRole("button", { name: /^Containers/ })).not.toBeInTheDocument();
    expect(inside.getByRole("button", { name: /^Open access/ })).toBeDisabled();
    type(password, "owner-password");
    send();

    expect(await screen.findByText("Applying the change")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(sent).toEqual([
      {
        open: true,
        address: "203.0.113.7",
        sources: ["198.51.100.4", "172.16.0.0/12", "192.168.0.0/16"],
        owner_password: "owner-password",
      },
    ]);
    const request = fetch.mock.calls.find(([, init]) => init?.method === "PUT")![1]!;
    expect(new Headers(request.headers).get("X-CSRF-Token")).toBe("token");
    // The button stays where it is, and does nothing until the change is made.
    const again = screen.getByRole("button", { name: "Open access" });
    await waitFor(() => expect(again).toHaveFocus());
    expect(again).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(again);
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("never chooses every address by itself, and says what it means", async () => {
    const { sent } = await show(closed, [answer({ ...closed, applying: true }, 202)]);
    press("Open access");
    const { inside, password, send } = form();
    const every = inside.getByRole("radio", { name: "Every address" });
    expect(every).not.toBeChecked();
    expect(every).toHaveAccessibleDescription(/Anyone on the internet can then try to sign in/);
    fireEvent.click(every);
    expect(inside.queryByLabelText("Addresses, one per line")).not.toBeInTheDocument();
    type(password, "owner-password");
    send();
    await screen.findByText("Applying the change");
    expect(sent[0]).toMatchObject({ sources: ["0.0.0.0/0", "::/0"] });
  });

  it("does not send an address that is none, and goes to its field", async () => {
    const { sent } = await show(closed);
    press("Open access");
    const { address, list, password, inside, send } = form();
    type(list(), "198.51.100");
    type(password, "owner-password");
    expect(list()).not.toHaveAttribute("aria-invalid");
    send();
    expect(inside.getByRole("alert")).toHaveTextContent("“198.51.100” is not an IP address or a network.");
    expect(list()).toHaveFocus();
    expect(list()).toHaveAttribute("aria-invalid", "true");
    expect(list()).toHaveAccessibleDescription("“198.51.100” is not an IP address or a network.");
    type(address, "https://db.example.com");
    send();
    expect(address).toHaveFocus();
    expect(sent).toEqual([]);
  });

  it("starts at the address of the server when none is known", async () => {
    await show({ ...closed, suggested_address: "" });
    press("Open access");
    expect(form().address).toHaveFocus();
  });

  it("says that a program can come from another address than the browser", async () => {
    await show({ ...closed, your_address: "2001:db8::4" });
    press("Open access");
    const { address, dialog } = form();
    expect(dialog).toHaveTextContent("Your browser came over IPv6.");
    type(address, "2001:db8::7");
    expect(dialog).not.toHaveTextContent("Your browser came over IPv6.");
  });

  it("offers no address when the browser runs on the server", async () => {
    await show({ ...closed, your_address: "" });
    press("Open access");
    expect(form().inside.queryByRole("button", { name: /^Your address/ })).not.toBeInTheDocument();
  });

  it("asks before typed addresses are lost, and only then", async () => {
    await show(closed);
    press("Open access");
    fireEvent.keyDown(document, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

    press("Open access");
    const { list, dialog } = form();
    type(list(), "198.51.100.9");
    fireEvent.keyDown(document, { key: "Escape" });
    const question = screen.getByRole("dialog", { name: "Close without keeping it?" });
    expect(question).toHaveTextContent("The addresses you entered would be lost.");
    press("Keep editing", question);
    await waitFor(() => expect(question).not.toBeInTheDocument());
    expect(list()).toHaveValue("198.51.100.9");
    press("Cancel", dialog);
    press("Discard", screen.getByRole("dialog", { name: "Close without keeping it?" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("leaves the address to the domain when there is one", async () => {
    await show({ ...closed, certificate: "trusted", suggested_address: "db.example.com" });
    press("Open access");
    const { address } = form();
    expect(address).toHaveValue("db.example.com");
    expect(address).toHaveAttribute("readonly");
    expect(address).toHaveAccessibleDescription(/^Your domain decides it/);
  });
});

describe("a request that is refused", () => {
  async function refused(answers: Answer[]) {
    const api = await show(closed, answers);
    press("Open access");
    const fields = form();
    type(fields.list(), "198.51.100.4");
    type(fields.password, "owner-password");
    fields.send();
    return { ...api, ...fields };
  }

  it("asks for the password again when it was wrong, and has forgotten it", async () => {
    const { inside, password, list } = await refused([refusal(403, "reauth_required", "no")]);
    expect(await inside.findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    expect(password).toHaveValue("");
    expect(password).toHaveFocus();
    expect(list()).toHaveValue("198.51.100.4");
  });

  it.each([
    ["address", "Enter the public IP address or the host name of this server"],
    ["sources", "Enter IP addresses or networks, such as 203.0.113.7"],
  ])("shows a problem with %s at its field", async (field, message) => {
    const { inside, address, list, password } = await refused([
      refusal(400, "validation_error", message, { [field]: "invalid" }),
    ]);
    expect(await inside.findByRole("alert")).toHaveTextContent(message);
    const wrong = field === "address" ? address : list();
    expect(wrong).toHaveFocus();
    expect(wrong).toHaveAttribute("aria-invalid", "true");
    expect(password).toHaveValue("");
    type(wrong, "198.51.100.5");
    expect(inside.queryByRole("alert")).not.toBeInTheDocument();
  });

  it.each([
    [409, "operation_in_progress", "Another change is running."],
    [409, "conflict", "Redgres did not install this PostgreSQL."],
    [503, "dependency_unavailable", "The server is busy."],
  ])("shows what the server says: %s %s", async (status, code, message) => {
    const { inside, password } = await refused([refusal(status, code, message)]);
    expect(await inside.findByRole("alert")).toHaveTextContent(message);
    expect(password).toHaveValue("");
  });

  it("says so when nobody answers", async () => {
    const { inside, password } = await refused([() => Promise.reject(new TypeError("network"))]);
    expect(await inside.findByRole("alert")).toHaveTextContent("Redgres did not answer, so the request may not have arrived.");
    expect(password).toHaveValue("");
  });
});

describe("while the change is being made", () => {
  it("asks every two seconds, also after a reload and while the server is away, until it is done", async () => {
    vi.useFakeTimers();
    const applying = { ...closed, applying: true };
    const { fetch } = stubApi([
      answer(applying),
      refusal(503, "dependency_unavailable", "no"),
      () => Promise.reject(new TypeError("network")),
      answer(open),
    ]);
    render(<Page />);
    await pass(0);
    const status = screen.getByRole("status");
    expect(status).toHaveTextContent("Applying the change PostgreSQL and PgBouncer restart");
    await pass(1_999);
    expect(fetch).toHaveBeenCalledTimes(1);
    await pass(1);
    expect(fetch).toHaveBeenCalledTimes(2);
    await pass(2_000);
    expect(status).toHaveTextContent("Applying the change PostgreSQL and PgBouncer restart");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await pass(2_000);
    expect(screen.getByRole("status")).toBe(status);
    expect(status).toHaveTextContent("Open to 1 address and 1 network Project users can connect from there, always encrypted.");
    await pass(20_000);
    expect(fetch).toHaveBeenCalledTimes(4);
  });

  it("says after a while that the server is still away, and goes on asking", async () => {
    vi.useFakeTimers();
    const { fetch } = stubApi([answer({ ...closed, applying: true }), refusal(503, "dependency_unavailable", "no")]);
    render(<Page />);
    await pass(0);
    await pass(14_000);
    expect(screen.getByRole("status")).toHaveTextContent("The server does not answer yet. This page keeps asking.");
    const before = fetch.mock.calls.length;
    await pass(4_000);
    expect(fetch.mock.calls.length).toBe(before + 2);
  });

  it("warns when the first question gets no answer, and shows the state once it comes", async () => {
    vi.useFakeTimers();
    stubApi([
      ...Array.from({ length: 6 }, () => refusal(503, "dependency_unavailable", "no")),
      answer(closed),
    ]);
    render(<Page />);
    await pass(0);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    await pass(10_000);
    expect(screen.getByRole("alert")).toHaveTextContent("could not find out whether other computers may connect");
    await pass(2_000);
    expect(screen.getByRole("status")).toHaveTextContent("Closed");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

it("does not speak of a restart while only the list changes", async () => {
  await show({ ...open, applying: true, asked: "open" });
  expect(screen.getByRole("status")).toHaveTextContent(
    "Applying the change Connections from computers that may no longer connect end. This can take a minute.",
  );
});

it("says that everything restarts while it closes, also after a reload", async () => {
  await show({ ...open, applying: true, asked: "close" });
  expect(screen.getByRole("status")).toHaveTextContent(
    "Applying the change PostgreSQL and PgBouncer restart, and open connections break for some seconds.",
  );
});

describe("the firewall of the server", () => {
  const hint = /Redgres found no active firewall on this server/;

  it.each(["off", "none"] as const)("is named where it does not back the list: %s", async (firewall) => {
    await show({ ...open, firewall });
    expect(screen.getByText(hint)).toHaveTextContent(
      "PostgreSQL itself turns away every other address, but they can reach the ports.",
    );
    cleanup();
    await show({ ...closed, firewall });
    expect(screen.queryByText(hint)).not.toBeInTheDocument();
    press("Open access");
    const { inside } = form();
    expect(inside.getByText(hint)).toBeInTheDocument();
    // There is no list that it could back.
    fireEvent.click(inside.getByRole("radio", { name: "Every address" }));
    expect(inside.queryByText(hint)).not.toBeInTheDocument();
    cleanup();
    await show({ ...everyone, firewall });
    expect(screen.queryByText(hint)).not.toBeInTheDocument();
  });

  it.each(["on", ""] as const)("is no topic otherwise: %s", async (firewall) => {
    await show({ ...open, firewall });
    press("Change");
    expect(screen.queryByText(hint)).not.toBeInTheDocument();
  });
});

describe("open", () => {
  function facts() {
    const list = document.querySelector(".access-facts")!;
    return Object.fromEntries(
      [...list.children].map((row) => [row.querySelector("dt")!.textContent, row.querySelector("dd")!]),
    ) as Record<string, HTMLElement>;
  }

  it("shows who may connect, the address, the ports and what the certificate is worth", async () => {
    await show(open);
    const shown = facts();
    expect(within(shown["Who may connect"]!).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      "198.51.100.4 your address",
      "172.16.0.0/12 containers on this server",
    ]);
    expect(shown["Address of this server"]).toHaveTextContent("203.0.113.7Port 5432 direct, 6432 pooled");
    expect(shown["Certificate"]).toHaveTextContent("Self-signed");
    expect(screen.getByRole("group", { name: "Access from other computers" })).toHaveTextContent(
      "The firewall of your hosting provider has to let ports 5432 and 6432 pass as well.",
    );
    press("Connect a domain");
    expect(onNavigate).toHaveBeenCalledWith("domain");
  });

  it("names one port without PgBouncer, and says that a trusted certificate can be checked", async () => {
    await show({ ...open, pooled_port: "", certificate: "trusted", address: "db.example.com" });
    expect(facts()["Address of this server"]).toHaveTextContent(/^db\.example\.comPort 5432$/);
    expect(facts()["Certificate"]).toHaveTextContent("Trusted");
    expect(screen.queryByRole("button", { name: "Connect a domain" })).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Access from other computers" })).toHaveTextContent("has to let port 5432 pass as well.");
  });

  it("does not hide what every address means", async () => {
    await show(everyone);
    expect(screen.getByRole("status")).toHaveTextContent(
      "Open to every address Anyone on the internet can try to sign in as a project user.",
    );
    expect(facts()["Who may connect"]).toHaveTextContent("Every address");
    press("Change");
    const { inside, list } = form();
    expect(inside.getByRole("radio", { name: "Only these addresses" })).toBeChecked();
    expect(list()).toHaveValue("");
  });

  it("keeps a long list short until it is asked for", async () => {
    await show({ ...open, sources: Array.from({ length: 12 }, (_, index) => `10.0.0.${index}/32`) });
    const list = screen.getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(6);
    press("Show 6 more");
    expect(within(list).getAllByRole("listitem")).toHaveLength(12);
    expect(list).toHaveFocus();
  });

  it("changes from what is in force", async () => {
    const { sent } = await show(open, [answer({ ...open, applying: true }, 202)]);
    press("Change");
    expect(screen.getByRole("dialog")).toHaveTextContent("Connections from computers that are no longer on the list end.");
    expect(screen.getByRole("dialog")).not.toHaveTextContent("restart");
    const { address, list, password, send } = form();
    expect(address).toHaveValue("203.0.113.7");
    expect(list()).toHaveValue("198.51.100.4\n172.16.0.0/12");
    type(list(), "198.51.100.4");
    type(password, "owner-password");
    send();
    await screen.findByText("Applying the change");
    expect(sent[0]).toMatchObject({ open: true, sources: ["198.51.100.4"] });
  });

  // Docker goes on there when 172.16.0.0/12 is used up. Before 1.6.0 the button added only the first network.
  it("offers the second network of the containers to a server that has only the first", async () => {
    const { sent } = await show(open, [answer({ ...open, applying: true }, 202)]);
    press("Change");
    const { dialog, list, password, send } = form();
    press(/^Containers on this server 192\.168\.0\.0\/16$/, dialog);
    expect(list()).toHaveValue("198.51.100.4\n172.16.0.0/12\n192.168.0.0/16");
    type(password, "owner-password");
    send();
    await screen.findByText("Applying the change");
    expect(sent[0]).toMatchObject({ sources: ["198.51.100.4", "172.16.0.0/12", "192.168.0.0/16"] });
  });

  it("says of both networks that the containers come from there", async () => {
    await show({ ...open, sources: ["172.16.0.0/12", "192.168.0.0/16", "10.0.0.0/8"] });
    expect(within(facts()["Who may connect"]!).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      "172.16.0.0/12 containers on this server",
      "192.168.0.0/16 containers on this server",
      "10.0.0.0/8",
    ]);
  });

  it("closes after a question, without a password", async () => {
    const { sent } = await show(open, [
      refusal(409, "operation_in_progress", "Another change is running."),
      answer({ ...open, applying: true }, 202),
    ]);
    press("Close access");
    const dialog = screen.getByRole("dialog", { name: "Close access from other computers?" });
    expect(within(dialog).queryByLabelText("Your Redgres password")).not.toBeInTheDocument();
    press("Close access", dialog);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Another change is running.");
    press("Close access", dialog);
    await screen.findByText("Applying the change");
    expect(sent).toEqual([{ open: false }, { open: false }]);
    // "Close access" will be gone, so the focus goes to the button that stays.
    await waitFor(() => expect(screen.getByRole("button", { name: "Change" })).toHaveFocus());
  });

  it("changes nothing when the dialog is cancelled, and the button has the focus again", async () => {
    const { sent } = await show(open);
    const change = screen.getByRole("button", { name: "Change" });
    change.focus();
    fireEvent.click(change);
    press("Cancel", screen.getByRole("dialog"));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(change).toHaveFocus();
    expect(sent).toEqual([]);
  });
});

describe("a change that failed", () => {
  it.each([
    ["invalid_request", "The server did not accept the addresses, so nothing was changed."],
    ["too_late", "The server got to the last request too late, so it changed nothing."],
    ["postgres_failed", "PostgreSQL did not start with the new settings, so the former ones are back."],
    ["pgbouncer_failed", "PgBouncer did not start with the new settings, so the former ones are back."],
    ["firewall_failed", "The firewall of this server did not take the new rules, so everything is as it was."],
    ["internal", "The change did not work on the server, so everything is as it was."],
    ["no_answer", "The server did not answer the last request"],
    ["something_new", "The change did not work on the server"],
  ])("%s: says what happened, beside what is in force", async (failed, text) => {
    await show({ ...closed, failed, asked: "open" });
    expect(screen.getByRole("alert")).toHaveTextContent(text);
    expect(screen.getByRole("status")).toHaveTextContent("Closed");
    expect(screen.getByRole("button", { name: "Open access" })).toBeInTheDocument();
  });

  it.each([
    ["postgres_failed", "PostgreSQL did not close. Other computers can still connect. Close access again."],
    ["pgbouncer_failed", "PostgreSQL is closed, but PgBouncer is not. Other computers can still connect. Close access again."],
    ["internal", "Not everything closed. Other computers can still connect. Close access again."],
    ["no_answer", "The server did not answer the last request"],
  ])("closing, %s: says that it is still open, and offers to close it again", async (failed, text) => {
    const { sent } = await show({ ...open, failed, asked: "close" }, [answer({ ...open, applying: true, asked: "close" }, 202)]);
    expect(screen.getByRole("alert")).toHaveTextContent(text);
    expect(screen.getByRole("alert")).not.toHaveTextContent(/as it was|former/);
    press("Close access");
    press("Close access", screen.getByRole("dialog"));
    await screen.findByText("Applying the change");
    expect(sent).toEqual([{ open: false }]);
  });

  it.each([
    ["postgres_failed", "Access is closed, but PostgreSQL reported an error."],
    ["pgbouncer_failed", "Access is closed, but PgBouncer reported an error."],
    ["firewall_failed", "Access is closed, but the firewall of this server still has the rules for it."],
    ["internal", "Access is closed, but the server reported an error."],
  ])("closing, %s: says that it is closed all the same", async (failed, text) => {
    await show({ ...closed, failed, asked: "close" });
    expect(screen.getByRole("status")).toHaveTextContent("Closed");
    expect(screen.getByRole("alert")).toHaveTextContent(text);
  });

  it("leads to the log, and to the firewall article", async () => {
    await show({ ...closed, failed: "postgres_failed" });
    press("Logs");
    expect(onNavigate).toHaveBeenCalledWith("logs");
    cleanup();
    await show({ ...closed, failed: "firewall_failed" });
    press("Look at the firewall");
    expect(onSelectArticle).toHaveBeenCalledWith("firewall-ports", "doc-check-what-is-open");
  });

  it("starts the next attempt from what was entered, without the password", async () => {
    vi.useFakeTimers();
    stubApi([answer(closed), answer({ ...closed, failed: "postgres_failed" })], [answer({ ...closed, applying: true }, 202)]);
    render(<Page />);
    await pass(0);
    press("Open access");
    const first = form();
    type(first.address, "db.example.com");
    type(first.list(), "198.51.100.9");
    type(first.password, "owner-password");
    first.send();
    await pass(0);
    expect(screen.getByText("Applying the change")).toBeInTheDocument();
    await pass(2_000);
    expect(screen.getByRole("alert")).toHaveTextContent("PostgreSQL did not start");
    press("Open access");
    const second = form();
    expect(second.address).toHaveValue("db.example.com");
    expect(second.list()).toHaveValue("198.51.100.9");
    expect(second.password).toHaveValue("");
  });
});

describe("what Redgres did or could not do by itself", () => {
  it.each([
    ["too_many_roles", "PostgreSQL has too many roles: the rules no longer have room to name all those that must not come in from outside. Delete the roles you did not make, then open access again."],
    ["not_managed", "Somebody changed the network settings of PostgreSQL by hand, so Redgres could no longer keep new administrators out."],
    ["something_new", "It could no longer keep new administrators out."],
  ])("closed because of %s: says why, and offers to open it again", async (closed_because, text) => {
    await show({ ...closed, asked: "close", closed_because });
    expect(screen.getByRole("status")).toHaveTextContent("Closed");
    expect(screen.getByRole("alert")).toHaveTextContent(`Redgres closed access by itself. ${text}`);
    expect(screen.getByRole("button", { name: "Open access" })).toBeInTheDocument();
  });

  it("leads to how the roles are found", async () => {
    await show({ ...closed, asked: "close", closed_because: "too_many_roles" });
    press("How to find them");
    expect(onSelectArticle).toHaveBeenCalledWith("postgres-connect", "doc-if-redgres-closed-access-by-itself");
  });

  it("says that it is still open when closing failed", async () => {
    await show({ ...open, asked: "close", failed: "pgbouncer_failed", closed_because: "too_many_roles" });
    expect(screen.getByRole("alert")).toHaveTextContent(
      /^Redgres tried to close access by itself\. PostgreSQL is closed, but PgBouncer is not\. Other computers can still connect\. Close access again\..*The reason: PostgreSQL has too many roles/,
    );
  });

  it("does not hide that a request after it got no answer", async () => {
    await show({ ...closed, asked: "open", failed: "no_answer", closed_because: "too_many_roles" });
    expect(screen.getByRole("alert")).toHaveTextContent("The server did not answer the last request");
  });

  it.each([
    [closed, /So everything is as it was\. Delete the roles you did not make, then ask for the change again\./],
    [open, /While that is so, Redgres closes access within the hour\. Delete the roles/],
  ])("too many roles for a request: %#", async (state, text) => {
    await show({ ...state, asked: "open", failed: "too_many_roles" });
    expect(screen.getByRole("alert")).toHaveTextContent(text);
  });

  it("says since when the rules are old, and what that means", async () => {
    await show({ ...open, asked: "open", not_renewed_since: "2026-12-24T08:30:00Z" });
    expect(screen.getByRole("alert")).toHaveTextContent(
      "the last time was 24 Dec 2026, 08:30 UTC. Someone who was made an administrator of PostgreSQL after that can sign in",
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Check that PostgreSQL and PgBouncer run.");
  });

  it("says so beside a request that failed long ago", async () => {
    await show({ ...open, asked: "open", failed: "too_late", not_renewed_since: "2026-12-24T08:30:00Z" });
    const alerts = screen.getAllByRole("alert");
    expect(alerts).toHaveLength(2);
    expect(alerts[1]).toHaveTextContent("the last time was 24 Dec 2026, 08:30 UTC");
  });

  it("says nothing of it while a change is made", async () => {
    await show({ ...open, applying: true, asked: "open", not_renewed_since: "2026-12-24T08:30:00Z" });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});

describe("a PostgreSQL that Redgres does not manage", () => {
  it.each([
    ["", "Redgres does not manage the network settings of this PostgreSQL"],
    ["not_managed", "The network settings of this PostgreSQL are not the ones Redgres wrote"],
  ])("offers no switch but the way by hand (%s)", async (failed, text) => {
    stubApi([answer({ ...closed, available: false, failed })]);
    render(<Page />);
    expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getAllByRole("button")).toHaveLength(1);
    press("How to open it by hand");
    expect(onSelectArticle).toHaveBeenCalledWith("postgres-connect", "doc-open-it-by-hand");
  });

  it("says that it is open, and how to close it by hand", async () => {
    stubApi([answer({ ...closed, available: false, open: true, failed: "not_managed" })]);
    render(<Page />);
    expect(await screen.findByText(/Other computers can reach it now\./)).toBeInTheDocument();
    press("How to close it by hand");
    expect(onSelectArticle).toHaveBeenCalledWith("postgres-connect", "doc-close-it-by-hand");
  });
});
