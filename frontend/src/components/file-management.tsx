import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ImagePlus, Save, Trash2, X } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import type { ProjectFile } from "../lib/types";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { imageUploadAccept, uploadDisplayName, replaceImage, validateUploadFile, validateUploadName } from "../lib/upload";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { CharacterInput } from "./character-input";
import { useFormDraft } from "../lib/form-drafts";
import { useWorkspace } from "../lib/store";

const fileMetadata = (file: ProjectFile) => ({ displayName: file.display_name, version: file.version });

interface FileCommand extends CommandContext {
  fileId: string;
  projectId: string;
  version: number;
  identity: number;
}
interface FileSaveCommand extends FileCommand {
  file: ProjectFile;
  displayName: string;
  replacement: File | null;
  form: ReturnType<typeof fileMetadata>;
  acceptReceipt: (saved: ReturnType<typeof fileMetadata>, sent: ReturnType<typeof fileMetadata>) => void;
  endSave: () => void;
}

export function FileManagement({ file, projectFiles, editable = true, renamable = true, onClose, onChanged, onRefresh }: {
  file: ProjectFile;
  projectFiles: ProjectFile[];
  editable?: boolean;
  renamable?: boolean;
  onClose: () => void;
  onChanged: () => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
}) {
  const [savedFile, setSavedFile] = useState(file);
  const [replacement, setReplacement] = useState<File | null>(null);
  const [replacementVersion, setReplacementVersion] = useState<number | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  const [previewFailed, setPreviewFailed] = useState(false);
  const [selectionError, setSelectionError] = useState<Error | null>(null);
  const uploadController = useRef<AbortController | null>(null), picker = useRef<HTMLInputElement>(null);
  const [confirmation, setConfirmation] = useState<number | null>(null);
  const notice = useNotice(), client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([file.project_id, file.id]);
  const { scope } = context;
  const currentFile = savedFile.id === file.id && savedFile.version > file.version ? savedFile : file;
  const { value: form, setValue: setForm, dirty: nameDirty, accept, reset, beginSave } = useFormDraft(`file-metadata:${scope}`, fileMetadata(currentFile));
  const displayName = form.displayName;
  const canSave = editable && renamable;
  const ownsReceipt = (sent: FileCommand) => isSameActor(sent) && useWorkspace.getState().identityVersion === sent.identity;
  const refreshPrevious = (sent: FileCommand) => {
    if (!ownsReceipt(sent)) return;
    for (const queryKey of [["files", sent.projectId], ["file", sent.fileId], ["progress", sent.projectId], ["project-terms", sent.projectId]]) {
      void client.invalidateQueries({ queryKey });
    }
  };
  const changed = async (sent: FileCommand, deleted = false) => {
    if (!ownsReceipt(sent)) return;
    if (!isCurrent(sent)) { refreshPrevious(sent); return; }
    await onChanged();
    if (!isCurrent(sent)) return;
    reset();
    onClose();
    if (deleted) notice(`${label}已删除。`);
  };
  const label = file.kind === "folder" ? "文件夹" : file.kind === "attachment" ? "文件" : "页面";
  const save = useMutation({
    mutationFn: async (sent: FileSaveCommand) => {
      if (!isCurrent(sent)) throw new Error("操作对象已改变，请重新确认。");
      if (sent.replacement) {
        validateUploadFile(sent.replacement, "image");
        validateUploadName(sent.replacement.name, projectFiles, sent.fileId);
      }
      const controller = new AbortController();
      uploadController.current = controller;
      let stored = { ...sent.file, version: sent.version }, renamed = false;
      try {
        if (sent.displayName !== stored.display_name) {
          stored = await api<ProjectFile>(`/files/${sent.fileId}`, {
            method: "PATCH", body: { expected_version: stored.version, display_name: sent.displayName }, signal: controller.signal,
          });
          renamed = true;
          if (ownsReceipt(sent)) sent.acceptReceipt(fileMetadata(stored), sent.form);
          if (ownsReceipt(sent) && isCurrent(sent)) {
            setSavedFile(stored);
            if (sent.replacement) setReplacementVersion(stored.version);
          }
        }
        if (sent.replacement) {
          controller.signal.throwIfAborted();
          if (!isCurrent(sent)) throw new DOMException("操作对象已改变。", "AbortError");
          await replaceImage(sent.projectId, stored, sent.replacement, controller.signal);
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
    onSettled: (_out,_error,sent)=>sent.endSave(),
  });
  const remove = useMutation({
    mutationFn: (sent: FileCommand) => {
      if (!isCurrent(sent)) throw new Error("操作对象已改变，请重新确认。");
      return api(`/files/${sent.fileId}?expected_version=${sent.version}`, { method: "DELETE" });
    },
    onSuccess: (_out, sent) => { if(ownsReceipt(sent))useWorkspace.getState().setFormDraft(`file-metadata:${sent.scope}`,null); return changed(sent, true); },
    onError: async (error, sent) => {
      if (error instanceof ApiError && error.status === 409) {
        if (isCurrent(sent)) await onRefresh();
        else refreshPrevious(sent);
      }
    },
  });
  useEffect(() => {
    setSavedFile(file); setReplacement(null); setReplacementVersion(null);
    setSelectionError(null); setConfirmation(null); save.reset(); remove.reset();
    return () => { uploadController.current?.abort(); };
  }, [scope, save.reset, remove.reset]);
  useEffect(() => {
    if (!canSave) uploadController.current?.abort();
  }, [canSave]);
  useEffect(() => {
    setPreviewFailed(false);
    if (!replacement) { setPreview(null); return; }
    const url = URL.createObjectURL(replacement);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [replacement]);
  const command = (version: number): FileCommand => ({ ...context, fileId: file.id, projectId: file.project_id, version, identity:useWorkspace.getState().identityVersion });
  const busy = save.isPending || remove.isPending;
  const stale = confirmation !== null && confirmation !== currentFile.version;
  const staleForm = form.version !== currentFile.version || (replacementVersion !== null && replacementVersion !== currentFile.version);
  const nextDisplayName = displayName.trim();
  const dirty = nameDirty || !!replacement;
  const discard = () => { reset(); setReplacement(null); setReplacementVersion(null); setSelectionError(null); save.reset(); };
  return <Dialog open onOpenChange={open => { if (!open && !busy) { discard(); onClose(); } }}
    title={confirmation === null ? "文件设置" : `删除${label}？`}
    description={confirmation === null ? undefined : file.kind === "folder"
      ? "只能删除空文件夹，请先移走或删除其中的页面。"
      : "原稿各版本、原文、译文、校对、备注和修改记录将一并删除，无法恢复。共享术语表保留。"}>
    {confirmation === null ? <form onSubmit={event => {
      event.preventDefault();
      if (canSave && !busy && !staleForm && displayName.trim() && dirty && event.currentTarget.reportValidity())
        save.mutate({ ...command(replacementVersion ?? form.version), file: currentFile, displayName: nextDisplayName, replacement, form: { ...form }, acceptReceipt:accept, endSave:beginSave() });
    }}>
      <Field label="显示名称"><CharacterInput value={displayName} maxCharacters={255} characterLabel="显示名称" required
        disabled={busy || !canSave} onChange={event => setForm({ ...form, displayName: event.target.value })} /></Field>
      {file.kind === "image" && <>
        <div className="field">
          <span>更换图片</span>
          <input ref={picker} type="file" hidden aria-label="更换图片" accept={imageUploadAccept} disabled={busy || !canSave} onChange={event => {
            const selected = event.target.files?.[0];
            event.target.value = "";
            if (!selected) return;
            save.reset();
            try {
              validateUploadFile(selected, "image");
              validateUploadName(selected.name, projectFiles, file.id);
              setSelectionError(null); setReplacement(selected); setReplacementVersion(form.version);
            } catch (error) {
              setSelectionError(error as Error); setReplacement(null); setReplacementVersion(null);
            }
          }} />
          <div className="replacement-picker">
            <Button type="button" variant="outline" disabled={busy || !canSave} onClick={() => picker.current?.click()}>
              <ImagePlus size={16}/>{replacement ? "重新选择图片" : "选择图片"}
            </Button>
            {replacement && <span className="replacement-name">已选择：{uploadDisplayName(replacement.name)}</span>}
          </div>
        </div>
        {replacement && <div className="replacement-preview">
          {preview && !previewFailed && <img src={preview} alt="更换图片预览" onError={() => setPreviewFailed(true)} />}
          {previewFailed && <p className="help-note">当前浏览器无法直接预览所选图片。仍可保存更换，下载文件保持原图。</p>}
          <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => { setReplacement(null); setReplacementVersion(null); }}><X size={14}/>取消更换</Button>
        </div>}
        <p className="muted">更换图片不会影响既有的翻译条目</p>
      </>}
      {staleForm && <div className="conflict-notice" role="alert"><p>文件已被其他人修改。你的名称草稿仍保留；载入最新信息会放弃当前草稿和所选图片。</p>
        <Button type="button" variant="outline" size="sm" disabled={busy} onClick={discard}>载入最新信息</Button></div>}
      <ErrorNotice error={selectionError || save.error} />
      <div className="dialog-footer split">
        <Button type="button" variant="danger" disabled={busy || !editable}
          onClick={() => { remove.reset(); setConfirmation(currentFile.version); }}>
          <Trash2 size={16} />删除{label}
        </Button>
        <Button type="submit" busy={save.isPending} disabled={!canSave || !dirty || staleForm}><Save size={16} />保存</Button>
      </div>
    </form> : <>
      <p className="delete-source-preview">{currentFile.display_name}</p>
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
