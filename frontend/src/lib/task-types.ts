export type TaskKind = "analysis" | "prefill" | "export" | "terms";
export const taskStates = [
  "queued",
  "running",
  "succeeded",
  "failed",
  "cancelled",
] as const;
export type TaskState = (typeof taskStates)[number];
export type TaskFilter = "all" | TaskState;
export type TaskItemFilter = TaskFilter;
export interface TaskCounts {
  total: number;
  queued: number;
  running: number;
  succeeded: number;
  failed: number;
  cancelled: number;
}
export interface TaskTimestamps {
  queued_at: string;
  started_at?: string | null;
  finished_at?: string | null;
}
export interface TaskRun extends TaskTimestamps {
  id: string;
  retry_count?: number;
  storage_bytes?: number;
  kind: TaskKind;
  scope: string;
  mode: string;
  team_id: string;
  project_set_id: string;
  project_set_name: string;
  project_id?: string;
  project_name: string;
  page_id?: string;
  initiated_by: string;
  initiator_name: string;
  status: TaskState;
  counts: TaskCounts;
  can_cancel: boolean;
  can_retry: boolean;
  can_delete: boolean;
}
export interface TaskItem extends TaskTimestamps {
  task_id: string;
  project_id: string;
  page_id?: string;
  name: string;
  kind: TaskKind;
  status: TaskState;
  can_cancel: boolean;
  can_retry: boolean;
  can_delete: boolean;
  available: boolean;
  artifact_asset_id?: string;
  retry_count: number;
  storage_bytes?: number;
  skipped_reason?: string;
}
export interface TermTaskReceipt extends TaskTimestamps {
  id: string;
  group_id: string;
  project_id: string;
  initiated_by: string;
  status: TaskState;
  result?: import("./types").TermExtractionResult | null;
  retry_count: number;
  storage_bytes?: number;
  skipped_reason?: string;
}
export interface TaskRunPage {
  items: TaskRun[];
  next_cursor?: string;
  total: number;
  active_count: number;
}
export interface TaskRunDetail {
  group: TaskRun;
  items: TaskItem[];
  next_cursor?: string;
}
export interface TaskActionResult {
  group: TaskRun;
  group_id?: string;
  changed: number;
  skipped: number;
}
export interface TaskScope {
  projectSetId?: string;
  projectId?: string;
  pageId?: string;
}
export interface TaskSearch extends TaskScope {
  kind?: TaskKind;
  status?: Exclude<TaskFilter, "all">;
  after?: string;
  page?: number;
  run?: string;
  detailStatus?: Exclude<TaskItemFilter, "all">;
  detailAfter?: string;
  detailPage?: number;
}

const kinds: readonly string[] = ["analysis", "prefill", "export", "terms"];
/** Keep scoped visits explicit: invalid IDs must reach authorization, never become a team-wide request. */
export function taskSearch(search: Record<string, unknown>): TaskSearch {
  const text = (key: string) =>
    typeof search[key] === "string" && search[key]
      ? (search[key] as string)
      : undefined;
  const page = (key: string) =>
    Number.isSafeInteger(Number(search[key])) && Number(search[key]) > 0
      ? Number(search[key])
      : undefined;
  return {
    projectSetId: text("projectSetId"),
    projectId: text("projectId"),
    pageId: text("pageId"),
    kind: kinds.includes(String(search.kind))
      ? (search.kind as TaskKind)
      : undefined,
    status: taskStates.includes(String(search.status) as TaskState)
      ? (search.status as TaskSearch["status"])
      : undefined,
    after: text("after"),
    page: page("page"),
    run: text("run"),
    detailStatus: taskStates.includes(String(search.detailStatus) as TaskState)
      ? (search.detailStatus as TaskSearch["detailStatus"])
      : undefined,
    detailAfter: text("detailAfter"),
    detailPage: page("detailPage"),
  };
}

export const taskKindNames: Record<TaskKind, string> = {
  analysis: "原文提取",
  prefill: "自动翻译",
  export: "导出",
  terms: "术语提取",
};
export const taskStateNames: Record<TaskState, string> = {
  queued: "排队中",
  running: "进行中",
  succeeded: "已完成",
  failed: "失败",
  cancelled: "已取消",
};
export const taskRunName = (run: Pick<TaskRun, "kind">) =>
  taskKindNames[run.kind];
export const taskActive = (status: TaskState) =>
  status === "queued" || status === "running";

/** A rebuilt development database can reuse IDs; queued_at belongs to this one execution. */
export function taskReceiptKey(actorId: string, teamId: string, kind: TaskKind, id: string, queuedAt?: string | null): string {
  if (!queuedAt) throw new Error("任务缺少入队时间，请重新载入后再试。");
  return [actorId, teamId, kind, id, queuedAt].join(":");
}
