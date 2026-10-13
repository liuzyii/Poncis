import type { QueryClient } from "@tanstack/react-query";
import { api, errorMessage } from "./api";
import { automationRows } from "./automation-drafts";
import { saveSourceDraft, saveTranslationDraft } from "./editing-drafts";
import { draftKey, sourceDraftKey, useWorkspace, type AutomationDraft, type Draft, type PageDraftScope, type TermDraft } from "./store";
import { parseSourceOrder, shiftedSourceVersions } from "./source-order";
import { validateContentLength } from "./text";
import { characterLimitError } from "./validation";
import type { FileDetail, ProjectDetail, Source, Task, Term, TermConflict, TermExtractionResult, Translation } from "./types";

export interface PageSaveSnapshot {
  scope: PageDraftScope;
  identityVersion: number;
  manual: Record<string, Draft>;
  automation: [string, AutomationDraft][];
  terms: TermDraft[];
}
interface ProjectTermScope { userId: string; teamId: string; projectId: string }
export interface TermSaveSnapshot { scope: ProjectTermScope; identityVersion: number; terms: TermDraft[] }
export interface PageSaveResult { saved: number; remaining: number; conflicts: TermConflict[] }
export class PageSaveError extends Error {
  constructor(public readonly saved: number, cause: unknown) {
    super(saved ? `已保存 ${saved} 项；其余修改仍保留。${errorMessage(cause)}` : errorMessage(cause), { cause });
    this.name = "PageSaveError";
  }
}
const pending = new WeakMap<QueryClient, Map<string, Promise<PageSaveResult>>>();
const pageKey = (scope: PageDraftScope) => [scope.userId, scope.teamId, scope.projectId, scope.fileId, scope.versionId, scope.targetId].join(":");
const ownsTerm = (term: TermDraft, scope: PageDraftScope) => term.userId === scope.userId && term.teamId === scope.teamId &&
  term.projectId === scope.projectId && term.fileId === scope.fileId && term.versionId === scope.versionId;
const ownsProjectTerm = (term: TermDraft, scope: ProjectTermScope) => term.userId === scope.userId && term.teamId === scope.teamId &&
  term.projectId === scope.projectId && !term.fileId;
const candidateKey = (draft: TermDraft, index: number) => `${draft.key}:candidate:${index}`;
function captureTerms(terms: TermDraft[]) {
  return terms.map(term => {
    const proposals = term.proposals.map((value, index) => ({ ...value, candidateId: value.candidateId || candidateKey(term, index) }));
    if (proposals.some((value, index) => value.candidateId !== term.proposals[index].candidateId))
      useWorkspace.getState().setTermDraft(term.key, { ...term, proposals });
    return { ...term, proposals };
  });
}

export function captureProjectTermSave(_client: QueryClient, scope: ProjectTermScope): TermSaveSnapshot {
  const state = useWorkspace.getState();
  return structuredClone({ scope, identityVersion: state.identityVersion,
    terms: captureTerms(Object.values(state.termDrafts).filter(term => ownsProjectTerm(term, scope))) });
}

/** Freeze every kind of page edit at the same click, without depending on an open editor. */
export function capturePageSave(_client: QueryClient, scope: PageDraftScope): PageSaveSnapshot {
  const state = useWorkspace.getState(), prefix = [scope.userId, scope.teamId, scope.projectId, scope.fileId, scope.versionId].join(":") + ":";
  const automation = Object.entries(state.automationDrafts).filter(([key]) => key.startsWith(prefix));
  const sourceIds = new Set([...scope.sourceIds, ...automation.flatMap(([, draft]) => draft.result.items.map(item =>
    item.source_id || `automation:${draft.task.id}:${item.item_key}`))]);
  const keys = [...sourceIds].flatMap(id => [sourceDraftKey(id, scope.userId), draftKey(id, scope.targetId, scope.userId)]);
  const manual = Object.fromEntries(keys.flatMap(key => state.drafts[key] ? [[key, state.drafts[key]]] : []));
  const terms = captureTerms(Object.values(state.termDrafts).filter(term => ownsTerm(term, scope)));
  return structuredClone({ scope: { ...scope, sourceIds: [...sourceIds] }, identityVersion: state.identityVersion, manual, automation, terms });
}

export function pageDraftCount(scope: PageDraftScope): number {
  const state = useWorkspace.getState(), prefix = [scope.userId, scope.teamId, scope.projectId, scope.fileId, scope.versionId].join(":") + ":";
  const ids = new Set(scope.sourceIds);
  const automated = Object.entries(state.automationDrafts).filter(([key]) => key.startsWith(prefix));
  for (const [, draft] of automated) for (const item of draft.result.items) ids.add(item.source_id || `automation:${draft.task.id}:${item.item_key}`);
  return [...ids].reduce((count, id) => count + Number(!!state.drafts[sourceDraftKey(id, scope.userId)]) +
    Number(!!state.drafts[draftKey(id, scope.targetId, scope.userId)]), 0) + automated.length +
    Object.values(state.termDrafts).filter(term => ownsTerm(term, scope)).reduce((count, term) => count + term.proposals.length, 0);
}

/** Manuscript, markers, and cards all consume the same editable page projection. */
export function projectPageSources(sources: Source[], automatic: ReturnType<typeof automationRows>, drafts: Record<string, Draft>, actorId: string): Source[] {
  const consumed = new Set(automatic.flatMap(row => row.draft.applied?.task.applied_items?.[row.item.item_key] ? [row.draft.applied.task.applied_items[row.item.item_key]] : []));
  const projected = sources.filter(source => !consumed.has(source.id) || automatic.some(row => row.source.id === source.id))
    .map(source => automatic.find(row => row.source.id === source.id)?.source || source)
    .concat(automatic.filter(row => !sources.some(source => source.id === row.source.id)).map(row => row.source));
  return projected.map(source => {
    const draft = drafts[sourceDraftKey(source.id, actorId)];
    return draft ? { ...source, content: draft.content, ...draft.sourceChanges } : source;
  });
}

export function savePageSnapshot(client: QueryClient, snapshot: PageSaveSnapshot): Promise<PageSaveResult> {
  let requests = pending.get(client);
  if (!requests) { requests = new Map(); pending.set(client, requests); }
  const key = `${snapshot.identityVersion}:${pageKey(snapshot.scope)}`, current = requests.get(key);
  if (current) return current;
  const queue = requests, request = submitPage(client, snapshot).finally(() => queue.delete(key));
  requests.set(key, request);
  return request;
}

async function submitPage(client: QueryClient, snapshot: PageSaveSnapshot): Promise<PageSaveResult> {
  const scope = { ...snapshot.scope, sourceIds: [...snapshot.scope.sourceIds] };
  const capturedRevisions = new Map(scope.sourceIds.flatMap(id => {
    const draft = snapshot.manual[sourceDraftKey(id, scope.userId)];
    return draft ? [[id, draft.baseVersion] as const] : [];
  }));
  let saved = 0;
  const conflicts: TermConflict[] = [];
  const actorCurrent = () => {
    const state = useWorkspace.getState();
    return state.user?.id === scope.userId && state.identityVersion === snapshot.identityVersion;
  };
  const requireActor = () => { if (!actorCurrent()) throw new Error("登录状态已变化，未提交的修改仍保留。"); };
  const pageQuery = { queryKey: ["file", scope.fileId], queryFn: ({ signal }: { signal: AbortSignal }) => api<FileDetail>(`/files/${scope.fileId}`, { signal }) };
  const refreshPage = () => client.fetchQuery({ ...pageQuery, staleTime: 0 });
  const sourceSaved = async (updated: Source, before: Source[], reordered: boolean) => {
    client.setQueryData<FileDetail>(pageQuery.queryKey, detail => detail && ({ ...detail,
      sources: detail.sources.filter(source => source.id !== updated.id || !updated.archived)
        .map(source => source.id === updated.id && source.version <= updated.version ? updated : source),
    }));
    void client.invalidateQueries({ queryKey: ["source-history", updated.id] });
    void client.invalidateQueries({ queryKey: ["translations", updated.id] });
    if (!reordered) return;
    let after: FileDetail;
    try { after = await refreshPage(); }
    catch (cause) { throw new Error("条目顺序已保存，但读取新顺序失败；请刷新页面确认其余条目后再保存。", { cause }); }
    if (!actorCurrent()) return;
    for (const [id, revision] of shiftedSourceVersions(before, after.sources, updated)) {
      const previous = before.find(source => source.id === id)?.version;
      if (capturedRevisions.get(id) === previous) capturedRevisions.set(id, revision);
      const state = useWorkspace.getState(), key = sourceDraftKey(id, scope.userId), draft = state.drafts[key];
      if (draft && draft.baseVersion === previous) state.setDraft(key, { ...draft, baseVersion: revision });
    }
  };
  try {
    requireActor();
    const [project, initial] = await Promise.all([
      client.ensureQueryData({ queryKey: ["project", scope.projectId], queryFn: ({ signal }) => api<ProjectDetail>(`/projects/${scope.projectId}`, { signal }) }),
      client.ensureQueryData(pageQuery),
    ]);
    requireActor();
    if (initial.file.project_id !== scope.projectId || initial.file.active_version_id !== scope.versionId || project.project.status === "archived")
      throw new Error("页面已切换原稿或归档，未保存修改仍保留，请回到工作台确认。");
    const can = (permission: string) => project.permissions.includes(permission);
    const sources = initial.sources.filter(source => !source.archived);
    const ids = new Set([...sources.map(source => source.id), ...snapshot.automation.flatMap(([, draft]) =>
      draft.result.items.map(item => item.source_id || `automation:${draft.task.id}:${item.item_key}`))]);
    const validKeys = new Set([...ids].flatMap(id => [sourceDraftKey(id, scope.userId), draftKey(id, scope.targetId, scope.userId)]));
    if (Object.keys(snapshot.manual).some(key => !validKeys.has(key)))
      throw new Error("部分未保存修改对应的条目已被删除或清空，文字仍保留，请回到工作台处理后再保存。");
    const originals = sources.filter(source => snapshot.manual[sourceDraftKey(source.id, scope.userId)]);
    const translations = sources.filter(source => snapshot.manual[draftKey(source.id, scope.targetId, scope.userId)]);
    if ((originals.length && !can("source.edit")) || (translations.length && !can("translation.edit")) ||
      (snapshot.terms.length && !can("project.manage")) || snapshot.automation.some(([, draft]) => draft.kind === "analysis" ? !can("source.edit") :
        !can("translation.edit") || draft.result.items.some(item => !item.source_id) && !can("source.edit")))
      throw new Error("当前权限无法保存本页的部分修改，请联系团队管理员。");
    for (const source of originals) {
      const draft = snapshot.manual[sourceDraftKey(source.id, scope.userId)];
      validateContentLength(draft.content, "原文");
      if (draft.sourceOrderInput !== undefined && parseSourceOrder(draft.sourceOrderInput) === null)
        throw new Error("条目顺序需为正整数，请先修正。");
    }
    for (const source of translations) validateContentLength(snapshot.manual[draftKey(source.id, scope.targetId, scope.userId)].content, "译文");
    validateTerms(snapshot.terms);
    const translatedSources = new Set(snapshot.automation.filter(([, draft]) => draft.kind === "prefill")
      .flatMap(([, draft]) => draft.result.items.flatMap(item => item.source_id ? [item.source_id] : [])));
    await Promise.all([...translatedSources].map(id => client.ensureQueryData({ queryKey: ["translations", id, scope.targetId],
      queryFn: ({ signal }) => api<Translation[]>(`/sources/${id}/translations?target_id=${scope.targetId}`, { signal }) })));
    requireActor();
    // Validate all automation before the first write as well as against refreshed page state when submitted.
    const checked = automationRows(snapshot.automation.filter(([, draft]) => !draft.applied), sources, scope.targetId, scope.userId, client, snapshot.manual);
    for (const row of checked) {
      if (row.appliesOriginal) validateContentLength(row.item.content || "", "原文");
      if (row.draft.kind === "prefill") validateContentLength(row.item.translation || "", "译文");
    }
    const committed = new Map<string, { source: Source; content: boolean; marker: boolean }>(), translated = new Set<string>();
    for (const [key, generated] of snapshot.automation) {
      requireActor();
      let applied = generated.applied;
      if (!applied) {
        const before = client.getQueryData<FileDetail>(pageQuery.queryKey)?.sources || sources;
        const rows = automationRows([[key, generated]], before, scope.targetId, scope.userId, client, snapshot.manual);
        if (rows.length !== generated.result.items.length) throw new Error("自动化候选对应的原文或译文已变化，候选仍保留，请回到工作台核对。");
        for (const row of rows) if (row.appliesOriginal && !row.item.content?.trim()) throw new Error("自动化原文不能为空，请先修正或丢弃候选。");
        const result = { items: rows.map(row => row.item) };
        const receipt = await api<Task>(`/${generated.kind}-tasks/${generated.task.id}/apply`, { method: "POST", body: { result } });
        saved++;
        if (!actorCurrent()) return { saved, remaining: 0, conflicts };
        applied = { task: receipt, result, baseline: generated.result, originalKeys: rows.filter(row => row.appliesOriginal).map(row => row.item.item_key),
          markerKeys: rows.filter(row => row.appliesMarker).map(row => row.item.item_key) };
        // Preserve the acknowledged commit before any subsequent read. Continued typing
        // stays in result; recovery only reconciles this receipt and never reapplies it.
        const live = useWorkspace.getState().automationDrafts[key];
        if (live) useWorkspace.getState().setAutomationDraft(key, { ...live, applied });
        client.setQueryData(["task", generated.kind, generated.task.id], receipt);
      }
      const receipt = applied.task;
      let acknowledged: FileDetail;
      try { acknowledged = await refreshPage(); }
      catch (cause) { throw new Error("自动化修改已提交，但读取页面失败；回执已保留，稍后保存会继续同步。", { cause }); }
      requireActor();
      const liveAuto = useWorkspace.getState().automationDrafts[key];
      if (applied.result.items.some(item => {
        const id = receipt.applied_items?.[item.item_key];
        return !id || !acknowledged.sources.some(source => source.id === id && !source.archived);
      })) throw new Error("已保存的自动化条目已被删除，剩余文字仍保留，请回到工作台处理。");
      for (const submitted of applied.result.items) {
        const id = receipt.applied_items?.[submitted.item_key], source = acknowledged.sources.find(source => source.id === id);
        if (!id || !source) continue;
        scope.sourceIds.push(id);
        const original = applied.baseline.items.find(item => item.item_key === submitted.item_key)!, remaining = liveAuto?.result.items.find(item => item.item_key === submitted.item_key);
        const originalId = submitted.source_id || `automation:${generated.task.id}:${submitted.item_key}`;
        const state = useWorkspace.getState(), oldKey = sourceDraftKey(originalId, scope.userId), newKey = sourceDraftKey(id, scope.userId);
        const human = state.drafts[oldKey];
        const appliesOriginal = applied.originalKeys.includes(submitted.item_key), appliesMarker = applied.markerKeys.includes(submitted.item_key);
        if (appliesOriginal || appliesMarker) {
          committed.set(id, { source, content: appliesOriginal, marker: appliesMarker });
          const content = human?.content !== undefined && human.content !== submitted.content ? human.content :
            remaining && appliesOriginal && remaining.content !== original.content ? remaining.content ?? source.content : source.content;
          const changes = { ...human?.sourceChanges };
          for (const field of Object.keys(changes) as (keyof NonNullable<Draft["sourceChanges"]>)[]) if (changes[field] === source[field]) delete changes[field];
          if (remaining && appliesMarker) {
            if (remaining.x !== original.x) changes.x = remaining.x ?? source.x;
            if (remaining.y !== original.y) changes.y = remaining.y ?? source.y;
            if (remaining.position_type !== original.position_type) changes.position_type = remaining.position_type ?? source.position_type;
          }
          if (content !== source.content || Object.keys(changes).length || human?.sourceOrderInput !== undefined)
            state.setDraft(newKey, { content, baseVersion: source.version, sourceChanges: changes, ...(human?.sourceOrderInput === undefined ? {} : { sourceOrderInput: human.sourceOrderInput }) });
          else state.clearDraft(newKey, submitted.content);
          if (oldKey !== newKey) state.clearDraft(oldKey);
        }
        if (generated.kind === "prefill") {
          translated.add(id);
          const oldTranslation = draftKey(originalId, scope.targetId, scope.userId), newTranslation = draftKey(id, scope.targetId, scope.userId);
          const humanTranslation = state.drafts[oldTranslation];
          const next = humanTranslation && humanTranslation.content !== submitted.translation ? humanTranslation.content :
            remaining && remaining.translation !== original.translation ? remaining.translation : undefined;
          if (next !== undefined) state.setDraft(newTranslation, { content: next, baseVersion: 0 });
          else state.clearDraft(newTranslation, submitted.translation);
          if (oldTranslation !== newTranslation) state.clearDraft(oldTranslation);
          await client.invalidateQueries({ queryKey: ["translations", id, scope.targetId] });
        }
      }
      useWorkspace.getState().registerPage(scope);
      useWorkspace.getState().setAutomationDraft(key, null);
    }
    await submitTerms(client, snapshot.terms, actorCurrent, () => saved++, conflicts);
    for (const original of originals) {
      requireActor();
      const detail = client.getQueryData<FileDetail>(pageQuery.queryKey) || initial, source = detail.sources.find(source => source.id === original.id) || original;
      const captured = structuredClone(snapshot.manual[sourceDraftKey(source.id, scope.userId)]), applied = committed.get(source.id);
      captured.baseVersion = capturedRevisions.get(source.id) ?? captured.baseVersion;
      if (applied) {
        captured.baseVersion = applied.source.version;
        if (applied.content) captured.content = applied.source.content;
        if (applied.marker) { delete captured.sourceChanges?.x; delete captured.sourceChanges?.y; delete captured.sourceChanges?.position_type; }
        if (captured.content === applied.source.content && captured.sourceOrderInput === undefined && !Object.keys(captured.sourceChanges || {}).length) continue;
      }
      await saveSourceDraft(client, source, scope.userId, undefined, value => {
        saved++;
        return sourceSaved(value, detail.sources, captured.sourceOrderInput !== undefined);
      }, captured);
    }
    for (const original of translations) {
      requireActor();
      if (translated.has(original.id)) continue;
      await saveTranslationDraft(client, original, scope.targetId, scope.userId, undefined, snapshot.manual[draftKey(original.id, scope.targetId, scope.userId)]);
      saved++;
    }
    return { saved, remaining: pageDraftCount(scope), conflicts };
  } catch (error) { throw new PageSaveError(saved, error); }
  finally {
    if (actorCurrent()) void Promise.all([["files", scope.projectId], ["progress", scope.projectId], ["project-statistics", scope.projectId], ["recent-projects"]]
      .map(queryKey => client.invalidateQueries({ queryKey })));
  }
}

function validateTerms(terms: TermDraft[]) {
  for (const draft of terms) for (const term of draft.proposals) {
    if (!term.source.trim()) throw new Error("术语原文不能为空，请先修正候选。");
    const error = characterLimitError(term.source, 40, "术语原文") || characterLimitError(term.target, 40, "术语译文") || characterLimitError(term.tip, 140, "术语说明");
    if (error) throw new Error(`${error}请先修正候选后再保存修改。`);
  }
}

async function submitTerms(client: QueryClient, terms: TermDraft[], actorCurrent: () => boolean, onSaved: () => void, conflicts: TermConflict[]) {
  for (const draft of terms) {
    for (const proposal of draft.proposals) {
      if (!actorCurrent()) throw new Error("登录状态已变化，未提交的修改仍保留。");
      const current = useWorkspace.getState().termDrafts[draft.key]?.proposals.find(value => value.candidateId === proposal.candidateId);
      // A previous receipt may already have handled this same frozen candidate.
      if (!current || current.savedTerm?.version !== proposal.savedTerm?.version || current.conflict && !proposal.conflict) continue;
      const body = { source: proposal.source, target: proposal.target, tip: proposal.tip };
      let accepted: Term | undefined, conflict: TermConflict | undefined;
      if (proposal.savedTerm) accepted = await api<Term>(`/terms/${proposal.savedTerm.id}`, { method: "PATCH", body: { ...body, expected_version: proposal.savedTerm.version } });
      else {
        const receipt = await api<TermExtractionResult>(`/projects/${draft.projectId}/extracted-terms/apply`, { method: "POST", body: { base_id: draft.baseId, terms: [body] } });
        accepted = receipt.added?.terms.find(term => term.source === proposal.source);
        conflict = receipt.conflicts.find(term => term.source === proposal.source);
      }
      if (conflict) conflicts.push(conflict); else onSaved();
      if (!actorCurrent()) return;
      const state = useWorkspace.getState(), live = state.termDrafts[draft.key];
      if (!live) continue;
      const proposals = live.proposals.flatMap(value => {
        if (value.candidateId !== proposal.candidateId) return [value];
        if (conflict) return [{ ...value, conflict }];
        const same = value.source === proposal.source && value.target === proposal.target && value.tip === proposal.tip;
        return same ? [] : [{ ...value, ...(accepted ? { savedTerm: accepted } : {}), conflict: undefined }];
      });
      state.setTermDraft(draft.key, proposals.length ? { ...live, proposals } : null);
    }
    if (actorCurrent()) {
      void client.invalidateQueries({ queryKey: ["project-terms", draft.projectId] });
      void client.invalidateQueries({ queryKey: ["terms", draft.baseId] });
    }
  }
}

export async function saveTermSnapshot(client: QueryClient, snapshot: TermSaveSnapshot): Promise<PageSaveResult> {
  let saved = 0;
  const conflicts: TermConflict[] = [], { scope } = snapshot;
  const actorCurrent = () => useWorkspace.getState().user?.id === scope.userId && useWorkspace.getState().identityVersion === snapshot.identityVersion;
  try {
    if (!actorCurrent()) throw new Error("登录状态已变化，未提交的修改仍保留。");
    if (!snapshot.terms.length) return { saved, remaining: 0, conflicts };
    const project = await client.ensureQueryData({ queryKey: ["project", scope.projectId],
      queryFn: ({ signal }) => api<ProjectDetail>(`/projects/${scope.projectId}`, { signal }) });
    if (!project.permissions.includes("project.manage") || project.project.status === "archived")
      throw new Error("当前项目无法保存术语候选，请确认权限和归档状态。");
    validateTerms(snapshot.terms);
    await submitTerms(client, snapshot.terms, actorCurrent, () => saved++, conflicts);
    const remaining = Object.values(useWorkspace.getState().termDrafts).filter(term => ownsProjectTerm(term, scope)).reduce((count, term) => count + term.proposals.length, 0);
    return { saved, remaining, conflicts };
  } catch (error) { throw new PageSaveError(saved, error); }
}
