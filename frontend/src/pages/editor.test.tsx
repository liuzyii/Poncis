import {
  useQuery,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { api } from "../lib/api";
import { useWorkspace, draftKey } from "../lib/store";
import { maxContentCharacters } from "../lib/text";
import type { FileDetail, ProjectDetail, ProjectFile, Source, SourceHistory, Translation, TranslationHistory } from "../lib/types";
import { EditorPage } from "./editor";
import { NewSourceDialog } from "../components/new-source-dialog";
import { TranslationCard, TranslationInput } from "../components/translation-editor";

const editorRoute = vi.hoisted(() => ({ fileId: "", navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "project", fileId: editorRoute.fileId }),
  useNavigate: () => editorRoute.navigate,
  Link: ({ to, params, children, ...props }: any) => <a href={Object.entries(params || {}).reduce(
    (url, [key, value]) => url.replace(`$${key}`, String(value)), to)} {...props}>{children}</a>,
}));
vi.mock("../lib/queries", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/queries")>(), useCollaboration: () => false,
}));
const source: Source = {
  id: "source",
  file_version_id: "version",
  order_key: 0,
  content: "原文",
  x: 0.3,
  y: 0.4,
  position_type: "inside",
  requirement: "required",
  archived: false,
  text_version: 1,
  version: 1,
};
const record: Translation = {
  id: "translation",
  source_id: "source",
  target_id: "target",
  contributor_id: "member",
  content: "旧译文",
  selected: false,
  source_text_version: 1,
  version: 1,
  updated_at: null,
};
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "member",
    name: "成员",
    email: "test@example.test",
    admin: false,
    disabled: false,
    is_placeholder: false,
  });
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });
function setup() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity },
      mutations: { retry: false },
    },
  });
  client.setQueryData(["translations", "source", "target"], [record]);
  function Subject() {
    const query = useQuery({
      queryKey: ["translations", "source", "target"],
      queryFn: () =>
        api<Translation[]>("/sources/source/translations?target_id=target"),
    });
    return (
      <TranslationInput
        source={source}
        targetId="target"
        record={query.data?.[0]}
        editable
        canSelect={false}
        number={1}
      />
    );
  }
  render(
    <QueryClientProvider client={client}>
      <NoticeProvider>
        <Subject />
      </NoticeProvider>
    </QueryClientProvider>,
  );
  return client;
}

it("rejects a file from another project without reading its image or translations", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  editorRoute.fileId = "foreign-file";
  client.setQueryData(["project", "project"], {
    project: { id: "project", team_id: "team", project_set_id: "set", name: "当前项目", description: "", source_language: "ja", tags: [], status: "active", created_at: "", version: 1 },
    targets: [{ id: "target", project_id: "project", language_code: "zh-CN", description: "", version: 1 }],
    permissions: ["file.read", "source.edit", "translation.edit", "translation.prefill"],
  } satisfies ProjectDetail);
  client.setQueryData(["files", "project"], []);
  client.setQueryData(["file", "foreign-file"], {
    file: { id: "foreign-file", project_id: "other-project", parent_id: null, name: "其他项目原稿.jpg", display_name: "其他项目原稿", kind: "image", order_key: 1, active_version_id: "version", archived: false, version: 1 },
    versions: [{ id: "version", file_id: "foreign-file", version_no: 1, previous_version_id: null, asset_id: "asset", source_set_version: 1, no_text: false, created_at: "" }],
    sources: [{ ...source, content: "其他项目原文" }],
  } satisfies FileDetail);
  render(<QueryClientProvider client={client}><NoticeProvider><EditorPage /></NoticeProvider></QueryClientProvider>);
  expect(screen.getByRole("alert").textContent).toBe("该文件不属于当前项目。");
  expect(screen.queryByLabelText("原稿")).toBeNull();
  expect(screen.queryByText("其他项目原文")).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("preserves another account's draft and cache when an old translation save completes",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const client=setup();
 fireEvent.change(screen.getByRole("textbox",{name:"译文 · 第 1 条"}),{target:{value:"旧账号草稿"}});
 fireEvent.click(screen.getByRole("button",{name:"保存"}));
 await waitFor(()=>expect(finish).toBeDefined());
 act(()=>{
  useWorkspace.getState().setUser({id:"other",name:"新账号",email:"other@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setDraft(draftKey("source","target","other"),{content:"新账号草稿",baseVersion:3});
  client.setQueryData(["translations","source","target"],[{...record,content:"新账号可见的译文",version:3}]);
 });
 await act(async()=>finish(new Response(JSON.stringify({...record,content:"旧账号草稿",version:2}))));
 expect(useWorkspace.getState().drafts[draftKey("source","target","other")]).toEqual({content:"新账号草稿",baseVersion:3});
 expect(client.getQueryData<Translation[]>(["translations","source","target"])?.[0].version).toBe(3);
});

it("ignores a new-source receipt after changing the page version",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const client=new QueryClient({defaultOptions:{mutations:{retry:false}}}),onSaved=vi.fn(),onClose=vi.fn(),pending={};
 const subject=(versionId:string)=><QueryClientProvider client={client}><NoticeProvider><NewSourceDialog source={pending} versionId={versionId} fileKind="image" order={1} onSaved={onSaved} onClose={onClose}/></NoticeProvider></QueryClientProvider>;
 const view=render(subject("version"));
 fireEvent.click(screen.getByRole("button",{name:"保存条目"}));
 await waitFor(()=>expect(finish).toBeDefined());
 view.rerender(subject("other-version"));
 await act(async()=>finish(new Response(JSON.stringify(source))));
 expect(onSaved).not.toHaveBeenCalled();expect(onClose).not.toHaveBeenCalled();
 expect(screen.getByRole("dialog",{name:"添加原文条目"})).toBeTruthy();
});

it("turns pages across visible folders in project order with exact bigint ties and excludes archived ancestors", () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  const earlier = "90071992547409932", tiedFirst = "90071992547409930", tiedLast = "90071992547409931";
  const file = (id: string, order: number, parent: string | null, changes: Partial<ProjectFile> = {}): ProjectFile => ({
    id, project_id: "project", parent_id: parent, name: `${id}.txt`, display_name: id, kind: "text", order_key: order,
    active_version_id: `version-${id}`, archived: false, version: 1, ...changes,
  });
  const files = [
    file(tiedLast, 2, "800", { kind: "image" }),
    file("90071992547409929", 1, "900"), // Its own flag is live, but its parent is archived.
    file("700", 50, null, { kind: "folder", active_version_id: null }),
    file("800", 0, null, { kind: "folder", active_version_id: null }),
    file(tiedFirst, 2, "700"),
    file("900", 0, null, { kind: "folder", active_version_id: null, archived: true }),
    file(earlier, 1, "800", { kind: "image" }),
    file("90071992547409933", 0, "700", { active_version_id: null }),
    file("90071992547409934", 1, "800", { kind: "attachment" }),
    file("90071992547409935", 1, "700", { archived: true }),
  ];
  const detail: ProjectDetail = {
    project: { id: "project", team_id: "team", project_set_id: "set", name: "跨目录的一话", description: "",
      source_language: "ja", tags: [], status: "active", created_at: "2026-10-11T00:00:00Z", version: 1 },
    targets: [{ id: "target", project_id: "project", language_code: "zh-TW", description: "", version: 1 }],
    permissions: ["project.read", "file.read"],
  };
  client.setQueryData(["project", "project"], detail);
  client.setQueryData(["files", "project"], files);
  client.setQueryData(["project-terms", "project", "target", "shared", "member", "team"], { enabled: false, bases: [], terms: [] });
  for (const id of [earlier, tiedFirst, tiedLast]) {
    const current = files.find(f => f.id === id)!;
    const page: FileDetail = { file: current, sources: [], versions: [{
      id: current.active_version_id!, file_id: id, version_no: 1, previous_version_id: null,
      asset_id: null, source_set_version: 1, no_text: false, created_at: null,
    }] };
    client.setQueryData(["file", id], page);
    client.setQueryData(["progress", "project", "target", id], { required_count: 0, translated_count: 0, selected_count: 0 });
  }
  useWorkspace.getState().setActiveTeam("team");
  editorRoute.fileId = tiedFirst;
  editorRoute.navigate.mockReset();
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", vi.fn(() => ({ matches: false })));
  const fetch = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("Unexpected page navigation request"));
  const subject = <QueryClientProvider client={client}><NoticeProvider><EditorPage /></NoticeProvider></QueryClientProvider>;
  const view = render(subject), navigation = within(screen.getByRole("navigation", { name: "原稿翻页" }));
  expect(navigation.getByText("2").parentElement?.textContent).toBe("2/3");
  fireEvent.click(navigation.getByRole("button", { name: "上一页" }));
  fireEvent.click(navigation.getByRole("button", { name: "下一页" }));
  expect(editorRoute.navigate.mock.calls.map(([value]) => value)).toEqual([
    { to: "/projects/$projectId/files/$fileId", params: { projectId: "project", fileId: earlier } },
    { to: "/projects/$projectId/files/$fileId", params: { projectId: "project", fileId: tiedLast } },
  ]);
  editorRoute.fileId = tiedLast;
  view.rerender(<QueryClientProvider client={client}><NoticeProvider><EditorPage /></NoticeProvider></QueryClientProvider>);
  const lastNavigation = within(screen.getByRole("navigation", { name: "原稿翻页" }));
  expect(lastNavigation.getByText("3").parentElement?.textContent).toBe("3/3");
  expect((lastNavigation.getByRole("button", { name: "下一页" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(lastNavigation.getByRole("button", { name: "上一页" }));
  expect(editorRoute.navigate).toHaveBeenLastCalledWith({ to: "/projects/$projectId/files/$fileId", params: { projectId: "project", fileId: tiedFirst } });
  expect(fetch).not.toHaveBeenCalled();
});

it("retains the draft on a failed save and retries directly", async () => {
  const writes: unknown[]=[];
  vi.spyOn(globalThis,"fetch").mockImplementation(async (_path,options)=>{
    const body=JSON.parse(options!.body as string); writes.push(body);
    if(writes.length===1)return new Response('{"error":{"code":"internal_error","message":"Internal server error"}}',{status:500});
    return new Response(JSON.stringify({...record,content:body.content,version:3}));
  });
  const client=setup();
  const input=screen.getByRole("textbox",{name:"译文 · 第 1 条"}) as HTMLTextAreaElement;
  fireEvent.change(input,{target:{value:"保留的草稿"}});
  fireEvent.click(screen.getByRole("button",{name:"保存"}));
  await screen.findByText("服务出现错误，请稍后重试。");
  expect(screen.queryByText("Internal server error")).toBeNull();
  expect(input.value).toBe("保留的草稿");
  expect(useWorkspace.getState().drafts[draftKey("source","target","member")]?.content).toBe("保留的草稿");
  expect((screen.getByRole("button",{name:"保存"}) as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(screen.getByRole("button",{name:"保存"}));
  await waitFor(()=>expect(useWorkspace.getState().drafts[draftKey("source","target","member")]).toBeUndefined());
  expect(writes).toEqual([{target_id:"target",content:"保留的草稿"},{target_id:"target",content:"保留的草稿"}]);
  expect(client.getQueryData<Translation[]>(["translations","source","target"])).toHaveLength(1);
  expect(input.value).toBe("保留的草稿");
  expect(screen.queryByRole("button",{name:"保存"})).toBeNull();
});
it("waits for the new source and current page to refresh before closing the creation form", async () => {
  const updated = { ...source, version: 2, text_version: 2, content: "修正した原文" };
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(updated)));
  let finishRefresh!: () => void;
  const refreshing = new Promise<void>(resolve => { finishRefresh = resolve; });
  const onSaved = vi.fn(() => refreshing), onClose = vi.fn();
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><NoticeProvider><NewSourceDialog source={{}} versionId="version" fileKind="image" order={1} onSaved={onSaved} onClose={onClose}/></NoticeProvider></QueryClientProvider>);
  fireEvent.change(screen.getByRole("textbox", { name: "原文" }), { target: { value: updated.content } });
  fireEvent.click(screen.getByRole("button", { name: "保存条目" }));
  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(updated));
  expect(onClose).not.toHaveBeenCalled();
  finishRefresh();
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
});

it("creates a maximum-length supplementary-character original without the HTML UTF-16 limit", async () => {
  const content = ` \n${"𠮷".repeat(maxContentCharacters - 4)}\n `;
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...source, content })));
  const client = new QueryClient(), onSaved = vi.fn();
  render(<QueryClientProvider client={client}><NoticeProvider>
    <NewSourceDialog source={{}} versionId="version" fileKind="text" order={1} onSaved={onSaved} onClose={vi.fn()}/>
  </NoticeProvider></QueryClientProvider>);
  const input = screen.getByRole("textbox", { name: "原文" }) as HTMLTextAreaElement;
  expect(input.maxLength).toBe(-1);
  fireEvent.change(input, { target: { value: content } });
  fireEvent.click(screen.getByRole("button", { name: "保存条目" }));
  await waitFor(() => expect(onSaved).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string).content).toBe(content);
});

it("explains an oversized new original and rejects direct form submission without altering its text", () => {
  const fetch = vi.spyOn(globalThis, "fetch"), content = "中".repeat(maxContentCharacters + 1);
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><NoticeProvider>
    <NewSourceDialog source={{}} versionId="version" fileKind="text" order={1} onSaved={vi.fn()} onClose={vi.fn()}/>
  </NoticeProvider></QueryClientProvider>);
  const input = screen.getByRole("textbox", { name: "原文" }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: content } });
  expect(screen.getByRole("alert").textContent).toContain("原文最多允许 1,000 个字符，当前有 1,001 个");
  expect((screen.getByRole("button", { name: "保存条目" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(input.closest("form")!);
  expect(fetch).not.toHaveBeenCalled();
  expect(input.value).toBe(content);
});
it("creates a text source using its entered line breaks without extra formatting metadata", async () => {
  const content = "第一行\n\n最后一行\n", created = { ...source, content };
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(created)));
  const onSaved = vi.fn(), client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><NoticeProvider>
    <NewSourceDialog source={{}} versionId="version" fileKind="text" order={1} onSaved={onSaved} onClose={vi.fn()}/>
  </NoticeProvider></QueryClientProvider>);
  expect(screen.queryByRole("checkbox")).toBeNull();
  fireEvent.change(screen.getByRole("textbox", { name: "原文" }), { target: { value: content } });
  fireEvent.click(screen.getByRole("button", { name: "保存条目" }));
  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(created));
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ content, order_key: 1, requirement: "required" });
});
it("keeps a submitted new source stable and ignores its receipt after changing teams",async()=>{
 let finish!:(response:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;})),onSaved=vi.fn(),onClose=vi.fn(),client=new QueryClient();
 render(<QueryClientProvider client={client}><NoticeProvider><NewSourceDialog source={{}} versionId="version" fileKind="image" order={1} onSaved={onSaved} onClose={onClose}/></NoticeProvider></QueryClientProvider>);
 fireEvent.change(screen.getByRole("textbox",{name:"原文"}),{target:{value:"新しい原文"}});fireEvent.click(screen.getByRole("button",{name:"保存条目"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect((screen.getByRole("textbox",{name:"原文"}) as HTMLTextAreaElement).disabled).toBe(true);
 fireEvent.click(screen.getByRole("button",{name:"关闭弹窗"}));expect(onClose).not.toHaveBeenCalled();
 act(()=>useWorkspace.getState().setActiveTeam("other-team"));
 await act(async()=>finish(new Response(JSON.stringify(source))));
 expect(onSaved).not.toHaveBeenCalled();expect(onClose).not.toHaveBeenCalled();
});

it("preserves a new original draft when collaboration changes the next default order", () => {
  const client = new QueryClient(), pending = { x: 0.4, y: 0.5 };
  const onSaved = vi.fn(), onClose = vi.fn();
  const form = (order: number) => <QueryClientProvider client={client}><NoticeProvider>
    <NewSourceDialog source={pending} versionId="version" fileKind="image" order={order} onSaved={onSaved} onClose={onClose}/>
  </NoticeProvider></QueryClientProvider>;
  const view = render(form(21));
  fireEvent.change(screen.getByRole("textbox", { name: "原文" }), { target: { value: "未保存の原文" } });
  fireEvent.change(screen.getByRole("spinbutton", { name: "条目顺序" }), { target: { value: "7" } });
  fireEvent.click(screen.getByRole("combobox", { name: "标记类型" }));
  fireEvent.click(screen.getByRole("option", { name: "框外" }));
  view.rerender(form(22));
  expect((screen.getByRole("textbox", { name: "原文" }) as HTMLTextAreaElement).value).toBe("未保存の原文");
  expect((screen.getByRole("spinbutton", { name: "条目顺序" }) as HTMLInputElement).value).toBe("7");
  expect(screen.getByRole("combobox", { name: "标记类型" }).textContent).toContain("框外");
});

it("blocks an invalid manual order in the creation form and submits the corrected value", async () => {
  const created = { ...source, order_key: 5, version: 2, text_version: 2 };
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(created)));
  const onSaved = vi.fn(), onClose = vi.fn();
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><NoticeProvider>
    <NewSourceDialog source={{}} versionId="version" fileKind="image" order={1} onSaved={onSaved} onClose={onClose}/>
  </NoticeProvider></QueryClientProvider>);
  fireEvent.change(screen.getByRole("textbox", { name: "原文" }), { target: { value: "新しい原文" } });
  const orderField = screen.getByRole("spinbutton", { name: "条目顺序" }) as HTMLInputElement;
  const submit = screen.getByRole("button", { name: "保存条目" }) as HTMLButtonElement;
  fireEvent.change(orderField, { target: { value: "" } });
  expect(orderField.value).toBe("");
  expect(orderField.getAttribute("aria-invalid")).toBe("true");
  expect(submit.disabled).toBe(true);
  fireEvent.click(submit);
  // The form callback must reject an invalid order even when the browser's own constraint check is bypassed.
  fireEvent.submit(orderField.closest("form")!);
  await act(async () => {});
  expect(fetch).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  fireEvent.change(orderField, { target: { value: "5" } });
  expect(orderField.getAttribute("aria-invalid")).toBeNull();
  expect(submit.disabled).toBe(false);
  fireEvent.click(submit);
  await waitFor(() => expect(onSaved).toHaveBeenCalledWith(created));
  const body = JSON.parse(fetch.mock.calls[0][1]?.body as string);
  expect(body).toMatchObject({ order_key: 5, content: "新しい原文", requirement: "required" });
});

const peer: Translation = { ...record, id: "peer-translation", contributor_id: "other-member", content: "伙伴的译文" };
function setupCard(stage: "translation" | "proofread", permissions: string[], records = [peer], editable = true, original = source) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["translations", "source", "target"], records);
  const onSaved = vi.fn(), onRefresh = vi.fn();
  const subject = (nextStage: typeof stage) => <QueryClientProvider client={client}><NoticeProvider>
    <TranslationCard source={original} number={1} targetId="target" editable={editable} permissions={permissions}
      stage={nextStage} fileKind="image" onSourceSaved={onSaved} onRefresh={onRefresh}/>
  </NoticeProvider></QueryClientProvider>;
  const view = render(subject(stage));
  return { client, unmount: view.unmount, stage: (nextStage: typeof stage) => view.rerender(subject(nextStage)) };
}

function mockTranslationHistory() {
  const current = { ...peer, version: 3 };
  const revision: TranslationHistory = {
    id: "revision",
    translation_id: peer.id,
    content: "历史译文",
    selected: false,
    translation_version: 1,
    editor_name: "过去署名",
    recorded_at: "2026-10-10T12:00:00Z",
    occurred_at: null,
  };
  const restored: Translation = {
    ...current,
    content: revision.content,
    contributor_id: "member",
    version: current.version + 1,
  };
  const currentHistory = { ...revision, id: "current-revision", content: current.content,
    translation_version: current.version, editor_name: "当前译文署名" };
  const sourceHistory: SourceHistory[] = [
    { id: "source-revision", source_id: source.id, content: "以前的原文", x: source.x, y: source.y,
      source_version: 2, editor_name: "原文过去署名", recorded_at: revision.recorded_at },
    { id: "current-source-revision", source_id: source.id, content: source.content, x: source.x, y: source.y,
      source_version: 3, editor_name: "原文当前署名", recorded_at: revision.recorded_at },
  ];
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/sources/source/comments") {
      return new Response("[]");
    }
    if (path === "/api/sources/source/history") return new Response(JSON.stringify(sourceHistory));
    if (path === "/api/translations/peer-translation/history") {
      return new Response(JSON.stringify([revision, currentHistory]));
    }
    if (path === "/api/translations/peer-translation/restore" && options?.method === "POST") {
      return new Response(JSON.stringify(restored));
    }
    throw new Error(`Unexpected history request: ${String(path)}`);
  });
  return { fetch, restored, current };
}

it("loads translation history only inside expanded notes and restores the shared translation without comment write permission", async () => {
  const { fetch, restored, current } = mockTranslationHistory();
  const { client } = setupCard("translation", ["translation.edit"], [current], true, { ...source, version: 3 });
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.queryByText("译文修改记录")).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "第 1 条备注与原文记录" }));
  await waitFor(() => {
    expect(fetch.mock.calls.some(([path]) => path === "/api/sources/source/comments")).toBe(true);
    expect(fetch.mock.calls.some(([path]) => path === "/api/sources/source/history")).toBe(true);
  });
  const summary = screen.getByText("译文修改记录");
  expect((summary.closest("details") as HTMLDetailsElement).open).toBe(false);
  expect(fetch.mock.calls.some(([path]) => path === "/api/translations/peer-translation/history")).toBe(false);
  expect(screen.queryByRole("textbox", { name: "添加条目备注" })).toBeNull();
  expect(screen.queryByRole("button", { name: "恢复" })).toBeNull();

  fireEvent.click(summary);
  const restore = await screen.findByRole("button", { name: "恢复" }) as HTMLButtonElement;
  expect((summary.closest("details") as HTMLDetailsElement).open).toBe(true);
  expect(fetch.mock.calls.filter(([path]) => path === "/api/translations/peer-translation/history")).toHaveLength(1);
  const historyRows = within(screen.getByRole("list", { name: "译文修改记录" })).getAllByRole("listitem");
  expect(historyRows).toHaveLength(2);
  expect(within(historyRows[0]).getByText("当前译文署名")).toBeTruthy();
  expect(within(historyRows[0]).getByText("当前")).toBeTruthy();
  expect(within(historyRows[0]).queryByRole("button", { name: "恢复" })).toBeNull();
  expect(within(historyRows[1]).getByText("过去署名")).toBeTruthy();
  expect(within(historyRows[1]).queryByText("当前")).toBeNull();
  expect(within(historyRows[1]).queryByText(/· v\d/)).toBeNull();
  expect(historyRows[1].querySelector("time")?.dateTime).toBe("2026-10-10T12:00:00Z");
  fireEvent.click(screen.getByText("原文修改记录"));
  const sourceRows = within(screen.getByRole("list", { name: "原文修改记录" })).getAllByRole("listitem");
  expect(within(sourceRows[0]).getByText("原文当前署名")).toBeTruthy();
  expect(within(sourceRows[0]).getByText("当前")).toBeTruthy();
  expect(within(sourceRows[1]).getByText("原文过去署名")).toBeTruthy();
  expect(within(sourceRows[1]).queryByText("当前")).toBeNull();
  expect(restore.disabled).toBe(false);
  fireEvent.click(restore);
  await waitFor(() => expect(input.value).toBe(restored.content));
  expect(client.getQueryData<Translation[]>(["translations", "source", "target"])).toEqual([restored]);
  const writes = fetch.mock.calls.filter(([, options]) => options?.method === "POST");
  expect(writes).toHaveLength(1);
  expect(writes[0][0]).toBe("/api/translations/peer-translation/restore");
  expect(JSON.parse(writes[0][1]!.body as string)).toEqual({ history_id: "revision" });
  expect(screen.getAllByRole("textbox", { name: "译文 · 第 1 条" })).toHaveLength(1);
  expect(useWorkspace.getState().drafts[draftKey("source", "target", "member")]).toBeUndefined();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
});

it("does not publish an old account's late history restore into the new account's translation cache",async()=>{
 const {fetch,restored,current}=mockTranslationHistory();
 const reads=fetch.getMockImplementation()!;
 let finish!:(value:Response)=>void;
 fetch.mockImplementation((path,options)=>options?.method==="POST"?new Promise(resolve=>{finish=resolve;}):reads(path,options));
 const {client}=setupCard("translation",["translation.edit"],[current],true,{...source,version:3});
 fireEvent.click(screen.getByRole("button",{name:"第 1 条备注与原文记录"}));
 fireEvent.click(await screen.findByText("译文修改记录"));
 fireEvent.click(await screen.findByRole("button",{name:"恢复"}));
 await waitFor(()=>expect(finish).toBeDefined());
 const visible={...current,content:"新账号当前译文",version:9};
 act(()=>{
  useWorkspace.getState().setUser({id:"other",name:"新成员",email:"other@example.test",admin:false,disabled:false,is_placeholder:false});
  client.setQueryData(["translations","source","target"],[visible]);
 });
 await act(async()=>finish(new Response(JSON.stringify(restored))));
 expect(client.getQueryData(["translations","source","target"])).toEqual([visible]);
 expect(screen.queryByText("历史内容已恢复，并保留了这次修改记录。")).toBeNull();
});

it("keeps a second comment being typed while the first comment is saving",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(async(_path,options)=>options?.method==="POST"
  ?new Promise(resolve=>{finish=resolve;}):new Response("[]"));
 setupCard("translation",["comment.edit_own"]);
 fireEvent.click(screen.getByRole("button",{name:"第 1 条备注与原文记录"}));
 const input=await screen.findByRole("textbox",{name:"添加条目备注"}) as HTMLInputElement;
 fireEvent.change(input,{target:{value:"第一条备注"}});
 fireEvent.click(screen.getByRole("button",{name:"添加"}));
 await waitFor(()=>expect(finish).toBeDefined());
 fireEvent.change(input,{target:{value:"接着写的第二条备注"}});
 await act(async()=>finish(new Response(JSON.stringify({id:"comment"}))));
 expect(input.value).toBe("接着写的第二条备注");
});
it.each(["POST", "DELETE"] as const)("does not repopulate comment cache with a late %s refetch after unmounting and switching accounts", async method => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === method) return new Promise(resolve => { finish = resolve; });
    if (path === "/api/sources/source/comments") return new Response(JSON.stringify([
      { id: "note", source_id: source.id, target_id: null, user_id: "member", content: "旧账号备注", version: 1, created_at: "2026-10-10T00:00:00Z" },
    ]));
    return new Response("[]");
  });
  const view = setupCard("translation", ["comment.edit_own"]);
  fireEvent.click(screen.getByRole("button", { name: "第 1 条备注与原文记录" }));
  if (method === "POST") {
    fireEvent.change(await screen.findByRole("textbox", { name: "添加条目备注" }), { target: { value: "新备注" } });
    fireEvent.click(screen.getByRole("button", { name: "添加" }));
  } else fireEvent.click(await screen.findByRole("button", { name: "删除这条备注" }));
  await waitFor(() => expect(finish).toBeDefined());
  const reads = fetch.mock.calls.filter(([path]) => path === "/api/sources/source/comments").length;
  view.unmount();
  await act(async () => useWorkspace.getState().setUser({ id: "another", name: "另一位", email: "another@example.invalid", admin: false, disabled: false, is_placeholder: false }));
  await act(async () => finish(new Response(null, { status: 204 })));
  expect(fetch.mock.calls.filter(([path]) => path === "/api/sources/source/comments")).toHaveLength(reads);
});

it("prevents a history restore from overwriting an unsaved translation draft", async () => {
  const { fetch, current } = mockTranslationHistory();
  setupCard("translation", ["translation.edit"], [current]);
  fireEvent.click(screen.getByRole("button", { name: "第 1 条备注与原文记录" }));
  fireEvent.click(screen.getByText("译文修改记录"));
  const restore = await screen.findByRole("button", { name: "恢复" }) as HTMLButtonElement;
  expect(restore.disabled).toBe(false);
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "尚未保存的译文" } });
  expect(restore.disabled).toBe(true);
  fireEvent.click(restore);
  await act(async () => {});
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(0);
  expect(input.value).toBe("尚未保存的译文");
  expect(useWorkspace.getState().drafts[draftKey("source", "target", "member")]?.content).toBe("尚未保存的译文");
  fireEvent.change(input, { target: { value: peer.content } });
  expect(restore.disabled).toBe(false);
  expect(useWorkspace.getState().drafts[draftKey("source", "target", "member")]).toBeUndefined();
});

it("saves inline before completing proofreading and can clear proofreading through the selection API", async () => {
  let current = peer;
  const writes: { path: string; method: string; body: unknown }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "PATCH" || options?.method === "PUT" || options?.method === "DELETE") {
      const body = JSON.parse(options.body as string);
      writes.push({ path: String(path), method: options.method, body });
      current = !String(path).endsWith("/selection") ? { ...current, content: body.content, version: 2 } : { ...current, selected: options.method === "PUT", version: current.version + 1 };
      return new Response(JSON.stringify(current));
    }
    return new Response(JSON.stringify([current]));
  });
  setupCard("proofread", ["translation.edit", "translation.select"]);
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(input.value).toBe(peer.content);
  expect(screen.getAllByRole("textbox", { name: "译文 · 第 1 条" })).toHaveLength(1);
  const complete = screen.getByRole("checkbox", { name: "第 1 条校对完成" }) as HTMLButtonElement;
  expect(complete.getAttribute("aria-checked")).toBe("false");
  expect(complete.textContent).toContain("完成校对");
  fireEvent.change(input, { target: { value: "校对后的译文" } });
  expect(complete.disabled).toBe(true);
  fireEvent.click(complete);
  await act(async () => {});
  expect(writes).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(complete.disabled).toBe(false));
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  fireEvent.click(complete);
  await waitFor(() => expect(complete.getAttribute("aria-checked")).toBe("true"));
  expect(complete.textContent).toContain("已校对");
  expect(screen.queryByText("已选定")).toBeNull();
  fireEvent.click(complete);
  await waitFor(() => expect(complete.getAttribute("aria-checked")).toBe("false"));
  expect(complete.textContent).toContain("完成校对");
  expect(writes).toEqual([
    { path: "/api/sources/source/translation", method: "PUT", body: { target_id: "target", content: "校对后的译文" } },
    { path: "/api/translations/peer-translation/selection", method: "PUT", body: { expected_version: 2 } },
    { path: "/api/translations/peer-translation/selection", method: "DELETE", body: { expected_version: 3 } },
  ]);
});

it("lets a selection-only reviewer inspect and select a translation without editing it", () => {
  setupCard("proofread", ["translation.select"]);
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  const complete = screen.getByRole("checkbox", { name: "第 1 条校对完成" }) as HTMLButtonElement;
  expect(complete.disabled).toBe(false);
  expect(complete.getAttribute("aria-checked")).toBe("false");
});

it("retains original and translation drafts across both stages and reopening the inline original editor", () => {
  const view = setupCard("translation", ["source.edit", "translation.edit", "translation.select"], [peer]);
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  fireEvent.change(screen.getByRole("textbox", { name: "原文 · 第 1 条" }), { target: { value: "修正した原文草稿" } });
  fireEvent.change(screen.getByRole("textbox", { name: "译文 · 第 1 条" }), { target: { value: "未保存的翻译" } });
  expect(screen.queryByRole("dialog")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  expect(screen.queryByRole("textbox", { name: "原文 · 第 1 条" })).toBeNull();
  view.stage("proofread");
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("未保存的翻译");
  expect(screen.getAllByRole("textbox", { name: "译文 · 第 1 条" })).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "第 1 条其他译文" })).toBeNull();
  expect(screen.queryByRole("checkbox", { name: "第 1 条校对完成" })).toBeNull();
  view.stage("translation");
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  expect((screen.getByRole("textbox", { name: "原文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("修正した原文草稿");
  expect(screen.getByRole("spinbutton", { name: "条目顺序 · 第 1 条" })).toBeTruthy();
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("未保存的翻译");
});

it("keeps proofreading actions unavailable for historical originals", () => {
  setupCard("proofread", ["translation.edit", "translation.select", "source.edit"], [peer], false);
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.queryByRole("checkbox", { name: "第 1 条校对完成" })).toBeNull();
  expect(screen.queryByRole("button", { name: "编辑第 1 条原文" })).toBeNull();
  expect(screen.queryByRole("button", { name: "删除第 1 条" })).toBeNull();
});

it.each(["inside", "outside", null] as const)("keeps clean required entries editable without position labels, badges or inactive save controls for %s", position => {
  const original = { ...source, content: "日本語の台詞", position_type: position };
  setupCard("translation", ["source.edit", "translation.edit", "translation.select"], [{ ...peer, selected: true }], true, original);
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(input.value).toBe(peer.content);
  expect(input.disabled).toBe(false);
  expect(screen.getByText(original.content)).toBeTruthy();
  expect(screen.queryByText(/^(框内|框外|原文|已选定|已保存|待填写)$/)).toBeNull();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.queryByRole("checkbox", { name: "第 1 条校对完成" })).toBeNull();
  expect(screen.queryByRole("button", { name: "第 1 条译文修改记录" })).toBeNull();
  expect(screen.getByRole("button", { name: "编辑第 1 条原文" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "删除第 1 条" })).toBeTruthy();
  fireEvent.change(input, { target: { value: "临时修改" } });
  expect(screen.getByRole("button", { name: "保存" })).toBeTruthy();
  fireEvent.change(input, { target: { value: peer.content } });
  expect(input.value).toBe(peer.content);
  expect(screen.getByText(original.content)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
});
