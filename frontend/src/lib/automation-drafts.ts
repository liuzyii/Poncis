import { useEffect, useState } from "react";
import { useQueries, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { useAutomationRunning } from "./task-batches";
import { draftKey, sourceDraftKey, useWorkspace, type AutomationDraft } from "./store";
import type { AnalysisTask, ModelItem, Source, Task, Translation } from "./types";

export interface AutomationRow {
  key: string; draft: AutomationDraft; item: ModelItem; source: Source;
  appliesOriginal: boolean; appliesMarker: boolean;
}
export const automationScope = (actor: string, team: string, project: string, file: string, version: string) =>
  [actor, team, project, file, version].join(":");

/** Project task polling also exposes candidates for pages whose editor has never been opened. */
export function useProjectAutomationDrafts(projectId: string, targetId: string) {
  const client = useQueryClient(), userId = useWorkspace(state => state.user?.id || ""), teamId = useWorkspace(state => state.activeTeamId),
    tracked = useWorkspace(state => state.tasks);
  useAutomationRunning({ kind: "analysis", projectId });
  useAutomationRunning({ kind: "prefill", projectId, targetId });
  useEffect(() => {
    if (!userId || !teamId || !projectId) return;
    const receive = () => {
      const state = useWorkspace.getState();
      if (state.user?.id !== userId || state.activeTeamId !== teamId) return;
      for (const trackedTask of tracked) {
        if (trackedTask.projectId !== projectId || !["analysis", "prefill"].includes(trackedTask.kind)) continue;
        const receipt = client.getQueryData<Task>(["task", trackedTask.kind, trackedTask.id]);
        if (receipt?.status !== "awaiting_save" || !receipt.result || !receipt.file_id || !receipt.file_version_id ||
          receipt.target_id && receipt.target_id !== targetId) continue;
        const prefix = automationScope(userId, teamId, projectId, receipt.file_id, receipt.file_version_id), key = `${prefix}:${trackedTask.kind}:${receipt.id}`;
        if (!state.automationDrafts[key]) state.setAutomationDraft(key, { kind: trackedTask.kind as AutomationDraft["kind"], task: receipt, result: structuredClone(receipt.result) });
        state.registerPage({ userId, teamId, projectId, fileId: receipt.file_id, versionId: receipt.file_version_id, targetId: receipt.target_id || targetId,
          sourceIds: receipt.result.items.map(item => item.source_id || `automation:${receipt.id}:${item.item_key}`) });
      }
    };
    receive();
    return client.getQueryCache().subscribe(event => {
      if (event.type === "updated" && event.action.type === "success" && event.query.queryKey[0] === "task") receive();
    });
  }, [client, userId, teamId, projectId, targetId, tracked]);
}

export function usePageAutomation(projectId: string, fileId: string, versionId: string, sourceSetVersion: number, targetId: string, enabled: boolean) {
  const client = useQueryClient(), userId = useWorkspace(s => s.user?.id || ""), teamId = useWorkspace(s => s.activeTeamId),
    drafts = useWorkspace(s => s.automationDrafts), tracked = useWorkspace(s => s.tasks), [revision, setRevision] = useState(0);
  useAutomationRunning({ kind: "analysis", projectId, fileId });
  useAutomationRunning({ kind: "prefill", projectId, fileId, targetId });
  const scope = automationScope(userId, teamId, projectId, fileId, versionId);
  useEffect(() => client.getQueryCache().subscribe(event => {
    if (event.type === "updated" && event.action.type === "success" && ["task", "translations"].includes(String(event.query.queryKey[0]))) setRevision(value => value + 1);
  }), [client]);
  useEffect(() => {
    if (!enabled || !userId || !teamId || !versionId) return;
    for (const task of tracked) {
      if (task.projectId !== projectId || !["analysis", "prefill"].includes(task.kind)) continue;
      const receipt = client.getQueryData<Task>(["task", task.kind, task.id]);
      if (receipt?.status !== "awaiting_save" || !receipt.result || receipt.file_id !== fileId || receipt.file_version_id !== versionId || receipt.source_set_version !== sourceSetVersion ||
        (receipt.target_id && receipt.target_id !== targetId)) continue;
      const key = `${scope}:${task.kind}:${task.id}`;
      if (!useWorkspace.getState().automationDrafts[key])
        useWorkspace.getState().setAutomationDraft(key, { kind: task.kind as AutomationDraft["kind"], task: receipt, result: structuredClone(receipt.result) });
    }
  }, [client, enabled, scope, userId, teamId, projectId, fileId, versionId, sourceSetVersion, targetId, tracked, revision]);
  const entries = enabled ? Object.entries(drafts).filter(([key, draft]) => key.startsWith(`${scope}:`) && (draft.applied || draft.task.source_set_version === sourceSetVersion)) : [];
  const originals = [...new Set(entries.filter(([, draft]) => draft.kind === "prefill")
    .flatMap(([, draft]) => draft.result.items.flatMap(item => item.source_id ? [item.source_id] : [])))];
  useQueries({ queries: originals.map(id => ({ queryKey: ["translations", id, targetId],
    queryFn: ({ signal }: { signal: AbortSignal }) => api<Translation[]>(`/sources/${id}/translations?target_id=${targetId}`, { signal }),
    enabled: !!targetId })) });
  return entries;
}

export function automationRows(entries: [string, AutomationDraft][], sources: Source[], targetId: string, userId: string, client?: QueryClient,
  manual = useWorkspace.getState().drafts): AutomationRow[] {
  const rows = new Map<string, AutomationRow>();
  for (const [key, draft] of entries) {
    const args = (draft.task as AnalysisTask).arguments;
    for (const item of draft.result.items) {
      const appliedId = draft.applied?.task.applied_items?.[item.item_key];
      const current = sources.find(source => source.id === (appliedId || item.source_id)), captured = draft.task.captured_sources?.find(source => source.id === item.source_id);
      if (item.source_id && !current) continue;
      if (!draft.applied && current && captured && current.version !== captured.version) continue;
      const id = item.source_id || `automation:${draft.task.id}:${item.item_key}`;
      const original = manual[sourceDraftKey(id, userId)], translation = manual[draftKey(id, targetId, userId)];
      if (!draft.applied && current && original && original.baseVersion !== current.version) continue;
      if (!draft.applied && draft.kind === "prefill" && current && client) {
        const records = client.getQueryData<Translation[]>(["translations", id, targetId]);
        if (!records) continue;
        const live = records[0], baseline = draft.task.captured_translations?.[id];
        if ((baseline == null && live) || (baseline && (!live || baseline.id !== live.id || baseline.version !== live.version ||
          baseline.content !== live.content || baseline.selected !== live.selected))) continue;
      }
      const source: Source = current ? { ...current, id } : { id, file_version_id: draft.task.file_version_id || "", order_key: sources.length + rows.size + 1,
        content: "", x: null, y: null, position_type: null, requirement: "required", archived: false, text_version: 1, version: 0 };
      const appliesOriginal = draft.applied ? draft.applied.originalKeys.includes(item.item_key) : !current || (draft.kind === "analysis" && args?.mode !== "markers" &&
        (args?.overwrite || !source.content.trim()));
      const appliesMarker = draft.applied ? draft.applied.markerKeys.includes(item.item_key) : !current || (draft.kind === "analysis" && args?.mode !== "text" &&
        (args?.mode === "markers" || args?.overwrite || source.x === null || source.y === null || source.position_type === null));
      if (!current && draft.kind === "analysis" && args?.mode === "markers") continue;
      const merged: ModelItem = { ...item, content: original?.content ?? (appliesOriginal ? item.content ?? source.content : source.content),
        ...(translation ? { translation: translation.content } : {}) };
      source.content = merged.content!;
      source.x = original?.sourceChanges?.x ?? (appliesMarker ? item.x ?? source.x : source.x);
      source.y = original?.sourceChanges?.y ?? (appliesMarker ? item.y ?? source.y : source.y);
      source.position_type = original?.sourceChanges?.position_type ?? (appliesMarker ? item.position_type ?? source.position_type : source.position_type);
      if (source.x !== null) merged.x = source.x;
      if (source.y !== null) merged.y = source.y;
      if (source.position_type) merged.position_type = source.position_type;
      rows.set(id, { key, draft, item: merged, source, appliesOriginal, appliesMarker });
    }
  }
  return [...rows.values()];
}

export function editAutomationItem(row: AutomationRow, changes: Partial<ModelItem>) {
  const state = useWorkspace.getState(), draft = state.automationDrafts[row.key];
  if (!draft) return;
  state.setAutomationDraft(row.key, { ...draft, result: { items: draft.result.items.map(item => item.item_key === row.item.item_key ? { ...item, ...changes } : item) } });
}
