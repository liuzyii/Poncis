// @vitest-environment node
import { expect, it } from "vitest";
import { characterLimitError, confirmPasswordError, currentPasswordError, nameError, newPasswordError } from "./validation";

it.each(["a", "中", "🙂"])("counts %s as one display-name character", character => {
  expect(nameError(character.repeat(100))).toBeUndefined();
  expect(nameError(character.repeat(101))).toBe("显示名称最多 100 个字符。");
});

it("counts spaces, line endings and combining code points without altering metadata", () => {
  const value = "中🙂\r\n ";
  expect(characterLimitError(value, 5)).toBeUndefined();
  expect(characterLimitError(value, 4, "说明")).toBe("说明最多 4 个字符。");
  expect(characterLimitError("e\u0301", 1)).toBeDefined();
});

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

it("keeps the current password policy separate from the new-password policy", () => {
  expect(currentPasswordError("")).toBe("请输入密码。");
  expect(currentPasswordError(" x ")).toBeUndefined();
  expect(currentPasswordError("字".repeat(342))).toBe("密码过长，请检查输入。");
});

it("requires a matching confirmation for a new password", () => {
  expect(confirmPasswordError("", "new-pass")).toBe("请再输入一次新密码。");
  expect(confirmPasswordError("different", "new-pass")).toBe("两次输入的新密码不一致。");
  expect(confirmPasswordError("new-pass", "new-pass")).toBeUndefined();
});
