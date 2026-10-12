import { expect, it } from "vitest";
import { newPasswordError } from "./validation";

it.each<[string, boolean]>([
  ["", false],
  ["a".repeat(5), false],
  ["a".repeat(6), true],
  ["a".repeat(16), true],
  ["a".repeat(17), false],
  ["汉".repeat(6), false],
  ["🙂".repeat(6), false],
  ["Abc&12", true],
  ["&@!#$%", true],
  ["abcd12 ", false],
  [" abcd12", false],
  ["abc 123", false],
  ["abc\n123", false],
  ["abcd12\n", false],
  ["abcd12\r\n", false],
  ["abc\t123", false],
  ["ａｂｃ123", false],
])("checks visible ASCII characters and length for %j", (password, expected) => {
  expect(newPasswordError(password) === undefined).toBe(expected);
});
