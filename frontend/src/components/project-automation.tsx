import { useEffect, useId, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Scan, BookOpen, RefreshCw, Sparkles } from "lucide-react";
import { api, ApiError, errorMessage, operationKey } from "../lib/api";
import { useWorkspace } from "../lib/store";
import type { TermExtractionResult } from "../lib/types";
import { useAutomationRunning } from "../lib/task-batches";
import { ActionMenu } from "./action-menu";
import { Button, useNotice } from "./ui";
import "./project-automation.css";

type Mode = "both";
const labels: Record<Mode, string> = { both: "批量标记并提取原文" };
const descriptions = {
  analysis: "按整个项目的页面展示顺序，逐页识别可用图片中的文字与位置，补充原文条目和标记。搜索筛选不影响处理范围；保留已有原文、标记及手工修改，不生成译文。任务可在任务列表查看和取消。",
  terms: "汇总本项目已保存的当前原文，提取专名等术语并写入所属项目集的共享术语表。结果先生成草稿，在工作台点击“保存修改”后生效。术语译文可稍后补充。已有术语保留，冲突不覆盖；内容未变化时复用上次结果。",
  retry: "重新查询本项目已有自动化任务的执行状态，不会创建新任务或重新调用识别模型。读取成功后，按实际任务进度恢复可执行的操作。",
};
interface Command { scope: string; userId: string; teamId: string; projectId: string; mode: Mode; key: string }

export function ProjectAutomation({ projectId, targetId, permissions, hasImages, ready }: {
  projectId: string; targetId: string; permissions: readonly string[]; hasImages: boolean; ready: boolean;
}) {
  const client = useQueryClient(), notice = useNotice();
  const descriptionId = useId(), [help, setHelp] = useState<keyof typeof descriptions>("analysis");
  const userId = useWorkspace(state => state.user?.id || ""), teamId = useWorkspace(state => state.activeTeamId);
  const scope = [userId, teamId, projectId, targetId].join(":"), current = useRef(scope);
  current.current = scope;
  const keys = useRef<Partial<Record<Mode, string>>>({});
  const canAnalyze = permissions.includes("translation.prefill") && permissions.includes("source.edit");
  const canExtract = permissions.includes("project.manage");
  const { running, error: taskError, retry: reloadTasks } = useAutomationRunning({ kind: "analysis", projectId });
  const isCurrent = (value: Pick<Command, "scope" | "userId" | "teamId">) => {
    const workspace = useWorkspace.getState();
    return current.current === value.scope && workspace.user?.id === value.userId && workspace.activeTeamId === value.teamId;
  };
  const analysis = useMutation({
    mutationFn: (input: Command) => api<{ task_ids: string[] }>(`/projects/${input.projectId}/analysis`, {
      method: "POST", key: input.key, body: { mode: input.mode, overwrite: false },
    }),
    onSuccess: (out, input) => {
      const workspace = useWorkspace.getState();
      if (workspace.user?.id !== input.userId) return;
      workspace.addTasks(out.task_ids.map(id => ({ id, kind: "analysis", title: labels[input.mode], projectId: input.projectId })));
      void client.invalidateQueries({ queryKey: ["files", input.projectId] });
      if (!isCurrent(input)) return;
      delete keys.current[input.mode];
      notice(out.task_ids.length ? `已安排 ${out.task_ids.length} 页${labels[input.mode]}，按页面顺序处理并保留已有内容。` : "没有需要识别的图片页面。");
    },
    onError: (error, input) => {
      if (!isCurrent(input)) return;
      notice(error instanceof ApiError && error.status === 409
        ? "页面状态已变更，请重新载入后再试。"
        : error instanceof ApiError && error.message.includes("5000")
          ? "项目超过 5000 页，请按页面分别执行自动化。"
          : errorMessage(error));
    },
  });
  const extraction = useMutation({
    mutationFn: (input: { scope: string; userId: string; teamId: string; projectId: string; targetId: string }) =>
      api<TermExtractionResult>(`/projects/${input.projectId}/extract-terms`, { method: "POST", body: { target_id: input.targetId, force: false } }),
    onSuccess: (out, input) => {
      if (useWorkspace.getState().user?.id !== input.userId) return;
      if (!isCurrent(input)) return;
      const key=[input.userId,input.teamId,input.projectId,"","","terms"].join(":");
      if(out.proposals.length){
        const state=useWorkspace.getState(),previous=state.termDrafts[key];
        const proposals=previous ? [...previous.proposals,...out.proposals.filter(item=>!previous.proposals.some(term=>term.source===item.source))] : structuredClone(out.proposals);
        state.setTermDraft(key,{key,projectId:input.projectId,fileId:"",versionId:"",userId:input.userId,teamId:input.teamId,
          baseId:out.base_id,proposals,savedTerms:previous?.savedTerms,receipt:out});
      }
      notice(out.cached ? "内容无变化。提取的术语仍需点击保存修改后生效。" : `术语提取完成：待保存 ${out.proposals.length}，已有 ${out.existed}${out.conflicts.length ? `，${out.conflicts.length} 项冲突已保留既有术语` : ""}。`);
    },
    onError: (error, input) => {
      if (isCurrent(input)) notice(error instanceof ApiError && error.message === "No eligible saved original text"
        ? "本话没有可提取的已保存原文，请先提取或填写原文并保存。" : errorMessage(error));
    },
  });
  useEffect(() => {
    current.current = scope;
    keys.current = {}; analysis.reset(); extraction.reset();
    return () => { if (current.current === scope) current.current = ""; };
  }, [scope, analysis.reset, extraction.reset]);
  if (!canAnalyze && !canExtract) return null;
  const busy = running || (analysis.isPending && analysis.variables?.scope === scope);
  const activeHelp = help === "retry" && taskError ? "retry" : help === "analysis" && canAnalyze ? "analysis" : "terms";
  return <ActionMenu label="自动化" icon={<Sparkles size={16} aria-hidden="true"/>}>{close => <>
    {taskError && <div className="project-automation-command" onPointerEnter={() => setHelp("retry")}>
      <Button variant="ghost" size="md" role="menuitem" aria-describedby={`${descriptionId}-retry`} onFocus={() => setHelp("retry")} onClick={() => { reloadTasks(); close(); }}>
      <RefreshCw size={16}/>重读任务状态
    </Button></div>}
    {canAnalyze && <div className="project-automation-command" onPointerEnter={() => setHelp("analysis")}>
      <Button variant="ghost" size="md" role="menuitem" disabled={!ready || !hasImages || busy}
        aria-describedby={`${descriptionId}-analysis`} onFocus={() => setHelp("analysis")}
        onClick={() => {
          close();
          analysis.mutate({ scope, userId, teamId, projectId, mode: "both", key: keys.current.both ?? (keys.current.both = operationKey()) });
        }}><Scan size={16}/>{labels.both}</Button>
    </div>}
    {canExtract && <div className="project-automation-command" onPointerEnter={() => setHelp("terms")}>
      <Button variant="ghost" size="md" role="menuitem" disabled={!ready || !targetId}
      aria-describedby={`${descriptionId}-terms`} onFocus={() => setHelp("terms")}
      busy={extraction.isPending && extraction.variables?.scope === scope} onClick={() => {
        close(); extraction.mutate({ scope, userId, teamId, projectId, targetId });
      }}><BookOpen size={16}/>术语提取</Button>
    </div>}
    <div className="project-automation-help">
      {Object.entries(descriptions).map(([key, description]) => <p key={key} id={`${descriptionId}-${key}`} hidden={key !== activeHelp} role="tooltip">{description}</p>)}
      {activeHelp === "analysis" && (taskError || busy || !ready || !hasImages) && <p className="project-automation-status">{
        taskError ? "暂时无法读取任务状态，请重读后再执行。" : busy ? "本项目的识别任务仍在处理中。" : !ready ? "页面列表载入后可执行。" : "本项目没有可识别的图片页面。"
      }</p>}
    </div>
  </>}</ActionMenu>;
}
