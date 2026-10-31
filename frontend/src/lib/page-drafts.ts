import { roundSourceCoordinate } from "./source-position";
import type { QueryClient } from "@tanstack/react-query";
import { api, ApiError, errorMessage } from "./api";
import {
  draftKey,
  proofDraftKey,
  sourceDraftKey,
  useWorkspace,
  pageScopeKey,
  type Draft,
  type PageDraftScope,
} from "./store";
import { parseSourceOrder } from "./source-order";
import { validateContentLength } from "./text";
import type { PageDetail, Proof, Source, Translation } from "./types";

export interface PageSaveSnapshot {
  scope: PageDraftScope;
  identityVersion: number;
  manual: Record<string, Draft>;
}
export interface PageSaveResult {
  remaining: number;
  savedPages?: number;
}
export class PageSaveError extends Error {
  constructor(cause: unknown) {
    super(errorMessage(cause), { cause });
    this.name = "PageSaveError";
  }
}
interface EditPageReceipt {
  page_id: string;
  sources: Source[];
  translations: Translation[];
  proofs: Proof[];
  source_ids: Record<string, string>;
}
const pending = new WeakMap<
  QueryClient,
  Map<string, Promise<PageSaveResult>>
>();
const projectQueues = new WeakMap<QueryClient, Map<string, Promise<unknown>>>();
const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b);
// A missing response or a gateway timeout can hide a committed save. Application
// errors (4xx/500) are answered after the transaction rolls back and stay exact.
const outcomeUnknown = (error: unknown) =>
  !(error instanceof ApiError) || error.status === 502 || error.status === 504;

export function capturePageSave(scope: PageDraftScope): PageSaveSnapshot {
  const state = useWorkspace.getState(), manual: Record<string, Draft> = {};
  for (const id of scope.sourceIds) {
    for (const key of [sourceDraftKey(id, scope.userId), draftKey(id, scope.userId), proofDraftKey(id, scope.userId)]) {
      if (state.drafts[key]) manual[key] = state.drafts[key];
    }
  }
  return structuredClone({ scope, identityVersion: state.identityVersion, manual });
}

export function pageDraftCount(scope: PageDraftScope): number {
  const drafts = useWorkspace.getState().drafts;
  return scope.sourceIds.filter(
    (id) =>
      drafts[sourceDraftKey(id, scope.userId)] ||
      drafts[draftKey(id, scope.userId)] ||
      drafts[proofDraftKey(id, scope.userId)],
  ).length;
}
function clearEntryDrafts(scope: PageDraftScope, sourceIds: string[]) {
  const state = useWorkspace.getState();
  if (state.user?.id !== scope.userId)
    throw new Error("登录状态已变化，请重新操作。");
  for (const sourceId of sourceIds) {
    state.clearDraft(sourceDraftKey(sourceId, scope.userId));
    state.clearDraft(draftKey(sourceId, scope.userId));
    state.clearDraft(proofDraftKey(sourceId, scope.userId));
  }
  if (state.selectedSource?.startsWith("new:") && sourceIds.includes(state.selectedSource))
    state.selectSource(null);
}
export function revertPageDrafts(scope: PageDraftScope) {
  // Drop the entire layout together: reconciling each entry would recreate sibling order drafts.
  clearEntryDrafts(scope, scope.sourceIds);
}
export function revertEntryDraft(
  scope: PageDraftScope,
  sourceId: string,
  sources: Source[] = [],
) {
  clearEntryDrafts(scope, [sourceId]);
  useWorkspace.setState({
    drafts: reconcilePageOrderDrafts(sources, useWorkspace.getState().drafts, scope.userId, scope.pageId),
  });
}
export function pageDraftSources(
  sources: Source[],
  drafts: Record<string, Draft>,
  actorId: string,
  pageId?: string,
): Source[] {
  const owner = pageId || sources[0]?.page_id;
  return [
    ...sources,
    ...Object.entries(drafts).flatMap(([key, draft]) =>
      key === sourceDraftKey(draft.newSource?.id || "", actorId) &&
      draft.newSource &&
      draft.newSource.page_id === owner &&
      !sources.some((source) => source.id === draft.newSource!.id)
        ? [draft.newSource]
        : [],
    ),
  ];
}
export function removeSourceDrafts(scope: PageDraftScope, sourceIds: string[], sources: Source[]) {
  const state = useWorkspace.getState();
  if (state.user?.id !== scope.userId) throw new Error("登录状态已变化，请重新操作。");
  const entries = pageDraftSources(sources, state.drafts, scope.userId, scope.pageId);
  const layout = projectPageSources(sources, state.drafts, scope.userId, scope.pageId);
  for (const id of sourceIds) {
    const source = layout.find(entry => entry.id === id);
    if (!source) continue;
    const key = sourceDraftKey(id, scope.userId), draft = state.drafts[key];
    state.setDraft(key, {
      ...draft, content: draft?.content ?? source.raw, deleted: true,
      sourceChanges: { ...draft?.sourceChanges, order: source.order },
    });
  }
  state.registerPage({ ...scope, sourceIds: entries.map(source => source.id) });
  if (state.selectedSource && sourceIds.includes(state.selectedSource)) state.selectSource(null);
}
export function restoreSourceDraft(scope: PageDraftScope, sourceId: string, sources: Source[]) {
  const state = useWorkspace.getState();
  if (state.user?.id !== scope.userId) throw new Error("登录状态已变化，请重新操作。");
  const key = sourceDraftKey(sourceId, scope.userId), draft = state.drafts[key];
  if (!draft?.deleted) return;
  const restored = { ...draft };
  delete restored.deleted;
  const position = draft.sourceChanges?.order ?? draft.newSource?.order ?? sources.find(source => source.id === sourceId)?.order;
  if (position !== undefined) {
    const length = projectPageSources(sources, state.drafts, scope.userId, scope.pageId).length + 1;
    restored.sourceOrderInput = String(Math.min(position, length));
  }
  state.setDraft(key, restored);
  useWorkspace.setState({ drafts: reconcilePageOrderDrafts(sources, useWorkspace.getState().drafts, scope.userId, scope.pageId) });
}
export function projectPageSources(
  sources: Source[], drafts: Record<string, Draft>, actorId: string, pageId?: string,
): Source[] {
  const entries = pageDraftSources(sources, drafts, actorId, pageId)
    .filter(source => !drafts[sourceDraftKey(source.id, actorId)]?.deleted);
  const merged = entries.map((source) => {
    const draft = drafts[sourceDraftKey(source.id, actorId)];
    return draft ? { ...source, raw: draft.content, ...draft.sourceChanges } : { ...source };
  }).sort((left, right) => left.order - right.order);
  // Manual input names a position; model results already provide a complete, ordered layout.
  const requests = merged.flatMap(entry => {
    const input = drafts[sourceDraftKey(entry.id, actorId)]?.sourceOrderInput;
    const order = input === undefined ? null : parseSourceOrder(input);
    return order !== null && order <= merged.length ? [{ entry, order }] : [];
  });
  const explicit = new Map<number, Source>();
  for (const request of requests)
    if (requests.filter(other => other.order === request.order).length === 1)
      explicit.set(request.order, request.entry);
  const moved = new Set([...explicit.values()].map(source => source.id));
  const remaining = merged.filter(source => !moved.has(source.id));
  return merged.map((_, index) => ({ ...(explicit.get(index + 1) || remaining.shift()!), order: index + 1 }));
}

/** Ordering is an ordinary source property, including entries shifted by an unsaved insertion. */
export function reconcilePageOrderDrafts(
  sources: Source[], drafts: Record<string, Draft>, actorId: string, pageId: string,
): Record<string, Draft> {
  const next = { ...drafts }, projected = projectPageSources(sources, drafts, actorId, pageId);
  for (const source of projected) {
    const key = sourceDraftKey(source.id, actorId), previous = next[key],
      saved = sources.find(value => value.id === source.id), baseline = saved || previous?.newSource;
    if (!baseline) continue;
    const changes = { ...previous?.sourceChanges };
    if (source.order !== baseline.order) changes.order = source.order;
    else delete changes.order;
    let input = previous?.sourceOrderInput;
    if (input !== undefined) {
      const order = parseSourceOrder(input);
      if (order !== null && order <= projected.length && projected.filter(value =>
        parseSourceOrder(drafts[sourceDraftKey(value.id, actorId)]?.sourceOrderInput || "") === order).length === 1)
        input = undefined;
    }
    if (!previous?.newSource && source.raw === baseline.raw && !Object.keys(changes).length && input === undefined) {
      delete next[key];
      continue;
    }
    const draft: Draft = { ...previous, content: source.raw };
    if (Object.keys(changes).length) draft.sourceChanges = changes;
    else delete draft.sourceChanges;
    if (input !== undefined) draft.sourceOrderInput = input;
    else delete draft.sourceOrderInput;
    next[key] = draft;
  }
  return next;
}

export const savePageSnapshot = (
  client: QueryClient,
  snapshot: PageSaveSnapshot,
) => saveProjectSnapshots(client, [snapshot]);
/** Page and Save All use the same transaction for their frozen page drafts. */
export function saveProjectSnapshots(
  client: QueryClient,
  pages: PageSaveSnapshot[],
): Promise<PageSaveResult> {
  if (!pages.length) return Promise.resolve({ remaining: 0 });
  let requests = pending.get(client);
  if (!requests) {
    requests = new Map();
    pending.set(client, requests);
  }
  const key = JSON.stringify(
      pages.map((page) => [
        page.identityVersion,
        page.scope.projectId,
        page.scope,
        page.manual,
      ]),
    ),
    current = requests.get(key);
  if (current) return current;
  let projects = projectQueues.get(client);
  if (!projects) {
    projects = new Map();
    projectQueues.set(client, projects);
  }
  const projectKey = [
    pages[0].identityVersion,
    pages[0].scope.userId,
    pages[0].scope.teamId,
    pages[0].scope.projectId,
  ].join(":");
  const prior = projects.get(projectKey),
    queue = requests;
  const request = (prior ? prior.catch(() => {}) : Promise.resolve())
    .then(() => submit(client, structuredClone(pages)))
    .finally(() => {
      queue.delete(key);
      if (projects!.get(projectKey) === request) projects!.delete(projectKey);
    });
  projects.set(projectKey, request);
  requests.set(key, request);
  return request;
}
async function submit(
  client: QueryClient,
  pages: PageSaveSnapshot[],
): Promise<PageSaveResult> {
  const first = pages[0];
  let posted = false, confirmed = false;
  const actorCurrent = () => {
    const state = useWorkspace.getState();
    return (
      state.user?.id === first.scope.userId &&
      state.identityVersion === first.identityVersion
    );
  };
  try {
    if (
      !actorCurrent() ||
      pages.some(
        (page) =>
          page.scope.projectId !== first.scope.projectId ||
          page.scope.userId !== first.scope.userId ||
          page.identityVersion !== first.identityVersion,
      )
    )
      throw new Error("保存范围已变化，请重新操作。");
    const payload = [], baselines = new Map<string, PageDetail>();
    for (const snapshot of pages) {
      const { scope, manual } = snapshot,
        detail = await client.ensureQueryData({
          queryKey: ["page", scope.pageId],
          queryFn: ({ signal }) =>
            api<PageDetail>(`/pages/${scope.pageId}`, { signal }),
        });
      if (!actorCurrent()) throw new Error("登录状态已变化，修改仍保留。");
      if (
        detail.page.project_id !== scope.projectId ||
        detail.page.id !== scope.pageId
      )
        throw new Error("原稿页面已变化，请核对后保存。");
      baselines.set(scope.pageId, detail);
      const selected = new Set(scope.sourceIds);
      const projected = projectPageSources(detail.sources, manual, scope.userId, scope.pageId);
      const requestedOrders = new Map<number, string>();
      for (const source of projected) {
        const input = manual[sourceDraftKey(source.id, scope.userId)]?.sourceOrderInput;
        if (input === undefined) continue;
        const order = parseSourceOrder(input);
        if (order === null || order > projected.length) continue;
        const prior = requestedOrders.get(order);
        if (prior && (selected.has(source.id) || selected.has(prior))) throw new Error("条目顺序不能重复。");
        requestedOrders.set(order, source.id);
      }
      const layout = projected.filter(source => detail.sources.some(saved => saved.id === source.id) || selected.has(source.id))
        .map((source, index) => ({ ...source, order: index + 1 }));
      const entries = [];
      for (const id of scope.sourceIds) {
        const original = manual[sourceDraftKey(id, scope.userId)],
          translation = manual[draftKey(id, scope.userId)],
          proof = manual[proofDraftKey(id, scope.userId)];
        if (!original && !translation && !proof) continue;
        if (original?.deleted) {
          if (!original.newSource) entries.push({ source_id: id, delete: true });
          continue;
        }
        const source =
          detail.sources.find((source) => source.id === id) ||
          original?.newSource;
        if (original?.newSource && !useWorkspace.getState().drafts[sourceDraftKey(id, scope.userId)])
          throw new Error("条目已保存或撤销，请重新保存当前修改。");
        if (!source) throw new Error("条目已被删除或清空，修改仍保留。");
        let sourceEdit: Record<string, unknown> | undefined;
        if (original) {
          validateContentLength(original.content, "原文");
          const changes = { ...original.sourceChanges };
          delete changes.order;
          if (original.sourceOrderInput !== undefined) {
            const requested = parseSourceOrder(original.sourceOrderInput);
            if (requested === null) throw new Error("条目顺序需为正整数。");
            if (requested > projected.length) throw new Error("条目顺序不能超过本页条目数。");
          }
          const order = layout.find(value => value.id === id)?.order;
          if (order !== undefined && (original.newSource || order !== source.order)) changes.order = order;
          sourceEdit = {
            raw: original.content,
            ...changes,
          };
          if (original.newSource)
            sourceEdit = {
              raw: original.content,
              x: source.x,
              y: source.y,
              position_type: source.position_type,
              ...changes,
            };
          for (const field of ["x", "y"] as const)
            if (typeof sourceEdit[field] === "number") sourceEdit[field] = roundSourceCoordinate(sourceEdit[field]);
          if (!original.newSource) {
            if (sourceEdit.raw === source.raw) delete sourceEdit.raw;
            for (const field of ["x", "y", "position_type"] as const)
              if (sourceEdit[field] === source[field]) delete sourceEdit[field];
          }
          if (sourceEdit.x === null || sourceEdit.y === null) {
            delete sourceEdit.x;
            delete sourceEdit.y;
            delete sourceEdit.position_type;
            sourceEdit.clear_position = true;
          }
          if (!Object.keys(sourceEdit).length) sourceEdit = undefined;
        }
        if (!sourceEdit && !translation && !proof) continue;
        if (translation) validateContentLength(translation.content, "译文");
        if (proof) validateContentLength(proof.content, "校对正文");
        entries.push({
          ...(original?.newSource ? { client_key: id } : { source_id: id }),
          ...(sourceEdit ? { source: sourceEdit } : {}),
          ...(translation
            ? {
                translation: {
                  content: translation.content,
                },
              }
            : {}),
          ...(proof ? { proof: { content: proof.content } } : {}),
        });
      }
      for (const source of layout) {
        const saved = detail.sources.find(value => value.id === source.id);
        if (saved && !selected.has(source.id) && source.order !== saved.order)
          entries.push({ source_id: source.id, source: { order: source.order } });
      }
      if (entries.length)
        payload.push({
          page_id: scope.pageId,
          entries,
        });
    }
    const clearLocalRemovals = (snapshot: PageSaveSnapshot) => {
      for (const id of snapshot.scope.sourceIds) {
        const draft = snapshot.manual[sourceDraftKey(id, snapshot.scope.userId)];
        if (draft?.deleted && draft.newSource) clearEntryDrafts(snapshot.scope, [id]);
      }
      useWorkspace.setState({ drafts: reconcilePageOrderDrafts(
        baselines.get(snapshot.scope.pageId)!.sources, useWorkspace.getState().drafts,
        snapshot.scope.userId, snapshot.scope.pageId,
      ) });
    };
    if (!payload.length) {
      pages.forEach(clearLocalRemovals);
      return {
        remaining: pages.reduce(
          (count, page) => count + pageDraftCount(page.scope),
          0,
        ),
      };
    }
    const body = { pages: payload };
    posted = true;
    const response = await api<{ pages: EditPageReceipt[] }>(
      `/projects/${first.scope.projectId}/edits`,
      { method: "POST", body },
    );
    confirmed = true;
    if (!actorCurrent())
      return {
        remaining: 0,
        savedPages: response.pages.length,
      };
    let refreshError: unknown;
    for (const snapshot of pages) {
      if (!payload.some(page => page.page_id === snapshot.scope.pageId)) {
        clearLocalRemovals(snapshot);
        continue;
      }
      const page = response.pages.find(
        (value) => value.page_id === snapshot.scope.pageId,
      );
      if (!page) throw new Error("保存响应缺少页面，请重新载入。");
      const { scope } = snapshot;
      const removedIds = new Set(scope.sourceIds.filter(id => snapshot.manual[sourceDraftKey(id, scope.userId)]?.deleted));
      const pageKey = ["page", scope.pageId];
      // A newer page read or delete owns the saved baseline. The older full-page
      // receipt cannot tell which rows still exist or how they are now numbered.
      const refresh = client.getQueryData<PageDetail>(pageKey) !== baselines.get(scope.pageId);
      if (refresh) {
        await client.cancelQueries({ queryKey: pageKey, exact: true });
        if (!actorCurrent()) return { remaining: 0, savedPages: response.pages.length };
        try {
          await client.fetchQuery({
            queryKey: pageKey,
            staleTime: 0,
            retry: false,
            queryFn: async ({ signal }) => {
              const latest = await api<PageDetail>(`/pages/${scope.pageId}`, { signal });
              if (!actorCurrent()) throw new DOMException("登录状态已变化", "AbortError");
              if (latest.page.id !== scope.pageId || latest.page.project_id !== scope.projectId)
                throw new Error("原稿页面已变化，请重新载入。");
              return latest;
            },
          });
        } catch (error) {
          refreshError ||= error;
        }
        if (!actorCurrent()) return { remaining: 0, savedPages: response.pages.length };
      }
      const before = client.getQueryData<PageDetail>(["page", scope.pageId]);
      const drafts = useWorkspace.getState().drafts;
      const pendingIds = new Set(Object.entries(page.source_ids || {}).flatMap(([id, saved]) =>
        drafts[sourceDraftKey(id, scope.userId)]?.newSource ? [saved] : []));
      // A refreshed baseline may already contain newly saved IDs; their local
      // counterparts still participate once until the receipt migrates them below.
      const liveLayout = projectPageSources((before?.sources || []).filter(source => !pendingIds.has(source.id)), drafts, scope.userId, scope.pageId);
      if (!refresh) client.setQueryData<PageDetail>(
        ["page", scope.pageId],
        (detail) => {
          if (!detail || detail.page.id !== page.page_id) return detail;
          let incoming = page.sources.map((source) => ({ ...source }));
          for (const translation of page.translations || [])
            incoming = incoming.map(source => source.id === translation.source_id
              ? { ...source, translation }
              : source);
          for (const proof of page.proofs || [])
            incoming = incoming.map(source => source.id === proof.source_id
              ? { ...source, proof }
              : source);
          // A collaborator may have added sources after this request froze its snapshot. The
          // receipt only owns the sources it returned: update those in place and append newly
          // created rows, but never drop or blank rows this request did not save.
          const receipt = new Map(incoming.map(source => [source.id, source]));
          const sources = detail.sources.filter(source => !removedIds.has(source.id)).map(source => {
            const saved = receipt.get(source.id);
            if (!saved) return source;
            receipt.delete(source.id);
            return {
              ...source,
              ...saved,
              translation: saved.translation ?? source.translation,
              proof: saved.proof ?? source.proof,
            };
          });
          sources.push(...receipt.values());
          return { ...detail, sources: sources.sort((left, right) => left.order - right.order) };
        },
      );
      for (const record of page.translations || [])
        void client.invalidateQueries({ queryKey: ["source-translations", record.source_id] });
      for (const record of page.proofs || [])
        void client.invalidateQueries({ queryKey: ["source-proofs", record.source_id] });
      for (const id of scope.sourceIds) {
        const mapped = page.source_ids?.[id] || id,
          source = page.sources.find((value) => value.id === mapped),
          state = useWorkspace.getState();
        if (removedIds.has(id)) {
          clearEntryDrafts(scope, [id]);
          continue;
        }
        if (!source) continue;
        for (const kind of ["source", "translation", "proof"] as const) {
          const oldKey =
              kind === "source"
                ? sourceDraftKey(id, scope.userId)
                : kind === "translation"
                  ? draftKey(id, scope.userId)
                  : proofDraftKey(id, scope.userId),
            newKey =
              kind === "source"
                ? sourceDraftKey(mapped, scope.userId)
                : kind === "translation"
                  ? draftKey(mapped, scope.userId)
                  : proofDraftKey(mapped, scope.userId),
            sent = snapshot.manual[oldKey],
            live = state.drafts[oldKey];
          if (!sent || !live) continue;
          if (same(sent, live)) {
            state.clearDraft(oldKey);
            continue;
          }
          const next = { ...live };
          delete next.newSource;
          if (kind === "source") {
            const changes = { ...next.sourceChanges };
            for (const field of Object.keys(changes) as (keyof NonNullable<
              Draft["sourceChanges"]
            >)[])
              if (changes[field] === source[field]) delete changes[field];
            next.sourceChanges = changes;
            if (next.sourceOrderInput === sent.sourceOrderInput)
              delete next.sourceOrderInput;
          }
          state.setDraft(newKey, next);
          if (newKey !== oldKey) state.clearDraft(oldKey);
        }
        if (id !== mapped && state.selectedSource === id)
          state.selectSource(mapped);
      }
      const currentPage = client.getQueryData<PageDetail>(["page", scope.pageId]);
      const currentSources = currentPage?.sources || (refresh ? [] : page.sources);
      const next = { ...useWorkspace.getState().drafts };
      // The unsaved layout still includes unsubmitted new entries and in-flight human edits.
      for (const entry of liveLayout) {
        const id = page.source_ids?.[entry.id] || entry.id;
        const source = currentSources.find(value => value.id === id);
        if (!source || entry.order === source.order) continue;
        const key = sourceDraftKey(id, scope.userId), draft = next[key];
        next[key] = { ...draft, content: draft?.content ?? source.raw,
          sourceChanges: { ...draft?.sourceChanges, order: entry.order } };
      }
      useWorkspace.setState({ drafts: reconcilePageOrderDrafts(currentSources, next, scope.userId, scope.pageId) });
      useWorkspace.getState().registerPage({
        ...scope,
        sourceIds: projectPageSources(currentSources, useWorkspace.getState().drafts, scope.userId, scope.pageId).map(source => source.id),
      });
    }
    void Promise.all(
      [
        ["pages", first.scope.projectId],
        ["progress", first.scope.projectId],
        ["project-statistics", first.scope.projectId],
        ["recent-projects"],
      ].map((queryKey) => client.invalidateQueries({ queryKey })),
    );
    if (refreshError) throw new Error("修改已保存，页面刷新失败，请重新载入。", { cause: refreshError });
    return {
      savedPages: response.pages.length,
      remaining: pages.reduce(
        (count, page) =>
          count +
          pageDraftCount({
            ...page.scope,
            sourceIds:
              useWorkspace.getState().pageScopes[pageScopeKey(page.scope)]?.sourceIds || page.scope.sourceIds,
          }),
        0,
      ),
    };
  } catch (error) {
    // The request may have committed even when no response arrived. Refresh the
    // server state before asking the user to verify; never resubmit automatically.
    if (posted && !confirmed && outcomeUnknown(error)) {
      if (actorCurrent()) {
        await Promise.all([
          ...pages.map((page) =>
            client.invalidateQueries({ queryKey: ["page", page.scope.pageId] }),
          ),
          client.invalidateQueries({
            queryKey: ["project", first.scope.projectId],
          }),
        ]);
      }
      throw new PageSaveError(
        new Error("保存结果未知，请核对服务器数据后再操作。", { cause: error }),
      );
    }
    if (error instanceof ApiError && error.status === 409 && actorCurrent())
      await Promise.all(
        pages.map((page) =>
          client.invalidateQueries({ queryKey: ["page", page.scope.pageId] }),
        ),
      );
    throw new PageSaveError(error);
  }
}
