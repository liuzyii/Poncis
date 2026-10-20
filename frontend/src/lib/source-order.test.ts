// @vitest-environment node
import { expect, it } from "vitest";
import { parseSourceOrder } from "./source-order";

it("accepts only a positive plain decimal source order", () => {
  expect(parseSourceOrder("1")).toBe(1);
  expect(parseSourceOrder(" 12 ")).toBe(12);
  expect(parseSourceOrder("0")).toBeNull();
  expect(parseSourceOrder("-1")).toBeNull();
  expect(parseSourceOrder("1e2")).toBeNull();
  expect(parseSourceOrder("2.5")).toBeNull();
  expect(parseSourceOrder("")).toBeNull();
});
