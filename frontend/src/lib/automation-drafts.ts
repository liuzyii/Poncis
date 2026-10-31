import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { taskReceiptKey } from "./task-types";
import { pageDraftSources } from "./page-drafts";
import { useServerAutomationTasks } from "./task-queries";
import { draftKey, sourceDraftKey, useWorkspace, type Draft, type ResultDelivery } from "./store";
import type { Source, Task, PageDetail } from "./types";

interface PrefillMergePolicy {
  overwrite?: boolean;
  drafts?: Record<string, Draft>;
}
interface DeliveryContext {
  userId: string;
  teamId: string;
  projectId: string;
  identityVersion: number;
}

const same = (left: unknown, right: unknown) =>
  JSON.stringify(left) === JSON.stringify(right);

export function deliveryNotice(delivery?: ResultDelivery): string | undefined {
  if (!delivery || delivery.received) return;
  return delivery.reason === "stale_input"
    ? "页面已有条目或原稿已变化，本次初始化结果未应用。"
    : "提取结果不完整，本次结果未应用，请重新提取。";
}

/** Initialization adds a complete ordered set of drafts to an empty page. */
function receiveAnalysis(
  task: Task, sources: Source[], assetId: string | null, actor: string,
  next: Record<string, Draft>,
): { drafts: Record<string, Draft>; count: number } | { reason: "stale_input" | "invalid_result" } {
  if (!task.captured_sources || task.captured_sources.length ||
    !task.captured_asset_id || task.captured_asset_id !== assetId ||
    pageDraftSources(sources, next, actor, task.page_id!).length)
    return { reason: "stale_input" };

  const items = [...task.result!.items].sort((a, b) => (a.order ?? 0) - (b.order ?? 0));
  const keys = new Set<string>();
  for (const [index, item] of items.entries()) {
    if (item.order !== index + 1 || !item.content?.trim() || !item.item_key || keys.has(item.item_key) ||
      item.source_id || item.x === undefined || item.y === undefined ||
      !Number.isFinite(item.x) || !Number.isFinite(item.y) ||
      item.x < 0 || item.x > 1 || item.y < 0 || item.y > 1 ||
      (item.position_type !== "inside" && item.position_type !== "outside"))
      return { reason: "invalid_result" };
    keys.add(item.item_key);
  }
  for (const item of items) {
    const id = `new:${task.id}:${task.queued_at}:${item.item_key}`;
    next[sourceDraftKey(id, actor)] = {
      content: item.content!,
      newSource: { id, page_id: task.page_id!, raw: "", x: null, y: null, position_type: null, order: item.order! },
      sourceChanges: { x: item.x, y: item.y, position_type: item.position_type },
    };
  }
  return { drafts: next, count: items.length };
}

/** Prefill retains its field-level translation policy independently of recognition. */
function receivePrefill(
  task: Task, sources: Source[], actor: string, policy: PrefillMergePolicy,
  next: Record<string, Draft>,
): number {
  let count = 0;
  for (const item of task.result!.items) {
    const source = sources.find(value => value.id === item.source_id);
    const captured = task.captured_sources?.find(value => value.id === item.source_id);
    if (!source || (captured && source.raw !== captured.raw) || !item.translation?.trim()) continue;
    const key = draftKey(source.id, actor);
    const untouched = policy.drafts !== undefined ? same(next[key], policy.drafts[key]) : !next[key];
    if (!untouched) continue;
    const live = source.translation, capturedTranslation = task.captured_translations?.[source.id];
    if (capturedTranslation !== undefined && ((capturedTranslation === null && live) ||
      (capturedTranslation && (!live || live.id !== capturedTranslation.id || live.content !== capturedTranslation.content)))) continue;
    const before = next[key]?.content ?? live?.content ?? "";
    if ((policy.overwrite || !before.trim()) && item.translation !== before) {
      next[key] = { content: item.translation };
      count++;
    }
  }
  return count;
}

/** Results become ordinary entry drafts. Their task has already finished. */
export async function receiveAutomationResult(
  client: QueryClient,
  kind: "analysis" | "prefill",
  task: Task,
  context: DeliveryContext,
  policy: PrefillMergePolicy = {},
): Promise<number> {
  if (task.status !== "succeeded" || !task.result || !task.page_id || task.project_id !== context.projectId) return 0;
  const current = () => {
    const state = useWorkspace.getState();
    return state.user?.id === context.userId && state.activeTeamId === context.teamId &&
      state.identityVersion === context.identityVersion;
  };
  const receipt = taskReceiptKey(context.userId, context.teamId, kind, task.id, task.queued_at);
  if (!current() || useWorkspace.getState().receivedResults[receipt]) return 0;
  const detail = await client.fetchQuery({
    queryKey: ["page", task.page_id], staleTime: 0,
    queryFn: ({ signal }) => api<PageDetail>(`/pages/${task.page_id}`, { signal }),
  });
  if (!current() || useWorkspace.getState().receivedResults[receipt]) return 0;
  if (detail.page.project_id !== context.projectId || detail.page.id !== task.page_id) return 0;
  const state = useWorkspace.getState(), sources = detail.sources, next = { ...state.drafts };
  const output = kind === "analysis" ? receiveAnalysis(task, sources, detail.page.asset_id, context.userId, next)
    : { drafts: next, count: receivePrefill(task, sources, context.userId, policy, next) };
  if ("reason" in output) {
    useWorkspace.setState({ receivedResults: { ...state.receivedResults, [receipt]: { received: false, reason: output.reason } } });
    return 0;
  }
  useWorkspace.setState({
    drafts: output.drafts,
    receivedResults: { ...state.receivedResults, [receipt]: { received: true } },
  });
  state.registerPage({
    userId: context.userId, teamId: context.teamId, projectId: context.projectId, pageId: task.page_id,
    sourceIds: [
      ...sources.map(source => source.id),
      ...Object.entries(output.drafts).flatMap(([key, draft]) =>
        draft.newSource && key === sourceDraftKey(draft.newSource.id, context.userId) && draft.newSource.page_id === task.page_id
          ? [draft.newSource.id] : []),
    ],
  });
  return output.count;
}

export function useProjectAutomationDrafts(projectId: string) {
  const client = useQueryClient(),
    actor = useWorkspace(state => state.user?.id || ""),
    team = useWorkspace(state => state.activeTeamId),
    identity = useWorkspace(state => state.identityVersion);
  return useServerAutomationTasks(projectId, async (task, item) => {
    await receiveAutomationResult(client, item.kind as "analysis" | "prefill", task, {
      userId: actor, teamId: team, projectId, identityVersion: identity,
    });
  });
}
