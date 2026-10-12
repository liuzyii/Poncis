import { useCallback, useEffect, useRef } from "react";
import { useWorkspace } from "./store";

export interface CommandContext {
  scope: string;
  actorId: string | undefined;
  teamId: string;
}

/** Keep command receipts tied to the actor, team and mounted resource that sent them. */
export function useCommandContext(resourceKeys: readonly (string | undefined)[]) {
  const actorId = useWorkspace(state => state.user?.id);
  const teamId = useWorkspace(state => state.activeTeamId);
  const scope = [actorId, teamId, ...resourceKeys].join(":");
  const activeScope = useRef(scope);
  activeScope.current = scope;
  useEffect(() => {
    activeScope.current = scope;
    return () => { if (activeScope.current === scope) activeScope.current = ""; };
  }, [scope]);

  // A receipt for the same actor can refresh its old resource without touching a new form.
  const isSameActor = useCallback((sent: Pick<CommandContext, "actorId">) =>
    useWorkspace.getState().user?.id === sent.actorId, []);
  const isCurrent = useCallback((sent: CommandContext) => {
    const workspace = useWorkspace.getState();
    return activeScope.current === sent.scope && workspace.user?.id === sent.actorId &&
      workspace.activeTeamId === sent.teamId;
  }, []);
  return { context: { scope, actorId, teamId }, isCurrent, isSameActor };
}
