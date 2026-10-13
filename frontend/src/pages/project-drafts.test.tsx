import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { DraftIndicator } from "../components/draft-indicator";
import { draftKey, useWorkspace, type PageDraftScope, type TermDraft } from "../lib/store";
import type { ProjectDetail, ProjectFile, User } from "../lib/types";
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
  capturePageSave: (...args: unknown[]) => saves.capture(...args), savePageSnapshot: (...args: unknown[]) => saves.save(...args),
  saveTermSnapshot: (...args: unknown[]) => saves.terms(...args) }));
vi.mock("../components/file-preview", () => ({ FilePreview: ({ file, unsaved }: { file: ProjectFile; unsaved: boolean }) =>
  <div>{file.display_name}{unsaved && <DraftIndicator name={file.display_name} />}</div> }));
vi.mock("../components/tasks", () => ({ TasksPanel: () => null }));
vi.mock("../components/project-automation", () => ({ ProjectAutomation: () => null }));

const user: User = { id: "member", name: "甲", email: "a@example.test", admin: false, disabled: false, is_placeholder: false };
const detail: ProjectDetail = { project: { id: "project", team_id: "team", name: "项目", description: "", source_language: "ja", tags: [], status: "active", created_at: "2026-01-01", version: 1 },
  targets: [{ id: "target", project_id: "project", language_code: "zh", description: "", version: 1 }], permissions: ["file.read", "source.edit", "translation.edit"] };
const files: ProjectFile[] = ["one", "two"].map((id, index) => ({ id, project_id: "project", parent_id: null,
  name: `${id}.jpg`, display_name: id, kind: "image", order_key: index, active_version_id: `version-${id}`, archived: false, version: 1 }));
const scope = (id: string, projectId = "project"): PageDraftScope => ({ userId: user.id, teamId: "team", projectId, fileId: id,
  versionId: `version-${id}`, targetId: "target", sourceIds: [`source-${id}`] });
const json = (data: unknown) => new Response(JSON.stringify(data), { headers: { "Content-Type": "application/json" } });
beforeEach(() => {
  sessionStorage.clear(); localStorage.clear(); useWorkspace.getState().reset(); saves.capture.mockReset(); saves.save.mockReset(); saves.terms.mockReset();
  useWorkspace.getState().setUser(user); useWorkspace.getState().setActiveTeam("team");
  saves.capture.mockImplementation((_client, page) => ({ scope: page, manual: structuredClone(useWorkspace.getState().drafts) }));
  saves.save.mockImplementation(async (_client, snapshot) => {
    const key = draftKey(`source-${snapshot.scope.fileId}`, "target", user.id);
    useWorkspace.getState().clearDraft(key, snapshot.manual[key]?.content);
    return { saved: 1, remaining: 0, conflicts: [] };
  });
  saves.terms.mockImplementation(async (_client, snapshot) => {
    for (const term of snapshot.terms) useWorkspace.getState().setTermDraft(term.key, null);
    return { saved: 1, remaining: 0, conflicts: [] };
  });
  vi.stubGlobal("fetch", vi.fn(async input => {
    const path = String(input).replace(/^\/api/, "");
    if (path === "/projects/project") return json(detail);
    if (path.startsWith("/projects/project/files")) return json(files);
    if (path.includes("progress")) return json({ required_count: 2, translated_count: 0, selected_count: 0 });
    throw new Error(`Unexpected read: ${path}`);
  }));
});
afterEach(() => { vi.unstubAllGlobals(); });
function draft(id: string, projectId?: string) {
  useWorkspace.getState().registerPage(scope(id, projectId));
  useWorkspace.getState().setDraft(draftKey(`source-${id}`, "target", user.id), { content: `草稿-${id}`, baseVersion: 1 });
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
  expect(saves.save.mock.calls.map(call => call[1].scope.fileId)).toEqual(["one", "two"]);
  expect(screen.queryByRole("img", { name: "one 有未保存修改" })).toBeNull();
  expect(useWorkspace.getState().drafts[draftKey("source-elsewhere", "target", user.id)]).toBeTruthy();
});
it("freezes every page before saving and leaves new typing for the next save", async () => {
  draft("one"); draft("two"); let finish!: () => void;
  saves.save.mockImplementationOnce(() => new Promise(resolve => { finish = () => resolve({ saved: 1, remaining: 0, conflicts: [] }); }));
  mount(); await screen.findByRole("img", { name: "one 有未保存修改" });
  await saveAll();
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setDraft(draftKey("source-two", "target", user.id), { content: "后来输入", baseVersion: 1 }));
  await act(async () => finish());
  await waitFor(() => expect(saves.save).toHaveBeenCalledTimes(2));
  expect(saves.save.mock.calls[1][1].manual[draftKey("source-two", "target", user.id)].content).toBe("草稿-two");
  expect(useWorkspace.getState().drafts[draftKey("source-two", "target", user.id)].content).toBe("后来输入");
});
it("keeps a failed page dirty, saves the other page and gives an actionable page link", async () => {
  draft("one"); draft("two"); saves.save.mockRejectedValueOnce(new Error("原文已被修改，请在工作台核对后保存。"));
  mount(); await screen.findByRole("img", { name: "one 有未保存修改" });
  await saveAll();
  await screen.findByText(/已保存 1 \/ 2 页/);
  expect(screen.getByRole("link", { name: "one" }).getAttribute("href")).toBe("/projects/project/files/one");
  expect(screen.getByRole("img", { name: "one 有未保存修改" })).toBeTruthy();
  expect(screen.queryByRole("img", { name: "two 有未保存修改" })).toBeNull();
});
it("saves project terminology once without inventing a dirty page or requesting an empty file", async () => {
  const terms: TermDraft = { key: "project-terms", userId: user.id, teamId: "team", projectId: "project", fileId: "", versionId: "", baseId: "bank",
    proposals: [{ source: "東京", target: "东京", tip: "地名" }],
    receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
  useWorkspace.getState().setTermDraft(terms.key, terms); mount();
  await screen.findByRole("button", { name: /保存全部\s*1 个术语/ });
  await saveAll();
  await screen.findByText("已保存 1 个本话术语候选。");
  expect(saves.capture).not.toHaveBeenCalled(); expect(saves.save).not.toHaveBeenCalled();
  expect(saves.terms).toHaveBeenCalledTimes(1);
  expect(saves.terms.mock.calls[0][1].terms[0].proposals[0]).toMatchObject({ source: "東京", target: "东京", candidateId: expect.any(String) });
  expect(screen.queryByRole("img", { name: "one 有未保存修改" })).toBeNull();
  expect((screen.getByRole("button", { name: "保存全部" }) as HTMLButtonElement).disabled).toBe(true);
});
