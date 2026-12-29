import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { extensionsAnswer, installed, onIn, silentExtensions, type ExtensionsBody } from "../../../e2e/extensions-data";
import DatabaseExtensions from "./DatabaseExtensions";

let list: ExtensionsBody;
let listAnswer: (() => Response) | null;
let asked: string[];
const onNavigate = vi.fn();

beforeEach(() => {
  list = extensionsAnswer(
    { vector: installed(["shop"]), pg_trgm: onIn("blog", "shop"), citext: onIn("blog") },
    {
      databases: [
        { name: "blog", known: true, others: [] },
        { name: "shop", known: true, others: ["timescaledb"] },
        { name: "wiki", known: false, others: [] },
      ],
    },
  );
  listAnswer = null;
  asked = [];
  vi.stubGlobal("fetch", async (input: RequestInfo | URL) => {
    asked.push(String(input));
    return listAnswer ? listAnswer() : Response.json(list);
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const settle = () => act(async () => void (await new Promise((done) => setTimeout(done, 0))));
/** The part of the page of the open database that is closed at first. */
function show(db: string) {
  return render(
    <details>
      <summary>Settings, extensions and data removal</summary>
      <DatabaseExtensions db={db} onNavigate={onNavigate} />
    </details>,
  );
}
/** Opens or closes it as a press on its title does. jsdom leaves out the event that tells of it. */
async function toggle(open: boolean) {
  const part = document.querySelector("details")!;
  part.open = open;
  fireEvent(part, new Event("toggle"));
  await settle();
}

it("asks nothing and says nothing as long as the part is closed", async () => {
  show("shop");
  await settle();
  expect(asked).toEqual([]);
  expect(screen.queryByRole("status")).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("names what is on in the open database, the listed ones first, and leads to the page that changes it", async () => {
  show("shop");
  await toggle(true);
  // The owner opened it, and the name of the database is not part of the question.
  expect(asked).toEqual(["/api/v1/postgres/extensions"]);
  expect(screen.getByText(/^On:/)).toHaveTextContent(/^On: vector, pg_trgm, timescaledb\.$/);
  expect(screen.queryByRole("status")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Open Extensions" }));
  expect(onNavigate).toHaveBeenCalledWith("postgres-extensions");
});

it("says so when none is on, and when PostgreSQL could not be asked about this database", async () => {
  list = extensionsAnswer({}, { databases: ["shop", { name: "wiki", known: false, others: [] }] });
  const first = show("shop");
  await toggle(true);
  expect(screen.getByText("None is on.")).toBeInTheDocument();
  first.unmount();

  const second = show("wiki");
  await toggle(true);
  expect(screen.getByText("PostgreSQL could not be asked about this database.")).toBeInTheDocument();
  second.unmount();

  // A database that the list of the server does not hold is not called empty.
  show("other");
  await toggle(true);
  expect(screen.getByText("Which are on in this database is not known here.")).toBeInTheDocument();
  expect(screen.queryByText("None is on.")).toBeNull();
});

it("has a problem of its own with one way to try again, and the way to the page stays", async () => {
  listAnswer = () => Response.json({ error: { code: "dependency_unavailable", message: "PostgreSQL is unavailable." } }, { status: 503 });
  show("shop");
  await toggle(true);
  expect(screen.getByRole("alert")).toHaveTextContent("PostgreSQL did not answer, so the extensions of this database cannot be listed.");
  expect(screen.getByRole("button", { name: "Open Extensions" })).toBeInTheDocument();

  listAnswer = () => Response.json(silentExtensions);
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByRole("status")).toHaveTextContent("Loading the extensions of this database.");
  await settle();
  expect(screen.getByRole("alert")).toHaveTextContent("PostgreSQL did not answer, so the extensions of this database cannot be listed.");

  listAnswer = null;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  await settle();
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByText(/^On:/)).toHaveTextContent("On: vector, pg_trgm, timescaledb.");
  expect(asked).toHaveLength(3);
});

it("asks again every time the part is opened, because the page Extensions can have changed it", async () => {
  show("blog");
  await toggle(true);
  expect(screen.getByText(/^On:/)).toHaveTextContent("On: pg_trgm, citext.");
  await toggle(false);
  list = extensionsAnswer({ pg_trgm: onIn("blog") });
  await toggle(true);
  expect(asked).toHaveLength(2);
  expect(screen.getByText(/^On:/)).toHaveTextContent(/^On: pg_trgm\.$/);
});
