import { create } from "zustand";
import type { Source, User, ProposedTerm, Term, TermConflict } from "./types";
import {
  readBrowserDrafts,
  writeBrowserDrafts,
  type BrowserDraftData,
} from "./draft-persistence";
import { normalizeTermType } from "./term-types";

export interface Draft {
  content: string;
  /** A not-yet-saved entry uses the same draft and controls as an existing entry. */
  newSource?: Source;
  sourceChanges?: Partial<
    Pick<Source, "position_type" | "order" | "x" | "y">
  >;
  /** Raw manual order input; keep empty/invalid edits in the draft, never in API JSON. */
  sourceOrderInput?: string;
}
export interface TermProposal extends Omit<ProposedTerm, "type"> {
  type?: number;
  candidateId?: string;
  savedTerm?: Term;
  conflict?: TermConflict & {
    occurrences?: { projectId: string; proposed: string }[];
  };
  conflictProjectId?: string;
}
export interface TermDraft {
  key: string;
  projectId: string;
  userId: string;
  teamId: string;
  baseId: string;
  proposals: TermProposal[];
}
export interface PageDraftScope {
  userId: string;
  teamId: string;
  projectId: string;
  pageId: string;
  sourceIds: string[];
}
export interface FormDraft {
  value: Record<string, unknown>;
  baseline: Record<string, unknown>;
}
export interface WorkspaceState {
  user: User | null;
  identityVersion: number;
  activeTeamId: string;
  setActiveTeam: (id: string) => void;
  selectedSource: string | null;
  zoom: number;
  drafts: Record<string, Draft>;
  receivedResults: Record<string, { received: true }>;
  termDrafts: Record<string, TermDraft>;
  formDrafts: Record<string, FormDraft>;
  pageScopes: Record<string, PageDraftScope>;
  draftHydrationReady: boolean;
  draftPersistenceStatus: "idle" | "saving" | "saved" | "error";
  draftPersistenceError: string | null;
  registerPage: (scope: PageDraftScope) => void;
  setFormDraft: (key: string, draft: FormDraft | null) => void;
  setTermDraft: (key: string, draft: TermDraft | null) => void;
  setUser: (user: User | null) => void;
  selectSource: (id: string | null) => void;
  setZoom: (zoom: number) => void;
  setDraft: (key: string, draft: Draft) => void;
  clearDraft: (key: string) => void;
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
  receivedResults: {},
  termDrafts: {},
  formDrafts: {},
  pageScopes: {},
  draftHydrationReady: true,
  draftPersistenceStatus: "idle",
  draftPersistenceError: null,
  registerPage: (scope) =>
    set((state) => {
      if (state.user?.id !== scope.userId || !scope.pageId)
        return state;
      const key = pageScopeKey(scope),
        previous = state.pageScopes[key],
        sourceIds = [
          ...new Set([...(previous?.sourceIds || []), ...scope.sourceIds]),
        ];
      if (
        previous &&
        sourceIds.length === previous.sourceIds.length
      )
        return state;
      return {
        ...state,
        pageScopes: {
          ...state.pageScopes,
          [key]: { ...scope, sourceIds },
        },
      };
    }),
  setFormDraft: (key, draft) =>
    set((state) => {
      touchDuringHydration("formDrafts", key);
      const formDrafts = { ...state.formDrafts };
      if (draft) formDrafts[key] = draft;
      else delete formDrafts[key];
      return { formDrafts };
    }),
  setTermDraft: (key, draft) =>
    set((s) => {
      touchDuringHydration("termDrafts", key);
      const termDrafts = { ...s.termDrafts };
      if (draft)
        termDrafts[key] = {
          ...draft,
          proposals: draft.proposals.map((term) => ({
            ...term,
            type: normalizeTermType(term.type),
          })),
        };
      else delete termDrafts[key];
      return { termDrafts };
    }),
  setUser: (user) =>
    set((s) => {
      if (!user)
        return {
          user,
          identityVersion: s.identityVersion + 1,
          receivedResults: {},
          termDrafts: {},
          formDrafts: {},
          pageScopes: {},
          activeTeamId: "",
          drafts: {},
          selectedSource: null,
          zoom: 100,
          draftHydrationReady: true,
          draftPersistenceStatus: "idle",
          draftPersistenceError: null,
        };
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
        receivedResults: {},
        termDrafts: {},
        formDrafts: {},
        pageScopes: {},
        draftHydrationReady: false,
        draftPersistenceStatus: "idle",
        draftPersistenceError: null,
        activeTeamId: remembered,
        drafts: {},
        selectedSource: null,
        zoom: 100,
      };
    }),
  selectSource: (selectedSource) => set({ selectedSource }),
  setZoom: (zoom) =>
    set({ zoom: Math.min(200, Math.max(100, Math.round(zoom / 20) * 20)) }),
  setDraft: (key, draft) =>
    set((s) => ({
      drafts: {
        ...s.drafts,
        [key]: {
          ...(s.drafts[key]?.newSource
            ? { newSource: s.drafts[key].newSource }
            : {}),
          ...draft,
        },
      },
    })),
  // A receipt clears its own draft only; a newer local edit stays.
  clearDraft: (key) =>
    set((s) => {
      touchDuringHydration("drafts", key);
      const drafts = { ...s.drafts };
      delete drafts[key];
      return { drafts };
    }),
  reset: () =>
    set((s) => ({
      user: null,
      identityVersion: s.identityVersion + 1,
      activeTeamId: "",
      drafts: {},
      receivedResults: {},
      termDrafts: {},
      formDrafts: {},
      pageScopes: {},
      draftHydrationReady: true,
      draftPersistenceStatus: "idle",
      draftPersistenceError: null,
      selectedSource: null,
      zoom: 100,
    })),
}));
export const draftKey = (sourceId: string, userId: string) =>
  `${sourceId}:${userId}`;
export const sourceDraftKey = (sourceId: string, userId: string) =>
  `original:${sourceId}:${userId}`;
export const proofDraftKey = (sourceId: string, userId: string) =>
  `proof:${sourceId}:${userId}`;

export const pageScopeKey = (scope: PageDraftScope) =>
  JSON.stringify([
    scope.userId,
    scope.teamId,
    scope.projectId,
    scope.pageId,
  ]);

/** Page membership is local draft metadata, independent of fetcher server query data. */
export function pendingPages(
  state: WorkspaceState,
  userId: string,
  teamId: string,
  projectId: string,
): PageDraftScope[] {
  return Object.values(state.pageScopes).filter(
    (scope) =>
      scope.userId === userId &&
      scope.teamId === teamId &&
      scope.projectId === projectId &&
      scope.pageId &&
      scope.sourceIds.some(
        (id) =>
          !!state.drafts[sourceDraftKey(id, userId)] ||
          !!state.drafts[draftKey(id, userId)] ||
          !!state.drafts[proofDraftKey(id, userId)],
      ),
  );
}

let workspaceLease:
  { storedId: string; id: Promise<string>; release: () => void } | undefined;
/** A duplicated tab may inherit sessionStorage. A lifetime Web Lock makes that copy independent. */
function browserWorkspaceId(): Promise<string> {
  try {
    let storedId = sessionStorage.getItem("poncis.draft-workspace");
    if (!storedId) {
      storedId = crypto.randomUUID();
      sessionStorage.setItem("poncis.draft-workspace", storedId);
    }
    if (workspaceLease?.storedId === storedId) return workspaceLease.id;
    workspaceLease?.release();
    const candidate = storedId;
    if (!navigator.locks) return Promise.resolve(candidate);
    let release = () => {};
    const id = new Promise<string>((resolve, reject) => {
      const claim = (workspaceId: string) => {
        navigator.locks
          .request(
            `poncis-drafts:${workspaceId}`,
            { ifAvailable: true },
            (lock) => {
              if (!lock) {
                const independent = crypto.randomUUID();
                try {
                  sessionStorage.setItem("poncis.draft-workspace", independent);
                } catch (error) {
                  reject(error);
                  return;
                }
                if (workspaceLease) workspaceLease.storedId = independent;
                claim(independent);
                return;
              }
              resolve(workspaceId);
              return new Promise<void>((done) => {
                release = done;
              });
            },
          )
          .catch(reject);
      };
      claim(candidate);
    });
    // A later queued write still observes rejection; do not emit an unhandled rejection while it waits.
    void id.catch(() => {});
    workspaceLease = { storedId: candidate, id, release: () => release() };
    return id;
  } catch (error) {
    const failure = Promise.reject<string>(error);
    void failure.catch(() => {});
    return failure;
  }
}
function browserData(state: WorkspaceState): BrowserDraftData {
  return {
    drafts: state.drafts,
    receivedResults: state.receivedResults,
    termDrafts: state.termDrafts,
    formDrafts: state.formDrafts,
    pageScopes: state.pageScopes,
  };
}
type DraftCategory = keyof BrowserDraftData;
const categories: DraftCategory[] = [
  "drafts",
  "receivedResults",
  "termDrafts",
  "formDrafts",
  "pageScopes",
];
let persistenceQueue: Promise<void> = Promise.resolve(),
  scheduler = 0;
let hydration: {
  actor: string;
  identity: number;
  touched: Record<DraftCategory, Set<string>>;
  failed: boolean;
} | null = null;
const writeFailures = new Set<string>();
function touchDuringHydration(category: DraftCategory, key: string) {
  const state = useWorkspace.getState();
  if (
    hydration &&
    hydration.actor === state.user?.id &&
    hydration.identity === state.identityVersion
  )
    hydration.touched[category].add(key);
}
function persistenceFailure(
  actor: string,
  identity: number,
  action: "恢复" | "存储",
) {
  const state = useWorkspace.getState();
  if (state.user?.id !== actor || state.identityVersion !== identity) return;
  useWorkspace.setState({
    draftHydrationReady: true,
    draftPersistenceStatus: "error",
    draftPersistenceError: `浏览器草稿${action}失败。当前修改仍在本页，但刷新或关闭后可能无法恢复；请保存修改到服务器，或重试浏览器存储。`,
  });
}
function queueWrite(
  actor: string,
  identity: number,
  before: BrowserDraftData,
  after: BrowserDraftData,
  force = false,
) {
  const workspace = browserWorkspaceId();
  const ticket = ++scheduler;
  const state = useWorkspace.getState();
  if (state.user?.id === actor && state.identityVersion === identity)
    useWorkspace.setState({ draftPersistenceStatus: "saving" });
  persistenceQueue = persistenceQueue.then(async () => {
    try {
      await writeBrowserDrafts(actor, await workspace, before, after, force);
      const current = useWorkspace.getState();
      if (
        ticket === scheduler &&
        current.user?.id === actor &&
        current.identityVersion === identity
      ) {
        const failed =
          writeFailures.has(actor) ||
          !!(
            hydration?.failed &&
            hydration.actor === actor &&
            hydration.identity === identity
          );
        useWorkspace.setState({
          draftPersistenceStatus: failed ? "error" : "saved",
          ...(failed ? {} : { draftPersistenceError: null }),
        });
      }
    } catch {
      writeFailures.add(actor);
      persistenceFailure(actor, identity, "存储");
    }
  });
}
function hydrateWorkspace(
  actor: string,
  identity: number,
  touched?: Record<DraftCategory, Set<string>>,
) {
  const context = {
    actor,
    identity,
    failed: false,
    touched:
      touched ||
      (Object.fromEntries(
        categories.map((category) => [category, new Set<string>()]),
      ) as Record<DraftCategory, Set<string>>),
  };
  hydration = context;
  const workspace = browserWorkspaceId();
  persistenceQueue = persistenceQueue.then(async () => {
    try {
      const saved = await readBrowserDrafts(actor, await workspace),
        current = useWorkspace.getState();
      if (current.user?.id !== actor || current.identityVersion !== identity)
        return;
      const loader = { ...saved };
      for (const category of categories) {
        const merged: Record<string, unknown> = { ...saved[category] };
        for (const key of context.touched[category]) {
          if (current[category][key] === undefined) delete merged[key];
          else merged[key] = current[category][key];
        }
        // The category has been selected above; its records retain their original type.
        Object.assign(loader, { [category]: merged });
      }
      loader.termDrafts = Object.fromEntries(
        Object.entries(loader.termDrafts).map(([key, draft]) => [
          key,
          {
            ...draft,
            proposals: draft.proposals.map((term) => ({
              ...term,
              type: normalizeTermType(term.type),
            })),
          },
        ]),
      );
      hydration = null;
      writeFailures.delete(actor);
      useWorkspace.setState({ ...loader, draftHydrationReady: true });
      // Materialize a new tab's copy before accepting later writes. Empty manifests prevent resurrection.
      queueWrite(actor, identity, saved, loader, true);
    } catch {
      if (hydration === context) context.failed = true;
      persistenceFailure(actor, identity, "恢复");
    }
  });
}

useWorkspace.subscribe((state, before) => {
  if (
    state.user?.id !== before.user?.id ||
    state.identityVersion !== before.identityVersion
  ) {
    if (state.user) hydrateWorkspace(state.user.id, state.identityVersion);
    return;
  }
  if (!state.user) return;
  const changed = categories.some(
    (category) => state[category] !== before[category],
  );
  if (!changed) return;
  if (
    hydration?.actor === state.user.id &&
    hydration.identity === state.identityVersion
  ) {
    for (const category of categories)
      for (const key of new Set([
        ...Object.keys(before[category]),
        ...Object.keys(state[category]),
      ]))
        if (before[category][key] !== state[category][key])
          hydration.touched[category].add(key);
  }
  queueWrite(
    state.user.id,
    state.identityVersion,
    browserData(before),
    browserData(state),
  );
});

/** Await local durability only; never sends a request to the server. */
export async function flushDraftPersistence(): Promise<void> {
  let observer: Promise<void>;
  do {
    observer = persistenceQueue;
    await observer;
  } while (observer !== persistenceQueue);
}
export async function retryDraftPersistence(): Promise<void> {
  const state = useWorkspace.getState();
  if (!state.user) return;
  if (!state.draftHydrationReady) {
    await flushDraftPersistence();
    return;
  }
  if (
    hydration?.failed &&
    hydration.actor === state.user.id &&
    hydration.identity === state.identityVersion
  ) {
    useWorkspace.setState({ draftHydrationReady: false });
    hydrateWorkspace(state.user.id, state.identityVersion, hydration.touched);
    await flushDraftPersistence();
    return;
  }
  const actor = state.user.id,
    identity = state.identityVersion,
    ticket = ++scheduler,
    after = browserData(state);
  const workspace = browserWorkspaceId();
  useWorkspace.setState({ draftPersistenceStatus: "saving" });
  persistenceQueue = persistenceQueue.then(async () => {
    try {
      const workspaceId = await workspace,
        before = await readBrowserDrafts(actor, workspaceId);
      await writeBrowserDrafts(actor, workspaceId, before, after);
      writeFailures.delete(actor);
      const current = useWorkspace.getState();
      if (current.user?.id === actor && current.identityVersion === identity) {
        useWorkspace.setState({
          draftPersistenceError: null,
          draftPersistenceStatus: ticket === scheduler ? "saved" : "saving",
        });
      }
    } catch {
      writeFailures.add(actor);
      persistenceFailure(actor, identity, "存储");
    }
  });
  await flushDraftPersistence();
}

/** A confirmed page clear discards its own originals/translations and inference candidates. */
export function clearPageDrafts(
  actorId: string,
  pageId: string,
  sourceIds: string[],
) {
  useWorkspace.setState((state) => {
    const removed = new Set([
      ...sourceIds,
      ...Object.values(state.drafts).flatMap((draft) =>
        draft.newSource && draft.newSource.page_id === pageId
          ? [draft.newSource.id]
          : [],
      ),
    ]);
    const drafts = Object.fromEntries(
      Object.entries(state.drafts).filter(
        ([key]) =>
          ![...removed].some(
            (id) =>
              key === sourceDraftKey(id, actorId) ||
              key === proofDraftKey(id, actorId) ||
              (key.startsWith(`${id}:`) && key.endsWith(`:${actorId}`)),
          ),
      ),
    );
    return {
      drafts,
      selectedSource:
        state.selectedSource && removed.has(state.selectedSource)
          ? null
          : state.selectedSource,
    };
  });
}
