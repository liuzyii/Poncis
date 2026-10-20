import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace, draftKey, sourceDraftKey } from "../lib/store";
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
function mount() {
  route.fileId = "page-a";
  const query = client();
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

it("renders the embedded current translation without a per-source translation request", async () => {
  const fetch = backend();
  mount();
  const input = (await screen.findByRole("textbox", { name: "译文 · 第 1 条" })) as HTMLTextAreaElement;
  expect(input.value).toBe("旧译文");
  expect(fetch).not.toHaveBeenCalledWith(
    expect.stringContaining("/api/sources/source/translations"),
    expect.anything(),
  );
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
