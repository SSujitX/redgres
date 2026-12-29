import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { TerminalInfo } from "../../api/terminal";
import { wholeCommand } from "../../test/command";
import { commandsFor } from "../docs/commands";
import CommandPanel from "./CommandPanel";
import TerminalPage from "./TerminalPage";
import { terminalSession } from "./session";

let info: TerminalInfo = { state: "ready", user: "root", host: "db1" };
let openAnswer = () => Response.json({});
let opened: unknown[] = [];

function stubFetch() {
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).endsWith("/open")) {
      opened.push(JSON.parse(String(init?.body)));
      return openAnswer();
    }
    return Response.json({ terminal: info });
  });
}

// eslint-disable-next-line @typescript-eslint/no-floating-promises -- it runs before everything else
vi.mock("./screen", () => ({
  Screen: {
    load: async () => ({ size: { cols: 80, rows: 24 }, write() {}, mount() {}, unmount() {}, focus() {}, dispose() {} }),
  },
}));

beforeEach(() => {
  info = { state: "ready", user: "root", host: "db1" };
  opened = [];
  stubFetch();
});
afterEach(() => {
  act(() => terminalSession.forget());
  vi.unstubAllGlobals();
});

const show = () => render(<TerminalPage csrf="csrf" username="admin" onOpenDomain={vi.fn()} />);

it.each<[TerminalInfo["state"], string, string]>([
  ["off", "Turn it on from the server", "sudo /opt/redgres/current/redgres terminal on"],
  ["missing", "The terminal does not answer", "sudo systemctl enable --now redgres-terminal.socket"],
  ["insecure", "This connection is not encrypted", "ssh -L 8790:127.0.0.1:8790 root@localhost"],
])("asks for no password while it is %s, and gives the command that helps", async (state, heading, command) => {
  info = { state };
  show();
  expect(await screen.findByRole("heading", { name: heading })).toBeInTheDocument();
  expect(screen.getByText(wholeCommand(command))).toBeInTheDocument();
  expect(screen.queryByLabelText("Your Redgres password")).toBeNull();
});

it("says what the password opens, and clears a wrong one", async () => {
  openAnswer = () => Response.json({ error: { code: "reauth_required", message: "This is not your Redgres password" } }, { status: 403 });
  show();
  const field = await screen.findByLabelText("Your Redgres password");
  expect(field).toHaveFocus();
  // A password manager fills in the sign-in of the console.
  expect(field).toHaveAttribute("autocomplete", "current-password");
  expect(document.querySelector('input[autocomplete="username"]')).toHaveValue("admin");
  expect(field).toHaveAccessibleDescription("Every command runs as root on db1.");
  fireEvent.click(screen.getByRole("button", { name: "Connect" }));
  expect(opened).toEqual([]);
  fireEvent.change(field, { target: { value: "wrong one" } });
  fireEvent.click(screen.getByRole("button", { name: "Connect" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("This is not your Redgres password");
  expect(opened).toEqual([{ password: "wrong one", cols: 80, rows: 24 }]);
  expect(field).toHaveValue("");
  expect(field).toHaveFocus();
});

it("gives the command when the terminal still has an older password", async () => {
  const older = { code: "reauth_required", message: "older", fields: { password: "older" } };
  openAnswer = () => Response.json({ error: older }, { status: 403 });
  show();
  const field = await screen.findByLabelText("Your Redgres password");
  fireEvent.change(field, { target: { value: "the right one" } });
  fireEvent.click(screen.getByRole("button", { name: "Connect" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("the terminal still has an older one");
  expect(screen.getByText(wholeCommand("sudo /opt/redgres/current/redgres terminal on"))).toBeInTheDocument();
  openAnswer = () => Response.json({ error: { code: "reauth_required", message: "This is not your Redgres password" } }, { status: 403 });
  fireEvent.change(field, { target: { value: "wrong one" } });
  fireEvent.click(screen.getByRole("button", { name: "Connect" }));
  await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("This is not your Redgres password"));
  expect(screen.queryByText(wholeCommand("sudo /opt/redgres/current/redgres terminal on"))).toBeNull();
});

it("lets nobody try again before the wait is over", async () => {
  openAnswer = () =>
    Response.json({ error: { code: "rate_limited", message: "Too many wrong passwords" } }, { status: 429, headers: { "Retry-After": "30" } });
  show();
  const field = await screen.findByLabelText("Your Redgres password");
  fireEvent.change(field, { target: { value: "wrong one" } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Connect" })));
  await waitFor(() => expect(screen.getByRole("button", { name: "Connect" })).toBeDisabled());
  fireEvent.submit(field);
  expect(opened).toHaveLength(1);
});

it("says that the fifth wrong password locked it, and how long, in one message", async () => {
  openAnswer = () =>
    Response.json({ error: { code: "reauth_required", message: "This is not your Redgres password" } }, { status: 403, headers: { "Retry-After": "60" } });
  show();
  fireEvent.change(await screen.findByLabelText("Your Redgres password"), { target: { value: "wrong one" } });
  await act(async () => fireEvent.click(screen.getByRole("button", { name: "Connect" })));
  await waitFor(() => expect(screen.getByRole("button", { name: "Connect" })).toBeDisabled());
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(screen.getByRole("alert")).toHaveTextContent(/^Too many wrong passwords\. Try again in 1:00 minutes\.$/);
  expect(document.querySelectorAll(".form-warning")).toHaveLength(0);
});

it("counts on after a reload of the page", async () => {
  info = { ...info, wait_seconds: 42 };
  show();
  expect(await screen.findByRole("alert")).toHaveTextContent(/^Too many wrong passwords\. Try again in 42 seconds\.$/);
  expect(screen.getByRole("button", { name: "Connect" })).toBeDisabled();
});

it("names no server before it knows one", async () => {
  info = { state: "off" };
  show();
  expect(await screen.findByText("Off")).toBeInTheDocument();
  expect(document.querySelector(".terminal-name")).toBeNull();
});

it("tells about a shell that is still there", async () => {
  info = { ...info, session: { started_at: "2026-12-23T10:00:00Z", attached: true, busy: true } };
  show();
  expect(await screen.findByText(/is still running a command\. Another page shows it now and will be disconnected\./)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Reconnect" })).toBeInTheDocument();
});

it("lists the commands that work in the terminal, and none that needs SSH", () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false }));
  render(<CommandPanel disabled={false} onClose={vi.fn()} onChoose={vi.fn()} />);
  const serverCommands = commandsFor("debian");
  const here = serverCommands.filter((command) => !command.overSsh);
  expect(here.length).toBeLessThan(serverCommands.length);
  expect(screen.getAllByRole("listitem")).toHaveLength(here.length);
  expect(screen.queryByText(/uninstall\.sh/)).toBeNull();
});

it("shows the command that waits for the prompt", async () => {
  terminalSession.put("systemctl status redgres");
  show();
  expect(await screen.findByText("systemctl status redgres")).toBeInTheDocument();
});
