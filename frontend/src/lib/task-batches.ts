import { useQueries, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api, ApiError } from "./api";
import { useWorkspace } from "./store";
import type { Task, TrackedTask } from "./types";

type AutomationKind = "analysis" | "prefill";
interface RunningScope { kind: AutomationKind; projectId: string; targetId?: string; fileId?: string }
interface BatchProgress { cursor: number; done: boolean; scanMore: boolean }
const terminal = (task: Task) => ["succeeded", "awaiting_save", "failed", "cancelled"].includes(task.status);
const path = (kind: AutomationKind, id: string) => `/${kind === "analysis" ? "analysis" : "prefill"}-tasks/${id}`;
const taskKey = (task: TrackedTask) => ["task", task.kind, task.id];
const batchPrefix = (task: TrackedTask) => ["task-batch", task.kind, task.batchId];

// Every batch has one status frontier. At most eight sequential reads advance it per pass;
// completed/cancelled/failed pages never become thousands of independent polling observers.
export function useAutomationRunning({ kind, projectId, targetId, fileId }: RunningScope) {
  const client = useQueryClient();
  const userId = useWorkspace(state => state.user?.id || ""), teamId = useWorkspace(state => state.activeTeamId);
  const tracked = useWorkspace(state => state.tasks).filter(task => task.kind === kind && task.projectId === projectId &&
    (!targetId || !task.targetId || task.targetId === targetId));
  const groups = new Map<string, TrackedTask[]>(), singles: TrackedTask[] = [];
  for (const task of tracked) {
    if (task.batchId) {
      const group = groups.get(task.batchId) || [];
      group.push(task);
      groups.set(task.batchId, group);
    } else if (!fileId || !task.fileId || task.fileId === fileId) singles.push(task);
  }
  const batches = [...groups.values()].map(tasks => tasks.sort((a, b) => (a.batchOrder ?? 0) - (b.batchOrder ?? 0)));
  const batchQueries = useQueries({ queries: batches.map(tasks => {
    const key = [...batchPrefix(tasks[0]), userId, teamId];
    return {
      queryKey: key,
      queryFn: async ({ signal }: { signal: AbortSignal }): Promise<BatchProgress> => {
        let cursor = client.getQueryData<BatchProgress>(key)?.cursor || 0, reads = 0, completed = false;
        const assertScope = () => {
          const workspace = useWorkspace.getState();
          if (signal.aborted || workspace.user?.id !== userId || workspace.activeTeamId !== teamId)
            throw new DOMException("任务上下文已变更", "AbortError");
        };
        const progress = (done: boolean, scanMore: boolean): BatchProgress => {
          if (completed) void client.invalidateQueries({ predicate: query =>
            ["file", "files", "translations", "progress", "project-statistics"].includes(String(query.queryKey[0])),
          });
          return { cursor, done, scanMore };
        };
        while (cursor < tasks.length) {
          assertScope();
          const task = tasks[cursor], cached = client.getQueryData<Task>(taskKey(task));
          if (cached && terminal(cached)) { cursor++; continue; }
          if (reads === 8) return progress(false, true);
          reads++;
          let value: Task;
          try {
            value = await client.fetchQuery({
              queryKey: taskKey(task),
              queryFn: async ({ signal: taskSignal }) => {
                const result = await api<Task>(path(kind, task.id), { signal: taskSignal });
                assertScope();
                return result;
              },
              staleTime: 1000,
            });
          }
          catch (error) {
            assertScope();
            if (error instanceof ApiError && error.status === 404) { cursor++; continue; }
            // A shared row read may have belonged to the team just left. Its cancellation
            // is not a new team's request failure; keep the frontier and read again.
            if (error instanceof DOMException && error.name === "AbortError") return progress(false, false);
            throw error;
          }
          assertScope();
          if (!terminal(value)) return progress(false, false);
          completed = completed || value.status === "succeeded";
          cursor++;
        }
        return progress(true, false);
      },
      enabled: (query: { state: { data?: BatchProgress } }) => !!userId && !query.state.data?.done,
      refetchInterval: (query: { state: { data?: BatchProgress } }) => query.state.data?.done ? false : query.state.data?.scanMore ? 250 : 1000,
      staleTime: 1000,
    };
  }) });
  const matchesPage = (task: Task) => (!fileId || !task.file_id || task.file_id === fileId) && (!targetId || !task.target_id || task.target_id === targetId);
  const singleQueries = useQueries({ queries: singles.map(task => ({
    queryKey: taskKey(task),
    queryFn: ({ signal }: { signal: AbortSignal }) => api<Task>(path(kind, task.id), { signal }),
    enabled: (query: { state: { data?: Task; error?: unknown } }) => !!userId &&
      !(query.state.error instanceof ApiError && query.state.error.status === 404) &&
      (!query.state.data || (matchesPage(query.state.data) && !terminal(query.state.data))),
    refetchInterval: (query: { state: { data?: Task; error?: unknown } }) =>
      query.state.error instanceof ApiError && query.state.error.status === 404 ? false :
      !query.state.data || (matchesPage(query.state.data) && !terminal(query.state.data)) ? 1000 : false,
    staleTime: 1000,
  })) });
  const running = batchQueries.some(query => !query.data?.done) || singleQueries.some(query =>
    !(query.error instanceof ApiError && query.error.status === 404) && (!query.data || (matchesPage(query.data) && !terminal(query.data))));
  const errors = [...batchQueries, ...singleQueries].filter(query => query.error && !(query.error instanceof ApiError && query.error.status === 404));
  return { running, error: errors[0]?.error, retry: () => { for (const query of errors) void query.refetch(); } };
}

// An explicit page retry can reopen an earlier receipt. Cancel an old frontier read first so
// its late response cannot move the cursor past the newly queued page.
export async function reopenTaskBatch(client: QueryClient, task: TrackedTask) {
  if (!task.batchId) return;
  const queryKey = batchPrefix(task);
  await client.cancelQueries({ queryKey });
  client.setQueriesData<BatchProgress>({ queryKey }, value => value ? {
    cursor: Math.min(value.cursor, task.batchOrder ?? 0), done: false, scanMore: false,
  } : value);
  await client.invalidateQueries({ queryKey });
}
