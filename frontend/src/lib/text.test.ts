import { describe, expect, it } from "vitest";
import { splitText } from "./text";

describe("plain text source lines", () => {
  it("preserves blank lines, CRLF and final newline", () => {
    expect(splitText("雨。\r\n  \r\n茶。\r\n")).toEqual([
      {
        content: "雨。",
        order_key: 0,
        requirement: "required",
        line_break_after: true,
      },
      {
        content: "  ",
        order_key: 1,
        requirement: "separator",
        line_break_after: true,
      },
      {
        content: "茶。",
        order_key: 2,
        requirement: "required",
        line_break_after: true,
      },
    ]);
  });
  it("does not introduce a trailing empty source or newline", () => {
    expect(splitText("一句话")[0].line_break_after).toBe(false);
    expect(splitText("")).toEqual([]);
    expect(splitText("\n")).toEqual([
      {
        content: "",
        order_key: 0,
        requirement: "separator",
        line_break_after: true,
      },
    ]);
  });
});
