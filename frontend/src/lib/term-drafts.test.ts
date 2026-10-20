import { QueryClient } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { captureProjectTermSave, saveTermSnapshot, TermSaveError } from "./term-drafts";
import { useWorkspace, type TermDraft } from "./store";
import type { ProjectDetail, Term } from "./types";

const user = { id: "actor", name: "测试", email: "actor@example.invalid", admin: false, disabled: false, is_placeholder: false };
const scope = { userId: user.id, teamId: "team", projectId: "project" };
const project = { project: { id: "project", team_id: "team", status: "active" }, permissions: ["project.manage"] } as ProjectDetail;
function client() {
  const query = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  query.setQueryData(["project", "project"], project);
  return query;
}
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done; }); return { promise, resolve }; }
function termDraft(): TermDraft {
  return { key: "terms", ...scope, baseId: "bank", proposals: [{ candidateId: "candidate-1", source: "東京", target: "东京", tip: "地名",type:999 }] };
}
beforeEach(() => {
  vi.restoreAllMocks(); useWorkspace.getState().reset(); useWorkspace.setState({ user, activeTeamId: "team" });
});

it("retains conflicting terminology candidates with the actual conflict returned by the server", async () => {
  const query = client(), draft = termDraft(), conflict = { source: "東京", existing: "东京都", proposed: "东京" };
  useWorkspace.getState().setTermDraft(draft.key, draft);
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ added: { count: 0, terms: [] }, conflicts: [conflict] })));
  expect(await saveTermSnapshot(query, captureProjectTermSave(scope))).toEqual({ saved: 0, conflicts: [conflict] });
  expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({ candidateId: "candidate-1", conflict });
});

it("does not submit a disputed translation until the user has reviewed it",async()=>{
  const query=client(),draft=termDraft(),conflict={source:"東京",existing:"东京",proposed:"东京都"};
  draft.proposals[0].conflict=conflict;useWorkspace.getState().setTermDraft(draft.key,draft);
  const fetch=vi.spyOn(globalThis,"fetch");
  expect(await saveTermSnapshot(query,captureProjectTermSave(scope))).toEqual({saved:0,conflicts:[conflict]});
  expect(fetch).not.toHaveBeenCalled();expect(useWorkspace.getState().termDrafts[draft.key]).toEqual(draft);
});

it("links a terminology candidate to its saved ID even when its source word changes during save", async () => {
  const query = client(), draft = termDraft(), gate = deferred<Response>(), writes: { path: string; body: unknown }[] = [];
  const accepted = { id: "term-id", term_base_id: "bank", source: "東京", target: "东京", tip: "地名",type:999, source_project_name:"作品", created_by:"actor", creator_name:"测试", created_at:"2026-10-08" } satisfies Term;
  useWorkspace.getState().setTermDraft(draft.key, draft);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, options) => {
    const body = JSON.parse(options!.body as string); writes.push({ path: String(input), body });
    return options?.method === "POST" ? gate.promise : new Response(JSON.stringify({ ...accepted, ...body }));
  });
  const saving = saveTermSnapshot(query, captureProjectTermSave(scope));
  await vi.waitFor(() => expect(writes).toHaveLength(1));
  useWorkspace.getState().setTermDraft(draft.key, { ...draft, proposals: [{ ...draft.proposals[0], source: "江戸" }] });
  gate.resolve(new Response(JSON.stringify({ conflicts: [], added: { count: 1, terms: [accepted] } })));
  expect(await saving).toMatchObject({ saved: 1 });
  expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({ source: "江戸", savedTerm: accepted });
  expect(await saveTermSnapshot(query, captureProjectTermSave(scope))).toMatchObject({ saved: 1 });
  expect(writes[1]).toEqual({ path: "/api/terms/term-id", body: { source: "江戸", target: "东京", tip: "地名",type:999 } });
});

it("saves project terminology independently of pages and does not submit an acknowledged frozen candidate twice", async () => {
  const query = client(), draft = termDraft();
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const first = captureProjectTermSave(scope), second = captureProjectTermSave(scope);
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ conflicts: [], added: { count: 1, terms: [{ id: "new-term", source: "東京" }] } })));
  expect(await saveTermSnapshot(query, first)).toMatchObject({ saved: 1 });
  expect(await saveTermSnapshot(query, second)).toMatchObject({ saved: 0 });
  expect(vi.mocked(fetch)).toHaveBeenCalledOnce();
  expect(vi.mocked(fetch).mock.calls[0][0]).toBe("/api/projects/project/extracted-terms/apply");
});

it("recovers all project glossary drafts across extraction batches while isolating user, team and project", async () => {
  const query = client(), base = termDraft();
  query.setQueryData(["project", "project"], { ...project, permissions: ["project.manage"] });
  const owned = [
    { ...base, key: "first-batch" },
    { ...base, key: "second-batch" },
    { ...base, key: "third-batch" },
  ].map((draft, index) => ({ ...draft, proposals: [{ ...base.proposals[0], source: `术语${index}`, candidateId: undefined }] }));
  const foreign = [
    { ...base, key: "another-user", userId: "other" },
    { ...base, key: "another-team", teamId: "other" },
    { ...base, key: "another-project", projectId: "other" },
  ];
  for (const draft of [...owned, ...foreign]) useWorkspace.getState().setTermDraft(draft.key, draft);
  const snapshot = captureProjectTermSave(scope);
  expect(snapshot.terms.map(draft => draft.key)).toEqual(owned.map(draft => draft.key));
  expect(snapshot.terms.every(draft => !!draft.proposals[0].candidateId)).toBe(true);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    expect(path).toBe("/api/projects/project/extracted-terms/apply");
    const body = JSON.parse(options!.body as string), term = body.terms[0];
    return new Response(JSON.stringify({ conflicts: [], added: { count: 1, terms: [{ ...term, id: term.source, term_base_id: "bank", source_project_name: "", created_by: "actor", creator_name: "测试", created_at: "2026-10-08" }] } }));
  });
  expect(await saveTermSnapshot(query, snapshot)).toEqual({ saved: 3, conflicts: [] });
  expect(Object.keys(useWorkspace.getState().termDrafts)).toEqual(foreign.map(draft => draft.key));
});

it("freezes glossary drafts while preserving further edits made during their save", async () => {
  const query = client(), draft = termDraft();
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const snapshot = captureProjectTermSave(scope), accepted: Term = { id: "new-term", term_base_id:"bank", source: "東京", target: "东京", tip: "地名",type:999, source_project_name:"作品", created_by:"actor", creator_name:"测试", created_at:"2026-10-08" };
  useWorkspace.getState().setTermDraft(draft.key, { ...draft, proposals: [{ ...draft.proposals[0], target: "继续输入" }] });
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ conflicts: [], added: { count: 1, terms: [accepted] } })));
  expect(await saveTermSnapshot(query, snapshot)).toMatchObject({ saved: 1 });
  expect(JSON.parse(vi.mocked(fetch).mock.calls[0][1]!.body as string)).toEqual({ base_id: "bank", terms: [{ source: "東京", target: "东京", tip: "地名",type:999 }] });
  expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({ target: "继续输入", savedTerm: accepted });
});

it("keeps a type-only edit made while an earlier classification is being saved",async()=>{
  const query=client(),draft=termDraft(),gate=deferred<Response>();
  draft.proposals[0].type=2;
  useWorkspace.getState().setTermDraft(draft.key,draft);
  const accepted: Term={id:"typed-term",term_base_id:"bank",source:"東京",target:"东京",tip:"地名",type:2,source_project_name:"作品",created_by:"actor",creator_name:"测试",created_at:"2026-10-08"};
  const fetch=vi.spyOn(globalThis,"fetch").mockReturnValue(gate.promise);
  const saving=saveTermSnapshot(query,captureProjectTermSave(scope));
  await vi.waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
  useWorkspace.getState().setTermDraft(draft.key,{...draft,proposals:[{...draft.proposals[0],type:6}]});
  gate.resolve(new Response(JSON.stringify({conflicts:[],added:{count:1,terms:[accepted]}})));
  expect(await saving).toMatchObject({saved:1});
  expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({type:6,savedTerm:accepted});
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string).terms[0].type).toBe(2);
});

it("refreshes shared terminology after a partial save and preserves the failed candidate", async () => {
  const query = client(), draft = termDraft(), remaining = { candidateId: "second", source: "大阪", target: "大阪", tip: "",type:999 };
  draft.proposals.push(remaining);
  useWorkspace.getState().setTermDraft(draft.key, draft);
  const affected = [["terms", "bank"], ["project-terms", "project"], ["project-terms", "another-chapter"]];
  for (const key of [...affected, ["projects", "team"]]) query.setQueryData(key, []);
  vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(new Response(JSON.stringify({ conflicts: [], added: { count: 1, terms: [{ id: "saved", ...draft.proposals[0] }] } })))
    .mockRejectedValueOnce(new Error("连接中断"));
  const failure = await saveTermSnapshot(query, captureProjectTermSave(scope)).catch(error => error);
  expect(failure).toBeInstanceOf(TermSaveError);
  expect(failure.saved).toBe(1);
  expect(useWorkspace.getState().termDrafts[draft.key].proposals).toEqual([remaining]);
  for (const key of affected) expect(query.getQueryState(key)?.isInvalidated).toBe(true);
  expect(query.getQueryState(["projects", "team"])?.isInvalidated).toBe(false);
});
