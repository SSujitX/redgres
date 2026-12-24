import { expect, it } from "vitest";
import { isPrivateConnection } from "./connection";

it.each([
  ["https://console.example.com", true],
  ["https://203.0.113.10", true],
  ["http://127.0.0.1:8790", true],
  ["http://127.0.0.2:8790", true],
  ["http://localhost:8790", true],
  ["http://[::1]:8790", true],
  ["http://203.0.113.10:8989", false],
  ["http://[2001:db8::10]:8989", false],
  ["http://console.example.com", false],
  ["http://127.0.0.1.example.com:8989", false],
  ["http://localhost.example.com:8989", false],
])("knows whether %s can be read on the way", (address, isPrivate) => {
  expect(isPrivateConnection(new URL(address))).toBe(isPrivate);
});
