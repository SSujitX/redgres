import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { RedisRefusal, RedisUserKeysPayload } from "../../api/redis";
import AclUsersPage from "./AclUsersPage";
import { Commands } from "./permissions";

const password = "canary-password-32-characters-xx";
const minute = 60_000;
const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

type Change = Record<string, unknown>;

/** The server as this page sees it: one user, and what was asked of it. */
let server: {
  user: Change;
  refused: RedisRefusal[] | Response;
  keys: RedisUserKeysPayload | Response;
  switchOn: boolean;
  setByServer: boolean;
  containers: boolean;
  ended?: number;
  clear: () => Response;
  patch: () => Response | undefined;
};
let sent: { path: string; body: Change }[];

const groups = [
  { id: "connection", commands: ["ping", "client|setname"] },
  { id: "strings", commands: ["get", "set"] },
  { id: "messages", commands: ["publish", "subscribe"] },
];

beforeEach(() => {
  sent = [];
  server = {
    user: {
      username: "shop",
      enabled: true,
      key_pattern: "shop:*",
      preset: "cache-read-write",
      protected: false,
      rule_fidelity: "exact",
      commands: ["get", "set"],
      categories: [],
      channels: [],
      by_hand: [],
    },
    refused: [],
    keys: { prefix: "shop:", keys: 1204, bytes: 3_565_158, complete: true, databases: [0], others: [] },
    switchOn: true,
    setByServer: false,
    containers: false,
    clear: () => Response.json({ deleted: 1204, complete: true }),
    patch: () => undefined,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input);
      const body = init?.body ? (JSON.parse(String(init.body)) as Change) : {};
      if (init?.method && init.method !== "GET") {
        sent.push({ path: `${init.method} ${path}`, body });
      }
      const urls = {
        primary: `redis://shop:${password}@127.0.0.1:6380/0`,
        ...(server.containers ? { containers: `redis://shop:${password}@redgres-redis:6379/0` } : {}),
        reach: "server",
      };
      const credential = { username: "shop", password, one_time: false, urls };
      if (path === "/api/v1/settings/changes") {
        return Response.json({ switches: [{ name: "redis_key_delete", allowed: server.switchOn, set_by: server.setByServer ? "server" : "owner" }] });
      }
      if (path.startsWith("/api/v1/settings/changes/") || (path.includes("/settings/changes") && init?.method)) {
        server.switchOn = true;
        return Response.json({ switch: { name: "redis_key_delete", allowed: true, set_by: "owner" } });
      }
      if (path === "/api/v1/redis/commands") {
        return Response.json({ groups });
      }
      if (path.endsWith("/refused")) {
        return server.refused instanceof Response ? server.refused.clone() : Response.json({ refused: server.refused });
      }
      if (path.endsWith("/keys/clear")) {
        return server.clear();
      }
      if (path.endsWith("/keys")) {
        return server.keys instanceof Response ? server.keys.clone() : Response.json(server.keys);
      }
      if (path.endsWith("/connection/reveal")) {
        return Response.json({ credential });
      }
      if (path.endsWith("/connection")) {
        return Response.json({
          username: "shop",
          saved_credential: { status: "present" },
          masked_url: "redis://shop:********@127.0.0.1:6380/0",
          ...(server.containers ? { masked_containers_url: "redis://shop:********@redgres-redis:6379/0" } : {}),
          reach: "server",
        });
      }
      if (path.endsWith("/credentials/rotate")) {
        return Response.json({ credential, acl_persisted: true, ...(body.end_connections ? { connections_ended: server.ended } : {}) });
      }
      if (path.endsWith("/disable")) {
        return Response.json({ user: { ...server.user, enabled: false }, acl_persisted: true, connections_ended: server.ended });
      }
      if (init?.method === "PATCH") {
        const refused = server.patch();
        if (refused) {
          return refused;
        }
        server.user = { ...server.user, preset: body.preset, commands: ["get", "set", "subscribe"], by_hand: [] };
        return Response.json({ user: server.user, acl_persisted: true });
      }
      if (path === "/api/v1/redis/users") {
        return Response.json({ state: "ok", users: [server.user], truncated: false });
      }
      return Response.json({ state: "ok", user: server.user });
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

async function openUser(props: { onSelectArticle?: (id: string, place?: string) => void } = {}) {
  render(<AclUsersPage csrf="c" {...props} />);
  fireEvent.click(await screen.findByRole("button", { name: /^shop/ }));
  const details = await screen.findByRole("region", { name: "ACL user details" });
  await within(details).findByRole("button", { name: "Delete" });
  return within(details);
}

const refusedList = () => screen.findByRole("region", { name: "Refused lately" });

describe("what Redis refused", () => {
  const subscribe: RedisRefusal = { reason: "command", command: "subscribe", count: 12, first_at: ago(9 * minute), last_at: ago(5 * minute), can_allow: true };

  it("says in words what was refused, how often and when", async () => {
    server.refused = [
      subscribe,
      { reason: "command", command: "flushall", count: 1, last_at: ago(7 * minute), can_allow: false },
      { reason: "key", command: "get", name_start: "session:…", printable: true, count: 3, last_at: ago(8 * minute) },
      { reason: "channel", command: "publish", name_start: "news", printable: true, in_script: true, count: 1, last_at: ago(8 * minute) },
      { reason: "auth", count: 2, last_at: ago(30 * minute) },
    ];
    await openUser();
    const rows = within(await refusedList())
      .getAllByRole("listitem")
      .map((row) => row.textContent);
    expect(rows).toEqual([
      "subscribe is not among its commands12 times, last 5 minutes agoAllow",
      "flushall stays closed to every application1 time, last 7 minutes ago",
      "get for a key outside its prefix: session:…3 times, last 8 minutes ago",
      "publish in a script for a channel outside its prefix: news1 time, last 8 minutes ago",
      "A sign-in with a wrong password, or while the user was disabled2 times, last 30 minutes ago",
    ]);
  });

  it("leads to the setting for the prefix when a name lies outside of it", async () => {
    server.refused = [{ reason: "key", command: "get", name_start: "\ufffd", printable: false, count: 1, last_at: ago(minute) }];
    const onSelectArticle = vi.fn();
    await openUser({ onSelectArticle });
    const list = within(await refusedList());
    expect(await list.findByRole("listitem")).toHaveTextContent(/^get for a key outside its prefix1 time/);
    fireEvent.click(list.getByRole("button", { name: "Where to set it" }));
    expect(onSelectArticle).toHaveBeenCalledWith("redis-connect", expect.stringContaining("set-the-prefix"));
  });

  it("does not blame the prefix for a pattern that begins with it", async () => {
    server.refused = [{ reason: "channel", command: "psubscribe", name_start: "shop:…", printable: true, below_prefix: true, count: 4, last_at: ago(minute) }];
    const onSelectArticle = vi.fn();
    await openUser({ onSelectArticle });
    const list = within(await refusedList());
    expect(await list.findByRole("listitem")).toHaveTextContent(/^psubscribe for a pattern of channels that is not in its rules: shop:…4 times/);
    expect(list.queryByText(/does not put the prefix/)).not.toBeInTheDocument();
    fireEvent.click(list.getByRole("button", { name: "What to do" }));
    expect(onSelectArticle).toHaveBeenCalledWith("redis-connect", expect.stringContaining("set-the-prefix"));
  });

  it("says when there was nothing", async () => {
    await openUser();
    expect(await screen.findByText("Nothing was refused.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Where to set it" })).not.toBeInTheDocument();
  });

  it("says why it cannot be shown, and asks again", async () => {
    server.refused = Response.json({ error: { code: "dependency_unavailable", message: "Redis is unavailable" } }, { status: 503 });
    await openUser();
    const part = within(await refusedList());
    expect(await part.findByRole("alert")).toHaveTextContent("Redis did not answer, so what it refused cannot be shown.");
    server.refused = [subscribe];
    fireEvent.click(part.getByRole("button", { name: "Try again" }));
    expect(await part.findByText(/is not among its commands/)).toBeInTheDocument();
  });

  it("gives an application that outgrew its cache the preset for applications", async () => {
    server.refused = [subscribe];
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Allow subscribe" }));
    const dialog = within(screen.getByRole("dialog", { name: "Edit permissions" }));
    expect(dialog.getByRole("radio", { name: "App with cache and jobs" })).toBeChecked();
    expect(dialog.getByText(/comes with/, { selector: "p" })).toHaveTextContent("subscribe comes with “App with cache and jobs”. Save to allow it.");
    server.refused = [];
    fireEvent.click(dialog.getByRole("button", { name: "Save" }));
    // The list is asked for again, because what is allowed now is no longer in it.
    expect(await screen.findByText("Nothing was refused.")).toBeInTheDocument();
    expect(sent).toEqual([{ path: "PATCH /api/v1/redis/users/shop", body: { key_pattern: "shop:*", preset: "app" } }]);
  });

  it("ticks the one command for a user who may only read", async () => {
    server.user.preset = "read-only";
    server.refused = [subscribe];
    const details = await openUser();
    const opener = await details.findByRole("button", { name: "Allow subscribe" });
    fireEvent.click(opener);
    const dialog = within(screen.getByRole("dialog", { name: "Edit permissions" }));
    expect(dialog.getByRole("radio", { name: "Custom" })).toBeChecked();
    // Its group stands open, and the others do not.
    expect(await dialog.findByRole("checkbox", { name: "subscribe" })).toBeChecked();
    expect(dialog.getByRole("checkbox", { name: "publish" })).not.toBeChecked();
    expect(dialog.queryByRole("checkbox", { name: "get" })).not.toBeInTheDocument();
    fireEvent.click(dialog.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0].body).toEqual({ key_pattern: "shop:*", preset: "custom", commands: ["get", "set", "subscribe"] });
  });

  it("does not add the command again when the permissions are opened by their own button", async () => {
    server.user.preset = "custom";
    server.refused = [subscribe];
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Allow subscribe" }));
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    fireEvent.click(details.getByRole("button", { name: "Edit permissions" }));
    const dialog = within(screen.getByRole("dialog", { name: "Edit permissions" }));
    expect(await dialog.findByText("2 of 6 commands chosen.")).toBeInTheDocument();
    expect(dialog.queryByText(/Save to allow it/)).not.toBeInTheDocument();
  });
});

describe("the commands of Custom", () => {
  it("come in groups with what each is for, and a group is one tick", async () => {
    server.user.preset = "custom";
    const details = await openUser();
    fireEvent.click(details.getByRole("button", { name: "Edit permissions" }));
    const dialog = within(screen.getByRole("dialog"));
    const messages = await dialog.findByRole("checkbox", { name: "All of Messages" });
    expect(messages).toHaveAccessibleDescription("Publish and subscribe: live messages between programs.");
    expect(dialog.getByRole("checkbox", { name: "All of Values" })).toBeChecked();
    fireEvent.click(messages);
    expect(dialog.getByText("4 of 6 commands chosen.")).toBeInTheDocument();
    const open = dialog.getByRole("button", { name: "Connection: 0 of 2 commands" });
    fireEvent.click(open);
    expect(open).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(dialog.getByRole("checkbox", { name: "client setname" }));
    expect((dialog.getByRole("checkbox", { name: "All of Connection" }) as HTMLInputElement).indeterminate).toBe(true);
    fireEvent.click(dialog.getByRole("checkbox", { name: "All of Values" }));
    fireEvent.click(dialog.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0].body.commands).toEqual(["client|setname", "publish", "subscribe"]);
  });
});

describe("rules that somebody added by hand", () => {
  beforeEach(() => {
    server.user = { ...server.user, rule_fidelity: "limited", preset: "custom", by_hand: ["+wait", "~other:*"] };
  });

  it("are named, and go only after a tick", async () => {
    const details = await openUser();
    expect(details.getByRole("heading", { name: "Rules added by hand" })).toBeInTheDocument();
    fireEvent.click(details.getByRole("button", { name: "Edit permissions" }));
    const dialog = within(screen.getByRole("dialog"));
    fireEvent.click(dialog.getByRole("radio", { name: "App with cache and jobs" }));
    expect(dialog.getByText("+wait")).toBeInTheDocument();
    expect(dialog.getByText("~other:*")).toBeInTheDocument();
    const save = dialog.getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    fireEvent.click(dialog.getByRole("checkbox", { name: "Take these rules away" }));
    fireEvent.click(save);
    await waitFor(() => expect(details.queryByRole("heading", { name: "Rules added by hand" })).not.toBeInTheDocument());
    expect(sent[0].body).toEqual({ key_pattern: "shop:*", preset: "app", drop_rules: ["+wait", "~other:*"] });
  });

  it("are asked for again when there is a new one by now", async () => {
    const details = await openUser();
    fireEvent.click(details.getByRole("button", { name: "Edit permissions" }));
    const dialog = within(screen.getByRole("dialog"));
    fireEvent.click(dialog.getByRole("radio", { name: "Read only" }));
    fireEvent.click(dialog.getByRole("checkbox", { name: "Take these rules away" }));
    server.user = { ...server.user, by_hand: ["+wait", "+keys", "~other:*"] };
    server.patch = () =>
      Response.json(
        {
          error: { code: "conflict", message: "Somebody gave this user rules by hand, and saving takes them away: +keys.", fields: { drop_rules: "required" } },
        },
        { status: 409 },
      );
    fireEvent.click(dialog.getByRole("button", { name: "Save" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent("+keys");
    expect(await dialog.findByText("+keys")).toBeInTheDocument();
    expect(dialog.getByRole("checkbox", { name: "Take these rules away" })).not.toBeChecked();
    expect(dialog.getByRole("button", { name: "Save" })).toBeDisabled();
  });
});

describe("a long list of commands", () => {
  it("stands behind a click, and a short one does not", () => {
    const many = Array.from({ length: 41 }, (_, index) => `command-${index}`);
    const { rerender } = render(<Commands values={many} />);
    const list = screen.getByText("Show all commands").closest("details")!;
    expect(list).not.toHaveAttribute("open");
    expect(within(list).getAllByRole("listitem", { hidden: true })).toHaveLength(41);
    rerender(<Commands values={many.slice(1)} />);
    expect(screen.queryByText("Show all commands")).not.toBeInTheDocument();
    expect(screen.getAllByRole("listitem")).toHaveLength(40);
  });
});

describe("the open connections", () => {
  it("end with Disable, which says how many", async () => {
    server.ended = 3;
    const details = await openUser();
    fireEvent.click(details.getByRole("button", { name: "Disable" }));
    expect(await details.findByText("3 open connections were ended.")).toBeInTheDocument();
  });

  it("are not said to have ended when Redis did not do it", async () => {
    const details = await openUser();
    fireEvent.click(details.getByRole("button", { name: "Disable" }));
    expect(await details.findByText(/^Redis did not end the connections that are open\./)).toBeInTheDocument();
  });

  it("end with Rotate only after a tick", async () => {
    server.ended = 1;
    const details = await openUser();
    for (const tick of [false, true]) {
      fireEvent.click(details.getByRole("button", { name: "Rotate" }));
      const dialog = within(screen.getByRole("dialog"));
      const box = dialog.getByRole("checkbox", { name: "Also end its open connections" });
      expect(box).not.toBeChecked();
      if (tick) {
        fireEvent.click(box);
      }
      fireEvent.change(dialog.getByLabelText("Confirm username"), { target: { value: "shop" } });
      fireEvent.click(dialog.getByRole("button", { name: "Rotate now" }));
      fireEvent.click(await screen.findByRole("button", { name: "Done" }));
      expect(screen.queryAllByText("1 open connection was ended.")).toHaveLength(tick ? 1 : 0);
    }
    expect(sent.map(({ body }) => body)).toEqual([{ end_connections: false }, { end_connections: true }]);
  });
});

describe("the keys of a user", () => {
  it("are counted on its page", async () => {
    const details = await openUser();
    expect(await details.findByText("1,204 keys")).toBeInTheDocument();
    expect(details.getByText("About 3.4 MB of memory.")).toBeInTheDocument();
  });

  it("say when there can be more, and when they lie in another database", async () => {
    server.keys = { prefix: "shop:", keys: 50_000, bytes: 9_000_000, complete: false, databases: [0, 1], others: [] };
    const details = await openUser();
    expect(await details.findByText("At least 50,000 keys")).toBeInTheDocument();
    // Not "About": the others take memory too.
    expect(details.getByText(/^These take about 8\.6 MB of memory\./)).toBeInTheDocument();
    expect(details.getByText(/the count stopped after two seconds\. Some are in database 1\. The page Keys shows database 0\.$/)).toBeInTheDocument();
  });

  it("can be asked for again", async () => {
    server.keys = Response.json({ error: { code: "dependency_unavailable", message: "Redis is unavailable" } }, { status: 503 });
    const details = await openUser();
    expect(await details.findByText("Redis did not answer, so its keys cannot be counted.")).toBeInTheDocument();
    expect(details.queryByRole("button", { name: "Delete keys" })).not.toBeInTheDocument();
    server.keys = { prefix: "shop:", keys: 0, bytes: 0, complete: true, databases: [], others: [] };
    fireEvent.click(details.getByRole("button", { name: "Try again" }));
    expect(await details.findByText("No keys")).toBeInTheDocument();
    expect(details.getByRole("button", { name: "Delete keys" })).toBeDisabled();
  });

  it("are not counted for a user without one prefix", async () => {
    server.user.key_pattern = "*";
    server.keys = Response.json({ error: { code: "conflict", message: "This user may use keys that are not below one prefix" } }, { status: 409 });
    const details = await openUser();
    await waitFor(() => expect(details.queryByText("Counting keys.")).not.toBeInTheDocument());
    expect(details.queryByText("Stored")).not.toBeInTheDocument();
    expect(details.queryByRole("button", { name: "Delete keys" })).not.toBeInTheDocument();
  });

  async function openDelete() {
    const details = await openUser();
    fireEvent.click(await details.findByRole("button", { name: "Delete keys" }));
    return details;
  }

  function confirm(prefix = "shop:") {
    const dialog = within(screen.getByRole("dialog", { name: "Delete all keys of this user?" }));
    fireEvent.change(dialog.getByLabelText("Confirm key prefix"), { target: { value: prefix } });
    fireEvent.change(dialog.getByLabelText("Your Redgres password"), { target: { value: "owner-password" } });
    return dialog;
  }

  it("name a few of the other users, and how many more there are", async () => {
    server.keys = { ...(server.keys as RedisUserKeysPayload), others: Array.from({ length: 1205 }, (_, index) => `shop_${index}`) };
    await openDelete();
    expect(confirm("shop").getByText(/^Other users use some of these keys too:/)).toHaveTextContent("shop_3, shop_4 and 1,200 more");
  });

  it("go after the prefix and the password, and the page says how many", async () => {
    server.keys = { ...(server.keys as RedisUserKeysPayload), others: ["shop_admin"] };
    const details = await openDelete();
    let dialog = confirm("shop");
    expect(dialog.getByText(/^This deletes 1,204 keys: all that start with/)).toBeInTheDocument();
    expect(dialog.getByText(/^Another user uses some of these keys too:/)).toHaveTextContent("shop_admin");
    expect(dialog.getByRole("button", { name: "Delete keys" })).toBeDisabled();
    dialog = confirm();
    server.keys = { prefix: "shop:", keys: 0, bytes: 0, complete: true, databases: [], others: [] };
    fireEvent.click(dialog.getByRole("button", { name: "Delete keys" }));
    expect(await details.findByText("1,204 keys deleted.")).toBeInTheDocument();
    expect(await details.findByText("No keys")).toBeInTheDocument();
    expect(sent).toEqual([{ path: "POST /api/v1/redis/users/shop/keys/clear", body: { prefix_confirmation: "shop:", owner_password: "owner-password" } }]);
  });

  it("say that some are left when the time ended", async () => {
    server.clear = () => Response.json({ deleted: 900, complete: false });
    const details = await openDelete();
    fireEvent.click(confirm().getByRole("button", { name: "Delete keys" }));
    expect(await details.findByText("900 keys deleted. There was no time for the rest, so delete once more.")).toBeInTheDocument();
  });

  it("stay when the password is wrong", async () => {
    server.clear = () => Response.json({ error: { code: "reauth_required", message: "Owner password is incorrect" } }, { status: 403 });
    await openDelete();
    const dialog = confirm();
    fireEvent.click(dialog.getByRole("button", { name: "Delete keys" }));
    expect(await dialog.findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    expect(dialog.getByLabelText("Your Redgres password")).toHaveValue("");
    expect(dialog.getByLabelText("Your Redgres password")).toHaveFocus();
  });

  it("first ask for the permission where deleting is off", async () => {
    server.switchOn = false;
    await openDelete();
    const ask = within(screen.getByRole("dialog", { name: "Allow deleting Redis keys?" }));
    fireEvent.change(ask.getByLabelText("Your Redgres password"), { target: { value: "owner-password" } });
    fireEvent.click(ask.getByRole("button", { name: "Allow" }));
    expect(await screen.findByRole("dialog", { name: "Delete all keys of this user?" })).toBeInTheDocument();
  });

  it("cannot be deleted when there are none", async () => {
    server.keys = { prefix: "shop:", keys: 0, bytes: 0, complete: true, databases: [], others: [] };
    const details = await openUser();
    expect(await details.findByText("This user has no keys.")).toBeInTheDocument();
    expect(details.getByRole("button", { name: "Delete keys" })).toBeDisabled();
  });

  it("cannot be deleted where the server forbids it", async () => {
    server.switchOn = false;
    server.setByServer = true;
    const details = await openUser();
    const row = (await details.findByRole("heading", { name: "Delete its keys" })).closest(".danger-zone-row") as HTMLElement;
    await waitFor(() => expect(row).toHaveTextContent("This server does not allow it."));
    expect(within(row).getByRole("button", { name: "Delete keys" })).toBeDisabled();
  });
});

describe("the two addresses", () => {
  it("stand beside each other, and each copies its own", async () => {
    const written: string[] = [];
    vi.stubGlobal("ClipboardItem", undefined);
    vi.stubGlobal("navigator", { ...window.navigator, clipboard: { writeText: vi.fn(async (text: string) => written.push(text)) } });
    server.containers = true;
    const onSelectArticle = vi.fn();
    const details = await openUser({ onSelectArticle });
    fireEvent.click(await details.findByRole("button", { name: "Copy URL for containers" }));
    await waitFor(() => expect(written).toEqual([`redis://shop:${password}@redgres-redis:6379/0`]));
    expect(await details.findByRole("button", { name: "Copy URL for containers: Copied" })).toHaveTextContent("Copied");
    expect(details.getByRole("button", { name: "Copy URL for programs" })).toHaveTextContent("Copy");
    fireEvent.click(details.getByRole("button", { name: "Copy URL for programs" }));
    await waitFor(() => expect(written[1]).toBe(`redis://shop:${password}@127.0.0.1:6380/0`));
    // Each application has a network of its own, named after its user.
    fireEvent.click(details.getByRole("button", { name: "Copy the commands for the network" }));
    await waitFor(() =>
      expect(written[2]).toMatch(/^docker network create --internal --subnet 10\.[0-9.]+\/27 shop-redis\ndocker network connect shop-redis redgres-redis$/),
    );
    fireEvent.click(details.getByRole("button", { name: "Copy the lines for Compose" }));
    await waitFor(() => expect(written[3]).toMatch(/networks: \[default, shop-redis\][^]*\n {2}shop-redis:\n {4}external: true$/));
    fireEvent.click(details.getByRole("button", { name: "Copy the command" }));
    await waitFor(() => expect(written[4]).toBe("docker network connect shop-redis CONTAINER"));
    fireEvent.click(details.getByRole("button", { name: "More about containers" }));
    expect(onSelectArticle).toHaveBeenCalledWith("redis-connect", expect.stringContaining("from-a-container-on-this-server"));
  });

  it("are both on the ticket", async () => {
    server.containers = true;
    const details = await openUser();
    await details.findByRole("button", { name: "Copy URL for containers" });
    fireEvent.click(details.getByRole("button", { name: "Reveal" }));
    const ticket = within(await screen.findByRole("alertdialog"));
    expect(ticket.getByRole("group", { name: "Programs on this server" })).toHaveTextContent("@127.0.0.1:6380/0");
    expect(ticket.getByRole("group", { name: "Containers on this server" })).toHaveTextContent("@redgres-redis:6379/0");
  });

  it("say where each of them works", async () => {
    server.containers = true;
    const details = await openUser();
    expect(await details.findByText(/^These URLs work on this server only\./)).toHaveTextContent("To use the one for programs elsewhere, use an SSH tunnel.");
    expect(details.getByText("On a network with Redis")).toBeInTheDocument();
  });

  it("are both refused while the user is disabled", async () => {
    server.containers = true;
    server.user = { ...server.user, enabled: false };
    const details = await openUser();
    expect(await details.findAllByText("Refused until you enable this user")).toHaveLength(2);
    expect(details.queryByText(/work on this server only/)).not.toBeInTheDocument();
  });

  it("are one where Redis is in no network for containers", async () => {
    const details = await openUser();
    expect(await details.findByRole("button", { name: "Copy URL" })).toBeInTheDocument();
    expect(details.queryByText("Containers on this server")).not.toBeInTheDocument();
    expect(details.queryByText("Connect a container")).not.toBeInTheDocument();
  });
});
