import { useEffect, useId, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ScanText, BookOpen, RefreshCw, Sparkles } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import { useWorkspace } from "../lib/store";
import type { AnalysisBatchReceipt } from "../lib/types";
import { invalidateTaskQueries } from "../lib/task-queries";
import { useAutomationRunning } from "../lib/task-batches";
import { useTermExtraction } from "../lib/term-extraction";
import { ActionMenu } from "./action-menu";
import { Button, useNotice } from "./ui";
import { useSaveBeforeAutomation } from "./save-before-automation";
import "./project-automation.css";

const descriptions = {
  analysis:
    "初始化本项目所有无条目的原稿图片，不受搜索筛选影响。结果可编辑后保存。",
  terms:
    "提取本话人名、地名等术语，在术语表检查后保存。",
  retry: "更新本项目的任务进度，不会重新执行任务。",
};
interface Command {
  scope: string;
  userId: string;
  teamId: string;
  projectId: string;
  identityVersion: number;
}

export function ProjectAutomation({
  projectId,
  projectSetId,
  permissions,
  hasImages,
  ready,
}: {
  projectId: string;
  projectSetId: string;
  permissions: readonly string[];
  hasImages: boolean;
  ready: boolean;
}) {
  const client = useQueryClient(),
    notice = useNotice(),
    navigate = useNavigate();
  const before = useSaveBeforeAutomation([projectId]);
  const descriptionId = useId(),
    [help, setHelp] = useState<keyof typeof descriptions>("analysis");
  const userId = useWorkspace((state) => state.user?.id || ""),
    teamId = useWorkspace((state) => state.activeTeamId),
    identityVersion = useWorkspace((state) => state.identityVersion);
  const scope = [userId, teamId, identityVersion, projectId].join(":"),
    current = useRef(scope);
  current.current = scope;
  const canAnalyze =
    permissions.includes("translation.prefill") &&
    permissions.includes("source.edit");
  const canExtractTerms =
    !!projectSetId && permissions.includes("project.manage");
  const terms = useTermExtraction({
    projectId,
    enabled: canExtractTerms && ready,
    onError: (error) => notice(errorMessage(error)),
  });
  const {
    running,
    error: taskError,
    retry: reloadTasks,
  } = useAutomationRunning({ kind: "analysis", projectId });
  const isCurrent = (value: Pick<Command, "scope" | "userId" | "teamId">) => {
    const workspace = useWorkspace.getState();
    return (
      current.current === value.scope &&
      workspace.user?.id === value.userId &&
      workspace.activeTeamId === value.teamId
    );
  };
  const analysis = useMutation({
    mutationFn: (input: Command) =>
      api<AnalysisBatchReceipt>(`/projects/${input.projectId}/analysis`, {
        method: "POST",
        body: {},
      }),
    onSuccess: (out, input) => {
      const workspace = useWorkspace.getState();
      if (
        workspace.user?.id !== input.userId ||
        workspace.identityVersion !== input.identityVersion
      )
        return;
      void client.invalidateQueries({ queryKey: ["pages", input.projectId] });
      void invalidateTaskQueries(client, {
        actorId: input.userId,
        teamId: input.teamId,
      });
      if (!isCurrent(input)) return;
      notice(
        out.task_ids.length
          ? `已安排 ${out.task_ids.length} 页原文初始化，完成后请检查并保存。`
          : "没有可初始化的无条目原稿页面。",
      );
    },
    onError: (error, input) => {
      if (!isCurrent(input)) return;
      notice(
        error instanceof ApiError && error.code === "conflict"
          ? "页面状态已变更，请重新载入后再试。"
          : errorMessage(error),
      );
    },
  });
  useEffect(() => {
    current.current = scope;
    analysis.reset();
    return () => {
      if (current.current === scope) current.current = "";
    };
  }, [scope, analysis.reset]);
  if (!canAnalyze && !canExtractTerms) return null;
  const busy =
    running || (analysis.isPending && analysis.variables?.scope === scope);
  const activeHelp =
    help === "retry" && taskError
      ? "retry"
      : help === "analysis" && canAnalyze
        ? "analysis"
        : "terms";
  return (<>
    <ActionMenu label="自动化" icon={<Sparkles size={16} aria-hidden="true" />}>
      {(close) => (
        <>
          {taskError && (
            <div
              className="project-automation-command"
              onPointerEnter={() => setHelp("retry")}
            >
              <Button
                variant="ghost"
                size="md"
                role="menuitem"
                aria-describedby={`${descriptionId}-retry`}
                onFocus={() => setHelp("retry")}
                onClick={() => {
                  reloadTasks();
                  close();
                }}
              >
                <RefreshCw size={16} />
                刷新任务进度
              </Button>
            </div>
          )}
          {canAnalyze && (
            <div
              className="project-automation-command"
              onPointerEnter={() => setHelp("analysis")}
            >
              <Button
                variant="ghost"
                size="md"
                role="menuitem"
                disabled={!ready || !hasImages || busy || before.saving}
                aria-describedby={`${descriptionId}-analysis`}
                onFocus={() => setHelp("analysis")}
                onClick={() => {
                  close();
                  void before.run([projectId], () => analysis.mutate({
                    scope,
                    userId,
                    teamId,
                    projectId,
                    identityVersion: useWorkspace.getState().identityVersion,
                  }));
                }}
              >
                <ScanText size={16} />
                批量原文提取
              </Button>
            </div>
          )}
          {canExtractTerms && (
            <div
              className="project-automation-command"
              onPointerEnter={() => setHelp("terms")}
            >
              <Button
                variant="ghost"
                size="md"
                role="menuitem"
                aria-describedby={`${descriptionId}-terms`}
                disabled={!terms.available || terms.pending || before.saving}
                busy={terms.pending}
                onFocus={() => setHelp("terms")}
                onClick={() => {
                  if (!terms.available || terms.pending) return;
                  close();
                  void before.run([projectId], async () => {
                  const result = await terms.extract();
                  if (!result) return;
                  notice("已安排本话术语提取。");
                  void navigate({
                    to: "/project-sets/$projectSetId/terms",
                    params: { projectSetId },
                    search: { projectId, tab: "pending" },
                  });
                  });
                }}
              >
                <BookOpen size={16} />
                术语提取
              </Button>
            </div>
          )}
          <div className="project-automation-help">
            {Object.entries(descriptions).map(([key, description]) => (
              <p
                key={key}
                id={`${descriptionId}-${key}`}
                hidden={key !== activeHelp}
                role="tooltip"
              >
                {description}
              </p>
            ))}
            {activeHelp === "analysis" &&
              (taskError || busy || !ready || !hasImages) && (
                <p className="project-automation-status">
                  {taskError
                    ? "暂时无法读取进度，请刷新任务进度后重试。"
                    : busy
                      ? "本项目的识别仍在进行。"
                      : !ready
                        ? "请等待页面载入。"
                        : "本项目没有可识别的图片页面。"}
                </p>
              )}
            {activeHelp === "terms" && (terms.pending || !terms.available) && (
              <p className="project-automation-status">
                {terms.pending
                  ? "正在提取本话术语。"
                  : "请等待项目信息载入。"}
              </p>
            )}
          </div>
        </>
      )}
    </ActionMenu>
    {before.dialog}
  </>);
}
