import { useLayoutEffect } from "react";
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { leaveNeedsAnswer, oneTimeTicketOpen, useLeaveGuard } from "./leaveGuard";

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
