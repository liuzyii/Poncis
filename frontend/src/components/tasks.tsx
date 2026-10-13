import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  Check,
  Download,
  LoaderCircle,
  Sparkles,
  X,
  RotateCcw,
  ChevronDown,
} from "lucide-react";
import { api, ApiError, errorMessage, operationKey } from "../lib/api";
import { exportCreationError, exportFailureMessage } from "../lib/export-errors";
import { useRunningExportFormat } from "../lib/export-state";
import { pendingPages, useWorkspace } from "../lib/store";
import { reopenTaskBatch, useAutomationRunning } from "../lib/task-batches";
import type {
  ExportDetail,
  Task,
  TrackedTask,
  SignedURL,
  AnalysisTask,
} from "../lib/types";
import { Badge, Button, Dialog, ErrorNotice, Field, IconButton, useNotice } from "./ui";
import { Select } from "./select";
import { AutomationHelp } from "./automation-help";
import "./tasks.css";

interface PrefillCommand {
  scope: string;
  userId: string;
  teamId: string;
  projectId: string;
  targetId: string;
  fileId?: string;
  existingSourcesOnly: boolean;
  key: string;
}

export function PrefillButton({
  projectId,
  targetId,
  fileId,
  label = "预填缺项",
  disabled = false,
  variant = "outline",
  size = "default",
  role,
  onExecute,
  existingSourcesOnly = false,
  disabledReason,
}: {
  projectId: string;
  targetId: string;
  fileId?: string;
  label?: string;
  disabled?: boolean;
  variant?: "outline" | "ghost";
  size?: "sm" | "default" | "md";
  role?: "menuitem";
  onExecute?: () => void;
  existingSourcesOnly?: boolean;
  disabledReason?: string;
}) {
  const client = useQueryClient(),
    notice = useNotice(),
    userId = useWorkspace(state => state.user?.id || ""),
    teamId = useWorkspace(state => state.activeTeamId),
    key = useRef<string | null>(null);
  const scope = [userId, teamId, projectId, targetId, fileId || "", existingSourcesOnly].join(":"), currentScope = useRef(scope);
  currentScope.current = scope;
  const { running, error: taskError, retry: reloadTasks } = useAutomationRunning({ kind: "prefill", projectId, targetId, fileId });
  const command = useMutation({
    mutationFn: (input: PrefillCommand) =>
      api<{ task_ids: string[] }>(
        input.fileId ? `/files/${input.fileId}/prefill` : `/projects/${input.projectId}/prefill`,
        {
          method: "POST",
          key: input.key,
          body: { target_id: input.targetId, ...(input.existingSourcesOnly ? { existing_sources_only: true } : {}) },
        },
      ),
    onSuccess: (out, input) => {
      const state = useWorkspace.getState();
      if ((state.user?.id || "") !== input.userId) return;
      state.addTasks(
        out.task_ids.map((id) => ({
          id,
          kind: "prefill",
          title: input.existingSourcesOnly ? "自动翻译当前页" : input.fileId ? "预填当前页" : "预填项目",
          projectId: input.projectId,
          ...(input.fileId ? { fileId: input.fileId } : {}),
          targetId: input.targetId,
        })),
      );
      void client.invalidateQueries({ queryKey: ["files", input.projectId] });
      if (currentScope.current !== input.scope || state.activeTeamId !== input.teamId) return;
      if (key.current === input.key) key.current = null;
      notice(
        out.task_ids.length && input.existingSourcesOnly ? "已安排当前页自动翻译，已有译文会保留。" : out.task_ids.length
          ? `已安排 ${out.task_ids.length} 个页面预填，已有内容会保留。`
          : input.existingSourcesOnly ? "当前页没有缺少的译文。" : "没有需要预填的缺项。",
      );
    },
    onError: (error, input) => {
      const state = useWorkspace.getState();
      if (onExecute && currentScope.current === input.scope && state.user?.id === input.userId && state.activeTeamId === input.teamId) {
        notice(error instanceof ApiError && error.status === 409 ? "页面状态已变更，请重新载入后再试。" : errorMessage(error));
      }
    },
  });
  useEffect(() => {
    currentScope.current = scope;
    key.current = null;
    command.reset();
    return () => { if (currentScope.current === scope) currentScope.current = ""; };
  }, [scope, command.reset]);
  const commandError = command.variables?.scope === scope ? command.error : null;
  const error = commandError instanceof ApiError && commandError.status === 409
    ? new Error("页面状态已变更，请重新载入后再试。") : commandError;
  const busy = running || (command.isPending && command.variables?.scope === scope);
  const control = (descriptionId?: string) => <Button role={role} variant={variant} size={size}
    disabled={disabled || !targetId} busy={busy} aria-busy={busy} aria-describedby={descriptionId}
    title={!existingSourcesOnly && running ? "预填进行中，可在任务列表查看或取消" : undefined}
    onClick={() => {
      onExecute?.();
      command.mutate({ scope, userId, teamId, projectId, targetId, fileId, existingSourcesOnly, key: key.current ?? (key.current = operationKey()) });
    }}>
    {!busy && <Sparkles size={16} />}{label}
  </Button>;
  return (
    <div className="command-control">
      {existingSourcesOnly ? <AutomationHelp label={label} disabled={disabled || !targetId || busy}
        description={`${disabledReason ? `${disabledReason} ` : ""}将当前页已保存、非空且缺少译文的必译条目一次批量翻译，参考项目名称、项目说明和项目集共享术语表。结果先展示为草稿，点击“保存修改”后写入服务器。保留已有译文及未保存草稿；不识别图片、新建原文或标为校对完成。`}>
        {control}
      </AutomationHelp> : control()}
      <ErrorNotice error={error || taskError} retry={taskError ? reloadTasks : undefined} />
    </div>
  );
}
export function ExportDialog({
  projectId,
  canCreate = true,
  onCreated,
  open,
  onOpenChange,
}: {
  projectId: string;
  canCreate?: boolean;
  onCreated?: (taskId: string) => void;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [format, setFormat] = useState("zip"),
    [mode, setMode] = useState("draft"),
    key = useRef<string | null>(null),
    notice = useNotice(),
    client = useQueryClient(),
    userId = useWorkspace(state => state.user?.id || ""),
    teamId = useWorkspace(state => state.activeTeamId);
  const workspace = useWorkspace();
  const unsavedPages = pendingPages(workspace, userId, teamId, projectId).length;
  const scope = [userId, teamId, projectId, format, mode].join(":"), currentScope = useRef(scope);
  const running = useRunningExportFormat(projectId, format);
  currentScope.current = scope;
  const command = useMutation({
    mutationFn: (input: { scope: string; userId: string; teamId: string; projectId: string; format: string; mode: string; key: string }) =>
      api<{ task_id: string }>(`/projects/${input.projectId}/exports`, {
        method: "POST",
        key: input.key,
        body: {
          format: input.format,
          mode: input.mode,
        },
      }),
    onSuccess: (out, input) => {
      const state = useWorkspace.getState();
      if ((state.user?.id || "") !== input.userId) return;
      state.addTasks([
        { id: out.task_id, kind: "export", title: "导出文件", projectId: input.projectId },
      ]);
      client.setQueryData<ExportDetail>(["task", "export", out.task_id], {
        task: { id: out.task_id, project_id: input.projectId, format: input.format as "zip" | "labelplus", status: "queued", error: null },
        warnings: [], file_count: 0,
      });
      void client.invalidateQueries({ queryKey: ["task", "export", out.task_id] });
      void client.invalidateQueries({ queryKey: ["exports", input.userId, input.teamId] });
      if (currentScope.current !== input.scope || state.activeTeamId !== input.teamId) return;
      if (key.current === input.key) key.current = null;
      notice("已创建导出快照，完成后可以下载。");
      onCreated?.(out.task_id);
      onOpenChange(false);
    },
  });
  useEffect(() => {
    currentScope.current = scope;
    key.current = null;
    command.reset();
    return () => { if (currentScope.current === scope) currentScope.current = ""; };
  }, [scope, command.reset]);
  const busy = command.isPending && command.variables?.scope === scope,
    error = command.variables?.scope === scope ? command.error : null;
  return (
    <Dialog
      open={open}
      onOpenChange={value => { if (!busy) onOpenChange(value); }}
      title="导出文件"
      description="导出使用服务器上已保存的内容，之后的编辑不会改变本次文件。"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (!projectId || !canCreate || busy || running) return;
          command.mutate({ scope, userId, teamId, projectId, format, mode, key: key.current ?? (key.current = operationKey()) });
        }}
      >
        <div className="form-row">
          <Field label="导出格式">
            <Select value={format} onValueChange={setFormat} disabled={busy}
              options={[{ value: "zip", label: "zip" }, { value: "labelplus", label: "txt（LabelPlus）" }]}/>
          </Field>
          <Field label="译文">
            <Select value={mode} onValueChange={setMode} disabled={busy}
              options={[{ value: "draft", label: "已保存" }, { value: "selected_only", label: "已校对" }]}/>
          </Field>
        </div>
        <p className="help-note">{format === "zip"
          ? "ZIP 包含原稿图片、上传的原始文本、参考附件及译文。"
          : "TXT 使用 moeflow 兼容的 LabelPlus 格式，仅包含图片页面的标记与译文；文本页面和参考附件请选择 ZIP。"}</p>
        {unsavedPages > 0 && <p className="help-note" role="status">本项目有 {unsavedPages} 页尚未保存，这些修改不会进入本次导出。请先回到项目页点击“保存全部”，或继续导出已保存的内容。</p>}
        {running && <p className="help-note" role="status">本项目已有 {format === "zip" ? "zip" : "txt（LabelPlus）"} 导出正在排队或生成，请等待完成后再创建同格式导出。</p>}
        <ErrorNotice error={exportCreationError(error)} />
        <div className="dialog-footer">
          <Button
            type="button"
            variant="ghost"
            disabled={busy}
            onClick={() => onOpenChange(false)}
          >
            取消
          </Button>
          <Button busy={busy} disabled={!projectId || !canCreate || running} type="submit">
            <Download size={16} />
            创建导出
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
export function TasksPanel({ projectId }: { projectId: string }) {
  const tasks = useWorkspace((s) => s.tasks).filter(
      (t) => t.projectId === projectId,
    ),
    [expanded, setExpanded] = useState(false),
    [page, setPage] = useState(0);
  const pageCount = Math.ceil(tasks.length / 8), currentPage = Math.min(page, Math.max(0, pageCount - 1));
  const firstTaskId = tasks[0]?.id,
    previous = useRef({ projectId, count: tasks.length, firstTaskId });
  useLayoutEffect(() => {
    const before = previous.current;
    if (before.projectId !== projectId) {
      setExpanded(false);
      setPage(0);
    } else if (tasks.length > before.count || (firstTaskId && firstTaskId !== before.firstTaskId)) {
      setExpanded(true);
      setPage(0);
    }
    previous.current = { projectId, count: tasks.length, firstTaskId };
  }, [projectId, tasks.length, firstTaskId]);
  if (!tasks.length) return null;
  return (
    <section className="tasks-panel">
      <button className="tasks-heading" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        <span>
          最近的任务 <Badge>{tasks.length}</Badge>
        </span>
        <ChevronDown
          size={16}
          style={{ transform: expanded ? "" : "rotate(-90deg)" }}
        />
      </button>
      {expanded && (
        <div>
          {tasks.slice(currentPage * 8, currentPage * 8 + 8).map((t) => (
            <TaskRow key={t.id} task={t} />
          ))}
          {pageCount > 1 && <div className="task-pagination">
            <Button type="button" size="sm" variant="ghost" disabled={currentPage === 0} onClick={() => setPage(currentPage - 1)}>上一页</Button>
            <Select aria-label="任务页码" size="sm" value={String(currentPage)} onValueChange={value => setPage(Number(value))}
              options={Array.from({ length: pageCount }, (_, index) => ({ value: String(index), label: `第 ${index + 1} / ${pageCount} 页` }))} />
            <Button type="button" size="sm" variant="ghost" disabled={currentPage + 1 === pageCount} onClick={() => setPage(currentPage + 1)}>下一页</Button>
          </div>}
        </div>
      )}
    </section>
  );
}
function taskPath(task: TrackedTask) {
  return task.kind === "export"
    ? `/exports/${task.id}`
    : task.kind === "analysis"
      ? `/analysis-tasks/${task.id}`
      : `/prefill-tasks/${task.id}`;
}
function taskPending(task?: Task) {
  return !task || ["queued", "running", "pending"].includes(task.status);
}
function TaskRow({ task }: { task: TrackedTask }) {
  const client = useQueryClient(),
    done = useRef(false);
  const query = useQuery({
    queryKey: ["task", task.kind, task.id],
    queryFn: ({ signal }) =>
      api<Task | AnalysisTask | ExportDetail>(taskPath(task), { signal }),
    enabled: (q) => {
      const raw = q.state.data;
      return taskPending(raw && ("task" in raw ? raw.task : raw));
    },
    refetchInterval: (q) => {
      const raw = q.state.data,
        t = raw && ("task" in raw ? raw.task : raw);
      return taskPending(t) ? 1000 : false;
    },
  });
  const raw = query.data,
    data = raw && ("task" in raw ? raw.task : raw);
  const pageId = data && "file_id" in data && typeof data.file_id === "string" ? data.file_id : "",
    pageName = data && "page_name" in data && typeof data.page_name === "string" ? data.page_name : "";
  useEffect(() => {
    if (data?.status === "succeeded" && !done.current) {
      done.current = true;
      void client.invalidateQueries({
        predicate: (q) =>
          ["file", "files", "translations", "progress", "project-statistics"].includes(String(q.queryKey[0])),
      });
    }
  }, [data?.status, client]);
  const cancel = useMutation({
    mutationFn: () =>
      api(`${taskPath(task)}/cancel`, { method: "POST", body: {} }),
    onSuccess: () => void query.refetch(),
  });
  const retry = useMutation({
    mutationFn: (_actorId: string | undefined) =>
      api<Task>(`${taskPath(task)}/retry`, { method: "POST", body: {} }),
    onSuccess: async (updated, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      done.current = false;
      client.setQueryData(["task", task.kind, task.id], updated);
      await reopenTaskBatch(client, task);
      void query.refetch();
    },
  });
  const download = useMutation({
    mutationFn: async (actorId: string | undefined) => {
      const signed = await api<SignedURL>(
        `/assets/${data?.artifact_asset_id}/access?variant=download`,
      );
      if (useWorkspace.getState().user?.id !== actorId) return;
      const link = document.createElement("a");
      link.href = signed.url;
      link.rel = "noopener noreferrer";
      document.body.appendChild(link);
      try {
        link.click();
      } finally {
        link.remove();
      }
    },
  });
  const labels: Record<string, string> = {
    queued: "排队中",
    pending: "排队中",
    running: "进行中",
    succeeded: "已完成",
    awaiting_save: "待保存",
    failed: "未完成",
    cancelled: "已取消",
  };
  return (
    <div className="task-row" data-status={data?.status} aria-busy={!data && query.isPending}>
      <div className="task-icon">
        {data?.status === "succeeded" ? (
          <Check size={16} />
        ) : (!data && query.isPending) || (data && ["queued", "running", "pending"].includes(data.status)) ? (
          <LoaderCircle size={16} className="spin" />
        ) : task.kind === "export" ? (
          <Download size={16} />
        ) : (
          <Sparkles size={16} />
        )}
      </div>
      <div className="task-info">
        <strong>{task.title}</strong>
        {pageId ? <Link className="task-page-link" to="/projects/$projectId/files/$fileId" params={{ projectId: task.projectId, fileId: pageId }}>{pageName || "打开页面"}</Link> : pageName && <small>{pageName}</small>}
        <small>
          <span className="task-state">{data ? labels[data.status] : query.error ? "读取失败" : "读取任务…"}</span>
          {data?.filled_count !== undefined &&
            data.status === "succeeded" &&
            ` · 填入 ${data.filled_count}，跳过 ${data.skipped_count || 0}`}
          {data?.error && ` · ${taskError(data.error, task.kind)}`}
        </small>
        {raw && "warnings" in raw && raw.warnings.length > 0 && (
          <small>{raw.warnings.length} 处缺少译文</small>
        )}
      </div>
      {data?.status === "succeeded" &&
        task.kind === "export" &&
        data.artifact_asset_id && (
          <Button
            size="sm"
            variant="outline"
            busy={download.isPending}
            onClick={() => download.mutate(useWorkspace.getState().user?.id)}
          >
            <Download size={14} />
            下载
          </Button>
        )}
      {data?.status === "failed" && task.kind !== "export" && (
        <IconButton
          size="icon-sm"
          aria-label="重试任务"
          tooltip="重试任务"
          busy={retry.isPending}
          onClick={() => retry.mutate(useWorkspace.getState().user?.id)}
        >
          <RotateCcw size={15} />
        </IconButton>
      )}
      {data && ["queued", "pending", "running"].includes(data.status) && (
        <IconButton
          size="icon-sm"
          aria-label="取消任务"
          tooltip="取消任务"
          busy={cancel.isPending}
          onClick={() => cancel.mutate()}
        >
          <X size={15} />
        </IconButton>
      )}
      <ErrorNotice
        error={query.error || cancel.error || retry.error || download.error}
        retry={query.error ? () => { void query.refetch(); } : undefined}
      />
    </div>
  );
}
function taskError(code: string, kind: TrackedTask["kind"]) {
  if (kind === "export") return exportFailureMessage(code);
  return ({
    model_failed: kind === "analysis" ? "图像识别请求失败，可以重试" : "翻译请求失败，可以重试",
    model_unavailable: kind === "analysis" ? "尚未配置图像识别模型" : "尚未配置翻译模型",
    image_unavailable: "原稿不可用",
    preflight_failed: "页面已变更或暂时不可读，请回到该页重新预填",
    page_changed: "原稿或条目已变更，请回到该页重新识别",
    commit_failed: "结果未写入，可重试；页面已变更时请重新发起",
    input_changed: "原稿或页面结构已变更，请重新发起",
    apply_failed: "页面或权限已变更，请重新发起",
    response_save_failed: "结果未能保存，重试可能重新生成。",
    invalid_model_output: kind === "analysis" ? "识别结果格式不正确，未写入页面" : "翻译结果格式不正确，未写入页面",
    storage_failed: "读取文件失败",
    build_failed: "导出文件生成失败，请重新导出",
    upload_failed: "导出文件上传失败，请重新导出",
    object_conflict: "导出文件存储冲突，请重新导出",
  } as Record<string, string>)[code] || code;
}
