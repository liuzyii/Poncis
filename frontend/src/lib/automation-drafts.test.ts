import { QueryClient } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { capturePageSave, projectPageSources, savePageSnapshot } from "./page-drafts";
import { receiveAutomationResult } from "./automation-drafts";
import { draftKey, proofDraftKey, sourceDraftKey, useWorkspace, type Draft } from "./store";
import type { AnalysisTask, ModelItem, PageDetail, Source, Translation } from "./types";

const page = {
  id: "page",
  project_id: "project",
  name: "page.jpg",
  display_name: "page",
  kind: "image" as const,
  order_key: 1,
  asset_id: "asset",
};
const source = (id: string, raw = ""): Source => ({
  id,
  page_id: "page",
  raw,
  x: 0.1,
  y: 0.2,
  position_type: "inside",
  order: Number(id) || 1,
});
const task = (sources: Source[]): AnalysisTask => ({
  id: "task",
  queued_at: "2026-10-19T00:00:00Z",
  project_id: "project",
  page_id: "page",
  status: "succeeded",
  captured_sources: structuredClone(sources),
  captured_asset_id: "asset",
  result: {
    items: sources.map((value,index) => ({
      order: index + 1,
      item_key: value.id,
      source_id: value.id,
      content: `提取${value.id}`,
      x: value.x ?? 0.8,
      y: value.y ?? 0.9,
      position_type: value.position_type ?? "outside",
      translation: "",
    })),
  },
});
const initialization = (count = 2): AnalysisTask => ({
  ...task([]),
  result: { items: Array.from({ length: count }, (_, index) => ({
    item_key: `new-${index + 1}`, order: index + 1, content: `新原文${index + 1}`,
    x: 0.2, y: 0.3, position_type: "inside", translation: "",
  })) },
});
const receiptKey = "actor:team:analysis:task:2026-10-19T00:00:00Z";
const actor = () => ({
  userId: "actor",
  teamId: "team",
  projectId: "project",
  identityVersion: useWorkspace.getState().identityVersion,
});
function client(sources: Source[]) {
  const value = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  value.setQueryData<PageDetail>(["page", "page"], { page, sources });
  vi.spyOn(globalThis, "fetch").mockImplementation(async () =>
    new Response(JSON.stringify({ page, sources })),
  );
  return value;
}
beforeEach(() => {
  vi.restoreAllMocks();
  useWorkspace.getState().reset();
  useWorkspace.setState({
    user: {
      id: "actor",
      name: "用户",
      email: "a@b.c",
      admin: false,
      disabled: false,
      is_placeholder: false,
    },
    activeTeamId: "team",
    draftHydrationReady: true,
  });
});

it.each([
  { raw: "", overwrite: false },
  { raw: "已有原文", overwrite: true },
])("rejects historical nonempty snapshots without changing existing drafts: %j", async ({ raw, overwrite }) => {
  const sources = [source("1", raw)], query = client(sources), result = task(sources);
  result.result!.items.push({ ...initialization(1).result!.items[0], order: 2 });
  const existingDraft = source("new:previous-result");
  const drafts: Record<string, Draft> = {
    [sourceDraftKey("1", "actor")]: { content: "人工原文" },
    [draftKey("1", "actor")]: { content: "人工译文" },
    [proofDraftKey("1", "actor")]: { content: "人工校对" },
    [sourceDraftKey(existingDraft.id, "actor")]: { content: "此前已接收结果", newSource: existingDraft },
  };
  useWorkspace.setState({ drafts });
  expect(await receiveAutomationResult(query, "analysis", result, actor(), { overwrite, drafts: structuredClone(drafts) })).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual(drafts);
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual(sources);
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "stale_input" });
});

it("does not revive a historical populated-page result after the page has been cleared", async () => {
  const query = client([]), result = task([source("1")]);
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "stale_input" });
});

it("rejects initialization after a saved entry appears even if its raw text is empty", async () => {
  const query = client([source("1", "")]);
  expect(await receiveAutomationResult(query, "analysis", initialization(), actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "stale_input" });
});

it("rejects initialization while saved entries are only deleted in the local draft", async () => {
  const sources = [source("1"), source("2")], query = client(sources);
  const drafts = Object.fromEntries(sources.map(value => [sourceDraftKey(value.id, "actor"), { content: value.raw, deleted: true }]));
  useWorkspace.setState({ drafts });
  expect(projectPageSources(sources, drafts, "actor", "page")).toEqual([]);
  expect(await receiveAutomationResult(query, "analysis", initialization(), actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual(drafts);
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "stale_input" });
});

it("initializes ordinary drafts in result order without changing saved data or unrelated drafts", async () => {
  const query = client([]), result = initialization(3);
  result.result!.items.reverse();
  const unrelated = {
    [draftKey("other", "actor")]: { content: "其他页译文" },
    [proofDraftKey("other", "actor")]: { content: "其他页校对" },
    [sourceDraftKey("elsewhere", "actor")]: { content: "其他页", newSource: { ...source("elsewhere"), page_id: "elsewhere" } },
  };
  useWorkspace.setState({ drafts: unrelated });
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(3);
  const drafts = useWorkspace.getState().drafts;
  expect(drafts).toMatchObject(unrelated);
  expect(projectPageSources([], drafts, "actor", "page").map(value => [value.raw, value.order, value.x, value.y])).toEqual([
    ["新原文1", 1, 0.2, 0.3], ["新原文2", 2, 0.2, 0.3], ["新原文3", 3, 0.2, 0.3],
  ]);
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual([]);
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: true });
});

it("ignores a receipt delivered after the identity lifetime changed", async () => {
  const query = client([]), context = actor();
  useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 }));
  expect(await receiveAutomationResult(query, "analysis", initialization(), context)).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("settles rejection once when an unsaved entry is inserted during initialization", async () => {
  const query = client([]), result = initialization(), key = sourceDraftKey("new:manual", "actor");
  useWorkspace.getState().setDraft(key, { content: "手动新增", newSource: source("new:manual") });
  const before = structuredClone(useWorkspace.getState().drafts);
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual(before);
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "stale_input" });
  useWorkspace.getState().clearDraft(key);
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(0);
  expect(globalThis.fetch).toHaveBeenCalledOnce();
});

it("accepts an empty initialization result without creating entries", async () => {
  const query = client([]);
  expect(await receiveAutomationResult(query, "analysis", initialization(0), actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: true });
});

it.each([
  { name: "order gap", change: (item: ModelItem) => { item.order = 3; } },
  { name: "duplicate key", change: (item: ModelItem) => { item.item_key = "new-1"; } },
  { name: "saved source reference", change: (item: ModelItem) => { item.source_id = "existing"; } },
  { name: "blank content", change: (item: ModelItem) => { item.content = " \n　"; } },
  { name: "missing coordinate", change: (item: ModelItem) => { delete item.x; } },
  { name: "outside coordinate", change: (item: ModelItem) => { item.x = 1.1; } },
  { name: "missing position type", change: (item: ModelItem) => { delete item.position_type; } },
])("rejects the entire initialization result with $name", async ({ change }) => {
  const query = client([]), result = initialization();
  change(result.result!.items[1]);
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "invalid_result" });
});

it("rejects a missing snapshot but accepts an explicitly captured empty page", async () => {
  const query = client([]), result = initialization(1);
  delete result.captured_sources;
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "stale_input" });
  result.id = "next";
  result.captured_sources = [];
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(1);
});

it.each(["replaced", "missing"])("rejects initialization when its captured image is %s", async mode => {
  const query = client([]), result = initialization();
  if (mode === "missing") delete result.captured_asset_id;
  else vi.mocked(globalThis.fetch).mockImplementation(async () =>
    new Response(JSON.stringify({ page: { ...page, asset_id: "replacement" }, sources: [] })));
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: false, reason: "stale_input" });
});

it("hands off once and saves manually edited initialization drafts through ordinary page saving", async () => {
  const query = client([]), result = initialization(), context = actor();
  const ids = [1, 2].map(index => `new:task:${result.queued_at}:new-${index}`);
  expect(await receiveAutomationResult(query, "analysis", result, context)).toBe(2);
  expect(useWorkspace.getState().receivedResults[receiptKey]).toEqual({ received: true });
  const first = sourceDraftKey(ids[0], "actor");
  useWorkspace.getState().setDraft(first, { ...useWorkspace.getState().drafts[first], content: "人工修订" });
  expect(await receiveAutomationResult(query, "analysis", result, context)).toBe(0);
  expect(globalThis.fetch).toHaveBeenCalledOnce();
  const scope = { ...context, pageId: "page", sourceIds: ids };
  const saved = projectPageSources([], useWorkspace.getState().drafts, "actor", "page").map((value, index) => ({ ...value, id: String(index + 1) }));
  vi.mocked(globalThis.fetch).mockImplementation(async (path, options) => {
    expect(path).toBe("/api/projects/project/edits");
    expect(JSON.parse(options!.body as string)).toEqual({ pages: [{ page_id: "page", entries: [
      { client_key: ids[0], source: { raw: "人工修订", order: 1, x: 0.2, y: 0.3, position_type: "inside" } },
      { client_key: ids[1], source: { raw: "新原文2", order: 2, x: 0.2, y: 0.3, position_type: "inside" } },
    ] }] });
    return new Response(JSON.stringify({ pages: [{ page_id: "page", sources: saved, translations: [], proofs: [], source_ids: { [ids[0]]: "1", [ids[1]]: "2" } }] }));
  });
  await savePageSnapshot(query, capturePageSave(scope));
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(query.getQueryData<PageDetail>(["page", "page"])!.sources.map(value => [value.id, value.raw, value.order])).toEqual([
    ["1", "人工修订", 1], ["2", "新原文2", 2],
  ]);
  expect(await receiveAutomationResult(query, "analysis", result, context)).toBe(0);
  expect(globalThis.fetch).toHaveBeenCalledTimes(2);
});

it("rejects prefill items that do not reference a saved source on the page", async () => {
  const query = client([]);
  const result = task([]);
  result.id = "prefill";
  result.result = {
    items: [
      { item_key: "missing", source_id: "missing", content: "未知原文", x: 0.2, y: 0.3, position_type: "inside", translation: "未知译文" },
      { item_key: "foreign", source_id: "foreign-page-source", content: "其他页原文", x: 0.4, y: 0.5, position_type: "outside", translation: "其他页译文" },
    ],
  };
  expect(await receiveAutomationResult(query, "prefill", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("keeps the embedded current translation when prefill only fills an empty translation", async () => {
  const translation: Translation = {
    id: "translation",
    source_id: "1",
    content: "已有译文",
    created_by: "actor",
    creator_name: "成员",
    created_at: null,
  };
  const withTranslation = { ...source("1", "原文"), translation };
  const query = client([withTranslation]);
  const result = task([withTranslation]);
  result.id = "prefill";
  result.result!.items[0].translation = "自动译文";
  await receiveAutomationResult(query, "prefill", result, actor());
  expect(useWorkspace.getState().drafts[draftKey("1", "actor")]).toBeUndefined();
});

it("rejects stale captured original text for prefill", async () => {
  const sources = [source("1", "原文")];
  const query = client([{ ...sources[0], raw: "已修改" }]), result = task(sources);
  result.result!.items[0].translation = "旧原文的译文";
  expect(await receiveAutomationResult(query, "prefill", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
});
