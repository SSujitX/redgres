import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import AclUsersPage from "./AclUsersPage";

const password = "canary-password-32-characters-xx";
const url = `redis://app_a:${password}@127.0.0.1:6380/0`;
const masked = "redis://app_a:********@127.0.0.1:6380/0";
const users = ["app_a", "app_b", "default"].map((username) => ({
  username,
  enabled: true,
  preset: "read-only",
  protected: username === "default",
  rule_fidelity: "exact",
  key_pattern: `${username}:*`,
}));

let asked: string[];
let clipboard: string[];

type Answers = {
  saved?: string;
  reason?: string;
  reveal?: () => Response | Promise<Response>;
  connection?: () => Response | Promise<Response>;
  rotate?: () => Response;
  oneTime?: boolean;
  enabled?: boolean;
};

function stubApi({ saved = "present", reason = "", reveal, connection, rotate, oneTime = false, enabled = true }: Answers = {}) {
  asked = [];
  let has = saved;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input);
      asked.push(`${init?.method ?? "GET"} ${path}`);
      const username = path.split("/")[5] ?? "";
      const credential = { username, password, one_time: oneTime, urls: { primary: url, reach: "server" } };
      if (path.endsWith("/connection/reveal")) {
        return reveal ? reveal() : Response.json({ credential });
      }
      if (path.endsWith("/connection")) {
        if (connection) {
          return connection();
        }
        return username === "default"
          ? Response.json({ error: { code: "forbidden", message: "This Redis user is protected" } }, { status: 403 })
          : Response.json({ username, saved_credential: { status: has, reason }, masked_url: masked.replace("app_a", username), reach: "server" });
      }
      if (path.endsWith("/refused")) {
        return Response.json({ refused: [] });
      }
      if (path.endsWith("/keys")) {
        return Response.json({ prefix: `${username}:`, keys: 0, bytes: 0, complete: true, databases: [], others: [] });
      }
      if (path === "/api/v1/settings/changes") {
        return Response.json({ switches: [] });
      }
      if (path.endsWith("/credentials/rotate")) {
        if (rotate) {
          return rotate();
        }
        has = oneTime ? has : "present";
        return Response.json({ credential, acl_persisted: true });
      }
      if (path === "/api/v1/redis/users") {
        return Response.json({ state: "ok", users, truncated: false });
      }
      return Response.json({ state: "ok", user: { ...users.find((user) => user.username === username), enabled, commands: ["get"], categories: [] } });
    }),
  );
}

function stubClipboard(refuses = false) {
  clipboard = [];
  vi.stubGlobal("ClipboardItem", undefined);
  Object.defineProperty(document, "execCommand", { configurable: true, value: () => false });
  vi.stubGlobal("navigator", {
    ...window.navigator,
    clipboard: {
      writeText: vi.fn(async (value: string) => {
        if (refuses) {
          throw new Error("refused");
        }
        clipboard.push(value);
      }),
    },
  });
}

async function openUser(name = /app_a/) {
  fireEvent.click(await screen.findByRole("button", { name }));
  const details = await screen.findByRole("region", { name: "ACL user details" });
  await within(details).findByText(/get/i);
  return within(details);
}

beforeEach(() => {
  stubApi();
  stubClipboard();
});
afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document, "execCommand");
});

describe("the connection URL of a Redis user", () => {
  it("copies the real one, and shows the password nowhere", async () => {
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    const copy = await details.findByRole("button", { name: "Copy URL" });
    expect(document.querySelector(".masked-connection-url")).toHaveTextContent(masked);
    expect(details.getByText(/^This URL works for programs on this server only\./)).toBeInTheDocument();
    fireEvent.click(copy);
    expect(await screen.findByRole("status")).toHaveTextContent("URL copied.");
    expect(clipboard).toEqual([url]);
    expect(copy).toHaveTextContent("Copied");
    expect(document.body.innerHTML).not.toContain(password);
    expect(asked.filter((request) => request.includes("reveal"))).toEqual(["POST /api/v1/redis/users/app_a/connection/reveal"]);
  });

  it("leads to the tunnel for another computer", async () => {
    const onSelectArticle = vi.fn();
    render(<AclUsersPage csrf="c" onSelectArticle={onSelectArticle} />);
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "use an SSH tunnel" }));
    expect(onSelectArticle).toHaveBeenCalledWith("redis-connect", expect.stringMatching(/another-machine/i));
  });

  it("opens the ticket when the browser refuses the copy", async () => {
    stubClipboard(true);
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Copy URL" }));
    const ticket = await screen.findByRole("alertdialog", { name: "Connect as app_a" });
    expect(ticket).toHaveTextContent("The browser did not allow copying. Use the copy buttons below.");
    expect(ticket).toHaveTextContent(url);
    fireEvent.click(within(ticket).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(document.body.innerHTML).not.toContain(password));
    expect(screen.queryByText(/did not allow/)).not.toBeInTheDocument();
    expect(details.getByRole("button", { name: "Copy URL" })).toHaveFocus();
  });

  it("shows the password with Reveal, until it is closed or another user opens", async () => {
    render(<AclUsersPage csrf="c" />);
    let details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Reveal" }));
    const ticket = await screen.findByRole("alertdialog", { name: "Connect as app_a" });
    expect(ticket).toHaveTextContent(password);
    expect(details.getByRole("button", { name: "Rotate" })).toBeDisabled();
    const requests = asked.length;
    fireEvent.click(within(ticket).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(document.body.innerHTML).not.toContain(password));
    expect(details.getByRole("button", { name: "Reveal" })).toHaveFocus();
    // Nothing has changed, so nothing is loaded again.
    expect(details.getByRole("button", { name: "Rotate" })).toBeEnabled();
    expect(asked).toHaveLength(requests);

    fireEvent.click(await details.findByRole("button", { name: "Reveal" }));
    await screen.findByRole("alertdialog");
    fireEvent.click(screen.getByRole("button", { name: /app_b/ }));
    await waitFor(() => expect(document.body.innerHTML).not.toContain(password));
    details = within(await screen.findByRole("region", { name: "ACL user details" }));
    expect(await details.findByRole("button", { name: "Copy URL" })).toHaveTextContent("Copy");
  });

  it("keeps the place and the buttons while it loads", async () => {
    let answer = (_: Response) => {};
    stubApi({ connection: () => new Promise<Response>((resolve) => (answer = resolve)) });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    expect(details.getByText("Loading connection.")).toBeInTheDocument();
    expect(details.getByRole("button", { name: "Reveal" })).toBeDisabled();
    expect(details.queryByRole("button", { name: "Copy URL" })).not.toBeInTheDocument();
    // Nobody knows yet whether the vault keeps a new password.
    fireEvent.click(details.getByRole("button", { name: "Rotate" }));
    expect(screen.getByRole("dialog")).toHaveTextContent("The old password stops working immediately. Update every application");
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    await act(async () => answer(Response.json({ username: "app_a", saved_credential: { status: "present" }, masked_url: masked, reach: "server" })));
    expect(details.getByRole("button", { name: "Reveal" })).toBeEnabled();
    expect(details.queryByText("Loading connection.")).not.toBeInTheDocument();
  });

  it("does not say that the URL of a disabled user works", async () => {
    stubApi({ enabled: false });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    expect(await details.findByText("This user is disabled. Redis refuses this URL until you enable it.")).toBeInTheDocument();
    expect(details.queryByText("Signs in as this user")).not.toBeInTheDocument();
    expect(details.queryByText(/^This URL works/)).not.toBeInTheDocument();
  });

  it("does not copy the old password when a new one is made before the answer came", async () => {
    let answer = (_: Response) => {};
    stubApi({ reveal: () => new Promise<Response>((resolve) => (answer = resolve)) });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Copy URL" }));
    fireEvent.click(details.getByRole("button", { name: "Rotate" }));
    fireEvent.change(screen.getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate now" }));
    await screen.findByRole("alertdialog", { name: "Connect as app_a" });
    const old = "redis://app_a:the-old-password@127.0.0.1:6380/0";
    await act(async () => answer(Response.json({ credential: { username: "app_a", password: "the-old-password", urls: { primary: old } } })));
    expect(clipboard).toEqual([]);
    expect(screen.queryByText("URL copied.")).not.toBeInTheDocument();
    expect(screen.queryByText("Copied")).not.toBeInTheDocument();
  });

  it("says that the password may be a new one when Redgres did not answer the rotation", async () => {
    stubApi({
      rotate: () => {
        throw new TypeError("Failed to fetch");
      },
    });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(details.getByRole("button", { name: "Rotate" }));
    fireEvent.change(screen.getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate now" }));
    expect(await within(screen.getByRole("dialog")).findByRole("alert")).toHaveTextContent(
      "Redgres did not answer, so the password may have been changed. Reveal shows the one that works.",
    );
  });

  it("does not say that there is no password when that answer is older than the new one", async () => {
    const answers: ((response: Response) => void)[] = [];
    stubApi({ connection: () => new Promise<Response>((resolve) => answers.push(resolve)) });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(details.getByRole("button", { name: "Rotate" }));
    fireEvent.change(screen.getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate now" }));
    await screen.findByRole("alertdialog", { name: "Connect as app_a" });
    await waitFor(() => expect(answers).toHaveLength(2));
    const answer = (status: string) => Response.json({ username: "app_a", saved_credential: { status }, masked_url: masked, reach: "server" });
    await act(async () => answers[1](answer("present")));
    await act(async () => answers[0](answer("missing")));
    expect(details.getByText(masked)).toBeInTheDocument();
    expect(details.queryByText(/has no password for this user/)).not.toBeInTheDocument();
  });

  it("shows nothing when another user was opened before the answer came", async () => {
    let answer = (_: Response) => {};
    stubApi({ reveal: () => new Promise<Response>((resolve) => (answer = resolve)) });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Reveal" }));
    fireEvent.click(screen.getByRole("button", { name: /app_b/ }));
    await act(async () => answer(Response.json({ credential: { username: "app_a", password, urls: { primary: url } } })));
    expect(document.body.innerHTML).not.toContain(password);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });
});

describe("a Redis user without a saved password", () => {
  it("says so, and leads to a new one that is saved", async () => {
    stubApi({ saved: "missing" });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    const note = await details.findByText(/^Redgres has no password for this user that works/);
    expect(note).not.toHaveAttribute("role");
    expect(details.queryByText(/^This URL works/)).not.toBeInTheDocument();
    expect(document.querySelector(".masked-connection-url")).toHaveTextContent(masked);
    expect(details.queryByRole("button", { name: "Copy URL" })).not.toBeInTheDocument();
    expect(details.queryByRole("button", { name: "Reveal" })).not.toBeInTheDocument();

    const inNote = within(note).getByRole("button", { name: "Rotate" });
    fireEvent.click(inNote);
    const dialog = screen.getByRole("dialog", { name: "Rotate password?" });
    expect(dialog).toHaveTextContent("The new one is saved in the encrypted vault.");
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(inNote).toHaveFocus();

    fireEvent.click(inNote);
    fireEvent.change(screen.getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate now" }));
    const ticket = await screen.findByRole("alertdialog", { name: "Connect as app_a" });
    expect(ticket).toHaveTextContent("Update every application using this ACL user. The previous password stops working.");
    fireEvent.click(within(ticket).getByRole("button", { name: "Done" }));
    expect(await details.findByRole("button", { name: "Copy URL" })).toBeEnabled();
    expect(details.queryByText(/no password for this user/)).not.toBeInTheDocument();
  });

  it("finds out with the copy that the saved one no longer works", async () => {
    stubApi({ reveal: () => Response.json({ error: { code: "not_found", message: "Redgres has no password for this user that works." } }, { status: 404 }) });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    const copy = await details.findByRole("button", { name: "Copy URL" });
    copy.focus();
    fireEvent.click(copy);
    // The button is gone, so the sentence says so itself, and what helps has the focus.
    const said = await details.findByRole("alert");
    expect(said).toHaveTextContent(/^Redgres has no password for this user that works/);
    expect(within(said).getByRole("button", { name: "Rotate" })).toHaveFocus();
    expect(details.queryByRole("button", { name: "Copy URL" })).not.toBeInTheDocument();
    expect(details.getAllByRole("alert")).toHaveLength(1);
    expect(clipboard).toEqual([]);
  });

  it("says that the vault cannot be reached, and that a new password is shown once then", async () => {
    stubApi({ saved: "not_available", oneTime: true });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    expect(await details.findByText(/cannot reach it now/)).toBeInTheDocument();
    fireEvent.click(details.getByRole("button", { name: "Rotate" }));
    expect(screen.getByRole("dialog")).toHaveTextContent("The new one is shown once.");
    fireEvent.change(screen.getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate now" }));
    expect(await screen.findByRole("alertdialog", { name: "This password is shown once. Copy it now." })).toBeInTheDocument();
  });

  it("asks again whether the vault can be reached", async () => {
    let away = true;
    stubApi({
      connection: () => Response.json({ saved_credential: { status: away ? "not_available" : "present" }, masked_url: masked, reach: "server" }),
    });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    const again = await details.findByRole("button", { name: "Try again" });
    away = false;
    fireEvent.click(again);
    expect(await details.findByRole("button", { name: "Copy URL" })).toBeEnabled();
  });

  it("does not speak of a vault that is only away where there is none", async () => {
    stubApi({ saved: "not_available", reason: "not_configured", oneTime: true });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    const note = await details.findByText(/^Redgres has no vault here/);
    expect(note).toHaveTextContent("Rotate makes a new password and shows it once. The old one stops working then.");
    expect(within(note).getByRole("button", { name: "Rotate" })).toBeEnabled();
    expect(details.queryByRole("button", { name: "Copy URL" })).not.toBeInTheDocument();
  });
});

describe("when the connection cannot be shown", () => {
  it("says nothing about a protected user, and offers no way in", async () => {
    render(<AclUsersPage csrf="c" />);
    const details = await openUser(/default/);
    await waitFor(() => expect(asked).toContain("GET /api/v1/redis/users/default/connection"));
    expect(details.queryByText("URL")).not.toBeInTheDocument();
    expect(details.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("keeps the rest of the user, and can be asked again", async () => {
    let down = true;
    stubApi({
      connection: () =>
        down
          ? Response.json({ error: { code: "dependency_unavailable", message: "Redis is unavailable" } }, { status: 503 })
          : Response.json({ saved_credential: { status: "present" }, masked_url: masked, reach: "network" }),
    });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    expect(await details.findByRole("alert")).toHaveTextContent("the connection URL cannot be shown");
    down = false;
    asked = [];
    fireEvent.click(details.getByRole("button", { name: "Try again" }));
    expect(details.getByText(/get/i)).toBeInTheDocument();
    expect(details.getByRole("button", { name: "Rotate" })).toBeEnabled();
    expect(await details.findByRole("button", { name: "Copy URL" })).toBeInTheDocument();
    expect(asked).toEqual(["GET /api/v1/redis/users/app_a/connection"]);
  });

  it("says why the password was not shown", async () => {
    stubApi({ reveal: () => Response.json({ error: { code: "dependency_unavailable", message: "The saved passwords are unavailable" } }, { status: 503 }) });
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Reveal" }));
    expect(await details.findByRole("alert")).toHaveTextContent("The saved passwords are unavailable");
    fireEvent.click(details.getByRole("button", { name: "Copy URL" }));
    await waitFor(() => expect(asked.filter((request) => request.includes("reveal"))).toHaveLength(2));
    expect(await details.findByRole("alert")).toHaveTextContent("The saved passwords are unavailable");
  });
});
