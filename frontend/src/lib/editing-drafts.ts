import type { QueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { parseSourceOrder } from "./source-order";
import { draftKey, sourceDraftKey, useWorkspace, type Draft } from "./store";
import { withTranslationReceipt } from "./translation-cache";
import { validateContentLength } from "./text";
import type { FileDetail, Source, Translation } from "./types";

type SourceChanges = NonNullable<Draft["sourceChanges"]>;
const pending = new WeakMap<QueryClient, Map<string, Promise<unknown>>>();

// A page save and an individual save share one receipt for the same draft.
function saveOnce<T>(client: QueryClient, key: string, send: () => Promise<T>): Promise<T> {
  let requests = pending.get(client);
  if (!requests) {
    requests = new Map();
    pending.set(client, requests);
  }
  const current = requests.get(key);
  if (current) return current as Promise<T>;
  const queue = requests;
  const request = send().finally(() => queue.delete(key));
  requests.set(key, request);
  return request;
}

function isCurrentActor(actorId: string, identityVersion: number) {
  const state = useWorkspace.getState();
  return !!actorId && state.user?.id === actorId && state.identityVersion === identityVersion;
}

function requireCurrentActor(actorId: string, identityVersion: number) {
  if (!isCurrentActor(actorId, identityVersion))
    throw new Error("登录状态已变化，请重新保存。");
}

export function saveSourceDraft(
  client: QueryClient,
  source: Source,
  actorId: string,
  key = sourceDraftKey(source.id, actorId),
  onSaved?: (source: Source) => void | Promise<unknown>,
  snapshot?: Draft,
): Promise<Source> {
  const identityVersion = useWorkspace.getState().identityVersion;
  return saveOnce(client, `${identityVersion}:${actorId}:${key}`, async () => {
    requireCurrentActor(actorId, identityVersion);
    const remainingDraft = useWorkspace.getState().drafts[key];
    const live = snapshot ? { ...snapshot } : remainingDraft;
    if (!live) return source;
    validateContentLength(live.content, "原文");
    const rawOrder = live.sourceOrderInput,
      order = rawOrder === undefined ? null : parseSourceOrder(rawOrder);
    if (rawOrder !== undefined && order === null) throw new Error("条目顺序需为正整数");
    const changes: SourceChanges = { ...live.sourceChanges };
    // The raw control denotes the displayed position, independently of legacy stored keys.
    delete changes.order_key;
    if (order !== null) changes.order_key = order;
    const sent: Draft = { ...live, sourceChanges: changes };
    const out = await api<Source>(`/sources/${source.id}`, {
      method: "PATCH",
      body: { expected_version: sent.baseVersion, content: sent.content, ...changes },
    });
    if (!isCurrentActor(actorId, identityVersion)) return out;
    // The write receipt is authoritative even if a later page refresh fails.
    // Replace the saved original before clearing the corresponding draft.
    client.setQueriesData<FileDetail>({ queryKey: ["file"] }, detail => detail?.sources?.some(value => value.id === out.id) ? {
      ...detail, sources: detail.sources.map(value => value.id === out.id && value.version <= out.version ? out : value),
    } : detail);
    const state = useWorkspace.getState();
    const remaining = state.drafts[key];
    if (remaining) {
      const keepContent = remaining.content !== sent.content,
        keepOrder = remaining.sourceOrderInput !== sent.sourceOrderInput,
        nextChanges: SourceChanges = { ...remaining.sourceChanges };
      delete nextChanges.order_key;
      for (const field of Object.keys(nextChanges) as (keyof SourceChanges)[]) {
        if (nextChanges[field] === out[field]) delete nextChanges[field];
      }
      if (!keepContent && !keepOrder && !Object.keys(nextChanges).length) state.clearDraft(key);
      else state.setDraft(key, {
        content: remaining.content,
        baseVersion: out.version,
        sourceChanges: nextChanges,
        ...(keepOrder && remaining.sourceOrderInput !== undefined
          ? { sourceOrderInput: remaining.sourceOrderInput } : {}),
      });
    }
    await onSaved?.(out);
    return out;
  });
}

export function saveTranslationDraft(
  client: QueryClient,
  source: Source,
  targetId: string,
  actorId: string,
  fallbackRecord?: Translation,
  snapshot?: Draft,
): Promise<Translation> {
  const key = draftKey(source.id, targetId, actorId),
    identityVersion = useWorkspace.getState().identityVersion;
  return saveOnce(client, `${identityVersion}:${actorId}:${key}`, async () => {
    requireCurrentActor(actorId, identityVersion);
    const live = useWorkspace.getState().drafts[key];
    const sent = snapshot?.content ?? live?.content ?? fallbackRecord?.content;
    if (!targetId || sent === undefined) throw new Error("当前没有待保存的译文。");
    validateContentLength(sent, "译文");
    const out = await api<Translation>(`/sources/${source.id}/translation`, {
      method: "PUT",
      body: { target_id: targetId, content: sent },
    });
    if (!isCurrentActor(actorId, identityVersion)) return out;
    const state = useWorkspace.getState();
    client.setQueryData<Translation[]>(
      ["translations", source.id, targetId],
      current => withTranslationReceipt(current, out),
    );
    state.clearDraft(key, sent);
    const remaining = useWorkspace.getState().drafts[key];
    if (remaining) state.setDraft(key, { ...remaining, baseVersion: out.version });
    void client.invalidateQueries({ queryKey: ["progress"] });
    return out;
  });
}
