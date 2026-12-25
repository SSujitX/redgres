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
  expect(fileSender.snapshot()).toEqual({ sending: null, error: "" });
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
  expect(fileSender.snapshot().sending).toMatchObject({ received: 0, lost: true });
  await settle(1_000);
  expect(fileSender.snapshot().sending?.lost).toBe(true);
  // The browser knows before the time is over.
  window.dispatchEvent(new Event("online"));
  await settle();
  expect(fileSender.snapshot().sending).toBeNull();
  expect(sent.filter(({ method }) => method === "POST")).toHaveLength(1);
});

it.each([
  [404, "not_found", "The server does not have the first part of the file any more. Choose it again."],
  [401, "unauthorized", "The server says why."],
])("stops when the server says %i", async (status, code, words) => {
  answers = [() => Response.json({ error: { code, message: "The server says why." } }, { status })];
  fileSender.send(place, file, "password of the file", "owner pw", "csrf");
  await settle();
  expect(fileSender.snapshot()).toEqual({ sending: null, error: words });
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
  expect(fileSender.snapshot().error).toBe("Your Redgres password is incorrect.");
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
  expect(fileSender.snapshot()).toEqual({ sending: null, error: "" });
});
