import type { QueryClient } from "@tanstack/react-query";
import { api, errorMessage } from "./api";
import {
  useWorkspace,
  type TermDraft,
  type TermProposal,
} from "./store";
import { refreshTermQueries } from "./term-queries";
import { characterLimitError } from "./validation";
import type {
  ProjectDetail,
  Term,
  TermConflict,
  TermExtractionResult,
} from "./types";
import { normalizeTermType } from "./term-types";

interface ProjectTermScope {
  userId: string;
  teamId: string;
  projectId: string;
}
export interface TermSaveSnapshot {
  scope: ProjectTermScope;
  identityVersion: number;
  terms: TermDraft[];
}
export interface TermSaveResult {
  saved: number;
  conflicts: TermConflict[];
}
export class TermSaveError extends Error {
  constructor(
    public readonly saved: number,
    cause: unknown,
  ) {
    super(
      saved
        ? `已保存 ${saved} 条术语；其余修改仍保留。${errorMessage(cause)}`
        : errorMessage(cause),
      { cause },
    );
    this.name = "TermSaveError";
  }
}

/** Saving or discarding a candidate changes only the ordinary local glossary draft. */
export function replaceTermCandidates(key: string, proposals: TermProposal[]) {
  const state = useWorkspace.getState(),
    live = state.termDrafts[key];
  if (!live) return;
  state.setTermDraft(key, proposals.length ? { ...live, proposals } : null);
}

/** Discard selected or all local candidates; there is no separate server draft. */
export function discardTermProposals(
  draft: TermDraft,
  indices?: readonly number[],
) {
  const live = useWorkspace.getState().termDrafts[draft.key];
  if (!live) return;
  replaceTermCandidates(
    draft.key,
    indices
      ? live.proposals.filter((_, index) => !indices.includes(index))
      : [],
  );
}

const ownsProjectTerm = (term: TermDraft, scope: ProjectTermScope) =>
  term.userId === scope.userId &&
  term.teamId === scope.teamId &&
  term.projectId === scope.projectId;

/** Freeze candidates independently of page drafts, keeping stable identities for save receipts. */
export function captureProjectTermSave(
  scope: ProjectTermScope,
): TermSaveSnapshot {
  const state = useWorkspace.getState();
  const terms = Object.values(state.termDrafts)
    .filter((term) => ownsProjectTerm(term, scope))
    .map((term) => {
      const proposals = term.proposals.map((value, index) => ({
        ...value,
        type: normalizeTermType(value.type),
        candidateId: value.candidateId || `${term.key}:candidate:${index}`,
      }));
      if (
        proposals.some(
          (value, index) =>
            value.candidateId !== term.proposals[index].candidateId ||
            value.type !== term.proposals[index].type,
        )
      )
        state.setTermDraft(term.key, { ...term, proposals });
      return { ...term, proposals };
    });
  return structuredClone({
    scope,
    identityVersion: state.identityVersion,
    terms,
  });
}

function validateTerms(terms: TermDraft[]) {
  for (const draft of terms)
    for (const term of draft.proposals) {
      if (!term.source.trim())
        throw new Error("术语原文不能为空，请先修正候选。");
      const error =
        characterLimitError(term.source, 40, "术语原文") ||
        characterLimitError(term.target, 40, "术语译文") ||
        characterLimitError(term.tip, 140, "术语说明");
      if (error) throw new Error(`${error}请先修正候选后再保存术语。`);
    }
}

async function submitTerms(
  client: QueryClient,
  terms: TermDraft[],
  actorCurrent: () => boolean,
  onSaved: () => void,
  conflicts: TermConflict[],
) {
  const touched = new Set<string>();
  try {
    for (const draft of terms) {
      for (const proposal of draft.proposals) {
        if (!actorCurrent())
          throw new Error("登录状态已变化，未提交的修改仍保留。");
        const current = useWorkspace
          .getState()
          .termDrafts[draft.key]?.proposals.find(
            (value) => value.candidateId === proposal.candidateId,
          );
        // A previous receipt may already have handled this same frozen candidate.
        if (
          !current ||
          current.savedTerm?.id !== proposal.savedTerm?.id ||
          (current.conflict && !proposal.conflict)
        )
          continue;
        // A discrepancy is evidence to review, never permission to replace the standard.
        if (proposal.conflict) {
          conflicts.push(proposal.conflict);
          continue;
        }
        const body = {
          source: proposal.source,
          target: proposal.target,
          tip: proposal.tip,
          type: normalizeTermType(proposal.type),
        };
        let accepted: Term | undefined, conflict: TermConflict | undefined;
        touched.add(draft.baseId);
        if (proposal.savedTerm)
          accepted = await api<Term>(`/terms/${proposal.savedTerm.id}`, {
            method: "PATCH",
            body,
          });
        else {
          const receipt = await api<TermExtractionResult>(
            `/projects/${draft.projectId}/extracted-terms/apply`,
            { method: "POST", body: { base_id: draft.baseId, terms: [body] } },
          );
          accepted = receipt.added?.terms.find(
            (term) => term.source === proposal.source,
          );
          conflict = receipt.conflicts.find(
            (term) => term.source === proposal.source,
          );
        }
        if (conflict) conflicts.push(conflict);
        else onSaved();
        if (!actorCurrent()) return;
        const state = useWorkspace.getState(),
          live = state.termDrafts[draft.key];
        if (!live) continue;
        const proposals = live.proposals.flatMap((value) => {
          if (value.candidateId !== proposal.candidateId) return [value];
          if (conflict) return [{ ...value, conflict }];
          const same =
            value.source === proposal.source &&
            value.target === proposal.target &&
            value.tip === proposal.tip &&
            normalizeTermType(value.type) === normalizeTermType(proposal.type);
          return same
            ? []
            : [
                {
                  ...value,
                  ...(accepted ? { savedTerm: accepted } : {}),
                  conflict: undefined,
                },
              ];
        });
        replaceTermCandidates(draft.key, proposals);
      }
    }
  } finally {
    // Earlier writes remain visible even when a later candidate fails or loses its response.
    if (actorCurrent())
      for (const baseId of touched) void refreshTermQueries(client, baseId);
  }
}

export async function saveTermSnapshot(
  client: QueryClient,
  snapshot: TermSaveSnapshot,
): Promise<TermSaveResult> {
  let saved = 0;
  const conflicts: TermConflict[] = [],
    { scope } = snapshot;
  const actorCurrent = () =>
    useWorkspace.getState().user?.id === scope.userId &&
    useWorkspace.getState().identityVersion === snapshot.identityVersion;
  try {
    if (!actorCurrent())
      throw new Error("登录状态已变化，未提交的修改仍保留。");
    if (!snapshot.terms.length) return { saved, conflicts };
    const project = await client.ensureQueryData({
      queryKey: ["project", scope.projectId],
      queryFn: ({ signal }) =>
        api<ProjectDetail>(`/projects/${scope.projectId}`, { signal }),
    });
    if (
      !project.permissions.includes("project.manage") ||
      project.project.status === "archived"
    )
      throw new Error("当前项目无法保存术语候选，请确认权限和归档状态。");
    validateTerms(snapshot.terms);
    await submitTerms(
      client,
      snapshot.terms,
      actorCurrent,
      () => saved++,
      conflicts,
    );
    return { saved, conflicts };
  } catch (error) {
    throw new TermSaveError(saved, error);
  }
}
