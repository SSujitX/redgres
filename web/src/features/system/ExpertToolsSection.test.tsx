import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import ExpertToolsSection from "./ExpertToolsSection";

const csrf = "expert-tools-csrf".padEnd(64, "0");
const both = { pgadmin: "https://pgadmin.example.com", redisinsight: "https://redis.example.com" };

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("ExpertToolsSection", () => {
  it("opens the tools from Overview, without a login and without their addresses", () => {
    render(<ExpertToolsSection csrf={csrf} toolLinks={both} />);
    expect(screen.getAllByRole("button").map((button) => button.textContent)).toEqual(["Open pgAdmin", "Open Redis Insight"]);
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
    expect(document.body.innerHTML).not.toContain("example.com");
  });

  it("offers only what has an address, and nothing without one", () => {
    const view = render(<ExpertToolsSection csrf={csrf} toolLinks={{ redisinsight: both.redisinsight }} />);
    expect(screen.getAllByRole("button").map((button) => button.textContent)).toEqual(["Open Redis Insight"]);
    view.rerender(<ExpertToolsSection csrf={csrf} toolLinks={{}} />);
    expect(view.container).toBeEmptyDOMElement();
  });

  it("closes the empty tab and says why when the server refuses", async () => {
    const popup = { closed: false, location: { replace: vi.fn() }, close: vi.fn() };
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({ ok: false, status: 404, headers: new Headers(), json: async () => ({}) })),
    );
    render(<ExpertToolsSection csrf={csrf} toolLinks={both} />);
    fireEvent.click(screen.getByRole("button", { name: "Open pgAdmin" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("This tool is not set up.");
    expect(popup.close).toHaveBeenCalled();
    expect(popup.location.replace).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Open pgAdmin" })).toBeEnabled();
  });
});
