import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ScanText } from "lucide-react";
import { ApiError, errorMessage } from "../lib/api";
import { useWorkspace, type Draft } from "../lib/store";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { invalidateTaskQueries } from "../lib/task-queries";
import { receiveAutomationResult } from "../lib/automation-drafts";
import { usePageAutomationCommand } from "../lib/page-automation-command";
import type { Page, AnalysisTask } from "../lib/types";
import { Button, useNotice } from "./ui";
import { AutomationHelp } from "./automation-help";

interface AnalysisCommand extends CommandContext {
  projectId: string;
  pageId: string;
  drafts: Record<string, Draft>;
  overwrite: boolean;
  body: {
    page_id: string;
  };
}
export function ComicTools({
  projectId,
  pageId,
  file,
}: {
  projectId: string;
  pageId: string;
  file: Page;
}) {
  const client = useQueryClient(),
    notice = useNotice();
  const { context, isCurrent, isSameActor } = useCommandContext([projectId, pageId, file.id]);
  const submit = usePageAutomationCommand(`${context.identity}:${context.scope}`);
  const [overwrite, setOverwrite] = useState(false);
  const command = useMutation({
    mutationKey: ["page-automation", "analysis"],
    mutationFn: async (input: AnalysisCommand) => {
      const task = await submit<AnalysisTask>("analysis", input.pageId, input.body, () => isCurrent(input));
      const changed = await receiveAutomationResult(
        client,
        "analysis",
        task,
        {
          userId: input.actorId || "",
          teamId: input.teamId,
          projectId: input.projectId,
          identityVersion: input.identity,
        },
        { overwrite: input.overwrite, drafts: input.drafts },
      );
      return { task, changed };
    },
    onSuccess: ({ task, changed }, sent) => {
      if (!isSameActor(sent)) return;
      if (!isCurrent(sent)) return;
      const unread = task.result?.items.filter(item => item.source_id && !item.content?.trim()).length || 0;
      let completed = changed
        ? `已${sent.overwrite ? "更新" : "补充"} ${changed} 个条目。`
        : sent.overwrite ? "提取完成，未发现可应用的修改。" : "没有需要补充的内容。";
      if (unread) completed = changed
        ? `已${sent.overwrite ? "更新" : "补充"} ${changed} 条，${unread} 条未能识别。`
        : `${unread} 条原文未能识别。`;
      notice(task.status === "succeeded" ? completed
        : task.status === "cancelled" ? "任务已取消。" : "提取失败，请查看任务。");
    },
    onSettled: (_data, _error, sent) => { if (isSameActor(sent)) void invalidateTaskQueries(client, { actorId: sent.actorId, teamId: sent.teamId }); },
    onError: (error, sent) => {
      if (!isCurrent(sent)) return;
      notice(
        error instanceof ApiError && error.status === 409
          ? "页面已变化，请重新载入后再试。"
          : errorMessage(error),
      );
    },
  });
  useEffect(() => {
    setOverwrite(false);
    command.reset();
  }, [context.scope, context.identity, command.reset]);
  const pending = command.isPending && command.variables?.scope === context.scope &&
    command.variables?.identity === context.identity;
  const start = () => {
    const body = {
      page_id: file.id,
    };
    command.mutate({
      ...context,
      projectId,
      pageId,
      body,
      overwrite,
      drafts: structuredClone(useWorkspace.getState().drafts),
    });
  };
  return (
    <div className="comic-tools">
      <h3 className="comic-tools-label">图像</h3>
      <div className="comic-tool-buttons" role="group" aria-label="图像工具">
        <AutomationHelp
          label="原文提取"
          description="补全本页空白原文，并按阅读顺序补入遗漏条目。默认保留已有文字、位置和处理期间的手动修改，后续编号随插入顺延。检查后保存。"
          disabled={!file.asset_id || pending}
        >
          {(descriptionId) => (
            <Button
              size="md"
              variant="outline"
              aria-describedby={descriptionId}
              disabled={!file.asset_id || pending}
              busy={pending}
              onClick={start}
            >
              <ScanText size={16} /> 原文提取
            </Button>
          )}
        </AutomationHelp>
      </div>
      <AutomationHelp
        label="替换已有输入"
        disabled={pending}
        description="允许替换已有原文。处理期间的手动修改仍会保留。"
      >
        {(descriptionId) => (
          <label className="comic-extraction-overwrite">
            <input
              type="checkbox"
              aria-describedby={descriptionId}
              checked={overwrite}
              disabled={pending}
              onChange={(event) => setOverwrite(event.target.checked)}
            />
            替换已有输入
          </label>
        )}
      </AutomationHelp>
    </div>
  );
}
