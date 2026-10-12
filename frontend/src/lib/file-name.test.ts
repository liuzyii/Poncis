import { expect, it } from "vitest";
import { fileDisplayName, withFileDisplayName } from "./file-name";

it.each([
  ["01.jpg", "01"], ["第1话.PNG", "第1话"], ["page.notes.txt", "page.notes"],
  ["无后缀", "无后缀"], [".hidden", ".hidden"], ["章节.", "章节."],
])("displays %s as %s without changing the stored name", (name, expected) => {
  const file = { name, kind: "image" as const };
  expect(fileDisplayName(file)).toBe(expected);
  expect(withFileDisplayName(file, expected)).toBe(name);
});

it("preserves the original suffix when renaming and keeps folder names intact", () => {
  expect(withFileDisplayName({ name: "01.PNG", kind: "image" }, "封面")).toBe("封面.PNG");
  const folder = { name: "章节.1", kind: "folder" as const };
  expect(fileDisplayName(folder)).toBe("章节.1");
  expect(withFileDisplayName(folder, "章节.2")).toBe("章节.2");
});
