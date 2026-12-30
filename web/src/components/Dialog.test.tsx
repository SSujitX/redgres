import { act, fireEvent, render, screen } from "@testing-library/react";
import { useRef, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import Dialog from "./Dialog";
import { confirmLeave } from "./leaveGuard";
import NameText from "./NameText";
import PasswordField from "./PasswordField";
import { settled } from "../test/settled";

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
  it("has the text of its title as its name, also when a name in it wraps", () => {
    render(
      <Dialog
        title={
          <>
            Turn on pgvector in <NameText value="customer_relationship_management" />?
          </>
        }
        submitting={false}
        onCancel={() => {}}
      />,
    );
    expect(screen.getByRole("dialog", { name: "Turn on pgvector in customer_relationship_management?" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2 }).querySelectorAll("wbr")).toHaveLength(2);
  });

  it("gives the focus to what was pressed when the browser gave it none, as Safari does", () => {
    function Bare() {
      const [open, setOpen] = useState(false);
      return (
        <>
          <a href="#content">Skip to content</a>
          <button type="button" onClick={() => setOpen(true)}>
            Copy
          </button>
          {open ? <Dialog title="Type your password again" submitting={false} onCancel={() => setOpen(false)} /> : null}
        </>
      );
    }
    render(<Bare />);
    const copy = screen.getByRole("button", { name: "Copy" });
    fireEvent.pointerDown(copy);
    fireEvent.click(copy);
    expect(document.body).not.toHaveFocus();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(copy).toHaveFocus();
  });

  it("shows what went wrong as well where the buttons do not stay in view, as above the keyboard of a phone on its side", () => {
    const shown: string[] = [];
    vi.stubGlobal("getComputedStyle", (node: Element) => ({
      position: node.className === "form-actions" ? "static" : "",
      getPropertyValue: () => "",
      scrollPaddingBottom: "0",
    }));
    Element.prototype.scrollIntoView = function (this: Element) {
      shown.push(this.getAttribute("role") ?? this.tagName);
    };
    const dialogWith = (error: string) => (
      <Dialog title="Do it" confirmLabel="Go" submitting={false} error={error} onCancel={() => {}}>
        <input aria-label="Name" />
      </Dialog>
    );
    try {
      const { rerender } = render(dialogWith(""));
      shown.length = 0;
      rerender(dialogWith("Wrong password."));
      // The field comes last, because it matters most.
      expect(shown).toEqual(["alert", "INPUT"]);
    } finally {
      vi.unstubAllGlobals();
      Reflect.deleteProperty(Element.prototype, "scrollIntoView");
    }
  });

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

  it("keeps focus when the page behind it is pressed or takes focus", () => {
    render(
      <section tabIndex={-1} aria-label="Behind">
        <Page />
      </section>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    const dialog = screen.getByRole("dialog");
    // A press beside the dialog would focus the section.
    expect(fireEvent.mouseDown(dialog.parentElement as HTMLElement)).toBe(false);
    expect(fireEvent.mouseDown(screen.getByText("Plain text."))).toBe(true);
    screen.getByRole("region", { name: "Behind" }).focus();
    expect(screen.getByLabelText("Name")).toHaveFocus();
    // A press on its own text focuses the dialog, and Tab goes on from there.
    dialog.focus();
    expect(dialog).toHaveFocus();
    fireEvent.keyDown(dialog, { key: "Tab", shiftKey: true });
    expect(screen.getByRole("button", { name: "Go" })).toHaveFocus();
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("leads Tab back in when its first button is one that nobody sees", () => {
    render(
      <Dialog title="Add a row" submitting={false} confirmLabel="Add" onCancel={() => {}} onConfirm={() => {}}>
        <button type="button" style={{ visibility: "hidden" }}>
          Use the default
        </button>
        <input aria-label="Name" />
      </Dialog>,
    );
    const unseen = screen.getByText("Use the default");
    // A browser gives such a button no focus, and jsdom does.
    unseen.focus = () => {};
    unseen.checkVisibility = () => false;
    const name = screen.getByRole("textbox", { name: "Name" });
    screen.getByRole("button", { name: "Add" }).focus();
    fireEvent.keyDown(document, { key: "Tab" });
    expect(name).toHaveFocus();
    fireEvent.keyDown(document, { key: "Tab", shiftKey: true });
    expect(screen.getByRole("button", { name: "Add" })).toHaveFocus();
  });

  it("asks before something entered is lost, and only the question hears the keys then", () => {
    const onCancel = vi.fn();
    render(
      <Dialog title="New row" unsaved="The new row would be lost." submitting={false} onCancel={onCancel}>
        <textarea aria-label="Name" />
      </Dialog>,
    );
    fireEvent.keyDown(screen.getByLabelText("Name"), { key: "Escape" });
    const question = screen.getByRole("dialog", { name: "Close without keeping it?" });
    expect(question).toHaveTextContent("The new row would be lost.");
    expect(screen.getByRole("button", { name: "Keep editing" })).toHaveFocus();
    fireEvent.keyDown(document.activeElement as HTMLElement, { key: "Escape" });
    expect(question).not.toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "New row" })).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveFocus();
    expect(onCancel).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(onCancel).toHaveBeenCalledOnce();
  });

  it("asks before the page is left, too", () => {
    const onCancel = vi.fn();
    const proceed = vi.fn();
    const dialog = (unsaved: string) => (
      <Dialog title="New row" unsaved={unsaved} submitting={false} onCancel={onCancel}>
        <textarea aria-label="Name" />
      </Dialog>
    );
    const { rerender } = render(dialog(""));
    confirmLeave(proceed);
    expect(proceed).toHaveBeenCalledOnce();
    rerender(dialog("The new row would be lost."));
    act(() => confirmLeave(proceed));
    expect(screen.getByRole("dialog", { name: "Leave without keeping it?" })).toHaveTextContent("The new row would be lost.");
    fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
    expect(proceed).toHaveBeenCalledOnce();
    expect(onCancel).not.toHaveBeenCalled();
    act(() => confirmLeave(proceed));
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(onCancel).toHaveBeenCalledOnce();
    expect(proceed).toHaveBeenCalledTimes(2);
  });

  it("says what went wrong beside the actions, and the password field says it too", () => {
    const { rerender } = render(
      <Dialog title="Save" confirmLabel="Save" error="" submitting={false} onCancel={() => {}}>
        <PasswordField first value="" submitting={false} onChange={() => {}} />
      </Dialog>,
    );
    expect(screen.getByLabelText("Your Redgres password")).toHaveFocus();
    screen.getByRole("button", { name: "Cancel" }).focus();
    rerender(
      <Dialog title="Save" confirmLabel="Save" error="Wrong password." submitting={false} onCancel={() => {}}>
        <PasswordField first value="" submitting={false} onChange={() => {}} />
      </Dialog>,
    );
    expect(screen.getByRole("alert").parentElement).toHaveClass("form-actions");
    expect(screen.getByLabelText("Your Redgres password")).toHaveAccessibleDescription("Wrong password.");
    expect(screen.getByLabelText("Your Redgres password")).toHaveFocus();
  });

  it("sends from a field with several lines only with Ctrl or Cmd", () => {
    const onConfirm = vi.fn();
    render(
      <Dialog title="Edit" confirmLabel="Save" multiline submitting={false} onCancel={() => {}} onConfirm={onConfirm}>
        <textarea aria-label="Notes" />
      </Dialog>,
    );
    // The button shows the keys, and its name stays what it does.
    expect(screen.getByRole("button", { name: "Save" })).toHaveTextContent("Ctrl Enter");
    expect(screen.getByRole("button", { name: "Save" })).toHaveAttribute("aria-keyshortcuts", "Control+Enter Meta+Enter");
    fireEvent.keyDown(screen.getByLabelText("Notes"), { key: "Enter" });
    expect(onConfirm).not.toHaveBeenCalled();
    fireEvent.keyDown(screen.getByLabelText("Notes"), { key: "Enter", ctrlKey: true });
    expect(onConfirm).toHaveBeenCalledOnce();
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
  ])("fades out in %s", async (motion, duration) => {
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
      await settled();
    } finally {
      Reflect.deleteProperty(HTMLElement.prototype, "animate");
      document.documentElement.style.removeProperty("--motion-fast");
    }
  });
});
