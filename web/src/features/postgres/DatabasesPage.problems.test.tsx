import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import DatabasesPage from "./DatabasesPage";

const base = "/api/v1/postgres/databases";

function stubServer(away: (path: string) => boolean) {
  const server = { away, asked: [] as string[] };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      server.asked.push(url);
      if (server.away(url)) {
        return Response.json({ error: { message: "PostgreSQL is unavailable" } }, { status: 503 });
      }
      if (url === base) {
        return Response.json({ databases: [{ name: "shop", owner: "shop_user", size: "8 MB", connection_count: 1 }] });
      }
      if (url === `${base}/shop`) {
        return Response.json({ database: { name: "shop", owner: "shop_user", connection_count: 1 } });
      }
      if (url === `${base}/shop/connection`) {
        return Response.json({ masked_direct_url: "postgresql://shop_user:***@127.0.0.1:5432/shop" });
      }
      if (url === `${base}/shop/tables`) {
        return Response.json({ tables: [{ schema: "public", name: "orders", estimated_rows: 3 }], truncated: false });
      }
      return Response.json({ switches: [] });
    }),
  );
  return server;
}

afterEach(() => vi.unstubAllGlobals());

it("lists the databases once they can be read, and the message is gone before", async () => {
  const server = stubServer(() => true);
  render(<DatabasesPage csrf="c" />);
  expect(await screen.findByRole("alert")).toHaveTextContent(/^PostgreSQL did not answer, so the databases cannot be listed\.$/);
  server.away = () => false;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.getByText("Loading databases.")).toBeInTheDocument();
  expect(document.activeElement).not.toBe(document.body);
  expect(await screen.findByRole("button", { name: /shop/ })).toBeInTheDocument();
});

it("says once that an open database did not load, and one button asks for every part of it", async () => {
  const server = stubServer((url) => url.startsWith(`${base}/shop`));
  render(<DatabasesPage csrf="c" />);
  fireEvent.click(await screen.findByRole("button", { name: /shop/ }));
  expect(await screen.findByText("The tables are not loaded.")).toBeInTheDocument();
  await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(1));
  expect(screen.getByRole("alert")).toHaveTextContent(/^PostgreSQL did not answer, so this database cannot be shown\.$/);

  server.away = () => false;
  server.asked.length = 0;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.getByRole("region", { name: "Database details" })).toHaveFocus();
  expect(await screen.findByRole("button", { name: /orders/ })).toBeInTheDocument();
  expect([...server.asked].sort()).toEqual([`${base}/shop`, `${base}/shop/connection`, `${base}/shop/tables`]);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("lets the tables speak for themselves when only they did not load", async () => {
  const server = stubServer((url) => url === `${base}/shop/tables`);
  render(<DatabasesPage csrf="c" />);
  fireEvent.click(await screen.findByRole("button", { name: /shop/ }));
  expect(await screen.findByRole("alert")).toHaveTextContent(/^PostgreSQL did not answer, so the tables cannot be shown\.$/);
  server.away = () => false;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByRole("button", { name: /orders/ })).toBeInTheDocument();
});
