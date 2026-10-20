import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import type { Page, PageDetail, ProjectDetail, Proof, Source, Translation } from "../lib/types";
import { EditorPage } from "./editor";

const state = vi.hoisted(() => ({
  pageId: "page",
  status: "active",
  permissions: ["file.edit", "source.edit", "translation.edit"],
}));
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "project", pageId: state.pageId }),
  useNavigate: () => vi.fn(),
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
}));
vi.mock("../lib/queries", () => ({
  useProject: () => ({
    data: {
      ...project,
      project: { ...project.project, status: state.status },
      permissions: state.permissions,
    },
    isPending: false,
  }),
  useFiles: () => ({ data: pages }),
  useCollaboration: () => true,
}));
vi.mock("../lib/automation-drafts", () => ({ useProjectAutomationDrafts: () => undefined }));
vi.mock("../components/term-tables", () => ({ TermsPanel: () => null }));
vi.mock("../components/tasks", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../components/tasks")>()),
  PrefillButton: () => null,
}));

const project: ProjectDetail = {
  project: {
    id: "project",
    team_id: "team",
    project_set_id: "set",
    name: "第一话",
    description: "",
    source_language: "ja",
    status: "active",
    created_at: "2026-10-10T00:00:00Z",
    version: 1,
  },
  permissions: [],
};
const page = (id: string, order: number, kind: "image" | "text" = "text"): Page => ({
  id,
  project_id: "project",
  name: `${id}.${kind === "text" ? "txt" : "jpg"}`,
  display_name: id,
  kind,
  order_key: order,
  asset_id: kind === "image" ? "asset" : null,
});
const pages = [page("page", 1), page("second", 2)];
const translation: Translation = {
  id: "translation",
  source_id: "source",
  content: "当前译文",
  created_by: "member",
  creator_name: "成员",
  created_at: null,
};
const source: Source = {
  id: "source",
  page_id: "page",
  order: 1,
  raw: "当前原文",
  x: null,
  y: null,
  position_type: null,
  translation,
};
const proof: Proof = {
  id: "proof",
  source_id: "source",
  content: "校对后正文",
  created_by: "member",
  creator_name: "成员",
  created_at: null,
};
const attached = (value: Source): PageDetail => ({ page: pages[0], sources: [value] });

beforeEach(() => {
  sessionStorage.clear();
  state.pageId = "page";
  state.status = "active";
  state.permissions = ["file.edit", "source.edit", "translation.edit"];
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "member",
    name: "译者",
    email: "translator@example.invalid",
    admin: false,
    disabled: false,
    is_placeholder: false,
  });
  useWorkspace.getState().setActiveTeam("team");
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

function mount(detail: PageDetail, progress = { required_count: 1, translated_count: 1, proofread_count: 0 }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
  client.setQueryData(["project", "project"], {
    ...project,
    project: { ...project.project, status: state.status },
    permissions: state.permissions,
  });
  client.setQueryData(["pages", "project"], pages);
  client.setQueryData(["page", state.pageId], detail);
  client.setQueryData(["progress", "project", state.pageId], progress);
  render(
    <QueryClientProvider client={client}>
      <NoticeProvider><EditorPage /></NoticeProvider>
    </QueryClientProvider>,
  );
  return client;
}

it("renders a flat text page with its original and current translation", async () => {
  mount(attached(source));
  expect((await screen.findAllByText("当前原文")).length).toBeGreaterThan(0);
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(input.value).toBe("当前译文");
  expect(screen.queryByLabelText("查看原稿版本")).toBeNull();
  expect(screen.getAllByText("第一话").length).toBeGreaterThan(0);
});

it("does not freeze this page while another page is clearing its entries", async () => {
  const client = mount(attached(source));
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  fireEvent.change(screen.getByRole("textbox", { name: "原文 · 第 1 条" }), { target: { value: "当前页的修改" } });
  const save = screen.getAllByRole("button", { name: "保存本页" })[0] as HTMLButtonElement;
  await waitFor(() => expect(save.disabled).toBe(false));
  let finish!: () => void;
  const mutation = client.getMutationCache().build(client, {
    mutationKey: ["clear-sources", "second"], mutationFn: () => new Promise<void>(resolve => { finish = resolve; }),
  });
  let pending!: Promise<void>;
  await act(async () => { pending = mutation.execute(undefined); });
  expect(save.disabled).toBe(false);
  await act(async () => { finish(); await pending; });
  const samePage = client.getMutationCache().build(client, {
    mutationKey: ["clear-sources", "page"], mutationFn: () => new Promise<void>(resolve => { finish = resolve; }),
  });
  await act(async () => { pending = samePage.execute(undefined); });
  await waitFor(() => expect(save.disabled).toBe(true));
  await act(async () => { finish(); await pending; });
});

it("saves the page draft through one page transaction and clears it on receipt", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    if (String(path).startsWith("/api/projects/project/progress"))
      return new Response(JSON.stringify({ required_count: 1, translated_count: 1, proofread_count: 0 }));
    return new Response(JSON.stringify({
      pages: [{
        page_id: "page",
        sources: [{ ...source, raw: "修改后的原文" }],
        translations: [translation],
        source_ids: {},
      }],
    }));
  });
  const client = mount(attached(source));
  fireEvent.click(screen.getByRole("button", { name: "编辑第 1 条原文" }));
  const original = screen.getByRole("textbox", { name: "原文 · 第 1 条" }) as HTMLTextAreaElement;
  fireEvent.change(original, { target: { value: "修改后的原文" } });
  const save = screen.getAllByRole("button", { name: "保存本页" })[0] as HTMLButtonElement;
  await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(save);
  await waitFor(() => expect(fetch.mock.calls.some(([path]) => path === "/api/projects/project/edits")).toBe(true));
  expect(fetch).toHaveBeenCalledWith("/api/projects/project/edits", expect.objectContaining({
    method: "POST",
    body: JSON.stringify({
      pages: [{
        page_id: "page",
        entries: [{
          source_id: "source",
          source: { raw: "修改后的原文" },
        }],
      }],
    }),
  }));
  await waitFor(() => expect(useWorkspace.getState().drafts[sourceDraftKey("source", "member")]).toBeUndefined());
  expect(client.getQueryData<PageDetail>(["page", "page"])).toBeTruthy();
});

it("disables page edits and saves for an archived project", async () => {
  state.status = "archived";
  mount(attached(source));
  expect((await screen.findAllByText("当前原文")).length).toBeGreaterThan(0);
  expect(screen.queryByRole("button", { name: "保存本页" })).toBeNull();
  expect(screen.queryByRole("button", { name: "增加条目" })).toBeNull();
});

it("shows the proof text read-only in the proofreading stage", async () => {
  mount(attached({ ...source, proof }));
  fireEvent.click(screen.getByRole("tab", { name: "校对" }));
  const input = screen.getByRole("textbox", { name: "校对正文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(input.value).toBe("校对后正文");
  expect(input.disabled).toBe(true);
});
