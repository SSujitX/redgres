import { afterEach, describe, expect, it, vi } from "vitest";
import { copyText, copyTextFromPromise } from "./copyText";

function stubClipboard(clipboard: unknown) {
  vi.stubGlobal("navigator", { ...window.navigator, clipboard });
}

function stubExecCommand(result: boolean) {
  Object.defineProperty(document, "execCommand", { configurable: true, value: vi.fn(() => result) });
}

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document, "execCommand");
});

describe("copyText", () => {
  it("reports success from the clipboard API", async () => {
    const writeText = vi.fn(async () => {});
    stubClipboard({ writeText });
    expect(await copyText("value")).toBe(true);
    expect(writeText).toHaveBeenCalledWith("value");
  });

  it("falls back when the clipboard API refuses, and leaves nothing in the page", async () => {
    stubClipboard({ writeText: vi.fn(async () => Promise.reject(new Error("denied"))) });
    stubExecCommand(true);
    expect(await copyText("value")).toBe(true);
    expect(document.querySelector("textarea")).toBeNull();
  });

  it("gives focus back to the control that asked for the copy", async () => {
    stubClipboard(undefined);
    stubExecCommand(true);
    const button = document.body.appendChild(document.createElement("button"));
    button.focus();
    expect(await copyText("value")).toBe(true);
    expect(button).toHaveFocus();
    button.remove();
  });

  it("reports failure when the browser refuses both ways", async () => {
    stubClipboard(undefined);
    stubExecCommand(false);
    expect(await copyText("value")).toBe(false);
    expect(document.querySelector("textarea")).toBeNull();
  });
});

describe("copyTextFromPromise", () => {
  it("keeps a refused write apart from a failed request", async () => {
    vi.stubGlobal("ClipboardItem", class {});
    stubClipboard({ write: vi.fn(async () => Promise.reject(new Error("denied"))) });
    stubExecCommand(false);
    expect(await copyTextFromPromise(async () => "value")).toBe(false);
    await expect(copyTextFromPromise(async () => Promise.reject(new Error("request failed")))).rejects.toThrow(
      "request failed",
    );
  });
});
