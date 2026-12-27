import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import AclUsersPage from "./AclUsersPage";

const notSaved = "Redis has no ACL file, so this change is lost when Redis restarts.";
const row = { enabled: true, preset: "read-only", protected: false, rule_fidelity: "exact" };
const users = [
  { ...row, username: "app_a", key_pattern: "app_a:*" },
  { ...row, username: "app_b", key_pattern: "app_b:*" },
];

/** Every change answers that Redis will not keep it. */
function stubApi(overrides: (url: string, method: string) => Response | undefined = () => undefined) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const own = overrides(url, method);
      if (own) {
        return own;
      }
      if (url === "/api/v1/redis/users" && method === "GET") {
        return Response.json({ state: "ok", users, truncated: false });
      }
      if (url.endsWith("/refused")) {
        return Response.json({ refused: [] });
      }
      if (url.endsWith("/keys")) {
        return Response.json({ prefix: "app_a:", keys: 0, bytes: 0, complete: true, databases: [], others: [] });
      }
      if (url === "/api/v1/settings/changes") {
        return Response.json({ switches: [] });
      }
      const credential = { username: "app_a", password: "canary-password-32-characters-xx", one_time: true };
      if (url === "/api/v1/redis/users" || url.endsWith("/credentials/rotate")) {
        return Response.json({ credential, acl_persisted: false }, { status: method === "POST" && url.endsWith("users") ? 201 : 200 });
      }
      const username = url.split("/")[5];
      return Response.json({
        state: "ok",
        user: {
          ...users.find((user) => user.username === username),
          enabled: !url.endsWith("/disable"),
          commands: ["get"],
          categories: [],
        },
        acl_persisted: false,
      });
    }),
  );
}

async function openUser(name = /app_a/) {
  fireEvent.click(await screen.findByRole("button", { name }));
  const details = await screen.findByRole("region", { name: "ACL user details" });
  await within(details).findByRole("button", { name: "Delete" });
  return details;
}

beforeEach(() => stubApi());
afterEach(() => vi.unstubAllGlobals());

describe("a change Redis will not keep", () => {
  it("says so under the action, and only on the user it concerns", async () => {
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    const disable = within(details).getByRole("button", { name: "Disable" });
    fireEvent.click(disable);
    const alert = await within(details).findByRole("alert");
    expect(alert).toHaveTextContent(notSaved);
    // Between the actions and the danger zone, not at the top of the page.
    expect(disable.compareDocumentPosition(alert) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /app_b/ }));
    await waitFor(() => expect(screen.queryByText(notSaved)).not.toBeInTheDocument());
  });

  it("says so with the one-time ticket after a rotation", async () => {
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(within(details).getByRole("button", { name: "Rotate" }));
    fireEvent.change(screen.getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate now" }));
    const ticket = await screen.findByRole("alertdialog");
    expect(ticket.parentElement).toHaveTextContent(notSaved);
    expect(screen.getAllByText(notSaved)).toHaveLength(1);
  });

  it("says so on the list after a deletion, and moves focus there", async () => {
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(within(details).getByRole("button", { name: "Delete" }));
    const dialog = screen.getByRole("dialog", { name: "Delete this user?" });
    fireEvent.change(within(dialog).getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "owner-password" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(notSaved);
    expect(screen.queryByRole("region", { name: "ACL user details" })).not.toBeInTheDocument();
    expect(document.activeElement).toContainElement(screen.getByRole("list", { name: "ACL users" }));
  });
});

describe("focus around the dialogs", () => {
  it("returns to the button that opened a dialog, also with Escape", async () => {
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    for (const name of ["Rotate", "Edit permissions", "Delete"]) {
      const opener = within(details).getByRole("button", { name });
      fireEvent.click(opener);
      fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(opener).toHaveFocus();
    }
  });

  it("returns to Create ACL user with Escape", async () => {
    render(<AclUsersPage csrf="c" />);
    const opener = await screen.findByRole("button", { name: "Create ACL user" });
    fireEvent.click(opener);
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(opener).toHaveFocus();
  });

  it("goes to the password field when the owner password is refused", async () => {
    stubApi((_url, method) =>
      method === "DELETE"
        ? Response.json({ error: { code: "reauth_required", message: "Owner password is incorrect" } }, { status: 403 })
        : undefined,
    );
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(within(details).getByRole("button", { name: "Delete" }));
    const dialog = screen.getByRole("dialog", { name: "Delete this user?" });
    fireEvent.change(within(dialog).getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "wrong" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    expect(within(dialog).getByLabelText("Your Redgres password")).toHaveFocus();
  });
});

describe("the list", () => {
  it("offers the first user inside the empty state", async () => {
    stubApi(() => Response.json({ state: "ok", users: [], truncated: false }));
    render(<AclUsersPage csrf="c" />);
    expect(await screen.findByText("No ACL users yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create ACL user" }));
    expect(screen.getByRole("dialog", { name: "Create ACL user" })).toBeInTheDocument();
  });

  it("can be asked for again after Redis was unreachable", async () => {
    let down = true;
    stubApi(() => (down ? Response.json({ state: "unavailable", reason: "unreachable" }) : undefined));
    render(<AclUsersPage csrf="c" />);
    expect(await screen.findByRole("alert")).toHaveTextContent("Redis did not answer, so the ACL users cannot be listed.");
    down = false;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("button", { name: /app_a/ })).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("does not claim that a user with limited rules has no commands", async () => {
    stubApi((url) =>
      url.endsWith("/app_a")
        ? Response.json({
            state: "ok",
            user: { ...users[0], protected: true, rule_fidelity: "limited", preset: "custom", commands: [], categories: ["@all"] },
          })
        : undefined,
    );
    render(<AclUsersPage csrf="c" />);
    fireEvent.click(await screen.findByRole("button", { name: /app_a/ }));
    expect(await screen.findByText("@all")).toBeInTheDocument();
    expect(screen.getByText(/cannot model these rules exactly/)).toBeInTheDocument();
    expect(screen.queryByText("No commands.")).not.toBeInTheDocument();
  });
});

it("asks for the commands again inside the dialog, and offers no request before they are there", async () => {
  let down = true;
  stubApi((url) =>
    url !== "/api/v1/redis/commands"
      ? undefined
      : down
        ? Response.json({ error: { message: "Redis is unavailable" } }, { status: 503 })
        : Response.json({ groups: [{ id: "strings", commands: ["get", "set"] }] }),
  );
  render(<AclUsersPage csrf="c" />);
  fireEvent.click(await screen.findByRole("button", { name: "Create ACL user" }));
  const dialog = screen.getByRole("dialog", { name: "Create ACL user" });
  fireEvent.click(within(dialog).getByRole("radio", { name: "Custom" }));
  expect(await within(dialog).findByRole("alert")).toHaveTextContent(
    /^Redis did not answer, so the commands cannot be listed\.$/,
  );
  expect(within(dialog).queryByText("Loading commands.")).not.toBeInTheDocument();
  down = false;
  fireEvent.click(within(dialog).getByRole("button", { name: "Try again" }));
  expect(dialog).toHaveFocus();
  expect(within(dialog).queryByRole("alert")).not.toBeInTheDocument();
  expect(await within(dialog).findByRole("checkbox", { name: "All of Values" })).toBeInTheDocument();
});

describe("the username field", () => {
  async function openCreate() {
    render(<AclUsersPage csrf="c" />);
    fireEvent.click(await screen.findByRole("button", { name: "Create ACL user" }));
    return screen.getByLabelText("Username");
  }

  it("says what is wrong while the name is typed", async () => {
    const field = await openCreate();
    for (const name of ["App", "-app", "my app"]) {
      fireEvent.change(field, { target: { value: name } });
      expect(field).toHaveAccessibleDescription(/Use lowercase letters, numbers, hyphens and underscores/);
      expect(field).toHaveAttribute("aria-invalid", "true");
    }
    fireEvent.change(field, { target: { value: "a".repeat(49) } });
    expect(field).toHaveAccessibleDescription("Use 3 to 48 characters.");
    fireEvent.change(field, { target: { value: "app_c" } });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(field).not.toHaveAttribute("aria-invalid");
  });

  it("only calls a name too short once it is sent", async () => {
    const field = await openCreate();
    fireEvent.change(field, { target: { value: "ab" } });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Use 3 to 48 characters.");
    expect(field).toHaveFocus();
    expect(vi.mocked(fetch).mock.calls.every((call) => call[1]?.method !== "POST")).toBe(true);
  });
});

describe("the one-time ticket", () => {
  it("keeps Create ACL user in place, disabled, until it is closed", async () => {
    render(<AclUsersPage csrf="c" />);
    const details = await openUser();
    fireEvent.click(within(details).getByRole("button", { name: "Rotate" }));
    fireEvent.change(screen.getByLabelText("Confirm username"), { target: { value: "app_a" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate now" }));
    await screen.findByRole("alertdialog", { name: "This password is shown once. Copy it now." });
    expect(screen.getByRole("button", { name: "Create ACL user" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "I have copied it" }));
    expect(screen.getByRole("button", { name: "Create ACL user" })).toBeEnabled();
  });
});
