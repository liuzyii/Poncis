import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ComicTools } from "./comic-tools";
import { NoticeProvider } from "./ui";
import { flushDraftPersistence, sourceDraftKey, useWorkspace } from "../lib/store";
import { receiveAutomationResult } from "../lib/automation-drafts";
import type { AnalysisTask, Page, PageDetail, Source } from "../lib/types";

const page: Page = { id: "file", project_id: "project", name: "page.jpg", display_name: "page", kind: "image", order_key: 1, asset_id: "asset" };
const source = (id: string, raw = ""): Source => ({ id, page_id: "file", raw, x: null, y: null, position_type: null, order: 1 });
const scope = { userId: "actor", teamId: "team", projectId: "project", pageId: "file" };
const restriction = "仅支持无条目的原稿页面，用于快速初始化。";
const generatedKey = sourceDraftKey("new:task:2026-10-19T00:00:00Z:new-1", "actor");
const task = (): AnalysisTask => ({
  id: "task", queued_at: "2026-10-19T00:00:00Z", project_id: "project", page_id: "file", status: "succeeded",
  captured_sources: [], captured_asset_id: "asset",
  result: { items: [1, 2].map(order => ({ item_key: `new-${order}`, content: `新原文${order}`, order, x: .2, y: .3, position_type: "inside", translation: "" })) },
});
const json = (value: unknown) => new Response(JSON.stringify(value));
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.setState({ user: { id: "actor", name: "用户", email: "a@b.c", admin: false, disabled: false, is_placeholder: false }, activeTeamId: "team", draftHydrationReady: true });
});
function mount(sources: Source[] = [], file: Page = page) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData<PageDetail>(["page", "file"], { page: file, sources });
  const view = render(<QueryClientProvider client={client}><NoticeProvider><ComicTools projectId="project" pageId="file" file={file}/></NoticeProvider></QueryClientProvider>);
  return { client, ...view };
}
const extract = () => screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement;
function removeAll(sources: Source[]) {
  useWorkspace.getState().registerPage({ ...scope, sourceIds: sources.map(value => value.id) });
  for (const value of sources) useWorkspace.getState().setDraft(sourceDraftKey(value.id, "actor"), { content: value.raw, deleted: true });
}

it.each(["", "已有原文"])("disables initialization whenever a saved entry exists, raw=%s", raw => {
  const fetch = vi.spyOn(globalThis, "fetch");
  mount([source("existing", raw)]);
  expect(extract().disabled).toBe(true); fireEvent.click(extract());
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.queryByRole("checkbox", { name: "替换已有输入" })).toBeNull();
  fireEvent.focus(screen.getByRole("group", { name: "原文提取说明" }));
  expect(screen.getByRole("tooltip").textContent).toContain(restriction);
});
it("disables initialization for an unsaved new entry even with empty original text", () => {
  useWorkspace.getState().setDraft(sourceDraftKey("new:manual", "actor"), { content: "", newSource: source("new:manual") });
  mount(); expect(extract().disabled).toBe(true);
});
it("counts only this page's effective entries and reacts to saved page changes", async () => {
  useWorkspace.getState().setDraft(sourceDraftKey("new:other", "actor"), { content: "", newSource: { ...source("new:other"), page_id: "other" } });
  const { client } = mount(); expect(extract().disabled).toBe(false);
  act(() => client.setQueryData<PageDetail>(["page", "file"], { page, sources: [source("collaborator")] }));
  await waitFor(() => expect(extract().disabled).toBe(true));
});
it("disables initialization without an image or while drafts are loading", () => {
  const view = mount([], { ...page, asset_id: null }); expect(extract().disabled).toBe(true);
  view.unmount(); useWorkspace.setState({ draftHydrationReady: false });
  mount(); expect(extract().disabled).toBe(true);
});
it("initializes an empty page as ordinary drafts with no overwrite option", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") {
      return json(task());
    }
    if (path === "/api/pages/file") return json({ page, sources: [] });
    throw new Error(`Unexpected ${String(path)}`);
  });
  mount(); expect(screen.getAllByRole("button")).toHaveLength(1);
  fireEvent.click(extract()); await screen.findByText("已初始化 2 个条目，请检查并保存。");
  expect(useWorkspace.getState().drafts[generatedKey]?.content).toBe("新原文1");
  expect(extract().disabled).toBe(true);
  const post = fetch.mock.calls.find(([path]) => path === "/api/pages/file/analysis")!;
  expect(JSON.parse(post[1]!.body as string)).toEqual({});
});
it("reports the initialized count when result recovery finishes before the POST response", async () => {
  const { client } = mount();
  vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") {
      expect(await receiveAutomationResult(client, "analysis", task(), {
        ...scope, identityVersion: useWorkspace.getState().identityVersion,
      })).toBe(2);
      return json(task());
    }
    if (path === "/api/pages/file") return json({ page, sources: [] });
    throw new Error(`Unexpected ${String(path)}`);
  });
  fireEvent.click(extract());
  await screen.findByText("已初始化 2 个条目，请检查并保存。");
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(2);
  expect(screen.queryByText("初始化完成，未发现可添加的条目。")).toBeNull();
});
it("saves every deletion before initialization captures the latest empty page", async () => {
  const sources = [source("first"), { ...source("second"), order: 2 }]; removeAll(sources);
  const writes: string[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "POST") writes.push(String(path));
    if (path === "/api/projects/project/edits") return json({ pages: [{ page_id: "file", sources: [], translations: [], proofs: [], source_ids: {} }] });
    if (path === "/api/pages/file/analysis") { expect(writes).toEqual(["/api/projects/project/edits", "/api/pages/file/analysis"]); return json(task()); }
    if (path === "/api/pages/file") return json({ page, sources: [] });
    throw new Error(`Unexpected ${String(path)}`);
  });
  mount(sources); expect(extract().disabled).toBe(false); fireEvent.click(extract());
  expect(writes).toEqual([]); fireEvent.click(screen.getByRole("button", { name: "保存并执行" }));
  await screen.findByText("已初始化 2 个条目，请检查并保存。"); expect(writes).toHaveLength(2);
});
it.each(["saved entry", "new draft"] as const)("rechecks after saving when a %s appears during the save", async change => {
  const sources = [source("first")]; removeAll(sources);
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/projects/project/edits") return new Promise<Response>(resolve => { finish = resolve; });
    throw new Error(`Unexpected ${String(path)}`);
  });
  mount(sources); fireEvent.click(extract()); fireEvent.click(screen.getByRole("button", { name: "保存并执行" }));
  await waitFor(() => expect(finish).toBeDefined());
  if (change === "new draft") act(() => useWorkspace.getState().setDraft(sourceDraftKey("new:manual", "actor"), { content: "", newSource: source("new:manual") }));
  await act(async () => finish(json({ pages: [{ page_id: "file", sources: change === "saved entry" ? [source("collaborator")] : [], translations: [], proofs: [], source_ids: {} }] })));
  if (change === "new draft") {
    expect((await screen.findByRole("alert")).textContent).toContain("仍有未保存的页面，请保存后再执行。");
    fireEvent.click(screen.getByRole("button", { name: "返回" }));
  } else await screen.findByText(restriction);
  expect(fetch.mock.calls.map(([path]) => path)).toEqual(["/api/projects/project/edits"]);
  expect(extract().disabled).toBe(true);
});
it("does not submit a deletion that was not included in the save gate", async () => {
  useWorkspace.getState().setDraft(sourceDraftKey("first", "actor"), { content: "", deleted: true });
  const fetch = vi.spyOn(globalThis, "fetch"); mount([source("first")]); fireEvent.click(extract());
  await screen.findByText(restriction); expect(fetch).not.toHaveBeenCalled();
});
it("rejects the whole result when a local entry is added while the receipt is polled", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") return json({ ...task(), status: "running", result: null });
    if (path === "/api/analysis-tasks/task") return new Promise<Response>(resolve => { finish = resolve; });
    if (path === "/api/pages/file") return json({ page, sources: [] });
    throw new Error(`Unexpected ${String(path)}`);
  });
  mount(); fireEvent.click(extract()); await act(flushDraftPersistence); await act(async () => vi.advanceTimersByTimeAsync(0));
  expect(extract().disabled).toBe(true);
  const key = sourceDraftKey("new:manual", "actor");
  act(() => useWorkspace.getState().setDraft(key, { content: "请求期间输入", newSource: source("new:manual") }));
  await act(async () => vi.advanceTimersByTimeAsync(1000)); expect(finish).toBeDefined();
  await act(async () => finish(json(task()))); await act(async () => vi.advanceTimersByTimeAsync(0));
  expect(useWorkspace.getState().drafts[generatedKey]).toBeUndefined();
  expect(useWorkspace.getState().drafts[key]?.content).toBe("请求期间输入");
  expect(screen.getByText("页面已有条目或原稿已变化，本次初始化结果未应用。")).toBeTruthy();
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
});
it("ignores a late receipt from the previous login identity", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") return new Promise<Response>(resolve => { finish = resolve; });
    throw new Error(`Unexpected ${String(path)}`);
  });
  mount(); fireEvent.click(extract()); await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 })));
  await act(async () => finish(json(task())));
  expect(fetch).toHaveBeenCalledOnce(); expect(useWorkspace.getState().drafts).toEqual({});
});
it("rejects an incomplete initialization without applying partial drafts", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") { const result = task(); result.result!.items[1].content = ""; return json(result); }
    if (path === "/api/pages/file") return json({ page, sources: [] });
    throw new Error(`Unexpected ${String(path)}`);
  });
  mount(); fireEvent.click(extract()); await screen.findByText("提取结果不完整，本次结果未应用，请重新提取。");
  expect(useWorkspace.getState().drafts).toEqual({});
});
it("recovers initialization after leaving before the POST response", async () => {
  let posted = false;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/pages/file/analysis") {
      posted = true;
      return new Promise<Response>((_resolve, reject) => options!.signal!.addEventListener("abort", () => reject(new DOMException("离页", "AbortError")), { once: true }));
    }
    if (path === "/api/pages/file") return json({ page, sources: [] });
    throw new Error(`Unexpected ${String(path)}`);
  });
  const view = mount(); fireEvent.click(extract()); await waitFor(() => expect(posted).toBe(true));
  const user = useWorkspace.getState().user!;
  view.unmount(); useWorkspace.getState().reset(); useWorkspace.getState().setUser(user); useWorkspace.getState().setActiveTeam("team");
  await flushDraftPersistence();
  const result = task();
  const query = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const context = { ...scope, identityVersion: useWorkspace.getState().identityVersion };
  expect(await receiveAutomationResult(query, "analysis", result, context)).toBe(2);
  expect(useWorkspace.getState().drafts[generatedKey]?.content).toBe("新原文1");
  expect(await receiveAutomationResult(query, "analysis", result, context)).toBe(0);
});
it.each(["failed", "cancelled", "rejected"] as const)("reports a definite %s outcome", async outcome => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path !== "/api/pages/file/analysis") throw new Error(`Unexpected ${String(path)}`);
    return outcome === "rejected" ? new Response(JSON.stringify({ error: { code: "invalid", message: "无效请求" } }), { status: 400 }) : json({ ...task(), status: outcome, result: null });
  });
  mount(); fireEvent.click(extract());
  await screen.findByText(outcome === "failed" ? "提取失败，请查看任务。" : outcome === "cancelled" ? "任务已取消。" : "无效请求");
  expect(fetch).toHaveBeenCalledOnce();
});
it("reports authorization lost while reading an admitted result", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") return json({ ...task(), status: "running", result: null });
    if (path === "/api/analysis-tasks/task") return new Response(JSON.stringify({ error: { code: "unauthorized", message: "登录过期" } }), { status: 401 });
    throw new Error(`Unexpected ${String(path)}`);
  });
  mount(); fireEvent.click(extract()); await act(flushDraftPersistence); await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(screen.getByText("登录已过期，请重新登录。")).toBeTruthy();
});
