import { StrictMode, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { FileDetail, FileVersion, Progress, ProjectDetail, ProjectFile, Source, Translation } from "../lib/types";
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
    id, project_id: "201", parent_id: null, name: `page-${order}.jpg`, kind: "image",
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
  x: 0.3, y: 0.4, position_type: "inside", line_break_after: null,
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
  return render(options.strict ? <StrictMode>{content}</StrictMode> : content);
}
it("keeps archived originals and translations readable without write or paid automation controls", async () => {
  state.status = "archived";
  state.permissions.push("translation.prefill");
  mount(true);
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("当前译文");
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).disabled).toBe(true);
  for (const name of ["添加条目", "更新原稿", "编辑第 1 条原文", "删除第 1 条", "自动翻译", "标记并提取原文"])
    expect(screen.queryByRole("button", { name })).toBeNull();
  expect((screen.getByRole("button", { name: "文本检查" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole("button", { name: "放大原稿" })).toBeTruthy();
  fireEvent.change(screen.getByLabelText("上传新原稿版本"), { target: { files: [new File(["image"], "new.jpg", { type: "image/jpeg" })] } });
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
it("starts an original upload in StrictMode and stops it when navigating away from the page",async()=>{
 let finish!:(value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const view=mount(false, "image", [currentSource], { strict: true });
 fireEvent.change(screen.getByLabelText("上传新原稿版本"),{target:{files:[new File(["jpg"],"new.jpg",{type:"image/jpeg"})]}});
 await waitFor(()=>expect(finish).toBeDefined());
 expect(fetch.mock.calls[0][0]).toBe("/api/projects/201/assets");
 const signal=fetch.mock.calls[0][1]?.signal as AbortSignal;
 view.unmount();
 expect(signal.aborted).toBe(true);
 await act(async()=>finish(new Response(JSON.stringify({id:"new-asset"}))));
 expect(fetch.mock.calls.some(([path])=>String(path).includes("/versions"))).toBe(false);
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
  expect(view.container.querySelector(".translation-save-status")?.textContent).toBe("已保存");
  expect(useWorkspace.getState().drafts).toEqual(drafts);
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});

it("counts current original and translation drafts even with the original editor closed, then updates after each save", () => {
  const originalKey = sourceDraftKey(currentSource.id, "801"), targetKey = draftKey(currentSource.id, "203", "801"),
    neighborKey = draftKey("neighbor-page-source", "203", "801");
  useWorkspace.getState().setDraft(neighborKey, { content: "其他页草稿", baseVersion: 1 });
  const view = mount(), status = view.container.querySelector(".translation-save-status")!;
  fireEvent.change(screen.getByRole("textbox", { name: "译文 · 第 1 条" }), { target: { value: "本页译文草稿" } });
  expect(status.textContent).toBe("1 处草稿尚未保存");
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  fireEvent.change(screen.getByRole("textbox", { name: "原文 · 第 1 条" }), { target: { value: "本页原文草稿" } });
  expect(status.textContent).toBe("2 处草稿尚未保存");
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  expect(screen.queryByRole("textbox", { name: "原文 · 第 1 条" })).toBeNull();
  expect(status.textContent).toBe("2 处草稿尚未保存");
  act(() => useWorkspace.getState().clearDraft(originalKey));
  expect(status.textContent).toBe("1 处草稿尚未保存");
  act(() => useWorkspace.getState().clearDraft(targetKey));
  expect(status.textContent).toBe("已保存");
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
  expect(screen.getByRole("button", { name: "添加条目" })).toBeTruthy();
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
  { orders: [1, 20], expected: "21" },
])("defaults a new original to $expected after existing order keys $orders", ({ orders, expected }) => {
  const originals = orders.map((order, index) => ({ ...currentSource, id: `original-${index + 1}`, order_key: order }));
  mount(false, "image", originals);
  fireEvent.click(screen.getByRole("button", { name: "添加条目" }));
  const image = screen.getByRole("img", { name: "page-2.jpg 原稿" });
  vi.spyOn(image.parentElement!, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 800, 1200));
  fireEvent.click(image, { clientX: 400, clientY: 600 });
  const dialog = screen.getByRole("dialog", { name: "添加原文条目" });
  expect((within(dialog).getByRole("spinbutton", { name: "条目顺序" }) as HTMLInputElement).value).toBe(expected);
  expect((within(dialog).getByRole("button", { name: "保存条目" }) as HTMLButtonElement).disabled).toBe(false);
  expect(vi.mocked(globalThis.fetch)).not.toHaveBeenCalled();
});

it("keeps chapter navigation above and groups original actions and image controls in one floating toolbar", () => {
  const view = mount();
  const original = screen.getByRole("region", { name: "原稿" });
  expect(view.container.querySelector(".editor-header")).toBeNull();
  const header = original.querySelector("header")!;
  expect(header).not.toBeNull();
  expect(within(header).getByText(project.project.name)).toBeTruthy();
  expect(header.textContent).not.toContain("page-2.jpg");
  expect(within(original).getByRole("img", { name: "page-2.jpg 原稿" })).toBeTruthy();
  expect(screen.queryByRole("combobox", { name: "译文目标语言" })).toBeNull();
  expect(screen.queryByText("繁体中文")).toBeNull();
  expect(screen.queryByRole("combobox", { name: "查看原稿版本" })).toBeNull();
  expect(view.container.querySelector(".editor-toolbar")).toBeNull();
  const navigation = within(original).getByRole("navigation", { name: "原稿翻页" });
  expect(within(navigation).getByText((_, element) => element?.tagName === "SPAN" && element.textContent?.replace(/\s+/g, "") === "2/3")).toBeTruthy();
  const previous = within(original).getByRole("button", { name: "上一页" });
  const next = within(original).getByRole("button", { name: "下一页" });
  const tools = within(original).getByRole("toolbar", { name: "原稿工具" });
  expect(header.contains(navigation)).toBe(true);
  expect(header.contains(tools)).toBe(false);
  for (const name of ["添加条目", "更新原稿", "缩小原稿", "放大原稿", "适应画布"]) {
    const button = within(tools).getByRole("button", { name });
    expect(header.contains(button)).toBe(false);
    expect(button.textContent?.trim()).toBe("");
    const tooltip = name === "缩小原稿" || name === "放大原稿" ? `${name} · 当前 100%` : name;
    expect(within(tools).getByRole("tooltip", { name: tooltip })).toBeTruthy();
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
  expect(screen.queryByRole("button", { name: "添加条目" })).toBeNull();
  expect(screen.queryByRole("button", { name: "更新原稿" })).toBeNull();
  expect(screen.queryByRole("button", { name: "编辑第 1 条原文" })).toBeNull();
  expect(screen.queryByRole("button", { name: "删除第 1 条" })).toBeNull();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.queryByRole("button", { name: "文本检查" })).toBeNull();
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).disabled).toBe(true);
  const tools = within(original).getByRole("toolbar", { name: "原稿工具" });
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
  { permissions: ["source.edit"], visible: "添加条目", hidden: "更新原稿" },
  { permissions: ["file.edit"], visible: "更新原稿", hidden: "添加条目" },
])("keeps $visible scoped to its own write permission", ({ permissions, visible, hidden }) => {
  state.permissions = permissions;
  mount();
  const tools = screen.getByRole("toolbar", { name: "原稿工具" });
  expect(within(tools).getByRole("button", { name: visible })).toBeTruthy();
  expect(within(tools).queryByRole("button", { name: hidden })).toBeNull();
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
  const tools = screen.getByRole("toolbar", { name: "原稿工具" });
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
  const tools = screen.getByRole("toolbar", { name: "原稿工具" });
  expect(within(tools).getByRole("button", { name: "添加条目" })).toBeTruthy();
  expect(within(tools).getByRole("button", { name: "更新原稿" })).toBeTruthy();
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
  expect(screen.queryByRole("toolbar", { name: "原稿工具" })).toBeNull();
  expect(screen.queryByRole("button", { name: "文本检查" })).toBeNull();
});

it("retains historical original selection and makes its source and translation read-only", async () => {
  const user = userEvent.setup();
  mount(true);
  expect(state.termsPanel).toHaveBeenLastCalledWith(expect.objectContaining({ sources: [currentSource] }));
  const original = screen.getByRole("region", { name: "原稿" });
  const selector = within(original).getByRole("combobox", { name: "查看原稿版本" });
  const tools = within(original).getByRole("toolbar", { name: "原稿工具" });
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
  expect(screen.queryByRole("button", { name: "添加条目" })).toBeNull();
  expect(screen.queryByRole("button", { name: "编辑第 1 条原文" })).toBeNull();
  expect(screen.queryByRole("button", { name: "删除第 1 条" })).toBeNull();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect((screen.getByRole("button", { name: "文本检查" }) as HTMLButtonElement).disabled).toBe(true);
  expect(within(tools).getByRole("button", { name: "放大原稿" })).toBeTruthy();
  fireEvent.click(screen.getByRole("tab", { name: "校对" }));
  expect(screen.queryByRole("checkbox", { name: "第 1 条校对完成" })).toBeNull();
});
