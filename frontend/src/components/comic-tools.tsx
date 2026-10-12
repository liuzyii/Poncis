import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ScanText, MapPin, Scan } from "lucide-react";
import { api, ApiError, operationKey } from "../lib/api";
import { useWorkspace } from "../lib/store";
import type { PageAnalysisMode, FileVersion, AnalysisTask } from "../lib/types";
import { Button, ErrorNotice, useNotice } from "./ui";
import { AutomationHelp } from "./automation-help";
import { AutomationOption } from "./automation-option";

const labels: Record<PageAnalysisMode, string> = {
  both: "标记并提取原文",
  text: "原文提取",
  markers: "自动标记",
};
const descriptions: Record<PageAnalysisMode, string> = {
  markers: "根据当前页图片，重新定位已有原文条目的标记，标记放在文字上方。不改原文或译文；任务开始后的人工修改会保留。没有原文条目时，请先提取原文。",
  text: "识别当前页图片中的文字并写入原文条目。默认只补空白原文；勾选覆盖后才替换已有原文，不调整已有标记或生成译文。任务开始后的人工修改会保留。",
  both: "识别当前页图片中的文字与位置，建立原文条目和文字上方的标记。默认补充缺少的原文或标记；勾选覆盖后才替换已有内容。任务开始后的人工修改会保留，不生成译文。",
};

interface AnalysisCommand {
  scope: string;
  userId: string;
  teamId: string;
  projectId: string;
  fileId: string;
  mode: PageAnalysisMode;
  key: string;
  body: { file_version_id: string; source_set_version: number; mode: PageAnalysisMode; overwrite: boolean };
}

export function ComicTools({ projectId, fileId, version, hasSources = true }: {
  projectId: string;
  fileId: string;
  version: FileVersion;
  hasSources?: boolean;
}) {
  const client = useQueryClient(), notice = useNotice(),
    userId = useWorkspace(state => state.user?.id || ""),
    teamId = useWorkspace(state => state.activeTeamId);
  const scope = [userId, teamId, projectId, fileId, version.id].join(":"), currentScope = useRef(scope);
  currentScope.current = scope;
  const [overwrite, setOverwrite] = useState(false), [tracked, setTracked] = useState<{ scope: string; id: string } | null>(null);
  const active = tracked?.scope === scope ? tracked.id : "";
  const request = useRef<{ signature: string; key: string } | null>(null);
  const task = useQuery({
    queryKey: ["task", "analysis", active],
    queryFn: ({ signal }) => api<AnalysisTask>(`/analysis-tasks/${active}`, { signal }),
    enabled: q => !!active && (!q.state.data || ["queued", "running"].includes(q.state.data.status)),
    refetchInterval: (q) => q.state.data && ["succeeded", "awaiting_save", "failed", "cancelled"].includes(q.state.data.status) ? false : 1000,
  });
  useEffect(() => {
    if (task.data?.status === "succeeded") {
      void client.invalidateQueries({ predicate: (q) => ["file", "files", "translations", "progress"].includes(String(q.queryKey[0])) });
    }
  }, [task.data?.status, client]);
  const command = useMutation({
    mutationFn: (input: AnalysisCommand) => api<AnalysisTask>(`/files/${input.fileId}/analysis`, { method: "POST", key: input.key, body: input.body }),
    onSuccess: (call, input) => {
      const state = useWorkspace.getState();
      if ((state.user?.id || "") !== input.userId) return;
      state.addTasks([{ id: call.id, kind: "analysis", title: labels[input.mode], projectId: input.projectId, fileId: input.fileId }]);
      void client.invalidateQueries({ queryKey: ["file", input.fileId] });
      if (currentScope.current !== input.scope || state.activeTeamId !== input.teamId) return;
      if (request.current?.key === input.key) request.current = null;
      setTracked({ scope: input.scope, id: call.id });
      if (call.status === "awaiting_save") {
        notice("识别结果已生成，请检查并保存修改。");
      } else if (call.status === "succeeded") {
        notice(call.filled_count ? `已识别 ${call.filled_count} 个条目。` : "没有需要补充的原文或标记。");
      } else if (call.status === "failed" || call.status === "cancelled") {
        notice(call.status === "failed" ? "识别未完成，请查看任务列表。" : "识别已取消。");
      } else {
        notice("已开始识别当前页，完成后生成待保存草稿。期间的人工修改会保留。");
      }
    },
    onError: (_error, input) => {
      if ((useWorkspace.getState().user?.id || "") === input.userId)
        void client.invalidateQueries({ queryKey: ["file", input.fileId] });
    },
  });
  useEffect(() => {
    currentScope.current = scope;
    request.current = null;
    setTracked(null);
    setOverwrite(false);
    command.reset();
    return () => { if (currentScope.current === scope) currentScope.current = ""; };
  }, [scope, command.reset]);
  const start = (mode: PageAnalysisMode) => {
    const body = { file_version_id: version.id, source_set_version: version.source_set_version, mode, overwrite: mode === "markers" ? false : overwrite };
    const signature = JSON.stringify([scope, body]);
    if (request.current?.signature !== signature) request.current = { signature, key: operationKey() };
    command.mutate({ scope, userId, teamId, projectId, fileId, mode, body, key: request.current.key });
  };
  const pending = command.isPending && command.variables?.scope === scope;
  const running = !!active && (!task.data || ["queued", "running"].includes(task.data.status));
  const commandError = command.variables?.scope === scope ? command.error : null;
  const error = commandError instanceof ApiError && commandError.status === 409
    ? new Error("原稿或条目已变更，请重新载入当前页后再识别。") : commandError;
  return (
    <div className="comic-tools">
      <h3 className="comic-tools-label">图像</h3>
      <div className="comic-tool-buttons" role="group" aria-label="图像工具">
        {(["markers", "text", "both"] as const).map((mode) => {
          const disabled = version.no_text || !version.asset_id || running || pending || (mode === "markers" && !hasSources);
          return <AutomationHelp key={mode} label={labels[mode]} description={descriptions[mode]} disabled={disabled}>
            {descriptionId => <Button size="md" variant="outline" aria-describedby={descriptionId} disabled={disabled} busy={pending && command.variables?.mode === mode} onClick={() => start(mode)}>
              {mode === "both" ? <Scan size={16} /> : mode === "text" ? <ScanText size={16} /> : <MapPin size={16} />}
              {labels[mode]}
            </Button>}
          </AutomationHelp>;
        })}
      </div>
      <AutomationOption label="覆盖已有原文和标记" description="任务开始后的人工修改仍保留。"
        checked={overwrite} disabled={pending || running} onCheckedChange={setOverwrite} />
      {running && <span className="comic-tools-hint">正在识别，可在任务列表取消</span>}
      <ErrorNotice error={error || task.error}
        retry={task.error ? () => { void task.refetch(); } : undefined} />
    </div>
  );
}
