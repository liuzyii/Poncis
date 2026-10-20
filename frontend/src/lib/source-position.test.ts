// @vitest-environment node
import { expect, it } from "vitest";
import { roundSourceCoordinate } from "./source-position";

it("keeps source page edges and uses four decimals only after validating the coordinate", () => {
  expect([0, 1, .123449, .12345, .99999].map(roundSourceCoordinate)).toEqual([0, 1, .1234, .1235, 1]);
  for (const value of [NaN, Infinity, -Infinity, -.00001, 1.00001])
    expect(() => roundSourceCoordinate(value)).toThrow("标记坐标");
});
