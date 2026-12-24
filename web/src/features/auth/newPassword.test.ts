import { expect, it } from "vitest";
import { judgePassword } from "./newPassword";

it.each([
  ["", "At least 15 characters."],
  ["eight ch", "7 more characters."],
  ["fourteen chars", "1 more character."],
  [" ".repeat(20), "Use more than spaces."],
  [" Administrator-of-it ", "Use something other than your username."],
  ["a".repeat(1025), "This password is too long."],
])("says what %j still lacks", (password, text) => {
  expect(judgePassword(password, "administrator-of-it")).toEqual({ fine: false, text });
});

it("counts characters like the server, not the units of UTF-16", () => {
  expect(judgePassword("🔑".repeat(8), "admin").text).toBe("7 more characters.");
  expect(judgePassword("🔑".repeat(15), "admin").fine).toBe(true);
  // 1024 bytes, not 1024 characters.
  expect(judgePassword("ä".repeat(512), "admin").fine).toBe(true);
  expect(judgePassword("ä".repeat(513), "admin").fine).toBe(false);
});

it("is content with fifteen characters", () => {
  expect(judgePassword("fifteen letters", "admin")).toEqual({ fine: true, text: "Long enough." });
});
