import { useTaskRuns } from "./task-queries";
type AutomationKind = "analysis" | "prefill";
interface RunningScope {
  kind: AutomationKind;
  projectId: string;
  pageId?: string;
  enabled?: boolean;
}
/** One shared server summary covers every attempt, including retries created in another tab. */
export function useAutomationRunning({
  kind,
  projectId,
  pageId,
  enabled = true,
}: RunningScope) {
  const query = useTaskRuns(
    { kind, projectId, pageId },
    enabled && !!projectId,
    1,
  );
  return {
    running: !!query.data?.active_count,
    error: query.error,
    retry: () => {
      void query.refetch();
    },
  };
}
