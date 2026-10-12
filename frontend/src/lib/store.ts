import { create } from "zustand";
import type { Source, TrackedTask, User, Task, ModelResult, ProposedTerm, TermExtractionResult, Term } from "./types";

export interface Draft {
  content: string;
  baseVersion: number;
  sourceChanges?: Partial<Pick<Source, "position_type" | "requirement" | "order_key" | "line_break_after" | "x" | "y">>;
  /** Raw manual order input; keep empty/invalid edits in the draft, never in API JSON. */
  sourceOrderInput?: string;
}
function restoreTasks(userId: string): TrackedTask[] {
  try {
    const raw: unknown = JSON.parse(
      sessionStorage.getItem(`poncis.tasks.${userId}`) || "[]",
    );
    return Array.isArray(raw)
      ? raw
          .filter(
            (t) =>
              t &&
              typeof t.id === "string" &&
              typeof t.projectId === "string" &&
              typeof t.title === "string" &&
              ["export", "prefill", "analysis", "tool"].includes(t.kind),
          )
          // Preserve tasks remembered before page analysis became an explicit workflow.
          .map((t) => ({ ...t, kind: t.kind === "tool" ? "analysis" : t.kind }))
      : [];
  } catch {
    return [];
  }
}
export interface AutomationDraft { kind: "analysis"|"prefill"; task: Task; result: ModelResult }
export interface TermDraft { key: string; projectId: string; fileId: string; versionId: string; userId: string; teamId: string; baseId: string; proposals: ProposedTerm[]; savedTerms?: Term[]; receipt: TermExtractionResult }
interface WorkspaceState {
  user: User | null;
  identityVersion: number;
  activeTeamId: string;
  setActiveTeam: (id:string)=>void;
  selectedSource: string | null;
  zoom: number;
  drafts: Record<string, Draft>;
  tasks: TrackedTask[];
  automationDrafts: Record<string,AutomationDraft>;
  termDrafts: Record<string,TermDraft>;
  setAutomationDraft: (key:string,draft:AutomationDraft|null)=>void;
  setTermDraft: (key:string,draft:TermDraft|null)=>void;
  setUser: (user: User | null) => void;
  selectSource: (id: string | null) => void;
  setZoom: (zoom: number) => void;
  setDraft: (key: string, draft: Draft) => void;
  clearDraft: (key: string, savedContent?: string) => void;
  addTasks: (tasks: TrackedTask[]) => void;
  reset: () => void;
}
export const useWorkspace = create<WorkspaceState>((set) => ({
  user: null,
  identityVersion: 0,
  activeTeamId: "",
  // Remembering the choice is per account, so a refresh, a new sign-in or another tab returns to it.
  setActiveTeam: (activeTeamId) =>
    set((s) => {
      if (s.user) {
        try {
          if (activeTeamId)
            localStorage.setItem(`poncis.team.${s.user.id}`, activeTeamId);
          else localStorage.removeItem(`poncis.team.${s.user.id}`);
        } catch {
          // Storage unavailable: the in-memory choice still applies for this page.
        }
      }
      return { activeTeamId, selectedSource: null };
    }),
  selectedSource: null,
  zoom: 100,
  drafts: {},
  tasks: [],
  automationDrafts: {}, termDrafts: {},
  setAutomationDraft: (key,draft)=>set(s=>{const automationDrafts={...s.automationDrafts};if(draft)automationDrafts[key]=draft;else delete automationDrafts[key];return {automationDrafts};}),
  setTermDraft: (key,draft)=>set(s=>{const termDrafts={...s.termDrafts};if(draft)termDrafts[key]=draft;else delete termDrafts[key];return {termDrafts};}),
  setUser: (user) =>
    set((s) => {
      if (!user) return { user, identityVersion: s.identityVersion + 1, tasks: [], automationDrafts: {}, termDrafts: {}, activeTeamId: "", drafts: {}, selectedSource: null, zoom: 100 };
      if (s.user?.id === user.id) return { user };
      // A different account starts from its own remembered team, never the previous account's.
      let remembered = "";
      try {
        remembered = localStorage.getItem(`poncis.team.${user.id}`) || "";
      } catch {
        remembered = "";
      }
      return {
        user,
        identityVersion: s.identityVersion + 1,
        tasks: restoreTasks(user.id),
        automationDrafts: {}, termDrafts: {},
        activeTeamId: remembered,
        drafts: {},
        selectedSource: null,
        zoom: 100,
      };
    }),
  selectSource: (selectedSource) => set({ selectedSource }),
  setZoom: (zoom) => set({ zoom: Math.min(200, Math.max(100, Math.round(zoom / 20) * 20)) }),
  setDraft: (key, draft) =>
    set((s) => ({ drafts: { ...s.drafts, [key]: draft } })),
  // A response for an earlier save must not erase text typed while that save was in flight.
  clearDraft: (key, savedContent) =>
    set((s) => {
      if (savedContent !== undefined && s.drafts[key]?.content !== savedContent)
        return s;
      const drafts = { ...s.drafts };
      delete drafts[key];
      return { drafts };
    }),
  addTasks: (tasks) =>
    set((s) => {
      // A bulk admission is already in page order. Keep every receipt, not just its first
      // fifty pages, and remember that order for bounded sequential status polling.
      const incomingIds = new Set<string>();
      const unique = tasks.filter(task => {
        if (incomingIds.has(task.id)) return false;
        incomingIds.add(task.id);
        return true;
      });
      const groups = new Map<string, TrackedTask[]>();
      const order = new Map<TrackedTask, number>();
      for (const task of unique) {
        if (task.kind === "export") continue;
        const key = [task.kind, task.projectId, task.targetId || ""].join(":");
        const group = groups.get(key) || [];
        order.set(task, group.length);
        group.push(task);
        groups.set(key, group);
      }
      const incoming = unique.map(task => {
        const group = groups.get([task.kind, task.projectId, task.targetId || ""].join(":"));
        return group && group.length > 1
          ? { ...task, batchId: task.batchId || group[0].id, batchOrder: task.batchOrder ?? order.get(task) }
          : task;
      });
      const existingIds = new Set(s.tasks.map(task => task.id));
      const tracked = [...incoming.filter(task => !existingIds.has(task.id)), ...s.tasks];
      if (s.user) {
        try {
          sessionStorage.setItem(`poncis.tasks.${s.user.id}`, JSON.stringify(tracked));
        } catch {
          // A full/disabled browser store must not discard an accepted batch from memory.
        }
      }
      return { tasks: tracked };
    }),
  reset: () =>
    set((s) => ({
      user: null,
      identityVersion: s.identityVersion + 1,
      activeTeamId:"",
      drafts: {},
      tasks: [],
      automationDrafts: {}, termDrafts: {},
      selectedSource: null,
      zoom: 100,
    })),
}));
export const draftKey = (sourceId: string, targetId: string, userId: string) =>
  `${sourceId}:${targetId}:${userId}`;
export const sourceDraftKey = (sourceId: string, userId: string) =>
  `original:${sourceId}:${userId}`;

/** A confirmed page clear discards its own originals/translations and inference candidates. */
export function clearPageDrafts(actorId: string, teamId: string, projectId: string, fileId: string, versionId: string, sourceIds: string[]) {
  useWorkspace.setState(state => {
    const scope = [actorId, teamId, projectId, fileId, versionId].join(":") + ":";
    const removed = new Set(sourceIds), candidateIds = new Set<string>();
    const automationDrafts = Object.fromEntries(Object.entries(state.automationDrafts).filter(([key, draft]) => {
      if (!key.startsWith(scope)) return true;
      for (const item of draft.result.items) candidateIds.add(item.source_id || `automation:${draft.task.id}:${item.item_key}`);
      return false;
    }));
    const allIds = [...removed, ...candidateIds];
    const drafts = Object.fromEntries(Object.entries(state.drafts).filter(([key]) => !allIds.some(id =>
      key === sourceDraftKey(id, actorId) || (key.startsWith(`${id}:`) && key.endsWith(`:${actorId}`)))));
    return { drafts, automationDrafts, selectedSource: state.selectedSource && (removed.has(state.selectedSource) || candidateIds.has(state.selectedSource))
      ? null : state.selectedSource };
  });
}
