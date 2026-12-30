import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DatabaseDetails, DatabaseListItem, TableItem } from "../../api/postgres";
import { headingPlace } from "../docs/places";
import DatabasesPage from "./DatabasesPage";
import { laravelLine } from "./urlForm";

const base = "/api/v1/postgres/databases";
const password = "canary-password-32-characters-xx";
const url = `postgresql://app_shop:${password}@127.0.0.1:5432/shop?sslmode=require`;
const forNode = url.replace("?", "?uselibpqcompat=true&");
const pooledUrl = url.replace("5432", "6432");
const losesRows = /^PHP, Laravel, or Go with lib\/pq, such as Gitea or Grafana\?/;

const managed: DatabaseDetails = {
  name: "shop",
  owner: "app_shop",
  size: "42 MB",
  connection_count: 3,
  managed: true,
  can_take_over: true,
  connection_limit: 20,
  owner_connections: 7,
  security: { owner_can_login: true, owner_is_superuser: false },
  saved_credential: { status: "present" },
};
const byHand: DatabaseDetails = { ...managed, managed: false, saved_credential: { status: "missing" } };

let list: DatabaseListItem[];
let pending = false;
let details: DatabaseDetails;
let tables: TableItem[];
let pgBouncer: boolean;
let limitAnswer: () => Response;
let sent: { method: string; url: string; body: unknown }[];

beforeEach(() => {
  list = [{ name: "shop", owner: "app_shop", size: "42 MB", connection_count: 3, managed: true }];
  pending = false;
  details = managed;
  tables = [{ schema: "public", name: "items", owner: "app_shop", readable: true, estimated_rows: 5 }];
  pgBouncer = false;
  limitAnswer = () => Response.json({ database: "shop", owner: "app_shop", connection_limit: 60 });
  sent = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).split("?")[0];
      const method = init?.method ?? "GET";
      if (method !== "GET") {
        sent.push({ method, url: String(input), body: JSON.parse(String(init?.body ?? "null")) });
      }
      switch (path) {
        case base:
          return Response.json({ databases: list, truncated: false, sizes_pending: pending });
        case `${base}/shop`:
          return Response.json({ database: details });
        case `${base}/shop/tables`:
          return Response.json({ tables, truncated: false });
        case `${base}/shop/connection-limit`:
          return limitAnswer();
        case `${base}/shop/connection`:
          return Response.json(
            details.saved_credential?.status === "present"
              ? {
                  saved_credential: { status: "present" },
                  masked_direct_url: url.replace(password, "********"),
                  ...(pgBouncer ? { masked_pooled_url: pooledUrl.replace(password, "********") } : {}),
                  reach: "server",
                }
              : { saved_credential: { status: "missing" } },
          );
        case `${base}/shop/connection/reveal`:
          return Response.json({
            credential: { username: "app_shop", password, urls: { direct: url, ...(pgBouncer ? { pooled: pooledUrl } : {}), reach: "server" } },
          });
        default:
          return Response.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 });
      }
    }),
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(navigator, "clipboard");
});

function clipboard() {
  const writeText = vi.fn(async (_text: string) => {});
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  return writeText;
}

async function open() {
  const onSelectArticle = vi.fn();
  render(<DatabasesPage csrf="c" onSelectArticle={onSelectArticle} />);
  fireEvent.click(await screen.findByRole("button", { name: /^shop/ }));
  const region = await screen.findByRole("region", { name: "Database details" });
  await waitFor(() => expect(region).toHaveAttribute("aria-busy", "false"));
  return { region, onSelectArticle };
}

const words = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();

describe("a database that was made by hand", () => {
  it("is marked in the list, and one that is closed to Redgres has no size", async () => {
    list = [
      { name: "blog", owner: "blog", size: "8 MB", connection_count: 0, managed: false },
      { name: "site1", owner: "site1", size: "", size_bytes: null, connection_count: 2, managed: false },
      { name: "shop", owner: "app_shop", size: "42 MB", connection_count: 1, managed: true },
    ];
    render(<DatabasesPage csrf="c" />);
    const rows = within(await screen.findByRole("list", { name: "Databases" }))
      .getAllByRole("button")
      .map(words);
    expect(rows).toEqual([
      "blog Made by hand blog 8.0 MB 0 connections",
      "site1 Made by hand, closed to Redgres site1 Size unknown 2 connections",
      "shop app_shop 42.0 MB 1 connection",
    ]);
  });

  it("is not called closed while PostgreSQL still measures it", async () => {
    list = [{ name: "blog", owner: "blog", size: "", size_bytes: null, connection_count: 0, managed: false }];
    pending = true;
    render(<DatabasesPage csrf="c" />);
    const row = within(await screen.findByRole("list", { name: "Databases" })).getByRole("button");
    expect(words(row)).toBe("blog Made by hand blog Measuring 0 connections");
  });

  it("says what does not work with it, and offers the command that hands it over", async () => {
    details = { ...byHand, owner: 'it\'s "mine"' };
    const writeText = clipboard();
    const { region, onSelectArticle } = await open();
    const note = within(region).getByRole("region", { name: "Made by hand" });
    expect(words(note)).toContain('Redgres has no rights on its user it\'s "mine". So it cannot change the password, copy, restore or delete this database');
    fireEvent.click(within(note).getByRole("button", { name: "Copy the command that hands the user over" }));
    await waitFor(() =>
      expect(writeText).toHaveBeenCalledWith(
        `runuser -u postgres -- psql -X -v role='it'\\''s "mine"' <<<'GRANT :"role" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE'`,
      ),
    );
    fireEvent.click(within(note).getByRole("button", { name: "What the command does" }));
    expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-databases", headingPlace("A database that was made by hand"));

    for (const name of ["Rotate", "Duplicate", "Restore from a backup"]) {
      expect(within(region).queryByRole("button", { name })).toBeNull();
    }
    expect(within(region).getByRole("button", { name: "Delete database" })).toBeDisabled();
    expect(within(region).getByRole("button", { name: "Empty tables" })).toBeDisabled();
    expect(within(region).queryByRole("button", { name: "Change the connection limit" })).toBeNull();
    // Rotate would not help here.
    expect(words(region)).toContain("Redgres has no saved password for this database, so it cannot show the connection URLs.");
    expect(words(region)).not.toContain("Rotate makes a new password");
  });

  it("is an ordinary one after the command has run", async () => {
    details = { ...byHand, size: "", size_bytes: null };
    list = [{ name: "shop", owner: "app_shop", size: "", size_bytes: null, connection_count: 3, managed: false }];
    const { region } = await open();
    details = { ...managed, saved_credential: { status: "missing" } };
    list = [{ name: "shop", owner: "app_shop", size: "42 MB", connection_count: 3, managed: true }];
    fireEvent.click(within(region).getByRole("button", { name: "Check again" }));
    expect(await within(region).findByRole("button", { name: "Rotate" })).toBeEnabled();
    expect(within(region).queryByRole("region", { name: "Made by hand" })).toBeNull();
    expect(words(region)).toContain("Rotate makes a new password and saves it.");
    // The list knows it as well.
    fireEvent.click(screen.getByRole("button", { name: "All databases" }));
    const rows = within(await screen.findByRole("list", { name: "Databases" }))
      .getAllByRole("button")
      .map(words);
    expect(rows).toEqual(["shop app_shop 42.0 MB 3 connections"]);
  });

  it("is not handed over when its user is an administrator", async () => {
    details = { ...byHand, can_take_over: false, size: "", size_bytes: null };
    const { region, onSelectArticle } = await open();
    const note = within(region).getByRole("region", { name: "Made by hand" });
    expect(words(note)).toContain("The user has rights of an administrator, so Redgres does not take it over.");
    expect(within(note).queryByRole("button", { name: /^Copy/ })).toBeNull();
    fireEvent.click(within(note).getByRole("button", { name: "a user of its own" }));
    expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-databases", headingPlace("A database that was made by hand"));
    expect(words(region)).toContain("Size unknown");
    // Said once, above.
    expect(words(note)).toContain("The database is also closed to Redgres, so its size and tables are not shown.");
  });
});

describe("tables of another user", () => {
  it("are listed with their owner, cannot be opened, and lead to the repair", async () => {
    tables = [
      { schema: "public", name: "items", owner: "app_shop", readable: true, estimated_rows: 5 },
      { schema: "public", name: "orders", owner: "postgres", readable: false, estimated_rows: 9000 },
      { schema: "public", name: "users", owner: "postgres", readable: false, estimated_rows: 12 },
    ];
    const { region, onSelectArticle } = await open();
    const index = await within(region).findByRole("region", { name: "Tables" });
    expect((await within(index).findAllByRole("button")).map(words)).toEqual(["items 5", "orders postgres 9,000", "users postgres 12"]);
    expect(within(index).getByRole("button", { name: /^items/ })).toBeEnabled();
    expect(within(index).getByRole("button", { name: /^orders/ })).toBeDisabled();
    expect(words(region)).toContain(
      "2 tables belong to the user postgres, and the user of this database has no rights on them. So your application cannot use them.",
    );
    fireEvent.click(within(region).getByRole("button", { name: "How to repair that" }));
    expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-databases", headingPlace("Tables of another user"));
  });

  it("say so for one table, and for several owners", async () => {
    tables = [{ schema: "public", name: "orders", owner: "postgres", readable: false }];
    const { region } = await open();
    await waitFor(() =>
      expect(words(region)).toContain(
        "1 table belongs to the user postgres, and the user of this database has no rights on it. So your application cannot use it.",
      ),
    );
    cleanup();
    tables = [
      { schema: "public", name: "a", owner: "postgres", readable: false },
      { schema: "public", name: "b", owner: "bob", readable: false },
    ];
    const again = await open();
    await waitFor(() => expect(words(again.region)).toContain("2 tables belong to other users"));
  });
});

describe("the connections of the user", () => {
  async function openLimit(region: HTMLElement) {
    fireEvent.click(within(region).getByRole("button", { name: "Change the connection limit" }));
    return screen.getByRole("dialog", { name: "Change the connection limit" });
  }

  it("stand beside their limit, which the owner can change", async () => {
    const { region } = await open();
    expect(words(region)).toContain("7 of 20 connections in use");
    const dialog = await openLimit(region);
    expect(words(dialog)).toContain("How many connections app_shop may hold at the same time. It holds 7 now.");
    const field = within(dialog).getByLabelText("Connections at most");
    const save = within(dialog).getByRole("button", { name: "Save" });
    expect(field).toHaveValue("20");
    expect(save).toBeDisabled();
    for (const wrong of ["1", "501", "0", "x", "-5", "2.5"]) {
      fireEvent.change(field, { target: { value: wrong } });
      expect(within(dialog).getByRole("alert")).toHaveTextContent("From 2 to 500.");
      fireEvent.click(save);
    }
    expect(sent).toEqual([]);
    fireEvent.change(field, { target: { value: "60" } });
    details = { ...managed, connection_limit: 60 };
    fireEvent.click(save);
    await waitFor(() => expect(words(region)).toContain("7 of 60 connections in use"));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(sent).toEqual([{ method: "PUT", url: `${base}/shop/connection-limit`, body: { connection_limit: 60 } }]);
  });

  it("can be without a limit", async () => {
    const { region } = await open();
    const dialog = await openLimit(region);
    fireEvent.click(within(dialog).getByLabelText("No limit"));
    details = { ...managed, connection_limit: null };
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(words(region)).toContain("3 open connections"));
    expect(words(region)).toContain("Connections at mostNo limit");
    expect(sent.map(({ body }) => body)).toEqual([{ connection_limit: null }]);
  });

  it("stay as they were when PostgreSQL refuses, and say why", async () => {
    limitAnswer = () =>
      Response.json(
        {
          error: {
            code: "dependency_unavailable",
            message: "All 100 connections of PostgreSQL are in use. Stop a program that holds too many, then try again.",
          },
        },
        { status: 503 },
      );
    const { region } = await open();
    const dialog = await openLimit(region);
    fireEvent.change(within(dialog).getByLabelText("Connections at most"), { target: { value: "60" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByText(/All 100 connections of PostgreSQL are in use/)).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Connections at most")).toHaveValue("60");
  });

  it("warn when all of them are in use", async () => {
    details = { ...managed, owner_connections: 20 };
    const { region } = await open();
    expect(words(region)).toContain("All 20 connections of the user app_shop are in use, so PostgreSQL refuses new ones.");
    fireEvent.click(within(region).getByRole("button", { name: "Change the limit" }));
    expect(screen.getByRole("dialog", { name: "Change the connection limit" })).toBeInTheDocument();
  });
});

describe("the URL for a kind of program", () => {
  it("is the one of Node.js when that is chosen, on the page and in the clipboard", async () => {
    const writeText = clipboard();
    const { region, onSelectArticle } = await open();
    expect(within(region).getByLabelText("Most programs")).toBeChecked();
    fireEvent.click(within(region).getByRole("button", { name: "Copy Direct URL" }));
    await waitFor(() => expect(writeText).toHaveBeenLastCalledWith(url));
    await within(region).findByText("Copied");

    fireEvent.click(within(region).getByLabelText("Node.js with pg"));
    expect(within(region).queryByText("Copied")).toBeNull();
    expect(words(region)).toContain("?uselibpqcompat=true&sslmode=require");
    fireEvent.click(within(region).getByRole("button", { name: "Copy Direct URL" }));
    await waitFor(() => expect(writeText).toHaveBeenLastCalledWith(forNode));
    fireEvent.click(within(region).getByRole("button", { name: "Which one do I need?" }));
    expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-connect", headingPlace("Node.js and Prisma"));
  });

  it("is chosen in the ticket as well", async () => {
    const writeText = clipboard();
    const { region } = await open();
    fireEvent.click(within(region).getByRole("button", { name: "Reveal" }));
    const ticket = await screen.findByRole("alertdialog");
    fireEvent.click(within(ticket).getByLabelText("Node.js with pg"));
    fireEvent.click(within(ticket).getByRole("button", { name: "Copy Direct URL" }));
    await waitFor(() => expect(writeText).toHaveBeenLastCalledWith(forNode));
    fireEvent.click(within(ticket).getByLabelText("Most programs"));
    expect(within(ticket).queryByText("Copied")).toBeNull();
    expect(words(ticket)).not.toContain("uselibpqcompat");
  });

  const choices = (inside: HTMLElement) =>
    within(inside)
      .getAllByRole("radio")
      .map((radio) => words(radio.closest("label")!));
  const chosenAbout = (inside: HTMLElement) => within(inside).getByRole("group", { name: "Copy the URL for" });

  it("names the programs that lose rows at the pooled URL before one is chosen", async () => {
    pgBouncer = true;
    const { region } = await open();
    expect(choices(region)).toEqual(["Most programs", "Node.js with pg", "Go with lib/pq", "PHP, Laravel"]);
    expect(within(region).getByLabelText("Most programs")).toBeChecked();
    expect(chosenAbout(region)).toHaveAccessibleDescription(losesRows);
    fireEvent.click(within(region).getByRole("button", { name: "Reveal" }));
    const ticket = await screen.findByRole("alertdialog");
    expect(chosenAbout(ticket)).toHaveAccessibleDescription(losesRows);
  });

  it("does not ask about them without PgBouncer", async () => {
    const { region } = await open();
    expect(choices(region)).toEqual(["Most programs", "Node.js with pg"]);
    expect(words(region)).not.toContain("lib/pq");
    expect(chosenAbout(region)).not.toHaveAttribute("aria-describedby");
    expect(words(region)).toContain("The copied URL contains the real password.");
  });

  it("has the setting of lib/pq for Go, and leads to where Gitea takes it", async () => {
    pgBouncer = true;
    const writeText = clipboard();
    const { region, onSelectArticle } = await open();
    fireEvent.click(within(region).getByLabelText("Go with lib/pq"));
    expect(words(region).match(/\?sslmode=require&binary_parameters=yes/g)).toHaveLength(2);
    fireEvent.click(within(region).getByRole("button", { name: "Copy Pooled URL" }));
    await waitFor(() => expect(writeText).toHaveBeenLastCalledWith(`${pooledUrl}&binary_parameters=yes`));
    fireEvent.click(within(region).getByRole("button", { name: "Where Gitea and others take it" }));
    expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-connect", headingPlace("PHP, Laravel and Go with lib/pq"));
  });

  it("stays the same for PHP, and the line that Laravel needs stands below it to copy", async () => {
    pgBouncer = true;
    const writeText = clipboard();
    const { region, onSelectArticle } = await open();
    fireEvent.click(within(region).getByLabelText("PHP, Laravel"));
    expect(chosenAbout(region)).toHaveAccessibleDescription(/rows get lost without an error/);
    // PHP 8.5 complains about the old name, and one before 8.4 does not know the new one.
    expect(laravelLine).toBe(
      String.raw`'options' => [(PHP_VERSION_ID >= 80500 ? Pdo\Pgsql::ATTR_DISABLE_PREPARES : PDO::PGSQL_ATTR_DISABLE_PREPARES) => true],`,
    );
    const copyUrl = within(region).getByRole("button", { name: "Copy Pooled URL" });
    fireEvent.click(copyUrl);
    await waitFor(() => expect(copyUrl).toHaveTextContent("Copied"));
    expect(writeText).toHaveBeenLastCalledWith(pooledUrl);
    // Only one thing is in the clipboard.
    fireEvent.click(within(region).getByRole("button", { name: "Copy the line for Laravel" }));
    await waitFor(() => expect(copyUrl).not.toHaveTextContent("Copied"));
    expect(writeText).toHaveBeenLastCalledWith(laravelLine);
    fireEvent.click(within(region).getByRole("button", { name: "Other PHP, and lost rows" }));
    expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-connect", headingPlace("PHP, Laravel and Go with lib/pq"));
  });

  it("no longer says in the ticket that the URL is copied when the line for Laravel is", async () => {
    pgBouncer = true;
    const writeText = clipboard();
    const { region } = await open();
    fireEvent.click(within(region).getByRole("button", { name: "Reveal" }));
    const ticket = await screen.findByRole("alertdialog");
    fireEvent.click(within(ticket).getByLabelText("PHP, Laravel"));
    const copyUrl = within(ticket).getByRole("button", { name: "Copy Pooled URL" });
    fireEvent.click(copyUrl);
    await waitFor(() => expect(copyUrl).toHaveTextContent("Copied"));
    fireEvent.click(within(ticket).getByRole("button", { name: "Copy the line for Laravel" }));
    await waitFor(() => expect(copyUrl).not.toHaveTextContent("Copied"));
    expect(writeText).toHaveBeenLastCalledWith(laravelLine);
  });

  it.each(["Most programs", "Node.js with pg", "Go with lib/pq", "PHP, Laravel"])(
    "says with %s that a copied URL contains the password, which the page masks",
    async (choice) => {
      pgBouncer = true;
      const { region } = await open();
      fireEvent.click(within(region).getByLabelText(choice));
      expect(words(region)).toContain("A copied URL contains the real password.");
    },
  );

  it("says that a container needs another address", async () => {
    const { region, onSelectArticle } = await open();
    fireEvent.click(within(region).getByRole("button", { name: "needs another address" }));
    expect(onSelectArticle).toHaveBeenLastCalledWith("postgres-connect", headingPlace("Where does the application run?"));
  });
});

describe("the way in from another server", () => {
  it("is offered where there is no database, and where one has no tables", async () => {
    list = [];
    const onSelectArticle = vi.fn();
    render(<DatabasesPage csrf="c" onSelectArticle={onSelectArticle} />);
    fireEvent.click(await screen.findByRole("button", { name: "Bring a database from another server" }));
    expect(onSelectArticle).toHaveBeenCalledExactlyOnceWith("postgres-move-in");
    cleanup();

    list = [{ name: "shop", owner: "app_shop", size: "7 MB", managed: true }];
    tables = [];
    const opened = await open();
    fireEvent.click(await within(opened.region).findByRole("button", { name: "bring them from another server" }));
    expect(opened.onSelectArticle).toHaveBeenCalledExactlyOnceWith("postgres-move-in");
  });
});

it("says before a copy how long applications stay out", async () => {
  const { region } = await open();
  fireEvent.click(within(region).getByRole("button", { name: "Duplicate" }));
  expect(words(screen.getByRole("dialog"))).toContain(
    "Copying closes the 3 open connections to shop. Until the copy is complete, applications cannot use shop.",
  );
});
