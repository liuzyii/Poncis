import { useEffect, useRef } from "react";
import {
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { api } from "./api";
import type { CommandContext } from "./command-context";
import { useWorkspace } from "./store";
import {
  taskActive,
  taskReceiptKey,
  type TaskRun,
  type TaskItem,
  type TaskRunDetail,
  type TaskRunPage,
  type TaskScope,
  type TaskSearch,
  type TaskKind,
  type TaskState,
} from "./task-types";
import type { Task } from "./types";

export const taskQueryPrefix = "task-runs";
export interface TaskIdentity {
  actorId: string;
  teamId: string;
  identityVersion: number;
}
export const taskResultKey = (
  identity: TaskIdentity,
  kind: TaskKind,
  id: string,
  queuedAt: string,
) =>
  [
    "task-output",
    identity.actorId,
    identity.teamId,
    identity.identityVersion,
    kind,
    id,
    queuedAt,
  ] as const;
const metadataPrefixes = [
  taskQueryPrefix,
  "task-run-detail",
  "task-result-discovery",
  "exports",
];
export async function invalidateTaskQueries(
  client: QueryClient,
  identity: { actorId?: string; teamId: string },
) {
  if (!identity.actorId || !identity.teamId) return;
  const scoped = (key: readonly unknown[]) =>
    key[1] === identity.actorId && key[2] === identity.teamId;
  // A delete can race an output read. Stop its merge before refreshing authoritative membership.
  await client.cancelQueries({
    predicate: (query) =>
      query.queryKey[0] === "task-result-discovery" && scoped(query.queryKey),
  });
  await client.invalidateQueries(
    {
      predicate: (query) =>
        metadataPrefixes.includes(String(query.queryKey[0])) &&
        scoped(query.queryKey),
    },
    { cancelRefetch: false },
  );
}
function useTaskIdentity(): TaskIdentity {
  return {
    actorId: useWorkspace((state) => state.user?.id || ""),
    teamId: useWorkspace((state) => state.activeTeamId),
    identityVersion: useWorkspace((state) => state.identityVersion),
  };
}
export function taskListPath(
  teamId: string,
  scope: TaskScope & Pick<TaskSearch, "kind" | "status" | "after">,
  limit = 20,
) {
  const params = new URLSearchParams({ team_id: teamId, limit: String(limit) });
  if (scope.projectSetId) params.set("project_set_id", scope.projectSetId);
  if (scope.projectId) params.set("project_id", scope.projectId);
  if (scope.pageId) params.set("page_id", scope.pageId);
  if (scope.kind) params.set("kind", scope.kind);
  if (scope.status) params.set("status", scope.status);
  if (scope.after) params.set("after", scope.after);
  return `/tasks?${params}`;
}
export function useTaskRuns(
  scope: TaskScope & Pick<TaskSearch, "kind" | "status" | "after">,
  enabled = true,
  limit = 20,
) {
  const identity = useTaskIdentity(),
    path = taskListPath(identity.teamId, scope, limit);
  return useQuery({
    queryKey: [
      taskQueryPrefix,
      identity.actorId,
      identity.teamId,
      identity.identityVersion,
      path,
    ],
    queryFn: ({ signal }) => api<TaskRunPage>(path, { signal }),
    enabled: enabled && !!identity.actorId && !!identity.teamId,
    staleTime: 1000,
    // A list can acquire new work even after its visible rows finish. Back off while idle.
    refetchInterval: (query) => (query.state.data?.active_count ? 3000 : 30000),
  });
}
export interface TaskDetailOptions {
  status?: TaskState;
  after?: string;
  pageId?: string;
  projectId?: string;
  limit?: number;
}
export function taskDetailPath(runId: string, options: TaskDetailOptions = {}) {
  const params = new URLSearchParams({ limit: String(options.limit || 20) });
  if (options.status) params.set("status", options.status);
  if (options.after) params.set("after", options.after);
  if (options.pageId) params.set("page_id", options.pageId);
  if (options.projectId) params.set("project_id", options.projectId);
  return `/tasks/${encodeURIComponent(runId)}?${params}`;
}
export function useTaskDetail(runId: string, options: TaskDetailOptions = {}) {
  const identity = useTaskIdentity(),
    path = taskDetailPath(runId, options);
  return useQuery({
    queryKey: [
      "task-run-detail",
      identity.actorId,
      identity.teamId,
      identity.identityVersion,
      path,
    ],
    queryFn: ({ signal }) => api<TaskRunDetail>(path, { signal }),
    enabled: !!identity.actorId && !!identity.teamId && !!runId,
    staleTime: 1000,
    refetchInterval: (query) =>
      query.state.data && taskActive(query.state.data.group.status)
        ? 3000
        : false,
  });
}
interface ResultCatalog {
  initialized: boolean;
  runs: Map<string, TaskRun>;
  revisions: Map<string, string>;
}
const resultCatalogs = new WeakMap<QueryClient, Map<string, ResultCatalog>>();
const revision = (run: TaskRun) => JSON.stringify([run.queued_at, run.status, run.counts]);
interface ResultReceipt {
  id: string;
  queued_at: string;
  status: string;
  project_id: string;
  page_id?: string;
  result?: unknown;
}
function validateResultReceipt(task: ResultReceipt, item: TaskItem) {
  if (
    !task.queued_at || !item.queued_at ||
    task.id !== item.task_id || task.queued_at !== item.queued_at ||
    task.project_id !== item.project_id || task.page_id !== item.page_id ||
    ((item.kind === "analysis" || item.kind === "prefill") && !item.page_id)
  ) throw new Error("任务记录已变化，请重新载入。");
}
interface RecoveryOptions<T extends ResultReceipt> {
  scope: TaskScope;
  kinds: readonly TaskKind[];
  enabled: boolean;
  accept?: (task: T, item: TaskItem) => Promise<void>;
}

/** Discover history once, then read results only for new, active, or changed runs. */
export function useTaskResultRecovery<T extends ResultReceipt>({
  scope,
  kinds,
  enabled,
  accept,
}: RecoveryOptions<T>) {
  const kind = kinds.length === 1 ? kinds[0] : undefined;
  const client = useQueryClient(),
    identity = useTaskIdentity(),
    hydrated = useWorkspace((state) => state.draftHydrationReady),
    receiver = useRef(accept);
  receiver.current = accept;
  const summary = useTaskRuns({ ...scope, kind }, enabled && hydrated),
    path = taskListPath(identity.teamId, { ...scope, kind });
  const key = [
      "task-result-discovery",
      identity.actorId,
      identity.teamId,
      identity.identityVersion,
      path,
    ],
    catalogKey = JSON.stringify(key);
  let catalogs = resultCatalogs.get(client);
  if (!catalogs) {
    catalogs = new Map();
    resultCatalogs.set(client, catalogs);
  }
  let catalog = catalogs.get(catalogKey);
  if (!catalog) {
    catalog = { initialized: false, runs: new Map(), revisions: new Map() };
    catalogs.set(catalogKey, catalog);
  }
  const query = useQuery({
    queryKey: key,
    enabled:
      enabled &&
      hydrated &&
      !!identity.actorId &&
      !!identity.teamId &&
      !!summary.data &&
      !summary.isError,
    queryFn: async ({ signal }) => {
      const current = () =>
        !signal.aborted &&
        useWorkspace.getState().user?.id === identity.actorId &&
        useWorkspace.getState().activeTeamId === identity.teamId &&
        useWorkspace.getState().identityVersion === identity.identityVersion;
      const invalidated = !!client.getQueryState(key)?.isInvalidated;
      const force = !catalog.initialized || invalidated;
      let page = invalidated
        ? await client.fetchQuery({
            queryKey: [
              taskQueryPrefix,
              identity.actorId,
              identity.teamId,
              identity.identityVersion,
              path,
            ],
            queryFn: ({ signal: listSignal }) =>
              api<TaskRunPage>(path, { signal: listSignal }),
            staleTime: 0,
          })
        : summary.data!;
      const seen = new Set<string>(),
        listed = new Set<string>();
      do {
        if (!current()) return 0;
        const reachedKnown = page.items.some((run) => catalog.runs.get(run.id)?.queued_at === run.queued_at);
        for (const run of page.items) {
          catalog.runs.set(run.id, run);
          listed.add(run.id);
        }
        if (!page.next_cursor || (!force && reachedKnown)) break;
        if (seen.has(page.next_cursor))
          throw new Error("任务列表分页未继续，请重新载入。");
        seen.add(page.next_cursor);
        page = await api<TaskRunPage>(
          taskListPath(identity.teamId, {
            ...scope,
            kind,
            after: page.next_cursor,
          }),
          { signal },
        );
      } while (true);
      if (!current()) return 0;
      if (force)
        for (const id of catalog.runs.keys())
          if (!listed.has(id)) {
            catalog.runs.delete(id);
            catalog.revisions.delete(id);
          }
      catalog.initialized = true;
      let found = 0;
      for (const run of catalog.runs.values()) {
        if (
          !kinds.includes(run.kind) ||
          (!taskActive(run.status) &&
            (!run.counts.succeeded ||
              catalog.revisions.get(run.id) === revision(run)))
        )
          continue;
        let after: string | undefined;
        const cursors = new Set<string>();
        let settledRevision: string | undefined;
        let missingResult = false;
        do {
          const detail = await api<TaskRunDetail>(
            taskDetailPath(run.id, {
              status: "succeeded",
              projectId: scope.projectId,
              pageId: scope.pageId,
              after,
              limit: 500,
            }),
            { signal },
          );
          if (!current()) return 0;
          catalog.runs.set(run.id, detail.group);
          settledRevision = revision(detail.group);
          // An active run outside the latest list still needs one progress read, not repeated output pages.
          if (!after && catalog.revisions.get(run.id) === settledRevision)
            break;
          const ready = detail.items.filter(
            (item) =>
              kinds.includes(item.kind) &&
              item.status === "succeeded" &&
              item.available &&
              (!scope.projectId || item.project_id === scope.projectId) &&
              (!scope.pageId || item.page_id === scope.pageId),
          );
          const unread = ready.filter(item => {
            if (pageAutomationPending(client,item.kind,item.project_id,item.page_id)) { missingResult = true; return false; }
            return true;
          }).filter(
            (item) =>
              !useWorkspace.getState().receivedResults[
                taskReceiptKey(identity.actorId, identity.teamId, item.kind, item.task_id, item.queued_at)
              ],
          );
          for (let offset = 0; offset < unread.length; offset += 4) {
            const reads = await Promise.allSettled(
              unread.slice(offset, offset + 4).map(async (item) => {
                const task = await client.fetchQuery({
                  queryKey: taskResultKey(identity, item.kind, item.task_id, item.queued_at),
                  staleTime:
                    item.kind === "prefill" || item.kind === "analysis"
                      ? 0
                      : Infinity,
                  queryFn: async ({ signal: outputSignal }) => {
                    const outputPath = `/${item.kind === "terms" ? "term" : item.kind}-tasks/${item.task_id}`;
                    let task = await api<T>(outputPath, { signal: outputSignal });
                    // A success notification can beat the in-memory publication by a
                    // few milliseconds. Retry briefly; expired outputs stay unavailable.
                    if (item.kind === "prefill" || item.kind === "analysis") {
                      for (const delay of [100, 300]) {
                        if (task.result || !current() || outputSignal.aborted) break;
                        await new Promise(resolve => setTimeout(resolve, delay));
                        if (!current() || outputSignal.aborted)
                          throw new DOMException("任务范围已变化", "AbortError");
                        task = await api<T>(outputPath, { signal: outputSignal });
                      }
                    }
                    if (!current())
                      throw new DOMException("任务范围已变化", "AbortError");
                    validateResultReceipt(task, item);
                    return task;
                  },
                });
                if (!current()) return;
                // A cached receipt must satisfy the same identity check as a fresh read.
                validateResultReceipt(task, item);
                if (!task.result) {
                  // Both page automation kinds deliver their body in memory. A missing
                  // body is not final until the next metadata read stops advertising it.
                  if (item.kind === "prefill" || item.kind === "analysis")
                    missingResult = true;
                  return;
                }
                if (pageAutomationPending(client,item.kind,item.project_id,item.page_id)) { missingResult = true; return; }
                await receiver.current?.(task, item);
                found++;
              }),
            );
            const error = reads.find((read) => read.status === "rejected");
            if (error?.status === "rejected") throw error.reason;
          }
          after = detail.next_cursor;
          if (after && cursors.has(after))
            throw new Error("任务结果分页未继续，请重新载入。");
          if (after) cursors.add(after);
        } while (after);
        // Transient output may be published after the status transaction. A null
        // analysis or prefill response must remain eligible for the next metadata refresh.
        if (settledRevision && !missingResult)
          catalog.revisions.set(run.id, settledRevision);
      }
      return found;
    },
    staleTime: Infinity,
    refetchOnWindowFocus: "always",
  });
  const lastSummary = useRef(0);
  useEffect(() => {
    if (!summary.dataUpdatedAt || summary.dataUpdatedAt === lastSummary.current)
      return;
    const wasKnown = lastSummary.current !== 0;
    lastSummary.current = summary.dataUpdatedAt;
    if (wasKnown) void query.refetch({ cancelRefetch: false });
  }, [summary.dataUpdatedAt, query.refetch]);
  return { ...query, error: summary.error || query.error };
}
export function useServerAutomationTasks(
  projectId: string,
  accept?: (task: Task, item: TaskItem) => Promise<void>,
) {
  return useTaskResultRecovery<Task>({
    scope: { projectId },
    kinds: ["analysis", "prefill"],
    enabled: !!projectId,
    accept,
  });
}

// The initiating HTTP command owns its captured draft/overwrite policy until it settles.
export function pageAutomationPending(
  client: QueryClient,
  kind: string,
  projectId: string,
  pageId?: string,
) {
  const current = useWorkspace.getState();
  return client.getMutationCache()
    .findAll({ mutationKey: ["page-automation", kind] })
    .some(mutation => {
      if (mutation.state.status !== "pending") return false;
      const input = mutation.state.variables as Partial<CommandContext> & {
        projectId?: string;
        pageId?: string;
        deferRecovery?: boolean;
      } | undefined;
      return input && input.deferRecovery !== false &&
        input.actorId === current.user?.id &&
        input.teamId === current.activeTeamId &&
        input.identity === current.identityVersion &&
        input.projectId === projectId && input.pageId === pageId;
    });
}
