import { useEffect } from "react";
import { QueryClient, QueryClientProvider, useQuery, useQueryClient } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { api } from "../lib/api";
import { ComicTools } from "./comic-tools";
import { ClearPageSources } from "./clear-page-sources";
import { TranslationCard } from "./translation-editor";
import { Button, NoticeProvider } from "./ui";
import { capturePageSave, pageDraftCount, projectPageSources, revertPageDrafts, savePageSnapshot } from "../lib/page-drafts";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import type { AnalysisTask, ModelItem, Page, PageDetail, Source } from "../lib/types";

const page: Page = { id: "file", project_id: "project", name: "page.jpg", display_name: "本页", kind: "image", order_key: 1, asset_id: "asset" };
const source = (id: string, order: number, raw = ""): Source => ({ id, page_id: page.id, order, raw, x: .2, y: .3, position_type: "inside" });
const scope = { userId: "actor", teamId: "team", projectId: "project", pageId: page.id };

function WorkspaceView() {
  const client = useQueryClient(), drafts = useWorkspace(state => state.drafts);
  const query = useQuery<PageDetail>({ queryKey: ["page", page.id], queryFn: () => api<PageDetail>(`/pages/${page.id}`), enabled: false });
  const saved = query.data?.sources || [], visible = projectPageSources(saved, drafts, scope.userId, page.id);
  const currentScope = { ...scope, sourceIds: [...new Set([...saved, ...visible].map(value => value.id))] };
  useEffect(() => { useWorkspace.getState().registerPage(currentScope); }, [currentScope.sourceIds.join(":")]);
  const save = () => { void savePageSnapshot(client, capturePageSave(currentScope)); };
  return <>
    <ComicTools projectId="project" pageId={page.id} file={page}/>
    <ClearPageSources projectId="project" pageId={page.id} sources={visible} editable disabled={false}/>
    <Button disabled={!pageDraftCount(currentScope)} onClick={save}>保存本页</Button>
    <Button disabled={!pageDraftCount(currentScope)} onClick={() => revertPageDrafts(currentScope)}>撤销本页修改</Button>
    {visible.map(entry => <TranslationCard key={entry.id} source={saved.find(value => value.id === entry.id) || drafts[`original:${entry.id}:actor`]?.newSource || entry}
      number={entry.order} editable permissions={["source.edit", "translation.edit", "translation.select"]} fileKind="image"
      onSavePage={save} scope={currentScope} persisted={saved.some(value => value.id === entry.id)}/>) }
  </>;
}
function mount(initial: Source[], result: (saved: Source[]) => ModelItem[]) {
  let saved = structuredClone(initial);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData<PageDetail>(["page", page.id], { page, sources: saved });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/pages/file/analysis") {
      const task: AnalysisTask = { id: "fresh-task", queued_at: "2026-10-19T00:00:00Z", project_id: "project", page_id: page.id, status: "succeeded", captured_asset_id: "asset", captured_sources: structuredClone(saved), result: { items: result(saved) } };
      return new Response(JSON.stringify(task));
    }
    if (path === "/api/projects/project/edits") {
      const entries = JSON.parse(options!.body as string).pages[0].entries as {source_id: string; delete?: boolean; source?: Partial<Source>}[];
      saved = saved.filter(value => !entries.some(entry => entry.source_id === value.id && entry.delete))
        .map(value => ({ ...value, ...entries.find(entry => entry.source_id === value.id)?.source }))
        .sort((a, b) => a.order - b.order).map((value, index) => ({ ...value, order: index + 1 }));
      return new Response(JSON.stringify({ pages: [{ page_id: page.id, sources: saved, translations: [], proofs: [], source_ids: {} }] }));
    }
    if (path === "/api/pages/file") return new Response(JSON.stringify({ page, sources: saved }));
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  render(<QueryClientProvider client={client}><NoticeProvider><WorkspaceView/></NoticeProvider></QueryClientProvider>);
  return { client, saved: () => saved };
}
const recognized = (sources: Source[]): ModelItem[] => sources.map(value => ({ item_key: value.id, source_id: value.id, order: value.order, content: `识别${value.id}`, x: value.x!, y: value.y!, position_type: value.position_type!, translation: "" }));
const discovered = (order: number): ModelItem => ({ item_key: `new-${order}`, order, content: `新原文${order}`, x: .5, y: .5, position_type: "inside", translation: "" });
beforeEach(() => {
  vi.restoreAllMocks(); useWorkspace.getState().reset();
  useWorkspace.setState({ user: { id: "actor", name: "用户", email: "a@b.c", admin: false, disabled: false, is_placeholder: false }, activeTeamId: "team", draftHydrationReady: true,
    receivedResults: { "actor:team:analysis:fresh-task": { received: true }, "actor:team:analysis:fresh-task:2026-10-18T00:00:00Z": { received: true } }, pageScopes: { old: { ...scope, sourceIds: ["deleted"] } } });
});
it("blocks initialization when entries have translations but their originals are empty", () => {
  const originals = [source("A", 1), source("B", 2), source("C", 3)].map(value => ({ ...value, translation: { id: `t-${value.id}`, source_id: value.id, content: `译文${value.id}`, created_by: "actor", creator_name: "用户", created_at: null } }));
  mount(originals, recognized);
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  expect((screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement).disabled).toBe(true);
  expect(vi.mocked(fetch).mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  expect(screen.getByDisplayValue("译文C")).toBeTruthy();
  expect(screen.getAllByRole("article")).toHaveLength(3);
  expect((screen.getByRole("button", { name: "保存本页" }) as HTMLButtonElement).disabled).toBe(true);
});
it("keeps partial deletion reversible without enabling initialization", () => {
  const { saved } = mount([source("A", 1, "已有A"), source("B", 2, "要删除B"), source("C", 3, "已有C")], recognized);
  fireEvent.click(screen.getByRole("button", { name: "删除第 2 条" }));
  expect(screen.getAllByRole("article")).toHaveLength(2);
  expect(saved()).toHaveLength(3);
  fireEvent.click(screen.getByRole("button", { name: "撤销本页修改" }));
  expect(screen.getAllByRole("article")).toHaveLength(3);
  fireEvent.click(screen.getByRole("button", { name: "删除第 2 条" }));
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  expect(saved()).toHaveLength(3);
  expect((screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByRole("dialog", { name: "存在未保存的页面" })).toBeNull();
  expect(vi.mocked(fetch).mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  expect(screen.getAllByRole("article")).toHaveLength(2);
  expect((screen.getByRole("button", { name: "保存本页" }) as HTMLButtonElement).disabled).toBe(false);
});
it("repopulates a fully cleared page with seventeen new ordinary drafts despite old task receipts and page scopes", async () => {
  const { client } = mount([source("A", 1, "旧A"), source("B", 2, "旧B"), source("C", 3, "旧C")], () => Array.from({ length: 17 }, (_, index) => discovered(index + 1)));
  const oldId = "new:fresh-task:new-1", oldKey = sourceDraftKey(oldId, "actor");
  useWorkspace.setState({ drafts: { [oldKey]: { content: "旧页未保存原文", newSource: { ...source(oldId, 1), page_id: "other-page" } } } });
  fireEvent.click(screen.getByRole("button", { name: "清空本页条目" }));
  fireEvent.click(screen.getByRole("button", { name: "确认清空" }));
  expect(screen.queryAllByRole("article")).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并执行" }));
  await screen.findByText("新原文17");
  expect(screen.getAllByRole("article")).toHaveLength(17);
  expect((screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "保存本页" }) as HTMLButtonElement).disabled).toBe(false);
  await waitFor(() => expect(client.getQueryData<PageDetail>(["page", page.id])?.sources).toHaveLength(0));
  const drafts = useWorkspace.getState().drafts;
  expect(drafts[oldKey]?.content).toBe("旧页未保存原文");
  expect(drafts[sourceDraftKey("new:fresh-task:2026-10-19T00:00:00Z:new-1", "actor")]?.newSource?.id)
    .toBe("new:fresh-task:2026-10-19T00:00:00Z:new-1");
});
