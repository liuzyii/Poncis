import { create } from "zustand";
import type { Source, TrackedTask, User, Task, ModelResult, ProposedTerm, TermExtractionResult, Term, TermConflict } from "./types";
import { readBrowserDrafts, writeBrowserDrafts, type BrowserDraftData } from "./draft-persistence";

export interface Draft {
  content: string;
  baseVersion: number;
  sourceChanges?: Partial<Pick<Source, "position_type" | "requirement" | "order_key" | "x" | "y">>;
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
export interface AutomationDraft { kind: "analysis"|"prefill"; task: Task; result: ModelResult;
  applied?: { task: Task; result: ModelResult; baseline: ModelResult; originalKeys: string[]; markerKeys: string[] } }
export interface TermProposal extends ProposedTerm { candidateId?: string; savedTerm?: Term; conflict?: TermConflict }
export interface TermDraft { key: string; projectId: string; fileId: string; versionId: string; userId: string; teamId: string; baseId: string; proposals: TermProposal[]; savedTerms?: Term[]; receipt: TermExtractionResult }
export interface PageDraftScope { userId: string; teamId: string; projectId: string; fileId: string; versionId: string; targetId: string; sourceIds: string[] }
export interface FormDraft { value: Record<string, unknown>; baseline: Record<string, unknown>; revision: number }
export interface WorkspaceState {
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
  formDrafts: Record<string, FormDraft>;
  pageScopes: Record<string, PageDraftScope>;
  draftHydrationReady: boolean;
  draftPersistenceStatus: "idle" | "saving" | "saved" | "error";
  draftPersistenceError: string | null;
  registerPage: (scope: PageDraftScope) => void;
  setFormDraft: (key: string, draft: FormDraft | null) => void;
  clearUserDrafts: () => Promise<void>;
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
  automationDrafts: {}, termDrafts: {}, formDrafts: {}, pageScopes: {},
  draftHydrationReady: true, draftPersistenceStatus: "idle", draftPersistenceError: null,
  registerPage: scope => set(state => {
    if (state.user?.id !== scope.userId || !scope.fileId || !scope.versionId) return state;
    const siblings = Object.values(state.pageScopes).filter(value => samePage(value, scope));
    const targetId = scope.targetId || siblings.find(value => value.targetId)?.targetId || "";
    const actual = { ...scope, targetId }, key = pageScopeKey(actual), previous = state.pageScopes[key];
    const emptyTarget = siblings.find(value => !value.targetId);
    const sourceIds = [...new Set([...(previous?.sourceIds || []), ...(emptyTarget?.sourceIds || []), ...scope.sourceIds])];
    if (previous && sourceIds.length === previous.sourceIds.length && (!emptyTarget || !targetId)) return state;
    const pageScopes = { ...state.pageScopes, [key]: { ...actual, sourceIds } };
    if (targetId && emptyTarget) delete pageScopes[pageScopeKey(emptyTarget)];
    return { pageScopes };
  }),
  setFormDraft: (key, draft) => set(state => {
    touchDuringHydration("formDrafts", key);
    const formDrafts = { ...state.formDrafts };
    if (draft) formDrafts[key] = draft; else delete formDrafts[key];
    return { formDrafts };
  }),
  clearUserDrafts: async () => {
    const state = useWorkspace.getState(), actor = state.user?.id, identity = state.identityVersion;
    if (!actor) return;
    await flushDraftPersistence();
    const current = useWorkspace.getState();
    if (current.user?.id !== actor || current.identityVersion !== identity) return;
    useWorkspace.setState({ drafts: {}, automationDrafts: {}, termDrafts: {}, formDrafts: {}, pageScopes: {} });
    await flushDraftPersistence();
    // Task IDs are navigation history, not editable drafts.
    if (useWorkspace.getState().user?.id === actor && useWorkspace.getState().identityVersion === identity) await retryDraftPersistence();
  },
  setAutomationDraft: (key,draft)=>set(s=>{touchDuringHydration("automationDrafts",key);const automationDrafts={...s.automationDrafts};if(draft)automationDrafts[key]=draft;else delete automationDrafts[key];return {automationDrafts};}),
  setTermDraft: (key,draft)=>set(s=>{touchDuringHydration("termDrafts",key);const termDrafts={...s.termDrafts};if(draft)termDrafts[key]=draft;else delete termDrafts[key];return {termDrafts};}),
  setUser: (user) =>
    set((s) => {
      if (!user) return { user, identityVersion: s.identityVersion + 1, tasks: [], automationDrafts: {}, termDrafts: {}, formDrafts: {}, pageScopes: {}, activeTeamId: "", drafts: {}, selectedSource: null, zoom: 100, draftHydrationReady: true, draftPersistenceStatus: "idle", draftPersistenceError: null };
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
        automationDrafts: {}, termDrafts: {}, formDrafts: {}, pageScopes: {},
        draftHydrationReady: false, draftPersistenceStatus: "idle", draftPersistenceError: null,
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
      touchDuringHydration("drafts", key);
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
      automationDrafts: {}, termDrafts: {}, formDrafts: {}, pageScopes: {},
      draftHydrationReady: true, draftPersistenceStatus: "idle", draftPersistenceError: null,
      selectedSource: null,
      zoom: 100,
    })),
}));
export const draftKey = (sourceId: string, targetId: string, userId: string) =>
  `${sourceId}:${targetId}:${userId}`;
export const sourceDraftKey = (sourceId: string, userId: string) =>
  `original:${sourceId}:${userId}`;

export const pageScopeKey = (scope: PageDraftScope) =>
  JSON.stringify([scope.userId, scope.teamId, scope.projectId, scope.fileId, scope.versionId, scope.targetId]);
function samePage(left: PageDraftScope, right: PageDraftScope) {
  return left.userId === right.userId && left.teamId === right.teamId && left.projectId === right.projectId &&
    left.fileId === right.fileId && left.versionId === right.versionId;
}

/** Page membership is local draft metadata, independent of fetched server query data. */
export function pendingPages(state: WorkspaceState, userId: string, teamId: string, projectId: string): PageDraftScope[] {
  const registered = Object.values(state.pageScopes).filter(scope => scope.userId === userId && scope.teamId === teamId && scope.projectId === projectId && scope.fileId && scope.versionId);
  const scopes = registered.filter(scope => scope.targetId || !registered.some(value => samePage(scope, value) && value.targetId)).map(scope => ({ ...scope,
    sourceIds: [...new Set([...scope.sourceIds, ...registered.filter(value => samePage(scope, value) && !value.targetId).flatMap(value => value.sourceIds)])] }));
  // Results can arrive while their page is closed. They still belong to that page.
  for (const [key, generated] of Object.entries(state.automationDrafts)) {
    const task = generated.task;
    if (!key.startsWith([userId, teamId, projectId].join(":") + ":") || !task.file_id || !task.file_version_id) continue;
    if (!scopes.some(scope => scope.fileId === task.file_id && scope.versionId === task.file_version_id))
      scopes.push({ userId, teamId, projectId, fileId: task.file_id, versionId: task.file_version_id,
        targetId: task.target_id || "", sourceIds: generated.result.items.map(item => item.source_id || `automation:${task.id}:${item.item_key}`) });
  }
  for (const generated of Object.values(state.termDrafts)) {
    if (generated.userId !== userId || generated.teamId !== teamId || generated.projectId !== projectId || !generated.fileId || !generated.versionId) continue;
    if (!scopes.some(scope => scope.fileId === generated.fileId && scope.versionId === generated.versionId))
      scopes.push({ userId, teamId, projectId, fileId: generated.fileId, versionId: generated.versionId, targetId: "", sourceIds: [] });
  }
  return scopes.filter(scope => scope.sourceIds.some(id => !!state.drafts[sourceDraftKey(id, userId)] ||
    !!state.drafts[draftKey(id, scope.targetId, userId)]) ||
    Object.entries(state.automationDrafts).some(([key]) => key.startsWith([userId, teamId, projectId, scope.fileId, scope.versionId].join(":") + ":")) ||
    Object.values(state.termDrafts).some(draft => draft.userId === userId && draft.teamId === teamId && draft.projectId === projectId &&
      draft.fileId === scope.fileId && draft.versionId === scope.versionId));
}

let workspaceLease: { storedId: string; id: Promise<string>; release: () => void } | undefined;
/** A duplicated tab may inherit sessionStorage. A lifetime Web Lock makes that copy independent. */
function browserWorkspaceId(): Promise<string> {
  try {
    let storedId = sessionStorage.getItem("poncis.draft-workspace");
    if (!storedId) { storedId = crypto.randomUUID(); sessionStorage.setItem("poncis.draft-workspace", storedId); }
    if (workspaceLease?.storedId === storedId) return workspaceLease.id;
    workspaceLease?.release();
    const candidate = storedId;
    if (!navigator.locks) return Promise.resolve(candidate);
    let release = () => {};
    const id = new Promise<string>((resolve, reject) => {
      const claim = (workspaceId: string) => {
        navigator.locks.request(`poncis-drafts:${workspaceId}`, { ifAvailable: true }, lock => {
          if (!lock) {
            const independent = crypto.randomUUID();
            try { sessionStorage.setItem("poncis.draft-workspace", independent); }
            catch (error) { reject(error); return; }
            if (workspaceLease) workspaceLease.storedId = independent;
            claim(independent);
            return;
          }
          resolve(workspaceId);
          return new Promise<void>(done => { release = done; });
        }).catch(reject);
      };
      claim(candidate);
    });
    // A later queued write still observes rejection; do not emit an unhandled rejection while it waits.
    void id.catch(() => {});
    workspaceLease = { storedId: candidate, id, release: () => release() };
    return id;
  } catch (error) { const failure = Promise.reject<string>(error); void failure.catch(() => {}); return failure; }
}
function browserData(state: WorkspaceState): BrowserDraftData {
  return { drafts: state.drafts, automationDrafts: state.automationDrafts, termDrafts: state.termDrafts,
    formDrafts: state.formDrafts, pageScopes: state.pageScopes, tasks: state.tasks };
}
type DraftCategory = Exclude<keyof BrowserDraftData, "tasks">;
const categories: DraftCategory[] = ["drafts", "automationDrafts", "termDrafts", "formDrafts", "pageScopes"];
let persistenceQueue: Promise<void> = Promise.resolve(), scheduled = 0;
let hydration: { actor: string; identity: number; touched: Record<DraftCategory, Set<string>>; failed: boolean } | null = null;
const writeFailures = new Set<string>();
function touchDuringHydration(category: DraftCategory, key: string) {
  const state = useWorkspace.getState();
  if (hydration && hydration.actor === state.user?.id && hydration.identity === state.identityVersion) hydration.touched[category].add(key);
}
function persistenceFailure(actor: string, identity: number, action: "恢复" | "存储") {
  const state = useWorkspace.getState();
  if (state.user?.id !== actor || state.identityVersion !== identity) return;
  useWorkspace.setState({ draftHydrationReady: true, draftPersistenceStatus: "error",
    draftPersistenceError: `浏览器草稿${action}失败。当前修改仍在本页，但刷新或关闭后可能无法恢复；请保存修改到服务器，或重试浏览器存储。` });
}
function queueWrite(actor: string, identity: number, before: BrowserDraftData, after: BrowserDraftData, force = false) {
  const workspace = browserWorkspaceId();
  const ticket = ++scheduled;
  const state = useWorkspace.getState();
  if (state.user?.id === actor && state.identityVersion === identity)
    useWorkspace.setState({ draftPersistenceStatus: "saving" });
  persistenceQueue = persistenceQueue.then(async () => {
    try {
      await writeBrowserDrafts(actor, await workspace, before, after, force);
      const current = useWorkspace.getState();
      if (ticket === scheduled && current.user?.id === actor && current.identityVersion === identity) {
        const failed = writeFailures.has(actor) || !!(hydration?.failed && hydration.actor === actor && hydration.identity === identity);
        useWorkspace.setState({ draftPersistenceStatus: failed ? "error" : "saved", ...(failed ? {} : { draftPersistenceError: null }) });
      }
    } catch { writeFailures.add(actor); persistenceFailure(actor, identity, "存储"); }
  });
}
function hydrateWorkspace(actor: string, identity: number, touched?: Record<DraftCategory, Set<string>>) {
  const context = { actor, identity, failed: false, touched: touched || Object.fromEntries(categories.map(category => [category, new Set<string>()])) as Record<DraftCategory, Set<string>> };
  hydration = context;
  const workspace = browserWorkspaceId();
  persistenceQueue = persistenceQueue.then(async () => {
    try {
      const saved = await readBrowserDrafts(actor, await workspace), current = useWorkspace.getState();
      if (current.user?.id !== actor || current.identityVersion !== identity) return;
      const loaded = { ...saved };
      for (const category of categories) {
        const merged: Record<string, unknown> = { ...saved[category] };
        for (const key of context.touched[category]) {
          if (current[category][key] === undefined) delete merged[key]; else merged[key] = current[category][key];
        }
        // The category has been selected above; its records retain their original type.
        Object.assign(loaded, { [category]: merged });
      }
      const known = new Set(current.tasks.map(task => task.id));
      loaded.tasks = [...current.tasks, ...saved.tasks.filter(task => !known.has(task.id))];
      hydration = null;
      writeFailures.delete(actor);
      useWorkspace.setState({ ...loaded, draftHydrationReady: true });
      // Materialize a new tab's copy before accepting later writes. Empty manifests prevent resurrection.
      queueWrite(actor, identity, saved, loaded, true);
    } catch {
      if (hydration === context) context.failed = true;
      persistenceFailure(actor, identity, "恢复");
    }
  });
}

useWorkspace.subscribe((state, before) => {
  if (state.user?.id !== before.user?.id || state.identityVersion !== before.identityVersion) {
    if (state.user) hydrateWorkspace(state.user.id, state.identityVersion);
    return;
  }
  if (!state.user) return;
  const changed = categories.some(category => state[category] !== before[category]) || state.tasks !== before.tasks;
  if (!changed) return;
  if (hydration?.actor === state.user.id && hydration.identity === state.identityVersion) {
    for (const category of categories) for (const key of new Set([...Object.keys(before[category]), ...Object.keys(state[category])]))
      if (before[category][key] !== state[category][key]) hydration.touched[category].add(key);
  }
  queueWrite(state.user.id, state.identityVersion, browserData(before), browserData(state));
});

/** Await local durability only; never sends a request to the server. */
export async function flushDraftPersistence(): Promise<void> {
  let observed: Promise<void>;
  do { observed = persistenceQueue; await observed; } while (observed !== persistenceQueue);
}
export async function retryDraftPersistence(): Promise<void> {
  const state = useWorkspace.getState();
  if (!state.user) return;
  if (!state.draftHydrationReady) { await flushDraftPersistence(); return; }
  if (hydration?.failed && hydration.actor === state.user.id && hydration.identity === state.identityVersion) {
    useWorkspace.setState({ draftHydrationReady: false });
    hydrateWorkspace(state.user.id, state.identityVersion, hydration.touched);
    await flushDraftPersistence();
    return;
  }
  const actor = state.user.id, identity = state.identityVersion, ticket = ++scheduled, after = browserData(state);
  const workspace = browserWorkspaceId();
  useWorkspace.setState({ draftPersistenceStatus: "saving" });
  persistenceQueue = persistenceQueue.then(async () => {
    try {
      const workspaceId = await workspace, before = await readBrowserDrafts(actor, workspaceId);
      await writeBrowserDrafts(actor, workspaceId, before, after);
      writeFailures.delete(actor);
      const current = useWorkspace.getState();
      if (current.user?.id === actor && current.identityVersion === identity) {
        useWorkspace.setState({ draftPersistenceError: null, draftPersistenceStatus: ticket === scheduled ? "saved" : "saving" });
      }
    } catch { writeFailures.add(actor); persistenceFailure(actor, identity, "存储"); }
  });
  await flushDraftPersistence();
}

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
