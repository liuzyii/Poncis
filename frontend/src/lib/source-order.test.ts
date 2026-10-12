import { expect, it } from "vitest";
import { parseSourceOrder } from "./source-order";

it.each(["", " ", "0", "-1", "1.5", "1e2", "NaN", "Infinity", "9007199254740992", "9007199254740993"])(
  "rejects invalid manual order %j without coercion", input => {
    expect(parseSourceOrder(input)).toBeNull();
  },
);

it.each([["1", 1], ["005", 5], [" 12 ", 12], ["9007199254740991", Number.MAX_SAFE_INTEGER]] as const)(
  "parses a positive safe decimal order %j", (input, expected) => {
    expect(parseSourceOrder(input)).toBe(expected);
  },
);
