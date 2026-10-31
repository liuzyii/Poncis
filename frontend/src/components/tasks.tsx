import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Download, ListChecks, Save, Sparkles } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import { exportCreationError } from "../lib/export-errors";
import { useRunningExportFormat } from "../lib/export-state";
import { pendingPages, useWorkspace, type Draft } from "../lib/store";
import { receiveAutomationResult } from "../lib/automation-drafts";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import type { Task } from "../lib/types";
import { invalidateTaskQueries } from "../lib/task-queries";
import { usePageAutomationCommand } from "../lib/page-automation-command";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { Select } from "./select";
import { AutomationHelp } from "./automation-help";
import { useSaveBeforeAutomation } from "./save-before-automation";
import "./tasks.css";

interface PrefillCommand extends CommandContext {
  projectId: string;
  pageId: string;
  drafts: Record<string, Draft>;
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
    notice = useNotice();
  const { context, isCurrent, isSameActor } = useCommandContext([projectId, pageId]);
  const submit = usePageAutomationCommand(`${context.identity}:${context.scope}`);
  const before = useSaveBeforeAutomation([projectId, pageId]);
  const command = useMutation({
    mutationKey: ["page-automation", "prefill"],
    mutationFn: async (input: PrefillCommand) => {
      const task = await submit<Task>("prefill", input.pageId, {}, () => isCurrent(input));
      const changed = await receiveAutomationResult(
        client,
        "prefill",
        task,
        {
          userId: input.actorId || "",
          teamId: input.teamId,
          projectId: input.projectId,
          identityVersion: input.identity,
        },
        { drafts: input.drafts },
      );
      return { task, changed };
    },
    onSuccess: (out, input) => {
      if (!isCurrent(input)) return;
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
      if (isSameActor(sent)) void invalidateTaskQueries(client, sent);
    },
    onError: (error, input) => {
      if (isCurrent(input)) {
        notice(
          error instanceof ApiError && error.status === 409
            ? "页面状态已变更，请重新载入后再试。"
            : errorMessage(error),
        );
      }
    },
  });
  useEffect(() => {
    command.reset();
  }, [context.scope, context.identity, command.reset]);
  const busy = command.isPending && command.variables?.scope === context.scope &&
    command.variables?.identity === context.identity;
  const control = (descriptionId: string) => (
    <Button
      variant={variant}
      size={size}
      disabled={disabled || before.saving}
      busy={busy || before.saving}
      aria-busy={busy}
      aria-describedby={descriptionId}
      onClick={() => void before.run([projectId], () => {
        command.mutate({
          ...context,
          projectId,
          pageId,
          drafts: structuredClone(useWorkspace.getState().drafts),
        });
      })}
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
        description={disabledReason || "根据已保存原文补充空白译文，检查后保存。"}
      >
        {control}
      </AutomationHelp>
      {before.dialog}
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
    client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([projectId, format, mode]);
  const workspace = useWorkspace();
  const unsavedPages = pendingPages(
    workspace,
    context.actorId || "",
    context.teamId,
    projectId,
  ).length;
  const running = useRunningExportFormat(projectId, format, open && canCreate);
  const command = useMutation({
    mutationFn: (input: CommandContext & {
      projectId: string;
      format: string;
      mode: string;
    }) =>
      api<{ task_id: string }>(`/projects/${input.projectId}/exports`, {
        method: "POST",
        body: {
          format: input.format,
          mode: input.mode,
        },
      }),
    onSuccess: (out, input) => {
      if (!isSameActor(input)) return;
      void invalidateTaskQueries(client, input);
      if (!isCurrent(input)) return;
      notice("导出任务已提交");
      onCreated?.(out.task_id);
      onOpenChange(false);
    },
  });
  useEffect(() => {
    command.reset();
  }, [context.scope, context.identity, command.reset]);
  const sameCommand = command.variables?.scope === context.scope &&
    command.variables?.identity === context.identity;
  const busy = command.isPending && sameCommand,
    error = sameCommand ? command.error : null;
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
            ...context,
            projectId,
            format,
            mode,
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
              className="button button-ghost button-sm"
              onClick={() => onOpenChange(false)}
            >
              <Save size={16} aria-hidden="true"/>去保存全部
            </Link>
          </div>
        )}
        {running && (
          <div className="export-dialog-status" role="status">
            <span>同格式导出正在处理中。</span>
            <Link
              to="/tasks"
              search={{ projectId, kind: "export" }}
              className="button button-ghost button-sm"
              onClick={() => onOpenChange(false)}
            >
              <ListChecks size={16} aria-hidden="true"/>查看任务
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
