import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ChangeKind, ChangeSwitch } from "../../api/settings";
import { useChangeSwitches } from "../data/useChangeSwitches";
import SwitchRows from "./SwitchRows";

const kinds: ChangeKind[] = [
  "postgres_row_edit",
  "postgres_row_delete",
  "postgres_truncate",
  "postgres_drop",
  "redis_key_edit",
  "redis_key_delete",
];

function stubApi(put: (name: string, body: Record<string, unknown>) => Response, first: Partial<ChangeSwitch>[] = []) {
  const all = kinds.map((name) => ({ name, allowed: false, set_by: "console", ...first.find((item) => item.name === name) }));
  const fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    return init?.method === "PUT"
      ? put(url.split("/").pop() ?? "", JSON.parse(String(init.body)))
      : Response.json({ switches: all });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

afterEach(() => vi.unstubAllGlobals());

function Switches() {
  const changes = useChangeSwitches("c");
  return (
    <section>
      <h2 tabIndex={-1}>PostgreSQL</h2>
      {changes.dialog}
      <ul>
        <SwitchRows kinds={kinds} changes={changes} />
      </ul>
    </section>
  );
}

async function toggle(name: string) {
  const found = await screen.findByRole("switch", { name });
  await waitFor(() => expect(found).toBeEnabled());
  return found;
}

describe("the switches for changing data", () => {
  it("start turned off and take the password to turn on", async () => {
    const answers = [
      Response.json({ error: { code: "reauth_required", message: "no" } }, { status: 403 }),
      Response.json({ switch: { name: "redis_key_delete", allowed: true, set_by: "console" } }),
    ];
    const bodies: unknown[] = [];
    stubApi((name, body) => {
      expect(name).toBe("redis_key_delete");
      bodies.push(body);
      return answers.shift() as Response;
    });
    render(<Switches />);
    const found = await toggle("Delete Redis keys");
    expect(screen.getAllByRole("switch", { checked: false })).toHaveLength(6);
    expect(found).toHaveAccessibleDescription("Delete the keys you select.");
    fireEvent.click(found);
    const dialog = screen.getByRole("dialog", { name: "Allow deleting Redis keys?" });
    const password = within(dialog).getByLabelText("Your Redgres password");
    expect(dialog).toHaveTextContent("You can turn this off again in Settings.");
    expect(within(dialog).getByRole("button", { name: "Allow" })).toBeDisabled();
    fireEvent.change(password, { target: { value: "wrong" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Allow" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    expect(found).not.toBeChecked();
    expect(password).toHaveValue("");
    fireEvent.change(password, { target: { value: "right" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Allow" }));
    await waitFor(() => expect(found).toBeChecked());
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => expect(found).toHaveFocus());
    expect(bodies).toEqual([
      { allowed: true, owner_password: "wrong" },
      { allowed: true, owner_password: "right" },
    ]);
  });

  it("turn off at once", async () => {
    const bodies: unknown[] = [];
    stubApi(
      (_, body) => {
        bodies.push(body);
        return Response.json({ switch: { name: "postgres_drop", allowed: false, set_by: "console" } });
      },
      [{ name: "postgres_drop", allowed: true }],
    );
    render(<Switches />);
    const found = await toggle("Delete databases");
    expect(found).toBeChecked();
    fireEvent.click(found);
    await waitFor(() => expect(found).not.toBeChecked());
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(bodies).toEqual([{ allowed: false }]);
  });

  it("stay on and say so when turning off did not work", async () => {
    stubApi(
      () => Response.json({ error: { code: "internal_error", message: "The setting could not be saved." } }, { status: 500 }),
      [{ name: "postgres_row_edit", allowed: true }],
    );
    render(<Switches />);
    fireEvent.click(await toggle("Change rows"));
    expect(await screen.findByRole("alert")).toHaveTextContent("The setting could not be saved.");
    const found = screen.getByRole("switch", { name: "Change rows" });
    expect(found).toBeChecked();
    expect(found).toHaveAccessibleDescription(/The setting could not be saved\.$/);
  });

  it("say when the settings of the server decide", async () => {
    stubApi(() => Response.json({}), [
      { name: "postgres_drop", allowed: true, set_by: "server" },
      { name: "postgres_truncate", set_by: "server" },
    ]);
    render(<Switches />);
    const drop = screen.getByRole("switch", { name: "Delete databases" });
    await waitFor(() => expect(drop).toBeChecked());
    expect(drop).toBeDisabled();
    expect(drop).toHaveAccessibleDescription("Turned on in the settings of this server.");
    expect(screen.getByRole("switch", { name: "Empty tables" })).toHaveAccessibleDescription(
      "Turned off in the settings of this server.",
    );
  });

  it("are not shown as off when nobody knows, and can be asked for again", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("", { status: 503 })));
    render(<Switches />);
    expect(await screen.findByRole("alert")).toHaveTextContent("The switches could not be loaded. Try again.");
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
    stubApi(() => Response.json({}), [{ name: "postgres_drop", allowed: true }]);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(screen.getByRole("heading", { name: "PostgreSQL" })).toHaveFocus();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(await toggle("Delete databases")).toBeChecked();
  });
});
