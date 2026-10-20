import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "./api";
import { useWorkspace, type TermProposal } from "./store";
import type { Term, TermExtractionResult } from "./types";
import { normalizeTermType } from "./term-types";
import { invalidateTaskQueries, useTaskRuns } from "./task-queries";

let candidateSequence = 0;
const candidateId = () =>
  globalThis.crypto?.randomUUID?.() ||
  `term-candidate-${Date.now()}-${++candidateSequence}`;
export const identifyTermProposal = (term: TermProposal): TermProposal => ({
  ...term,
  type: normalizeTermType(term.type),
  candidateId: term.candidateId || candidateId(),
});

interface Actor {
  userId: string;
  teamId: string;
}

export function termProposalEvidence(term: TermProposal, projectId: string) {
  const evidence = term.conflict
    ? [...(term.conflict.occurrences || [{ projectId: term.conflictProjectId || projectId, proposed: term.conflict.proposed }])]
    : [{ projectId, proposed: term.target }];
  if (term.conflict && term.target !== term.conflict.existing && term.target.trim())
    evidence.push({ projectId, proposed: term.target });
  return evidence.filter((item, index) => item.proposed.trim() && !evidence.slice(0, index).some(previous => previous.projectId === item.projectId && previous.proposed === item.proposed));
}

/** Reconcile exact original strings against the current saved table; semantic matching stays on the server. */
export function reconcileTermDrafts(actor: Actor, baseId: string, terms: readonly Term[]) {
  const state = useWorkspace.getState();
  if (state.user?.id !== actor.userId || state.activeTeamId !== actor.teamId) return;
  const standards = new Map(terms.map(term => [term.source, term]));
  for (const draft of Object.values(state.termDrafts)) {
    if (draft.userId !== actor.userId || draft.teamId !== actor.teamId || draft.baseId !== baseId) continue;
    const proposals = draft.proposals.flatMap(term => {
      // A save receipt may still own newer manual changes. They remain normal edits.
      if (term.savedTerm) return [term];
      const standard = standards.get(term.source), evidence = termProposalEvidence(term, draft.projectId);
      if (standard) {
        // A missing saved translation is edited in the table, not a new extraction candidate.
        if (!standard.target.trim()) return [];
        const differences = evidence.filter(item => item.proposed !== standard.target);
        if (!differences.length) return [];
        return [{ ...term, target: standard.target, type: normalizeTermType(standard.type),
          conflict: { source: standard.source, existing: standard.target, proposed: differences[0].proposed, occurrences: differences },
          conflictProjectId: differences[0].projectId }];
      }
      if (!term.conflict) return [term];
      const target = term.target || term.conflict.existing;
      const alternatives = [...new Set(evidence.map(item => item.proposed))];
      if ((!target.trim() && alternatives.length === 1) || alternatives.every(value => value === target))
        return [{ ...term, target: target || alternatives[0] || "", conflict: undefined, conflictProjectId: undefined }];
      return [term];
    });
    if (JSON.stringify(proposals) !== JSON.stringify(draft.proposals))
      state.setTermDraft(draft.key, proposals.length ? { ...draft, proposals } : null);
  }
}

/** Reuse shared candidates, preserving manual edits and all evidence of disagreements. */
export function acceptTermExtraction(
  actor: Actor,
  projectId: string,
  result: TermExtractionResult,
) {
  const workspace = useWorkspace.getState(),
    key = [actor.userId, actor.teamId, projectId, "terms"].join(":"),
    matching = Object.values(workspace.termDrafts).filter(
      (draft) =>
        draft.userId === actor.userId &&
        draft.teamId === actor.teamId &&
        draft.baseId === result.base_id,
    );
  const bySource = new Map<string, { key: string; index: number }[]>(),
    staged = new Map(
      matching.map((draft) => [
        draft.key,
        { ...draft, proposals: [...draft.proposals] },
      ]),
    ),
    changed = new Set<string>();
  if (!staged.has(key))
    staged.set(key, {
      key,
      projectId,
      ...actor,
      baseId: result.base_id,
      proposals: [],
    });
  for (const draft of matching)
    draft.proposals.forEach((term, index) => {
      bySource.set(term.source, [
        ...(bySource.get(term.source) || []),
        { key: draft.key, index },
      ]);
    });
  const add = (value: TermProposal) => {
    const draft = staged.get(key)!,
      term = identifyTermProposal(value);
    bySource.set(term.source, [{ key, index: draft.proposals.length }]);
    draft.proposals.push(term);
    changed.add(key);
  };
  const recordConflict = (
    conflict: NonNullable<TermProposal["conflict"]>,
    evidenceProjectId = projectId,
  ) => {
    const found = bySource.get(conflict.source);
    // Another browser may not have this reference yet. Only an explicitly handled
    // origin suppresses evidence; local absence alone cannot discard it.
    if (found) {
      for (const position of found) {
        const draft = staged.get(position.key)!,
          current = draft.proposals[position.index];
        if (!current.conflict)
          draft.proposals[position.index] = {
            ...current,
            conflict,
            conflictProjectId: evidenceProjectId,
          };
        else {
          const occurrences = current.conflict.occurrences || [
            {
              projectId: current.conflictProjectId || draft.projectId,
              proposed: current.conflict.proposed,
            },
          ];
          if (
            occurrences.some(
              (item) =>
                item.projectId === evidenceProjectId &&
                item.proposed === conflict.proposed,
            )
          )
            continue;
          draft.proposals[position.index] = {
            ...current,
            conflict: {
              ...current.conflict,
              occurrences: [
                ...occurrences,
                { projectId: evidenceProjectId, proposed: conflict.proposed },
              ],
            },
          };
        }
        changed.add(position.key);
      }
    } else
      add({
        source: conflict.source,
        target: conflict.existing,
        tip: "",
        conflict,
        conflictProjectId: evidenceProjectId,
      });
  };
  // Different hand-edited candidates are all references, never a silently chosen standard.
  for (const [source, positions] of bySource) {
    const first = staged.get(positions[0].key)!.proposals[positions[0].index];
    for (const position of positions.slice(1)) {
      const other = staged.get(position.key)!.proposals[position.index];
      if (other.target !== first.target)
        recordConflict(
          { source, existing: first.target, proposed: other.target },
          staged.get(position.key)!.projectId,
        );
    }
  }
  for (const proposal of result.proposals) {
    const found = bySource.get(proposal.source);
    if (found) {
      const current = staged.get(found[0].key)!.proposals[found[0].index];
      if (current.target !== proposal.target && proposal.target.trim())
        recordConflict(
          {
            source: proposal.source,
            existing: current.target,
            proposed: proposal.target,
          },
          projectId,
        );
      continue;
    }
    add(structuredClone(proposal));
  }
  for (const conflict of result.conflicts) recordConflict(conflict, projectId);
  for (const draftKey of changed)
    useWorkspace.getState().setTermDraft(draftKey, staged.get(draftKey)!);
}

interface TermAdmission {
  group_id: string;
}
function useExtractionAdmission(
  scopeParts: readonly string[],
  enabled: boolean,
  onError?: (error: unknown) => void,
) {
  const actor = useWorkspace((state) => state.user?.id || ""),
    team = useWorkspace((state) => state.activeTeamId),
    identity = useWorkspace((state) => state.identityVersion),
    client = useQueryClient();
  const scope = [actor, team, identity, ...scopeParts].join(":"),
    current = useRef(scope),
    request = useRef<AbortController | null>(null);
  const [pendingScope, setPendingScope] = useState<string | null>(null);
  current.current = scope;
  const available = enabled && !!actor && !!team;
  const allowed = useRef(available);
  allowed.current = available;
  useEffect(() => {
    current.current = scope;
    request.current?.abort();
    request.current = null;
    setPendingScope(null);
    return () => {
      if (current.current === scope) current.current = "";
      request.current?.abort();
    };
  }, [scope, available]);
  const run = async (
    execute: (input: { signal: AbortSignal }) => Promise<TermAdmission>,
  ): Promise<TermAdmission | undefined> => {
    if (!available || request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setPendingScope(scope);
    const active = () =>
      !controller.signal.aborted &&
      allowed.current &&
      current.current === scope &&
      useWorkspace.getState().user?.id === actor &&
      useWorkspace.getState().activeTeamId === team &&
      useWorkspace.getState().identityVersion === identity;
    try {
      const result = await execute({ signal: controller.signal });
      if (!active()) return;
      void invalidateTaskQueries(client, { actorId: actor, teamId: team });
      return result;
    } catch (error) {
      if (active()) onError?.(error);
    } finally {
      if (request.current === controller) {
        request.current = null;
        setPendingScope(null);
      }
    }
  };
  return { available, pending: pendingScope === scope, run };
}

export function useTermExtraction({
  projectId,
  enabled,
  onError,
}: {
  projectId: string;
  enabled: boolean;
  onError?: (error: unknown) => void;
}) {
  const running = useTaskRuns(
    { projectId, kind: "terms" },
    enabled && !!projectId,
    1,
  );
  const command = useExtractionAdmission(
    [projectId],
    enabled && !!projectId,
    onError,
  );
  const extract = () =>
    command.run((input) =>
      api<TermAdmission>(`/projects/${projectId}/extract-terms`, {
        method: "POST",
        signal: input.signal,
        body: {},
      }),
    );
  return {
    available: command.available,
    pending: command.pending || !!running.data?.active_count,
    extract,
  };
}
export function useTermBatchExtraction({
  projectSetId,
  enabled,
  onError,
}: {
  projectSetId: string;
  enabled: boolean;
  onError?: (error: unknown) => void;
}) {
  const running = useTaskRuns(
    { projectSetId, kind: "terms" },
    enabled && !!projectSetId,
    1,
  );
  const command = useExtractionAdmission(
    [projectSetId],
    enabled && !!projectSetId,
    onError,
  );
  const extract = () =>
    command.run((input) =>
      api<TermAdmission>(`/project-sets/${projectSetId}/extract-terms`, {
        method: "POST",
        signal: input.signal,
        body: {},
      }),
    );
  return {
    available: command.available,
    pending: command.pending || !!running.data?.active_count,
    extract,
  };
}
