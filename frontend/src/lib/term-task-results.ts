import { useEffect, useRef } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { acceptTermExtraction, reconcileTermDrafts } from "./term-extraction";
import { listAll } from "./api";
import { useWorkspace } from "./store";
import { useTaskResultRecovery } from "./task-queries";
import { taskReceiptKey, type TermTaskReceipt } from "./task-types";
import type { Term } from "./types";

/** Receive completed term tasks as ordinary local glossary candidates. */
export function useTermTaskResults(
  projectSetId: string,
  baseId: string,
  enabled: boolean,
) {
  const client = useQueryClient();
  const actor = useWorkspace((state) => state.user?.id || ""),
    team = useWorkspace((state) => state.activeTeamId),
    identity = useWorkspace((state) => state.identityVersion);
  const scope = [projectSetId, baseId, actor, team, identity].join(":"), currentScope = useRef(scope);
  currentScope.current = scope;
  const termsRead = useRef<{ scope: string; promise: Promise<Term[]> } | null>(null);
  const recovery = useTaskResultRecovery<TermTaskReceipt>({
    scope: { projectSetId },
    kinds: ["terms"],
    enabled: enabled && !!projectSetId && !!baseId,
    accept: async (task) => {
      if (!task.result || task.result.base_id !== baseId) return;
      const key = taskReceiptKey(actor, team, "terms", task.id, task.queued_at);
      // One shared table read per recovery pass, reused by all completed chapter results.
      if (termsRead.current?.scope !== scope)
        termsRead.current = { scope, promise: client.fetchQuery({
          queryKey: ["terms", baseId],
          queryFn: ({ signal }) => listAll<Term>(`/term-bases/${baseId}/terms`, signal),
          staleTime: 0,
        }) };
      const terms = await termsRead.current.promise, state = useWorkspace.getState();
      if (currentScope.current !== scope || state.user?.id !== actor || state.activeTeamId !== team || state.identityVersion !== identity) return;
      acceptTermExtraction(
        { userId: actor, teamId: team },
        task.project_id,
        task.result,
      );
      reconcileTermDrafts({ userId: actor, teamId: team }, baseId, terms);
      useWorkspace.setState((state) => ({
        receivedResults: {
          ...state.receivedResults,
          [key]: { received: true },
        },
      }));
    },
  });
  useEffect(() => { if (!recovery.isFetching) termsRead.current = null; }, [recovery.isFetching]);
  return recovery;
}
