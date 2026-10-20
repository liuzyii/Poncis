import { QueryClient } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import {
  captureEntrySave,
  capturePageSave,
  pageDraftCount,
  projectPageSources,
  reconcilePageOrderDrafts,
  revertEntryDraft,
  saveEntrySnapshot,
  savePageSnapshot,
  saveProjectSnapshots,
} from "./page-drafts";
import {
  draftKey,
  pageScopeKey,
  proofDraftKey,
  sourceDraftKey,
  useWorkspace,
  type PageDraftScope,
} from "./store";
import type { Page, PageDetail, Proof, ProjectDetail, Source, Translation } from "./types";

const page = (id: string): Page => ({
  id,
  project_id: "project",
  name: `${id}.jpg`,
  display_name: id,
  kind: "image",
  order_key: 1,
  asset_id: "asset",
});
const source = (id: string, raw = "原文"): Source => ({
  id,
  page_id: "page",
  order: 1,
  raw,
  x: 0.2,
  y: 0.3,
  position_type: "inside",
});
const translation = (id: string, content: string): Translation => ({
  id,
  source_id: "source",
  content,
  created_by: "actor",
  creator_name: "成员",
  created_at: null,
});
const proof = (id: string, content: string): Proof => ({
  id,
  source_id: "source",
  content,
  created_by: "actor",
  creator_name: "成员",
  created_at: null,
});
const scope: PageDraftScope = {
  userId: "actor",
  teamId: "team",
  projectId: "project",
  pageId: "page",
  sourceIds: ["source"],
};
const originalKey = sourceDraftKey("source", "actor");
const translationKey = draftKey("source", "actor");
const proofKey = proofDraftKey("source", "actor");
const detail = (sources: Source[] = [source("source")]): PageDetail => ({ page: page("page"), sources });

function client() {
  const value = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  value.setQueryData(["project", "project"], {
    permissions: ["source.edit", "translation.edit"],
  } as ProjectDetail);
  value.setQueryData(["page", "page"], detail());
  return value;
}
const receipt = (
  sources: Source[],
  translations: Translation[] = [],
  source_ids: Record<string, string> = {},
  proofs: Proof[] = [],
) =>
  new Response(
    JSON.stringify({
      pages: [{ page_id: "page", sources, translations, proofs, source_ids }],
    }),
  );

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
  useWorkspace.getState().registerPage(scope);
});

it("saves original, translation, proof and coordinates in one page request", async () => {
  const query = client();
  useWorkspace.getState().setDraft(originalKey, {
    content: "新原文",
    sourceChanges: { x: 0.8, y: 0.9 },
  });
  useWorkspace.getState().setDraft(translationKey, {
    content: "新译文",
  });
  useWorkspace.getState().setDraft(proofKey, {
    content: "新校对",
  });
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    expect(path).toBe("/api/projects/project/edits");
    const body = JSON.parse(options!.body as string);
    expect(body).toEqual({
      pages: [
        {
          page_id: "page",
          entries: [
            {
              source_id: "source",
              source: { raw: "新原文", x: 0.8, y: 0.9 },
              translation: { content: "新译文" },
              proof: { content: "新校对" },
            },
          ],
        },
      ],
    });
    expect(body.request_key).toBeUndefined();
    expect(body.pages[0].source_set_version).toBeUndefined();
    return receipt(
      [{ ...source("source"), raw: "新原文", x: 0.8, y: 0.9 }],
      [translation("translation", "新译文")],
      {},
      [proof("proof", "新校对")],
    );
  });
  expect(
    await saveEntrySnapshot(query, captureEntrySave(scope, "source")),
  ).toMatchObject({ remaining: 0 });
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().drafts).toEqual({});
  const detail = query.getQueryData<PageDetail>(["page", "page"]);
  expect(detail?.sources[0].translation?.content).toBe("新译文");
  expect(detail?.sources[0].proof?.content).toBe("新校对");
});

it("Save All submits every frozen page as one transaction and keeps drafts on failure", async () => {
  const query = client();
  const other: PageDraftScope = {
    ...scope,
    pageId: "second",
    sourceIds: ["second-source"],
  };
  query.setQueryData<PageDetail>(["page", "second"], {
    page: page("second"),
    sources: [{ ...source("second-source"), page_id: "second" }],
  });
  useWorkspace.getState().setDraft(originalKey, { content: "第一页" });
  useWorkspace.getState().setDraft(sourceDraftKey("second-source", "actor"), {
    content: "第二页",
  });
  useWorkspace.getState().setDraft(proofDraftKey("second-source", "actor"), {
    content: "第二页校对",
  });
  useWorkspace.getState().setDraft(draftKey("second-source", "actor"), {
    content: "第二页译文",
  });
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify({ error: { code: "conflict", message: "冲突" } }), {
      status: 409,
    }),
  );
  await expect(
    saveProjectSnapshots(query, [capturePageSave(scope), capturePageSave(other)]),
  ).rejects.toThrow("冲突");
  expect(fetch).toHaveBeenCalledOnce();
  const body = JSON.parse(fetch.mock.calls[0][1]!.body as string);
  expect(body.pages).toHaveLength(2);
  expect(body.pages[0].entries[0].source).toEqual({ raw: "第一页" });
  expect(body.pages[1].entries[0].proof).toEqual({ content: "第二页校对" });
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(4);
});

it("keeps typing that happened after the save click", async () => {
  const query = client();
  useWorkspace.getState().setDraft(originalKey, { content: "点击时内容" });
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(
    () => new Promise((resolve) => { finish = resolve; }),
  );
  const saving = savePageSnapshot(query, capturePageSave(scope));
  await vi.waitFor(() => expect(finish).toBeDefined());
  useWorkspace.getState().setDraft(originalKey, { content: "继续输入" });
  finish(receipt([{ ...source("source"), raw: "点击时内容" }]));
  await saving;
  expect(useWorkspace.getState().drafts[originalKey]).toMatchObject({
    content: "继续输入",
  });
});

it("creates a discovered entry once and migrates its continued drafts to the returned identity", async () => {
  const query = client();
  const id = "new:task:item";
  const scopeNew: PageDraftScope = { ...scope, sourceIds: [id] };
  const newSource: Source = {
    ...source(id),
    id,
    raw: "",
    x: null,
    y: null,
    position_type: null,
  };
  useWorkspace.getState().setDraft(sourceDraftKey(id, "actor"), {
    content: "新条目",
    newSource,
  });
  useWorkspace.getState().setDraft(draftKey(id, "actor"), {
    content: "新译文",
  });
  useWorkspace.getState().setDraft(proofDraftKey(id, "actor"), {
    content: "新校对",
  });
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    const body = JSON.parse(options!.body as string);
    expect(body.pages[0].entries[0]).toMatchObject({
      client_key: id,
      source: {
        raw: "新条目",
        clear_position: true,
      },
      translation: { content: "新译文" },
      proof: { content: "新校对" },
    });
    return new Promise((resolve) => { finish = resolve; });
  });
  const saving = savePageSnapshot(query, capturePageSave(scopeNew));
  await vi.waitFor(() => expect(finish).toBeDefined());
  useWorkspace.getState().setDraft(sourceDraftKey(id, "actor"), {
    content: "后来原文",
  });
  useWorkspace.getState().setDraft(draftKey(id, "actor"), {
    content: "后来译文",
  });
  useWorkspace.getState().setDraft(proofDraftKey(id, "actor"), {
    content: "后来校对",
  });
  finish(
    receipt(
      [{ ...newSource, id: "created", raw: "新条目" }],
      [translation("translation", "新译文")],
      { [id]: "created" },
    ),
  );
  await saving;
  expect(useWorkspace.getState().drafts[sourceDraftKey("created", "actor")]).toMatchObject({
    content: "后来原文",
  });
  expect(
    useWorkspace.getState().drafts[sourceDraftKey("created", "actor")].newSource,
  ).toBeUndefined();
  expect(useWorkspace.getState().drafts[draftKey("created", "actor")]).toMatchObject({
    content: "后来译文",
  });
  expect(useWorkspace.getState().drafts[proofDraftKey("created", "actor")]).toMatchObject({
    content: "后来校对",
  });
  expect(useWorkspace.getState().drafts[sourceDraftKey(id, "actor")]).toBeUndefined();
  expect(useWorkspace.getState().drafts[draftKey(id, "actor")]).toBeUndefined();
});

it("does not project another page's new entries into an empty page", () => {
  const id = "new:item";
  const newSource = { ...source(id), page_id: "another-page" };
  useWorkspace.getState().setDraft(sourceDraftKey(id, "actor"), {
    content: "另页",
    newSource,
  });
  expect(projectPageSources([], useWorkspace.getState().drafts, "actor", "page")).toEqual([]);
});

it("keeps drafts and refreshes server data after an unknown outcome without resending", async () => {
  const query = client();
  useWorkspace.getState().setDraft(originalKey, { content: "网络失败" });
  const fetch = vi.spyOn(globalThis, "fetch").mockRejectedValue(new TypeError("Failed to fetch"));
  await expect(savePageSnapshot(query, capturePageSave(scope))).rejects.toThrow(
    "保存结果未知，请核对服务器数据后再操作。",
  );
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch.mock.calls[0][0]).toBe("/api/projects/project/edits");
  expect(useWorkspace.getState().drafts[originalKey]).toMatchObject({
    content: "网络失败",
  });
  expect(query.getQueryState(["page", "page"])?.isInvalidated).toBe(true);
  expect(query.getQueryState(["project", "project"])?.isInvalidated).toBe(true);
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(fetch).toHaveBeenCalledOnce();
});

it("keeps a collaborator's new page row when a delayed save receipt arrives", async () => {
  const query = client();
  useWorkspace.getState().setDraft(originalKey, {
    content: "本次保存",
  });
  let finish!: (response: Response) => void;
  const latest = {
    page: page("page"),
    sources: [
      { ...source("source"), raw: "协作者后来修改" },
      { ...source("collaborative-new"), order: 2, raw: "协作新增" },
    ],
  };
  vi.spyOn(globalThis, "fetch").mockImplementation(
    path => path === "/api/pages/page" ? Promise.resolve(new Response(JSON.stringify(latest))) :
      new Promise((resolve) => { finish = resolve; }),
  );
  const saving = savePageSnapshot(query, capturePageSave(scope));
  await vi.waitFor(() => expect(finish).toBeDefined());
  query.setQueryData<PageDetail>(["page", "page"], latest);
  finish(receipt([{ ...source("source"), raw: "本次保存" }]));
  await saving;
  const sources =
    query.getQueryData<PageDetail>(["page", "page"])?.sources || [];
  expect(sources.map((value) => value.id)).toEqual([
    "source",
    "collaborative-new",
  ]);
  expect(sources[0].raw).toBe("协作者后来修改");
  expect(sources[1].raw).toBe("协作新增");
});

it.each(["delete", "clear"])("does not restore removed rows from a delayed page save after %s", async (action) => {
  const query = client(), originals = [source("source"), { ...source("removed"), order: 2 }, { ...source("last"), order: 3 }];
  query.setQueryData<PageDetail>(["page", "page"], detail(originals));
  const wholePage = { ...scope, sourceIds: originals.map(value => value.id) };
  useWorkspace.getState().setDraft(originalKey, { content: "本次保存" });
  let finish!: (response: Response) => void;
  const surviving = action === "clear" ? [] : [{ ...originals[0], raw: "本次保存" }, { ...originals[2], order: 2 }];
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/page") return new Response(JSON.stringify(detail(surviving)));
    return new Promise(resolve => { finish = resolve; });
  });
  const saving = savePageSnapshot(query, capturePageSave(wholePage));
  await vi.waitFor(() => expect(finish).toBeDefined());
  query.setQueryData<PageDetail>(["page", "page"], detail(surviving));
  useWorkspace.getState().setDraft(originalKey, { content: "提交后继续输入" });
  finish(receipt([{ ...originals[0], raw: "本次保存" }, ...originals.slice(1)]));
  await saving;
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual(surviving);
  expect(useWorkspace.getState().drafts[originalKey]?.content).toBe("提交后继续输入");
  expect(useWorkspace.getState().drafts[sourceDraftKey("last", "actor")]).toBeUndefined();
  expect(fetch.mock.calls.filter(([path]) => path === "/api/pages/page")).toHaveLength(1);
});

it("does not rebuild removed rows if refreshing a changed saved baseline fails", async () => {
  const query = client();
  useWorkspace.getState().setDraft(originalKey, { content: "已提交" });
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/page") throw new TypeError("Failed to fetch");
    return new Promise(resolve => { finish = resolve; });
  });
  const saving = savePageSnapshot(query, capturePageSave(scope));
  const checked = expect(saving).rejects.toThrow("修改已保存，页面刷新失败");
  await vi.waitFor(() => expect(finish).toBeDefined());
  query.setQueryData<PageDetail>(["page", "page"], detail([]));
  finish(receipt([{ ...source("source"), raw: "已提交" }]));
  await checked;
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual([]);
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
  expect(fetch.mock.calls.filter(([path]) => path === "/api/pages/page")).toHaveLength(1);
  expect(fetch.mock.calls.filter(([path]) => path === "/api/projects/project/edits")).toHaveLength(1);
});

it("migrates a new entry once after a changed baseline refresh and keeps continued typing", async () => {
  const query = client(), id = "new:pending", original = source("source"), removed = { ...source("removed"), order: 2 };
  query.setQueryData<PageDetail>(["page", "page"], detail([original, removed]));
  const newSource = { ...source(id), raw: "", order: 2 };
  useWorkspace.getState().setDraft(sourceDraftKey(id, "actor"), { content: "新增原文", newSource });
  const saved = { ...newSource, id: "created", raw: "新增原文" }, latest = detail([original, saved]);
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/page") return new Response(JSON.stringify(latest));
    return new Promise(resolve => { finish = resolve; });
  });
  const saving = savePageSnapshot(query, capturePageSave({ ...scope, sourceIds: [original.id, id, removed.id] }));
  await vi.waitFor(() => expect(finish).toBeDefined());
  query.setQueryData<PageDetail>(["page", "page"], detail([original]));
  useWorkspace.getState().setDraft(sourceDraftKey(id, "actor"), { content: "新增后继续输入" });
  finish(receipt([original, saved, { ...removed, order: 3 }], [], { [id]: saved.id }));
  await saving;
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual(latest.sources);
  expect(useWorkspace.getState().drafts[sourceDraftKey(id, "actor")]).toBeUndefined();
  expect(useWorkspace.getState().drafts[sourceDraftKey(saved.id, "actor")]).toEqual({ content: "新增后继续输入" });
  expect(projectPageSources(latest.sources, useWorkspace.getState().drafts, "actor", "page").map(value => [value.id, value.order]))
    .toEqual([[original.id, 1], [saved.id, 2]]);
});

it("does not publish a changed baseline read or old receipt into a new login of the same account", async () => {
  const query = client();
  useWorkspace.getState().setDraft(originalKey, { content: "旧登录提交" });
  let finishSave!: (response: Response) => void, finishRead!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(path => new Promise(resolve => {
    if (path === "/api/pages/page") finishRead = resolve;
    else finishSave = resolve;
  }));
  const saving = savePageSnapshot(query, capturePageSave(scope));
  await vi.waitFor(() => expect(finishSave).toBeDefined());
  query.setQueryData<PageDetail>(["page", "page"], detail([]));
  finishSave(receipt([{ ...source("source"), raw: "旧登录提交" }]));
  await vi.waitFor(() => expect(finishRead).toBeDefined());
  useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1, drafts: { [originalKey]: { content: "新登录输入" } } }));
  const current = detail([{ ...source("source"), raw: "新登录基线" }]);
  query.setQueryData<PageDetail>(["page", "page"], current);
  finishRead(new Response(JSON.stringify(detail([]))));
  await saving;
  expect(query.getQueryData<PageDetail>(["page", "page"])).toEqual(current);
  expect(useWorkspace.getState().drafts[originalKey]?.content).toBe("新登录输入");
});

it("keeps a deleted original's draft and explains why it cannot be saved", async () => {  const query = client();
  query.setQueryData<PageDetail>(["page", "page"], {
    page: page("page"),
    sources: [],
  });
  useWorkspace.getState().setDraft(originalKey, {
    content: "被删除条目的文字",
  });
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(
    savePageSnapshot(query, capturePageSave(scope)),
  ).rejects.toThrow("条目已被删除或清空");
  expect(useWorkspace.getState().drafts[originalKey]?.content).toBe(
    "被删除条目的文字",
  );
  expect(fetch).not.toHaveBeenCalled();
});

it("reverts one entry locally without a request and updates page membership", () => {
  useWorkspace.getState().setDraft(originalKey, { content: "新原文" });
  useWorkspace.getState().setDraft(translationKey, { content: "新译文" });
  const fetch = vi.spyOn(globalThis, "fetch");
  revertEntryDraft(scope, "source");
  expect(fetch).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(useWorkspace.getState().pageScopes[pageScopeKey(scope)]).toBeTruthy();
  expect(pageDraftCount(scope)).toBe(0);
});

function insertedLayout(query: QueryClient) {
  const originals = [{ ...source("first"), order: 1 }, { ...source("last"), order: 2 }];
  query.setQueryData<PageDetail>(["page", "page"], detail(originals));
  for (const [id, order] of [["new:a", 2], ["new:b", 3]] as const)
    useWorkspace.getState().setDraft(sourceDraftKey(id, "actor"), {
      content: id, newSource: { ...source(id, ""), order },
    });
  useWorkspace.getState().setDraft(sourceDraftKey("last", "actor"), {
    content: "原文", sourceChanges: { order: 4 },
  });
  return { originals, all: { ...scope, sourceIds: ["first", "new:a", "new:b", "last"] } };
}
it("keeps a passive order change unsaved when its preceding new entries are not submitted", async () => {
  const query = client(), { all } = insertedLayout(query), fetch = vi.spyOn(globalThis, "fetch");
  expect(await saveEntrySnapshot(query, captureEntrySave(all, "last"))).toMatchObject({ remaining: 1 });
  expect(fetch).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts[sourceDraftKey("last", "actor")]?.sourceChanges?.order).toBe(4);
});
it("saves a later new entry against the actual submitted set and retains the earlier insertion layout", async () => {
  const query = client(), { originals, all } = insertedLayout(query);
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    const entries = JSON.parse(options!.body as string).pages[0].entries;
    expect(entries).toHaveLength(2);
    expect(entries).toContainEqual({ client_key: "new:b", source: { raw: "new:b", x: 0.2, y: 0.3, position_type: "inside", order: 2 } });
    expect(entries).toContainEqual({ source_id: "last", source: { order: 3 } });
    return receipt([originals[0], { ...source("created-b", "new:b"), order: 2 }, { ...originals[1], order: 3 }], [], { "new:b": "created-b" });
  });
  await saveEntrySnapshot(query, captureEntrySave(all, "new:b"));
  const saved = query.getQueryData<PageDetail>(["page", "page"])!.sources;
  expect(saved.map(value => [value.id, value.order])).toEqual([["first", 1], ["created-b", 2], ["last", 3]]);
  expect(projectPageSources(saved, useWorkspace.getState().drafts, "actor", "page").map(value => [value.id, value.order])).toEqual([["first", 1], ["new:a", 2], ["created-b", 3], ["last", 4]]);
  expect(useWorkspace.getState().drafts[sourceDraftKey("created-b", "actor")]?.sourceChanges?.order).toBe(3);
  expect(fetch).toHaveBeenCalledOnce();
  revertEntryDraft({ ...all, sourceIds: ["first", "new:a", "created-b", "last"] }, "new:a", saved);
  expect(useWorkspace.getState().drafts).toEqual({});
});
it("commits a full inserted layout in one ordinary page save without leaving passive dirty entries", async () => {
  const query = client(), { originals, all } = insertedLayout(query);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    const entries = JSON.parse(options!.body as string).pages[0].entries;
    expect(entries.map((entry: any) => [entry.client_key || entry.source_id, entry.source.order])).toEqual([["new:a", 2], ["new:b", 3], ["last", 4]]);
    return receipt([originals[0], { ...source("created-a", "new:a"), order: 2 }, { ...source("created-b", "new:b"), order: 3 }, { ...originals[1], order: 4 }], [], { "new:a": "created-a", "new:b": "created-b" });
  });
  expect(await savePageSnapshot(query, capturePageSave(all))).toMatchObject({ remaining: 0 });
  expect(useWorkspace.getState().drafts).toEqual({});
});
it("reverts an unsaved insertion and compacts only its ordinary order drafts", () => {
  const query = client(), { originals, all } = insertedLayout(query);
  revertEntryDraft(all, "new:a", originals);
  expect(projectPageSources(originals, useWorkspace.getState().drafts, "actor", "page").map(value => [value.id, value.order])).toEqual([["first", 1], ["new:b", 2], ["last", 3]]);
  expect(reconcilePageOrderDrafts(originals, useWorkspace.getState().drafts, "actor", "page")[sourceDraftKey("last", "actor")]?.sourceChanges?.order).toBe(3);
});

it("keeps out-of-range and duplicate manual orders editable and rejects them before sending", async () => {
  const query = client(), originals = [{ ...source("source"), order: 1 }, { ...source("other"), order: 2 }];
  query.setQueryData<PageDetail>(["page", "page"], detail(originals));
  const all = { ...scope, sourceIds: ["source", "other"] }, fetch = vi.spyOn(globalThis, "fetch");
  useWorkspace.getState().setDraft(originalKey, { content: "原文", sourceOrderInput: "3" });
  expect(projectPageSources(originals, useWorkspace.getState().drafts, "actor", "page").map(value => value.id)).toEqual(["source", "other"]);
  await expect(savePageSnapshot(query, capturePageSave(all))).rejects.toThrow("条目顺序不能超过本页条目数");
  expect(useWorkspace.getState().drafts[originalKey].sourceOrderInput).toBe("3");
  useWorkspace.getState().setDraft(originalKey, { content: "原文", sourceOrderInput: "1" });
  useWorkspace.getState().setDraft(sourceDraftKey("other", "actor"), { content: "原文", sourceOrderInput: "1" });
  await expect(savePageSnapshot(query, capturePageSave(all))).rejects.toThrow("条目顺序不能重复");
  expect(fetch).not.toHaveBeenCalled();
});
it("settles a valid manual order as source attributes so further text edits do not repeat a move command", () => {
  const originals = [{ ...source("source"), order: 1 }, { ...source("middle"), order: 2 }, { ...source("last"), order: 3 }];
  const drafts = reconcilePageOrderDrafts(originals, { [originalKey]: { content: "原文", sourceOrderInput: "3" } }, "actor", "page");
  expect(projectPageSources(originals, drafts, "actor", "page").map(value => [value.id, value.order])).toEqual([["middle", 1], ["last", 2], ["source", 3]]);
  expect(drafts[originalKey]).toEqual({ content: "原文", sourceChanges: { order: 3 } });
});

it("sends four decimal source coordinates and accepts the actual saved position", async () => {
  const query = client();
  useWorkspace.getState().setDraft(originalKey, { content: "原文", sourceChanges: { x: .123456789, y: .987654321 } });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    expect(JSON.parse(options!.body as string).pages[0].entries[0].source).toEqual({ x: .1235, y: .9877 });
    return receipt([{ ...source("source"), x: .1235, y: .9877 }]);
  });
  expect(await saveEntrySnapshot(query, captureEntrySave(scope, "source"))).toMatchObject({ remaining: 0 });
  expect(query.getQueryData<PageDetail>(["page", "page"])?.sources[0]).toMatchObject({ x: .1235, y: .9877 });
  expect(useWorkspace.getState().drafts).toEqual({});
});
