import { QueryClient } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { projectPageSources } from "./page-drafts";
import { receiveAutomationResult } from "./automation-drafts";
import { draftKey, proofDraftKey, sourceDraftKey, useWorkspace } from "./store";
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
const actor = () => ({
  userId: "actor",
  teamId: "team",
  projectId: "project",
  identityVersion: useWorkspace.getState().identityVersion,
});
function client(sources: Source[]) {
  const value = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  value.setQueryData<PageDetail>(["page", "page"], { page, sources });
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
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

it("fills only the empty original and preserves saved text, translations and coordinates", async () => {
  const sources = Array.from({ length: 9 }, (_, index) => source(String(index + 1), index < 8 ? `原文${index + 1}` : ""));
  const query = client(sources);
  expect(await receiveAutomationResult(query, "analysis", task(sources), actor())).toBe(1);
  expect(useWorkspace.getState().drafts).toEqual({
    [sourceDraftKey("9", "actor")]: { content: "提取9" },
  });
});

it("overwrites originals by stable source id after reordering while preserving coordinates, sequence and translations", async () => {
  const fourth = {
      ...source("4", "旧原文4"), order: 2, x: 0.6, y: 0.7,
      translation: { id: "translation4", source_id: "4", content: "人工译文4", created_by: "actor", creator_name: "成员", created_at: null },
    }, fifth = {
      ...source("5", "旧原文5"), order: 1, x: 0.2, y: 0.3,
      translation: { id: "translation5", source_id: "5", content: "人工译文5", created_by: "actor", creator_name: "成员", created_at: null },
    }, sources = [fifth, fourth];
  const query = client(sources), result = task(sources);
  // The model may return a different order from the page's saved display order.
  result.result!.items.reverse();
  expect(await receiveAutomationResult(query, "analysis", result, actor(), {
    overwrite: true, drafts: structuredClone(useWorkspace.getState().drafts),
  })).toBe(2);
  expect(useWorkspace.getState().drafts).toEqual({
    [sourceDraftKey("4", "actor")]: { content: "提取4" },
    [sourceDraftKey("5", "actor")]: { content: "提取5" },
  });
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual(sources);
});

it("ignores a receipt delivered after the identity lifetime changed", async () => {
  const sources = [source("1", "")];
  const query = client(sources), context = actor();
  useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 }));
  expect(await receiveAutomationResult(query, "analysis", task(sources), context)).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("stores newly discovered entries in ordinary drafts without touching the saved page", async () => {
  const query = client([]);
  const result = task([]);
  result.result = {
    items: [{ item_key: "new", order: 1, content: "新原文", x: 0.2, y: 0.3, position_type: "inside", translation: "" }],
  };
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(1);
  expect(useWorkspace.getState().drafts[sourceDraftKey("new:task:2026-10-19T00:00:00Z:new", "actor")]).toMatchObject({
    content: "新原文",
    newSource: { page_id: "page", raw: "", order: 1 },
    sourceChanges: { x: 0.2, y: 0.3 },
  });
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual([]);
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

it.each(["analysis", "prefill"] as const)("rejects stale captured original text for %s", async kind => {
  const sources = [source("1", "原文")];
  const query = client([{ ...sources[0], raw: "已修改" }]), result = task(sources);
  result.result!.items[0].translation = "旧原文的译文";
  expect(await receiveAutomationResult(query, kind, result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("does not apply old recognition after saved marker geometry changes, but permits order-only changes", async () => {
  const captured = [{ ...source("4", "既有原文"), order: 1 }];
  for (const change of [{ x: 0.7 }, { y: 0.8 }, { position_type: "outside" as const }]) {
    vi.restoreAllMocks();
    useWorkspace.setState({ drafts: {}, receivedResults: {} });
    const query = client([{ ...captured[0], ...change }]);
    expect(await receiveAutomationResult(query, "analysis", task(captured), actor(), { overwrite: true, drafts: {} })).toBe(0);
    expect(useWorkspace.getState().drafts).toEqual({});
  }
  vi.restoreAllMocks();
  useWorkspace.setState({ drafts: {}, receivedResults: {} });
  const query = client([{ ...captured[0], order: 5 }]);
  expect(await receiveAutomationResult(query, "analysis", task(captured), actor(), { overwrite: true, drafts: {} })).toBe(1);
  expect(useWorkspace.getState().drafts[sourceDraftKey("4", "actor")]?.content).toBe("提取4");
});


it("supplements a populated page with new originals in model order while keeping saved input, coordinates and sequence", async () => {
  const original = source("1","人工原文");
  const query = client([original]);
  const result = task([original]);
  result.result!.items.push(
    {item_key:"later",order:3,content:"后续原文",x:0.6,y:0.7,position_type:"outside",translation:""},
    {item_key:"earlier",order:2,content:"补充原文",x:0.3,y:0.4,position_type:"inside",translation:""},
  );
  expect(await receiveAutomationResult(query,"analysis",result,actor())).toBe(2);
  const drafts=useWorkspace.getState().drafts;
  expect(drafts[sourceDraftKey("1","actor")]).toBeUndefined();
  expect(projectPageSources([original],drafts,"actor","page").map(source=>[source.id,source.raw,source.order])).toEqual([
    ["1","人工原文",1],["new:task:2026-10-19T00:00:00Z:earlier","补充原文",2],["new:task:2026-10-19T00:00:00Z:later","后续原文",3],
  ]);
  expect(query.getQueryData<PageDetail>(["page","page"])?.sources).toEqual([original]);
});

it("only replaces original text while preserving existing coordinates and numbering when overwrite is checked", async () => {
  const originals=[source("1","儿子"),source("2","")];
  const result=task(originals);
  result.result!.items[0].content="儿子们";
  const query=client(originals);
  await receiveAutomationResult(query,"analysis",result,actor(),{overwrite:true,drafts:{}});
  const drafts=useWorkspace.getState().drafts;
  expect(drafts[sourceDraftKey("1","actor")]).toEqual({content:"儿子们"});
  expect(drafts[sourceDraftKey("2","actor")]).toEqual({content:"提取2"});
  expect(projectPageSources(originals,drafts,"actor","page").map(source=>[source.id,source.order,source.x,source.y])).toEqual([
    ["1",1,0.1,0.2],["2",2,0.1,0.2],
  ]);
});

it("does not duplicate newly detected bubbles after a manual entry is saved while recognition runs", async () => {
  const original=source("1","原文1");
  const result=task([original]);
  result.result!.items.push({item_key:"new",order:2,content:"漏字",x:0.6,y:0.7,position_type:"outside",translation:""});
  const query=client([original,source("2","刚保存的条目")]);
  await receiveAutomationResult(query,"analysis",result,actor());
  expect(Object.values(useWorkspace.getState().drafts).some(draft=>draft.newSource)).toBe(false);
});

it("inserts missing originals between stable ids and marks shifted source orders as ordinary unsaved changes", async () => {
  const originals = [source("1", "已有1"), { ...source("2"), translation: { id: "t2", source_id: "2", content: "已保存译文", created_by: "actor", creator_name: "成员", created_at: null } }, source("3", "已有3")];
  const query = client(originals), result = task(originals);
  result.result!.items[1].order = 3;
  result.result!.items[2].order = 5;
  result.result!.items.push(
    { item_key: "middle-a", order: 2, content: "遗漏A", translation: "", x: 0.4, y: 0.5, position_type: "inside" },
    { item_key: "middle-b", order: 4, content: "遗漏B", translation: "", x: 0.6, y: 0.7, position_type: "outside" },
  );
  await receiveAutomationResult(query, "analysis", result, actor());
  const drafts = useWorkspace.getState().drafts;
  expect(projectPageSources(originals, drafts, "actor", "page").map(value => [value.id, value.order, value.raw])).toEqual([
    ["1", 1, "已有1"], ["new:task:2026-10-19T00:00:00Z:middle-a", 2, "遗漏A"], ["2", 3, "提取2"], ["new:task:2026-10-19T00:00:00Z:middle-b", 4, "遗漏B"], ["3", 5, "已有3"],
  ]);
  expect(drafts[sourceDraftKey("2", "actor")]).toMatchObject({ content: "提取2", sourceChanges: { order: 3 } });
  expect(drafts[sourceDraftKey("3", "actor")]).toMatchObject({ content: "已有3", sourceChanges: { order: 5 } });
  expect(query.getQueryData<PageDetail>(["page", "page"])!.sources[1].translation?.id).toBe("t2");
});
it("fills twenty-four legacy originals and inserts multiple bubbles without moving their translations, proofs or markers to new ids", async () => {
  const originals: Source[] = Array.from({ length: 24 }, (_, index) => {
    const id = `legacy-${240 - index * 7}`;
    return {
      ...source(id), order: index + 1, x: (index + 1) / 100, y: (index + 25) / 100,
      position_type: index % 2 ? "outside" : "inside",
      translation: { id: `translation-${id}`, source_id: id, content: `译文${id}`, created_by: "translator", creator_name: "译者", created_at: null },
      proof: { id: `proof-${id}`, source_id: id, content: `校对${id}`, created_by: "proofreader", creator_name: "校对者", created_at: null },
    };
  });
  const baseline = structuredClone(originals), query = client(originals), result = task(originals);
  const oldIds = originals.map(value => value.id);
  const expectedKeys = [
    "head-a", "head-b", ...oldIds.slice(0, 4), "after-four",
    ...oldIds.slice(4, 11), "middle-a", "middle-b", ...oldIds.slice(11, 19),
    "after-nineteen", ...oldIds.slice(19),
  ];
  const savedItems = new Map(result.result!.items.map(item => [item.source_id!, item]));
  result.result!.items = expectedKeys.map((key, index): ModelItem => {
    const saved = savedItems.get(key);
    return saved
      ? { ...saved, order: index + 1, x: 0.98, y: 0.99, position_type: "outside", translation: "不能覆盖已有译文" }
      : { item_key: key, order: index + 1, content: `新增${key}`, x: 0.6, y: 0.7, position_type: "inside", translation: "" };
  }).reverse();

  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(30);
  const drafts = useWorkspace.getState().drafts;
  const visible = projectPageSources(originals, drafts, "actor", "page");
  const expectedIds = expectedKeys.map(key => savedItems.has(key) ? key : `new:task:${result.queued_at}:${key}`);
  expect(visible.map(value => value.id)).toEqual(expectedIds);
  expect(visible.map(value => value.order)).toEqual(Array.from({ length: 30 }, (_, index) => index + 1));
  expect(new Set(visible.map(value => value.id)).size).toBe(30);
  expect(Object.keys(drafts)).toHaveLength(30);
  for (const original of baseline) {
    const order = expectedIds.indexOf(original.id) + 1;
    expect(visible.find(value => value.id === original.id)).toEqual({
      ...original, raw: `提取${original.id}`, order,
    });
    expect(drafts[sourceDraftKey(original.id, "actor")]).toEqual({
      content: `提取${original.id}`, sourceChanges: { order },
    });
    expect(drafts[draftKey(original.id, "actor")]).toBeUndefined();
    expect(drafts[proofDraftKey(original.id, "actor")]).toBeUndefined();
  }
  for (const key of expectedKeys.filter(key => !savedItems.has(key))) {
    const id = `new:task:${result.queued_at}:${key}`, order = expectedIds.indexOf(id) + 1;
    expect(drafts[sourceDraftKey(id, "actor")]).toEqual({
      content: `新增${key}`,
      newSource: { id, page_id: "page", raw: "", x: null, y: null, position_type: null, order },
      sourceChanges: { x: 0.6, y: 0.7, position_type: "inside" },
    });
    expect(visible.find(value => value.id === id)).toEqual({
      id, page_id: "page", raw: `新增${key}`, x: 0.6, y: 0.7, position_type: "inside", order,
    });
  }
  expect(originals).toEqual(baseline);
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual(baseline);
});

it("rejects an incomplete ordinal range instead of leaving holes in an automation draft", async () => {
  const originals = [source("1"), source("2")], query = client(originals), result = task(originals);
  result.result!.items[1].order = 3;
  expect(await receiveAutomationResult(query, "analysis", result, actor())).toBe(0);
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("keeps newly saved original text while applying an inserted entry's contiguous layout", async () => {
  const captured = [source("1", "旧正文")], saved = [{ ...captured[0], raw: "后保存正文" }];
  const query = client(saved), result = task(captured);
  result.result!.items[0].order = 2;
  result.result!.items.push({ item_key: "first", order: 1, content: "新条目", translation: "", x: 0.4, y: 0.5, position_type: "inside" });
  await receiveAutomationResult(query, "analysis", result, actor(), { overwrite: true, drafts: {} });
  expect(projectPageSources(saved, useWorkspace.getState().drafts, "actor", "page").map(value => [value.id, value.order, value.raw])).toEqual([["new:task:2026-10-19T00:00:00Z:first", 1, "新条目"], ["1", 2, "后保存正文"]]);
});

it("preserves manual ordering that already existed at submission while still filling blank originals", async () => {
  const originals = [source("1", "人工原文"), source("2")], query = client(originals), result = task(originals);
  useWorkspace.getState().setDraft(sourceDraftKey("1", "actor"), { content: "人工原文", sourceChanges: { order: 2 } });
  useWorkspace.getState().setDraft(sourceDraftKey("2", "actor"), { content: "", sourceChanges: { order: 1 } });
  const baseline = structuredClone(useWorkspace.getState().drafts);
  result.result!.items[0].order = 2;
  result.result!.items[1].order = 3;
  result.result!.items.push({ item_key: "new-first", order: 1, content: "模型新条目", translation: "", x: 0.4, y: 0.5, position_type: "inside" });
  expect(await receiveAutomationResult(query, "analysis", result, actor(), { drafts: baseline })).toBe(1);
  const drafts = useWorkspace.getState().drafts;
  expect(projectPageSources(originals, drafts, "actor", "page").map(value => [value.id, value.order, value.raw])).toEqual([["2", 1, "提取2"], ["1", 2, "人工原文"]]);
  expect(Object.values(drafts).some(draft => draft.newSource)).toBe(false);
});
