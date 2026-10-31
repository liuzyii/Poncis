import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ScanText } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import { useWorkspace } from "../lib/store";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { invalidateTaskQueries } from "../lib/task-queries";
import { deliveryNotice, receiveAutomationResult } from "../lib/automation-drafts";
import { taskReceiptKey } from "../lib/task-types";
import { usePageAutomationCommand } from "../lib/page-automation-command";
import { projectPageSources } from "../lib/page-drafts";
import type { Page, PageDetail, AnalysisTask } from "../lib/types";
import { Button, useNotice } from "./ui";
import { AutomationHelp } from "./automation-help";
import { useSaveBeforeAutomation } from "./save-before-automation";

interface AnalysisCommand extends CommandContext {
  projectId: string;
  pageId: string;
}
const initializationNotice = "仅支持无条目的原稿页面，用于快速初始化。";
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
  const before = useSaveBeforeAutomation([projectId, pageId]);
  const { data: detail } = useQuery<PageDetail>({
    queryKey: ["page", pageId], queryFn: ({ signal }) => api<PageDetail>(`/pages/${pageId}`, { signal }), enabled: false,
  });
  const drafts = useWorkspace(state => state.drafts);
  const hydrated = useWorkspace(state => state.draftHydrationReady);
  const empty = !!detail && !projectPageSources(detail.sources, drafts, context.actorId || "", pageId).length;
  // Saving can replace the cached page or leave newer local edits behind.
  const requireEmptyPage = () => {
    const latest = client.getQueryData<PageDetail>(["page", pageId]), state = useWorkspace.getState();
    if (!latest?.page.asset_id || !state.draftHydrationReady) throw new Error("请等待页面载入。");
    if (latest.sources.length || projectPageSources(latest.sources, state.drafts, context.actorId || "", pageId).length)
      throw new Error(initializationNotice);
  };
  const command = useMutation({
    mutationKey: ["page-automation", "analysis"],
    mutationFn: async (input: AnalysisCommand) => {
      if (!isCurrent(input)) throw new DOMException("任务页面已变化", "AbortError");
      requireEmptyPage();
      const task = await submit<AnalysisTask>("analysis", input.pageId,
        {}, () => isCurrent(input));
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
      );
      return { task, changed };
    },
    onSuccess: ({ task, changed }, sent) => {
      if (!isCurrent(sent)) return;
      const delivery = useWorkspace.getState().receivedResults[
        taskReceiptKey(sent.actorId || "", sent.teamId, "analysis", task.id, task.queued_at)
      ];
      const count = changed || (delivery?.received ? task.result?.items.length || 0 : 0);
      const completed = deliveryNotice(delivery) || (count
        ? `已初始化 ${count} 个条目，请检查并保存。`
        : "初始化完成，未发现可添加的条目。");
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
    command.reset();
  }, [context.scope, context.identity, command.reset]);
  const pending = command.isPending && command.variables?.scope === context.scope &&
    command.variables?.identity === context.identity;
  const start = () => {
    if (!isCurrent(context)) return;
    command.mutate({ ...context, projectId, pageId });
  };
  return (
    <div className="comic-tools">
      <h3 className="comic-tools-label">图像</h3>
      <div className="comic-tool-buttons" role="group" aria-label="图像工具">
        <AutomationHelp
          label="原文提取"
          description={`${initializationNotice}识别原文并添加标记，检查后保存。`}
          disabled={!file.asset_id || !empty || !hydrated || pending || before.saving}
        >
          {(descriptionId) => (
            <Button
              size="md"
              variant="outline"
              aria-describedby={descriptionId}
              disabled={!file.asset_id || !empty || !hydrated || pending || before.saving}
              busy={pending || before.saving}
              onClick={() => void before.run([projectId], start)}
            >
              <ScanText size={16} /> 原文提取
            </Button>
          )}
        </AutomationHelp>
      </div>
      {before.dialog}
    </div>
  );
}
