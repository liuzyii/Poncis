import { useSyncExternalStore } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useWorkspace } from "./store";
import type { ExportDetail, ExportListItem } from "./types";

type ExportState = Pick<ExportListItem, "id" | "project_id" | "status" | "format">;

function pendingFormats(client: QueryClient, userId: string, teamId: string, projectId: string): string {
  const latest = new Map<string, { task: ExportState; updatedAt: number; detail: boolean }>();
  const remember = (task: ExportState, updatedAt: number, detail: boolean) => {
    if (task.project_id !== projectId || !task.format) return;
    const previous = latest.get(task.id);
    if (!previous || updatedAt > previous.updatedAt || (updatedAt === previous.updatedAt && detail))
      latest.set(task.id, { task, updatedAt, detail });
  };
  for (const query of client.getQueryCache().getAll()) {
    const key = query.queryKey, data = query.state.data;
    if (key[0] === "exports" && key[1] === userId && key[2] === teamId && key[3] === projectId) {
      const items = (data as { items?: ExportListItem[] } | undefined)?.items;
      if (items) for (const task of items) remember(task, query.state.dataUpdatedAt, false);
    } else if (key[0] === "task" && key[1] === "export") {
      const task = (data as ExportDetail | undefined)?.task;
      if (task?.format) remember(task as ExportState, query.state.dataUpdatedAt, true);
    }
  }
  return [...new Set([...latest.values()].filter(({ task }) => ["queued", "running"].includes(task.status))
    .map(({ task }) => task.format))].sort().join(",");
}

/** Existing list/detail polling updates this guard; the server owns concurrent admission. */
export function useRunningExportFormat(projectId: string, format: string) {
  const client = useQueryClient(), cache = client.getQueryCache(),
    userId = useWorkspace(state => state.user?.id || ""), teamId = useWorkspace(state => state.activeTeamId);
  const formats = useSyncExternalStore(callback => cache.subscribe(callback),
    () => pendingFormats(client, userId, teamId, projectId));
  return formats.split(",").includes(format);
}
