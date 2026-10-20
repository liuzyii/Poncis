import { useQuery } from "@tanstack/react-query";
import { listPage } from "./api";
import { useWorkspace } from "./store";
import type { ExportListItem } from "./types";

/** The current server list owns export slots; deleted or historical output caches cannot block them. */
export function useRunningExportFormat(
  projectId: string,
  format: string,
  enabled = true,
) {
  const actorId = useWorkspace((state) => state.user?.id || ""),
    teamId = useWorkspace((state) => state.activeTeamId);
  const query = useQuery({
    queryKey: ["exports", actorId, teamId, projectId, null],
    queryFn: ({ signal }) =>
      listPage<ExportListItem>(
        `/projects/${encodeURIComponent(projectId)}/exports?limit=50`,
        signal,
      ),
    enabled: enabled && !!actorId && !!teamId && !!projectId,
    staleTime: 1000,
    refetchInterval: (query) =>
      query.state.data?.items.some(
        (item) => item.status === "queued" || item.status === "running",
      )
        ? 2000
        : false,
  });
  return !!query.data?.items.some(
    (item) =>
      item.format === format &&
      (item.status === "queued" || item.status === "running"),
  );
}
