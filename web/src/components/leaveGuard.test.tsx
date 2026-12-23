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
    const { question, stay, leave } = useUnsavedGuard(true, onLeave);
    return question ? (
      <>
        <button type="button" onClick={leave}>
          Leave {name}
        </button>
        <button type="button" onClick={stay}>
          Stay with {name}
        </button>
      </>
    ) : null;
  }

  function askToLeave(proceed: () => void) {
    fireEvent.click(screen.getByRole("button", { name: "Away" }));
    expect(proceed).not.toHaveBeenCalled();
  }

  it("ask one after the other before the way out goes on, what lies on top first", () => {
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
    askToLeave(proceed);
    fireEvent.click(screen.getByRole("button", { name: "Stay with keys" }));
    expect(second).not.toHaveBeenCalled();
    askToLeave(proceed);
    fireEvent.click(screen.getByRole("button", { name: "Leave keys" }));
    expect(second).toHaveBeenCalledOnce();
    expect(proceed).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Leave rows" }));
    expect(first).toHaveBeenCalledOnce();
    expect(proceed).toHaveBeenCalledOnce();
    view.unmount();
    expect(leaveNeedsAnswer()).toBe(false);
  });
});
