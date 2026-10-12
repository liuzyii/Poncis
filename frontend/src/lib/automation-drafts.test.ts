import { QueryClient } from "@tanstack/react-query";
import { beforeEach, expect, it } from "vitest";
import { automationRows } from "./automation-drafts";
import { draftKey, sourceDraftKey, useWorkspace, type AutomationDraft } from "./store";
import type { AnalysisTask, Source, Translation } from "./types";

const source: Source = { id: "source", file_version_id: "version", order_key: 1, content: "已保存原文", x: 0.1, y: 0.2,
  position_type: "inside", line_break_after: null, requirement: "required", archived: false, text_version: 1, version: 2 };
const baseline: Translation = { id: "translation", source_id: source.id, target_id: "target", contributor_id: "actor", content: "已保存译文",
  selected: false, source_text_version: 1, version: 1, updated_at: null };
function entries(mode: "both" | "markers" | "text" = "both", overwrite = true, kind: "analysis" | "prefill" = "analysis"): [string, AutomationDraft][] {
  const result = { items: [{ item_key: "item", source_id: source.id, content: "模型原文", x: 0.7, y: 0.8, position_type: "outside" as const, translation: "模型译文" }] };
  const task: AnalysisTask = { id: "task", project_id: "project", file_id: "file", file_version_id: "version", status: "awaiting_save", error: null, source_set_version: 1,
    result, captured_sources: [source], captured_translations: { [source.id]: baseline }, arguments: { mode, overwrite, file_version_id: "version", source_set_version: 1 } };
  return [["scope:task", { kind, task, result }]];
}
beforeEach(() => useWorkspace.getState().reset());

it("projects only the fields that the analysis mode and overwrite setting can apply", () => {
  const keep = automationRows(entries("both", false), [source], "target", "actor")[0];
  expect(keep.source).toEqual(source);
  expect(keep.appliesOriginal).toBe(false); expect(keep.appliesMarker).toBe(false);
  const markers = automationRows(entries("markers", false), [source], "target", "actor")[0];
  expect(markers.source.content).toBe(source.content); expect(markers.source.x).toBe(0.7);
  const text = automationRows(entries("text"), [source], "target", "actor")[0];
  expect(text.source.content).toBe("模型原文"); expect(text.source.x).toBe(source.x);
});

it("uses human drafts only while they still match the server original revision", () => {
  useWorkspace.getState().setDraft(sourceDraftKey(source.id, "actor"), { content: "人工原文", baseVersion: source.version });
  useWorkspace.getState().setDraft(draftKey(source.id, "target", "actor"), { content: "人工译文", baseVersion: 1 });
  const row = automationRows(entries(), [source], "target", "actor")[0];
  expect(row.source.content).toBe("人工原文"); expect(row.item.translation).toBe("人工译文");
  useWorkspace.getState().setDraft(sourceDraftKey(source.id, "actor"), { content: "失效的人工原文", baseVersion: 1 });
  expect(automationRows(entries(), [source], "target", "actor")).toEqual([]);
  expect(useWorkspace.getState().drafts[sourceDraftKey(source.id, "actor")].baseVersion).toBe(1);
});

it("does not project a stale prefill over a newer saved human translation", () => {
  const client = new QueryClient();
  client.setQueryData(["translations", source.id, "target"], [baseline]);
  const row = automationRows(entries("both", true, "prefill"), [source], "target", "actor", client)[0];
  expect(row.item.translation).toBe("模型译文"); expect(row.source).toEqual(source);
  client.setQueryData(["translations", source.id, "target"], [{ ...baseline, content: "后来人工保存", version: 2 }]);
  expect(automationRows(entries("both", true, "prefill"), [source], "target", "actor", client)).toEqual([]);
});

it("keeps temporary discovery identifiers distinct and skips originals changed since admission", () => {
  const pending = entries();
  pending[0][1].result.items = [{ ...pending[0][1].result.items[0], source_id: undefined }, { ...pending[0][1].result.items[0], source_id: undefined, item_key: "other" }];
  expect(automationRows(pending, [], "target", "actor").map(row => row.source.id)).toEqual(["automation:task:item", "automation:task:other"]);
  expect(automationRows(entries(), [{ ...source, version: 3 }], "target", "actor")).toEqual([]);
});
