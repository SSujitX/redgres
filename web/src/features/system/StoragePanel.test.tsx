import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Storage } from "../../api/storage";
import StoragePanel from "./StoragePanel";

const GB = 1024 ** 3;

const full: Storage = {
  disk: { total_bytes: 80 * GB, free_bytes: 41.5 * GB },
  logs: { limit_mb: 1024, choices_mb: [512, 1024], used: null },
  audit: { keep_days: 90, choices_days: [30, 90], max_events: 100000, events: 0, oldest_at: null },
};

function stubServer(first: Partial<Storage> = {}) {
  const state = { answer: (): Response => Response.json({ ...full, ...first }) };
  vi.stubGlobal("fetch", vi.fn(async () => state.answer()));
  return state;
}

afterEach(() => vi.unstubAllGlobals());

describe("disk space", () => {
  it("says what is free and what the logs may take, and leads to that limit", async () => {
    stubServer();
    const onOpenSettings = vi.fn();
    render(<StoragePanel onOpenSettings={onOpenSettings} />);
    expect(screen.getByRole("status")).toHaveTextContent("Loading disk space.");
    expect(await screen.findByText("41.5\u00a0GB free of 80\u00a0GB", { normalizer: (text) => text })).toBeInTheDocument();
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    expect(screen.getByText(/^Server logs may take up to 1\sGB of it\./)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Change the limit" }));
    expect(onOpenSettings).toHaveBeenCalledExactlyOnceWith("records");
    // Nothing is changed on this page.
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("warns when less than a tenth of the disk is free, and leads to what helps", async () => {
    stubServer({ disk: { total_bytes: 100 * GB, free_bytes: 9.9 * GB } });
    const onSelectArticle = vi.fn();
    render(<StoragePanel onSelectArticle={onSelectArticle} />);
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Only 9% of the disk is free. PostgreSQL stops when the disk is full.",
    );
    fireEvent.click(screen.getByRole("button", { name: "What to do" }));
    expect(onSelectArticle).toHaveBeenCalledExactlyOnceWith("disk-space", "doc-if-the-disk-is-full");
  });

  it("does not warn at a tenth, and does not say 0% of a full disk", async () => {
    const server = stubServer({ disk: { total_bytes: 100 * GB, free_bytes: 10 * GB } });
    const view = render(<StoragePanel />);
    await screen.findByText(/free of/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    server.answer = () => Response.json({ ...full, disk: { total_bytes: 100 * GB, free_bytes: 0 } });
    view.rerender(<StoragePanel refreshNonce={1} />);
    expect(await screen.findByRole("alert")).toHaveTextContent("Less than 1% of the disk is free.");
  });

  it("says when the size of the disk is not known", async () => {
    stubServer({ disk: null });
    render(<StoragePanel />);
    expect(await screen.findByText("The size of the disk cannot be read right now.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Change the limit" })).toBeInTheDocument();
  });

  it("offers another try when it could not be loaded, and keeps what it had", async () => {
    const server = stubServer();
    server.answer = () => new Response("", { status: 503 });
    const view = render(<StoragePanel />);
    expect(await screen.findByRole("alert")).toHaveTextContent(/^Redgres did not answer, so the sizes on the disk cannot be shown\.$/);
    server.answer = () => Response.json(full);
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(screen.getByRole("heading", { name: "Disk space" })).toHaveFocus();
    expect(await screen.findByText(/free of/)).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    server.answer = () => new Response("", { status: 500 });
    view.rerender(<StoragePanel refreshNonce={1} />);
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByText(/free of/)).toBeInTheDocument();
  });
});
