import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Screen, ScreenEvents } from "./screen";
import { cleanPaste, TerminalSession, withCtrl } from "./session";

/** The part of the screen that the session uses. What is written counts as drawn at once. */
class FakeScreen {
  written = "";
  pasted: string[] = [];
  writable = false;
  disposed = false;
  showsPrompt = true;
  pastesSafely = true;
  arrowPrefix = "\u001b[";
  size = { cols: 80, rows: 24 };
  constructor(readonly events: ScreenEvents) {}
  write(data: string | Uint8Array, done?: () => void) {
    this.written += typeof data === "string" ? data : new TextDecoder().decode(data);
    done?.();
  }
  paste(text: string) {
    this.pasted.push(text);
  }
  setWritable(on: boolean) {
    this.writable = on;
  }
  setTextSize() {}
  mount() {}
  unmount() {}
  focus() {}
  readAloud() {}
  dispose() {
    this.disposed = true;
  }
}

class FakeSocket extends EventTarget {
  static readonly OPEN = 1;
  static all: FakeSocket[] = [];
  static get last() {
    return FakeSocket.all[FakeSocket.all.length - 1];
  }
  readyState = 0;
  binaryType = "";
  sent: (string | Uint8Array)[] = [];
  constructor(
    readonly url: string,
    readonly protocol: string,
  ) {
    super();
    FakeSocket.all.push(this);
  }
  send(data: string | Uint8Array) {
    this.sent.push(data);
  }
  close() {
    this.readyState = 3;
  }
  get notes() {
    return this.sent.filter((data) => typeof data === "string").map((data) => JSON.parse(data) as Record<string, unknown>);
  }
  get typed() {
    return this.sent.filter((data) => typeof data !== "string").map((data) => new TextDecoder().decode(data)).join("");
  }
  accept() {
    this.readyState = 1;
    this.dispatchEvent(new Event("open"));
  }
  say(message: object) {
    this.dispatchEvent(new MessageEvent("message", { data: JSON.stringify(message) }));
  }
  print(text: string) {
    this.dispatchEvent(new MessageEvent("message", { data: new TextEncoder().encode(text).buffer }));
  }
  breakOff() {
    this.readyState = 3;
    this.dispatchEvent(new Event("close"));
  }
}

const started = "2026-12-23T10:00:00Z";
const ready = { type: "ready", offset: 0, replay: 0, reset: false, started_at: started, ends_at: "2026-12-24T10:00:00Z" };
const opened = { key: "k1", resumed: false, user: "root", host: "db1", started_at: started };

let screens: FakeScreen[] = [];
let stored = new Map<string, string>();
let busy = false;
let openAnswer = () => Response.json({ terminal: opened });
let requests: string[] = [];

const newSession = () =>
  new TerminalSession(async (events) => {
    const screen = new FakeScreen(events);
    screens.push(screen);
    return screen as unknown as Screen;
  });

const settle = (time = 0) => vi.advanceTimersByTimeAsync(time);

async function openShell() {
  const session = newSession();
  await session.open("terminal password", "csrf");
  FakeSocket.last.accept();
  FakeSocket.last.say(ready);
  return { session, screen: screens[screens.length - 1], socket: FakeSocket.last };
}

beforeEach(() => {
  vi.useFakeTimers();
  screens = [];
  requests = [];
  busy = false;
  FakeSocket.all = [];
  openAnswer = () => Response.json({ terminal: opened });
  stored = new Map();
  vi.stubGlobal("localStorage", {
    getItem: (key: string) => stored.get(key) ?? null,
    setItem: (key: string, value: string) => void stored.set(key, value),
  });
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    requests.push(`${init?.method ?? "GET"} ${path} ${String(init?.body ?? "")}`);
    if (path.endsWith("/open")) {
      return openAnswer();
    }
    return path.endsWith("/end")
      ? Response.json({ ok: true })
      : Response.json({ terminal: { state: "ready", session: { started_at: started, attached: true, busy } } });
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("takes control characters out of a paste, so that it cannot end itself and run", () => {
  expect(cleanPaste("echo a\u001b[201~\rrm x\u0003\u009b\ttab\n")).toBe("echo a[201~\rrm x\ttab\n");
  expect(cleanPaste("größe → ok")).toBe("größe → ok");
});

it("gives what a key gives together with Ctrl", () => {
  expect(withCtrl("c")).toBe("\u0003");
  expect(withCtrl("Z")).toBe("\u001a");
  expect(withCtrl("[")).toBe("\u001b");
  expect(withCtrl(" ")).toBe("\u0000");
  expect(withCtrl("\u001bOC")).toBe("\u001b[1;5C");
  expect(withCtrl("ä")).toBe("ä");
});

it("sends the password once, the key only over the stream, and neither to the browser's storage", async () => {
  const { session, socket } = await openShell();
  expect(requests).toEqual([
    'POST /api/v1/terminal/open {"password":"terminal password","cols":80,"rows":24}',
  ]);
  expect(socket.url).toBe("ws://localhost:3000/api/v1/terminal/stream");
  expect(socket.protocol).toBe("redgres.terminal.v1");
  expect(socket.notes[0]).toEqual({ type: "attach", key: "k1", cols: 80, rows: 24, after: 0 });
  expect(session.snapshot()).toMatchObject({ phase: "open", user: "root", host: "db1" });
  expect(JSON.stringify(session.snapshot())).not.toContain("k1");
  expect(stored.size).toBe(0);
});

it("leaves the wrong password with the form and opens no stream", async () => {
  openAnswer = () => Response.json({ error: { code: "forbidden", message: "Wrong password" } }, { status: 403 });
  const session = newSession();
  expect((await session.open("wrong", "csrf")).status).toBe(403);
  expect(session.snapshot().phase).toBe("closed");
  expect(FakeSocket.all).toHaveLength(0);
});

it("goes on by itself after a lost connection, from the place it had reached", async () => {
  const { session, screen, socket } = await openShell();
  socket.print("hello");
  socket.breakOff();
  expect(session.snapshot().phase).toBe("lost");
  expect(screen.writable).toBe(false);
  await settle(300);
  const second = FakeSocket.last;
  expect(second).not.toBe(socket);
  second.accept();
  expect(second.notes[0]).toEqual({ type: "attach", key: "k1", cols: 80, rows: 24, after: 5 });
  second.say({ ...ready, offset: 5 });
  expect(session.snapshot().phase).toBe("open");
  expect(screen.writable).toBe(true);
  // What the old connection still says belongs to nobody.
  socket.print("late");
  expect(screen.written).toMatch(/hello$/);
});

it("does not wait for a connection that never answers", async () => {
  const { session, socket } = await openShell();
  socket.breakOff();
  await settle(300);
  // This one neither opens nor fails.
  const silent = FakeSocket.last;
  await settle(8000 + 1000);
  const next = FakeSocket.last;
  expect(next).not.toBe(silent);
  expect(silent.readyState).toBe(3);
  next.accept();
  next.say(ready);
  expect(session.snapshot().phase).toBe("open");
});

it("notices a connection that died without a word", async () => {
  const { session, socket } = await openShell();
  for (let round = 0; round < 5; round += 1) {
    await settle(20_000);
    socket.say({ type: "alive" });
  }
  expect(session.snapshot().phase).toBe("open");
  expect(FakeSocket.all).toHaveLength(1);
  await settle(45_000);
  expect(session.snapshot().phase).toBe("lost");
  await settle(300);
  expect(FakeSocket.last).not.toBe(socket);
});

it("asks for the password again when nothing answers for two minutes", async () => {
  const { session, socket } = await openShell();
  socket.breakOff();
  for (let round = 0; round < 40 && session.snapshot().phase === "lost"; round += 1) {
    await settle(4000);
    FakeSocket.last.breakOff();
  }
  expect(session.snapshot()).toMatchObject({ phase: "closed", reason: "lost" });
  const tries = FakeSocket.all.length;
  await settle(60_000);
  expect(FakeSocket.all).toHaveLength(tries);
});

it("tells the server how far the output is drawn", async () => {
  const { socket } = await openShell();
  const acks = () => socket.notes.filter((note) => note.type === "ack").map((note) => note.offset);
  socket.print("a".repeat(10));
  expect(acks()).toEqual([]);
  await settle(80);
  expect(acks()).toEqual([10]);
  socket.print("b".repeat(64 * 1024));
  expect(acks()).toEqual([10, 10 + 64 * 1024]);
});

it("does not answer what programs of the past asked", async () => {
  const session = newSession();
  await session.open("terminal password", "csrf");
  const socket = FakeSocket.last;
  socket.accept();
  socket.say({ ...ready, offset: 0, replay: 4 });
  const screen = screens[0];
  const write = screen.write.bind(screen);
  // The terminal answers such a question while it draws.
  screen.write = (data, done) => {
    screen.events.onInput("\u001b[1;1R");
    write(data, done);
  };
  socket.print("past");
  expect(socket.typed).toBe("");
  socket.print("now");
  expect(socket.typed).toBe("\u001b[1;1R");
});

it("cuts long input into messages that the server takes", async () => {
  const { session, socket } = await openShell();
  session.type("x".repeat(20_000));
  const parts = socket.sent.filter((data) => typeof data !== "string");
  expect(parts.map((part) => part.length)).toEqual([8192, 8192, 3616]);
});

it("uses the held Ctrl for one key", async () => {
  const { session, socket } = await openShell();
  session.setCtrl(true);
  session.type("c");
  session.type("c");
  expect(socket.typed).toBe("\u0003c");
  expect(session.snapshot().ctrl).toBe(false);
});

it("asks before it pastes several lines into a program that would run them at once", async () => {
  const { session, screen } = await openShell();
  session.paste("one\ntwo");
  expect(screen.pasted).toEqual(["one\ntwo"]);
  screen.pastesSafely = false;
  session.paste("three\nfour");
  expect(screen.pasted).toHaveLength(1);
  expect(session.snapshot().waiting).toEqual({ text: "three\nfour", for: "answer" });
  session.answer(false);
  expect(screen.pasted).toHaveLength(1);
  session.paste("three\nfour");
  session.answer(true);
  expect(screen.pasted).toEqual(["one\ntwo", "three\nfour"]);
});

it("keeps a command until a shell shows its prompt, and never ends it with a new line", async () => {
  const session = newSession();
  session.put("df -h /\n");
  expect(session.snapshot().waiting).toEqual({ text: "df -h /", for: "shell" });
  await session.open("terminal password", "csrf");
  FakeSocket.last.accept();
  FakeSocket.last.say(ready);
  FakeSocket.last.print("root@db1:~# ");
  await settle(1000);
  expect(screens[0].pasted).toEqual(["df -h /"]);
  expect(FakeSocket.last.typed).toBe("");
  expect(session.snapshot().waiting).toBeNull();
});

it("holds a command back while a program is running", async () => {
  const { session, screen } = await openShell();
  await settle(7000);
  busy = true;
  session.put("reboot");
  await settle(1000);
  expect(screen.pasted).toEqual([]);
  expect(session.snapshot().waiting).toEqual({ text: "reboot", for: "command" });
});

it("drops everything of the shell at the sign-out", async () => {
  const { session, screen, socket } = await openShell();
  session.put("later");
  session.forget();
  expect(screen.disposed).toBe(true);
  expect(socket.readyState).toBe(3);
  expect(session.snapshot()).toMatchObject({ phase: "closed", reason: null, waiting: null, host: "" });
  await settle(60_000);
  expect(FakeSocket.all).toHaveLength(1);
});

it.each([
  ["exit", "ended"],
  ["limit", "ended"],
  ["locked", "closed"],
  ["replaced", "closed"],
  ["signed_out", "closed"],
])("does not try again when the server ends the stream with %s", async (reason, phase) => {
  const { session, screen, socket } = await openShell();
  socket.say({ type: "closed", reason, code: 3 });
  socket.breakOff();
  await settle(10_000);
  expect(session.snapshot()).toMatchObject({ phase, reason });
  expect(screen.writable).toBe(false);
  expect(FakeSocket.all).toHaveLength(1);
});

it("remembers the size of the text, and no more than that", async () => {
  const session = newSession();
  session.changeTextSize(2);
  expect(newSession().snapshot().textSize).toBe(15);
  session.changeTextSize(50);
  expect(session.canChangeTextSize(1)).toBe(false);
  expect([...stored]).toEqual([["redgres-terminal-text", "20"]]);
});
