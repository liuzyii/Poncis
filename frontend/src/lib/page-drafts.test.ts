import { QueryClient } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { capturePageSave, captureProjectTermSave, PageSaveError, projectPageSources, savePageSnapshot, saveTermSnapshot } from "./page-drafts";
import { draftKey, sourceDraftKey, useWorkspace, type AutomationDraft, type PageDraftScope, type TermDraft } from "./store";
import type { AnalysisTask, FileDetail, ProjectDetail, Source, Task, Term, Translation } from "./types";

const user = { id: "actor", name: "测试", email: "actor@example.invalid", admin: false, disabled: false, is_placeholder: false };
const source: Source = { id: "original", file_version_id: "version", content: "原文", x: 0.2, y: 0.3, position_type: "inside",
  order_key: 1, requirement: "required", archived: false, version: 1, text_version: 1 };
const scope: PageDraftScope = { userId: user.id, teamId: "team", projectId: "project", fileId: "page", versionId: "version", targetId: "target", sourceIds: [source.id] };
const project = { project: { id: "project", team_id: "team", status: "active" }, targets: [{ id: "target" }],
  permissions: ["source.edit", "translation.edit", "project.manage"] } as ProjectDetail;
const initial: FileDetail = { file: { id: "page", project_id: "project", active_version_id: "version", kind: "image" } as FileDetail["file"],
  versions: [{ id: "version", file_id: "page", source_set_version: 1 } as FileDetail["versions"][number]], sources: [source] };
const originalKey = sourceDraftKey(source.id, user.id), translationKey = draftKey(source.id, "target", user.id);
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done; }); return { promise, resolve }; }
function client(cached = true) {
  const value = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  if (cached) { value.setQueryData(["project", "project"], project); value.setQueryData(["file", "page"], structuredClone(initial)); }
  return value;
}
function termDraft(): TermDraft {
  return { key: "terms", userId: user.id, teamId: "team", projectId: "project", fileId: "page", versionId: "version", baseId: "bank",
    proposals: [{ candidateId: "candidate-1", source: "東京", target: "东京", tip: "地名" }],
    receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false } };
}
function generated(): [string, AutomationDraft] {
  const task = { id: "task", project_id: "project", file_id: "page", file_version_id: "version", target_id: "target",
    status: "awaiting_save", error: null, source_set_version: 1, captured_sources: [], captured_translations: {},
    result: { items: [{ item_key: "candidate", content: "识别原文", x: 0.4, y: 0.5, position_type: "inside", translation: "" }] },
    arguments: { file_version_id: "version", source_set_version: 1, mode: "both", overwrite: true } } as AnalysisTask;
  return ["actor:team:project:page:version:analysis:task", { kind: "analysis", task, result: structuredClone(task.result!) }];
}
beforeEach(() => {
  vi.restoreAllMocks(); useWorkspace.getState().reset(); useWorkspace.setState({ user, activeTeamId: "team", drafts: {}, automationDrafts: {}, termDrafts: {} });
  useWorkspace.getState().registerPage(scope);
});

it("freezes manual, automation and terminology edits at the same save click", () => {
  const [key, automation] = generated();
  useWorkspace.getState().setDraft(originalKey, { content: "点击时原文", baseVersion: 1 });
  useWorkspace.getState().setAutomationDraft(key, automation);
  useWorkspace.getState().setTermDraft("terms", termDraft());
  const snapshot = capturePageSave(client(), scope);
  useWorkspace.getState().setDraft(originalKey, { content: "继续输入", baseVersion: 1 });
  useWorkspace.getState().setAutomationDraft(key, { ...automation, result: { items: [{ ...automation.result.items[0], content: "新的自动化编辑" }] } });
  useWorkspace.getState().setTermDraft("terms", { ...termDraft(), proposals: [{ ...termDraft().proposals[0], target: "新译文" }] });
  expect(snapshot.manual[originalKey].content).toBe("点击时原文");
  expect(snapshot.automation[0][1].result.items[0].content).toBe("识别原文");
  expect(snapshot.terms[0].proposals[0].target).toBe("东京");
});

it("projects manual originals and marker coordinates into the same manuscript state", () => {
  const projected = projectPageSources([source], [], { [originalKey]: { content: "正在编辑", baseVersion: 1, sourceChanges: { x: 0.8, y: 0.9 } } }, user.id);
  expect(projected[0]).toMatchObject({ content: "正在编辑", x: 0.8, y: 0.9 });
  expect(source.content).toBe("原文");
});

it("saves a closed page without cached page or project data and retains continued typing", async () => {
  const query = client(false), gate = deferred<Response>(), writes: unknown[] = [];
  useWorkspace.getState().setDraft(translationKey, { content: "提交译文", baseVersion: 0 });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, options) => {
    if (String(input) === "/api/projects/project") return new Response(JSON.stringify(project));
    if (String(input) === "/api/files/page") return new Response(JSON.stringify(initial));
    writes.push(JSON.parse(options!.body as string)); return gate.promise;
  });
  const saving = savePageSnapshot(query, capturePageSave(query, scope));
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  useWorkspace.getState().setDraft(translationKey, { content: "继续输入", baseVersion: 0 });
  gate.resolve(new Response(JSON.stringify({ id: "translation", source_id: source.id, target_id: "target", content: "提交译文", version: 1 } as Translation)));
  expect(await saving).toMatchObject({ saved: 1, remaining: 1, conflicts: [] });
  expect(writes).toEqual([{ target_id: "target", content: "提交译文" }]);
  expect(useWorkspace.getState().drafts[translationKey]).toMatchObject({ content: "继续输入", baseVersion: 1 });
});

it("reports partial success and keeps the unsent or failed edit rather than claiming all edits saved", async () => {
  const query = client(), updated = { ...source, content: "已提交原文", version: 2, text_version: 2 };
  useWorkspace.getState().setDraft(originalKey, { content: updated.content, baseVersion: 1 });
  useWorkspace.getState().setDraft(translationKey, { content: "失败译文", baseVersion: 0 });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, options) => {
    if (options?.method === "PATCH") return new Response(JSON.stringify(updated));
    if (options?.method === "PUT") return new Response(JSON.stringify({ error: { code: "internal_error", message: "Internal server error" } }), { status: 500 });
    expect(String(input)).toBe("/api/files/page"); return new Response(JSON.stringify({ ...initial, sources: [updated] }));
  });
  const failure = await savePageSnapshot(query, capturePageSave(query, scope)).catch(error => error);
  expect(failure).toBeInstanceOf(PageSaveError); expect(failure.saved).toBe(1);
  expect(failure.message).toContain("已保存 1 项");
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
  expect(useWorkspace.getState().drafts[translationKey]?.content).toBe("失败译文");
});

it("processes an automation receipt after navigating away and preserves edits on the acknowledged real source", async () => {
  const query = client(), [key, automation] = generated(), gate = deferred<Response>(), added = { ...source, id: "created", content: "识别原文", x: 0.4, y: 0.5 };
  useWorkspace.getState().setAutomationDraft(key, automation);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_input, options) => options?.method === "POST" ? gate.promise :
    new Response(JSON.stringify({ ...initial, sources: [source, added] })));
  const saving = savePageSnapshot(query, capturePageSave(query, scope));
  await vi.waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([, options]) => options?.method === "POST")).toBe(true));
  useWorkspace.getState().setAutomationDraft(key, { ...automation, result: { items: [{ ...automation.result.items[0], content: "保存期间继续输入" }] } });
  // No route observer is required for the acknowledgement.
  query.setQueryData(["file", "another-page"], { ...initial, file: { ...initial.file, id: "another-page" } });
  gate.resolve(new Response(JSON.stringify({ ...automation.task, status: "succeeded", applied_items: { candidate: "created" } })));
  expect(await saving).toMatchObject({ saved: 1, remaining: 1 });
  expect(useWorkspace.getState().automationDrafts[key]).toBeUndefined();
  expect(useWorkspace.getState().drafts[sourceDraftKey("created", user.id)]).toMatchObject({ content: "保存期间继续输入", baseVersion: 1 });
  expect(query.getQueryData<Task>(["task", "analysis", "task"])?.status).toBe("succeeded");
});

it("retains conflicting terminology candidates with the actual conflict returned by the server", async () => {
  const query = client(), draft = termDraft(), conflict = { source: "東京", existing: "东京都", proposed: "东京" };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...draft.receipt, added: { count: 0, terms: [] }, conflicts: [conflict] })));
  expect(await savePageSnapshot(query, capturePageSave(query, scope))).toEqual({ saved: 0, remaining: 1, conflicts: [conflict] });
  expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({ candidateId: "candidate-1", conflict });
});

it("links a terminology candidate to its saved ID even when its source word changes during save", async () => {
  const query = client(), draft = termDraft(), gate = deferred<Response>(), writes: { path: string; body: unknown }[] = [];
  const accepted = { id: "term-id", term_base_id: "bank", source: "東京", target: "东京", tip: "地名", version: 1 } as Term;
  useWorkspace.getState().setTermDraft(draft.key, draft);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, options) => {
    const body = JSON.parse(options!.body as string); writes.push({ path: String(input), body });
    return options?.method === "POST" ? gate.promise : new Response(JSON.stringify({ ...accepted, ...body, version: 2 }));
  });
  const saving = savePageSnapshot(query, capturePageSave(query, scope));
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  useWorkspace.getState().setTermDraft(draft.key, { ...draft, proposals: [{ ...draft.proposals[0], source: "江戸" }] });
  gate.resolve(new Response(JSON.stringify({ ...draft.receipt, added: { count: 1, terms: [accepted] } })));
  expect(await saving).toMatchObject({ saved: 1, remaining: 1 });
  expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({ source: "江戸", savedTerm: accepted });
  expect(await savePageSnapshot(query, capturePageSave(query, scope))).toMatchObject({ saved: 1, remaining: 0 });
  expect(writes[1]).toEqual({ path: "/api/terms/term-id", body: { source: "江戸", target: "东京", tip: "地名", expected_version: 1 } });
});

it("uses the authoritative source receipt without depending on a redundant page read", async () => {
  const query = client(), gate = deferred<Response>(), updated = { ...source, content: "已提交", version: 2, text_version: 2 };
  useWorkspace.getState().setDraft(originalKey, { content: updated.content, baseVersion: 1 });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => options?.method === "PATCH" ? gate.promise : Promise.reject(new Error("读取失败")));
  const saving = savePageSnapshot(query, capturePageSave(query, scope));
  await vi.waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(true));
  useWorkspace.getState().setDraft(originalKey, { content: "继续修改", baseVersion: 1 });
  gate.resolve(new Response(JSON.stringify(updated)));
  expect(await saving).toMatchObject({ saved: 1, remaining: 1 });
  expect(vi.mocked(fetch).mock.calls.filter(([, options]) => !options?.method || options.method === "GET")).toEqual([]);
  expect(query.getQueryData<FileDetail>(["file", "page"])?.sources[0]).toEqual(updated);
  expect(useWorkspace.getState().drafts[originalKey]).toMatchObject({ content: "继续修改", baseVersion: 2 });
});

it("uses the explicitly acknowledged automation revision for remaining manual fields in the same snapshot", async () => {
  const query = client(), [key, automation] = generated(), afterAutomation = { ...source, content: "人工原文", version: 2, text_version: 2 };
  automation.result.items[0].source_id = source.id;
  automation.task = { ...automation.task, captured_sources: [source] };
  useWorkspace.getState().setAutomationDraft(key, automation);
  useWorkspace.getState().setDraft(originalKey, { content: "人工原文", baseVersion: 1, sourceChanges: { requirement: "ignored" } });
  const writes: Record<string, unknown>[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    if (options?.method === "POST") return new Response(JSON.stringify({ ...automation.task, status: "succeeded", applied_items: { candidate: source.id } }));
    if (options?.method === "PATCH") {
      const body = JSON.parse(options.body as string); writes.push(body);
      expect(body.expected_version).toBe(2);
      return new Response(JSON.stringify({ ...afterAutomation, ...body, version: 3 }));
    }
    return new Response(JSON.stringify({ ...initial, sources: [afterAutomation] }));
  });
  expect(await savePageSnapshot(query, capturePageSave(query, scope))).toMatchObject({ saved: 2, remaining: 0 });
  expect(writes).toEqual([{ expected_version: 2, content: "人工原文", requirement: "ignored" }]);
});

it("does not roll a newer collaborated original back when an older save receipt arrives", async () => {
  const query = client(), gate = deferred<Response>(), accepted = { ...source, content: "本次保存", version: 2, text_version: 2 },
    newer = { ...source, content: "后续协作修改", version: 3, text_version: 3 };
  useWorkspace.getState().setDraft(originalKey, { content: accepted.content, baseVersion: 1 });
  vi.spyOn(globalThis, "fetch").mockReturnValue(gate.promise);
  const saving = savePageSnapshot(query, capturePageSave(query, scope));
  await vi.waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(true));
  query.setQueryData(["file", "page"], { ...initial, sources: [newer] });
  gate.resolve(new Response(JSON.stringify(accepted)));
  expect(await saving).toMatchObject({ saved: 1, remaining: 0 });
  expect(query.getQueryData<FileDetail>(["file", "page"])?.sources[0]).toEqual(newer);
});

it("recovers a committed automation receipt after a failed read without applying it twice", async () => {
  const query = client(), [key, automation] = generated(), added = { ...source, id: "created", content: "识别原文", x: 0.4, y: 0.5 };
  useWorkspace.getState().setAutomationDraft(key, automation);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => options?.method === "POST" ?
    new Response(JSON.stringify({ ...automation.task, status: "succeeded", applied_items: { candidate: "created" } })) : Promise.reject(new Error("读取失败")));
  const first = await savePageSnapshot(query, capturePageSave(query, scope)).catch(error => error);
  expect(first.saved).toBe(1);
  const confirmed = useWorkspace.getState().automationDrafts[key];
  expect(confirmed.applied?.task.status).toBe("succeeded");
  useWorkspace.getState().setAutomationDraft(key, { ...confirmed, result: { items: [{ ...confirmed.result.items[0], content: "读取失败后继续修改" }] } });
  vi.mocked(fetch).mockImplementation(async () => new Response(JSON.stringify({ ...initial, sources: [source, added] })));
  expect(await savePageSnapshot(query, capturePageSave(query, scope))).toMatchObject({ saved: 0, remaining: 1 });
  expect(vi.mocked(fetch).mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
  expect(useWorkspace.getState().automationDrafts[key]).toBeUndefined();
  expect(useWorkspace.getState().drafts[sourceDraftKey("created", user.id)]).toMatchObject({ content: "读取失败后继续修改", baseVersion: 1 });
});

it("saves project terminology independently of pages and does not submit an acknowledged frozen candidate twice", async () => {
  const query = client(), draft = { ...termDraft(), fileId: "", versionId: "" };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const first = captureProjectTermSave(query, scope), second = captureProjectTermSave(query, scope);
  expect(capturePageSave(query, scope).terms).toEqual([]);
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...draft.receipt, added: { count: 1, terms: [{ id: "new-term", source: "東京" }] } })));
  expect(await saveTermSnapshot(query, first)).toMatchObject({ saved: 1, remaining: 0 });
  expect(await saveTermSnapshot(query, second)).toMatchObject({ saved: 0, remaining: 0 });
  expect(vi.mocked(fetch)).toHaveBeenCalledOnce();
  expect(vi.mocked(fetch).mock.calls[0][0]).toBe("/api/projects/project/extracted-terms/apply");
});

it("freezes project terms alongside page edits, even if terms are edited before their turn", async () => {
  const query = client(), draft = { ...termDraft(), fileId: "", versionId: "" };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const snapshot = captureProjectTermSave(query, scope), accepted = { id: "new-term", source: "東京", target: "东京", tip: "地名", version: 1 };
  useWorkspace.getState().setTermDraft(draft.key, { ...draft, proposals: [{ ...draft.proposals[0], target: "继续输入" }] });
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...draft.receipt, added: { count: 1, terms: [accepted] } })));
  expect(await saveTermSnapshot(query, snapshot)).toMatchObject({ saved: 1, remaining: 1 });
  expect(JSON.parse(vi.mocked(fetch).mock.calls[0][1]!.body as string)).toEqual({ base_id: "bank", terms: [{ source: "東京", target: "东京", tip: "地名" }] });
  expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({ target: "继续输入", savedTerm: accepted });
});

it("keeps a deleted original's draft and explains why it cannot be saved", async () => {
  const query = client(); query.setQueryData(["file", "page"], { ...initial, sources: [] });
  useWorkspace.getState().setDraft(originalKey, { content: "被删除条目的文字", baseVersion: 1 });
  vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("不应写入"));
  await expect(savePageSnapshot(query, capturePageSave(query, scope))).rejects.toThrow("条目已被删除或清空");
  expect(useWorkspace.getState().drafts[originalKey]?.content).toBe("被删除条目的文字");
  expect(fetch).not.toHaveBeenCalled();
});
