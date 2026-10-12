import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Pencil, Trash2 } from "lucide-react";
import { api, ApiError } from "../lib/api";
import type { ProjectFile } from "../lib/types";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";

interface FileCommand extends CommandContext {
  fileId: string;
  projectId: string;
  version: number;
  name?: string;
}

export function FileManagement({ file, renamable = true, onClose, onChanged, onRefresh }: {
  file: ProjectFile;
  renamable?: boolean;
  onClose: () => void;
  onChanged: () => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
}) {
  const [name, setName] = useState(file.name);
  const [confirmation, setConfirmation] = useState<number | null>(null);
  const notice = useNotice(), client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([file.project_id, file.id]);
  const { scope } = context;
  const refreshPrevious = (sent: FileCommand) => {
    if (!isSameActor(sent)) return;
    for (const queryKey of [["files", sent.projectId], ["file", sent.fileId], ["progress", sent.projectId], ["project-terms", sent.projectId]]) {
      void client.invalidateQueries({ queryKey });
    }
  };
  const changed = async (sent: FileCommand, deleted = false) => {
    if (!isCurrent(sent)) { refreshPrevious(sent); return; }
    await onChanged();
    if (!isCurrent(sent)) return;
    onClose();
    if (deleted) notice(`${label}已删除。`);
  };
  const label = file.kind === "folder" ? "文件夹" : file.kind === "attachment" ? "文件" : "页面";
  const save = useMutation({
    mutationFn: (sent: FileCommand) => {
      if (!isCurrent(sent)) throw new Error("操作对象已改变，请重新确认。");
      return api(`/files/${sent.fileId}`, {
        method: "PATCH", body: { expected_version: sent.version, name: sent.name },
      });
    },
    onSuccess: (_out, sent) => changed(sent),
  });
  const remove = useMutation({
    mutationFn: (sent: FileCommand) => {
      if (!isCurrent(sent)) throw new Error("操作对象已改变，请重新确认。");
      return api(`/files/${sent.fileId}?expected_version=${sent.version}`, { method: "DELETE" });
    },
    onSuccess: (_out, sent) => changed(sent, true),
    onError: async (error, sent) => {
      if (error instanceof ApiError && error.status === 409) {
        if (isCurrent(sent)) await onRefresh();
        else refreshPrevious(sent);
      }
    },
  });
  useEffect(() => {
    setName(file.name); setConfirmation(null); save.reset(); remove.reset();
  }, [scope, save.reset, remove.reset]);
  const command = (version: number): FileCommand => ({ ...context, fileId: file.id, projectId: file.project_id, version });
  const busy = save.isPending || remove.isPending;
  const stale = confirmation !== null && confirmation !== file.version;
  return <Dialog open onOpenChange={open => { if (!open && !busy) onClose(); }}
    title={confirmation === null ? "文件设置" : `删除${label}？`}
    description={confirmation === null ? undefined : file.kind === "folder"
      ? "只能删除空文件夹，请先移走或删除其中的页面。"
      : "原稿各版本、原文、译文、校对、备注和修改记录将一并删除，无法恢复。共享术语表保留。"}>
    {confirmation === null ? <form onSubmit={event => { event.preventDefault(); if (renamable && !busy && name.trim()) save.mutate({ ...command(file.version), name }); }}>
      <Field label="文件名称"><input value={name} maxLength={255} required
        disabled={busy || !renamable} onChange={event => setName(event.target.value)} /></Field>
      <ErrorNotice error={save.error} />
      <div className="dialog-footer split">
        <Button type="button" variant="danger" disabled={busy}
          onClick={() => { remove.reset(); setConfirmation(file.version); }}>
          <Trash2 size={16} />删除{label}
        </Button>
        <Button type="submit" busy={save.isPending} disabled={!renamable}><Pencil size={16} />保存名称</Button>
      </div>
    </form> : <>
      <p className="delete-source-preview">{file.name}</p>
      {stale && <p className="error-notice" role="alert">文件已被修改，请返回后重新确认。</p>}
      <ErrorNotice error={remove.error} />
      <div className="dialog-footer">
        <Button type="button" variant="outline" disabled={busy} onClick={() => setConfirmation(null)}>取消</Button>
        <Button type="button" variant="danger" busy={remove.isPending} disabled={stale}
          onClick={() => { if (!busy && !stale && confirmation !== null) remove.mutate(command(confirmation)); }}>确认删除</Button>
      </div>
    </>}
  </Dialog>;
}
