import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Save, Trash2 } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import type { ProjectFile } from "../lib/types";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { fileDisplayName, fileNameExtension, withFileDisplayName } from "../lib/file-name";
import { uploadVersion, validateUploadFile } from "../lib/upload";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";

interface FileCommand extends CommandContext {
  fileId: string;
  projectId: string;
  version: number;
}
interface FileSaveCommand extends FileCommand {
  file: ProjectFile;
  name: string;
  replacement: File | null;
}

export function FileManagement({ file, editable = true, renamable = true, onClose, onChanged, onRefresh }: {
  file: ProjectFile;
  editable?: boolean;
  renamable?: boolean;
  onClose: () => void;
  onChanged: () => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
}) {
  const [name, setName] = useState(fileDisplayName(file));
  const [savedFile, setSavedFile] = useState(file);
  const [replacement, setReplacement] = useState<File | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  const [selectionError, setSelectionError] = useState<Error | null>(null);
  const uploadController = useRef<AbortController | null>(null);
  const [confirmation, setConfirmation] = useState<number | null>(null);
  const notice = useNotice(), client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([file.project_id, file.id]);
  const { scope } = context;
  const currentFile = savedFile.id === file.id && savedFile.version > file.version ? savedFile : file;
  const canSave = editable && renamable;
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
    mutationFn: async (sent: FileSaveCommand) => {
      if (!isCurrent(sent)) throw new Error("操作对象已改变，请重新确认。");
      const controller = new AbortController();
      uploadController.current = controller;
      let stored = sent.file, renamed = false;
      try {
        if (sent.name !== stored.name) {
          stored = await api<ProjectFile>(`/files/${sent.fileId}`, {
            method: "PATCH", body: { expected_version: stored.version, name: sent.name }, signal: controller.signal,
          });
          renamed = true;
          if (isCurrent(sent)) setSavedFile(stored);
        }
        if (sent.replacement) {
          controller.signal.throwIfAborted();
          if (!isCurrent(sent)) throw new DOMException("操作对象已改变。", "AbortError");
          await uploadVersion(sent.projectId, stored, sent.replacement, false, controller.signal);
        }
      } catch (error) {
        if (renamed) {
          if (isCurrent(sent)) await onRefresh();
          throw new Error(`名称已保存，更换图片未完成。${errorMessage(error)}`, { cause: error });
        }
        throw error;
      } finally {
        if (uploadController.current === controller) uploadController.current = null;
      }
    },
    onSuccess: (_out, sent) => changed(sent),
    onError: async (error, sent) => {
      if (!isCurrent(sent)) { refreshPrevious(sent); return; }
      if (error instanceof ApiError && error.status === 409) await onRefresh();
    },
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
    setName(fileDisplayName(file)); setSavedFile(file); setReplacement(null);
    setSelectionError(null); setConfirmation(null); save.reset(); remove.reset();
    return () => { uploadController.current?.abort(); };
  }, [scope, save.reset, remove.reset]);
  useEffect(() => {
    if (!canSave) uploadController.current?.abort();
  }, [canSave]);
  useEffect(() => {
    if (!replacement) { setPreview(null); return; }
    const url = URL.createObjectURL(replacement);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [replacement]);
  const command = (version: number): FileCommand => ({ ...context, fileId: file.id, projectId: file.project_id, version });
  const busy = save.isPending || remove.isPending;
  const stale = confirmation !== null && confirmation !== currentFile.version;
  const nextName = withFileDisplayName(currentFile, name.trim());
  const dirty = nextName !== currentFile.name || !!replacement;
  return <Dialog open onOpenChange={open => { if (!open && !busy) onClose(); }}
    title={confirmation === null ? "文件设置" : `删除${label}？`}
    description={confirmation === null ? undefined : file.kind === "folder"
      ? "只能删除空文件夹，请先移走或删除其中的页面。"
      : "原稿各版本、原文、译文、校对、备注和修改记录将一并删除，无法恢复。共享术语表保留。"}>
    {confirmation === null ? <form onSubmit={event => {
      event.preventDefault();
      if (canSave && !busy && name.trim() && dirty)
        save.mutate({ ...command(currentFile.version), file: currentFile, name: nextName, replacement });
    }}>
      <Field label="文件名称"><input value={name} maxLength={255 - fileNameExtension(currentFile).length} required
        disabled={busy || !canSave} onChange={event => setName(event.target.value)} /></Field>
      {file.kind === "image" && <>
        <Field label="更换图片">
          <input type="file" accept="image/*" disabled={busy || !canSave} onChange={event => {
            const selected = event.target.files?.[0];
            event.target.value = "";
            if (!selected) return;
            save.reset();
            try {
              if (!selected.type.startsWith("image/")) throw new Error("请选择图片文件。");
              validateUploadFile(selected);
              setSelectionError(null); setReplacement(selected);
            } catch (error) {
              setSelectionError(error as Error); setReplacement(null);
            }
          }} />
        </Field>
        {replacement && <div>
          <p>已选择：{fileDisplayName({ name: replacement.name, kind: "image" })}</p>
          {preview && <img src={preview} alt="更换图片预览" style={{ maxWidth: "100%", maxHeight: 180, objectFit: "contain" }} />}
          <Button type="button" variant="ghost" disabled={busy} onClick={() => setReplacement(null)}>取消更换</Button>
        </div>}
        <p className="muted">保存后创建新的原稿版本；已有条目和译文保留在旧版本，可在工作台切回查看。</p>
      </>}
      <ErrorNotice error={selectionError || save.error} />
      <div className="dialog-footer split">
        <Button type="button" variant="danger" disabled={busy || !editable}
          onClick={() => { remove.reset(); setConfirmation(currentFile.version); }}>
          <Trash2 size={16} />删除{label}
        </Button>
        <Button type="submit" busy={save.isPending} disabled={!canSave || !dirty}><Save size={16} />保存</Button>
      </div>
    </form> : <>
      <p className="delete-source-preview">{fileDisplayName(currentFile)}</p>
      {stale && <p className="error-notice" role="alert">文件已被修改，请返回后重新确认。</p>}
      <ErrorNotice error={remove.error} />
      <div className="dialog-footer">
        <Button type="button" variant="outline" disabled={busy} onClick={() => setConfirmation(null)}>取消</Button>
        <Button type="button" variant="danger" busy={remove.isPending} disabled={stale || !editable}
          onClick={() => { if (!busy && !stale && confirmation !== null) remove.mutate(command(confirmation)); }}>确认删除</Button>
      </div>
    </>}
  </Dialog>;
}
