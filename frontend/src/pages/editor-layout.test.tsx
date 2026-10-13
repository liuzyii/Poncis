import { StrictMode, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { draftKey, sourceDraftKey, useWorkspace, type AutomationDraft } from "../lib/store";
import { maxContentCharacters } from "../lib/text";
import { capturePageSave, savePageSnapshot, type PageSaveSnapshot } from "../lib/page-drafts";
import type { FileDetail, FileVersion, Progress, ProjectDetail, ProjectFile, Source, Translation, Task, AnalysisTask, ModelResult, Term } from "../lib/types";
import { EditorPage } from "./editor";

const state = vi.hoisted(() => ({
  fileId: "302",
  status: "active",
  permissions: ["file.edit", "source.edit", "translation.edit", "translation.select"],
  navigate: vi.fn(),
  termsPanel: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "201", fileId: state.fileId }),
  useNavigate: () => state.navigate,
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));
vi.mock("../lib/queries", () => ({
  useProject: () => ({ data: { ...project, project: { ...project.project, status: state.status }, permissions: state.permissions }, isPending: false }),
  useFiles: () => ({ data: pages }),
  useCollaboration: () => true,
}));
vi.mock("../components/tasks", async () => {
  const actual = await vi.importActual<typeof import("../components/tasks")>("../components/tasks");
  return { PrefillButton: actual.PrefillButton, TasksPanel: () => null };
});
vi.mock("../components/term-tables", () => ({ TermsPanel: (props: { sources?: Source[] }) => {
  state.termsPanel(props);
  return null;
} }));

const project: ProjectDetail = {
  project: {
    id: "201", team_id: "101", project_set_id: "202", name: "第一话", description: "",
    source_language: "ja", tags: [], status: "active",
    created_at: "2026-10-10T00:00:00Z", version: 1,
  },
  targets: [{ id: "203", project_id: "201", language_code: "zh-TW", description: "", version: 1 }],
  permissions: [],
};
function page(id: string, order: number, changes: Partial<ProjectFile> = {}): ProjectFile {
  return {
    id, project_id: "201", parent_id: null, name: `page-${order}.jpg`, display_name: `page-${order}`, kind: "image",
    order_key: order, active_version_id: "402", archived: false, version: 1, ...changes,
  };
}
const pages = [
  page("303", 3), page("301", 1), page("302", 2),
  page("304", 4, { archived: true }), page("305", 5, { kind: "attachment" }),
  page("306", 6, { parent_id: "folder" }),
];
const currentVersion: FileVersion = {
  id: "402", file_id: "302", version_no: 2, previous_version_id: "401",
  asset_id: "602", source_set_version: 1, no_text: false, created_at: "2026-10-10T00:00:00Z",
};
const historicalVersion: FileVersion = {
  ...currentVersion, id: "401", version_no: 1, previous_version_id: null, asset_id: "601",
};
const currentSource: Source = {
  id: "502", file_version_id: "402", order_key: 1, content: "当前原文",
  x: 0.3, y: 0.4, position_type: "inside",
  requirement: "required", archived: false, text_version: 1, version: 1,
};
const historicalSource: Source = { ...currentSource, id: "501", file_version_id: "401", content: "历史原文" };
const scrollIntoView = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
beforeAll(() => Object.defineProperty(Element.prototype, "scrollIntoView", { configurable: true, value: vi.fn() }));
afterAll(() => {
  if (scrollIntoView) Object.defineProperty(Element.prototype, "scrollIntoView", scrollIntoView);
  else delete (Element.prototype as Partial<Element>).scrollIntoView;
});
function translation(source: Source): Translation {
  return {
    id: `7${source.id}`, source_id: source.id, target_id: "203", contributor_id: "801",
    content: source === historicalSource ? "历史译文" : "当前译文", selected: false,
    source_text_version: 1, version: 1, updated_at: null,
  };
}

beforeEach(() => {
  sessionStorage.clear();
  state.fileId = "302";
  state.status = "active";
  state.permissions = ["file.edit", "source.edit", "translation.edit", "translation.select"];
  state.navigate.mockReset();
  state.termsPanel.mockReset();
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "801", name: "译者", email: "translator@example.invalid", admin: false,
    disabled: false, is_placeholder: false,
  });
  useWorkspace.getState().setActiveTeam("101");
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
  vi.stubGlobal("matchMedia", vi.fn(() => ({ matches: true })));
  vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("Unexpected network request in layout test"));
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function mount(multipleVersions = false, kind: "image" | "text" | "attachment" = "image", originals: Source[] = [currentSource], options: { progress?: Progress; historicalSources?: Source[]; strict?: boolean } = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
  const detail: FileDetail = {
    file: { ...pages.find(file => file.id === state.fileId)!, kind },
    versions: multipleVersions ? [currentVersion, historicalVersion] : [currentVersion],
    sources: originals,
  };
  client.setQueryData(["project", "201"], { ...project, project: { ...project.project, status: state.status }, permissions: state.permissions });
  client.setQueryData(["file", state.fileId], detail);
  client.setQueryData(["version", historicalVersion.id], { version: historicalVersion, sources: options.historicalSources ?? [historicalSource] });
  client.setQueryData(["progress", "201", "203", state.fileId], options.progress ?? { required_count: 1, translated_count: 1, selected_count: 0 });
  for (const version of [currentVersion, historicalVersion]) {
    client.setQueryData(["asset-url", version.asset_id], { url: `https://example.invalid/${version.id}.jpg`, expires_at: new Date(Date.now() + 120_000).toISOString() });
  }
  for (const source of [...originals, historicalSource]) {
    client.setQueryData(["translations", source.id, "203"], [translation(source)]);
  }
  const content = <QueryClientProvider client={client}><NoticeProvider><EditorPage /></NoticeProvider></QueryClientProvider>;
  return { ...render(options.strict ? <StrictMode>{content}</StrictMode> : content), client, detail };
}

function mockPageRequests(initial: FileDetail) {
  let detail = initial;
  const records = new Map(initial.sources.map(source => [source.id, translation(source)]));
  const writes: { path: string; method: string; body: Record<string, unknown> }[] = [];
  const fetch = vi.mocked(globalThis.fetch).mockImplementation(async (input, options) => {
    const path = String(input), method = options?.method || "GET";
    const original = detail.sources.find(source => path.startsWith(`/api/sources/${source.id}/`) || path === `/api/sources/${source.id}`);
    if (method !== "GET") {
      const body = JSON.parse(options!.body as string) as Record<string, unknown>;
      writes.push({ path, method, body });
      if (method === "PATCH" && original && path === `/api/sources/${original.id}`) {
        if (body.expected_version !== original.version)
          return new Response(JSON.stringify({ error: { code: "conflict", message: "原文版本已变化" } }), { status: 409 });
        const { expected_version: _expected, ...changes } = body;
        const updated = { ...original, ...changes, version: original.version + 1,
          text_version: original.text_version + Number(body.content !== original.content) } as Source;
        if (typeof body.order_key === "number") {
          const ordered = detail.sources.filter(source => source.id !== updated.id).sort((a, b) => a.order_key - b.order_key);
          ordered.splice(Math.min(ordered.length, body.order_key - 1), 0, updated);
          detail = { ...detail, sources: ordered.map((source, index) => ({
            ...source, order_key: index + 1,
            version: source.version + Number(source.id !== updated.id && source.order_key !== index + 1),
          })) };
        } else detail = { ...detail, sources: detail.sources.map(source => source.id === updated.id ? updated : source) };
        return new Response(JSON.stringify(updated));
      }
      if (method === "PUT" && original && path === `/api/sources/${original.id}/translation`) {
        const previous = records.get(original.id)!;
        const updated = { ...previous, content: String(body.content), version: previous.version + 1,
          source_text_version: original.text_version };
        records.set(original.id, updated);
        return new Response(JSON.stringify(updated));
      }
      throw new Error(`Unexpected write ${method} ${path}`);
    }
    if (path === `/api/files/${detail.file.id}`) return new Response(JSON.stringify(detail));
    if (path.startsWith("/api/projects/201/progress?")) return new Response(JSON.stringify({
      required_count: detail.sources.length, translated_count: records.size, selected_count: 0,
    }));
    if (original && path === `/api/sources/${original.id}/translations?target_id=203`)
      return new Response(JSON.stringify([records.get(original.id)]));
    throw new Error(`Unexpected read ${path}`);
  });
  return { fetch, writes };
}

function pageSave() { return screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement; }

function pageDraft(source: Source, content: string, original = false) {
  useWorkspace.getState().setDraft(original ? sourceDraftKey(source.id, "801") : draftKey(source.id, "203", "801"), {
    content, baseVersion: source.version,
  });
}

it.each(["original", "translation"])("validates every %s character count before a whole-page save writes anything", async kind => {
  pageDraft(currentSource, kind === "original" ? "𠮷".repeat(maxContentCharacters + 1) : "有效原文", true);
  pageDraft(currentSource, kind === "translation" ? "中".repeat(maxContentCharacters + 1) : "有效译文");
  const view = mount(), io = mockPageRequests(view.detail);
  fireEvent.click(pageSave());
  await waitFor(() => expect(screen.getAllByText(/当前有 1,001 个/)).toHaveLength(kind === "original" ? 1 : 2));
  expect(screen.getAllByText(/当前有 1,001 个/)[0].textContent).toContain(kind === "original" ? "原文" : "译文");
  expect(io.writes).toEqual([]);
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(2);
});

it("saves current-page source and translation drafts, including an unmounted fifty-first entry, and leaves other scopes intact", async () => {
  const originals = Array.from({ length: 51 }, (_, index) => ({ ...currentSource, id: `source-${index + 1}`, order_key: index + 1 }));
  const outsideKeys = [draftKey("other-page", "203", "801"), sourceDraftKey("other-page", "801"),
    draftKey(originals[0].id, "203", "other-account"), sourceDraftKey(originals[0].id, "other-account"),
    draftKey(originals[0].id, "other-target", "801")];
  for (const key of outsideKeys) useWorkspace.getState().setDraft(key, { content: "其他范围草稿", baseVersion: 1 });
  pageDraft(originals[0], "修正后的原文", true);
  pageDraft(originals[0], "第一条译文");
  pageDraft(originals[50], "未挂载的第五十一条译文");
  const view = mount(false, "image", originals), io = mockPageRequests(view.detail);
  expect(screen.queryByRole("textbox", { name: "译文 · 第 51 条" })).toBeNull();
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
  fireEvent.click(pageSave());
  await waitFor(() => expect(pageSave().disabled).toBe(true));
  await waitFor(() => expect(pageSave().classList.contains("page-save-pending")).toBe(false));
  expect(io.writes.map(write => [write.method, write.path])).toEqual([
    ["PATCH", "/api/sources/source-1"], ["PUT", "/api/sources/source-1/translation"], ["PUT", "/api/sources/source-51/translation"],
  ]);
  expect(io.writes[1].body).toEqual({ target_id: "203", content: "第一条译文" });
  expect(view.client.getQueryData<Translation[]>(["translations", originals[0].id, "203"])?.[0].source_text_version).toBe(2);
  expect(useWorkspace.getState().drafts).toEqual(Object.fromEntries(outsideKeys.map(key => [key, { content: "其他范围草稿", baseVersion: 1 }])));
});

it("keeps failed page edits highlighted and available for retry", async () => {
  pageDraft(currentSource, "待提交译文");
  const view = mount(), io = mockPageRequests(view.detail), process = io.fetch.getMockImplementation()!;
  io.fetch.mockImplementation((path, options) => options?.method === "PUT"
    ? Promise.reject(new Error("网络暂时不可用")) : process(path, options));
  fireEvent.click(pageSave());
  await screen.findByText("网络暂时不可用");
  await waitFor(() => expect(pageSave().disabled).toBe(false));
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
  expect(useWorkspace.getState().drafts[draftKey(currentSource.id, "203", "801")]?.content).toBe("待提交译文");
});

it("saves a peer text draft after a position move revises that peer, using the acknowledged new revision", async () => {
  const originals = [currentSource, { ...currentSource, id: "second-original", order_key: 2 },
    { ...currentSource, id: "third-original", order_key: 3 }];
  useWorkspace.getState().setDraft(sourceDraftKey(currentSource.id, "801"), {
    content: currentSource.content, baseVersion: 1, sourceOrderInput: "3",
  });
  pageDraft(originals[1], "第二条人工修正", true);
  const view = mount(false, "image", originals), io = mockPageRequests(view.detail);
  fireEvent.click(pageSave());
  await waitFor(() => expect(pageSave().classList.contains("page-save-pending")).toBe(false));
  expect(io.writes.map(write => [write.path, write.body.expected_version])).toEqual([
    ["/api/sources/502", 1], ["/api/sources/second-original", 2],
  ]);
  expect(view.client.getQueryData<FileDetail>(["file", "302"])?.sources.map(source => source.id)).toEqual([
    "second-original", "third-original", "502",
  ]);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(screen.queryByText("原文版本已变化")).toBeNull();
  expect(pageSave().disabled).toBe(true);
});

it("preserves typing back the former stored text while a page save is in flight", async () => {
  pageDraft(currentSource, "正在提交的译文");
  const view = mount(), io = mockPageRequests(view.detail), process = io.fetch.getMockImplementation()!;
  let finish!: () => void;
  const gate = new Promise<void>(resolve => { finish = resolve; });
  io.fetch.mockImplementation(async (path, options) => {
    if (options?.method === "PUT") await gate;
    return process(path, options);
  });
  fireEvent.click(pageSave());
  await waitFor(() => expect(io.fetch.mock.calls.some(([, options]) => options?.method === "PUT")).toBe(true));
  fireEvent.change(screen.getByRole("textbox", { name: "译文 · 第 1 条" }), { target: { value: "当前译文" } });
  await act(async () => finish());
  await waitFor(() => expect(pageSave().disabled).toBe(false));
  expect(useWorkspace.getState().drafts[draftKey(currentSource.id, "203", "801")]).toEqual({ content: "当前译文", baseVersion: 2 });
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
});

it.each(["save-project-pages", "save-page"])("retains a rollback to stored text while the page belongs to a pending %s snapshot", async kind => {
  pageDraft(currentSource, "点击保存的译文");
  const view = mount(), io = mockPageRequests(view.detail);
  const snapshot = capturePageSave(view.client, { userId: "801", teamId: "101", projectId: "201", fileId: "302", versionId: "402", targetId: "203", sourceIds: [currentSource.id] });
  let finish!: () => void;
  const gate = new Promise<void>(resolve => { finish = resolve; });
  const queued = view.client.getMutationCache().build(view.client, {
    mutationKey: [kind, "201", "801"],
    mutationFn: async (sent: PageSaveSnapshot | { pages: PageSaveSnapshot[] }) => {
      await gate;
      return savePageSnapshot(view.client, "pages" in sent ? sent.pages[0] : sent);
    },
  });
  let saving!: Promise<unknown>;
  act(() => { saving = queued.execute(kind === "save-project-pages" ? { pages: [snapshot] } : snapshot); });
  await waitFor(() => expect(pageSave().disabled).toBe(true));
  expect((screen.getByRole("button", { name: "清空本页条目" }) as HTMLButtonElement).disabled).toBe(true);
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(input.disabled).toBe(false);
  fireEvent.change(input, { target: { value: "当前译文" } });
  expect(useWorkspace.getState().drafts[draftKey(currentSource.id, "203", "801")]?.content).toBe("当前译文");
  expect(io.writes).toEqual([]);
  await act(async () => { finish(); await saving; });
  await waitFor(() => expect(pageSave().disabled).toBe(false));
  expect(io.writes[0].body.content).toBe("点击保存的译文");
  expect(useWorkspace.getState().drafts[draftKey(currentSource.id, "203", "801")]).toEqual({ content: "当前译文", baseVersion: 2 });
  expect(input.value).toBe("当前译文");
});

it("keeps original edits made during page save even when the original editor is opened after submitting", async () => {
  pageDraft(currentSource, "正在提交的原文", true);
  const view = mount(), io = mockPageRequests(view.detail), process = io.fetch.getMockImplementation()!;
  let finish!: () => void;
  const gate = new Promise<void>(resolve => { finish = resolve; });
  io.fetch.mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") await gate;
    return process(path, options);
  });
  fireEvent.click(pageSave());
  await waitFor(() => expect(io.fetch.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(true));
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  fireEvent.change(screen.getByRole("textbox", { name: "原文 · 第 1 条" }), { target: { value: "当前原文" } });
  await act(async () => finish());
  await waitFor(() => expect(pageSave().disabled).toBe(false));
  expect(useWorkspace.getState().drafts[sourceDraftKey(currentSource.id, "801")]).toEqual({
    content: "当前原文", baseVersion: 2, sourceChanges: {},
  });
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
  expect((screen.getByRole("textbox", { name: "原文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("当前原文");
});

it("shows the same unsaved original on the manuscript marker and editing card", () => {
  pageDraft(currentSource, "前端正在修改的原文", true);
  mount();
  expect(screen.getByRole("button", { name: "定位第 1 条原文" }).title).toBe("前端正在修改的原文");
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  const control = screen.getByRole("textbox", { name: "原文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(control.value).toBe("前端正在修改的原文");
  fireEvent.change(control, { target: { value: "继续输入的原文" } });
  expect(screen.getByRole("button", { name: "定位第 1 条原文" }).title).toBe("继续输入的原文");
  expect(useWorkspace.getState().drafts[sourceDraftKey(currentSource.id, "801")]?.content).toBe("继续输入的原文");
  expect(vi.mocked(fetch).mock.calls.filter(([, options]) => options?.method && options.method !== "GET")).toEqual([]);
});

it("stages ordinary marker moves until Save and retains another drag made during that save", async () => {
  class TestPointerEvent extends MouseEvent {
    pointerId: number;
    constructor(type: string, init: PointerEventInit = {}) { super(type, init); this.pointerId = init.pointerId ?? 1; }
  }
  vi.stubGlobal("PointerEvent", TestPointerEvent);
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ x: 0, y: 0, left: 0, top: 0, right: 400, bottom: 800, width: 400, height: 800, toJSON: () => ({}) });
  const view = mount(), io = mockPageRequests(view.detail), ordinary = io.fetch.getMockImplementation()!;
  let finish!: () => void;
  const gate = new Promise<void>(resolve => { finish = resolve; });
  io.fetch.mockImplementation(async (path, options) => { if (options?.method === "PATCH") await gate; return ordinary(path, options); });
  const marker = screen.getByRole("button", { name: "定位第 1 条原文" });
  marker.setPointerCapture = vi.fn();
  const drag = () => {
    fireEvent.pointerDown(marker, { clientX: 100, clientY: 200, button: 0, pointerId: 1 });
    fireEvent.pointerUp(marker, { clientX: 140, clientY: 240, pointerId: 1 });
  };
  drag();
  expect(io.writes).toEqual([]);
  expect(marker.style.left).toBe("40%");
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
  fireEvent.click(pageSave());
  await waitFor(() => expect(io.fetch.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(true));
  drag();
  expect(marker.style.left).toBe("50%");
  await act(async () => finish());
  await waitFor(() => expect(pageSave().disabled).toBe(false));
  expect(io.writes).toHaveLength(1);
  expect(io.writes[0].body).toMatchObject({ expected_version: 1, x: 0.4, y: 0.45 });
  expect(useWorkspace.getState().drafts[sourceDraftKey(currentSource.id, "801")]).toMatchObject({ baseVersion: 2, sourceChanges: { x: 0.5, y: 0.5 } });
  expect(marker.style.left).toBe("50%");
});

it.each(["page", "account"])("finishes the captured page after navigation but stops after an account switch (%s)", async scope => {
  pageDraft(currentSource, "原文修改", true);
  pageDraft(currentSource, "不应继续提交的译文");
  const second = { ...currentSource, id: "another-original", order_key: 2 };
  pageDraft(second, "不应继续提交的原文", true);
  const view = mount(false, "image", [currentSource, second]), io = mockPageRequests(view.detail), process = io.fetch.getMockImplementation()!;
  let finish!: () => void;
  const gate = new Promise<void>(resolve => { finish = resolve; });
  io.fetch.mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") await gate;
    return process(path, options);
  });
  fireEvent.click(pageSave());
  await waitFor(() => expect(io.fetch.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(true));
  if (scope === "account") act(() => useWorkspace.getState().setUser({ id: "other", name: "新账号", email: "other@example.invalid", admin: false, disabled: false, is_placeholder: false }));
  else {
    state.fileId = "301";
    const neighbor = { ...view.detail, file: { ...pages.find(page => page.id === "301")! }, sources: [] };
    view.client.setQueryData(["file", "301"], neighbor);
    view.client.setQueryData(["progress", "201", "203", "301"], { required_count: 0, translated_count: 0, selected_count: 0 });
    view.rerender(<QueryClientProvider client={view.client}><NoticeProvider><EditorPage /></NoticeProvider></QueryClientProvider>);
  }
  await act(async () => finish());
  const count = scope === "page" ? 3 : 1;
  expect(io.fetch.mock.calls.filter(([, options]) => options?.method && options.method !== "GET")).toHaveLength(count);
  expect(io.writes).toHaveLength(count);
  expect(io.writes[0].path).toBe("/api/sources/502");
  if (scope === "page") expect(useWorkspace.getState().drafts).toEqual({});
  expect(screen.queryByText("本次修改已保存。")).toBeNull();
});

it("does not send any part of a page save when a pending order is invalid", async () => {
  pageDraft(currentSource, "译文草稿");
  useWorkspace.getState().setDraft(sourceDraftKey(currentSource.id, "801"), {
    content: "原文草稿", baseVersion: 1, sourceOrderInput: "",
  });
  const view = mount(), io = mockPageRequests(view.detail);
  fireEvent.click(pageSave());
  await screen.findByText("条目顺序需为正整数，请先修正。");
  expect(io.writes).toEqual([]);
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(2);
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
});
it("keeps archived originals and translations readable without write or paid automation controls", async () => {
  state.status = "archived";
  state.permissions.push("translation.prefill");
  mount(true);
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("当前译文");
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).disabled).toBe(true);
  for (const name of ["增加条目", "保存修改", "更新原稿", "编辑第 1 条原文", "删除第 1 条", "自动翻译", "标记并提取原文"])
    expect(screen.queryByRole("button", { name })).toBeNull();
  expect((screen.getByRole("button", { name: "文本检查" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole("button", { name: "放大原稿" })).toBeTruthy();
  expect(screen.queryByLabelText("上传新原稿版本")).toBeNull();
  const user = userEvent.setup();
  screen.getByRole("combobox", { name: "查看原稿版本" }).focus();
  await user.keyboard("{Enter}{End}{Enter}");
  await screen.findByText("正在查看历史原稿，内容只读。");
  expect(screen.queryByRole("button", { name: "设为当前原稿" })).toBeNull();
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});
it("does not apply a late original activation or refetch its page after the account changes", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  mount(true);
  const user = userEvent.setup();
  screen.getByRole("combobox", { name: "查看原稿版本" }).focus();
  await user.keyboard("{Enter}{End}{Enter}");
  fireEvent.click(await screen.findByRole("button", { name: "设为当前原稿" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect(fetch.mock.calls[0][0]).toBe("/api/files/302/active-version");
  await act(async () => useWorkspace.getState().setUser({ id: "another", name: "另一位", email: "another@example.invalid", admin: false, disabled: false, is_placeholder: false }));
  await act(async () => finish(new Response(null, { status: 204 })));
  expect(screen.getByText("正在查看历史原稿，内容只读。")).toBeTruthy();
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("历史译文");
  expect(screen.queryByText("已切换当前原稿。")).toBeNull();
  expect(fetch).toHaveBeenCalledOnce();
});
it("keeps original replacement outside the translation workbench, including in StrictMode",()=>{
 mount(false, "image", [currentSource], { strict: true });
 expect(screen.queryByLabelText("上传新原稿版本")).toBeNull();
 expect(screen.queryByRole("button",{name:"更新原稿"})).toBeNull();
 expect((screen.getByRole("button",{name:"保存修改"}) as HTMLButtonElement).disabled).toBe(true);
 expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});
it("downloads an attachment through a temporary connected link without an asynchronous popup",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({url:"https://example.invalid/attachment"})));
 let anchor!:HTMLAnchorElement;
 vi.spyOn(HTMLAnchorElement.prototype,"click").mockImplementation(function(this:HTMLAnchorElement){
  anchor=this;expect(this.isConnected).toBe(true);expect(this.target).toBe("");
 });
 mount(false,"attachment");
 fireEvent.click(screen.getByRole("button",{name:"下载附件"}));
 await waitFor(()=>expect(anchor).toBeDefined());
 expect(anchor.isConnected).toBe(false);
});

it("keeps other page, version, target and account drafts outside the current page's save status without deleting them", () => {
  const archived = { ...currentSource, id: "503", archived: true }, keys = [
    draftKey("neighbor-page-source", "203", "801"), sourceDraftKey("neighbor-page-source", "801"),
    draftKey("other-project-source", "203", "801"), sourceDraftKey("other-project-source", "801"),
    draftKey(currentSource.id, "203", "other-user"), sourceDraftKey(currentSource.id, "other-user"),
    draftKey(currentSource.id, "other-target", "801"),
    draftKey(historicalSource.id, "203", "801"), sourceDraftKey(historicalSource.id, "801"),
    draftKey(archived.id, "203", "801"), sourceDraftKey(archived.id, "801"),
  ];
  for (const key of keys) useWorkspace.getState().setDraft(key, { content: "保留其他范围的草稿", baseVersion: 1 });
  const drafts = useWorkspace.getState().drafts, view = mount(false, "image", [currentSource, archived]);
  expect(view.container.querySelector(".translation-save-status")).toBeNull();
  const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  expect(save.classList.contains("page-save-pending")).toBe(false);
  fireEvent.click(save);
  expect(useWorkspace.getState().drafts).toEqual(drafts);
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});

it("highlights page save for current original and translation drafts, including a closed original editor", () => {
  const originalKey = sourceDraftKey(currentSource.id, "801"), targetKey = draftKey(currentSource.id, "203", "801"),
    neighborKey = draftKey("neighbor-page-source", "203", "801");
  useWorkspace.getState().setDraft(neighborKey, { content: "其他页草稿", baseVersion: 1 });
  const view = mount(), save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
  expect(view.container.querySelector(".translation-save-status")).toBeNull();
  fireEvent.change(screen.getByRole("textbox", { name: "译文 · 第 1 条" }), { target: { value: "本页译文草稿" } });
  expect(save.classList.contains("page-save-pending")).toBe(true);
  expect(save.disabled).toBe(false);
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  fireEvent.change(screen.getByRole("textbox", { name: "原文 · 第 1 条" }), { target: { value: "本页原文草稿" } });
  expect(save.classList.contains("page-save-pending")).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  expect(screen.queryByRole("textbox", { name: "原文 · 第 1 条" })).toBeNull();
  expect(save.classList.contains("page-save-pending")).toBe(true);
  act(() => useWorkspace.getState().clearDraft(originalKey));
  expect(save.classList.contains("page-save-pending")).toBe(true);
  act(() => useWorkspace.getState().clearDraft(targetKey));
  expect(save.classList.contains("page-save-pending")).toBe(false);
  expect(save.disabled).toBe(true);
  expect(useWorkspace.getState().drafts).toEqual({ [neighborKey]: { content: "其他页草稿", baseVersion: 1 } });
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});

it("distinguishes an analyzed empty image from an unrecognized page and keeps recognition and manual entry available", () => {
  state.permissions.push("translation.prefill");
  mount(false, "image", [], { progress: { required_count: 0, translated_count: 0, selected_count: 0, pending_recognition_count: 0 } });
  expect(screen.getByText("本页未发现可读文字")).toBeTruthy();
  expect(screen.getByText("如有遗漏，可重新识别或手动添加。")).toBeTruthy();
  expect(screen.queryByText("暂无条目")).toBeNull();
  expect((screen.getByRole("button", { name: "标记并提取原文" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.getByRole("button", { name: "增加条目" })).toBeTruthy();
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});

it("groups all five current-page automation actions in the requested order and translates without image discovery", async () => {
  state.permissions.push("translation.prefill");
  mount();
  const automation = screen.getByRole("complementary", { name: "自动化操作" });
  expect(within(automation).getByRole("heading", { name: "图像", level: 3 })).toBeTruthy();
  expect(within(automation).getByRole("heading", { name: "文本", level: 3 })).toBeTruthy();
  expect(within(automation).getAllByRole("button").map(button => button.textContent)).toEqual([
    "自动标记", "原文提取", "标记并提取原文", "文本检查", "自动翻译",
  ]);
  const fetch = vi.mocked(globalThis.fetch).mockResolvedValue(new Response(JSON.stringify({ task_ids: [] })));
  fireEvent.click(within(automation).getByRole("button", { name: "自动翻译" }));
  await screen.findByText("当前页没有缺少的译文。");
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch.mock.calls[0][0]).toBe("/api/files/302/prefill");
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ target_id: "203", existing_sources_only: true });
  expect(useWorkspace.getState().drafts).toEqual({});
});

it.each([
  { kind: "image", originals: [], description: "no original entries" },
  { kind: "image", originals: [{ ...currentSource, content: "  " }], description: "blank originals" },
  { kind: "text", originals: [{ ...currentSource, requirement: "ignored" }], description: "ignored originals" },
] as const)("keeps automatic translation disabled with $description and explains original extraction first", ({ kind, originals }) => {
  state.permissions.push("translation.prefill");
  mount(false, kind, [...originals]);
  const translate = screen.getByRole("button", { name: "自动翻译" }) as HTMLButtonElement;
  expect(translate.disabled).toBe(true);
  fireEvent.focus(screen.getByRole("group", { name: "自动翻译说明" }));
  expect(screen.getByRole("tooltip", { name: /当前页还没有已保存的原文/ }).textContent).toContain("当前页还没有已保存的原文，请先提取或填写原文并保存。");
  fireEvent.click(translate);
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});

it.each([1, undefined])("keeps the ordinary empty state when recognition is pending or unknown (%s)", pending => {
  state.permissions.push("translation.prefill");
  mount(false, "image", [], { progress: { required_count: 0, translated_count: 0, selected_count: 0, pending_recognition_count: pending } });
  expect(screen.getByText("暂无条目")).toBeTruthy();
  expect(screen.queryByText("本页未发现可读文字")).toBeNull();
  expect((screen.getByRole("button", { name: "标记并提取原文" }) as HTMLButtonElement).disabled).toBe(false);
});

it("does not label an empty historical original as analyzed from the current page's recognition result", async () => {
  state.permissions.push("translation.prefill");
  mount(true, "image", [], { progress: { required_count: 0, translated_count: 0, selected_count: 0, pending_recognition_count: 0 }, historicalSources: [] });
  const user = userEvent.setup(), selector = screen.getByRole("combobox", { name: "查看原稿版本" });
  selector.focus();await user.keyboard("{Enter}{End}{Enter}");
  expect(await screen.findByText("正在查看历史原稿，内容只读。")).toBeTruthy();
  expect(screen.getByText("暂无条目")).toBeTruthy();
  expect(screen.queryByText("本页未发现可读文字")).toBeNull();
  expect(screen.queryByRole("button", { name: "标记并提取原文" })).toBeNull();
});

it.each([
  { orders: [], expected: "1" },
  { orders: [0, 0, 0, 0, 0, 0, 0], expected: "8" },
  { orders: [1, 2, 3, 4, 5, 6, 7], expected: "8" },
  { orders: [1, 20], expected: "3" },
])("defaults a new original to displayed position $expected after existing order keys $orders", ({ orders, expected }) => {
  const originals = orders.map((order, index) => ({ ...currentSource, id: `original-${index + 1}`, order_key: order }));
  mount(false, "image", originals);
  fireEvent.click(screen.getByRole("button", { name: "增加条目" }));
  const image = screen.getByRole("img", { name: "page-2 原稿" });
  vi.spyOn(image.parentElement!, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 800, 1200));
  fireEvent.click(image, { clientX: 400, clientY: 600 });
  const dialog = screen.getByRole("dialog", { name: "添加原文条目" });
  expect((within(dialog).getByRole("spinbutton", { name: "条目顺序" }) as HTMLInputElement).value).toBe(expected);
  expect((within(dialog).getByRole("button", { name: "保存条目" }) as HTMLButtonElement).disabled).toBe(false);
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});

it("keeps chapter navigation above and separates original toolbars from the scrollable manuscript", () => {
  const view = mount();
  const original = screen.getByRole("region", { name: "原稿" });
  expect(view.container.querySelector(".editor-header")).toBeNull();
  const header = original.querySelector("header")!;
  expect(header).not.toBeNull();
  expect(within(header).getByText(project.project.name)).toBeTruthy();
  expect(header.textContent).not.toContain("page-2.jpg");
  expect(within(original).getByRole("img", { name: "page-2 原稿" })).toBeTruthy();
  expect(screen.queryByRole("combobox", { name: "译文目标语言" })).toBeNull();
  expect(screen.queryByText("繁体中文")).toBeNull();
  expect(screen.queryByRole("combobox", { name: "查看原稿版本" })).toBeNull();
  expect(view.container.querySelector(".editor-toolbar")).toBeNull();
  const navigation = within(original).getByRole("navigation", { name: "原稿翻页" });
  expect(within(navigation).getByText((_, element) => element?.tagName === "SPAN" && element.textContent?.replace(/\s+/g, "") === "2/3")).toBeTruthy();
  const previous = within(original).getByRole("button", { name: "上一页" });
  const next = within(original).getByRole("button", { name: "下一页" });
  const tools = within(original).getByRole("toolbar", { name: "原稿编辑工具" });
  expect(header.contains(navigation)).toBe(true);
  expect(header.contains(tools)).toBe(false);
  const viewer = within(original).getByRole("toolbar", { name: "原稿查看工具" });
  expect(tools.parentElement?.classList.contains("canvas-edit-controls")).toBe(true);
  expect(viewer.parentElement?.classList.contains("canvas-view-controls")).toBe(true);
  const canvas = original.querySelector(".canvas-scroll")!;
  expect(canvas.contains(tools)).toBe(false);
  expect(canvas.contains(viewer)).toBe(false);
  expect(tools.closest(".canvas-tool-rail")).toBe(viewer.closest(".canvas-tool-rail"));
  for (const name of ["增加条目", "保存修改", "清空本页条目", "缩小原稿", "放大原稿", "适应画布"]) {
    const group = ["缩小原稿", "放大原稿", "适应画布"].includes(name) ? viewer : tools;
    const button = within(group).getByRole("button", { name });
    expect(header.contains(button)).toBe(false);
    expect(button.textContent?.trim()).toBe("");
    const tooltip = name === "缩小原稿" || name === "放大原稿" ? `${name} · 当前 100%` : name;
    expect(within(group).getByRole("tooltip", { name: tooltip })).toBeTruthy();
  }
  const agent = screen.getByRole("complementary", { name: "自动化操作" });
  expect(state.termsPanel).toHaveBeenLastCalledWith(expect.objectContaining({
    projectSetId: "202", fileId: "302", sources: [currentSource],
  }));
  expect(agent.querySelector(".pane-heading")).toBeNull();
  expect(within(agent).getByRole("heading", { name: "自动化", level: 2 })).toBeTruthy();
  expect((within(agent).getByRole("button", { name: "文本检查" }) as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(previous);
  expect(state.navigate).toHaveBeenLastCalledWith({ to: "/projects/$projectId/files/$fileId", params: { projectId: "201", fileId: "301" } });
  fireEvent.click(next);
  expect(state.navigate).toHaveBeenLastCalledWith({ to: "/projects/$projectId/files/$fileId", params: { projectId: "201", fileId: "303" } });
});

it.each([
  { id: "301", blocked: "上一页", enabled: "下一页" },
  { id: "303", blocked: "下一页", enabled: "上一页" },
])("disables $blocked at the page boundary without navigating", ({ id, blocked, enabled }) => {
  state.fileId = id;
  mount();
  const original = screen.getByRole("region", { name: "原稿" });
  const navigation = within(original).getByRole("navigation", { name: "原稿翻页" });
  const pageCount = id === "301" ? "1/3" : "3/3";
  expect(within(navigation).getByText((_, element) => element?.tagName === "SPAN" && element.textContent?.replace(/\s+/g, "") === pageCount)).toBeTruthy();
  const blockedButton = within(original).getByRole("button", { name: blocked }) as HTMLButtonElement;
  expect(blockedButton.disabled).toBe(true);
  expect((within(original).getByRole("button", { name: enabled }) as HTMLButtonElement).disabled).toBe(false);
  fireEvent.click(blockedButton);
  expect(state.navigate).not.toHaveBeenCalled();
});

it("shows navigation without write buttons for a reader", () => {
  state.permissions = [];
  mount();
  const original = screen.getByRole("region", { name: "原稿" });
  expect(within(original).getByRole("button", { name: "上一页" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "增加条目" })).toBeNull();
  expect(screen.queryByRole("button", { name: "更新原稿" })).toBeNull();
  expect(screen.queryByRole("button", { name: "保存修改" })).toBeNull();
  expect(screen.queryByRole("button", { name: "编辑第 1 条原文" })).toBeNull();
  expect(screen.queryByRole("button", { name: "删除第 1 条" })).toBeNull();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.queryByRole("button", { name: "文本检查" })).toBeNull();
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).disabled).toBe(true);
  expect(within(original).queryByRole("toolbar", { name: "原稿编辑工具" })).toBeNull();
  const tools = within(original).getByRole("toolbar", { name: "原稿查看工具" });
  expect(within(tools).getByRole("button", { name: "放大原稿" })).toBeTruthy();
});

it("renders and scrolls to a requested text-check line beyond the first fifty without scrolling passive editor focus", async () => {
  const originals = Array.from({ length: 60 }, (_, index) => ({ ...currentSource, id: `source-${index + 1}`, order_key: index + 1 }));
  const last = originals[59], record = translation(last);
  vi.mocked(globalThis.fetch).mockResolvedValue(new Response(JSON.stringify({
    file_id: "302", file_version_id: "402", target_id: "203", term_base_id: "701", term_base_version: 1,
    lines: [{ source_id: last.id, source_text_version: last.text_version, source: last.content,
      translation_id: record.id, translation_version: record.version, translation_source_text_version: record.source_text_version, target: record.content }],
    findings: [{ source_id: last.id, kind: "typo", before: "译", after: "譯", reason: "字形", replacement: "当前譯文" }],
    skipped: { missing: 0, blank: 0, stale: 0 }, filtered: 0, glossary_truncated: false,
  })));
  mount(false, "image", originals);
  const scroll = vi.mocked(Element.prototype.scrollIntoView);
  fireEvent.focus(screen.getByRole("textbox", { name: "译文 · 第 1 条" }));
  expect(scroll).not.toHaveBeenCalled();
  expect(screen.queryByRole("textbox", { name: "译文 · 第 60 条" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  const locate = await screen.findByRole("button", { name: "定位首处建议" });
  fireEvent.click(locate);
  await waitFor(() => expect(screen.getByRole("textbox", { name: "译文 · 第 60 条" })).toBeTruthy());
  await waitFor(() => expect(scroll).toHaveBeenCalledOnce());
  expect(scroll.mock.instances[0]).toBe(document.getElementById(`source-${last.id}`));
  expect(scroll).toHaveBeenCalledWith({ behavior: "smooth", block: "nearest" });
  fireEvent.click(locate);
  await waitFor(() => expect(scroll).toHaveBeenCalledTimes(2));
  fireEvent.focus(screen.getByRole("textbox", { name: "译文 · 第 60 条" }));
  fireEvent.change(screen.getByRole("textbox", { name: "译文 · 第 60 条" }), { target: { value: "继续人工修改" } });
  expect(scroll).toHaveBeenCalledTimes(2);
});

it.each([
  { permissions: ["source.edit"], canAdd: true, canSave: true },
  { permissions: ["translation.edit"], canAdd: false, canSave: true },
  { permissions: ["file.edit"], canAdd: false, canSave: false },
])("shows source and translation save controls only with their own write permissions ($permissions)", ({ permissions, canAdd, canSave }) => {
  state.permissions = permissions;
  mount();
  const tools = screen.queryByRole("toolbar", { name: "原稿编辑工具" });
  expect(!!tools?.querySelector('[aria-label="增加条目"]')).toBe(canAdd);
  expect(!!tools?.querySelector('[aria-label="保存修改"]')).toBe(canSave);
  expect(!!tools?.querySelector('[aria-label="清空本页条目"]')).toBe(canAdd);
  expect(screen.queryByRole("button", { name: "更新原稿" })).toBeNull();
});

it.each(["翻译", "校对"])("shows an inline highlight in %s and dismisses it without changing the draft", async stage => {
  const record = translation(currentSource);
  vi.mocked(globalThis.fetch).mockResolvedValue(new Response(JSON.stringify({
    file_id: "302", file_version_id: "402", target_id: "203", term_base_id: "701", term_base_version: 1,
    lines: [{ source_id: currentSource.id, source_text_version: 1, source: currentSource.content,
      translation_id: record.id, translation_version: 1, translation_source_text_version: 1, target: record.content }],
    findings: [{ source_id: currentSource.id, kind: "typo", before: "译", after: "譯", reason: "字形", replacement: "当前譯文" }],
    skipped: { missing: 0, blank: 0, stale: 0 }, filtered: 0, glossary_truncated: false,
  })));
  const view = mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  await screen.findByRole("button", { name: "忽略第 1 条建议" });
  fireEvent.click(screen.getByRole("tab", { name: stage }));
  const article = document.getElementById("source-502")!;
  expect(article.querySelector(".translation-input-highlight mark")?.textContent).toBe("译");
  expect(article.querySelector("del")?.textContent).toBe("译");
  expect(article.querySelector("ins")?.textContent).toBe("譯");
  expect(screen.queryByRole("region", { name: "文本检查建议" })).toBeNull();
  fireEvent.click(within(article).getByRole("button", { name: "忽略第 1 条建议" }));
  expect(view.container.querySelector(".translation-input-highlight")).toBeNull();
  expect(screen.queryByRole("button", { name: "采纳第 1 条建议" })).toBeNull();
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("当前译文");
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(0);
  expect(vi.mocked(globalThis.fetch)).toHaveBeenCalledOnce();
});

it("zooms by twenty from the fit baseline to two hundred and back, with bounds and fit reset", () => {
  mount();
  const tools = screen.getByRole("toolbar", { name: "原稿查看工具" });
  const smaller = within(tools).getByRole("button", { name: "缩小原稿" }) as HTMLButtonElement;
  const larger = within(tools).getByRole("button", { name: "放大原稿" }) as HTMLButtonElement;
  const fit = within(tools).getByRole("button", { name: "适应画布" });
  const scale = within(tools).getByLabelText("原稿缩放比例");
  expect(scale.getAttribute("aria-live")).toBe("polite");
  expect(scale.textContent).toBe("100%");
  expect(smaller.disabled).toBe(true);
  expect(larger.disabled).toBe(false);
  fireEvent.click(smaller);
  expect(scale.textContent).toBe("100%");
  for (const value of [120, 140, 160, 180, 200]) {
    fireEvent.click(larger);
    expect(scale.textContent).toBe(`${value}%`);
    expect(within(tools).getByRole("tooltip", { name: `放大原稿 · 当前 ${value}%` })).toBeTruthy();
  }
  expect(larger.disabled).toBe(true);
  expect(smaller.disabled).toBe(false);
  fireEvent.click(larger);
  expect(scale.textContent).toBe("200%");
  for (const value of [180, 160, 140, 120, 100]) {
    fireEvent.click(smaller);
    expect(scale.textContent).toBe(`${value}%`);
  }
  expect(smaller.disabled).toBe(true);
  fireEvent.click(larger);
  fireEvent.click(larger);
  expect(scale.textContent).toBe("140%");
  fireEvent.click(fit);
  expect(scale.textContent).toBe("100%");
  expect(smaller.disabled).toBe(true);
  expect(larger.disabled).toBe(false);
});

it("keeps original write tools on text pages without image zoom actions", () => {
  mount(false, "text");
  const tools = screen.getByRole("toolbar", { name: "原稿编辑工具" });
  expect(within(tools).getByRole("button", { name: "增加条目" })).toBeTruthy();
  expect(within(tools).getByRole("button", { name: "保存修改" })).toBeTruthy();
  for (const name of ["缩小原稿", "放大原稿", "适应画布"]) {
    expect(within(tools).queryByRole("button", { name })).toBeNull();
  }
  expect(within(tools).queryByLabelText("原稿缩放比例")).toBeNull();
  const translation = screen.getByRole("region", { name: "翻译与校对" });
  expect((within(translation).getByRole("button", { name: "文本检查" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.queryByRole("complementary", { name: "自动化操作" })).toBeNull();
  expect(state.termsPanel).toHaveBeenLastCalledWith(expect.objectContaining({
    projectSetId: "202", fileId: "302", sources: [currentSource],
  }));
  expect(translation.querySelector(".text-check-inline")?.querySelector('[role="toolbar"]')).toBeNull();
});

it("does not render an empty original toolbar for a text reader", () => {
  state.permissions = [];
  mount(false, "text");
  expect(screen.queryByRole("toolbar", { name: "原稿编辑工具" })).toBeNull();
  expect(screen.queryByRole("button", { name: "文本检查" })).toBeNull();
});

it("retains historical original selection and makes its source and translation read-only", async () => {
  const user = userEvent.setup();
  mount(true);
  expect(state.termsPanel).toHaveBeenLastCalledWith(expect.objectContaining({ sources: [currentSource] }));
  const original = screen.getByRole("region", { name: "原稿" });
  const selector = within(original).getByRole("combobox", { name: "查看原稿版本" });
  const tools = within(original).getByRole("toolbar", { name: "原稿编辑工具" });
  expect(original.contains(selector)).toBe(true);
  expect(tools.parentElement?.contains(selector)).toBe(false);
  expect(original.querySelector("header")!.contains(selector)).toBe(false);
  selector.focus();
  await user.keyboard("{Enter}");
  const versions = await screen.findByRole("listbox");
  expect(within(versions).getAllByRole("option")).toHaveLength(2);
  await user.keyboard("{End}{Enter}");
  expect(await screen.findByText("正在查看历史原稿，内容只读。")).toBeTruthy();
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(input.value).toBe("历史译文");
  expect(state.termsPanel).toHaveBeenLastCalledWith(expect.objectContaining({
    projectSetId: "202", fileId: "302", sources: [historicalSource], editable: false,
  }));
  expect(input.disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "增加条目" })).toBeNull();
  expect(screen.queryByRole("button", { name: "编辑第 1 条原文" })).toBeNull();
  expect(screen.queryByRole("button", { name: "删除第 1 条" })).toBeNull();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect((screen.getByRole("button", { name: "文本检查" }) as HTMLButtonElement).disabled).toBe(true);
  expect(within(original).getByRole("toolbar", { name: "原稿查看工具" })).toBeTruthy();
  expect(screen.queryByRole("toolbar", { name: "原稿编辑工具" })).toBeNull();
  fireEvent.click(screen.getByRole("tab", { name: "校对" }));
  expect(screen.queryByRole("checkbox", { name: "第 1 条校对完成" })).toBeNull();
});

function candidate(kind: "analysis" | "prefill" = "analysis", existing = false) {
  const result: ModelResult = { items: [{ item_key: "candidate", ...(existing ? { source_id: currentSource.id } : {}),
    content: "识别原文", x: 0.2, y: 0.3, position_type: "inside", translation: "自动译文" }] };
  const task: AnalysisTask = { id: "pending-review", project_id: "201", file_id: "302", file_version_id: "402", target_id: "203",
    status: "awaiting_save", error: null, source_set_version: 1, result, captured_sources: existing ? [currentSource] : [],
    captured_translations: existing ? { [currentSource.id]: translation(currentSource) } : {},
    arguments: { file_version_id: "402", source_set_version: 1, mode: "both", overwrite: true } };
  const key = `801:101:201:302:402:${kind}:${task.id}`;
  const draft: AutomationDraft = { kind, task, result };
  useWorkspace.getState().setAutomationDraft(key, draft);
  return { key, draft };
}

it.each(["content", "translation"] as const)("keeps an oversized automation %s candidate out of page-save requests", async field => {
  const generated = candidate("prefill");
  generated.draft.result.items[0][field] = "𠮷".repeat(maxContentCharacters + 1);
  useWorkspace.getState().setAutomationDraft(generated.key, generated.draft);
  const view = mount(false, "image", []), io = automationRequests(view.detail, generated);
  const label = field === "content" ? "第 1 条原文草稿" : "第 1 条译文草稿";
  expect((await screen.findByRole("textbox", { name: label })).getAttribute("aria-invalid")).toBe("true");
  fireEvent.click(pageSave());
  await waitFor(() => expect(screen.getAllByText(/当前有 1,001 个/)).toHaveLength(2));
  expect(io.writes).toEqual([]);
  expect(useWorkspace.getState().automationDrafts[generated.key].result.items[0][field]).toBe(generated.draft.result.items[0][field]);
});
function automationRequests(initial: FileDetail, generated: ReturnType<typeof candidate>) {
  let detail = initial;
  const records = new Map(initial.sources.map(source => [source.id, translation(source)]));
  const writes: { path: string; body: unknown }[] = [];
  const fetch = vi.mocked(globalThis.fetch).mockImplementation(async (input, options) => {
    const path = String(input), method = options?.method || "GET";
    if (method === "POST" && path.endsWith("/apply")) {
      const body = JSON.parse(options!.body as string) as { result: ModelResult };
      writes.push({ path, body });
      const applied: Record<string, string> = {};
      for (const item of body.result.items) {
        const id = item.source_id || "new-source";
        const previous = detail.sources.find(source => source.id === id);
        const source = generated.draft.kind === "prefill" && previous ? previous : { ...currentSource, ...previous,
          id, content: item.content!, x: item.x!, y: item.y!, position_type: item.position_type!, version: (previous?.version || 0) + 1 };
        detail = { ...detail, sources: [...detail.sources.filter(value => value.id !== id), source] };
        if (generated.draft.kind === "prefill") records.set(id, { ...translation(source), content: item.translation, version: 2 });
        applied[item.item_key] = id;
      }
      return new Response(JSON.stringify({ ...generated.draft.task, status: "succeeded", applied_items: applied } satisfies Task));
    }
    if (path === "/api/files/302") return new Response(JSON.stringify(detail));
    if (path.startsWith("/api/projects/201/progress?")) return new Response(JSON.stringify({ required_count: detail.sources.length, translated_count: records.size, selected_count: 0 }));
    const match = path.match(/^\/api\/sources\/([^/]+)\/translations\?target_id=203$/);
    if (match) return new Response(JSON.stringify(records.has(match[1]) ? [records.get(match[1])] : []));
    throw new Error(`Unexpected ${method} ${path}`);
  });
  return { fetch, writes };
}

it("keeps automation editable in the page and submits only its reviewed draft on explicit page Save", async () => {
  const generated = candidate(), view = mount(false, "image", []), io = automationRequests(view.detail, generated);
  const original = await screen.findByRole("textbox", { name: "第 1 条原文草稿" });
  expect(io.writes).toEqual([]);
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
  fireEvent.change(original, { target: { value: "修正后的识别原文" } });
  expect(io.writes).toEqual([]);
  fireEvent.click(pageSave());
  await waitFor(() => expect(useWorkspace.getState().automationDrafts[generated.key]).toBeUndefined());
  expect(io.writes).toEqual([{ path: "/api/analysis-tasks/pending-review/apply", body: { result: { items: [{
    ...generated.draft.result.items[0], content: "修正后的识别原文" }]} } }]);
  expect(view.client.getQueryData<FileDetail>(["file", "302"])?.sources[0].content).toBe("修正后的识别原文");
  await waitFor(() => expect(pageSave().classList.contains("page-save-pending")).toBe(false));
});

it("retains automation edits after a failed explicit Save and makes no automatic retry", async () => {
  const generated = candidate(), view = mount(false, "image", []), io = automationRequests(view.detail, generated);
  const ordinary = io.fetch.getMockImplementation()!;
  io.fetch.mockImplementation((input, options) => options?.method === "POST" ? Promise.reject(new Error("提交失败，请重试")) : ordinary(input, options));
  fireEvent.change(await screen.findByRole("textbox", { name: "第 1 条原文草稿" }), { target: { value: "仍待保存的原文" } });
  fireEvent.click(pageSave());
  await screen.findByText("提交失败，请重试");
  expect(useWorkspace.getState().automationDrafts[generated.key].result.items[0].content).toBe("仍待保存的原文");
  expect(io.fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
});

it("preserves automation typing during an in-flight Save as a draft on the acknowledged new source", async () => {
  const generated = candidate(), view = mount(false, "image", []), io = automationRequests(view.detail, generated);
  const ordinary = io.fetch.getMockImplementation()!;
  let finish!: () => void;
  io.fetch.mockImplementation((input, options) => options?.method === "POST" ? new Promise<Response>(resolve => {
    finish = () => { void ordinary(input, options).then(resolve); };
  }) : ordinary(input, options));
  const original = await screen.findByRole("textbox", { name: "第 1 条原文草稿" });
  fireEvent.click(pageSave());
  await waitFor(() => expect(finish).toBeTypeOf("function"));
  fireEvent.change(original, { target: { value: "保存期间继续输入" } });
  await act(async () => finish());
  await waitFor(() => expect(useWorkspace.getState().automationDrafts[generated.key]).toBeUndefined());
  expect(useWorkspace.getState().drafts[sourceDraftKey("new-source", "801")]).toMatchObject({ content: "保存期间继续输入", baseVersion: 1 });
  expect(io.writes).toHaveLength(1);
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
});

it("saves automation translations using a human draft and lets the user clear a generated translation", async () => {
  const generated = candidate("prefill", true);
  pageDraft(currentSource, "人工译文优先");
  const view = mount(), io = automationRequests(view.detail, generated);
  const input = await screen.findByRole("textbox", { name: "第 1 条译文草稿" });
  expect((input as HTMLTextAreaElement).value).toBe("人工译文优先");
  fireEvent.change(input, { target: { value: "" } });
  expect(io.writes).toEqual([]);
  fireEvent.click(pageSave());
  await waitFor(() => expect(useWorkspace.getState().automationDrafts[generated.key]).toBeUndefined());
  expect(io.writes).toEqual([{ path: "/api/prefill-tasks/pending-review/apply", body: { result: { items: [{
    ...generated.draft.result.items[0], content: currentSource.content, x: currentSource.x, y: currentSource.y, translation: "" }]} } }]);
  expect(useWorkspace.getState().drafts[draftKey(currentSource.id, "203", "801")]).toBeUndefined();
});

it("submits terminology proposals only from explicit page Save and keeps them after a failed request", async () => {
  state.permissions.push("project.manage");
  const termDraft = { key: "term-draft", projectId: "201", fileId: "302", versionId: "402", userId: "801", teamId: "101", baseId: "bank",
    proposals: [{ source: "東京", target: "", tip: "地名" }], receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
  useWorkspace.getState().setTermDraft(termDraft.key, termDraft);
  const view = mount(), io = mockPageRequests(view.detail), ordinary = io.fetch.getMockImplementation()!;
  io.fetch.mockImplementation((input, options) => options?.method === "POST" ? Promise.reject(new Error("术语保存失败")) : ordinary(input, options));
  expect(io.writes).toEqual([]);
  fireEvent.click(pageSave());
  await screen.findByText("术语保存失败");
  expect(io.fetch.mock.calls.filter(([, options]) => options?.method === "POST").map(([path, options]) => [path, JSON.parse(options!.body as string)])).toEqual([
    ["/api/projects/201/extracted-terms/apply", { base_id: "bank", terms: termDraft.proposals }],
  ]);
  expect(useWorkspace.getState().termDrafts[termDraft.key]).toMatchObject(termDraft);
});

it("includes visible project-level terminology candidates in explicit editor Save without binding them to the page", async () => {
  state.permissions.push("project.manage");
  const draft = { key: "project-terms", projectId: "201", fileId: "", versionId: "", userId: "801", teamId: "101", baseId: "bank",
    proposals: [{ candidateId: "project-candidate", source: "東京", target: "东京", tip: "地名" }],
    receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const view = mount(), io = mockPageRequests(view.detail), ordinary = io.fetch.getMockImplementation()!;
  const terms: { path: string; body: unknown }[] = [];
  io.fetch.mockImplementation((input, options) => {
    if (options?.method === "POST") {
      terms.push({ path: String(input), body: JSON.parse(options.body as string) });
      return Promise.resolve(new Response(JSON.stringify({ ...draft.receipt, added: { count: 1, terms: [{ source: "東京", id: "term" }] } })));
    }
    return ordinary(input, options);
  });
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
  expect(pageSave().disabled).toBe(false);
  fireEvent.click(pageSave());
  await waitFor(() => expect(useWorkspace.getState().termDrafts[draft.key]).toBeUndefined());
  expect(terms).toEqual([{ path: "/api/projects/201/extracted-terms/apply", body: { base_id: "bank", terms: [{ source: "東京", target: "东京", tip: "地名" }] } }]);
  expect(io.fetch.mock.calls.some(([path]) => String(path) === "/api/files/")).toBe(false);
  await waitFor(() => expect(pageSave().classList.contains("page-save-pending")).toBe(false));
});

it("reports already saved page edits when project-level terminology fails and keeps those candidates", async () => {
  state.permissions.push("project.manage");
  pageDraft(currentSource, "保存的原文", true);
  const draft = { key: "project-terms", projectId: "201", fileId: "", versionId: "", userId: "801", teamId: "101", baseId: "bank",
    proposals: [{ candidateId: "project-candidate", source: "東京", target: "东京", tip: "地名" }],
    receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const view = mount(), io = mockPageRequests(view.detail), ordinary = io.fetch.getMockImplementation()!;
  io.fetch.mockImplementation((input, options) => options?.method === "POST" ? Promise.reject(new Error("本话术语保存失败")) : ordinary(input, options));
  fireEvent.click(pageSave());
  await screen.findByText("已保存 1 项；其余修改仍保留。本话术语保存失败");
  expect(useWorkspace.getState().drafts[sourceDraftKey(currentSource.id, "801")]).toBeUndefined();
  expect(useWorkspace.getState().termDrafts[draft.key]).toEqual(draft);
  expect(pageSave().classList.contains("page-save-pending")).toBe(true);
});

it.each([
  ["source", 40, "术语原文"], ["target", 40, "术语译文"], ["tip", 140, "术语说明"],
] as const)("explains an oversized terminology %s before sending any page changes", async (field, limit, label) => {
  state.permissions.push("project.manage");
  const generated = candidate();
  const draft = { key: "term-draft", projectId: "201", fileId: "302", versionId: "402", userId: "801", teamId: "101", baseId: "bank",
    proposals: [{ source: "東京", target: "", tip: "", [field]: "🙂".repeat(limit + 1) }],
    receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const view = mount(false, "image", []), io = automationRequests(view.detail, generated);
  fireEvent.click(pageSave());
  await screen.findByText(`${label}最多 ${limit} 个字符。请先修正候选后再保存修改。`);
  expect(io.writes).toEqual([]);
  expect(useWorkspace.getState().automationDrafts[generated.key]).toBeTruthy();
  expect(useWorkspace.getState().termDrafts[draft.key]).toMatchObject(draft);
});

it("saves terminology proposals at their Unicode limits while allowing an empty translation", async () => {
  state.permissions.push("project.manage");
  const terms = [{ source: "🙂".repeat(40), target: "", tip: "中".repeat(140) },
    { source: "中".repeat(40), target: "🙂".repeat(40), tip: "🙂".repeat(140) }];
  const draft = { key: "term-draft", projectId: "201", fileId: "302", versionId: "402", userId: "801", teamId: "101", baseId: "bank",
    proposals: terms, receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const view = mount(), io = mockPageRequests(view.detail), ordinary = io.fetch.getMockImplementation()!;
  io.fetch.mockImplementation((input, options) => options?.method === "POST" ? Promise.resolve(new Response(JSON.stringify(draft.receipt))) : ordinary(input, options));
  fireEvent.click(pageSave());
  await waitFor(() => expect(useWorkspace.getState().termDrafts[draft.key]).toBeUndefined());
  expect(io.fetch.mock.calls.filter(([, options]) => options?.method === "POST").map(([path, options]) => [path, JSON.parse(options!.body as string)])).toEqual([
    ...terms.map(term => ["/api/projects/201/extracted-terms/apply", { base_id: "bank", terms: [term] }]),
  ]);
});

it.each(["actor", "team", "page", "version"])("does not project automation candidates from another %s scope", kind => {
  const generated = candidate(), state = useWorkspace.getState();
  state.setAutomationDraft(generated.key, null);
  const pieces = generated.key.split(":");
  pieces[{ actor: 0, team: 1, page: 3, version: 4 }[kind]!] = "different";
  state.setAutomationDraft(pieces.join(":"), generated.draft);
  mount();
  expect(screen.queryByRole("textbox", { name: "第 1 条原文草稿" })).toBeNull();
  expect(pageSave().classList.contains("page-save-pending")).toBe(false);
});

it("shows readonly automation originals without source permission and blocks applying them", async () => {
  state.permissions = ["file.edit", "translation.edit"];
  const generated = candidate(), view = mount(false, "image", []), io = automationRequests(view.detail, generated);
  expect((await screen.findByRole("textbox", { name: "第 1 条原文草稿" }) as HTMLTextAreaElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "丢弃第 1 条候选" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(pageSave());
  await screen.findByText("当前权限无法保存本页的部分修改，请联系团队管理员。");
  expect(io.writes).toEqual([]);
});

it("keeps terminology typing during Save and edits the newly accepted term on the next explicit Save", async () => {
  state.permissions.push("project.manage");
  const draft = { key: "term-draft", projectId: "201", fileId: "302", versionId: "402", userId: "801", teamId: "101", baseId: "bank",
    proposals: [{ source: "東京", target: "", tip: "地名" }], receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const saved: Term = { id: "new-term", term_base_id: "bank", source: "東京", target: "", tip: "地名", origin: 1,
    last_editor_name: "成员", created_at: "now", edit_time: "now", version: 1 };
  const view = mount(), io = mockPageRequests(view.detail), ordinary = io.fetch.getMockImplementation()!;
  const writes: { path: string; body: unknown }[] = [];
  let finish!: () => void;
  io.fetch.mockImplementation((input, options) => {
    const path = String(input);
    if (options?.method === "POST") {
      writes.push({ path, body: JSON.parse(options.body as string) });
      return new Promise<Response>(resolve => { finish = () => resolve(new Response(JSON.stringify({ ...draft.receipt, added: { count: 1, terms: [saved] } }))); });
    }
    if (options?.method === "PATCH") {
      const body = JSON.parse(options.body as string);
      writes.push({ path, body });
      return Promise.resolve(new Response(JSON.stringify({ ...saved, ...body, version: 2 })));
    }
    return ordinary(input, options);
  });
  fireEvent.click(pageSave());
  await waitFor(() => expect(finish).toBeTypeOf("function"));
  act(() => {
    const current = useWorkspace.getState().termDrafts[draft.key];
    useWorkspace.getState().setTermDraft(draft.key, { ...current, proposals: [{ ...current.proposals[0], target: "东京" }] });
  });
  await act(async () => finish());
  await waitFor(() => expect(useWorkspace.getState().termDrafts[draft.key]?.proposals[0].savedTerm).toEqual(saved));
  await waitFor(() => expect(pageSave().disabled).toBe(false));
  fireEvent.click(pageSave());
  await waitFor(() => expect(useWorkspace.getState().termDrafts[draft.key]).toBeUndefined());
  expect(writes).toEqual([
    { path: "/api/projects/201/extracted-terms/apply", body: { base_id: "bank", terms: draft.proposals } },
    { path: "/api/terms/new-term", body: { source: "東京", target: "东京", tip: "地名", expected_version: 1 } },
  ]);
});

it("prechecks terminology management permission before committing any automation candidate", async () => {
  const generated = candidate();
  useWorkspace.getState().setTermDraft("terms", { key: "terms", projectId: "201", fileId: "302", versionId: "402", userId: "801", teamId: "101", baseId: "bank",
    proposals: [{ source: "東京", target: "", tip: "" }], receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } });
  const view = mount(false, "image", []), io = automationRequests(view.detail, generated);
  fireEvent.click(pageSave());
  await screen.findByText("当前权限无法保存本页的部分修改，请联系团队管理员。");
  expect(io.writes).toEqual([]);
  expect(useWorkspace.getState().automationDrafts[generated.key]).toBeTruthy();
  expect(useWorkspace.getState().termDrafts.terms).toBeTruthy();
});

it("ignores old automation candidates after the page revision changes without rehydrating their receipt",async()=>{
 const generated=candidate(),view=mount(false,"image",[]);
 expect(await screen.findByRole("textbox",{name:"第 1 条原文草稿"})).toBeTruthy();
 act(()=>view.client.setQueryData<FileDetail>(["file","302"],{...view.detail,versions:[{...currentVersion,source_set_version:2}]}));
 await waitFor(()=>expect(screen.queryByRole("textbox",{name:"第 1 条原文草稿"})).toBeNull());
 act(()=>{
  useWorkspace.getState().setAutomationDraft(generated.key,null);
  view.client.setQueryData(["task","analysis",generated.draft.task.id],generated.draft.task);
  useWorkspace.getState().addTasks([{id:generated.draft.task.id,kind:"analysis",title:"识别",projectId:"201",fileId:"302"}]);
 });
 await waitFor(()=>expect(useWorkspace.getState().automationDrafts[generated.key]).toBeUndefined());
 expect(screen.queryByRole("textbox",{name:"第 1 条原文草稿"})).toBeNull();
 expect(pageSave().classList.contains("page-save-pending")).toBe(false);
});
it("disables saving and adding during clear, clears placement mode only after success and keeps the original image",async()=>{
 pageDraft(currentSource,"人工译文");const view=mount();let finish!:(response:Response)=>void;
 vi.mocked(fetch).mockImplementation(async(path,options)=>{
  if(options?.method==="POST")return new Promise(resolve=>{finish=resolve;});
  if(String(path)==="/api/files/302")return new Response(JSON.stringify({...view.detail,sources:[],versions:[{...currentVersion,source_set_version:2}]}));
  if(String(path).includes("/progress?"))return new Response(JSON.stringify({required_count:0,translated_count:0,selected_count:0}));
  throw new Error(`Unexpected request ${path}`);
 });
 const saveButton=pageSave(),addButton=screen.getByRole("button",{name:"增加条目"}) as HTMLButtonElement;
 fireEvent.click(addButton);
 fireEvent.click(screen.getByRole("button",{name:"清空本页条目"}));fireEvent.click(screen.getByRole("button",{name:"确认清空"}));
 await waitFor(()=>expect(finish).toBeDefined());expect(saveButton.disabled).toBe(true);expect(addButton.disabled).toBe(true);
 expect(addButton.getAttribute("aria-label")).toBe("取消添加");
 await act(async()=>finish(new Response(JSON.stringify({removed_ids:[currentSource.id],source_set_version:2}))));
 await screen.findByText("本页条目已清空。");expect(screen.getByRole("button",{name:"增加条目"})).toBeTruthy();expect(screen.getByRole("img",{name:"page-2 原稿"})).toBeTruthy();expect(useWorkspace.getState().drafts).toEqual({});
});
