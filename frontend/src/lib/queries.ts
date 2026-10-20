import { QueryClient, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api, listAll } from "./api";
import { useWorkspace } from "./store";
import { receiveAutomationResult } from "./automation-drafts";
import { pageAutomationPending, taskQueryPrefix } from "./task-queries";
import type {
  Project,
  ProjectDetail,
  Page,
  Team,
  User,
  ProjectSet,
  RecentProject,
  Task,
} from "./types";

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15000,
      retry: (attempt, error) =>
        attempt < 1 &&
        !(
          error instanceof Error &&
          "status" in error &&
          [401, 403, 404].includes(Number(error.status))
        ),
      refetchOnWindowFocus: true,
    },
    mutations: { retry: false },
  },
});
// Project lists are fully loaded before sorting; keep API cursor order in the cache.
const newestProjectsFirst = (projects: Project[]) => [...projects].sort((a, b) =>
  (Date.parse(b.created_at) || 0) - (Date.parse(a.created_at) || 0) || b.id.localeCompare(a.id, "en", { numeric: true }),
);
export const useProjects = () => {
  const team=useWorkspace(s=>s.activeTeamId);
  return useQuery({queryKey:["projects",team],queryFn:({signal})=>team?listAll<Project>(`/projects?team_id=${team}`,signal):Promise.resolve([]),select:newestProjectsFirst});
};
// Account and team are both cache identity. No creation-time or all-project fallback.
export const useRecentProjects = () => {
  const team=useWorkspace(s=>s.activeTeamId),user=useWorkspace(s=>s.user?.id);
  return useQuery<RecentProject[]>({
    queryKey:["recent-projects",user,team],
    queryFn:({signal})=>api<RecentProject[]>(`/me/recent-projects?team_id=${encodeURIComponent(team)}`,{signal}),
    enabled:!!user&&!!team,
  });
};
export const useProjectSets = () => {const team=useWorkspace(s=>s.activeTeamId);return useQuery({ queryKey:["project-sets",team],queryFn:({signal})=>team?listAll<ProjectSet>(`/project-sets?team_id=${team}`,signal):Promise.resolve([]) });};
export const useProjectSet = (id:string) => useQuery({ queryKey:["project-set",id],queryFn:({signal})=>api<{project_set:ProjectSet;permissions:string[]}>(`/project-sets/${id}`,{signal}),enabled:!!id });
export const useTeams = () =>
  useQuery({
    queryKey: ["teams"],
    queryFn: ({ signal }) => listAll<Team>("/teams", signal),
  });
export const useMyTeam = () => {const team=useWorkspace(s=>s.activeTeamId);return useQuery({queryKey:["my-team",team],queryFn:({signal})=>api<Team|null>(`/me/team${team?`?team_id=${encodeURIComponent(team)}`:""}`,{signal})});};
export const useProject = (id: string) =>
  useQuery({
    queryKey: ["project", id],
    queryFn: ({ signal }) => api<ProjectDetail>(`/projects/${id}`, { signal }),
    enabled: !!id,
  });
export const useFiles = (id: string) =>
  useQuery({
    queryKey: ["pages", id],
    queryFn: ({ signal }) =>
      listAll<Page>(`/projects/${id}/pages`, signal),
    enabled: !!id,
  });
export const useMe = () =>
  useQuery({
    queryKey: ["me"],
    queryFn: ({ signal }) => api<User>("/me", { signal }),
    retry: false,
    staleTime: 60000,
  });
// Task metadata polls and terminal outputs keep their own cache and identity fence, so a
// collaboration event refreshes shared content without restarting those reads. This scopes
// query keys, not event kinds: prefill/analysis/export notifications still refresh content.
const collaborationIgnored = new Set([
  "me",
  "asset-url",
  "asset-ratio",
  taskQueryPrefix,
  "task-run-detail",
  "task-result-discovery",
  "task-output",
]);
export function useCollaboration(projectId: string) {
  const client = useQueryClient(),
    userId = useWorkspace((s) => s.user?.id),
    teamId = useWorkspace((s) => s.activeTeamId),
    identityVersion = useWorkspace((s) => s.identityVersion);
  const [connected, setConnected] = useState(false);
  useEffect(() => {
    if (!projectId || !userId) return;
    let socket: WebSocket | undefined,
      timer: ReturnType<typeof setTimeout> | undefined,
      refreshTimer: ReturnType<typeof setTimeout> | undefined,
      refreshing = false,
      refreshRequested = false,
      stopped = false,
      delay = 1000;
    const refresh = () => {
      refreshRequested = true;
      if (stopped || refreshing || refreshTimer) return;
      // One page submission can publish several changes. Finish the current refresh before
      // reading again, so a batch never repeatedly cancels requests already in flight.
      refreshTimer = setTimeout(() => {
        refreshTimer = undefined;
        refreshRequested = false;
        refreshing = true;
        const saves = client.getMutationCache().findAll({ mutationKey: ["save-project-pages"], status: "pending" });
        const projectSaving = saves.some(save => save.options.mutationKey?.[1] === projectId);
        const deferred = (key: readonly unknown[]) => key[0] === "recent-projects" ? saves.length > 0 :
          projectSaving && ["pages", "progress", "project-statistics"].includes(String(key[0])) && key[1] === projectId;
        const observed = (key: readonly unknown[]) => !collaborationIgnored.has(String(key[0]));
        // Preserve collaborative invalidations while a bulk save is running, but let its
        // final refresh read shared lists once. Other page changes still refresh normally.
        const reads = [client.invalidateQueries({ predicate: q => observed(q.queryKey) && !deferred(q.queryKey) }, { cancelRefetch: false })];
        if (saves.length) reads.push(client.invalidateQueries({ predicate: q => observed(q.queryKey) && deferred(q.queryKey), refetchType: "none" }));
        void Promise.all(reads).finally(() => {
          refreshing = false;
          if (!stopped && refreshRequested) refresh();
        });
      }, 80);
    };
    const connect = () => {
      const currentSocket = new WebSocket(
        `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws?project_id=${encodeURIComponent(projectId)}`,
      );
      socket = currentSocket;
      const current = () => !stopped && socket === currentSocket;
      currentSocket.onopen = () => {
        if (!current()) return;
        delay = 1000;
        setConnected(true);
        refresh();
      };
      currentSocket.onmessage = (event) => {
        if (!current()) return;
        let message: { kind?: string; project_id?: string; object_id?: string; task?: Task };
        try {
          message = JSON.parse(event.data);
        } catch {
          refresh();
          return;
        }
        const kind =
          message?.kind === "prefill_result"
            ? "prefill"
            : message?.kind === "analysis_result"
              ? "analysis"
              : null;
        if (!kind) {
          refresh();
          return;
        }
        const task = message!.task;
        if (
          message!.project_id !== projectId ||
          !task || task.project_id !== projectId ||
          !task.id || task.id !== message!.object_id ||
          task.status !== "succeeded" || !Array.isArray(task.result?.items)
        ) return;
        // The websocket carries the output itself. History reads only recover a
        // missed delivery while the server's short-lived memory copy still exists.
        if (!useWorkspace.getState().draftHydrationReady) return;
        // The initiating request owns its frozen draft baseline and overwrite choice.
        if (pageAutomationPending(client, kind, projectId, task.page_id)) return;
        void receiveAutomationResult(client, kind, task, {
          userId,
          teamId,
          projectId,
          identityVersion,
        }).catch(() => { if (current()) refresh(); });
      };
      currentSocket.onerror = () => { if (current()) currentSocket.close(); };
      currentSocket.onclose = (event) => {
        if (!current()) return;
        setConnected(false);
        if (!stopped) {
          if (event.code === 1008) {
            void client.invalidateQueries({ queryKey: ["me"] });
            void client.invalidateQueries({ queryKey: ["project", projectId] });
            return;
          }
          timer = setTimeout(connect, delay);
          delay = Math.min(delay * 2, 30000);
        }
      };
    };
    connect();
    return () => {
      stopped = true;
      clearTimeout(timer);
      clearTimeout(refreshTimer);
      socket?.close();
      setConnected(false);
    };
  }, [client, projectId, userId, teamId, identityVersion]);
  return connected;
}
