import { expect, it } from "vitest";
import { parseSourceOrder, shiftedSourceVersions } from "./source-order";
import type { Source } from "./types";

it.each(["", " ", "0", "-1", "1.5", "1e2", "NaN", "Infinity", "9007199254740992", "9007199254740993"])(
  "rejects invalid manual order %j without coercion", input => {
    expect(parseSourceOrder(input)).toBeNull();
  },
);

function source(id: string, order: number, extra: Partial<Source> = {}): Source {
  return { id, file_version_id: "page", order_key: order, content: `原文 ${id}`,
    x: 0.2, y: 0.3, position_type: "inside", line_break_after: null,
    requirement: "required", archived: false, text_version: 1, version: 1, ...extra };
}
function shifted(old: Source, position: number): Source {
  return { ...old, order_key: position, version: old.version + Number(old.order_key !== position) };
}

it("identifies only siblings shifted by an insertion at the requested logical position", () => {
  const before = [source("1", 1), source("2", 2), source("3", 3)], added = source("4", 2),
    after = [before[0], added, shifted(before[1], 3), shifted(before[2], 4)];
  expect(shiftedSourceVersions(before, after, added)).toEqual(new Map([["2", 2], ["3", 2]]));
  expect(before.map(row => row.order_key)).toEqual([1, 2, 3]);
});

it.each([1, 3])("predicts peers when moving a source to position %d, excluding its own receipt", position => {
  const before = [source("1", 1), source("2", 2), source("3", 3)], moved = { ...before[1], order_key: position, version: 2 },
    after = position === 1
      ? [moved, shifted(before[0], 2), before[2]]
      : [before[0], shifted(before[2], 2), moved];
  expect(shiftedSourceVersions(before, after, moved)).toEqual(new Map(position === 1 ? [["1", 2]] : [["3", 2]]));
});

it("normalizes legacy zero, sparse and duplicate keys using stable numeric IDs", () => {
  const before = [source("10", 10), source("9007199254740993", 30), source("9", 10), source("1", 0),
    source("9007199254740992", 30), source("archived", 1, { archived: true }),
    source("foreign", 1, { file_version_id: "other-page" })], added = source("new", 3),
    sorted = [before[3], before[2], before[0], before[4], before[1]],
    after = sorted.map((row, index) => shifted(row, index + 1 + Number(index + 1 >= 3)));
  expect(shiftedSourceVersions(before, [...after, added], added)).toEqual(new Map([
    ["1", 2], ["9", 2], ["10", 2], ["9007199254740992", 2], ["9007199254740993", 2],
  ]));
});

it("recognizes a legacy move even when the returned logical position equals its previous raw key", () => {
  const before = [source("1", 0), source("2", 2), source("3", 4), source("4", 8)],
    moved = { ...before[2], version: 2 },
    after = [shifted(before[0], 1), before[1], shifted(before[3], 3), moved];
  expect(shiftedSourceVersions(before, after, moved)).toEqual(new Map([["1", 2], ["4", 2]]));
});

it.each([
  { content: "他人改过原文" }, { x: 0.4 }, { y: null }, { position_type: "outside" as const },
  { line_break_after: true }, { requirement: "ignored" as const }, { archived: true },
  { text_version: 2 }, { version: 3 }, { order_key: 4 }, { file_version_id: "other-page" },
])("does not rebase a peer with concurrent changes %j", concurrent => {
  const old = source("1", 1), added = source("2", 1), fresh = { ...shifted(old, 2), ...concurrent };
  expect(shiftedSourceVersions([old], [added, fresh], added)).toEqual(new Map());
});

it("does not rebase missing or unchanged siblings or an archived receipt", () => {
  const old = source("1", 1), appended = source("2", 2);
  expect(shiftedSourceVersions([old], [old, appended], appended)).toEqual(new Map());
  expect(shiftedSourceVersions([old], [appended], { ...appended, order_key: 1 })).toEqual(new Map());
  expect(shiftedSourceVersions([old], [shifted(old, 2)], { ...appended, order_key: 1, archived: true })).toEqual(new Map());
});

it.each([["1", 1], ["005", 5], [" 12 ", 12], ["9007199254740991", Number.MAX_SAFE_INTEGER]] as const)(
  "parses a positive safe decimal order %j", (input, expected) => {
    expect(parseSourceOrder(input)).toBe(expected);
  },
);
