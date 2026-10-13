import { describe, expect, it } from "vitest";
import { contentLengthError, maxContentCharacters, readTextLines, splitText, textCharacterCount, validateContentLength } from "./text";

it("counts Chinese, English, supplementary characters, spaces and line endings as Unicode characters", () => {
  expect(textCharacterCount("中a𠮷 🧪\r\n")).toBe(7);
  expect(() => validateContentLength("中".repeat(maxContentCharacters))).not.toThrow();
  expect(() => validateContentLength("𠮷".repeat(maxContentCharacters))).not.toThrow();
  expect(contentLengthError("中".repeat(maxContentCharacters + 1), "原文")).toContain("当前有 1,001 个");
  expect(contentLengthError("𠮷".repeat(maxContentCharacters + 1), "译文")).toContain("译文最多允许 1,000 个字符");
});

it.each(["中", "𠮷"])("imports a maximum-length %s line by characters while preserving every space and newline", async character => {
  const content = ` ${character.repeat(maxContentCharacters - 4)} \r\n`;
  const file = new File([content], "page.txt", { type: "text/plain" });
  Object.defineProperty(file, "arrayBuffer", { value: async () => new TextEncoder().encode(content).buffer });
  expect(await readTextLines(file)).toEqual([{ content, order_key: 0, requirement: "required" }]);
});

it("locates a text import line exceeding the character limit before returning any entries", async () => {
  const content = `first\n${"𠮷".repeat(maxContentCharacters + 1)}`;
  const file = new File([content], "page.txt", { type: "text/plain" });
  Object.defineProperty(file, "arrayBuffer", { value: async () => new TextEncoder().encode(content).buffer });
  await expect(readTextLines(file)).rejects.toThrow("第 2 行原文最多允许 1,000 个字符，当前有 1,001 个");
});

describe("plain text source lines", () => {
  it("preserves blank lines, CRLF and final newline", () => {
    expect(splitText("雨。\r\n  \r\n茶。\r\n")).toEqual([
      {
        content: "雨。\r\n",
        order_key: 0,
        requirement: "required",
      },
      {
        content: "  \r\n",
        order_key: 1,
        requirement: "separator",
      },
      {
        content: "茶。\r\n",
        order_key: 2,
        requirement: "required",
      },
    ]);
  });
  it("does not introduce a trailing empty source or newline", () => {
    expect(splitText("一句话")).toEqual([{ content: "一句话", order_key: 0, requirement: "required" }]);
    expect(splitText("")).toEqual([]);
    expect(splitText("\n")).toEqual([
      {
        content: "\n",
        order_key: 0,
        requirement: "separator",
      },
    ]);
  });
  it.each(["一句话\n", "首行\n\n尾行", "\r\n\n\r", "首行\r\n次行\r尾行\n\n"]) (
    "reconstructs the exact input %j using content alone", text => {
      expect(splitText(text).map(line => line.content).join("")).toBe(text);
    },
  );
});
