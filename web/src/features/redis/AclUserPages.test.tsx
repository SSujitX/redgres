import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import AclUsersPage from "./AclUsersPage";

// The server sends 500 at once. A few show the same and are drawn faster.
const pageSize = 30;
const everyone = Array.from({ length: 72 }, (_, index) => {
  const username = `shop-${String(index).padStart(4, "0")}`;
  return { username, enabled: true, key_pattern: `${username}:*`, preset: "app", protected: false, rule_fidelity: "exact" };
});

let asked: string[] = [];
let broken = false;

beforeEach(() => {
  asked = [];
  broken = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), "http://console.test");
      if (url.pathname !== "/api/v1/redis/users") {
        return Response.json({ state: "ok", user: { ...everyone[70], commands: [], categories: [] } });
      }
      asked.push(url.search);
      if (broken) {
        return Response.json({ state: "unavailable", reason: "unreachable" });
      }
      const q = url.searchParams.get("q") ?? "";
      const from = Number(url.searchParams.get("cursor") ?? 0);
      const found = everyone.filter((user) => user.username.includes(q));
      const next = from + pageSize < found.length ? { next_cursor: String(from + pageSize) } : {};
      return Response.json({ state: "ok", users: found.slice(from, from + pageSize), total: found.length, truncated: "next_cursor" in next, ...next });
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

const rows = () => within(screen.getByRole("list", { name: "ACL users" })).getAllByRole("listitem");

describe("thousands of ACL users", () => {
  it("come page by page, and none twice", async () => {
    render(<AclUsersPage csrf="c" />);
    expect(await screen.findByText("30 of 72 users shown")).toBeInTheDocument();
    expect(rows()).toHaveLength(30);
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("60 of 72 users shown")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(await screen.findByText("72 users")).toBeInTheDocument();
    expect(new Set(rows().map((row) => row.textContent)).size).toBe(72);
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
    expect(asked).toEqual(["", "?cursor=30", "?cursor=60"]);
  });

  it("are searched on the server, also those that are not on the page yet", async () => {
    render(<AclUsersPage csrf="c" />);
    const field = await screen.findByRole("searchbox", { name: "Search ACL users" });
    fireEvent.change(field, { target: { value: " shop-0071 " } });
    fireEvent.submit(field);
    expect(await screen.findByText("1 user")).toBeInTheDocument();
    expect(rows()).toHaveLength(1);
    fireEvent.change(field, { target: { value: "none" } });
    fireEvent.submit(field);
    expect(await screen.findByText("No ACL user has “none” in the name.")).toBeInTheDocument();
    fireEvent.change(field, { target: { value: "" } });
    expect(await screen.findByText("30 of 72 users shown")).toBeInTheDocument();
    expect(asked).toEqual(["", "?q=shop-0071", "?q=none", ""]);
  });

  it("are searched again when Redis did not answer", async () => {
    render(<AclUsersPage csrf="c" />);
    const field = await screen.findByRole("searchbox", { name: "Search ACL users" });
    fireEvent.change(field, { target: { value: "shop-0071" } });
    broken = true;
    fireEvent.submit(field);
    const again = await screen.findByRole("button", { name: "Try again" });
    broken = false;
    fireEvent.click(again);
    expect(await screen.findByText("1 user")).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "Search ACL users" })).toHaveValue("shop-0071");
    expect(asked).toEqual(["", "?q=shop-0071", "?q=shop-0071"]);
  });

  it("stay on the page when the next ones do not come", async () => {
    render(<AclUsersPage csrf="c" />);
    const more = await screen.findByRole("button", { name: "Load more" });
    broken = true;
    fireEvent.click(more);
    expect(await screen.findByRole("alert")).toHaveTextContent("Redis did not answer, so the ACL users cannot be listed.");
    expect(rows()).toHaveLength(30);
    broken = false;
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("60 of 72 users shown")).toBeInTheDocument();
  });

  it("lead to each other, also from one that the list has not come to", async () => {
    render(<AclUsersPage csrf="c" focusUsername="shop-0070" focusNonce={1} />);
    const strip = await screen.findByRole("toolbar", { name: "ACL users" });
    await waitFor(() => expect(within(strip).getByRole("button", { name: "shop-0070" })).toHaveAttribute("aria-current", "true"));
    await act(async () => fireEvent.click(within(strip).getByRole("button", { name: "shop-0029" })));
    expect(within(strip).getByRole("button", { name: "shop-0029" })).toHaveAttribute("aria-current", "true");
  });
});

it("a short list has no search", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ state: "ok", users: everyone.slice(0, 12), total: 12, truncated: false })),
  );
  render(<AclUsersPage csrf="c" />);
  expect(await screen.findByText("shop-0011")).toBeInTheDocument();
  expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
  expect(screen.queryByText("12 users")).not.toBeInTheDocument();
});
