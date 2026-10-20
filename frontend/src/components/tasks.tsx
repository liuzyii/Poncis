import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Download, Sparkles } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import { exportCreationError } from "../lib/export-errors";
import { useRunningExportFormat } from "../lib/export-state";
import { pendingPages, useWorkspace, type Draft } from "../lib/store";
import { receiveAutomationResult } from "../lib/automation-drafts";
import type { Task } from "../lib/types";
import { invalidateTaskQueries } from "../lib/task-queries";
import { usePageAutomationCommand } from "../lib/page-automation-command";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { Select } from "./select";
import { AutomationHelp } from "./automation-help";
import "./tasks.css";

interface PrefillCommand {
  scope: string;
  userId: string;
  teamId: string;
  projectId: string;
  pageId: string;
  drafts: Record<string, Draft>;
  identityVersion: number;
}

export function PrefillButton({
  projectId,
  pageId,
  label = "预填缺项",
  disabled = false,
  variant = "outline",
  size = "default",
  disabledReason,
}: {
  projectId: string;
  pageId: string;
  label?: string;
  disabled?: boolean;
  variant?: "outline" | "ghost";
  size?: "sm" | "default" | "md";
  disabledReason?: string;
}) {
  const client = useQueryClient(),
    notice = useNotice(),
    userId = useWorkspace((state) => state.user?.id || ""),
    teamId = useWorkspace((state) => state.activeTeamId),
    identityVersion = useWorkspace((state) => state.identityVersion);
  const scope = [userId, teamId, identityVersion, projectId, pageId].join(":"),
    currentScope = useRef(scope);
  currentScope.current = scope;
  const submit = usePageAutomationCommand(scope);
  const command = useMutation({
 mutationKey: ["page-automation", "prefill"],
    mutationFn: async (input: PrefillCommand) => {
      const task = await submit<Task>("prefill", input.pageId, {}, () => {
        const state = useWorkspace.getState();
        return currentScope.current === input.scope && state.user?.id === input.userId &&
          state.activeTeamId === input.teamId && state.identityVersion === input.identityVersion;
      });
      const changed = await receiveAutomationResult(
        client,
        "prefill",
        task,
        {
          userId: input.userId,
          teamId: input.teamId,
          projectId: input.projectId,
          identityVersion: input.identityVersion,
        },
        { drafts: input.drafts },
      );
      return { task, changed };
    },
    onSuccess: (out, input) => {
      const state = useWorkspace.getState();
      if (
        state.user?.id !== input.userId ||
        state.identityVersion !== input.identityVersion
      )
        return;
      if (
        currentScope.current !== input.scope ||
        state.activeTeamId !== input.teamId
      )
        return;
      notice(
        out.task.status === "succeeded"
          ? out.changed
            ? `已补充 ${out.changed} 个条目。`
            : "没有需要补充的译文。"
          : out.task.status === "cancelled"
            ? "自动翻译已取消。"
            : "自动翻译未完成，请查看任务。",
      );
    },
    onSettled: (_data, _error, sent) => {
      const current = useWorkspace.getState();
      if (current.user?.id === sent.userId && current.identityVersion === sent.identityVersion)
        void invalidateTaskQueries(client, { actorId: sent.userId, teamId: sent.teamId });
    },
    onError: (error, input) => {
      const state = useWorkspace.getState();
      if (
        currentScope.current === input.scope &&
        state.user?.id === input.userId &&
        state.activeTeamId === input.teamId
      ) {
        notice(
          error instanceof ApiError && error.status === 409
            ? "页面状态已变更，请重新载入后再试。"
            : errorMessage(error),
        );
      }
    },
  });
  useEffect(() => {
    currentScope.current = scope;
    command.reset();
    return () => {
      if (currentScope.current === scope) currentScope.current = "";
    };
  }, [scope, command.reset]);
  const busy = command.isPending && command.variables?.scope === scope;
  const control = (descriptionId: string) => (
    <Button
      variant={variant}
      size={size}
      disabled={disabled}
      busy={busy}
      aria-busy={busy}
      aria-describedby={descriptionId}
      onClick={() => {
        command.mutate({
          scope,
          userId,
          teamId,
          projectId,
          pageId,
          drafts: structuredClone(useWorkspace.getState().drafts),
          identityVersion: useWorkspace.getState().identityVersion,
        });
      }}
    >
      {!busy && <Sparkles size={16} />}
      {label}
    </Button>
  );
  return (
    <div className="command-control">
      <AutomationHelp
        label={label}
        disabled={disabled || busy}
        description={`${disabledReason || "翻译本页已保存的原文，只补空白译文。"}保留已有译文和手动修改。检查后保存，不会自动完成校对。`}
      >
        {control}
      </AutomationHelp>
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
    notice = useNotice(),
    client = useQueryClient(),
    userId = useWorkspace((state) => state.user?.id || ""),
    teamId = useWorkspace((state) => state.activeTeamId),
    identityVersion = useWorkspace((state) => state.identityVersion);
  const workspace = useWorkspace();
  const unsavedPages = pendingPages(
    workspace,
    userId,
    teamId,
    projectId,
  ).length;
  const scope = [userId, teamId, identityVersion, projectId, format, mode].join(
      ":",
    ),
    currentScope = useRef(scope);
  const running = useRunningExportFormat(projectId, format, open && canCreate);
  currentScope.current = scope;
  const command = useMutation({
    mutationFn: (input: {
      scope: string;
      userId: string;
      teamId: string;
      projectId: string;
      format: string;
      mode: string;
      identityVersion: number;
    }) =>
      api<{ task_id: string }>(`/projects/${input.projectId}/exports`, {
        method: "POST",
        body: {
          format: input.format,
          mode: input.mode,
        },
      }),
    onSuccess: (out, input) => {
      const state = useWorkspace.getState();
      if (
        (state.user?.id || "") !== input.userId ||
        state.identityVersion !== input.identityVersion
      )
        return;
      void invalidateTaskQueries(client, {
        actorId: input.userId,
        teamId: input.teamId,
      });
      if (
        currentScope.current !== input.scope ||
        state.activeTeamId !== input.teamId
      )
        return;
      notice("导出任务已提交");
      onCreated?.(out.task_id);
      onOpenChange(false);
    },
  });
  useEffect(() => {
    currentScope.current = scope;
    command.reset();
    return () => {
      if (currentScope.current === scope) currentScope.current = "";
    };
  }, [scope, command.reset]);
  const busy = command.isPending && command.variables?.scope === scope,
    error = command.variables?.scope === scope ? command.error : null;
  useEffect(() => {
    if (!open || command.isPending) return;
    setFormat("zip");
    setMode("draft");
  }, [open, command.isPending]);
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (!busy) onOpenChange(value);
      }}
      title="导出文件"
      description="导出已保存的内容。"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (!projectId || !canCreate || busy || running) return;
          command.mutate({
            scope,
            userId,
            teamId,
            projectId,
            format,
            mode,
            identityVersion: useWorkspace.getState().identityVersion,
          });
        }}
      >
        <div className="form-row">
          <Field label="导出格式">
            <Select
              value={format}
              onValueChange={setFormat}
              disabled={busy}
              options={[
                { value: "zip", label: "zip" },
                { value: "labelplus", label: "txt（LabelPlus）" },
              ]}
            />
          </Field>
          <Field label="译文">
            <Select
              value={mode}
              onValueChange={setMode}
              disabled={busy}
              options={[
                { value: "draft", label: "已保存" },
                { value: "proofread_only", label: "已校对" },
              ]}
            />
          </Field>
        </div>
        <p className="help-note">
          {format === "zip"
            ? "包含原稿图片、文本页和译文。"
            : "LabelPlus 标记与译文；文本页正文请用 ZIP。"}
        </p>
        {unsavedPages > 0 && (
          <div className="export-dialog-status" role="status">
            <span>{unsavedPages} 页未保存，本次只导出已保存内容。</span>
            <Link
              to="/projects/$projectId"
              params={{ projectId }}
              onClick={() => onOpenChange(false)}
            >
              去保存全部
            </Link>
          </div>
        )}
        {running && (
          <div className="export-dialog-status" role="status">
            <span>同格式导出正在处理中。</span>
            <Link
              to="/tasks"
              search={{ projectId, kind: "export" }}
              onClick={() => onOpenChange(false)}
            >
              查看任务
            </Link>
          </div>
        )}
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
          <Button
            variant="primary"
            busy={busy}
            disabled={!projectId || !canCreate || running}
            type="submit"
          >
            <Download size={16} />
            创建导出
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
