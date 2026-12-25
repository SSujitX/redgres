import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { fileSender } from "./fileSender";

type Sent = { method: string; path: string; size: number; type: string | null };
let sent: Sent[];
let has: number;
let answers: ((sent: Sent) => Response | null)[];
const file = new File([new Uint8Array(25)], "redgres-db1.age");
const place = { id: "a".repeat(32), received_bytes: 0, piece_bytes: 10 };

beforeEach(() => {
  vi.useFakeTimers();
  sent = [];
  has = 0;
  answers = [];
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const one = {
      method: init?.method ?? "GET",
      path: String(input).split("/backups/file/")[1],
      size: init?.body instanceof ArrayBuffer ? init.body.byteLength : 0,
      type: new Headers(init?.headers).get("Content-Type"),
    };
    sent.push(one);
    const special = answers.shift()?.(one);
    if (special) {
      return special;
    }
    if (one.method === "PUT") {
      has += one.size;
      return Response.json({ received_bytes: has });
    }
    return Response.json({}, { status: 202 });
  });
});
afterEach(() => {
  fileSender.forget();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const settle = (time = 0) => vi.advanceTimersByTimeAsync(time);

it("sends one piece after the other and then asks to open the file", async () => {
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle();
  expect(sent.map(({ method, path, size }) => [method, path.replace(place.id, "ID"), size])).toEqual([
    ["PUT", "ID?offset=0", 10],
    ["PUT", "ID?offset=10", 10],
    ["PUT", "ID?offset=20", 5],
    ["POST", "ID/open", 0],
  ]);
  expect(sent[0].type).toBe("application/octet-stream");
  expect(sent[3].type).toBe("application/json");
  expect(fileSender.snapshot()).toEqual({ sending: null, error: null });
});

it("goes on where the server has it, also when the page did not know", async () => {
  has = 20;
  answers = [() => Response.json({ error: { code: "conflict", fields: { received_bytes: "20" } } }, { status: 409 })];
  fileSender.send({ ...place, received_bytes: 10 }, file, "password of the file", "owner pw", "csrf");
  await settle();
  expect(sent.map(({ path }) => path.split("?")[1])).toEqual(["offset=10", "offset=20", undefined]);
});

it("waits when the connection is gone, and goes on by itself", async () => {
  answers = [
    () => {
      throw new TypeError("Failed to fetch");
    },
    () => new Response("<html>Bad gateway</html>", { status: 502 }),
  ];
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle();
  expect(fileSender.snapshot().sending).toMatchObject({ received: 0, trouble: "lost" });
  await settle(1_000);
  expect(fileSender.snapshot().sending?.trouble).toBe("lost");
  // The browser knows before the time is over.
  window.dispatchEvent(new Event("online"));
  await settle();
  expect(fileSender.snapshot().sending).toBeNull();
  expect(sent.filter(({ method }) => method === "POST")).toHaveLength(1);
});

const refusal = (status: number, code: string, fields?: object) => () =>
  Response.json({ error: { code, message: "The server says why.", fields } }, { status });

it.each<[number, string, object | undefined, object]>([
  [404, "not_found", undefined, { text: "The server does not have the first part of the file any more." }],
  [401, "unauthorized", undefined, { text: "The server says why." }],
  [400, "validation_error", { offset: "invalid" }, { text: "The server says why." }],
  [
    409,
    "conflict",
    { reason: "no_space", need_bytes: `${3 * 1024 ** 3}`, free_bytes: `${2 * 1024 ** 3}` },
    { text: "There is not enough room: 3\u00a0GB are needed, 2\u00a0GB are free.", way: "room" },
  ],
])("stops when the server says %i %s", async (status, code, fields, error) => {
  answers = [refusal(status, code, fields)];
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle(60_000);
  expect(fileSender.snapshot()).toEqual({ sending: null, error });
  expect(sent).toHaveLength(1);
});

it.each([
  [409, "operation_in_progress"],
  [429, "rate_limited"],
  [503, "dependency_unavailable"],
])("keeps trying when the server is only busy, and does not blame the connection: %i", async (status, code) => {
  answers = [refusal(status, code)];
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle();
  expect(fileSender.snapshot().sending?.trouble).toBe("refused");
  await settle(1_000);
  expect(sent.at(-1)?.method).toBe("POST");
  expect(fileSender.snapshot()).toEqual({ sending: null, error: null });
});

it("sends a piece again that broke off on its way, but not for ever", async () => {
  const broken = refusal(400, "validation_error");
  answers = [broken, broken];
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle();
  expect(fileSender.snapshot().sending?.trouble).toBe("lost");
  await settle(3_000);
  expect(fileSender.snapshot()).toEqual({ sending: null, error: null });

  has = 0;
  answers = Array.from({ length: 20 }, () => broken);
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle(120_000);
  expect(fileSender.snapshot()).toEqual({ sending: null, error: { text: "Your connection breaks off again and again." } });
});

it("sends smaller pieces over a line that is too slow for a large one", async () => {
  const big = new File([new Uint8Array(1024 * 1024)], "big.age");
  const slow = () => {
    vi.setSystemTime(Date.now() + 121_000);
    return refusal(400, "validation_error")();
  };
  answers = [slow, slow, slow];
  fileSender.send({ ...place, piece_bytes: 1024 * 1024 }, big, "password of the file", "owner pw", "csrf");
  await settle(20_000);
  // Never smaller than this, or a large file would take for ever.
  expect(sent.map(({ size }) => size / 1024).slice(0, 5)).toEqual([1024, 512, 256, 256, 256]);
  expect(fileSender.snapshot()).toEqual({ sending: null, error: null });
});

it("says that the owner password was wrong, and asks before the window closes only while it sends", async () => {
  const leave = () => {
    const event = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  };
  answers = [
    () => {
      expect(leave()).toBe(true);
      return null;
    },
    () => null,
    () => null,
    () => Response.json({ error: { code: "reauth_required", message: "x" } }, { status: 403 }),
  ];
  fileSender.send(place, file, "password of the file", "wrong", "csrf");
  await settle();
  expect(fileSender.snapshot().error).toEqual({ text: "Your Redgres password is incorrect." });
  expect(leave()).toBe(false);
});

it("forgets the file and the passwords at once", async () => {
  answers = [
    () => {
      throw new TypeError("Failed to fetch");
    },
  ];
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle();
  fileSender.forget();
  await settle(60_000);
  expect(sent).toHaveLength(1);
  expect(fileSender.snapshot()).toEqual({ sending: null, error: null });
});
