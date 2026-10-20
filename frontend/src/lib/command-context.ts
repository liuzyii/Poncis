import { useCallback, useEffect, useRef } from "react";
import { useWorkspace } from "./store";

export interface CommandContext {
  scope: string;
  actorId: string | undefined;
  teamId: string;
  identity: number;
}

/** Keep command receipts tied to the actor, team and mounted resource that sent them. */
export function useCommandContext(resourceKeys: readonly (string | undefined)[]) {
  const actorId = useWorkspace(state => state.user?.id);
  const teamId = useWorkspace(state => state.activeTeamId);
  const identity = useWorkspace(state => state.identityVersion);
  const scope = [actorId, teamId, ...resourceKeys].join(":");
  const activeScope = useRef(scope);
  activeScope.current = scope;
  useEffect(() => {
    activeScope.current = scope;
    return () => { if (activeScope.current === scope) activeScope.current = ""; };
  }, [scope]);

  // A receipt can only credit the same login session; logging out and back in changes identity.
  const isSameActor = useCallback((sent: Pick<CommandContext, "actorId" | "identity">) => {
    const workspace = useWorkspace.getState();
    return workspace.user?.id === sent.actorId && workspace.identityVersion === sent.identity;
  }, []);
  const isCurrent = useCallback((sent: CommandContext) => {
    const workspace = useWorkspace.getState();
    return activeScope.current === sent.scope && workspace.user?.id === sent.actorId &&
      workspace.activeTeamId === sent.teamId && workspace.identityVersion === sent.identity;
  }, []);
  return { context: { scope, actorId, teamId, identity }, isCurrent, isSameActor };
}
