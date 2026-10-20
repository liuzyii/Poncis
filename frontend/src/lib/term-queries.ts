import { useQuery, type QueryClient } from "@tanstack/react-query";
import { api } from "./api";
import type { TermBase } from "./types";

/** Each project set owns one shared term base. */
export function useTermBase(projectSetId: string) {
  return useQuery({
    queryKey: ["term-base", projectSetId],
    queryFn: ({ signal }) => api<TermBase>(`/project-sets/${projectSetId}/term-base`, { signal }),
    enabled: !!projectSetId,
  });
}

export function refreshTermQueries(client: QueryClient, baseId: string) {
  return Promise.all([
    client.invalidateQueries({ queryKey: ["terms", baseId] }),
    client.invalidateQueries({ queryKey: ["term-history"] }),
    // Project contexts share this table, but their keys contain only project/target IDs.
    client.invalidateQueries({ queryKey: ["project-terms"] }),
  ]);
}
