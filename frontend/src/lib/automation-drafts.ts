import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { taskReceiptKey } from "./task-types";
import { reconcilePageOrderDrafts } from "./page-drafts";
import { useServerAutomationTasks } from "./task-queries";
import { draftKey, sourceDraftKey, useWorkspace, type Draft } from "./store";
import type {
  Source,
  Task,
  PageDetail,
} from "./types";

export interface AutomationMergePolicy {
  overwrite?: boolean;
  drafts?: Record<string, Draft>;
}
const same = (left: unknown, right: unknown) =>
  JSON.stringify(left) === JSON.stringify(right);


/** Results become ordinary entry drafts. Their task has already finished. */
export async function receiveAutomationResult(
  client: QueryClient,
  kind: "analysis" | "prefill",
  task: Task,
  context: {
    userId: string;
    teamId: string;
    projectId: string;
    identityVersion: number;
  },
  policy: AutomationMergePolicy = {},
): Promise<number> {
  if (
    task.status !== "succeeded" ||
    !task.result ||
    !task.page_id
  ) return 0;
  const current = () => {
    const state = useWorkspace.getState();
    const actorMatches = state.user?.id === context.userId,
      teamMatches = state.activeTeamId === context.teamId,
      loginMatches = state.identityVersion === context.identityVersion;
    return actorMatches && teamMatches && loginMatches;
  };
  const receipt = taskReceiptKey(context.userId, context.teamId, kind, task.id, task.queued_at);
  if (!current()) return 0;
  if (useWorkspace.getState().receivedResults[receipt]) return 0;
  const detail = await client.fetchQuery({
    queryKey: ["page", task.page_id],
    staleTime: 0,
    queryFn: ({ signal }) =>
      api<PageDetail>(`/pages/${task.page_id}`, { signal }),
  });
  if (!current()) return 0;
  if (useWorkspace.getState().receivedResults[receipt]) return 0;
  if (
    detail.page.project_id !== context.projectId ||
    detail.page.id !== task.page_id
  ) return 0;
  const sources = detail.sources;
  const overwrites = !!policy.overwrite;
  const next = { ...useWorkspace.getState().drafts };
  const localNewEntries = Object.entries(next).some(
    ([key, draft]) => !!draft.newSource && draft.newSource.page_id === task.page_id && key === sourceDraftKey(draft.newSource.id, context.userId),
  );
  // A newly saved or removed manual entry can overlap a newly detected bubble.
  const capturedIds = task.captured_sources && new Set(task.captured_sources.map(source => source.id));
  const structureChanged = capturedIds !== undefined &&
    (capturedIds.size !== sources.length || sources.some(source => !capturedIds.has(source.id)));
  const items = kind === "analysis" ? [...task.result.items].sort((a,b)=>(a.order ?? 0)-(b.order ?? 0)) : task.result.items;
  if (kind === "analysis" && items.some((item, index) => item.order !== index + 1)) return 0;
  const localStructureChanged = sources.some(source => {
    const draft = next[sourceDraftKey(source.id, context.userId)];
    return draft?.sourceOrderInput !== undefined || Object.keys(draft?.sourceChanges || {}).length > 0;
  });
  const savedOrderChanged = task.captured_sources?.some(captured => {
    const source = sources.find(source => source.id === captured.id);
    return !source || (["order", "x", "y", "position_type"] as const).some(field => source[field] !== captured[field]);
  });
  const mergeOrder = kind === "analysis" && !localNewEntries && !structureChanged && !localStructureChanged && !savedOrderChanged;
  let count = 0;
  const untouched = (key: string) =>
    policy.drafts !== undefined
      ? same(next[key], policy.drafts[key])
      : !next[key];
  for (const item of items) {
    if (!item.source_id && !mergeOrder) continue;
    const source = sources.find((value) => value.id === item.source_id),
      captured = task.captured_sources?.find(
        (value) => value.id === item.source_id,
      );
    if (
      item.source_id &&
      (!source || (captured && (
        kind === "prefill" ? source.raw !== captured.raw :
          (["x", "y", "position_type"] as const).some(field => source[field] !== captured[field]))))
    )
      continue;
    // Prefill only fills saved originals; a discovery receipt never invents a source.
    if (!source && kind === "prefill") continue;
    const id = source?.id || `new:${task.id}:${task.queued_at}:${item.item_key}`,
      key = sourceDraftKey(id, context.userId),
      translationKey = draftKey(id, context.userId);
    const base: Source = source || {
      id,
      page_id: task.page_id,
      raw: "",
      x: null,
      y: null,
      position_type: null,
      order: item.order!,
    };
    const previous = next[key],
      content = previous?.content ?? base.raw,
      changes = { ...previous?.sourceChanges };
    let value = content,
      changed = false;
    if (
      kind === "analysis" &&
      item.content?.trim() &&
      (!source || !captured || source.raw === captured.raw) &&
      untouched(key) &&
      (overwrites || !content.trim()) &&
      item.content !== content
    ) {
      value = item.content;
      changed = true;
    }
    if (kind === "analysis" && untouched(key)) {
      for (const field of ["x", "y", "position_type"] as const) {
        const before = changes[field] ?? base[field],
          after = item[field];
        if (
          after !== undefined &&
          after !== null &&
          before === null &&
          after !== before
        ) {
          Object.assign(changes, { [field]: after });
          changed = true;
        }
      }
    }
    if (!source && (!value.trim() || item.x === undefined || item.y === undefined || !item.position_type)) continue;
    if (mergeOrder && source && item.order !== source.order) {
      changes.order = item.order;
      changed = true;
    }
    const orderInput = previous?.sourceOrderInput;
    if (changed || !source) {
      next[key] = {
        ...previous,
        content: value,
        ...(!source ? { newSource: base } : {}),
        ...(Object.keys(changes).length ? { sourceChanges: changes } : {}),
        ...(orderInput !== undefined ? { sourceOrderInput: orderInput } : {}),
      };
      count++;
    }
    if (
      kind === "prefill" &&
      item.translation?.trim() &&
      untouched(translationKey)
    ) {
      const live = source?.translation;
      const capturedTranslation = task.captured_translations?.[id];
      if (
        capturedTranslation !== undefined &&
        ((capturedTranslation === null && live) ||
          (capturedTranslation &&
            (!live ||
              live.id !== capturedTranslation.id ||
              live.content !== capturedTranslation.content)))
      )
        continue;
      const before = next[translationKey]?.content ?? live?.content ?? "";
      if ((overwrites || !before.trim()) && item.translation !== before) {
        next[translationKey] = {
          content: item.translation,
          };
        if (!changed && source) count++;
      }
    }
  }
  const state = useWorkspace.getState();
  useWorkspace.setState({
    drafts: mergeOrder ? reconcilePageOrderDrafts(sources, next, context.userId, task.page_id) : next,
    receivedResults: {
      ...state.receivedResults,
      [receipt]: { received: true },
    },
  });
  state.registerPage({
    userId: context.userId,
    teamId: context.teamId,
    projectId: context.projectId,
    pageId: task.page_id,
    sourceIds: [
      ...sources.map((source) => source.id),
      ...Object.entries(next).flatMap(([key, draft]) =>
        draft.newSource && key === sourceDraftKey(draft.newSource.id, context.userId) &&
        draft.newSource.page_id === task.page_id
          ? [draft.newSource.id]
          : [],
      ),
    ],
  });
  return count;
}

export function useProjectAutomationDrafts(projectId: string) {
  const client = useQueryClient(),
    actor = useWorkspace((state) => state.user?.id || ""),
    team = useWorkspace((state) => state.activeTeamId),
    identity = useWorkspace((state) => state.identityVersion);
  return useServerAutomationTasks(
    projectId,
    async (task, item) => {
      await receiveAutomationResult(
        client,
        item.kind as "analysis" | "prefill",
        task,
        {
          userId: actor,
          teamId: team,
          projectId,
          identityVersion: identity,
        },
      );
    },
  );
}
