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
  const entries = enabled ? Object.entries(drafts).filter(([key, draft]) => key.startsWith(`${scope}:`) && draft.task.source_set_version === sourceSetVersion) : [];
  const originals = [...new Set(entries.filter(([, draft]) => draft.kind === "prefill")
    .flatMap(([, draft]) => draft.result.items.flatMap(item => item.source_id ? [item.source_id] : [])))];
  useQueries({ queries: originals.map(id => ({ queryKey: ["translations", id, targetId],
    queryFn: ({ signal }: { signal: AbortSignal }) => api<Translation[]>(`/sources/${id}/translations?target_id=${targetId}`, { signal }),
    enabled: !!targetId })) });
  return entries;
}

export function automationRows(entries: [string, AutomationDraft][], sources: Source[], targetId: string, userId: string, client?: QueryClient): AutomationRow[] {
  const rows = new Map<string, AutomationRow>(), manual = useWorkspace.getState().drafts;
  for (const [key, draft] of entries) {
    const args = (draft.task as AnalysisTask).arguments;
    for (const item of draft.result.items) {
      const current = sources.find(source => source.id === item.source_id), captured = draft.task.captured_sources?.find(source => source.id === item.source_id);
      if (item.source_id && !current) continue;
      if (current && captured && current.version !== captured.version) continue;
      const id = item.source_id || `automation:${draft.task.id}:${item.item_key}`;
      const original = manual[sourceDraftKey(id, userId)], translation = manual[draftKey(id, targetId, userId)];
      if (current && original && original.baseVersion !== current.version) continue;
      if (draft.kind === "prefill" && current && client) {
        const records = client.getQueryData<Translation[]>(["translations", id, targetId]);
        if (!records) continue;
        const live = records[0], baseline = draft.task.captured_translations?.[id];
        if ((baseline == null && live) || (baseline && (!live || baseline.id !== live.id || baseline.version !== live.version ||
          baseline.content !== live.content || baseline.selected !== live.selected))) continue;
      }
      const source: Source = current ? { ...current } : { id, file_version_id: draft.task.file_version_id || "", order_key: sources.length + rows.size + 1,
        content: "", x: null, y: null, position_type: null, line_break_after: null, requirement: "required", archived: false, text_version: 1, version: 0 };
      const appliesOriginal = !current || (draft.kind === "analysis" && args?.mode !== "markers" &&
        (args?.overwrite || !source.content.trim()));
      const appliesMarker = !current || (draft.kind === "analysis" && args?.mode !== "text" &&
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
