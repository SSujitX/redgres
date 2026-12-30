import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { extensionsAnswer, installed, onIn } from "../../../e2e/extensions-data";
import DatabasesPage from "./DatabasesPage";

const base = "/api/v1/postgres/databases";
const password = "canary-password-32-characters-xx";
const directUrl = `postgresql://shop_app:${password}@db.example.com:5432/shop?sslmode=require`;

function stubApi(overrides: (url: string, method: string) => Response | Promise<Response> | undefined = () => undefined) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const own = overrides(url, method);
      if (own) {
        return own;
      }
      const path = url.split("?")[0];
      switch (path) {
        case base:
          return Response.json({ databases: [{ name: "shop", owner: "shop_app" }], truncated: false });
        case `${base}/shop/tables`:
          return Response.json({ tables: [{ schema: "public", name: "items" }], truncated: false });
        case `${base}/shop/tables/public/items/primary-key`:
          return Response.json({ primary_key: ["id"] });
        case `${base}/shop/tables/public/items/rows`:
          return Response.json({ columns: ["id"], rows: [{ id: 1 }], total: 1, offset: 0, limit: 50 });
        case `${base}/shop/connection`:
          return Response.json({
            database: "shop",
            owner: "shop_app",
            saved_credential: { status: "present", reason: "" },
            masked_direct_url: directUrl.replace(password, "YOUR_PASSWORD"),
          });
        case `${base}/shop/connection/reveal`:
          return Response.json({
            resource: { type: "postgres_database", name: "shop" },
            credential: { username: "shop_app", password, one_time: false, urls: { direct: directUrl } },
          });
        default:
          return Response.json({
            database: {
              name: "shop",
              owner: "shop_app",
              connection_count: 0,
              security: {
                public_can_connect: false,
                owner_is_superuser: false,
                owner_can_login: true,
                owner_createdb: false,
                owner_createrole: false,
                owner_replication: false,
              },
              saved_credential: { status: "present", reason: "" },
            },
          });
      }
    }),
  );
}

async function openShop() {
  render(<DatabasesPage csrf="c" />);
  fireEvent.click(await screen.findByRole("button", { name: /^shop/ }));
  const details = await screen.findByRole("region", { name: "Database details" });
  await within(details).findByRole("button", { name: "Copy Direct URL" });
  await within(details).findByRole("button", { name: "Rotate" });
  return details;
}

function stubClipboard(works: boolean) {
  const writeText = vi.fn(async () => {
    if (!works) {
      throw new Error("blocked");
    }
  });
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  return writeText;
}

beforeEach(() => stubApi());
afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "clipboard");
});

describe("the dialogs", () => {
  it("close with Escape and give focus back to what opened them", async () => {
    const details = await openShop();
    const openers = ["Rotate", "Duplicate", "Empty tables", "Delete database"].map((name) => within(details).getByRole("button", { name }));
    for (const opener of [screen.getByRole("button", { name: "Create database" }), ...openers]) {
      fireEvent.click(opener);
      expect(screen.getByRole("dialog")).toContainElement(document.activeElement as HTMLElement);
      fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Escape" });
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(opener).toHaveFocus();
    }
  });

  it("stay open while the request runs", async () => {
    let answer: (response: Response) => void = () => {};
    stubApi((url) => (url.endsWith("/truncate") ? new Promise<Response>((resolve) => (answer = resolve)) : undefined));
    const details = await openShop();
    fireEvent.click(within(details).getByRole("button", { name: "Empty tables" }));
    const dialog = screen.getByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Confirm database name"), { target: { value: "shop" } });
    fireEvent.change(within(dialog).getByLabelText("Your Redgres password"), { target: { value: "wrong" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Empty tables" }));
    fireEvent.keyDown(dialog, { key: "Escape" });
    expect(dialog).toBeInTheDocument();
    answer(Response.json({ error: { code: "reauth_required", message: "no" } }, { status: 403 }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Your Redgres password is incorrect.");
    expect(within(dialog).getByLabelText("Your Redgres password")).toHaveFocus();
  });
});

describe("the name fields", () => {
  const rule = "Use letters, numbers and underscores. Start with a letter or underscore.";

  it("say what is wrong with a database or its user while it is typed", async () => {
    render(<DatabasesPage csrf="c" />);
    fireEvent.click(await screen.findByRole("button", { name: "Create database" }));
    const dialog = screen.getByRole("dialog");
    const database = within(dialog).getByLabelText("Database name");
    const owner = within(dialog).getByLabelText("Project user");
    // The rule stands there from the start, so nothing moves when it is broken.
    expect(database).toHaveAccessibleDescription(expect.stringContaining(rule));
    expect(database).not.toHaveAttribute("aria-invalid", "true");
    fireEvent.change(database, { target: { value: "my-shop" } });
    expect(database).toHaveAccessibleDescription(expect.stringContaining(rule));
    expect(database).toHaveAttribute("aria-invalid", "true");
    expect(within(dialog).getAllByRole("alert")).toHaveLength(1);
    fireEvent.change(database, { target: { value: "x".repeat(64) } });
    expect(within(dialog).getAllByRole("alert")[0]).toHaveTextContent("Use 63 characters or fewer.");
    fireEvent.change(database, { target: { value: "my_shop" } });
    expect(within(dialog).queryByRole("alert")).not.toBeInTheDocument();
    expect(owner).toHaveValue("app_my_shop");
    fireEvent.change(owner, { target: { value: "1shop" } });
    expect(owner).toHaveAccessibleDescription(expect.stringContaining(rule));
    expect(within(dialog).getByRole("button", { name: "Create" })).toBeDisabled();
  });

  it("refuse the name of the database that is being copied", async () => {
    const details = await openShop();
    fireEvent.click(within(details).getByRole("button", { name: "Duplicate" }));
    const field = screen.getByLabelText("New database name");
    fireEvent.change(field, { target: { value: "shop" } });
    expect(field).toHaveAccessibleDescription(expect.stringContaining("The copy needs a name of its own."));
  });
});

describe("the connection rows", () => {
  function stubConnection(body: Record<string, unknown>) {
    stubApi((url) => (url === `${base}/shop/connection` ? Response.json({ database: "shop", owner: "shop_app", ...body }) : undefined));
  }
  const saved = { status: "present", reason: "" };
  const masked = "postgresql://shop_app:********@127.0.0.1:5432/shop?sslmode=require";

  it("say that they work on this server only, and lead to where that can be changed", async () => {
    stubConnection({
      saved_credential: saved,
      masked_direct_url: masked,
      masked_pooled_url: masked.replace("5432", "6432"),
      reach: "server",
    });
    const onOpenSettings = vi.fn();
    render(<DatabasesPage csrf="c" onOpenSettings={onOpenSettings} />);
    fireEvent.click(await screen.findByRole("button", { name: /^shop/ }));
    expect(await screen.findByText(/^These URLs work for programs on this server only\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "open access" }));
    expect(onOpenSettings).toHaveBeenCalledExactlyOnceWith("postgres");
  });

  it("say nothing of the kind when other computers can use them", async () => {
    stubConnection({ saved_credential: saved, masked_direct_url: masked, reach: "network" });
    const details = await openShop();
    expect(details).not.toHaveTextContent("on this server only");
  });

  it("say why they are missing", async () => {
    stubConnection({ saved_credential: { status: "missing", reason: "" }, reach: "server" });
    render(<DatabasesPage csrf="c" />);
    fireEvent.click(await screen.findByRole("button", { name: /^shop/ }));
    expect(await screen.findByText(/has no saved password for this database/)).toHaveTextContent("Rotate makes a new password and saves it.");
    expect(screen.queryByRole("button", { name: "Copy Direct URL" })).not.toBeInTheDocument();
  });
});

describe("copying a connection URL", () => {
  it("answers on the button and leaves the password out of the page", async () => {
    const writeText = stubClipboard(true);
    const details = await openShop();
    const copy = within(details).getByRole("button", { name: "Copy Direct URL" });
    fireEvent.click(copy);
    await waitFor(() => expect(copy).toHaveTextContent("Copied"));
    expect(writeText).toHaveBeenCalledExactlyOnceWith(directUrl);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(document.documentElement.outerHTML).not.toContain(password);
  });

  it("opens the ticket when the browser blocks the clipboard", async () => {
    stubClipboard(false);
    const details = await openShop();
    const copy = within(details).getByRole("button", { name: "Copy Direct URL" });
    fireEvent.click(copy);
    const ticket = await screen.findByRole("alertdialog");
    expect(ticket).toHaveTextContent(directUrl);
    expect(copy).not.toHaveTextContent("Copied");
    expect(screen.getByText("The browser did not allow copying. Use the copy buttons below.")).toBeInTheDocument();
  });

  it("goes back to the button that opened the ticket when it is closed", async () => {
    const details = await openShop();
    const reveal = within(details).getByRole("button", { name: "Reveal" });
    fireEvent.click(reveal);
    await screen.findByRole("alertdialog");
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(document.documentElement.outerHTML).not.toContain(password);
    expect(reveal).toHaveFocus();
  });
});

describe("a saved password that PostgreSQL does not take", () => {
  const outdated =
    "The password that Redgres saved for shop_app is no longer the one that PostgreSQL has, so it is not shown. Rotate the password to get one that works.";

  function stubOutdated(rotate: () => Response) {
    let rotated = false;
    stubApi((url) => {
      if (url.endsWith("/credentials/rotate")) {
        rotated = true;
        return rotate();
      }
      return url.endsWith("/connection/reveal") && !rotated ? Response.json({ error: { code: "conflict", message: outdated } }, { status: 409 }) : undefined;
    });
  }

  async function rotateNow(details: HTMLElement) {
    fireEvent.click(within(details).getByRole("button", { name: "Rotate now" }));
    const dialog = screen.getByRole("dialog", { name: "Rotate password?" });
    fireEvent.change(within(dialog).getByLabelText("Confirm database name"), { target: { value: "shop" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Rotate now" }));
  }

  it("is not shown, and the way to a new one stands beside the reason", async () => {
    stubOutdated(() =>
      Response.json({
        credential: { username: "shop_app", password, one_time: false, urls: { direct: directUrl } },
        resource: { type: "postgres_database", name: "shop" },
      }),
    );
    const details = await openShop();
    fireEvent.click(within(details).getByRole("button", { name: "Reveal" }));
    expect(await within(details).findByRole("alert")).toHaveTextContent(outdated);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    await rotateNow(details);
    const ticket = await screen.findByRole("alertdialog");
    expect(ticket).toHaveTextContent(password);
    expect(ticket).not.toHaveTextContent("no longer the one");
    fireEvent.click(within(ticket).getByRole("button", { name: "Done" }));
    // The button that was pressed is gone.
    expect(details).toContainElement(document.activeElement as HTMLElement);
    expect(within(details).queryByRole("button", { name: "Rotate now" })).not.toBeInTheDocument();
  });

  it("is not copied either", async () => {
    stubOutdated(() => Response.json({}));
    const writeText = stubClipboard(true);
    const details = await openShop();
    const copy = within(details).getByRole("button", { name: "Copy Direct URL" });
    fireEvent.click(copy);
    expect(await within(details).findByRole("alert")).toHaveTextContent(outdated);
    expect(within(details).getByRole("button", { name: "Rotate now" })).toBeEnabled();
    expect(copy).not.toHaveTextContent("Copied");
    expect(writeText).not.toHaveBeenCalled();
  });

  it("has no such way where a new password does not help", async () => {
    const ended = "PostgreSQL refuses every password of shop_app, because the date that was set as its end (VALID UNTIL) has passed.";
    stubApi((url) => (url.endsWith("/connection/reveal") ? Response.json({ error: { code: "conflict", message: ended } }, { status: 409 }) : undefined));
    const details = await openShop();
    fireEvent.click(within(details).getByRole("button", { name: "Reveal" }));
    expect(await within(details).findByRole("alert")).toHaveTextContent(ended);
    expect(within(details).queryByRole("button", { name: "Rotate now" })).not.toBeInTheDocument();
  });

  it("stays the same when the rotation fails, and the page says that nothing was changed", async () => {
    const failed = "PostgreSQL did not save a new password, so nothing was changed.";
    stubOutdated(() => Response.json({ error: { code: "dependency_unavailable", message: failed } }, { status: 503 }));
    const details = await openShop();
    fireEvent.click(within(details).getByRole("button", { name: "Reveal" }));
    await within(details).findByRole("alert");
    await rotateNow(details);
    await waitFor(() => expect(within(details).getByRole("alert")).toHaveTextContent(failed));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("may be a new one when Redgres did not answer the rotation", async () => {
    stubOutdated(() => {
      throw new TypeError("Failed to fetch");
    });
    const details = await openShop();
    fireEvent.click(within(details).getByRole("button", { name: "Reveal" }));
    await within(details).findByRole("alert");
    await rotateNow(details);
    expect(await within(screen.getByRole("dialog")).findByRole("alert")).toHaveTextContent(
      "Redgres did not answer, so the password may have been changed. Reveal shows the one that works.",
    );
  });

  it("is named as not checked when nobody could ask PostgreSQL", async () => {
    stubApi((url) =>
      url.endsWith("/connection/reveal")
        ? Response.json({ credential: { username: "shop_app", password, one_time: false, unchecked: true, urls: { direct: directUrl } } })
        : undefined,
    );
    stubClipboard(true);
    const details = await openShop();
    fireEvent.click(within(details).getByRole("button", { name: "Copy Direct URL" }));
    expect(await within(details).findByRole("alert")).toHaveTextContent("Copied. Redgres could not check whether PostgreSQL still accepts this password.");
    fireEvent.click(within(details).getByRole("button", { name: "Reveal" }));
    expect(await screen.findByRole("alertdialog")).toHaveTextContent("Redgres could not check whether PostgreSQL still accepts this password.");
  });
});

describe("the extensions of the open database", () => {
  it("are asked for only when the closed part is opened, and lead to the page that changes them", async () => {
    const asked: string[] = [];
    const onNavigate = vi.fn();
    stubApi((url) => {
      if (!url.includes("/postgres/extensions")) {
        return undefined;
      }
      asked.push(url);
      return Response.json(extensionsAnswer({ vector: installed(["shop"]), pg_trgm: onIn("blog", "shop"), citext: onIn("blog") }));
    });
    render(<DatabasesPage csrf="c" onNavigate={onNavigate} />);
    fireEvent.click(await screen.findByRole("button", { name: /^shop/ }));
    const details = await screen.findByRole("region", { name: "Database details" });
    const part = (await within(details).findByText("Settings, extensions and data removal")).closest("details")!;
    const extensions = within(part).getByRole("region", { name: "Extensions" });
    // What removes data comes last.
    expect(Array.from(part.querySelectorAll("section"), (section) => section.getAttribute("aria-label"))).toEqual(["Settings", "Extensions", "Remove data"]);
    expect(asked).toEqual([]);
    expect(within(extensions).queryByRole("status")).toBeNull();

    // jsdom leaves out the event that a press on the title brings.
    part.open = true;
    fireEvent(part, new Event("toggle"));
    expect(await within(extensions).findByText(/^On:/)).toHaveTextContent(/^On: vector, pg_trgm\.$/);
    expect(asked).toEqual(["/api/v1/postgres/extensions"]);
    fireEvent.click(within(extensions).getByRole("button", { name: "Open Extensions" }));
    expect(onNavigate).toHaveBeenCalledWith("postgres-extensions");
  });
});
