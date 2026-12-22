import { act, fireEvent, render, screen } from "@testing-library/react";
import { useRef, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import Dialog from "./Dialog";

/** A page with one button that opens a dialog. */
function Page({ submitting = false, onConfirm = () => {} }: { submitting?: boolean; onConfirm?: () => void }) {
  const [open, setOpen] = useState(false);
  const openerRef = useRef<HTMLButtonElement | null>(null);
  return (
    <>
      <button ref={openerRef} type="button" onClick={() => setOpen(true)}>
        Open
      </button>
      {open ? (
        <Dialog
          title="Do it"
          intro="Plain text."
          confirmLabel="Go"
          submitting={submitting}
          returnFocusRef={openerRef}
          onCancel={() => setOpen(false)}
          onConfirm={onConfirm}
        >
          <input aria-label="Name" />
        </Dialog>
      ) : null}
    </>
  );
}

function open(props: Parameters<typeof Page>[0] = {}) {
  const view = render(<Page {...props} />);
  fireEvent.click(screen.getByRole("button", { name: "Open" }));
  return view;
}

describe("Dialog", () => {
  it("closes with Escape and gives focus back to what opened it", () => {
    open();
    expect(screen.getByLabelText("Name")).toHaveFocus();
    fireEvent.keyDown(screen.getByLabelText("Name"), { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Open" })).toHaveFocus();
  });

  it("still hears the keys after a press on its plain text", () => {
    open();
    // The browser then moves focus to the page body.
    (document.activeElement as HTMLElement).blur();
    fireEvent.keyDown(document.body, { key: "Tab" });
    expect(screen.getByLabelText("Name")).toHaveFocus();
    (document.activeElement as HTMLElement).blur();
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("leaves Escape to an input method that is composing", () => {
    open();
    fireEvent.keyDown(screen.getByLabelText("Name"), { key: "Escape", isComposing: true });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("neither closes nor sends again while a request is running, and keeps focus", () => {
    const onConfirm = vi.fn();
    open({ submitting: true, onConfirm });
    const go = screen.getByRole("button", { name: "Go" });
    go.focus();
    fireEvent.click(go);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.keyDown(go, { key: "Escape" });
    expect(onConfirm).not.toHaveBeenCalled();
    expect(screen.getByRole("dialog")).toHaveAttribute("aria-busy", "true");
    expect(go).toHaveFocus();
  });

  it("puts Cancel before the action, in the markup too", () => {
    open();
    const names = screen.getByRole("dialog").querySelectorAll(".form-actions button");
    expect([...names].map((button) => button.textContent)).toEqual(["Cancel", "Go"]);
  });

  it("fades out before it goes, once, and cannot confirm on the way", async () => {
    const onConfirm = vi.fn();
    let finish: () => void = () => {};
    const animate = vi.fn(() => ({ finished: new Promise<void>((resolve) => (finish = resolve)) }));
    Object.defineProperty(HTMLElement.prototype, "animate", { configurable: true, value: animate });
    document.documentElement.style.setProperty("--motion-fast", "120ms");
    try {
      open({ onConfirm });
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      fireEvent.click(screen.getByRole("button", { name: "Go" }));
      expect(animate).toHaveBeenCalledTimes(1);
      expect(screen.getByRole("dialog")).toBeInTheDocument();
      await act(async () => finish());
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Open" })).toHaveFocus();
      expect(onConfirm).not.toHaveBeenCalled();
    } finally {
      delete (HTMLElement.prototype as { animate?: unknown }).animate;
      document.documentElement.style.removeProperty("--motion-fast");
    }
  });

  it.each([
    ["120ms", 120],
    // The same time as the build writes it.
    [".12s", 120],
    ["0ms", 0],
  ])("fades out in %s", (motion, duration) => {
    document.documentElement.style.setProperty("--motion-fast", motion);
    const animate = vi.fn(() => ({ finished: Promise.resolve(), cancel: () => {}, addEventListener: () => {} }));
    Object.defineProperty(HTMLElement.prototype, "animate", { configurable: true, value: animate });
    try {
      open();
      fireEvent.keyDown(screen.getByLabelText("Name"), { key: "Escape" });
      if (duration > 0) {
        expect((animate.mock.calls[0] as unknown[])[1]).toMatchObject({ duration });
      } else {
        expect(animate).not.toHaveBeenCalled();
      }
    } finally {
      Reflect.deleteProperty(HTMLElement.prototype, "animate");
      document.documentElement.style.removeProperty("--motion-fast");
    }
  });
});
