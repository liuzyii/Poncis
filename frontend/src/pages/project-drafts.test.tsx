import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { DraftIndicator } from "../components/draft-indicator";
import { draftKey, useWorkspace, type PageDraftScope, type TermDraft } from "../lib/store";
import type { ProjectDetail, Page, User } from "../lib/types";
import { ProjectPage } from "./projects";

const saves = vi.hoisted(() => ({ capture: vi.fn(), save: vi.fn(), terms: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "project" }), useNavigate: () => vi.fn(),
  Link: ({ children, to, params, ...props }: any) => <a {...props} href={Object.entries(params || {}).reduce(
    (url, [key, value]) => url.replace(`$${key}`, String(value)), to)}>{children}</a>,
}));
vi.mock("../lib/queries", async original => ({ ...await original<typeof import("../lib/queries")>(), useCollaboration: () => true }));
vi.mock("../lib/automation-drafts", async original => ({ ...await original<typeof import("../lib/automation-drafts")>(), useProjectAutomationDrafts: () => undefined }));
vi.mock("../lib/page-drafts", async original => ({ ...await original<typeof import("../lib/page-drafts")>(),
  capturePageSave: (...args: unknown[]) => saves.capture(...args), saveProjectSnapshots: (...args: unknown[]) => saves.save(...args) }));
vi.mock("../components/file-preview", () => ({ FilePreview: ({ file, unsaved }: { file: Page; unsaved: boolean }) =>
  <div>{file.display_name}{unsaved && <DraftIndicator name={file.display_name} />}</div> }));
vi.mock("../components/tasks", () => ({ TasksPanel: () => null }));
vi.mock("../components/project-automation", () => ({ ProjectAutomation: () => null }));

const user: User = { id: "member", name: "甲", email: "a@example.test", admin: false, disabled: false, is_placeholder: false };
const detail: ProjectDetail = { project: { id: "project", team_id: "team", name: "项目", description: "", source_language: "ja", status: "active", created_at: "2026-01-01", version: 1 },
  permissions: ["file.read", "source.edit", "translation.edit"] };
const files: Page[] = ["one", "two"].map((id, index) => ({ id, project_id: "project",
  name: `${id}.jpg`, display_name: id, kind: "image", order_key: index, asset_id: null }));
const scope = (id: string, projectId = "project"): PageDraftScope => ({ userId: user.id, teamId: "team", projectId, pageId: id, sourceIds: [`source-${id}`] });
const json = (data: unknown) => new Response(JSON.stringify(data), { headers: { "Content-Type": "application/json" } });
beforeEach(() => {
  sessionStorage.clear(); localStorage.clear(); useWorkspace.getState().reset(); saves.capture.mockReset(); saves.save.mockReset(); saves.terms.mockReset();
  useWorkspace.getState().setUser(user); useWorkspace.getState().setActiveTeam("team");
  saves.capture.mockImplementation((page) => ({ scope: page, manual: structuredClone(useWorkspace.getState().drafts) }));
  saves.save.mockImplementation(async (_client, pages) => {
    for (const snapshot of pages) {
      const key = draftKey(`source-${snapshot.scope.pageId}`, user.id);
      useWorkspace.getState().clearDraft(key);
    }
    return { remaining: 0, savedPages: pages.length };
  });
  saves.terms.mockImplementation(async (_client, snapshot) => {
    for (const term of snapshot.terms) useWorkspace.getState().setTermDraft(term.key, null);
    return { saved: 1, conflicts: [] };
  });
  vi.stubGlobal("fetch", vi.fn(async input => {
    const path = String(input).replace(/^\/api/, "");
    if (path === "/projects/project") return json(detail);
    if (path.startsWith("/projects/project/pages")) return json(files);
    if (path.includes("progress")) return json({ required_count: 2, translated_count: 0, selected_count: 0 });
    throw new Error(`Unexpected read: ${path}`);
  }));
});
afterEach(() => { vi.unstubAllGlobals(); });
function draft(id: string, projectId?: string) {
  useWorkspace.getState().registerPage(scope(id, projectId));
  useWorkspace.getState().setDraft(draftKey(`source-${id}`, user.id), { content: `草稿-${id}` });
}
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><NoticeProvider><ProjectPage /></NoticeProvider></QueryClientProvider>);
}
async function saveAll() {
  const button = screen.getByRole("button", { name: /保存全部/ });
  await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(button);
}
it("marks dirty pages and saves all project pages even when search hides one", async () => {
  draft("one"); draft("two"); draft("elsewhere", "another-project"); mount();
  await screen.findByRole("img", { name: "one 有未保存修改" });
  expect(screen.getByRole("img", { name: "two 有未保存修改" })).toBeTruthy();
  fireEvent.change(screen.getByRole("searchbox", { name: "搜索页面" }), { target: { value: "one" } });
  expect(screen.queryByRole("img", { name: "two 有未保存修改" })).toBeNull();
  await saveAll();
  await screen.findByText("已保存 2 页。");
  expect(saves.save.mock.calls.map(call => call[1].map((page: { scope: PageDraftScope }) => page.scope.pageId))).toEqual([["one", "two"]]);
  expect(screen.queryByRole("img", { name: "one 有未保存修改" })).toBeNull();
  expect(useWorkspace.getState().drafts[draftKey("source-elsewhere", user.id)]).toBeTruthy();
});
it("freezes every page before saving and leaves new typing for the next save", async () => {
  draft("one"); draft("two"); let finish!: () => void;
  saves.save.mockImplementationOnce(() => new Promise(resolve => { finish = () => resolve({ remaining: 0, savedPages: 2 }); }));
  mount(); await screen.findByRole("img", { name: "one 有未保存修改" });
  await saveAll();
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setDraft(draftKey("source-two", user.id), { content: "后来输入" }));
  await act(async () => finish());
  const first = saves.save.mock.calls[0][1] as { manual: Record<string, { content: string }> }[];
  expect(first.find(page => page.manual[draftKey("source-two", user.id)])?.manual[draftKey("source-two", user.id)].content).toBe("草稿-two");
  expect(useWorkspace.getState().drafts[draftKey("source-two", user.id)].content).toBe("后来输入");
  await saveAll();
  await waitFor(() => expect(saves.save).toHaveBeenCalledTimes(2));
  const second = saves.save.mock.calls[1][1] as { manual: Record<string, { content: string }> }[];
  expect(second.find(page => page.manual[draftKey("source-two", user.id)])?.manual[draftKey("source-two", user.id)].content).toBe("后来输入");
});
it("keeps every page dirty when the batch transaction fails", async () => {
  draft("one"); draft("two"); saves.save.mockRejectedValueOnce(new Error("保存结果未知，请核对服务器数据后再操作。"));
  mount(); await screen.findByRole("img", { name: "one 有未保存修改" });
  await saveAll();
  await screen.findByText("保存结果未知，请核对服务器数据后再操作。");
  expect(screen.getByRole("img", { name: "one 有未保存修改" })).toBeTruthy();
  expect(screen.getByRole("img", { name: "two 有未保存修改" })).toBeTruthy();
  expect((screen.getByRole("button", { name: /保存全部/ }) as HTMLButtonElement).disabled).toBe(false);
});
it("keeps project terminology out of the page dirty state and save-all batch", async () => {
  const terms: TermDraft = { key: "project-terms", userId: user.id, teamId: "team", projectId: "project", baseId: "bank",
    proposals: [{ source: "東京", target: "东京", tip: "地名" }],
  };
  useWorkspace.getState().setTermDraft(terms.key, terms); mount();
  await screen.findByText("one");
  expect(screen.queryByRole("img", { name: /有未保存修改/ })).toBeNull();
  expect((screen.getByRole("button", { name: "保存全部" }) as HTMLButtonElement).disabled).toBe(true);
  expect(saves.capture).not.toHaveBeenCalled();
  expect(saves.save).not.toHaveBeenCalled();
});
