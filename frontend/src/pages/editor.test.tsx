import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace, draftKey, proofDraftKey, sourceDraftKey } from "../lib/store";
import type { Page, PageDetail, ProjectDetail, Source, Translation } from "../lib/types";
import { EditorPage } from "./editor";

const route = vi.hoisted(() => ({ fileId: "", navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "project", pageId: route.fileId }),
  useNavigate: () => route.navigate,
  Link: ({ to, params, children, ...props }: { to: string; params?: Record<string, string>; children?: React.ReactNode }) => (
    <a href={Object.entries(params || {}).reduce(
      (url, [key, value]) => url.replace(`$${key}`, String(value)),
      to,
    )} {...props}>{children}</a>
  ),
}));
vi.mock("../lib/queries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/queries")>()),
  useCollaboration: () => false,
}));
vi.mock("../lib/automation-drafts", () => ({ useProjectAutomationDrafts: () => undefined }));

const user = {
  id: "member",
  name: "成员",
  email: "member@example.test",
  admin: false,
  disabled: false,
  is_placeholder: false,
};
const page = (id: string, order: number): Page => ({
  id,
  project_id: "project",
  name: `${id}.txt`,
  display_name: id,
  kind: "text",
  order_key: order,
  asset_id: null,
});
const translation: Translation = {
  id: "translation",
  source_id: "source",
  content: "旧译文",
  created_by: "member",
  creator_name: "成员",
  created_at: null,
};
const source: Source = {
  id: "source",
  page_id: "page-a",
  order: 1,
  raw: "原文",
  x: null,
  y: null,
  position_type: null,
  translation,
};
const project: ProjectDetail = {
  project: {
    id: "project",
    team_id: "team",
    project_set_id: "set",
    name: "项目",
    description: "",
    source_language: "ja",
    status: "active",
    created_at: "2026-01-01",
    version: 1,
  },
  project_set: {
    id: "set",
    team_id: "team",
    name: "项目集",
    description: "",
    source_language: "ja",
    target_language: "zh-TW",
    version: 1,
  },
  permissions: ["file.read", "source.edit", "translation.edit", "translation.prefill"],
};

function client() {
  const value = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
  for (const prefix of ["project", "pages", "page", "progress"])
    value.setQueryDefaults([prefix], {
      staleTime: Infinity,
      refetchOnMount: false,
      refetchOnWindowFocus: false,
    });
  value.setQueryData(["project", "project"], project);
  value.setQueryData(["pages", "project"], [page("page-a", 0), page("page-b", 1)]);
  value.setQueryData<PageDetail>(["page", "page-a"], { page: page("page-a", 0), sources: [source] });
  value.setQueryData<PageDetail>(["page", "page-b"], { page: page("page-b", 1), sources: [] });
  value.setQueryData(["progress", "project", "page-a"], {
    required_count: 1,
    translated_count: 1,
    proofread_count: 0,
  });
  return value;
}
function mount(query = client()) {
  route.fileId = "page-a";
  const content = () => (
    <QueryClientProvider client={query}>
      <NoticeProvider><EditorPage /></NoticeProvider>
    </QueryClientProvider>
  );
  const view = render(content());
  return {
    query,
    show: (pageId: string) => {
      route.fileId = pageId;
      view.rerender(content());
    },
  };
}
const detail = (id: string): PageDetail =>
  id === "page-a"
    ? { page: page("page-a", 0), sources: [source] }
    : { page: page("page-b", 1), sources: [] };
const json = (value: unknown) => new Response(JSON.stringify(value));
function backend() {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    const url = String(path);
    if (url === "/api/projects/project") return json(project);
    if (url.startsWith("/api/projects/project/pages"))
      return json([page("page-a", 0), page("page-b", 1)]);
    if (url === "/api/pages/page-a" || url === "/api/pages/page-b")
      return json(detail(url.split("/").at(-1)!));
    if (url.startsWith("/api/projects/project/progress"))
      return json({
        required_count: 1,
        translated_count: 1,
        proofread_count: 0,
      });
    if (url.startsWith("/api/projects/project/terms"))
      return json({ base: { id: "bank", project_set_id: "project_set", source_language: "ja", target_language: "zh-CN" }, terms: [] });
    if (url.startsWith("/api/tasks?"))
      return json({ items: [], total: 0, active_count: 0 });
    if (url.startsWith("/api/project-sets/"))
      return json({ project_set: project.project_set, permissions: [] });
    throw new Error(`Unexpected request: ${url}`);
  });
}
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(user);
  useWorkspace.getState().setActiveTeam("team");
  vi.stubGlobal("matchMedia", vi.fn(() => ({ matches: true })));
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
  route.navigate.mockReset();
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("lets original drafts enter save-and-execute before automatic translation", async () => {
  const fetch = backend(), query = client();
  query.setQueryData<PageDetail>(["page", "page-a"], {
    page: page("page-a", 0), sources: [{ ...source, raw: "" }],
  });
  mount(query);
  const translate = await screen.findByRole("button", { name: "自动翻译" }) as HTMLButtonElement;
  expect(translate.disabled).toBe(true);
  act(() => useWorkspace.getState().setDraft(sourceDraftKey("source", "member"), { content: "新原文" }));
  expect(translate.disabled).toBe(false);
  fireEvent.click(translate);
  expect(await screen.findByRole("heading", { name: "存在未保存的页面" })).toBeTruthy();
  expect(screen.getByRole("list", { name: "未保存草稿的页面" }).textContent).toContain("项目page-a");
  fireEvent.click(screen.getByRole("button", { name: "返回" }));
  expect(useWorkspace.getState().drafts[sourceDraftKey("source", "member")]?.content).toBe("新原文");
  expect(fetch.mock.calls.some(([, options]) => options?.method && options.method !== "GET")).toBe(false);
});

it("rejects a page from another project without rendering or reading its entries", async () => {
  const fetch = backend();
  const base = fetch.getMockImplementation()!;
  fetch.mockImplementation(async (path, options) => {
    if (String(path) === "/api/pages/foreign-page")
      return json({
        page: { ...page("foreign-page", 0), project_id: "other-project" },
        sources: [
          { ...source, page_id: "foreign-page", raw: "其他项目原文" },
        ],
      });
    return base(path, options);
  });
  route.fileId = "foreign-page";
  const query = client();
  query.setQueryData<PageDetail>(["page", "foreign-page"], {
    page: { ...page("foreign-page", 0), project_id: "other-project" },
    sources: [{ ...source, page_id: "foreign-page", raw: "其他项目原文" }],
  });
  render(
    <QueryClientProvider client={query}>
      <NoticeProvider><EditorPage /></NoticeProvider>
    </QueryClientProvider>,
  );
  expect((await screen.findByRole("alert")).textContent).toBe(
    "该文件不属于当前项目。",
  );
  expect(screen.queryByText("其他项目原文")).toBeNull();
  expect(fetch).not.toHaveBeenCalledWith(
    expect.stringContaining("/translations"),
    expect.anything(),
  );
  expect(fetch).not.toHaveBeenCalledWith(
    expect.stringContaining("/api/assets"),
    expect.anything(),
  );
  expect(fetch).not.toHaveBeenCalledWith(
    expect.stringContaining("/terms"),
    expect.anything(),
  );
});

it("shares one glossary between the text original, entry highlights, and sidebar using visible source drafts", async () => {
  const fetch = backend(), base = fetch.getMockImplementation()!;
  fetch.mockImplementation(async (path, options) => String(path) === "/api/projects/project/terms"
    ? json({ base: { id: "bank", project_set_id: "set", source_language: "ja", target_language: "zh-TW", version: 1 },
      terms: ["東京", "大阪"].map((raw, index) => ({ id: `term-${index}`, term_base_id: "bank", source: raw, target: raw, tip: "", type: 2, source_project_name: "作品", created_by: "member", creator_name: "成员", created_at: "2026-10-19" })) })
    : base(path, options));
  const raw = " 東京\n大阪 ";
  useWorkspace.getState().setDraft(sourceDraftKey("source", "member"), { content: raw });
  mount();
  const marked = (selector: string) => [...document.querySelectorAll(`${selector} mark`)].map(mark => mark.textContent);
  await waitFor(() => expect(marked(".text-original")).toEqual(["東京", "大阪"]));
  expect(document.querySelector(".text-original p")?.textContent).toBe(`1${raw}`);
  expect(marked(".source-content")).toEqual(["東京", "大阪"]);
  expect(document.querySelector(".source-content")?.textContent).toBe(raw);
  expect(document.querySelector(".text-original")?.getAttribute("lang")).toBe("ja");
  expect(screen.getByRole("list", { name: "本页匹配术语" }).children).toHaveLength(2);
  act(() => useWorkspace.getState().setDraft(sourceDraftKey("source", "member"), { content: "大阪" }));
  expect(marked(".text-original")).toEqual(["大阪"]);
  expect(marked(".source-content")).toEqual(["大阪"]);
  expect(screen.getByRole("list", { name: "本页匹配术语" }).children).toHaveLength(1);
  expect(fetch.mock.calls.filter(([path]) => String(path).endsWith("/terms"))).toHaveLength(1);
  expect(useWorkspace.getState().drafts[sourceDraftKey("source", "member")].content).toBe("大阪");
});

it("navigates pages in flat order without folder ancestry", async () => {
  backend();
  const view = mount();
  expect((await screen.findAllByText("原文")).length).toBeGreaterThan(0);
  fireEvent.click(
    screen.getAllByRole("button", { name: "下一页" })[0],
  );
  expect(route.navigate).toHaveBeenLastCalledWith({
    to: "/projects/$projectId/pages/$pageId",
    params: { projectId: "project", pageId: "page-b" },
  });
  view.show("page-b");
  fireEvent.click(
    screen.getAllByRole("button", { name: "上一页" })[0],
  );
  await waitFor(() => expect(route.navigate).toHaveBeenLastCalledWith({
    to: "/projects/$projectId/pages/$pageId",
    params: { projectId: "project", pageId: "page-a" },
  }));
});

it("keeps the page draft after a failed save and retries it unchanged", async () => {
  const fetch = backend();
  const base = fetch.getMockImplementation()!;
  let posts = 0;
  fetch.mockImplementation(async (path, options) => {
    const url = String(path);
    if (url === "/api/projects/project/edits") {
      posts++;
      if (posts === 1)
        return new Response(
          JSON.stringify({ error: { code: "internal_error", message: "失败" } }),
          { status: 500 },
        );
      return json({
        pages: [
          {
            page_id: "page-a",
            sources: [
              {
                ...source,
                translation: { ...translation, content: "网络失败后的译文" },
              },
            ],
            translations: [
              { ...translation, content: "网络失败后的译文" },
            ],
            proofs: [],
            source_ids: {},
          },
        ],
      });
    }
    return base(path, options);
  });
  mount();
  const input = (await screen.findByRole("textbox", {
    name: "译文 · 第 1 条",
  })) as HTMLTextAreaElement;
  expect(input.value).toBe("旧译文");
  expect(fetch.mock.calls.some(([path]) => String(path).includes("/sources/source/translations"))).toBe(false);
  fireEvent.change(input, { target: { value: "网络失败后的译文" } });
  expect(
    useWorkspace.getState().drafts[draftKey("source", "member")],
  ).toMatchObject({ content: "网络失败后的译文" });
  const save = screen.getAllByRole("button", {
    name: "保存本页",
  })[0] as HTMLButtonElement;
  expect(save.disabled).toBe(false);
  fireEvent.click(save);
  await waitFor(() => expect(posts).toBe(1));
  await waitFor(() =>
    expect(screen.getByRole("alert").textContent).toContain(
      "服务出现错误",
    ),
  );
  expect(
    useWorkspace.getState().drafts[draftKey("source", "member")],
  ).toMatchObject({ content: "网络失败后的译文" });
  fireEvent.click(save);
  await waitFor(() => expect(posts).toBe(2));
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
});

it("reverts drafts across the whole page including entries beyond the first 50", async () => {
  const fetch = backend(), query = client();
  query.setQueryData<PageDetail>(["page", "page-a"], {
    page: page("page-a", 0),
    sources: Array.from({ length: 51 }, (_, index) => ({ ...source, id: `source-${index}`, order: index + 1, translation: undefined })),
  });
  useWorkspace.getState().setDraft(sourceDraftKey("source-0", "member"), { content: "修改后的原文" });
  useWorkspace.getState().setDraft(draftKey("source-50", "member"), { content: "未显示的译文修改" });
  useWorkspace.getState().setDraft(draftKey("another-page", "member"), { content: "保留其他页修改" });
  mount(query);
  const toolbar = within(await screen.findByRole("toolbar", { name: "原稿编辑工具" }));
  const undo = toolbar.getByRole("button", { name: "撤销本页修改" }) as HTMLButtonElement;
  expect(undo.disabled).toBe(false);
  expect(screen.queryByRole("textbox", { name: "译文 · 第 51 条" })).toBeNull();
  fireEvent.click(undo);
  expect(useWorkspace.getState().drafts).toEqual({ [draftKey("another-page", "member")]: { content: "保留其他页修改" } });
  expect(undo.disabled).toBe(true);
  expect((toolbar.getByRole("button", { name: "保存本页" }) as HTMLButtonElement).disabled).toBe(true);
  expect(document.querySelector(".text-original p")?.textContent).toBe("1原文");
  expect(fetch.mock.calls.some(([, options]) => options?.method && options.method !== "GET")).toBe(false);
});

it("previews recoverable deleted text with proof priority and updates the count on restore", async () => {
  const fetch = backend(), query = client();
  const sources: Source[] = Array.from({ length: 7 }, (_, index) => ({
    ...source, id: `removed-${index}`, order: index + 1, raw: `原文 ${index + 1}`,
    translation: { ...translation, source_id: `removed-${index}`, content: `译文 ${index + 1}` },
  }));
  for (const entry of sources.slice(0, 3))
    entry.proof = { ...translation, source_id: entry.id, content: `已保存校对 ${entry.order}` };
  sources[5].translation = undefined;
  sources[5].raw = " ";
  sources[6].translation = undefined;
  query.setQueryData<PageDetail>(["page", "page-a"], { page: page("page-a", 0), sources });
  for (const entry of sources)
    useWorkspace.getState().setDraft(sourceDraftKey(entry.id, "member"), { content: entry.raw, deleted: true });
  useWorkspace.getState().setDraft(proofDraftKey(sources[0].id, "member"), { content: "校对草稿" });
  useWorkspace.getState().setDraft(draftKey(sources[1].id, "member"), { content: "优先级较低的译文草稿" });
  useWorkspace.getState().setDraft(proofDraftKey(sources[2].id, "member"), { content: "" });
  useWorkspace.getState().setDraft(draftKey(sources[2].id, "member"), { content: "译文草稿" });
  useWorkspace.getState().setDraft(draftKey(sources[4].id, "member"), { content: "" });
  useWorkspace.getState().setDraft(sourceDraftKey(sources[4].id, "member"), { content: "原文草稿", deleted: true });
  mount(query);
  const summary = await screen.findByText("已删除（7）");
  fireEvent.click(summary);
  const deleted = within(summary.closest("details")!);
  for (const text of ["校对草稿", "已保存校对 2", "译文草稿", "译文 4", "原文草稿", "无文本", "原文 7"])
    expect(deleted.getByText(text)).toBeTruthy();
  expect(deleted.getByText("校对草稿").getAttribute("lang")).toBe("zh-TW");
  expect(deleted.getByText("原文 7").getAttribute("lang")).toBe("ja");
  expect(deleted.queryByText("已保存校对 1")).toBeNull();
  expect(deleted.queryByText("已保存校对 3")).toBeNull();
  expect(deleted.queryByText("优先级较低的译文草稿")).toBeNull();
  fireEvent.click(deleted.getByRole("button", { name: "恢复第 1 条" }));
  expect(screen.getByText("已删除（6）")).toBeTruthy();
  expect(useWorkspace.getState().drafts[sourceDraftKey(sources[0].id, "member")]?.deleted).not.toBe(true);
  expect(useWorkspace.getState().drafts[proofDraftKey(sources[0].id, "member")]?.content).toBe("校对草稿");
  expect(fetch.mock.calls.some(([, options]) => options?.method && options.method !== "GET")).toBe(false);
});

it("shows translation and proof together without an editing stage switch", async () => {
  backend();
  mount();
  expect(await screen.findByRole("textbox", { name: "译文 · 第 1 条" })).toBeTruthy();
  expect(screen.getByRole("textbox", { name: "校对正文 · 第 1 条" })).toBeTruthy();
  expect(screen.queryByRole("tablist", { name: "编辑环节" })).toBeNull();
});

it("offers whole-page revert to proofreaders and blocks it while a page save is pending", async () => {
  const fetch = backend(), query = client();
  query.setQueryData(["project", "project"], { ...project, permissions: ["file.read", "translation.select"] });
  useWorkspace.getState().setDraft(proofDraftKey("source", "member"), { content: "待撤销校对" });
  mount(query);
  const toolbar = within(await screen.findByRole("toolbar", { name: "原稿编辑工具" }));
  const undo = toolbar.getByRole("button", { name: "撤销本页修改" }) as HTMLButtonElement;
  expect(undo.disabled).toBe(false);
  expect(toolbar.queryByRole("button", { name: "增加条目" })).toBeNull();
  let finish!: () => void;
  const saving = query.getMutationCache().build(query, {
    mutationKey: ["save-page"],
    mutationFn: () => new Promise<void>(resolve => { finish = resolve; }),
  });
  let pending!: Promise<unknown>;
  act(() => {
    pending = saving.execute({
      identityVersion: useWorkspace.getState().identityVersion,
      scope: { userId: "member", teamId: "team", projectId: "project", pageId: "page-a", sourceIds: ["source"] },
    });
  });
  await waitFor(() => expect(undo.disabled).toBe(true));
  fireEvent.click(undo);
  expect(useWorkspace.getState().drafts[proofDraftKey("source", "member")]).toBeDefined();
  await act(async () => { finish(); await pending; });
  await waitFor(() => expect(undo.disabled).toBe(false));
  fireEvent.click(undo);
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(fetch.mock.calls.some(([, options]) => options?.method && options.method !== "GET")).toBe(false);
});
