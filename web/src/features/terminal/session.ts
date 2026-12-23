import { useSyncExternalStore } from "react";
import { endTerminal, fetchTerminal, openTerminal, type OpenedShell } from "../../api/terminal";
import type { ApiErrorBody, ApiResult } from "../../api/client";
import type { Screen, ScreenEvents } from "./screen";

/**
 * The one shell this page has opened. It lives beside the pages, not in one of them, so that the
 * owner can look something up elsewhere in the console and come back to it. The key that opens
 * the stream is kept here, in memory, and goes with a reload or with the sign-out.
 */

export type Phase =
  /** No shell on this page. The password opens one. */
  | "closed"
  | "connecting"
  | "open"
  /** The connection broke. The screen stays while Redgres tries again. */
  | "lost"
  /** The shell is gone. Its last output stays readable. */
  | "ended";

/** Why a stream ended, as the server says it, and `lost` when it stopped saying anything. */
export type Reason = "exit" | "ended" | "limit" | "locked" | "replaced" | "signed_out" | "denied" | "lost";

/** Text that should go to the prompt and cannot yet, or needs an answer first. */
export type Waiting = {
  text: string;
  for: "shell" | "command" | "answer";
};

export type TerminalState = {
  phase: Phase;
  reason: Reason | null;
  /** The code of a shell that ended by itself. */
  code: number;
  user: string;
  host: string;
  startedAt: string;
  endsAt: string;
  waiting: Waiting | null;
  /** The next key is pressed together with Ctrl, for keyboards that have no such key. */
  ctrl: boolean;
  textSize: number;
};

type StreamMessage =
  | { type: "ready"; offset: number; replay: number; reset: boolean; started_at: string; ends_at: string }
  | { type: "skip"; offset: number }
  | { type: "alive" }
  | { type: "closed"; reason: Reason; code?: number };

export type SoftKey = "escape" | "tab" | "left" | "up" | "right" | "down" | "pipe";

type LoadScreen = (events: ScreenEvents, size: number) => Promise<Screen>;

const protocol = "redgres.terminal.v1";
/** The server keeps the key this long after a lost connection. */
const keyLives = 120_000;
const retryAfter = [300, 1000, 2000, 4000];
/** Some networks take a connection and never answer. */
const answersWithin = 8000;
/** The server says something every 20 seconds. After this much silence nobody is there. */
const silentFor = 45_000;
/** The server takes 16 KiB in one message. */
const largestMessage = 8 * 1024;
const confirmEvery = 64 * 1024;
const confirmAfter = 80;
/** A prompt has appeared when nothing was printed for this long. */
const quietFor = 300;
const promptWithin = 6000;

const cancelSequence = "\x18";
const fullReset = "\x1bc";
const outputLeftOut = "\r\n\x1b[0;7m Some output is left out: it came faster than this page could draw it. \x1b[0m\r\n";

const sizeKey = "redgres-terminal-text";
const sizes = { smallest: 11, normal: 13, largest: 20 };

function storedSize(): number {
  try {
    const size = Number(window.localStorage.getItem(sizeKey));
    return size >= sizes.smallest && size <= sizes.largest ? size : sizes.normal;
  } catch {
    return sizes.normal;
  }
}

/** What a paste may hold: text, tabs and line ends. A control character could end the paste and run the rest. */
export function cleanPaste(text: string): string {
  return text.replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f]/g, "");
}

/** What a key gives together with Ctrl, or the text as it is. */
export function withCtrl(text: string): string {
  const arrow = /^\u001b[[O]([A-D])$/.exec(text);
  if (arrow) {
    return `\u001b[1;5${arrow[1]}`;
  }
  if (text === " ") {
    return "\u0000";
  }
  const code = text.toUpperCase().charCodeAt(0);
  return text.length === 1 && code >= 0x40 && code <= 0x5f ? String.fromCharCode(code & 0x1f) : text;
}

const closed: TerminalState = {
  phase: "closed",
  reason: null,
  code: 0,
  user: "root",
  host: "",
  startedAt: "",
  endsAt: "",
  waiting: null,
  ctrl: false,
  textSize: sizes.normal,
};

export class TerminalSession {
  private state: TerminalState = { ...closed, textSize: storedSize() };
  private readonly listeners = new Set<() => void>();
  private screen: Screen | null = null;
  private onLeave: () => void = () => {};
  private socket: WebSocket | null = null;
  private key = "";
  /** Counts the shells, so that nothing of an earlier one is taken for the present one. */
  private shell = 0;
  private received = 0;
  private drawn = 0;
  private confirmed = 0;
  private confirmTimer = 0;
  private replayLeft = 0;
  private replaying = false;
  private silenceTimer = 0;
  private lostSince = 0;
  private tries = 0;
  private retryTimer = 0;
  private lastOutput = 0;
  /** When this page started the shell. 0 for a shell it took over. */
  private newSince = 0;
  private promptTimer = 0;

  constructor(private readonly loadScreen: LoadScreen) {}

  /* ------------------------------------------------------------- Store */

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly snapshot = () => this.state;

  private set(next: Partial<TerminalState>) {
    this.state = { ...this.state, ...next };
    this.listeners.forEach((listener) => listener());
  }

  /* ----------------------------------------------------------- The page */

  /** Shows the screen in the page. The result takes it out again and leaves the shell running. */
  show(holder: HTMLElement, onLeave: () => void): () => void {
    this.onLeave = onLeave;
    this.screen?.mount(holder);
    return () => {
      this.screen?.unmount();
      this.onLeave = () => {};
    };
  }

  focus() {
    this.screen?.focus();
  }

  readAloud(on: boolean) {
    this.screen?.readAloud(on);
  }

  changeTextSize(step: number) {
    const textSize = Math.min(sizes.largest, Math.max(sizes.smallest, this.state.textSize + step));
    this.screen?.setTextSize(textSize);
    this.set({ textSize });
    try {
      window.localStorage.setItem(sizeKey, String(textSize));
    } catch {
      // The size still holds until the page is loaded again.
    }
  }

  canChangeTextSize(step: number): boolean {
    const size = this.state.textSize + step;
    return size >= sizes.smallest && size <= sizes.largest;
  }

  /* ---------------------------------------------------- Open and close */

  /** Checks the password on the server and connects. The answer is for the form. */
  async open(password: string, csrf: string): Promise<ApiResult<{ terminal?: OpenedShell } & ApiErrorBody>> {
    const shell = this.shell;
    if (!this.screen) {
      const loaded = await this.loadScreen(this.events(), this.state.textSize);
      if (shell !== this.shell) {
        loaded.dispose();
        throw new DOMException("The page was left", "AbortError");
      }
      this.screen = loaded;
    }
    const { screen } = this;
    const result = await openTerminal(password, screen.size, csrf);
    if (shell !== this.shell) {
      throw new DOMException("The page was left", "AbortError");
    }
    const opened = result.status === 200 ? result.body.terminal : undefined;
    if (!opened) {
      return result;
    }
    // The same shell goes on where this page stopped. Another one starts on an empty screen.
    if (opened.started_at !== this.state.startedAt) {
      this.shell += 1;
      this.received = 0;
      this.drawn = 0;
      this.confirmed = 0;
      screen.write(cancelSequence + fullReset);
    }
    this.key = opened.key;
    this.lostSince = 0;
    this.tries = 0;
    this.newSince = opened.resumed ? 0 : Date.now();
    this.set({
      phase: "connecting",
      reason: null,
      code: 0,
      user: opened.user,
      host: opened.host,
      startedAt: opened.started_at,
      ctrl: false,
    });
    this.connect();
    return result;
  }

  /** Ends the shell on the server. */
  async end(csrf: string): Promise<ApiResult<ApiErrorBody>> {
    const shell = this.shell;
    const result = await endTerminal(csrf);
    // The stream says so as well, unless the connection is lost just now.
    if (result.status === 200 && shell === this.shell && this.state.phase !== "closed") {
      this.finish("ended");
    }
    return result;
  }

  /** Back to the password, with nothing of the last shell left. */
  startOver() {
    this.drop();
    this.set({ ...closed, textSize: this.state.textSize, waiting: this.state.waiting });
  }

  /** After the sign-out nothing stays in the page. */
  forget() {
    this.drop();
    this.set({ ...closed, textSize: this.state.textSize });
  }

  private drop() {
    this.shell += 1;
    this.disconnect();
    this.key = "";
    window.clearTimeout(this.promptTimer);
    this.screen?.dispose();
    this.screen = null;
  }

  private disconnect() {
    window.clearTimeout(this.retryTimer);
    window.clearTimeout(this.confirmTimer);
    window.clearTimeout(this.silenceTimer);
    window.removeEventListener("online", this.retryNow);
    const { socket } = this;
    this.socket = null;
    socket?.close();
  }

  /* ----------------------------------------------------- The connection */

  private connect() {
    this.disconnect();
    const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
    const socket = new WebSocket(`${scheme}//${window.location.host}/api/v1/terminal/stream`, protocol);
    socket.binaryType = "arraybuffer";
    this.socket = socket;
    let answered = false;
    const gone = () => {
      if (this.socket === socket) {
        this.disconnect();
        this.lose(answered);
      }
    };
    const expect = (within: number) => {
      window.clearTimeout(this.silenceTimer);
      this.silenceTimer = window.setTimeout(gone, within);
    };
    expect(answersWithin);
    socket.addEventListener("open", () => {
      if (this.socket === socket && this.screen) {
        socket.send(
          JSON.stringify({ type: "attach", key: this.key, ...this.screen.size, after: this.received }),
        );
      }
    });
    socket.addEventListener("message", (event: MessageEvent<ArrayBuffer | string>) => {
      if (this.socket !== socket) {
        return;
      }
      answered = true;
      expect(silentFor);
      if (typeof event.data === "string") {
        this.take(JSON.parse(event.data) as StreamMessage);
      } else {
        this.takeOutput(new Uint8Array(event.data));
      }
    });
    socket.addEventListener("close", gone);
  }

  private take(message: StreamMessage) {
    switch (message.type) {
      case "ready":
        this.lostSince = 0;
        this.tries = 0;
        if (message.reset) {
          this.screen?.write(cancelSequence + fullReset);
        }
        this.received = message.offset;
        this.drawn = message.offset;
        this.confirmed = message.offset;
        this.replayLeft = message.replay;
        this.replaying = message.replay > 0;
        this.lastOutput = Date.now();
        this.screen?.setWritable(true);
        this.set({ phase: "open", reason: null, startedAt: message.started_at, endsAt: message.ends_at });
        this.sendSize();
        this.putWaiting();
        return;
      case "skip":
        this.received = message.offset;
        // A cut sequence ends first. A program that fills the screen draws it again by itself.
        this.screen?.write(cancelSequence);
        this.screen?.write(this.screen.showsPrompt ? outputLeftOut : "", this.whenDrawn(message.offset, true));
        return;
      case "alive":
        return;
      case "closed":
        this.finish(message.reason, message.code ?? 0);
    }
  }

  private takeOutput(bytes: Uint8Array) {
    this.lastOutput = Date.now();
    const earlier = bytes.subarray(0, this.replayLeft);
    if (earlier.length > 0) {
      this.replayLeft -= earlier.length;
      const last = this.replayLeft === 0;
      this.draw(earlier, () => {
        if (last) {
          this.replaying = false;
        }
      });
    }
    const now = bytes.subarray(earlier.length);
    if (now.length > 0) {
      this.draw(now);
    }
  }

  private draw(bytes: Uint8Array, then?: () => void) {
    this.received += bytes.length;
    const confirm = this.whenDrawn(this.received);
    this.screen?.write(bytes, () => {
      then?.();
      confirm();
    });
  }

  /** The server waits when the page is too far behind, so it hears how far the drawing is. */
  private whenDrawn(offset: number, atOnce = false): () => void {
    const { shell } = this;
    return () => {
      if (shell !== this.shell) {
        return;
      }
      this.drawn = Math.max(this.drawn, offset);
      if (atOnce || this.drawn - this.confirmed >= confirmEvery) {
        this.confirm();
      } else if (this.confirmTimer === 0) {
        this.confirmTimer = window.setTimeout(() => this.confirm(), confirmAfter);
      }
    };
  }

  private confirm() {
    window.clearTimeout(this.confirmTimer);
    this.confirmTimer = 0;
    if (this.drawn > this.confirmed && this.send(JSON.stringify({ type: "ack", offset: this.drawn }))) {
      this.confirmed = this.drawn;
    }
  }

  private send(message: string | Uint8Array<ArrayBuffer>): boolean {
    if (this.socket?.readyState !== WebSocket.OPEN) {
      return false;
    }
    this.socket.send(message);
    return true;
  }

  private sendSize() {
    if (this.state.phase === "open" && this.screen) {
      this.send(JSON.stringify({ type: "resize", ...this.screen.size }));
    }
  }

  /* -------------------------------------------------- The end of a stream */

  private finish(reason: Reason, code = 0) {
    this.disconnect();
    this.key = "";
    window.clearTimeout(this.promptTimer);
    this.screen?.setWritable(false);
    const gone = reason === "exit" || reason === "ended" || reason === "limit";
    const waiting = this.state.waiting?.for === "shell" ? this.state.waiting : null;
    this.set({ phase: gone ? "ended" : "closed", reason, code, waiting, ctrl: false });
  }

  private lose(answered: boolean) {
    this.lostSince ||= Date.now();
    this.screen?.setWritable(false);
    if (Date.now() - this.lostSince >= keyLives) {
      this.finish("lost");
      return;
    }
    this.set({ phase: "lost", ctrl: false });
    if (!answered) {
      // A refused stream has no reason. This request finds out whether the console session is over.
      void fetchTerminal().catch(() => {});
    }
    window.addEventListener("online", this.retryNow);
    const wait = retryAfter[Math.min(this.tries, retryAfter.length - 1)];
    this.tries += 1;
    this.retryTimer = window.setTimeout(this.retryNow, wait);
  }

  private readonly retryNow = () => {
    if (this.state.phase === "lost" && this.socket === null) {
      this.connect();
    }
  };

  /* --------------------------------------------------------------- Input */

  private events(): ScreenEvents {
    return {
      onInput: (data) => this.type(data),
      onBinary: (data) => this.sendInput(Uint8Array.from(data, (char) => char.charCodeAt(0))),
      onPaste: (text) => this.paste(text),
      onResize: () => this.sendSize(),
      onLeave: () => this.onLeave(),
    };
  }

  /** What the owner types, and what the terminal answers when a program asks it something. */
  type(data: string) {
    // Programs of the past asked, and got their answer then.
    if (this.replaying) {
      return;
    }
    if (this.state.ctrl) {
      this.set({ ctrl: false });
      data = withCtrl(data);
    }
    this.sendInput(new TextEncoder().encode(data));
  }

  private sendInput(bytes: Uint8Array<ArrayBuffer>) {
    if (this.state.phase !== "open") {
      return;
    }
    for (let at = 0; at < bytes.length; at += largestMessage) {
      this.send(bytes.subarray(at, at + largestMessage));
    }
  }

  setCtrl(ctrl: boolean) {
    this.set({ ctrl });
  }

  /** A key of the row that a phone shows, because its keyboard does not have it. */
  press(key: SoftKey) {
    const arrows = { left: "D", up: "A", right: "C", down: "B" };
    this.type(
      key in arrows
        ? `${this.screen?.arrowPrefix ?? "\u001b["}${arrows[key as keyof typeof arrows]}`
        : { escape: "\u001b", tab: "\t", pipe: "|" }[key as "escape" | "tab" | "pipe"],
    );
    this.focus();
  }

  /** Several lines would run at once in a program that cannot tell a paste from typing, so that needs a yes. */
  paste(text: string) {
    const clean = cleanPaste(text);
    if (clean === "" || this.state.phase !== "open" || !this.screen) {
      return;
    }
    if (/[\r\n]/.test(clean) && !this.screen.pastesSafely) {
      this.set({ waiting: { text: clean, for: "answer" } });
      return;
    }
    this.screen.paste(clean);
  }

  /* ------------------------------------------------- A command to put in */

  /** Puts a command at the prompt, as soon as there is one. It does not run it. */
  put(text: string) {
    this.set({ waiting: { text: cleanPaste(text).trimEnd(), for: "shell" } });
    this.putWaiting();
  }

  /** The owner's answer about the text that waits. */
  answer(putIn: boolean) {
    const { waiting } = this.state;
    this.set({ waiting: null });
    if (putIn && waiting && this.state.phase === "open") {
      this.screen?.paste(waiting.text);
    }
    this.focus();
  }

  private putWaiting() {
    if (this.state.waiting?.for !== "shell" || this.state.phase !== "open") {
      return;
    }
    window.clearTimeout(this.promptTimer);
    const { shell } = this;
    const starts = () => Date.now() - this.newSince < promptWithin;
    const look = async () => {
      // A new shell reads its settings before it shows a prompt.
      const quiet = this.lastOutput + quietFor - Date.now();
      if (quiet > 0 && starts()) {
        this.promptTimer = window.setTimeout(() => void look(), quiet);
        return;
      }
      const busy = await this.isBusy();
      const { waiting, phase } = this.state;
      if (shell !== this.shell || phase !== "open" || waiting?.for !== "shell") {
        return;
      }
      if (!busy && this.screen?.showsPrompt) {
        this.set({ waiting: null });
        this.paste(waiting.text);
        this.focus();
      } else if (starts()) {
        this.promptTimer = window.setTimeout(() => void look(), quietFor);
      } else {
        this.set({ waiting: { ...waiting, for: "command" } });
      }
    };
    void look();
  }

  /** Whether a command is running in the shell. When nobody knows, it counts as running. */
  async isBusy(): Promise<boolean> {
    try {
      const result = await fetchTerminal();
      const running = result.status === 200 ? result.body.terminal?.session : undefined;
      return running === undefined || running?.busy === true;
    } catch {
      return true;
    }
  }
}

export const terminalSession = new TerminalSession(async (events, size) => {
  const { Screen } = await import("./screen");
  return Screen.load(events, size);
});

export function useTerminal(): TerminalState {
  return useSyncExternalStore(terminalSession.subscribe, terminalSession.snapshot);
}
