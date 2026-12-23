import { useLayoutEffect } from "react";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { confirmLeave, leaveNeedsAnswer, oneTimeTicketOpen, useLeaveGuard, useUnsavedGuard } from "./leaveGuard";

afterEach(cleanup);

function Ticket() {
  useLeaveGuard(true, false, () => {});
  return <p>secret</p>;
}

describe("useLeaveGuard", () => {
  it("guards from the moment the password is on the page", () => {
    let guarded: boolean | null = null;
    function Page() {
      // Runs with the commit that shows the ticket, before the browser takes a click.
      useLayoutEffect(() => {
        guarded = leaveNeedsAnswer();
      }, []);
      return <Ticket />;
    }
    const { unmount } = render(<Page />);
    expect(guarded).toBe(true);
    unmount();
    expect(oneTimeTicketOpen()).toBe(false);
  });
});

describe("two things to lose", () => {
  function Unsaved({ name, onLeave }: { name: string; onLeave: () => void }) {
    const { question, stay, leave } = useUnsavedGuard(`The ${name} are lost.`, onLeave);
    return question ? (
      <>
        <p>{question}</p>
        <button type="button" onClick={leave}>
          Leave {name}
        </button>
        <button type="button" onClick={stay}>
          Stay with {name}
        </button>
      </>
    ) : null;
  }

  it("ask once and name both, so that staying loses neither", () => {
    const proceed = vi.fn();
    const first = vi.fn();
    const second = vi.fn();
    const view = render(
      <>
        <button type="button" onClick={() => confirmLeave(proceed)}>
          Away
        </button>
        <Unsaved name="rows" onLeave={first} />
        <Unsaved name="keys" onLeave={second} />
      </>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Away" }));
    // What was opened last lies on top, so its question is the one on screen.
    screen.getByText("The keys are lost. The rows are lost.");
    fireEvent.click(screen.getByRole("button", { name: "Stay with keys" }));
    expect(first).not.toHaveBeenCalled();
    expect(second).not.toHaveBeenCalled();
    expect(proceed).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "Away" }));
    fireEvent.click(screen.getByRole("button", { name: "Leave keys" }));
    expect(first).toHaveBeenCalledOnce();
    expect(second).toHaveBeenCalledOnce();
    expect(proceed).toHaveBeenCalledOnce();
    view.unmount();
    expect(leaveNeedsAnswer()).toBe(false);
  });
});
